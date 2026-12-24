package gmd

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/fonts"

	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// A paragraph is the spans of its text, cut into pieces at its links and
// its math, which are elements of their own inside it, with where each
// span's text is in the source, for copying.

// runMark notes that the text of a paragraph from rune comes from the
// source's bytes [src, end): exact when it is those bytes, else written
// otherwise there, as an entity or an escape.
type runMark struct {
	rune, src, end int
	exact          bool
}

// para is what a paragraph, heading or cell shows.
type para struct {
	pieces []piece
	marks  []runMark
	// objects are its math drawn by the app, in order.
	objects []*object
	runes   int
	// asks 是建的时候问过 CodeLink 或 InlineMath（或者有行内代码、公式可问）：Options.Refresh 以后要重建。
	asks bool
	// width is the width of its text on one line, once measured; minWidth
	// that of its widest piece that cannot wrap (a table's min-content).
	width, minWidth float32
	measured        bool
}

// 上标抬起、下标放低的比例：小字的顶和大写字母差不多齐，行不被撑高。
const (
	supRaise = 0.33
	subRaise = -0.14
)

// spanStyle is the style inlines set as the builder descends.
type spanStyle struct {
	weight         int
	italic, strike bool
	underline      bool
	code           bool
	sub            bool    // 小一号：上下标、<small>
	raise          float32 // 上下标离开基线多少，按外面的字号算（supRaise、subRaise）
	mark           bool
	color          Color
	size           float32
	font           string
	inLink         bool
}

type spanBuilder struct {
	d     *parser.Document
	th    *Theme
	block int
	in    []parser.Inline
	p     *para
	cur   *piece
	// html 是开着的行内 HTML 标签（<b> 这些），按名字记个数。样式只问开着哪几种，不用留成一个栈：几万个没收尾的
	// 标签留成栈，每截字、每个收尾的标签都把它数一遍，是标签数的平方。
	html map[string]int
	// notes numbers footnotes by their definitions' order.
	notes func(label string) int
	// linkIndex is the inline of the link being built.
	linkIndex int
	// math makes math within text objects (Options.InlineMath).
	math func(tex string, size float32) (InlineObject, bool)
	// codeLink 让行内代码成链接（Options.CodeLink）。
	codeLink func(code string) (string, bool)
}

// build makes the paragraph of block i, of base style s.
func (sb *spanBuilder) build(p *para, base spanStyle) {
	*p = para{marks: p.marks[:0]} // pieces 给了信号，不能就地改
	sb.p = p
	sb.in = sb.d.Inlines(sb.block)
	clear(sb.html)
	sb.cur = nil
	sb.inlines(0, len(sb.in), base)
}

// piece 是接着加字的那一段：id 是链接的 inline 下标（脚注的引用是 -2-下标，不是链接是 -1）。
func (sb *spanBuilder) piece(id int) *piece {
	if sb.cur == nil || sb.cur.id != id || sb.cur.obj != nil {
		sb.p.pieces = append(sb.p.pieces, piece{id: id, to: sb.linkOf(id)})
		sb.cur = &sb.p.pieces[len(sb.p.pieces)-1]
	}
	return sb.cur
}

func (sb *spanBuilder) linkOf(id int) linkTo {
	switch {
	case id == -1:
		return linkTo{}
	case id < -1:
		return linkTo{note: sb.in[-2-id].Text}
	}
	n := &sb.in[id]
	return linkTo{dest: n.Dest, title: n.Title, auto: n.Auto}
}

// codePad 是行内代码的底左右比字多出来多少（Markdown 的和 HTML 的 <code> 一样）。
func codePad(th *markdown.Theme) float32 { return em(th, 0.2) }

// add adds text, which comes from the source's [src, end) (exact when it
// is those bytes), in style s.
func (sb *spanBuilder) add(text string, src, end int, exact bool, s spanStyle, link int) {
	if text == "" {
		return
	}
	th := sb.th
	sp := span{text: text, look: look{font: th.Font, size: th.FontSize, weight: s.weight, italic: s.italic, strike: s.strike, under: s.underline || s.inLink}}
	if s.size != 0 {
		sp.size = s.size
	}
	if s.font != "" {
		sp.font = s.font
	}
	if s.code {
		sp.font = th.CodeFont
		sp.size = em(th, th.CodeSize)
		if s.size != 0 {
			sp.size = s.size * th.CodeSize
		}
		sp.bg, sp.padX = th.CodeBackground, codePad(th)
		sp.radius = max(3, sp.size/4)
		if !s.inLink {
			sp.color = th.Code
		}
		sb.loosen()
	}
	if s.inLink && int(th.LinkWeight) > s.weight {
		sp.weight = int(th.LinkWeight)
	}
	if s.sub {
		sp.shift = sp.size * s.raise
		sp.size *= 0.75
	}
	if s.mark {
		sp.bg = th.Mark
	}
	if s.color.A > 0 {
		sp.color = s.color
	}
	pc := sb.piece(link)
	pc.spans = append(pc.spans, sp)
	sb.p.marks = append(sb.p.marks, runMark{rune: sb.p.runes, src: src, end: end, exact: exact})
	sb.p.runes += utf8.RuneCountInString(text)
}

// loosen 让前一截字结尾的全角标点不和接着的行内代码收紧：标点是系统字体借来的，Core Text 把它后面的西文往回收，行内代码
// 的底却按没收的宽度画，左边贴着字、右边多出一截。直接用中文字体写这一个标点就不收，字形不变；别的字照常（style.FontFeatures
// 在一截字上不起作用，整段关掉字距又会让西文变松）。
func (sb *spanBuilder) loosen() {
	han := fonts.Han()
	if len(sb.p.pieces) == 0 || han == "" {
		return
	}
	pc := &sb.p.pieces[len(sb.p.pieces)-1]
	if len(pc.spans) == 0 {
		return
	}
	last := &pc.spans[len(pc.spans)-1]
	r, n := utf8.DecodeLastRuneInString(last.text)
	if r < firstWide || !unicode.IsPunct(r) || last.padX > 0 {
		return
	}
	mark := *last
	mark.text, mark.font = last.text[len(last.text)-n:], han
	if last.text = last.text[:len(last.text)-n]; last.text == "" {
		*last = mark
		return
	}
	pc.spans = append(pc.spans, mark)
}

// firstWide 往后的标点有全角的（“”、—、。、，）。
const firstWide = 0x2010

// addAligned adds text that comes from the source's [src, end) written
// with escapes or entities: as many runs as are its bytes, and the rest,
// each escape or entity, of its own, so that copying maps its runes to
// the source's.
func (sb *spanBuilder) addAligned(text string, src, end int, s spanStyle, link int) {
	source := sb.d.Source()[src:end]
	i, j := 0, 0 // in source and in text
	run := 0     // where the run of the same bytes started, in text
	flush := func() {
		if j > run {
			sb.add(text[run:j], src+i-(j-run), src+i, true, s, link)
		}
	}
	for i < len(source) && j < len(text) {
		switch {
		case source[i] == '\\' && i+1 < len(source) && isEscapable(source[i+1]) && source[i+1] == text[j]:
			flush()
			sb.add(text[j:j+1], src+i, src+i+2, false, s, link)
			i, j = i+2, j+1
		case source[i] == '&' && entityAt(source, i, text[j:]) > 0:
			n, lit := parser.Entity(source[i:])
			flush()
			sb.add(lit, src+i, src+i+n, false, s, link)
			i, j = i+n, j+len(lit)
		case source[i] == text[j]:
			i++
			j++
			continue
		default:
			goto rest
		}
		run = j
	}
	flush()
	run = j
rest:
	if j < len(text) {
		flush()
		sb.add(text[j:], src+i, end, false, s, link)
	}
}

// entityAt returns the length of the entity at i of source that text
// starts with, decoded, or 0.
func entityAt(source string, i int, text string) int {
	n, lit := parser.Entity(source[i:])
	if n == 0 || !strings.HasPrefix(text, lit) {
		return 0
	}
	return n
}

// addText adds the text of inline n, exact when it is its source's
// bytes, else aligned with them, as an escape or an entity is.
func (sb *spanBuilder) addText(n *parser.Inline, s spanStyle, link int) {
	if sb.d.Source()[n.Start:n.End] == n.Text {
		sb.add(n.Text, n.Start, n.End, true, s, link)
	} else {
		sb.addAligned(n.Text, n.Start, n.End, s, link)
	}
}

func (sb *spanBuilder) inlines(from, to int, s spanStyle) {
	in := sb.in
	link := -1
	if s.inLink {
		link = sb.linkIndex
	}
	for k := from; k < to; k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Text, parser.Mention, parser.Reference: // Grove 不解析提及和引用：照字显示
			sb.addText(n, sb.htmlStyle(s), link)
		case parser.SoftBreak:
			sb.add(softBreak(in, k), n.Start, n.End, false, s, link)
		case parser.LineBreak:
			sb.add("\n", n.Start, n.End, false, s, link)
		case parser.Code:
			cs := sb.htmlStyle(s)
			cs.code = true
			// The code's text is its source's bytes but for the spaces
			// stripped at its ends and line endings as spaces.
			src := sb.d.Source()
			csStart := codeStart(src, n)
			a, z := csStart, n.End-(csStart-n.Start)
			if z-a == len(n.Text)+2 && src[a] == ' ' {
				a++
			}
			dest := ""
			sb.p.asks = true
			if sb.codeLink != nil {
				if d, ok := sb.codeLink(n.Text); ok {
					dest = d
				}
			}
			if dest == "" || s.inLink {
				sb.add(n.Text, a, min(a+len(n.Text), z), z-a == len(n.Text), cs, link)
				continue
			}
			// A link of its own that keeps the code's look.
			cs.inLink = true
			sb.add(n.Text, a, min(a+len(n.Text), z), z-a == len(n.Text), cs, k)
			sb.cur.to = linkTo{dest: dest, auto: true}
		case parser.Emphasis:
			cs := s
			cs.italic = true
			sb.inlines(k+1, n.Next, cs)
		case parser.Strong:
			cs := s
			cs.weight = int(sb.th.StrongWeight)
			if cs.color.A == 0 && !cs.inLink && sb.th.Strong != sb.th.Text {
				cs.color = sb.th.Strong
			}
			sb.inlines(k+1, n.Next, cs)
		case parser.Strikethrough:
			cs := s
			cs.strike = true
			sb.inlines(k+1, n.Next, cs)
		case parser.Link:
			if s.inLink {
				sb.inlines(k+1, n.Next, s)
				continue
			}
			cs := s
			cs.inLink = true
			cs.color = Color{} // the link's
			save := sb.linkIndex
			sb.linkIndex = k
			sb.inlines(k+1, n.Next, cs)
			sb.linkIndex = save
		case parser.Image:
			// Images within text show their description; a paragraph of
			// images alone shows the images (see imagesOnly).
			cs := s
			cs.color = sb.th.Muted
			alt := parser.PlainText(in[k+1 : n.Next])
			if alt == "" {
				alt = "image"
			}
			sb.add("["+alt+"]", n.Start, n.End, false, cs, link)
		case parser.HTML:
			if !sb.inlineHTML(n, s, link) {
				sb.add(n.Text, n.Start, n.End, true, s, link)
			}
		case parser.Math:
			sb.p.asks = true
			if sb.mathObject(n, sb.htmlStyle(s), link) {
				continue
			}
			cs := s
			cs.font = sb.th.CodeFont
			cs.color = sb.th.Muted
			if !cs.italic {
				cs.size = em(sb.th, sb.th.CodeSize)
			}
			sb.add(n.Text, mathStart(sb.d.Source(), n), n.End, false, cs, link)
		case parser.FootnoteRef:
			cs := s
			cs.sub, cs.raise = true, supRaise
			cs.color = sb.th.Link
			num := 0
			if sb.notes != nil {
				num = sb.notes(n.Text)
			}
			label := n.Text
			if num > 0 {
				label = strconv.Itoa(num)
			}
			sb.add("["+label+"]", n.Start, n.End, false, cs, -2-k)
		}
	}
}

// mathObject adds math n, within text of style s, as the object
// Options.InlineMath makes of it, and reports whether it made one.
func (sb *spanBuilder) mathObject(n *parser.Inline, s spanStyle, link int) bool {
	if sb.math == nil {
		return false
	}
	size := sb.th.FontSize
	if s.size != 0 {
		size = s.size
	}
	if s.sub {
		size *= 0.75
	}
	o, ok := sb.math(n.Text, size)
	if !ok || !(o.Width > 0) {
		return false
	}
	p := sb.p
	obj := &object{rune: p.runes, src: n.Start, end: n.End, w: o.Width, h: max(o.Height, 0), depth: max(o.Depth, 0), draw: o.Draw}
	p.objects = append(p.objects, obj)
	p.pieces = append(p.pieces, piece{id: link, to: sb.linkOf(link), obj: obj})
	sb.cur = nil
	p.marks = append(p.marks, runMark{rune: p.runes, src: n.Start, end: n.End})
	p.runes++
	return true
}

// codeStart returns where a code span's text starts in the source.
func codeStart(src string, n *parser.Inline) int {
	i := n.Start
	for i < n.End && src[i] == '`' {
		i++
	}
	return i
}

func mathStart(src string, n *parser.Inline) int {
	i := n.Start
	for i < n.End && (src[i] == '$' || src[i] == '\\' || src[i] == '(' || src[i] == '[') && i-n.Start < 2 {
		i++
	}
	return i
}

// inlineHTML applies the inline HTML tags of formatting language models
// write, <b>, <i>, <code>, <br> and the like, and reports whether tag was
// one: others show as text.
func (sb *spanBuilder) inlineHTML(n *parser.Inline, s spanStyle, link int) bool {
	tag := n.Text
	t := strings.ToLower(strings.Trim(tag, "<>/ \t\n"))
	if i := strings.IndexAny(t, " \t\n"); i >= 0 {
		t = t[:i]
	}
	closing := strings.HasPrefix(tag, "</")
	switch t {
	case "br":
		sb.add("\n", n.Start, n.End, false, sb.htmlStyle(s), link)
		return true
	case "b", "strong", "i", "em", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
	default:
		return false
	}
	if closing {
		if sb.html[t] > 0 {
			sb.html[t]--
		}
	} else if !strings.HasSuffix(tag, "/>") {
		if sb.html == nil {
			sb.html = map[string]int{}
		}
		sb.html[t]++
	}
	return true
}

// htmlStyle returns s with the inline HTML tags open applied.
func (sb *spanBuilder) htmlStyle(s spanStyle) spanStyle {
	for t, n := range sb.html {
		if n == 0 {
			continue
		}
		switch t {
		case "b", "strong":
			s.weight = int(sb.th.StrongWeight)
		case "i", "em":
			s.italic = true
		case "u", "ins":
			s.underline = true
		case "s", "del", "strike":
			s.strike = true
		case "code", "kbd", "samp":
			s.code = true
		case "mark":
			s.mark = true
		case "small":
			s.sub = true
		case "sup":
			s.sub, s.raise = true, supRaise
		case "sub":
			s.sub, s.raise = true, subRaise
		}
	}
	return s
}

// imagesOnly reports whether the inlines are images, and the spaces
// between them, alone: a paragraph showing them as images.
func imagesOnly(in []parser.Inline) bool {
	n := 0
	for k := 0; k < len(in); k = in[k].Next {
		switch in[k].Kind {
		case parser.Image:
			n++
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(in[k].Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return n > 0
}

// sourceAt returns the source offset of rune r of the paragraph's text:
// for the end of a selection (end), that of the text before it, so that
// what follows, as an emphasis's opening *, stays out.
func (p *para) sourceAt(src string, r int, end bool) int {
	if len(p.marks) == 0 {
		return 0
	}
	lo, hi := 0, len(p.marks)
	for lo < hi {
		m := (lo + hi) / 2
		if p.marks[m].rune <= r {
			lo = m + 1
		} else {
			hi = m
		}
	}
	k := max(lo-1, 0)
	m := p.marks[k]
	if r <= m.rune {
		if end && k > 0 {
			return p.marks[k-1].end
		}
		return m.src
	}
	if !m.exact {
		return m.end
	}
	off := m.src
	for n := m.rune; n < r && off < m.end; n++ {
		_, w := utf8.DecodeRuneInString(src[off:])
		off += w
	}
	return off
}
