package outline

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// ends 把摊平的大纲写成 "名字 行-End" 一项一行，比较 End 用。
func ends(t *testing.T, name, text string) string {
	t.Helper()
	var b strings.Builder
	for _, f := range Build(Parse(name, text)).Flat {
		fmt.Fprintf(&b, "%s%s %d-%d\n", strings.Repeat("  ", f.Depth), f.Name, f.Line, f.End)
	}
	return b.String()
}

// 粘性滚动要知道每个符号到哪一行为止（不含）：Go 按语法树、数花括号的到配对的 }、Python 按缩进、Markdown 到下一个同级标题、
// 按行认的到下一个符号，最后一个到文件末尾。
func TestOutlineEnd(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"a.go", "package a\n\ntype T struct {\n\tx int\n}\n\nfunc (t *T) M() {\n\tprintln()\n}\n\nfunc F() {}\n\nconst (\n\tA = 1\n\tB = 2\n)\n",
			"T 2-5\n  M 6-9\nF 10-11\nconst (…) 12-16\n  A 13-14\n  B 14-15\n"},
		{"a.java", "class A {\n  void f() {\n    if (x) {\n    }\n  }\n  abstract void g();\n}\nclass B {\n",
			"A 0-7\n  f 1-5\n  g 5-6\nB 7-9\n"},
		{"a.py", "class A:\n    def f(self):\n        \"\"\"\nx\n        \"\"\"\n        return 1\n\n    # 注释\n  # 浅的注释\n    def g(self):\n        pass\n\nx = 1\ndef h():\n    pass\n",
			"A 0-12\n  f 1-9\n  g 9-12\nh 13-16\n"},
		{"a.md", "# 一\n\n## 甲\n\n正文\n\n### 子\n\n## 乙\n\n# 二\n",
			"一 0-10\n  甲 2-8\n    子 6-8\n  乙 8-10\n二 10-12\n"},
		{"a.js", "function a() {\n}\n\nconst b = () => 1\nlet x\n",
			"a 0-3\nb 3-6\n"},
	} {
		if got := ends(t, c.name, c.text); got != c.want {
			t.Errorf("%s 的 End：\n%s应为：\n%s", c.name, got, c.want)
		}
	}
}

// 吸顶链：一行一行往下定，包着那一行的最外层符号；头在第一行之前的才吸，最多 max 行，折着的不吸。
func TestStickyChain(t *testing.T) {
	text := "class A {\n" + // 0
		"  void f() {\n" + // 1
		"    int x;\n" + // 2
		"    int y;\n" + // 3
		"    int z;\n" + // 4
		"  }\n" + // 5
		"  void g() {\n" + // 6
		"  }\n" + // 7
		"}\n" // 8
	tr := Build(Parse("a.java", text))
	// shown 是编辑器从上往下显示的行（折叠藏着的不在里面）
	names := func(shown []int, max int, folded map[int]bool) string {
		var out []string
		for _, i := range tr.Sticky(func(row int) int {
			if row < len(shown) {
				return shown[row]
			}
			return 1 << 30
		}, max, folded) {
			out = append(out, tr.Flat[i].Name)
		}
		return strings.Join(out, " › ")
	}
	from := func(first int) []int {
		var out []int
		for l := first; l < 9; l++ {
			out = append(out, l)
		}
		return out
	}
	for _, c := range []struct {
		shown  []int
		max    int
		folded map[int]bool
		want   string
	}{
		{from(0), 5, nil, ""},                                 // 第一行就是 class 头：不吸
		{from(1), 5, nil, "A › f"},                            // f 的头在第一行、被吸着的 A 盖住：第二行（2）在 f 里，f 也吸
		{from(2), 5, nil, "A › f"},                            // 在 f 里面：两行
		{from(4), 5, nil, "A › f"},                            // 第二行是 f 的 } 那一行（5）：f 到 6 为止，还吸着（推挤在界面上做）
		{from(5), 5, nil, "A"},                                // 第二行是 g 的头（6）：不吸 g
		{from(2), 1, nil, "A"},                                // max 1：只要最外层
		{[]int{1, 5, 6, 7, 8}, 5, nil, "A › f"},               // f 折起来只藏了 2–4：不当它折着的话会吸在自己的 } 上面
		{[]int{1, 5, 6, 7, 8}, 5, map[int]bool{1: true}, "A"}, // 当它折着：不吸
		{[]int{0, 8}, 5, map[int]bool{0: true}, ""},           // A 折着
		{nil, 5, nil, ""},                                     // 什么都没显示
	} {
		if got := names(c.shown, c.max, c.folded); got != c.want {
			t.Errorf("显示 %v max %d 折着 %v：吸 %q，应为 %q", c.shown, c.max, c.folded, got, c.want)
		}
	}

	// Go 的方法挂在类型下面，但不在类型的 {} 里：吸的是方法本身
	gt := Build(Parse("a.go", "package a\n\ntype T struct{}\n\nfunc (T) M() {\n\tprintln(1)\n\tprintln(2)\n}\n"))
	var got []string
	for _, i := range gt.Sticky(func(row int) int { return 5 + row }, 5, nil) {
		got = append(got, gt.Flat[i].Name)
	}
	if strings.Join(got, ",") != "M" {
		t.Errorf("Go 方法：%v", got)
	}
}

// Scope 是包着那一行的最里层符号（头在它之前）：Diff 折叠条上写“所在函数”用。
func TestScope(t *testing.T) {
	text := "class A {\n" + // 0
		"  void f() {\n" + // 1
		"    int x;\n" + // 2
		"  }\n" + // 3（配对的 } 还算 f 里）
		"  int y;\n" + // 4
		"}\n" + // 5
		"\n" // 6
	tr := Build(Parse("a.java", text))
	for line, want := range map[int]string{0: "", 1: "A", 2: "f", 3: "f", 4: "A", 6: ""} {
		got := ""
		if i := tr.Scope(line); i >= 0 {
			got = tr.Flat[i].Name
		}
		if got != want {
			t.Errorf("Scope(%d) = %q，应为 %q", line, got, want)
		}
	}
	var nilTree *Tree
	if nilTree.Scope(1) != -1 {
		t.Error("没有大纲时应为 -1")
	}
}

// 随机树（含 Go 那种按 Line 未必单调的 Flat）上验证索引版 Sticky / Scope 和暴力扫描结果完全一致。
func TestStickyAndScopeEquivalence(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 99))
	naiveSticky := func(tr *Tree, rowLine func(int) int, maxCount int, folded map[int]bool) []int {
		end := func(f *Flat) int {
			if folded[f.Line] {
				return f.Line + 1
			}
			return f.End
		}
		var chain []int
		for len(chain) < maxCount {
			l := rowLine(len(chain))
			pick := -1
			for i := range tr.Flat {
				f := &tr.Flat[i]
				if f.Line >= l || end(f) <= l {
					continue
				}
				if n := len(chain); n > 0 {
					o := &tr.Flat[chain[n-1]]
					if i == chain[n-1] || f.Line < o.Line || f.Line == o.Line && f.Depth <= o.Depth || end(f) > end(o) {
						continue
					}
				}
				if pick < 0 || f.Line < tr.Flat[pick].Line || f.Line == tr.Flat[pick].Line && f.Depth < tr.Flat[pick].Depth {
					pick = i
				}
			}
			if pick < 0 {
				break
			}
			chain = append(chain, pick)
		}
		return chain
	}
	naiveScope := func(tr *Tree, line int) int {
		best := -1
		for i := range tr.Flat {
			f := &tr.Flat[i]
			if f.Line >= line || f.End <= line {
				continue
			}
			if b := &tr.Flat[max(best, 0)]; best < 0 || f.Line > b.Line || f.Line == b.Line && f.Depth > b.Depth {
				best = i
			}
		}
		return best
	}
	naiveAt := func(tr *Tree, line int) int {
		best := -1
		for i, f := range tr.Flat {
			if f.Line <= line && (best < 0 || f.Line > tr.Flat[best].Line || f.Line == tr.Flat[best].Line && f.Depth > tr.Flat[best].Depth) {
				best = i
			}
		}
		return best
	}
	for range 200 {
		var syms []Symbol
		n := 1 + rng.IntN(25)
		for i := range n {
			start := rng.IntN(40)
			end := start + 1 + rng.IntN(30)
			s := Symbol{Name: fmt.Sprintf("s%d", i), Line: start, End: end}
			if rng.IntN(3) == 0 {
				// 故意放一个行号乱序的子项（模拟 Go 方法挂在类型下面）
				cs := rng.IntN(40)
				s.Children = append(s.Children, Symbol{Name: fmt.Sprintf("c%d", i), Line: cs, End: cs + 1 + rng.IntN(20)})
			}
			syms = append(syms, s)
		}
		tr := Build(syms)
		folded := map[int]bool{}
		for _, f := range tr.Flat {
			if rng.IntN(5) == 0 {
				folded[f.Line] = true
			}
		}
		for line := 0; line < 70; line += 3 {
			rl := func(row int) int { return line + row }
			got := tr.Sticky(rl, StickyMax, folded)
			want := naiveSticky(tr, rl, StickyMax, folded)
			if !slices.Equal(got, want) {
				t.Fatalf("Sticky(%d) = %v，应为 %v", line, got, want)
			}
			if gs, ws := tr.Scope(line), naiveScope(tr, line); gs != ws {
				t.Fatalf("Scope(%d) = %d，应为 %d", line, gs, ws)
			}
			if ga, wa := tr.At(line), naiveAt(tr, line); ga != wa {
				t.Fatalf("At(%d) = %d，应为 %d", line, ga, wa)
			}
		}
	}
}

// 嵌套且同行重叠的符号：At 二分查找选最深且最先出现的，与线性扫描一致。
func TestAtNestedOverlappingSpans(t *testing.T) {
	syms := []Symbol{
		{
			Name: "Outer", Line: 5, End: 30,
			Children: []Symbol{
				{
					Name: "InnerFirst", Line: 5, End: 20,
					Children: []Symbol{
						{Name: "DeepA", Line: 5, End: 10},
						{Name: "DeepB", Line: 5, End: 12},
					},
				},
				{Name: "InnerSecond", Line: 5, End: 18},
				{Name: "LaterChild", Line: 15, End: 25},
			},
		},
		{Name: "TopSameLine", Line: 15, End: 16},
	}
	tr := Build(syms)
	// Flat 顺序：0 Outer(L5,D0), 1 InnerFirst(L5,D1), 2 DeepA(L5,D2), 3 DeepB(L5,D2), 4 InnerSecond(L5,D1), 5 LaterChild(L15,D1), 6 TopSameLine(L15,D0)
	for line, want := range map[int]int{
		0:  -1,
		4:  -1,
		5:  2, // 同在 L5，最深是 D2，先出现的是 DeepA(2)
		10: 2,
		14: 2,
		15: 5, // 同在 L15，LaterChild(D1) 比 TopSameLine(D0) 更深
		40: 5,
	} {
		if got := tr.At(line); got != want {
			t.Errorf("At(%d) = %d，应为 %d", line, got, want)
		}
	}
	var nilTree *Tree
	if nilTree.At(5) != -1 {
		t.Error("nil Tree.At 应返回 -1")
	}
}
