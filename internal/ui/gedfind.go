package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
)

// 编辑器、Diff、终端右上角的查找条。

// findBarSpec 是查找条一行的参数（gedFindBar 与 termFind 共用）。
type findBarSpec struct {
	text            *wui.Signal[string] // 要找的字；改了以后去找由调用的人管（bound 的 edited）
	label           string              // 输入框的无障碍名字
	reverse         bool                // ↩ / 上箭头找下一处、⇧↩ / 下箭头找上一处（终端往旧输出查）
	prev, next, end func()
	status          func() findStatus
	upTip, downTip  string
}

// findStatus 是找到第几处（从 1 起）、一共几处；more 是多到没记全，searching 是还在找。
type findStatus struct {
	cur, total      int
	more, searching bool
}

// findBarRow 在 row 里画查找条的控件：放大镜、输入框、计数、上下按钮和关闭按钮。返回输入框（给焦点、全选用）。
func findBarRow(row wui.Element, o findBarSpec) *wui.TextInputElement {
	var in *wui.TextInputElement
	row.Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		wui.Icon(iconSearch).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		in = wui.TextInputBase(o.text).Placeholder(i18n.T("查找")).OnSubmit(o.next).OnTextKey(func(k wui.TextKey) bool {
			switch {
			case k.Key == wui.KeyEscape && k.Mods == 0:
				o.end()
			case k.Key == wui.KeyEnter && k.Mods == wui.Shift, !o.reverse && k.Key == wui.KeyG && k.Mods == wui.Shift|wui.Super:
				o.prev()
			case !o.reverse && k.Key == wui.KeyG && k.Mods == wui.Super:
				o.next()
			default:
				return false
			}
			return true
		})
		in.Label(o.label).Style(style.FontSize(bodyFont), style.Width(170), style.PlaceholderColor(placeholderInk(theme())))
		findCount(read(o.status), o.text)
		onUp, onDown := o.prev, o.next
		if o.reverse {
			onUp, onDown = o.next, o.prev
		}
		iconButton(iconChevronUp, o.upTip, onUp)
		iconButton(iconChevron, o.downTip, onDown)
		iconButton(iconClose, i18n.T("关闭查找"), o.end)
	})
	return in
}

// findCount 是输入框后面的“3 / 12”或“没有结果”；没输字时空着。
func findCount(status *wui.Memo[findStatus], text *wui.Signal[string]) {
	none := func() bool { st := status.Get(); return text.Get() != "" && st.total == 0 && !st.searching }
	wui.Text(func() string {
		switch st := status.Get(); {
		case none():
			return i18n.T("没有结果")
		case text.Get() == "" || st.total == 0:
			return ""
		case st.more:
			return i18n.Tf("%d / %d+", st.cur, st.total)
		default:
			return i18n.Tf("%d / %d", st.cur, st.total)
		}
	}).Style(style.FontSize(capFont), style.SingleLine(true), style.MinWidth(52), style.TextAlign(style.End), style.Margin(0, 4, 0, 0), style.Dynamic(func() style.Attr {
		if none() {
			return style.TextColor(style.Palette.Danger)
		}
		return style.TextColor(style.Palette.TextMuted)
	}))
}

// gedFindBar 是 ged 的 Diff、文件编辑器右上角的查找条（label 是输入框的无障碍名字）：敲字就找（不分大小写），↩ / ⌘G 下一处，
// ⇧↩ 上一处，Esc 关掉、键盘回到 Diff。能改的左边多一个箭头，展开替换（VS Code 的查找条那样）。
func gedFindBar(bar wui.Element, g *ged.Diff, label string) {
	f, find := &g.Find, g.Search()
	do := func(fn func()) func() { // 查找的每一步都改了 ged：让它重来一遍
		return func() { fn(); g.Refresh() }
	}
	replacing := func() bool { return f.Replace && g.CanEdit() }
	bar.Style(style.Padding(2, 4, 2, 4), style.Gap(2), style.Align(style.Start), style.Radius(cardRadius), style.Background(style.Palette.Background),
		style.BorderWidth(1), style.BorderColor(style.Palette.Border), shadowFloat()).Children(func() {
		when(g.CanEdit, func() {
			remake(replacing, func(on bool) {
				ic, tip := iconChevronRight, i18n.T("展开替换")
				if on {
					ic, tip = iconChevron, i18n.T("收起替换")
				}
				iconButton(ic, app.Tip(tip, "edit.replace"), func() { f.Replace = !f.Replace; f.FocusWith = f.Replace })
			})
		})
		wui.Column().Style(style.Gap(2)).Children(func() {
			text := bound(func() *string { return &f.Text }, nil)
			in := findBarRow(wui.Row().Style(style.Height(28), style.Padding(0, 0, 0, 6)), findBarSpec{
				text: text, label: label,
				prev: do(func() { find.Step(-1) }), next: do(func() { find.Step(1) }), end: do(find.Close),
				status: func() findStatus {
					cur, n, more := find.Status()
					return findStatus{cur: cur, total: n, more: more}
				},
				upTip: i18n.T("查找上一个（⇧↩）"), downTip: app.Tip(i18n.T("查找下一个"), "edit.findNext"),
			})
			onBeat(func() { // 打了字，或者 ⌘F 又来了一次（选中的字换成要找的）
				if find.Set(f.Text) {
					g.Refresh()
					hook().changed() // 计数跟上
				}
			})
			takeFind(in, &f.Focus, &f.Text)
			when(replacing, func() { replaceRow(g, do) })
		})
	})
}

// takeFind 在 want 置上时把键盘给 in、全选里面的字（text），用掉它。
func takeFind(in *wui.TextInputElement, want *bool, text *string) {
	onBeat(func() {
		if *want {
			*want = false
			in.Focus()
			in.SetTextSelection(0, len([]rune(*text)))
		}
	})
}

// replaceRow 是查找条下面替换的那一行：↩ 替换当前那处、跳到下一处，⌥⌘↩ 全部替换。
func replaceRow(g *ged.Diff, do func(func()) func()) {
	f, find := &g.Find, g.Search()
	one, all := do(func() { find.ReplaceOne() }), do(func() { find.ReplaceAll() })
	wui.Row().Style(style.Height(28), style.Gap(4), style.Align(style.Center), style.Padding(0, 0, 0, 6)).Children(func() {
		wui.Icon(iconReplace).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		in := wui.TextInputBase(bound(func() *string { return &f.With }, nil)).Placeholder(i18n.T("替换")).OnSubmit(one).OnTextKey(func(k wui.TextKey) bool {
			switch {
			case k.Key == wui.KeyEscape && k.Mods == 0:
				do(find.Close)()
			case k.Key == wui.KeyEnter && k.Mods == wui.Super|wui.Alt:
				all()
			default:
				return false
			}
			return true
		})
		in.Label(i18n.T("替换为")).Style(style.FontSize(bodyFont), style.Width(170), style.PlaceholderColor(placeholderInk(theme())))
		takeFind(in, &f.FocusWith, &f.With)
		iconButton(iconReplace, i18n.T("替换（↩）"), one)
		iconButton(iconCheck, i18n.T("全部替换（⌥⌘↩）"), all)
	})
}
