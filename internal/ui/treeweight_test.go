package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// #15：文件树里当前打开的文件不加粗，名字的字重和别的行一样（只靠选中底色区分）。三个仓库都展开，
// 打开 gamma 的 gamma.md，它在树里的名字画得和没打开时一样宽（加粗了会宽）。
func TestTreeCurrentNotBold(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	a.Ed().ShowSidebar(workspace.ModeFiles)
	for _, r := range uitest.Repos(a) {
		if !uitest.RepoExpanded(r) {
			a.Tree().ToggleRepo(r)
		}
		a.Repos().RefreshRepo(r, app.WhyManual)
		a.Tree().EnsureFiles(r)
	}
	wait("三个仓库的文件", func() bool {
		return uitest.AllLoaded(a)() && tt.HasText("notes.md") && tt.HasText("beta.go") && tt.HasText("gamma.md")
	})
	const scale = 4
	tt.SetScale(scale)
	// width 是树里 gamma.md 那一行墨迹最右边到最左边（箭头那格、图标、名字）有多宽
	width := func() float32 {
		t.Helper()
		tt.Move(700, 400)
		tt.Frame()
		i := slices.IndexFunc(a.Tree().TreeRows(), func(r app.TreeRow) bool { return !uitest.TreeRowIsRepo(r) && r.Path == "gamma.md" })
		row, ok := treeBox(a, i)
		if !ok {
			t.Fatal("树里找不到 gamma.md")
		}
		img := tt.Image()
		bg := img.RGBAAt(int((row.X+row.W-20)*scale), int((row.Y+row.H/2)*scale))
		runs := inkRuns(img, wui.Rect{X: row.X + 24, Y: row.Y + 1, W: row.W - 54, H: row.H - 2}, scale, bg, 3)
		if len(runs) == 0 {
			t.Fatal("gamma.md 那行没有墨迹")
		}
		name := runs[len(runs)-1]
		return float32(name.x1-name.x0) / scale
	}
	before := width()
	gamma := uitest.Repos(a)[2]
	if d := a.Ed().OpenFile(gamma, "gamma.md", true); d == nil {
		t.Fatal("打不开 gamma.md")
	}
	wait("gamma.md 是当前文件", func() bool {
		d := a.Ed().CurrentDoc()
		return d != nil && uitest.DocRoot(d) == uitest.RepoRoot(gamma) && uitest.Rel(d) == "gamma.md"
	})
	tt.Frame()

	if now := width(); abs32(now-before) > 0.5 {
		t.Fatalf("当前文件 gamma.md 的名字宽 %.2f，没打开时 %.2f：当前文件不该加粗", now, before)
	}
}
