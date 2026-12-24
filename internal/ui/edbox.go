package ui

import (
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/uikit"
)

// 这个文件是编辑器里光标旁边开着的那一样（langclient.EditBox）：等语言服务器时转圈，改名框（F2），代码操作的菜单（⌘.）。
// 三种都贴着名字、光标那一行的下面，底下放不下放上面，不盖住那一行。改名框里是真的输入框，键盘在它上面；菜单像补全列表：
// 键盘留在编辑器里，↑ ↓、回车、Esc 归它（boxKeys），打的字拿来筛。

const (
	edRenameW  = 280 // 改名框多宽；名字长就跟着长
	edActionsW = 340 // 代码操作的菜单多宽
	edBoxGap   = 2   // 离那一行多远
	edBoxRows  = 14  // 菜单最多露几行（多的滚着看）
)

// boxKey 是那张卡画什么，换了就重建。
type boxKey struct {
	rename  *langclient.RenameAsk
	actions *langclient.ActionAsk
	wait    string
}

func (p *edPopups) boxKey() boxKey {
	b := p.w.lsp.EditBoxOf(p.w.d)
	if b == nil {
		return boxKey{}
	}
	return boxKey{b.Rename, b.Actions, b.Waiting()}
}

func (p *edPopups) buildBox(k boxKey) {
	switch {
	case k.rename != nil:
		p.renameBox(k.rename)
	case k.actions != nil:
		p.actionMenu(k.actions)
	case k.wait != "":
		card := edCard().Label(k.wait).KeepFocus()
		p.box.show(card)
		card.Children(func() {
			wui.Row().Style(cardPad(), s.Gap(8), s.Align(s.Center)).Children(func() {
				spinner(iconInline)
				cardNote(k.wait)
			})
		})
	}
}

// boxFocus 在改名框没了的时候（改好了、Esc）把键盘还给编辑器。要在建卡的 remake 之前登记：这时卡还在，问得出键盘在不在上面。
func (p *edPopups) boxFocus() {
	wui.Watch(read(p.boxKey).Get, func(_, was boxKey) {
		if was.rename != nil && p.box.on && p.box.el.FocusWithin() {
			p.w.g.Focus()
			p.w.g.Refresh()
		}
	})
}

// boxRect 是那张卡放在哪：贴着 At 那个字，往左挪一点，卡里的字和它对齐。
func (p *edPopups) boxRect(area wui.Rect) wui.Rect {
	b := p.w.lsp.EditBoxOf(p.w.d)
	if b == nil {
		return wui.Rect{}
	}
	at, ok := p.charBox(b.At)
	if !ok {
		return wui.Rect{}
	}
	var w, h float32
	in := float32(cardEdge) // 卡里的字离卡的左边多远
	switch {
	case b.Rename != nil:
		in += fieldPadX
		font := p.w.md.EditorFont()
		w = max(edRenameW, float32(utf8.RuneCountInString(b.Rename.Old()))*font.Size*0.62+2*(cardPadX+fieldPadX)+8)
	case b.Actions != nil:
		w, in = edActionsW, popPad+complPadX+1
	default:
		w, _ = p.box.el.MeasureWithin(unbounded, unbounded)
	}
	w = max(0, min(w, area.W-16))
	if b.Actions != nil {
		h = p.menuHeight(b.Actions)
	} else {
		_, h = p.box.el.MeasureWithin(w, unbounded)
	}
	at.X -= in
	return besideLine(at, area, w, h)
}

// besideLine 是一张 w×h 的卡贴着 at 那一行放在哪：底下放得下、或者底下空得多放底下，不然放上面；空的不够高就矮一些，不盖住那一行。
func besideLine(at, area wui.Rect, w, h float32) wui.Rect {
	above, below := at.Y-edBoxGap, area.H-(at.Y+at.H)-edBoxGap
	r := wui.Rect{X: max(0, min(at.X, area.W-w-8)), W: w}
	if h <= below || below >= above {
		r.H = min(h, max(below, 0))
		r.Y = max(0, at.Y+at.H+edBoxGap)
		return r
	}
	r.H = min(h, above)
	r.Y = min(above, area.H) - r.H
	return r
}

// renameBox 是改名框：编辑器字体的输入框，里面是旧名字、全选着；下面一行小字，名字不行、服务器不肯时写原因。
// 键盘走了（点了别处）就收掉。
func (p *edPopups) renameBox(r *langclient.RenameAsk) {
	w, font := p.w, p.w.md.EditorFont()
	card := edCard().Label(i18n.Tf("重命名 %s", r.Old()))
	p.box.show(card)
	type note struct {
		text string
		bad  bool
	}
	say := read(func() note { str, bad := r.Note(); return note{str, bad} })
	bad := func() bool { return say.Get().bad }
	busy := read(r.Busy)
	card.Style(cardPad(), s.Gap(4)).Children(func() {
		in := textField(bound(r.Input, nil)).ReadOnly(busy).OnSubmit(func() { w.lsp.AcceptRename(r) })
		in.OnTextKey(func(k wui.TextKey) bool {
			if k.Key == wui.KeyEscape && k.Mods == 0 {
				w.lsp.CloseEditBox()
				return true
			}
			return k.Key == wui.KeyTab // 没有别的可去
		})
		badField(in.Label(i18n.T("新名字")).AutoFocus(), bad).
			Style(s.Font(font.Family), s.FontSize(font.Size), s.Height(max(ctlHeight, w.g.RowHeight()+6)), s.NoShrink(true))
		in.SetTextSelection(0, utf8.RuneCountInString(r.Old()))
		wui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			when(busy.Get, func() { spinner(iconInline) })
			wui.Text(func() string { return say.Get().text }).Style(s.FontSize(capFont), s.MinWidth(0), s.Shrink(1), look(func() s.Attr {
				if bad() {
					return s.TextColor(s.Palette.Danger)
				}
				return s.TextColor(s.Palette.TextMuted)
			}))
		})
		had := false
		onBeat(func() {
			switch {
			case in.Focused():
				had = true
			case had && (w.h.c.Root().FocusWithin() || w.h.c.FocusInOverlay()): // 键盘哪也不在时不算走了，见 beat
				w.lsp.CloseEditBox()
				w.h.changed()
			}
		})
	})
}

// menuRowH 是代码操作菜单的行高，和补全列表一样跟着编辑器的字号，不矮过侧栏的行。
func (p *edPopups) menuRowH() float32 { return max(treeRowH, p.w.g.RowHeight()+2) }

// menuHeight 是代码操作的菜单要多高：筛的字一行（没打字没有），每项一行，一项都没有时一句话。
func (p *edPopups) menuHeight(k *langclient.ActionAsk) float32 {
	n := max(1, min(len(k.Rows()), edBoxRows))
	if k.Filter() != "" {
		n++
	}
	return float32(n)*p.menuRowH() + complEdge
}

// menuPage 是 PageUp / PageDown 走几项。
func (p *edPopups) menuPage() int {
	return max(1, int((p.boxRect(p.area()).H-complEdge)/p.menuRowH())-1)
}

// actionMenu 是代码操作的菜单：按组排，组名一行小字；右边是推荐、不能用的原因。
func (p *edPopups) actionMenu(k *langclient.ActionAsk) {
	w, rowH := p.w, p.menuRowH()
	card := edCard().Label(i18n.T("代码操作")).Style(s.Padding(popPad)).KeepFocus() // 按在上面键盘不走，同补全列表
	p.box.show(card)
	rows := readSame(k.Rows)
	lk, scroll := &listLook{inset: true}, wui.NewScrollState()
	lk.scrolls(scroll)
	sel := boundTo(k.Sel, k.Pick)
	line := s.Of(s.Height(rowH), s.PaddingX(complPadX), s.Gap(6), s.Align(s.Center), s.NoShrink(true))
	var list *wui.ListElement[langclient.ActionRow, int]
	card.Children(func() {
		remake(k.Filter, func(text string) {
			if text == "" {
				return
			}
			wui.Row().Style(line).Label(i18n.Tf("筛选：%s", text)).Children(func() {
				wui.Icon(iconSearch).Style(s.FontSize(iconInline), s.TextColor(s.Palette.TextMuted))
				wui.Text(text).Style(s.FontSize(bodyFont), oneLine(), s.Shrink(1))
			})
		})
		when(func() bool { return len(k.Rows()) == 0 }, func() {
			wui.Row().Style(line).Children(func() {
				wui.Text(i18n.T("没有匹配的代码操作")).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), oneLine())
			})
		})
		list = wui.List(rows, func(r langclient.ActionRow) int { return r.Pick }, func(r langclient.ActionRow, row wui.ListRow) {
			if r.Head() {
				actionHead(r, row, line)
				return
			}
			if !r.Off {
				row.Element().Style(s.Cursor(s.CursorPointer))
			}
			row.Element().OnClick(func() { w.lsp.AcceptAction(k, r.Pick) })
			lk.row(row, func() {
				wui.Row().Style(line, s.PaddingRight(func() float32 { return max(complPadX, lk.room()) })).Children(func() { p.actionRow(k, r) })
			})
		}).Select(sel).KeepFocus().RowHeight(rowH).RowLabel(actionLabel)
		lookList(lk, list, true).Style(s.Grow(1), s.MinHeight(0))
	})
	wheel := &uikit.SideScroll{S: scroll}
	wheel.Attach(card, list.Element, func() float32 { return rowH })
	show := func() { list.ScrollTo(sel.Peek(), 0) }
	wui.Watch(sel.Get, func(_, _ int) { show() })
}

// actionHead 是一组的名字，不是第一组时上面一道线。
func actionHead(r langclient.ActionRow, row wui.ListRow, line s.Attr) {
	row.Element().Style(s.Hover(s.Background(s.Transparent)))
	el := wui.Row().Style(line).Children(func() {
		wui.Text(r.Text).Style(s.FontSize(capFont), s.FontWeight(500), s.TextColor(s.Palette.TextMuted), oneLine())
	})
	if !r.First {
		el.Draw(func(p *wui.Painter, rc wui.Rect) {
			p.Fill(wui.Rect{X: rc.X, Y: rc.Y, W: rc.W, H: 1}, lineColor(p.Theme()), 0)
		})
	}
}

// actionRow 是一项操作：标题，右边的灰字；正在要改动的那一项右边转圈。
func (p *edPopups) actionRow(k *langclient.ActionAsk, r langclient.ActionRow) {
	ink, faint := s.TextColor(s.Palette.Text), s.TextColor(s.Palette.TextMuted)
	if r.Off {
		ink = s.TextColor(offInk(theme()))
	}
	hitText(r.Text, r.Hits, 0).Style(s.FontSize(bodyFont), ink, s.MinWidth(0), s.Shrink(1), s.Grow(1))
	when(func() bool { return k.Resolving() == r.Pick }, func() { spinner(iconInline) }, func() {
		if r.Note == "" {
			return
		}
		note := wui.Text(r.Note).Style(s.FontSize(capFont), faint, oneLine(), s.MaxWidth(edActionsW/2), s.NoShrink(true))
		if r.Off {
			note.Tooltip(r.Note) // 服务器写的，可能很长
		}
	})
}

// actionLabel 是读屏念的一行。
func actionLabel(r langclient.ActionRow) string {
	switch {
	case r.Head(), r.Note == "":
		return r.Text
	case r.Off:
		return i18n.Tf("%s，不能用：%s", r.Text, r.Note)
	}
	return r.Text + i18n.Comma() + r.Note
}

// boxKeys 是光标旁边开着东西时编辑器先接的键。等着的时候只有 Esc（不等了）；菜单开着时 ↑ ↓ 选、回车 / Tab 做、
// 打的字拿来筛；左右键、带 ⌘ ⌃ 的、按在别处，都收掉菜单再照平常走。
func (p *edPopups) boxKeys(ev ged.InputEvent) bool {
	b, lsp := p.w.lsp.EditBoxOf(p.w.d), p.w.lsp
	if b == nil {
		return false
	}
	if ev.Kind == ged.InputKeyDown && ev.Key == wui.KeyEscape && ev.Mods == 0 {
		lsp.CloseEditBox()
		return true
	}
	k := b.Actions
	if k == nil {
		return false
	}
	switch ev.Kind {
	case ged.InputText:
		k.Type(ev.Text)
		return true
	case ged.InputCompose:
		k.Compose(ev.Text)
		return true
	case ged.InputKeyDown:
		if ev.Mods&(wui.Super|wui.Ctrl) == 0 {
			switch ev.Key {
			case wui.KeyUp:
				k.Step(-1)
				return true
			case wui.KeyDown:
				k.Step(1)
				return true
			case wui.KeyPageUp:
				k.Page(-p.menuPage())
				return true
			case wui.KeyPageDown:
				k.Page(p.menuPage())
				return true
			case wui.KeyBackspace:
				k.Erase()
				return true
			case wui.KeyEnter, wui.KeyTab:
				if !ev.Repeat { // 按住的 ⏎ 连发的不算，见 skipHeldReturn
					lsp.AcceptAction(k, k.Sel())
				}
				return true
			case wui.KeyLeft, wui.KeyRight, wui.KeyHome, wui.KeyEnd, wui.KeyDelete:
			default:
				return false // 接着来的是打的字
			}
		}
	case ged.InputPointerDown, ged.InputCommand:
	default:
		return false
	}
	lsp.CloseEditBox()
	return false
}
