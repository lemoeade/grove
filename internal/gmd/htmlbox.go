package gmd

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// 这个文件把算好的 CSS 样式换成 mygo 的：长度、颜色，然后是一个盒子的宽高、边框、底色、阴影这些。

// ---- display

// display 是归好类的 CSS display。
type display uint8

const (
	dispInline display = iota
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

func parseDisplay(v string) display {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "inline":
		return dispInline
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
	}
	return dispBlock
}

// blockLevel 是在块的流里自己占一块的。
func (h *hnode) blockLevel() bool {
	switch h.disp {
	case dispInline, dispInlineBlock, dispInlineFlex, dispInlineGrid, dispInlineTable, dispContents:
		return false
	}
	return true
}

// outOfFlow 是绝对定位的：不占地方。
func (h *hnode) outOfFlow() bool {
	if h.tag == "" {
		return false
	}
	p := h.get("position")
	return p == "absolute" || p == "fixed"
}

// blank 是只有空白的文字。
func (h *hnode) blank() bool { return h.tag == "" && strings.TrimSpace(h.text) == "" }

// ---- 长度

// maxLayoutDim 是一个长度最多多少 px：1e38px 这种在布局引擎里 float32 会溢出、冲掉坐标的精度。
const maxLayoutDim = 1e6

// clampDim 把 v 夹在 ±maxLayoutDim 之间，NaN 归 0。
func clampDim(v float32) float32 {
	if math.IsNaN(float64(v)) {
		return 0
	}
	return min(max(v, -maxLayoutDim), maxLayoutDim)
}

// clampPosDim 把 v 夹在 0 到 maxLayoutDim 之间，NaN 归 0。
func clampPosDim(v float32) float32 { return max(clampDim(v), 0) }

// validDim 是 v 能当一条边的长。
func validDim(v float32) bool { return v >= 0 && v <= maxLayoutDim } // NaN 两个都不满足

func (r *hctx) fontSize(s *css.Style) float32 {
	if v := clampPosDim(s.FontPx()); v > 0 {
		return v
	}
	return r.rem
}

// resolve 把 l 换成 px；百分数、vw、vh、auto 是 0。
func (r *hctx) resolve(s *css.Style, l css.Length) float32 {
	return clampDim(l.Resolve(r.fontSize(s), r.rem, 0))
}

// px 是 s 的 p（px）；没写、读不出、没法换成 px 的是 0。
func (r *hctx) px(s *css.Style, p string) float32 {
	l, _ := css.ParseLength(s.Get(p))
	return r.resolve(s, l)
}

// posPx 是 px，负的算 0。
func (r *hctx) posPx(s *css.Style, p string) float32 { return max(r.px(s, p), 0) }

// fixedPx 是 s 写明的 p（不是 auto、百分数、vw / vh，也不是负的），px。
func (r *hctx) fixedPx(s *css.Style, p string) (float32, bool) {
	l, ok := css.ParseLength(s.Get(p))
	if !ok {
		return 0, false
	}
	switch l.U {
	case css.Auto, css.Percent, css.Vw, css.Vh:
		return 0, false
	}
	v := l.Resolve(r.fontSize(s), r.rem, 0)
	return v, validDim(v)
}

// sides、corners 是四边、四角在 CSS 属性里的名字，照 CSS 的先后（mygo 的 Padding、Radius 也是）。
var (
	sides   = [4]string{"top", "right", "bottom", "left"}
	corners = [4]string{"top-left", "top-right", "bottom-right", "bottom-left"}
)

// fourSides 把上右下左四个数给 f（style.Padding、style.Margin……）。
func fourSides(f func(float32, ...float32) style.Attr, v [4]float32) style.Attr {
	return f(v[0], v[1], v[2], v[3])
}

func (r *hctx) padding(s *css.Style) (v [4]float32) {
	for k, side := range sides {
		v[k] = r.posPx(s, "padding-"+side)
	}
	return v
}

// margins 是四边的外边距，auto 是 style.AutoMargin。
func (r *hctx) margins(s *css.Style) (v [4]float32) {
	for k, side := range sides {
		if s.Get("margin-"+side) == "auto" {
			v[k] = style.AutoMargin
		} else {
			v[k] = r.px(s, "margin-"+side)
		}
	}
	return v
}

// radii 是四角的圆角。百分数对着写明的宽算（width 是带上内边距、边框的）；宽不知道时 50% 以上的就是尽量圆。
func (r *hctx) radii(s *css.Style, width float32) (v [4]float32) {
	for k, c := range corners {
		f := css.Fields(s.Get("border-" + c + "-radius")) // 可以写横竖两个半径，只看第一个
		if len(f) == 0 {
			continue
		}
		l, _ := css.ParseLength(f[0])
		switch {
		case l.U != css.Percent:
			v[k] = max(r.resolve(s, l), 0)
		case width > 0:
			v[k] = clampPosDim(width * min(l.V, 50) / 100)
		case l.V >= 50:
			v[k] = roundest
		}
	}
	return v
}

// roundest 是“尽量圆”的圆角：mygo 画的时候夹到边长的一半。
const roundest = 9999

// insets 是宽高之外内边距和边框在横向、竖向各占多少（box-sizing: border-box 的宽高已经包着，是 0）。
func (r *hctx) insets(s *css.Style) (x, y float32) {
	if s.Get("box-sizing") == "border-box" {
		return 0, 0
	}
	p, b := r.padding(s), r.borders(s).w
	return p[1] + p[3] + b[1] + b[3], p[0] + p[2] + b[0] + b[2]
}

// ---- 颜色

func parseColor(v string) Color {
	c, ok := css.ParseColor(v)
	if !ok {
		return Color{}
	}
	return style.RGBA(c.R, c.G, c.B, c.A)
}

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

// readable 是 bg 上看得清的字色。
func readable(bg Color) Color {
	if luminance(bg) > 0.4 {
		return style.Hex("#1f2328")
	}
	return style.Hex("#e6edf3")
}

// ground 是字底下的颜色；ink 是作者给了底色、没给字色，主题的字色在上面又看不清时换的字色（A == 0 是不用换）。
type ground struct{ bg, ink Color }

// cover 是样式为 s 的元素在 g 上盖一层底色 c 以后的样子。
func (r *hctx) cover(g ground, c Color, s *css.Style) ground {
	if c.A == 0 {
		return g
	}
	g = ground{bg: over(c, g.bg)}
	if s.Get("color") == r.hs.rootC && contrast(r.hs.rootCol, g.bg) < 3 {
		g.ink = readable(g.bg)
	}
	return g
}

// textColor 是样式为 s 的字在 g 上的颜色：作者写的字色和底几乎一样时也换一个。
func (r *hctx) textColor(g ground, s *css.Style) Color {
	v := s.Get("color")
	if v == r.hs.rootC && g.ink.A > 0 {
		return g.ink
	}
	c := parseColor(v)
	if c.A > 0 && g.bg.A > 0 && contrast(over(c, g.bg), g.bg) < 1.5 {
		return readable(g.bg)
	}
	return c
}

// ---- 边框、底色

// borders 是四条边的宽和颜色（看不见的颜色是零值）。
type borders struct {
	w      [4]float32
	c      [4]Color
	dashed bool
}

func (b *borders) any() bool { return b.w != [4]float32{} }

// color 是四条边共用的颜色；各不一样、有透明的（CSS 的三角形就是这样画的）ok 是 false，要用 paint 自己画。
func (b *borders) color() (c Color, ok bool) {
	for k, w := range b.w {
		if w > 0 && (b.c[k].A == 0 || c.A > 0 && b.c[k] != c) {
			return Color{}, false
		}
		if w > 0 {
			c = b.c[k]
		}
	}
	return c, true
}

func (r *hctx) borders(s *css.Style) *borders {
	b := &borders{}
	for k, side := range sides {
		if b.w[k] = r.borderWidth(s, side); b.w[k] == 0 {
			continue
		}
		if c := parseColor(s.Get("border-" + side + "-color")); c.A > 0 {
			b.c[k] = c
		}
		line := s.Get("border-" + side + "-style")
		b.dashed = b.dashed || line == "dashed" || line == "dotted"
	}
	return b
}

func (r *hctx) borderWidth(s *css.Style, side string) float32 {
	switch s.Get("border-" + side + "-style") {
	case "", "none", "hidden":
		return 0
	}
	switch s.Get("border-" + side + "-width") {
	case "thin":
		return 1
	case "medium", "":
		return 3
	case "thick":
		return 5
	}
	return r.posPx(s, "border-"+side+"-width")
}

// paint 画四条边：每条是一个梯形（两头斜着接），颜色可以各不一样，透明的不画。
func (b *borders) paint(p *ui.Painter, r ui.Rect) {
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	ix0, iy0, ix1, iy1 := x0+b.w[3], y0+b.w[0], x1-b.w[1], y1-b.w[2]
	quads := [4][4][2]float32{
		{{x0, y0}, {x1, y0}, {ix1, iy0}, {ix0, iy0}},
		{{x1, y0}, {x1, y1}, {ix1, iy1}, {ix1, iy0}},
		{{x1, y1}, {x0, y1}, {ix0, iy1}, {ix1, iy1}},
		{{x0, y1}, {x0, y0}, {ix0, iy0}, {ix0, iy1}},
	}
	for k, q := range quads {
		if b.w[k] <= 0 || b.c[k].A == 0 {
			continue
		}
		path := &ui.Path{}
		path.MoveTo(q[0][0], q[0][1])
		for _, pt := range q[1:] {
			path.LineTo(pt[0], pt[1])
		}
		path.Close()
		p.FillPath(path, b.c[k])
	}
}

// background 是底色和渐变（没有是 nil）；只写了渐变的，底色是它的第一个颜色。
func (r *hctx) background(s *css.Style) (Color, *ui.LinearGradient) {
	c, g := parseColor(s.Get("background-color")), parseGradient(s.Get("background-image"))
	if g != nil && c.A == 0 {
		c = g.From
	}
	return c, g
}

// decorated 是作者给了边框或底色。
func (r *hctx) decorated(s *css.Style) bool {
	c, g := r.background(s)
	return c.A > 0 || g != nil || r.borders(s).any()
}

// parseGradient 读 linear-gradient(角度?, 颜色, …, 颜色)：取头尾两个颜色；别的写法是 nil。
func parseGradient(v string) *ui.LinearGradient {
	const fn = "linear-gradient("
	if len(v) < len(fn) || !strings.EqualFold(v[:len(fn)], fn) || !strings.HasSuffix(v, ")") {
		return nil
	}
	angle := float32(180)
	var cols []Color
	for k, a := range css.SplitComma(v[len(fn) : len(v)-1]) {
		a = strings.ToLower(strings.TrimSpace(a))
		if k == 0 {
			if deg, ok := strings.CutSuffix(a, "deg"); ok {
				if f, ok := num(deg); ok {
					angle = f
					continue
				}
			}
			if to, ok := strings.CutPrefix(a, "to "); ok {
				switch to {
				case "right":
					angle = 90
				case "left":
					angle = 270
				case "top":
					angle = 0
				}
				continue
			}
		}
		if f := css.Fields(a); len(f) > 0 {
			if c := parseColor(f[0]); c.A > 0 || f[0] == "transparent" {
				cols = append(cols, c)
			}
		}
	}
	if len(cols) < 2 {
		return nil
	}
	return &ui.LinearGradient{From: cols[0], To: cols[len(cols)-1], Angle: angle}
}

// shadow 读 box-shadow 的第一个；没写、inset 的是 ok = false。
func (r *hctx) shadow(s *css.Style) (sh style.BoxShadow, ok bool) {
	sh.Color = style.RGBA(0, 0, 0, 0.2)
	var ls []float32
	for _, f := range css.Fields(css.SplitComma(s.Get("box-shadow"))[0]) {
		if strings.EqualFold(f, "inset") {
			return sh, false
		}
		if l, ok := css.ParseLength(f); ok {
			ls = append(ls, r.resolve(s, l))
		} else if c := parseColor(f); c.A > 0 {
			sh.Color = c
		}
	}
	if len(ls) < 2 {
		return sh, false
	}
	sh.X, sh.Y = ls[0], ls[1]
	if len(ls) > 2 {
		sh.Blur = max(ls[2], 0)
	}
	if len(ls) > 3 {
		sh.Spread = ls[3]
	}
	return sh, true
}

// ---- 给元素上样式

// box 把 h 的盒子样式上到 el，r.ground 换成里面的字底下的（调用方画完孩子恢复）。
func (r *hctx) box(el *slot, h *hnode) {
	s := h.st
	r.sizes(el, s)
	bg, grad := r.background(s)
	if bg.A > 0 {
		el.Style(style.Background(bg))
	}
	if grad != nil {
		el.Style(ui.GradientFill(*grad))
	}
	r.ground = r.cover(r.ground, bg, s)

	pad, b := r.padding(s), r.borders(s)
	if c, ok := b.color(); !ok {
		el.el.Draw(b.paint)
		for k := range pad {
			pad[k] = clampPosDim(pad[k] + b.w[k])
		}
	} else if b.any() {
		el.Style(fourSides(style.BorderWidth, b.w), style.BorderColor(c))
		if b.dashed {
			el.Style(style.BorderStyle(style.Dashed))
		}
	}
	if pad != [4]float32{} {
		el.Style(fourSides(style.Padding, pad))
	}
	r.round(el, s)
	r.effects(el, s)
	r.font(el, s)
}

// sizes 上作者写的宽高和最大最小。
func (r *hctx) sizes(el *slot, s *css.Style) {
	x, y := r.insets(s)
	for _, d := range [...]struct {
		prop  string
		extra float32
		at    func(style.Length) style.Attr
	}{
		{"width", x, style.Width[style.Length]}, {"height", y, style.Height[style.Length]},
		{"min-width", x, style.MinWidth[style.Length]}, {"max-width", x, style.MaxWidth[style.Length]},
		{"min-height", y, style.MinHeight[style.Length]}, {"max-height", y, style.MaxHeight[style.Length]},
	} {
		if v, ok := r.size(s, d.prop, d.extra); ok {
			el.Style(d.at(v))
		}
	}
}

// size 是 s 的宽、高这一类尺寸 p，extra 是要加上的内边距和边框；没写、没有意义的是 ok = false。
func (r *hctx) size(s *css.Style, p string, extra float32) (style.Length, bool) {
	l, ok := css.ParseLength(s.Get(p))
	if !ok || l.V < 0 || l.V == 0 && strings.HasPrefix(p, "min-") {
		return 0, false
	}
	switch l.U {
	case css.Auto, css.Vw, css.Vh: // 预览没有视口可对
		return 0, false
	case css.Percent:
		// 最小、最大高的百分数对着父元素的高，那个多半没写明
		return style.Percent(l.V), l.V <= maxLayoutDim && p != "min-height" && p != "max-height"
	}
	v := l.Resolve(r.fontSize(s), r.rem, 0) + extra
	return style.Offset(v), validDim(v)
}

// round 上圆角。
func (r *hctx) round(el *slot, s *css.Style) {
	width, ok := r.fixedPx(s, "width")
	if ok {
		x, _ := r.insets(s)
		width += x
	}
	if v := r.radii(s, width); v != [4]float32{} {
		el.Style(style.Radius(v[0], v[1], v[2], v[3]))
	}
}

// effects 上阴影、透明度、裁剪、定位和层级。
func (r *hctx) effects(el *slot, s *css.Style) {
	if sh, ok := r.shadow(s); ok {
		el.Style(style.Shadow(sh))
	}
	if s.Get("visibility") == "hidden" {
		el.Style(style.Opacity(0))
	} else if v, ok := num(s.Get("opacity")); ok && v < 1 {
		el.Style(style.Opacity(max(v, 0)))
	}
	if overflows(s) || s.Get("overflow-x") == "clip" || s.Get("overflow-y") == "clip" {
		el.Style(style.Overflow(style.Clip))
	}
	if z := s.Get("z-index"); z != "" && z != "auto" {
		el.Style(style.ZIndex(atoi(z, 0)))
	}
	switch s.Get("position") {
	case "absolute", "fixed":
		el.Style(style.Position(style.Absolute))
	case "relative", "sticky":
	default:
		return
	}
	for k, at := range [4]func(style.Length) style.Attr{style.Top[style.Length], style.Right[style.Length], style.Bottom[style.Length], style.Left[style.Length]} {
		if l, ok := css.ParseLength(s.Get(sides[k])); !ok || l.U == css.Auto {
			continue
		} else if l.U == css.Percent {
			el.Style(at(style.Percent(clampDim(l.V))))
		} else {
			el.Style(at(style.Offset(r.resolve(s, l))))
		}
	}
}

// overflows 是 overflow 有一个方向会裁、会滚：自己开一个块格式上下文。只裁的 clip 不开（和浏览器一样），不算。
func overflows(s *css.Style) bool {
	for _, p := range [2]string{"overflow-x", "overflow-y"} {
		switch s.Get(p) {
		case "hidden", "auto", "scroll", "overlay":
			return true
		}
	}
	return false
}

// font 上字的样子：孩子里的字、列表的记号都照它。
func (r *hctx) font(el *slot, s *css.Style) {
	el.Style(style.TextColor(r.textColor(r.ground, s)), style.FontSize(r.fontSize(s)))
	if w := atoi(s.Get("font-weight"), 0); w > 0 && w != 400 {
		el.Style(style.FontWeight(w))
	}
	if italic(s) {
		el.Style(style.Italic(true))
	}
	if f := r.family(s); f != "" {
		el.Style(style.Font(f))
	}
	if lh := r.lineHeight(s); lh > 0 {
		el.Style(style.LineHeight(lh))
	}
}

func italic(s *css.Style) bool {
	v := s.Get("font-style")
	return v == "italic" || v == "oblique"
}

// family 是等宽字体，别的是 ""（照主题的字体）。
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
func (r *hctx) lineHeight(s *css.Style) float32 {
	l, ok := css.ParseLength(s.Get("line-height"))
	if !ok {
		return 0
	}
	fs := r.fontSize(s)
	lh := r.resolve(s, l) / fs
	switch l.U {
	case css.None:
		lh = l.V
	case css.Percent:
		lh = l.V / 100
	}
	return min(clampPosDim(lh), maxLayoutDim/max(fs, 1))
}

// ---- 读值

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

// sized 是 s 写了 p（不是 auto）。
func sized(s *css.Style, p string) bool {
	v := s.Get(p)
	return v != "" && v != "auto"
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
