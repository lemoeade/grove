package css

import "testing"

// parseNth 读 :nth-*() 的参数：关键字、纯数、an+b 的各种写法（带空白、带符号），读不出的给 false。
func TestParseNth(t *testing.T) {
	cases := []struct {
		in   string
		a, b int
		ok   bool
	}{
		{"odd", 2, 1, true},
		{"EVEN", 2, 0, true},
		{"3", 0, 3, true},
		{"+5", 0, 5, true},
		{"-2", 0, -2, true},
		{"n", 1, 0, true},
		{"+n", 1, 0, true},
		{"-n+3", -1, 3, true},
		{"2n+1", 2, 1, true},
		{"2n + 1", 2, 1, true},
		{" 3n - 2 ", 3, -2, true},
		{"0n+4", 0, 4, true},
		{"10N", 10, 0, true},
		{"", 0, 0, false},
		{"x", 0, 0, false},
		{"n-", 0, 0, false},
		{"2n+", 0, 0, false},
		{"2n1", 0, 0, false},
		{"1.5n", 0, 0, false},
		{"--n", 0, 0, false},
		{"2n of .x", 0, 0, false},
	}
	for _, c := range cases {
		a, b, ok := parseNth(c.in)
		if ok != c.ok || ok && (a != c.a || b != c.b) {
			t.Errorf("parseNth(%q) = %d, %d, %v，要 %d, %d, %v", c.in, a, b, ok, c.a, c.b, c.ok)
		}
	}
}

// nthMatch：第 k 个（从 1 数）中不中 an+b，n 取 0、1、2……；a 为负时只中前几个。
func TestNthMatch(t *testing.T) {
	cases := []struct {
		a, b, k int
		want    bool
	}{
		{2, 1, 1, true},
		{2, 1, 2, false},
		{2, 1, 5, true},
		{2, 0, 4, true},
		{0, 3, 3, true},
		{0, 3, 4, false},
		{1, 0, 7, true},
		{1, 3, 2, false}, // n+3 从第 3 个起
		{1, 3, 3, true},
		{-1, 3, 1, true}, // -n+3 只中前 3 个
		{-1, 3, 3, true},
		{-1, 3, 4, false},
		{3, -2, 1, true}, // 3n-2：1、4、7
		{3, -2, 4, true},
		{3, -2, 3, false},
		{2, 5, 3, false},
		{-2, 5, 3, true}, // -2n+5：5、3、1
		{-2, 5, 7, false},
		{-2, 5, 2, false},
	}
	for _, c := range cases {
		if got := nthMatch(c.a, c.b, c.k); got != c.want {
			t.Errorf("nthMatch(%d, %d, %d) = %v，要 %v", c.a, c.b, c.k, got, c.want)
		}
	}
}

// 选择器里的转义、属性选择器的引号和 i / s 标记、伪类的大小写和容错。
func TestSelectorSyntax(t *testing.T) {
	cases := []struct {
		sel   string
		attrs string // 给 el 的属性；要空格的用 extra
		extra map[string]string
		want  bool
	}{
		// 转义
		{`.\31 23`, "class=123", nil, true},
		{`.\31 23`, "class=1", nil, false},
		{`#\#x`, "id=#x", nil, true},
		{`.a\.b`, "class=a.b", nil, true},
		{`.a\.b`, "class=a", nil, false},
		{`.\E9 t\E9`, "class=été", nil, true},
		{`.--x`, "class=--x", nil, true},
		{`.-foo`, "class=-foo", nil, true},
		// 属性
		{`[title='a b']`, "", map[string]string{"title": "a b"}, true},
		{`[title="a\"b"]`, "", map[string]string{"title": `a"b`}, true},
		{`[ data-k = v ]`, "data-k=v", nil, true},
		{`[DATA-K]`, "data-k=v", nil, true},
		{`[colspan=2]`, "colspan=2", nil, true},
		{`[type=TEXT i]`, "type=text", nil, true},
		{`[type=TEXT I]`, "type=text", nil, true},
		{`[type=TEXT s]`, "type=text", nil, false},
		{`[type=TEXT]`, "type=text", nil, false},
		{`[a=""]`, "", map[string]string{"a": ""}, true},
		{`[a^=""]`, "", map[string]string{"a": "x"}, false},
		{`[a$=""]`, "", map[string]string{"a": "x"}, false},
		{`[a*=""]`, "", map[string]string{"a": "x"}, false},
		{`[a~=""]`, "", map[string]string{"a": "x"}, false},
		{`[lang|=en]`, "lang=en", nil, true},
		{`[lang|=en]`, "lang=en-GB", nil, true},
		{`[lang|=en]`, "lang=english", nil, false},
		{`[a]`, "", nil, false},
		// 伪类：名字不分大小写、:matches / :-webkit-any 是 :is 的别名
		{`p:NTH-CHILD(ODD)`, "", nil, true},
		{`p:FIRST-CHILD`, "", nil, true},
		{`:matches(.a, .b)`, "class=b", nil, true},
		{`:-webkit-any(.a)`, "class=a", nil, true},
		{`[checked]:checked`, "checked", nil, true},
		{`:disabled`, "", nil, false},
		// :is 里认不出的那个跳过，别的照常
		{`:is(.x, ::after, .y)`, "class=y", nil, true},
		{`:is(::after)`, "class=y", nil, false},
		// :not 里是永远不中的伪类：:not 永远成立
		{`p:not(:hover)`, "", nil, true},
		// :not 里有伪元素：整条永远不中
		{`p:not(::before)`, "", nil, false},
		// 认得出但预览里不成立的
		{`p:hover`, "", nil, false},
		{`p:focus-visible`, "", nil, false},
		{`p::selection`, "", nil, false},
		{`p::-webkit-scrollbar`, "", nil, false},
	}
	for _, c := range cases {
		e := el("p", c.attrs)
		for k, v := range c.extra {
			e.attrs[k] = v
		}
		el("div", "", e) // 有父元素：不是 :root
		sel, ok := parseSelector(c.sel)
		if !ok {
			t.Errorf("parseSelector(%q) 读不出", c.sel)
			continue
		}
		if got := sel.match(e); got != c.want {
			t.Errorf("%q 对 %v = %v，要 %v", c.sel, e.attrs, got, c.want)
		}
	}
}

// 这些都读不出：整条选择器作废（在列表里时只丢这一个，见 TestParseRecovery）。
func TestSelectorInvalid(t *testing.T) {
	for _, bad := range []string{
		`.-1`, `.1a`, `#1`, `.`, `p.`,
		`[a="x]`, `[a=x y]`, `[a x]`, `[a=x i j]`, `[a==x]`, `[]`,
		`:first-child(1)`, `:root(x)`, `:nth-child`, `:not`, `:is`,
		`p::before::after`, `p::after(x)`, `p::before.x`, `p::before#x`, `p::before[x]`,
		`p:`, `p::`, `a b >`, `a ++ b`, `a > + b`,
	} {
		if _, ok := parseSelector(bad); ok {
			t.Errorf("parseSelector(%q) 应该读不出", bad)
		}
	}
	// 伪元素后面接伪类读得出，但永远不中。
	sel, ok := parseSelector("p::before:hover")
	if !ok || !sel.never {
		t.Errorf("p::before:hover：ok=%v", ok)
	}
	// 伪元素不在最后一段：读得出，永远不中。
	if sel, ok := parseSelector("p::before span"); ok && sel.match(el("span", "")) {
		t.Error("p::before span 不该中")
	}
}

// 层叠里的优先级：:where() 是 0，:is() / :not() 取里面最高的；选择器列表拆开后各算各的。
func TestCascadeSpecificity(t *testing.T) {
	cases := []struct {
		name, css, tag, attrs, prop, want string
	}{
		{":where 是 0，后来的标签选择器赢", `:where(#i) p { color: red } p { color: blue }`, "p", "", "color", "blue"},
		{":where 是 0，输给前面的标签选择器", `p { color: blue } :where(#i) { color: red }`, "p", "id=i", "color", "blue"},
		{":is 取里面的 id", `:is(#i, p) { color: red } p.a[data-x] { color: blue }`, "p", "id=i class=a data-x=1", "color", "red"},
		{":not 取里面的类", `p:not(.x) { color: red } p { color: blue }`, "p", "", "color", "red"},
		{":not 和同优先级的比先后", `p:not(.x) { color: red } p.q { color: blue }`, "p", "class=q", "color", "blue"},
		{"列表拆开各算各的", `.c { color: blue } p, .zz { color: red }`, "p", "class=c", "color", "blue"},
		{"列表里高的那个中了", `p, #i { color: red } .c { color: blue }`, "p", "id=i class=c", "color", "red"},
		{"!important 不看优先级", `p { color: red !important } #i { color: blue }`, "p", "id=i", "color", "red"},
		{"都 !important 再看优先级", `#i { color: blue !important } p { color: red !important }`, "p", "id=i", "color", "blue"},
		{"作者的 * 也压过 UA 的 em", `* { font-style: normal }`, "em", "", "font-style", "normal"},
		{"作者的 * 压过 UA 的 p 外边距", `* { margin-top: 5px }`, "p", "", "margin-top", "5px"},
		{"表现属性输给作者的 *", `* { text-align: left }`, "td", "align=right", "text-align", "left"},
	}
	for _, c := range cases {
		e := el(c.tag, c.attrs)
		el("div", "", e)
		if got := styleOf(ParseSheet(c.css), e, "").Get(c.prop); got != c.want {
			t.Errorf("%s：%s = %q，要 %q", c.name, c.prop, got, c.want)
		}
	}
}
