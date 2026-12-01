package css

import (
	"slices"
	"testing"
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
				t.Errorf(".%s style=%q：%s = %q，要 %q（%v）", c.cls, c.style, p, got, v, st.dump())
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
	for k, v := range st.props {
		if len(v) > MaxVarLen {
			t.Errorf("%s 有 %d 字节", k, len(v))
		}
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
					t.Fatalf(".%s：%s = %q，要 %q（%v）", c.cls, p, got, v, st.dump())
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
				t.Errorf("%q：%s = %q，要 %q（%v）", c.decl, p, got, v, st.dump())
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
				t.Errorf("%s = %q，要 %q（%v）", kv[i], got, kv[i+1], st.dump())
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
		t.Errorf("Has / Get：%v", s.dump())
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
		got, ok := substitute(c.in, look, 0)
		if got != c.want || ok != c.ok {
			t.Errorf("substitute(%q) = %q, %v；应是 %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
