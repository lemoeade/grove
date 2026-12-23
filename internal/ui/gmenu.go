package ui

import (
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/keys"
)

// 右键菜单和按钮菜单统一走 mygo 原生 PopoverMenus（主窗口与设置窗口均调用 SetMenuPresentation(wui.PopoverMenus)）。
// 这里提供极薄的适配器，把 menus.go 等菜单构建函数共用的 menu / menuItem 接口接到 *wui.Menu，
// 并自动整理首尾和连续的分隔线（mygo 原生 Menu 不去重多余分隔线）。

type menu interface {
	Item(label string) menuItem
	Separator()
	Submenu(label string, build func(menu)) menuItem
}

type menuItem interface {
	Disabled(bool) menuItem
	Checked(bool) menuItem
	Shortcut(wui.Modifiers, wui.Key) menuItem
	Why(string) menuItem
	Danger() menuItem
	Do(fn func()) menuItem // 选了这一项时跑 fn
}

type wuiMenu struct {
	m       *wui.Menu
	h       *winHook
	hasItem bool
	wantSep bool
}

func (w *wuiMenu) flushSep() {
	if w.hasItem && w.wantSep {
		w.m.Separator()
	}
	w.hasItem = true
	w.wantSep = false
}

func (w *wuiMenu) Item(label string) menuItem {
	w.flushSep()
	return wuiItem{it: w.m.Item(label), h: w.h}
}

func (w *wuiMenu) Separator() {
	if w.hasItem {
		w.wantSep = true
	}
}

func (w *wuiMenu) Submenu(label string, build func(menu)) menuItem {
	w.flushSep()
	it := w.m.Submenu(label, func(sub *wui.Menu) {
		build(&wuiMenu{m: sub, h: w.h})
	})
	return wuiItem{it: it, h: w.h}
}

type wuiItem struct {
	it *wui.MenuItem
	h  *winHook
}

func (w wuiItem) Disabled(d bool) menuItem {
	w.it.Disabled(d)
	return w
}

func (w wuiItem) Checked(on bool) menuItem {
	w.it.Checked(on)
	return w
}

func (w wuiItem) Shortcut(mods wui.Modifiers, key wui.Key) menuItem {
	w.it.Shortcut(mods, key)
	if wui.ShortcutText(mods, key) == "" { // mygo 的菜单不写 ` [ ] \ ' 这些键：自己写在同一个地方
		w.it.Trailing(keys.Label(mods, key))
	}
	return w
}

func (w wuiItem) Why(why string) menuItem {
	if why != "" {
		w.it.Disabled(true).Tooltip(why)
	}
	return w
}

func (w wuiItem) Danger() menuItem {
	w.it.Danger()
	return w
}

func (w wuiItem) Do(fn func()) menuItem {
	w.it.OnClick(w.h.act(fn))
	return w
}

// whyItem 加一项灰着说原因的（why 为空就是普通的一项）：mygo PopoverMenu 悬停出提示。
func whyItem(m menu, label, why string) menuItem {
	return m.Item(label).Why(why)
}

// ctxMenu 给 el 装上右键菜单（mygo PopoverMenus 呈现）。
func ctxMenu(el wui.Element, build func(menu)) {
	h := hook()
	el.ContextMenu(func(m *wui.Menu) {
		build(&wuiMenu{m: m, h: h})
	})
}

// menuButton 让按钮 b 点击或按键时在下方弹出菜单（mygo PopoverMenus 呈现），返回 b。
func menuButton(b wui.Element, build func(menu)) wui.Element {
	h := hook()
	b.Menu(func(m *wui.Menu) {
		build(&wuiMenu{m: m, h: h})
	})
	return b
}

// withWhy 把灰着的原因括在 label 后面（子菜单的标题、按钮的提示）；why 为空原样。
func withWhy(label, why string) string {
	if why == "" {
		return label
	}
	return strings.TrimSuffix(label, "…") + i18n.Paren(why)
}

// shortcut 给菜单项标上命令 id 现在的键（keybindings.json 改过的照改后的；去掉了就不标）。
func shortcut(it menuItem, id string) menuItem {
	if mods, key, ok := app.KeyOf(id); ok {
		it.Shortcut(mods, key)
	}
	return it
}

// onKey 在 el 上（键盘在它里面时）登记命令 id 现在的键，去掉了就不登记。
func onKey(el wui.Element, id string, f func()) {
	if mods, key, ok := app.KeyOf(id); ok {
		el.OnShortcut(mods, key, f)
	}
}
