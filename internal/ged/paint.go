package ged

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 这个文件负责 ged 视图的整帧绘制：正文行、改动与词级高亮、选区、空白符、光标、斜线填充、折叠条与概览标尺。

func (d *Diff) paint(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	d.until, d.behind = time.Now().Add(tokBudget), false
	defer func() {
		if d.behind { // 有行没分到词：下一帧接着分、重画
			p.RepaintNext()
		}
	}()
	if d.cache.restyle(s) { // 换了字体、深浅色、括号的颜色：排好的字作废
		d.mm.lines = nil
		d.wrap.topsDirty, d.wrap.etopsDirty = true, true
	}
	d.occ.text = d.occ.pick()
	d.brkOK = false
	if d.buf != nil && d.focused && d.sel.side == 1 && d.sel.empty() && len(d.lines[1]) > 0 {
		at, m, ok := d.cache.matchBracket(d.sel.b)
		d.brk, d.brkOK = [2]pos{at, m}, ok
	}
	d.guide.prep(s)
	d.sticky.prep(g, s)
	clear(d.fold.ellipses) // “⋯”在哪只算这一帧画出来的：滚走的、展开了的不留（留着的话点原来那块上的字会展开远处的折叠）
	d.lsel = lineSel{}
	if s.canPick() {
		side, a, b, ok := s.Lines()
		d.lsel = lineSel{side: side, a: min(a, b), b: max(a, b), ok: ok}
	}
	if d.plain {
		prepMarks(&g, s, &d.cache)
	}
	vis := p.Visible()
	top := max(vis.Y, r.Y)
	bottom := min(vis.Y+vis.H, r.Y+r.H)
	first := d.wrap.rowIndex(max(0, int(math.Floor(float64((top-r.Y+d.ScrollY)/g.lh)))))

	// 并排视图把每边连续的空填充行（line < 0）合并成一次 hatch，大幅减少 Clip 与斜线折线绘制次数。
	var hatchOn [2]bool
	var hatchY0, hatchY1 [2]float32
	flushHatch := func(side int) {
		if !hatchOn[side] {
			return
		}
		hatchOn[side] = false
		cell := wui.Rect{X: r.X + g.paneX[side], Y: hatchY0[side], W: g.paneW[side], H: hatchY1[side] - hatchY0[side]}
		hatch(p, cell, d.ScrollY+hatchY0[side]-r.Y, s.Filler)
	}

	for i := first; i < d.nrows(); i++ {
		y := r.Y + float32(d.wrap.top(i))*g.lh - d.ScrollY // 排了上一行才知道这一行从哪开始（折行时）
		if y >= bottom {
			break
		}
		row := d.row(i)
		if row.Kind == Fold {
			flushHatch(0)
			flushHatch(1)
			z := 2 // 不在这条上
			if i == d.hover && !d.onBar {
				z = d.hoverZ
			}
			d.paintFold(p, &d.cache, r, g, s, i, y, z)
			continue
		}
		if d.unified {
			side := rowSide(row)
			line := lineOf(row, side)
			var w []Span
			if o, ok := d.pairOf(side, line); ok { // 配成对的删 / 加：行里改了的字
				pr := Row{Old: line, New: o}
				if side == 1 {
					pr = Row{Old: o, New: line}
				}
				w = d.wordsOf(pr)[side]
			}
			d.paintCell(p, r, g, s, side, row, w, y, d.wrap.rowH(i, s, g))
			continue
		}
		var w [2][]Span
		if row.Kind == Changed {
			w = d.wordsOf(row)
		}
		h := d.wrap.rowH(i, s, g)
		for side := range 2 {
			if lineOf(row, side) < 0 {
				if !hatchOn[side] {
					hatchOn[side], hatchY0[side], hatchY1[side] = true, y, y+h
				} else {
					hatchY1[side] = y + h
				}
				continue
			}
			flushHatch(side)
			d.paintCell(p, r, g, s, side, row, w[side], y, h)
		}
	}
	flushHatch(0)
	flushHatch(1)
	d.sticky.paint(p, r, g, s)
	d.mm.paint(p, r, g, s)
	if !d.unified { // 中间的线
		p.Fill(wui.Rect{X: r.X + g.paneW[0], Y: r.Y, W: 1, H: r.H}, s.Divider, 0)
	}
	d.paintRuler(p, r, g, s)
	d.vp.paintHBars(p, r, g, s)
}

// paintCell 画 row 在 side 那边的格子（统一视图里是整行：两列行号，字是 side 那边的）。
// h 是这一行多高（折行时几行高）。
func (d *Diff) paintCell(p *wui.Painter, r wui.Rect, g geom, s *Style, side int, row Row, words []Span, y, h float32) {
	x0, pw := r.X+g.paneX[side], g.paneW[side]
	cell := wui.Rect{X: x0, Y: y, W: pw, H: h}
	line, kind := lineOf(row, side), row.Kind
	if line < 0 {
		hatch(p, cell, d.ScrollY+y-r.Y, s.Filler)
		return
	}
	changed := kind == Changed || kind == Deleted || kind == Added
	lineBg, wordBg, mark := s.AddedLine, s.AddedWord, s.AddedMark
	if side == 0 {
		lineBg, wordBg, mark = s.DeletedLine, s.DeletedWord, s.DeletedMark
	}
	if changed {
		p.Fill(cell, lineBg, 0)
	}
	if side == 1 && s.LineFill != nil {
		back, bar := s.LineFill(line)
		if back != (style.Color{}) {
			p.Fill(cell, back, 0)
		}
		if bar != (style.Color{}) {
			p.Fill(wui.Rect{X: x0, Y: y, W: 3, H: h}, bar, 0)
		}
	}
	caretLine := side == 1 && d.buf != nil && (d.focused || d.plain) && d.sel.side == 1 && line == d.sel.b.line && d.sel.empty()
	if caretLine { // 光标那一行：垫一层（VS Code 的 current line highlight），行号亮一点
		p.Fill(cell, s.Code.ActiveLine, 0)
	}
	if d.lsel.has(side, line) || d.unified && kind == Same && d.lsel.has(1-side, lineOf(row, 1-side)) { // 叠在红绿底上看不太出来：左边再画一道竖条
		p.Fill(cell, s.LineSel, 0)
		p.Fill(wui.Rect{X: x0, Y: y, W: 3, H: h}, s.LineMark, 0)
	}
	base := y + (g.lh-(g.asc+g.desc))/2 + g.asc
	nc := s.Code.LineNumber
	switch {
	case changed && !s.PlainNumbers:
		nc = mark
	case caretLine:
		nc = s.Code.ActiveLineNumber
	}
	number := func(l int, right float32) {
		if l < 0 {
			return
		}
		d.cache.paintNumber(p, l+1, x0+right, base, g.cw, s.Font, nc)
	}
	if d.plain {
		if !d.bare {
			number(row.New, g.numR)
			d.fold.paintMark(p, x0, y, line, g, s)
		}
		d.paintChange(p, x0, y, h, line, g, s)
	} else if d.unified { // 两列：旧的行号、新的行号（删掉的行只有旧的，加的只有新的）
		number(row.Old, g.numR)
		number(row.New, g.numR2)
	} else {
		number(line, g.numR)
	}
	if changed {
		p.Glyphs(d.cache.signGlyphs(side == 1, s.Font), x0+g.markX, base, mark)
	}
	tx := x0 + g.textX
	cw := x0 + pw - tx
	if side == 1 || d.unified { // 右边那格让出概览条（和小地图），不然字画到它们底下、文件不够长时还从概览条那列露出来
		cw -= g.right
	}
	clip := wui.Rect{X: tx, Y: y, W: max(0, cw), H: h}
	l := d.cache.line(side, line, s)
	ty := y + (g.lh-l.lt)/2
	sx := tx - d.scrollX[side]
	p.Clip(clip, 0, func() {
		d.guide.paint(p, side, line, sx, y, h, g, s)
		for _, w := range words {
			l.eachRect(w.Start, w.End, y, g.lh, func(rx, ry, rw float32) {
				p.Fill(wui.Rect{X: sx + rx, Y: ry, W: rw, H: g.lh}, wordBg, 2)
			})
		}
		for _, o := range d.occ.inBuf(side, line) { // 和选中的字一样的别处：淡淡的一层
			l.eachRect(o, o+len(d.occ.text), y, g.lh, func(rx, ry, rw float32) {
				p.Fill(wui.Rect{X: sx + rx, Y: ry + 1, W: rw, H: g.lh - 2}, s.Code.Occurrence, 2)
			})
		}
		if side == 1 {
			d.paintMarks(p, l, line, sx, y, g, s)
		}
		for _, k := range d.search.spans(side, row) { // 找到的字：当前那处深一点
			m := d.search.matches[k]
			c := s.Code.Match
			if k == d.search.cur {
				c = s.Code.CurrentMatch
			}
			l.eachRect(m.start, m.end, y, g.lh, func(rx, ry, rw float32) {
				p.Fill(wui.Rect{X: sx + rx, Y: ry + 1, W: rw, H: g.lh - 2}, c, 2)
			})
		}
		for _, e := range d.extra { // 多光标：另外几个选中的字
			if side != 1 {
				break
			}
			paintSel(e, p, l, line, sx, y, g, s)
		}
		if !d.sel.empty() {
			switch {
			case d.sel.side == side:
				paintSel(d.sel, p, l, line, sx, y, g, s)
			case d.unified && kind == Same: // 统一视图里没改的行两边一样：选的是旧的一边也涂
				paintSel(d.sel, p, l, lineOf(row, d.sel.side), sx, y, g, s)
			}
		}
		d.paintSpaces(p, l, side, line, sx, y, g, s)
		if side == 1 && d.brkOK { // 配对的括号：各画一个框（VS Code 的 bracket match）
			for _, b := range d.brk {
				if b.line != line || b.off >= int(l.srcLen) {
					continue
				}
				l.eachRect(b.off, b.off+1, y, g.lh, func(rx, ry, rw float32) {
					p.Border(wui.Rect{X: sx + rx, Y: ry + 1, W: rw, H: g.lh - 2}, s.Code.MatchingBracket, 1, 2)
				})
			}
		}
		l.paintText(p, sx, ty)
		if d.plain {
			d.paintSquiggles(p, l, line, sx, y, g, s)
			paintNotes(p, &d.cache, l, line, sx, y, g, s)
			d.fold.paintEllipsis(p, r, l, line, sx, y, g, s)
		}
		if side == 1 && d.buf != nil && d.focused && d.sel.side == 1 && line == d.sel.b.line {
			d.paintCaret(p, r, l, sx, y, g, s)
		}
		if side == 1 && d.buf != nil && d.focused {
			for _, e := range d.extra {
				if e.b.line == line {
					paintBar(p, l, e.b.off, sx, y, g, s)
				}
			}
		}
	})
}

// paintText 在 (sx, ty) 绘制整行文字：命中预排字形快路时分段调 p.Glyphs（零分配），否则整段画（多色的逐字问颜色）。
func (l *lineLayout) paintText(p *wui.Painter, sx, ty float32) {
	if len(l.glyphRuns) > 0 {
		base := ty + l.glyphBase
		for _, gr := range l.glyphRuns {
			p.Glyphs(gr.gs, sx+gr.x, base, gr.col)
		}
		return
	}
	l.l.paint(p, sx, ty, l.fg, l.colorAt)
}

// paintBar 画多光标里另外的一个光标（和主的一样，2 pt 宽）。
func paintBar(p *wui.Painter, l *lineLayout, off int, sx, y float32, g geom, s *Style) {
	cr := l.l.Caret(l.runeAt(off))
	c := s.Code.Cursor
	if c.A == 0 {
		c = s.Code.Text
	}
	p.Fill(wui.Rect{X: sx + cr.X - 1, Y: l.lineY(y, g.lh, cr.Y), W: 2, H: g.lh}, c, 0)
}

// paintSpaces 按 Style.Whitespace 画空白：空格一个小点，Tab 一道横线。默认只画选中的字里的（和 VS Code 的
// renderWhitespace: selection 一样），"all" 都画，"trailing" 只画行尾的，"none" 不画。
func (d *Diff) paintSpaces(p *wui.Painter, l *lineLayout, side, line int, sx, y float32, g geom, s *Style) {
	mode := s.Whitespace
	if mode == "none" || s.Code.Whitespace.A == 0 {
		return
	}
	lo, hi := 0, 0 // 要画的那段（字节）
	t := clean(d.lines[side][line])
	switch mode {
	case "all":
		hi = len(t)
	case "trailing":
		lo, hi = len(strings.TrimRight(t, " \t")), len(t)
	default:
		if d.sel.empty() || d.sel.side != side {
			return
		}
		a, b := d.sel.span()
		if line < a.line || line > b.line {
			return
		}
		hi = len(t)
		if line == a.line {
			lo = a.off
		}
		if line == b.line {
			hi = min(hi, b.off)
		}
	}
	if lo >= hi || side == 1 && d.compose != "" && line == d.sel.b.line || int(l.srcLen) < hi {
		return
	}
	c := s.Code.Whitespace
	for i := lo; i < hi; i++ {
		ch := t[i]
		if ch != ' ' && ch != '\t' {
			continue
		}
		c0, c1 := l.l.Caret(l.runeAt(i)), l.l.Caret(l.runeAt(i+1))
		cy := l.lineY(y, g.lh, c0.Y) + g.lh/2
		if c1.Y != c0.Y || c1.X <= c0.X { // 折行处
			continue
		}
		x0, x1 := sx+c0.X, sx+c1.X
		if ch == ' ' {
			p.Fill(wui.Rect{X: (x0+x1)/2 - 1, Y: cy - 1, W: 2, H: 2}, c, 1)
		} else {
			p.Line(x0+2, cy, x1-2, cy, 1, c)
			p.Line(x1-5, cy-3, x1-2, cy, 1, c)
			p.Line(x1-5, cy+3, x1-2, cy, 1, c)
		}
	}
}

// paintCaret 画光标（2 pt 宽、一行高）；输入法拼着字时字下面画一道线，光标在拼着的字里。
func (d *editLayer) paintCaret(p *wui.Painter, r wui.Rect, l *lineLayout, sx, y float32, g geom, s *Style) {
	n := int(l.srcLen)
	off := min(d.sel.b.off, n)
	if d.compose != "" {
		e := min(off+len(d.compose), n)
		l.eachRect(off, e, y, g.lh, func(rx, ry, rw float32) {
			p.Fill(wui.Rect{X: sx + rx, Y: ry + (g.lh+l.lt)/2 - 1, W: rw, H: 1}, s.Code.Text, 0)
		})
		cb := 0 // 拼着的字里光标前面的字节数
		for k := 0; cb < len(d.compose) && k < d.composeCaret; k++ {
			_, w := utf8.DecodeRuneInString(d.compose[cb:])
			cb += w
		}
		off = min(off+cb, n)
	}
	cr := l.l.Caret(l.runeAt(off))
	x, cy := sx+cr.X, l.lineY(y, g.lh, cr.Y)
	c := s.Code.Cursor
	if c.A == 0 {
		c = s.Code.Text
	}
	p.Fill(wui.Rect{X: x - 1, Y: cy, W: 2, H: g.lh}, c, 0)
	d.caretBox = wui.Rect{X: x - 1 - r.X, Y: cy - r.Y, W: 2, H: g.lh}
}

// paintSel 涂 sl 在第 line 行里选中的那段。
func paintSel(sl selection, p *wui.Painter, l *lineLayout, line int, sx, y float32, g geom, s *Style) {
	if sl.empty() {
		return
	}
	a, b := sl.span()
	if line < a.line || line > b.line {
		return
	}
	n := int(l.srcLen)
	from, to := 0, n
	if line == a.line {
		from = min(a.off, n)
	}
	if line == b.line {
		to = min(b.off, n)
	}
	to = max(from, to)
	if to > from {
		l.eachRect(from, to, y, g.lh, func(rx, ry, rw float32) {
			p.Fill(wui.Rect{X: sx + rx, Y: ry, W: rw, H: g.lh}, s.Code.Selection, 0)
		})
	}
	if line < b.line { // 选到了换行
		c := l.l.Caret(l.runeAt(to))
		p.Fill(wui.Rect{X: sx + c.X, Y: l.lineY(y, g.lh, c.Y), W: g.cw / 2, H: g.lh}, s.Code.Selection, 0)
	}
}

// hatch 在 r 里画 45° 的斜线（对面多出来的行在这边留的空）。cy 是 r 顶上在整个内容里的 y，斜线按内容对齐，滚动时不跳。
func hatch(p *wui.Painter, r wui.Rect, cy float32, c style.Color) {
	if c.A == 0 {
		return
	}
	const step = 8
	p.Clip(r, 0, func() {
		var seg [2][2]float32
		// 线是 x + 内容 y = k·step
		k := float32(math.Floor(float64(cy/step))) * step
		for ; k <= r.W+cy+r.H; k += step {
			bx := r.X + k - cy - r.H // 底边上的 x
			seg[0] = [2]float32{bx, r.Y + r.H}
			seg[1] = [2]float32{bx + r.H, r.Y}
			p.StrokePolyline(seg[:], 1, c) // Line 只画横竖
		}
	})
}

// paintFold 画折叠条。z 是指针在哪：2 不在这条上，0 在条上（点了整段展开），-1 / 1 在那个箭头上。
func (d *diffLayer) paintFold(p *wui.Painter, lc *layoutCache, r wui.Rect, g geom, s *Style, i int, y float32, z int) {
	row := d.row(i)
	bg := s.FoldBack
	if z == 0 {
		bg = s.FoldHover
	}
	p.Fill(wui.Rect{X: r.X, Y: y, W: r.W, H: g.lh}, bg, 0)
	var label string
	if s.FoldLabel != nil {
		label = s.FoldLabel(row.N)
	} else {
		label = strconv.Itoa(row.N)
	}
	f := s.UIFont
	if f.Size <= 0 {
		f.Size = 12
	}
	m := fontMetrics(f)
	base := y + (g.lh-(m.Ascent+m.Descent))/2 + m.Ascent
	dots := lc.shapeCached("⋯  ", f)
	lg := lc.shapeCached(label, f)
	dotsW := glyphsW(dots)
	var mark, scope string
	if s.FoldScope != nil {
		if old := ChangeAfter(d.rows, i); old >= 0 {
			mark, scope = s.FoldScope(old)
		}
	}
	var ms, ss []wui.Glyph
	var sf wui.Font
	if scope != "" {
		mf := f
		mf.Weight = 600
		ms = lc.shapeCached(mark, mf)
		sf = s.Font
		sf.Size -= 0.5
		ss = lc.shapeCached(scope, sf)
	}
	sc := s.ScopeText
	if sc.A == 0 {
		sc = s.FoldText
	}
	arrows, na := d.foldArrows(i, g)
	for side := range 2 {
		if d.unified && side == 0 { // 一栏只写一次
			continue
		}
		x0 := r.X + g.paneX[side]
		clip := wui.Rect{X: x0, Y: y, W: g.paneW[side] - g.right*float32(side), H: g.lh} // 右边那格让出概览条（和小地图）
		p.Clip(clip, 0, func() {
			for _, a := range arrows[:na] {
				ax := x0 + a.x
				if z == a.dir {
					p.Fill(wui.Rect{X: ax, Y: y + 2, W: a.w, H: g.lh - 4}, s.FoldText.Alpha(0.18), 3)
				}
				paintFoldArrow(p, ax+a.w/2, y+g.lh/2, a.dir, s.FoldText)
			}
			x := x0 + g.textX
			p.Glyphs(dots, x, base, s.FoldText)
			p.Glyphs(lg, x+dotsW, base, s.FoldText)
			if scope == "" {
				return
			}
			x += dotsW + glyphsW(lg) + 14
			if len(ms) > 0 {
				p.Glyphs(ms, x, base, s.FoldText)
				x += glyphsW(ms) + 6
			}
			p.Glyphs(ss, x, base, sc)
		})
	}
}

// foldArrow 是折叠条左边行号那格里的一个箭头：dir -1 接着上面那处改动往下露 FoldStep 行，1 接着下面那处往上露；
// x、w 是在那边的格子里从哪到哪（点的热区）。
type foldArrow struct {
	dir  int
	x, w float32
}

// foldArrows 是 rows[i] 那条折叠上画哪几个箭头（按值返回避免堆分配）：剩的不比 FoldStep 多时一个也不画（点哪都是整段展开）。
// 两个都有时往下露的在左、往上露的在右，只有一个时靠右（挨着正文）。
func (d *diffLayer) foldArrows(i int, g geom) (out [2]foldArrow, n int) {
	if i < 0 || i >= d.nrows() || d.row(i).Kind != Fold || d.row(i).N <= FoldStep+1 {
		return out, 0
	}
	up, down := d.coll.Dirs(i)
	const aw = 18
	right := g.textX - 6
	if up && down {
		out[n] = foldArrow{-1, max(2, right-2*aw), aw}
		n++
	}
	switch {
	case down:
		out[n] = foldArrow{1, max(2, right-aw), aw}
		n++
	case up:
		out[n] = foldArrow{-1, max(2, right-aw), aw}
		n++
	}
	return out, n
}

// foldZone 是 x（本地坐标）在 rows[i] 那条折叠的哪个箭头上（-1 / 1），别处（或不是折叠）是 0。
func (d *diffLayer) foldZone(i int, x float32, g geom) int {
	side := 1
	if !d.unified {
		side = g.paneAt(x)
	}
	xx := x - g.paneX[side]
	arrows, n := d.foldArrows(i, g)
	for _, a := range arrows[:n] {
		if xx >= a.x && xx < a.x+a.w {
			return a.dir
		}
	}
	return 0
}

// paintFoldArrow 画一个展开箭头（GitHub 那样：一道横线挨着露出来的那头，尖朝露的方向）：dir -1 朝下，1 朝上。
func paintFoldArrow(p *wui.Painter, cx, cy float32, dir int, c style.Color) {
	const w, h = 4, 2.5
	f := float32(-dir) // 朝下时 +1
	bar := cy - f*4.5
	line := [2][2]float32{{cx - w - 1, bar}, {cx + w + 1, bar}}
	chev := [3][2]float32{{cx - w, cy - f*h + f*1.5}, {cx, cy + f*h + f*1.5}, {cx + w, cy - f*h + f*1.5}}
	p.StrokePolyline(line[:], 1.2, c)
	p.StrokePolyline(chev[:], 1.2, c)
}

// glyphsW 是排好的一串字多宽。
func glyphsW(gs []wui.Glyph) float32 {
	if len(gs) == 0 {
		return 0
	}
	l := gs[len(gs)-1]
	return l.X + l.Advance
}

// ChangeAfter 是 rows[i]（折叠行）之后第一处改动在旧的一边的第几行（加的行算插在前一行后面，即前一行 + 1）；
// 后面没有改动了是 -1。折叠条上的 FoldScope 拿的就是它。
func ChangeAfter(rows []Row, i int) int {
	row := rows[i]
	next := row.Old + row.N // 折起来的之后旧的一边的下一行
	for _, r := range rows[i+1:] {
		switch r.Kind {
		case Same, Fold:
			next = r.Old + max(r.N, 1)
		case Added:
			return next
		default:
			return r.Old
		}
	}
	return -1
}

// rulerRun 是概览标尺上一段连着的改动记号（y0 到 y1）。
type rulerRun struct{ y0, y1 float32 }

// rulerRuns 是概览标尺上的记号，旧的一边（删）、新的一边（加）各一串：第 i 行在 y0 + top(i)·scale，高 mh，
// 挨着、叠着的并成一段。直接遍历 d.nav 里的改动块范围并按 refoldVer 与版面参数缓存复用缓冲，稳态帧 O(1) 零分配。
func rulerRuns(d *Diff, y0, scale, mh float32) [2][]rulerRun {
	if d.plain {
		return [2][]rulerRun{}
	}
	rm := &d.cache.ruler
	totalV := d.wrap.top(d.nrows())
	if rm.valid && rm.refoldVer == d.refoldVer && rm.totalV == totalV && rm.y0 == y0 && rm.scale == scale && rm.mh == mh {
		return rm.buf
	}
	out := [2][]rulerRun{rm.buf[0][:0], rm.buf[1][:0]}
	addSpan := func(k int, yStart, yEnd float32) {
		if n := len(out[k]); n > 0 && yStart <= out[k][n-1].y1+0.5 {
			out[k][n-1].y1 = max(out[k][n-1].y1, yEnd)
			return
		}
		out[k] = append(out[k], rulerRun{yStart, yEnd})
	}
	addRange := func(k, a, b int) {
		if a >= b {
			return
		}
		// 不折行或本段内没有折行，且单行步长不超过 mh+0.5 时，整段必然合并为一条连续区间，O(1) 算出。
		if scale <= mh+0.5 && (!d.wrap.on || d.wrap.top(b)-d.wrap.top(a) == b-a) {
			yStart := y0 + float32(d.wrap.top(a))*scale
			yEnd := y0 + float32(d.wrap.top(b-1))*scale + mh
			addSpan(k, yStart, yEnd)
			return
		}
		for i := a; i < b; i++ {
			y := y0 + float32(d.wrap.top(i))*scale
			addSpan(k, y, y+mh)
		}
	}
	if len(d.nav.list) == len(d.nav.row) {
		for h, hk := range d.nav.list {
			r0 := d.nav.row[h]
			oldN := hk.OldEnd - hk.OldStart
			newN := hk.NewEnd - hk.NewStart
			if d.unified {
				addRange(0, r0, r0+oldN)
				addRange(1, r0+oldN, r0+oldN+newN)
			} else {
				addRange(0, r0, r0+oldN)
				addRange(1, r0, r0+newN)
			}
		}
	} else {
		for i := range d.nrows() {
			row := d.row(i)
			if row.Kind == Same || row.Kind == Fold {
				continue
			}
			y := y0 + float32(d.wrap.top(i))*scale
			if row.Old >= 0 {
				addSpan(0, y, y+mh)
			}
			if row.New >= 0 {
				addSpan(1, y, y+mh)
			}
		}
	}
	*rm = rulerMemo{
		buf:       out,
		refoldVer: d.refoldVer,
		totalV:    totalV,
		y0:        y0,
		scale:     scale,
		mh:        mh,
		valid:     true,
	}
	return out
}

func (d *Diff) paintRuler(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	sb := d.vp.bar(g)
	if !sb.Scrolls() {
		return
	}
	rr := wui.Rect{X: r.X + g.ruler.X, Y: r.Y, W: rulerW, H: r.H}
	p.Fill(rr, s.Ruler, 0)
	// 概览：改动在整个文件里的位置，旧的一边（删）画左半、新的一边（加）画右半
	total := g.content + d.tail(g)
	runs := rulerRuns(d, r.Y, g.lh*r.H/total, max(2, g.lh*r.H/total))
	for k, x := range [2]float32{rr.X + 2, rr.X + rulerW/2} {
		col := s.DeletedMark
		if k == 1 {
			col = s.AddedMark
		}
		for _, ru := range runs[k] {
			p.Fill(wui.Rect{X: x, Y: ru.y0, W: rulerW/2 - 2, H: ru.y1 - ru.y0}, col, 0)
		}
	}
	sb.Box = rr
	p.Scrollbar(sb, wui.ScrollbarState{Dragging: d.vp.drag, Hovered: d.onBar && d.vp.hover == 0})
}
