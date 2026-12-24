package ui

import (
	"errors"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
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
	toggles         func()             // 输入框里右边的开关（matchToggles）；nil 没有
	past            func(dir int) bool // 输入框里的 ↑（1，更早的）/ ↓（-1）翻以前找过的，没翻返回假；nil 没有
	extra           func()             // 上下按钮和关闭之间的（在选区里找）；nil 没有
}

// findStatus 是找到第几处（从 1 起）、一共几处；more 是多到没记全，searching 是还在找。
// bad 是没找成（正则写错了、太慢）：写在计数那里的几个字，why 是停在上面看到的原因。replaced 是刚全部替换了几处。
type findStatus struct {
	cur, total      int
	replaced        int
	more, searching bool
	bad, why        string
}

// findBoxW 是查找框、替换框的宽：两个一样宽，上下对齐。窄得摆不下时缩到 findBoxMin。
const (
	findBoxW   = 250
	findBoxMin = 120
)

// findBox 是查找条里的输入框（查找、替换）：和侧栏的搜索框一样有底有边，tools（nil 没有）画在框里右边；bad（nil 不管）时边是红的。
func findBox(text *wui.Signal[string], label, placeholder string, tools func(), bad func() bool) *wui.TextInputElement {
	if tools == nil {
		tools = func() {}
	}
	var in *wui.TextInputElement
	box := boxedField(func() {
		in = textField(text).Placeholder(placeholder)
		in.Label(label).Style(inBox(), style.Height(boxedLineH), style.FontSize(noteFont), style.Grow(1), style.MinWidth(0))
	}, tools).Style(style.Width(findBoxW), style.MinWidth(findBoxMin), style.Shrink(1))
	if bad != nil {
		badField(box, bad)
	}
	return in
}

// findBarRow 在 row 里画查找条的控件：输入框、计数、上下按钮和关闭按钮。返回输入框（给焦点、全选用）。
func findBarRow(row wui.Element, o findBarSpec) *wui.TextInputElement {
	var in *wui.TextInputElement
	row.Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		status := read(o.status)
		in = findBox(o.text, o.label, i18n.T("查找"), o.toggles, func() bool { return o.text.Get() != "" && status.Get().bad != "" })
		in.OnSubmit(o.next).OnTextKey(func(k wui.TextKey) bool {
			switch {
			case k.Key == wui.KeyEscape && k.Mods == 0:
				o.end()
			case k.Key == wui.KeyEnter && k.Mods == wui.Shift, !o.reverse && k.Key == wui.KeyG && k.Mods == wui.Shift|wui.Super:
				o.prev()
			case !o.reverse && k.Key == wui.KeyG && k.Mods == wui.Super:
				o.next()
			case o.past != nil && k.Mods == 0 && k.Key == wui.KeyUp:
				return o.past(1)
			case o.past != nil && k.Mods == 0 && k.Key == wui.KeyDown:
				return o.past(-1)
			default:
				return false
			}
			return true
		})
		findCount(status, o.text)
		onUp, onDown := o.prev, o.next
		if o.reverse {
			onUp, onDown = o.next, o.prev
		}
		iconButton(iconChevronUp, o.upTip, onUp)
		iconButton(iconChevron, o.downTip, onDown)
		if o.extra != nil {
			o.extra()
		}
		iconButton(iconClose, i18n.T("关闭查找"), o.end)
	})
	return in
}

// findCount 是输入框后面的“3 / 12”“没有结果”，刚全部替换完是“换了 12 处”，或者没找成（findStatus.bad）；没输字时空着。
func findCount(status *wui.Memo[findStatus], text *wui.Signal[string]) {
	none := func() bool {
		st := status.Get()
		return text.Get() != "" && st.total == 0 && st.replaced == 0 && !st.searching
	}
	wui.Text(func() string {
		switch st := status.Get(); {
		case st.replaced > 0:
			return i18n.Tf("换了 %d 处", st.replaced)
		case none() && st.bad != "":
			return st.bad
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
	})).Tooltip(func() string { return status.Get().why })
}

// compileFind 是编辑器查找条的 ged.Style.Finder：和搜索页同一套规则（search.Compile）。
func compileFind(text string, by ged.FindOptions) (ged.Finder, error) {
	m, err := search.Compile(search.Query{Text: text, CaseSensitive: by.Case, WholeWord: by.Word, Regexp: by.Regexp})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// gedFindStatus 是 find 现在找到第几处、几处，或者为什么没找成。
func gedFindStatus(find *ged.Search) findStatus {
	cur, n, more := find.Status()
	st := findStatus{cur: cur, total: n, more: more, replaced: find.Replaced()}
	switch err := find.Err(); {
	case errors.Is(err, ged.ErrFindSlow):
		st.bad, st.why = i18n.T("太慢了"), i18n.T("这个正则在这个文件上太慢，没找完")
	case err != nil:
		st.bad, st.why = i18n.T("正则有误"), err.Error()
	}
	return st
}

// gedFindBar 是 ged 的 Diff、文件编辑器右上角的查找条（label 是输入框的无障碍名字）：敲字就找，框里三个开关和搜索页的一样，
// ↩ / ⌘G 下一处，⇧↩ 上一处，↑ ↓ 翻以前找过的，Esc 关掉、键盘回到 Diff。能改的左边多一个箭头，展开替换（VS Code 的查找条那样）。
func gedFindBar(bar wui.Element, g *ged.Diff, label string, act app.SearchMod) {
	f, find := &g.Find, g.Search()
	var walk app.RecentWalk
	now := func() workspace.SearchEntry {
		return workspace.SearchEntry{Text: f.Text, Case: f.Case, Word: f.Word, Regexp: f.Regexp}
	}
	do := func(fn func()) func() { // 查找的每一步都改了 ged：让它重来一遍；找的词记下来，以后 ↑ 翻得到
		return func() {
			act.NoteFind(now())
			walk.Stop()
			fn()
			g.Refresh()
		}
	}
	replacing := func() bool { return f.Replace && g.CanEdit() }
	floatLook(bar.Style(style.Padding(4), style.Gap(4), style.Align(style.Start)), floatPanel).Children(func() {
		when(g.CanEdit, func() {
			remake(replacing, func(on bool) {
				ic, tip := iconChevronRight, i18n.T("展开替换")
				if on {
					ic, tip = iconChevron, i18n.T("收起替换")
				}
				iconButton(ic, app.Tip(tip, "edit.replace"), func() { f.Replace = !f.Replace; f.FocusWith = f.Replace })
			})
		})
		wui.Column().Style(style.Gap(4), style.MinWidth(0), style.Shrink(1)).Children(func() {
			text := bound(func() *string { return &f.Text }, walk.Stop)
			in := findBarRow(wui.Row(), findBarSpec{
				text: text, label: label,
				prev: do(func() { find.Step(-1) }), next: do(func() { find.Step(1) }), end: do(find.Close),
				status: func() findStatus { return gedFindStatus(find) },
				toggles: func() {
					matchToggles(func() *bool { return &f.Case }, func() *bool { return &f.Word }, func() *bool { return &f.Regexp }, walk.Stop)
				},
				past: func(dir int) bool {
					e, ok := walk.Step(act.FindHistory(), now(), dir)
					if ok {
						f.Text, f.FindOptions = e.Text, ged.FindOptions{Case: e.Case, Word: e.Word, Regexp: e.Regexp}
					}
					return ok
				},
				extra: func() {
					toggleButtonWhy(iconInSelection, app.Tip(i18n.T("在选区里查找"), "editor.findInSelection"), find.Scoped, func() string {
						if find.CanScope() {
							return ""
						}
						return i18n.T("先选中要在里面找的几行")
					}, func() { find.ToggleScope(); g.Refresh() })
				},
				upTip: i18n.T("查找上一个（⇧↩）"), downTip: app.Tip(i18n.T("查找下一个"), "edit.findNext"),
			})
			onBeat(func() { // 打了字、按了开关，或者 ⌘F 又来了一次（选中的字换成要找的）
				if find.Set(f.Text) {
					g.Refresh()
					hook().changed() // 计数跟上
				}
			})
			takeFind(in, &f.Focus, &f.Text)
			when(replacing, func() { replaceRow(g, act, do) })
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
func replaceRow(g *ged.Diff, act app.SearchMod, do func(func()) func()) {
	f, find := &g.Find, g.Search()
	with := func(fn func()) func() {
		return do(func() {
			f.KeepCase = act.KeepCase()
			fn()
		})
	}
	one, all := with(func() { find.ReplaceOne() }), with(func() { find.ReplaceAll() })
	wui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		in := findBox(bound(func() *string { return &f.With }, nil), i18n.T("替换为"), i18n.T("替换"), func() { keepCaseToggle(act, nil) }, nil)
		in.OnSubmit(one).OnTextKey(func(k wui.TextKey) bool {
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
		takeFind(in, &f.FocusWith, &f.With)
		linkButton(i18n.T("替换"), i18n.T("替换（↩）")).OnClick(one)
		linkButton(i18n.T("全部替换"), i18n.T("全部替换（⌥⌘↩）")).OnClick(all)
	})
}
