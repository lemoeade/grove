package gmd

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// tableNode 画 <table>：作者没给边框、底色的补上主题的细边框、圆角，太宽时横着滚；给了的完全照 CSS。
func (r *hctx) tableNode(h *hnode, pk parentKind) *slot {
	p := planTable(h)
	plain := r.st.th.TableBorder.A > 0 && !r.decorated(h.st) &&
		!slices.ContainsFunc(p.rows, func(row *hnode) bool { return r.decorated(row.st) }) &&
		!slices.ContainsFunc(p.cells, func(c tableCell) bool { return r.decorated(c.cell.st) })
	outside := r.ground
	defer func() { r.ground = outside }()
	if plain && pk == pkBlock {
		wrap := fixed(ui.Column().Style(style.Overflow(style.ScrollX)))
		r.place(wrap, h, pk)
		wrap.el.Children(func() { r.table(h, p, pk, plain).Style(style.NoShrink(true)) })
		return wrap
	}
	return r.place(r.table(h, p, pk, plain), h, pk)
}

// table 画排好的一张表：一个 grid，列照内容宽。
func (r *hctx) table(h *hnode, p *tablePlan, pk parentKind, plain bool) *slot {
	th := &r.st.th
	el := fixed(ui.Box())
	if p.cols > 0 {
		el.Style(style.Columns(style.Tracks(slices.Repeat([]style.Track{style.FitContent()}, p.cols)...)))
	}
	if plain {
		el.Style(style.BorderWidth(1), style.BorderColor(th.TableBorder), style.Overflow(style.Clip), style.Radius(em(th, 0.3)))
	}
	r.box(el, h)
	if pk == pkBlock && !sized(h.st, "width") {
		el.Style(style.AlignSelf(style.Start)) // 表格照内容宽，不铺满（和浏览器一样）
	}
	if !plain && h.get("border-collapse") != "collapse" {
		el.Style(style.Gap(r.posPx(h.st, "border-spacing")))
	}
	el.el.Children(func() {
		top := 1 // 第一行在 grid 的第几行：有标题时标题占第 1 行
		if p.caption != nil && p.cols > 0 {
			r.node(p.caption, pkTableCell).Style(style.RowStart(1), style.ColumnStart(1), style.ColumnSpan(-1))
			top = 2
		}
		for _, c := range p.cells {
			ce := r.tableCell(c, p.rows[c.row], plain)
			ce.Style(style.RowStart(top+c.row), style.ColumnStart(c.col+1))
			if c.cols > 1 {
				ce.Style(style.ColumnSpan(c.cols))
			}
			if c.span > 1 {
				ce.Style(style.RowSpan(c.span))
			}
			if plain {
				// 格子之间的线：上面、左边有东西的才画
				var line [4]float32
				if top+c.row > 1 {
					line[0] = 1
				}
				if c.col > 0 {
					line[3] = 1
				}
				ce.Style(fourSides(style.BorderWidth, line), style.BorderColor(th.TableBorder))
			}
		}
	})
	return el
}

// tableCell 画 row 这一行里的一格；格子没有底色的用行的，plain 的表头用主题的。
func (r *hctx) tableCell(c tableCell, row *hnode, plain bool) *slot {
	th := &r.st.th
	cell := c.cell
	outside := r.ground
	defer func() { r.ground = outside }()
	bg, _ := r.background(row.st)
	if plain && cell.tag == "th" {
		bg = th.TableHeader
	}
	if own, _ := r.background(cell.st); own.A > 0 {
		bg = Color{}
	}
	r.ground = r.cover(r.ground, bg, cell.st)
	el := r.node(cell, pkTableCell)
	if bg.A > 0 {
		el.Style(style.Background(bg))
	}
	if plain && defaultPadding(cell) {
		el.Style(style.Padding(em(th, th.TableCellPadding[1]), em(th, th.TableCellPadding[0])))
	}
	return el
}

// defaultPadding 是 cell 的内边距还是 UA 样式表的 1px（作者没写过）。
func defaultPadding(cell *hnode) bool {
	for _, side := range sides {
		if cell.get("padding-"+side) != "1px" {
			return false
		}
	}
	return !strings.Contains(strings.ToLower(cell.attr("style")), "padding")
}

// tablePlan 是一张表排好的格子：每格在第几行第几列、跨几列几行。
type tablePlan struct {
	rows    []*hnode
	caption *hnode
	cells   []tableCell
	cols    int // 列数（Grid 的轨道数）；0 是没有格子
}

type tableCell struct {
	cell                 *hnode
	row, col, cols, span int // 行、列从 0 数；cols、span 是跨几列、几行
}

// planTable 排一张表：照 HTML 的表格算法摆格子（placeTable），并掉空的行和列（pack），再套上 Grid 的上限（capCols）。
func planTable(h *hnode) *tablePlan {
	p := placeTable(h)
	p.pack()
	if p.capCols() {
		p.pack() // 去掉了格子，又可能空出行和列来
	}
	return p
}

// 摆格子时列数先放宽（并掉空列以后才是 Grid 的列）：最多 maxPlacedCols 列，行数 × 列数不超过 maxPlacedCells
// （每格要看它跨的每一列被没被上面占着），放不下的格子不画。
const (
	maxPlacedCols  = 1 << 16
	maxPlacedCells = 1 << 24
)

// placeTable 照 HTML 的表格算法摆：一行一行放，每格放在这一行里第一个没被上面的 rowspan 占着的列，
// 跨 colspan 列、rowspan 行（0 是到最后一行）；格子都给明确的行和列，不让 Grid 自己往下排
// （那样参差的行会接在上一行后面，rowspan 也不算）。
func placeTable(h *hnode) *tablePlan {
	p := &tablePlan{}
	p.addRows(h.kids)
	p.rows = p.rows[:min(len(p.rows), maxTableRows)]
	if len(p.rows) == 0 {
		return p
	}
	maxCols := min(maxPlacedCols, max(1, maxPlacedCells/len(p.rows)))
	// until[列]：这一列被上面跨下来的格子占到第几行（不含）。跨行的格子只往下占，行又是从上往下排的，
	// 所以每列记一个数就够，不用行 × 列的表。用到哪一列长到哪一列。
	var until []int
	for ri, row := range p.rows {
		c := 0
		for _, cell := range row.kids {
			if cell.tablePart() != dispTableCell {
				continue
			}
			// 往右找连着的 n 列，都没被上面的 rowspan 占着
			n := 0
			for want := colspan(cell); n < min(want, maxCols-c); n++ {
				if c+n < len(until) && until[c+n] > ri {
					c += n + 1
					n = -1
				}
			}
			if n == 0 {
				break
			}
			span := rowspan(cell)
			if span == 0 || ri+span > len(p.rows) {
				span = len(p.rows) - ri
			}
			if c+n > len(until) {
				until = append(until, make([]int, c+n-len(until))...)
			}
			for k := range n {
				until[c+k] = ri + span
			}
			p.cells = append(p.cells, tableCell{cell, ri, c, n, span})
			c += n
			p.cols = max(p.cols, c)
		}
	}
	return p
}

// pack 并掉没有格子从它开始的列和行，跨过它们的格子少跨几条。<td colspan="1000"> 在三列的表里是"跨到头"的写法：
// 多出来的 997 列里什么都没有，浏览器里不占宽度，空的 <tr>、被上面的 rowspan 占满的行也一样，并掉以后画出来一样。
// 留着就贵了：Grid 给跨着空轨道的格子分大小，一张表下来是 格子数 × 轨道数² 的事，两千行、每行一个
// colspan="1000" 要排十几秒，一格 rowspan="0" 跨三万行也是。
func (p *tablePlan) pack() {
	// colsLeft[i]、rowsAbove[i] 是第 i 列左边、第 i 行上面留下几条：有格子从那里开始的才留
	colsLeft, rowsAbove := make([]int, p.cols+1), make([]int, len(p.rows)+1)
	for _, c := range p.cells {
		colsLeft[c.col+1], rowsAbove[c.row+1] = 1, 1
	}
	for i := range p.cols {
		colsLeft[i+1] += colsLeft[i]
	}
	for i := range p.rows {
		rowsAbove[i+1] += rowsAbove[i]
	}
	if colsLeft[p.cols] == p.cols && rowsAbove[len(p.rows)] == len(p.rows) {
		return
	}
	for i := range p.cells {
		c := &p.cells[i]
		c.cols, c.col = colsLeft[c.col+c.cols]-colsLeft[c.col], colsLeft[c.col]
		c.span, c.row = rowsAbove[c.row+c.span]-rowsAbove[c.row], rowsAbove[c.row]
	}
	p.cols = colsLeft[p.cols]
	rows := p.rows[:0]
	for i, row := range p.rows {
		if rowsAbove[i+1] > rowsAbove[i] {
			rows = append(rows, row)
		}
	}
	p.rows = rows
}

// capCols 套上 Grid 的上限：列数不超过 css.MaxTracks，行数 × 列数不超过 maxTableCells（Grid 排明确位置的格子要一张
// 行 × 列的占位表），所以行多的表列数的上限跟着降。超出的格子不画，跨出去的截短；去掉了格子返回 true。
func (p *tablePlan) capCols() bool {
	limit := min(css.MaxTracks, max(1, maxTableCells/max(1, len(p.rows))))
	if p.cols <= limit {
		return false
	}
	cells := p.cells[:0]
	for _, c := range p.cells {
		if c.col < limit {
			c.cols = min(c.cols, limit-c.col)
			cells = append(cells, c)
		}
	}
	dropped := len(cells) < len(p.cells)
	p.cells, p.cols = cells, limit
	return dropped
}

// addRows 收 list 里的行（连同 <thead>、<tbody> 里的）和标题。
func (p *tablePlan) addRows(list []*hnode) {
	for _, k := range list {
		switch k.tablePart() {
		case dispTableRow:
			p.rows = append(p.rows, k)
		case dispTableRowGroup:
			p.addRows(k.kids)
		case dispTableCaption:
			p.caption = k
		}
	}
}

// tablePart 是 h 在表格里算什么。<td>、<tr>、<tbody> 写了 display: flex、block 也还是格子、行、行组
// （浏览器给它们套一层匿名的格子，照样在表里），里面才照写的排；none 的不画。
func (h *hnode) tablePart() display {
	if h.disp == dispNone {
		return dispNone
	}
	switch h.tag {
	case "td", "th":
		return dispTableCell
	case "tr":
		return dispTableRow
	case "thead", "tbody", "tfoot":
		return dispTableRowGroup
	}
	return h.disp
}

// maxTableCells 是一张表最多占多少格（行数 × 列数）。
const maxTableCells = 1 << 20

// maxTableRows 是表格最多画多少行：Grid 的行号是 16 位的。
const maxTableRows = 30000

// maxRowspan 是 rowspan 最大取多少（HTML 标准把它夹在 0 到 65534 之间，0 是跨到这一组的最后一行）。
const maxRowspan = 65534

// rowspan 是单元格跨几行，最多 maxRowspan；0 是跨到最后一行。负数按"解析非负整数"失败算，取默认的 1
// （和浏览器一样，不能夹成 0 变成跨到底）。
func rowspan(cell *hnode) int {
	n := atoi(cell.attr("rowspan"), 1)
	if n < 0 {
		return 1
	}
	return min(n, maxRowspan)
}

// maxColspan 是 colspan 最大取多少（HTML 标准把它夹在 1 到 1000 之间）：<td colspan="200000000"> 不能变成两亿列。
const maxColspan = 1000

// colspan 是单元格跨几列，夹在 1 到 maxColspan 之间。
func colspan(cell *hnode) int {
	return min(max(1, atoi(cell.attr("colspan"), 1)), maxColspan)
}
