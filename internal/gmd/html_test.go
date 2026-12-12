package gmd

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/lemoeade/grove/internal/css"
	"github.com/lemoeade/grove/internal/testutil"
)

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
	q := hs.roots[0]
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
	if e := hs.roots[1]; len(e.kids) != 2 || e.kids[0].tag != "::before" || len(e.kids[0].kids) != 0 {
		t.Errorf(`content:"" 该有一个空的 ::before：%d 个孩子`, len(e.kids))
	}
	if n := hs.roots[2]; len(n.kids) != 1 {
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
	a, b := hs.roots[0], hs.roots[1]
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

// 长列表的记号：每项从上一个数过的接着数，不从头数前面的兄弟（3000 项要数四百多万次）；数好的记在 box 里，
// 每帧照着画，不重数。查的是看了哪些兄弟、画的是不是记下的，不看耗时：机器忙的时候画得慢，不等于数得多。
func TestHTMLLongListMarkers(t *testing.T) {
	const n = 3000
	src := `<ol style="list-style-type:decimal">` + strings.Repeat(`<li>x</li>`, n) + `</ol>`
	var st *viewState
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Scroll(c).Width(float32(testW)).Height(300).Children(func() {
			st = *wui.Local(View(c, src, &Options{}), stateKey{}, newState)
		})
	}, testW, 300)
	tt.Frame()
	if !tt.HasText("1.") || !tt.HasText("2.") {
		t.Fatalf("长列表没有 1. 2.；texts=%q", tt.Texts()[:min(10, len(tt.Texts()))])
	}

	// 画的是记下的那个：改掉它，下一帧就照改过的画（重排或重数都会变回 1.）。
	if len(st.htmls) != 1 {
		t.Fatalf("要一块 HTML，有 %d 块", len(st.htmls))
	}
	for _, hs := range st.htmls {
		hs.roots[0].kids[0].box.listMarker = "记下的"
	}
	tt.Frame()
	if !tt.HasText("记下的") {
		t.Errorf("每帧都在重数记号；texts=%q", tt.Texts()[:min(10, len(tt.Texts()))])
	}

	// 号都对。
	items := st.layoutHTML(src, nil).roots[0].kids
	if len(items) != n {
		t.Fatalf("列表有 %d 项，要 %d", len(items), n)
	}
	for i, li := range items {
		if want := itoa(i+1) + "."; li.box.listMarker != want {
			t.Fatalf("第 %d 项的记号是 %q，要 %q", i+1, li.box.listMarker, want)
		}
	}

	// 重新按顺序数一遍，每数完一项就把它前面那项改成不是列表项：再回头看它的话，号就少了。
	for _, li := range items {
		li.before = 0
	}
	for i, li := range items {
		got, _ := computeListMarker(li)
		if want := itoa(i+1) + "."; got != want {
			t.Fatalf("数第 %d 项时又回头看了数过的兄弟：记号是 %q，要 %q", i+1, got, want)
		}
		if i > 0 {
			items[i-1].box.disp = dispBlock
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
	o := &Options{Image: func(string) (wui.ImageSource, error, bool) { return bmp, nil, true }}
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

// 超深 DOM 嵌套（> maxHTMLDepth）截断不爆栈，atomic 缓存避免每帧 O(D²) 递归。
func TestHTMLDeepNestingAndAtomicCache(t *testing.T) {
	deepDiv := strings.Repeat("<div>", 300) + "inner" + strings.Repeat("</div>", 300)
	roots := parseHTML(deepDiv)
	depth := 0
	for cur := roots; len(cur) > 0; {
		depth++
		cur = cur[0].kids
	}
	if depth > maxHTMLDepth {
		t.Errorf("DOM 深度 %d 超过上限 %d", depth, maxHTMLDepth)
	}
	// 超深内联嵌套渲染多帧仍很快
	deepSpan := `<div style="padding:2px">` + strings.Repeat("<span>", 200) + "leaf" + strings.Repeat("</span>", 200) + `</div>`
	tt := show(t, deepSpan, nil, testW, 200, false)
	start := time.Now()
	for range 10 {
		tt.Frame()
	}
	if took := time.Since(start); took > testutil.Budget(500*time.Millisecond) {
		t.Errorf("深层内联嵌套十帧花了 %v", took)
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
	o := &Options{Image: func(string) (wui.ImageSource, error, bool) { return bmp, nil, true }}
	src := `<div style="width:-20px;height:NaNpx;border-width:-5px">` +
		`<img alt="bad1" src="a.png" width="-50" height="NaN">` +
		`<img alt="bad2" src="a.png" style="height:1e38px">` +
		`</div>`
	tt := show(t, src, o, testW, 300, false)
	if a, ok := tt.AccessByRole(wui.RoleImage, "bad1"); !ok || abs(a.Bounds.W-40) > 1 || abs(a.Bounds.H-20) > 1 {
		t.Errorf("负数/NaN 尺寸的图片应退回原大小 40×20：ok=%v bounds=%+v", ok, a.Bounds)
	}
}

// 注释/属性里的 <style> 不应被提取或触发 WantsCSS；unescapeCSS 剥离 NUL；表头与 rowspan/colspan 不重叠；样式表解析复用缓存。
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
	if WantsCSS(`<!-- <style>.a{}</style> --><p>hi</p>`, "") {
		t.Error("注释里的 <style> 不应触发 WantsCSS")
	}
	if WantsCSS(`<!-- <div style="background:red"> --><p>hi</p>`, "") {
		t.Error("注释里的 style= 不应触发 WantsCSS")
	}
	if got := unescapeCSS(`\0 a\000000b` + "\x00c"); got != "abc" || strings.ContainsRune(got, 0) {
		t.Errorf("unescapeCSS 应剥离 NUL：得到 %q", got)
	}

	// planTable：第 0 行第 1 列 rowspan=2，第 1 行 colspan=2 必须跳到第 2 列，不能压在第 1 列上
	_, _, p := planOf(t, `<table><tr><td>A</td><td rowspan="2">B</td><td>C</td></tr><tr><td colspan="2">D</td></tr></table>`)
	if len(p.cells) != 4 {
		t.Fatalf("cells = %d", len(p.cells))
	}
	d := p.cells[3]
	if d.row != 1 || d.col != 2 || d.cols != 2 {
		t.Errorf("D 应避开第 1 列排到 (row=1, col=2, cols=2)，实际 %+v", d)
	}

	// rowspan="-1" 和浏览器一样按 1 算（解析非负整数失败取默认），不是夹成 0 跨到最后一行：下一行的 Y 留在第 1 列
	_, _, p = planOf(t, `<table><tr><td rowspan="-1">X</td><td>A</td></tr><tr><td>Y</td><td>B</td></tr><tr><td>Z</td></tr></table>`)
	if x := p.cells[0]; x.span != 1 {
		t.Errorf("rowspan=-1 应按 1 行算，实际 span=%d", x.span)
	}
	if y := p.cells[2]; y.row != 1 || y.col != 0 {
		t.Errorf("Y 应排在 (row=1, col=0)，实际 %+v", y)
	}

	// parseSheetCached 复用同一份解析结果
	s1 := parseSheetCached(`.cache-test { color: red }`)
	s2 := parseSheetCached(`.cache-test { color: red }`)
	if s1 == nil || s1 != s2 {
		t.Error("相同 CSS 原文应复用缓存的 *css.Sheet")
	}
	if s1.HasPseudo() {
		t.Error("无伪元素规则时 HasPseudo 应为 false")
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
	r := &hctx{st: st, rem: 16}

	// r.px / r.borderW
	sBox := css.Compute(nil, &hnode{tag: "div"}, "", css.ParseDecls("padding:1e38px;margin-left:-1e38em;border:1e38px solid red"), nil, 16)
	if v := r.px(sBox, "padding-top"); v != maxLayoutDim {
		t.Errorf("px(padding-top) = %v，期望 %v", v, float32(maxLayoutDim))
	}
	if v := r.px(sBox, "margin-left"); v != -maxLayoutDim {
		t.Errorf("px(margin-left) = %v，期望 %v", v, float32(-maxLayoutDim))
	}
	if v := r.borderW(sBox, "top"); v != maxLayoutDim {
		t.Errorf("borderW(top) = %v，期望 %v", v, float32(maxLayoutDim))
	}

	// r.tracks
	ts, ok := css.ParseTracks("1e38em minmax(1e38em, 1e38fr) 1e38%")
	if !ok || len(ts) != 3 {
		t.Fatalf("ParseTracks 失败：ok=%v ts=%+v", ok, ts)
	}
	gotTracks := r.tracks(ts, 16)
	wantTracks := []wui.Track{
		wui.Fixed(maxLayoutDim),
		wui.Fr(maxLayoutDim).Min(maxLayoutDim),
		wui.Fr(maxLayoutDim),
	}
	if !slices.Equal(gotTracks, wantTracks) {
		t.Errorf("tracks 夹紧结果不对：got=%+v want=%+v", gotTracks, wantTracks)
	}

	// r.lineHeight
	for _, decl := range []string{"line-height:1e38", "line-height:1e38em", "line-height:1e38%", "line-height:-5"} {
		sLH := css.Compute(nil, &hnode{tag: "p"}, "", css.ParseDecls(decl), nil, 16)
		lh := r.lineHeight(sLH, 16)
		assertFinite32(t, decl, lh)
		if lh < 0 || lh*16 > maxLayoutDim+1 {
			t.Errorf("%s 算出非法行高倍数：%v", decl, lh)
		}
	}

	// r.shadow
	x, y, blur, spread, _, ok := r.shadow("1e38em -1e38em 1e38em -1e38em red", 16)
	if !ok || x != maxLayoutDim || y != -maxLayoutDim || blur != maxLayoutDim || spread != -maxLayoutDim {
		t.Errorf("shadow 夹紧结果不对：ok=%v (%v,%v,%v,%v)", ok, x, y, blur, spread)
	}

	// ib.object：经典 NaN 注入（height:3e38px + padding-top:1e38px -> +Inf，vertical-align:middle -> +Inf - +Inf = NaN）
	ibSrc := `<p><span style="display:inline-block;width:1e38px;height:3e38px;padding-top:1e38px;margin-left:1e38px;margin-right:1e38px;border:1e38px solid red;vertical-align:middle"></span>after</p>`
	hs := st.layoutHTML(ibSrc, nil)
	r.hs = hs
	r.rootC = hs.root.Get("color")
	ir := r.buildRun(hs.roots[0], hs.roots[0].kids)
	if len(ir.pieces) == 0 || len(ir.pieces[0].spans) == 0 {
		t.Fatalf("inline-block 未生成 span：%#v", ir)
	}
	sp := ir.pieces[0].spans[0]
	assertFinite32(t, "ObjectWidth", sp.ObjectWidth)
	assertFinite32(t, "ObjectHeight", sp.ObjectHeight)
	assertFinite32(t, "ObjectDescent", sp.ObjectDescent)
	if sp.ObjectWidth <= 0 || sp.ObjectWidth > maxLayoutDim || sp.ObjectHeight < 0 || sp.ObjectHeight > maxLayoutDim || sp.ObjectDescent < 0 || sp.ObjectDescent > maxLayoutDim {
		t.Errorf("inline-block 对象尺寸越界：w=%v h=%v d=%v", sp.ObjectWidth, sp.ObjectHeight, sp.ObjectDescent)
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
			var bounds []wui.Rect
			o := &Options{Block: func(c *wui.Context, d *parser.Document, i int) bool {
				p := wui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(0)
				bounds = append(bounds, p.Bounds())
				return false
			}}
			tt := show(t, tc.html+"\n\nTail\n", o, testW, 300, false)
			if len(bounds) < 2 {
				t.Fatalf("%s 未捕获块布局边界：got %d", tc.name, len(bounds))
			}
			for k, rc := range bounds {
				assertFiniteRect(t, fmt.Sprintf("%s[%d]", tc.name, k), rc)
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
	if err := tt.Click("展开详情"); err != nil {
		t.Fatal(err)
	}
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
	o := &Options{Image: func(u string) (wui.ImageSource, error, bool) {
		requested = append(requested, u)
		return bmp, nil, true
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
		Image: func(u string) (wui.ImageSource, error, bool) {
			return badgeBmp, nil, true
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
	tt.ClickAt(b1.Bounds.X+b1.Bounds.W/2, b1.Bounds.Y+b1.Bounds.H/2)
	tt.Frame()
	if !slices.Equal(clicked, []string{"https://ci.example"}) {
		t.Errorf("点击徽章链接未触发 OnLink：%q", clicked)
	}

	// 图片加载失败：保留 RoleImage + alt，悬停显示 ImageError 提示
	errOpts := &Options{
		Image: func(string) (wui.ImageSource, error, bool) {
			return nil, errors.New("remote disabled"), true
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
	errTT.Move(ph.Bounds.X+ph.Bounds.W/2, ph.Bounds.Y+ph.Bounds.H/2)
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

	// 1. 未设样式的 <pre><code class="language-go">：走 highlightCode 语法高亮
	hs := st.layoutHTML(`<pre><code class="language-go">package main`+"\n"+`func main() { return }`+"\n"+`</code></pre>`, nil)
	pre := hs.roots[0]
	if !pre.box.prePlain || pre.box.preLang != "go" || len(pre.box.preSpans) <= 1 {
		t.Fatalf("未设样式的 Go <pre><code> 未走语法高亮：plain=%v lang=%q spans=%d", pre.box.prePlain, pre.box.preLang, len(pre.box.preSpans))
	}
	tt := show(t, `<pre><code class="language-go">package main`+"\n"+`func main() {}</code></pre>`, nil, testW, 240, false)
	if _, ok := tt.AccessByRole(wui.RoleGroup, "Code, go"); !ok {
		t.Fatal("<pre><code class=\"language-go\"> 缺少 RoleGroup \"Code, go\"")
	}
	if !tt.HasText("package main") && !tt.HasText("package") {
		t.Fatalf("<pre><code> 未渲染代码文本：%q", tt.Texts())
	}

	// 2. 作者给了 background 的 <pre>：不走默认代码盒回退，保留作者底色
	styledPre := st.layoutHTML(`<pre style="background:#102030"><code class="language-go">x := 1</code></pre>`, nil).roots[0]
	if styledPre.box.prePlain || styledPre.box.preStyledFallback || styledPre.box.bg != wui.Hex("#102030") {
		t.Errorf("带作者底色的 <pre> 不应被默认样式覆盖：plain=%v fallback=%v bg=%v", styledPre.box.prePlain, styledPre.box.preStyledFallback, styledPre.box.bg)
	}

	// 3. <code> / <mark> / <blockquote> / <table>：未设样式用主题回退，设了样式完全以作者为准
	hsMixed := st.layoutHTML(
		`<p><code>plain</code> <code style="background:#00ff00">styled</code> <mark>m1</mark> <mark style="background:#ff0000">m2</mark></p>`+
			`<blockquote><p>q1</p></blockquote>`+
			`<blockquote style="border-left:5px solid #0000ff;padding:10px"><p>q2</p></blockquote>`+
			`<table><tr><th>H</th></tr><tr><td>D</td></tr></table>`+
			`<table border="1"><tr><td>S</td></tr></table>`,
		nil,
	)
	pKids := hsMixed.roots[0].kids
	var plainCode, styledCode, plainMark, styledMark *hnode
	for _, k := range pKids {
		switch k.tag {
		case "code":
			if plainCode == nil {
				plainCode = k
			} else {
				styledCode = k
			}
		case "mark":
			if plainMark == nil {
				plainMark = k
			} else {
				styledMark = k
			}
		}
	}
	if !plainCode.box.codePillFallback || styledCode.box.codePillFallback || styledCode.box.bg != wui.Hex("#00ff00") {
		t.Errorf("<code> 回退/覆盖判断错误：plain=%v styled=%v bg=%v", plainCode.box.codePillFallback, styledCode.box.codePillFallback, styledCode.box.bg)
	}
	if !plainMark.box.markFallback || plainMark.box.bg != st.th.Mark || styledMark.box.markFallback || styledMark.box.bg != wui.Hex("#ff0000") {
		t.Errorf("<mark> 回退/覆盖判断错误：plain=(%v,%v) styled=(%v,%v)", plainMark.box.markFallback, plainMark.box.bg, styledMark.box.markFallback, styledMark.box.bg)
	}
	q1, q2 := hsMixed.roots[1], hsMixed.roots[2]
	if !q1.unstyledQuote || q1.box.bw[3] != st.th.QuoteBarWidth || q2.unstyledQuote || q2.box.borderCol != wui.Hex("#0000ff") {
		t.Errorf("<blockquote> 回退/覆盖判断错误：q1=(%v,%v) q2=(%v,%v)", q1.unstyledQuote, q1.box.bw[3], q2.unstyledQuote, q2.box.borderCol)
	}
	t1, t2 := hsMixed.roots[3], hsMixed.roots[4]
	if hsMixed.tablePlan(t1).styled || !hsMixed.tablePlan(t2).styled {
		t.Errorf("<table> 样式判断错误：unstyled.styled=%v bordered.styled=%v", hsMixed.tablePlan(t1).styled, hsMixed.tablePlan(t2).styled)
	}
}

// HTMLView 稳态零重解析零分配；CodeLinkVer 未变时跳过逐 span 重查；不可见 <style> 块不触发 Options.HTML。
func TestHTMLViewZeroReparseAndPerfCaches(t *testing.T) {
	// 1. HTMLView 含 <style>：稳态帧命中缓存（零分配），修改 CSS / src / 深浅主题时正确失效更新
	src := `<style>.c { background: #eef5ff; padding: 6px; border: 1px solid #9ab8e8; }</style><div class="c">Hello</div>`
	o := &Options{CSS: ".extra { color: #333; }"}
	var capturedSt *viewState
	tt := wui.NewTester(func(c *wui.Context) {
		box := o.HTMLView(c, src)
		capturedSt = *wui.Local(box, htmlKey{}, newState)
	}, 600, 200)
	tt.Frame()
	tt.Frame()
	firstHS := capturedSt.htmlSingle
	firstSheet := capturedSt.sheet
	if firstHS == nil || firstSheet == nil {
		t.Fatal("HTMLView 未初始化缓存")
	}
	if capturedSt.doc != nil {
		t.Fatal("HTMLView 不应分配无用的 parser.Document")
	}
	for range 5 {
		tt.Frame()
	}
	if capturedSt.htmlSingle != firstHS || capturedSt.sheet != firstSheet {
		t.Fatal("HTMLView 稳态帧不应重新解析 <style> 或重建 htmlState")
	}
	if !testutil.Race {
		allocs := testing.AllocsPerRun(20, func() { tt.Frame() })
		if allocs != 0 {
			t.Errorf("HTMLView 稳态帧期望 0 次分配，实际 %.1f 次", allocs)
		}
	}
	// 修改 o.CSS 触发失效
	o.CSS = ".extra { color: #999; }"
	tt.Frame()
	if capturedSt.htmlSingle == firstHS || capturedSt.sheet == firstSheet {
		t.Fatal("修改 Options.CSS 后 HTMLView 缓存未失效")
	}
	secondHS := capturedSt.htmlSingle
	// 切到暗色模式触发失效
	tt.SetDark(true)
	tt.Frame()
	if capturedSt.htmlSingle == secondHS || !capturedSt.htmlSingle.dark {
		t.Fatal("切换暗色模式后 HTMLView 缓存未失效")
	}

	// 2. CodeLinkVer：版本号不变时稳态帧 0 次调用 CodeLink；版本号递增后刷新链接
	var ver syncatomic.Uint64
	ver.Store(1)
	var calls syncatomic.Int32
	ready := false
	clOpts := &Options{
		CodeLinkVer: func() uint64 { return ver.Load() },
		CodeLink: func(code string) (string, bool) {
			calls.Add(1)
			if ready && code == "a.go" {
				return "/repo/a.go", true
			}
			return "", false
		},
	}
	clTT := show(t, "看 `a.go` 与 `b.go`。\n", clOpts, testW, 200, false)
	afterInit := calls.Load()
	for range 5 {
		clTT.Frame()
	}
	if got := calls.Load() - afterInit; got != 0 {
		t.Errorf("CodeLinkVer 未变时 5 帧内又调了 %d 次 CodeLink", got)
	}
	ready = true
	ver.Add(1)
	clTT.Frame()
	if calls.Load() == afterInit {
		t.Error("CodeLinkVer 递增后未重新检查 CodeLink")
	}

	// 3. 不可见 <style> / 注释 HTMLBlock：不调 Options.HTML，但仍执行 Options.Block 钩子
	var htmlSeen []string
	var blockCalls int
	invisOpts := &Options{
		HTML: func(c *wui.Context, h string) { htmlSeen = append(htmlSeen, h) },
		Block: func(c *wui.Context, d *parser.Document, i int) bool {
			if d.Block(i).Kind == parser.HTMLBlock {
				blockCalls++
			}
			return false
		},
	}
	show(t, "<style>.a{color:red}</style>\n\n<!-- only comment -->\n\n<div>visible</div>\n", invisOpts, testW, 200, false)
	if len(htmlSeen) == 0 {
		t.Fatal("可见 HTMLBlock 未调用 Options.HTML")
	}
	for _, h := range htmlSeen {
		if h != "<div>visible</div>" {
			t.Errorf("不可见 HTMLBlock 不应触发 Options.HTML：收到 %q", h)
		}
	}
	if blockCalls != len(htmlSeen)*3 {
		t.Errorf("不可见 HTMLBlock 仍应执行 Options.Block 钩子：blockCalls=%d htmlCalls=%d", blockCalls, len(htmlSeen))
	}
}

// 全局样式表缓存按原文字节数也有上限：几篇带大段 <style> 的文档不会让它一直留着几十 MB。
func TestSheetCacheBytes(t *testing.T) {
	big := strings.Repeat(".a{color:red}", (maxSheetBytes-64)/13)
	for i := range 3 * maxSheetCacheBytes / len(big) {
		parseSheetCached(big + fmt.Sprintf(".k%d{}", i))
	}
	parsedSheets.mu.Lock()
	defer parsedSheets.mu.Unlock()
	n := 0
	for _, s := range parsedSheets.order {
		n += len(s)
	}
	if n != parsedSheets.bytes || n > maxSheetCacheBytes || len(parsedSheets.m) != len(parsedSheets.order) {
		t.Fatalf("缓存留了 %d 字节（记的 %d，上限 %d），%d 份 / %d 个键", n, parsedSheets.bytes, maxSheetCacheBytes, len(parsedSheets.order), len(parsedSheets.m))
	}
}
