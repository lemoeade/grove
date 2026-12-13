package gmd

import (
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// displayKind 是预解析后的 CSS display 类型，避免每帧对字符串做小写与分支比较。
type displayKind uint8

const (
	dispInline displayKind = iota
	dispBlock
	dispInlineBlock
	dispFlex
	dispInlineFlex
	dispGrid
	dispInlineGrid
	dispTable
	dispInlineTable
	dispTableRow
	dispTableRowGroup
	dispTableCell
	dispTableCaption
	dispListItem
	dispNone
	dispContents
)

// dimVal 是预解析好的长度或百分数尺寸。
type dimVal struct {
	v   float32
	set bool
	pct bool
}

// resolvedBox 在 layoutHTML 阶段一次性把 *css.Style 解析为定型字段，renderHTML 稳态帧直接读取，
// 避免每帧重复 map 查找、ParseLength、ParseColor、ParseTracks、字符串拼接与 WCAG 亮度计算。
type resolvedBox struct {
	// 分类与流属性
	disp       displayKind
	blockLevel bool
	outOfFlow  bool
	posKind    uint8 // 0: static, 1: relative/sticky, 2: absolute/fixed
	flowRoot   bool
	keepTop    bool
	keepBot    bool
	clip       bool
	hasWidth   bool
	hasHeight  bool
	hasZIndex  bool
	zIndex     int

	// 尺寸与盒模型
	width, height        dimVal
	minWidth, maxWidth   dimVal
	minHeight, maxHeight dimVal
	pad                  [4]float32
	hasPad               bool
	uaDefaultPad         bool // <td>/<th> 仅保留 UA 默认 padding:1px 时为 true
	margin               [4]float32
	marginAuto           [4]bool
	hasMargin            bool
	offsets              [4]dimVal
	hasOffsets           bool

	// 边框、圆角、底色、渐变、阴影、透明度
	bw            [4]float32
	bc            [4]Color
	borderCol     Color
	borderMode    uint8 // 0: 无, 1: 四边同宽同色, 2: 同色不同宽, 3: 多色或含透明边（自绘梯形）
	borderDashed  bool
	drawBorders   func(p *ui.Painter, rc ui.Rect)
	rad           [4]float32
	hasRad        bool
	inlineRad     float32
	bg            Color
	gradFrom      Color
	gradTo        Color
	gradAngle     float32
	hasGrad       bool
	shadowX       float32
	shadowY       float32
	shadowBlur    float32
	shadowSpread  float32
	shadowCol     Color
	hasShadow     bool
	opacity       float32
	hasOpacity    bool
	borderSpacing float32

	// 字体、字色与对比度缓存
	fontSize      float32
	fontWeight    int
	italic        bool
	font          string
	lineHeight    float32
	textAlign     style.Alignment
	color         Color
	isRootColor   bool
	parentBg      Color
	parentInk     Color
	effBg         Color
	childInk      Color
	resolvedColor Color
	hasColorCache bool

	// Flex / Grid 容器与子项属性
	flexCol           bool
	flexWrap          bool
	justifyContent    style.Alignment
	hasJustifyContent bool
	alignItems        style.Alignment
	hasAlignItems     bool
	alignContent      style.Alignment
	hasAlignContent   bool
	justifyItems      style.Alignment
	hasJustifyItems   bool
	gapX, gapY        float32
	gridTracks        []style.Track
	hasGridTracks     bool
	gridTooLarge      bool
	flexGrow          float32
	flexShrink        float32
	flexBasis         dimVal
	alignSelf         style.Alignment
	hasAlignSelf      bool
	justifySelf       style.Alignment
	hasJustifySelf    bool
	gridColStart      int
	gridColSpan       int
	gridRowStart      int
	gridRowSpan       int

	// 列表项标号
	listMarker    string
	hasListMarker bool

	// 行内链接、装饰线与未设样式的默认高亮
	href             string
	title            string
	underline        bool
	strike           bool
	linkColor        bool
	codePillFallback bool
	markFallback     bool

	// 图片与 <picture>
	imgSrc    string
	imgAlt    string
	imgTitle  string
	imgW      imgSide
	imgH      imgSide
	imgRad    float32
	hasImgRad bool
	picImg    *hnode
	picSrc    string

	// <details> 折叠块
	detailsSummary string
	detailsOpen    bool
	detailsN       int // 这段 HTML 里第几个 <details>
	detailsBody    []*hnode

	// 未设样式的 <pre><code> 代码块
	prePlain          bool
	preStyledFallback bool
	preLang           string
	preSpans          []span
}

func parseDisplay(v string) displayKind {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "inline":
		return dispInline
	case "block", "flow-root":
		return dispBlock
	case "inline-block":
		return dispInlineBlock
	case "flex":
		return dispFlex
	case "inline-flex":
		return dispInlineFlex
	case "grid":
		return dispGrid
	case "inline-grid":
		return dispInlineGrid
	case "table":
		return dispTable
	case "inline-table":
		return dispInlineTable
	case "table-row":
		return dispTableRow
	case "table-row-group", "table-header-group", "table-footer-group":
		return dispTableRowGroup
	case "table-cell":
		return dispTableCell
	case "table-caption":
		return dispTableCaption
	case "list-item":
		return dispListItem
	case "none":
		return dispNone
	case "contents", "ruby":
		return dispContents
	default:
		return dispBlock
	}
}

func displayIsBlockLevel(d displayKind) bool {
	switch d {
	case dispInline, dispInlineBlock, dispInlineFlex, dispInlineGrid, dispInlineTable, dispContents:
		return false
	}
	return true
}

func parseColorUI(v string) Color {
	c, ok := css.ParseColor(v)
	if !ok {
		return Color{}
	}
	return toUI(c)
}

// resolveTextColor 根据当前底色 bg 与覆盖色 ink 算出可读的字色。
func resolveTextColor(col Color, isRoot bool, bg, ink Color) Color {
	if isRoot && ink.A > 0 {
		return ink
	}
	if col.A > 0 && bg.A > 0 && contrast(over(col, bg), bg) < 1.5 {
		return readable(bg)
	}
	return col
}

// isUnstyledBlockquote 判断 <blockquote> 是否未设置作者边框、内边距与底色/渐变。
func (r *hctx) isUnstyledBlockquote(s *css.Style) bool {
	for _, sd := range [4]string{"top", "right", "bottom", "left"} {
		if r.borderW(s, sd) > 0 || r.px(s, "padding-"+sd) > 0 {
			return false
		}
	}
	if parseColorUI(s.Get("background-color")).A > 0 {
		return false
	}
	if g := s.Get("background-image"); strings.HasPrefix(strings.ToLower(g), "linear-gradient(") {
		return false
	}
	return true
}

// countElements 统计树中元素节点总数，用于一次性分配连续的 resolvedBox 数组。
func countElements(list []*hnode, depth int) int {
	if depth >= maxHTMLDepth {
		return 0
	}
	n := 0
	for _, h := range list {
		if h.tag == "" {
			continue
		}
		n++
		n += countElements(h.kids, depth+1)
	}
	return n
}

// resolveHTMLTree 在 layoutHTML 结束后一次性把整棵树的所有元素预解析为 resolvedBox。
func (st *viewState) resolveHTMLTree(hs *htmlState) {
	total := 1 + countElements(hs.roots, 0)
	hs.boxes = make([]resolvedBox, 0, total)
	r := &hctx{
		st:      st,
		hs:      hs,
		bg:      st.uiTh.Background,
		rootC:   hs.rootC,
		rootCol: hs.rootCol,
		rem:     st.th.FontSize,
	}
	allocBox := func() *resolvedBox {
		hs.boxes = append(hs.boxes, resolvedBox{})
		return &hs.boxes[len(hs.boxes)-1]
	}
	r.resolveOne(&hs.rootNode, allocBox(), st.uiTh.Background, Color{})
	// 片段根节点只是承载 body 继承样式的虚拟容器，不把 body 自身的 padding/border 当成保留首尾外边距的边界。
	hs.rootNode.box.keepTop, hs.rootNode.box.keepBot = false, false
	var walk func(list []*hnode, parentBg, parentInk Color, depth int)
	walk = func(list []*hnode, parentBg, parentInk Color, depth int) {
		if depth >= maxHTMLDepth {
			return
		}
		for _, h := range list {
			if h.tag == "" {
				continue
			}
			bx := allocBox()
			r.resolveOne(h, bx, parentBg, parentInk)
			walk(h.kids, bx.effBg, bx.childInk, depth+1)
			r.resolvePost(h, bx)
		}
	}
	walk(hs.roots, st.uiTh.Background, Color{}, 0)
}

func (r *hctx) resolveOne(h *hnode, bx *resolvedBox, parentBg, parentInk Color) {
	h.box = bx
	s := h.st
	th := &r.st.th

	// 1. display、position 与块格式化上下文
	rawDisp := strings.ToLower(strings.TrimSpace(s.Get("display")))
	bx.disp = parseDisplay(rawDisp)
	bx.blockLevel = displayIsBlockLevel(bx.disp)
	if h.tag == "picture" && bx.disp == dispBlock {
		// 浏览器里 <picture> 是行内图片容器，UA 里的 block 默认值不该把它拆出图片行。
		bx.blockLevel = false
	}
	switch s.Get("position") {
	case "absolute", "fixed":
		bx.posKind = 2
		bx.outOfFlow = true
	case "relative", "sticky":
		bx.posKind = 1
	}
	bx.clip = overflows(s, true)
	bx.flowRoot = rawDisp == "flow-root" || bx.disp == dispInlineBlock || bx.disp == dispTableCell ||
		bx.disp == dispFlex || bx.disp == dispGrid || bx.disp == dispInlineFlex || bx.disp == dispInlineGrid ||
		bx.disp == dispListItem || overflows(s, false)
	if !bx.flowRoot && h.parent != nil && h.parent.box != nil {
		switch h.parent.box.disp {
		case dispFlex, dispGrid, dispInlineFlex, dispInlineGrid:
			bx.flowRoot = true
		}
	}

	// 2. 字体
	fs := r.fontSize(s)
	bx.fontSize = fs
	bx.fontWeight = atoi(s.Get("font-weight"), 0)
	if fi := s.Get("font-style"); fi == "italic" || fi == "oblique" {
		bx.italic = true
	}
	bx.font = r.family(s)
	bx.lineHeight = r.lineHeight(s, fs)
	bx.textAlign = textAlign(s.Get("text-align"))

	// 3. 边框与内边距
	sides := [4]string{"top", "right", "bottom", "left"}
	var dashed [4]bool
	for k, sd := range sides {
		bx.bw[k] = r.borderW(s, sd)
		if bx.bw[k] > 0 {
			bx.bc[k] = parseColorUI(s.Get("border-" + sd + "-color"))
			if bx.bc[k].A == 0 {
				bx.bc[k] = Color{}
			}
			stName := s.Get("border-" + sd + "-style")
			dashed[k] = stName == "dashed" || stName == "dotted"
		}
	}
	for k, sd := range sides {
		bx.pad[k] = clampPosDim(r.px(s, "padding-"+sd))
	}
	origPadTop, origPadBot := bx.pad[0], bx.pad[2]
	origBwTop, origBwBot := bx.bw[0], bx.bw[2]

	// 未设样式的 <blockquote>：补主题引用竖条与左内边距
	if h.unstyledQuote && th.QuoteBarWidth > 0 {
		bx.bw[3] = th.QuoteBarWidth
		bx.bc[3] = th.QuoteBar
		bx.pad[3] = em(th, 0.85)
	}

	// 边框绘制模式
	visible := 0
	var col Color
	uniform := true
	for k := range bx.bw {
		if bx.bw[k] > 0 && bx.bc[k].A > 0 {
			if visible > 0 && bx.bc[k] != col {
				uniform = false
			}
			col = bx.bc[k]
			visible++
		}
	}
	anyBorder := bx.bw[0]+bx.bw[1]+bx.bw[2]+bx.bw[3] > 0
	if anyBorder {
		allVisible := true
		for k := range bx.bw {
			if bx.bw[k] > 0 && bx.bc[k].A == 0 {
				allVisible = false
			}
		}
		if uniform && allVisible {
			bx.borderCol = col
			if bx.bw[0] == bx.bw[1] && bx.bw[1] == bx.bw[2] && bx.bw[2] == bx.bw[3] {
				bx.borderMode = 1
			} else {
				bx.borderMode = 2
			}
			bx.borderDashed = dashed[0] || dashed[1] || dashed[2] || dashed[3]
		} else {
			bx.borderMode = 3
			w, c := bx.bw, bx.bc
			bx.drawBorders = func(p *ui.Painter, rc ui.Rect) { paintBorders(p, rc, w, c) }
		}
	}

	// 盒模型尺寸（content-box 加内边距和边框）
	contentBox := s.Get("box-sizing") != "border-box"
	extraW, extraH := float32(0), float32(0)
	if contentBox {
		extraW = clampPosDim(bx.pad[1] + bx.pad[3] + bx.bw[1] + bx.bw[3])
		extraH = clampPosDim(bx.pad[0] + bx.pad[2] + bx.bw[0] + bx.bw[2])
	}
	bx.hasWidth = sized(s, "width")
	bx.hasHeight = sized(s, "height")
	knownW := float32(0)
	if l, ok := css.ParseLength(s.Get("width")); ok && l.U != css.Auto && l.V >= 0 {
		if l.U == css.Percent {
			if l.V <= maxLayoutDim {
				bx.width = dimVal{v: l.V, set: true, pct: true}
			}
		} else if w := l.Resolve(fs, r.rem, 0) + extraW; validDim(w) {
			knownW = w
			bx.width = dimVal{v: w, set: true}
		}
	}
	if l, ok := css.ParseLength(s.Get("height")); ok && l.U != css.Auto && l.V >= 0 {
		if l.U == css.Percent {
			if l.V <= maxLayoutDim {
				bx.height = dimVal{v: l.V, set: true, pct: true}
			}
		} else if hh := l.Resolve(fs, r.rem, 0) + extraH; validDim(hh) {
			bx.height = dimVal{v: hh, set: true}
		}
	}
	if l, ok := css.ParseLength(s.Get("min-width")); ok && l.U != css.Auto && l.V > 0 {
		if l.U == css.Percent {
			if l.V <= maxLayoutDim {
				bx.minWidth = dimVal{v: l.V, set: true, pct: true}
			}
		} else if mw := l.Resolve(fs, r.rem, 0) + extraW; validDim(mw) && mw > 0 {
			bx.minWidth = dimVal{v: mw, set: true}
		}
	}
	if raw := s.Get("max-width"); raw != "none" {
		if l, ok := css.ParseLength(raw); ok && l.U != css.Auto && l.V >= 0 {
			if l.U == css.Percent {
				if l.V <= maxLayoutDim {
					bx.maxWidth = dimVal{v: l.V, set: true, pct: true}
				}
			} else if mw := l.Resolve(fs, r.rem, 0) + extraW; validDim(mw) {
				bx.maxWidth = dimVal{v: mw, set: true}
			}
		}
	}
	if v, ok := r.length(s, "min-height", 0); ok && v > 0 {
		if mh := v + extraH; validDim(mh) {
			bx.minHeight = dimVal{v: mh, set: true}
		}
	}
	if raw := s.Get("max-height"); raw != "none" {
		if l, ok := css.ParseLength(raw); ok && l.U != css.Auto && l.U != css.Percent && l.V >= 0 {
			if mh := l.Resolve(fs, r.rem, 0) + extraH; validDim(mh) {
				bx.maxHeight = dimVal{v: mh, set: true}
			}
		}
	}

	// borderMode == 3（多色/含透明边）时，边框计入内边距占位
	if bx.borderMode == 3 {
		for k := range bx.pad {
			bx.pad[k] = clampPosDim(bx.pad[k] + bx.bw[k])
		}
	}
	bx.hasPad = bx.pad != [4]float32{}
	if (h.tag == "td" || h.tag == "th") &&
		s.Get("padding-top") == "1px" && s.Get("padding-right") == "1px" &&
		s.Get("padding-bottom") == "1px" && s.Get("padding-left") == "1px" &&
		!containsFoldASCII(h.attr("style"), "padding") {
		bx.uaDefaultPad = true
	}
	bx.keepTop = h.tag != "html" && (origPadTop > 0 || origBwTop > 0 || bx.flowRoot)
	bx.keepBot = h.tag != "html" && (origPadBot > 0 || origBwBot > 0 || bx.flowRoot)

	// 4. 外边距
	for k, sd := range sides {
		if s.Get("margin-"+sd) == "auto" {
			bx.marginAuto[k] = true
			bx.margin[k] = style.AutoMargin
			bx.hasMargin = true
			continue
		}
		bx.margin[k] = r.px(s, "margin-"+sd)
		if bx.margin[k] != 0 {
			bx.hasMargin = true
		}
	}
	// 未设样式的 <blockquote>：去掉 UA 默认的左右 40px 缩进，和 Markdown 引用对齐
	if h.unstyledQuote && s.Get("margin-left") == "40px" && s.Get("margin-right") == "40px" {
		bx.margin[1], bx.margin[3] = 0, 0
		bx.hasMargin = bx.margin[0] != 0 || bx.margin[2] != 0 || bx.marginAuto[0] || bx.marginAuto[2]
	}

	// 5. 圆角
	for k, corner := range [4]string{"top-left", "top-right", "bottom-right", "bottom-left"} {
		v := s.Get("border-" + corner + "-radius")
		if f := css.Fields(v); len(f) > 0 {
			v = f[0]
		}
		l, ok := css.ParseLength(v)
		if !ok || l.V < 0 {
			continue
		}
		if l.U == css.Percent {
			if knownW > 0 {
				bx.rad[k] = clampPosDim(knownW * min(l.V, 50) / 100)
			} else if l.V >= 50 {
				bx.rad[k] = 9999
			}
		} else {
			bx.rad[k] = clampPosDim(l.Resolve(fs, r.rem, 0))
		}
		bx.hasRad = bx.hasRad || bx.rad[k] > 0
	}
	bx.inlineRad = clampPosDim(r.px(s, "border-top-left-radius"))
	if strings.HasSuffix(s.Get("border-top-left-radius"), "%") {
		bx.inlineRad = 9999
	}

	// 6. 底色、渐变、阴影、透明度、定位偏移与 z-index
	bx.bg = parseColorUI(s.Get("background-color"))
	if h.unstyledMark && th.Mark.A > 0 {
		bx.bg = th.Mark
		bx.markFallback = true
	}
	if g := s.Get("background-image"); strings.HasPrefix(strings.ToLower(g), "linear-gradient(") {
		if from, to, angle, ok := r.gradient(g); ok {
			bx.gradFrom, bx.gradTo, bx.gradAngle, bx.hasGrad = from, to, angle, true
			if bx.bg.A == 0 {
				bx.bg = from
			}
		}
	}
	if sh := s.Get("box-shadow"); sh != "" && sh != "none" {
		if x, y, blur, spread, c, ok := r.shadow(sh, fs); ok {
			bx.shadowX, bx.shadowY, bx.shadowBlur, bx.shadowSpread, bx.shadowCol, bx.hasShadow = x, y, blur, spread, c, true
		}
	}
	if v, ok := num(s.Get("opacity")); ok && v < 1 {
		bx.opacity = max(v, 0)
		bx.hasOpacity = true
	}
	if s.Get("visibility") == "hidden" {
		bx.opacity = 0
		bx.hasOpacity = true
	}
	if bx.posKind != 0 {
		for k, p := range sides {
			l, ok := css.ParseLength(s.Get(p))
			if !ok || l.U == css.Auto {
				continue
			}
			if l.U == css.Percent {
				bx.offsets[k] = dimVal{v: clampDim(l.V), set: true, pct: true}
			} else {
				bx.offsets[k] = dimVal{v: clampDim(l.Resolve(fs, r.rem, 0)), set: true}
			}
			bx.hasOffsets = true
		}
	}
	if z := s.Get("z-index"); z != "" && z != "auto" {
		bx.zIndex = atoi(z, 0)
		bx.hasZIndex = true
	}

	// 7. 字色与底色对比度缓存
	colorRaw := s.Get("color")
	bx.color = parseColorUI(colorRaw)
	bx.isRootColor = colorRaw == r.rootC
	bx.parentBg, bx.parentInk = parentBg, parentInk
	effBg, childInk := parentBg, parentInk
	if bx.bg.A > 0 {
		effBg = over(bx.bg, parentBg)
		childInk = Color{}
		if bx.isRootColor && contrast(r.rootCol, effBg) < 3 {
			childInk = readable(effBg)
		}
	}
	bx.effBg, bx.childInk = effBg, childInk
	bx.resolvedColor = resolveTextColor(bx.color, bx.isRootColor, effBg, childInk)
	bx.hasColorCache = true

	// 8. Flex / Grid / Table 属性
	switch bx.disp {
	case dispFlex, dispInlineFlex:
		bx.flexCol = strings.HasPrefix(s.Get("flex-direction"), "column")
		w := s.Get("flex-wrap")
		bx.flexWrap = w == "wrap" || w == "wrap-reverse"
		if a, ok := alignOf(s.Get("justify-content")); ok && a != style.Stretch {
			bx.justifyContent, bx.hasJustifyContent = a, true
		}
		bx.alignItems = style.Stretch
		if a, ok := alignOf(s.Get("align-items")); ok {
			bx.alignItems = a
		}
		bx.hasAlignItems = true
		if a, ok := alignOf(s.Get("align-content")); ok && a != style.Stretch {
			bx.alignContent, bx.hasAlignContent = a, true
		}
		bx.gapY, bx.gapX = r.px(s, "row-gap"), r.px(s, "column-gap")
	case dispGrid, dispInlineGrid:
		if ts, ok := css.ParseTracks(s.Get("grid-template-columns")); ok {
			bx.gridTracks = r.tracks(ts, fs)
			bx.hasGridTracks = true
		}
		if a, ok := alignOf(s.Get("justify-items")); ok {
			bx.justifyItems, bx.hasJustifyItems = a, true
		}
		if a, ok := alignOf(s.Get("align-items")); ok {
			bx.alignItems, bx.hasAlignItems = a, true
		}
		if a, ok := alignOf(s.Get("justify-content")); ok && a != style.Stretch {
			bx.justifyContent, bx.hasJustifyContent = a, true
		}
		bx.gapY, bx.gapX = r.px(s, "row-gap"), r.px(s, "column-gap")
	case dispTable, dispInlineTable:
		if s.Get("border-collapse") != "collapse" {
			bx.borderSpacing = r.px(s, "border-spacing")
		}
	}

	// Flex / Grid 子项属性
	if v, ok := num(s.Get("flex-grow")); ok && v > 0 {
		bx.flexGrow = clampPosDim(v)
	}
	bx.flexShrink = 1
	if v, ok := num(s.Get("flex-shrink")); ok && v >= 0 {
		bx.flexShrink = clampPosDim(v)
	}
	if raw := s.Get("flex-basis"); raw != "content" {
		if l, ok := css.ParseLength(raw); ok && l.U != css.Auto && l.V >= 0 {
			if l.U == css.Percent {
				bx.flexBasis = dimVal{v: clampPosDim(l.V), set: true, pct: true}
			} else {
				bx.flexBasis = dimVal{v: clampPosDim(l.Resolve(fs, r.rem, 0)), set: true}
			}
		}
	}
	if raw := s.Get("align-self"); raw != "auto" {
		if a, ok := alignOf(raw); ok {
			bx.alignSelf, bx.hasAlignSelf = a, true
		}
	}
	if raw := s.Get("justify-self"); raw != "auto" {
		if a, ok := alignOf(raw); ok {
			bx.justifySelf, bx.hasJustifySelf = a, true
		}
	}
	bx.gridColStart, bx.gridColSpan = gridLine(s, "column")
	bx.gridRowStart, bx.gridRowSpan = gridLine(s, "row")

	// 9. 列表标号（仅 list-item）
	if bx.disp == dispListItem {
		bx.listMarker, bx.hasListMarker = computeListMarker(h)
	}

	// 10. 行内辅助属性（链接、装饰线、行内代码胶囊）
	if h.tag == "a" {
		bx.href = h.attr("href")
		bx.title = h.attr("title")
		bx.linkColor = h.parent == nil || colorRaw == h.parent.get("color")
	}
	if d := s.Get("text-decoration-line"); d != "" {
		bx.underline = strings.Contains(d, "underline")
		bx.strike = strings.Contains(d, "line-through")
	} else if d := s.Get("text-decoration"); d != "" {
		bx.underline = strings.Contains(d, "underline")
		bx.strike = strings.Contains(d, "line-through")
	}
	if (h.tag == "code" || h.tag == "kbd" || h.tag == "samp") &&
		bx.bg.A == 0 && (h.parent == nil || h.parent.tag != "pre") && th.CodeBackground.A > 0 {
		bx.codePillFallback = true
	}

	// 11. <img> 预解析属性与尺寸
	if h.tag == "img" {
		bx.imgSrc = h.attr("src")
		if bx.imgSrc == "" {
			bx.imgSrc = firstSrcsetURL(h.attr("srcset"))
		}
		bx.imgAlt = h.attr("alt")
		bx.imgTitle = h.attr("title")
		bx.imgW = r.imgSide(h, "width")
		bx.imgH = r.imgSide(h, "height")
		if v := s.Get("border-top-left-radius"); v != "" {
			bx.hasImgRad = true
			if bx.hasRad {
				bx.imgRad = bx.rad[0]
			} else {
				bx.imgRad = clampPosDim(r.px(s, "border-top-left-radius"))
			}
		}
	}
}

// resolvePost 在子节点全部预解析完成后补充依赖子树的字段（gridTooLarge、<picture>、<details>、<pre>）。
func (r *hctx) resolvePost(h *hnode, bx *resolvedBox) {
	if bx.disp == dispGrid || bx.disp == dispInlineGrid {
		bx.gridTooLarge = gridTooLarge(h, len(bx.gridTracks))
	}
	switch h.tag {
	case "picture":
		var img *hnode
		src := ""
		for _, k := range h.kids {
			switch k.tag {
			case "source":
				if src == "" && mediaMatches(k.attr("media"), r.hs.dark) {
					src = firstSrcsetURL(k.attr("srcset"))
				}
			case "img":
				if img == nil {
					img = k
				}
			}
		}
		bx.picImg = img
		if img != nil {
			if src == "" {
				src = img.attr("src")
			}
			if src == "" {
				src = firstSrcsetURL(img.attr("srcset"))
			}
			bx.picSrc = src
		}
	case "details":
		_, bx.detailsOpen = h.Attr("open")
		bx.detailsN = r.details
		r.details++
		var sumBuf strings.Builder
		foundSummary := false
		for _, k := range h.kids {
			if k.tag == "summary" {
				if !foundSummary {
					foundSummary = true
					collectSummaryText(k.kids, &sumBuf, 0)
				}
				continue
			}
			bx.detailsBody = append(bx.detailsBody, k)
		}
		if s := strings.Join(strings.Fields(sumBuf.String()), " "); s != "" {
			bx.detailsSummary = s
		}
	case "pre":
		th := &r.st.th
		if bx.bg.A == 0 && !bx.hasGrad && bx.borderMode == 0 && (th.CodeBlockBackground.A > 0 || th.CodeColors != nil) {
			if code, lang, ok := preCodeContent(h); ok {
				bx.prePlain = true
				bx.preLang = lang
				bx.preSpans = highlightCode(code, lang, th)
			} else {
				bx.preStyledFallback = true
			}
		}
	}
}

// mediaMatches 判断 <source media> 是否匹配当前明暗主题。
func mediaMatches(media string, dark bool) bool {
	if media == "" {
		return true
	}
	var b strings.Builder
	b.Grow(len(media))
	for i := 0; i < len(media); i++ {
		c := media[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	m := b.String()
	switch {
	case m == "":
		return true
	case strings.Contains(m, "prefers-color-scheme:dark"):
		return dark
	case strings.Contains(m, "prefers-color-scheme:light"):
		return !dark
	}
	return false
}

// firstSrcsetURL 取 srcset 的第一个地址（"a.png 1x, a@2x.png 2x" → "a.png"）。
func firstSrcsetURL(s string) string {
	first, _, _ := strings.Cut(s, ",")
	f := strings.Fields(first)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// collectSummaryText 收集 <summary> 内部的纯文本（<br> 转空格）。
func collectSummaryText(kids []*hnode, b *strings.Builder, depth int) {
	if depth >= maxHTMLDepth {
		return
	}
	for _, k := range kids {
		switch {
		case k.tag == "":
			b.WriteString(k.text)
		case k.tag == "br":
			b.WriteByte(' ')
		default:
			collectSummaryText(k.kids, b, depth+1)
		}
	}
}

func extractCodeLang(cls string) string {
	for _, f := range strings.Fields(cls) {
		if l, ok := strings.CutPrefix(f, "language-"); ok && l != "" {
			return l
		}
		if l, ok := strings.CutPrefix(f, "lang-"); ok && l != "" {
			return l
		}
	}
	return ""
}

func isPlainCodeTree(kids []*hnode, depth int) bool {
	if depth >= maxHTMLDepth {
		return false
	}
	for _, k := range kids {
		if k.tag == "" || k.tag == "br" {
			continue
		}
		return false
	}
	return true
}

func collectPlainCode(kids []*hnode, b *strings.Builder) {
	for _, k := range kids {
		switch {
		case k.tag == "":
			b.WriteString(k.text)
		case k.tag == "br":
			b.WriteByte('\n')
		}
	}
}

// preCodeContent 提取未设样式 <pre>（或 <pre><code>）里的纯代码与语言；若内部含带样式标签则返回 false。
func preCodeContent(h *hnode) (code, lang string, ok bool) {
	var codeNode *hnode
	elemCount := 0
	hasNonBlankText := false
	for _, k := range h.kids {
		if k.tag == "" {
			if !k.isBlank {
				hasNonBlankText = true
			}
			continue
		}
		if k.tag == "br" {
			continue
		}
		elemCount++
		if k.tag == "code" && codeNode == nil {
			codeNode = k
		}
	}
	var srcKids []*hnode
	switch {
	case elemCount == 1 && codeNode != nil && !hasNonBlankText:
		if !isPlainCodeTree(codeNode.kids, 0) {
			return "", "", false
		}
		lang = extractCodeLang(codeNode.attr("class"))
		if lang == "" {
			lang = extractCodeLang(h.attr("class"))
		}
		srcKids = codeNode.kids
	case elemCount == 0:
		lang = extractCodeLang(h.attr("class"))
		srcKids = h.kids
	default:
		return "", "", false
	}
	var b strings.Builder
	collectPlainCode(srcKids, &b)
	return strings.TrimSuffix(b.String(), "\n"), lang, true
}

// computeListMarker 预先计算 list-item 的列表标号文字。
func computeListMarker(h *hnode) (string, bool) {
	raw := strings.TrimSpace(h.get("list-style-type"))
	t := strings.ToLower(raw)
	if t == "" {
		t = "disc"
	}
	if t == "none" {
		return "", false
	}
	n := 1
	if p := h.parent; p != nil && p.tag == "ol" {
		n = atoi(p.attr("start"), 1)
	}
	n += h.itemsBefore()
	if v := h.attr("value"); v != "" {
		n = atoi(v, n)
	}
	switch t {
	case "disc":
		return "•", true
	case "circle":
		return "◦", true
	case "square":
		return "▪", true
	case "decimal":
		return orderedMarker(n, '.'), true
	case "lower-alpha", "lower-latin":
		return alpha(n, 'a') + ".", true
	case "upper-alpha", "upper-latin":
		return alpha(n, 'A') + ".", true
	case "lower-roman":
		return strings.ToLower(roman(n)) + ".", true
	case "upper-roman":
		return roman(n) + ".", true
	default:
		if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') {
			return unescapeCSS(raw[1 : len(raw)-1]), true
		}
		return "•", true
	}
}
