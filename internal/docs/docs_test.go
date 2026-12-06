package docs

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

func open(t *testing.T, d *Doc) {
	t.Helper()
	first := d.Buf == nil && d.Image == nil
	gen := d.Start()
	if d.Loading != first {
		t.Error("第一次读应该是 Loading")
	}
	if !d.ApplyFile(gen, ReadFile(d.Abs, d.Root, d.Rel, d.Buf == nil || d.Big)) {
		t.Fatal("ApplyFile 丢了结果")
	}
}

// 读、改、存、外部改动、冲突、保留我的。只在临时仓库上。
func TestFileDoc(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	d := NewFile(root, "a.txt")
	open(t, d)
	if d.Info != "" || d.Buf == nil || d.Loading {
		t.Fatalf("读完 %+v", d)
	}
	if !strings.Contains(d.Buf.String(), "第 20 行（改过）") || d.Base == nil || !strings.Contains(d.Base.String(), "第 20 行\n") {
		t.Error("内容或 HEAD 基准不对")
	}
	if d.EditLabel() != "编辑 a.txt" || d.DiffBase() != d.Base || d.Buf.Language() != nil {
		t.Errorf("编辑器状态 label=%q", d.EditLabel())
	}
	if d.Modified() || !d.Editable() || d.Where() != "a.txt" {
		t.Error("刚读完不该是改过的")
	}
	d.Buf.Set("新内容\n")
	if !d.Modified() {
		t.Fatal("改了却不是 Modified")
	}
	if d.NeedsOverwrite() {
		t.Error("磁盘没变不用问覆盖")
	}
	if err := d.Write(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(d.Abs); string(data) != "新内容\n" || d.Modified() {
		t.Errorf("写盘后 %q modified=%v", data, d.Modified())
	}
	// 外部改动：时间往后拨一秒，免得和刚才写的同一刻
	if err := os.WriteFile(d.Abs, []byte("别处改的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := d.Mtime.Add(time.Second)
	os.Chtimes(d.Abs, later, later)
	mt, size, err := Stat(d.Abs)
	if err != nil || !d.ChangedOnDisk(mt, size) {
		t.Fatal("没发现磁盘上的改动")
	}
	d.Buf.Set("这里也改了\n")
	if !d.NeedsOverwrite() {
		t.Error("磁盘被改过，保存前要问")
	}
	d.Conflict = true
	d.KeepMine()
	if d.Conflict || d.NeedsOverwrite() {
		t.Error("保留我的之后不该再问")
	}
	if err := d.Write(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(d.Abs); string(data) != "这里也改了\n" {
		t.Errorf("覆盖后 %q", data)
	}
	// 重读保留同一个缓冲区
	buf := d.Buf
	open(t, d)
	if d.Buf != buf || d.Buf.String() != "这里也改了\n" {
		t.Error("重读换了缓冲区")
	}
	// 过期的结果丢掉
	gen := d.Start()
	d.Start()
	if d.ApplyFile(gen, Loaded{Err: os.ErrNotExist}) || d.Info != "" {
		t.Error("过期的结果没丢")
	}
}

func TestFileDocKinds(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	// 未跟踪：没有 HEAD 基准
	d := NewFile(root, "u.txt")
	open(t, d)
	if d.Base != nil || d.Buf.String() != "未跟踪\n" {
		t.Errorf("未跟踪文件 base=%v", d.Base)
	}
	// 二进制：按十六进制看
	os.WriteFile(filepath.Join(root, "bin.dat"), []byte{1, 0, 2}, 0o644)
	d = NewFile(root, "bin.dat")
	open(t, d)
	if d.Buf == nil || d.Info != "" || !d.HexOnly() || !strings.HasPrefix(d.Buf.String(), "00000000  01 00 02 ") || d.Editable() {
		t.Errorf("二进制 info=%q hex=%v", d.Info, d.Hex)
	}
	// 图片
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	os.WriteFile(filepath.Join(root, "p.PNG"), b.Bytes(), 0o644)
	d = NewFile(root, "p.PNG")
	open(t, d)
	if d.Image == nil || d.Buf != nil {
		t.Errorf("图片 info=%q", d.Info)
	} else if w, h := d.Image.W, d.Image.H; w != 3 || h != 2 {
		t.Errorf("图片大小 %d×%d", w, h)
	}
	// 读不到
	d = NewFile(root, "没有.txt")
	open(t, d)
	if !strings.HasPrefix(d.Info, "读取失败：") {
		t.Errorf("没有的文件 info=%q", d.Info)
	}
	// 仓库外
	out := filepath.Join(t.TempDir(), "x.go")
	os.WriteFile(out, []byte("package x\n"), 0o644)
	d = NewPath(out)
	open(t, d)
	if d.Base != nil || d.Buf.Language() == nil || d.Where() != out || d.Key().Path != out {
		t.Errorf("仓库外文件 where=%q", d.Where())
	}
}

func TestVersionAndDiff(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	cs, err := git.Log(context.Background(), root, 0, 10, git.LogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := git.CommitFiles(context.Background(), root, cs[0])
	d := NewVersion(root, files[0])
	if d.Title != "a.txt @ "+git.Short(cs[0].Hash) || d.Where() != d.Title {
		t.Errorf("版本标题 %q / %q", d.Title, d.Where())
	}
	gen := d.Start()
	d.ApplyVersion(gen, ReadVersion(root, files[0], true))
	if !d.ReadOnly() || d.Base != nil || !strings.HasPrefix(d.Buf.String(), "第 1 行") || d.Modified() || d.Editable() {
		t.Errorf("版本 readOnly=%v base=%v", d.ReadOnly(), d.Base)
	}
	st, _ := git.ReadStatus(context.Background(), root)
	ch := st.Changes[0] // 未暂存的 a.txt
	d = NewDiff(root, ch)
	if d.Title != "diff: a.txt" || d.Abs == "" {
		t.Errorf("diff 标题 %q", d.Title)
	}
	gen = d.Start()
	dc, err := git.LoadDiffContent(context.Background(), root, ch)
	d.ApplyDiff(gen, dc, err, false)
	if d.DiffModel == nil || d.Info != "" {
		t.Fatalf("diff info=%q", d.Info)
	}
	if add, del := d.DiffModel.Stats(); add != 1 || del != 1 {
		t.Errorf("diff 统计 +%d −%d", add, del)
	}
	same := d.DiffModel
	gen = d.Start()
	d.ApplyDiff(gen, dc, nil, true)
	if d.DiffModel != same {
		t.Error("内容没变不该换 Diff 模型")
	}
	// 新增的文件：旧的一边 git 给 nil，模型里是空缓冲区，也算没变
	gen = d.Start()
	added := git.DiffContent{OldName: "n.txt", NewName: "n.txt", New: []byte("新文件\n")}
	d.ApplyDiff(gen, added, nil, false)
	same = d.DiffModel
	gen = d.Start()
	d.ApplyDiff(gen, added, nil, true)
	if d.DiffModel != same || d.ToHunk {
		t.Error("新增文件的 diff 内容没变不该换模型")
	}
	gen = d.Start()
	d.ApplyDiff(gen, git.DiffContent{Binary: true}, nil, false)
	if d.DiffModel != nil || !strings.Contains(d.Info, "二进制") {
		t.Errorf("二进制 diff info=%q", d.Info)
	}
	if NewDiff(root, ch).Key() != d.Key() || NewDiff(root, st.Changes[1]).Key() == d.Key() {
		t.Error("Key 认错了")
	}
	if NewFile(root, "a.txt").Key() == d.Key() {
		t.Error("文件和 diff 不该是同一个标签")
	}
}

func TestHumanSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KB", 3 << 20: "3.0 MB"} {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q，要 %q", n, got, want)
		}
	}
}

// Modified 按缓冲区、版本、存盘次数缓存（#12）：不变时不再问 Buffer.Modified；
// 撤回到原样、MarkSaved（设置文档内容没变时只记已保存）、Reset、换缓冲区都让缓存失效。
func TestModifiedCache(t *testing.T) {
	d := NewSettingsDoc("{}\n")
	if d.Modified() {
		t.Fatal("刚建的设置文档算改过")
	}
	d.Buf.Set("{ }\n")
	if !d.Modified() {
		t.Fatal("改了却不是 Modified")
	}
	n := d.ModifiedChecks()
	for range 100 {
		d.Modified()
	}
	if got := d.ModifiedChecks() - n; got != 0 {
		t.Errorf("版本没变问了 %d 次 Buffer.Modified", got)
	}
	d.Buf.Undo()
	if d.Modified() {
		t.Error("撤回到原样还算改过")
	}
	d.Buf.Set("{ }\n")
	d.SetSettingsText("{ }\n") // 内容就是它：只 MarkSaved，版本不动
	if d.Modified() {
		t.Error("记成已保存后还算改过")
	}
	d.Buf.Set("{\"a\": 1}\n")
	d.SetSettingsText("{}\n") // Reset
	if d.Modified() {
		t.Error("Reset 后还算改过")
	}
	d.Buf.Set("x")
	d.Buf = text.NewBuffer("y")
	if d.Modified() {
		t.Error("换了缓冲区还用旧结果")
	}
}

// 软换行默认只给文字文件：Markdown、纯文本这些按后缀，没后缀的认几个常见的名字；状态栏手动选了语言的按选的。
func TestProse(t *testing.T) {
	for name, want := range map[string]bool{
		"README.md": true, "notes.TXT": true, "guide.rst": true, "book.adoc": true, "todo.org": true,
		"LICENSE": true, "readme": true, "CHANGELOG": true,
		"main.go": false, "Makefile": false, "Dockerfile": false, "a.json": false, "x.md.go": false,
	} {
		if got := IsProse(name); got != want {
			t.Errorf("IsProse(%q) = %v", name, got)
		}
	}
	d := &Doc{Document: &Document{Rel: "main.go"}}
	if d.Prose() {
		t.Error("main.go 不是文字文件")
	}
	if d.Lang = PlainLang; !d.Prose() {
		t.Error("手动选了纯文本该算文字文件")
	}
	d.Rel, d.Lang = "notes.txt", "Go"
	if d.Prose() {
		t.Error("手动选了 Go 不该算文字文件")
	}
}

// ReadCompare：普通文件正常比对；目录返回“是目录”错误；超过 git.MaxDiffBytes 标为 TooLarge。
func TestReadCompareBasicLimitsAndDir(t *testing.T) {
	dir := t.TempDir()
	left := filepath.Join(dir, "left.txt")
	right := filepath.Join(dir, "right.txt")
	big := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(left, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(right, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, bytes.Repeat([]byte("a"), git.MaxDiffBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}

	dc, err := ReadCompare(left, right, nil)
	if err != nil || dc.TooLarge || string(dc.Old) != "old\n" || string(dc.New) != "new\n" {
		t.Fatalf("正常比较结果不对：%+v %v", dc, err)
	}
	if _, err := ReadCompare(dir, right, nil); err == nil || !strings.Contains(err.Error(), "是目录") {
		t.Fatalf("目录应返回“是目录”错误：%v", err)
	}
	if dc, err := ReadCompare(big, right, nil); err != nil || !dc.TooLarge {
		t.Fatalf("超大文件应标 TooLarge：%+v %v", dc, err)
	}
}

// TestBufIsAndConflictMarker 验证 bufIs 覆盖 LF/CRLF/CR/混合换行与早停，以及 hasConflictMarker 跨多块接缝。
func TestBufIsAndConflictMarker(t *testing.T) {
	if !bufIs(nil, "") || bufIs(nil, "a") {
		t.Fatal("nil 缓冲区判断错误")
	}
	for _, s := range []string{"", "hello", "a\nb\nc\n", "a\r\nb\r\nc\r\n", "a\rb\rc\r", "a\r\nb\nc\r\n"} {
		b := text.NewBuffer(s)
		if !bufIs(b, s) {
			t.Errorf("bufIs(%q) 应为 true", s)
		}
		if bufIs(b, s+"x") {
			t.Errorf("bufIs(%q, +x) 应为 false", s)
		}
		if len(s) > 0 && bufIs(b, s[:len(s)-1]) {
			t.Errorf("bufIs(%q, 截短) 应为 false", s)
		}
		if len(s) > 0 {
			alt := "Z" + s[1:]
			if alt[0] == s[0] {
				alt = "Q" + s[1:]
			}
			if bufIs(b, alt) {
				t.Errorf("bufIs(%q, 首字节不同) 应为 false", s)
			}
		}
	}
	if bufIs(text.NewBuffer("a\r\nb\r\n"), "a\nb\n") {
		t.Error("CRLF 缓冲区不应等于 LF 字符串")
	}

	// hasConflictMarker：把 "<<<<<<<" 逐字节插入，刻意切在多个绳块接缝上
	b := text.NewBuffer(strings.Repeat("x", 10000) + "\n" + strings.Repeat("y", 10000))
	if hasConflictMarker(b.Snapshot()) {
		t.Fatal("无标记不应检出")
	}
	pos := 10001
	for i := range 6 {
		b.Edit(text.Edit{Start: pos + i, End: pos + i, Text: "<"})
		if hasConflictMarker(b.Snapshot()) {
			t.Fatalf("只有 %d 个 < 不应检出", i+1)
		}
	}
	b.Edit(text.Edit{Start: pos + 6, End: pos + 6, Text: "<"})
	if !hasConflictMarker(b.Snapshot()) {
		t.Fatal("7 个跨块 < 应检出")
	}
	if allocs := testing.AllocsPerRun(10, func() { _ = hasConflictMarker(b.Snapshot()) }); allocs != 0 {
		t.Errorf("hasConflictMarker 分配了 %.1f 次，期望 0 次", allocs)
	}
}
