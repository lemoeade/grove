package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 工作区从一个仓库变成几个、几个变回一个：开着的界面都跟着变，不等下一次重画。

// addSecond 把仓库 r 加进来，读完。
func addSecond(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool), r *testutil.Repo) {
	t.Helper()
	if err := a.Repos().AddRepoDir(r.Root); err != nil {
		t.Fatal(err)
	}
	wait("两个仓库", func() bool { return len(uitest.Repos(a)) == 2 && uitest.AllLoaded(a)() })
	tt.Frame()
}

// dropRepo 移除第 i 个仓库。
func dropRepo(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool), i int) {
	t.Helper()
	n := len(uitest.Repos(a))
	a.Repos().RemoveRepo(uitest.Repos(a)[i])
	tt.Frame()
	if shows(tt, "移除") {
		mustClick(t, tt, "移除")
	}
	wait("移除了", func() bool { return len(uitest.Repos(a)) == n-1 })
	tt.Frame()
}

// Git 栏的选中按那一行走，不按行号：移除别的仓库（只剩一个时段头也没了）、挪动它以后，空格暂存的还是选中的那个文件。
func TestGitSelFollowsRow(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool)){
		"移除后面的": func(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool)) {
			dropRepo(t, a, tt, wait, 2)
		},
		"移除前面的": func(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool)) {
			dropRepo(t, a, tt, wait, 0)
		},
		"只剩它": func(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool)) {
			dropRepo(t, a, tt, wait, 2)
			dropRepo(t, a, tt, wait, 0)
		},
		"挪动": func(t *testing.T, a *app.App, tt *uitest.Tester, wait func(string, func() bool)) {
			a.Repos().MoveRepo(uitest.Repos(a)[1], 0)
			tt.Frame()
		},
	} {
		t.Run(name, func(t *testing.T) {
			var roots []string
			var r1 *testutil.Repo
			for _, x := range []string{"o", "p", "q"} {
				r := testutil.NewRepo(t, x+x)
				for _, text := range []string{"a\n", "b\n"} {
					for _, n := range []string{"1", "2", "3"} {
						r.Write(x+n+".txt", text)
					}
					if text == "a\n" {
						r.Commit("c")
					}
				}
				if roots = append(roots, r.Root); x == "p" {
					r1 = r
				}
			}
			a, tt, wait := newUI(t, testutil.Workspace(t, roots...), "")
			for _, r := range uitest.Repos(a) {
				a.Repos().RefreshRepo(r, app.WhyManual)
			}
			wait("状态", uitest.AllLoaded(a))
			uitest.SetSidebarMode(a, workspace.ModeGit)
			tt.Frame()
			mustClick(t, tt, "p1.txt")
			wait("Diff", func() bool { return a.Ed().CurrentDoc() != nil })
			r := uitest.Repos(a)[1]
			change(t, a, tt, wait)
			tt.Key(0, wui.KeySpace)
			wait("暂存", func() bool { return uitest.Idle(r)() && r1.Git("diff", "--cached", "--name-only") != "" })
			if got := strings.TrimSpace(r1.Git("diff", "--cached", "--name-only")); got != "p1.txt" {
				t.Errorf("暂存了 %q，选中的是 p1.txt", got)
			}
		})
	}
}

// 标题栏的面包屑：打开的就是一个仓库的文件夹时不写仓库；加了第二个就写，移除了又不写。
func TestCrumbFollowsRepos(t *testing.T) {
	r0, r1 := testutil.NewRepo(t, "solo"), testutil.NewRepo(t, "second")
	r0.Write("dir/a.txt", "a\n")
	r0.Commit("c")
	r1.Write("b.txt", "b\n")
	r1.Commit("c")
	a, tt, wait := newUI(t, r0.Root, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	a.Ed().OpenFile(r, "dir/a.txt", true)
	wait("读文件", func() bool { return a.Ed().CurrentDoc() != nil && !uitest.Loading(a.Ed().CurrentDoc()) })
	tt.SetSize(2000, 900)
	check := func(when string, want bool) {
		t.Helper()
		tt.Frame()
		if _, ok := tt.Find("位置 solo"); ok != want {
			t.Errorf("%s：面包屑写着仓库 = %v，应是 %v", when, ok, want)
		}
	}
	check("一个仓库", false)
	addSecond(t, a, tt, wait, r1)
	check("加了一个", true)
	dropRepo(t, a, tt, wait, 1)
	check("又移除了", false)
}

// 搜索结果的文件行：只有一个仓库时不写仓库，加了第二个以后原来在的那行也写上，不用重搜。
func TestSearchRowsFollowRepos(t *testing.T) {
	r0, r1 := testutil.NewRepo(t, "solo"), testutil.NewRepo(t, "second")
	r0.Write("a.txt", "needle one\n")
	r0.Commit("c")
	r1.Write("a.txt", "needle two\n")
	r1.Commit("c")
	a, tt, wait := newUI(t, r0.Root, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	uitest.SetBottomBar(a, false)
	uitest.SetSidebarMode(a, workspace.ModeSearch)
	s := a.Ws.SearchView()
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	tt.Type("needle")
	wait("搜完", func() bool { return s.Searches() > 0 && !uitest.SearchRunning(a) })
	where := func() (out []string) { // 每个文件行上文件名后面写的
		tt.Frame()
		texts := tt.Texts()
		for i, x := range texts {
			if strings.HasPrefix(x, "结果文件 ") && i+2 < len(texts) {
				out = append(out, texts[i+2])
			}
		}
		return out
	}
	if got := where(); !slices.Equal(got, []string{""}) {
		t.Errorf("一个仓库：%q", got)
	}
	addSecond(t, a, tt, wait, r1)
	if got := where(); !slices.Equal(got, []string{"solo"}) {
		t.Errorf("加了一个，还没重搜：%q", got)
	}
	n := s.Searches()
	a.Search().SearchNow()
	wait("再搜完", func() bool { return s.Searches() > n && !uitest.SearchRunning(a) })
	if got := where(); !slices.Equal(got, []string{"solo", "second"}) {
		t.Errorf("重搜了：%q", got)
	}
}

// 读着就转圈（页签那一行的刷新按钮换成圈），读完换回来，和指针进没进侧栏无关；读不出来时文件树里仓库那一行、Git 页的
// 段头上一直有个标记，指上去看得到为什么。只有一个仓库时没有这一行，写在列表上面，文件页、Git 页都有。
func TestRepoReadState(t *testing.T) {
	repo := testutil.NewRepo(t, "solo")
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	other := testutil.NewRepo(t, "other")
	other.Write("b.txt", "b\n")
	other.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root, other.Root), "")
	a.Ed().ShowSidebar(workspace.ModeGit)
	r := uitest.Repos(a)[0]
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("状态", uitest.Idle(r))
	}
	in, out := wui.Point{X: 100, Y: 300}, wui.Point{X: 900, Y: 300}
	move := func(p wui.Point) {
		tt.Move(p.X, p.Y)
		tt.Frame()
		tt.Frame()
	}
	const refresh = "重新读取所有仓库的 git 状态"
	move(out)
	fetch, ok := tt.Find("全部抓取")
	if !ok || !shows(tt, refresh) {
		t.Fatalf("没有刷新、抓取按钮：%q", tt.Texts())
	}
	done := uitest.FakeLoading(r, app.WhyManual, time.Second)
	for _, p := range []wui.Point{out, in, out} {
		move(p)
		if shows(tt, refresh) {
			t.Errorf("读着，指针在 %v：还是按钮，没有转圈", p)
		}
		if b, _ := tt.Find("全部抓取"); b != fetch {
			t.Errorf("转圈时旁边的按钮挪了：%v → %v", fetch, b)
		}
	}
	done()
	move(out)
	if !shows(tt, refresh) {
		t.Error("读完了还在转圈")
	}
	a.Ed().ShowSidebar(workspace.ModeFiles)

	if err := os.WriteFile(filepath.Join(repo.Root, ".git", "index"), []byte(strings.Repeat("garbage ", 5)), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读不出来", func() bool { return uitest.RepoErr(r) != nil && uitest.Idle(r)() })
	move(out)
	b, ok := tt.Find("!")
	if !ok {
		t.Fatal("没有读不出来的标记")
	}
	move(b.Center())
	if b, ok = tt.Find("!"); !ok {
		t.Fatal("指针进了侧栏，标记没了")
	}
	move(b.Center())
	tt.Advance(2 * time.Second)
	tt.Frame()
	if why := strings.SplitN(uitest.RepoErr(r).Error(), "\n", 2)[0]; !strings.Contains(strings.Join(tt.Texts(), "\n"), why) {
		t.Errorf("指着标记没有说为什么（%s）：%q", why, tt.Texts())
	}

	a.Repos().RemoveRepo(uitest.Repos(a)[1])
	move(out)
	if _, ok := tt.Find("!"); ok {
		t.Error("只剩一个仓库，还有它那一行")
	}
	why := strings.SplitN(uitest.RepoErr(r).Error(), "\n", 2)[0]
	for _, mode := range []string{workspace.ModeFiles, workspace.ModeGit} {
		a.Ed().ShowSidebar(mode)
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), why) {
			t.Errorf("%s 页的列表上面没有写为什么读不出来（%s）：%q", mode, why, tt.Texts())
		}
	}
}
