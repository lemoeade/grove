package gmd

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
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

// 长列表的记号：每项不从头数前面的兄弟（3000 项每帧四百多万次），号照样对。
func TestHTMLLongListMarkers(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<ol style="list-style-type:decimal">`)
	for range 3000 {
		b.WriteString(`<li>x</li>`)
	}
	b.WriteString(`</ol>`)
	tt := show(t, b.String(), nil, testW, 300, false)
	if !tt.HasText("1.") || !tt.HasText("2.") {
		t.Fatalf("长列表没有 1. 2.；texts=%q", tt.Texts()[:min(10, len(tt.Texts()))])
	}
	start := time.Now()
	for range 5 {
		tt.Frame()
	}
	if took := time.Since(start); took > testutil.Budget(time.Second) {
		t.Errorf("3000 项的列表画五帧花了 %v", took)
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
