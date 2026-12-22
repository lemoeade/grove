package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 三个区域和侧栏三种模式：快捷键、标题栏按钮都能切，界面跟着变。
func TestLayoutShortcuts(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))

	// newUI 打开时：侧栏（文件）、右栏、底栏都开着
	if !uitest.Sidebar(a) || !uitest.RightBar(a) || !uitest.BottomBar(a) || uitest.SidebarMode(a) != workspace.ModeFiles {
		t.Fatalf("打开时的布局不对: %+v", *uitest.Layout(a))
	}
	for _, s := range []string{"筛选文件", "历史", "终端", "输出", "快速打开", "工作区 demo", "分支 main"} {
		mustText(t, tt, s)
	}

	for _, k := range []struct {
		mods wui.Modifiers
		key  wui.Key
		mode string
		text string
	}{
		{wui.Cmd | wui.Shift, wui.KeyG, workspace.ModeGit, commitPlaceholder()},
		{wui.Cmd | wui.Shift, wui.KeyF, workspace.ModeSearch, "在所有仓库里搜文字"},
		{wui.Cmd | wui.Shift, wui.KeyE, workspace.ModeFiles, "筛选文件"},
	} {
		tt.Key(k.mods, k.key)
		tt.Frame()
		if uitest.SidebarMode(a) != k.mode || !tt.HasText(k.text) {
			t.Errorf("切到 %s 后 mode=%q，界面上没有 %q", k.mode, uitest.SidebarMode(a), k.text)
		}
	}
	// ⇧⌘F 不像 ⇧⌘E / ⇧⌘G 那样开关：已经在搜索页也只是把焦点给搜索框
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	if !uitest.Sidebar(a) || uitest.SidebarMode(a) != workspace.ModeSearch || !tt.Focused("搜索文字") {
		t.Errorf("再按 ⇧⌘F 应留在搜索页并聚焦搜索框: mode=%q", uitest.SidebarMode(a))
	}
	// 分段控件也能切
	mustClick(t, tt, "Git")
	if uitest.SidebarMode(a) != workspace.ModeGit {
		t.Errorf("点 Git 分段后 mode=%q", uitest.SidebarMode(a))
	}

	for _, k := range []struct {
		name string
		mods wui.Modifiers
		key  wui.Key
		on   func() bool
		gone string // 关掉后界面上不该有的
	}{
		{"侧栏", wui.Cmd, wui.KeyB, func() bool { return uitest.Sidebar(a) }, commitPlaceholder()},
		{"底栏", wui.Cmd, wui.KeyJ, func() bool { return uitest.BottomBar(a) }, app.Tip("关闭底栏", "view.bottom")},
		{"右栏", wui.Cmd | wui.Alt, wui.KeyB, func() bool { return uitest.RightBar(a) }, app.Tip("关闭右栏", "view.right")},
	} {
		tt.Key(k.mods, k.key)
		tt.Frame()
		if k.on() || tt.HasText(k.gone) {
			t.Errorf("快捷键没关掉%s", k.name)
		}
		tt.Key(k.mods, k.key)
		tt.Frame()
		if !k.on() || !tt.HasText(k.gone) {
			t.Errorf("快捷键没重新打开%s", k.name)
		}
	}

	// 标题栏的三个开关按钮
	for _, b := range []struct {
		label string
		on    func() bool
	}{
		{app.Tip("侧栏", "view.sidebar"), func() bool { return uitest.Sidebar(a) }},
		{app.Tip("右栏（历史）", "view.right"), func() bool { return uitest.RightBar(a) }},
		{app.Tip("底栏（终端 / 输出）", "view.bottom"), func() bool { return uitest.BottomBar(a) }},
	} {
		mustClick(t, tt, b.label)
		if b.on() {
			t.Errorf("点 %q 没关掉", b.label)
		}
		mustClick(t, tt, b.label)
		if !b.on() {
			t.Errorf("再点 %q 没打开", b.label)
		}
	}

	// 隐藏的侧栏用 ⇧⌘G 叫出来，直接是 Git 栏
	tt.Key(wui.Cmd, wui.KeyB)
	tt.Frame()
	tt.Key(wui.Cmd|wui.Shift, wui.KeyE)
	tt.Frame()
	if !uitest.Sidebar(a) || uitest.SidebarMode(a) != workspace.ModeFiles {
		t.Errorf("侧栏关着时 ⇧⌘E 应打开它并切到文件: %+v", *uitest.Layout(a))
	}
}
