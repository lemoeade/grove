package gmd

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// 这个文件画行内内容：连着的字是一个 RichText；里面有图片、带块的 inline-block 时是一行会折的 Row。

// isAtomic 是行内内容里画不进字的：图片、里面有块的、写明大小的 inline-block。孩子的 atomic 已经算好了。
func isAtomic(h *hnode) bool {
	switch h.tag {
	case "img", "svg":
		return true
	case "picture":
		return pictureImg(h) != nil
	}
	switch h.disp {
	case dispInlineFlex, dispInlineGrid, dispInlineTable:
		return true
	case dispInlineBlock:
		if allBlank(h.kids) {
			return false // 空的是色块、圆点：画成字里的一块（见 object）
		}
		if sized(h.st, "width") || sized(h.st, "height") {
			return true
		}
	}
	return slices.ContainsFunc(h.kids, func(k *hnode) bool { return k.atomic || k.blockLevel() && k.disp != dispNone })
}

func allBlank(list []*hnode) bool {
	return !slices.ContainsFunc(list, func(k *hnode) bool { return !k.blank() })
}

// images 是 run 里有几张图；除了图片（和包着它们、没有样子的 <a>、<span>）、<br>、空白还有别的是 -1。
func (r *hctx) images(run []*hnode) int {
	n := 0
	for _, k := range run {
		switch {
		case k.blank(), k.tag == "br", k.disp == dispNone:
		case k.tag == "img", k.tag == "picture" && k.atomic:
			n++
		case k.tag == "a", k.tag == "span", k.tag == "sup", k.tag == "sub":
			s := k.st
			if r.decorated(s) || r.padding(s) != [4]float32{} || sized(s, "width") || sized(s, "height") {
				return -1
			}
			inside := r.images(k.kids)
			if inside < 0 || inside == 0 && k.tag == "a" {
				return -1
			}
			n += inside
		default:
			return -1
		}
	}
	return n
}

// inline 画 parent 里连着的一段行内内容；全是空白时什么也不画（ok = false）。
func (r *hctx) inline(parent *hnode, run []*hnode) (el ui.Element, ok bool) {
	if allBlank(run) {
		return ui.Element{}, false
	}
	align := textAlign(parent.get("text-align"))
	if !slices.ContainsFunc(run, func(k *hnode) bool { return k.atomic }) {
		if el, ok = r.text(parent, run); ok {
			el.Style(style.TextAlign(align))
		}
		return el, ok
	}
	row := r.mixedRow(r.images(run) > 0)
	if align != style.Start {
		row.el.Style(style.Justify(align))
	}
	row.el.Children(func() { r.mixed(parent, run, row) })
	return row.el, true
}

// mixedRow 是有图片的一段行内内容用的 Row；badges 的只有图片（README 顶上那一排徽章）：居中对齐、隔开一点，空白不算字。
type mixedRow struct {
	el     ui.Element
	badges bool
	align  style.Alignment
	gap    float32
}

func (r *hctx) mixedRow(badges bool) mixedRow {
	m := mixedRow{badges: badges, align: style.Baseline}
	if badges {
		m.align, m.gap = style.Center, em(&r.st.th, 0.3)
	}
	m.el = ui.Row()
	m.look(m.el)
	return m
}

func (m mixedRow) look(el ui.Element) {
	el.Style(style.Wrap(true), style.Align(m.align), style.Gap(m.gap))
}

// mixed 在 m 里画 run：字一段一个 RichText，图片和盒子各一项。
func (r *hctx) mixed(parent *hnode, run []*hnode, m mixedRow) {
	var words []*hnode
	flush := func() {
		if !m.badges && !allBlank(words) {
			r.text(parent, words)
		}
		words = nil
	}
	for _, k := range run {
		if !k.atomic {
			words = append(words, k)
			continue
		}
		flush()
		switch {
		case k.tag == "img" || k.tag == "picture":
			r.node(k, pkInline)
		case k.tag == "a" || k.disp == dispInline:
			row := ui.Row()
			m.look(row)
			if to := (linkTo{dest: k.attr("href"), title: k.attr("title")}); k.tag == "a" && to.dest != "" {
				r.st.linkBox(row, to)
			}
			row.Children(func() { r.mixed(k, k.kids, m) })
		default:
			r.node(k, pkInline)
		}
	}
	flush()
}

// linkBox 让 box（包着图片、盒子的一行）能点，读屏认得是链接。
func (st *viewState) linkBox(box ui.Element, to linkTo) {
	label := to.title
	if label == "" {
		label = to.dest
	}
	box.Style(style.Cursor(style.CursorPointer)).Role(ui.RoleLink).Label(label).Description(to.dest)
	box.OnClick(func() { st.follow(to) })
	st.linkTips(box, to)
}

// text 画 parent 里的一段字；什么也没有时 ok 是 false。
func (r *hctx) text(parent *hnode, run []*hnode) (ui.Element, bool) {
	ps := r.pieces(run)
	if len(ps) == 0 {
		return ui.Element{}, false
	}
	el := ui.RichText(func() { r.st.makePieces(ps) })
	if ws := parent.get("white-space"); ws == "nowrap" || ws == "pre" {
		el.Style(style.NoWrap(true))
	}
	r.st.note(el, r.row, lineHTML)
	return el, true
}

// pieces 是一段行内内容的字：链接是单独的一段；只有空白的是 nil。
func (r *hctx) pieces(run []*hnode) []piece {
	b := &inliner{r: r, space: true}
	for _, k := range run {
		b.node(k, inlineLook{link: -1})
	}
	if len(b.pieces) == 0 {
		return nil
	}
	// 一段的最后一个空白不要
	if last := b.pieces[len(b.pieces)-1].spans; len(last) > 0 {
		sp := &last[len(last)-1]
		sp.text = strings.TrimRight(sp.text, " ")
	}
	for _, p := range b.pieces {
		if p.obj != nil || slices.ContainsFunc(p.spans, func(sp span) bool { return sp.text != "" }) {
			return b.pieces
		}
	}
	return nil
}

// inliner 建一段行内内容的字。
type inliner struct {
	r      *hctx
	pieces []piece
	space  bool // 前面是空白（或行首）：压掉接着的空白
}

// inlineLook 是行内元素往里传的：装饰线、行内盒子的底色和圆角、在哪个链接里。
type inlineLook struct {
	under, strike bool
	bg            Color
	radius        float32
	padX, padY    float32
	link          int // 链接的编号，-1 是不在链接里
	to            linkTo
	linkColor     bool // 字用链接的颜色（作者没给它字色）
}

func (b *inliner) node(h *hnode, x inlineLook) {
	if h.tag == "" {
		b.text(h.text, h.st, x)
		return
	}
	r, s := b.r, h.st
	switch {
	case h.disp == dispNone || h.outOfFlow(): // 绝对定位的（提示框）：不画
		return
	case h.tag == "br":
		b.add("\n", s, x)
		b.space = true
		return
	case h.tag == "wbr":
		b.add("​", s, x)
		return
	}
	if href := h.attr("href"); h.tag == "a" && href != "" && x.link == -1 {
		x.link, x.to = len(b.pieces), linkTo{dest: href, title: h.attr("title")}
		x.linkColor = h.parent == nil || s.Get("color") == h.parent.get("color")
	}
	line := s.Get("text-decoration-line")
	x.under = x.under || strings.Contains(line, "underline")
	x.strike = x.strike || strings.Contains(line, "line-through")
	x = b.background(h, x)
	if h.disp == dispInlineBlock && allBlank(h.kids) {
		b.object(s, x)
		return
	}
	// 左右的外边距、内边距（有底色的内边距画在底色里）用空白顶上，大概齐
	left, right := r.px(s, "margin-left"), r.px(s, "margin-right")
	if x.bg.A == 0 {
		pad := r.padding(s)
		left, right = left+pad[3], right+pad[1]
	}
	gap := inlineLook{link: x.link, to: x.to}
	wide := r.fontSize(s) * 0.2
	if left >= wide && len(b.pieces) > 0 {
		b.add(" ", s, gap)
	}
	for _, k := range h.kids {
		b.node(k, x)
	}
	if right >= wide {
		b.add(" ", s, gap)
	}
}

// background 是进了 h 以后的底色、圆角和内边距；作者没给底色的 <code>、<kbd> 用主题行内代码的。
func (b *inliner) background(h *hnode, x inlineLook) inlineLook {
	r, s := b.r, h.st
	th := &r.st.th
	pad := r.padding(s)
	if bg, _ := r.background(s); bg.A > 0 {
		x.bg, x.padX, x.padY = bg, pad[3], pad[0]
		x.radius = r.posPx(s, "border-top-left-radius")
		if strings.HasSuffix(s.Get("border-top-left-radius"), "%") {
			x.radius = roundest
		}
		return x
	}
	switch h.tag {
	case "code", "kbd", "samp":
		if x.bg.A == 0 && th.CodeBackground.A > 0 && (h.parent == nil || h.parent.tag != "pre") {
			x.bg, x.padX, x.padY = th.CodeBackground, pad[3], pad[0]
			x.radius = max(3, r.fontSize(s)/4)
			if x.padX == 0 {
				x.padX = codePad(th)
			}
		}
	}
	return x
}

// text 按 white-space 处理一段字再加进去。
func (b *inliner) text(t string, s *css.Style, x inlineLook) {
	ws := s.Get("white-space")
	switch ws {
	case "pre", "pre-wrap", "break-spaces":
		if t = strings.ReplaceAll(t, "\r\n", "\n"); t != "" {
			b.add(t, s, x)
			b.space = strings.HasSuffix(t, "\n")
		}
		return
	}
	var out strings.Builder
	for _, ch := range t {
		switch {
		case (ch == '\n' || ch == '\r') && ws == "pre-line":
			out.WriteByte('\n')
			b.space = true
		case strings.ContainsRune(" \t\n\r\f", ch):
			if !b.space && ws == "nowrap" {
				out.WriteRune(' ')
			} else if !b.space {
				out.WriteByte(' ')
			}
			b.space = true
		default:
			out.WriteRune(ch)
			b.space = false
		}
	}
	t = out.String()
	if t == "" {
		return
	}
	switch s.Get("text-transform") {
	case "uppercase":
		t = strings.ToUpper(t)
	case "lowercase":
		t = strings.ToLower(t)
	}
	b.add(t, s, x)
}

// add 加一截样式为 s 的字；前面那段是同一个链接（或都不是链接）就接在它后面。
func (b *inliner) add(text string, s *css.Style, x inlineLook) {
	n := len(b.pieces)
	if n == 0 || b.pieces[n-1].id != x.link || b.pieces[n-1].obj != nil {
		b.pieces = append(b.pieces, piece{id: x.link, to: x.to})
		n++
	}
	p := &b.pieces[n-1]
	p.spans = append(p.spans, span{text, b.look(s, x)})
}

func (b *inliner) look(s *css.Style, x inlineLook) look {
	r := b.r
	l := look{font: r.family(s), size: r.fontSize(s), weight: atoi(s.Get("font-weight"), 400), italic: italic(s),
		under: x.under, strike: x.strike, spacing: r.px(s, "letter-spacing")}
	if l.font == "" {
		l.font = r.st.th.Font
	}
	if x.bg.A > 0 {
		l.bg, l.radius, l.padX, l.padY = x.bg, x.radius, x.padX, x.padY
	}
	l.color = r.textColor(r.cover(r.ground, x.bg, s), s)
	if x.linkColor {
		l.color = r.st.th.Link
	}
	switch s.Get("vertical-align") {
	case "super":
		l.shift = l.size * supRaise
		l.size *= 0.8
	case "sub":
		l.shift = l.size * subRaise
		l.size *= 0.8
	}
	return l
}

// object 把一个空的 inline-block（色块、圆点）放进字里：一块照它的大小、外边距，画底色和边框。
func (b *inliner) object(s *css.Style, x inlineLook) {
	r := b.r
	ix, iy := r.insets(s)
	w, h := clampPosDim(r.posPx(s, "width")+ix), clampPosDim(r.posPx(s, "height")+iy)
	if w == 0 || h == 0 {
		return
	}
	left, right := r.posPx(s, "margin-left"), r.posPx(s, "margin-right")
	bg := parseColor(s.Get("background-color"))
	line := r.borders(s)
	radius := r.posPx(s, "border-top-left-radius")
	if strings.HasSuffix(s.Get("border-top-left-radius"), "%") {
		radius = min(w, h) / 2
	}
	descent := float32(0)
	if s.Get("vertical-align") == "middle" {
		descent = max(h/2-r.fontSize(s)*0.3, 0)
	}
	b.pieces = append(b.pieces, piece{id: x.link, to: x.to, obj: &object{
		w: clampPosDim(left + w + right), h: max(h-descent, 0), depth: descent,
		draw: func(p *ui.Painter, rc ui.Rect) {
			box := ui.Rect{X: rc.X + left, Y: rc.Y, W: w, H: h}
			if bg.A > 0 {
				p.Fill(box, bg, radius)
			}
			if c, ok := line.color(); ok && line.w[0] > 0 && line.w == [4]float32{line.w[0], line.w[0], line.w[0], line.w[0]} {
				p.Border(box, c, line.w[0], radius)
			} else {
				line.paint(p, box)
			}
		},
	}})
	b.space = false
}
