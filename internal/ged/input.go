package ged

import (
	"math"
	"slices"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
)

// 这个文件负责 ged 视图的指针、滚轮与基础键盘输入分发，以及指针坐标到文本位置、双击选词的换算。

func (d *Diff) input(ev wui.InputEvent, s *Style) bool {
	if d.w <= 0 {
		return false
	}
	if ev.Kind == wui.InputKeyDown || ev.Kind == wui.InputPointerDown || ev.Kind == wui.InputScroll {
		d.dwell.end(s)
	}
	switch ev.Kind {
	case wui.InputKeyDown, wui.InputText, wui.InputCommand:
		d.keyed = true
	case wui.InputPointerDown, wui.InputScroll:
		d.keyed = false
	}
	if ev.Kind == wui.InputPointerDown || ev.Kind == wui.InputText || ev.Kind == wui.InputCompose {
		d.keys.cancel() // 按了和弦的第一个键以后点了一下、打了字（输入法）：不等第二个键了。滚轮不算（惯性滚动还在来）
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
	pulling := (d.selecting || d.picking) && ev.Kind != wui.InputPointerDown
	if onPointer(ev) && !d.vp.drag && !d.mm.drag && !pulling && (d.barBox.W > 0 && d.barBox.Contains(ev.X, ev.Y) ||
		d.search.box.W > 0 && d.search.box.Contains(ev.X, ev.Y)) {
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
	if d.plain && s.Keys != nil && (ev.Kind == wui.InputKeyDown || ev.Kind == wui.InputText || ev.Kind == wui.InputPointerDown) && s.Keys(ev) {
		return true // 单栏编辑器和 mygo 的一样：键、字、按下先给外面（片段的 Tab、⇧⌥F 和它跟着打出的 Ï……）
	}
	if took, handled := d.editInput(ev, g, s); handled {
		return took
	}
	switch ev.Kind {
	case wui.InputKeyDown:
		if _, ok := d.caret(s); ok { // 就地编辑：方向键挪光标、退格删字……打字的键不接，字跟着来
			if d.editKey(ev, g, s) {
				return true
			}
			if ev.Mods&(wui.Super|wui.Ctrl) == 0 && ev.Key != wui.KeyEscape {
				return false
			}
		}
		if !d.plain && s.Keys != nil && s.Keys(ev) {
			return true
		}
		if d.onKey(ev, g, s) {
			return true
		}
		if s.Denied != nil && s.Buf == nil && d.sel.side == 1 && typingKey(ev) { // 点进新的一边就打字：说为什么改不了
			s.Denied()
			return true
		}
		return false
	case wui.InputCommand:
		switch ev.Text {
		case "copy":
			t := d.copyText(d.snapSel())
			if t == "" || s.Copy == nil {
				return false
			}
			s.Copy(t)
			return true
		case "selectAll":
			d.collapse()
			d.SelectAll(d.side)
			return true
		}
		return false
	case wui.InputScroll:
		y, x := d.ScrollY, d.scrollX
		glided := false
		switch {
		case ev.DY == 0:
		case !ev.Precise && !d.vp.still: // 滚轮一格：滑过去（glide.go），这一帧先不挪
			glided = d.vp.wheel(ev.DY, g)
		default:
			d.vp.glide.on = false
			d.ScrollY += ev.DY
		}
		side := g.paneAt(ev.X)
		if d.unified {
			side = d.side
		}
		d.scrollX[side] += ev.DX
		d.vp.clamp(g)
		return glided || d.ScrollY != y || d.scrollX != x
	case wui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		if inBar {
			sb := d.vp.bar(g)
			start, n := sb.Thumb()
			if ev.Y >= start && ev.Y < start+n {
				d.vp.dragOff = ev.Y - start
			} else {
				d.vp.dragOff = n / 2
				d.ScrollY = sb.OffsetAt(ev.Y - d.vp.dragOff)
				d.vp.clamp(g)
			}
			d.vp.drag = true
			return true
		}
		d.focus = true
		d.goalX = -1
		d.hist.cut()
		i := d.vp.rowAt(ev.Y, g)
		if d.plain && i >= 0 {
			if line, ok := d.fold.ellipsisAt(ev.X, ev.Y); ok {
				d.fold.unfold(line)
				return true
			}
			if d.fold.inGutter(ev.X, g) && d.fold.toggle(d.row(i).New) {
				return true
			}
			if s.GutterClick != nil && ev.X < g.paneX[1]+g.textX && ev.Mods == 0 && ev.Clicks == 1 && s.GutterClick(d.row(i).New) {
				return true
			}
		}
		if i >= 0 && d.coll.ExpandMore(i, d.foldZone(i, ev.X, g)) {
			d.hoverZ = 0
			return true
		}
		d.nav.pick(i)
		side := g.paneAt(ev.X)
		if d.unified && i >= 0 {
			side = rowSide(d.row(i))
		}
		d.side = side
		if d.pickLine(ev, i, side, g, s) {
			return true
		}
		p := d.posAt(ev.X, ev.Y, side, g, s)
		if d.plain && s.Definition != nil && ev.Mods&(wui.Super|wui.Shift|wui.Alt|wui.Ctrl) == wui.Super && ev.Clicks == 1 {
			d.sel, d.extra = selection{side: 1, a: p, b: p}, nil // ⌘点：光标放过去，跳到那个名字的定义
			s.Definition(p.line, p.off)
			return true
		}
		before := d.snapSel()
		defer d.noteSel(before)
		if d.buf != nil && d.sel.side == 1 && side == 1 && ev.Mods&(wui.Super|wui.Shift|wui.Alt|wui.Ctrl) == wui.Alt && ev.Clicks == 1 {
			d.extra = append(d.extra, d.sel) // ⌥点：多加一个光标（拖着选的是新的这个）
			all := append(slices.Clone(d.extra), selection{side: 1, a: p, b: p})
			d.setCursors(all, len(all)-1)
			d.reveal = false
			d.selecting = true
			return true
		}
		if ev.Mods&wui.Shift == 0 {
			d.collapse()
		}
		switch {
		case ev.Mods&wui.Shift != 0 && !d.sel.empty() && d.sel.side == side: // ⇧ 点：从原来的起点选到这
			d.sel.b = p
		case ev.Clicks == 2: // 双击选一个词
			d.sel = d.wordAt(side, p)
		case ev.Clicks >= 3: // 三击选一行（连着行尾的换行；最后一行停在行尾）
			end := pos{p.line + 1, 0}
			if end.line >= len(d.lines[side]) {
				end = pos{p.line, 0}
				if p.line >= 0 && p.line < len(d.lines[side]) {
					end.off = len(d.lines[side][p.line])
				}
			}
			d.sel = selection{side: side, a: pos{p.line, 0}, b: end}
		default:
			d.sel = selection{side: side, a: p, b: p}
		}
		d.selecting = true
		return true
	case wui.InputPointerMove:
		if d.vp.drag {
			d.ScrollY = d.vp.bar(g).OffsetAt(ev.Y - d.vp.dragOff)
			d.vp.clamp(g)
			return true
		}
		if d.picking {
			if ev.Y < 0 {
				d.ScrollY += ev.Y
			} else if ev.Y > g.h {
				d.ScrollY += ev.Y - g.h
			}
			d.vp.clamp(g)
			if i := d.vp.rowAt(min(max(ev.Y, 0), g.h-1), g); i >= 0 && d.row(i).Kind != Fold {
				if line := lineOf(d.row(i), d.lsel.side); line >= 0 && d.anchor >= 0 {
					s.SetLines(d.lsel.side, d.anchor, line, true)
				}
			}
			return true
		}
		if d.selecting {
			// 拖出视图上下边时跟着滚（只在指针动的时候滚）
			if ev.Y < 0 {
				d.ScrollY += ev.Y
			} else if ev.Y > g.h {
				d.ScrollY += ev.Y - g.h
			}
			// 拖出那边正文的左右边时横着跟着滚（两边一起，clamp 对齐）
			sx := d.sel.side
			left, right := g.paneX[d.sel.side]+g.textX, g.paneX[d.sel.side]+g.paneW[d.sel.side]
			if d.sel.side == 1 || d.unified {
				right -= g.right
			}
			if ev.X < left {
				d.scrollX[sx] -= left - ev.X
			} else if ev.X > right {
				d.scrollX[sx] += ev.X - right
			}
			d.vp.clamp(g)
			x := min(max(ev.X, g.paneX[d.sel.side]), right-1)
			d.sel.b = d.posAt(x, min(max(ev.Y, 0), g.h-1), d.sel.side, g, s)
			return true
		}
		hv := d.vp.rowAt(ev.Y, g)
		inBar = inBar || onH > 0 // 横滚动条上和竖的一样：不算在行上
		if s.Hover != nil || s.NoteHover != nil {
			d.dwell.track(ev.X, ev.Y, hv, inBar, g, s)
		}
		if gh := d.plain && !inBar && hv >= 0 && ev.X < g.textX; gh != d.fold.hover {
			d.fold.hover = gh
			d.hover = hv
			return true
		}
		gut := !inBar && s.canPick() && g.inGutter(ev.X)
		z := 0
		if hv >= 0 && !inBar {
			z = d.foldZone(hv, ev.X, g)
		}
		if hv != d.hover || inBar != d.onBar || onH != d.vp.hover || gut != d.gutter || z != d.hoverZ {
			d.hover, d.onBar, d.vp.hover, d.gutter, d.hoverZ = hv, inBar, onH, gut, z
			return true
		}
	case wui.InputPointerUp:
		if d.vp.drag || d.selecting || d.picking {
			d.vp.drag, d.selecting, d.picking = false, false, false
			return true
		}
	}
	return false
}

// pickLine 是按在行号上：选那一行（⇧ 点从起点选到这，同一边才算），接着拖动扩大。按的不是行号、那边是空行、
// 不能选行时返回 false，照选字走。
func (d *Diff) pickLine(ev wui.InputEvent, i, side int, g geom, s *Style) bool {
	if !s.canPick() || i < 0 || d.row(i).Kind == Fold || !g.inGutter(ev.X) {
		return false
	}
	line := lineOf(d.row(i), side)
	if line < 0 {
		return false
	}
	d.sel = selection{}
	ls, a, b, ok := s.Lines()
	if ev.Mods&wui.Shift != 0 && ok && ls == side {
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

// onKey 是视图自己接的键：↑ ↓ 一行，翻页、空格一屏，Home / End、⌘↑ / ⌘↓ 到头尾，← → 横着滚上次按的那边，
// Esc 取消选中的字，没有选中的字时取消选中的行。
func (d *Diff) onKey(ev wui.InputEvent, g geom, s *Style) bool {
	page := max(g.lh, g.h-2*g.lh)
	cmd := ev.Mods&wui.Super != 0
	switch {
	case ev.Key == wui.KeyEscape && ev.Mods == 0:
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
	case ev.Key == wui.KeyHome || cmd && ev.Key == wui.KeyUp:
		d.ScrollY = 0
	case ev.Key == wui.KeyEnd || cmd && ev.Key == wui.KeyDown:
		d.ScrollY = g.content
	case ev.Mods&^wui.Shift != 0:
		return false
	case ev.Key == wui.KeyUp:
		d.ScrollY -= g.lh
	case ev.Key == wui.KeyDown:
		d.ScrollY += g.lh
	case ev.Key == wui.KeyPageUp || ev.Key == wui.KeySpace && ev.Mods&wui.Shift != 0:
		d.ScrollY -= page
	case ev.Key == wui.KeyPageDown || ev.Key == wui.KeySpace:
		d.ScrollY += page
	case ev.Key == wui.KeyLeft:
		d.scrollX[d.side] -= 4 * g.cw
	case ev.Key == wui.KeyRight:
		d.scrollX[d.side] += 4 * g.cw
	default:
		return false
	}
	d.vp.clamp(g)
	return true
}

// onPointer 是按下、挪动、松开指针（不算滚轮）。
func onPointer(ev wui.InputEvent) bool {
	return ev.Kind == wui.InputPointerDown || ev.Kind == wui.InputPointerMove || ev.Kind == wui.InputPointerUp
}

// typingKey 是会改字的键（字母、数字、标点、退格、回车），修饰键最多 ⇧。
func typingKey(ev wui.InputEvent) bool {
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
	lines := d.lines[side]
	if len(lines) == 0 || d.nrows() == 0 || g.lh <= 0 {
		return pos{}
	}
	end := func() pos { last := len(lines) - 1; return pos{last, len(clean(lines[last]))} }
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
		return pos{lineOf(row, side), 0}
	}
	line := lineOf(row, side)
	if line < 0 {
		for j := i + 1; j < d.nrows(); j++ {
			if l := lineOf(d.row(j), side); l >= 0 {
				return pos{l, 0}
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
		return pos{line, 0}
	}
	return pos{line, l.byteAt(l.l.IndexAt(wui.Point{X: max(tx, 0), Y: (float32(k) + 0.5) * l.lt}))}
}

// wordAt 是 p 所在的那个词（局部扫描，与 linediff.Tokens 三类语义完全一致：字母数字下划线连成一个，空白连成一个，
// 标点与中日韩每个字符一个；O(wordLen) 零分配）。
func (d *diffLayer) wordAt(side int, p pos) selection {
	src := clean(d.lines[side][p.line])
	if p.off < 0 || p.off >= len(src) {
		return selection{side: side, a: p, b: p}
	}
	start := runeFloor(src, p.off)
	r, w := utf8.DecodeRuneInString(src[start:])
	cls := tokenClass(r)
	a, b := start, start+w
	if cls != 0 {
		for a > 0 {
			pr, pw := utf8.DecodeLastRuneInString(src[:a])
			if tokenClass(pr) != cls {
				break
			}
			a -= pw
		}
		for b < len(src) {
			nr, nw := utf8.DecodeRuneInString(src[b:])
			if tokenClass(nr) != cls {
				break
			}
			b += nw
		}
	}
	return selection{side: side, a: pos{p.line, a}, b: pos{p.line, b}}
}
