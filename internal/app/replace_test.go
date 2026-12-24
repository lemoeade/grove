package app

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 替换都在临时仓库上测。replaceRepos 建两个仓库：one 里 dirty.go（会开着、改了没存）、clean.go（开着、没改）、
// disk.txt（没开、CRLF），two 里 t.txt；都有 foo。
func replaceRepos(t *testing.T) (one, two *testutil.Repo, ws string) {
	one = testutil.NewRepo(t, "one")
	one.Write("dirty.go", "foo 1\nfoo 2\n")
	one.Write("clean.go", "foo foo\n")
	one.Write("disk.txt", "x foo\r\ny foo\r\n")
	one.Commit("初始")
	two = testutil.NewRepo(t, "two")
	two.Write("t.txt", "foo two\n")
	two.Commit("初始")
	return one, two, testutil.Workspace(t, one.Root, two.Root)
}

// searchFor 按 q 搜，等搜完。
func searchFor(t *testing.T, a *App, wait func(string, func() bool), q search.Query) {
	t.Helper()
	a.Ws.Search.Query = q
	a.Search().SearchNow()
	wait("搜索", func() bool { return a.Ws.Search.Done && !a.Ws.Search.Running })
}

// matchAt 是结果里 rel 第 line 行（从 1 起）第 col 列（从 0 起）那一处的下标。
func matchAt(t *testing.T, s *SearchState, rel string, line, col int) int {
	t.Helper()
	for i, m := range s.Res.Matches {
		if m.Path == rel && m.Line == line-1 && m.Col == col {
			return i
		}
	}
	t.Fatalf("结果里没有 %s:%d:%d：%+v", rel, line, col, s.Res.Matches)
	return -1
}

// dismissHit 只排除第 i 处：一行里别的几处还在（排除了一行以后，那一行上又冒出新的几处时就是这样）。
func dismissHit(s *SearchState, i int) { s.dismiss(i, i+1) }

// rowsOf 是结果列表的样子：文件行 "path×N"，一行代码是它的几处 "行:列"。
func rowsOf(s *SearchState) string {
	var out []string
	for _, r := range s.Rows {
		m := s.Res.Matches[r.Match]
		if r.File {
			out = append(out, m.Path+"×"+strconv.Itoa(r.Count))
		} else {
			for _, i := range s.LineHits(r.Match) {
				out = append(out, strconv.Itoa(m.Line+1)+":"+strconv.Itoa(s.Res.Matches[i].Col))
			}
		}
	}
	return strings.Join(out, " ")
}

// openReplaceDocs 开着 dirty.go（改成多一行、没存）和 clean.go。
func openReplaceDocs(t *testing.T, a *App, wait func(string, func() bool), one *testutil.Repo) (dirty, clean *docs.Doc) {
	t.Helper()
	r := a.RepoFor(one.Root)
	dirty, clean = a.Ed().OpenFile(r, "dirty.go", true), a.Ed().OpenFile(r, "clean.go", true)
	wait("读文件", func() bool { return dirty.Buf != nil && clean.Buf != nil })
	dirty.Buf.Set("foo 1\nfoo 2\nfoo 3\n")
	return dirty, clean
}

// 逐处替换：开着没改的改缓冲区并存盘，没开的直接改磁盘（CRLF 留着），开着改了没存的只改缓冲区；换完的那处从结果里没了。
func TestReplaceOne(t *testing.T) {
	one, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	dirty, clean := openReplaceDocs(t, a, wait, one)
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bar"
	if want := "clean.go×2 1:0 1:4 dirty.go×2 1:0 2:0 disk.txt×2 1:2 2:2 t.txt×1 1:0"; rowsOf(s) != want {
		t.Fatalf("结果 %q，想要 %q", rowsOf(s), want)
	}
	if got := a.Search().Preview(matchAt(t, s, "clean.go", 1, 4)); got != "bar" {
		t.Errorf("预览 %q", got)
	}

	// 开着、没改过：改缓冲区，顺手存盘；选中留在原位（同一个文件剩下的那处）
	s.pickRow(2)
	a.Search().ReplaceMatches([]int{matchAt(t, s, "clean.go", 1, 4)})
	waitReplace(wait, a)
	if clean.Buf.String() != "foo bar\n" || clean.Modified() || testutil.ReadFile(t, filepath.Join(one.Root, "clean.go")) != "foo bar\n" {
		t.Fatalf("clean.go：缓冲区 %q modified=%v", clean.Buf.String(), clean.Modified())
	}
	// 存盘和 ⌘S 走同一个口：本地历史里有换之前的那份
	if es := a.Hist().LocalHist().Load(clean.Abs).Entries; len(es) != 2 || es[0].Why != history.WhyDisk || es[1].Why != history.WhySave {
		t.Errorf("本地历史：%+v", es)
	}
	if want := "clean.go×1 1:0 dirty.go×2 1:0 2:0 disk.txt×2 1:2 2:2 t.txt×1 1:0"; rowsOf(s) != want || s.SelRow() != 2 {
		t.Fatalf("替换后结果 %q sel=%d", rowsOf(s), s.SelRow())
	}
	if a.Ws.saying.Text != "替换了 1 处，1 个文件" {
		t.Errorf("提示 %q", a.Ws.saying.Text)
	}
	if e := a.W.Output[len(a.W.Output)-1]; e.Title != "替换 “foo” → “bar”：1 处 / 1 个文件" || e.Text != "clean.go：1 处" || e.Failed {
		t.Errorf("输出栏：%+v", e)
	}

	// 没开着的：读盘、换好写回，CRLF 不变
	a.Search().ReplaceLine(matchAt(t, s, "disk.txt", 2, 2))
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "disk.txt")); got != "x foo\r\ny bar\r\n" {
		t.Fatalf("disk.txt：%q", got)
	}

	// 开着、改了没存：只改缓冲区，磁盘不动、还是改过的
	a.Search().ReplaceLine(matchAt(t, s, "dirty.go", 1, 0))
	waitReplace(wait, a)
	if dirty.Buf.String() != "bar 1\nfoo 2\nfoo 3\n" || !dirty.Modified() || testutil.ReadFile(t, filepath.Join(one.Root, "dirty.go")) != "foo 1\nfoo 2\n" {
		t.Fatalf("dirty.go：%q modified=%v", dirty.Buf.String(), dirty.Modified())
	}
	if a.Ws.saying.Text != "替换了 1 处，1 个文件；1 个文件在编辑器里改了，还没保存" || a.Said().Action != "" { // 只改了缓冲区：在编辑器里 ⌘Z
		t.Errorf("提示 %+v", a.Said())
	}
	// 重搜的是缓冲区：多出来的第 3 行也在结果里了
	if want := "clean.go×1 1:0 dirty.go×2 2:0 3:0 disk.txt×1 1:2 t.txt×1 1:0"; rowsOf(s) != want {
		t.Fatalf("结果 %q", rowsOf(s))
	}

	// 搜完之后改过的：不动，结果跟着现在的内容
	os.WriteFile(filepath.Join(one.Root, "disk.txt"), []byte("x fox\r\ny bar\r\n"), 0o644)
	a.Search().ReplaceLine(matchAt(t, s, "disk.txt", 1, 2))
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "disk.txt")); got != "x fox\r\ny bar\r\n" || a.Ws.saying.Text != "这 1 处在搜完后变了，没动" {
		t.Fatalf("变了的也换了：%q %q", got, a.Ws.saying.Text)
	}
	if strings.Contains(rowsOf(s), "disk.txt") {
		t.Errorf("没有了的文件还在结果里：%q", rowsOf(s))
	}
}

// 逐个文件替换：文件里没排除的全换；开着没改过的文件换完存了盘，⌘Z 一步回到换之前（变成改了没存）。
func TestReplaceFile(t *testing.T) {
	one, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	dirty, clean := openReplaceDocs(t, a, wait, one)
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "quux"

	a.Search().ReplaceFile(matchAt(t, s, "clean.go", 1, 0))
	waitReplace(wait, a)
	if clean.Buf.String() != "quux quux\n" || testutil.ReadFile(t, filepath.Join(one.Root, "clean.go")) != "quux quux\n" {
		t.Fatalf("clean.go：%q", clean.Buf.String())
	}
	a.Search().ReplaceFile(matchAt(t, s, "disk.txt", 1, 2))
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "disk.txt")); got != "x quux\r\ny quux\r\n" {
		t.Fatalf("disk.txt：%q", got)
	}
	a.Search().ReplaceFile(matchAt(t, s, "dirty.go", 2, 0))
	waitReplace(wait, a)
	if dirty.Buf.String() != "quux 1\nquux 2\nfoo 3\n" || !dirty.Modified() {
		t.Fatalf("dirty.go：%q", dirty.Buf.String())
	}
	if want := "dirty.go×1 3:0 t.txt×1 1:0"; rowsOf(s) != want || s.Res.Files != 2 {
		t.Fatalf("结果 %q files=%d", rowsOf(s), s.Res.Files)
	}
	if text, _ := a.Search().SearchSummary(); !strings.HasPrefix(text, "2 处，2 个文件") {
		t.Errorf("摘要 %q", text)
	}
	// 文件行上的处数 = FileCount
	if n := s.FileCount(matchAt(t, s, "t.txt", 1, 0)); n != 1 {
		t.Errorf("FileCount %d", n)
	}

	if clean.Modified() || !clean.Buf.Undo() || clean.Buf.String() != "foo foo\n" || !clean.Modified() {
		t.Fatalf("一步撤销：%q modified=%v", clean.Buf.String(), clean.Modified())
	}
	if clean.Buf.Undo() {
		t.Errorf("撤销了两步才回去")
	}
}

// 全部替换先问：说清几处、几个文件、几个仓库；点了才换，结果在问的时候变了就不换；换完 Git 状态跟着刷新。
func TestReplaceAllAsks(t *testing.T) {
	one, two, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	dirty, _ := openReplaceDocs(t, a, wait, one)
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bar"

	a.Search().ReplaceAll()
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "把 7 处换成 “bar”？" || a.Win().Confirming().Button != "全部替换" ||
		!strings.HasPrefix(a.Win().Confirming().Message, "4 个文件，2 个仓库。") {
		t.Fatalf("没先问：%+v", a.Win().Confirming())
	}
	if testutil.ReadFile(t, filepath.Join(two.Root, "t.txt")) != "foo two\n" {
		t.Fatal("问之前就换了")
	}
	// 问着的时候排除了一处：点了也不换
	fn := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Search().DismissLine(matchAt(t, s, "t.txt", 1, 0))
	fn()
	if a.Ws.saying.Text != "搜索结果变了，没有替换；再看一眼再换" || testutil.ReadFile(t, filepath.Join(one.Root, "disk.txt")) != "x foo\r\ny foo\r\n" {
		t.Fatalf("结果变了还换了：%q", a.Ws.saying.Text)
	}

	a.Search().ReplaceAll()
	if a.Win().Confirming().Title != "把 6 处换成 “bar”？" || !strings.HasPrefix(a.Win().Confirming().Message, "3 个文件，1 个仓库。") {
		t.Fatalf("排除之后：%+v", a.Win().Confirming())
	}
	a.Win().Accept()
	waitReplace(wait, a)
	a.Win().Cancel()
	if a.Ws.saying.Text != "替换了 6 处，3 个文件；1 个文件在编辑器里改了，还没保存" || a.Said().Action != "撤销" {
		t.Errorf("提示 %+v", a.Said())
	}
	for p, want := range map[string]string{"clean.go": "bar bar\n", "disk.txt": "x bar\r\ny bar\r\n", "dirty.go": "foo 1\nfoo 2\n"} {
		if got := testutil.ReadFile(t, filepath.Join(one.Root, p)); got != want {
			t.Errorf("%s：%q", p, got)
		}
	}
	if dirty.Buf.String() != "bar 1\nbar 2\nfoo 3\n" || testutil.ReadFile(t, filepath.Join(two.Root, "t.txt")) != "foo two\n" {
		t.Errorf("dirty.go %q，排除的 t.txt 也换了？", dirty.Buf.String())
	}
	r := a.RepoFor(one.Root)
	wait("Git 状态", func() bool { return idle(r)() && r.Status.Unstaged == 2 })

	// 替换成空的：问"删掉"
	searchFor(t, a, wait, search.Query{Text: "two"})
	s.Replace = ""
	a.Search().ReplaceAll()
	if a.Win().Confirming().Title != "删掉这 1 处？" {
		t.Fatalf("删掉：%+v", a.Win().Confirming())
	}
	a.Win().Accept()
	waitReplace(wait, a)
	a.Win().Cancel()
	if got := testutil.ReadFile(t, filepath.Join(two.Root, "t.txt")); got != "foo \n" {
		t.Errorf("删掉后 %q", got)
	}
	// 正则写错了不能换
	searchFor(t, a, wait, search.Query{Text: "(", Regexp: true})
	if s.CanReplace() {
		t.Error("正则错了还能换")
	}
}

// 一行里有好几处合成一行：排除、替换一起；⌘Z 一步步退回来，恢复是一次全放回来；复制一行、复制全部结果。
func TestSearchLineRows(t *testing.T) {
	r := testutil.NewRepo(t, "p")
	r.Write("a.txt", "\tfoo(foo, foo)\nx\nfoo\n")
	r.Write("sub/b.txt", "foo\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	var copied string
	a.W.Proc.CopyText = func(s string) { copied = s }
	s, m := &a.Ws.Search.SearchState, a.Search()
	searchFor(t, a, wait, search.Query{Text: "foo"})
	rows := func(want string) {
		t.Helper()
		if got := rowsOf(s); got != want {
			t.Fatalf("结果 %q，要 %q", got, want)
		}
	}
	rows("a.txt×4 1:1 1:5 1:10 3:0 sub/b.txt×1 1:0")
	if len(s.Rows) != 5 || s.Rows[1].Count != 3 || s.Rows[2].Count != 1 {
		t.Fatalf("一行里的几处没合成一行：%+v", s.Rows)
	}

	m.CopySearchLine(s.Rows[1].Match)
	wait("复制一行", func() bool { return copied == "\tfoo(foo, foo)" })
	m.CopySearchResults()
	wait("复制全部", func() bool { return copied == "a.txt:\n  1: \tfoo(foo, foo)\n  3: foo\n\nsub/b.txt:\n  1: foo\n" })

	// 排除三步：一行、一个文件、又一行
	m.DismissLine(s.Rows[1].Match)
	rows("a.txt×1 3:0 sub/b.txt×1 1:0")
	m.DismissFile(s.Rows[2].Match)
	rows("a.txt×1 3:0")
	m.CopySearchResults()
	wait("复制剩下的", func() bool { return copied == "a.txt:\n  3: foo\n" })
	m.DismissLine(s.Rows[1].Match)
	rows("")
	if title, why, _ := m.SearchEmpty(); title != "结果都排除了" || why != "一共 5 处" {
		t.Errorf("都排除了：%q %q", title, why)
	}
	m.UndoDismiss()
	rows("a.txt×1 3:0")
	if s.SelRow() != 1 {
		t.Errorf("放回来的没选中：第 %d 行", s.SelRow())
	}
	m.UndoDismiss()
	rows("a.txt×1 3:0 sub/b.txt×1 1:0")
	m.UndoDismiss()
	rows("a.txt×4 1:1 1:5 1:10 3:0 sub/b.txt×1 1:0")
	m.UndoDismiss() // 没有可退的了
	m.DismissFile(0)
	m.DismissFile(4)
	m.RestoreDismissed()
	rows("a.txt×4 1:1 1:5 1:10 3:0 sub/b.txt×1 1:0")

	// 换一行：那一行的三处都换
	s.Replace = "bar"
	m.ReplaceLine(s.Rows[1].Match)
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(r.Root, "a.txt")); got != "\tbar(bar, bar)\nx\nfoo\n" {
		t.Errorf("换一行 %q", got)
	}
	rows("a.txt×1 3:0 sub/b.txt×1 1:0")
}

// 排除：不显示、全部替换时跳过；文件整个排除；换完别处后排除的那处挪了位置也还排除着。
func TestDismiss(t *testing.T) {
	one, _, ws := replaceRepos(t)
	one.Write("three.txt", "foo foo foo\n")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bazz"

	dismissHit(s, matchAt(t, s, "three.txt", 1, 4))
	if text, _ := a.Search().SearchSummary(); !strings.HasPrefix(text, "9 处，5 个文件（排除了 1 处）") {
		t.Errorf("摘要 %q", text)
	}
	if !strings.Contains(rowsOf(s), "three.txt×2 1:0 1:8") {
		t.Fatalf("排除的还在：%q", rowsOf(s))
	}
	a.Search().DismissFile(matchAt(t, s, "clean.go", 1, 0))
	if strings.Contains(rowsOf(s), "clean.go") || s.Dismissed() != 3 {
		t.Fatalf("排除文件：%q %d", rowsOf(s), s.Dismissed())
	}
	a.Search().ReplaceFile(matchAt(t, s, "three.txt", 1, 0))
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "three.txt")); got != "bazz foo bazz\n" {
		t.Fatalf("three.txt：%q", got)
	}
	// 中间那处挪到了第 5 列，还是排除着；这个文件没有剩下的了
	if strings.Contains(rowsOf(s), "three.txt") || s.Dismissed() != 3 {
		t.Fatalf("挪过的排除：%q %d", rowsOf(s), s.Dismissed())
	}
	a.Search().ReplaceAll()
	a.Win().Accept()
	waitReplace(wait, a)
	a.Win().Cancel()
	if testutil.ReadFile(t, filepath.Join(one.Root, "clean.go")) != "foo foo\n" {
		t.Error("排除的文件也换了")
	}
	// 新搜一次排除就清掉了
	searchFor(t, a, wait, search.Query{Text: "foo"})
	if s.Dismissed() != 0 || !strings.Contains(rowsOf(s), "clean.go×2") {
		t.Errorf("新搜之后：%q", rowsOf(s))
	}
}

// 最近搜索：回车、打开一处时记下（字、开关、包含 / 排除都一样才算重复，最近的在前、最多 MaxSearches 条）；
// ↑ ↓ 翻（开关、包含 / 排除跟着换，那一块展没展开不动），翻过头回到原来框里的字和开关。
func TestRecentSearches(t *testing.T) {
	_, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	texts := func() []string {
		var out []string
		for _, e := range a.W.Shared.SearchHistory {
			out = append(out, e.Text)
		}
		return out
	}
	for _, q := range []string{"foo", "two", "foo"} {
		s.Query.Text = q
		a.Search().SearchSubmitted()
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
	if !slices.Equal(texts(), []string{"foo", "two"}) {
		t.Fatalf("最近搜索 %q", texts())
	}
	s.Query = search.Query{Text: "foo", CaseSensitive: true} // 字一样、开关不一样：另记一条
	a.Search().SearchSubmitted()
	if !slices.Equal(texts(), []string{"foo", "foo", "two"}) || !a.W.Shared.SearchHistory[0].Case || a.W.Shared.SearchHistory[1].Case {
		t.Fatalf("开关不一样：%+v", a.W.Shared.SearchHistory)
	}
	a.Search().ForgetSearch(0)
	s.Query = search.Query{Text: "x"}
	a.Search().SearchSubmitted()
	wait("搜索", func() bool { return s.Done && !s.Running })
	a.Search().OpenSearchMatch(0, false) // 打开一处也记（已经在最前就不动）
	for i := range MaxSearches + 5 {
		a.Search().noteSearch(search.Query{Text: "q" + strconv.Itoa(i)})
	}
	if len(a.W.Shared.SearchHistory) != MaxSearches || a.W.Shared.SearchHistory[0].Text != "q24" {
		t.Fatalf("上限：%d %q", len(a.W.Shared.SearchHistory), texts()[0])
	}

	// ↑ ↓：开关、包含 / 排除跟着换
	glob := workspace.SearchEntry{Text: "two", Word: true, Include: "*.go", Ignored: true}
	a.W.Shared.SearchHistory = []workspace.SearchEntry{{Text: "foo"}, glob, {Text: "x", Regexp: true}}
	s.Query = search.Query{Text: "draft", CaseSensitive: true}
	s.Globs = false
	a.Search().SearchEdited()
	if a.Search().StepSearch(-1) {
		t.Fatal("没在翻时 ↓ 应该交给结果列表")
	}
	for _, want := range []string{"foo", "two", "x", "x"} {
		if !a.Search().StepSearch(1) || s.Query.Text != want {
			t.Fatalf("↑ 想要 %q，是 %q", want, s.Query.Text)
		}
		switch want {
		case "foo":
			if s.Query != (search.Query{Text: "foo"}) || s.Globs {
				t.Fatalf("↑ 到 foo：%+v globs=%v", s.Query, s.Globs)
			}
		case "two":
			if EntryOf(s.Query) != glob || s.Globs {
				t.Fatalf("↑ 到 two：%+v globs=%v", s.Query, s.Globs)
			}
		case "x":
			if !s.Query.Regexp || s.Query.Include != "" || s.Query.Ignored {
				t.Fatalf("↑ 到 x：%+v", s.Query)
			}
		}
	}
	for _, want := range []string{"two", "foo", "draft"} {
		if !a.Search().StepSearch(-1) || s.Query.Text != want {
			t.Fatalf("↓ 想要 %q，是 %q", want, s.Query.Text)
		}
	}
	if s.Query != (search.Query{Text: "draft", CaseSensitive: true}) || s.Globs {
		t.Fatalf("回到原来的：%+v globs=%v", s.Query, s.Globs)
	}
	if a.Search().StepSearch(-1) {
		t.Fatal("回到原来的字之后 ↓ 应该交给结果列表")
	}
	// 框里就是最近那条：↑ 直接到上一条；开关不一样就不算
	s.Query = search.Query{Text: "foo"}
	a.Search().SearchEdited()
	if a.Search().StepSearch(1); s.Query.Text != "two" {
		t.Fatalf("框里是最近那条时 ↑：%q", s.Query.Text)
	}
	s.Query = search.Query{Text: "foo", Regexp: true}
	a.Search().SearchEdited()
	if a.Search().StepSearch(1); s.Query != (search.Query{Text: "foo"}) {
		t.Fatalf("开关不一样时 ↑：%+v", s.Query)
	}

	// 翻到第三条，别的窗口把最近搜索清了（几个窗口共用一份）：↓ 照样回到原来的字，不卡在这一条上
	three := a.W.Shared.SearchHistory
	s.Query = search.Query{Text: "draft"}
	a.Search().SearchEdited()
	for range 3 {
		a.Search().StepSearch(1)
	}
	a.W.Shared.SearchHistory = nil
	if !a.Search().StepSearch(-1) || s.Query.Text != "draft" {
		t.Fatalf("翻着的时候清了，↓：%q", s.Query.Text)
	}
	if a.Search().StepSearch(-1) {
		t.Fatal("回到原来的字之后 ↓ 应该交给结果列表")
	}
	a.W.Shared.SearchHistory = three

	// 点一条（开关跟着换）、去掉一条、全清
	s.Globs = false
	a.Search().UseSearch(1)
	if EntryOf(s.Query) != glob || s.Globs || a.W.Shared.SearchHistory[0] != glob || !a.Win().WantsFocus(FocusSearch) {
		t.Fatalf("点了一条：%+v globs=%v %+v", s.Query, s.Globs, a.W.Shared.SearchHistory)
	}
	a.Search().ForgetSearch(0)
	if !slices.Equal(texts(), []string{"foo", "x"}) {
		t.Fatalf("去掉一条：%q", texts())
	}
	a.Search().ClearSearches()
	if len(a.W.Shared.SearchHistory) != 0 {
		t.Fatalf("全清：%q", texts())
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
}

// 范围：只搜一个仓库 / 它的一个目录，写在小标签上，摘要里不再说一遍（没有结果时说）；× 去掉范围重搜全部；仓库移出列表就改成搜全部。
func TestSearchScope(t *testing.T) {
	one, _, ws := replaceRepos(t)
	one.Write("sub/a.txt", "foo\n")
	one.Write("sub/deep/b.txt", "foo\n")
	one.Write("subway.txt", "foo\n")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	r := a.RepoFor(one.Root)
	s.Query.Text = "foo"
	a.Search().SearchIn(r, "sub")
	if a.W.Lay.SidebarMode != "search" || !a.Win().WantsFocus(FocusSearch) || s.Scope == nil || s.Scope.Label(a.Ws.Repos) != "one/sub" {
		t.Fatalf("在此搜索：mode=%q scope=%+v", a.W.Lay.SidebarMode, s.Scope)
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
	if want := "sub/a.txt×1 1:0 sub/deep/b.txt×1 1:0"; rowsOf(s) != want {
		t.Fatalf("只搜 sub：%q", rowsOf(s))
	}
	if text, _ := a.Search().SearchSummary(); !strings.HasPrefix(text, "2 处，2 个文件") || strings.Contains(text, "范围") {
		t.Errorf("摘要 %q", text)
	}
	s.Query.Text = "没有这个"
	a.Search().SearchNow()
	wait("搜索", func() bool { return s.Done && !s.Running })
	if _, limits, _ := a.Search().SearchEmpty(); limits != "范围 one/sub" {
		t.Errorf("没有结果时 %q", limits)
	}
	s.Query.Text = "foo"

	a.Search().SearchIn(r, "")
	wait("搜索", func() bool { return s.Done && !s.Running })
	if s.Scope.Label(a.Ws.Repos) != "one" || strings.Contains(rowsOf(s), "t.txt×") || !strings.Contains(rowsOf(s), "subway.txt") {
		t.Fatalf("整个仓库：%q", rowsOf(s))
	}

	a.Search().ClearScope()
	wait("搜索", func() bool { return s.Done && !s.Running })
	if s.Scope != nil || !strings.Contains(rowsOf(s), "t.txt×1") {
		t.Fatalf("去掉范围：%q", rowsOf(s))
	}

	// 范围的仓库不在列表里了
	a.Search().SearchIn(r, "sub")
	wait("搜索", func() bool { return s.Done && !s.Running })
	a.Ws.Repos = a.Ws.Repos[1:]
	a.Search().SearchNow()
	if s.Scope != nil || a.Ws.saying.Text != "one 已经不在列表里了，改成搜全部" {
		t.Fatalf("仓库没了：%+v %q", s.Scope, a.Ws.saying.Text)
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
}

// 全部替换不跟着符号链接写到它指向的文件（M26：可能在工作区外面，确认框和 Git 面板只看得到链接）；
// 编辑器里开着的链接也不动（走缓冲区那条路，存盘时会写到链接指向的文件上）；
// 撤销上次替换时，替换写过的普通文件之后被换成了符号链接，也不跟着链接写回去。
func TestReplaceSymlink(t *testing.T) {
	one, _, ws := replaceRepos(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("foo outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := []string{"link.txt", "open.txt"}
	for _, name := range links {
		if err := os.Symlink(outside, filepath.Join(one.Root, name)); err != nil {
			t.Fatal(err)
		}
	}
	one.Commit("链接")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.RepoFor(one.Root), "open.txt", true)
	wait("读链接指向的文件", func() bool { return d.Buf != nil && !d.Loading })
	if d.Buf.String() != "foo outside\n" || !d.Editable() {
		t.Fatalf("开着的链接：%q，能编辑 %v", d.Buf.String(), d.Editable())
	}
	s := &a.Ws.Search.SearchState
	searchFor(t, a, wait, search.Query{Text: "foo", Include: "link.txt,open.txt,disk.txt"})
	inResults := func(name string) bool {
		return slices.ContainsFunc(s.Res.Matches, func(m search.Match) bool { return m.Path == name })
	}
	for _, name := range links {
		if !inResults(name) { // 搜索不进链接的话，自己放一处进去：替换那一步不能靠搜索替它挡
			s.Res.Matches = append(s.Res.Matches, search.Match{Repo: "one", Root: one.Root, Path: name, Line: 0, Col: 0, Len: 3, Span: 3, Preview: "foo outside"})
			s.rebuild()
		}
	}
	s.Replacing, s.Replace = true, "bar"
	a.Search().ReplaceAll()
	confirm(t, a, wait, "把 4 处换成 “bar”？")
	if got := testutil.ReadFile(t, outside); got != "foo outside\n" {
		t.Fatalf("链接指向的文件被改了：%q", got)
	}
	if d.Buf.String() != "foo outside\n" || d.Modified() {
		t.Errorf("开着的链接缓冲区被改了：%q", d.Buf.String())
	}
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "disk.txt")); got != "x bar\r\ny bar\r\n" {
		t.Fatalf("disk.txt：%q", got)
	}
	for _, name := range links {
		if fi, err := os.Lstat(filepath.Join(one.Root, name)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("链接没了：%v %v", fi, err)
		}
		if !inResults(name) {
			t.Errorf("没换的链接 %s 该留在结果里", name)
		}
		if !slices.ContainsFunc(a.Win().Dialogs(), func(d Dialog) bool {
			al, ok := d.(*Alert)
			return ok && strings.Contains(al.Msg, name+"：是符号链接")
		}) {
			t.Errorf("没说链接 %s 为什么没换：%+v", name, a.Win().Dialogs())
		}
	}
	a.Win().dismissIf(func(Dialog) bool { return true })

	// 替换写过的 disk.txt 换成指向外面的链接（内容和替换完的一样），撤销不能写到外面去
	if err := os.WriteFile(outside, []byte("x bar\r\ny bar\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(one.Root, "disk.txt")
	if err := os.Remove(disk); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, disk); err != nil {
		t.Fatal(err)
	}
	a.Search().UndoReplace()
	confirm(t, a, wait, "撤销上次替换？")
	if got := testutil.ReadFile(t, outside); got != "x bar\r\ny bar\r\n" {
		t.Errorf("撤销跟着链接写到外面了：%q", got)
	}
}

// 没开着的文件在后台读、换、写（M17：几千个文件在主线程上换要卡好几秒）：写着的时候不能再替换、不能撤销，
// 算正在跑的写操作（退出、换工作区等它写完）；写完以后结果、撤销、提示和在主线程上换的一样。开着的照旧改缓冲区。
func TestReplaceAllInBackground(t *testing.T) {
	repo := testutil.NewRepo(t, "many")
	const n = 40
	for i := range n {
		repo.Write(fmt.Sprintf("f%02d.txt", i), "foo one\nfoo two\n")
	}
	repo.Write("open.txt", "foo open\n")
	repo.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	r := a.Ws.Current()
	open := a.Ed().OpenFile(r, "open.txt", true)
	wait("读文件", func() bool { return open.Buf != nil })
	searchFor(t, a, wait, search.Query{Text: "foo"})
	a.Search().DismissLine(matchAt(t, s, "f00.txt", 2, 0)) // 排除第二行那处：第一行换长了它也还排除着
	s.Replace = "barbar"

	a.Search().ReplaceAll()
	c := a.Win().Confirming()
	if c == nil {
		t.Fatal("没问")
	}
	a.Win().Cancel()
	c.Fn()
	if s.replaceRun == nil {
		t.Fatal("没开着的文件没放到后台写")
	}
	if open.Buf.String() != "barbar open\n" {
		t.Errorf("开着的文件该在主线程上改缓冲区：%q", open.Buf.String())
	}
	if s.CanReplace() || s.CanUndoReplace() {
		t.Error("后台写着的时候还能替换 / 撤销")
	}
	if w := a.Ops().WritesRunning(); !slices.Contains(w, fmt.Sprintf("替换 %d 个文件", n)) {
		t.Errorf("正在跑的写操作里没有它（退出、换工作区不会等）：%q", w)
	}
	waitReplace(wait, a)
	if !s.CanReplace() || !s.CanUndoReplace() {
		t.Errorf("写完了：能替换 %v、能撤销 %v", s.CanReplace(), s.CanUndoReplace())
	}
	if a.Ws.saying.Text != fmt.Sprintf("替换了 %d 处，%d 个文件", 2*n, n+1) {
		t.Errorf("提示 %q", a.Ws.saying.Text)
	}
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, "f00.txt")); got != "barbar one\nfoo two\n" {
		t.Errorf("f00.txt：%q", got)
	}
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, fmt.Sprintf("f%02d.txt", n-1))); got != "barbar one\nbarbar two\n" {
		t.Errorf("最后一个文件：%q", got)
	}
	if len(s.Res.Matches) != 1 || len(s.Rows) != 0 { // 只剩排除了的那一处（在结果里、不显示）
		t.Errorf("换完重搜的结果没换进列表：%d 处、%d 行", len(s.Res.Matches), len(s.Rows))
	}
	if len(s.dismissed) != 1 {
		t.Errorf("排除了的那处没跟着挪：%v", s.dismissed)
	}
	a.Search().UndoReplace()
	confirm(t, a, wait, "撤销上次替换？")
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, "f01.txt")); got != "foo one\nfoo two\n" {
		t.Errorf("撤销后 f01.txt：%q", got)
	}
}

// TestReplaceStaysInRepo 验证替换会拒绝父目录符号链接逃逸到仓库外或指向 .git 的路径
// （即使目标文件本身不是符号链接，且无论是否已在编辑器里打开）。
func TestReplaceStaysInRepo(t *testing.T) {
	r := testutil.NewRepo(t, "confine")
	r.Write("real.txt", "foo ok\n")
	r.Commit("init")

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("foo secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 父目录是符号链接，目标 secret.txt 本身是普通文件：os.Lstat(sub/secret.txt) 看不出符号链接，必须靠 ConfinedPath 拦住
	if err := os.Symlink(outsideDir, filepath.Join(r.Root, "esc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.Root, ".git"), filepath.Join(r.Root, "dotgit")); err != nil {
		t.Fatal(err)
	}

	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	m, err := search.Compile(search.Query{Text: "foo"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 后台 replaceOnDisk 拒绝父目录符号链接逃逸
	job := diskJob{
		repo: rp, name: rp.Name, root: rp.Root, rel: "esc/secret.txt",
		ms: []search.Match{{Repo: rp.Name, Root: rp.Root, Path: "esc/secret.txt", Line: 0, Col: 0, Len: 3, Span: 3}},
	}
	done := replaceOnDisk(job, m, "bar", 1<<20, nil)
	if done.res.err == nil || done.res.wrote {
		t.Fatalf("replaceOnDisk 应拒绝父目录符号链接逃逸：%+v", done.res)
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "foo secret\n" {
		t.Fatalf("仓库外文件被改写了：%q", got)
	}

	// 2. 后台 replaceOnDisk 拒绝指向 .git 的符号链接
	gitCfg := filepath.Join(r.Root, ".git", "config")
	beforeCfg, err := os.ReadFile(gitCfg)
	if err != nil {
		t.Fatal(err)
	}
	gitJob := diskJob{
		repo: rp, name: rp.Name, root: rp.Root, rel: "dotgit/config",
		ms: []search.Match{{Repo: rp.Name, Root: rp.Root, Path: "dotgit/config", Line: 0, Col: 0, Len: 3, Span: 3}},
	}
	gitDone := replaceOnDisk(gitJob, m, "bar", 1<<20, nil)
	if gitDone.res.err == nil || gitDone.res.wrote {
		t.Fatalf("replaceOnDisk 应拒绝 .git 路径：%+v", gitDone.res)
	}
	if afterCfg, _ := os.ReadFile(gitCfg); string(afterCfg) != string(beforeCfg) {
		t.Fatal(".git/config 被改写了")
	}

	// 3. 已打开在编辑器里的父目录逃逸文件也必须被 replaceIn 拒绝
	d := a.Ed().OpenFile(rp, "esc/secret.txt", true)
	wait("读逃逸文件", func() bool { return !d.Loading && d.Buf != nil })
	a.Ws.Search.matcher = m
	a.Ws.Search.Replace = "bar"
	res := a.Search().replaceIn(rp.Root, "esc/secret.txt", job.ms)
	if res.err == nil || res.wrote || d.Modified() {
		t.Fatalf("replaceIn 应拒绝已打开的父目录逃逸文件：res=%+v modified=%v", res, d.Modified())
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "foo secret\n" {
		t.Fatalf("仓库外文件被 replaceIn 改写了：%q", got)
	}
}

// replaceundo.go & replace.go：UndoReplace 拒绝符号链接/父目录符号链接/.git、拦截并发 replaceRun，
// ReplaceAll 确认回调核对 Replace 文本未变。
func TestUndoReplacePathsAndRace(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("sub/a.txt", "before\n")
	alpha.Write("leaf.txt", "before\n")
	alpha.Write("other.txt", "after\n")
	alpha.Commit("init")

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "a.txt")
	if err := os.WriteFile(outsideFile, []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3a. 替换与重构的撤销：父目录换成指向仓库外的符号链接、叶子文件换成指向仓库内别的文件的符号链接，均拒绝写回
	for _, refactor := range []bool{false, true} {
		// 先恢复真实 sub/a.txt 与 leaf.txt
		_ = os.RemoveAll(filepath.Join(r.Root, "sub"))
		_ = os.Remove(filepath.Join(r.Root, "leaf.txt"))
		if err := os.Symlink(outsideDir, filepath.Join(r.Root, "sub")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(r.Root, "other.txt"), filepath.Join(r.Root, "leaf.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r.Root, "other.txt"), []byte("after\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outsideFile, []byte("after\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		sum := sha256.Sum256([]byte("after\n"))
		u := &replaceUndo{
			at:       time.Now(),
			refactor: refactor,
			files: []undoFile{
				{root: r.Root, rel: "sub/a.txt", before: []byte("before\n"), afterSum: sum, mode: 0o644},
				{root: r.Root, rel: "leaf.txt", before: []byte("before\n"), afterSum: sum, mode: 0o644},
				{root: r.Root, rel: ".GIT/HEAD", before: []byte("before\n"), afterSum: sum, mode: 0o644},
			},
		}
		a.Ws.Search.undos = []*replaceUndo{u}
		a.Search().undoReplace(u)

		if got, _ := os.ReadFile(outsideFile); string(got) != "after\n" {
			t.Fatalf("refactor=%v：穿越父符号链接写坏了仓库外文件：%q", refactor, got)
		}
		if got, _ := os.ReadFile(filepath.Join(r.Root, "other.txt")); string(got) != "after\n" {
			t.Fatalf("refactor=%v：经叶子符号链接写坏了仓库内其它文件：%q", refactor, got)
		}
	}

	// 3b. replaceRun 正在跑时：UndoReplace 直接不弹确认框；已弹确认框后 replaceRun 变为非空时回调中止
	a.Ws.Search.undos = []*replaceUndo{{at: time.Now(), files: []undoFile{{root: r.Root, rel: "other.txt"}}}}
	a.Ws.Search.replaceRun = &replaceRun{files: 1}
	a.Search().UndoReplace()
	if a.Win().Confirming() != nil {
		t.Fatal("replaceRun 进行中时 UndoReplace 不应弹确认框")
	}
	a.Ws.Search.replaceRun = nil
	a.Search().UndoReplace()
	if a.Win().Confirming() == nil {
		t.Fatal("replaceRun 为空时应弹确认框")
	}
	fn := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Ws.Search.replaceRun = &replaceRun{files: 2}
	a.Ws.saying = Saying{}
	fn()
	if a.Ws.saying.Text != "在这之后又替换或重构了一次，没有撤销" {
		t.Fatalf("确认回调未拦住并发 replaceRun：toast=%q", a.Ws.saying.Text)
	}
	a.Ws.Search.replaceRun = nil

	// 3c. ReplaceAll 确认回调：ver 未变但 Replace 文本改了时必须中止
	_ = os.Remove(filepath.Join(r.Root, "leaf.txt"))
	alpha.Write("plain.txt", "needle\n")
	a2, wait2 := newTestApp(t, ws)
	t.Cleanup(a2.Close)
	searchFor(t, a2, wait2, search.Query{Text: "needle"})
	a2.Ws.Search.Replace = "one"
	a2.Search().ReplaceAll()
	if a2.Win().Confirming() == nil {
		t.Fatal("ReplaceAll 应弹确认框")
	}
	repFn := a2.Win().Confirming().Fn
	a2.Win().Cancel()
	a2.Ws.Search.Replace = "two"
	repFn()
	if got, _ := os.ReadFile(filepath.Join(alpha.Root, "plain.txt")); string(got) != "needle\n" {
		t.Fatalf("Replace 文本变更后不应执行替换：%q", got)
	}
	if !strings.Contains(a2.Ws.saying.Text, "没有替换") {
		t.Fatalf("Replace 文本变更后提示不对：%q", a2.Ws.saying.Text)
	}
}

// 别的窗口开着、改了还没保存的文件：替换和撤销替换都不写它的磁盘（写了那边保存时就冲突），说清是哪个、为什么。
func TestReplaceUnsavedElsewhere(t *testing.T) {
	repo := testutil.NewRepo(t, "shared")
	repo.Write("held.txt", "foo\n")
	repo.Write("free.txt", "foo\n")
	repo.Commit("init")
	h := newWinHarness(t, t.TempDir())
	a := h.w.Open(testutil.Workspace(t, repo.Root), nil)
	b := h.w.Open(testutil.Workspace(t, repo.Root), a)
	h.idle()
	at := func(rel string) string { return testutil.ReadFile(t, filepath.Join(repo.Root, rel)) }
	hold := func(rel string) {
		d := b.Ed().OpenFile(b.Ws.Repos[0], rel, true)
		h.wait("读好", func() bool { return d.Buf != nil && !d.Loading })
		d.Buf.Edit(text.Edit{Text: "没存的 "})
	}
	hold("held.txt")

	s := &a.Ws.Search.SearchState
	searchFor(t, a, h.wait, search.Query{Text: "foo"})
	s.Replace = "bar"
	a.Search().ReplaceMatches([]int{0, 1})
	waitReplace(h.wait, a)
	if at("held.txt") != "foo\n" || at("free.txt") != "bar\n" {
		t.Fatalf("别的窗口没存的 %q（不该写），没开着的 %q", at("held.txt"), at("free.txt"))
	}
	if al := a.Win().Alerting(); al == nil || !strings.Contains(al.Msg, "held.txt") || !strings.Contains(al.Msg, "在编辑器里改了还没保存") {
		t.Fatalf("没说为什么没替换：%+v", al)
	}

	hold("free.txt")
	a.Search().undoReplace(s.lastUndo())
	if at("free.txt") != "bar\n" {
		t.Fatalf("撤销写了别的窗口没存的文件：%q", at("free.txt"))
	}
}
