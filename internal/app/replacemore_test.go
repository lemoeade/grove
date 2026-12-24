package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
)

// 替换的几样：保留大小写、一次次撤销、写盘前记本地历史、提示就地换、换完列出换过的文件。都在临时仓库上。

// 保留大小写：预览、逐处、全部替换（写盘的和编辑器里的）都按原来那处的大小写；记住开关。
func TestReplaceKeepCase(t *testing.T) {
	r := testutil.NewRepo(t, "p")
	r.Write("a.txt", "foo Foo FOO\n")
	r.Write("b.txt", "Foo fooBar\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	b := a.Ed().OpenFile(a.Ws.Current(), "b.txt", true)
	wait("读文件", func() bool { return b.Buf != nil })
	s, m := &a.Ws.Search.SearchState, a.Search()
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "new name"
	if m.KeepCase() || m.Preview(matchAt(t, s, "a.txt", 1, 4)) != "new name" {
		t.Fatalf("默认开着？%v %q", m.KeepCase(), m.Preview(1))
	}
	m.SetKeepCase(true)
	if !m.KeepCase() || !a.W.Shared.KeepCase {
		t.Error("开关没记住")
	}
	for i, want := range []string{"new name", "New name", "NEW NAME"} {
		if got := m.Preview(matchAt(t, s, "a.txt", 1, i*4)); got != want {
			t.Errorf("第 %d 处预览 %q，要 %q", i+1, got, want)
		}
	}
	m.ReplaceMatches([]int{matchAt(t, s, "a.txt", 1, 8)})
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(r.Root, "a.txt")); got != "foo Foo NEW NAME\n" {
		t.Fatalf("换一处 %q", got)
	}
	s.Replace = "bar"
	m.ReplaceAll()
	confirm(t, a, wait, "把 4 处换成 “bar”？")
	if got := testutil.ReadFile(t, filepath.Join(r.Root, "a.txt")); got != "bar Bar NEW NAME\n" {
		t.Errorf("写盘的 %q", got)
	}
	if b.Buf.String() != "Bar barBar\n" {
		t.Errorf("编辑器里的 %q", b.Buf.String())
	}

	// 问着的时候拨了开关：不是问的那个样子了，不换
	r.Write("c.txt", "FOO\n")
	searchFor(t, a, wait, search.Query{Text: "foo"})
	m.ReplaceAll()
	fn := a.Win().Confirming().Fn
	a.Win().Cancel()
	m.SetKeepCase(false)
	fn()
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(r.Root, "c.txt")); got != "FOO\n" {
		t.Errorf("开关变了还换了：%q", got)
	}
}

// 一次次替换摞着：从最近的往前一次次撤；提示上的"撤销"直接撤、不问，过了时的（又换了一次）不撤；
// 直接写盘的文件换之前、换之后、撤销之后都记进本地历史。
func TestUndoReplaceStack(t *testing.T) {
	r := testutil.NewRepo(t, "p")
	r.Write("a.txt", "one two\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	s, m := &a.Ws.Search.SearchState, a.Search()
	abs := filepath.Join(r.Root, "a.txt")
	read := func() string { return testutil.ReadFile(t, abs) }
	swap := func(from, to string) func() {
		t.Helper()
		searchFor(t, a, wait, search.Query{Text: from})
		s.Replace = to
		m.ReplaceAll()
		confirm(t, a, wait, "把 1 处换成 “"+to+"”？")
		if a.Ws.saying.Action != "撤销" || a.Ws.saying.Topic != replaceTopic {
			t.Fatalf("换完的提示 %+v", a.Ws.saying)
		}
		return a.Ws.saying.Run
	}
	first := swap("one", "1")
	second := swap("two", "2")
	if read() != "1 2\n" || len(s.undos) != 2 || !strings.Contains(s.UndoReplaceTip(), "“two” → “2”") {
		t.Fatalf("换了两次 %q，摞着 %d，提示 %q", read(), len(s.undos), s.UndoReplaceTip())
	}
	first() // 早一次的提示还留着：不撤
	if read() != "1 2\n" || a.Ws.saying.Text != "在这之后又替换或重构了一次，没有撤销" {
		t.Fatalf("撤了早一次的：%q %q", read(), a.Ws.saying.Text)
	}
	second()
	if a.Win().Confirming() != nil || read() != "1 two\n" {
		t.Fatalf("提示上的撤销：问了 %v %q", a.Win().Confirming() != nil, read())
	}
	second() // 再点一下：撤过了
	if read() != "1 two\n" {
		t.Fatalf("撤了两次 %q", read())
	}
	m.UndoReplace()
	confirm(t, a, wait, "撤销上次替换？")
	if read() != "one two\n" || s.CanUndoReplace() {
		t.Fatalf("撤完 %q，还能撤 %v", read(), s.CanUndoReplace())
	}

	// 同一批（10 s 内）的合成一条：最前面是换之前的，最后是现在的
	whys, texts := localWhys(t, a, abs)
	if len(texts) < 2 || texts[0] != "one two\n" || texts[len(texts)-1] != "one two\n" || !slices.Contains(whys, history.WhyReplace) {
		t.Errorf("本地历史 %q %q", whys, texts)
	}
}

// 能撤销的原文件合计有上限：超了从最早的一次丢起，后面的还能撤。
func TestUndoReplaceStackSize(t *testing.T) {
	s := new(SearchState)
	step := func(name string, n int) *replaceUndo {
		return &replaceUndo{what: replaceWhat{query: name}, files: []undoFile{{rel: name, before: make([]byte, n)}}}
	}
	names := func() string {
		var out []string
		for _, u := range s.undos {
			out = append(out, u.what.query)
		}
		return strings.Join(out, " ")
	}
	for i, c := range []struct {
		n    int
		want string
	}{{8 << 20, "0"}, {8 << 20, "0 1"}, {8 << 20, "1 2"}, {1, "1 2 3"}, {MaxUndoReplace, "4"}, {1, "5"}} {
		if u, big := s.remember(step(fmt.Sprint(i), c.n)); u == nil || big || names() != c.want {
			t.Errorf("第 %d 次：留着 %q，要 %q", i, names(), c.want)
		}
	}
	if u, big := s.remember(&replaceUndo{open: 2}); u != nil || big || names() != "5" {
		t.Errorf("只改了编辑器里的也算一次：%q", names())
	}
	if u, big := s.remember(step("大", MaxUndoReplace+1)); u != nil || !big || names() != "" {
		t.Errorf("太大的：%q %v", names(), big)
	}
}

// 换完结果空了：列出换过的文件（几处、点开是 Diff），一次次累加；撤销的去掉；换个词搜就没了。
func TestReplaceChanged(t *testing.T) {
	_, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	clean := a.Ed().OpenFile(a.Ws.Repos[0], "clean.go", true)
	wait("读文件", func() bool { return clean.Buf != nil })
	s, m := &a.Ws.Search.SearchState, a.Search()
	list := func() string {
		var out []string
		for _, f := range s.Changed() {
			out = append(out, fmt.Sprintf("%s/%s×%d", f.Repo.Name, f.Rel, f.N))
		}
		return strings.Join(out, " ")
	}
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bar"
	m.ReplaceFile(matchAt(t, s, "disk.txt", 1, 2))
	waitReplace(wait, a)
	if s.ShowsChanged() || list() != "one/disk.txt×2" {
		t.Fatalf("还有结果就列了 %v：%q", s.ShowsChanged(), list())
	}
	m.ReplaceAll()
	confirm(t, a, wait, "把 5 处换成 “bar”？")
	if !s.ShowsChanged() || list() != "one/disk.txt×2 one/clean.go×2 one/dirty.go×2 two/t.txt×1" || !s.UndoesChanged() {
		t.Fatalf("换完 %v：%q", s.ShowsChanged(), list())
	}
	if got, _ := m.SearchSummary(); got != "换了 7 处，4 个文件" {
		t.Errorf("摘要 %q", got)
	}

	one := a.Ws.Repos[0]
	wait("看到改动", func() bool { _, ok := one.ChangeOf("disk.txt"); return ok && idle(one)() })
	m.OpenChanged(s.Changed()[0])
	if d := a.Ed().CurrentDoc(); d.Rel != "disk.txt" || !d.IsChangeDiff() {
		t.Errorf("点开的是 %s（Diff %v）", d.Rel, d.IsChangeDiff())
	}

	// 撤销最近的一次：去掉它写盘的，编辑器里的留着；搜到的又回来了，就不列了
	m.undoReplace(s.lastUndo())
	if list() != "one/disk.txt×2 one/clean.go×2" || s.ShowsChanged() {
		t.Errorf("撤销后 %q，列着 %v", list(), s.ShowsChanged())
	}
	searchFor(t, a, wait, search.Query{Text: "没有的"})
	if s.ShowsChanged() || list() != "" {
		t.Errorf("换了词还列着 %q", list())
	}
}
