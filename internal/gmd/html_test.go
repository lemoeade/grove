package gmd

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/lemoeade/grove/internal/css"
)

// 元素记着自己在兄弟里排第几（css.Indexed）：:nth-child、:last-child 这类伪类不把兄弟一个个数过去。
// 原来每个元素数一遍，三万个 <p> 的 "p:nth-child(odd)" 要算二十秒，排在五万个以后的步数用完、算成不中。
func TestHTMLSiblingIndex(t *testing.T) {
	kids := parseHTML(`<div><p>a</p>字<span>b</span><p>c</p><style>x{}</style><b>d</b><p>e</p><span>f</span></div>`)[0].kids
	n := 0
	for _, h := range kids {
		if h.tag == "" {
			continue
		}
		n++
		for _, c := range []struct{ ofType, fromEnd bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
			want := 1
			for q := h; ; {
				if q = map[bool]*hnode{false: q.prev, true: q.next}[c.fromEnd]; q == nil {
					break
				}
				if !c.ofType || q.tag == h.tag {
					want++
				}
			}
			if got := h.SiblingIndex(c.ofType, c.fromEnd); got != want {
				t.Errorf("<%s>%s：SiblingIndex(%v, %v) = %d，要 %d", h.tag, h.kids[0].text, c.ofType, c.fromEnd, got, want)
			}
		}
	}
	if n != 6 {
		t.Fatalf("有 %d 个元素", n)
	}

	const many = 60001
	big := parseHTML("<div>" + strings.Repeat("<p>x</p>", many) + "</div>")[0].kids
	sheet := css.ParseSheet(`p:nth-child(odd) { color: red } p:last-child { margin-top: 1px } p:nth-last-of-type(2) { margin-left: 2px }
		p:nth-of-type(60000) { margin-right: 3px } p:first-child { margin-bottom: 4px }`)
	last, prev := css.Compute(sheet, big[many-1], "", nil, nil, 16), css.Compute(sheet, big[many-2], "", nil, nil, 16)
	if last.Get("color") != "red" || last.Get("margin-top") != "1px" || last.Get("margin-left") == "2px" || last.Get("margin-bottom") == "4px" {
		t.Errorf("第 %d 个 <p>：%v", many, last.Props())
	}
	if prev.Get("color") == "red" || prev.Get("margin-left") != "2px" || prev.Get("margin-right") != "3px" || prev.Get("margin-top") == "1px" {
		t.Errorf("第 %d 个 <p>：color=%q margin-left=%q margin-right=%q", many-1, prev.Get("color"), prev.Get("margin-left"), prev.Get("margin-right"))
	}
}

// parseHTML：不显示的元素（<style>、<script>、<template>……）整个跳过，连里面的字；
// 别的元素按顺序挂成树，兄弟元素之间（不算文字）用 prev / next 连着。
func TestParseHTMLTree(t *testing.T) {
	roots := parseHTML(`<div id="a">x<script>bad()</script><span>s</span><style>.x{}</style>t<b>b</b></div><template><p>no</p></template><p>tail</p>`)
	var tags []string
	for _, h := range roots {
		tags = append(tags, h.tag)
	}
	if !slices.Equal(tags, []string{"div", "p"}) {
		t.Fatalf("顶层 = %q", tags)
	}
	div := roots[0]
	var kids []string
	for _, k := range div.kids {
		if k.tag == "" {
			kids = append(kids, "#"+k.text)
		} else {
			kids = append(kids, k.tag)
		}
		if k.parent != div {
			t.Errorf("%q 的 parent 不是 div", k.tag)
		}
	}
	if !slices.Equal(kids, []string{"#x", "span", "#t", "b"}) {
		t.Errorf("div 的孩子 = %q", kids)
	}
	span, b := div.kids[1], div.kids[3]
	if span.prev != nil || span.next != b || b.prev != span || b.next != nil {
		t.Error("兄弟元素没连对（跳过的 <script> / <style> 不算）")
	}
	if roots[1].prev != div || div.next != roots[1] {
		t.Error("顶层的 div 和 p 没连上（<template> 跳过）")
	}
	if div.attr("id") != "a" || div.attr("missing") != "" {
		t.Errorf("attr：%q", div.attr("id"))
	}
	if got := parseHTML(""); len(got) != 0 {
		t.Errorf("空的 = %v", got)
	}
}

// layoutHTML 给每个元素算样式，content 不是 none 的 ::before / ::after 当成第一个、最后一个孩子插进去；
// 文字节点用父元素的样式。
func TestLayoutHTMLPseudo(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th.FontSize = 16
	sheet := `.q::before{content:"«"} .q::after{content:"»" attr(data-x)} .e::before{content:""} .n::before{content:none}`
	hs := st.layoutHTML(`<span class="q" data-x="!">mid</span><span class="e">e</span><span class="n">n</span>`, css.ParseSheet(sheet))
	q := hs.body.kids[0]
	var parts []string
	for _, k := range q.kids {
		switch {
		case k.tag == "":
			parts = append(parts, k.text)
		case len(k.kids) > 0:
			parts = append(parts, k.tag+"="+k.kids[0].text)
		default:
			parts = append(parts, k.tag)
		}
	}
	if !slices.Equal(parts, []string{"::before=«", "mid", "::after=»!"}) {
		t.Errorf(".q 的孩子 = %q", parts)
	}
	if e := hs.body.kids[1]; len(e.kids) != 2 || e.kids[0].tag != "::before" || len(e.kids[0].kids) != 0 {
		t.Errorf(`content:"" 该有一个空的 ::before：%d 个孩子`, len(e.kids))
	}
	if n := hs.body.kids[2]; len(n.kids) != 1 {
		t.Errorf("content:none 不该有 ::before：%d 个孩子", len(n.kids))
	}
	if txt := q.kids[1]; txt.st != q.st {
		t.Error("文字节点该用父元素的样式")
	}
}

// 片段外面没有 <html> / <body>，作者给 :root、html、body 写的照样传下去（--变量、字色、字体）；
// 作者没写字色的元素还是主题的字色（rootC 靠它认）。
func TestLayoutHTMLRootRules(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th.FontSize = 16
	sheet := `:root { --accent: #ff0000 } html { font-family: serif } body { letter-spacing: 2px } .a { color: var(--accent) }`
	hs := st.layoutHTML(`<span class="a">a</span><span class="b">b</span>`, css.ParseSheet(sheet))
	a, b := hs.body.kids[0], hs.body.kids[1]
	if got := a.get("color"); got != "#ff0000" {
		t.Errorf(":root 的 --accent 没传下来：color = %q", got)
	}
	if got := b.get("font-family"); got != "serif" {
		t.Errorf("html 的 font-family 没传下来：%q", got)
	}
	if got := b.get("letter-spacing"); got != "2px" {
		t.Errorf("body 的 letter-spacing 没传下来：%q", got)
	}
	if b.get("color") != hs.root.Get("color") {
		t.Errorf("没写字色的该是主题的：%q，根 %q", b.get("color"), hs.root.Get("color"))
	}
}

// 最外层的元素是造出来的 <body> 的孩子：选择器里写着 body、html 的（body > p、html p）对它们和它们里面的照常中，
// :root 只是造出来的 <html>，不是每个最外层的元素（原来它们没有父元素：:root 的 padding、background 落到每个
// 最外层的元素上，带 body、html 的后代选择器哪个元素都不中）。
func TestLayoutHTMLTopLevelParent(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th.FontSize = 16
	sheet := `:root { padding-left: 40px; font-size: 150% } body > p { color: #ff0000 } body span { margin-top: 7px }
		html div > span { margin-left: 3px } :root > body > div { margin-right: 5px } body > span { color: #00ff00 }`
	hs := st.layoutHTML(`<p>甲</p><div><span>乙</span></div>`, css.ParseSheet(sheet))
	p, div := hs.body.kids[0], hs.body.kids[1]
	span := div.kids[0]
	if got := p.get("padding-left"); got == "40px" {
		t.Errorf(":root 的 padding-left 落到了最外层的 <p> 上：%q", got)
	}
	if got := p.get("font-size"); got != "24px" {
		t.Errorf(":root 的 font-size: 150%% 该只算一次：<p> 是 %q", got)
	}
	if got := p.get("color"); got != "#ff0000" {
		t.Errorf("body > p 没中最外层的 <p>：color = %q", got)
	}
	if got := div.get("margin-right"); got != "5px" {
		t.Errorf(":root > body > div 没中：margin-right = %q", got)
	}
	if span.get("margin-top") != "7px" || span.get("margin-left") != "3px" {
		t.Errorf("body span、html div > span 没中里面的 <span>：margin-top = %q，margin-left = %q", span.get("margin-top"), span.get("margin-left"))
	}
	if got := span.get("color"); got == "#00ff00" {
		t.Errorf("body > span 中了不是 body 孩子的 <span>：color = %q", got)
	}
}

// overflow 不是 visible 的盒子自己开一个块格式上下文：里面第一个孩子的上外边距不穿出去，留在盒子里（盒子的底色盖住它）。
// overflow 在 css 里总是展开成 overflow-x / overflow-y，两个都得看。
func TestHTMLOverflowFlowRoot(t *testing.T) {
	const bg = "#30a050"
	probe := func(overflow string) (r, g, b uint8) {
		src := `<div style="background:` + bg + `;` + overflow + `"><p style="margin:40px 0 0 0">Inner text</p></div>`
		tt := show(t, src, nil, testW, 300, false)
		rc := find(t, tt, "Inner text")
		return at(tt, rc.X+4, rc.Y-20) // 字上面 20 点：外边距里
	}
	green := func(r, g, b uint8) bool { return g > 140 && r < 90 && b < 120 }
	for _, o := range []string{"overflow:hidden", "overflow:auto", "overflow-y:scroll", "overflow:visible hidden"} {
		if r, g, b := probe(o); !green(r, g, b) {
			t.Errorf("%s：字上面的外边距该在盒子里（底色 %s），得到 %d %d %d", o, bg, r, g, b)
		}
	}
	// 对照：visible 时外边距穿出盒子，字上面不是盒子的底色；clip 只裁、不开块格式上下文（和浏览器一样）
	for _, o := range []string{"overflow:visible", "overflow:clip"} {
		if r, g, b := probe(o); green(r, g, b) {
			t.Errorf("%s 的外边距不该留在盒子里：%d %d %d", o, r, g, b)
		}
	}
}

// overflow-y:hidden（或 overflow 两个值里的任一个不是 visible）也裁掉伸出盒子的孩子。
func TestHTMLOverflowClip(t *testing.T) {
	probe := func(overflow string) (r, g, b uint8, y float32) {
		src := `<div style="height:20px;` + overflow + `"><div style="height:80px;background:#d03030"></div></div>` +
			"\n\n<p>After</p>"
		tt := show(t, src, nil, testW, 300, false)
		after := find(t, tt, "After")
		r, g, b = at(tt, after.X+2, after.Y-6) // “After”上面一点：孩子伸出来的那截在这里
		return r, g, b, after.Y
	}
	red := func(r, g, b uint8) bool { return r > 180 && g < 90 && b < 90 }
	for _, o := range []string{"overflow:hidden", "overflow-y:hidden", "overflow:visible hidden", "overflow-x:clip"} {
		if r, g, b, _ := probe(o); red(r, g, b) {
			t.Errorf("%s：伸出盒子的孩子没裁掉（%d %d %d）", o, r, g, b)
		}
	}
	if r, g, b, _ := probe("overflow:visible"); !red(r, g, b) {
		t.Errorf("对照：overflow:visible 时孩子该伸出来（%d %d %d）", r, g, b)
	}
}

// grid：grid-column: span 2 占两格，1 / -1 占满一行，后面的照顺序接着填。
func TestHTMLGridPlacement(t *testing.T) {
	src := `<div style="display:grid;grid-template-columns:1fr 1fr 1fr;gap:0">` +
		`<div style="grid-column:span 2">Wide</div><div>C3</div>` +
		`<div style="grid-column:1 / -1">Full</div>` +
		`<div>D1</div><div style="grid-column:3">D3</div></div>`
	tt := show(t, src, nil, testW, 400, false)
	wide, c3, full := find(t, tt, "Wide"), find(t, tt, "C3"), find(t, tt, "Full")
	d1, d3 := find(t, tt, "D1"), find(t, tt, "D3")
	col := float32(testW-48) / 3
	if abs(wide.Y-c3.Y) > 1 || abs(c3.X-wide.X-2*col) > 2 {
		t.Errorf("span 2 后面的那格该在第三列：Wide %v，C3 %v（列宽 %v）", wide, c3, col)
	}
	if full.Y <= wide.Y || abs(full.X-wide.X) > 1 {
		t.Errorf("1 / -1 该另起一行从第一列开始：%v", full)
	}
	if d1.Y <= full.Y || abs(d1.Y-d3.Y) > 1 || abs(d3.X-d1.X-2*col) > 2 {
		t.Errorf("grid-column:3 该跳过第二列：D1 %v，D3 %v", d1, d3)
	}
}

// flex：justify-content 的几种分法、flex-direction:column、flex-grow 分剩下的地方。
func TestHTMLFlex(t *testing.T) {
	const w = float32(900 - 48) // 内容宽：两边各 24 的内边距
	row := func(style string) (a, b wui.Rect) {
		src := `<div style="display:flex;` + style + `"><span>Aaa</span><span>Bbb</span></div>`
		tt := show(t, src, nil, testW, 200, false)
		return find(t, tt, "Aaa"), find(t, tt, "Bbb")
	}
	a, b := row("justify-content:space-between")
	if abs(a.X-24) > 1 || abs(b.X+b.W-(24+w)) > 1 {
		t.Errorf("space-between：一头一尾 %v %v", a, b)
	}
	a, b = row("justify-content:flex-end")
	if abs(b.X+b.W-(24+w)) > 1 || abs(b.X-(a.X+a.W)) > 1 {
		t.Errorf("flex-end：挨着靠右 %v %v", a, b)
	}
	a, b = row("justify-content:center")
	if mid := (a.X + b.X + b.W) / 2; abs(mid-(24+w/2)) > 1 {
		t.Errorf("center：中点 %v，要 %v", mid, 24+w/2)
	}
	a, b = row("flex-direction:column")
	if abs(a.X-b.X) > 1 || b.Y <= a.Y {
		t.Errorf("column：上下排 %v %v", a, b)
	}
	// flex-grow：1 : 3 分剩下的；两个底色块的宽按比例
	src := `<div style="display:flex"><div style="flex-grow:1;height:10px;background:#f00"></div>` +
		`<div style="flex-grow:3;height:10px;background:#00f"></div></div>`
	tt := show(t, src, nil, testW, 200, false)
	split := float32(-1)
	for x := float32(24); x < 24+w; x++ {
		if r, _, bl := at(tt, x, 21); bl > 200 && r < 50 {
			split = x
			break
		}
	}
	if want := 24 + w/4; abs(split-want) > 2 {
		t.Errorf("flex-grow 1:3：蓝块从 %v 起，要 %v", split, want)
	}
}

// 列表记号：ol 的 start、li 的 value、各种 list-style-type；引号里的字符串照原样（不改大小写）。
func TestHTMLListMarkers(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"decimal start", `<ol start="9"><li>a</li><li>b</li></ol>`, []string{"9.", "10."}},
		{"value 改号，后面接着数", `<ol><li>a</li><li value="7">b</li><li>c</li></ol>`, []string{"1.", "7.", "3."}},
		{"不是列表项的兄弟不算", `<ol start="5"><li>a</li><p>y</p><li>b</li><p>y</p><li value="9">c</li></ol>`, []string{"5.", "6.", "9."}},
		{"lower-roman", `<ol style="list-style-type:lower-roman" start="3"><li>a</li><li>b</li></ol>`, []string{"iii.", "iv."}},
		{"upper-roman", `<ol style="list-style-type:upper-roman" start="49"><li>a</li></ol>`, []string{"XLIX."}},
		{"upper-alpha", `<ol style="list-style-type:upper-alpha"><li>a</li><li>b</li></ol>`, []string{"A.", "B."}},
		// 字母数到 z 以后接 aa、ab……（和浏览器一样），0 和负数没有字母，照十进制
		{"lower-alpha 过了 z", `<ol style="list-style-type:lower-alpha" start="26"><li>a</li><li>b</li></ol>`, []string{"z.", "aa."}},
		{"lower-alpha 两位", `<ol style="list-style-type:lower-alpha" start="52"><li>a</li><li>b</li><li>c</li></ol>`, []string{"az.", "ba.", "bb."}},
		{"upper-alpha 三位", `<ol style="list-style-type:upper-alpha" start="703"><li>a</li></ol>`, []string{"AAA."}},
		{"lower-alpha 0", `<ol style="list-style-type:lower-alpha" start="0"><li>a</li></ol>`, []string{"0."}},
		{"lower-alpha 负数", `<ol style="list-style-type:lower-alpha" start="-2"><li>a</li></ol>`, []string{"-2."}},
		{"字符串", `<ul style="list-style-type:'Ab '"><li>a</li></ul>`, []string{"Ab "}},
		{"字符串里的转义（转义后的一个空格是它的结尾）", `<ul style='list-style-type:"\2192  "'><li>a</li></ul>`, []string{"→ "}},
		{"ul 的 disc", `<ul><li>a</li></ul>`, []string{"•"}},
		{"square", `<ul style="list-style-type:square"><li>a</li></ul>`, []string{"▪"}},
	}
	for _, c := range cases {
		tt := show(t, c.src, nil, testW, 300, false)
		for _, m := range c.want {
			if !tt.HasText(m) {
				t.Errorf("%s：没有记号 %q；texts=%q", c.name, m, tt.Texts())
			}
		}
	}
	// none：一个记号也没有
	tt := show(t, `<ul style="list-style:none"><li>only</li></ul>`, nil, testW, 300, false)
	for _, s := range tt.Texts() {
		if strings.ContainsAny(s, "•◦▪") {
			t.Errorf("list-style:none 还有记号：%q", tt.Texts())
		}
	}
}

// <img> 的宽高写百分数：对着容器算。以前在建界面时把百分数按 0 算，图成了 0×0、看不见；
// vw / vh（预览没有视口）和 auto 当没写，照原大小。
func TestHTMLImgPercentSize(t *testing.T) {
	pic := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range pic.Pix {
		pic.Pix[i] = 0xff
	}
	bmp := wui.NewBitmap(pic)
	o := &Options{Image: func(string) (wui.ImageSource, float32, float32, error, bool) { return picture(bmp) }}
	const content = float32(900 - 48) // 内容宽：两边各 24 的内边距
	cases := []struct {
		name, img string
		w, h      float32
	}{
		{"style 里的 width:100%", `<img alt="pic" src="a.png" style="width:100%">`, content, content / 2},
		{"width 属性 100%", `<img alt="pic" src="a.png" width="100%">`, content, content / 2},
		{"width:50%", `<img alt="pic" src="a.png" style="width:50%">`, content / 2, content / 4},
		{"width:50% 加 px 的高", `<img alt="pic" src="a.png" style="width:50%;height:30px">`, content / 2, 30},
		{"height:50%（容器的高没定）照原大小", `<img alt="pic" src="a.png" style="height:50%">`, 40, 20},
		{"height:50%，父元素高 100px", `<div style="height:100px"><img alt="pic" src="a.png" style="height:50%"></div>`, 100, 50},
		{"width:50vw 当没写", `<img alt="pic" src="a.png" style="width:50vw">`, 40, 20},
		{"width:auto 当没写", `<img alt="pic" src="a.png" style="width:auto">`, 40, 20},
		{"对照：px 的高", `<img alt="pic" src="a.png" style="height:50px">`, 100, 50},
		{"对照：px 的宽", `<img alt="pic" src="a.png" style="width:100px">`, 100, 50},
		{"对照：两边都是 px 可以不成比例", `<img alt="pic" src="a.png" style="width:100px;height:10px">`, 100, 10},
		{"对照：属性里的数", `<img alt="pic" src="a.png" width="60">`, 60, 30},
	}
	for _, c := range cases {
		// 外面包一个带 style 的 div：整块走 HTMLView
		tt := show(t, `<div style="padding:0">`+c.img+`</div>`, o, testW, 900, false)
		a, ok := tt.AccessByRole(wui.RoleImage, "pic")
		if !ok {
			t.Errorf("%s：界面上没有这张图", c.name)
			continue
		}
		if abs(a.Bounds.W-c.w) > 1 || abs(a.Bounds.H-c.h) > 1 {
			t.Errorf("%s：图是 %v×%v，要 %v×%v", c.name, a.Bounds.W, a.Bounds.H, c.w, c.h)
		}
	}
}

// PoC：grid-column: 32767 / span 32767、超大行列叠加、以及 <td>/<caption> 上写 grid-column 绕开表格上限
// 以前会撑出 4.29 GB OOM，现在全部受 gridLine 夹紧、gridTooLarge 上限和 pkTableCell 隔离保护。
func TestHTMLGridOOMPrevention(t *testing.T) {
	checkLine := func(decl, axis string, wantStart, wantSpan int) {
		t.Helper()
		st := css.Compute(nil, &hnode{tag: "div"}, "", css.ParseDecls(decl), nil, 16)
		s, sp := gridLine(st, axis)
		if s != wantStart || sp != wantSpan {
			t.Errorf("gridLine(%q, %q) = (%d, %d)，要 (%d, %d)", decl, axis, s, sp, wantStart, wantSpan)
		}
	}
	checkLine("grid-column: 32767 / span 32767", "column", css.MaxTracks, 1)
	checkLine("grid-column: 1 / span 32767", "column", 1, css.MaxTracks)
	checkLine("grid-row: 500 / 99999", "row", 500, css.MaxTracks-500+1)
	checkLine("grid-column: 1 / -1", "column", 1, -1)
	checkLine("grid-column: 1 / -999", "column", 1, -1)
	checkLine("grid-column: span -5", "column", 0, 0)
	checkLine("grid-column: -10 / 5", "column", 0, 0)

	// 1. 单个子项写 32767 / span 32767：夹紧且不 OOM
	src1 := `<div style="display:grid"><div style="grid-column:32767 / span 32767;grid-row:32767 / span 32767">SafeGrid</div></div>`
	tt1 := show(t, src1, nil, testW, 300, false)
	if !tt1.HasText("SafeGrid") {
		t.Errorf("SafeGrid 未渲染：%q", tt1.Texts())
	}

	// 2. 总格数超过 maxTableCells（1000 列 × >1049 行）：退化成普通 Column 不 OOM
	var big strings.Builder
	big.WriteString(`<div style="display:grid;grid-template-columns:repeat(1000, 1px)">`)
	big.WriteString(`<div style="grid-column:1000">Edge</div>`)
	for range 1200 {
		big.WriteString(`<div style="grid-column:1">r</div>`)
	}
	big.WriteString(`</div>`)
	tt2 := show(t, big.String(), nil, testW, 300, false)
	if !tt2.HasText("Edge") {
		t.Errorf("退化后的 grid 应照常显示内容：%q", tt2.Texts()[:min(5, len(tt2.Texts()))])
	}

	// 3. <table> 里的 <td> / <caption> 写了 grid-column / grid-row：由 pkTableCell 忽略，不绕开 planTable 上限
	src3 := `<table><caption style="grid-column:32767 / span 32767;grid-row:32767">Cap</caption>` +
		`<tr><td style="grid-column:32767 / span 32767;grid-row:32767 / span 32767">Cell</td></tr></table>`
	tt3 := show(t, src3, nil, testW, 300, false)
	if !tt3.HasText("Cap") || !tt3.HasText("Cell") {
		t.Errorf("表格单元格被 CSS grid 属性破坏：%q", tt3.Texts())
	}
}

// 套得比 maxHTMLDepth 深的不要，画起来不爆栈。
func TestHTMLDeepNesting(t *testing.T) {
	depth := 0
	for cur := parseHTML(strings.Repeat("<div>", 300) + "inner" + strings.Repeat("</div>", 300)); len(cur) > 0; cur = cur[0].kids {
		depth++
	}
	if depth != maxHTMLDepth {
		t.Errorf("解析了 %d 层，要 %d", depth, maxHTMLDepth)
	}
	tt := show(t, `<div style="padding:2px">top`+strings.Repeat("<span>", 200)+"leaf"+strings.Repeat("</span>", 200)+`</div>`, nil, testW, 200, false)
	if !tt.HasText("top") {
		t.Errorf("没画出来：%q", tt.Texts())
	}
}

// num() 与图片/盒子尺寸拒绝 NaN / Inf / 负数，不向布局引擎传入非法维度。
func TestHTMLNaNAndNegativeDims(t *testing.T) {
	for _, bad := range []string{"NaN", "Inf", "-Inf", "+Inf"} {
		if v, ok := num(bad); ok {
			t.Errorf("num(%q) = %v, true，应拒绝", bad, v)
		}
	}
	pic := image.NewRGBA(image.Rect(0, 0, 40, 20))
	bmp := wui.NewBitmap(pic)
	o := &Options{Image: func(string) (wui.ImageSource, float32, float32, error, bool) { return picture(bmp) }}
	src := `<div style="width:-20px;height:NaNpx;border-width:-5px">` +
		`<img alt="bad1" src="a.png" width="-50" height="NaN">` +
		`<img alt="bad2" src="a.png" style="height:1e38px">` +
		`</div>`
	tt := show(t, src, o, testW, 300, false)
	if a, ok := tt.AccessByRole(wui.RoleImage, "bad1"); !ok || abs(a.Bounds.W-40) > 1 || abs(a.Bounds.H-20) > 1 {
		t.Errorf("负数/NaN 尺寸的图片应退回原大小 40×20：ok=%v bounds=%+v", ok, a.Bounds)
	}
}

// 注释/属性里的 <style> 不应被提取；unescapeCSS 剥离 NUL；表头与 rowspan/colspan 不重叠。
func TestHTMLStyleCommentsUnescapeAndTableOverlap(t *testing.T) {
	if got := styles(`<!-- <style>.a{color:red}</style> --><p>hi</p>`); len(got) != 0 {
		t.Errorf("注释里的 <style> 不应提取：%q", got)
	}
	if got := styles(`<div title="<style>.a{color:red}</style>"></div>`); len(got) != 0 {
		t.Errorf("属性里的 <style> 不应提取：%q", got)
	}
	if got := styles(`<style>/* <!-- */ .a{color:red}</style>`); len(got) != 1 || !strings.Contains(got[0], ".a{color:red}") {
		t.Errorf("真实 <style> 含 <!-- 注释应保留：%q", got)
	}
	if got := unescapeCSS(`\0 a\000000b` + "\x00c"); got != "abc" || strings.ContainsRune(got, 0) {
		t.Errorf("unescapeCSS 应剥离 NUL：得到 %q", got)
	}

	// placeTable：第 0 行第 1 列 rowspan=2，第 1 行 colspan=2 必须跳到第 2 列，不能压在第 1 列上
	p := placeTable(tableOf(t, `<table><tr><td>A</td><td rowspan="2">B</td><td>C</td></tr><tr><td colspan="2">D</td></tr></table>`))
	if len(p.cells) != 4 {
		t.Fatalf("cells = %d", len(p.cells))
	}
	d := p.cells[3]
	if d.row != 1 || d.col != 2 || d.cols != 2 {
		t.Errorf("D 应避开第 1 列排到 (row=1, col=2, cols=2)，实际 %+v", d)
	}

	// rowspan="-1" 和浏览器一样按 1 算（解析非负整数失败取默认），不是夹成 0 跨到最后一行：下一行的 Y 留在第 1 列
	p = planOf(t, `<table><tr><td rowspan="-1">X</td><td>A</td></tr><tr><td>Y</td><td>B</td></tr><tr><td>Z</td></tr></table>`)
	if x := p.cells[0]; x.span != 1 {
		t.Errorf("rowspan=-1 应按 1 行算，实际 span=%d", x.span)
	}
	if y := p.cells[2]; y.row != 1 || y.col != 0 {
		t.Errorf("Y 应排在 (row=1, col=0)，实际 %+v", y)
	}
}

func assertFinite32(t *testing.T, name string, v float32) {
	t.Helper()
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		t.Errorf("%s 非有限数：%v", name, v)
	}
}

func assertFiniteRect(t *testing.T, name string, rc wui.Rect) {
	t.Helper()
	assertFinite32(t, name+".X", rc.X)
	assertFinite32(t, name+".Y", rc.Y)
	assertFinite32(t, name+".W", rc.W)
	assertFinite32(t, name+".H", rc.H)
}

// 极端 CSS 长度（1e38px / 1e38em / 3e38px / NaN / ±Inf）在 px、borderW、offsets、tracks、lineHeight、shadow、
// flex-basis 与 inline-block object 里全部夹紧，绝不产生 NaN 或 ±Inf 注入布局引擎。
func TestHTMLExtremeDimsClamped(t *testing.T) {
	nan := float32(math.NaN())
	pinf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	if clampDim(nan) != 0 || clampDim(pinf) != maxLayoutDim || clampDim(ninf) != -maxLayoutDim ||
		clampDim(1e38) != maxLayoutDim || clampDim(-1e38) != -maxLayoutDim || clampDim(-12) != -12 {
		t.Errorf("clampDim 行为不对")
	}
	if clampPosDim(nan) != 0 || clampPosDim(pinf) != maxLayoutDim || clampPosDim(ninf) != 0 ||
		clampPosDim(-5) != 0 || clampPosDim(1e38) != maxLayoutDim || clampPosDim(42) != 42 {
		t.Errorf("clampPosDim 行为不对")
	}

	st := newState()
	st.o = &Options{}
	st.th.FontSize = 16
	r := st.newHTML(nil, nil)

	// r.px / r.borderWidth
	sBox := styleOf("padding:1e38px;margin-left:-1e38em;border:1e38px solid red")
	if v := r.px(sBox, "padding-top"); v != maxLayoutDim {
		t.Errorf("px(padding-top) = %v，期望 %v", v, float32(maxLayoutDim))
	}
	if v := r.px(sBox, "margin-left"); v != -maxLayoutDim {
		t.Errorf("px(margin-left) = %v，期望 %v", v, float32(-maxLayoutDim))
	}
	if v := r.borderWidth(sBox, "top"); v != maxLayoutDim {
		t.Errorf("borderWidth(top) = %v，期望 %v", v, float32(maxLayoutDim))
	}

	// r.tracks
	ts, ok := css.ParseTracks("1e38em minmax(1e38em, 1e38fr) 1e38%")
	if !ok || len(ts) != 3 {
		t.Fatalf("ParseTracks 失败：ok=%v ts=%+v", ok, ts)
	}
	gotTracks := r.tracks(ts, 16)
	wantTracks := []style.Track{
		style.Fixed(maxLayoutDim),
		style.Fr(maxLayoutDim).Min(maxLayoutDim),
		style.Fr(maxLayoutDim),
	}
	if !slices.Equal(gotTracks, wantTracks) {
		t.Errorf("tracks 夹紧结果不对：got=%+v want=%+v", gotTracks, wantTracks)
	}

	// r.lineHeight
	for _, decl := range []string{"line-height:1e38", "line-height:1e38em", "line-height:1e38%", "line-height:-5"} {
		lh := r.lineHeight(styleOf(decl))
		assertFinite32(t, decl, lh)
		if lh < 0 || lh*16 > maxLayoutDim+1 {
			t.Errorf("%s 算出非法行高倍数：%v", decl, lh)
		}
	}

	// r.shadow
	sh, ok := r.shadow(styleOf("box-shadow: 1e38em -1e38em 1e38em -1e38em red"))
	if !ok || sh.X != maxLayoutDim || sh.Y != -maxLayoutDim || sh.Blur != maxLayoutDim || sh.Spread != -maxLayoutDim {
		t.Errorf("shadow 夹紧结果不对：ok=%v %+v", ok, sh)
	}

	// inliner.object：经典 NaN 注入（height:3e38px + padding-top:1e38px -> +Inf，vertical-align:middle -> +Inf - +Inf = NaN）
	ibSrc := `<p><span style="display:inline-block;width:1e38px;height:3e38px;padding-top:1e38px;margin-left:1e38px;margin-right:1e38px;border:1e38px solid red;vertical-align:middle"></span>after</p>`
	r.hs = st.layoutHTML(ibSrc, nil)
	ps := r.pieces(r.hs.body.kids[0].kids)
	if len(ps) == 0 || ps[0].obj == nil {
		t.Fatalf("inline-block 未生成对象：%#v", ps)
	}
	sp := ps[0].obj
	assertFinite32(t, "ObjectWidth", sp.w)
	assertFinite32(t, "ObjectHeight", sp.h)
	assertFinite32(t, "ObjectDescent", sp.depth)
	if sp.w <= 0 || sp.w > maxLayoutDim || sp.h < 0 || sp.h > maxLayoutDim || sp.depth < 0 || sp.depth > maxLayoutDim {
		t.Errorf("inline-block 对象尺寸越界：w=%v h=%v d=%v", sp.w, sp.h, sp.depth)
	}

	// 端到端渲染所有极端 CSS，确保布局结果不含 NaN / ±Inf 且不崩溃。
	cases := []struct {
		name, html, probe string
	}{
		{
			"inline-block NaN",
			`<p><span style="display:inline-block;width:1e38px;height:3e38px;padding-top:1e38px;vertical-align:middle"></span>IBTail</p>`,
			"IBTail",
		},
		{
			"offsets 1e38em",
			`<div style="position:relative;height:40px"><div style="position:absolute;top:1e38em;left:-1e38em;right:1e38%;bottom:-1e38%">OffAbs</div><span>OffKeep</span></div>`,
			"OffKeep",
		},
		{
			"flex-basis 1e38em",
			`<div style="display:flex"><div style="flex-basis:1e38em;flex-grow:1e38;flex-shrink:1e38">FlexA</div><div style="flex-basis:1e38%">FlexB</div></div>`,
			"FlexA",
		},
		{
			"grid-template-columns 1e38em",
			`<div style="display:grid;grid-template-columns:1e38em minmax(1e38em, 1e38fr)"><div>GridA</div><div>GridB</div></div>`,
			"GridA",
		},
		{
			"line-height 1e38",
			`<div style="line-height:1e38">LHUnitless</div><div style="line-height:1e38em">LHEm</div>`,
			"LHUnitless",
		},
		{
			"padding+border+shadow 1e38px",
			`<div style="padding:1e38px;border:1e38px solid red;box-shadow:1e38em 1e38em 1e38em 1e38em red;border-radius:1e38em">BigBox</div>`,
			"BigBox",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var probes []wui.Element
			o := &Options{Block: func(d *parser.Document, i int) bool {
				probes = append(probes, wui.Box().Style(fillParent))
				return false
			}}
			tt := show(t, tc.html+"\n\nTail\n", o, testW, 300, false)
			if len(probes) < 2 {
				t.Fatalf("%s 未捕获块布局边界：got %d", tc.name, len(probes))
			}
			for k, p := range probes {
				assertFiniteRect(t, fmt.Sprintf("%s[%d]", tc.name, k), p.Bounds())
			}
			if rc, ok := tt.Find(tc.probe); ok {
				assertFiniteRect(t, tc.name+".probe", rc)
			}
		})
	}
}

// 跳过危险或无法渲染的媒体嵌入标签（iframe/object/embed/video/audio），并保留 <picture> 内的 <source> 子元素。
func TestHTMLSkipMediaTagsAndPreservePictureSource(t *testing.T) {
	src := `<div>ok<iframe src="x">if</iframe><object>obj</object><embed src="e"><video><source src="v.mp4">vid</video><audio>aud</audio><source src="stray.png"></div>` +
		`<picture><source media="(prefers-color-scheme: dark)" srcset="d.png"><img src="l.png" alt="pic"></picture>`
	roots := parseHTML(src)
	if len(roots) != 2 || roots[0].tag != "div" || roots[1].tag != "picture" {
		t.Fatalf("顶层节点异常：%d", len(roots))
	}
	if len(roots[0].kids) != 1 || roots[0].kids[0].text != "ok" {
		t.Errorf("div 内应跳过所有媒体嵌入标签与游离 <source>：kids=%d", len(roots[0].kids))
	}
	pic := roots[1]
	var picTags []string
	for _, k := range pic.kids {
		picTags = append(picTags, k.tag)
	}
	if !slices.Equal(picTags, []string{"source", "img"}) {
		t.Errorf("<picture> 内应保留 <source> 与 <img>：%q", picTags)
	}
}

// <details>/<summary> 原生折叠渲染：支持默认折叠、open 属性、点击展开/收起、RoleGroup 标签、默认与自定义 Strings.Details，以及作者 CSS 覆盖。
func TestHTMLDetailsCollapsible(t *testing.T) {
	src := `<details><summary>展开详情</summary><p>隐藏正文内容</p></details>` +
		"\n\n" +
		`<details open><summary>默认已展开</summary><p>可见正文内容</p></details>` +
		"\n\n" +
		`<details><p>无标题正文</p></details>`
	tt := show(t, src, nil, testW, 500, false)

	// 1. 默认关闭的 <details>：带 RoleGroup 与 Label，点击前正文不显示，点击后展开，再点收起
	if _, ok := tt.AccessByRole(wui.RoleGroup, "展开详情"); !ok {
		t.Fatal("未找到 <details> 的 RoleGroup 标签")
	}
	if tt.HasText("隐藏正文内容") {
		t.Fatal("关闭状态的 <details> 不应提前显示正文")
	}
	if err := tt.Click("展开详情"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("隐藏正文内容") {
		t.Fatalf("点击 <summary> 后正文未展开：%q", tt.Texts())
	}
	// 外框和标题栏的标签一样，展开后外框的中间是正文：照标题栏的位置点
	trigger, ok := tt.AccessByRole(wui.RoleDisclosure, "展开详情")
	if !ok {
		t.Fatal("<summary> 该是能展开收起的")
	}
	tt.ClickAt(trigger.Bounds.Center())
	tt.Frame()
	if tt.HasText("隐藏正文内容") {
		t.Fatal("再次点击 <summary> 后正文未收起")
	}

	// 2. 带 open 属性的默认展开
	if !tt.HasText("可见正文内容") {
		t.Fatalf("<details open> 应默认展开：%q", tt.Texts())
	}

	// 3. 无 <summary> 时回退到英文 "Details"，且可通过 Strings.Details 覆盖
	if !tt.HasText("Details") {
		t.Fatalf("缺少 <summary> 时应回退到 \"Details\"：%q", tt.Texts())
	}
	customTT := show(t, `<details><p>body</p></details>`, &Options{Strings: Strings{Details: "More info"}}, testW, 200, false)
	if !customTT.HasText("More info") {
		t.Fatalf("Strings.Details 未生效：%q", customTT.Texts())
	}

	// 4. 作者 CSS（底色与边框）优先生效
	styledTT := show(t, `<details open style="background:#ffe0e0;border:2px solid #cc0000"><summary>红卡片</summary><p>红底内容</p></details>`, nil, testW, 300, false)
	rc := find(t, styledTT, "红底内容")
	if r, g, b := at(styledTT, rc.X-6, rc.Y+4); !(r > 230 && g < 235 && b < 235) {
		t.Errorf("作者给 <details> 的底色未生效：%d %d %d", r, g, b)
	}
}

// <picture> 根据明暗主题选择 <source media> 与 srcset，切换主题即时刷新；无匹配回退 <img>，单独 <img> 也支持 srcset 回退。
func TestHTMLPictureDarkLightAndSrcset(t *testing.T) {
	pic := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for i := range pic.Pix {
		pic.Pix[i] = 0xc0
	}
	bmp := wui.NewBitmap(pic)

	// 1. 作为普通 Markdown 段落（由 htmlImagesOnly 原生路由至 htmlBlock），并在浅色/深色间切换
	src := "<picture>\n" +
		"  <source media=\"(prefers-color-scheme: dark)\" srcset=\"dark.png 1x, dark@2x.png 2x\">\n" +
		"  <source media=\"(prefers-color-scheme: light)\" srcset=\"light.png 1x\">\n" +
		"  <img src=\"fallback.png\" alt=\"主题图\" width=\"80\" height=\"40\">\n" +
		"</picture>\n"
	var requested []string
	o := &Options{Image: func(u string) (wui.ImageSource, float32, float32, error, bool) {
		requested = append(requested, u)
		return picture(bmp)
	}}
	tt := show(t, src, o, testW, 300, false)
	if !slices.Contains(requested, "light.png") || slices.Contains(requested, "dark.png") || slices.Contains(requested, "fallback.png") {
		t.Fatalf("浅色模式选错图源：%q", requested)
	}
	if _, ok := tt.AccessByRole(wui.RoleImage, "主题图"); !ok {
		t.Fatal("<picture> 图片未渲染")
	}

	// 切到深色模式：自动重算并改取 dark.png
	requested = requested[:0]
	tt.SetDark(true)
	tt.Frame()
	if !slices.Contains(requested, "dark.png") || slices.Contains(requested, "light.png") {
		t.Fatalf("切到深色模式未改取 dark.png：%q", requested)
	}

	// 2. 所有 <source media> 都不匹配时回退到 <img> 的 src
	requested = requested[:0]
	fallbackSrc := `<picture><source media="(min-width: 9999px)" srcset="huge.png"><img src="base.png" alt="回退图"></picture>`
	show(t, fallbackSrc, o, testW, 200, false)
	if !slices.Contains(requested, "base.png") || slices.Contains(requested, "huge.png") {
		t.Fatalf("无匹配 media 时应回退 base.png：%q", requested)
	}

	// 3. 单独 <img> 没有 src 时回退到 srcset 第一个地址
	requested = requested[:0]
	show(t, `<img srcset="first.png 1x, second.png 2x" alt="srcset图">`, o, testW, 200, false)
	if !slices.Contains(requested, "first.png") {
		t.Fatalf("单独 <img> 未从 srcset 取首地址：%q", requested)
	}

	// 4. 地址里可以有逗号，到空白为止；解不开的格式（AVIF）跳过；两头的空白不算地址
	for src, want := range map[string]string{
		`<img srcset="https://e.com/w_80,h_40/a.png 1x, b.png 2x" alt="图">`:                                                        "https://e.com/w_80,h_40/a.png",
		`<img srcset="a.png, b.png 2x" alt="图">`:                                                                                   "a.png",
		`<picture><source type="image/avif" srcset="a.avif"><source type="image/webp" srcset="a.webp"><img src="a.png"></picture>`: "a.webp",
		`<img src=" a.png
" alt="图">`: "a.png",
	} {
		requested = requested[:0]
		show(t, src, o, testW, 200, false)
		if len(requested) == 0 || slices.ContainsFunc(requested, func(u string) bool { return u != want }) {
			t.Errorf("%s 要了 %q，应为 %q", src, requested, want)
		}
	}
}

// 徽章行（仅图片与图片链接）按居中对齐加间距横排；图片失败时保留 RoleImage/alt 占位并通过 ImageError 显示悬停提示。
func TestHTMLBadgeRowAndImageErrorTooltip(t *testing.T) {
	badgePic := image.NewRGBA(image.Rect(0, 0, 80, 20))
	for i := range badgePic.Pix {
		badgePic.Pix[i] = 0x80
	}
	badgeBmp := wui.NewBitmap(badgePic)

	var clicked []string
	o := &Options{
		Image: func(u string) (wui.ImageSource, float32, float32, error, bool) {
			return picture(badgeBmp)
		},
		OnLink: func(u string) { clicked = append(clicked, u) },
	}
	// 普通 CommonMark 段落里的 <a><img></a> 徽章行：原生走 htmlImagesOnly → htmlBlock
	badgeMD := `<a href="https://ci.example"><img src="ci.svg" alt="CI"></a> <a href="https://cov.example"><img src="cov.svg" alt="Cov"></a>` + "\n"
	tt := show(t, badgeMD, o, testW, 200, false)
	b1, ok1 := tt.AccessByRole(wui.RoleImage, "CI")
	b2, ok2 := tt.AccessByRole(wui.RoleImage, "Cov")
	if !ok1 || !ok2 {
		t.Fatalf("徽章未渲染：ok1=%v ok2=%v", ok1, ok2)
	}
	if abs(b1.Bounds.Y-b2.Bounds.Y) > 2 || b2.Bounds.X <= b1.Bounds.X+b1.Bounds.W+1 {
		t.Errorf("徽章应横向同排且有间距：b1=%+v b2=%+v", b1.Bounds, b2.Bounds)
	}
	tt.ClickAt(pt(b1.Bounds.X+b1.Bounds.W/2, b1.Bounds.Y+b1.Bounds.H/2))
	tt.Frame()
	if !slices.Equal(clicked, []string{"https://ci.example"}) {
		t.Errorf("点击徽章链接未触发 OnLink：%q", clicked)
	}

	// 图片加载失败：保留 RoleImage + alt，悬停显示 ImageError 提示
	errOpts := &Options{
		Image: func(string) (wui.ImageSource, float32, float32, error, bool) {
			return nil, 0, 0, errors.New("remote disabled"), true
		},
		ImageError: func(err error) string {
			return "Image error: " + err.Error()
		},
	}
	errTT := show(t, `<p><img src="https://x.test/a.png" alt="远程截图"></p>`, errOpts, testW, 200, false)
	ph, ok := errTT.AccessByRole(wui.RoleImage, "远程截图")
	if !ok || !errTT.HasText("远程截图") {
		t.Fatalf("加载失败时应展示 alt 占位与 RoleImage：ok=%v texts=%q", ok, errTT.Texts())
	}
	errTT.MoveTo(pt(ph.Bounds.X+ph.Bounds.W/2, ph.Bounds.Y+ph.Bounds.H/2))
	errTT.Frame()
	errTT.Advance(time.Second)
	errTT.Frame()
	errTT.Frame()
	if !errTT.HasText("Image error: remote disabled") {
		t.Fatalf("悬停失败图片未显示 ImageError 提示：%q", errTT.Texts())
	}
}

// 未设样式的 <pre><code class="language-go"> 走语法高亮与代码块外观；未设样式的 <code>/<mark>/<blockquote>/<table> 使用主题默认样式，
// 但作者 CSS（内联或 <style>）始终 100% 优先。
func TestHTMLPreCodeHighlightAndUnstyledFallbacks(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(wui.LightTheme())
	concrete(&st.th, wui.LightTheme())

	// 1. 未设样式的 <pre><code class="language-go">：画成代码块，走语法高亮
	src := `<pre><code class="language-go">package main` + "\n" + `func main() { return }` + "\n" + `</code></pre>`
	code, lang, ok := plainCode(st.layoutHTML(src, nil).body.kids[0])
	if !ok || lang != "go" || code != "package main\nfunc main() { return }" {
		t.Fatalf("plainCode = %q %q %v", code, lang, ok)
	}
	if n := len(highlightCode(code, lang, &st.th)); n <= 1 {
		t.Fatalf("没有语法高亮：%d 截字", n)
	}
	tt := show(t, src, nil, testW, 240, false)
	if _, ok := tt.AccessByRole(wui.RoleGroup, "Code, go"); !ok {
		t.Fatal("<pre><code class=\"language-go\"> 缺少 RoleGroup \"Code, go\"")
	}
	if !tt.HasText("package main") && !tt.HasText("package") {
		t.Fatalf("<pre><code> 未渲染代码文本：%q", tt.Texts())
	}

	// 2. 作者给了 background 的 <pre>：不当代码块画，保留作者底色
	tt = show(t, `<pre style="background:#102030"><code class="language-go">x := 1</code></pre>`, nil, testW, 240, false)
	if _, ok := tt.AccessByRole(wui.RoleGroup, "Code, go"); ok {
		t.Error("带作者底色的 <pre> 当成代码块画了")
	}
	if r, g, b := at(tt, float32(testW)/2, find(t, tt, "x := 1").Y+4); r != 0x10 || g != 0x20 || b != 0x30 {
		t.Errorf("作者给 <pre> 的底色没画：%d %d %d", r, g, b)
	}

	// 3. <code> / <mark> / <blockquote>：未设样式用主题的，设了样式完全以作者为准
	hs := st.layoutHTML(
		`<p><code>plain</code> <code style="background:#00ff00">styled</code> <mark>m1</mark> <mark style="background:#ff0000">m2</mark></p>`+
			`<blockquote><p>q1</p></blockquote>`+
			`<blockquote style="border-left:5px solid #0000ff;padding:10px"><p>q2</p></blockquote>`,
		nil,
	)
	r := st.newHTML(hs, nil)
	want := map[string]Color{"plain": st.th.CodeBackground, "styled": style.Hex("#00ff00"), "m1": st.th.Mark, "m2": style.Hex("#ff0000")}
	for _, sp := range r.pieces(hs.body.kids[0].kids)[0].spans {
		if bg, ok := want[sp.text]; ok && sp.bg != bg {
			t.Errorf("%q 的底色是 %v，要 %v", sp.text, sp.bg, bg)
		}
		delete(want, sp.text)
	}
	if len(want) > 0 {
		t.Errorf("没有这几截字：%v", want)
	}
	q1, q2 := r.borders(hs.body.kids[1].st), r.borders(hs.body.kids[2].st)
	if q1.w != [4]float32{3: st.th.QuoteBarWidth} || q1.c[3] != st.th.QuoteBar || q2.w != [4]float32{3: 5} || q2.c[3] != style.Hex("#0000ff") {
		t.Errorf("<blockquote> 的边框不对：%+v %+v", q1, q2)
	}

	// 4. <table>：未设样式的格子用主题的内边距，有边框的照作者的
	plain := find(t, show(t, `<table><tr><td>cell</td></tr></table>`, nil, testW, 200, false), "cell")
	styled := find(t, show(t, `<table border="1"><tr><td>cell</td></tr></table>`, nil, testW, 200, false), "cell")
	if pad := em(&st.th, st.th.TableCellPadding[0]); abs(plain.X-24-1-pad) > 0.5 || styled.X >= plain.X {
		t.Errorf("没样式的表格格子里的字在 %v（内边距 %v），有边框的在 %v", plain.X, pad, styled.X)
	}
}

// HTMLView 跟着 Options.CSS 和窗口主题走，别的时候不重新解析、排版。
func TestHTMLViewFollows(t *testing.T) {
	src := `<style>.c { background: #eef5ff; padding: 6px; border: 1px solid #9ab8e8; }</style><div class="c">Hello</div>`
	o := &Options{CSS: ".extra { color: #333; }"}
	var st *viewState
	tt := wui.NewTester(func() {
		st = newStateWith(o)
		st.htmlView(stringReader(src))
	}, 600, 200)
	defer tt.Close()
	tt.Frame()
	first := st.root.html.Peek()
	o.Refresh()
	tt.Frame()
	if st.root.html.Peek() != first {
		t.Error("什么都没变，重新排版了")
	}
	o.CSS = ".extra { color: #999; }"
	o.Refresh()
	tt.Frame()
	second := st.root.html.Peek()
	if second == first {
		t.Error("改了 Options.CSS 没有重新排版")
	}
	tt.SetDark(true)
	tt.Frame()
	if hs := st.root.html.Peek(); hs == second || !hs.dark {
		t.Error("换成深色没有重新排版")
	}
}

// 只有 <style>、注释的 HTML 块不画，Options.Block 还是要问：预览在里面放对行用的记号。
func TestBlockHookSeesInvisibleHTML(t *testing.T) {
	var seen []string
	o := &Options{Block: func(d *parser.Document, i int) bool {
		if s := strings.TrimSpace(d.Lines(i)); !slices.Contains(seen, s) {
			seen = append(seen, s)
		}
		return false
	}}
	show(t, "<style>.a{color:red}</style>\n\n<!-- only comment -->\n\n<div>visible</div>\n", o, testW, 200, false)
	if want := []string{"<style>.a{color:red}</style>", "<!-- only comment -->", "<div>visible</div>"}; !slices.Equal(seen, want) {
		t.Errorf("Block 问过 %q，要 %q", seen, want)
	}
}

// CodeLinkVer 的号变了才把行内代码重新查一遍。
func TestCodeLinkVer(t *testing.T) {
	ver := wui.NewSignal(uint64(1))
	calls := 0
	o := &Options{
		CodeLinkVer: ver.Get,
		CodeLink:    func(code string) (string, bool) { calls++; return "/repo/" + code, true },
	}
	tt := show(t, "看 `a.go` 与 `b.go`。\n", o, testW, 200, false)
	before := calls
	tt.Frame()
	if calls != before {
		t.Errorf("号没变又查了 %d 次", calls-before)
	}
	ver.Set(2)
	tt.Frame()
	if calls != before+2 {
		t.Errorf("号变了查了 %d 次，要 2 次", calls-before)
	}
}
