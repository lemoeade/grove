package gmd

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// hctx 是摆 HTML 时往下传的：在哪个视图、哪一块，字底下是什么颜色。
type hctx struct {
	st      *viewState
	row     *blockRow // 画在哪一行里（复制用、<details> 开没开记在上面）
	hs      *htmlState
	bg      Color  // 字底下的颜色：作者的字色和它几乎看不出时换一个
	ink     Color  // 作者给了底色、没给字色时字的颜色（A == 0 是照样式的）
	rootC   string // 根的 color：字色是它就是作者没写过
	rootCol Color  // 根的 color 解析后的颜色值
	rem     float32
	details int // 排版时数到第几个 <details>
	depth   int // 当前递归嵌套层数（不超过 maxHTMLDepth）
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

// renderHTML 画排好样式的一段 HTML，字记在 row 名下。
func (st *viewState) renderHTML(hs *htmlState, row *blockRow) {
	r := &hctx{
		st:      st,
		row:     row,
		hs:      hs,
		bg:      st.uiTh.Background,
		rootC:   hs.rootC,
		rootCol: hs.rootCol,
		rem:     st.th.FontSize,
	}
	ui.Column().Children(func() { r.flow(&hs.rootNode) })
}

// ---- 长度、颜色

func (r *hctx) fontSize(s *css.Style) float32 {
	if l, ok := css.ParseLength(s.Get("font-size")); ok && l.U == css.Px && l.V > 0 {
		return clampPosDim(l.V)
	}
	return r.st.th.FontSize
}

// length 是 s 的 p（px），百分数对着 pct；没写、auto、读不出或非有限数是 ok = false。
func (r *hctx) length(s *css.Style, p string, pct float32) (float32, bool) {
	l, ok := css.ParseLength(s.Get(p))
	if !ok || l.U == css.Auto {
		return 0, false
	}
	v := l.Resolve(r.fontSize(s), r.rem, pct)
	if !finite32(v) {
		return 0, false
	}
	return v, true
}

// maxLayoutDim 是单个盒子或图片尺寸的合理上限（px）：拦截 1e38px 这类极端值，免得在布局引擎里 float32 溢出或冲掉坐标精度。
const maxLayoutDim = 1e6

func finite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func validDim(v float32) bool {
	return finite32(v) && v >= 0 && v <= maxLayoutDim
}

// clampDim 把布局长度夹紧到 [-maxLayoutDim, maxLayoutDim]：NaN 归 0，±Inf 和超大数截到上限，避免布局引擎里 float32 溢出。
func clampDim(v float32) float32 {
	f := float64(v)
	if math.IsNaN(f) {
		return 0
	}
	if f > maxLayoutDim {
		return maxLayoutDim
	}
	if f < -maxLayoutDim {
		return -maxLayoutDim
	}
	return v
}

// clampPosDim 把非负布局尺寸夹紧到 [0, maxLayoutDim]：NaN / 负数归 0，+Inf 和超大数截到上限。
func clampPosDim(v float32) float32 {
	f := float64(v)
	if math.IsNaN(f) || f <= 0 {
		return 0
	}
	if f > maxLayoutDim {
		return maxLayoutDim
	}
	return v
}

func (r *hctx) px(s *css.Style, p string) float32 {
	l, ok := css.ParseLength(s.Get(p))
	if !ok || l.U == css.Auto {
		return 0
	}
	return clampDim(l.Resolve(r.fontSize(s), r.rem, 0))
}

func toUI(c css.Color) Color { return style.RGBA(c.R, c.G, c.B, c.A) }

func (r *hctx) color(v string) Color { return parseColorUI(v) }

// luminance 是相对亮度（WCAG）。
func luminance(c Color) float64 {
	ch := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

func contrast(a, b Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// over 是 c 盖在 bg 上的颜色。
func over(c, bg Color) Color {
	if c.A == 255 || bg.A == 0 {
		return c
	}
	a := float64(c.A) / 255
	mix := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*a + float64(y)*(1-a))) }
	return style.RGB(mix(c.R, bg.R), mix(c.G, bg.G), mix(c.B, bg.B))
}

// textColor 是 s 的字色：作者没写过、又在作者的底色上时用 ink；和底下的颜色几乎分不出时（暗色主题里写死的深灰字）换成看得清的。
func (r *hctx) textColor(s *css.Style) Color {
	v := s.Get("color")
	return resolveTextColor(parseColorUI(v), v == r.rootC, r.bg, r.ink)
}

// readable 是 bg 上看得清的字色。
func readable(bg Color) Color {
	if luminance(bg) > 0.4 {
		return style.Hex("#1f2328")
	}
	return style.Hex("#e6edf3")
}

// sized 是 s 写了 p（不是 auto）。
func sized(s *css.Style, p string) bool {
	v := s.Get(p)
	return v != "" && v != "auto"
}

func num(v string) (float32, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 32)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return float32(f), true
}

func atoi(v string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func alignOf(v string) (style.Alignment, bool) {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "flex-start", "start", "left", "self-start":
		return style.Start, true
	case "center", "safe center":
		return style.Center, true
	case "flex-end", "end", "right", "self-end":
		return style.End, true
	case "stretch", "normal":
		return style.Stretch, true
	case "baseline", "first baseline", "last baseline":
		return style.Baseline, true
	case "space-between":
		return style.SpaceBetween, true
	case "space-around":
		return style.SpaceAround, true
	case "space-evenly":
		return style.SpaceEvenly, true
	}
	return 0, false
}

func textAlign(v string) style.Alignment {
	switch v {
	case "center":
		return style.Center
	case "right", "end":
		return style.End
	}
	return style.Start
}

// ---- 分类

func (h *hnode) display() string {
	if h.tag == "" {
		return "inline"
	}
	d := strings.ToLower(strings.TrimSpace(h.get("display")))
	if d == "" {
		return "inline"
	}
	return d
}

func (h *hnode) dispKind() displayKind {
	if h.tag == "" {
		return dispInline
	}
	if h.box != nil {
		return h.box.disp
	}
	return parseDisplay(h.get("display"))
}

func (h *hnode) outOfFlow() bool {
	if h.tag == "" {
		return false
	}
	if h.box != nil {
		return h.box.outOfFlow
	}
	p := h.get("position")
	return p == "absolute" || p == "fixed"
}

// blockLevel 是在块的流里自己占一块的。
func (h *hnode) blockLevel() bool {
	if h.tag == "" {
		return false
	}
	if h.box != nil {
		return h.box.blockLevel
	}
	return displayIsBlockLevel(parseDisplay(h.get("display")))
}

// blank 是只有空白的文字。
func (h *hnode) blank() bool {
	return h.tag == "" && h.isBlank
}

// ---- <pre> 原生块

// preBlock 画未设样式的 <pre><code>：套用主题代码块底色、边框、圆角、横向滚动与语法高亮。
func (r *hctx) preBlock(h *hnode, pk parentKind) *slot {
	th := &r.st.th
	bx := h.box
	tx := &r.st.o.Strings
	box := fixed(ui.Column().Role(ui.RoleGroup).Label(codeLabel(tx.or(tx.Code, "Code"), bx.preLang)))
	box.Style(codeBoxLook(th), style.Radius(th.CodeBlockRadius))
	if bx.hasRad {
		box.Style(corners(bx.rad))
	}
	// 底色、边框、字体留主题代码块的（作者写了底色或边框的不走 preBlock）
	r.sizes(box, bx)
	r.effects(box, bx)
	r.place(box, h, pk)
	pad := style.Padding(em(th, th.CodeBlockPadding))
	if bx.hasPad {
		pad = edges(style.Padding, bx.pad)
	}
	prevBg, prevInk := r.bg, r.ink
	r.bg = over(th.CodeBlockBackground, prevBg)
	r.ink = Color{}
	box.el.Children(func() {
		codeScroller(th, r.st.o.WrapCode, pad, func() {
			if !bx.prePlain {
				r.flow(h)
				return
			}
			r.st.note(ui.Spans(uiSpans(bx.preSpans)).Style(style.NoWrap(!r.st.o.WrapCode)), r.row, lineHTML)
		})
	})
	r.bg, r.ink = prevBg, prevInk
	return box
}

// len 是 d 的长度：百分数对着父元素，别的是 px。
func (d dimVal) len() style.Length {
	if d.pct {
		return style.Percent(d.v)
	}
	return style.Offset(d.v)
}

// edges 是四边（上右下左）的内外边距、边框宽。
func edges(f func(float32, ...float32) style.Attr, v [4]float32) style.Attr {
	return f(v[0], v[1], v[2], v[3])
}

func corners(v [4]float32) style.Attr { return style.Radius(v[0], v[1], v[2], v[3]) }

// sizes 上作者写的宽高和最大最小。
func (r *hctx) sizes(el *slot, bx *resolvedBox) {
	for _, d := range [...]struct {
		v  *dimVal
		at func(style.Length) style.Attr
	}{
		{&bx.width, style.Width[style.Length]}, {&bx.height, style.Height[style.Length]},
		{&bx.minWidth, style.MinWidth[style.Length]}, {&bx.maxWidth, style.MaxWidth[style.Length]},
		{&bx.minHeight, style.MinHeight[style.Length]}, {&bx.maxHeight, style.MaxHeight[style.Length]},
	} {
		if d.v.set {
			el.Style(d.at(d.v.len()))
		}
	}
}

// effects 上阴影、透明度、裁剪、定位和层级。
func (r *hctx) effects(el *slot, bx *resolvedBox) {
	if bx.hasShadow {
		el.Style(style.Shadow(style.BoxShadow{X: bx.shadowX, Y: bx.shadowY, Blur: bx.shadowBlur, Spread: bx.shadowSpread, Color: bx.shadowCol}))
	}
	if bx.hasOpacity {
		el.Style(style.Opacity(bx.opacity))
	}
	if bx.clip {
		el.Style(style.Overflow(style.Clip))
	}
	if bx.posKind == 2 {
		el.Style(style.Position(style.Absolute))
	}
	for k, at := range [4]func(style.Length) style.Attr{style.Top[style.Length], style.Right[style.Length], style.Bottom[style.Length], style.Left[style.Length]} {
		if bx.offsets[k].set {
			el.Style(at(bx.offsets[k].len()))
		}
	}
	if bx.hasZIndex {
		el.Style(style.ZIndex(bx.zIndex))
	}
}

// ---- 块

// node 画一个元素：块、flex、grid、表格、<details>、未设样式的 <pre>，或者 flex / grid 里被当成块的行内元素。
func (r *hctx) node(h *hnode, pk parentKind) *slot {
	if r.depth >= maxHTMLDepth {
		return fixed(ui.Box())
	}
	r.depth++
	defer func() { r.depth-- }()
	bx := h.box
	switch h.tag {
	case "img":
		return r.place(r.img(h, ""), h, pk)
	case "picture":
		return r.place(r.picture(h), h, pk)
	case "details":
		return r.detailsNode(h, pk)
	case "pre":
		if bx.prePlain || bx.preStyledFallback {
			return r.preBlock(h, pk)
		}
	}
	d := bx.disp
	if d == dispTable || d == dispInlineTable {
		return r.tableNode(h, pk)
	}
	var el *slot
	kind := pkBlock
	switch d {
	case dispFlex, dispInlineFlex:
		el = r.flexContainer(bx)
		kind = pkFlex
	case dispGrid, dispInlineGrid:
		el, kind = r.gridContainer(bx)
	default:
		el = fixed(ui.Column())
	}
	if kind != pkBlock {
		if bx.gapX > 0 {
			el.Style(style.GapX(bx.gapX))
		}
		if bx.gapY > 0 {
			el.Style(style.GapY(bx.gapY))
		}
	}
	prevBg, prevInk := r.bg, r.ink
	r.box(el, h)
	r.place(el, h, pk)
	el.el.Children(func() {
		if d == dispListItem {
			r.marker(h)
		}
		if kind == pkBlock {
			r.flow(h)
		} else {
			r.items(h, kind)
		}
	})
	r.bg, r.ink = prevBg, prevInk
	return el
}

type flowItem struct {
	el         *slot
	h          *hnode
	mt, mb     float32
	ml, mr     float32
	autoL, aut bool
}

// flow 画块的流：块级的孩子一个一个往下，连着的行内内容一段一个 RichText；上下外边距照 CSS 合并。
func (r *hctx) flow(h *hnode) {
	r.flowKids(h, h.kids)
}

func (r *hctx) flowKids(h *hnode, kids []*hnode) {
	if len(kids) == 0 {
		return
	}
	var itemsBuf [8]flowItem
	items := itemsBuf[:0]
	runStart := -1
	var runScratch []*hnode
	flush := func(end int) {
		var run []*hnode
		if len(runScratch) > 0 {
			run = runScratch
		} else if runStart >= 0 && runStart < end {
			run = kids[runStart:end]
		}
		runStart = -1
		if len(run) == 0 {
			return
		}
		if el, ok := r.inline(h, run, pkBlock); ok {
			items = append(items, flowItem{el: fixed(el)})
		}
		if len(runScratch) > 0 {
			runScratch = runScratch[:0]
		}
	}
	for idx, k := range kids {
		if k.tag != "" {
			kbx := k.box
			if kbx.disp == dispNone {
				if runStart >= 0 && len(runScratch) == 0 {
					runScratch = append(runScratch, kids[runStart:idx]...)
					runStart = -1
				}
				continue
			}
			if kbx.outOfFlow {
				if runStart >= 0 && len(runScratch) == 0 {
					runScratch = append(runScratch, kids[runStart:idx]...)
					runStart = -1
				}
				r.node(k, pkBlock)
				continue
			}
			if kbx.blockLevel {
				flush(idx)
				el := r.node(k, pkBlock)
				items = append(items, flowItem{
					el: el, h: k,
					mt: max(0, kbx.margin[0]), mb: max(0, kbx.margin[2]),
					ml: kbx.margin[3], mr: kbx.margin[1],
					autoL: kbx.marginAuto[3], aut: kbx.marginAuto[1],
				})
				continue
			}
		}
		if len(runScratch) > 0 {
			runScratch = append(runScratch, k)
		} else if runStart < 0 {
			runStart = idx
		}
	}
	flush(len(kids))
	// 第一个的上外边距、最后一个的下外边距：父元素有上 / 下边框或内边距才留（不然在 CSS 里和外面的合并了）
	keepTop, keepBot := h.box.keepTop, h.box.keepBot
	prev := float32(0)
	for k := range items {
		it := &items[k]
		top := max(prev, it.mt)
		if k == 0 && !keepTop {
			top = 0
		}
		bot := float32(0)
		if k == len(items)-1 && keepBot {
			bot = it.mb
		}
		if it.h == nil && top == 0 && bot == 0 {
			prev = 0
			continue
		}
		l, rt := it.ml, it.mr
		if it.autoL {
			l = style.AutoMargin
		}
		if it.aut {
			rt = style.AutoMargin
		}
		it.el.Style(style.Margin(top, rt, bot, l))
		if it.autoL || it.aut {
			switch {
			case it.autoL && it.aut:
				it.el.Style(style.AlignSelf(style.Center))
			case it.autoL:
				it.el.Style(style.AlignSelf(style.End))
			}
		}
		prev = it.mb
	}
}

// overflows 是 overflow 有一个方向不是 visible（裁掉伸出去的、自己开块格式上下文）：css 总把 overflow 展开成
// overflow-x / overflow-y，两个都看。clip 只裁、不开块格式上下文（和浏览器一样），withClip 说算不算它。
func overflows(s *css.Style, withClip bool) bool {
	for _, p := range [2]string{"overflow-x", "overflow-y"} {
		switch s.Get(p) {
		case "hidden", "auto", "scroll", "overlay":
			return true
		case "clip":
			if withClip {
				return true
			}
		}
	}
	return false
}

func (r *hctx) borderW(s *css.Style, side string) float32 {
	switch s.Get("border-" + side + "-style") {
	case "", "none", "hidden":
		return 0
	}
	switch v := s.Get("border-" + side + "-width"); v {
	case "thin":
		return 1
	case "medium", "":
		return 3
	case "thick":
		return 5
	default:
		return clampPosDim(r.px(s, "border-"+side+"-width"))
	}
}

// box 把预解析好的 resolvedBox 属性上到 el，并就地更新 r.bg / r.ink 供孩子使用（调用方恢复）。
func (r *hctx) box(el *slot, h *hnode) {
	bx := h.box
	r.sizes(el, bx)
	if bx.bg.A > 0 {
		el.Style(style.Background(bx.bg))
	}
	if bx.hasGrad {
		el.Style(ui.GradientFill(ui.LinearGradient{From: bx.gradFrom, To: bx.gradTo, Angle: bx.gradAngle}))
	}
	var textCol Color
	if bx.hasColorCache && r.bg == bx.parentBg && r.ink == bx.parentInk {
		r.bg, r.ink = bx.effBg, bx.childInk
		textCol = bx.resolvedColor
	} else {
		if bx.bg.A > 0 {
			eff := over(bx.bg, r.bg)
			r.bg = eff
			r.ink = Color{}
			if bx.isRootColor && contrast(r.rootCol, eff) < 3 {
				r.ink = readable(eff)
			}
		}
		textCol = resolveTextColor(bx.color, bx.isRootColor, r.bg, r.ink)
	}
	switch bx.borderMode {
	case 1, 2:
		el.Style(edges(style.BorderWidth, bx.bw), style.BorderColor(bx.borderCol))
		if bx.borderDashed {
			el.Style(style.BorderStyle(style.Dashed))
		}
	case 3:
		el.el.Draw(bx.drawBorders)
	}
	if bx.hasPad {
		el.Style(edges(style.Padding, bx.pad))
	}
	if bx.hasRad {
		el.Style(corners(bx.rad))
	}
	r.effects(el, bx)
	// 字（孩子里的 Text、列表的记号用）
	el.Style(style.TextColor(textCol), style.FontSize(bx.fontSize))
	if bx.fontWeight > 0 && bx.fontWeight != 400 {
		el.Style(style.FontWeight(bx.fontWeight))
	}
	if bx.italic {
		el.Style(style.Italic(true))
	}
	if bx.font != "" {
		el.Style(style.Font(bx.font))
	}
	if bx.lineHeight > 0 {
		el.Style(style.LineHeight(bx.lineHeight))
	}
}

func (r *hctx) family(s *css.Style) string {
	f := strings.ToLower(s.Get("font-family"))
	for _, m := range [...]string{"mono", "menlo", "consolas", "courier", "code"} {
		if strings.Contains(f, m) {
			return r.st.th.CodeFont
		}
	}
	return ""
}

// lineHeight 是行高的倍数（0 是照外面的）。
func (r *hctx) lineHeight(s *css.Style, fs float32) float32 {
	v := s.Get("line-height")
	switch v {
	case "", "normal":
		return 0
	}
	var lh float32
	if f, ok := num(v); ok {
		lh = clampPosDim(f)
	} else if l, ok := css.ParseLength(v); ok && fs > 0 {
		if l.U == css.Percent {
			lh = clampPosDim(l.V) / 100
		} else {
			lh = clampPosDim(l.Resolve(fs, r.rem, 0)) / fs
		}
	} else {
		return 0
	}
	if lh <= 0 {
		return 0
	}
	if fs > 0 {
		lh = min(lh, maxLayoutDim/max(fs, 1))
	}
	return clampPosDim(lh)
}

// gradient 读 linear-gradient(角度?, 颜色, …, 颜色)：取头尾两个颜色。
func (r *hctx) gradient(v string) (from, to Color, angle float32, ok bool) {
	i := strings.IndexByte(v, '(')
	if i < 0 || !strings.HasSuffix(v, ")") {
		return
	}
	args := css.SplitComma(v[i+1 : len(v)-1])
	angle = 180
	var cols []Color
	for k, a := range args {
		a = strings.TrimSpace(a)
		if k == 0 {
			la := strings.ToLower(a)
			if strings.HasSuffix(la, "deg") {
				if f, ok := num(la[:len(la)-3]); ok {
					angle = f
					continue
				}
			}
			if strings.HasPrefix(la, "to ") {
				switch la {
				case "to right":
					angle = 90
				case "to left":
					angle = 270
				case "to top":
					angle = 0
				case "to bottom":
					angle = 180
				}
				continue
			}
		}
		f := css.Fields(a)
		if len(f) == 0 {
			continue
		}
		if c := parseColorUI(f[0]); c.A > 0 || strings.EqualFold(f[0], "transparent") {
			cols = append(cols, c)
		}
	}
	if len(cols) < 2 {
		return
	}
	return cols[0], cols[len(cols)-1], angle, true
}

// shadow 读 box-shadow 的第一个（inset 的不画）。
func (r *hctx) shadow(v string, fs float32) (x, y, blur, spread float32, c Color, ok bool) {
	first := css.SplitComma(v)[0]
	var ls []float32
	c = style.RGBA(0, 0, 0, 0.2)
	for _, f := range css.Fields(first) {
		if strings.EqualFold(f, "inset") {
			return
		}
		if l, ok := css.ParseLength(f); ok {
			ls = append(ls, clampDim(l.Resolve(fs, r.rem, 0)))
			continue
		}
		if col := parseColorUI(f); col.A > 0 {
			c = col
		}
	}
	if len(ls) < 2 {
		return
	}
	x, y = ls[0], ls[1]
	if len(ls) > 2 {
		blur = clampPosDim(ls[2])
	}
	if len(ls) > 3 {
		spread = ls[3]
	}
	return x, y, blur, spread, c, true
}

// paintBorders 画四条边：每条是一个梯形（两头斜着接），颜色可以各不一样，透明的不画——CSS 的三角形就是这样画出来的。
func paintBorders(p *ui.Painter, r ui.Rect, w [4]float32, c [4]Color) {
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	t, rt, b, l := w[0], w[1], w[2], w[3]
	quads := [4][4][2]float32{
		{{x0, y0}, {x1, y0}, {x1 - rt, y0 + t}, {x0 + l, y0 + t}},
		{{x1, y0}, {x1, y1}, {x1 - rt, y1 - b}, {x1 - rt, y0 + t}},
		{{x1, y1}, {x0, y1}, {x0 + l, y1 - b}, {x1 - rt, y1 - b}},
		{{x0, y1}, {x0, y0}, {x0 + l, y0 + t}, {x0 + l, y1 - b}},
	}
	for k, q := range quads {
		if w[k] <= 0 || c[k].A == 0 {
			continue
		}
		path := &ui.Path{}
		path.MoveTo(q[0][0], q[0][1])
		for _, pt := range q[1:] {
			path.LineTo(pt[0], pt[1])
		}
		path.Close()
		p.FillPath(path, c[k])
	}
}

// ---- 列表、表格、图片

// itemsBefore 是 h 前面的兄弟里 display 为 list-item 的有几个。数过的记在节点上（before），
// 往前只走到上一个数过的：一串列表项按顺序画下来总共走一遍，不是每项都从头数（2000 项的列表每帧要数两百万次）。
func (h *hnode) itemsBefore() int {
	var todo []*hnode
	k := h
	for ; k != nil && k.before == 0; k = k.prev {
		todo = append(todo, k)
	}
	n := 0
	if k != nil {
		n = k.before - 1
		if k.dispKind() == dispListItem {
			n++
		}
	}
	for i := len(todo) - 1; i >= 0; i-- {
		todo[i].before = n + 1
		if i > 0 && todo[i].dispKind() == dispListItem {
			n++
		}
	}
	return h.before - 1
}

// marker 画列表项前面的记号：标号是排版时算好的。
func (r *hctx) marker(h *hnode) {
	bx := h.box
	if !bx.hasListMarker {
		return
	}
	fs := bx.fontSize
	w := fs * 1.6
	ui.Text(bx.listMarker).Unselectable().Style(style.Position(style.Absolute), style.Left(-w), style.Top(0), style.Width(w-fs*0.4),
		style.TextAlign(style.End), style.FontFeatures("tnum"))
}

// alpha 是字母编号（CSS 的 lower-alpha / upper-alpha）：a…z，过了 z 是 aa、ab……；0 和负数没有字母，照十进制。
func alpha(n int, first byte) string {
	if n <= 0 {
		return itoa(n)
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
		return itoa(n)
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

// ---- 行内

// irun 是一段行内内容建好的字：一个 RichText 的几段（链接是单独的一段）和字里的块。
type irun struct {
	pieces []piece
	align  style.Alignment
	nowrap bool
	empty  bool
}

// ib 建一段行内内容的字。
type ib struct {
	r     *hctx
	run   *irun
	cur   *piece
	depth int
	space bool // 前面是空白（或行首）：压掉接着的空白
}

// ictx 是行内元素往里传的：装饰线、行内盒子的底色和圆角、在哪个链接里。
type ictx struct {
	underline, strike bool
	bg                Color
	radius, padX      float32
	padY              float32
	link              int
	href, title       string
	linkColor         bool
}

// atomic 是行内内容里画不进字的：图片、里面有块的 inline-block。结果缓存在 hnode 上，避免每帧 O(D²) 递归重算。
func atomic(h *hnode) bool {
	return atomicDepth(h, 0)
}

func atomicDepth(h *hnode, depth int) bool {
	if h == nil || h.tag == "" || depth >= maxHTMLDepth {
		return false
	}
	if h.atomicState != 0 {
		return h.atomicState == 2
	}
	res := false
	switch {
	case h.tag == "img" || h.tag == "video" || h.tag == "svg" || h.tag == "iframe":
		res = true
	case h.tag == "picture":
		if h.box != nil {
			res = h.box.picImg != nil
		} else {
			res = hasImgDepth(h, depth)
		}
	default:
		disp := h.dispKind()
		switch disp {
		case dispInlineFlex, dispInlineGrid, dispInlineTable:
			res = true
		case dispInlineBlock:
			if len(h.kids) > 0 && !allBlank(h.kids) {
				for _, k := range h.kids {
					if k.tag != "" && (k.blockLevel() || atomicDepth(k, depth+1)) {
						res = true
						break
					}
				}
				if !res {
					if h.box != nil {
						res = h.box.hasWidth || h.box.hasHeight
					} else {
						res = sized(h.st, "width") || sized(h.st, "height")
					}
				}
			}
		default:
			for _, k := range h.kids {
				if atomicDepth(k, depth+1) || k.tag != "" && k.blockLevel() && k.dispKind() != dispNone {
					res = true
					break
				}
			}
		}
	}
	if res {
		h.atomicState = 2
	} else {
		h.atomicState = 1
	}
	return res
}

func hasImgDepth(h *hnode, depth int) bool {
	if h == nil || depth >= maxHTMLDepth {
		return false
	}
	if h.hasImgState != 0 {
		return h.hasImgState == 2
	}
	res := false
	for _, k := range h.kids {
		if k.tag == "img" || hasImgDepth(k, depth+1) {
			res = true
			break
		}
	}
	if res {
		h.hasImgState = 2
	} else {
		h.hasImgState = 1
	}
	return res
}

func allBlank(list []*hnode) bool {
	for _, k := range list {
		if !k.blank() {
			return false
		}
	}
	return true
}

// isImagesOnlyRun 判断一段行内节点是否只含图片（<img>、<picture>、包着它们的 <a>/<span>/<sup>/<sub>）、<br> 和空白。
func isImagesOnlyRun(run []*hnode) bool {
	n, ok := countImagesOnly(run, 0)
	return ok && n > 0
}

func countImagesOnly(run []*hnode, depth int) (int, bool) {
	if depth >= maxHTMLDepth {
		return 0, false
	}
	count := 0
	for _, k := range run {
		switch {
		case k.tag == "":
			if !k.isBlank {
				return 0, false
			}
		case k.box != nil && k.box.disp == dispNone:
		case k.tag == "br":
		case k.tag == "img":
			count++
		case k.tag == "picture":
			if k.box == nil || k.box.picImg == nil {
				return 0, false
			}
			count++
		case k.tag == "a" || k.tag == "span" || k.tag == "sup" || k.tag == "sub":
			if k.box != nil && (k.box.bg.A > 0 || k.box.hasGrad || k.box.borderMode != 0 || k.box.hasPad || k.box.hasWidth || k.box.hasHeight) {
				return 0, false
			}
			sub, ok := countImagesOnly(k.kids, depth+1)
			if !ok || (k.tag == "a" && sub == 0) {
				return 0, false
			}
			count += sub
		default:
			return 0, false
		}
	}
	return count, true
}

// inline 画 parent 里连着的一段行内内容；全是空白时什么也不画（ok = false）。
func (r *hctx) inline(parent *hnode, run []*hnode, pk parentKind) (ui.Element, bool) {
	if allBlank(run) {
		return ui.Element{}, false
	}
	hasAtomic := false
	for _, k := range run {
		if atomic(k) {
			hasAtomic = true
			break
		}
	}
	if hasAtomic {
		badgeRow := isImagesOnlyRun(run)
		row := ui.Row().Style(style.Wrap(true), style.Align(style.Baseline))
		if badgeRow {
			row.Style(style.Align(style.Center), style.Gap(em(&r.st.th, 0.3)))
		}
		if a := parent.box.textAlign; a != style.Start {
			row.Style(style.Justify(a))
		}
		row.Children(func() { r.mixed(parent, run, badgeRow) })
		return row, true
	}
	ir := run[0].run
	if ir == nil {
		ir = r.buildRun(parent, run)
		run[0].run = ir
	}
	if ir.empty {
		return ui.Element{}, false
	}
	el := r.richText(ir)
	el.Style(style.TextAlign(ir.align))
	return el, true
}

// mixed 画有图片、复杂 inline-block 的一段：一行会折的 Row，字一段一个 RichText，图片和盒子各一项。
func (r *hctx) mixed(parent *hnode, run []*hnode, badgeRow bool) {
	if r.depth >= maxHTMLDepth {
		return
	}
	r.depth++
	defer func() { r.depth-- }()
	align := style.Baseline
	if badgeRow {
		align = style.Center
	}
	textStart := -1
	flush := func(end int) {
		if textStart < 0 || textStart >= end {
			textStart = -1
			return
		}
		seg := run[textStart:end]
		textStart = -1
		if !allBlank(seg) {
			ir := seg[0].run
			if ir == nil {
				ir = r.buildRun(parent, seg)
				seg[0].run = ir
			}
			if !ir.empty {
				r.richText(ir)
			}
		}
	}
	for idx, k := range run {
		if badgeRow && (k.tag == "br" || (k.tag != "" && k.box.disp == dispNone)) {
			flush(idx)
			continue
		}
		if !atomic(k) {
			if !badgeRow && textStart < 0 {
				textStart = idx
			}
			continue
		}
		flush(idx)
		switch {
		case k.tag == "picture":
			r.place(r.picture(k), k, pkInline)
		case k.tag == "img":
			r.place(r.img(k, ""), k, pkInline)
		case k.tag == "a":
			gap := float32(0)
			if badgeRow {
				gap = em(&r.st.th, 0.3)
			}
			if href := k.box.href; href != "" {
				r.st.linkBox(linkTo{dest: href, title: k.box.title}, align, gap, func() { r.mixed(k, k.kids, badgeRow) })
				continue
			}
			ui.Row().Style(style.Wrap(true), style.Align(align), style.Gap(gap)).Children(func() { r.mixed(k, k.kids, badgeRow) })
		case k.box.disp == dispInline:
			inner := ui.Row().Style(style.Wrap(true), style.Align(align))
			if badgeRow {
				inner.Style(style.Gap(em(&r.st.th, 0.3)))
			}
			inner.Children(func() { r.mixed(k, k.kids, badgeRow) })
		default:
			r.node(k, pkInline)
		}
	}
	flush(len(run))
}

func (r *hctx) richText(ir *irun) ui.Element {
	el := ui.RichText(func() { r.st.makePieces(ir.pieces) })
	if ir.nowrap {
		el.Style(style.NoWrap(true))
	}
	r.st.note(el, r.row, lineHTML)
	return el
}

// linkBox 画包着非文字子元素（图片、inline-block）的链接：一行能点的，读屏认得是链接。
func (st *viewState) linkBox(to linkTo, align style.Alignment, gap float32, children func()) {
	label := to.title
	if label == "" {
		label = to.dest
	}
	box := ui.Row().Style(style.Wrap(true), style.Align(align), style.Gap(gap), style.Cursor(style.CursorPointer)).
		Role(ui.RoleLink).Label(label).Description(to.dest)
	box.OnClick(func() { st.follow(to) })
	st.linkTips(box, to)
	box.Children(children)
}

func (r *hctx) buildRun(parent *hnode, run []*hnode) *irun {
	ir := &irun{align: textAlign(parent.get("text-align"))}
	ir.nowrap = parent.get("white-space") == "nowrap" || parent.get("white-space") == "pre"
	b := &ib{r: r, run: ir, space: true}
	for _, k := range run {
		b.node(k, ictx{link: -1})
	}
	if len(ir.pieces) == 0 {
		ir.empty = true
		return ir
	}
	// 一段的最后一个空白不要
	last := &ir.pieces[len(ir.pieces)-1]
	if n := len(last.spans); n > 0 {
		last.spans[n-1].text = strings.TrimRight(last.spans[n-1].text, " ")
	}
	ir.empty = true
	for _, p := range ir.pieces {
		if p.obj != nil {
			ir.empty = false
		}
		for _, sp := range p.spans {
			if sp.text != "" {
				ir.empty = false
			}
		}
	}
	return ir
}

func (b *ib) piece(x ictx) *piece {
	if b.cur == nil || b.cur.id != x.link || b.cur.obj != nil {
		b.run.pieces = append(b.run.pieces, piece{id: x.link, to: linkTo{dest: x.href, title: x.title}})
		b.cur = &b.run.pieces[len(b.run.pieces)-1]
	}
	return b.cur
}

func (b *ib) node(h *hnode, x ictx) {
	if b.depth >= maxHTMLDepth {
		return
	}
	b.depth++
	defer func() { b.depth-- }()
	r := b.r
	if h.tag == "" {
		b.text(h.text, h.st, x)
		return
	}
	bx := h.box
	if bx != nil {
		if bx.disp == dispNone {
			return
		}
	} else if h.display() == "none" {
		return
	}
	switch h.tag {
	case "br":
		b.add("\n", h.st, x)
		b.space = true
		return
	case "wbr":
		b.add("\u200b", h.st, x)
		return
	}
	s := h.st
	if h.tag == "a" {
		href := h.attr("href")
		if bx != nil {
			href = bx.href
		}
		if href != "" && x.link == -1 {
			title := h.attr("title")
			linkColor := h.parent == nil || s.Get("color") == h.parent.get("color")
			if bx != nil {
				title = bx.title
				linkColor = bx.linkColor
			}
			x.link, x.href, x.title = len(b.run.pieces), href, title
			x.linkColor = linkColor
			b.cur = nil
		}
	}
	if bx != nil {
		x.underline = x.underline || bx.underline
		x.strike = x.strike || bx.strike
		if bx.bg.A > 0 {
			x.bg = bx.bg
			x.radius = bx.inlineRad
			if bx.markFallback {
				x.radius = max(x.radius, 2)
			}
			x.padX = bx.pad[3]
			x.padY = bx.pad[0]
		} else if bx.codePillFallback && x.bg.A == 0 {
			th := &r.st.th
			x.bg = th.CodeBackground
			x.radius = max(3, bx.fontSize/4)
			x.padX = bx.pad[3]
			if x.padX == 0 {
				x.padX = em(th, 0.2)
			}
			x.padY = bx.pad[0]
		}
	} else {
		if d := s.Get("text-decoration-line"); d != "" {
			x.underline = x.underline || strings.Contains(d, "underline")
			x.strike = x.strike || strings.Contains(d, "line-through")
		} else if d := s.Get("text-decoration"); d != "" {
			x.underline = x.underline || strings.Contains(d, "underline")
			x.strike = x.strike || strings.Contains(d, "line-through")
		}
		if bg := parseColorUI(s.Get("background-color")); bg.A > 0 {
			x.bg = bg
			x.radius = clampPosDim(r.px(s, "border-top-left-radius"))
			if v := s.Get("border-top-left-radius"); strings.HasSuffix(v, "%") {
				x.radius = 9999
			}
			x.padX = clampPosDim(r.px(s, "padding-left"))
			x.padY = clampPosDim(r.px(s, "padding-top"))
		}
	}
	if h.dispKind() == dispInlineBlock && allBlank(h.kids) {
		b.object(h, x)
		return
	}
	// 行内元素左右的外边距、内边距（没底色时）：用空白顶上，大概齐
	fs := r.fontSize(s)
	ml := r.px(s, "margin-left") + map0(x.bg.A == 0, r.px(s, "padding-left"))
	mr := r.px(s, "margin-right") + map0(x.bg.A == 0, r.px(s, "padding-right"))
	if bx != nil {
		fs = bx.fontSize
		ml = bx.margin[3] + map0(x.bg.A == 0, bx.pad[3])
		mr = bx.margin[1] + map0(x.bg.A == 0, bx.pad[1])
	}
	if ml >= fs*0.2 && len(b.run.pieces) > 0 {
		b.add("\u2009", s, ictx{link: x.link, href: x.href, title: x.title})
	}
	for _, k := range h.kids {
		if k.tag != "" && k.outOfFlow() {
			continue // 行内元素里绝对定位的（提示框）：不画
		}
		b.node(k, x)
	}
	if mr >= fs*0.2 {
		b.add("\u2009", s, ictx{link: x.link, href: x.href, title: x.title})
	}
}

func map0(ok bool, v float32) float32 {
	if ok {
		return v
	}
	return 0
}

// text 按 white-space 处理一段字再加进去。
func (b *ib) text(t string, s *css.Style, x ictx) {
	ws := s.Get("white-space")
	switch ws {
	case "pre", "pre-wrap", "break-spaces":
		t = strings.ReplaceAll(t, "\r\n", "\n")
		if t == "" {
			return
		}
		b.add(t, s, x)
		b.space = strings.HasSuffix(t, "\n")
		return
	}
	var out strings.Builder
	for _, ch := range t {
		switch ch {
		case '\n', '\r':
			if ws == "pre-line" {
				out.WriteByte('\n')
				b.space = true
				continue
			}
			fallthrough
		case ' ', '\t', '\f':
			if !b.space {
				if ws == "nowrap" {
					out.WriteRune('\u00a0')
				} else {
					out.WriteByte(' ')
				}
				b.space = true
			}
		default:
			out.WriteRune(ch)
			b.space = false
		}
	}
	if out.Len() == 0 {
		return
	}
	text := out.String()
	switch s.Get("text-transform") {
	case "uppercase":
		text = strings.ToUpper(text)
	case "lowercase":
		text = strings.ToLower(text)
	}
	b.add(text, s, x)
}

func (b *ib) span(text string, s *css.Style, x ictx) span {
	r := b.r
	th := &r.st.th
	sp := span{text: text, look: look{font: th.Font, size: r.fontSize(s), weight: atoi(s.Get("font-weight"), 400), under: x.underline, strike: x.strike}}
	if f := r.family(s); f != "" {
		sp.font = f
	}
	if fi := s.Get("font-style"); fi == "italic" || fi == "oblique" {
		sp.italic = true
	}
	bg, ink := r.bg, r.ink
	if x.bg.A > 0 {
		bg = over(x.bg, r.bg)
		if s.Get("color") == r.rootC {
			if contrast(r.rootCol, bg) < 3 {
				ink = readable(bg)
			}
		}
		sp.bg, sp.radius, sp.padX, sp.padY = x.bg, x.radius, x.padX, x.padY
	}
	v := s.Get("color")
	sp.color = resolveTextColor(parseColorUI(v), v == r.rootC, bg, ink)
	if x.linkColor {
		sp.color = th.Link
	}
	if ls := s.Get("letter-spacing"); ls != "" && ls != "normal" {
		sp.spacing = r.px(s, "letter-spacing")
	}
	switch s.Get("vertical-align") {
	case "sub", "super":
		sp.size *= 0.8
	}
	return sp
}

func (b *ib) add(text string, s *css.Style, x ictx) {
	p := b.piece(x)
	p.spans = append(p.spans, b.span(text, s, x))
}

// object 把一个空的 inline-block（色块、圆点）放进字里：一块照它的大小、外边距，画底色和边框。
func (b *ib) object(h *hnode, x ictx) {
	r := b.r
	s := h.st
	fs := r.fontSize(s)
	pad := [4]float32{
		clampPosDim(r.px(s, "padding-top")),
		clampPosDim(r.px(s, "padding-right")),
		clampPosDim(r.px(s, "padding-bottom")),
		clampPosDim(r.px(s, "padding-left")),
	}
	bw := [4]float32{r.borderW(s, "top"), r.borderW(s, "right"), r.borderW(s, "bottom"), r.borderW(s, "left")}
	w := clampPosDim(clampPosDim(r.px(s, "width")) + pad[1] + pad[3] + bw[1] + bw[3])
	hh := clampPosDim(clampPosDim(r.px(s, "height")) + pad[0] + pad[2] + bw[0] + bw[2])
	if s.Get("box-sizing") == "border-box" {
		w, hh = clampPosDim(r.px(s, "width")), clampPosDim(r.px(s, "height"))
	}
	if w <= 0 || hh <= 0 {
		return
	}
	ml, mr := clampPosDim(r.px(s, "margin-left")), clampPosDim(r.px(s, "margin-right"))
	bg := parseColorUI(s.Get("background-color"))
	var bc [4]Color
	for k, sd := range [4]string{"top", "right", "bottom", "left"} {
		bc[k] = parseColorUI(s.Get("border-" + sd + "-color"))
	}
	rad := clampPosDim(r.px(s, "border-top-left-radius"))
	if strings.HasSuffix(s.Get("border-top-left-radius"), "%") {
		rad = min(w, hh) / 2
	}
	descent := float32(0)
	if s.Get("vertical-align") == "middle" {
		descent = clampPosDim(hh/2 - fs*0.3)
	}
	objW := clampPosDim(ml + w + mr)
	objH := clampPosDim(hh - descent)
	b.run.pieces = append(b.run.pieces, piece{id: x.link, to: linkTo{dest: x.href, title: x.title}, obj: &object{w: objW, h: objH, depth: descent, draw: func(p *ui.Painter, rc ui.Rect) {
		box := ui.Rect{X: rc.X + ml, Y: rc.Y, W: w, H: hh}
		if bg.A > 0 {
			p.Fill(box, bg, rad)
		}
		if bw[0] > 0 && bw[0] == bw[1] && bw[1] == bw[2] && bw[2] == bw[3] && bc[0] == bc[1] && bc[1] == bc[2] && bc[2] == bc[3] {
			p.Border(box, bc[0], bw[0], rad)
		} else if bw != [4]float32{} {
			paintBorders(p, box, bw, bc)
		}
	}}})
	b.cur = nil
	b.space = false
}
