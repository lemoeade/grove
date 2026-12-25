package ged

import (
	"math"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/linediff"
)

// 这个文件是按着左键拖：选字（一个字、一个词、一行地选，⌥⇧ 选方的一块），在行号上选行；拖到视图外面按着不动也一直滚。

// dragUnit 是按着拖时一次多选多少：单击按下是一个字，双击是一个词，三击是一行；⌥⇧ 按下选方的一块。
type dragUnit uint8

const (
	dragChars dragUnit = iota
	dragWords
	dragLines
	dragBlock
)

// drag 是正按着左键拖着选，或者拖着选中的字（carry.go）。
type drag struct {
	carry     carry
	selecting bool // 正按着拖选字
	picking   bool // 正按着在行号上拖着选行
	unit      dragUnit
	held      selection // 按下时选中的（那个词、那一行，单击、⌥⇧ 是按下的地方）：按词、按行拖着时不比它小
	corner    float32   // ⌥⇧ 按在哪一列（正文里的 x）：比那一行的字还靠右时 held 说不出来
	pointer   wui.Point // 指针最后在哪（本地坐标）
	out       bool      // 指针在外面，那边还有没露出来的：每帧接着滚（pullOn）
}

// drop 是松开了，或者按着的元素没了。
func (dr *drag) drop() { dr.selecting, dr.picking, dr.out = false, false, false }

// pull 是按着拖到了 at：选字、选行接到指针下。
func (d *Diff) pull(at wui.Point, g geom, s *Style) {
	d.pointer = at
	x, y := d.outside(g)
	d.out = x != 0 || y != 0
	d.aim(g, s)
}

// pullOn 是过了 dt，指针还按在外面：往那边滚，选到的跟着。滚到头了、指针不在外面时什么都不做，返回 false。
func (d *Diff) pullOn(dt time.Duration) bool {
	if !d.out || !d.selecting && !d.picking && !d.carry.on || d.w <= 0 || d.lh <= 0 {
		return false
	}
	s := &d.style
	g := d.geomNow(s)
	x, y := d.outside(g)
	wasX, wasY := d.scrollX, d.ScrollY
	d.ScrollY += drift(y, dt)
	d.scrollX[d.sel.side] += drift(x, dt)
	d.vp.clamp(g)
	if d.scrollX == wasX && d.ScrollY == wasY {
		d.out = false
		return false
	}
	d.aim(g, s)
	return true
}

// drift 是指针在外面 out 那么远（负的是左边、上面）时 dt 里滚多远：一出去每秒十几行，越远越快。
func drift(out float32, dt time.Duration) float32 {
	if out == 0 {
		return 0
	}
	const near, more, most = 300, 12, 6000 // 每秒几个点：刚出去、每远一个点多几个、最多
	dt = min(dt, 50*time.Millisecond)      // 窗口挡着时没有帧，回来的那一帧别一下跳走
	v := min(near+more*math.Abs(float64(out)), most) * dt.Seconds()
	return float32(math.Copysign(v, float64(out)))
}

// outside 是拖着的指针在外面多远（没出去的那个方向是 0）：上下是出了视图，选字时左右是出了那边的正文（两边一起滚，clamp 对齐）。
func (d *Diff) outside(g geom) (x, y float32) {
	switch {
	case d.pointer.Y < 0:
		y = d.pointer.Y
	case d.pointer.Y > g.h:
		y = d.pointer.Y - g.h
	}
	if d.picking {
		return 0, y
	}
	left, right := d.textEdges(d.sel.side, g)
	switch {
	case d.pointer.X < left:
		x = d.pointer.X - left
	case d.pointer.X > right:
		x = d.pointer.X - right
	}
	return x, y
}

// textEdges 是 side 那边的正文从哪到哪（本地坐标），右边让出概览条和小地图。
func (d *Diff) textEdges(side int, g geom) (left, right float32) {
	left, right = g.paneX[side]+g.textX, g.paneX[side]+g.paneW[side]
	if side == 1 || d.unified {
		right -= g.right
	}
	return left, right
}

// aim 让选中的字、行到指针（d.pointer，出去了算在边上）为止；拖着选中的字时是放在指针那里。
func (d *Diff) aim(g geom, s *Style) {
	if d.carry.on {
		d.carryAim(g, s)
		return
	}
	y := min(max(d.pointer.Y, 0), g.h-1)
	if d.picking {
		if i := d.vp.rowAt(y, g); i >= 0 && d.row(i).Kind != Fold {
			if line := lineOf(d.row(i), d.lsel.side); line >= 0 && d.anchor >= 0 {
				s.SetLines(d.lsel.side, d.anchor, line, true)
			}
		}
		return
	}
	side := d.sel.side
	_, right := d.textEdges(side, g)
	x := min(max(d.pointer.X, g.paneX[side]), right-1)
	if d.unit == dragBlock {
		d.aimBlock(x, y, g, s)
		return
	}
	p, tail := d.spotAt(x, y, side, g, s)
	if d.unit == dragChars {
		d.sel.b, d.sel.tail = p, tail
		return
	}
	// 按词、按行：指针还在按下的那个词、那一行里时不动（手抖一个点也来一次拖动），出去了从它的另一头选到指针下的那个词、那一行
	h, to := d.held, d.lineAt(side, p.line)
	if d.unit == dragWords {
		to = d.wordAt(side, d.under(x, side, p, tail, g, s))
	}
	if side == 1 {
		h.a, h.b = d.clampPos(h.a), d.clampPos(h.b) // 按着的时候别处改了字
	}
	d.sel.a, d.sel.b, d.sel.tail = h.a, h.b, false
	switch {
	case to.a.less(h.a):
		d.sel.a, d.sel.b = h.b, to.a
	case h.b.less(to.b):
		d.sel.b = to.b
	}
}

// under 是指针（横着在 x）按着的那个字的开头。p 是离它最近的缝：缝在指针右边时是缝前面那个字，不然按在 foo 的后半个 o 上
// 取到的是后面的点。
func (d *Diff) under(x float32, side int, p pos, tail bool, g geom, s *Style) pos {
	src := clean(d.lines[side][p.line])
	if p.off <= 0 || p.off > len(src) {
		return p
	}
	c := d.cache.line(side, p.line, s).caretOn(p.off, tail, g.paneX[side]+g.textX-d.scrollX[side], 0, g.lh)
	if x < c.X {
		p.off = linediff.CharStart(src, p.off)
	}
	return p
}

// aimBlock 选方的一块：从按下的地方到视图里的 (x, y)，画出来的每一行一段（或者一个光标），主光标是指针那一行的。
// 够不到这一块左边的短行跳过；都够不到时每行尾放一个。
func (d *Diff) aimBlock(x, y float32, g geom, s *Style) {
	d.held.a = d.clampPos(d.held.a) // 按着的时候别处改了字
	from := d.held.a
	i := d.diffRow(1, from.line)
	total := d.wrap.top(d.nrows())
	if i < 0 || total == 0 {
		return
	}
	x0, x1 := d.corner, max(0, x-(g.paneX[1]+g.textX)+d.scrollX[1])
	v := d.wrap.top(i) + d.cache.line(1, from.line, s).rowOf(from.off, d.held.tail)
	last := min(max(int(math.Floor(float64((y+d.ScrollY)/g.lh))), 0), total-1)
	step := 1
	if last < v {
		step = -1
	}
	var all, short []selection
	for ; ; v += step {
		if c, w, ok := d.blockRow(v, x0, x1, s); ok && w+g.cw/2 >= min(x0, x1) {
			all = append(all, c)
		} else if ok {
			short = append(short, c)
		}
		if v == last || len(all) == allMatchesMax {
			break
		}
	}
	if len(all) == 0 {
		all = short
	}
	if len(all) > 0 {
		d.place(all, len(all)-1)
	}
}

// blockRow 是画出来的第 v 行里从 x0 到 x1 的字（正文里的 x），w 是这一行的字到哪为止；折叠条、只有旧的那边有的行没有。
func (d *Diff) blockRow(v int, x0, x1 float32, s *Style) (c selection, w float32, ok bool) {
	i := d.wrap.rowIndex(v)
	if i >= d.nrows() {
		return c, 0, false
	}
	r := d.row(i)
	line := lineOf(r, 1)
	if r.Kind == Fold || line < 0 || d.unified && rowSide(r) != 1 {
		return c, 0, false
	}
	l := d.cache.line(1, line, s)
	k := v - d.wrap.top(i)
	if k >= l.n { // 并排时旧的那边折得多
		return c, 0, false
	}
	a, _ := l.indexOnRow(k, x0)
	b, tail := l.indexOnRow(k, x1)
	_, to, end := l.rowSpan(k)
	return selection{side: 1, a: pos{line, a}, b: pos{line, b}, tail: tail}, l.caretOn(to, end, 0, 0, 1).X, true
}
