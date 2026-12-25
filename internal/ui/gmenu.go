package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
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
	Trailing(string) menuItem // 名字右边灰着写的值：分支的上游、标签的日子
	Shortcut(wui.Modifiers, wui.Key) menuItem
	Keys(string) menuItem // 写着的键：和弦（⌘K ⌥⌘S）没有单独的一下能给 Shortcut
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
	return newItem(w.m.Item(label), w.h, label)
}

func (w *wuiMenu) Separator() {
	if w.hasItem {
		w.wantSep = true
	}
}

// newMenu 接住 mygo 的菜单 m，顺手给它浮层的样子。
func newMenu(m *wui.Menu, h *winHook) *wuiMenu {
	MenuLook(m)
	return &wuiMenu{m: m, h: h}
}

// MenuLook 给画在窗口里的菜单上浮层的样子（menuLook），它后面建的子菜单跟着，所以要先调；不给的话是 mygo 的样子：底和
// 编辑器一个颜色，深色时和底下分不开。终端插件的菜单归 app 建，main 把这个交给它（app.MainHooks.MenuLook）。输入框自己的
// 右键菜单还是 mygo 的样子，没有地方给；selectBox 的下拉自己拼，也是 menuLook。
func MenuLook(m *wui.Menu) {
	t := theme()
	m.Style(menuLook(t)).SeparatorStyle(style.Background(floatLine(t))).MaxWidth(menuMaxW)
}

func (w *wuiMenu) Submenu(label string, build func(menu)) menuItem {
	w.flushSep()
	it := w.m.Submenu(label, func(sub *wui.Menu) {
		build(&wuiMenu{m: sub, h: w.h})
	})
	return newItem(it, w.h, label)
}

const (
	menuMaxW  = 480           // 菜单最宽：放得下最长的一句英文，再长的是名字和地址，截掉尾巴
	menuTailW = 180           // Trailing 最宽：mygo 不截它，太长会把名字挤没
	menuTextW = menuMaxW - 52 // 一行里留给字的：扣掉菜单和行的内边距、打勾的那一格
)

type wuiItem struct {
	it               *wui.MenuItem
	h                *winHook
	label, tail, why string
}

func newItem(it *wui.MenuItem, h *winHook, label string) menuItem {
	return wuiItem{it: it, h: h, label: label}.tip()
}

// tip 是这一项悬停时说的：写不下、被截掉了的全文，和不能做的原因。
func (w wuiItem) tip() menuItem {
	full := w.label
	if w.tail != "" {
		full += "\n" + w.tail
	}
	if !menuCut(w.label, w.tail) {
		full = ""
	}
	if text := strings.Trim(full+"\n"+w.why, "\n"); text != "" {
		w.it.Tooltip(text)
	}
	return w
}

// menuCut 说名字 label 和右边的 tail 是不是有一个写不全。目录的菜单有几千项，肯定放得下的不量：一个字节最多占一个字高。
func menuCut(label, tail string) bool {
	if (len(label)+len(tail))*bodyFont <= menuTextW && len(tail)*bodyFont <= menuTailW {
		return false
	}
	right := menuWidth(tail)
	return right > menuTailW || right+menuWidth(label) > menuTextW
}

func menuWidth(s string) float32 { return textWidth(s, style.FontSize(bodyFont)) }

func (w wuiItem) Disabled(d bool) menuItem {
	w.it.Disabled(d)
	return w
}

func (w wuiItem) Checked(on bool) menuItem {
	w.it.Checked(on)
	return w
}

func (w wuiItem) Trailing(v string) menuItem {
	if v == "" {
		return w
	}
	w.tail = v
	w.it.Trailing(cutTo(v, menuTailW, menuWidth))
	return w.tip()
}

func (w wuiItem) Shortcut(mods wui.Modifiers, key wui.Key) menuItem {
	w.it.Shortcut(mods, key)
	if wui.ShortcutText(mods, key) == "" { // mygo 的菜单不写 ` [ ] \ ' 这些键：自己写在同一个地方
		w.it.Trailing(keys.Label(mods, key))
	}
	return w
}

func (w wuiItem) Keys(text string) menuItem {
	if text != "" {
		w.it.Trailing(text)
	}
	return w
}

func (w wuiItem) Why(why string) menuItem {
	if why == "" {
		return w
	}
	w.why = why
	w.it.Disabled(true)
	return w.tip()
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

// emptyWhy 是 when 时的原因（中文原文，这里过 i18n），别的时候为空：只看一个条件的灰项用它。
func emptyWhy(when bool, why string) string {
	if when {
		return i18n.T(why)
	}
	return ""
}

// ctxMenu 给 el 装上右键菜单（mygo PopoverMenus 呈现）。
func ctxMenu(el wui.Element, build func(menu)) {
	h := hook()
	el.ContextMenu(func(m *wui.Menu) { build(newMenu(m, h)) })
}

// selectText 让 el 里的字能选中复制，右键是拷贝、全选；build（可以没有）的几项排在它们上面。
// 菜单要在 Selectable 前面装，选区才接得住它。el 是一块容器：单独一行 wui.Text 和输入框不用这个，mygo 给它们的菜单还管
// 把光标挪到按的地方，换掉就没了，所以它们的右键菜单是 mygo 的样子。
func selectText(el wui.Element, build func(menu)) wui.Element {
	h := hook()
	el.ContextMenu(func(m *wui.Menu) {
		mn := newMenu(m, h)
		if build != nil {
			build(mn)
			m.Separator()
		}
		m.EditItems()
	})
	return el.Selectable()
}

// menuButton 让按钮 b 点击或按键时在下方弹出菜单（mygo PopoverMenus 呈现），返回 b。
func menuButton(b wui.Element, build func(menu)) wui.Element {
	h := hook()
	b.Menu(func(m *wui.Menu) { build(newMenu(m, h)) })
	return b
}

// withWhy 把灰着的原因括在 label 后面（子菜单的标题、按钮的提示）；why 为空原样。
func withWhy(label, why string) string {
	if why == "" {
		return label
	}
	return strings.TrimSuffix(label, "…") + i18n.Paren(why)
}

// cmdItem 加一项命令 id：名字（Command.Short，没有就 Title）、键、红不红都从注册表来，why 是对点中的那个现在不能做的原因。
// 做什么由 Do 定：菜单对着点中的那个，命令对着当前的那个。菜单里另写一份名字或键的由 TestMenuItemsFromCommands 报出来。
func cmdItem(m menu, id, why string) menuItem {
	return cmdItemAs(m, id, app.MenuLabel(id), why)
}

// cmdItemAs 同 cmdItem，名字自己给：写着几项的（"暂存 3 项"）、照现在的样子换说法的（"推送并设置上游"）。
func cmdItemAs(m menu, id, label, why string) menuItem {
	return cmdItemHere(m, id, label, why, true)
}

// cmdItemHere 同 cmdItemAs；here 为假时不标键：点的不是当前的那个（别的组的标签），按了键做的是另一个。
func cmdItemHere(m menu, id, label, why string, here bool) menuItem {
	it := m.Item(label).Why(why)
	if mods, key, ok := app.KeyOf(id); ok && here {
		it.Shortcut(mods, key)
	} else if here {
		it.Keys(app.KeyText(id))
	}
	if app.IsDanger(id) {
		it.Danger()
	}
	return it
}

// cmdItemFor 同 cmdItem；here 见 cmdItemHere。
func cmdItemFor(m menu, id, why string, here bool) menuItem {
	return cmdItemHere(m, id, app.MenuLabel(id), why, here)
}

// onKey 在 el 上（键盘在它里面时）登记命令 id 现在的键，去掉了就不登记。
func onKey(el wui.Element, id string, f func()) {
	if mods, key, ok := app.KeyOf(id); ok {
		el.OnShortcut(mods, key, f)
	}
}
