package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// symLocs 是列表里每项的 "名字 在哪"。
func symLocs(items []PaletteItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Text+" "+it.Loc)
	}
	return out
}

// 工作区符号的索引（⌘T / "#"）：两个仓库的 go / py / md 都进索引，跨仓库查得到、按名字匹配；
// 标脏的目录只重新 stat 那里的文件、变了才重新解析；文件列表里没了的去掉；开着的文件用标签的大纲；封顶了不再加文件。
func TestSymbolIndex(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	one.Write("main.go", "package main\n\nfunc main() {}\n\nfunc helper() {}\n")
	one.Write("pkg/lib.go", "package pkg\n\nfunc Lib() {}\n")
	one.Write("notes.md", "# Title\n\n## Usage\n")
	one.Write("readme.txt", "main\n")
	one.Commit("初始")
	two := testutil.NewRepo(t, "two")
	two.Write("tool.py", "def main():\n    pass\n\nclass Runner:\n    def run(self):\n        pass\n")
	two.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, one.Root, two.Root))
	t.Cleanup(a.Close)
	p := &a.Ws.Palette
	ix := &a.Ws.lsps.syms
	find := func(q string) []string {
		t.Helper()
		p.Text = "#" + q
		wait("建索引", func() bool {
			a.Palette().UpdatePalette()
			return FilesOf(a.Ws.Repos[0]).Loaded && FilesOf(a.Ws.Repos[1]).Loaded && ix.files != nil && !ix.building
		})
		a.Palette().UpdatePalette()
		return symLocs(p.Items)
	}

	a.Palette().OpenPalette("#")
	if got := find("main"); !slices.Equal(got, []string{"main one/main.go:3", "main two/tool.py:1"}) {
		t.Fatalf("#main：%q（%q）", got, p.Note)
	}
	if len(ix.files) != 4 || ix.count != 8 {
		t.Errorf("索引 %d 个文件 %d 个符号，应为 4 个文件（txt 不算）8 个符号", len(ix.files), ix.count)
	}
	if got := find("usage"); !slices.Equal(got, []string{"Usage one/notes.md:3"}) {
		t.Errorf("#usage：%q", got)
	}
	if got := find("run"); !slices.Equal(got, []string{"run two/tool.py:5", "Runner two/tool.py:4"}) {
		t.Errorf("#run（名字短的靠前）：%q", got)
	}
	// 只匹配名字，不匹配路径
	if got := find("tool"); len(got) != 0 || p.Note != "没有匹配的符号" {
		t.Errorf("#tool 不该按路径匹配：%q %q", got, p.Note)
	}

	// 改了 pkg/lib.go，watch 报 pkg：只重新 stat 那一个
	later := time.Now().Add(time.Hour)
	os.WriteFile(filepath.Join(one.Root, "pkg/lib.go"), []byte("package pkg\n\nfunc Lib2() {}\n"), 0o644)
	os.Chtimes(filepath.Join(one.Root, "pkg/lib.go"), later, later)
	a.LSP().symFilesChanged(a.Ws.Repos[0], []string{"pkg"}, false)
	if got := find("lib"); !slices.Equal(got, []string{"Lib2 one/pkg/lib.go:3"}) {
		t.Errorf("改了之后 #lib：%q", got)
	}
	if ix.total != 1 {
		t.Errorf("标脏 pkg 重新读了 %d 个文件，应只有 1 个", ix.total)
	}
	// 说不清哪里变了（根下的文件）：整个仓库重新 stat，没变的不重新解析
	os.WriteFile(filepath.Join(one.Root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc renamed() {}\n"), 0o644)
	os.Chtimes(filepath.Join(one.Root, "main.go"), later, later)
	before := ix.files[filepath.Join(one.Root, "notes.md")]
	a.LSP().symFilesChanged(a.Ws.Repos[0], nil, true)
	if got := find("helper"); len(got) != 0 {
		t.Errorf("删掉的 helper 还在：%q", got)
	}
	if got := find("renamed"); !slices.Equal(got, []string{"renamed one/main.go:5"}) {
		t.Errorf("新加的 renamed：%q", got)
	}
	if ix.files[filepath.Join(one.Root, "notes.md")] != before {
		t.Error("没变的 notes.md 重新解析了")
	}

	// 文件列表里没了：去掉
	os.Remove(filepath.Join(two.Root, "tool.py"))
	a.Tree().LoadFiles(a.Ws.Repos[1])
	wait("重读文件列表", func() bool {
		return FilesOf(a.Ws.Repos[1]).Loaded && !slices.Contains(FilesOf(a.Ws.Repos[1]).Paths, "tool.py")
	})
	if got := find("runner"); len(got) != 0 {
		t.Errorf("删了的 tool.py 还在：%q", got)
	}

	// 开着的文件：用标签的大纲（改了没存的也算），不重复列
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读 main.go", func() bool { return d.Buf != nil && !d.Loading })
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\nfunc unsaved() {}\n"})
	if got := find("unsaved"); !slices.Equal(got, []string{"unsaved one/main.go:7"}) {
		t.Errorf("开着的文件没存的符号：%q", got)
	}
	if got := find("main"); !slices.Equal(got, []string{"main one/main.go:3"}) {
		t.Errorf("开着的文件重复列了：%q", got)
	}

	// 回车打开文件跳到那一行，记进最近跳过的
	find("lib2")
	a.Palette().AcceptPalette(0)
	if cur := a.Ed().CurrentDoc(); cur == nil || cur.Rel != "pkg/lib.go" || p.Open {
		t.Fatalf("回车没打开 pkg/lib.go：%+v", cur)
	}
	cur := a.Ed().CurrentDoc()
	wait("读 lib.go", func() bool { return cur.Buf != nil })
	if pos, _ := cur.Cursor(); pos.Line != 2 {
		t.Errorf("光标在 %+v，应在 Lib2 那行", pos)
	}
	a.Palette().OpenPalette("#")
	if got := find(""); !slices.Equal(got, []string{"Lib2 one/pkg/lib.go:3"}) || !strings.Contains(p.Note, "名字@符号") {
		t.Errorf("空查询应列最近跳过的符号：%q %q", got, p.Note)
	}

	// 封顶：符号到了就不再加文件
	a2, wait2 := newTestApp(t, testutil.Workspace(t, one.Root, two.Root))
	t.Cleanup(a2.Close)
	a2.W.Proc.MaxIndexSymbols = 3 // 这时盘上一共 5 个符号
	a2.Palette().OpenPalette("#")
	wait2("建索引", func() bool {
		a2.Palette().UpdatePalette()
		return FilesOf(a2.Ws.Repos[0]).Loaded && FilesOf(a2.Ws.Repos[1]).Loaded && a2.Ws.lsps.syms.files != nil && !a2.Ws.lsps.syms.building
	})
	a2.Palette().UpdatePalette()
	if ix2 := &a2.Ws.lsps.syms; !ix2.capped || ix2.count > 3 || !strings.HasPrefix(a2.Ws.Palette.Note, "索引太大，只建了前 ") {
		t.Errorf("封顶：capped %v，%d 个符号，提示 %q", ix2.capped, ix2.count, a2.Ws.Palette.Note)
	}
}

// TestSymbolIndexCap：封顶后已经在索引里的文件改了照样更新（可以略超上限），新文件不加；
// 上限放宽（或删了文件）、符号少到九成以下时解封，没加的新文件补上。
func TestSymbolIndexCap(t *testing.T) {
	r := testutil.NewRepo(t, "r")
	r.Write("a.go", "package p\n\nfunc A1() {}\n\nfunc A2() {}\n")
	r.Write("b.go", "package p\n\nfunc B1() {}\n\nfunc B2() {}\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	a.W.Proc.MaxIndexSymbols = 2
	p := &a.Ws.Palette
	ix := &a.Ws.lsps.syms
	find := func(q string) []string {
		t.Helper()
		p.Text = "#" + q
		wait("建索引", func() bool {
			a.Palette().UpdatePalette()
			return FilesOf(a.Ws.Repos[0]).Loaded && ix.files != nil && !ix.building
		})
		a.Palette().UpdatePalette()
		return symLocs(p.Items)
	}
	a.Palette().OpenPalette("#")
	find("x")
	if !ix.capped || len(ix.files) != 1 || ix.count != 2 {
		t.Fatalf("封顶：capped %v，%d 个文件 %d 个符号", ix.capped, len(ix.files), ix.count)
	}
	var in, out string // 进了索引的、没进的
	for abs := range ix.files {
		in = filepath.Base(abs)
	}
	out = map[string]string{"a.go": "b.go", "b.go": "a.go"}[in]
	up := strings.ToUpper(in[:1])

	// 进了索引的文件加一个符号（超过上限）：照样更新，没进的还是不加
	later := time.Now().Add(time.Hour)
	path := filepath.Join(r.Root, in)
	os.WriteFile(path, []byte("package p\n\nfunc "+up+"1() {}\n\nfunc "+up+"2() {}\n\nfunc "+up+"3() {}\n"), 0o644)
	os.Chtimes(path, later, later)
	a.LSP().symFilesChanged(a.Ws.Repos[0], nil, true)
	if got := find(up + "3"); len(got) != 1 {
		t.Fatalf("封顶后改了的文件没更新：%q（%q）", got, p.Note)
	}
	if ix.count != 3 || len(ix.files) != 1 {
		t.Errorf("更新后 %d 个文件 %d 个符号", len(ix.files), ix.count)
	}

	// 放宽上限：解封，没进的补上
	a.W.Proc.MaxIndexSymbols = 100
	find("x")
	low := strings.ToUpper(out[:1])
	if got := find(low + "1"); len(got) != 1 || ix.capped {
		t.Errorf("解封后 %s 没补上：%q，capped %v", out, got, ix.capped)
	}
}

// 索引在后台建着时关了窗口（换工作区也是 Close）：worker 读完手上那个就停，不把没人要的工作区接着读完。
func TestSymbolIndexStopsOnClose(t *testing.T) {
	r := testutil.NewRepo(t, "r")
	const files = 300
	for i := range files {
		r.Write("pkg/f"+strconv.Itoa(i)+".go", "package pkg\n\nfunc F"+strconv.Itoa(i)+"() {}\n")
	}
	r.Commit("初始")
	var read atomic.Int64
	gate := make(chan struct{})
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	a.W.Proc.readSymbols = func(j symJob) symResult {
		read.Add(1)
		<-gate // 第一批卡在这里，等窗口关了再放
		return readSymbols(j)
	}
	a.Tree().EnsureFiles(a.Ws.Repos[0])
	wait("文件列表", func() bool { return FilesOf(a.Ws.Repos[0]).Loaded })
	a.LSP().refreshSymbols()
	if ix := &a.Ws.lsps.syms; !ix.building || ix.total != files {
		t.Fatalf("应在建索引：building %v，%d 个", ix.building, ix.total)
	}
	wait("worker 都开始读了", func() bool { return int(read.Load()) == min(symWorkers(), files) })
	a.Close()
	close(gate)
	pause(wait, 200*time.Millisecond)
	if n := int(read.Load()); n > 2*symWorkers() {
		t.Errorf("关了窗口以后还接着读：读了 %d / %d 个文件（%d 个 worker）", n, files, symWorkers())
	}
}

// 名字 → 文件的表（悬停、跳到定义按它查）跟着索引里的文件增减，不是每并进来一批就扔掉、下次悬停在主线程上整个重建。
func TestSymbolIndexByName(t *testing.T) {
	r := testutil.NewRepo(t, "r")
	r.Write("a.go", "package p\n\nfunc Shared() {}\n\nfunc OnlyA() {}\n")
	r.Write("b.go", "package p\n\nfunc Shared() {}\n\nfunc Shared2() {}\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	ix := &a.Ws.lsps.syms
	refresh := func() {
		t.Helper()
		wait("建索引", func() bool {
			a.Tree().EnsureFiles(a.Ws.Repos[0])
			a.LSP().refreshSymbols()
			return FilesOf(a.Ws.Repos[0]).Loaded && ix.files != nil && !ix.building
		})
	}
	defs := func(word string) []string {
		var out []string
		for _, s := range a.LSP().definitions(word) {
			out = append(out, s.rel+":"+strconv.Itoa(s.line+1))
		}
		return out
	}
	refresh()
	if got := defs("Shared"); !slices.Equal(got, []string{"a.go:3", "b.go:3"}) {
		t.Fatalf("Shared：%q", got)
	}
	if ix.byName == nil {
		t.Fatal("查过一次以后表应该建好了")
	}

	// a.go 改了（OnlyA 换成 Fresh、Shared 没了）：并进来以后表还在，内容跟上
	later := time.Now().Add(time.Hour)
	os.WriteFile(filepath.Join(r.Root, "a.go"), []byte("package p\n\nfunc Fresh() {}\n\nfunc Fresh() {}\n"), 0o644)
	os.Chtimes(filepath.Join(r.Root, "a.go"), later, later)
	a.LSP().symFilesChanged(a.Ws.Repos[0], nil, true)
	refresh()
	if ix.byName == nil {
		t.Error("并进来一批以后表被扔掉了（下次悬停要在主线程上整个重建）")
	}
	if got := defs("Fresh"); !slices.Equal(got, []string{"a.go:3", "a.go:5"}) {
		t.Errorf("Fresh：%q", got)
	}
	if got := defs("OnlyA"); len(got) != 0 {
		t.Errorf("OnlyA 没了：%q", got)
	}
	if got := defs("Shared"); !slices.Equal(got, []string{"b.go:3"}) {
		t.Errorf("Shared 只剩 b.go 的：%q", got)
	}
	if l := ix.byName["Fresh"]; len(l) != 1 {
		t.Errorf("一个文件里同名的只记一次：%q", l)
	}

	// b.go 删了：它的名字拿掉
	os.Remove(filepath.Join(r.Root, "b.go"))
	a.LSP().symFilesChanged(a.Ws.Repos[0], nil, true)
	refresh()
	if got := defs("Shared"); len(got) != 0 || ix.byName == nil {
		t.Errorf("b.go 删了以后 Shared：%q", got)
	}
	if _, ok := ix.byName["Shared2"]; ok {
		t.Error("没有文件声明的名字不该留在表里")
	}
}

// TestReadSymbols 是建索引时读一个文件：和它的大纲一样（小字太长的截短），二进制的不要。
func TestReadSymbols(t *testing.T) {
	longSig := strings.Repeat("a", maxSymDetail+40)
	dir := t.TempDir()
	filesData := map[string]string{
		"bom.go": "\xef\xbb\xbfpackage p\n\ntype S struct{}\nfunc (s *S) M(" + longSig + ") {}\nconst (\n\tC1 = 1\n\tC2 = 2\n)\n",
		"mod.py": "class Cls:\n    def meth(self):\n        pass\n\ndef top_fn():\n    pass\n",
		"doc.md": "# H1\n## H2\n### H3\n",
	}
	for rel, content := range filesData {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 另写一个二进制文件，readSymbols 必须判 gone
	binPath := filepath.Join(dir, "bin.go")
	if err := os.WriteFile(binPath, []byte("package p\x00\x01\x02"), 0o644); err != nil {
		t.Fatal(err)
	}

	if res := readSymbols(symJob{rel: "bin.go", abs: binPath}); !res.gone {
		t.Fatalf("二进制文件应判 gone：%+v", res)
	}
	for rel := range filesData {
		res := readSymbols(symJob{rel: rel, abs: filepath.Join(dir, rel)})
		if res.gone || res.same {
			t.Fatalf("%s 不应 gone / same：%+v", rel, res)
		}
		tree := docs.ReadOutline(filepath.Join(dir, rel), rel)
		if tree == nil {
			t.Fatalf("docs.ReadOutline(%s) 为 nil", rel)
		}
		if len(res.syms) != len(tree.Flat) {
			t.Fatalf("%s 符号数 %d != %d", rel, len(res.syms), len(tree.Flat))
		}
		for i, f := range tree.Flat {
			got := res.syms[i]
			wantDetail := search.Clip(f.Detail, maxSymDetail)
			if got.Name != f.Name || got.Detail != wantDetail || got.Kind != f.Kind || int(got.Line) != f.Line {
				t.Errorf("%s[%d] got %+v, want Name=%q Detail=%q Kind=%v Line=%d", rel, i, got, f.Name, wantDetail, f.Kind, f.Line)
			}
		}
	}
}

// symindex：打开超过 1 MiB 的大代码文件（d.Outline() 返回 nil）时，查工作区符号不能 panic。
func TestWorkspaceSymbolsWithoutOutline(t *testing.T) {
	r0 := testutil.NewRepo(t, "bigsym")
	r0.Write("small.go", "package p\n\nfunc SmallTarget() {}\n")
	// 超过 outline.MaxBytes（1 MiB）的 Go 文件：d.Outline() 返回 nil
	var big strings.Builder
	big.WriteString("package p\n\n")
	line := "// 填充一行用于超过大纲上限的注释内容\n"
	for big.Len() <= outline.MaxBytes+4096 {
		big.WriteString(line)
	}
	r0.Write("huge.go", big.String())
	r0.Commit("init")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return FilesOf(r).Loaded && !FilesOf(r).Loading })

	d := a.Ed().OpenFile(r, "huge.go", true)
	wait("读大文件", func() bool { return d.Buf != nil && !d.Loading })
	if d.Outline() != nil {
		t.Fatalf("期望超过 1 MiB 的文件 Outline() 为 nil，实际非 nil（len=%d）", d.Buf.Len())
	}

	// 不应 panic，且小文件的符号照常可查
	a.LSP().workspaceSymbolItems("SmallTarget")
	wait("索引建完", func() bool { return !a.Ws.lsps.syms.building })
	items, _ := a.LSP().workspaceSymbolItems("SmallTarget")
	if !slices.ContainsFunc(items, func(it PaletteItem) bool { return it.Text == "SmallTarget" }) {
		t.Fatalf("未找到 SmallTarget：%v", items)
	}
}
