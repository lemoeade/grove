package langclient

import (
	"fmt"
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
	h, lm := newHost(t, one.Root, two.Root)
	ix := &h.st.syms
	note := ""
	find := func(q string) []string {
		t.Helper()
		lm.WorkspaceSymbolItems(q)
		h.wait("建索引", func() bool { return !ix.building })
		var items []Item
		items, note = lm.WorkspaceSymbolItems(q)
		return symLocs(items)
	}

	if got := find("main"); !slices.Equal(got, []string{"main one/main.go:3", "main two/tool.py:1"}) {
		t.Fatalf("#main：%q（%q）", got, note)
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
	if got := find("tool"); len(got) != 0 || note != "没有匹配的符号" {
		t.Errorf("#tool 不该按路径匹配：%q %q", got, note)
	}

	// 改了 pkg/lib.go，watch 报 pkg：只重新 stat 那一个
	later := time.Now().Add(time.Hour)
	os.WriteFile(filepath.Join(one.Root, "pkg/lib.go"), []byte("package pkg\n\nfunc Lib2() {}\n"), 0o644)
	os.Chtimes(filepath.Join(one.Root, "pkg/lib.go"), later, later)
	lm.SymbolFilesChanged(h.repos[0], []string{"pkg"}, false)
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
	lm.SymbolFilesChanged(h.repos[0], nil, true)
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
	h.load(h.repos[1])
	if got := find("runner"); len(got) != 0 {
		t.Errorf("删了的 tool.py 还在：%q", got)
	}

	// 开着的文件：用标签的大纲（改了没存的也算），不重复列
	d := h.open(h.repos[0], "main.go")
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\nfunc unsaved() {}\n"})
	if got := find("unsaved"); !slices.Equal(got, []string{"unsaved one/main.go:7"}) {
		t.Errorf("开着的文件没存的符号：%q", got)
	}
	if got := find("main"); !slices.Equal(got, []string{"main one/main.go:3"}) {
		t.Errorf("开着的文件重复列了：%q", got)
	}

	// 封顶：符号到了就不再加文件
	h2, lm2 := newHost(t, one.Root, two.Root)
	h2.env.MaxIndexSymbols = 3 // 这时盘上一共 5 个符号
	ix2 := &h2.st.syms
	lm2.WorkspaceSymbolItems("")
	h2.wait("建索引", func() bool { return !ix2.building })
	if _, note := lm2.WorkspaceSymbolItems(""); !ix2.capped || ix2.count > 3 || !strings.HasPrefix(note, "索引太大，只建了前 ") {
		t.Errorf("封顶：capped %v，%d 个符号，提示 %q", ix2.capped, ix2.count, note)
	}
}

// TestSymbolIndexCap：封顶后已经在索引里的文件改了照样更新（可以略超上限），新文件不加；
// 上限放宽（或删了文件）、符号少到九成以下时解封，没加的新文件补上。
func TestSymbolIndexCap(t *testing.T) {
	r := testutil.NewRepo(t, "r")
	r.Write("a.go", "package p\n\nfunc A1() {}\n\nfunc A2() {}\n")
	r.Write("b.go", "package p\n\nfunc B1() {}\n\nfunc B2() {}\n")
	r.Commit("初始")
	h, lm := newHost(t, r.Root)
	h.env.MaxIndexSymbols = 2
	ix := &h.st.syms
	find := func(q string) []string {
		t.Helper()
		lm.WorkspaceSymbolItems(q)
		h.wait("建索引", func() bool { return !ix.building })
		items, _ := lm.WorkspaceSymbolItems(q)
		return symLocs(items)
	}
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
	lm.SymbolFilesChanged(h.repos[0], nil, true)
	if got := find(up + "3"); len(got) != 1 {
		t.Fatalf("封顶后改了的文件没更新：%q", got)
	}
	if ix.count != 3 || len(ix.files) != 1 {
		t.Errorf("更新后 %d 个文件 %d 个符号", len(ix.files), ix.count)
	}

	// 放宽上限：解封，没进的补上
	h.env.MaxIndexSymbols = 100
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
	h, lm := newHost(t, r.Root)
	h.env.readSymbols = func(j symJob) symResult {
		read.Add(1)
		<-gate // 第一批卡在这里，等窗口关了再放
		return readSymbols(j)
	}
	lm.refreshSymbols()
	if ix := &h.st.syms; !ix.building || ix.total != files {
		t.Fatalf("应在建索引：building %v，%d 个", ix.building, ix.total)
	}
	h.wait("worker 都开始读了", func() bool { return int(read.Load()) == min(symWorkers(), files) })
	h.stop()
	close(gate)
	after := time.Now().Add(200 * time.Millisecond)
	h.wait("等一会儿", func() bool { return time.Now().After(after) })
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
	h, lm := newHost(t, r.Root)
	ix := &h.st.syms
	refresh := func() {
		t.Helper()
		lm.refreshSymbols()
		h.wait("建索引", func() bool { return !ix.building })
	}
	defs := func(word string) []string {
		var out []string
		for _, s := range lm.definitions(word) {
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
	lm.SymbolFilesChanged(h.repos[0], nil, true)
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
	lm.SymbolFilesChanged(h.repos[0], nil, true)
	refresh()
	if got := defs("Shared"); len(got) != 0 || ix.byName == nil {
		t.Errorf("b.go 删了以后 Shared：%q", got)
	}
	if _, ok := ix.byName["Shared2"]; ok {
		t.Error("没有文件声明的名字不该留在表里")
	}
}

// 很多文件都声明的名字（__init__、run、main、toString）在名字 → 文件的表里是一张有文件数那么长的清单。一个仓库的文件
// 一起拿掉时（移出工作区、切分支后文件列表换了）每个文件都把这张清单找一遍是文件数的平方：两万个文件要卡主线程一两秒。
// 该是几毫秒，拿掉之后按名字查到的还是剩下的那些文件。
func TestSymbolIndexDropShared(t *testing.T) {
	const n, keep = 20000, 100
	abs := func(i int) string { return fmt.Sprintf("/x/monorepo/services/pkg%05d/handlers/module.py", i) }
	ix := &symIndex{files: map[string]*symFile{}}
	for i := range n {
		syms := []symEntry{{Name: "__init__", Kind: outline.Func}, {Name: fmt.Sprintf("Handler%05d", i), Kind: outline.Func}, {Name: "run", Kind: outline.Func}}
		ix.files[abs(i)] = &symFile{rel: abs(i), syms: syms}
		ix.count += len(syms)
	}
	if got := len(ix.defFiles("__init__")); got != n { // 查过一次：表建好了
		t.Fatalf("__init__ 在 %d 个文件里，该是 %d 个", got, n)
	}
	start := testutil.CPUTime(t) // 不用墙上时间：机器忙时等核的那段会算进来
	for i := keep; i < n; i++ {
		ix.drop(abs(i))
	}
	el := testutil.CPUTime(t) - start
	t.Logf("拿掉 %d 个文件：%v", n-keep, el)

	var want []string
	for i := range keep {
		want = append(want, abs(i))
	}
	for _, name := range []string{"__init__", "run"} {
		if got := slices.Sorted(slices.Values(ix.defFiles(name))); !slices.Equal(got, want) {
			t.Fatalf("%s 在 %d 个文件里，该是剩下的 %d 个", name, len(got), keep)
		}
	}
	if got := ix.defFiles(fmt.Sprintf("Handler%05d", keep-1)); !slices.Equal(got, []string{abs(keep - 1)}) {
		t.Fatalf("留着的文件的名字：%q", got)
	}
	if got := ix.defFiles(fmt.Sprintf("Handler%05d", keep)); len(got) != 0 {
		t.Fatalf("拿掉的文件的名字还在：%q", got)
	}
	if ix.count != 3*keep || len(ix.files) != keep {
		t.Fatalf("剩 %d 个文件、%d 个符号", len(ix.files), ix.count)
	}
	// 之后照常一个个增减
	ix.drop(abs(0))
	ix.files[abs(n)] = &symFile{rel: abs(n), syms: []symEntry{{Name: "run", Kind: outline.Func}}}
	ix.count++
	ix.name(abs(n), ix.files[abs(n)].syms)
	if got := slices.Sorted(slices.Values(ix.defFiles("run"))); !slices.Equal(got, append(want[1:], abs(n))) {
		t.Fatalf("再增减一个以后 run 在 %d 个文件里", len(got))
	}
	if budget := testutil.Budget(300 * time.Millisecond); el > budget {
		t.Fatalf("拿掉 %d 个文件花了 %v，超过预算 %v", n-keep, el, budget)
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

	h, lm := newHost(t, r0.Root)
	d := h.open(h.repos[0], "huge.go")
	if d.Outline() != nil {
		t.Fatalf("期望超过 1 MiB 的文件 Outline() 为 nil，实际非 nil（len=%d）", d.Buf.Len())
	}

	// 不应 panic，且小文件的符号照常可查
	lm.WorkspaceSymbolItems("SmallTarget")
	h.wait("索引建完", func() bool { return !h.st.syms.building })
	items, _ := lm.WorkspaceSymbolItems("SmallTarget")
	if !slices.ContainsFunc(items, func(it Item) bool { return it.Text == "SmallTarget" }) {
		t.Fatalf("未找到 SmallTarget：%v", items)
	}
}
