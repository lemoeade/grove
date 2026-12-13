package uitest

import (
	"fmt"
	"slices"

	wui "github.com/egoist/mygo/ui"
)

// 菜单都画在窗口里（PopoverMenus），mygo 的 Tester.Menu / ChooseMenuItem 只认系统菜单，这里从无障碍树里读、点上去选。

// menuNode 是画出来的菜单里的一项；Sep 是分隔线。
type menuNode struct {
	label    string
	sep, off bool
	x, y     float32
}

// menus 是画在窗口里的菜单，一层一层（子菜单在后）。
func (t *Tester) menus() [][]menuNode {
	tree := t.Tester.Access()
	var out [][]menuNode
	at := map[int]int{} // 菜单的下标 → out 里的下标
	for i, n := range tree.Nodes {
		if n.Role == wui.RoleMenu {
			at[i] = len(out)
			out = append(out, nil)
			continue
		}
		it := menuNode{label: n.Label, off: n.States&accessDisabled != 0, x: float32(n.Bounds.X + n.Bounds.W/2), y: float32(n.Bounds.Y + n.Bounds.H/2)}
		switch n.Role {
		case wui.RoleSeparator:
			it.label, it.sep = "-", true
		case wui.RoleMenuItem, wui.RoleMenuItemCheckBox, wui.RoleMenuItemRadio:
		default:
			continue
		}
		for p := n.Parent; p >= 0; p = tree.Nodes[p].Parent {
			if k, ok := at[p]; ok {
				out[k] = append(out[k], it)
				break
			}
		}
	}
	return out
}

// accessDisabled 是无障碍状态里"灰着"的那一位（mygo internal/platform 的 AccessDisabled）。
const accessDisabled = 1 << 1

// Menu 是开着的菜单最外面一层的项，分隔线是 "-"；没开着是 nil。
func (t *Tester) Menu() []string {
	if m := t.Tester.Menu(); m != nil {
		return m
	}
	ms := t.menus()
	if len(ms) == 0 {
		return nil
	}
	out := make([]string, 0, len(ms[0]))
	for _, it := range ms[0] {
		out = append(out, it.label)
	}
	return out
}

// ChooseMenuItem 选开着的菜单里的一项，path 前面的是一层层子菜单；最后一项是子菜单的话就点开它。
func (t *Tester) ChooseMenuItem(path ...string) error {
	if t.Tester.Menu() != nil {
		return t.Tester.ChooseMenuItem(path...)
	}
	for i, label := range path {
		ms := t.menus()
		if len(ms) <= i {
			return fmt.Errorf("ui: no menu shows for %q", path[:i+1])
		}
		k := slices.IndexFunc(ms[i], func(it menuNode) bool { return it.label == label && !it.sep })
		if k < 0 {
			return fmt.Errorf("ui: no menu item %q", label)
		}
		it := ms[i][k]
		if it.off {
			return fmt.Errorf("ui: menu item %q is disabled", label)
		}
		t.Move(it.x, it.y)
		t.ClickAt(it.x, it.y)
		t.Tester.Frame()
	}
	return nil
}

// CloseMenu 不选、关掉开着的菜单。
func (t *Tester) CloseMenu() {
	if t.Tester.Menu() != nil {
		t.Tester.CloseMenu()
		return
	}
	for range t.menus() {
		t.Key(0, wui.KeyEscape)
		t.Tester.Frame()
	}
}
