package css

import (
	"strconv"
	"strings"
)

// uaSrc 是浏览器自带样式表里预览用得到的那些（照 HTML 标准的 Rendering 一节，删掉了画不出来的）。
// 链接的颜色、代码的底色这些跟着主题，由调用方给，不在这里。
const uaSrc = `
html, body, div, p, h1, h2, h3, h4, h5, h6, ul, ol, dl, dt, dd, blockquote, pre, hr, figure, figcaption,
section, article, header, footer, nav, aside, main, address, details, summary, center, form, fieldset,
legend, hgroup, menu, dir, search, picture { display: block }
li { display: list-item }
table { display: table; border-collapse: separate; border-spacing: 2px }
caption { display: table-caption; text-align: center }
thead { display: table-header-group; vertical-align: middle }
tbody { display: table-row-group; vertical-align: middle }
tfoot { display: table-footer-group; vertical-align: middle }
tr { display: table-row; vertical-align: inherit }
td, th { display: table-cell; vertical-align: inherit; padding: 1px }
col { display: table-column }
colgroup { display: table-column-group }
head, script, style, template, title, meta, link, base, noscript, datalist, param, rp { display: none }
[hidden] { display: none }
img, video, canvas, svg, iframe, input, button, select, textarea, progress, meter { display: inline-block }
b, strong { font-weight: bolder }
i, em, cite, var, dfn, address { font-style: italic }
code, kbd, samp, tt, pre, listing, xmp, plaintext { font-family: monospace }
pre, listing, xmp, plaintext { white-space: pre; margin: 1em 0 }
small { font-size: smaller }
big { font-size: larger }
sub { vertical-align: sub; font-size: smaller }
sup { vertical-align: super; font-size: smaller }
u, ins, a[href] { text-decoration: underline }
s, strike, del { text-decoration: line-through }
abbr[title], acronym[title] { text-decoration: underline dotted }
mark { background-color: yellow; color: black }
center { text-align: center }
th { font-weight: bold; text-align: center }
h1 { font-size: 2em; margin: 0.67em 0; font-weight: bold }
h2 { font-size: 1.5em; margin: 0.83em 0; font-weight: bold }
h3 { font-size: 1.17em; margin: 1em 0; font-weight: bold }
h4 { font-size: 1em; margin: 1.33em 0; font-weight: bold }
h5 { font-size: 0.83em; margin: 1.67em 0; font-weight: bold }
h6 { font-size: 0.67em; margin: 2.33em 0; font-weight: bold }
p, dl, figure { margin: 1em 0 }
figure { margin: 1em 40px }
dd { margin-left: 40px }
ul, ol, menu, dir { margin: 1em 0; padding-left: 40px }
ul, menu, dir { list-style-type: disc }
ol { list-style-type: decimal }
ul ul, ol ul, ul ol, ol ol { margin-top: 0; margin-bottom: 0 }
ul ul, ol ul { list-style-type: circle }
ul ul ul, ul ol ul, ol ul ul, ol ol ul { list-style-type: square }
blockquote { margin: 1em 40px }
hr { border: 1px inset; margin: 0.5em auto; color: gray }
summary { display: list-item }
`

// UA 是浏览器自带的样式表，Compute 总是先用它。
var UA = ParseSheet(uaSrc)

// presentational 是元素上的表现属性折成的声明：align、valign、width / height、bgcolor、<font> 的 color / size / face、
// <table> 的 border / cellpadding / cellspacing、nowrap。它们排在 UA 后面、文档的 CSS 前面。
func presentational(e Element) []Decl {
	tag := strings.ToLower(e.Tag())
	h := hints{e: e}
	h.align(tag, strings.ToLower(h.attr("align")))
	switch tag {
	case "img", "table", "td", "th", "col", "colgroup", "video", "iframe", "canvas", "hr", "object", "embed", "svg":
		h.add("width", htmlLength(h.attr("width")))
		h.add("height", htmlLength(h.attr("height")))
	case "pre":
		h.add("width", htmlLength(h.attr("width")))
	case "font", "basefont":
		h.add("color", htmlColor(h.attr("color")))
		h.add("font-family", h.attr("face"))
		h.add("font-size", fontSizeAttr(h.attr("size")))
	}
	switch tag {
	case "body", "table", "tr", "td", "th", "thead", "tbody", "tfoot":
		h.add("background-color", htmlColor(h.attr("bgcolor")))
	}
	switch tag {
	case "td", "th", "tr", "thead", "tbody", "tfoot", "col", "colgroup":
		switch v := strings.ToLower(h.attr("valign")); v {
		case "top", "middle", "bottom", "baseline":
			h.add("vertical-align", v)
		}
	}
	switch tag {
	case "table":
		if n := tableBorder(e); n > 0 {
			h.add("border", strconv.Itoa(n)+"px outset gray")
		}
		h.add("border-spacing", pixels(h.attr("cellspacing")))
	case "td", "th":
		if t := enclosingTable(e); t != nil {
			if tableBorder(t) > 0 {
				h.add("border", "1px inset gray")
			}
			v, _ := t.Attr("cellpadding")
			h.add("padding", pixels(v))
		}
		if _, ok := e.Attr("nowrap"); ok {
			h.add("white-space", "nowrap")
		}
	}
	return h.decls
}

type hints struct {
	e     Element
	decls []Decl
}

// add 加一条；v 为空（没写、读不出）的不加。
func (h *hints) add(prop, v string) {
	if v != "" {
		h.decls = append(h.decls, Decl{Prop: prop, Value: v})
	}
}

func (h *hints) attr(name string) string {
	v, _ := h.e.Attr(name)
	return strings.TrimSpace(v)
}

// align 是 align=：文字的对齐、表格和 <hr> 自己靠哪边、图片浮动或者跟字怎么对齐。
func (h *hints) align(tag, align string) {
	switch tag {
	case "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "td", "th", "tr", "caption", "thead", "tbody", "tfoot",
		"section", "article", "header", "footer", "legend":
		switch align {
		case "left", "right", "center", "justify":
			h.add("text-align", align)
		case "middle":
			h.add("text-align", "center")
		}
	case "table", "hr":
		switch {
		case align == "center":
			h.add("margin-left", "auto")
			h.add("margin-right", "auto")
		case align != "left" && align != "right":
		case tag == "table":
			h.add("float", align)
		case align == "left":
			h.add("margin-left", "0")
			h.add("margin-right", "auto")
		default:
			h.add("margin-left", "auto")
			h.add("margin-right", "0")
		}
	case "img", "object", "iframe", "video":
		switch align {
		case "left", "right":
			h.add("float", align)
		case "top", "middle", "bottom":
			h.add("vertical-align", align)
		}
	}
}

// htmlColor 是 bgcolor= / color= 写的颜色，读不出的是空的。
func htmlColor(s string) string {
	if _, ok := ParseColor(s); !ok {
		return ""
	}
	return s
}

// htmlLength 读 width= / height=：数是 px，带 % 的是百分数；读不出的是空的。
func htmlLength(s string) string {
	if p, ok := strings.CutSuffix(s, "%"); ok {
		return htmlNumber(p, "%")
	}
	return pixels(strings.TrimSuffix(s, "px"))
}

// pixels 读一个非负的数，给 "Npx"；读不出的是空的。
func pixels(s string) string { return htmlNumber(s, "px") }

func htmlNumber(s, unit string) string {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 32)
	if err != nil || !(f >= 0 && f <= 100000) { // NaN 也不要
		return ""
	}
	return strconv.FormatFloat(f, 'f', -1, 32) + unit
}

// tableBorder 读 <table border>：没写是 0，只写 border（空值）、读不出的是 1。
func tableBorder(t Element) int {
	v, ok := t.Attr("border")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v), "px"))
	if err != nil || n < 0 {
		return 1
	}
	return min(n, 100)
}

// enclosingTable 是单元格所在的 <table>（往上最多找三层：tr、thead / tbody / tfoot、table）。
func enclosingTable(e Element) Element {
	p := e.Parent()
	for range 3 {
		if p == nil || strings.EqualFold(p.Tag(), "table") {
			return p
		}
		p = p.Parent()
	}
	return nil
}

// fontSizeAttr 把 <font size> 的 1–7（或 +n / -n，对着 3）换成字号关键字；读不出的是空的。
func fontSizeAttr(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil {
		return ""
	}
	if s[0] == '+' || s[0] == '-' {
		n += 3
	}
	keys := []string{"x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large"}
	return keys[min(max(n, 1), 7)-1]
}
