package ged

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 这个文件负责 ged 视图的整帧绘制：正文行、改动与词级高亮、选区、空白符、光标、斜线填充、折叠条与概览标尺。

func (d *Diff) paint(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	d.until, d.behind = time.Now().Add(tokBudget), false
	d.prepFrame(g, s)
	vis := p.Visible()
	top, bottom := max(vis.Y, r.Y), min(vis.Y+vis.H, r.Y+r.H)
	var gaps [2]gap
	flush := func(side int) {
		if gp := gaps[side]; gp.y1 > gp.y0 {
			box := wui.Rect{X: r.X + g.paneX[side], Y: gp.y0, W: g.paneW[side], H: gp.y1 - gp.y0}
			hatch(p, box, d.ScrollY+gp.y0-r.Y, s.Filler)
		}
		gaps[side] = gap{}
	}
	for i := d.wrap.rowIndex(max(0, int((top-r.Y+d.ScrollY)/g.lh))); i < d.nrows(); i++ {
		y := r.Y + float32(d.wrap.top(i))*g.lh - d.ScrollY // 排了上一行才知道这一行从哪开始（折行时）
		if y >= bottom {
			break
		}
		row := d.row(i)
		if row.Kind == Fold {
			flush(0)
			flush(1)
			z := 2 // 不在这条上
			if i == d.hover && !d.onBar {
				z = d.hoverZ
			}
			d.paintFold(p, r, g, s, i, y, z)
			continue
		}
		words, h := d.rowWords(row), d.wrap.rowH(i, s, g)
		for side := range 2 {
			if d.unified && side != rowSide(row) {
				continue
			}
			line := lineOf(row, side)
			if line < 0 {
				if gaps[side].y1 == 0 {
					gaps[side].y0 = y
				}
				gaps[side].y1 = y + h
				continue
			}
			flush(side)
			c := cell{d: d, p: p, view: r, g: g, s: s, row: row, side: side, line: line,
				box: wui.Rect{X: r.X + g.paneX[side], Y: y, W: g.paneW[side], H: h}}
			c.paint(words[side])
		}
	}
	flush(0)
	flush(1)
	d.sticky.paint(p, r, g, s)
	d.mm.paint(p, r, g, s)
	if !d.unified { // 中间的线
		p.Fill(wui.Rect{X: r.X + g.paneW[0], Y: r.Y, W: 1, H: r.H}, s.Divider, 0)
	}
	d.paintRuler(p, r, g, s)
	d.vp.paintHBars(p, r, g, s)
	if d.behind { // 有行没分到词：下一帧接着分、重画
		p.RepaintNext()
	}
}

// gap 是并排时一边连着的几个空行（对面多出来的）从哪到哪：攒着一次画，一行行画的话一屏的斜线要多几千笔。
type gap struct{ y0, y1 float32 }

// prepFrame 算这一帧每行都要用的：配对的括号、选中的字、参考线、吸着的行。
func (d *Diff) prepFrame(g geom, s *Style) {
	if d.cache.restyle(s) { // 换了字体、深浅色、括号的颜色：排好的字作废
		d.mm.lines = nil
		d.wrap.redo()
	}
	d.occ.text = d.occ.pick()
	d.brkOK = false
	if d.buf != nil && d.focused && d.sel.side == 1 && d.sel.empty() && len(d.lines[1]) > 0 {
		d.brk[0], d.brk[1], d.brkOK = d.matchBracket(1, d.sel.b)
	}
	d.guide.prep(s)
	d.sticky.prep(g, s)
	clear(d.fold.ellipses) // “⋯”在哪只算这一帧画出来的：滚走的、展开了的不留（留着的话点原来那块上的字会展开远处的折叠）
	d.lsel = lineSel{}
	if s.canPick() {
		side, a, b, ok := s.Lines()
		d.lsel = lineSel{side: side, a: min(a, b), b: max(a, b), ok: ok}
	}
}

// rowWords 是显示的这一行里改了的字，两边各一份。统一视图里一对改了的行分成删、加两行，各找各的另一半。
func (d *diffLayer) rowWords(row Row) [2][]Span {
	if d.unified && row.Kind != Same {
		side := rowSide(row)
		other, ok := d.pairOf(side, lineOf(row, side))
		if !ok {
			return [2][]Span{}
		}
		row.Kind = Changed
		if side == 0 {
			row.New = other
		} else {
			row.Old = other
		}
	}
	if row.Kind != Changed {
		return [2][]Span{}
	}
	return d.wordsOf(row)
}

// cell 是正在画的一格：显示的一行 row 在 side 那边（统一视图里是整行：两列行号，字是 side 那边的）。
type cell struct {
	d    *Diff
	p    *wui.Painter
	view wui.Rect // 整个视图画在哪
	box  wui.Rect // 这一格画在哪（折行时几行高）
	g    geom
	s    *Style
	row  Row
	side int
	line int // 那边第几行
	l    *lineLayout
	sx   float32 // 字从哪开始画（横着滚了就在格子左边外面）
}

func (c *cell) changed() bool { return c.row.Kind != Same }

// hasCaret 是光标（不是选中的字）在这一行。
func (c *cell) hasCaret() bool {
	d := c.d
	return c.side == 1 && d.buf != nil && (d.focused || d.plain) && d.sel.side == 1 && c.line == d.sel.b.line && d.sel.empty()
}

func (c *cell) paint(words []Span) {
	d, tx := c.d, c.box.X+c.g.textX
	c.paintBack()
	c.paintGutter()
	w := c.box.X + c.box.W - tx
	if c.side == 1 || d.unified { // 右边那格让出概览条（和小地图），不然字画到它们底下、文件不够长时还从概览条那列露出来
		w -= c.g.right
	}
	c.l, c.sx = d.cache.line(c.side, c.line, c.s), tx-d.scrollX[c.side]
	c.p.Clip(wui.Rect{X: tx, Y: c.box.Y, W: max(0, w), H: c.box.H}, 0, func() {
		c.paintUnder(words)
		c.l.paint(c.p, c.sx, c.box.Y+(c.g.lh-c.l.lt)/2)
		c.paintOver()
	})
}

// paintBack 画整格的底：改动、外面给的底色、光标那一行、选中的行。
func (c *cell) paintBack() {
	d, p, s := c.d, c.p, c.s
	bar := wui.Rect{X: c.box.X, Y: c.box.Y, W: 3, H: c.box.H}
	if c.changed() {
		p.Fill(c.box, [2]style.Color{s.DeletedLine, s.AddedLine}[c.side], 0)
	}
	if c.side == 1 && s.LineFill != nil {
		back, mark := s.LineFill(c.line)
		if back != (style.Color{}) {
			p.Fill(c.box, back, 0)
		}
		if mark != (style.Color{}) {
			p.Fill(bar, mark, 0)
		}
	}
	if c.hasCaret() { // 光标那一行垫一层（VS Code 的 current line highlight）
		p.Fill(c.box, s.Code.ActiveLine, 0)
	}
	if d.lsel.has(c.side, c.line) || d.unified && !c.changed() && d.lsel.has(1-c.side, lineOf(c.row, 1-c.side)) {
		p.Fill(c.box, s.LineSel, 0)
		p.Fill(bar, s.LineMark, 0) // 叠在红绿底上看不太出来：左边再画一道竖条
	}
}

// paintGutter 画行号、+ −、折叠箭头、改动竖条。
func (c *cell) paintGutter() {
	d, g, s := c.d, &c.g, c.s
	mark := [2]style.Color{s.DeletedMark, s.AddedMark}[c.side]
	nc := s.Code.LineNumber
	switch {
	case c.changed() && !s.PlainNumbers:
		nc = mark
	case c.hasCaret():
		nc = s.Code.ActiveLineNumber
	}
	base := g.baseline(c.box.Y)
	number := func(line int, right float32) {
		if line >= 0 {
			paintNumber(c.p, line, c.box.X+right, base, s.Font, nc)
		}
	}
	switch {
	case d.bare:
	case d.plain:
		number(c.line, g.numR)
		d.fold.paintMark(c)
	case d.unified: // 两列：旧的行号、新的行号（删掉的行只有旧的，加的只有新的）
		number(c.row.Old, g.numR)
		number(c.row.New, g.numR2)
	default:
		number(c.line, g.numR)
	}
	if d.plain {
		c.paintChange()
	}
	if c.changed() {
		sign := wui.Shape([2]string{"−", "+"}[c.side], s.Font)
		c.p.Glyphs(sign, c.box.X+g.markX, base, mark)
	}
}

// fill 给原文 [a, b) 字节垫一块圆角的底，上下各留 inset。
func (c *cell) fill(a, b int, inset float32, col style.Color) {
	for _, r := range c.l.rects(a, b, c.sx, c.box.Y, c.g.lh) {
		c.p.Fill(wui.Rect{X: r.X, Y: r.Y + inset, W: r.W, H: r.H - 2*inset}, col, 2)
	}
}

// paintUnder 画字下面的：参考线、改了的字、一样的字、找到的字、选中的字、空白符、配对的括号。
func (c *cell) paintUnder(words []Span) {
	d, s := c.d, c.s
	d.guide.paint(c)
	for _, w := range words {
		c.fill(w.Start, w.End, 0, [2]style.Color{s.DeletedWord, s.AddedWord}[c.side])
	}
	for _, o := range d.occ.in(c.side, c.line) { // 和选中的字一样的别处：淡淡的一层
		c.fill(o, o+len(d.occ.text), 1, s.Code.Occurrence)
	}
	if c.side == 1 && s.LineMarks != nil {
		for _, m := range s.LineMarks(c.line) {
			c.fill(m.Start, m.End, 1, m.Color)
		}
	}
	for _, k := range d.search.spans(c.side, c.row) { // 找到的字：当前那处深一点
		m, col := d.search.matches[k], s.Code.Match
		if k == d.search.cur {
			col = s.Code.CurrentMatch
		}
		c.fill(m.start, m.end, 1, col)
	}
	if c.side == 1 {
		for _, e := range d.extra { // 多光标：另外几个选中的字
			c.paintSel(e, c.line)
		}
	}
	switch {
	case d.sel.side == c.side:
		c.paintSel(d.sel, c.line)
	case d.unified && !c.changed(): // 统一视图里没改的行两边一样：选的是旧的一边也涂
		c.paintSel(d.sel, lineOf(c.row, d.sel.side))
	}
	c.paintSpaces()
	if c.side == 1 && d.brkOK { // 配对的括号：各画一个框（VS Code 的 bracket match）
		for _, b := range d.brk {
			if b.line != c.line {
				continue
			}
			for _, r := range c.l.rects(b.off, b.off+1, c.sx, c.box.Y, c.g.lh) {
				c.p.Border(wui.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H - 2}, s.Code.MatchingBracket, 1, 2)
			}
		}
	}
}

// paintOver 画字上面的：波浪线、行尾的淡字、折叠的“⋯”、光标。
func (c *cell) paintOver() {
	d := c.d
	if d.plain {
		c.paintSquiggles()
		c.paintNotes()
		d.fold.paintEllipsis(c)
	}
	if c.side != 1 || d.buf == nil || !d.focused {
		return
	}
	if d.sel.side == 1 && c.line == d.sel.b.line {
		c.paintCaret()
	}
	for _, e := range d.extra {
		if e.b.line == c.line {
			c.paintBar(e.b.off)
		}
	}
}

// paintBar 在第 off 个字节前画一个光标（2 pt 宽、一行高），返回画在哪。
func (c *cell) paintBar(off int) wui.Rect {
	at := c.l.caretAt(off, c.sx, c.box.Y, c.g.lh)
	r := wui.Rect{X: at.X - 1, Y: at.Y, W: 2, H: c.g.lh}
	col := c.s.Code.Cursor
	if col.A == 0 {
		col = c.s.Code.Text
	}
	c.p.Fill(r, col, 0)
	return r
}

// paintCaret 画主光标；输入法拼着字时字下面画一道线，光标在拼着的字里。
func (c *cell) paintCaret() {
	d := c.d
	off := min(d.sel.b.off, c.l.size())
	if d.compose != "" {
		for _, r := range c.l.rects(off, off+len(d.compose), c.sx, c.box.Y, c.g.lh) {
			c.p.Fill(wui.Rect{X: r.X, Y: r.Y + (c.g.lh+c.l.lt)/2 - 1, W: r.W, H: 1}, c.s.Code.Text, 0)
		}
		off += byteOfRune(d.compose, d.composeCaret)
	}
	r := c.paintBar(off)
	d.caretBox = wui.Rect{X: r.X - c.view.X, Y: r.Y - c.view.Y, W: r.W, H: r.H}
}

// paintSpaces 按 Style.Whitespace 画空白：空格一个小点，Tab 一道横线。默认只画选中的字里的（和 VS Code 的
// renderWhitespace: selection 一样），"all" 都画，"trailing" 只画行尾的，"none" 不画。
func (c *cell) paintSpaces() {
	d, col := c.d, c.s.Code.Whitespace
	if col.A == 0 || c.side == 1 && d.compose != "" && c.line == d.sel.b.line {
		return
	}
	t := clean(d.lines[c.side][c.line])
	lo, hi := 0, len(t) // 要画的那段（字节）
	switch c.s.Whitespace {
	case "none":
		return
	case "all":
	case "trailing":
		lo = len(strings.TrimRight(t, " \t"))
	default:
		a, b := d.sel.span()
		if d.sel.side != c.side || c.line < a.line || c.line > b.line {
			return
		}
		if c.line == a.line {
			lo = a.off
		}
		if c.line == b.line {
			hi = min(hi, b.off)
		}
	}
	for i := lo; i < hi; i++ {
		if t[i] != ' ' && t[i] != '\t' {
			continue
		}
		from, to := c.l.caretAt(i, c.sx, c.box.Y, c.g.lh), c.l.caretAt(i+1, c.sx, c.box.Y, c.g.lh)
		if to.Y != from.Y || to.X <= from.X { // 折行处
			continue
		}
		y := from.Y + c.g.lh/2
		if t[i] == ' ' {
			c.p.Fill(wui.Rect{X: (from.X+to.X)/2 - 1, Y: y - 1, W: 2, H: 2}, col, 1)
		} else {
			c.p.Line(from.X+2, y, to.X-2, y, 1, col)
			c.p.Line(to.X-5, y-3, to.X-2, y, 1, col)
			c.p.Line(to.X-5, y+3, to.X-2, y, 1, col)
		}
	}
}

// paintSel 涂 sl 在第 line 行（统一视图里可以是另一边的行号）里选中的那段。
func (c *cell) paintSel(sl selection, line int) {
	a, b := sl.span()
	if a == b || line < a.line || line > b.line {
		return
	}
	from, to := 0, c.l.size()
	if line == a.line {
		from = min(a.off, to)
	}
	if line == b.line {
		to = max(from, min(b.off, to))
	}
	for _, r := range c.l.rects(from, to, c.sx, c.box.Y, c.g.lh) {
		c.p.Fill(r, c.s.Code.Selection, 0)
	}
	if line < b.line { // 选到了换行
		at := c.l.caretAt(to, c.sx, c.box.Y, c.g.lh)
		c.p.Fill(wui.Rect{X: at.X, Y: at.Y, W: c.g.cw / 2, H: c.g.lh}, c.s.Code.Selection, 0)
	}
}

// paintNumber 画第 line 行的行号，右边对齐到 right。
func paintNumber(p *wui.Painter, line int, right, base float32, f wui.Font, c style.Color) {
	gs := wui.Shape(strconv.Itoa(line+1), f)
	p.Glyphs(gs, right-glyphsW(gs), base, c)
}

// hatch 在 r 里画 45° 的斜线（对面多出来的行在这边留的空）。cy 是 r 顶上在整个内容里的 y，斜线按内容对齐，滚动时不跳。
func hatch(p *wui.Painter, r wui.Rect, cy float32, c style.Color) {
	if c.A == 0 {
		return
	}
	const step = 8
	p.Clip(r, 0, func() {
		for k := float32(math.Floor(float64(cy/step))) * step; k <= r.W+cy+r.H; k += step { // 线是 x + 内容 y = k
			x := r.X + k - cy - r.H                                              // 底边上的 x
			p.StrokePolyline([][2]float32{{x, r.Y + r.H}, {x + r.H, r.Y}}, 1, c) // Line 只画横竖
		}
	})
}

// paintFold 画折叠条。z 是指针在哪：2 不在这条上，0 在条上（点了整段展开），-1 / 1 在那个箭头上。
func (d *diffLayer) paintFold(p *wui.Painter, r wui.Rect, g geom, s *Style, i int, y float32, z int) {
	bg := s.FoldBack
	if z == 0 {
		bg = s.FoldHover
	}
	p.Fill(wui.Rect{X: r.X, Y: y, W: r.W, H: g.lh}, bg, 0)
	n := d.row(i).N
	label := strconv.Itoa(n)
	if s.FoldLabel != nil {
		label = s.FoldLabel(n)
	}
	f := s.UIFont
	if f.Size <= 0 {
		f.Size = 12
	}
	m := fontInfo(f).m
	base := y + (g.lh-(m.Ascent+m.Descent))/2 + m.Ascent
	var mark, scope string
	if s.FoldScope != nil {
		if old := ChangeAfter(d.rows, i); old >= 0 {
			mark, scope = s.FoldScope(old)
		}
	}
	sc := s.ScopeText
	if sc.A == 0 {
		sc = s.FoldText
	}
	arrows := d.foldArrows(i, g)
	for side := range 2 {
		if d.unified && side == 0 { // 一栏只写一次
			continue
		}
		x0 := r.X + g.paneX[side]
		clip := wui.Rect{X: x0, Y: y, W: g.paneW[side] - g.right*float32(side), H: g.lh} // 右边那格让出概览条（和小地图）
		p.Clip(clip, 0, func() {
			for _, a := range arrows {
				ax := x0 + a.x
				if z == a.dir {
					p.Fill(wui.Rect{X: ax, Y: y + 2, W: a.w, H: g.lh - 4}, s.FoldText.Alpha(0.18), 3)
				}
				paintFoldArrow(p, ax+a.w/2, y+g.lh/2, a.dir, s.FoldText)
			}
			x := x0 + g.textX
			write := func(t string, f wui.Font, c style.Color) {
				gs := wui.Shape(t, f)
				p.Glyphs(gs, x, base, c)
				x += glyphsW(gs)
			}
			write("⋯  ", f, s.FoldText)
			write(label, f, s.FoldText)
			if scope == "" {
				return
			}
			x += 14
			if mark != "" {
				bold := f
				bold.Weight = 600
				write(mark, bold, s.FoldText)
				x += 6
			}
			code := s.Font
			code.Size -= 0.5
			write(scope, code, sc)
		})
	}
}

// foldArrow 是折叠条左边行号那格里的一个箭头：dir -1 接着上面那处改动往下露 FoldStep 行，1 接着下面那处往上露；
// x、w 是在那边的格子里从哪到哪（点的热区）。
type foldArrow struct {
	dir  int
	x, w float32
}

// foldArrows 是 rows[i] 那条折叠上画哪几个箭头：剩的不比 FoldStep 多时一个也不画（点哪都是整段展开）。
// 两个都有时往下露的在左、往上露的在右，只有一个时靠右（挨着正文）。
func (d *diffLayer) foldArrows(i int, g geom) []foldArrow {
	if d.FoldSize(i) <= FoldStep+1 {
		return nil
	}
	const aw = 18
	right := g.textX - 6
	last := foldArrow{x: max(2, right-aw), w: aw}
	switch up, down := d.coll.Dirs(i); {
	case up && down:
		last.dir = 1
		return []foldArrow{{-1, max(2, right-2*aw), aw}, last}
	case down:
		last.dir = 1
	case up:
		last.dir = -1
	default:
		return nil
	}
	return []foldArrow{last}
}

// foldZone 是 x（本地坐标）在 rows[i] 那条折叠的哪个箭头上（-1 / 1），别处（或不是折叠）是 0。
func (d *diffLayer) foldZone(i int, x float32, g geom) int {
	side := 1
	if !d.unified {
		side = g.paneAt(x)
	}
	xx := x - g.paneX[side]
	for _, a := range d.foldArrows(i, g) {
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
	p.StrokePolyline([][2]float32{{cx - w - 1, bar}, {cx + w + 1, bar}}, 1.2, c)
	p.StrokePolyline([][2]float32{{cx - w, cy - f*h + f*1.5}, {cx, cy + f*h + f*1.5}, {cx + w, cy - f*h + f*1.5}}, 1.2, c)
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

// rulerRuns 是概览标尺上的记号，旧的一边（删）、新的一边（加）各一串：第 i 行在 y0 + top(i)·scale，一行至少 least 高，
// 挨着、叠着的并成一段。一处改动里的行是连着的，按处算（不一行行看）。
func rulerRuns(d *Diff, y0, scale, least float32) (runs [2][]rulerRun) {
	add := func(side, from, to int) { // 第 from 到第 to 行（不含）
		if from == to {
			return
		}
		at := func(i int) float32 { return y0 + float32(d.wrap.top(i))*scale }
		r := rulerRun{at(from), max(at(to), at(to-1)+least)}
		if n := len(runs[side]); n > 0 && r.y0 <= runs[side][n-1].y1+0.5 {
			runs[side][n-1].y1 = max(runs[side][n-1].y1, r.y1)
			return
		}
		runs[side] = append(runs[side], r)
	}
	for k, h := range d.nav.list {
		row, del, ins := d.nav.row[k], h.OldEnd-h.OldStart, h.NewEnd-h.NewStart
		add(0, row, row+del)
		if d.unified { // 统一视图里加的列在删的后面
			row += del
		}
		add(1, row, row+ins)
	}
	return runs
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
