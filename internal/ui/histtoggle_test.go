package ui

import (
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 历史里的提交像 VS Code 那样：点标题展开、再点收起，展开别的不收这个；回车也是切；双击只切一次；
// 方向键只移选中，不展开。"所有仓库"视图里一样，几个仓库的提交可以同时开着。
func TestHistToggle(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	base := time.Now().Add(-48 * time.Hour)
	for i, s := range []string{"first", "second", "third"} {
		alpha.Write(s+".txt", "x\n")
		alpha.CommitAt("feat: "+s, base.Add(time.Duration(i)*time.Hour))
	}
	a, tt, wait := newUI(t, ws, "")
	tt.SetSize(1100, 700)
	r := uitest.Repos(a)[0]
	for _, x := range uitest.Repos(a) {
		a.Repos().RefreshRepo(x, app.WhyManual)
	}
	wait("git status", uitest.AllLoaded(a))
	a.UseRepo(r)
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	wait("历史", func() bool {
		return uitest.HistReady(app.HistOf(r)) && len(uitest.Commits(app.HistOf(r))) == 3+3
	})
	tt.Frame()
	h := app.HistOf(r)
	hash := func(subject string) string {
		for _, c := range uitest.Commits(h) {
			if c.Subject == subject {
				return c.Hash
			}
		}
		t.Fatalf("没有提交 %q", subject)
		return ""
	}
	read := func() {
		wait("读文件", func() bool { return len(uitest.OpenCommits(h)) == 0 || !uitest.FilesLoading(h) })
	}
	third, second := hash("feat: third"), hash("feat: second")

	mustClickTitle(t, tt, "feat: third")
	read()
	if !uitest.OpenCommits(h)[third] || uitest.ExpandedCommit(h) != third {
		t.Fatalf("点标题没展开：%v", uitest.OpenCommits(h))
	}
	mustClickTitle(t, tt, "feat: second")
	read()
	if !uitest.OpenCommits(h)[third] || !uitest.OpenCommits(h)[second] {
		t.Fatalf("展开 second 把 third 收起了：%v", uitest.OpenCommits(h))
	}
	mustClickTitle(t, tt, "feat: third")
	if uitest.OpenCommits(h)[third] || !uitest.OpenCommits(h)[second] || uitest.ExpandedCommit(h) == third {
		t.Fatalf("再点 third 的标题该只收起它：%v expanded=%.7s", uitest.OpenCommits(h), uitest.ExpandedCommit(h))
	}

	// 方向键只移选中：走过 first 不展开
	before := len(uitest.OpenCommits(h))
	for range 6 {
		tt.Key(0, wui.KeyDown)
		tt.Frame()
	}
	if len(uitest.OpenCommits(h)) != before {
		t.Fatalf("方向键展开了提交：%v", uitest.OpenCommits(h))
	}
	// 回车切：选着 third 时开、再回车收
	for i, row := range app.HistRows(r) {
		if uitest.HistRowCommit(row) == 0 && uitest.HistRowFile(row) < 0 {
			uitest.SetHistSel(h, i)
		}
	}
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	read()
	if !uitest.OpenCommits(h)[third] {
		t.Fatalf("回车没展开选中的提交：%v", uitest.OpenCommits(h))
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.OpenCommits(h)[third] {
		t.Fatalf("再回车没收起：%v", uitest.OpenCommits(h))
	}

	// 双击只切一次：第一下开，第二下（双击）和它带来的 Submitted 不再收回去
	tt.Advance(time.Second)
	x, y := titleAt(t, tt, "feat: third")
	tt.ClickAt(x, y)
	tt.Frame()
	tt.Tester.PressButton(wui.Point{X: x, Y: y}, 0, 2)
	tt.Release(x, y)
	tt.Frame()
	read()
	if !uitest.OpenCommits(h)[third] {
		t.Fatalf("双击该开着（只切一次）：%v", uitest.OpenCommits(h))
	}

	// 所有仓库：两个仓库的提交可以同时开着，再点收起
	beta := uitest.Repos(a)[1]
	a.Hist().SetHistAll(true)
	wait("所有仓库的历史", func() bool { return !a.Hist().AllHistLoading() && a.Hist().AllHistDone() })
	tt.Frame()
	betaTop := uitest.Commits(app.HistOf(beta))[0]
	mustClickTitle(t, tt, betaTop.Subject)
	wait("beta 的文件", func() bool {
		return uitest.OpenCommits(app.HistOf(beta))[betaTop.Hash] && !uitest.FilesLoading(app.HistOf(beta))
	})
	if !uitest.OpenCommits(h)[third] || !uitest.OpenCommits(h)[second] {
		t.Errorf("展开 beta 的提交把 alpha 的收起了：%v", uitest.OpenCommits(h))
	}
	mustClickTitle(t, tt, betaTop.Subject)
	if uitest.OpenCommits(app.HistOf(beta))[betaTop.Hash] {
		t.Errorf("所有仓库视图里再点标题没收起")
	}
}

// titleAt 是历史里提交 s 那一格第一行（标题）的中间。
func titleAt(t *testing.T, tt *uitest.Tester, s string) (float32, float32) {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("历史里没有提交 %q", s)
	}
	return r.X + r.W/2, r.Y + min(r.H, histRowH())/2
}
