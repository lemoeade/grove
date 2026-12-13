package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 最大化底栏（⇧⌘J）：底栏占掉编辑区那块（终端在下面是高度、在右边是宽度），主区和拖条不画；
// 标题行的按钮、双击空白处也能切；打开文件自动还原。
func TestBottomMaximize(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { return !uitest.Loading(a.Ed().CurrentDoc()) })
	tt.Frame()
	find := func(label string) wui.Rect {
		t.Helper()
		rc, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q", label)
		}
		return rc
	}
	maxTip, restoreTip := app.Tip("最大化底栏", "view.maximizeBottom"), app.Tip("还原底栏", "view.maximizeBottom")
	out := find("输出")
	h := uitest.Layout(a).BottomH

	tt.Key(wui.Cmd|wui.Shift, wui.KeyJ)
	tt.Frame()
	if !a.Win().BottomMaxed() || uitest.Layout(a).BottomH != h {
		t.Fatalf("⇧⌘J 后应最大化、BottomH 不变: max=%v H=%v→%v", a.Win().BottomMaxed(), h, uitest.Layout(a).BottomH)
	}
	for _, gone := range []string{"调整底栏高度", maxTip} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("最大化后不该有 %q", gone)
		}
	}
	// 底栏的标题行顶到原来编辑区的顶上：底栏高 ≈ 原来编辑器 + 底栏
	// （和编辑器标签比的在 bottommax_x_test.go）
	if got := find("输出"); got.Y > barHeight+16 || got.Y < barHeight || got.Y >= out.Y {
		t.Errorf("最大化后底栏标题行在 y=%.0f，原来底栏标题行 y=%.0f", got.Y, out.Y)
	}
	mustClick(t, tt, restoreTip)
	if a.Win().BottomMaxed() || find("输出").Y != out.Y {
		t.Fatalf("点还原后应回到原来的高度")
	}

	// 双击标题行的空白处切换
	probs := find(problemsTabLabel(a.Probs().ProblemList))
	dbl := func() {
		tt.Advance(time.Second)
		x, y := probs.X+probs.W+60, probs.Y+probs.H/2
		tt.ClickAt(x, y)
		tt.ClickAt(x, y)
		tt.Frame()
	}
	dbl()
	if !a.Win().BottomMaxed() {
		t.Fatal("双击标题行空白处应最大化")
	}
	// 打开文件（快速打开、文件树、搜索结果都走 SelectDoc）自动还原
	a.Ed().OpenFile(r, "README.md", true)
	tt.Frame()
	if a.Win().BottomMaxed() {
		t.Fatal("打开文件后应还原")
	}

	// 关底栏取消最大化，下次打开是普通高度
	a.Exec("view.maximizeBottom")
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	if a.Win().BottomMaxed() || !uitest.BottomBar(a) {
		t.Fatal("关掉再打开底栏应是普通高度")
	}
	// 底栏关着时执行：打开并直接最大化
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	tt.Key(wui.Cmd|wui.Shift, wui.KeyJ)
	tt.Frame()
	if !uitest.BottomBar(a) || !a.Win().BottomMaxed() {
		t.Fatal("底栏关着时 ⇧⌘J 应打开并最大化")
	}
	a.Exec("view.maximizeBottom")

	// 终端在右边：最大化后底栏占满侧栏和右栏之间
	uitest.Settings(a).TermDock = "right"
	tt.Frame()
	tt.Frame()
	out = find("输出")
	w := uitest.Layout(a).TermW
	a.Exec("view.maximizeBottom")
	tt.Frame()
	if _, ok := tt.Find("调整终端宽度"); ok {
		t.Error("终端在右边最大化后不该有拖条")
	}
	if got := find("输出"); got.X >= out.X-200 || uitest.Layout(a).TermW != w {
		t.Errorf("终端在右边最大化后底栏应往左占掉主区: 输出 x=%.0f→%.0f，TermW %v→%v", out.X, got.X, w, uitest.Layout(a).TermW)
	}

	// 截图：浅色 / 深色各一张
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		uitest.Settings(a).TermDock = ""
		tt.Frame()
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Frame()
			name := "bottom-max-light.png"
			if dark {
				name = "bottom-max-dark.png"
			}
			savePNG(t, filepath.Join(dir, name), material(tt.Image(), dark))
		}
	}
}

// 终端放在右边、拉到最窄（TermMinW）：标题行放不下终端的一排按钮时收进“更多”，最大化、关闭底栏一直看得见、点得着；
// 宽了按钮照旧一个个摆着。
func TestBottomHeaderNarrow(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, termState(t, true))
	uitest.Settings(a).TermDock = "right"
	uitest.SetRightBar(a, false)
	wait("终端起来", func() bool { tt.Frame(); return tt.HasText(app.Tip(i18n.T("在终端里查找…"), "term.find")) })
	closeTip, maxTip := app.Tip(i18n.T("关闭底栏"), "view.bottom"), app.Tip(i18n.T("最大化底栏"), "view.maximizeBottom")
	inside := func(when string) {
		t.Helper()
		handle, ok := tt.Find(i18n.T("调整终端宽度"))
		if !ok {
			t.Fatalf("%s：没有终端的拖条", when)
		}
		right := handle.X + handle.W + uitest.Layout(a).TermW
		for _, s := range []string{closeTip, maxTip} {
			if r, ok := tt.Find(s); !ok || r.W <= 0 || r.X+r.W > right+0.5 {
				t.Errorf("%s：%q 不在底栏里：%v %+v，底栏右边 %.0f", when, s, ok, r, right)
			}
		}
	}
	inside("默认宽度")
	if !tt.HasText(app.Tip(i18n.T("左右分屏"), "term.splitRight")) {
		t.Error("宽的时候分屏按钮该摆着")
	}
	uitest.Layout(a).TermW = workspace.TermMinW
	tt.Frame()
	tt.Frame()
	inside("最窄")
	if tt.HasText(app.Tip(i18n.T("左右分屏"), "term.splitRight")) {
		t.Error("窄了分屏按钮该收进“更多”")
	}
	mustClick(t, tt, i18n.T("终端操作：查找、分屏、重新启动"))
	if err := chooseMenu(t, tt, i18n.T("左右分屏")); err != nil {
		t.Fatalf("“更多”里该有左右分屏：%v；%q", err, tt.Texts())
	}
	tt.Frame()
	r := uitest.Repos(a)[0]
	if tab := a.Term().CurTermTab(r); tab == nil || len(tab.Panes()) != 2 {
		t.Error("从“更多”里左右分屏没分开")
	}
}

// 最大化底栏（⇧⌘J）：底栏占掉编辑区那块（终端在下面是高度、在右边是宽度），主区和拖条不画；
// 标题行的按钮、双击空白处也能切；打开文件自动还原。
func TestBottomMaximizeOverTabs(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { return !uitest.Loading(a.Ed().CurrentDoc()) })
	tt.Frame()
	find := func(label string) wui.Rect {
		t.Helper()
		rc, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q", label)
		}
		return rc
	}
	maxTip, restoreTip := app.Tip("最大化底栏", "view.maximizeBottom"), app.Tip("还原底栏", "view.maximizeBottom")
	tab, out := find("标签 a.txt"), find("输出")
	h := uitest.Layout(a).BottomH

	tt.Key(wui.Cmd|wui.Shift, wui.KeyJ)
	tt.Frame()
	if !a.Win().BottomMaxed() || uitest.Layout(a).BottomH != h {
		t.Fatalf("⇧⌘J 后应最大化、BottomH 不变: max=%v H=%v→%v", a.Win().BottomMaxed(), h, uitest.Layout(a).BottomH)
	}
	for _, gone := range []string{"标签 a.txt", "调整底栏高度", maxTip} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("最大化后不该有 %q", gone)
		}
	}
	// 底栏的标题行顶到原来编辑区的顶上：底栏高 ≈ 原来编辑器 + 底栏
	if got := find("输出"); got.Y > tab.Y+16 || got.Y < tab.Y-30 || got.Y >= out.Y {
		t.Errorf("最大化后底栏标题行在 y=%.0f，原来编辑区顶 y=%.0f、底栏标题行 y=%.0f", got.Y, tab.Y, out.Y)
	}
	mustClick(t, tt, restoreTip)
	if a.Win().BottomMaxed() || find("输出").Y != out.Y {
		t.Fatalf("点还原后应回到原来的高度")
	}

	// 双击标题行的空白处切换
	probs := find(problemsTabLabel(a.Probs().ProblemList))
	dbl := func() {
		tt.Advance(time.Second)
		x, y := probs.X+probs.W+60, probs.Y+probs.H/2
		tt.ClickAt(x, y)
		tt.ClickAt(x, y)
		tt.Frame()
	}
	dbl()
	if !a.Win().BottomMaxed() {
		t.Fatal("双击标题行空白处应最大化")
	}
	// 打开文件（快速打开、文件树、搜索结果都走 SelectDoc）自动还原
	a.Ed().OpenFile(r, "README.md", true)
	tt.Frame()
	if a.Win().BottomMaxed() {
		t.Fatal("打开文件后应还原")
	}

	// 关底栏取消最大化，下次打开是普通高度
	a.Exec("view.maximizeBottom")
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	if a.Win().BottomMaxed() || !uitest.BottomBar(a) {
		t.Fatal("关掉再打开底栏应是普通高度")
	}
	// 底栏关着时执行：打开并直接最大化
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	tt.Key(wui.Cmd|wui.Shift, wui.KeyJ)
	tt.Frame()
	if !uitest.BottomBar(a) || !a.Win().BottomMaxed() {
		t.Fatal("底栏关着时 ⇧⌘J 应打开并最大化")
	}
	a.Exec("view.maximizeBottom")

	// 终端在右边：最大化后底栏占满侧栏和右栏之间
	uitest.Settings(a).TermDock = "right"
	tt.Frame()
	tt.Frame()
	tab, out = find("标签 README.md"), find("输出")
	w := uitest.Layout(a).TermW
	a.Exec("view.maximizeBottom")
	tt.Frame()
	for _, gone := range []string{"标签 README.md", "调整终端宽度"} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("终端在右边最大化后不该有 %q", gone)
		}
	}
	if got := find("输出"); got.X >= out.X-200 || uitest.Layout(a).TermW != w {
		t.Errorf("终端在右边最大化后底栏应往左占掉主区: 输出 x=%.0f→%.0f（主区左边 %.0f），TermW %v→%v", out.X, got.X, tab.X, w, uitest.Layout(a).TermW)
	}

	// 截图：浅色 / 深色各一张
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		uitest.Settings(a).TermDock = ""
		tt.Frame()
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Frame()
			name := "bottom-max-light.png"
			if dark {
				name = "bottom-max-dark.png"
			}
			savePNG(t, filepath.Join(dir, name), material(tt.Image(), dark))
		}
	}
}
