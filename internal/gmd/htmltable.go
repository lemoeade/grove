package gmd

import (
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// ---- <details> 折叠块

var (
	chevronRightIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M6 3.5l4.5 4.5L6 12.5"/></svg>`))
	chevronDownIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 6l4.5 4.5L12.5 6"/></svg>`))
)

// detailsNode 原生画 <details>/<summary> 折叠卡片；尊重作者 CSS 覆盖（边框、圆角、底色、内边距）。
func (r *hctx) detailsNode(h *hnode, pk parentKind) *slot {
	th := &r.st.th
	bx := h.box
	summary := bx.detailsSummary
	if summary == "" {
		summary = r.st.o.Strings.or(r.st.o.Strings.Details, "Details")
	}
	open := r.row.open(bx.detailsN, bx.detailsOpen)
	box := fixed(ui.Column().Role(ui.RoleGroup).Label(summary))
	box.Style(style.Overflow(style.Clip))
	prevBg, prevInk := r.bg, r.ink
	r.box(box, h)
	r.place(box, h, pk)
	borderCol := th.CodeBlockBorder
	if bx.borderMode == 0 && borderCol.A > 0 {
		box.Style(style.BorderWidth(1), style.BorderColor(borderCol))
	} else if bx.borderMode == 1 || bx.borderMode == 2 {
		borderCol = bx.borderCol
	}
	if !bx.hasRad && th.CodeBlockRadius > 0 {
		box.Style(style.Radius(th.CodeBlockRadius))
	}
	inside := *r // 正文是展开的时候才建的：那时 r 早画到别处去了
	box.el.Children(func() {
		p := ui.CollapsibleBase(open)
		look := style.Of(style.Align(style.Center), style.Gap(em(th, 0.4)), style.Padding(em(th, 0.45), em(th, 0.75)), style.Cursor(style.CursorPointer))
		if th.CodeBackground.A > 0 {
			look = style.Of(look, style.Hover(style.Background(th.CodeBackground)))
		}
		if borderCol.A > 0 {
			look = style.Of(look, style.When(open, style.BorderWidth(0, 0, 1, 0), style.BorderColor(borderCol)))
		}
		p.Trigger.Style(look).Label(summary).Children(func() {
			sz := em(th, 0.78)
			ui.Icon(func() *ui.SVG {
				if open.Get() {
					return chevronDownIcon
				}
				return chevronRightIcon
			}).Style(style.Width(sz), style.Height(sz), style.TextColor(th.Muted))
			ui.Text(summary).Style(style.FontWeight(th.StrongWeight), style.Grow(1), style.MinWidth(0))
		})
		p.Panel(func(ui.Element) {
			body := ui.Column()
			if !bx.hasPad {
				body.Style(style.Padding(em(th, 0.7), em(th, 0.9)))
			}
			in := inside
			body.Children(func() { in.flowKids(h, bx.detailsBody) })
		})
	})
	r.bg, r.ink = prevBg, prevInk
	return box
}

// open 是 r 里第 n 个 <details> 开没开：HTML、主题变了重做元素，开合还是读的人点成的样子。
func (r *blockRow) open(n int, def bool) *ui.Signal[bool] {
	for len(r.opens) <= n {
		r.opens = append(r.opens, nil)
	}
	if r.opens[n] == nil {
		r.opens[n] = ui.NewSignal(def)
	}
	return r.opens[n]
}

// ---- HTML 表格

// tableNode 画 <table>：未设样式的纯表格补上细腻的主题边框、圆角和横向滚动；带作者样式的完全按 CSS 排。
func (r *hctx) tableNode(h *hnode, pk parentKind) *slot {
	th := &r.st.th
	bx := h.box
	p := r.hs.tablePlan(h)
	unstyled := !p.styled && th.TableBorder.A > 0
	grid := func() *slot {
		el := fixed(ui.Box())
		if p.cols > 0 {
			el.Style(style.Columns(style.Tracks(p.tracks...)))
		}
		if unstyled {
			el.Style(style.BorderWidth(1), style.BorderColor(th.TableBorder), style.Overflow(style.Clip))
			if !bx.hasRad {
				el.Style(style.Radius(em(th, 0.3)))
			}
		}
		r.box(el, h)
		if pk == pkBlock && !bx.hasWidth {
			el.Style(style.AlignSelf(style.Start)) // 表格照内容宽，不铺满（和浏览器一样）
		}
		return el
	}
	prevBg, prevInk := r.bg, r.ink
	defer func() { r.bg, r.ink = prevBg, prevInk }()
	if unstyled && pk == pkBlock {
		wrap := fixed(ui.Column().Style(style.Overflow(style.ScrollX)))
		r.place(wrap, h, pk)
		wrap.el.Children(func() {
			el := grid().Style(style.NoShrink(true))
			el.el.Children(func() { r.table(el, h, p, true) })
		})
		return wrap
	}
	el := grid()
	r.place(el, h, pk)
	el.el.Children(func() { r.table(el, h, p, unstyled) })
	return el
}

// table 画 <table>：一个 grid，列数是最多的那一行，colspan 跨列。
func (r *hctx) table(el *slot, h *hnode, p *tablePlan, unstyled bool) {
	if p.cols == 0 {
		return
	}
	if !unstyled && h.box.borderSpacing > 0 {
		el.Style(style.Gap(h.box.borderSpacing))
	}
	top := 1 // 第一行表格行在 grid 的第几行：有标题时标题占第 1 行
	if p.caption != nil {
		r.node(p.caption, pkTableCell).Style(style.RowStart(1), style.ColumnStart(1), style.ColumnSpan(-1))
		top = 2
	}
	th := &r.st.th
	padX, padY := em(th, th.TableCellPadding[0]), em(th, th.TableCellPadding[1])
	for _, tc := range p.cells {
		cell := tc.cell
		cbx := cell.box
		rowBg := p.rows[tc.row].box.bg
		if unstyled && rowBg.A == 0 && cell.tag == "th" && th.TableHeader.A > 0 {
			rowBg = th.TableHeader
		}
		prevBg, prevInk := r.bg, r.ink
		if rowBg.A > 0 && cbx.bg.A == 0 {
			r.bg = over(rowBg, prevBg)
		}
		ce := r.node(cell, pkTableCell).Style(style.RowStart(top+tc.row), style.ColumnStart(tc.col+1))
		r.bg, r.ink = prevBg, prevInk
		if rowBg.A > 0 && cbx.bg.A == 0 {
			ce.Style(style.Background(rowBg))
		}
		if unstyled {
			if cbx.uaDefaultPad {
				ce.Style(style.Padding(padY, padX))
			}
			var bt, bl float32
			if tc.row > 0 || p.caption != nil {
				bt = 1
			}
			if tc.col > 0 {
				bl = 1
			}
			if bt > 0 || bl > 0 {
				ce.Style(style.BorderWidth(bt, 0, 0, bl), style.BorderColor(th.TableBorder))
			}
		}
		if tc.cols > 1 {
			ce.Style(style.ColumnSpan(tc.cols))
		}
		if tc.span > 1 {
			ce.Style(style.RowSpan(tc.span))
		}
	}
}

// tablePlan 是一张表排好的格子：每格在第几行第几列、跨几列几行，以及预建轨道与是否有作者样式。
type tablePlan struct {
	rows    []*hnode
	caption *hnode
	cells   []tableCell
	tracks  []style.Track
	cols    int // 列数（Grid 的轨道数）；0 是没有格子
	styled  bool
}

type tableCell struct {
	cell                 *hnode
	row, col, cols, span int // 行、列从 0 数；cols、span 是跨几列、几行
}

func (hs *htmlState) tablePlan(h *hnode) *tablePlan {
	if h.tplan != nil {
		return h.tplan
	}
	p := planTable(h)
	h.tplan = p
	return p
}

// planTable 照 HTML 的表格算法排：一行一行放，每格放在这一行里第一个没被上面的 rowspan 占着的列，
// 跨 colspan 列、rowspan 行（0 是到最后一行）；格子都给明确的行和列，不让 Grid 自己往下排
// （那样参差的行会接在上一行后面，rowspan 也不算）。
//
// 行数 × 列数不超过 maxTableCells：行多的表列数的上限跟着降，超出的格子不画（Grid 排明确位置的格子要一张
// 行 × 列的占位表，每帧都建；三万行、每行 colspan="1000" 就是三千万格）。
func planTable(h *hnode) *tablePlan {
	p := &tablePlan{}
	if h.box != nil && (h.box.borderMode != 0 || h.box.bg.A > 0 || h.box.hasGrad) {
		p.styled = true
	}
	var walk func(list []*hnode, depth int)
	walk = func(list []*hnode, depth int) {
		if depth >= maxHTMLDepth {
			return
		}
		for _, k := range list {
			switch k.dispKind() {
			case dispTableRow:
				p.rows = append(p.rows, k)
				if !p.styled && k.box != nil && (k.box.borderMode != 0 || k.box.bg.A > 0 || k.box.hasGrad) {
					p.styled = true
				}
			case dispTableRowGroup:
				walk(k.kids, depth+1)
			case dispTableCaption:
				p.caption = k
			}
		}
	}
	walk(h.kids, 0)
	p.rows = p.rows[:min(len(p.rows), maxTableRows)]
	if len(p.rows) == 0 {
		return p
	}
	maxCols := min(css.MaxTracks, max(1, maxTableCells/len(p.rows)))
	// until[列]：这一列被上面跨下来的格子占到第几行（不含）。跨行的格子只往下占，行又是从上往下排的，
	// 所以每列记一个数就够，不用行 × 列的表。
	var until []int
	for ri, row := range p.rows {
		c := 0
		for _, cell := range row.kids {
			if cell.tag == "" || cell.dispKind() != dispTableCell {
				continue
			}
			if !p.styled && cell.box != nil && (cell.box.borderMode != 0 || cell.box.bg.A > 0 || cell.box.hasGrad) {
				p.styled = true
			}
			want := colspan(cell)
			// 往右推进 c，直到 c..c+n-1 这几列全都没被上面 rowspan 占着，避免 colspan 与 rowspan 重叠。
			for c < maxCols {
				n := min(want, maxCols-c)
				blocked := -1
				for k := range n {
					if c+k < len(until) && until[c+k] > ri {
						blocked = c + k
						break
					}
				}
				if blocked < 0 {
					break
				}
				c = blocked + 1
			}
			if c >= maxCols {
				break
			}
			n := min(want, maxCols-c)
			span := rowspan(cell)
			if span == 0 || ri+span > len(p.rows) {
				span = len(p.rows) - ri
			}
			if span > 1 {
				for len(until) < c+n {
					until = append(until, 0)
				}
				for dc := range n {
					until[c+dc] = max(until[c+dc], ri+span)
				}
			}
			p.cells = append(p.cells, tableCell{cell, ri, c, n, span})
			c += n
			p.cols = max(p.cols, c)
		}
	}
	if p.cols > 0 {
		p.tracks = make([]style.Track, p.cols)
		for k := range p.tracks {
			p.tracks[k] = style.FitContent()
		}
	}
	return p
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

// ---- 图片与媒体块

// imgSide 是 <img> 的宽或高（p 是 "width" / "height"）：px（em、rem 换好了）或者对着容器的百分数。
type imgSide struct {
	v   float32
	pct bool // v 是百分之几，排版时对着容器的宽算（只有宽会是）
	ok  bool // 没写、auto、读不出是 false：照原大小
}

// imgSide 读 <img> 的一边：先看 CSS（width= / height= 属性也在里面，css.Presentational 换的），再看属性里的数。
// 百分数的宽留着给排版对着容器算——在这里按 0 算就成了 0 宽，图就没了。百分数的高对着父元素写明的高算成 px；
// 父元素的高没写明的跟 auto 一样（CSS 2.1 §10.5）。vw / vh 预览没有视口可对，当没写。
func (r *hctx) imgSide(h *hnode, p string) imgSide {
	if l, ok := css.ParseLength(h.st.Get(p)); ok {
		switch l.U {
		case css.Percent:
			if !validDim(l.V) {
				return imgSide{}
			}
			if p == "width" {
				return imgSide{v: l.V, pct: true, ok: true}
			}
			parent := h.parent
			if parent != nil && parent.tag == "picture" && !sized(parent.st, "height") {
				parent = parent.parent
			}
			if ph, ok := r.contentHeight(parent); ok {
				if v := l.V * ph / 100; validDim(v) {
					return imgSide{v: v, ok: true}
				}
			}
			return imgSide{}
		case css.Auto, css.Vw, css.Vh:
		default:
			if v := l.Resolve(r.fontSize(h.st), r.rem, 0); validDim(v) {
				return imgSide{v: v, ok: true}
			}
			return imgSide{}
		}
	}
	if v, ok := num(strings.TrimSuffix(h.attr(p), "px")); ok && validDim(v) {
		return imgSide{v: v, ok: true}
	}
	return imgSide{}
}

// contentHeight 是 h 写明的高（内容盒，px）；没写、auto、百分数、vw / vh 是 ok = false。
func (r *hctx) contentHeight(h *hnode) (float32, bool) {
	if h == nil || h.st == nil {
		return 0, false
	}
	s := h.st
	l, ok := css.ParseLength(s.Get("height"))
	if !ok {
		return 0, false
	}
	switch l.U {
	case css.Auto, css.Percent, css.Vw, css.Vh:
		return 0, false
	}
	v := l.Resolve(r.fontSize(s), r.rem, 0)
	if !validDim(v) {
		return 0, false
	}
	if s.Get("box-sizing") == "border-box" {
		v -= clampPosDim(r.px(s, "padding-top")) + clampPosDim(r.px(s, "padding-bottom")) + r.borderW(s, "top") + r.borderW(s, "bottom")
	}
	return clampPosDim(v), true
}

// picture 画 <picture>：把按 prefers-color-scheme 选出的图源交给内部的 <img> 画。
func (r *hctx) picture(h *hnode) *slot {
	bx := h.box
	if bx.picImg == nil {
		return fixed(ui.Box())
	}
	return r.img(bx.picImg, bx.picSrc)
}

// img 画 <img>：读好了照 width / height（属性或 CSS）或原大小，最宽和容器一样、允许缩窄；
// 未设 CSS 圆角且尺寸 >= 48×48 时自动补细腻圆角；没读好显示 alt 占位并附错误提示。
func (r *hctx) img(h *hnode, srcOverride string) *slot {
	st := r.st
	url := srcOverride
	if url == "" {
		url = h.box.imgSrc
	}
	return changing(func() shownImage { return st.image(url) }, func(im shownImage) ui.Element {
		bx := h.box
		if im.src == nil {
			th := &st.th
			return st.imagePlaceholder(bx.imgAlt, bx.imgTitle, im.err, em(th, 0.3), em(th, 0.5), bx.fontSize*0.875)
		}
		return st.loadedImg(bx, im.src)
	})
}

func (st *viewState) loadedImg(bx *resolvedBox, src ui.ImageSource) ui.Element {
	th := &st.th
	w, hh := bx.imgW, bx.imgH
	img := ui.Image(func() ui.ImageSource { return src }).Label(bx.imgAlt)
	img.Style(style.MaxWidth(style.Percent(100)))
	iw, ih := imageSize(src)
	if w.ok && validDim(w.v) {
		img.Style(style.Width(dimVal{v: w.v, set: true, pct: w.pct}.len()))
	} else {
		w.ok = false
	}
	if hh.ok && validDim(hh.v) {
		img.Style(style.Height(hh.v))
	} else {
		// ui.Image 自己带着原图的宽高：高放开，才跟着宽按比例算
		img.Style(style.Height(style.Auto))
		hh.ok = false
	}
	effW, effH := iw, ih
	// 两边都写了就照写的（可以不成比例）；只写了一边的另一边照原图的比例，都没写的是原大小。
	if iw > 0 && ih > 0 && finite32(iw) && finite32(ih) && !(w.ok && hh.ok) {
		switch {
		case hh.ok:
			// 只写了高：宽在这里照比例算好（只给 AspectRatio 的话，排版量宽时用的还是原图的宽，图就扁了）
			if cw := hh.v * iw / ih; validDim(cw) {
				img.Style(style.Width(cw))
				effW, effH = cw, hh.v
			}
		case !w.ok:
			img.Style(style.Width(iw))
		case !w.pct:
			effW, effH = w.v, w.v*ih/iw
		}
		if ar := iw / ih; finite32(ar) && ar > 0 {
			img.Style(style.AspectRatio(ar))
		}
	} else if w.ok && hh.ok {
		if w.pct {
			effH = hh.v
		} else {
			effW, effH = w.v, hh.v
		}
	}
	if bx.hasImgRad {
		if bx.imgRad > 0 {
			img.Style(style.Radius(bx.imgRad))
		}
	} else if effW >= 48 && effH >= 48 {
		img.Style(style.Radius(em(th, 0.3)), style.Overflow(style.Clip))
	}
	if bx.imgTitle != "" {
		img.Tooltip(bx.imgTitle)
	}
	return img
}
