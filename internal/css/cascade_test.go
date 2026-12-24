package css

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 坏 CSS 只丢坏的那一块：嵌套的 @ 规则整块跳过、引号里的花括号和注释不算、没收尾的注释吞掉后面的、
// 多出来的 } 和 ; 跳过、选择器列表里读不出的那个跳过。
func TestParseRecovery(t *testing.T) {
	cases := []struct {
		name, css string
		e         *node
		prop      string
		want      string
	}{
		{"嵌套的 @media 整块跳过", `@media screen { @supports (x) { .a { color: red } } .b { color: red } } .c { color: green }`,
			el("p", "class=a"), "color", ""},
		{"嵌套的 @media 后面照常", `@media screen { @supports (x) { .a { color: red } } .b { color: red } } .c { color: green }`,
			el("p", "class=c"), "color", "green"},
		{"值里引号中的 } 不收尾", `.a { content: "}"; color: red } .b { color: blue }`, el("p", "class=a"), "color", "red"},
		{"值里引号中的 } 之后的规则照常", `.a { content: "}"; color: red } .b { color: blue }`, el("p", "class=b"), "color", "blue"},
		{"选择器引号里的 {", `[title="{"] { color: red } .b { color: blue }`, el("p", "title={"), "color", "red"},
		{"引号里的注释留着", `.a { content: "/* x */"; color: red }`, el("p", "class=a"), "content", `"/* x */"`},
		{"没收尾的注释吞掉后面的", `.a { color: red } /* .b { color: blue }`, el("p", "class=b"), "color", ""},
		{"没收尾的注释前面的照常", `.a { color: red } /* .b { color: blue }`, el("p", "class=a"), "color", "red"},
		{"开头多出来的 }", `} ; .a { color: red }`, el("p", "class=a"), "color", "red"},
		{"中间多出来的 }", `.a { color: red } } .b { color: blue }`, el("p", "class=b"), "color", "blue"},
		{"选择器列表里坏的那个跳过", `.a, p..x, .b { color: red }`, el("p", "class=b"), "color", "red"},
		{"@import 的 url() 里有分号", `@import url(a;b.css); .a { color: red }`, el("p", "class=a"), "color", "red"},
		{"@import 的引号里有花括号", `@import "a{b.css"; .a { color: red }`, el("p", "class=a"), "color", "red"},
		{"坏声明不连累同一块的别的", `.a { color: ; margin-top: 3px; 5px; padding-top 2px; font-weight: bold }`,
			el("p", "class=a"), "margin-top", "3px"},
		{"坏声明后面的照常", `.a { color: ; margin-top: 3px; 5px; padding-top 2px; font-weight: bold }`,
			el("p", "class=a"), "font-weight", "700"},
		{"没冒号的那条跳过", `.a { padding-top 2px }`, el("div", "class=a"), "padding-top", ""},
		{"! important 中间有空格", `.a { color: red ! important } #i { color: blue }`, el("p", "class=a id=i"), "color", "red"},
		{"!IMPORTANT 大写", `.a { color: red !IMPORTANT } #i { color: blue }`, el("p", "class=a id=i"), "color", "red"},
		{"属性名大写", `.a { COLOR: Red }`, el("p", "class=a"), "color", "Red"},
		{"自定义属性名分大小写", `.a { --Brand: red; --brand: blue; color: var(--Brand) }`, el("p", "class=a"), "color", "red"},
	}
	for _, c := range cases {
		el("div", "", c.e)
		if got := styleOf(ParseSheet(c.css), c.e, "").Get(c.prop); got != c.want {
			t.Errorf("%s：%s = %q，要 %q", c.name, c.prop, got, c.want)
		}
	}
}

// var()：后备里可以有逗号、可以是空的；可以用在简写里；引用不到时按 unset（会继承的属性跟父元素）；
// --x: initial 去掉继承来的值；!important 的自定义属性照层叠的规矩赢；继承下来的是父元素算好的值。
func TestVarResolution(t *testing.T) {
	sh := ParseSheet(`
		.p { color: navy; --a: 1px; --b: var(--a); --pc: red }
		.fb { font-family: var(--f, "A B", serif, monospace) }
		.sh { --m: 1px 2px; margin: var(--m); --w: 3px; border: var(--w) dashed var(--nope, teal) }
		.miss { color: var(--nope); padding-top: var(--nope) }
		.case { --X: red; color: var(--x, green) }
		.init { --pc: initial; color: var(--pc, teal) }
		.uns { --pc: unset; color: var(--pc, teal) }
		.imp { --c: red !important } .imp.b { --c: blue } .imp { color: var(--c) }
		.redef { --a: 5px; padding-left: var(--b); padding-right: var(--a) }
		.upper { --c: lime; color: VAR(--c) }
		.space { --c:   lime  ; color: var( --c ) }
		.nested { color: var(--n1, var(--n2, var(--n3, olive))) }
		.ws { --empty: ; margin: var(--empty) 4px }
		.empty { --empty: ; color: var(--empty); margin-top: var(--empty) }
	`)
	cases := []struct {
		cls, style string
		want       map[string]string
		absent     []string
	}{
		{cls: "fb", want: map[string]string{"font-family": `"A B", serif, monospace`}},
		{cls: "sh", want: map[string]string{"margin-top": "1px", "margin-right": "2px", "margin-left": "2px",
			"border-top-width": "3px", "border-top-style": "dashed", "border-top-color": "teal"}},
		// 引用不到：color 继承父元素的 navy；padding 不继承，是初始值 0
		{cls: "miss", want: map[string]string{"color": "navy", "padding-top": "0"}},
		{cls: "case", want: map[string]string{"color": "green"}},
		{cls: "init", want: map[string]string{"color": "teal"}, absent: []string{"--pc"}},
		{cls: "uns", want: map[string]string{"color": "red", "--pc": "red"}},
		{cls: "imp b", want: map[string]string{"color": "red"}},
		// --b 在父元素那里就算好了（1px），子元素改 --a 不影响它
		{cls: "redef", want: map[string]string{"padding-left": "1px", "padding-right": "5px", "--b": "1px"}},
		{cls: "upper", want: map[string]string{"color": "lime"}},
		{cls: "space", want: map[string]string{"color": "lime"}},
		{cls: "nested", want: map[string]string{"color": "olive"}},
		{cls: "ws", want: map[string]string{"margin-top": "4px", "margin-right": "4px"}},
		// 换出来什么都没有：等于没写
		{cls: "empty", want: map[string]string{"color": "navy", "margin-top": "0"}},
		// inline 的自定义属性压过样式表的
		{cls: "upper", style: "--c: fuchsia", want: map[string]string{"color": "fuchsia"}},
	}
	for _, c := range cases {
		k := el("div", "")
		k.attrs["class"] = c.cls
		if c.style != "" {
			k.attrs["style"] = c.style
		}
		el("section", "class=p", k)
		st := styleOf(sh, k, "")
		for p, v := range c.want {
			if got := st.Get(p); got != v {
				t.Errorf(".%s style=%q：%s = %q，要 %q（%v）", c.cls, c.style, p, got, v, dump(st))
			}
		}
		for _, p := range c.absent {
			if st.Has(p) {
				t.Errorf(".%s：不该有 %s（%q）", c.cls, p, st.Get(p))
			}
		}
	}
}

// 一长串互相引用的变量（不成环）都解得出来，和 map 的遍历顺序无关。
func TestVarChain(t *testing.T) {
	css := ":root { --v0: 1px"
	for i := 1; i <= 40; i++ {
		css += "; --v" + itoa(i) + ": var(--v" + itoa(i-1) + ")"
	}
	css += " } p { margin-top: var(--v40) }"
	sh := ParseSheet(css)
	for range 20 {
		p := el("p", "")
		el("html", "", p)
		if got := styleOf(sh, p, "").Get("margin-top"); got != "1px" {
			t.Fatalf("40 层的链：%q", got)
		}
	}
}

// 每层翻倍的变量（billion laughs）：超过 MaxVarLen 的作废、引用它的跟着作废（有后备的用后备），不会展开成几 GB。
func TestVarExpansionBomb(t *testing.T) {
	css := ":root { --a0: 0123456789"
	for i := 1; i <= 40; i++ {
		css += "; --a" + itoa(i) + ": var(--a" + itoa(i-1) + ")var(--a" + itoa(i-1) + ")"
	}
	css += " } p { content: var(--a40); width: var(--a40, 3px); height: var(--a5) }"
	sh := ParseSheet(css)
	p := el("p", "")
	el("html", "", p)
	st := styleOf(sh, p, "")
	if st.Has("--a40") || st.Has("--a20") {
		t.Error("超长的变量该作废")
	}
	if got := st.Get("--a11"); len(got) != 10<<11 {
		t.Errorf("上限以内的照常：--a11 %d 字节", len(got))
	}
	if got := st.Get("width"); got != "3px" {
		t.Errorf("引用作废的变量该用后备：%q", got)
	}
	if got := st.Get("height"); len(got) != 320 {
		t.Errorf("--a5：%d 字节", len(got))
	}
	for _, k := range st.Props() {
		if v := st.Get(k); len(v) > MaxVarLen {
			t.Errorf("%s 有 %d 字节", k, len(v))
		}
	}
}

// 继承来的自定义属性不是每个元素抄一份：:root 上两千个变量、下面两千个元素，以前每个元素抄两张两千条的 map
// （一共八百万条、几百 MB），现在都指着 :root 的那一层。元素自己定了的只存自己定的。
func TestCustomPropsShared(t *testing.T) {
	const n = 2000
	var b strings.Builder
	b.WriteString(":root {")
	for i := range n {
		b.WriteString(" --a" + itoa(i) + ": " + itoa(i) + "px;")
	}
	b.WriteString(" } .own { --mine: var(--a7); --a3: 99px } .cut { --a5: initial } p { width: var(--a1999) }")
	sh := ParseSheet(b.String())
	kids := make([]*node, n)
	for i := range kids {
		kids[i] = el("p", "")
	}
	inner := el("i", "")
	own := el("div", "class=own", inner)
	cut := el("div", "class=cut", el("b", ""))
	root := el("html", "", append(kids, own, cut)...)

	rootSt := Compute(sh, root, "", nil, nil, 16)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	sts := make([]*Style, n)
	for i, k := range kids {
		sts[i] = Compute(sh, k, "", nil, rootSt, 16)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 32<<20 {
		t.Errorf("算 %d 个元素的样式分配了 %d MB：继承来的 %d 个变量不该每个元素抄一份", n, got>>20, n)
	}
	for i, st := range sts {
		if st.vars != rootSt.vars {
			t.Fatalf("第 %d 个元素没定自定义属性，该共用 :root 的那一层", i)
		}
		if st.Get("--a42") != "42px" || st.Get("width") != "1999px" || st.Has("--nope") {
			t.Fatalf("第 %d 个元素：--a42 = %q，width = %q", i, st.Get("--a42"), st.Get("width"))
		}
	}
	if got := len(rootSt.Props()); got < n {
		t.Errorf("Props 该带着自定义属性：%d 个", got)
	}

	// 自己定了的：只存自己那两个，别的还是 :root 的；子元素共用它的。
	os := Compute(sh, own, "", nil, rootSt, 16)
	if os.vars == rootSt.vars || os.vars.up != rootSt.vars || len(os.vars.set) != 2 {
		t.Fatalf("定了两个的元素该在 :root 上面加一层两条的：%+v", os.vars)
	}
	if os.Get("--mine") != "7px" || os.Get("--a3") != "99px" || os.Get("--a4") != "4px" {
		t.Errorf("--mine = %q，--a3 = %q，--a4 = %q", os.Get("--mine"), os.Get("--a3"), os.Get("--a4"))
	}
	is := Compute(sh, inner, "", nil, os, 16)
	if is.vars != os.vars || is.Get("--a3") != "99px" {
		t.Errorf("子元素该共用父元素的那一层：--a3 = %q", is.Get("--a3"))
	}
	if rootSt.Get("--a3") != "3px" || rootSt.Has("--mine") {
		t.Errorf("子元素定的不能改到 :root：--a3 = %q", rootSt.Get("--a3"))
	}
	// initial 挡住继承来的，子元素也看不到；别的照旧。
	cs := Compute(sh, cut, "", nil, rootSt, 16)
	bs := Compute(sh, cut.kids[0], "", nil, cs, 16)
	if cs.Has("--a5") || bs.Has("--a5") || bs.Get("--a6") != "6px" {
		t.Errorf("--a5: initial 该没有：%q / %q，--a6 = %q", cs.Get("--a5"), bs.Get("--a5"), bs.Get("--a6"))
	}
	if slices.Contains(bs.Props(), "--a5") {
		t.Error("Props 不该有作废的 --a5")
	}
	// Set 不改共用的那一层。
	sts[0].Set("--a42", "x")
	if sts[0].Get("--a42") != "x" || sts[1].Get("--a42") != "42px" || rootSt.Get("--a42") != "42px" {
		t.Errorf("Set 改到了共用的：%q / %q", sts[1].Get("--a42"), rootSt.Get("--a42"))
	}
}

// 一层套一层、每层都定自己的变量：链不会越来越长（超过 maxVarDepth 压成一层），值照样对；
// 定的值跟继承来的一样的（* { --same: 1 }）不加层。
func TestCustomPropsDeepChain(t *testing.T) {
	sh := ParseSheet("* { --same: 1 }")
	const depth = 200
	var st *Style
	var top *varScope
	for i := range depth {
		n := el("div", "")
		st = Compute(sh, n, "", ParseDecls("--d"+itoa(i)+": "+itoa(i)+"; --last: "+itoa(i)), st, 16)
		if st.vars.depth > maxVarDepth {
			t.Fatalf("第 %d 层：链有 %d 层", i, st.vars.depth)
		}
		if i == 0 {
			top = st.vars
		}
	}
	if st.Get("--d0") != "0" || st.Get("--d123") != "123" || st.Get("--last") != itoa(depth-1) || st.Get("--same") != "1" {
		t.Errorf("--d0 = %q，--d123 = %q，--last = %q，--same = %q", st.Get("--d0"), st.Get("--d123"), st.Get("--last"), st.Get("--same"))
	}
	if got := len(st.vars.all()); got != depth+2 { // --d0…--d199、--last、--same
		t.Errorf("自定义属性有 %d 个", got)
	}
	plain := Compute(sh, el("p", ""), "", nil, &Style{vars: top}, 16)
	if plain.vars != top {
		t.Error("* { --same: 1 } 跟继承来的一样，不该加层")
	}

	// 链满了的祖先下面的兄弟：压成一层的是祖先（一次，大家共用），每个兄弟只存自己定的那一个
	var deep *Style
	for i := range maxVarDepth {
		deep = Compute(nil, el("div", ""), "", ParseDecls("--a"+itoa(i)+": "+itoa(i)), deep, 16)
	}
	if deep.vars.depth != maxVarDepth {
		t.Fatalf("祖先的链有 %d 层，要 %d 层", deep.vars.depth, maxVarDepth)
	}
	var first *varScope
	for i := range 50 {
		sib := Compute(nil, el("p", ""), "", ParseDecls("--i: "+itoa(i)), deep, 16)
		if len(sib.vars.set) != 1 || sib.Get("--i") != itoa(i) || sib.Get("--a0") != "0" || sib.Get("--a"+itoa(maxVarDepth-1)) != itoa(maxVarDepth-1) {
			t.Fatalf("第 %d 个兄弟自己存了 %d 个，--i = %q，--a0 = %q", i, len(sib.vars.set), sib.Get("--i"), sib.Get("--a0"))
		}
		if i == 0 {
			first = sib.vars.up
		} else if sib.vars.up != first {
			t.Fatalf("第 %d 个兄弟没有共用祖先压好的那一层", i)
		}
	}
}

// 一个元素自己定的自定义属性最多 MaxCustomProps 个，按层叠的顺序数，超过的不要。
func TestCustomPropsCap(t *testing.T) {
	var b strings.Builder
	for i := range MaxCustomProps + 50 {
		b.WriteString("--p" + itoa(i) + ": " + itoa(i) + ";")
	}
	b.WriteString("--p0: again") // 已经有的名字照样能改
	st := Compute(nil, el("div", ""), "", ParseDecls(b.String()), nil, 16)
	if got := len(st.vars.all()); got != MaxCustomProps {
		t.Errorf("留了 %d 个，要 %d 个", got, MaxCustomProps)
	}
	if st.Get("--p0") != "again" || st.Get("--p"+itoa(MaxCustomProps-1)) == "" || st.Has("--p"+itoa(MaxCustomProps)) {
		t.Errorf("--p0 = %q，第 %d 个有没有：%v", st.Get("--p0"), MaxCustomProps, st.Has("--p"+itoa(MaxCustomProps)))
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

// 成环的自定义属性全部作废，后备也救不回来（CSS Variables §2.3）；结果每次都一样，不看 map 的遍历顺序。
func TestVarCycleDeterministic(t *testing.T) {
	sh := ParseSheet(`
		.two { --a: var(--b, 1px); --b: var(--a); width: var(--a, 7px); height: var(--b, 8px) }
		.self { --s: var(--s, 2px); width: var(--s, 9px) }
		.three { --x: var(--y, 1px); --y: var(--z, 2px); --z: var(--x, 3px); --ok: var(--w, 4px); --w: 5px;
			width: var(--x, 10px); height: var(--ok) }
	`)
	cases := []struct {
		cls    string
		want   map[string]string
		absent []string
	}{
		{"two", map[string]string{"width": "7px", "height": "8px"}, []string{"--a", "--b"}},
		{"self", map[string]string{"width": "9px"}, []string{"--s"}},
		// 不在环上的照常：--ok 引用的 --w 解得出来
		{"three", map[string]string{"width": "10px", "height": "5px", "--w": "5px"}, []string{"--x", "--y", "--z"}},
	}
	for range 50 {
		for _, c := range cases {
			st := styleOf(sh, el("div", "class="+c.cls), "")
			for p, v := range c.want {
				if got := st.Get(p); got != v {
					t.Fatalf(".%s：%s = %q，要 %q（%v）", c.cls, p, got, v, dump(st))
				}
			}
			for _, p := range c.absent {
				if st.Has(p) {
					t.Fatalf(".%s：成环的 %s 应该作废，现在是 %q", c.cls, p, st.Get(p))
				}
			}
		}
	}
}

// 简写展开的更多写法：几个值补齐、读不出的整条不要、wide 关键字给每个长写法、旧名字。
func TestShorthandsMore(t *testing.T) {
	cases := []struct {
		decl string
		want map[string]string // 值为 "-" 表示不该有
	}{
		{"margin: 1px 2px 3px 4px", map[string]string{"margin-top": "1px", "margin-right": "2px", "margin-bottom": "3px", "margin-left": "4px"}},
		{"margin: 1px 2px 3px 4px 5px", map[string]string{"margin-top": "-"}},
		{"margin: auto", map[string]string{"margin-left": "auto", "margin-right": "auto"}},
		{"padding: 0 1em", map[string]string{"padding-top": "0", "padding-right": "1em", "padding-bottom": "0", "padding-left": "1em"}},
		{"border-radius: 1px 2px 3px / 4px 5px", map[string]string{
			"border-top-left-radius": "1px 4px", "border-top-right-radius": "2px 5px",
			"border-bottom-right-radius": "3px 4px", "border-bottom-left-radius": "2px 5px"}},
		{"border-radius: 1px 2px 3px 4px 5px", map[string]string{"border-top-left-radius": "-"}},
		{"border: none", map[string]string{"border-top-style": "none", "border-top-width": "medium", "border-top-color": "currentcolor"}},
		{"border: 1px solid red 2px", map[string]string{"border-top-width": "-"}},
		{"border: 50% solid", map[string]string{"border-top-width": "-"}},
		{"border: 0 solid", map[string]string{"border-top-width": "0"}},
		{"border: red 2px dotted", map[string]string{"border-left-width": "2px", "border-left-style": "dotted", "border-left-color": "red"}},
		{"border-bottom: thin solid", map[string]string{"border-bottom-width": "thin", "border-top-width": "-"}},
		{"outline: 1px dashed blue", map[string]string{"outline-width": "1px", "outline-style": "dashed", "outline-color": "blue"}},
		{"background: url(a.png), #123", map[string]string{"background-color": "#123", "background-image": "url(a.png)"}},
		{"background: #123, url(a.png)", map[string]string{"background-color": "transparent", "background-image": "url(a.png)"}},
		{"background: radial-gradient(circle, red, blue)", map[string]string{"background-color": "red"}},
		{"background: none", map[string]string{"background-color": "transparent", "background-image": "none"}},
		{"font: 12px / 1.4 serif", map[string]string{"font-size": "12px", "line-height": "1.4", "font-family": "serif"}},
		{"font: 12px /1.4 serif", map[string]string{"line-height": "1.4"}},
		{"font: 12px/ 1.4 serif", map[string]string{"line-height": "1.4"}},
		{"font: 600 small-caps 1rem mono", map[string]string{"font-weight": "600", "font-variant": "small-caps", "font-size": "16px", "font-family": "mono"}},
		{"font: oblique condensed large serif", map[string]string{"font-style": "oblique", "font-size": "19.2px"}},
		{"font: italic 12px", map[string]string{"font-style": "-"}},
		{"font: bold serif", map[string]string{"font-family": "-"}},
		{"font: 12px/", map[string]string{"font-size": "16px"}},
		{"gap: 1px 2px 3px", map[string]string{"row-gap": "-"}},
		{"grid-gap: 2px", map[string]string{"row-gap": "2px", "column-gap": "2px"}},
		{"grid-row-gap: 3px", map[string]string{"row-gap": "3px"}},
		{"flex: 1 30px", map[string]string{"flex-grow": "1", "flex-shrink": "1", "flex-basis": "30px"}},
		{"flex: 2 3", map[string]string{"flex-grow": "2", "flex-shrink": "3", "flex-basis": "0%"}},
		{"flex: content", map[string]string{"flex-grow": "1", "flex-basis": "content"}},
		{"flex: a b", map[string]string{"flex-grow": "-"}},
		{"flex: 1 2 3 4", map[string]string{"flex-grow": "-"}},
		{"place-items: center", map[string]string{"align-items": "center", "justify-items": "center"}},
		{"place-content: space-between end", map[string]string{"align-content": "space-between", "justify-content": "end"}},
		{"text-decoration: none", map[string]string{"text-decoration-line": "none"}},
		{"text-decoration: underline overline 2px", map[string]string{"text-decoration-line": "underline overline", "text-decoration-thickness": "2px"}},
		{"text-decoration: underline bogus", map[string]string{"text-decoration-line": "-"}},
		{"-webkit-text-decoration: line-through", map[string]string{"text-decoration-line": "line-through"}},
		{"list-style: none inside", map[string]string{"list-style-type": "none", "list-style-position": "inside"}},
		{"list-style: url(x.png) circle", map[string]string{"list-style-type": "circle", "list-style-image": "url(x.png)"}},
		{"list-style: inside", map[string]string{"list-style-type": "disc"}},
		{"overflow: hidden", map[string]string{"overflow-x": "hidden", "overflow-y": "hidden"}},
		{"overflow: a b c", map[string]string{"overflow-x": "-"}},
		{"grid-row: 2", map[string]string{"grid-row-start": "2", "grid-row-end": "auto"}},
		{"grid-column: span 2 / -1", map[string]string{"grid-column-start": "span 2", "grid-column-end": "-1"}},
		{"grid-column: 2 /", map[string]string{"grid-column-start": "-", "grid-column-end": "-"}},
		{"inset: 1px 2px", map[string]string{"top": "1px", "right": "2px", "bottom": "1px", "left": "2px"}},
	}
	for _, c := range cases {
		e := el("div", "")
		e.attrs["style"] = c.decl
		st := styleOf(nil, e, "")
		for p, v := range c.want {
			if v == "-" {
				if st.Has(p) {
					t.Errorf("%q：不该有 %s（%q）", c.decl, p, st.Get(p))
				}
				continue
			}
			if got := st.Get(p); got != v {
				t.Errorf("%q：%s = %q，要 %q（%v）", c.decl, p, got, v, dump(st))
			}
		}
	}
}

// 简写写 inherit / initial / unset 时每个长写法都照它算。
func TestShorthandWideKeywords(t *testing.T) {
	sh := ParseSheet(`
		.p { margin: 3px 4px; border: 2px solid red; list-style: square inside; font-weight: 700 }
		.inh { margin: inherit; border-left: inherit }
		.ini { list-style: initial; font: initial; color: red }
		.uns { list-style: unset; margin: unset }
	`)
	get := func(cls string) *Style {
		k := el("div", "class="+cls)
		el("div", "class=p", k)
		return styleOf(sh, k, "")
	}
	expect := func(st *Style, kv ...string) {
		t.Helper()
		for i := 0; i < len(kv); i += 2 {
			if got := st.Get(kv[i]); got != kv[i+1] {
				t.Errorf("%s = %q，要 %q（%v）", kv[i], got, kv[i+1], dump(st))
			}
		}
	}
	expect(get("inh"), "margin-top", "3px", "margin-right", "4px", "border-left-width", "2px", "border-left-color", "red")
	if get("inh").Has("border-top-width") {
		t.Error("border-left: inherit 不该带上别的边")
	}
	expect(get("ini"), "list-style-type", "disc", "list-style-position", "outside", "font-weight", "400", "font-size", "16px")
	// unset：list-style 会继承，跟父元素；margin 不继承，是初始值
	expect(get("uns"), "list-style-type", "square", "list-style-position", "inside", "margin-top", "0")
}

// finish 里的换算：font-weight 的相对值、字号关键字按根字号、line-height 的 rem、fill / stroke 的 currentcolor、
// 读不出的字号跟父元素。
func TestFinishComputed(t *testing.T) {
	cases := []struct {
		parent, style, prop, want string
	}{
		{"font-weight: 600", "font-weight: bolder", "font-weight", "900"},
		{"font-weight: 300", "font-weight: bolder", "font-weight", "400"},
		{"font-weight: 800", "font-weight: lighter", "font-weight", "700"},
		{"font-weight: 600", "font-weight: lighter", "font-weight", "400"},
		{"font-weight: 600", "font-weight: 0", "font-weight", "600"},
		{"font-weight: 600", "font-weight: 1001", "font-weight", "600"},
		{"font-weight: 600", "font-weight: 950", "font-weight", "950"},
		{"font-weight: 600", "font-weight: normal", "font-weight", "400"},
		{"font-size: 20px", "font-size: xxx-large", "font-size", "48px"},
		{"font-size: 20px", "font-size: medium", "font-size", "16px"},
		{"font-size: 20px", "font-size: larger", "font-size", "24px"},
		{"font-size: 20px", "font-size: -3px", "font-size", "20px"},
		{"font-size: 20px", "font-size: 10vw", "font-size", "20px"},
		{"font-size: 20px", "font-size: initial", "font-size", "16px"},
		{"font-size: 20px", "font-size: inherit", "font-size", "20px"},
		{"font-size: 20px", "line-height: 2rem", "line-height", "32px"},
		{"font-size: 20px", "font-size: 10px; line-height: 2em", "line-height", "20px"},
		{"font-size: 20px", "line-height: normal", "line-height", "normal"},
		{"color: navy", "fill: currentcolor; stroke: currentColor", "fill", "navy"},
		{"color: navy", "fill: currentcolor; stroke: currentColor", "stroke", "navy"},
		{"color: navy", "color: inherit", "color", "navy"},
		{"", "color: inherit", "color", ""},
		{"text-align: center", "text-align: initial", "text-align", "start"},
		{"padding-top: 4px", "padding-top: inherit", "padding-top", "4px"},
		{"", "padding-top: inherit", "padding-top", "0"},
		{"", "display: initial", "display", "inline"},
	}
	for _, c := range cases {
		k := el("span", "")
		k.attrs["style"] = c.style
		p := el("div", "", k)
		p.attrs["style"] = c.parent
		if got := styleOf(nil, k, "").Get(c.prop); got != c.want {
			t.Errorf("父 %q，子 %q：%s = %q，要 %q", c.parent, c.style, c.prop, got, c.want)
		}
	}
}

// Style 的 Set / Props：Props 按名字排好，Set 到 nil 的 props 也行。
func TestStyleSetProps(t *testing.T) {
	var s Style
	s.Set("z-index", "1")
	s.Set("color", "red")
	s.Set("--x", "1")
	if got := s.Props(); !slices.Equal(got, []string{"--x", "color", "z-index"}) {
		t.Errorf("Props = %q", got)
	}
	if !s.Has("color") || s.Get("color") != "red" || s.Has("margin") {
		t.Errorf("Has / Get：%v", dump(&s))
	}
	s.Set("font-size", "1.5em")
	if s.FontPx() != 0 {
		t.Errorf("没换成 px 的字号 FontPx 应为 0：%v", s.FontPx())
	}
}

// var() 前面有大小写映射不保长度的字：Ⱥ 小写多一个字节、K（开尔文）少两个。以前拿小写副本的下标切原串，
// 前者越界 panic、后者换错地方。
func TestSubstituteNonASCII(t *testing.T) {
	look := func(name string) (string, bool) { return "red", name == "--a" }
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"Ⱥxvar(", "Ⱥxvar(", true},
		{"Ⱥ var(--a)", "Ⱥ red", true},
		{"Ⱥ VAR(--a) x", "Ⱥ red x", true},
		{"K var(--a)", "K red", true},
		{"KKK var(--a) var(--b, blue)", "KKK red blue", true},
	} {
		steps := maxVarSteps
		got, ok := substitute(c.in, look, 0, &steps)
		if got != c.want || ok != c.ok {
			t.Errorf("substitute(%q) = %q, %v；应是 %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// PoC：<200B 的 var() 拼接炸弹曾因非法二次替换引发 O(k^15) CPU 耗尽；
// 移除二次替换、加共享步数预算与递归深度上限后瞬间完成，且引号里的 "var(--foo)" 照原样保留。
func TestVarConcatBombAndQuotedStrings(t *testing.T) {
	// 拼接出 "var(--x)var(--x)var(--x)..." 的值：CSS 变量不二次替换，绝不能递归展开
	bomb := `:root { --v: va; --r: r(--x); --x: var(--v)var(--r)var(--v)var(--r)var(--v)var(--r)var(--v)var(--r) }` +
		` p { content: var(--x); color: var(--x, red) }`
	if len(bomb) >= 200 {
		t.Fatalf("PoC 长度 %d", len(bomb))
	}
	sh := ParseSheet(bomb)
	start := testutil.CPUTime(t)
	p := el("p", "")
	el("html", "", p)
	st := styleOf(sh, p, "")
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(50*time.Millisecond) {
		t.Fatalf("var() 拼接炸弹花了 %v CPU", took)
	}
	if got := st.Get("content"); got != "var(--x)var(--x)var(--x)var(--x)" {
		t.Errorf("不该二次替换 var(--x)：得到 %q", got)
	}

	// 引号里的 var(--foo) 不替换
	qsh := ParseSheet(`:root { --foo: bar } p { content: "var(--foo)" 'var(--foo)' var(--foo); font-family: "var(--foo)", serif }`)
	q := el("p", "")
	el("html", "", q)
	qst := styleOf(qsh, q, "")
	if got := qst.Get("content"); got != `"var(--foo)" 'var(--foo)' bar` {
		t.Errorf("引号里的 var() 被替换了：%q", got)
	}
	if got := qst.Get("font-family"); got != `"var(--foo)", serif` {
		t.Errorf("font-family 引号里的 var() 被替换了：%q", got)
	}

	// 逆序深链（>32 层）受递归深度上限约束，不会爆栈或卡顿
	var rev strings.Builder
	rev.WriteString(":root { ")
	for i := 50; i >= 1; i-- {
		rev.WriteString("--r" + itoa(i) + ": var(--r" + itoa(i-1) + "); ")
	}
	rev.WriteString("--r0: 1px } p { width: var(--r50, 9px); height: var(--r10) }")
	rsh := ParseSheet(rev.String())
	rp := el("p", "")
	el("html", "", rp)
	rst := styleOf(rsh, rp, "")
	if rst.Has("--r50") {
		t.Error("超过 32 层逆序递归的变量应被截断作废")
	}
	if got := rst.Get("width"); got != "9px" {
		t.Errorf("超深变量应走后备：%q", got)
	}
	if got := rst.Get("height"); got != "1px" {
		t.Errorf("深度上限以内的变量照常解出：%q", got)
	}

	// 单元素大量 var() 替换受 maxVarSteps 限制
	var many strings.Builder
	many.WriteString(":root { --z: 1px } p { padding-top: ")
	for range maxVarSteps + 200 {
		many.WriteString("var(--z) ")
	}
	many.WriteString("}")
	msh := ParseSheet(many.String())
	start = testutil.CPUTime(t)
	mp := el("p", "")
	el("html", "", mp)
	_ = styleOf(msh, mp, "")
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(100*time.Millisecond) {
		t.Fatalf("大量 var() 替换花了 %v CPU", took)
	}
}

// 类名、~= 按空白切开的词比，整个词一样才算。
func TestWords(t *testing.T) {
	cases := []struct {
		s, want string
		ok      bool
	}{
		{"a b c", "b", true},
		{"  \t\ncard\r\n featured  ", "featured", true},
		{"card-body", "card", false},
		{"card", "", false},
		{"", "card", false},
	}
	for _, tc := range cases {
		if got := hasWord(tc.s, tc.want); got != tc.ok {
			t.Errorf("hasWord(%q, %q) = %v，要 %v", tc.s, tc.want, got, tc.ok)
		}
	}

	sh := ParseSheet(`.c10 { color: teal } [data-tags~="urgent"] { font-weight: bold }`)
	n := el("div", "")
	n.attrs["class"] = "c0 c1 c2 c3 c4 c5 c6 c7 c8 c9 c10"
	n.attrs["data-tags"] = "  normal\turgent\nlow "
	st := Compute(sh, n, "", nil, nil, 16)
	if st.Get("color") != "teal" || st.Get("font-weight") != "700" {
		t.Errorf("多类名或 ~= 匹配错：color=%q weight=%q", st.Get("color"), st.Get("font-weight"))
	}
}

// 没有 var() 的简写读表时就展开、有的算样式时才展开，先后照样对；自定义属性的关键字；手工造的根样式。
func TestShorthandsAndRootStyle(t *testing.T) {
	sh := ParseSheet(`
		:root { --a: 10px; --b: 20px; --same: 1; --empty: ; }
		.base { margin: 4px 8px; margin-left: 12px; border: 1px solid #112233; border-top-color: red !important }
		.base { border-top-color: blue }
		.var-override { margin: 4px 8px; margin-right: var(--a); padding: var(--b) }
		.wide { margin: inherit }
		.child-vars { --same: 1; --a: initial; --b: unset; --c: 30px }
	`)
	root := el("html", "")
	rootSt := Compute(sh, root, "", nil, nil, 16)
	if rootSt.Get("--a") != "10px" || rootSt.Get("--b") != "20px" || !rootSt.Has("--empty") || rootSt.Get("--empty") != "" {
		t.Fatalf(":root 无 var() 自定义属性错：--a=%q --b=%q --empty=%q(%v)", rootSt.Get("--a"), rootSt.Get("--b"), rootSt.Get("--empty"), rootSt.Has("--empty"))
	}

	b := el("div", "class=base")
	bst := Compute(sh, b, "", nil, rootSt, 16)
	if bst.Get("margin-top") != "4px" || bst.Get("margin-right") != "8px" || bst.Get("margin-left") != "12px" ||
		bst.Get("border-top-color") != "red" || bst.Get("border-bottom-color") != "#112233" {
		t.Fatalf("静态简写预展开层叠错：%v", dump(bst))
	}

	vo := el("div", "class=var-override")
	vost := Compute(sh, vo, "", nil, rootSt, 16)
	if vost.Get("margin-top") != "4px" || vost.Get("margin-right") != "10px" || vost.Get("padding-top") != "20px" {
		t.Fatalf("静态简写 + var() 覆盖错：%v", dump(vost))
	}

	// wide 简写（margin: inherit）
	w := el("div", "class=wide")
	wst := Compute(sh, w, "", nil, bst, 16)
	if wst.Get("margin-left") != "12px" || wst.Get("margin-top") != "4px" {
		t.Fatalf("margin: inherit 错：%v", dump(wst))
	}

	// 自定义属性：--same 去重、--a initial 遮断、--b unset 继承、--c 新增
	cv := el("div", "class=child-vars")
	cvst := Compute(sh, cv, "", nil, rootSt, 16)
	if cvst.Has("--a") || cvst.Get("--b") != "20px" || cvst.Get("--c") != "30px" || cvst.Get("--same") != "1" {
		t.Fatalf("child-vars 错：--a=%v --b=%q --c=%q --same=%q", cvst.Has("--a"), cvst.Get("--b"), cvst.Get("--c"), cvst.Get("--same"))
	}
	if _, dup := cvst.vars.set["--same"]; dup {
		t.Error("与父元素相同的 --same 不应重复存进子 varScope.set")
	}

	// Set 造的根样式，子元素照样继承（12pt 换成 px、bolder 对着 600）
	manual := &Style{}
	manual.Set("font-size", "12pt")
	manual.Set("font-weight", "600")
	if manual.FontPx() != 16 {
		t.Fatalf("12pt FontPx = %v，要 16", manual.FontPx())
	}
	kid := Compute(nil, el("span", ""), "", ParseDecls("font-weight: bolder"), manual, 14)
	if kid.Get("font-size") != "16px" || kid.FontPx() != 16 || kid.Get("font-weight") != "900" {
		t.Fatalf("手动根样式继承错：fs=%q(%v) fw=%q", kid.Get("font-size"), kid.FontPx(), kid.Get("font-weight"))
	}
	// font-size: 0px 的子元素回退到 rootPx（与原行为一致）
	zeroParent := Compute(nil, el("div", ""), "", ParseDecls("font-size: 0px"), nil, 18)
	zeroKid := Compute(nil, el("span", ""), "", nil, zeroParent, 18)
	if zeroParent.FontPx() != 0 || zeroKid.FontPx() != 18 || zeroKid.Get("font-size") != "18px" {
		t.Fatalf("font-size: 0px 继承回退错：parent=%v kid=%v(%q)", zeroParent.FontPx(), zeroKid.FontPx(), zeroKid.Get("font-size"))
	}
}

// class 里写了几万个类名（作者内容，没有上限；不同的、重复的都有）：每个桶只查一次，去重不是 O(k²)，算样式不卡。
func TestManyClasses(t *testing.T) {
	sh := ParseSheet(".a { color: red } .b { margin-top: 3px }")
	n := el("div", "")
	var cls strings.Builder
	for i := range 30000 {
		fmt.Fprintf(&cls, "c%d a ", i)
	}
	cls.WriteString("b")
	n.attrs["class"] = cls.String()
	start := testutil.CPUTime(t)
	st := styleOf(sh, n, "")
	if d := testutil.CPUTime(t) - start; d > testutil.Budget(200*time.Millisecond) {
		t.Errorf("六万个类名算了 %v CPU", d)
	}
	if st.Get("color") != "red" || st.Get("margin-top") != "3px" {
		t.Errorf("color=%q margin-top=%q", st.Get("color"), st.Get("margin-top"))
	}
}
