package uitest

import (
	"fmt"
	"slices"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
)

// 菜单都画在窗口里（PopoverMenus），mygo 的 Tester.Menu / ChooseMenuItem 只认系统菜单，这里从无障碍信息里读、点上去选。

// PopMenu 是画出来的一层菜单：面板、里面的项（按顺序，不含分隔线）和各项的名字（分隔线是 "-"）。
type PopMenu struct {
	Panel wui.AccessInfo
	Items []wui.AccessInfo
	Names []string
}

// PopMenus 是画在窗口里的菜单，一层一层（子菜单在后）；没开着是空的。
func (t *Tester) PopMenus() []PopMenu {
	var out []PopMenu
	for _, n := range t.AccessAll() {
		switch n.Role {
		case wui.RoleMenu:
			out = append(out, PopMenu{Panel: n})
		case wui.RoleSeparator, wui.RoleMenuItem, wui.RoleMenuItemCheckBox, wui.RoleMenuItemRadio:
			// 读屏的顺序里项跟在自己的菜单后面；它的子菜单可能夹在中间，按位置认是哪一层的
			for k := len(out) - 1; k >= 0; k-- {
				if m := &out[k]; Inside(n.UnclippedBounds, m.Panel.UnclippedBounds) {
					if n.Role == wui.RoleSeparator {
						m.Names = append(m.Names, "-")
					} else {
						m.Items, m.Names = append(m.Items, n), append(m.Names, n.Name)
					}
					break
				}
			}
		}
	}
	return out
}

// Inside 报告 r 的中心在 box 里。
func Inside(r, box wui.Rect) bool {
	return box.Contains(r.Center())
}

// Menu 是开着的菜单最外面一层的项，分隔线是 "-"；没开着是 nil。
func (t *Tester) Menu() []string {
	if m := t.Tester.Menu(); m != nil {
		return m
	}
	if ms := t.PopMenus(); len(ms) > 0 {
		return ms[0].Names
	}
	return nil
}

// ChooseMenuItem 选开着的菜单里的一项，path 前面的是一层层子菜单；最后一项是子菜单的话就点开它。
func (t *Tester) ChooseMenuItem(path ...string) error {
	if t.Tester.Menu() != nil {
		return t.Tester.ChooseMenuItem(path...)
	}
	for i, label := range path {
		ms := t.PopMenus()
		if len(ms) <= i {
			return fmt.Errorf("ui: no menu shows for %q", path[:i+1])
		}
		k := slices.IndexFunc(ms[i].Items, func(it wui.AccessInfo) bool { return it.Name == label })
		if k < 0 {
			return fmt.Errorf("ui: no menu item %q", label)
		}
		it := ms[i].Items[k]
		if it.Disabled {
			return fmt.Errorf("ui: menu item %q is disabled", label)
		}
		at := it.UnclippedBounds.Center()
		t.Move(at.X, at.Y)
		t.ClickAt(at.X, at.Y)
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
	for range t.PopMenus() {
		t.Key(0, wui.KeyEscape)
		t.Tester.Frame()
	}
}

// CommandNames 是每条命令的名字（Title 和 Short）→ 它的 id。
func CommandNames() map[string]string {
	names := map[string]string{}
	for _, c := range app.Commands {
		for _, s := range []string{c.Title, c.Short} {
			if s != "" {
				names[s] = c.ID
			}
		}
	}
	return names
}
