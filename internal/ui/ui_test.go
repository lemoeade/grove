package ui

import (
	"strconv"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 界面测试用 Tester 不开窗口画整个界面：后台回调排进队列，由 wait 推帧时在测试 goroutine 上跑掉。
// 会改仓库的测试只在 testutil.TempRepo 建的临时仓库上做；用户的真实工作区只做只读的 status / diff / log。

// beforeFrame 不是 nil 时每一帧建界面之前先调它：这时 Tester.Image 还是上一帧画出来的，
// 要看每一帧（不只是 settle 完的最后一帧）的测试在这里取像素。设了的测试自己在 Cleanup 里清掉。
var beforeFrame func()

// newUI 建一个读 ws 的 App 和画它的 Tester（1440×880），见 uitest.Start。stateDir 为空就用临时目录。
func newUI(t *testing.T, ws, stateDir string) (*app.App, *wui.Tester, func(what string, cond func() bool)) {
	t.Helper()
	dr := newDriver(t, ws, stateDir)
	return dr.A, dr.T, dr.Wait
}

// newDriver 和 newUI 一样，返回整个驱动。
func newDriver(t *testing.T, ws, stateDir string) *uitest.Driver {
	t.Helper()
	bareStartPage = true // 起始页上的字会和侧栏撞；测起始页的自己关
	return uitest.Start(t, ws, stateDir, func(a *app.App) func(*wui.Context) {
		view := View(a)
		return func(c *wui.Context) {
			if beforeFrame != nil {
				beforeFrame()
			}
			view(c)
		}
	})
}

func mustClick(t *testing.T, tt *wui.Tester, s string) {
	t.Helper()
	if err := tt.Click(s); err != nil {
		t.Fatalf("点 %q: %v；texts=%q", s, err, tt.Texts())
	}
	tt.Frame()
}

func mustRightClick(t *testing.T, tt *wui.Tester, s string, item ...string) {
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

func mustText(t *testing.T, tt *wui.Tester, s string) {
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
