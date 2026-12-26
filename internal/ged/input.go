package ged

import (
	"math"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/words"
)

// 这个文件负责 ged 视图的指针、滚轮与基础键盘输入分发，以及指针坐标到文本位置、双击选词的换算。

func (d *Diff) input(ev InputEvent, s *Style) bool {
	if d.w <= 0 {
		return false
	}
	defer d.leavePairs()
	if ev.Kind == InputKeyDown || ev.Kind == InputPointerDown || ev.Kind == InputScroll {
		d.dwell.end(s)
	}
	switch ev.Kind {
	case InputKeyDown, InputText, InputCommand:
		d.keyed = true
	case InputPointerDown, InputScroll:
		d.keyed = false
	}
	if ev.Kind == InputPointerDown || ev.Kind == InputText || ev.Kind == InputCompose || ev.Kind == InputCommand {
		d.keys.Cancel() // 按了和弦的第一个键以后点了一下、打了字（输入法）、复制粘贴了：不等第二个键了。滚轮不算（惯性滚动还在来）
	}
	if d.carry.armed && (ev.Kind == InputKeyDown || ev.Kind == InputText || ev.Kind == InputCommand) {
		d.putDown() // 拖着的时候按了键：不放了
		if ev.Key == wui.KeyEscape {
			return true
		}
	}
	g := d.geomNow(s)
	inBar := ev.X >= g.ruler.X && g.content+d.tail(g) > g.h
	onH := 0
	if !inBar {
		onH = d.vp.hbarAt(ev.X, ev.Y, g)
	}
	if took, handled := d.vp.hinput(ev, g); handled {
		return took
	}
	if took, handled := d.split.input(ev, g, inBar); handled {
		return took
	}
	// 查找条、改动上那排按钮压在小地图上面（都靠右）：先看它们，不然点 × / ↑ / ↓ 被小地图当成按在滑块外，滚走了、按钮没点到。
	// 正拖着小地图的滑块路过它们时照旧归小地图；正按着拖选字、选行（pulling）路过它们、路过小地图时照旧归选择——
	// 不然选到那里就不跟着指针了，在它们上面松开还收不到（selecting 一直留着，松开以后指针一动还在选）。
	// 按下不算：按在它们上面的总归它们。
	// 键盘的事件也带着指针的位置，不看：刚点了“丢弃这一块”、指针还停在上面时，⌘Z 和打字照样归视图。
	pulling := (d.selecting || d.picking || d.carry.armed) && ev.Kind != InputPointerDown
	if onPointer(ev) && !d.vp.drag && !d.mm.drag && !pulling && (d.barBox.W > 0 && d.barBox.Contains(wui.Point{X: ev.X, Y: ev.Y}) ||
		d.search.box.W > 0 && d.search.box.Contains(wui.Point{X: ev.X, Y: ev.Y})) {
		d.mm.on = false
		return false // 在改动上那排按钮上：归按钮，指针下的那处改动不变
	}
	if !pulling {
		if took, handled := d.mm.input(ev, g); handled {
			return took
		}
	}
	if !d.vp.drag && !pulling {
		if took, handled := d.sticky.input(ev, g); handled {
			return took
		} else if took {
			return true
		}
	}
	if took, handled := d.menu.input(ev, g, s); handled {
		return took
	}
	if d.plain && s.Keys != nil && (ev.Kind == InputKeyDown || ev.Kind == InputText || ev.Kind == InputPointerDown) && s.Keys(ev) {
		return true // 单栏编辑器和 mygo 的一样：键、字、按下先给外面（片段的 Tab、⇧⌥F 和它跟着打出的 Ï……）
	}
	if took, handled := d.editInput(ev, g, s); handled {
		return took
	}
	e := received{InputEvent: ev, d: d, g: g, s: s}
	switch ev.Kind {
	case InputKeyDown:
		return e.key()
	case InputCommand:
		return e.menuCommand()
	case InputScroll:
		return e.scroll()
	case InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		if inBar {
			d.vp.grab(ev.Y, g)
			return true
		}
		return e.press()
	case InputPointerMove:
		if d.vp.drag {
			d.ScrollY = d.vp.bar(g).OffsetAt(ev.Y - d.vp.dragOff)
			d.vp.clamp(g)
			return true
		}
		if d.carry.armed {
			d.carryTo(wui.Point{X: ev.X, Y: ev.Y}, ev.Mods, g, s)
			return true
		}
		if pulling {
			d.pull(wui.Point{X: ev.X, Y: ev.Y}, g, s)
			return true
		}
		return e.hover(inBar, onH)
	case InputPointerUp:
		if d.carry.armed {
			if ev.Canceled {
				d.putDown()
				return true
			}
			d.carryTo(wui.Point{X: ev.X, Y: ev.Y}, ev.Mods, g, s)
			d.letGo()
			return true
		}
		if d.vp.drag || pulling {
			d.vp.drag = false
			d.drop()
			if len(d.extra) > 0 { // ⌥ 拖着选的盖住了别的光标：并起来
				d.place(d.snapSel(), len(d.extra))
			}
			return true
		}
	}
	return false
}

// received 是视图正在处理的一个输入，没有别的（滚动条、小地图、菜单、编辑……）接的。
type received struct {
	InputEvent
	d *Diff
	g geom
	s *Style
}

// key 是视图有键盘焦点时按下的键。
func (e received) key() bool {
	d, s := e.d, e.s
	cmd := editor.NoCommand
	if d.compose == "" { // 输入法正拼着字：键归它
		if first := d.keys.Pending(); first.Key != 0 && s.Chord != nil && e.Key != wui.KeyUnknown {
			if s.Chord(first, text.Binding{Mods: e.Mods & (wui.Shift | wui.Ctrl | wui.Alt | wui.Super), Key: e.Key}) {
				d.keys.Cancel()
				return true
			}
		}
		cmd = d.keys.lookup(e.InputEvent, s, d.plain)
	}
	if !d.plain && (cmd == text.ChordPending || cmd == text.ChordDropped || text.ForDiff(cmd)) { // 有没有光标、新的一边是不是空的都一样
		return d.changeCommand(cmd, s)
	}
	if c, ok := d.caret(s); ok { // 就地编辑：方向键挪光标、退格删字……打字的键不接，字跟着来
		if d.compose == "" && d.exec(cmd, c, e.g, s) {
			d.vp.clamp(e.g)
			return true
		}
		if e.Mods&(wui.Super|wui.Ctrl) == 0 && e.Key != wui.KeyEscape {
			return false
		}
	} else if d.editable && (cmd == editor.Undo || cmd == editor.Redo) { // 还没放光标：丢弃了一处，接着 ⌘Z
		d.undo(s, cmd == editor.Redo)
		d.vp.clamp(e.g)
		return true
	} else if !d.plain && (cmd == editor.NextHunk || cmd == editor.PreviousHunk) { // 只看的也能用编辑器那组键跳改动
		return s.Fallback != nil && s.Fallback(cmd)
	}
	if !d.plain && s.Keys != nil && s.Keys(e.InputEvent) {
		return true
	}
	if e.scrollKey() {
		return true
	}
	if s.Denied != nil && s.Buf == nil && d.sel.side == 1 && typingKey(e.InputEvent) { // 点进新的一边就打字：说为什么改不了
		s.Denied()
		return true
	}
	return false
}

// menuCommand 是编辑菜单的命令里只看也能做的（改字的在 editInput）。
func (e received) menuCommand() bool {
	d, s := e.d, e.s
	switch e.Text {
	case "copy":
		c, ok := d.copied(s)
		if !ok || s.Copy == nil {
			return false
		}
		s.Copy(c)
		return true
	case "selectAll":
		d.collapse()
		d.SelectAll(d.side)
		return true
	}
	return false
}

// scroll 是滚轮、触控板：竖着的滚轮滑过去（glide.go），别的直接挪。
func (e received) scroll() bool {
	d, g := e.d, e.g
	y, x := d.ScrollY, d.scrollX
	glided := false
	switch {
	case e.DY == 0:
	case !e.Precise && !d.vp.still: // 滚轮一格：这一帧先不挪
		glided = d.vp.wheel(e.DY, g)
	default:
		d.vp.glide.on = false
		d.ScrollY += e.DY
	}
	side := g.paneAt(e.X)
	if d.unified {
		side = d.side
	}
	d.scrollX[side] += e.DX
	d.vp.clamp(g)
	return glided || d.ScrollY != y || d.scrollX != x
}

// press 是在正文、行号上按下左键：行号那块和折叠条先看，剩下的放光标、选字。
func (e received) press() bool {
	d, g := e.d, e.g
	d.focus = true
	d.goalX, d.goals = -1, nil
	d.hist.cut()
	i := d.vp.rowAt(e.Y, g)
	if d.plain && i >= 0 && e.pressGutter(d.row(i).New) {
		return true
	}
	if i >= 0 && d.coll.ExpandMore(i, d.foldZone(i, e.X, g)) {
		d.hoverZ = 0
		return true
	}
	if i >= 0 {
		d.nav.pick(i)
	}
	side := g.paneAt(e.X)
	if d.unified && i >= 0 {
		side = rowSide(d.row(i))
	}
	d.side = side
	if !e.pickLine(i, side) {
		p, tail := d.spotAt(e.X, e.Y, side, g, e.s)
		if e.Clicks == 1 && e.Mods&(wui.Super|wui.Shift|wui.Alt|wui.Ctrl) == 0 && d.onPicked(e.X, e.Y, side, p, tail, g, e.s) {
			d.lift(wui.Point{X: e.X, Y: e.Y}, selection{side: side, a: p, b: p, tail: tail})
			return true
		}
		e.pressText(side, p, tail)
	}
	return true
}

// pressGutter 是单栏编辑器里按在第 line 行的“⋯”、折叠箭头、行号上；按的不是这些时返回 false。
func (e received) pressGutter(line int) bool {
	d, g, s := e.d, e.g, e.s
	if head, ok := d.fold.ellipsisAt(e.X, e.Y); ok {
		d.fold.unfold(head)
		return true
	}
	if d.fold.inGutter(e.X, g) && d.fold.toggle(line) {
		return true
	}
	return s.GutterClick != nil && e.X < g.paneX[1]+g.textX && e.Mods == 0 && e.Clicks == 1 && s.GutterClick(line)
}

// pressText 是在 side 那边的 p 按下：放光标、选词、选行，⇧ 接着选，⌥ 多加一个光标（点着已经有的那个时去掉它），
// ⌥⇧ 拖出方的一块，⌘ 跳到定义。
func (e received) pressText(side int, p pos, tail bool) {
	d, s := e.d, e.s
	mods := e.Mods & (wui.Super | wui.Shift | wui.Alt | wui.Ctrl)
	if d.plain && s.Definition != nil && mods == wui.Super && e.Clicks == 1 {
		d.sel, d.extra = selection{side: 1, a: p, b: p}, nil // 光标放过去，跳到那个名字的定义
		s.Definition(p.line, p.off)
		return
	}
	defer d.noteSel(d.snapSel())
	d.wordy = nil
	c := selection{side: side, a: p, b: p, tail: tail}
	d.selecting, d.unit, d.corner = true, dragChars, 0
	switch {
	case e.Clicks == 2:
		c, d.unit = d.wordAt(side, d.under(e.X, side, p, tail, e.g, s)), dragWords
	case e.Clicks >= 3:
		c, d.unit = d.lineAt(side, p.line), dragLines
	}
	d.held = c
	if many := d.buf != nil && side == 1; many && mods == wui.Alt && d.sel.side == 1 {
		if e.Clicks == 1 && d.dropCursor(p) {
			d.selecting = false
			return
		}
		all := append(d.snapSel(), c) // 拖着选的是新的这个
		d.setCursors(all, len(all)-1)
		d.reveal = false
		return
	} else if many && mods == wui.Alt|wui.Shift {
		d.collapse()
		d.sel, d.held = selection{side: 1, a: p, b: p, tail: tail}, selection{side: 1, a: p, b: p, tail: tail}
		d.unit, d.corner = dragBlock, max(0, e.X-(e.g.paneX[1]+e.g.textX)+d.scrollX[1])
		return
	}
	if mods&wui.Shift != 0 && d.sel.side == side && d.sel != (selection{}) { // 从原来的起点（没选字时是光标）选到这
		d.sel.b, d.sel.tail, d.unit = p, tail, dragChars
		return
	}
	if mods&wui.Shift == 0 {
		d.collapse()
	}
	d.sel = c
}

// lineAt 是 side 那边的第 line 行连着行尾的换行；最后一行停在行尾。
func (d *diffLayer) lineAt(side, line int) selection {
	end := pos{line + 1, 0}
	if lines := d.lines[side]; end.line >= len(lines) {
		end = pos{line, 0}
		if line < len(lines) {
			end.off = len(lines[line])
		}
	}
	return selection{side: side, a: pos{line, 0}, b: end}
}

// hover 是指针没按着挪动：记下它在哪（inBar 在竖滚动条上，onH 在哪边的横滚动条上），要重画时返回 true。
func (e received) hover(inBar bool, onH int) bool {
	d, g, s := e.d, e.g, e.s
	row := d.vp.rowAt(e.Y, g)
	inBar = inBar || onH > 0 // 横滚动条上和竖的一样：不算在行上
	if s.Hover != nil || s.NoteHover != nil {
		d.dwell.track(e.X, e.Y, row, inBar, g, s)
	}
	if on := d.plain && !inBar && row >= 0 && e.X < g.textX; on != d.fold.hover {
		d.fold.hover = on
		d.hover = row
		return true
	}
	gutter := !inBar && s.canPick() && g.inGutter(e.X)
	zone := 0
	if row >= 0 && !inBar {
		zone = d.foldZone(row, e.X, g)
	}
	if row == d.hover && inBar == d.onBar && onH == d.vp.hover && gutter == d.gutter && zone == d.hoverZ {
		return false
	}
	d.hover, d.onBar, d.vp.hover, d.gutter, d.hoverZ = row, inBar, onH, gutter, zone
	return true
}

// pickLine 是按在行号上：选那一行（⇧ 点从起点选到这，同一边才算），接着拖动扩大。按的不是行号、那边是空行、
// 不能选行时返回 false，照选字走。
func (e received) pickLine(i, side int) bool {
	d, s := e.d, e.s
	if !s.canPick() || i < 0 || d.row(i).Kind == Fold || !e.g.inGutter(e.X) {
		return false
	}
	line := lineOf(d.row(i), side)
	if line < 0 {
		return false
	}
	d.sel = selection{}
	ls, a, b, ok := s.Lines()
	if e.Mods&wui.Shift != 0 && ok && ls == side {
		if d.anchor < a || d.anchor > b { // 不是在这里选的（mygo 那个 Diff 选的、或者换过）：从原来的头算
			d.anchor = a
		}
	} else {
		d.anchor = line
	}
	d.lsel = lineSel{side: side, a: min(d.anchor, line), b: max(d.anchor, line), ok: true}
	s.SetLines(side, d.anchor, line, true)
	d.picking = true
	return true
}

// scrollKey 是视图自己接的键：↑ ↓ 一行，翻页、空格一屏，Home / End、⌘↑ / ⌘↓ 到头尾，← → 横着滚上次按的那边，
// Esc 取消选中的字，没有选中的字时取消选中的行。
func (e received) scrollKey() bool {
	d, g, s := e.d, e.g, e.s
	page := max(g.lh, g.h-2*g.lh)
	cmd := e.Mods&wui.Super != 0
	switch {
	case e.Key == wui.KeyEscape && e.Mods == 0:
		if !d.sel.empty() {
			d.sel = selection{}
			return true
		}
		if s.canPick() {
			if _, _, _, ok := s.Lines(); ok {
				s.SetLines(0, 0, 0, false)
				d.anchor = -1
				return true
			}
		}
		if !d.plain && d.buf != nil && d.sel.side == 1 { // Diff 里收掉光标：回到只看，J / K 又是跳改动
			d.collapse()
			d.sel = selection{}
			return true
		}
		return false
	case e.Key == wui.KeyHome || cmd && e.Key == wui.KeyUp:
		d.ScrollY = 0
	case e.Key == wui.KeyEnd || cmd && e.Key == wui.KeyDown:
		d.ScrollY = g.content
	case e.Mods&^wui.Shift != 0:
		return false
	case e.Key == wui.KeyUp:
		d.ScrollY -= g.lh
	case e.Key == wui.KeyDown:
		d.ScrollY += g.lh
	case e.Key == wui.KeyPageUp || e.Key == wui.KeySpace && e.Mods&wui.Shift != 0:
		d.ScrollY -= page
	case e.Key == wui.KeyPageDown || e.Key == wui.KeySpace:
		d.ScrollY += page
	case e.Key == wui.KeyLeft:
		d.scrollX[d.side] -= 4 * g.cw
	case e.Key == wui.KeyRight:
		d.scrollX[d.side] += 4 * g.cw
	default:
		return false
	}
	d.vp.clamp(g)
	return true
}

// onPointer 是按下、挪动、松开指针（不算滚轮）。
func onPointer(ev InputEvent) bool {
	return ev.Kind == InputPointerDown || ev.Kind == InputPointerMove || ev.Kind == InputPointerUp
}

// typingKey 是会改字的键（字母、数字、标点、退格、回车），修饰键最多 ⇧。
func typingKey(ev InputEvent) bool {
	if ev.Mods&(wui.Super|wui.Ctrl|wui.Alt) != 0 {
		return false
	}
	switch ev.Key {
	case wui.KeyBackspace, wui.KeyDelete, wui.KeyEnter:
		return true
	}
	return ev.Key >= wui.KeyA && ev.Key <= wui.KeyZ || ev.Key >= wui.Key0 && ev.Key <= wui.Key9
}

// posAt 是视图里 (x, y) 在 side 那边对着的位置：对面多出来的空行算下一行的开头，折叠条算折起来的第一行开头。
func (d *Diff) posAt(x, y float32, side int, g geom, s *Style) pos {
	p, _ := d.spotAt(x, y, side, g, s)
	return p
}

// spotAt 同 posAt；点在软换行折行处右边的空白里时 tail 为真（见 selection）。
func (d *Diff) spotAt(x, y float32, side int, g geom, s *Style) (p pos, tail bool) {
	lines := d.lines[side]
	if len(lines) == 0 || d.nrows() == 0 || g.lh <= 0 {
		return pos{}, false
	}
	end := func() (pos, bool) { last := len(lines) - 1; return pos{last, len(clean(lines[last]))}, false }
	v := int(math.Floor(float64((y + d.ScrollY) / g.lh)))
	i := 0
	if v >= 0 {
		i = d.wrap.rowIndex(v)
	}
	if i >= d.nrows() {
		return end()
	}
	row := d.row(i)
	if row.Kind == Fold {
		return pos{lineOf(row, side), 0}, false
	}
	line := lineOf(row, side)
	if line < 0 {
		for j := i + 1; j < d.nrows(); j++ {
			if l := lineOf(d.row(j), side); l >= 0 {
				return pos{l, 0}, false
			}
		}
		return end()
	}
	l := d.cache.line(side, line, s)
	tx := x - (g.paneX[side] + g.textX) + d.scrollX[side]
	k := 0 // 折出来的第几行
	if v >= 0 {
		k = min(v-d.wrap.top(i), l.n-1)
	}
	if tx <= 0 && k == 0 {
		return pos{line, 0}, false
	}
	off, tail := l.indexOnRow(k, tx)
	if d.composing(side, line) { // 排的是插着拼的字的那一行：换回缓冲区里的位置，落在拼着的字上算光标那里
		if o := min(d.sel.b.off, len(clean(lines[line]))); off > o {
			off = max(o, off-len(d.compose))
		}
	}
	return pos{line, off}, tail
}

// wordAt 是 p 所在的那个词（p 在行尾时是空的）。
func (d *diffLayer) wordAt(side int, p pos) selection {
	src := clean(d.lines[side][p.line])
	if p.off < 0 || p.off >= len(src) {
		return selection{side: side, a: p, b: p}
	}
	a, b := words.At(src, runeFloor(src, p.off))
	return selection{side: side, a: pos{p.line, a}, b: pos{p.line, b}}
}
