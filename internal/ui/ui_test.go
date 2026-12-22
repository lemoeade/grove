package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 界面测试用 Tester 不开窗口画整个界面：后台回调排进队列，由 wait 推帧时在测试 goroutine 上跑掉。
// 会改仓库的测试只在 testutil.TempRepo 建的临时仓库上做；用户的真实工作区只做只读的 status / diff / log。

// newUI 建一个读 ws 的 App 和画它的 Tester（1440×880），见 uitest.Start。stateDir 为空就用临时目录。
func newUI(t *testing.T, ws, stateDir string) (*app.App, *uitest.Tester, func(what string, cond func() bool)) {
	t.Helper()
	dr := newDriver(t, ws, stateDir)
	return dr.A, dr.T, dr.Wait
}

// newDriver 和 newUI 一样，返回整个驱动。没有存过布局（stateDir 里没有 state.json）时三栏都打开：默认只开侧栏，
// 可多数测试要看历史、底栏；测默认布局的见 TestFirstLaunchLayout。
func newDriver(t *testing.T, ws, stateDir string) *uitest.Driver {
	t.Helper()
	return uitest.Start(t, ws, stateDir, func(a *app.App) func() {
		w := winOf(a.W)
		if _, err := os.Stat(filepath.Join(stateDir, workspace.StateFile)); stateDir == "" || err != nil {
			uitest.SetRightBar(a, true)
			uitest.SetBottomBar(a, true)
		}
		w.bareStart = true // 起始页上的字会和侧栏撞；测起始页的自己关（winOf(a.W).bareStart = false）
		return View(a)
	})
}

// newTester 画一个不是工作台的窗口（设置、关于）或者单独一个小部件；Frame 时所有窗口都重读应用的状态。
func newTester(t testing.TB, view func(), w, h float32) *uitest.Tester {
	t.Helper()
	tt := uitest.NewTester(t, view, w, h)
	tt.Beat = changedAll
	return tt
}

func mustClick(t *testing.T, tt *uitest.Tester, s string) {
	t.Helper()
	if err := tt.Click(s); err != nil {
		t.Fatalf("点 %q: %v；texts=%q", s, err, tt.Texts())
	}
	tt.Frame()
}

func mustRightClick(t *testing.T, tt *uitest.Tester, s string, item ...string) {
	t.Helper()
	if err := tt.RightClick(s); err != nil {
		t.Fatalf("右键 %q: %v", s, err)
	}
	tt.Frame()
	if err := chooseMenu(t, tt, item...); err != nil {
		t.Fatalf("右键 %q 选 %q: %v；菜单=%q", s, item, err, shownMenu(t, tt))
	}
	tt.Frame()
	tt.Frame()
}

func mustText(t *testing.T, tt *uitest.Tester, s string) {
	t.Helper()
	if !tt.HasText(s) {
		t.Fatalf("界面上没有 %q；texts=%q", s, tt.Texts())
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// showGroups 打开设置里的"在 Git 栏显示工作树 / 贮藏"（默认都关），和在设置窗口里拨开关一样走 SettingsChanged：
// 测工作树、贮藏的行、截图的测试在 setup 里调。
func showGroups(a *app.App) {
	uitest.SetSettings(a, func(s *workspace.Settings) { s.ShowWorktrees, s.ShowStashes = true, true })
}
