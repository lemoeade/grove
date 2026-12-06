package gmd

import (
	"strings"

	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// ---- CSS Flexbox 与 Grid 布局

// flexContainer 按已解析的盒模型构造 flex 容器。
func (r *hctx) flexContainer(bx *resolvedBox) ui.Element {
	var el ui.Element
	if bx.flexCol {
		el = ui.Column(r.c)
	} else {
		el = ui.Row(r.c)
	}
	if bx.flexWrap {
		el.Wrap()
	}
	if bx.hasJustifyContent {
		el.Justify(bx.justifyContent)
	}
	el.AlignItems(bx.alignItems)
	if bx.hasAlignContent {
		el.AlignContent(bx.alignContent)
	}
	return el
}

// gridContainer 按已解析的盒模型构造 grid 容器；总格数超过上限时退化成普通 Column。
func (r *hctx) gridContainer(bx *resolvedBox) (ui.Element, parentKind) {
	if bx.gridTooLarge {
		// 总格数超过 maxTableCells：退化成普通 Column，避免 ui.Grid 分配超大占位表 OOM
		return ui.Column(r.c).AlignItems(ui.Stretch), pkBlock
	}
	el := ui.Grid(r.c)
	if bx.hasGridTracks {
		el.ColumnTracks(bx.gridTracks...)
	}
	if bx.hasJustifyItems {
		el.JustifyItems(bx.justifyItems)
	}
	if bx.hasAlignItems {
		el.AlignItems(bx.alignItems)
	}
	if bx.hasJustifyContent {
		el.Justify(bx.justifyContent)
	}
	return el, pkGrid
}

// items 画 flex / grid 容器的孩子：每个元素一项，连着的字是一项。
func (r *hctx) items(h *hnode, kind parentKind) {
	kids := h.kids
	runStart := -1
	flush := func(end int) {
		if runStart >= 0 && runStart < end {
			r.inline(h, kids[runStart:end], kind)
			runStart = -1
		}
	}
	for idx, k := range kids {
		switch {
		case k.tag == "":
			if runStart < 0 {
				runStart = idx
			}
		case k.box.disp == dispNone:
			flush(idx)
		default:
			flush(idx)
			r.node(k, kind)
		}
	}
	flush(len(kids))
}

// place 照元素在什么里面摆，上 flex / grid 项的属性。
func (r *hctx) place(el ui.Element, h *hnode, pk parentKind) {
	bx := h.box
	switch pk {
	case pkFlex:
		if bx.flexGrow > 0 {
			el.Grow(bx.flexGrow)
		}
		el.Shrink(bx.flexShrink)
		if bx.flexBasis.set {
			if bx.flexBasis.pct {
				el.BasisPercent(bx.flexBasis.v)
			} else {
				el.Basis(bx.flexBasis.v)
			}
		}
		if bx.hasAlignSelf {
			el.AlignSelf(bx.alignSelf)
		}
		if bx.hasMargin {
			el.Margin(bx.margin[0], bx.margin[1], bx.margin[2], bx.margin[3])
		}
	case pkGrid:
		if bx.gridColStart != 0 {
			el.ColumnStart(bx.gridColStart)
		}
		if bx.gridColSpan != 0 && bx.gridColSpan != 1 {
			el.ColumnSpan(bx.gridColSpan)
		}
		if bx.gridRowStart != 0 {
			el.RowStart(bx.gridRowStart)
		}
		if bx.gridRowSpan != 0 && bx.gridRowSpan != 1 {
			el.RowSpan(bx.gridRowSpan)
		}
		if bx.hasJustifySelf {
			el.JustifySelf(bx.justifySelf)
		}
		if bx.hasAlignSelf {
			el.AlignSelf(bx.alignSelf)
		}
		if bx.hasMargin {
			el.Margin(bx.margin[0], bx.margin[1], bx.margin[2], bx.margin[3])
		}
	case pkTableCell:
		// 表格的格和标题由 planTable 统一给行列和跨度，绝不套用 CSS grid-column / grid-row，免得绕开 maxTableCells 上限。
		if bx.hasJustifySelf {
			el.JustifySelf(bx.justifySelf)
		}
		if bx.hasAlignSelf {
			el.AlignSelf(bx.alignSelf)
		}
		if bx.hasMargin {
			el.Margin(bx.margin[0], bx.margin[1], bx.margin[2], bx.margin[3])
		}
	case pkInline:
		if bx.hasMargin {
			el.Margin(bx.margin[0], bx.margin[1], bx.margin[2], bx.margin[3])
		}
	}
}

// gridTooLarge 估算一个 grid 容器所有直接子项会撑出的最大列数与行数：
// 超过 maxTableCells（或 maxTableRows）时退化成普通 Column，避免 ui.Grid 分配超大占位表导致 OOM。
func gridTooLarge(h *hnode, nTracks int) bool {
	maxCol := max(1, nTracks)
	explicitRow := 0
	pinnedColRows := 0
	freeSlots := int64(0)
	maxFreeRowSpan := 0

	hasText := false
	flushText := func() {
		if !hasText {
			return
		}
		hasText = false
		freeSlots++
		maxFreeRowSpan = max(maxFreeRowSpan, 1)
	}
	for _, k := range h.kids {
		if k.tag == "" {
			if !k.blank() {
				hasText = true
			}
			continue
		}
		var disp displayKind
		var oob bool
		var cs, cspan, rs, rspan int
		if k.box != nil {
			disp, oob = k.box.disp, k.box.outOfFlow
			cs, cspan = k.box.gridColStart, k.box.gridColSpan
			rs, rspan = k.box.gridRowStart, k.box.gridRowSpan
		} else {
			disp, oob = parseDisplay(k.get("display")), k.outOfFlow()
			cs, cspan = gridLine(k.st, "column")
			rs, rspan = gridLine(k.st, "row")
		}
		if disp == dispNone || oob {
			continue
		}
		flushText()
		cw := max(cspan, 1)
		rh := max(rspan, 1)
		if cs > 0 {
			if cspan > 0 {
				maxCol = max(maxCol, cs+cspan-1)
			} else {
				maxCol = max(maxCol, cs)
			}
		} else if cspan > 0 {
			maxCol = max(maxCol, cspan)
		}
		if rs > 0 {
			if rspan > 0 {
				explicitRow = max(explicitRow, rs+rspan-1)
			} else {
				explicitRow = max(explicitRow, rs)
			}
		} else if cs > 0 {
			pinnedColRows += rh
		} else {
			freeSlots += int64(2*cw-1) * int64(rh)
			maxFreeRowSpan = max(maxFreeRowSpan, rh)
		}
	}
	flushText()
	freeRows := 0
	if freeSlots > 0 {
		freeRows = int((freeSlots+int64(maxCol)-1)/int64(maxCol)) + maxFreeRowSpan
	}
	estRows := max(1, explicitRow+pinnedColRows+freeRows)
	return estRows > maxTableRows || int64(maxCol)*int64(estRows) > maxTableCells
}

// gridLine 读 grid-column / grid-row：起始线（0 是自动，显式位置夹在 1..css.MaxTracks）
// 和跨几格（0 是默认 1，正数夹在 1..css.MaxTracks，-1 是到最后一条线）。
func gridLine(s *css.Style, axis string) (start, span int) {
	a, b := s.Get("grid-"+axis+"-start"), s.Get("grid-"+axis+"-end")
	if a == "" && b == "" {
		v := s.Get("grid-" + axis)
		if v == "" {
			return 0, 0
		}
		parts := strings.SplitN(v, "/", 2)
		a = strings.TrimSpace(parts[0])
		if len(parts) == 2 {
			b = strings.TrimSpace(parts[1])
		}
	}
	spanOf := func(v string) (int, bool) {
		if f := strings.Fields(v); len(f) == 2 && strings.EqualFold(f[0], "span") {
			n := atoi(f[1], 0)
			if n < 1 {
				return 0, false
			}
			return min(n, css.MaxTracks), true
		}
		return 0, false
	}
	if n, ok := spanOf(a); ok {
		span = n
	} else if a != "" && a != "auto" {
		if n := atoi(a, 0); n >= 1 {
			start = min(n, css.MaxTracks)
		}
	}
	if n, ok := spanOf(b); ok {
		span = n
	} else if b != "" && b != "auto" {
		end := atoi(b, 0)
		switch {
		case end < 0 && start > 0:
			span = -1 // 到最后一条线
		case end > start && start > 0:
			span = min(end-start, css.MaxTracks)
		}
	}
	if start > 0 && span > 0 {
		span = min(span, max(1, css.MaxTracks-start+1))
	}
	return start, span
}

// tracks 把 CSS 的列换成 mygo 的。
func (r *hctx) tracks(ts []css.Track, fs float32) []ui.Track {
	out := make([]ui.Track, 0, len(ts))
	for _, t := range ts {
		switch {
		case t.Max.U == css.Fr:
			tr := ui.Fr(clampPosDim(t.Max.V))
			switch {
			case t.Min.U == css.Auto:
				tr = tr.MinContent()
			case t.Min.U == css.Px || t.Min.U == css.Em || t.Min.U == css.Rem:
				tr = tr.Min(clampPosDim(t.Min.Resolve(fs, r.rem, 0)))
			}
			out = append(out, tr)
		case t.Max.U == css.Auto:
			out = append(out, ui.FitContent())
		case t.Max.U == css.Percent:
			out = append(out, ui.Fr(clampPosDim(t.Max.V)))
		case t.Min.U == css.Auto: // fit-content(x)
			out = append(out, ui.FitContent())
		default:
			out = append(out, ui.Fixed(clampPosDim(t.Max.Resolve(fs, r.rem, 0))))
		}
	}
	return out
}
