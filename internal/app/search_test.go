package app

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
)

// searchRepos 建两个临时仓库：one 里 a.go 有三处 needle（第 2、4 行和第 30 行），b.md 一处；two 里 c.txt 一处。
func searchRepos(t *testing.T) (one, two *testutil.Repo, ws string) {
	one = testutil.NewRepo(t, "one")
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = "filler"
	}
	lines[1], lines[3], lines[29] = "x := needle", "\tneedle()", "// Needle at 30"
	one.Write("a.go", strings.Join(lines, "\n")+"\n")
	one.Write("docs/b.md", "# 说明\n用 needle 找\n")
	one.Commit("初始")
	two = testutil.NewRepo(t, "two")
	two.Write("c.txt", "needle in two\n")
	two.Commit("初始")
	return one, two, testutil.Workspace(t, one.Root, two.Root)
}

func TestSearchFlow(t *testing.T) {
	one, two, ws := searchRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState

	// 敲字：停 150 ms 才搜，中间再敲只搜最后一次
	s.Query.Text = "nee"
	a.Search().SearchChanged()
	start := time.Now()
	s.Query.Text = "needle"
	a.Search().SearchChanged()
	if s.Running || s.Done {
		t.Fatalf("还在等敲字停下就开始搜了")
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
	if time.Since(start) < SearchDebounce {
		t.Errorf("没等 %v 就搜了", SearchDebounce)
	}
	if n := len(s.Res.Matches); n != 5 || s.Res.Files != 3 || s.Res.Truncated {
		t.Fatalf("结果 %d 处 %d 个文件 %+v", n, s.Res.Files, s.Res.Matches)
	}
	if text, failed := a.Search().SearchSummary(); failed || text != "5 处，3 个文件" {
		t.Errorf("摘要 %q %v", text, failed)
	}
	// 行：文件行后面跟着它的每一处，仓库按列表顺序、文件按路径
	var got []string
	for _, r := range s.Rows {
		m := s.Res.Matches[r.Match]
		if r.File {
			got = append(got, m.Repo+"/"+m.Path+"×"+strconv.Itoa(r.Count))
		} else {
			got = append(got, strconv.Itoa(m.Line+1))
		}
	}
	if want := "one/a.go×3 2 4 30 one/docs/b.md×1 2 two/c.txt×1 1"; strings.Join(got, " ") != want {
		t.Fatalf("行 %q，想要 %q", strings.Join(got, " "), want)
	}

	// 点第 4 行那一处：预览标签打开 a.go，读完后选中那个 needle
	s.pickRow(2)
	a.Search().OnSearchRow(true, false)
	d := a.Ed().CurrentDoc()
	if d == nil || d.Rel != "a.go" || d.Pinned {
		t.Fatalf("没在预览标签里打开 a.go: %+v", d)
	}
	wait("读 a.go", func() bool { return d.Buf != nil })
	if p, _ := d.Cursor(); p.Line != 3 || d.SelectedText() != "needle" {
		t.Fatalf("光标 %+v 选中 %q", p, d.SelectedText())
	}
	// 同一个文件里再跳到第 30 行，‹ 回到第 4 行，› 又到第 30 行
	s.pickRow(3)
	a.Search().OnSearchRow(true, false)
	if p, _ := d.Cursor(); p.Line != 29 || d.SelectedText() != "Needle" {
		t.Fatalf("跳到第 30 行后光标 %+v 选中 %q", p, d.SelectedText())
	}
	if !a.Ed().CanBack() {
		t.Fatal("同一个文件里跳了一次，应该能后退")
	}
	a.Ed().Back()
	if p, _ := d.Cursor(); a.Ed().CurrentDoc() != d || p.Line != 3 {
		t.Fatalf("后退后在 %+v 第 %d 行", a.Ed().CurrentDoc(), p.Line+1)
	}
	a.Ed().Forward()
	if p, _ := d.Cursor(); p.Line != 29 {
		t.Fatalf("前进后在第 %d 行", p.Line+1)
	}

	// 另一个仓库的结果：回车固定标签，‹ 回到 a.go 第 30 行
	s.pickRow(len(s.Rows) - 1)
	a.Search().OnSearchRow(false, true)
	c := a.Ed().CurrentDoc()
	if c == nil || c.Root != two.Root || c.Rel != "c.txt" || !c.Pinned {
		t.Fatalf("没固定打开 two/c.txt: %+v", c)
	}
	wait("读 c.txt", func() bool { return c.Buf != nil })
	if p, _ := c.Cursor(); p.Line != 0 || c.SelectedText() != "needle" {
		t.Fatalf("c.txt 光标 %+v 选中 %q", p, c.SelectedText())
	}
	a.Ed().Back()
	if p, _ := d.Cursor(); a.Ed().CurrentDoc() != d || p.Line != 29 {
		t.Fatalf("后退应回到 a.go 第 30 行：%v 第 %d 行", a.Ed().CurrentDoc().Title, p.Line+1)
	}

	// 方向键走到文件行什么都不做；点文件行收起它，选中留在它上面
	s.pickRow(0)
	a.Search().OnSearchRow(false, false)
	if !s.Rows[0].Open || len(s.Rows) != 8 {
		t.Fatalf("键盘走到文件行不该收起")
	}
	s.pickRow(2)
	a.Search().ToggleSearchFile(2)
	if len(s.Rows) != 5 || s.Rows[0].Open || s.SelRow() != 0 {
		t.Fatalf("收起 a.go 后 %d 行 open=%v sel=%d", len(s.Rows), s.Rows[0].Open, s.SelRow())
	}
	a.Search().OnSearchRow(true, false)
	if len(s.Rows) != 8 || !s.Rows[0].Open {
		t.Fatalf("再点一次应展开")
	}

	// 区分大小写：只剩小写的四处；正则写错了显示错误
	s.Query.CaseSensitive = true
	a.Search().SearchNow()
	wait("区分大小写", func() bool { return s.Done && !s.Running })
	if len(s.Res.Matches) != 4 {
		t.Errorf("区分大小写 %d 处", len(s.Res.Matches))
	}
	s.Query.Regexp, s.Query.Text = true, "needle("
	a.Search().SearchNow()
	wait("错的正则", func() bool { return s.Done && !s.Running })
	if text, failed := a.Search().SearchSummary(); !failed || !strings.Contains(text, "正则写错了") {
		t.Errorf("错的正则：%q %v", text, failed)
	}
	// 包含 / 排除
	s.Query = docsOnly()
	a.Search().SearchNow()
	wait("只搜 md", func() bool { return s.Done && !s.Running })
	if len(s.Res.Matches) != 1 || s.Res.Matches[0].Path != "docs/b.md" {
		t.Errorf("只搜 *.md：%+v", s.Res.Matches)
	}

	// 清空：结果没了，正在等的也不搜了
	s.Query.Text = "needle"
	a.Search().SearchChanged()
	s.Query.Text = ""
	a.Search().SearchChanged()
	if s.Done || s.Running || len(s.Rows) != 0 {
		t.Fatalf("清空后还有结果")
	}
	time.Sleep(2 * SearchDebounce)
	wait("过期的定时器", func() bool { return true })
	if s.Done || s.Running {
		t.Fatalf("清空后过期的定时器又搜了")
	}

	// 仓库移出列表后，旧结果点不开，给一句提示
	s.Query = search.Query{Text: "needle"}
	a.Search().SearchNow()
	wait("再搜", func() bool { return s.Done && !s.Running })
	a.Ws.Repos = a.Ws.Repos[:1]
	a.Search().OpenSearchMatch(len(s.Res.Matches)-1, false)
	if !strings.Contains(a.Ws.saying.Text, "two 已经不在列表里了") {
		t.Errorf("toast %q", a.Ws.saying.Text)
	}
	_ = one
}

func docsOnly() search.Query { return search.Query{Text: "needle", Include: "*.md"} }

// 新的一次搜索开始时取消上一次：慢的旧结果回来也不会盖掉新的。
func TestSearchCancelsPrevious(t *testing.T) {
	_, _, ws := searchRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	s.Query.Text = "filler"
	a.Search().SearchNow()
	first := s.cancel
	s.Query.Text = "needle"
	a.Search().SearchNow()
	if first == nil || s.cancel == nil {
		t.Fatal("没有取消函数")
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
	wait("旧的回调", func() bool { return true })
	if len(s.Res.Matches) != 5 || s.Res.Matches[0].Preview == "filler" {
		t.Fatalf("结果是旧查询的：%d 处", len(s.Res.Matches))
	}
}

// ⇧⌘F 打开搜索页、焦点给搜索框；编辑器里选着一行内的文字就拿它来搜。
func TestShowSearchSeedsSelection(t *testing.T) {
	one, _, ws := searchRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.RepoFor(one.Root)
	d := a.Ed().OpenAt(r, "a.go", docs.Jump{Line: 1, Col: 5, Len: 6}, true)
	wait("读 a.go", func() bool { return d.Buf != nil })
	a.Exec("view.search")
	if a.W.Lay.SidebarMode != "search" || !a.Win().WantsFocus(FocusSearch) || a.Ws.Search.Query.Text != "needle" || !a.Ws.Search.Running {
		t.Fatalf("⇧⌘F：mode=%q focus=%v 查询 %q running=%v", a.W.Lay.SidebarMode, a.Win().WantsFocus(FocusSearch), a.Ws.Search.Query.Text, a.Ws.Search.Running)
	}
	wait("搜索", func() bool { return a.Ws.Search.Done && !a.Ws.Search.Running })
	// 选着跨行的文字不拿来搜
	a.Ws.Search.Query.Text = "keep"
	d.Select(0, d.Buf.Len())
	a.Exec("view.search")
	if a.Ws.Search.Query.Text != "keep" {
		t.Errorf("跨行的选择也拿来搜了：%q", a.Ws.Search.Query.Text)
	}
}

// 选着的就是搜到的一处（点结果跳过来的）：⇧⌘F 只把键盘给搜索框，词、结果、去掉的都不动；选着别的字才换。
func TestShowSearchKeepsHit(t *testing.T) {
	r := testutil.NewRepo(t, "one")
	r.Write("a.txt", "Foo1 x\nfoo2 foo3\n")
	r.Commit("1")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	searchFor(t, a, wait, search.Query{Text: `foo\d`, Regexp: true})
	a.Search().DismissLine(0)
	n := s.Searches()
	for _, at := range [][2]int{{7, 11}, {0, 4}} { // 正则配到的；大小写不一样、已经去掉的一处
		d.Select(at[0], at[1])
		a.Exec("view.search")
		if s.Query.Text != `foo\d` || s.Searches() != n || s.Running || s.Dismissed() != 1 || !a.Win().WantsFocus(FocusSearch) {
			t.Fatalf("选着 %q 按 ⇧⌘F：%+v，去掉 %d", d.SelectedText(), s.Query, s.Dismissed())
		}
	}
	d.Select(7, 10)
	a.Exec("view.search")
	if s.Query.Text != "foo" || !s.Running {
		t.Fatalf("选着别的字：%+v", s.Query)
	}
	wait("搜索", func() bool { return s.Done && !s.Running })
}

// 开着正则时 ⇧⌘F 拿来的字先转义：搜的是选着的那几个字，不是把它们当正则。没开的原样。
func TestShowSearchEscapesSelection(t *testing.T) {
	r := testutil.NewRepo(t, "one")
	r.Write("a.txt", "f(a.b)[0]\nfxa.b0\nf(a.b)[0]\n")
	r.Commit("1")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	q := &a.Ws.Search.Query
	seed := func(regexp bool, from, to int, want string, hits int) {
		t.Helper()
		q.Text, q.Regexp = "", regexp
		d.Select(from, to)
		a.Exec("view.search")
		if q.Text != want {
			t.Fatalf("正则 %v：框里是 %q，要 %q", regexp, q.Text, want)
		}
		wait("搜索", func() bool { return a.Ws.Search.Done && !a.Ws.Search.Running })
		if n := len(a.Ws.Search.Res.Matches); n != hits || a.Ws.Search.Res.Err != nil {
			t.Errorf("正则 %v：找到 %d 处（%v），要 %d", regexp, n, a.Ws.Search.Res.Err, hits)
		}
		a.Exec("view.search") // 再按一次不变（不会越转越多）
		if q.Text != want {
			t.Errorf("正则 %v：再按一次成了 %q", regexp, q.Text)
		}
	}
	seed(false, 0, 9, "f(a.b)[0]", 2)
	seed(true, 0, 9, `f\(a\.b\)\[0\]`, 2)
	seed(true, 1, 2, `\(`, 2) // 单独一个括号不转义就是写错的正则

	// 选着的正好是框里的正则（从结果跳过来的）：不动它
	q.Text = "a.b"
	d.Select(2, 5)
	a.Exec("view.search")
	if q.Text != "a.b" {
		t.Errorf("框里的正则被换成了 %q", q.Text)
	}
}

// TestSearchSummaryCounts 验证 SearchSummary / Count / Dismissed 缓存与变更一致，且 close 停掉 followTimer。
func TestSearchSummaryCounts(t *testing.T) {
	a := Blank()
	s := &a.Ws.Search.SearchState
	ms := []search.Match{
		{Repo: "one", Root: "/r", Path: "a.go", Line: 1, Col: 0, Len: 3},
		{Repo: "one", Root: "/r", Path: "a.go", Line: 2, Col: 0, Len: 3},
		{Repo: "one", Root: "/r", Path: "b.go", Line: 1, Col: 0, Len: 3},
	}
	s.show(search.Result{Matches: ms, Files: 2}, search.Query{Text: "foo"})

	if n, f := s.Count(); n != 3 || f != 2 || s.Dismissed() != 0 {
		t.Fatalf("初始统计不对：n=%d f=%d dis=%d", n, f, s.Dismissed())
	}
	if sum, failed := a.Search().SearchSummary(); failed || !strings.HasPrefix(sum, "3 处，2 个文件") {
		t.Fatalf("SearchSummary = %q failed=%v", sum, failed)
	}

	a.Search().DismissLine(0)
	if n, f := s.Count(); n != 2 || f != 2 || s.Dismissed() != 1 {
		t.Fatalf("排除 1 处后：n=%d f=%d dis=%d", n, f, s.Dismissed())
	}
	a.Search().DismissFile(2)
	if n, f := s.Count(); n != 1 || f != 1 || s.Dismissed() != 2 {
		t.Fatalf("排除文件后：n=%d f=%d dis=%d", n, f, s.Dismissed())
	}

	// close 应停掉 followTimer 并调用 replaceCancel
	canceled := false
	s.followTimer = time.AfterFunc(time.Hour, func() {})
	s.replaceCancel = func() { canceled = true }
	s.close()
	if s.followTimer != nil || !canceled || s.replaceCancel != nil {
		t.Fatalf("close 未清理 followTimer/replaceCancel：timer=%v canceled=%v", s.followTimer, canceled)
	}
}
