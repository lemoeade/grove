package ged

import (
	"math"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/textenc"
)

// 拖选中的字：按在选中的字上不动选择，拖开了指针带着它走，松手放在指针那里；同一个文件里是挪过去，按着 ⌥ 是复制一份，
// 放到别的编辑器里（Style.Others）、从只能看的地方拖出来都是复制。没拖开就松手是点一下。Esc 不放了。
//
// 指针一直是按下的那个视图收着，mygo 不会把挪动交给别的视图，所以由它去问指针在谁上面、在那边画要放在哪。

// carry 是按着选中的字。
type carry struct {
	armed bool      // 按着，可能还没拖开
	on    bool      // 拖开了
	from  wui.Point // 按在哪（本地坐标）
	click selection // 没拖开就松手时光标放在哪
	copy  bool      // 按着 ⌥
	over  *Diff     // 松手会放在哪个视图里（那边的 landAt），nil 是放不下
}

// carryFrom 是拖出多远才算拖开了：手抖一下不算。
const carryFrom = 4

// landAt 是拖着的字松手会放在这个视图的哪，那里画一个光标。
type landAt struct {
	on   bool
	p    pos
	tail bool
}

// onPicked 是视图里 (x, y) 按在 side 那边选中的字上（p、tail 是 spotAt 给的）：几处选中的字拖不了，行尾右边的空白不算。
func (d *Diff) onPicked(x, y float32, side int, p pos, tail bool, g geom, s *Style) bool {
	if len(d.extra) > 0 || d.sel.side != side || d.sel.empty() || g.lh <= 0 || x < g.paneX[side]+g.textX {
		return false
	}
	i := d.vp.rowAt(y, g)
	if i < 0 || d.row(i).Kind == Fold || lineOf(d.row(i), side) != p.line {
		return false
	}
	end := d.cache.line(side, p.line, s).caretOn(p.off, tail, g.paneX[side]+g.textX-d.scrollX[side], 0, g.lh)
	if p.off == len(clean(d.lines[side][p.line])) && x > end.X+g.cw {
		return false
	}
	a, b := d.sel.span()
	q := d.under(x, side, p, tail, g, s)
	return !q.less(a) && q.less(b)
}

// lift 是按在选中的字上：等着看拖不拖。
func (d *Diff) lift(at wui.Point, click selection) {
	d.carry = carry{armed: true, from: at, click: click}
}

// putDown 是不拖了：松手了、按了 Esc、按着的元素没了。
func (d *Diff) putDown() {
	if d.carry.over != nil {
		d.carry.over.clearLand()
	}
	d.carry = carry{}
	d.out = false
	d.showShape(0)
}

func (d *Diff) clearLand() {
	d.land = landAt{}
	d.Refresh()
}

// carryTo 是按着拖到了 at，mods 是按着哪些修饰键。
func (d *Diff) carryTo(at wui.Point, mods wui.Modifiers, g geom, s *Style) {
	c := &d.carry
	if !c.on && math.Hypot(float64(at.X-c.from.X), float64(at.Y-c.from.Y)) <= carryFrom {
		return
	}
	c.on, c.copy, d.pointer = true, mods&wui.Alt != 0, at
	d.carryAim(g, s)
}

// carryAim 找指针（d.pointer）下面放得下的地方，在那里画光标；指针在外面、又不在别的编辑器上时这里接着滚（pullOn）。
func (d *Diff) carryAim(g geom, s *Style) {
	to, at := d.viewUnder(d.pointer)
	d.out = false
	if to == nil {
		to, at = d, d.pointer
		x, y := d.outside(g)
		d.out = x != 0 || y != 0
	}
	land := landAt{}
	if to != d {
		land = to.landOn(at, to.geomNow(&to.style), &to.style)
	} else {
		land = d.landOn(at, g, s)
	}
	if land.on && to.buf == d.buf && d.sel.side == 1 { // 放回自己里面：不动
		a, b := d.sel.span()
		in := !land.p.less(a) && !b.less(land.p)
		if edge := land.p == a || land.p == b; in && !(d.carry.copy && edge) {
			land.on = false
		}
	}
	if was := d.carry.over; was != nil && was != to {
		was.clearLand()
	}
	d.carry.over = nil
	if land.on {
		d.carry.over = to
	}
	if to.land != land {
		to.land = land
		to.Refresh()
	}
	if land.on && !d.moves(to) {
		d.showShape(style.CursorCopy)
	} else {
		d.showShape(style.CursorDefault)
	}
}

// moves 是放到 to 里算挪（原来的删掉），不是复制。
func (d *Diff) moves(to *Diff) bool {
	return !d.carry.copy && d.editable && to.buf == d.buf && d.sel.side == 1
}

// viewUnder 是指针（d 的本地坐标 at）在别的哪个编辑器上，at 换成它的本地坐标；没有是 nil。
func (d *Diff) viewUnder(at wui.Point) (*Diff, wui.Point) {
	if d.m == nil || d.style.Others == nil {
		return nil, at
	}
	b := d.m.root.Bounds()
	p := wui.Point{X: b.X + at.X, Y: b.Y + at.Y}
	for _, o := range d.style.Others() {
		if o == nil || o == d || o.m == nil || o.w <= 0 || o.lh <= 0 {
			continue
		}
		if r := o.m.root.Bounds(); r.Contains(p) {
			return o, wui.Point{X: p.X - r.X, Y: p.Y - r.Y}
		}
	}
	return nil, at
}

// landOn 是字放到视图里 (x, y) 时落在哪；改不了的、Diff 里旧的那边放不下。
func (d *Diff) landOn(at wui.Point, g geom, s *Style) landAt {
	if !d.editable || d.buf == nil {
		return landAt{}
	}
	x, y := at.X, min(max(at.Y, 0), g.h-1)
	side := g.paneAt(x)
	if i := d.vp.rowAt(y, g); d.unified && i >= 0 {
		side = rowSide(d.row(i))
	}
	if side != 1 {
		return landAt{}
	}
	p, tail := d.spotAt(x, y, 1, g, s)
	return landAt{on: true, p: d.clampPos(p), tail: tail}
}

// letGo 是松手：没拖开的算点了一下，拖开了的放到指针那里。
func (d *Diff) letGo() {
	defer d.noteSel(d.snapSel())
	c, to := d.carry, d.carry.over
	var at pos
	if to != nil {
		at = to.land.p
	}
	move := to != nil && d.moves(to)
	d.putDown()
	switch {
	case !c.on:
		d.sel, d.wordy = c.click, nil
	case to != nil && to.editable:
		t := d.Selected()
		if move {
			a, b := d.sel.span()
			to.take(at, t, &change{a: a, b: b, e: a})
		} else {
			to.take(at, t, nil)
		}
		if to != d {
			to.m.changed()
			to.Refresh()
		}
	}
}

// take 把 t 放到 p，选中它，键盘给这个视图；cut 是同时要删掉的那段（挪过来的），和放下一起是一步撤销。
func (d *Diff) take(p pos, t string, cut *change) {
	s := &d.style
	d.collapse()
	d.hist.cut()
	d.wordy = nil
	p = d.clampPos(p)
	d.together(s, func() {
		if cut != nil && !p.less(cut.b) { // 先改后面的，前面的位置不变
			d.replace(s, p, p, t, editOther)
			d.replace(s, cut.a, cut.b, "", editOther)
			p = cut.mapPos(p)
			return
		}
		if cut != nil {
			d.replace(s, cut.a, cut.b, "", editOther)
		}
		d.replace(s, p, p, t, editOther)
	})
	d.sel = selection{side: 1, a: p, b: after(p, textenc.LF(t))}
	d.side, d.goalX, d.reveal, d.focus = 1, -1, true, true
}

// landInWindow 是窗口里的 at 对着这个视图的哪；没画着、在外面、放不下的 on 是 false。
func (d *Diff) landInWindow(at wui.Point) landAt {
	if d.m == nil || d.w <= 0 || d.lh <= 0 {
		return landAt{}
	}
	r := d.m.root.Bounds()
	if !r.Contains(at) {
		return landAt{}
	}
	return d.landOn(wui.Point{X: at.X - r.X, Y: at.Y - r.Y}, d.geomNow(&d.style), &d.style)
}

// HoverText 是别的应用拖着字停在窗口里的 at：在要放的地方画光标。走了（松手了）叫 HoverEnd。
func (d *Diff) HoverText(at wui.Point) {
	if land := d.landInWindow(at); land != d.land {
		d.land = land
		d.Refresh()
	}
}

// HoverEnd 是拖着的字走了：收掉 HoverText 画的光标。
func (d *Diff) HoverEnd() {
	if d.land.on {
		d.clearLand()
	}
}

// DropText 把别的应用拖来的字放在窗口里的 at 那里，选中它；at 不在能放的地方返回 false。
func (d *Diff) DropText(at wui.Point, t string) bool {
	land := d.landInWindow(at)
	if !land.on || t == "" {
		return false
	}
	d.take(land.p, t, nil)
	d.m.changed()
	d.Refresh()
	return true
}

// showShape 定按着的时候指针的形状（没按着时 mygo 问 PointerCursor）；0 是照平常的。
func (d *Diff) showShape(c style.CursorShape) {
	if d.m != nil {
		d.m.shape.Set(c)
	}
}
