package css

import (
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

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

// isNth：第 k 个（从 1 数）中不中 an+b，n 取 0、1、2……；a 为负时只中前几个。
func TestIsNth(t *testing.T) {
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
		if got := isNth(c.a, c.b, c.k); got != c.want {
			t.Errorf("isNth(%d, %d, %d) = %v，要 %v", c.a, c.b, c.k, got, c.want)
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
		if got := matches(sel, e); got != c.want {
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
	if sel, ok := parseSelector("p::before span"); ok && matches(sel, el("span", "")) {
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
		{":is 里的 id 和外面的加起来", `#a:is(#b, #a) { color: red } #a.x { color: blue }`, "p", "id=a class=x", "color", "red"},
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

// 数兄弟也从 budget 里扣步数；用完时不假中 :first-of-type，也不会无限扫。
func TestSiblingBudget(t *testing.T) {
	const n = 2000
	kids := make([]*node, n)
	for i := range n {
		kids[i] = el("span", "")
	}
	kids[0] = el("p", "")
	kids[n-1] = el("p", "")
	el("div", "", kids...)

	sel, ok := parseSelector("p:first-of-type")
	if !ok {
		t.Fatal("读不出")
	}
	// 预算只给 50 步：前面有 1998 个 span 和第 0 个 p，预算耗尽时不能假判为 first-of-type
	small := 50
	if sel.match(kids[n-1], &small) {
		t.Error("预算耗尽不应误判为 :first-of-type")
	}
	if small > 0 {
		t.Errorf("数兄弟没从 budget 扣步数：剩 %d", small)
	}
	// 预算充足时：kids[0] 命中，kids[n-1] 不中
	if !matches(sel, kids[0]) || matches(sel, kids[n-1]) {
		t.Error("预算充足时 :first-of-type 结果错误")
	}
}

// indexedEl 是自己知道排第几的元素（Indexed）；steps 数 Prev / Next 走了几步。
type indexedEl struct {
	*node
	steps *int
}

func (e indexedEl) Prev() Element { *e.steps++; return e.node.Prev() }
func (e indexedEl) Next() Element { *e.steps++; return e.node.Next() }

func (e indexedEl) SiblingIndex(ofType, fromEnd bool) int {
	n := 1
	for _, k := range e.parent.kids {
		if k == e.node {
			if !fromEnd {
				break
			}
			n = 0
		}
		if !ofType || k.tag == e.tag {
			n++
		}
	}
	return n
}

// 元素自己知道排第几（Indexed）：:nth-child 这类伪类直接问它，不数兄弟、不费步数，结果和一个个数出来的一样。
func TestIndexedSiblings(t *testing.T) {
	var kids []*node
	for i := range 12 {
		kids = append(kids, el([]string{"p", "span", "p", "b"}[i%4], ""))
	}
	el("div", "", kids...)
	for _, src := range []string{"*:first-child", "*:last-child", "*:only-child", "*:first-of-type", "*:last-of-type", "*:only-of-type",
		"*:nth-child(odd)", "*:nth-child(3n+1)", "*:nth-child(-n+4)", "*:nth-child(5)", "*:nth-last-child(2n)", "*:nth-last-child(1)",
		"p:nth-of-type(2n+1)", "*:nth-of-type(2)", "*:nth-last-of-type(odd)", "b:nth-last-of-type(3)", "span:nth-child(2)"} {
		sel, ok := parseSelector(src)
		if !ok {
			t.Fatalf("%s 读不出", src)
		}
		for i, k := range kids {
			steps, budget := 0, 3
			got := sel.match(indexedEl{k, &steps}, &budget)
			if want := matches(sel, k); got != want {
				t.Errorf("%s 对第 %d 个：%v，数出来的是 %v", src, i+1, got, want)
			}
			if steps != 0 || budget < 0 {
				t.Errorf("%s 对第 %d 个：数了 %d 个兄弟，步数剩 %d", src, i+1, steps, budget)
			}
		}
	}
}

// 单个元素 Compute 的作者选择器匹配受总步数上限保护，规则再多也不会卡死。
func TestComputeTotalMatchBudget(t *testing.T) {
	leaf := el("i", "")
	n := leaf
	for range 250 {
		n = el("b", "", n)
	}
	var css strings.Builder
	for range 40 {
		css.WriteString("a a a a a a a a a a a a a a a a a a a a b b b b b b b b i { color: red }\n")
	}
	sh := ParseSheet(css.String())
	calls := 0
	start := testutil.CPUTime(t)
	_ = Compute(sh, countEl{leaf, &calls}, "", nil, nil, 16)
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(200*time.Millisecond) {
		t.Fatalf("Compute 40 条病态规则花了 %v CPU", took)
	}
	if calls > 2*matchBudget {
		t.Errorf("总步数 %d 超过单次 Compute 预算 %d", calls, matchBudget)
	}
}

// Sheet 的分堆与 HasPseudo：元素只试自己的那几堆，先后照源码的，Add 进来的也算。
func TestSheetBucketsAndHasPseudo(t *testing.T) {
	var nilSh *Sheet
	if nilSh.HasPseudo() || (&Sheet{}).HasPseudo() {
		t.Error("空表 HasPseudo 应为 false")
	}
	plain := ParseSheet(`p { color: red } .a { color: blue } p:hover { color: green } p::selection { color: pink } p::before span { color: gray }`)
	if plain.HasPseudo() {
		t.Error("不含可命中 ::before/::after 的表 HasPseudo 应为 false")
	}
	pseudo := ParseSheet(`.a::before { content: "x" }`)
	if !pseudo.HasPseudo() {
		t.Error("含 ::before 的表 HasPseudo 应为 true")
	}
	plain.Add(pseudo)
	if !plain.HasPseudo() {
		t.Error("Add 合入 ::before 后 HasPseudo 应为 true")
	}

	// 同优先级不同桶按源码顺序决定胜负：[data-x]（univ）在 .foo（byClass）之后，应由 [data-x] 赢；
	// class="b a b" 重复类名也不应颠倒 .a 与 .b 的源码先后。
	sh := ParseSheet(`
		.foo { color: red }
		[data-x] { color: green }
		.a { background-color: yellow }
		.b { background-color: navy }
	`)
	e := el("p", "data-x=1")
	e.attrs["class"] = "foo b a b"
	el("div", "", e)
	st := styleOf(sh, e, "")
	if got := st.Get("color"); got != "green" {
		t.Errorf("[data-x] 在 .foo 之后，应赢：color=%q", got)
	}
	if got := st.Get("background-color"); got != "navy" {
		t.Errorf(".b 在 .a 之后（即使 class=\"b a b\"），应赢：bg=%q", got)
	}

	// 2000 条无关 class 规则不会拖慢无关元素的 Compute
	var big strings.Builder
	for i := range 2000 {
		big.WriteString(".unused" + itoa(i) + " { color: red }\n")
	}
	big.WriteString(".hit { color: teal }\n")
	bsh := ParseSheet(big.String())
	hit := el("div", "class=hit")
	calls := 0
	st2 := Compute(bsh, countEl{hit, &calls}, "", nil, nil, 16)
	if st2.Get("color") != "teal" {
		t.Fatalf("color = %q", st2.Get("color"))
	}
	if calls > 20 {
		t.Errorf("分桶索引后不应线性扫描 2000 条无关规则：Tag() 调用了 %d 次", calls)
	}
}
