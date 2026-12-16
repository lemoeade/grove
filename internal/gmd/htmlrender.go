package gmd

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"
)

// hctx 是摆一段 HTML 时往下传的。
type hctx struct {
	st  *viewState
	row *blockRow // 画在哪一行里（复制用、<details> 开没开记在上面）
	hs  *htmlState
	rem float32
	ground
}

func (st *viewState) newHTML(hs *htmlState, row *blockRow) *hctx {
	return &hctx{st: st, row: row, hs: hs, rem: st.th.FontSize, ground: ground{bg: st.uiTh.Background}}
}

// renderHTML 画排好样式的一段 HTML，字记在 row 名下。
func (st *viewState) renderHTML(hs *htmlState, row *blockRow) {
	r := st.newHTML(hs, row)
	ui.Column().Children(func() { r.flow(hs.body, hs.body.kids) })
}

// parentKind 是元素在什么里面摆：块的流、flex、grid、表格单元格，或者行内（一行会折的 Row 里的一项）。
type parentKind uint8

const (
	pkBlock parentKind = iota
	pkFlex
	pkGrid
	pkTableCell
	pkInline
)

// node 画一个元素：块、flex、grid、表格、<details>、未设样式的 <pre>，或者 flex / grid 里被当成块的行内元素。
func (r *hctx) node(h *hnode, pk parentKind) *slot {
	switch h.tag {
	case "img":
		return r.place(r.img(h, ""), h, pk)
	case "picture":
		return r.place(r.picture(h), h, pk)
	case "details":
		return r.details(h, pk)
	case "pre":
		if th := &r.st.th; !r.decorated(h.st) && (th.CodeBlockBackground.A > 0 || th.CodeColors != nil) {
			return r.preBlock(h, pk)
		}
	}
	var el *slot
	inside := pkBlock
	switch h.disp {
	case dispTable, dispInlineTable:
		return r.tableNode(h, pk)
	case dispFlex, dispInlineFlex:
		el, inside = r.flexContainer(h.st), pkFlex
	case dispGrid, dispInlineGrid:
		el, inside = r.gridContainer(h)
	default:
		el = fixed(ui.Column())
	}
	outside := r.ground
	r.box(el, h)
	r.place(el, h, pk)
	el.el.Children(func() {
		if h.disp == dispListItem {
			r.marker(h)
		}
		if inside == pkBlock {
			r.flow(h, h.kids)
		} else {
			r.items(h, inside)
		}
	})
	r.ground = outside
	return el
}

// ---- 块的流

// flowItem 是流里的一项：一个块，或者一段行内内容（没有外边距）。
type flowItem struct {
	el     *slot
	margin [4]float32
}

// flow 画 h 里的 kids：块一个一个往下，连着的行内内容一段一个 RichText；上下外边距照 CSS 合并。
func (r *hctx) flow(h *hnode, kids []*hnode) {
	var items []flowItem
	var run []*hnode
	flush := func() {
		if el, ok := r.inline(h, run); ok {
			items = append(items, flowItem{el: fixed(el)})
		}
		run = nil
	}
	for _, k := range kids {
		switch {
		case k.disp == dispNone:
		case k.outOfFlow():
			r.node(k, pkBlock)
		case k.blockLevel():
			flush()
			items = append(items, flowItem{r.node(k, pkBlock), r.margins(k.st)})
		default:
			run = append(run, k)
		}
	}
	flush()

	keepTop, keepBottom := r.keepsMargins(h)
	vertical := func(m float32) float32 { // 上下的 auto 就是 0，负的不管
		if style.IsAutoMargin(m) {
			return 0
		}
		return max(m, 0)
	}
	above := float32(0) // 上一项的下外边距
	for k, it := range items {
		top, right, bottom, left := max(above, vertical(it.margin[0])), it.margin[1], vertical(it.margin[2]), it.margin[3]
		above = bottom
		if k == 0 && !keepTop {
			top = 0
		}
		if k < len(items)-1 || !keepBottom {
			bottom = 0
		}
		it.el.Style(style.Margin(top, right, bottom, left))
		switch {
		case !style.IsAutoMargin(left):
		case style.IsAutoMargin(right):
			it.el.Style(style.AlignSelf(style.Center))
		default:
			it.el.Style(style.AlignSelf(style.End))
		}
	}
}

// keepsMargins 说第一个孩子的上外边距、最后一个的下外边距留不留在 h 里面：h 有边框、内边距或者自己开块格式上下文才留，
// 不然在 CSS 里和 h 外面的合并了。
func (r *hctx) keepsMargins(h *hnode) (top, bottom bool) {
	if h == r.hs.body {
		return false, false
	}
	s := h.st
	root := overflows(s) || s.Get("display") == "flow-root" || h.flexOrGrid() || h.parent != nil && h.parent.flexOrGrid()
	switch h.disp {
	case dispInlineBlock, dispTableCell, dispListItem:
		root = true
	}
	pad, b := r.padding(s), r.borders(s).w
	return root || pad[0]+b[0] > 0, root || pad[2]+b[2] > 0
}

func (h *hnode) flexOrGrid() bool {
	switch h.disp {
	case dispFlex, dispInlineFlex, dispGrid, dispInlineGrid:
		return true
	}
	return false
}

// ---- 列表

// marker 画列表项前面的记号。
func (r *hctx) marker(h *hnode) {
	text := listMarker(h)
	if text == "" {
		return
	}
	fs := r.fontSize(h.st)
	ui.Text(text).Unselectable().Style(style.Position(style.Absolute), style.Left(-fs*1.6), style.Top(0), style.Width(fs*1.2),
		style.TextAlign(style.End), style.FontFeatures("tnum"))
}

// listMarker 是列表项的记号：圆点、编号，或者作者给的字；没有是 ""。
func listMarker(h *hnode) string {
	n := h.ord + 1
	if h.parent != nil && h.parent.tag == "ol" {
		n = atoi(h.parent.attr("start"), 1) + h.ord
	}
	n = atoi(h.attr("value"), n)
	v := strings.TrimSpace(h.get("list-style-type"))
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		return unescapeCSS(v[1 : len(v)-1])
	}
	switch strings.ToLower(v) {
	case "none":
		return ""
	case "circle":
		return "◦"
	case "square":
		return "▪"
	case "decimal":
		return orderedMarker(n, '.')
	case "lower-alpha", "lower-latin":
		return alpha(n, 'a') + "."
	case "upper-alpha", "upper-latin":
		return alpha(n, 'A') + "."
	case "lower-roman":
		return strings.ToLower(roman(n)) + "."
	case "upper-roman":
		return roman(n) + "."
	}
	return "•"
}

// alpha 是字母编号（CSS 的 lower-alpha / upper-alpha）：a…z，过了 z 是 aa、ab……；0 和负数没有字母，照十进制。
func alpha(n int, first byte) string {
	if n <= 0 {
		return strconv.Itoa(n)
	}
	var b []byte
	for n > 0 {
		n--
		b = append(b, first+byte(n%26))
		n /= 26
	}
	slices.Reverse(b)
	return string(b)
}

func roman(n int) string {
	if n <= 0 || n >= 4000 {
		return strconv.Itoa(n)
	}
	vals := [...]int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := [...]string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for k, v := range vals {
		for n >= v {
			b.WriteString(syms[k])
			n -= v
		}
	}
	return b.String()
}

// ---- <pre>

// preBlock 画作者没写边框、底色的 <pre>：和 Markdown 的代码块一样的底色、边框、横向滚动和语法高亮。
func (r *hctx) preBlock(h *hnode, pk parentKind) *slot {
	th := &r.st.th
	tx := &r.st.o.Strings
	code, lang, plain := plainCode(h)
	box := fixed(ui.Column().Role(ui.RoleGroup).Label(codeLabel(tx.or(tx.Code, "Code"), lang)))
	box.Style(codeBoxLook(th), style.Radius(th.CodeBlockRadius))
	r.round(box, h.st)
	r.sizes(box, h.st)
	r.effects(box, h.st)
	r.place(box, h, pk)
	pad := style.Padding(em(th, th.CodeBlockPadding))
	if v := r.padding(h.st); v != [4]float32{} {
		pad = fourSides(style.Padding, v)
	}
	outside := r.ground
	r.ground = ground{bg: over(th.CodeBlockBackground, outside.bg)}
	box.el.Children(func() {
		codeScroller(th, pad, func() {
			if plain {
				r.st.note(ui.Spans(uiSpans(highlightCode(code, lang, th))).Style(style.NoWrap(true)), r.row, lineHTML)
			} else {
				r.flow(h, h.kids)
			}
		})
	})
	r.ground = outside
	return box
}

// plainCode 是 <pre>（或者只包着一个 <code> 的 <pre>）里的代码和语言；里面有别的标签、伪元素时 ok 是 false。
func plainCode(h *hnode) (code, lang string, ok bool) {
	src := h
	if k := slices.IndexFunc(h.kids, func(k *hnode) bool { return k.tag == "code" }); k >= 0 {
		src = h.kids[k]
		for _, o := range h.kids {
			if o != src && o.tag != "br" && !o.blank() {
				return "", "", false
			}
		}
	}
	var b strings.Builder
	for _, k := range src.kids {
		switch k.tag {
		case "":
			b.WriteString(k.text)
		case "br":
			b.WriteByte('\n')
		default:
			return "", "", false
		}
	}
	return strings.TrimSuffix(b.String(), "\n"), cmp.Or(codeLang(src), codeLang(h)), true
}

// codeLang 是 class 里写的语言：language-go、lang-go。
func codeLang(h *hnode) string {
	for _, f := range strings.Fields(h.attr("class")) {
		for _, p := range [...]string{"language-", "lang-"} {
			if l, ok := strings.CutPrefix(f, p); ok && l != "" {
				return l
			}
		}
	}
	return ""
}

// ---- <details>

var (
	chevronRightIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M6 3.5l4.5 4.5L6 12.5"/></svg>`))
	chevronDownIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 6l4.5 4.5L12.5 6"/></svg>`))
)

// details 画 <details>：能展开的卡片；作者写了边框、圆角、底色、内边距的照他的。
func (r *hctx) details(h *hnode, pk parentKind) *slot {
	th := &r.st.th
	summary := cmp.Or(summaryText(h), r.st.o.Strings.or(r.st.o.Strings.Details, "Details"))
	_, open := h.Attr("open")
	opened := r.row.open(h.ord, open)
	box := fixed(ui.Column().Role(ui.RoleGroup).Label(summary))
	box.Style(style.Overflow(style.Clip), style.Radius(th.CodeBlockRadius))
	outside := r.ground
	r.box(box, h)
	r.place(box, h, pk)
	line := th.CodeBlockBorder
	if b := r.borders(h.st); !b.any() && line.A > 0 {
		box.Style(style.BorderWidth(1), style.BorderColor(line))
	} else if c, ok := b.color(); ok && b.any() {
		line = c
	}
	inside := *r // 正文是展开的时候才建的：那时 r 早画到别处去了
	box.el.Children(func() {
		p := ui.CollapsibleBase(opened)
		p.Trigger.Style(style.Align(style.Center), style.Gap(em(th, 0.4)), style.Padding(em(th, 0.45), em(th, 0.75)), style.Cursor(style.CursorPointer))
		if th.CodeBackground.A > 0 {
			p.Trigger.Style(style.Hover(style.Background(th.CodeBackground)))
		}
		if line.A > 0 {
			p.Trigger.Style(style.When(opened, style.BorderWidth(0, 0, 1, 0), style.BorderColor(line)))
		}
		p.Trigger.Label(summary).Children(func() {
			sz := em(th, 0.78)
			ui.Icon(func() *ui.SVG {
				if opened.Get() {
					return chevronDownIcon
				}
				return chevronRightIcon
			}).Style(style.Width(sz), style.Height(sz), style.TextColor(th.Muted))
			ui.Text(summary).Style(style.FontWeight(th.StrongWeight), style.Grow(1), style.MinWidth(0))
		})
		p.Panel(func(ui.Element) {
			body := ui.Column()
			if r.padding(h.st) == [4]float32{} {
				body.Style(style.Padding(em(th, 0.7), em(th, 0.9)))
			}
			kids := slices.DeleteFunc(slices.Clone(h.kids), func(k *hnode) bool { return k.tag == "summary" })
			in := inside
			body.Children(func() { in.flow(h, kids) })
		})
	})
	r.ground = outside
	return box
}

// summaryText 是 <details> 第一个 <summary> 里的字，<br> 当空格。
func summaryText(h *hnode) string {
	var b strings.Builder
	var walk func(h *hnode)
	walk = func(h *hnode) {
		b.WriteString(h.text)
		if h.tag == "br" {
			b.WriteByte(' ')
		}
		for _, k := range h.kids {
			walk(k)
		}
	}
	if k := slices.IndexFunc(h.kids, func(k *hnode) bool { return k.tag == "summary" }); k >= 0 {
		walk(h.kids[k])
	}
	return strings.Join(strings.Fields(b.String()), " ")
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
