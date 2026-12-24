package gmd

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/lemoeade/grove/internal/css"
)

// maxHTMLDepth 是 HTML 块最多解析多少层，再深的不要：后面算样式、画都是递归的。
const maxHTMLDepth = 64

// HTML 块的排版：x/net/html 解析成树，internal/css 按全文的 <style>、style= 和默认样式层叠出每个元素的样式，
// 再照样式摆成 mygo 的元素——块是 Column（上下外边距合并），一段行内内容是一个 RichText（链接是里面的 wui.Link，
// 有底色、圆角的行内元素是带底色的字，空的 inline-block 是字里的一块），flex 是 Row / Column，grid 是 Grid，
// position: absolute 是 Absolute。元素建一次，HTML、样式表、主题变了整块重做。画不出来的（浮动、transform、动画、伪类状态）照静态的、不浮动的样子摆。

// htmlState 是一个 HTML 块解析、排好样式的树：源码、样式表和主题没变就一直用它。
type htmlState struct {
	src     string
	sheet   *css.Sheet
	dark    bool
	body    *hnode     // 块外面的 <body>：孩子是块里最外面那一层
	root    *css.Style // 主题的样式，<html> 从它继承
	rootC   string     // root 的 color：元素的字色还是它，就是作者没写过
	rootCol Color
	details int    // 有几个 <details>
	thRev   uint64 // 照哪一版样子排的
	laid    bool   // 里面有表格、grid、flex：作者排的版，不限在字的宽度里
}

// sheetCache 是全文的样式表：key 是 Options.CSS 加上文档里 HTML 块的 <style>。
type sheetCache struct {
	key   string
	sheet *css.Sheet
}

// hnode 是树上的一个节点：元素（tag 不空）或文字。
type hnode struct {
	n      *html.Node // 伪元素没有
	tag    string     // 小写；文字是 ""，伪元素是 "::before" / "::after"
	text   string
	parent *hnode // 最外面那一层没有
	prev   *hnode // 前后的兄弟元素（不算文字）
	next   *hnode
	kids   []*hnode
	st     *css.Style // 文字的是它外面那个元素的
	disp   display
	atomic bool // 见 isAtomic
	ord    int  // 列表项前面的兄弟里有几个列表项；<details> 是这段 HTML 里的第几个
	// nth 是它在兄弟元素里排第几（从 1 数）：从前数、从后数、只数同标签的从前数、从后数。见 SiblingIndex。
	nth [4]int32
}

func (h *hnode) Tag() string { return h.tag }

func (h *hnode) Attr(name string) (string, bool) {
	if h.n == nil {
		return "", false
	}
	for _, a := range h.n.Attr {
		if a.Namespace == "" && a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func (h *hnode) Parent() css.Element {
	if h.parent == nil {
		return nil
	}
	return h.parent
}

func (h *hnode) Prev() css.Element {
	if h.prev == nil {
		return nil
	}
	return h.prev
}

func (h *hnode) Next() css.Element {
	if h.next == nil {
		return nil
	}
	return h.next
}

// SiblingIndex 是 h 在兄弟元素里排第几（css.Indexed）：:nth-child 这类伪类直接用，不把兄弟一个个数过去。
func (h *hnode) SiblingIndex(ofType, fromEnd bool) int {
	i := 0
	if fromEnd {
		i = 1
	}
	if ofType {
		i += 2
	}
	return int(h.nth[i])
}

func (h *hnode) attr(name string) string { v, _ := h.Attr(name); return v }

func (h *hnode) get(p string) string { return h.st.Get(p) }

// skipTags 是不显示的元素（<style> 收进样式表；<source> 在 <picture> 内保留供明暗图源选择）。
var skipTags = map[string]bool{
	"style": true, "script": true, "head": true, "meta": true, "link": true, "title": true,
	"template": true, "noscript": true, "source": true, "track": true, "param": true, "base": true,
	"iframe": true, "object": true, "embed": true, "video": true, "audio": true,
}

// fragment 是 src 当成 <body> 里的一段解析出来的节点；解析不了的（套了五百多层）是 nil。
func fragment(src string) []*html.Node {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return nil
	}
	return nodes
}

// parseHTML 把一个 HTML 块解析成节点，最多 maxHTMLDepth 层。
func parseHTML(src string) []*hnode { return addNodes(fragment(src), nil, 0) }

func addNodes(nodes []*html.Node, parent *hnode, depth int) []*hnode {
	if depth >= maxHTMLDepth {
		return nil
	}
	var out []*hnode
	var prevEl *hnode
	var count int32
	var ofTag map[string]int32 // 每种标签到这里有几个
	for _, n := range nodes {
		switch n.Type {
		case html.TextNode:
			out = append(out, &hnode{n: n, text: n.Data, parent: parent})
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			if skipTags[tag] && !(tag == "source" && parent != nil && parent.tag == "picture") {
				continue
			}
			h := &hnode{n: n, tag: tag, parent: parent, prev: prevEl}
			if prevEl != nil {
				prevEl.next = h
			}
			prevEl = h
			if ofTag == nil {
				ofTag = map[string]int32{}
			}
			count++
			ofTag[tag]++
			h.nth[0], h.nth[2] = count, ofTag[tag]
			h.kids = addNodes(slices.Collect(n.ChildNodes()), h, depth+1)
			out = append(out, h)
		}
	}
	for _, h := range out {
		if h.tag != "" {
			h.nth[1], h.nth[3] = count-h.nth[0]+1, ofTag[h.tag]-h.nth[2]+1
		}
	}
	return out
}

// styles 是 src 里每个 <style> 的内容。照 HTML 解析了再找：注释、属性、<template> 里写着 <style> 的不算。
func styles(src string) []string {
	if !strings.Contains(strings.ToLower(src), "<style") {
		return nil
	}
	var out []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.ElementNode && n.Data == "template":
		case n.Type == html.ElementNode && n.Data == "style":
			var b strings.Builder
			for k := range n.ChildNodes() {
				b.WriteString(k.Data)
			}
			out = append(out, b.String())
		default:
			for k := range n.ChildNodes() {
				walk(k)
			}
		}
	}
	for _, n := range fragment(src) {
		walk(n)
	}
	return out
}

// docStyles 是一篇 Markdown 里 HTML 块的所有 <style>（代码块里的不算）。
func docStyles(d *parser.Document) []string {
	var out []string
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind == parser.HTMLBlock {
			out = append(out, styles(d.Lines(i))...)
		}
	}
	return out
}

// DocCSS 是一篇 Markdown 里 HTML 块的所有 <style>，给 Options.CSS 用：分段画的大文件、嵌在 <details> 里的段落
// 都按全文的样式表排。
func DocCSS(src string) string {
	if !strings.Contains(strings.ToLower(src), "<style") {
		return ""
	}
	d := parser.New(parser.Default)
	d.Set(src)
	return strings.Join(docStyles(d), "\n")
}

var invisibleRe = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>|<script\b[^>]*>.*?</script\s*>|<!--.*?-->|<link\b[^>]*>|<meta\b[^>]*>`)

// invisible 是这个 HTML 块什么都不显示（只有 <style>、注释……）：不占地方，也不隔开上下。
func invisible(src string) bool {
	return strings.TrimSpace(invisibleRe.ReplaceAllString(src, "")) == ""
}

// cssSheet 是全文的样式表，一次同步收一遍。
func (st *viewState) cssSheet() *css.Sheet {
	if st.sheet == nil || st.sheetPass != st.pass {
		st.sheetPass = st.pass
		return st.useSheet(docStyles(st.doc))
	}
	return st.sheet.sheet
}

// useSheet 是 Options.CSS 加上 own（里面已经有的不再加）解析好的样子；和上次一样就是上次那份（指针也一样，
// HTML 块靠它认样式变没变）。
func (st *viewState) useSheet(own []string) *css.Sheet {
	parts := []string{st.o.CSS}
	for _, s := range own {
		if !strings.Contains(st.o.CSS, s) {
			parts = append(parts, s)
		}
	}
	key := strings.Join(parts, "\n")
	if st.sheet == nil || st.sheet.key != key {
		st.sheet = &sheetCache{key, css.ParseSheet(key)}
	}
	return st.sheet.sheet
}

// syncHTML 让 r（HTML 块，或只有 <img> 这些标签的段落）跟着源码 src。
func (st *viewState) syncHTML(r *blockRow, src string) {
	if r.html == nil {
		r.html = ui.NewSignal[*htmlState](nil)
	}
	st.setHTML(r, src, st.cssSheet())
}

// setHTML 让 r 画 src：排过的没变就用上次的；什么都不显示的是 nil。
func (st *viewState) setHTML(r *blockRow, src string, sheet *css.Sheet) {
	switch hs := r.html.Peek(); {
	case hs != nil && hs.src == src && hs.sheet == sheet && hs.thRev == st.thRev:
	case invisible(src):
		r.html.Set(nil)
	default:
		r.html.Set(st.layoutHTML(src, sheet))
	}
}

// htmlContent 画 r 的 HTML。
func (st *viewState) htmlContent(r *blockRow) {
	ui.DynamicOn(r.html.Get, func(hs *htmlState) {
		if hs != nil {
			st.making(r, func() { st.renderHTML(hs, r) })
		}
	})
}

// htmlColumn 把 r 的 HTML 限在 w 宽里，里面排了版的（htmlState.laid）不限。
func htmlColumn(r *blockRow, w func() float32) style.Attr {
	return style.Dynamic(func() style.Attr {
		if hs := r.html.Get(); hs == nil || hs.laid {
			return style.Attr{}
		}
		return style.MaxWidth(w())
	})
}

// HTMLView 画一段 HTML（按 Options.CSS 和它自己的 <style>）：src、选项、主题没变就不重新解析、排版。
func (o *Options) HTMLView[V ui.StringValue](src V) ui.Element {
	return newStateWith(o).htmlView(stringReader(src))
}

func (st *viewState) htmlView(src func() string) ui.Element {
	st.setup()
	r := st.root
	r.html = ui.NewSignal[*htmlState](nil)
	box := ui.Column().Style(st.rootLook())
	if w := st.o.TextWidth; w > 0 {
		box.Style(htmlColumn(r, func() float32 { return w }))
	}
	box.Children(func() {
		ui.DynamicOn(r.html.Get, func(hs *htmlState) {
			if hs != nil {
				st.renderHTML(hs, r)
			}
		})
	})
	st.follows(src, func(src string) { st.setHTML(r, src, st.useSheet(styles(src))) })
	return box
}

// ---- 算样式

// layoutHTML 解析 src、按 sheet 算每个元素的样式。
func (st *viewState) layoutHTML(src string, sheet *css.Sheet) *htmlState {
	th := &st.th
	hs := &htmlState{src: src, sheet: sheet, thRev: st.thRev, dark: st.uiTh.Dark}
	hs.root = css.Compute(nil, &hnode{tag: "html"}, "", []css.Decl{
		{Prop: "color", Value: hexColor(th.Text)},
		{Prop: "font-size", Value: pxValue(th.FontSize)},
		{Prop: "line-height", Value: ftoa(th.LineHeight)},
	}, nil, th.FontSize)
	hs.rootC = hs.root.Get("color")
	hs.rootCol = parseColor(hs.rootC)
	// 片段外面没有 <html> / <body>：造两个，作者给 html、:root、body 写的（--变量、字色、字体……）由它们传下去；
	// rootC 还是主题的（靠它认“作者没写过的字色”）。
	root := &hnode{tag: "html"}
	root.st = css.Compute(sheet, root, "", nil, hs.root, th.FontSize)
	hs.body = &hnode{tag: "body", parent: root, kids: parseHTML(src)}
	for _, k := range hs.body.kids {
		// 最外层的也是 <body> 的孩子：body > p、html p 这样的选择器才中得了，:root 才只是那个 <html>
		k.parent = hs.body
	}
	hs.body.st = css.Compute(sheet, hs.body, "", nil, root.st, th.FontSize)
	st.styleKids(hs, hs.body)
	return hs
}

// styleKids 算 p 里面每个元素的样式，和画的时候要从整棵树上看的几样（第几个列表项、第几个 <details>、atomic）。
func (st *viewState) styleKids(hs *htmlState, p *hnode) {
	items := 0
	for _, h := range p.kids {
		if h.tag == "" {
			h.st = p.st
			continue
		}
		inline := css.ParseDecls(h.attr("style"))
		h.st = css.Compute(hs.sheet, h, "", inline, p.st, st.th.FontSize)
		st.themeDefaults(hs, h, inline, p.st)
		h.disp = parseDisplay(h.st.Get("display"))
		switch {
		case h.tag == "picture" && h.disp == dispBlock:
			h.disp = dispInline // 浏览器里 <picture> 是行内的，UA 样式表里的 block 不该把它拆出图片行
		case h.tag == "details":
			h.ord = hs.details
			hs.details++
		case h.disp == dispListItem:
			h.ord = items
			items++
		}
		switch h.disp {
		case dispTable, dispInlineTable, dispGrid, dispInlineGrid, dispFlex, dispInlineFlex:
			hs.laid = true
		}
		st.styleKids(hs, h)
		if hs.sheet.HasPseudo() {
			if b := st.pseudo(hs, h, "before"); b != nil {
				h.kids = slices.Insert(h.kids, 0, b)
			}
			if a := st.pseudo(hs, h, "after"); a != nil {
				h.kids = append(h.kids, a)
			}
		}
		h.atomic = isAtomic(h)
	}
}

// pseudo 是 h 的 ::before / ::after，当成它的第一个、最后一个孩子；没有 content 的是 nil。
func (st *viewState) pseudo(hs *htmlState, h *hnode, which string) *hnode {
	s := css.Compute(hs.sheet, h, which, nil, h.st, st.th.FontSize)
	text, ok := pseudoContent(s.Get("content"), h)
	if !ok {
		return nil
	}
	p := &hnode{tag: "::" + which, parent: h, st: s, disp: parseDisplay(s.Get("display"))}
	if text != "" {
		p.kids = []*hnode{{text: text, parent: p, st: s}}
	}
	p.atomic = isAtomic(p)
	return p
}

// themeDefaults 把作者没写过样子的 <blockquote>、<mark> 换成主题的，和 Markdown 的引用、高亮一样。
func (st *viewState) themeDefaults(hs *htmlState, h *hnode, inline []css.Decl, parent *css.Style) {
	th := &st.th
	s := h.st
	wrote := func(props ...string) bool {
		return slices.ContainsFunc(inline, func(d css.Decl) bool { return slices.Contains(props, d.Prop) })
	}
	switch h.tag {
	case "blockquote":
		r := st.newHTML(hs, nil)
		if th.QuoteBarWidth <= 0 || th.QuoteText.A == 0 || r.decorated(s) || r.padding(s) != [4]float32{} ||
			wrote("border", "border-left", "border-left-width", "border-left-style", "padding", "padding-left", "background", "background-color") {
			return
		}
		if s.Get("color") == hs.rootC {
			s.Set("color", hexColor(th.QuoteText))
		}
		s.Set("border-left-style", "solid")
		s.Set("border-left-width", pxValue(th.QuoteBarWidth))
		s.Set("border-left-color", hexColor(th.QuoteBar))
		s.Set("padding-left", pxValue(em(th, 0.85)))
		if s.Get("margin-left") == "40px" && s.Get("margin-right") == "40px" { // UA 样式表的缩进
			s.Set("margin-left", "0")
			s.Set("margin-right", "0")
		}
	case "mark":
		if th.Mark.A == 0 || s.Get("background-color") != "yellow" || wrote("background", "background-color") {
			return
		}
		s.Set("background-color", hexColor(th.Mark))
		if s.Get("color") == "black" && !wrote("color") {
			s.Set("color", parent.Get("color"))
		}
		for _, c := range corners {
			if s.Get("border-"+c+"-radius") == "" {
				s.Set("border-"+c+"-radius", "2px")
			}
		}
	}
}

// pseudoContent 读 content：字符串（"\2192" 这种转义也认）、attr(x)；none、normal 和没写是没有。
func pseudoContent(v string, h *hnode) (string, bool) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", "none", "normal":
		return "", false
	}
	var b strings.Builder
	for _, part := range css.Fields(v) {
		switch {
		case len(part) >= 2 && (part[0] == '"' || part[0] == '\''):
			b.WriteString(unescapeCSS(part[1 : len(part)-1]))
		case strings.HasPrefix(strings.ToLower(part), "attr(") && strings.HasSuffix(part, ")"):
			b.WriteString(h.attr(strings.ToLower(strings.TrimSpace(part[5 : len(part)-1]))))
		}
	}
	return b.String(), true
}

// unescapeCSS 解开 CSS 字符串里的 \XXXX 和 \x，同时剥离 NUL 字节（\0 或原文 \x00）。
func unescapeCSS(s string) string {
	if !strings.Contains(s, `\`) && strings.IndexByte(s, 0) < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			continue
		}
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		j := i + 1
		for j < len(s) && j-i <= 6 && isHexByte(s[j]) {
			j++
		}
		if j == i+1 {
			if s[j] != 0 {
				b.WriteByte(s[j])
			}
			i = j
			continue
		}
		n, _ := strconv.ParseUint(s[i+1:j], 16, 32)
		if n != 0 {
			if n > 0x10FFFF || (n >= 0xD800 && n <= 0xDFFF) {
				n = 0xFFFD
			}
			b.WriteRune(rune(n))
		}
		if j < len(s) && s[j] == ' ' {
			j++
		}
		i = j - 1
	}
	return b.String()
}

func isHexByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexColor(c Color) string { return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A) }

func ftoa(f float32) string { return strconv.FormatFloat(float64(f), 'f', -1, 32) }

func pxValue(f float32) string { return ftoa(f) + "px" }
