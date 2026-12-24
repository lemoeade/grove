package ged

import (
	"math"

	wui "github.com/egoist/mygo/ui"
)

// Viewport 是 Diff 怎么竖着滚：下一帧要滚到哪（跳到某行、恢复的标签滚回原来的顶）、滚轮还在路上的那几格、
// 拖着滚动条；还有按上一帧的版面在“行”和“屏幕行”之间换算（看得见哪几行、顶上是第几行、并排预览对齐用的
// RowOf / LineAtRow）。滚到的位置本身是 Diff.ScrollY（界面也读它），Viewport 只管怎么挪它。用 Diff.Viewport 拿。
type Viewport struct {
	d        *Diff
	want     int     // 下一帧要滚到离顶上三行的那行（rows 的下标；那时才知道行高），-1 没有；用 goTo 放
	wantSide int     // want 那一行认哪边的行号：换了怎么排时按它找回来
	wantTop  int     // 下一帧滚到顶上的那行（rows 的下标 + 1），0 没有
	wantFrac float32 // 和 wantTop 一起：那一行再往下滚过它自己高度的几分之几（0–1，并排预览拖着编辑器走时用）
	glide    glide   // 滚轮还在路上的那几格（glide.go）
	still    bool    // 系统开了“减少动态效果”：滚轮一格一下跳过去，不滑
	drag     bool    // 正按着拖滚动条
	dragOff  float32 // 按下的地方离滑块顶多远
	hdrag    int     // 正按着拖哪边的横滚动条：边 + 1，0 没有
	hdragOff float32 // 按下的地方离横滑块左边多远
	hover    int     // 指针在哪边的横滚动条上：边 + 1，0 不在
	x        float32 // 上次夹完两边横着滚到的（clamp 按它认出这回动的是哪边）
	peek     peek    // 正预看着哪行（peek.go）
}

// goTo 让下一帧滚到第 i 行（rows 的下标）离顶上三行；side 是要看的是哪边的行（见 wantSide）。
func (vp *Viewport) goTo(i, side int) { vp.want, vp.wantSide = i, side }

// pending 是下一帧还要滚到哪（跳到某行、恢复的标签、刚开关了换行）：不用管现在看着哪。
func (vp *Viewport) pending() bool { return vp.want >= 0 || vp.wantTop > 0 || vp.d.wrap.wrapAt >= 0 }

// hold 记下还没滚的几处（want、wantTop、换行开关的 wrapAt）和现在顶上的是哪一行，返回的 put 在 rows 重排（并排 ↔ 一栏）
// 以后照行号把它们找回来：下标换了一套，照旧的滚就到了别处。moved 是内容也变了时两边的行各去了哪。折起来的还折着，不为了找它展开。
func (vp *Viewport) hold() (put func(moved [2]lineMap)) {
	d := vp.d
	at := func(i int) (Row, bool) {
		if i < 0 || i >= d.nrows() {
			return Row{}, false
		}
		return d.row(i), true
	}
	want, goes := at(vp.want)
	wrap, wraps := at(d.wrap.wrapAt)
	if vp.wantTop == 0 && !wraps && d.lh > 0 && d.ScrollY > 0 { // 没有要滚的：现在顶上的那行还在顶上
		v := d.ScrollY / d.lh
		if i := d.wrap.rowIndex(int(v)); i < d.nrows() {
			first := d.wrap.top(i)
			vp.wantTop, vp.wantFrac = i+1, min(max((v-float32(first))/float32(max(d.wrap.top(i+1)-first, 1)), 0), 1)
		}
	}
	top, tops := at(vp.wantTop - 1)
	return func(moved [2]lineMap) {
		if goes {
			vp.want = d.sameRow(want, vp.wantSide, moved)
		}
		if wraps {
			d.wrap.wrapAt = d.sameRow(wrap, 0, moved)
		}
		if tops {
			vp.wantTop = d.sameRow(top, 0, moved) + 1
		}
	}
}

// sameRow 是 r（重排以前的一行）现在是第几行：先按 side 那边的行号找，那边没有它就按另一边的。
func (d *Diff) sameRow(r Row, side int, moved [2]lineMap) int {
	if lineOf(r, side) < 0 {
		side = 1 - side
	}
	l, _ := moved[side].to(lineOf(r, side))
	return min(d.diffSearch(side, l), d.nrows()-1)
}

// Viewport 是这个视图怎么竖着滚（跳到哪行、看得见哪几行）。
func (d *Diff) Viewport() *Viewport { return &d.vp }

// LineTop 是单栏编辑器第 line 行的顶在视图里的 y（减过滚动，可以在视图外）：折起来藏着的行和它后面第一个露着的行一样，
// line 到了末尾是最后一行的底。给界面在编辑器旁边对着行画东西（blame 装订线）。
func (vp *Viewport) LineTop(line int) float32 {
	d := vp.d
	i, _ := d.plainSearch(line)
	return d.RowTop(i) - d.ScrollY
}

// VisibleLines 是上一帧看得见的第一行和最后一行（新的一边，从 0 起）；还没画过是 0, 0。
func (vp *Viewport) VisibleLines() (first, last int) {
	d := vp.d
	if d.lh <= 0 || d.h <= 0 || d.nrows() == 0 {
		return 0, 0
	}
	top := min(d.wrap.rowIndex(int(d.ScrollY/d.lh)), d.nrows()-1)
	bottom := min(d.wrap.rowIndex(int((d.ScrollY+d.h-1)/d.lh)), d.nrows()-1)
	return d.newLineAt(top), d.newLineAt(bottom)
}

// newLineAt 是 rows[i] 新的一边的行号；那一行新的一边没有（删掉的、空着的）时往上找最近的有的，都没有是 0。
func (d *diffLayer) newLineAt(i int) int {
	for ; i >= 0; i-- {
		if l := d.row(i).New; l >= 0 {
			return l
		}
	}
	return 0
}

// ScrollToLine 把第 line 行（新的一边，从 0 起）滚到顶上（下一帧画的时候生效）。
func (vp *Viewport) ScrollToLine(line int) { vp.ScrollToLineFrac(float64(line)) }

// ScrollToLineFrac 和 ScrollToLine 一样，line 可以带小数：2.5 是第 2 行滚上去一半（折行的行按它占的屏幕行算）。
func (vp *Viewport) ScrollToLineFrac(line float64) {
	d := vp.d
	l := min(max(int(line), 0), max(len(d.lines[1])-1, 0))
	if i := d.rowOfLine(1, l); i >= 0 {
		vp.wantTop, vp.wantFrac = i+1, float32(min(max(line-float64(l), 0), 1))
	}
}

// TopLine 是上一帧顶上那一行（新的一边，从 0 起）带小数：2.5 是第 2 行滚上去了一半；还没画过 ok 为 false。
// 并排的 Markdown 预览按它在块里按比例对齐，不是整块整块地跳。
func (vp *Viewport) TopLine() (line float64, ok bool) {
	d := vp.d
	if d.lh <= 0 || d.h <= 0 || d.nrows() == 0 {
		return 0, false
	}
	return d.lineAtRow(float64(d.ScrollY/d.lh), d.wrap.top, d.wrap.rowIndex), true
}

// RowOf 是第 line 行（新的一边，从 0 起，可带小数，小数同 TopLine 按它占的屏幕行算）从第几个屏幕行起（带小数）：
// 折行的行占几个屏幕行，折起来藏着的行不占。并排的 Markdown 预览按屏幕行和编辑器对齐：只按行数对齐的话，
// 折成三行的一段和它后面一个空行各算一行，编辑器匀速滚时预览一下快一下慢。
// 折成几行按估的算（只看字数和宽，不看排没排过）：排出来的数是滚到眼前才有的，用它的话一块里的屏幕行数
// 会随着往下滚一帧一帧地变，预览跟着一跳一跳。只读，不展开折叠；还没排过时原样返回 line。
func (vp *Viewport) RowOf(line float64) float64 {
	d := vp.d
	nrows := d.nrows()
	if nrows == 0 {
		return line
	}
	l := max(int(line), 0)
	frac := max(line-float64(l), 0)
	var i int
	if d.plain {
		i, _ = d.plainSearch(l)
	} else {
		i = d.diffSearch(1, l)
		for i < nrows && d.row(i).New < l { // 开头在 l 前面的折叠条、删掉的行
			i++
		}
	}
	if i >= nrows || d.row(i).New != l {
		frac = 0 // 藏着的行、过了最后一行：算到下一个看得见的行的开头
	}
	t0, t1 := d.wrap.etop(i), d.wrap.etop(min(i+1, nrows))
	return float64(t0) + min(frac, 1)*float64(t1-t0)
}

// LineAtRow 是 RowOf 反过来：第 v 个屏幕行（带小数，同 RowOf 按估的折行数）对着新的一边的第几行（带小数）；
// 还没排过时原样返回 v。
func (vp *Viewport) LineAtRow(v float64) float64 {
	d := vp.d
	if d.nrows() == 0 {
		return v
	}
	return d.lineAtRow(v, d.wrap.etop, func(v int) int {
		if !d.wrap.on {
			return d.wrap.rowIndex(v)
		}
		return d.wrap.sums(&d.style, true).find(v)
	})
}

func (vp *Viewport) clamp(g geom) {
	d := vp.d
	d.ScrollY = min(d.ScrollY, max(0, g.content-g.h+d.tail(g)))
	d.ScrollY = max(d.ScrollY, 0)
	if d.wrap.on { // 折行了：不横着滚
		d.scrollX, vp.x = [2]float32{}, 0
		return
	}
	// 横着两边一起滚（并排时左右对着看，统一的一栏本来就一个）：上次夹完两边一样（vp.x），
	// 这回哪边的数变了按哪边；能滚到两边里哪边最宽的行露出行尾为止
	x := d.scrollX[d.side]
	for side := range 2 {
		if d.scrollX[side] != vp.x {
			x = d.scrollX[side]
		}
	}
	x = max(0, min(x, vp.hreach(g)))
	d.scrollX, vp.x = [2]float32{x, x}, x
}

// hroom 是 side 那边正文露出多宽（横着的“一屏”）。
func (g geom) hroom(side int) float32 { return g.paneW[side] - g.textX - g.right }

// hreach 是横着最多滚多远：哪边的最宽的行露出行尾（再留一行高）要滚得最远按哪边。
func (vp *Viewport) hreach(g geom) float32 {
	d := vp.d
	return max(d.cache.widest[0]-g.hroom(0), d.cache.widest[1]-g.hroom(1)) + g.lh
}

// hbarW 是横滚动条多高：压在那边正文的底上（最后一行能滚上来，盖不住字）。
const hbarW = 10

// hbar 是 side 那边的横滚动条：从那边正文的左边到右边（右边那格、统一的一栏让出概览条），能滚多远和 clamp 一样
// 按两边排过的行里最宽的算（两边一起滚，两条一起动）。折行时不横着滚，没有。
func (vp *Viewport) hbar(g geom, side int) wui.Scrollbar {
	d := vp.d
	x0 := g.paneX[side] + g.textX
	x1 := g.paneX[side] + g.paneW[side]
	if side == 1 || d.unified {
		x1 -= g.right
	}
	var content float32
	if !d.wrap.on {
		content = vp.hreach(g) + g.hroom(side)
	}
	return wui.Scrollbar{Box: wui.Rect{X: x0, Y: 0, W: max(0, x1-x0), H: g.h}, Horizontal: true,
		View: g.hroom(side), Content: content, Offset: d.scrollX[side],
		Style: wui.ScrollbarStyle{TrackWidth: hbarW, ThumbWidth: hbarW, Square: true, Flush: true}}
}

// hbarSides 是有横滚动条的几边：并排两边各一条，统一的一栏（单栏编辑器也是）一条。
func (vp *Viewport) hbarSides() []int {
	if vp.d.unified {
		return []int{1}
	}
	return []int{0, 1}
}

// hbarAt 是 (x, y) 在哪边的横滚动条上：边 + 1，0 不在（那边不用横着滚时没有条）。
func (vp *Viewport) hbarAt(x, y float32, g geom) int {
	if y < g.h-hbarW || y >= g.h {
		return 0
	}
	for _, side := range vp.hbarSides() {
		sb := vp.hbar(g, side)
		if sb.Scrolls() && x >= sb.Box.X && x < sb.Box.X+sb.Box.W {
			return side + 1
		}
	}
	return 0
}

// hscrollTo 横着滚到 x（两边一起），夹到能滚的范围里。
func (vp *Viewport) hscrollTo(x float32, g geom) {
	vp.d.scrollX = [2]float32{x, x}
	vp.clamp(g)
}

// grab 是在竖滚动条的 y 处按下：按在滑块外先把滑块中间挪到那，再跟着拖。
func (vp *Viewport) grab(y float32, g geom) {
	sb := vp.bar(g)
	start, n := sb.Thumb()
	vp.drag, vp.dragOff = true, y-start
	if y < start || y >= start+n {
		vp.dragOff = n / 2
		vp.d.ScrollY = sb.OffsetAt(y - vp.dragOff)
		vp.clamp(g)
	}
}

// hinput 是横滚动条上的按下、拖动、松开：按在滑块外先把滑块中间挪到那，再跟着拖。handled 为假的事件不归它。
func (vp *Viewport) hinput(ev InputEvent, g geom) (took, handled bool) {
	switch ev.Kind {
	case InputPointerDown:
		side := vp.hbarAt(ev.X, ev.Y, g) - 1
		if ev.Button != 0 || side < 0 || vp.drag || vp.d.split.near(ev.X, ev.Y, g) { // 中间那道线的热区归它
			return false, false
		}
		sb := vp.hbar(g, side)
		start, n := sb.Thumb()
		if ev.X >= start && ev.X < start+n {
			vp.hdragOff = ev.X - start
		} else {
			vp.hdragOff = n / 2
			vp.hscrollTo(sb.OffsetAt(ev.X-vp.hdragOff), g)
		}
		vp.hdrag = side + 1
		return true, true
	case InputPointerMove:
		if vp.hdrag == 0 {
			return false, false
		}
		side := vp.hdrag - 1
		vp.hscrollTo(vp.hbar(g, side).OffsetAt(ev.X-vp.hdragOff), g)
		return true, true
	case InputPointerUp:
		if vp.hdrag == 0 {
			return false, false
		}
		vp.hdrag = 0
		return true, true
	}
	return false, false
}

func (vp *Viewport) bar(g geom) wui.Scrollbar {
	d := vp.d
	return wui.Scrollbar{Box: g.ruler, View: g.h, Content: g.content + d.tail(g), Offset: d.ScrollY,
		Style: wui.ScrollbarStyle{TrackWidth: rulerW, ThumbWidth: rulerW, Square: true, Flush: true}}
}

func (vp *Viewport) apply(g geom) {
	d := vp.d
	topped := false
	if vp.wantTop > 0 && g.lh > 0 {
		i := vp.wantTop - 1
		top := float32(d.wrap.top(i)) + vp.wantFrac*float32(d.wrap.top(i+1)-d.wrap.top(i))
		d.ScrollY, vp.wantTop, vp.wantFrac, topped = top*g.lh, 0, 0, true
	}
	if d.wrap.wrapAt >= 0 && g.lh > 0 {
		d.ScrollY, d.wrap.wrapAt = float32(d.wrap.top(d.wrap.wrapAt))*g.lh, -1
	}
	if topped && vp.want >= 0 && g.h > 0 { // 恢复的标签：先滚到原来的顶，光标在视野里就不再为它挪（还没画过时 SetSelection 当它看不见）
		if y := float32(d.wrap.top(vp.want)) * g.lh; y >= d.ScrollY && y+g.lh <= d.ScrollY+g.h {
			vp.want = -1
		}
	}
	if vp.want >= 0 && g.lh > 0 {
		d.ScrollY, vp.want = max(0, float32(d.wrap.top(vp.want)-Context)*g.lh), -1
	}
}

func (vp *Viewport) rowAt(y float32, g geom) int {
	d := vp.d
	if g.lh <= 0 {
		return -1
	}
	v := int(math.Floor(float64((y + d.ScrollY) / g.lh)))
	if v < 0 {
		return -1
	}
	if i := d.wrap.rowIndex(v); i < d.nrows() {
		return i
	}
	return -1
}

// paintHBars 画横滚动条（Viewport.hbar）：指针在视图里才画滑块（它压着最后一行，不用时别挡着），在条上、拖着时才铺底色。
func (vp *Viewport) paintHBars(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	if m := vp.d.m; vp.hdrag == 0 && (m == nil || !m.hovered) {
		return
	}
	for _, side := range vp.hbarSides() {
		sb := vp.hbar(g, side)
		if !sb.Scrolls() {
			continue
		}
		sb.Box.X += r.X
		sb.Box.Y += r.Y
		on, dragging := vp.hover == side+1, vp.hdrag == side+1
		if on || dragging {
			sb.Style.Track = s.Ruler
		}
		p.Scrollbar(sb, wui.ScrollbarState{Dragging: dragging, Hovered: on})
	}
}
