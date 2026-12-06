package gmd

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	ui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/lemoeade/grove/internal/css"
)

// maxHTMLDepth 是 HTML 块解析、样式计算和渲染的最大嵌套层数，防止几千层嵌套爆栈或 O(D²) 卡顿。
const maxHTMLDepth = 64

// maxSheetCacheEntries 是全局样式表解析缓存最多留多少份，避免同一篇文档里几十个 HTML 块反复 ParseSheet。
// maxSheetCacheBytes 是留着的 CSS 原文合计最多多少字节（解析出的 Sheet 大致跟着原文大小走）：缓存是进程共用的、
// 关了预览也不还，按条数限不住几篇带大段内嵌 <style> 的文档。单份超过 maxSheetBytes 的不进缓存。
const (
	maxSheetCacheEntries = 64
	maxSheetCacheBytes   = 2 << 20
	maxSheetBytes        = 512 << 10
)

var parsedSheets struct {
	mu    sync.Mutex
	m     map[string]*css.Sheet
	order []string
	bytes int
}

// parseSheetCached 按 CSS 原文缓存解析好的只读 *css.Sheet（gmd 不会改它）。
func parseSheetCached(src string) *css.Sheet {
	if strings.TrimSpace(src) == "" {
		return nil
	}
	// 超大的临时样式表不放全局缓存，避免常驻内存
	if len(src) > maxSheetBytes {
		return css.ParseSheet(src)
	}
	parsedSheets.mu.Lock()
	if sh, ok := parsedSheets.m[src]; ok {
		parsedSheets.mu.Unlock()
		return sh
	}
	parsedSheets.mu.Unlock()

	sh := css.ParseSheet(src)

	parsedSheets.mu.Lock()
	if parsedSheets.m == nil {
		parsedSheets.m = make(map[string]*css.Sheet, 16)
	}
	if _, ok := parsedSheets.m[src]; !ok {
		for len(parsedSheets.order) > 0 && (len(parsedSheets.order) >= maxSheetCacheEntries || parsedSheets.bytes+len(src) > maxSheetCacheBytes) {
			evict := parsedSheets.order[0]
			parsedSheets.order = parsedSheets.order[1:]
			parsedSheets.bytes -= len(evict)
			delete(parsedSheets.m, evict)
		}
		parsedSheets.m[src] = sh
		parsedSheets.order = append(parsedSheets.order, src)
		parsedSheets.bytes += len(src)
	}
	parsedSheets.mu.Unlock()
	return sh
}

// HTML 块的排版：x/net/html 解析成树，internal/css 按全文的 <style>、style= 和默认样式层叠出每个元素的样式，
// 再照样式摆成 mygo 的元素——块是 Column（上下外边距合并），一段行内内容是一个 RichText（链接是里面的 wui.Link，
// 有底色、圆角的行内元素是带底色的字，空的 inline-block 是字里的一块），flex 是 Row / Column，grid 是 Grid，
// position: absolute 是 Absolute。画不出来的（浮动、transform、动画、伪类状态）照静态的、不浮动的样子摆。

// htmlState 是一个 HTML 块解析、排好样式并预解析盒子属性的树：源码、样式表和深浅主题没变就一直用它。
type htmlState struct {
	src      string
	sheet    *css.Sheet
	dark     bool
	roots    []*hnode
	root     *css.Style // 根（块外面的正文）的样式
	rootNode hnode      // 预建好的根节点，避免 renderHTML 每帧分配
	rootC    string     // 根的 color 字符串
	rootCol  ui.Color   // 根的 color 颜色值
	boxes    []resolvedBox
	seen     bool
}

// sheetCache 是全文的样式表：Options.CSS 加上文档里 HTML 块的 <style>。src 是收的时候的源码。
type sheetCache struct {
	src, css string
	key      string
	sheet    *css.Sheet
}

// hnode 是树上的一个节点：元素（tag 不空）或文字。
type hnode struct {
	n             *html.Node
	tag           string // 小写；文字是 ""，伪元素是 "::before" / "::after"
	text          string
	isBlank       bool // 仅文字节点：是否全为空白
	unstyledQuote bool // 仅未设样式的 <blockquote>：采用主题引用色
	unstyledMark  bool // 仅未设样式的 <mark>：采用主题高亮底色
	parent        *hnode
	prev          *hnode // 前后的兄弟元素（不算文字）
	next          *hnode
	kids          []*hnode
	st            *css.Style
	box           *resolvedBox // 仅元素节点：layoutHTML 时预解析的静态盒子属性
	run           *irun        // 以该节点起头的行内段缓存
	tplan         *tablePlan   // 仅 <table>：排好的格子缓存
	before        int          // 前面的兄弟里列表项的个数加 1（0 是还没数过，见 itemsBefore）
	atomicState   uint8        // 缓存 atomic(h)：0 未算，1 否，2 是
	hasImgState   uint8        // 缓存 hasImg(h)：0 未算，1 否，2 是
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

func (h *hnode) attr(name string) string { v, _ := h.Attr(name); return v }

func (h *hnode) get(p string) string { return h.st.Get(p) }

// skipTags 是不显示的元素（<style> 收进样式表；<source> 在 <picture> 内保留供明暗图源选择）。
var skipTags = map[string]bool{
	"style": true, "script": true, "head": true, "meta": true, "link": true, "title": true,
	"template": true, "noscript": true, "source": true, "track": true, "param": true, "base": true,
	"iframe": true, "object": true, "embed": true, "video": true, "audio": true,
}

// parseHTML 把一个 HTML 块解析成节点（嵌套深度不超过 maxHTMLDepth）。
func parseHTML(src string) []*hnode {
	ctx := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		return nil
	}
	return addNodes(nodes, nil, 0)
}

func addNodes(nodes []*html.Node, parent *hnode, depth int) []*hnode {
	if depth >= maxHTMLDepth {
		return nil
	}
	var out []*hnode
	var prevEl *hnode
	for _, n := range nodes {
		switch n.Type {
		case html.TextNode:
			out = append(out, &hnode{n: n, text: n.Data, isBlank: strings.TrimSpace(n.Data) == "", parent: parent})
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
			if depth+1 < maxHTMLDepth {
				var kids []*html.Node
				for k := n.FirstChild; k != nil; k = k.NextSibling {
					kids = append(kids, k)
				}
				h.kids = addNodes(kids, h, depth+1)
			}
			out = append(out, h)
		}
	}
	return out
}

// containsFoldASCII 不区分 ASCII 大小写地查 sub（sub 必须是全小写 ASCII）。
func containsFoldASCII(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	if len(s) < len(sub) {
		return false
	}
	first := sub[0]
	for i := 0; i+len(sub) <= len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < len(sub); j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != sub[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// styles 是 HTML 里所有真实 <style> 元素的内容（通过 HTML5 解析，忽略 <!-- … --> 注释、属性值及 <script>/<template> 里的假标签）。
func styles(src string) []string {
	if !containsFoldASCII(src, "<style") {
		return nil
	}
	ctx := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		return nil
	}
	var out []string
	var walk func(list []*html.Node, depth int)
	walk = func(list []*html.Node, depth int) {
		if depth >= maxHTMLDepth {
			return
		}
		for _, n := range list {
			if n.Type != html.ElementNode {
				continue
			}
			switch strings.ToLower(n.Data) {
			case "style":
				var b strings.Builder
				for k := n.FirstChild; k != nil; k = k.NextSibling {
					if k.Type == html.TextNode {
						b.WriteString(k.Data)
					}
				}
				out = append(out, b.String())
			case "script", "template", "noscript":
			default:
				var kids []*html.Node
				for k := n.FirstChild; k != nil; k = k.NextSibling {
					kids = append(kids, k)
				}
				walk(kids, depth+1)
			}
		}
	}
	walk(nodes, 0)
	return out
}

// stripHTMLComments 去掉 <!-- … --> 注释（未闭合的 <!-- 直到末尾）；真正的 <style>…</style> 内部原样保留。
func stripHTMLComments(src string) string {
	if !strings.Contains(src, "<!--") {
		return src
	}
	var b strings.Builder
	b.Grow(len(src))
	for i := 0; i < len(src); {
		if strings.HasPrefix(src[i:], "<!--") {
			if end := strings.Index(src[i+4:], "-->"); end >= 0 {
				i += 4 + end + 3
				continue
			}
			break
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

var invisibleRe = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>|<script\b[^>]*>.*?</script\s*>|<!--.*?-->|<link\b[^>]*>|<meta\b[^>]*>`)

// invisible 是这个 HTML 块什么都不显示（只有 <style>、注释……）：不占地方，也不隔开上下。
func invisible(src string) bool {
	return strings.TrimSpace(invisibleRe.ReplaceAllString(src, "")) == ""
}

// cssSheet 是全文的样式表：源码没变就用上次的；收出来的 CSS 和上次一样也还是上次那份（HTML 块的样式不用重排）。
func (st *viewState) cssSheet() *css.Sheet {
	src := st.doc.Source()
	if st.sheet != nil && st.sheet.src == src && st.sheet.css == st.o.CSS {
		return st.sheet.sheet
	}
	var b strings.Builder
	b.WriteString(st.o.CSS)
	d := st.doc
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind != parser.HTMLBlock {
			continue
		}
		for _, s := range styles(st.blockLines(i)) {
			if st.o.CSS != "" && strings.Contains(st.o.CSS, s) {
				continue
			}
			b.WriteString("\n")
			b.WriteString(s)
		}
	}
	key := b.String()
	if st.sheet != nil && st.sheet.key == key {
		st.sheet.src, st.sheet.css = src, st.o.CSS
		return st.sheet.sheet
	}
	st.sheet = &sheetCache{src: src, css: st.o.CSS, key: key, sheet: parseSheetCached(key)}
	return st.sheet.sheet
}

// DocCSS 是一篇 Markdown 里 HTML 块的所有 <style>（代码块里的不算），给 Options.CSS 用：分段画的大文件、
// 嵌在 <details> 里的段落都按全文的样式表排。
func DocCSS(src string) string {
	if !containsFoldASCII(src, "<style") {
		return ""
	}
	d := parser.New(parser.Default)
	d.Set(src)
	var b strings.Builder
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind != parser.HTMLBlock {
			continue
		}
		for _, s := range styles(d.Lines(i)) {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(s)
		}
	}
	return b.String()
}

// WantsCSS 说这段 HTML 要不要按 CSS 排（gmd 的 HTMLView）：有 <style>、用了全文样式表里的 class，
// 或者 style= 里写了底色、边框、布局这些。README 那种只有对齐、图片、徽章的 HTML 不用。注释里的不算。
func WantsCSS(src, docCSS string) bool {
	if strings.Contains(src, "<!--") {
		src = stripHTMLComments(src)
	}
	l := strings.ToLower(src)
	if hasStyleTag(l) {
		return true
	}
	if strings.TrimSpace(docCSS) != "" && (strings.Contains(l, "class=") || strings.Contains(l, "id=")) {
		return true
	}
	for _, m := range styleAttrRe.FindAllStringSubmatch(l, -1) {
		decls := m[1] + m[2] // 双引号的在第一组，单引号的在第二组
		for _, k := range []string{"background", "border", "display", "padding", "grid", "flex", "position", "box-shadow", "width", "margin"} {
			if strings.Contains(decls, k) {
				return true
			}
		}
	}
	return false
}

// hasStyleTag 看已小写的 l 里有没有 <style> / <style ...> 标签（排除 <styled> 等）。
func hasStyleTag(l string) bool {
	for i := 0; i < len(l); {
		j := strings.Index(l[i:], "<style")
		if j < 0 {
			return false
		}
		end := i + j + len("<style")
		if end == len(l) || l[end] == '>' || l[end] == '/' || l[end] == ' ' || l[end] == '\t' || l[end] == '\n' || l[end] == '\r' {
			return true
		}
		i = end
	}
	return false
}

var styleAttrRe = regexp.MustCompile(`style\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// htmlBlock 画第 i 块（HTML）：没有 Options.HTML 时到这里。
func (st *viewState) htmlBlock(c *ui.Context, i int, src string) ui.Element {
	if st.htmls == nil {
		st.htmls = map[int]*htmlState{}
	}
	start := st.doc.Block(i).Start
	sheet := st.cssSheet()
	hs := st.htmls[start]
	if hs == nil || hs.src != src || hs.sheet != sheet || hs.dark != st.uiTh.Dark {
		hs = st.layoutHTML(src, sheet)
		st.htmls[start] = hs
	}
	hs.seen = true
	return st.renderHTML(c, hs, i)
}

// HTMLView 画一段 HTML（按 Options.CSS 和它自己的 <style>）：先查缓存命中，未命中才解析 <style> 与布局树。
func (o *Options) HTMLView(c *ui.Context, src string) ui.Element {
	if o == nil {
		o = &defaultOptions
	}
	box := ui.Column(c).AlignSelf(ui.Stretch)
	st := *ui.Local(box, htmlKey{}, newState)
	st.o = o
	st.theme(c)
	hs := st.htmlSingle
	if hs == nil || hs.src != src || st.sheet == nil || st.sheet.css != o.CSS || hs.sheet != st.sheet.sheet || hs.dark != st.uiTh.Dark {
		key := o.CSS
		if own := styles(src); len(own) > 0 {
			var b strings.Builder
			b.WriteString(key)
			for _, s := range own {
				if key != "" && strings.Contains(key, s) {
					continue
				}
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(s)
			}
			key = b.String()
		}
		if st.sheet == nil || st.sheet.key != key {
			st.sheet = &sheetCache{src: src, css: o.CSS, key: key, sheet: parseSheetCached(key)}
		} else {
			st.sheet.src, st.sheet.css = src, o.CSS
		}
		if hs == nil || hs.src != src || hs.sheet != st.sheet.sheet || hs.dark != st.uiTh.Dark {
			hs = st.layoutHTML(src, st.sheet.sheet)
			st.htmlSingle = hs
		}
	}
	return box.Children(func() { st.renderHTML(c, hs, -1) })
}

type htmlKey struct{}

// declsHasAny 检查行内 CSS 声明里是否显式写了任一属性（用于判断作者是否覆盖了 UA 默认样式）。
func declsHasAny(decls []css.Decl, props ...string) bool {
	for _, d := range decls {
		for _, p := range props {
			if d.Prop == p {
				return true
			}
		}
	}
	return false
}

// layoutHTML 解析 src、按 sheet 算每个元素的样式，并预解析静态盒子属性到 resolvedBox。
func (st *viewState) layoutHTML(src string, sheet *css.Sheet) *htmlState {
	th := &st.th
	hs := &htmlState{src: src, sheet: sheet, dark: st.uiTh.Dark, roots: parseHTML(src)}
	rootPx := th.FontSize
	decls := []css.Decl{
		{Prop: "color", Value: hexColor(th.Text)},
		{Prop: "font-size", Value: ftoa(rootPx) + "px"},
		{Prop: "line-height", Value: ftoa(th.LineHeight)},
	}
	hs.root = css.Compute(nil, &hnode{tag: "html"}, "", decls, nil, rootPx)
	hs.rootC = hs.root.Get("color")
	hs.rootCol = parseColorUI(hs.rootC)
	// 片段外面没有 <html> / <body>：造两个，作者给 html、:root、body 写的（--变量、字色、字体……）由它们传下去；
	// hs.root 还是只有主题的（rootC 靠它认“作者没写过的字色”）。
	htmlN := &hnode{tag: "html"}
	htmlSt := css.Compute(sheet, htmlN, "", nil, hs.root, rootPx)
	bodySt := css.Compute(sheet, &hnode{tag: "body", parent: htmlN}, "", nil, htmlSt, rootPx)
	hasPseudo := sheet.HasPseudo()
	probeCtx := hctx{st: st, hs: hs, rem: rootPx}
	var walk func(list []*hnode, parent *css.Style, depth int)
	walk = func(list []*hnode, parent *css.Style, depth int) {
		if depth >= maxHTMLDepth {
			return
		}
		for _, h := range list {
			if h.tag == "" {
				h.st = parent
				continue
			}
			inlineDecls := css.ParseDecls(h.attr("style"))
			h.st = css.Compute(sheet, h, "", inlineDecls, parent, rootPx)
			if h.tag == "blockquote" && th.QuoteBarWidth > 0 && th.QuoteText.A > 0 &&
				!declsHasAny(inlineDecls, "border", "border-left", "border-left-width", "border-left-style", "padding", "padding-left", "background", "background-color") &&
				probeCtx.isUnstyledBlockquote(h.st) {
				h.unstyledQuote = true
				if h.st.Get("color") == hs.rootC {
					h.st.Set("color", hexColor(th.QuoteText))
				}
			} else if h.tag == "mark" && th.Mark.A > 0 && h.st.Get("background-color") == "yellow" && !declsHasAny(inlineDecls, "background", "background-color") {
				h.unstyledMark = true
				if h.st.Get("color") == "black" && !declsHasAny(inlineDecls, "color") {
					h.st.Set("color", parent.Get("color"))
				}
			}
			walk(h.kids, h.st, depth+1)
			// 伪元素是 h 的孩子、在 depth+1 层：到了层数上限 resolveHTMLTree 不给那层分配 box，插进去画的时候就是 nil
			if !hasPseudo || depth+1 >= maxHTMLDepth {
				continue
			}
			// ::before / ::after：content 不是 none 才有，当成第一个、最后一个孩子
			for _, ps := range [...]string{"before", "after"} {
				s := css.Compute(sheet, h, ps, nil, h.st, rootPx)
				text, ok := pseudoContent(s.Get("content"), h)
				if !ok {
					continue
				}
				p := &hnode{tag: "::" + ps, parent: h, st: s}
				if text != "" {
					p.kids = []*hnode{{text: text, isBlank: strings.TrimSpace(text) == "", parent: p, st: s}}
				}
				if ps == "before" {
					h.kids = append([]*hnode{p}, h.kids...)
				} else {
					h.kids = append(h.kids, p)
				}
			}
		}
	}
	walk(hs.roots, bodySt, 0)
	hs.rootNode = hnode{tag: "body", kids: hs.roots, st: bodySt}
	st.resolveHTMLTree(hs)
	return hs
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

func hexColor(c ui.Color) string {
	const digits = "0123456789abcdef"
	b := []byte{'#', 0, 0, 0, 0, 0, 0, 0, 0}
	for k, v := range [4]uint8{c.R, c.G, c.B, c.A} {
		b[1+2*k], b[2+2*k] = digits[v>>4], digits[v&15]
	}
	return string(b)
}

func ftoa(f float32) string { return strconv.FormatFloat(float64(f), 'f', -1, 32) }
