package ui

import (
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/uitest"
)

// 所有右键菜单和按钮菜单都由 mygo 原生 PopoverMenus 画在窗口里（SetMenuPresentation(PopoverMenus)）：
// 测试里用 uitest.Tester 的 Menu / ChooseMenuItem / CloseMenu；需要检查几何位置、禁用提示或已展开子菜单时从无障碍树读取
// （popMenus）。

// popMenus 画一帧，返回画在窗口里的菜单，一层一层（子菜单在后）；没开着就是空的。
func popMenus(t *testing.T, tt *uitest.Tester) []uitest.PopMenu {
	t.Helper()
	tt.Frame()
	return tt.PopMenus()
}

// shownMenu 返回现在显示的菜单最上面一层的项（不含分隔线）；没开着返回 nil。
func shownMenu(t *testing.T, tt *uitest.Tester) []string {
	t.Helper()
	if ms := popMenus(t, tt); len(ms) > 0 {
		return slices.DeleteFunc(ms[len(ms)-1].Names, func(s string) bool { return s == "-" })
	}
	return tt.Menu()
}

// chooseMenu 选现在显示的菜单里的一项，path 前面的是一层层子菜单；最后一项是子菜单时点开它。灰着的项报 "disabled"。
func chooseMenu(t *testing.T, tt *uitest.Tester, path ...string) error {
	t.Helper()
	return tt.ChooseMenuItem(path...)
}

// closeMenu 不选、关掉现在显示的菜单。
func closeMenu(t *testing.T, tt *uitest.Tester) {
	t.Helper()
	tt.CloseMenu()
}
