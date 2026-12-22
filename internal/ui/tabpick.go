package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// tabPickDelay 是按住 ⌃ 多久才画出列表：点一下 ⌃Tab 在两个标签之间来回时不闪一下。
const tabPickDelay = 120 * time.Millisecond

// tabPickMax 是列表最多露出几行，再多在里面滚。
const tabPickMax = 12

// tabPicker 是按住 ⌃ 按 Tab 时窗口中间的标签列表（app/tabswitch.go）：修饰键一松就切到挑中的那个。
// 它不是对话框，不拿键盘：键盘留在编辑器或终端里，⌃Tab 照样走菜单的快捷键，松开后也不用交还。
func tabPicker(set *workspace.Settings, ed app.EdMod, term app.TermMod) {
	h := hook()
	take := func() {
		if ed.PickingTab() && wui.Untrack(h.c.Modifiers)&^wui.Shift == 0 { // ⇧ 只管往回走；窗口失去键盘时修饰键也算松开
			ed.TakeTabPick()
			h.changed()
		}
	}
	onBeat(take) // 从菜单、⌘P 跑的：没按着修饰键，当场切
	wui.Watch(h.c.Modifiers, func(_, _ wui.Modifiers) { take() })
	when(ed.PickingTab, func() {
		drop := act(ed.DropTabPick)
		for _, m := range []wui.Modifiers{wui.Ctrl, wui.Ctrl | wui.Shift} {
			wui.Shortcut(m, wui.KeyEscape, drop)
		}
		shown := wui.NewSignal(false)
		wui.OnCleanup(h.c.After(tabPickDelay, func() { shown.Set(true) }))
		wui.Show(shown.Get, func() {
			wui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Padding(56, 16, 16, 16)).
				PassThrough(true).Children(func() { tabPickList(set, ed, term).OnPressOutside(drop) })
		})
	})
}

// tabPickList 是列表那张卡片。
func tabPickList(set *workspace.Settings, ed app.EdMod, term app.TermMod) wui.Element {
	t := theme()
	tabs := readList(func() []*docs.Doc { ds, _ := ed.TabPick(); return ds })
	at := read(func() int { _, i := ed.TabPick(); return i })
	pick := func(i int) *docs.Doc {
		if ds := tabs.Peek(); i < len(ds) {
			return ds[i]
		}
		return nil
	}
	sel := wui.NewSignal(pick(at.Peek()))
	size := wui.Current().Size()
	card := wui.Column().Style(s.Width(func() float32 { return min(480, max(280, size.Get().Width-32)) }), s.Padding(6), s.Radius(dlgRadius), s.NoShrink(true),
		s.BorderWidth(1), s.BorderColor(t.Border), shadowDialog())
	frostFill(card, overlayBg(t)).Children(func() {
		lk := newListLook(set)
		lk.active = true // 键盘不在列表上，⌃Tab 移的是它
		list := wui.List(tabs, func(d *docs.Doc) *docs.Doc { return d }, func(d *docs.Doc, r wui.ListRow) {
			r.Element().Style(s.Cursor(s.CursorPointer)).OnPressInside(act(func() { ed.TakeTabRow(d) })) // 按着 ⌃，macOS 上点是右键，OnClick 收不到
			lk.row(r, func() { tabPickRow(set, ed, term, d, lk.on(r)) })
		}).Select(sel).KeepFocus().RowHeight(paletteRowH).RowLabel(func(d *docs.Doc) string { return d.Title })
		list.Label(i18n.T("最近用过的标签"))
		lookList(lk, list, true).Style(s.Height(func() float32 { return float32(min(len(tabs.Get()), tabPickMax) * paletteRowH) }), s.NoShrink(true))
		wui.Watch(at.Get, func(i, _ int) {
			sel.Set(pick(i))
			list.ScrollTo(i, 0)
		})
	})
	return card
}

// tabPickRow 是一行：图标、名字、没保存的点，右边灰着写在哪（和“打开的编辑器”一样）。
func tabPickRow(set *workspace.Settings, ed app.EdMod, term app.TermMod, d *docs.Doc, on func() bool) {
	wui.Row().Style(s.Height(paletteRowH), s.Padding(0, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
		docGlyph(set, term, d, on)
		wui.Text(d.Title).Style(s.FontSize(bodyFont), onAccentText(on, theme().Text), keepW(300), oneLine())
		if d.Modified() || app.DiffDirty(d) {
			wui.Box().Style(s.Width(6), s.Height(6), s.Radius(pillRadius), s.NoShrink(true), s.Dynamic(func() s.Attr {
				if on() {
					return s.Background(theme().AccentText)
				}
				return s.Background(theme().TextMuted)
			})).Label(i18n.T("有没保存的改动"))
		}
		wui.Spacer()
		wui.Text(ed.OpenEditorDetail(d)).Style(s.FontSize(noteFont), mutedText(on), cutW()).TruncateMiddle()
	})
}
