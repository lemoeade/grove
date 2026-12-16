package gmd

import (
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// flexContainer 是照 s 排孩子的 flex 容器。
func (r *hctx) flexContainer(s *css.Style) *slot {
	el := fixed(ui.Row())
	if strings.HasPrefix(s.Get("flex-direction"), "column") {
		el = fixed(ui.Column())
	}
	if w := s.Get("flex-wrap"); w == "wrap" || w == "wrap-reverse" {
		el.Style(style.Wrap(true))
	}
	if a, ok := alignOf(s.Get("justify-content")); ok && a != style.Stretch {
		el.Style(style.Justify(a))
	}
	el.Style(style.Align(style.Stretch))
	if a, ok := alignOf(s.Get("align-items")); ok {
		el.Style(style.Align(a))
	}
	if a, ok := alignOf(s.Get("align-content")); ok && a != style.Stretch {
		el.Style(style.AlignContent(a))
	}
	r.gaps(el, s)
	return el
}

// gridContainer 是照 h 的样式排孩子的 grid；太大的当普通的一栏。
func (r *hctx) gridContainer(h *hnode) (*slot, parentKind) {
	s := h.st
	ts, _ := css.ParseTracks(s.Get("grid-template-columns"))
	if gridTooLarge(h, len(ts)) {
		return fixed(ui.Column()), pkBlock
	}
	tracks := r.tracks(ts, r.fontSize(s))
	if len(tracks) == 0 {
		tracks = []style.Track{style.FitContent()} // 没写列的也是 grid：一列
	}
	el := fixed(ui.Box()).Style(style.Columns(style.Tracks(tracks...)))
	if a, ok := alignOf(s.Get("justify-items")); ok {
		el.Style(style.JustifyItems(a))
	}
	if a, ok := alignOf(s.Get("align-items")); ok {
		el.Style(style.Align(a))
	}
	if a, ok := alignOf(s.Get("justify-content")); ok && a != style.Stretch {
		el.Style(style.Justify(a))
	}
	r.gaps(el, s)
	return el, pkGrid
}

func (r *hctx) gaps(el *slot, s *css.Style) {
	el.Style(style.GapX(r.posPx(s, "column-gap")), style.GapY(r.posPx(s, "row-gap")))
}

// items 画 flex / grid 容器的孩子：每个元素一项，连着的字是一项。
func (r *hctx) items(h *hnode, kind parentKind) {
	var words []*hnode
	flush := func() {
		r.inline(h, words)
		words = nil
	}
	for _, k := range h.kids {
		if k.tag == "" {
			words = append(words, k)
			continue
		}
		flush()
		if k.disp != dispNone {
			r.node(k, kind)
		}
	}
	flush()
}

// place 照元素在什么里面摆，上 flex / grid 项的属性；返回 el。
func (r *hctx) place(el *slot, h *hnode, pk parentKind) *slot {
	if pk == pkBlock {
		return el // 外边距要和上下的合并，见 flow
	}
	s := h.st
	el.Style(fourSides(style.Margin, r.margins(s)))
	switch pk {
	case pkFlex:
		if v, ok := num(s.Get("flex-grow")); ok && v > 0 {
			el.Style(style.Grow(clampPosDim(v)))
		}
		shrink := float32(1)
		if v, ok := num(s.Get("flex-shrink")); ok && v >= 0 {
			shrink = clampPosDim(v)
		}
		el.Style(style.Shrink(shrink))
		if v, ok := r.size(s, "flex-basis", 0); ok {
			el.Style(style.Basis(v))
		}
	case pkGrid:
		col, cols := gridLine(s, "column")
		row, rows := gridLine(s, "row")
		if col != 0 {
			el.Style(style.ColumnStart(col))
		}
		if cols != 0 {
			el.Style(style.ColumnSpan(cols))
		}
		if row != 0 {
			el.Style(style.RowStart(row))
		}
		if rows != 0 {
			el.Style(style.RowSpan(rows))
		}
	case pkInline:
		return el
	}
	// 表格的格子在第几行第几列由 planTable 给，不看 grid-column / grid-row：不能绕开 maxTableCells
	if a, ok := alignOf(s.Get("justify-self")); ok && pk != pkFlex {
		el.Style(style.JustifySelf(a))
	}
	if a, ok := alignOf(s.Get("align-self")); ok {
		el.Style(style.AlignSelf(a))
	}
	return el
}

// gridTooLarge 估算 h 的孩子会撑出多少行、多少列：超过 maxTableCells（或 maxTableRows）的 grid 要分配的占位表太大，
// 不当 grid 排。
func gridTooLarge(h *hnode, nTracks int) bool {
	cols := max(1, nTracks)
	explicit := 0  // 写明了行的最远到第几行
	pinned := 0    // 只写明了列的：最坏一个占一行
	cells := 0     // 位置都不写明的一共占多少格（跨几列的换行时前面会空出来，按两倍算）
	tallest := 0   // 它们里面跨行最多的
	words := false // 前面有一段字没数
	free := func(w, h int) {
		cells += (2*w - 1) * h
		tallest = max(tallest, h)
	}
	for _, k := range h.kids {
		if k.tag == "" {
			words = words || !k.blank()
			continue
		}
		if k.disp == dispNone || k.outOfFlow() {
			continue
		}
		if words {
			free(1, 1)
			words = false
		}
		col, w := gridLine(k.st, "column")
		row, tall := gridLine(k.st, "row")
		w, tall = max(w, 1), max(tall, 1)
		cols = max(cols, max(col, 1)+w-1)
		switch {
		case row > 0:
			explicit = max(explicit, row+tall-1)
		case col > 0:
			pinned += tall
		default:
			free(w, tall)
		}
	}
	if words {
		free(1, 1)
	}
	rows := max(1, explicit+pinned+(cells+cols-1)/cols+tallest)
	return rows > maxTableRows || cols*rows > maxTableCells
}

// gridLine 读 grid-column / grid-row：从第几条线起（0 是自动）、跨几格（0 是没写，就是 1；-1 是到最后一条线），
// 都不超过 css.MaxTracks。
func gridLine(s *css.Style, axis string) (start, span int) {
	// line 读一头：第几条线（-1 是从后面数），或者 "span n"。
	line := func(v string) (n, span int) {
		if f := strings.Fields(v); len(f) == 2 && strings.EqualFold(f[0], "span") {
			return 0, min(max(atoi(f[1], 0), 0), css.MaxTracks)
		}
		return atoi(v, 0), 0
	}
	start, span = line(s.Get("grid-" + axis + "-start"))
	end, endSpan := line(s.Get("grid-" + axis + "-end"))
	start = min(max(start, 0), css.MaxTracks)
	switch {
	case endSpan > 0:
		span = endSpan
	case start > 0 && end < 0:
		return start, -1
	case start > 0 && end > start:
		span = end - start
	}
	if start > 0 {
		span = min(span, css.MaxTracks-start+1)
	}
	return start, span
}

// tracks 把 CSS 的列换成 mygo 的。
func (r *hctx) tracks(ts []css.Track, fs float32) []style.Track {
	out := make([]style.Track, 0, len(ts))
	for _, t := range ts {
		switch {
		case t.Max.U == css.Fr:
			tr := style.Fr(clampPosDim(t.Max.V))
			switch {
			case t.Min.U == css.Auto:
				tr = tr.MinContent()
			case t.Min.U == css.Px || t.Min.U == css.Em || t.Min.U == css.Rem:
				tr = tr.Min(clampPosDim(t.Min.Resolve(fs, r.rem, 0)))
			}
			out = append(out, tr)
		case t.Max.U == css.Auto:
			out = append(out, style.FitContent())
		case t.Max.U == css.Percent:
			out = append(out, style.Fr(clampPosDim(t.Max.V)))
		case t.Min.U == css.Auto: // fit-content(x)
			out = append(out, style.FitContent())
		default:
			out = append(out, style.Fixed(clampPosDim(t.Max.Resolve(fs, r.rem, 0))))
		}
	}
	return out
}
