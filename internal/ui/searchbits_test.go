package ui

import (
	"path/filepath"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 搜索小功能的界面：替换框和行上的按钮、最近搜索、"在此搜索"和范围胶囊。都在临时仓库上测。

// replaceRepo 建一个仓库 demo：a.txt 三处 foo，docs/b.md 一处。
func replaceRepo(t *testing.T) (*testutil.Repo, string) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "foo one\nfoo two\nfoo three\n")
	r.Write("docs/b.md", "# foo b\n")
	r.Commit("初始")
	return r, testutil.Workspace(t, r.Root)
}

// ⇧⌘H 打开替换框：结果里有换成什么，行上的按钮逐处 / 逐个文件替换、排除，⌘↩ / ⌫，全部替换先问。
func TestReplaceRow(t *testing.T) {
	repo, ws := replaceRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	// 等搜完、结果里有 n 处 q（输入后要等去抖的定时器，Done 可能还是上一次的）
	searched := func(q string, n int) {
		t.Helper()
		wait("搜 "+q, func() bool {
			ms := uitest.SearchResult(a).Matches
			return uitest.SearchDone(a) && uitest.SearchResult(a).Err == nil && len(ms) == n && strings.Contains(ms[0].Preview, q)
		})
		tt.Frame()
	}

	tt.Key(wui.Cmd|wui.Shift, wui.KeyH)
	tt.Frame()
	if uitest.SidebarMode(a) != workspace.ModeSearch || !uitest.Replacing(a) || !tt.Focused("搜索文字") {
		t.Fatalf("⇧⌘H：mode=%q replacing=%v，搜索框没有焦点", uitest.SidebarMode(a), uitest.Replacing(a))
	}
	mustText(t, tt, "全部替换（0 处）")
	tt.Type("foo")
	searched("foo", 4)
	mustClickRow(t, tt, "替换为")
	tt.Type("bar")
	tt.Frame()
	mustText(t, tt, "全部替换（4 处）")
	if a.Search().Preview(0) != "bar" {
		t.Errorf("预览 %q", a.Search().Preview(0))
	}
	accessCheck(t, tt, "搜索并替换")

	// 指针在一处上：替换这一处 / 排除
	hoverOn(t, tt, "结果 a.txt:1:1")
	mustClickRow(t, tt, "替换这一处")
	wait("替换这一处写完", uitest.Replaced(a))
	tt.Frame()
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, "a.txt")); got != "bar one\nfoo two\nfoo three\n" {
		t.Fatalf("替换这一处：%q", got)
	}
	if tt.HasText("结果 a.txt:1:1") || !tt.HasText("替换了 1 处，1 个文件") {
		t.Fatalf("换掉的那处还在，或没有提示；texts=%q", tt.Texts())
	}
	hoverOn(t, tt, "结果 a.txt:2:1")
	mustClickRow(t, tt, "排除")
	mustText(t, tt, "全部替换（2 处）")

	// 键盘：点一处（开了预览标签、焦点在列表上），⌘↩ 换它，开着的标签跟着变；⌫ 排除
	mustClickRow(t, tt, "结果 a.txt:3:1")
	d := a.Ed().CurrentDoc()
	wait("读 a.txt", func() bool { return d != nil && uitest.Buf(d) != nil })
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyEnter)
	tt.Frame()
	if uitest.Text(d) != "bar one\nfoo two\nbar three\n" || d.Modified() || testutil.ReadFile(t, filepath.Join(repo.Root, "a.txt")) != uitest.Text(d) {
		t.Fatalf("⌘↩：缓冲区 %q modified=%v", uitest.Text(d), d.Modified())
	}
	mustText(t, tt, "全部替换（1 处）")

	// 全部替换：先问，取消不换；点了换完、Git 栏有 M
	mustClickRow(t, tt, "全部替换（1 处）")
	if a.Win().Confirming() == nil || !tt.HasText("把 1 处换成 “bar”？") {
		t.Fatalf("没先问；texts=%q", tt.Texts())
	}
	mustClickRow(t, tt, "取消")
	if testutil.ReadFile(t, filepath.Join(repo.Root, "docs", "b.md")) != "# foo b\n" {
		t.Fatal("取消了还换")
	}
	tt.Key(0, wui.KeyUp) // 列表还有焦点：选回 b.md 那一处
	tt.Frame()
	mustClickRow(t, tt, "替换为")
	tt.Key(0, wui.KeyEnter) // 替换框里回车也是全部替换（问）
	tt.Frame()
	mustClickRow(t, tt, "全部替换")
	wait("全部替换写完", uitest.Replaced(a))
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, "docs", "b.md")); got != "# bar b\n" {
		t.Fatalf("全部替换：%q", got)
	}
	if testutil.ReadFile(t, filepath.Join(repo.Root, "a.txt")) != "bar one\nfoo two\nbar three\n" {
		t.Error("排除的那处也换了")
	}
	wait("Git 状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Unstaged == 2 })

	// 收起替换框：结果里只有排除，没有替换
	mustClick(t, tt, "替换")
	if uitest.Replacing(a) {
		t.Fatal("没收起")
	}
	mustClickRow(t, tt, "搜索文字")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("bar")
	searched("bar", 3)
	hoverOn(t, tt, "结果 a.txt:1:1")
	if _, ok := tt.Find("替换这一处"); ok {
		t.Error("收起替换框了还有替换这一处")
	}
	mustClickRow(t, tt, "排除")
	// 文件行：右键排除这个文件；⌫ 在列表上排除选中的
	mustRightClickRow(t, tt, "结果文件 docs/b.md", "排除这个文件")
	if tt.HasText("结果文件 docs/b.md") {
		t.Error("排除的文件还在")
	}
	mustClickRow(t, tt, "结果 a.txt:3:1")
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	if text, _ := a.Search().SearchSummary(); !strings.HasPrefix(text, "0 处，0 个文件（排除了 3 处）") {
		t.Errorf("摘要 %q", text)
	}
}

// 最近搜索：搜索框空着时列出来，点一条拿它来搜，× 去掉一条，清除全清；搜索框里 ↑ 翻。
func TestRecentList(t *testing.T) {
	_, ws := replaceRepo(t)
	a, tt, wait := newUI(t, ws, "")
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	mustText(t, tt, "在所有文件里搜文字") // 没有最近搜索：原来的说明
	for _, q := range []string{"foo", "one", "two"} {
		tt.Key(wui.Cmd, wui.KeyA)
		tt.Type(q)
		tt.Key(0, wui.KeyEnter)
		tt.Frame()
	}
	wait("搜索", func() bool { return uitest.SearchDone(a) })
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	mustText(t, tt, "最近搜索")
	for _, q := range []string{"two", "one", "foo"} {
		mustText(t, tt, "最近搜索 "+q)
	}
	accessCheck(t, tt, "最近搜索")

	// ↑ 翻到最近那条，再 ↑ 是上一条，↓ 回来
	tt.Key(0, wui.KeyUp)
	tt.Frame()
	if uitest.SearchQuery(a).Text != "two" {
		t.Fatalf("↑：%q", uitest.SearchQuery(a).Text)
	}
	tt.Key(0, wui.KeyUp)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	tt.Frame()
	if uitest.SearchQuery(a).Text != "" || tt.HasText("最近搜索 two") == false {
		t.Fatalf("↓ 回到空的：%q", uitest.SearchQuery(a).Text)
	}

	mustClickRow(t, tt, "最近搜索 one")
	wait("搜 one", func() bool {
		return uitest.SearchDone(a) && uitest.SearchQuery(a).Text == "one"
	})
	if uitest.Shared(a).SearchHistory[0].Text != "one" || !tt.Focused("搜索文字") {
		t.Fatalf("点了一条：%+v", uitest.Shared(a).SearchHistory)
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	hoverOn(t, tt, "最近搜索 foo")
	mustClickRow(t, tt, "从最近搜索里去掉 foo")
	if tt.HasText("最近搜索 foo") || len(uitest.Shared(a).SearchHistory) != 2 {
		t.Fatalf("去掉一条：%+v", uitest.Shared(a).SearchHistory)
	}
	mustClickRow(t, tt, "清除最近搜索")
	if len(uitest.Shared(a).SearchHistory) != 0 {
		t.Fatalf("清除：%+v", uitest.Shared(a).SearchHistory)
	}
	mustText(t, tt, "在所有文件里搜文字")
}

// TestSearchMenuStale：结果里一处的 Grove 菜单开着时结果变少（重搜、替换、撤销替换），菜单每帧用打开时的下标重建，
// 不能越界崩溃，要关掉、什么也不执行。
func TestSearchMenuStale(t *testing.T) {
	_, ws := replaceRepo(t)
	a, tt, wait := newUI(t, ws, "")
	a.Ed().ShowSidebar(workspace.ModeSearch)
	uitest.SetSearchText(a, "foo")
	a.Search().SearchNow()
	wait("搜索", func() bool {
		return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) == 4
	})
	tt.Frame()

	for _, row := range []string{"结果 docs/b.md:1:3", "结果文件 docs/b.md"} {
		if err := rightClickRow(tt, row); err != nil {
			t.Fatalf("右键 %q: %v；texts=%q", row, err, tt.Texts())
		}
		tt.Frame()
		if tt.Menu() == nil {
			t.Fatalf("右键 %q 没开菜单", row)
		}
		uitest.SetSearchText(a, "foo one") // 只剩 a.txt 的一处：b.md 那一行的下标越界
		a.Search().SearchNow()
		wait("重搜", func() bool {
			return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) == 1
		})
		tt.Frame()
		tt.Frame()
		if tt.Menu() != nil {
			t.Fatalf("%q 的结果没了，菜单还开着", row)
		}
		uitest.SetSearchText(a, "foo")
		a.Search().SearchNow()
		wait("搜回来", func() bool {
			return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) == 4
		})
		tt.Frame()
	}

	// 下标还在、指到了别处：也关
	if err := rightClickRow(tt, "结果 docs/b.md:1:3"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	uitest.SetSearchText(a, "o") // 结果多了、顺序变了：原来那个下标上是 a.txt 的另一处
	a.Search().SearchNow()
	wait("重搜", func() bool {
		return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) > 4
	})
	tt.Frame()
	if tt.Menu() != nil {
		t.Fatal("下标指到了别的一处，菜单还开着")
	}
}

// 文件树右键目录"在此搜索"、仓库"在此搜索"、结果文件"只在这个目录里搜"：范围胶囊，× 搜全部。
func TestSearchInMenu(t *testing.T) {
	_, ws := replaceRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Repos().RefreshRepo(r, app.WhyManual)
	a.Tree().EnsureFiles(r)
	wait("树里有 docs", func() bool { return !uitest.Files(r).Loading && tt.HasText("docs") })
	uitest.SetSearchText(a, "foo")

	mustRightClickRow(t, tt, "docs", "在此搜索")
	wait("搜索", func() bool { return uitest.SearchDone(a) })
	tt.Frame()
	// 胶囊认它的 ×：结果的文件行也写着 docs
	if _, chip := tt.Find("清除范围"); uitest.SidebarMode(a) != workspace.ModeSearch || uitest.SearchScope(a) == nil || !chip {
		t.Fatalf("在此搜索：mode=%q scope=%+v", uitest.SidebarMode(a), uitest.SearchScope(a))
	}
	if !tt.HasText("结果文件 docs/b.md") || tt.HasText("结果文件 a.txt") {
		t.Fatalf("范围外的也搜了；texts=%q", tt.Texts())
	}
	accessCheck(t, tt, "范围胶囊")
	mustClickRow(t, tt, "清除范围")
	wait("搜全部", func() bool {
		return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) == 4
	})
	tt.Frame()
	if _, chip := tt.Find("清除范围"); uitest.SearchScope(a) != nil || chip {
		t.Fatal("× 没去掉范围")
	}

	// 结果文件行右键：只在这个目录里搜
	mustRightClickRow(t, tt, "结果文件 docs/b.md", "只在这个目录里搜")
	wait("搜索", func() bool { return uitest.SearchDone(a) })
	if uitest.SearchScope(a) == nil || uitest.SearchScope(a).Label(uitest.Repos(a)) != "docs" || len(uitest.SearchResult(a).Matches) != 1 {
		t.Fatalf("只在这个目录里搜：%+v %d", uitest.SearchScope(a), len(uitest.SearchResult(a).Matches))
	}

	// 文件树空着的地方右键（只有一个仓库，没有仓库行）：在此搜索
	a.Ed().ShowSidebar(workspace.ModeFiles)
	tt.Frame()
	rightClickBlank(t, tt, "在此搜索")
	wait("搜索", func() bool {
		return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) == 4
	})
	if uitest.SearchScope(a) == nil || uitest.SearchScope(a).Label(uitest.Repos(a)) != "demo" {
		t.Fatalf("在此搜索：%+v", uitest.SearchScope(a))
	}
}

// 一行里有好几处是一行：右边写几处，指针放上去的按钮替换、排除的是整行；键盘在列表上时 ⌘Z 一步步放回来；全排除了给一个恢复。
func TestSearchLineRow(t *testing.T) {
	repo := testutil.NewRepo(t, "p")
	repo.Write("a.txt", "foo(foo, foo)\nfoo\n")
	repo.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	a.Ed().ShowSidebar(workspace.ModeSearch)
	uitest.SetSearchText(a, "foo")
	a.Search().SearchNow()
	wait("搜索", func() bool {
		return uitest.SearchDone(a) && !uitest.SearchRunning(a) && tt.HasText("4 处，1 个文件")
	})
	row := "结果 a.txt:1，3 处"
	mustText(t, tt, row)
	mustText(t, tt, "foo(foo, foo)")
	accessCheck(t, tt, "一行里有好几处")

	a.Search().ShowReplace()
	uitest.SetReplaceText(a, "bar")
	tt.Frame()
	mustText(t, tt, "foobar(foobar, foobar)")
	hoverOn(t, tt, row)
	mustText(t, tt, "替换这一行的 3 处")
	mustClickRow(t, tt, "排除")
	if tt.HasText(row) {
		t.Fatal("排除的那一行还在")
	}
	mustClickRow(t, tt, "结果 a.txt:2:1")
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	mustText(t, tt, "结果都排除了")
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "1 处，1 个文件（排除了 3 处）")
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()
	mustText(t, tt, row)
	a.Search().DismissFile(0)
	tt.Frame()
	mustText(t, tt, "一共 4 处")
	accessCheck(t, tt, "全排除了")
	mustClick(t, tt, "恢复")
	tt.Frame()
	mustText(t, tt, row)
	mustText(t, tt, "4 处，1 个文件")
}

// 搜索页开着时编辑器里标出搜到的几处；F4 / ⇧F4 在编辑器里一处一处走，跨文件，列表跟着选中。
func TestResultsInEditor(t *testing.T) {
	_, ws := replaceRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	uitest.SetSearchText(a, "foo")
	a.Search().ShowSearch()
	a.Search().SearchNow()
	wait("搜完", func() bool { return uitest.SearchDone(a) })
	tt.Frame()

	at := func(rel string, line, hit int) {
		t.Helper()
		wait("打开 "+rel, func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Rel(d) == rel && uitest.Buf(d) != nil
		})
		tt.Frame()
		tt.Frame()
		d := a.Ed().CurrentDoc()
		if got := uitest.Buf(d).Pos(d.Selection().Start()).Line; got != line || d.SelectedText() != "foo" {
			t.Fatalf("%s 里到了第 %d 行，选着 %q，要第 %d 行的 foo", rel, got, d.SelectedText(), line)
		}
		if got := uitest.SearchRowMatch(uitest.SearchRows(a)[uitest.SearchSel(a)]); got != hit {
			t.Errorf("列表选着第 %d 处，要第 %d 处", got, hit)
		}
	}
	mustClickRow(t, tt, "结果 a.txt:1:1")
	at("a.txt", 0, 0)
	if n := len(a.Search().Found(a.Ed().CurrentDoc())); n != 3 {
		t.Errorf("a.txt 里标了 %d 处，要 3", n)
	}
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Key(0, wui.KeyF4)
	at("a.txt", 1, 1)
	tt.Key(0, wui.KeyF4)
	at("a.txt", 2, 2)
	tt.Key(0, wui.KeyF4)
	at("docs/b.md", 0, 3)
	tt.Key(wui.Shift, wui.KeyF4)
	at("a.txt", 2, 2)
}
