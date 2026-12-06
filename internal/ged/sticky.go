package ged

import (
	wui "github.com/egoist/mygo/ui"
)

// 粘性滚动（VS Code 的 editor.stickyScroll，Diff 里两边各吸各的）：滚动时把包着每边最上面那几行的函数 / 类 / 标题
// 那一行吸在那边的顶上，最多 stickyMax 行（视图矮时不超过三分之一），点一行跳过去。哪几行由 Style.Sticky 给
// （调用方按自己的大纲算），这里只管排、画、点。统一视图只有一栏，按新的一边吸。

// sticky 是粘性滚动：这一帧两边吸在顶上的行，和指针在哪一行上。
type sticky struct {
	d     *Diff
	rows  [2][]int          // 这一帧两边吸在顶上的行（从外到里）
	buf   [2][stickyMax]int // 复用缓冲，每帧 prep 零分配
	hover stickyHit         // 指针在吸着的哪一行上
}

// stickyMax 是最多吸几行。
const stickyMax = 5

// wantInto 把 side 那边这一帧该吸的行（从外到里）写入 dst 并返回结果切片。
func (st *sticky) wantInto(side int, g geom, s *Style, dst []int) []int {
	d := st.d
	if s.Sticky == nil || g.lh <= 0 || len(d.lines[side]) == 0 {
		return nil
	}
	n := min(stickyMax, int(g.h/g.lh)/3)
	if n <= 0 {
		return nil
	}
	lh := g.lh
	rowLine := func(k int) int { // 顶上吸了 k 行时，紧挨着它们下面那一行在 side 那边是第几行（对面多的空行往下找）
		v := int((d.ScrollY + float32(k)*lh) / lh)
		for i := d.wrap.rowIndex(v); i < d.nrows(); i++ {
			if l := lineOf(d.row(i), side); l >= 0 {
				return l
			}
		}
		return 1 << 30
	}
	out := dst[:0]
	for _, l := range s.Sticky(side, rowLine, n) {
		if l >= 0 && l < len(d.lines[side]) {
			out = append(out, l)
		}
	}
	return out
}

// want 是 side 那边这一帧该吸的行（复用 st.buf[side]）。
func (st *sticky) want(side int, g geom, s *Style) []int {
	return st.wantInto(side, g, s, st.buf[side][:0])
}

// prep 每帧画之前算两边吸着的行。
func (st *sticky) prep(g geom, s *Style) {
	d := st.d
	st.rows = [2][]int{}
	if s.Sticky == nil {
		return
	}
	if d.unified {
		st.rows[1] = st.want(1, g, s)
		return
	}
	for side := range 2 {
		st.rows[side] = st.want(side, g, s)
	}
}

// pane 是 x 在哪一栏（统一视图只有新的一边那一栏）。
func (st *sticky) pane(x float32, g geom) int {
	if st.d.unified {
		return 1
	}
	return g.paneAt(x)
}

// paint 把吸着的行画在每一栏的顶上：编辑器的底、行号、高亮过的字（只画第一行，折行的不展开），下面一道淡阴影。
func (st *sticky) paint(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	d := st.d
	for side := range 2 {
		rows := st.rows[side]
		if len(rows) == 0 {
			continue
		}
		pane := side
		if d.unified {
			pane = 0
		}
		x0 := r.X + g.paneX[pane]
		pw := min(g.paneW[pane], g.w-g.right-g.paneX[pane]) // 不盖右边的概览条和小地图
		h := float32(len(rows)) * g.lh
		p.Fill(wui.Rect{X: x0, Y: r.Y, W: pw, H: h}, s.Code.Background, 0)
		for k, line := range rows {
			y := r.Y + float32(k)*g.lh
			if st.hover == (stickyHit{side, k, true}) {
				p.Fill(wui.Rect{X: x0, Y: y, W: pw, H: g.lh}, s.FoldHover, 0)
			}
			base := y + (g.lh-(g.asc+g.desc))/2 + g.asc
			right := g.numR
			if d.unified {
				right = g.numR2
			}
			d.cache.paintNumber(p, line+1, x0+right, base, g.cw, s.Font, s.Code.LineNumber)
			tx := x0 + g.textX
			l := d.cache.line(side, line, s)
			p.Clip(wui.Rect{X: tx, Y: y, W: max(0, x0+pw-tx), H: g.lh}, 0, func() {
				p.TextLayout(l.l, tx-d.scrollX[side], y+(g.lh-l.lt)/2, l.fg)
			})
		}
		for i, a := range [3]float32{1, 0.5, 0.2} {
			p.Fill(wui.Rect{X: x0, Y: r.Y + h + float32(i), W: pw, H: 1}, s.StickyShadow.Alpha(a), 0)
		}
	}
}

// stickyHit 是指针在哪一栏吸着的第几行上。
type stickyHit struct {
	side, k int
	ok      bool
}

// at 是视图里 (x, y) 在不在吸着的行上。
func (st *sticky) at(x, y float32, g geom) stickyHit {
	if g.lh <= 0 || y < 0 || x >= g.w-g.right {
		return stickyHit{}
	}
	side := st.pane(x, g)
	k := int(y / g.lh)
	if k >= len(st.rows[side]) {
		return stickyHit{}
	}
	return stickyHit{side, k, true}
}

// input 接吸着的行上的指针（不在拖滚动条、拖选、拖选行的时候）：悬停垫一层，按下跳到那一行（滚到它刚好露在还吸着的那几行下面）。
func (st *sticky) input(ev wui.InputEvent, g geom) (took, handled bool) {
	d := st.d
	switch ev.Kind {
	case wui.InputPointerMove:
		h := st.at(ev.X, ev.Y, g)
		changed := h != st.hover
		st.hover = h
		if h.ok {
			return changed, true
		}
		return changed, false
	case wui.InputPointerDown:
		h := st.at(ev.X, ev.Y, g)
		if !h.ok || ev.Button != 0 {
			return false, false
		}
		line := st.rows[h.side][h.k]
		if i := d.rowOfLine(h.side, line); i >= 0 {
			d.ScrollY = float32(max(0, d.wrap.top(i)-h.k)) * g.lh
			d.vp.clamp(g)
		}
		st.hover = stickyHit{}
		d.focus = true
		return true, true
	}
	return false, false
}

// Stuck 是这一帧 side 那边吸在顶上的行（从外到里；统一视图只有新的一边）。
func (d *viewCore) Stuck(side int) []int {
	if side < 0 || side > 1 {
		return nil
	}
	return d.sticky.rows[side]
}
