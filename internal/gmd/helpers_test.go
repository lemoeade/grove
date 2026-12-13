package gmd

import (
	"math"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/lemoeade/grove/internal/css"
)

func TestItoaRoman(t *testing.T) {
	for n, want := range map[int]string{0: "0", 7: "7", 10: "10", 123: "123", -5: "-5", -120: "-120", 1 << 40: "1099511627776"} {
		if got := itoa(n); got != want {
			t.Errorf("itoa(%d) = %q，要 %q", n, got, want)
		}
	}
	// 罗马数字：减法记法（IV、IX、XL、XC、CD、CM），1–3999 之外照阿拉伯数字
	for n, want := range map[int]string{1: "I", 4: "IV", 9: "IX", 14: "XIV", 40: "XL", 90: "XC", 400: "CD",
		1994: "MCMXCIV", 2024: "MMXXIV", 3999: "MMMCMXCIX", 0: "0", 4000: "4000", -3: "-3"} {
		if got := roman(n); got != want {
			t.Errorf("roman(%d) = %q，要 %q", n, got, want)
		}
	}
}

// runeSlice 按字（不是字节）取 [from, to)：多字节的字不切坏，越界的截到头。
func TestRuneSlice(t *testing.T) {
	cases := []struct {
		s        string
		from, to int
		want     string
	}{
		{"héllo", 1, 3, "él"},
		{"日本語です", 0, 2, "日本"},
		{"日本語です", 2, 5, "語です"},
		{"日本語です", 3, 99, "です"},
		{"abc", 0, 0, ""},
		{"abc", 3, 3, ""},
		{"abc", 5, 9, ""},
		{"abc", 2, 1, ""},
		{"a😀b", 1, 2, "😀"},
		{"", 0, 1, ""},
	}
	for _, c := range cases {
		if got := runeSlice(c.s, c.from, c.to); got != c.want {
			t.Errorf("runeSlice(%q, %d, %d) = %q，要 %q", c.s, c.from, c.to, got, c.want)
		}
	}
}

// 行首、行尾：\n 和 \r 都算断行（\r\n 的 \r 是上一行的尾）。
func TestLineBounds(t *testing.T) {
	src := "ab\ncd\r\nef"
	starts := map[int]int{0: 0, 1: 0, 2: 0, 3: 3, 4: 3, 5: 3, 7: 7, 9: 7}
	for off, want := range starts {
		if got := lineStartOf(src, off); got != want {
			t.Errorf("lineStartOf(%d) = %d，要 %d", off, got, want)
		}
	}
	ends := map[int]int{0: 2, 2: 2, 3: 5, 4: 5, 7: 9, 9: 9}
	for off, want := range ends {
		if got := lineEndOf(src, off); got != want {
			t.Errorf("lineEndOf(%d) = %d，要 %d", off, got, want)
		}
	}
}

// linePad：代码行开头有几个空格不是源码里的（缩进吃掉半个 Tab 剩下的那几格）。
func TestLinePad(t *testing.T) {
	cases := []struct {
		src, line string
		at, want  int
	}{
		{"  x", "  x", 0, 0},     // 都是源码里的空格
		{"\tx", "    x", 1, 4},   // 整个 Tab 被缩进吃了，四格都是补的
		{"\t  x", "    x", 1, 2}, // 补两格，后两格是源码的
		{"x", "x", 0, 0},         // 没有空格
		{"   x", "   x", 1, 1},   // 源码在 at 处只剩两个空格：头一格是补的
	}
	for _, c := range cases {
		if got := linePad(c.src, c.line, c.at); got != c.want {
			t.Errorf("linePad(%q, %q, %d) = %d，要 %d", c.src, c.line, c.at, got, c.want)
		}
	}
}

func TestIsEscapable(t *testing.T) {
	var got []byte
	for c := byte(0); c < 128; c++ {
		if isEscapable(c) {
			got = append(got, c)
		}
	}
	if want := "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"; string(got) != want {
		t.Errorf("能转义的 = %q，要 %q", got, want)
	}
}

func TestCodeLabel(t *testing.T) {
	if got := codeLabel("Code", "go"); got != "Code, go" {
		t.Errorf("codeLabel = %q", got)
	}
	if got := codeLabel("Code", ""); got != "Code" {
		t.Errorf("codeLabel 没语言 = %q", got)
	}
}

// 颜色：WCAG 的相对亮度和对比度、半透明的叠在底色上、底色上看得清的字色。
func TestColorMath(t *testing.T) {
	white, black := style.RGB(255, 255, 255), style.RGB(0, 0, 0)
	if l := luminance(white); math.Abs(l-1) > 1e-9 {
		t.Errorf("白的亮度 %v", l)
	}
	if l := luminance(black); l != 0 {
		t.Errorf("黑的亮度 %v", l)
	}
	if l := luminance(style.RGB(255, 0, 0)); math.Abs(l-0.2126) > 1e-9 {
		t.Errorf("红的亮度 %v", l)
	}
	if c := contrast(white, black); math.Abs(c-21) > 1e-9 {
		t.Errorf("黑白对比度 %v", c)
	}
	if contrast(black, white) != contrast(white, black) {
		t.Error("对比度不对称")
	}
	if c := contrast(style.RGB(119, 119, 119), white); c < 4.4 || c > 4.6 { // #777 对白约 4.48
		t.Errorf("#777 对白 %v", c)
	}

	cases := []struct{ c, bg, want Color }{
		{Color{R: 255, A: 51}, white, style.RGB(255, 204, 204)},
		{Color{R: 255, A: 255}, white, Color{R: 255, A: 255}},
		{Color{G: 200, A: 128}, Color{}, Color{G: 200, A: 128}}, // 底是透明的：原样
		{Color{A: 0}, style.RGB(10, 20, 30), style.RGB(10, 20, 30)},
	}
	for _, c := range cases {
		if got := over(c.c, c.bg); got != c.want {
			t.Errorf("over(%v, %v) = %v，要 %v", c.c, c.bg, got, c.want)
		}
	}

	if readable(white) != style.Hex("#1f2328") || readable(style.Hex("#fff4e5")) != style.Hex("#1f2328") {
		t.Error("浅底上该是深字")
	}
	if readable(black) != style.Hex("#e6edf3") || readable(style.Hex("#334155")) != style.Hex("#e6edf3") {
		t.Error("深底上该是浅字")
	}
	if got := hexColor(Color{R: 255, G: 128, B: 0, A: 255}); got != "#ff8000ff" {
		t.Errorf("hexColor = %q", got)
	}
	if got := hexColor(Color{R: 1, G: 0x2a, B: 0xbc, A: 0}); got != "#012abc00" {
		t.Errorf("hexColor = %q", got)
	}
}

func TestAlign(t *testing.T) {
	cases := map[string]style.Alignment{
		"flex-start": style.Start, "start": style.Start, "left": style.Start, "self-start": style.Start,
		"center": style.Center, " CENTER ": style.Center, "safe center": style.Center,
		"flex-end": style.End, "end": style.End, "right": style.End,
		"stretch": style.Stretch, "normal": style.Stretch,
		"baseline": style.Baseline, "last baseline": style.Baseline,
		"space-between": style.SpaceBetween, "space-around": style.SpaceAround, "space-evenly": style.SpaceEvenly,
	}
	for v, want := range cases {
		if got, ok := alignOf(v); !ok || got != want {
			t.Errorf("alignOf(%q) = %v, %v，要 %v", v, got, ok, want)
		}
	}
	for _, v := range []string{"", "middle", "space", "unsafe center"} {
		if _, ok := alignOf(v); ok {
			t.Errorf("alignOf(%q) 不该认", v)
		}
	}
	for v, want := range map[string]style.Alignment{"center": style.Center, "right": style.End, "end": style.End, "left": style.Start, "justify": style.Start, "": style.Start} {
		if got := textAlign(v); got != want {
			t.Errorf("textAlign(%q) = %v，要 %v", v, got, want)
		}
	}
}

func TestNumAtoi(t *testing.T) {
	if f, ok := num(" 1.5 "); !ok || f != 1.5 {
		t.Errorf("num = %v %v", f, ok)
	}
	if _, ok := num("1.5px"); ok {
		t.Error("num 不该认带单位的")
	}
	if atoi(" 3 ", 1) != 3 || atoi("x", 7) != 7 || atoi("", 2) != 2 || atoi("-2", 0) != -2 {
		t.Error("atoi 不对")
	}
}

// unescapeCSS：\ 后面最多六位十六进制是一个码点（后面跟的一个空格吃掉），别的字照原样（去掉 \）。
func TestUnescapeCSS(t *testing.T) {
	cases := map[string]string{
		`plain`:     "plain",
		`\2192`:     "→",
		`\2192 x`:   "→x",
		`\2192  x`:  "→ x",
		`\41\42`:    "AB",
		`\"q\"`:     `"q"`,
		`\\`:        `\`,
		`\1F600!`:   "😀!",
		`\0000411`:  "A1", // 六位到顶，后面的 1 是字
		`a\`:        `a\`,
		`\e9 t\E9`:  "été",
		`x\g`:       "xg",
		`\110000 z`: "�z", // 超出 Unicode 的换成替换字符
	}
	for in, want := range cases {
		if got := unescapeCSS(in); got != want {
			t.Errorf("unescapeCSS(%q) = %q，要 %q", in, got, want)
		}
	}
}

// pseudoContent：字符串（两种引号、转义）、attr()，几段连起来；none / normal / 没写是没有；认不出的段跳过。
func TestPseudoContent(t *testing.T) {
	h := parseHTML(`<a title="Tip" data-n="3">x</a>`)[0]
	cases := []struct {
		v    string
		want string
		ok   bool
	}{
		{`"▶ "`, "▶ ", true},
		{`'\2192'`, "→", true},
		{`"[" attr(data-n) "]"`, "[3]", true},
		{`attr( TITLE )`, "Tip", true},
		{`attr(missing)`, "", true},
		{`""`, "", true},
		{`counter(item) ". "`, ". ", true},
		{`"a, b"`, "a, b", true},
		{`none`, "", false},
		{`NORMAL`, "", false},
		{``, "", false},
		{`  `, "", false},
	}
	for _, c := range cases {
		got, ok := pseudoContent(c.v, h)
		if got != c.want || ok != c.ok {
			t.Errorf("pseudoContent(%q) = %q, %v，要 %q, %v", c.v, got, ok, c.want, c.ok)
		}
	}
}

func TestStylesInvisible(t *testing.T) {
	got := styles("<style>a{}</style>x<STYLE media=\"print\">b{}\n</STYLE >y<style>\nc{}</style>")
	if want := []string{"a{}", "b{}\n", "\nc{}"}; !slices.Equal(got, want) {
		t.Errorf("styles = %q，要 %q", got, want)
	}
	if got := styles("<div>no style</div>"); got != nil {
		t.Errorf("没有 <style>：%q", got)
	}
	cases := map[string]bool{
		"<style>x{}</style>":                        true,
		"<style>x{}</style>\n<!-- note -->\n":       true,
		"<meta charset=utf-8><link rel=stylesheet>": true,
		"<script>alert(1)</script>":                 true,
		"<SCRIPT type=module>\nx\n</SCRIPT>":        true,
		"<style>x{}</style>hi":                      false,
		"<br>":                                      false,
		"<!-- a -->text<!-- b -->":                  false,
	}
	for src, want := range cases {
		if got := invisible(src); got != want {
			t.Errorf("invisible(%q) = %v，要 %v", src, got, want)
		}
	}
}

// DocCSS 收所有 HTML 块里的 <style>，一块里几个也都收，用换行连起来；代码块、行内代码里的不算。
func TestDocCSSMore(t *testing.T) {
	src := "<style>.a{}</style>\n\n`<style>.x{}</style>`\n\n<div>\n<style>.b{}</style>\n<style>.c{}</style>\n</div>\n\n" +
		"    <style>.indented{}</style>\n\n<STYLE>.d{}</STYLE>\n"
	if got, want := DocCSS(src), ".a{}\n.b{}\n.c{}\n.d{}"; got != want {
		t.Errorf("DocCSS = %q，要 %q", got, want)
	}
}

func TestWantsCSSMore(t *testing.T) {
	cases := []struct {
		src, css string
		want     bool
	}{
		{`<STYLE>.x{}</STYLE>`, "", true},
		{`<div id="a">x</div>`, ".a{}", true},
		{`<div id="a">x</div>`, "  \n", false}, // 全文样式表是空白：不算
		{`<div style='display:flex'>x</div>`, "", true},
		{`<div style="PADDING: 4px">x</div>`, "", true},
		{`<td style="width:50%">x</td>`, "", true},
		{`<span style="color:red">x</span>`, "", false},
		{`<img src="x" width="20">`, "", false},
	}
	for _, c := range cases {
		if got := WantsCSS(c.src, c.css); got != c.want {
			t.Errorf("WantsCSS(%q, %q) = %v，要 %v", c.src, c.css, got, c.want)
		}
	}
}

// gridLine 读 grid-column / grid-row（或 -start / -end）：起始线和跨几格；"1 / -1" 是到最后一条线。
func TestGridLine(t *testing.T) {
	cases := []struct {
		props       map[string]string
		start, span int
	}{
		{nil, 0, 0},
		{map[string]string{"grid-column": "2"}, 2, 0},
		{map[string]string{"grid-column": "1 / 3"}, 1, 2},
		{map[string]string{"grid-column": "span 2"}, 0, 2},
		{map[string]string{"grid-column": "2 / span 3"}, 2, 3},
		{map[string]string{"grid-column": "1 / -1"}, 1, -1},
		{map[string]string{"grid-column": "auto / span 2"}, 0, 2},
		{map[string]string{"grid-column": "auto"}, 0, 0},
		{map[string]string{"grid-column-start": "3", "grid-column-end": "5"}, 3, 2},
		{map[string]string{"grid-column-end": "span 4"}, 0, 4},
		{map[string]string{"grid-row": "2 / 4"}, 0, 0}, // 问的是列
	}
	for _, c := range cases {
		s := &css.Style{}
		for k, v := range c.props {
			s.Set(k, v)
		}
		if start, span := gridLine(s, "column"); start != c.start || span != c.span {
			t.Errorf("gridLine(%v) = %d, %d，要 %d, %d", c.props, start, span, c.start, c.span)
		}
	}
}

// gradient 取 linear-gradient 头尾两个颜色和角度（默认 180，to right 是 90……）；颜色不够两个的不认。
func TestGradient(t *testing.T) {
	r := &hctx{rem: 16}
	red, blue := style.RGB(255, 0, 0), style.RGB(0, 0, 255)
	cases := []struct {
		v        string
		from, to Color
		angle    float32
		ok       bool
	}{
		{"linear-gradient(red, blue)", red, blue, 180, true},
		{"linear-gradient(90deg, red, blue)", red, blue, 90, true},
		{"linear-gradient(to right, red 0%, #0f0 50%, blue 100%)", red, blue, 90, true},
		{"linear-gradient(to top, red, blue)", red, blue, 0, true},
		{"linear-gradient(to left, red, blue)", red, blue, 270, true},
		{"linear-gradient(45DEG, rgb(255, 0, 0), rgba(0,0,255,1))", red, blue, 45, true},
		{"linear-gradient(red, transparent)", red, style.Transparent, 180, true},
		{"linear-gradient(red)", Color{}, Color{}, 0, false},
		{"linear-gradient(red, notacolor)", Color{}, Color{}, 0, false},
		{"red", Color{}, Color{}, 0, false},
	}
	for _, c := range cases {
		from, to, angle, ok := r.gradient(c.v)
		if ok != c.ok || ok && (from != c.from || to != c.to || angle != c.angle) {
			t.Errorf("gradient(%q) = %v %v %v %v，要 %v %v %v %v", c.v, from, to, angle, ok, c.from, c.to, c.angle, c.ok)
		}
	}
}

// shadow 读 box-shadow 的第一个：x y [blur [spread]] 和颜色（没写是 20% 的黑）；inset 的、长度不够两个的不画。
func TestShadow(t *testing.T) {
	r := &hctx{rem: 16}
	def := style.RGBA(0, 0, 0, 0.2)
	cases := []struct {
		v                  string
		x, y, blur, spread float32
		c                  Color
		ok                 bool
	}{
		{"1px 2px", 1, 2, 0, 0, def, true},
		{"0 4px 8px rgba(0,0,0,.5)", 0, 4, 8, 0, style.RGBA(0, 0, 0, 0.5), true},
		{"red 1px 2px 3px 4px", 1, 2, 3, 4, style.RGB(255, 0, 0), true},
		{"1em 0.5em", 10, 5, 0, 0, def, true},
		{"1px 2px blue, 9px 9px red", 1, 2, 0, 0, style.RGB(0, 0, 255), true},
		{"inset 1px 2px", 0, 0, 0, 0, Color{}, false},
		{"1px", 0, 0, 0, 0, Color{}, false},
		{"none", 0, 0, 0, 0, Color{}, false},
	}
	for _, c := range cases {
		x, y, blur, spread, col, ok := r.shadow(c.v, 10)
		if ok != c.ok || ok && (x != c.x || y != c.y || blur != c.blur || spread != c.spread || col != c.c) {
			t.Errorf("shadow(%q) = %v %v %v %v %v %v，要 %v %v %v %v %v %v", c.v, x, y, blur, spread, col, ok, c.x, c.y, c.blur, c.spread, c.c, c.ok)
		}
	}
}
