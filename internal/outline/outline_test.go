package outline

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// show 把大纲写成一行一项："  名字 [Detail] @行"，缩进两格一层，比较起来好读。
func show(syms []Symbol) string { return showWith(syms, func(Symbol) string { return "" }) }

// showKinds 同 show，名字后面多写种类的一个字母（F 函数、M 方法、T 类型、C 类、S 分组）。
func showKinds(syms []Symbol) string {
	return showWith(syms, func(s Symbol) string { return " " + "FMTKVCS"[s.Kind-Func:][:1] })
}

func showWith(syms []Symbol, kind func(Symbol) string) string {
	var b strings.Builder
	var walk func(syms []Symbol, depth int)
	walk = func(syms []Symbol, depth int) {
		for _, s := range syms {
			b.WriteString(strings.Repeat("  ", depth) + s.Name)
			if s.Detail != "" {
				b.WriteString(" [" + s.Detail + "]")
			}
			fmt.Fprintf(&b, "%s @%d\n", kind(s), s.Line)
			walk(s.Children, depth+1)
		}
	}
	walk(syms, 0)
	return b.String()
}

func check(t *testing.T, name, text, want string) []Symbol {
	t.Helper()
	syms := Parse(name, text)
	if got := show(syms); got != want {
		t.Errorf("%s 的大纲：\n%s\n应为：\n%s", name, got, want)
	}
	return syms
}

func TestParseMarkdown(t *testing.T) {
	text := "# 标题\n\n正文\n\n## 第一节\n\n### 小节\n\n## 第二节\n\n#### 跳级\n\n```\n# 不是标题\n```\n\n# 另一个 *强调*\n"
	check(t, "a.md", text, `标题 @0
  第一节 @4
    小节 @6
  第二节 @8
    跳级 @10
另一个 强调 @16
`)
	if Parse("a.txt", text) != nil {
		t.Error("txt 不该有大纲")
	}
	if !Supported("README.MD") || Supported("x.m") {
		t.Error("Supported 不对")
	}
}

// 开头的 front matter 不是正文，和预览一样不照 Markdown 认。以前结尾的 --- 把上面的键值变成一个 setext 标题
// （“title: 文档 date: 2026-01-01”列在大纲最前面），里面的 # 注释是一级标题。行号不变。
func TestMarkdownFrontMatter(t *testing.T) {
	body := "\n# 标题\n\n## 一节\n"
	for _, c := range []struct{ front, want string }{
		{"---\ntitle: 文档\ndate: 2026-01-01\n---\n", "标题 @5\n  一节 @7\n"},
		{"---\n# 站点设置\ntitle: 文档\n---\n", "标题 @5\n  一节 @7\n"},
		{"---\r\ntitle: 文档\r\ndraft: true\r\n---\r\n", "标题 @5\n  一节 @7\n"},
		{"---\ntitle: 文档\n...\n", "标题 @4\n  一节 @6\n"},
		{"+++\ntitle = \"文档\"\n# 注释\n+++\n", "标题 @5\n  一节 @7\n"},
		{"---\n\n上面是分隔线\n---\n", "上面是分隔线 @2\n标题 @5\n  一节 @7\n"},       // 读不出一个键：分隔线加 setext 标题，照旧
		{"\n---\ntitle: 文档\n---\n", "title: 文档 @2\n标题 @5\n  一节 @7\n"}, // 不在第一行的不是 front matter
	} {
		syms := check(t, "a.md", c.front+body, c.want)
		if n := len(syms); n > 0 && syms[n-1].End != lineCount(c.front+body) {
			t.Errorf("%q：最后一个标题到第 %d 行为止，文件有 %d 行", c.front, syms[n-1].End, lineCount(c.front+body))
		}
	}
	check(t, "a.md", "---\ntitle: 文档\n---", "")              // 结尾的分隔线后面没有换行
	check(t, "a.md", "---\ntitle: 文档\n---\n# 标题", "标题 @3\n") // 紧跟着正文
}

// 没开着的文件（命令面板的“名字@符号”）的大纲是从磁盘上的字认的：\r\n、单独的 \r 也各是一行，和打开后缓冲区里的行号一样。
func TestParseLineEndings(t *testing.T) {
	for _, eol := range []string{"\r\n", "\r"} {
		check(t, "a.md", strings.ReplaceAll("# A\n\ntext\n\n## B\n", "\n", eol), "A @0\n  B @4\n")
		check(t, "a.go", strings.ReplaceAll("package p\n\n// F\nfunc F() {}\n", "\n", eol), "F @3\n")
		check(t, "a.py", strings.ReplaceAll("class A:\n    def m(self):\n", "\n", eol), "A @0\n  m @1\n")
	}
}

func TestParseGo(t *testing.T) {
	text := `package p

import "fmt"

const One = 1

const (
	A = iota
	B
	_
)

var x, y int

type T struct{}

func (t *T) M() {}

func (T) N() {}

func (o Other) Elsewhere() {}

func (g G[K]) Gen() {}

type G[K any] struct{}

func F() { fmt.Println() }
`
	check(t, "p.go", text, `One @4
const (…) @6
  A @7
  B @8
x @12
y @12
T @14
  M [*T] @16
  N [T] @18
(Other) Elsewhere @20
G @24
  Gen [G] @22
F @26
`)
	// 有语法错误：go/parser 给的那部分照样列
	broken := "package p\n\nfunc Good() {}\n\nfunc Bad( {\n\nfunc After() {}\n"
	syms := Parse("b.go", broken)
	if len(syms) == 0 || syms[0].Name != "Good" {
		t.Errorf("有错的文件：%s", show(syms))
	}
}

func TestParsePython(t *testing.T) {
	text := "import os\n\nclass A:\n    def m(self):\n        def inner():\n            pass\n    async def n(self):\n        pass\n\ndef top():\n    pass\n\n\tdef tabbed(): pass\n"
	check(t, "a.py", text, `A @2
  m @3
    inner @4
  n @6
top @9
  tabbed @12
`)
	syms := Parse("a.py", text)
	if syms[0].Kind != Class || syms[0].Children[0].Kind != Method || syms[0].Children[0].Children[0].Kind != Func || syms[1].Kind != Func {
		t.Errorf("种类不对：%+v", syms)
	}
}

func TestParseJS(t *testing.T) {
	text := "import x from 'y'\nexport default function main() {}\nexport class Foo {}\nfunction* gen() {}\nconst add = (a, b) => a + b\nexport const load = async (url) => {}\nlet n = 3\nasync function go() {}\n"
	syms := check(t, "a.ts", text, `main @1
Foo [class] @2
gen @3
add @4
load @5
go @7
`)
	if syms[1].Kind != Class || syms[0].Kind != Func {
		t.Errorf("种类不对：%+v", syms)
	}
	if Parse("a.jsx", text) == nil || Parse("a.mjs", text) == nil {
		t.Error("jsx / mjs 也该有大纲")
	}
}

func TestParseRust(t *testing.T) {
	text := "use std::io;\n\npub struct S;\nenum E { A }\npub(crate) trait Tr {}\nimpl S {\n    pub async fn run() {}\n}\nmod m {}\nconst unsafe fn f() {}\n"
	syms := check(t, "a.rs", text, `S [struct] @2
E [enum] @3
Tr [trait] @4
S [impl] @5
run @6
m [mod] @8
f @9
`)
	if syms[0].Kind != Type || syms[3].Kind != Section || syms[4].Kind != Func {
		t.Errorf("种类不对：%+v", syms)
	}
}

func TestParseYAML(t *testing.T) {
	check(t, "a.yml", "# 注释\nname: ci\non:\n  push: {}\njobs:\n  build:\n    runs-on: x\n", "name @1\non @2\njobs @4\n")
	check(t, "a.sh", "#!/bin/sh\nhello() {\n  echo hi\n}\nfunction bye {\n}\nmy-fn () { :; }\n", "hello @1\nbye @4\nmy-fn @6\n")
}

func TestOutlineCap(t *testing.T) {
	var b strings.Builder
	for i := range MaxSymbols + 5 {
		fmt.Fprintf(&b, "# h%d\n", i)
	}
	syms := Parse("big.md", b.String())
	if len(syms) != MaxSymbols+1 || syms[MaxSymbols].Line != -1 || !strings.Contains(syms[MaxSymbols].Name, "5") {
		t.Fatalf("截断不对：%d 项，最后一项 %+v", len(syms), syms[len(syms)-1])
	}
	tree := Build(syms)
	if len(tree.Flat) != MaxSymbols || tree.More == "" {
		t.Errorf("Build：%d 项、More %q", len(tree.Flat), tree.More)
	}
	// 嵌套的也算数：截在子项中间
	nested := []Symbol{{Name: "a", Line: 0, Children: make([]Symbol, MaxSymbols)}}
	got := Cap(nested)
	if count(got) != MaxSymbols+1 || len(got[0].Children) != MaxSymbols-1 {
		t.Errorf("嵌套截断：%d 项、子项 %d", count(got), len(got[0].Children))
	}
	// 太大的文本没有大纲
	if Parse("x.md", "# a\n"+strings.Repeat("x", MaxBytes)) != nil {
		t.Error("超过 MaxBytes 还有大纲")
	}
}

func TestBuildAndAt(t *testing.T) {
	tree := Build(Parse("a.md", "# A\n## x\n# B\n## x\ntext\n# A\n"))
	var keys []string
	for _, f := range tree.Flat {
		keys = append(keys, f.Path+"|"+fmt.Sprint(f.Depth, f.Parent))
	}
	if got := strings.Join(keys, ","); got != "A|0 -1,A › x|1 0,B|0 -1,B › x|1 2,A|0 -1" {
		t.Errorf("Flat：%s", got)
	}
	// 同名的第二个有自己的键，展开状态不串
	if tree.Flat[0].Key == tree.Flat[4].Key || len(tree.Roots) != 3 || len(tree.Kids[tree.Flat[0].Key]) != 1 {
		t.Errorf("键：%q %q，Roots %v", tree.Flat[0].Key, tree.Flat[4].Key, tree.Roots)
	}
	for line, want := range map[int]int{0: 0, 1: 1, 2: 2, 4: 3, 5: 4, 99: 4} {
		if got := tree.At(line); got != want {
			t.Errorf("At(%d) = %d，应为 %d", line, got, want)
		}
	}
	if Build(Parse("a.md", "text\n# A\n")).At(0) != -1 {
		t.Error("第一个符号之前应为 -1")
	}
}

// Python 注释里的三引号（整行 # """ 和行尾 # """）及单行引号里的三引号都不该把后面的符号吞掉。
func TestParsePythonCommentTripleQuote(t *testing.T) {
	text := strings.Join([]string{
		`# """ 注释里单独一个三引号`,
		`def first():`,
		`    x = 1  # """ 行尾注释里也有`,
		`    s = '"""'`,
		`    pass`,
		``,
		`def second():`,
		`    """`,
		`    def fake_in_doc():`,
		`        pass`,
		`    """`,
		`    pass`,
		``,
		`class After:`,
		`    def method(self):`,
		`        pass`,
		``,
	}, "\n")
	check(t, "a.py", text, "first @1\nsecond @6\nAfter @13\n  method @14\n")
}

// //line 指令（生成的文件里常有）不改符号的行号：大纲跳过去、粘性滚动都按文件里的物理行。
func TestParseGoLineDirective(t *testing.T) {
	syms := Parse("a.go", "package p\n\n//line foo.go:100\nfunc F() {\n}\n\n/*line bar.go:7*/func G() {}\n")
	if len(syms) != 2 || syms[0].Name != "F" || syms[0].Line != 3 || syms[0].End != 5 || syms[1].Name != "G" || syms[1].Line != 6 {
		t.Fatalf("%+v", syms)
	}
}

// C++ 原始字符串 R"delim(…)delim" 里的引号和花括号是字：单行的、跨行的、带 u8 前缀的都不乱了层数，后面的函数照样认出来。
// 函数体里的（走只数层数的快路）和文件那一层的（走抹空再认的路）一样。
func TestCppRawString(t *testing.T) {
	src := `const char* a = R"(x" { )";
auto b = u8R"js(function f() { return "}"; })js";
const char* c = R"x(
  { {
)" still inside
)x";
void inBody() {
  auto s = R"(a" {b)";
}
void second() {
  auto t = R"zz(
  " {{ "
  )zz";
}
int after(int x) {
  return x;
}
`
	var names []string
	for _, s := range Parse("a.cpp", src) {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"inBody", "second", "after"}) {
		t.Fatalf("认出的符号 %q", names)
	}
}

// Go 的边角：没有声明的文件没有大纲，缺 package 的不崩；方法写在类型前面、带类型参数的接收者也挂到类型下面。
func TestParseGoEdges(t *testing.T) {
	for _, src := range []string{"", "package p\n\nimport \"fmt\"\n"} {
		if got := Parse("a.go", src); got != nil {
			t.Errorf("%q 的大纲应为 nil，得到 %+v", src, got)
		}
	}
	_ = Parse("a.go", "func Broken() {}")
	check(t, "a.go", "package p\n\nvar (\n\tV1 = 1\n\t_ = 2\n)\n\nfunc (m *Map[K, V]) Get() {}\ntype Map[K comparable, V any] struct{}\nfunc (m *Map[K, V]) Set() {}\n",
		"var (…) @2\n  V1 @3\nMap @8\n  Get [*Map] @7\n  Set [*Map] @9\n")
}

// 少了收尾的 } 或 ) 的 Go 声明（正打着字：函数里多了一个 {）到文件末尾为止。以前 End 是 0：粘性滚动不吸它，
// Diff 的折叠条上也不写它的名字。
func TestParseGoUnclosed(t *testing.T) {
	for _, c := range []struct {
		src, name string
		line      int
	}{
		{"package p\n\nfunc a() {\n\tif x {\n\t\ty()\n}\n\nfunc b() {}\n", "a", 2},
		{"package p\n\nfunc a() {}\n\nfunc b() {\n\tz(\n", "b", 4},
		{"package p\n\ntype T struct {\n\ta int\n", "T", 2},
		{"package p\n\ntype I interface {\n\tM()", "I", 2},
		{"package p\n\nvar (\n\ta = 1\n", "var (…)", 2},
		{"package p\n\nfunc (t T) m() {\n\tswitch {\n\tcase x:\n", "(T) m", 2},
	} {
		tree := Build(Parse("a.go", c.src))
		last := lineCount(strings.TrimSuffix(c.src, "\n")) // 有字的最后一行后面
		i := slices.IndexFunc(tree.Flat, func(f Flat) bool { return f.Name == c.name })
		if i < 0 || tree.Flat[i].Line != c.line || tree.Flat[i].End != last {
			t.Errorf("%q：%s 应从第 %d 行到文件末尾（第 %d 行）：%+v", c.src, c.name, c.line, last, tree.Flat)
			continue
		}
		if got := tree.Scope(c.line + 1); got != i {
			t.Errorf("%q：第 %d 行在 %s 里，Scope 给的是 %d", c.src, c.line+1, c.name, got)
		}
		if got := tree.Sticky(func(row int) int { return c.line + 1 + row }, 3, nil); !slices.Equal(got, []int{i}) {
			t.Errorf("%q：滚到 %s 里面该吸它，吸的是 %v", c.src, c.name, got)
		}
	}
	// 收尾齐全的照旧：End 是 } 的下一行，不是文件末尾
	if syms := Parse("a.go", "package p\n\nfunc a() {\n}\n\nvar x = 1\n"); len(syms) != 2 || syms[0].End != 4 || syms[1].End != 6 {
		t.Errorf("收尾齐全的声明：%+v", syms)
	}
}

// Path 里祖先那一段封顶在 maxPrefix 上下：嵌得很深、名字很长的文件，Path 加起来不跟着层数乘上去。
// 以前 1 MB 的文件（嵌 2000 层的类、名字 500 个字）Build 一次分配 1020 MB，都留在 Tree 里。
func TestBuildPathBounded(t *testing.T) {
	sum := func(tr *Tree) (n int) {
		for _, f := range tr.Flat {
			n += len(f.Path)
			if !strings.HasSuffix(f.Path, f.Name) || !utf8.ValidString(f.Path) { // 命令面板按 len(Path)-len(Name) 找名字从哪起
				t.Fatalf("Path 不以名字结尾，或者截坏了字：%.80q", f.Path)
			}
		}
		return n
	}
	chain := func(tr *Tree, n int) { // 一层套一层，一个不少
		t.Helper()
		if len(tr.Flat) != n || len(tr.ByKey) != n || len(tr.Roots) != 1 || len(tr.Kids) != n-1 {
			t.Fatalf("%d 个符号、%d 个 Key、%d 个根、%d 个有子项的，应为 %d、%d、1、%d", len(tr.Flat), len(tr.ByKey), len(tr.Roots), len(tr.Kids), n, n, n-1)
		}
	}
	// 嵌 2000 层，名字 500 个字：1 MB
	long := strings.Repeat("N", 500)
	tr := Build(Parse("a.java", strings.Repeat("class "+long+" {\n", 2000)))
	chain(tr, 2000)
	if n := sum(tr); n > 2000*(maxPrefix+600) {
		t.Errorf("嵌 2000 层、名字 500 个字：Path 一共 %d MB", n>>20)
	}
	if last := tr.Flat[1999].Path; last != "… › "+long+" › "+long+" › "+long { // 留得下最近的两层祖先
		t.Errorf("最里面那个的 Path：%.40q…（%d 个字节）", last, len(last))
	}
	// 嵌 2000 层，名字一个字：最里面的留着最近的 170 层祖先，不到 maxPrefix 的不动
	tr = Build(Parse("a.java", strings.Repeat("class A {\n", 2000)))
	chain(tr, 2000)
	if last := tr.Flat[1999].Path; last != "…"+strings.Repeat(" › A", 171) || tr.Flat[100].Path != "A"+strings.Repeat(" › A", 100) {
		t.Errorf("最里面那个的 Path %d 个字节，第 100 层的 %d 个字节", len(last), len(tr.Flat[100].Path))
	}
	// 一个很长的标题下面 2000 个小标题：各带上它的开头；截在字的边界上
	title := strings.Repeat("标题", 50000)
	tr = Build(Parse("a.md", "# "+title+"\n\n"+strings.Repeat("## 小节\n\n", 1999)))
	if len(tr.Flat) != 2000 || tr.Flat[0].Path != title {
		t.Fatalf("%d 个符号", len(tr.Flat))
	}
	if n := sum(tr) - len(title); n > 2000*(maxPrefix+32) {
		t.Errorf("长标题下面的小标题：Path 一共 %d MB", n>>20)
	}
	if got, want := tr.Flat[1].Path, strings.Repeat("标题", 170)+"标… › 小节"; got != want || tr.Flat[2].Key != want+"\x001" {
		t.Errorf("小标题的 Path：%.20q…%.20q（%d 个字节），第二个的 Key %.20q", got, got[len(got)-20:], len(got), tr.Flat[2].Key[len(want)-4:])
	}
}

// 按行认的几种语言里像声明又不是的、写法少见的。
func TestParseTrickyLines(t *testing.T) {
	check(t, "a.py", strings.Join([]string{
		"class MixedTabs:",
		"\tdef a(self):",
		"\t    def nested():",
		"    async   def b(self):",
		"        s = \"\"\"hello \\\"\"\" still open",
		"        def fake(): pass",
		"        \"\"\"",
		"        def real_inner(): pass",
		"def_not_func = 1",
		"async_var = 3",
		"async class Odd:",
		"\fdef formfeed(): pass",
		"   \r",
		"def crlf_end():\r",
	}, "\n"), `MixedTabs @0
  a @1
    nested @2
  b @3
    real_inner @7
Odd @10
formfeed @11
crlf_end @13
`)
	check(t, "a.js", strings.Join([]string{
		"export default async function* gen1() {}",
		"function*nospace() {}",
		"export const arrowNoSpace = async() => 1",
		"const nestedArrow = (a = x => x) => a",
		"var spaced = ( a , b )   =>  { return a }",
		"export default const bad = () => 1",
		"const notArrow = (a) + 1",
		"const oneArrow = a => b",
		"const parenAfterArrow = x => (1)",
		"  async handle(req) {}",
		"export class\tTabbed {}",
	}, "\n"), `gen1 @0
nospace @1
arrowNoSpace @2
nestedArrow @3
spaced @4
oneArrow @7
parenAfterArrow @8
Tabbed [class] @10
`)
	check(t, "a.rs", strings.Join([]string{
		"pub(super::sub) struct C;",
		"pub() fn bad1() {}",
		"pub_fn x() {}",
		"const X: i32 = 1;",
		"unsafe const async fn d() {}",
		"  impl Foo for Bar {}",
		"fn () {}",
		"self.run();",
	}, "\n"), `C [struct] @0
d @4
Foo [impl] @5
`)
	check(t, "a.sh", strings.Join([]string{
		"  inner() { :; }",
		"bar-baz_1\t() { :; }",
		"function() { :; }",
		"function   multi_space {",
		"function -bad {",
		"function-x () {",
		"# comment()",
	}, "\n"), `bar-baz_1 @1
function @2
multi_space @3
function-x @5
`)
	check(t, "a.yaml", "# comment: ignored\nx-build.step_1:\n\ttabbed: ignored\n: empty-key\n- list-item: ignored\nk1:v1\nk2:\r\n", `x-build.step_1 @1
k1 @5
k2 @6
`)
}
