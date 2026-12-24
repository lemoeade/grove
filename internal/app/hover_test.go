package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 悬停提示（三个仓库）：同文件的、别的仓库的都给声明、注释和位置；`util.Parse` 按限定词挑；
// 同名的有几处写"还有几处"；停在声明本身、找不到的不给；没存的改动也算；设置关了不给。
func TestHoverAt(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n\tutil.Parse()\n\tCombine(1, \"x\")\n\tShared()\n\tnowhere()\n}\n\n"+
		"/* helper 帮忙。 */\nfunc helper() {}\n")
	alpha.Write("util/parse.go", "package util\n\n// Parse 解析 util 的。\nfunc Parse() {}\n")
	alpha.Commit("go")
	beta.Write("other/parse.go", "package other\n\n// Parse 是 other 的。\nfunc Parse() {}\n")
	beta.Write("combine.go", "package beta\n\n// Combine 把两样合起来。\n// 第二行。\nfunc Combine(a int,\n\tb string) error {\n\treturn nil\n}\n")
	beta.Write("shared.go", "package beta\n\nfunc Shared() {}\n")
	beta.Commit("go")
	gamma.Write("shared.go", "package gamma\n\nfunc Shared() {}\n")
	gamma.Commit("go")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	at := func(line, col int) int { return d.Buf.Offset(text.Pos{Line: line, Col: col}) }

	// 第一次悬停时索引还没建：先不给，建好了再停就有
	var h *langclient.Hover
	wait("建索引", func() bool { h = a.LSP().HoverAt(d, at(5, 3)); return h != nil && !a.LSP().Activity().Indexing })

	if h.Code != "func Combine(a int,\n\tb string) error" || h.Doc.Text != "Combine 把两样合起来。\n第二行。" ||
		h.Loc != "beta/combine.go:5" || h.More != 0 {
		t.Errorf("Combine：%+v", h)
	}
	if s, e := h.Start, h.End; d.Buf.Slice(s, e) != "Combine" {
		t.Errorf("范围：%q", d.Buf.Slice(s, e))
	}
	if h := a.LSP().HoverAt(d, at(3, 1)); h == nil || h.Code != "func helper()" || h.Doc.Text != "helper 帮忙。" || h.Loc != "alpha/main.go:12" {
		t.Errorf("helper：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(4, 8)); h == nil || h.Loc != "alpha/util/parse.go:4" || h.Doc.Text != "Parse 解析 util 的。" {
		t.Errorf("util.Parse：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(6, 2)); h == nil || h.More != 1 || !slices.Contains([]string{"beta/shared.go:3", "gamma/shared.go:3"}, h.Loc) {
		t.Errorf("Shared：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(11, 7)); h != nil {
		t.Errorf("在声明上不该给：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(7, 3)); h != nil {
		t.Errorf("找不到的不该给：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(2, 0)); h != nil {
		t.Errorf("关键字 func 不该给：%+v", h)
	}

	// 点位置打开那一处
	h = a.LSP().HoverAt(d, at(5, 3))
	a.LSP().OpenHoverSite(h)
	if c := a.Ed().CurrentDoc(); c.Root != beta.Root || c.Rel != "combine.go" {
		t.Fatalf("打开了 %s/%s", c.Root, c.Rel)
	}
	if a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true) != d {
		t.Fatal("回 main.go 开了新标签")
	}

	// 没存的改动也算（开着的文件读缓冲区）
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\n// nowhere 新加的。\nfunc nowhere(x int) {\n}\n"})
	if h := a.LSP().HoverAt(d, at(7, 3)); h == nil || h.Code != "func nowhere(x int)" || h.Doc.Text != "nowhere 新加的。" {
		t.Errorf("没存的 nowhere：%+v", h)
	}

	a.W.Shared.Settings.NoHoverDef = true
	if h := a.LSP().HoverAt(d, at(5, 3)); h != nil {
		t.Errorf("设置关了还给：%+v", h)
	}
}

// 查找引用（三个仓库）：整词、区分大小写、只搜同一种语言的文件，所有仓库的都在结果里；侧栏翻到搜索页，写着是按名字搜的、标出定义，
// 不进最近搜索。
func TestFindReferences(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	alpha.Commit("go")
	beta.Write("use.go", "package beta\n\nvar _ = helper\nvar _ = helperX\nvar _ = Helper\n")
	beta.Write("notes.md", "helper 在文档里\n")
	beta.Commit("go")
	gamma.Write("web/app.ts", "helper()\n")
	gamma.Write("web/lib.tsx", "export const helper = 1\n")
	gamma.Commit("ts")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })

	a.LSP().FindReferences(d, d.Buf.Offset(text.Pos{Line: 3, Col: 2}))
	q := a.Ws.Search.places.found.Query
	if q.Text != "helper" || !q.WholeWord || !q.CaseSensitive || q.Include != "*.go" || a.W.Lay.SidebarMode != "search" {
		t.Fatalf("查询：%+v，侧栏 %q", q, a.W.Lay.SidebarMode)
	}
	wait("搜索", func() bool { return a.Ws.Search.places.found.Done && !a.Ws.Search.places.found.Running })
	var got []string
	for _, m := range a.Ws.Search.places.found.Res.Matches {
		got = append(got, m.Repo+"/"+m.Path)
	}
	if !slices.Equal(got, []string{"alpha/main.go", "alpha/main.go", "beta/use.go"}) {
		t.Errorf("结果：%q", got)
	}

	if sum, _ := a.Search().Places().SearchSummary(); a.Search().PlacesTitle() != "helper 的引用" || !strings.HasSuffix(sum, " · 按名字搜的") {
		t.Errorf("标题 %q，下面写着 %q", a.Search().PlacesTitle(), sum)
	}
	wait("标出定义", func() bool { return a.Search().Places().IsDecl(1) })
	if a.Search().Places().IsDecl(0) || a.Search().Places().IsDecl(2) {
		t.Error("用的那几处标成了定义")
	}
	if len(a.W.Shared.SearchHistory) != 0 {
		t.Errorf("进了最近搜索：%+v", a.W.Shared.SearchHistory)
	}

	// TypeScript：js 那一家的扩展名都搜
	ts := a.Ed().OpenFile(a.RepoFor(gamma.Root), "web/app.ts", true)
	wait("读好 app.ts", func() bool { return ts.Buf != nil && !ts.Loading })
	a.Exec("editor.findReferences")
	if !strings.Contains(a.Ws.Search.places.found.Query.Include, "*.tsx") {
		t.Errorf("ts 的包含：%q", a.Ws.Search.places.found.Query.Include)
	}
	wait("搜索", func() bool { return a.Ws.Search.places.found.Done && !a.Ws.Search.places.found.Running })
	if n := len(a.Ws.Search.places.found.Res.Matches); n != 2 {
		t.Errorf("ts 应找到 2 处，%d", n)
	}

	// 不在名字上
	ts.Select(ts.Buf.Len(), ts.Buf.Len())
	a.LSP().FindReferences(ts, ts.Buf.Len())
	if a.Ws.saying.Text == "" {
		t.Error("不在名字上该提示")
	}
}

// 工作区只有一个仓库：悬停和跳到定义的列表里，位置只写路径。
func TestPlacesInOneRepo(t *testing.T) {
	r := testutil.NewRepo(t, "one")
	r.Write("main.go", "package main\n\nfunc main() {\n\tParse()\n}\n")
	r.Write("util/parse.go", "package util\n\nfunc Parse() {}\n")
	r.Commit("go")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	var h *langclient.Hover
	wait("建索引", func() bool { h = a.LSP().HoverAt(d, d.Buf.Offset(text.Pos{Line: 3, Col: 2})); return h != nil })
	if h.Loc != "util/parse.go:3" {
		t.Errorf("悬停：%q", h.Loc)
	}
	a.Palette().OpenPalette("#Parse")
	a.Palette().UpdatePalette()
	if p := a.Ws.Palette; len(p.Items) != 1 || p.Items[0].Loc != "util/parse.go:3" {
		t.Errorf("工作区符号：%+v", p.Items)
	}
}

// 加了第二个仓库、又移除：编辑器区的终端标签、终端输出标签的名字跟着写上、去掉仓库。
func TestTermTitlesFollowRepos(t *testing.T) {
	repos := [2]*testutil.Repo{testutil.NewRepo(t, "web"), testutil.NewRepo(t, "api")}
	for _, r := range repos {
		r.Write("a", "1")
		r.Commit("x")
	}
	a, r, _ := dailyApp(t, repos[0])
	tab := a.Term().TermTabs(r)[0]
	a.Term().MoveTermToEditor(r, tab)
	d := a.Ed().CurrentDoc()
	out := docs.NewTermText(r.Root, tab.Active.ID, a.Term().textTitle(r, tab))
	a.Ed().addDoc(out, true)
	check := func(when, want string) {
		t.Helper()
		if d.Title != want || out.Title != want {
			t.Errorf("%s：终端标签 %q，输出标签 %q，都应是 %q", when, d.Title, out.Title, want)
		}
	}
	check("一个仓库", "终端")
	if err := a.Repos().AddRepoDir(repos[1].Root); err != nil {
		t.Fatal(err)
	}
	check("加了一个", "终端 · web")
	a.Repos().RemoveRepo(a.Ws.Repos[1])
	check("移除了", "终端")
}
