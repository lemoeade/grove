package outline

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestSupportedZeroAlloc 验证 Supported 对所有扩展名（含大写扩展名与不支持的扩展名）均零分配。
func TestSupportedZeroAlloc(t *testing.T) {
	names := []string{
		"a.go", "a.ts", "a.jsx", "a.py", "a.rs", "a.sh", "a.yml", "a.yaml",
		"a.c", "a.cpp", "a.h", "a.java", "a.kt", "a.swift", "a.cs",
		"README.MD", "A.CPP", "SCRIPT.BASH", "a.txt", "noext", "a.verylongextension",
	}
	for _, n := range names {
		allocs := testing.AllocsPerRun(50, func() {
			_ = Supported(n)
		})
		if allocs != 0 {
			t.Errorf("Supported(%q) 分配了 %v 次，期望 0 次", n, allocs)
		}
	}
}

// TestFirstTypeWordEquivalence 验证 firstTypeWord / firstTypeWordBytes 与原 NewReplacer+Fields 等价且零分配。
func TestFirstTypeWordEquivalence(t *testing.T) {
	rep := strings.NewReplacer("*", " ", "&", " ")
	ref := func(s string) string {
		if f := strings.Fields(rep.Replace(s)); len(f) > 0 {
			return f[0]
		}
		return ""
	}
	cases := []string{
		"",
		"   ",
		"***&&&",
		" * & \t\r\n ",
		"int",
		"const std::vector<int>& ",
		"***char* ",
		"  &*return foo",
		"new*Foo",
		"\u00a0*&\u3000return\u00a0x",
		"unsigned long long*",
		"T&&",
	}
	for _, s := range cases {
		want := ref(s)
		if got := firstTypeWord(s); got != want {
			t.Errorf("firstTypeWord(%q) = %q，应为 %q", s, got, want)
		}
		if got := string(firstTypeWordBytes([]byte(s))); got != want {
			t.Errorf("firstTypeWordBytes(%q) = %q，应为 %q", s, got, want)
		}
	}
	sample := "const std::vector<int>*& "
	if n := testing.AllocsPerRun(50, func() { _ = firstTypeWord(sample) }); n != 0 {
		t.Errorf("firstTypeWord 分配了 %v 次，期望 0 次", n)
	}
}

// refBraceParse 是优化前 braceLang.parse 的逐字参考实现（使用 strings.Split、blank 与 NewReplacer），用于等价性校验。
func refBraceParse(bl *braceLang, text string) []Symbol {
	var (
		nodes         []Symbol
		parents       []int
		stack         []frame
		pend          *pending
		lex           lexState
		pp            []ppFrame
		depth, parens int
		ppCont        bool
		tail          byte
	)
	emit := func(s Symbol, parent int) int {
		nodes, parents = append(nodes, s), append(parents, parent)
		return len(nodes) - 1
	}
	scope := func() (ok bool, parent int, inType bool) {
		for i := len(stack) - 1; i >= 0; i-- {
			switch f := stack[i]; f.kind {
			case frameClear:
				continue
			case frameFunc, frameOpaque:
				return false, -1, false
			default:
				return true, f.node, f.kind == frameType
			}
		}
		return true, -1, false
	}
	refMatch := func(code string, inType bool, parent string) (*pending, bool) {
		for _, r := range bl.rules {
			m := r.re.FindStringSubmatch(code)
			if m == nil {
				continue
			}
			name := strings.Trim(m[r.name], "`")
			if name == "" {
				name = r.fallback
			}
			if name == "" || notNames[name] {
				continue
			}
			if r.typ > 0 {
				if f := strings.Fields(strings.NewReplacer("*", " ", "&", " ").Replace(m[r.typ])); len(f) > 0 && notTypes[f[0]] {
					continue
				}
			}
			if r.noMacro && (strings.ToUpper(name) == name || cWords[name]) {
				continue
			}
			if r.ctor && (!inType || strings.TrimPrefix(name, "~") != parent) {
				continue
			}
			s := Symbol{Name: name, Kind: r.kind}
			kw := ""
			if r.keyword > 0 {
				kw = strings.Join(strings.Fields(strings.TrimPrefix(m[r.keyword], "@")), " ")
				if f := strings.Fields(kw); len(f) > 0 {
					s.Kind = keywordKind(f[0])
				}
				if s.Kind != Func {
					s.Detail = kw
				}
			}
			if r.detail > 0 && m[r.detail] != "" {
				s.Detail, s.Kind = strings.TrimSuffix(m[r.detail], "::"), Method
			}
			if s.Kind == Func && inType {
				s.Kind = Method
			}
			return &pending{sym: s, ns: kw == "namespace"}, !r.body || r.decl && inType
		}
		return nil, false
	}
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		code := bl.blank(raw, &lex)
		trimmed := strings.TrimSpace(code)
		if bl.pre && (ppCont || bl.isPP(trimmed)) {
			if !ppCont {
				pp = ppDirective(pp, trimmed)
			}
			ppCont = strings.HasSuffix(strings.TrimRight(raw, " \t\r"), "\\")
			continue
		}
		if ppSkipping(pp) || trimmed == "" {
			continue
		}
		if pend != nil && pend.line < i && parens == pend.parens && !strings.ContainsRune(",:(", rune(tail)) && !startsCont(trimmed) {
			pend = nil
		}
		if ok, parent, inType := scope(); ok {
			pname := ""
			if parent >= 0 {
				pname = nodes[parent].Name
			}
			if p, now := refMatch(code, inType, pname); p != nil {
				p.parent, p.node, p.depth, p.parens, p.line, p.sym.Line = parent, -1, depth, parens, i, i
				switch {
				case p.ns && strings.HasSuffix(trimmed, ";"):
					stack = append(stack, frame{frameNS, emit(p.sym, parent), depth})
					p = nil
				case now:
					p.node = emit(p.sym, parent)
				}
				pend = p
			}
		}
		for j := 0; j < len(code); j++ {
			switch code[j] {
			case '(':
				parens++
			case ')':
				parens = max(parens-1, 0)
			case '{':
				if pend != nil && depth == pend.depth && parens == pend.parens {
					if pend.node < 0 {
						pend.node = emit(pend.sym, pend.parent)
					}
					k := frameFunc
					switch {
					case pend.ns:
						k = frameNS
					case pend.sym.Kind != Func && pend.sym.Kind != Method:
						k = frameType
					}
					stack = append(stack, frame{k, pend.node, depth + 1})
					pend = nil
				} else {
					k := frameOpaque
					if ok, _, inType := scope(); ok && !inType {
						k = frameClear
					}
					stack = append(stack, frame{k, -1, depth + 1})
				}
				depth++
			case '}':
				depth = max(depth-1, 0)
				for len(stack) > 0 && stack[len(stack)-1].body > depth {
					if n := stack[len(stack)-1].node; n >= 0 {
						nodes[n].End = i + 1
					}
					stack = stack[:len(stack)-1]
				}
				if pend != nil && depth < pend.depth {
					pend = nil
				}
			case ';':
				if pend != nil && depth == pend.depth && parens == pend.parens {
					pend = nil
				}
			}
		}
		tail = trimmed[len(trimmed)-1]
	}
	if len(nodes) == 0 {
		return nil
	}
	for _, f := range stack {
		if f.node >= 0 {
			nodes[f.node].End = len(lines)
		}
	}
	for i := range nodes {
		if nodes[i].End == 0 {
			nodes[i].End = nodes[i].Line + 1
		}
	}
	kids := make([][]int, len(nodes))
	var roots []int
	for i, p := range parents {
		if p < 0 {
			roots = append(roots, i)
		} else {
			kids[p] = append(kids[p], i)
		}
	}
	var build func(ids []int) []Symbol
	build = func(ids []int) []Symbol {
		if len(ids) == 0 {
			return nil
		}
		out := make([]Symbol, 0, len(ids))
		for _, id := range ids {
			s := nodes[id]
			s.Children = build(kids[id])
			out = append(out, s)
		}
		return out
	}
	return build(roots)
}

func assertTreeEqual(t *testing.T, label string, got, want []Symbol) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: Parse 结果不一致\ngot:  %#v\nwant: %#v", label, got, want)
	}
	gotT := Build(got)
	wantT := Build(want)
	if !reflect.DeepEqual(gotT, wantT) {
		t.Fatalf("%s: Build 结果不一致\ngot:  %#v\nwant: %#v", label, gotT, wantT)
	}
}

// TestBraceBodyFastPathEquivalence 验证 braceLang.parse（含函数体零分配扫描、复用 blankBuf、平铺 arena 建树）
// 在注释、转义引号、原始字符串、三引号、C# 逐字字符串、预处理指令、同行开闭花括号等边界条件下与参考实现 100% 一致。
func TestBraceBodyFastPathEquivalence(t *testing.T) {
	cases := []struct {
		name string
		bl   *braceLang
		src  string
	}{
		{"cpp_sample", cppBrace, makeCppSample()},
		{"cpp_empty", cppBrace, ""},
		{"cpp_single_line_no_nl", cppBrace, "void solo() {}"},
		{"cpp_body_pp_and_comments", cppBrace, strings.Join([]string{
			`namespace ns {`,
			`/* 注释前导 */ class Box { // 尾注释`,
			`    int field; // 类内带注释字段`,
			`    void with_pp_in_body() {`,
			`        /* 块注释前的预处理 */ #if 0`,
			`        if (broken) {`,
			`        #else`,
			`        if (ok) {`,
			`        #endif`,
			`            #define MACRO_BRACE { \`,
			`                int x = 1; \`,
			`            }`,
			`            const char* a = "escaped \" } quote";`,
			`            const char* b = "unterminated {`,
			`            const char* c = "ends with backslash \\";`,
			`            char ch1 = '{';`,
			`            char ch2 = '\'';`,
			`            int sep = 1'000'000;`,
			`            /* 多行块注释`,
			`               void fake() {`,
			`               #if 0`,
			`            */`,
			`            int div = 10 / 2;`,
			`        }`,
			`    } void same_line_after_close() {`,
			`        int y = 0;`,
			`    }`,
			`    void pending_opaque(int x = {`,
			`        1`,
			`    }) {`,
			`        return;`,
			`    }`,
			`};`,
			`} // end ns`,
			`extern "C" {`,
			`int unclosed_fn(int a) {`,
			`    return a;`,
		}, "\n")},
		{"cpp_crlf", cppBrace, "class A {\r\n    void m() {\r\n        // comment {\r\n        return;\r\n    }\r\n};\r\nvoid top() {}\r\n"},
		{"c_tricky", cBrace, strings.Join([]string{
			`/* header */`,
			`#if 0 // 注释`,
			`int skipped(void) {`,
			`#else`,
			`int`,
			`kr_func(int x) // 行尾注释`,
			`{`,
			`    if (x) { /* inline */ return 1; }`,
			`    /* open`,
			`    } close in comment */`,
			`    return 0;`,
			`}`,
			`#endif`,
			`int MACRO_NAME(int x) { return x; }`,
			`int (not_func)(void) { return 0; }`,
		}, "\n")},
		{"java_triple_and_comments", javaBrace, strings.Join([]string{
			`public class App { // class comment`,
			`    public App() {`,
			`        String a = """`,
			`            void fake1() {`,
			`            """ + "{";`,
			`        String b = """" /* 四个引号延续多行`,
			`            void fake2() {`,
			`        """;`,
			`        String c = """inline { }""";`,
			`    }`,
			`    public void work() {`,
			`        // {`,
			`        String s = "\"{}\"";`,
			`    } // end work`,
			`    public int after() { return 1; }`,
			`}`,
		}, "\n")},
		{"kotlin_tricky", kotlinBrace, strings.Join([]string{
			`class K {`,
			`    companion object { // 伴生对象`,
			`        fun build(): K {`,
			`            val raw = """`,
			`                fun hidden() {`,
			`            """`,
			`            return K()`,
			`        }`,
			`    }`,
			`    constructor(x: Int) : this() {`,
			`        val y = x + 1`,
			`    }`,
			`}`,
		}, "\n")},
		{"swift_pp_and_preview", swiftBrace, strings.Join([]string{
			`struct View {`,
			`    func body() {`,
			`        #Preview {`,
			`            let s = """`,
			`                func hidden() {`,
			`                """`,
			`        }`,
			`        #if DEBUG`,
			`        if true {`,
			`        #else`,
			`        if false {`,
			`        #endif`,
			`            print("ok")`,
			`        }`,
			`    }`,
			`    init() {}`,
			`    deinit {}`,
			`}`,
		}, "\n")},
		{"cs_verbatim_and_pp", csBrace, strings.Join([]string{
			`namespace Demo.App; // 文件级命名空间`,
			`public class Svc {`,
			`    public Svc() {`,
			`        var v1 = @"line1 ""{""`,
			`            void Fake1() {`,
			`        line2 }";`,
			`        var v2 = @$"interp ""}}"" {`,
			`            void Fake2() {`,
			`        end";`,
			`        var v3 = """`,
			`            void Fake3() {`,
			`        """;`,
			`        #if false`,
			`        if (a) {`,
			`        #else`,
			`        if (b) {`,
			`        #endif`,
			`            return;`,
			`        }`,
			`    }`,
			`    ~Svc() {}`,
			`    public void Real() {}`,
			`}`,
		}, "\n")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.bl.parse(tc.src)
			want := refBraceParse(tc.bl, tc.src)
			assertTreeEqual(t, tc.name, got, want)
		})
	}
}

// TestByLineAndPythonEquivalence 验证优化后的 Python / JS / Rust / Shell / YAML 与原正则参考实现 100% 一致。
func TestByLineAndPythonEquivalence(t *testing.T) {
	refByLine := func(rules []rule) func(string) []Symbol {
		return func(text string) []Symbol {
			var out []Symbol
			for i, line := range strings.Split(text, "\n") {
				for _, r := range rules {
					m := r.re.FindStringSubmatch(line)
					if m == nil {
						continue
					}
					s := Symbol{Name: m[r.name], Kind: r.kind, Line: i}
					if r.keyword > 0 {
						kw := strings.TrimSuffix(m[r.keyword], "*")
						s.Kind = keywordKind(kw)
						if s.Kind != Func {
							s.Detail = kw
						}
					}
					if n := len(out); n > 0 {
						out[n-1].End = i
					}
					out = append(out, s)
					break
				}
			}
			if n := len(out); n > 0 {
				out[n-1].End = strings.Count(text, "\n") + 1
			}
			return out
		}
	}

	refPyDef := regexp.MustCompile(`^(\s*)(?:async\s+)?(def|class)\s+(\w+)`)
	refPython := func(text string) []Symbol {
		type open struct {
			indent int
			sym    *Symbol
		}
		var roots []Symbol
		var stack []open
		lines := strings.Split(text, "\n")
		quote := ""
		for i, line := range lines {
			code := strings.TrimSpace(line)
			inStr := quote != ""
			quote = scanPyTriple(line, quote)
			if inStr || code == "" || code[0] == '#' {
				continue
			}
			indent := len(strings.ReplaceAll(line[:len(line)-len(strings.TrimLeft(line, " \t"))], "\t", "    "))
			for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
				stack[len(stack)-1].sym.End = i
				stack = stack[:len(stack)-1]
			}
			m := refPyDef.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			s := Symbol{Name: m[3], Kind: Func, Line: i}
			if m[2] == "class" {
				s.Kind = Class
			}
			var sym *Symbol
			if len(stack) == 0 {
				roots = append(roots, s)
				sym = &roots[len(roots)-1]
			} else {
				p := stack[len(stack)-1].sym
				if s.Kind == Func && p.Kind == Class {
					s.Kind = Method
				}
				p.Children = append(p.Children, s)
				sym = &p.Children[len(p.Children)-1]
			}
			stack = append(stack, open{indent, sym})
		}
		for _, o := range stack {
			o.sym.End = len(lines)
		}
		return roots
	}

	refJS := refByLine([]rule{
		{re: regexp.MustCompile(`^\s*(export\s+)?(default\s+)?(async\s+)?(function\*?|class)\s+(\w+)`), name: 5, kind: Func, keyword: 4},
		{re: regexp.MustCompile(`^\s*(export\s+)?(const|let|var)\s+(\w+)\s*=\s*(async\s*)?\(.*\)\s*=>`), name: 3, kind: Func},
	})
	refRust := refByLine([]rule{
		{re: regexp.MustCompile(`^\s*(pub(\([\w:]+\))?\s+)?((async|const|unsafe)\s+)*(fn|struct|enum|trait|impl|mod)\s+(\w+)`), name: 6, kind: Func, keyword: 5},
	})
	refShell := refByLine([]rule{
		{re: regexp.MustCompile(`^(\w[\w-]*)\s*\(\)`), name: 1, kind: Func},
		{re: regexp.MustCompile(`^function\s+(\w[\w-]*)`), name: 1, kind: Func},
	})
	refYAML := refByLine([]rule{
		{re: regexp.MustCompile(`^([\w.-]+):`), name: 1, kind: Var},
	})

	pyCases := []string{
		"",
		"def solo(): pass",
		makePythonSample(),
		strings.Join([]string{
			"# comment",
			"class MixedTabs:",
			"\tdef a(self):",
			"\t    def nested():",
			"\t        pass",
			"    async   def b(self):",
			"        s = \"\"\"hello \\\"\"\" still open",
			"        def fake(): pass",
			"        \"\"\"",
			"        def real_inner(): pass",
			"  \tdef same_as_6(): pass",
			"def_not_func = 1",
			"class_var = 2",
			"async_var = 3",
			"async class Odd:",
			"    pass",
			"\fdef formfeed(): pass",
			"\u00a0def nbsp(): pass",
			"   \r",
			"def crlf_end():\r",
			"    pass\r",
		}, "\n"),
	}
	for _, src := range pyCases {
		assertTreeEqual(t, "py", parsePython(src), refPython(src))
	}

	jsCases := []string{
		"",
		"function solo() {}",
		makeJSSample(),
		strings.Join([]string{
			"export default async function* gen1() {}",
			"export default function* gen2() {}",
			"function*nospace() {}",
			"export const arrowNoSpace = async() => 1",
			"const nestedArrow = (a = x => x) => a",
			"let multiArrow = (a) => (b) => a + b",
			"var spaced = ( a , b )   =>  { return a }",
			"export default const bad = () => 1",
			"const notArrow = (a) + 1",
			"const fakeArrow = a => b",
			"const parenAfterArrow = x => (1)",
			"  async class Weird {}",
			"  async handle(req) {}",
			"export class\tTabbed {}",
			"const\r\n = () => 1",
		}, "\n"),
	}
	for _, src := range jsCases {
		assertTreeEqual(t, "js", parseJS(src), refJS(src))
	}

	rustCases := []string{
		"",
		"fn solo() {}",
		makeRustSample(),
		strings.Join([]string{
			"pub fn a() {}",
			"pub(crate) async const unsafe fn b() {}",
			"pub(super::sub) struct C;",
			"pub() fn bad1() {}",
			"pub(in crate::x) fn bad2() {}",
			"pub_fn x() {}",
			"const X: i32 = 1;",
			"unsafe const async fn d() {}",
			"  enum E { A }",
			"  trait Tr {}",
			"  impl Foo for Bar {}",
			"  mod inner;",
			"fn () {}",
			"for x in items {}",
			"if true {}",
			"self.run();",
		}, "\n"),
	}
	for _, src := range rustCases {
		assertTreeEqual(t, "rust", parseRust(src), refRust(src))
	}

	shellCases := []string{
		"",
		"solo() { :; }",
		makeShellSample(),
		strings.Join([]string{
			"#!/bin/bash",
			"foo() {",
			"  inner() { :; }",
			"}",
			"bar-baz_1\t() { :; }",
			"function() { :; }",
			"function ok-name {",
			"function   multi_space {",
			"function -bad {",
			"function-x () {",
			"function-x no_parens",
			"  function indented {",
			"# comment()",
			"VAR=1",
		}, "\n"),
	}
	for _, src := range shellCases {
		assertTreeEqual(t, "shell", parseShell(src), refShell(src))
	}

	yamlCases := []string{
		"",
		"key: val",
		makeYAMLSample(),
		strings.Join([]string{
			"# comment: ignored",
			"name: test",
			"x-build.step_1:",
			"  nested: ignored",
			"\ttabbed: ignored",
			": empty-key",
			"no-colon-line",
			"- list-item: ignored",
			"k1:v1",
			"k2:\r",
			"utf8_中文: ignored",
		}, "\n"),
	}
	for _, src := range yamlCases {
		assertTreeEqual(t, "yaml", parseYAML(src), refYAML(src))
	}
}

// TestGoAndMarkdownEdgeCases 覆盖 Go AST 边界（空文件、缺 package、语法错、//line、前置方法、重复类型、const/var 组）与 Markdown 末尾多级未闭合标题。
func TestGoAndMarkdownEdgeCases(t *testing.T) {
	// Go 空文件与无声明文件
	if got := Parse("empty.go", ""); got != nil {
		t.Errorf("空 Go 文件应为 nil，得到 %#v", got)
	}
	if got := Parse("only_pkg.go", "package p\n\nimport \"fmt\"\n"); got != nil {
		t.Errorf("无声明 Go 文件应为 nil，得到 %#v", got)
	}
	// Go 缺 package 的坏文件不应 panic
	_ = Parse("broken.go", "func Broken() {}")

	// Go 复杂结构（含样本与 var 组、前置方法、泛型多类型参数）
	goSrc := strings.Join([]string{
		"package p",
		"",
		"var (",
		"\tV1 = 1",
		"\t_ = 2",
		")",
		"",
		"func (m *Map[K, V]) Get() {}",
		"type Map[K comparable, V any] struct{}",
		"func (m *Map[K, V]) Set() {}",
	}, "\n")
	syms := Parse("g.go", goSrc)
	if got := show(syms); got != "var (…) @2\n  V1 @3\nMap @8\n  Get [*Map] @7\n  Set [*Map] @9\n" {
		t.Errorf("Go 边界大纲不对：\n%s", got)
	}
	if syms[0].End != 6 || syms[1].End != 9 || syms[1].Children[0].End != 8 || syms[1].Children[1].End != 10 {
		t.Errorf("Go 边界 End 不对：%+v", syms)
	}

	// Markdown 末尾多级嵌套标题（无末尾换行 vs 有末尾换行）
	mdNoNL := "# H1\n## H2\n### H3\nbody"
	if got := ends(t, "a.md", mdNoNL); got != "H1 0-4\n  H2 1-4\n    H3 2-4\n" {
		t.Errorf("Markdown 无末尾换行 End 不对：\n%s", got)
	}
	mdWithNL := "# H1\n## H2\n### H3\nbody\n"
	if got := ends(t, "a.md", mdWithNL); got != "H1 0-5\n  H2 1-5\n    H3 2-5\n" {
		t.Errorf("Markdown 有末尾换行 End 不对：\n%s", got)
	}
	if got := Parse("empty.md", ""); got != nil {
		t.Errorf("空 Markdown 应为 nil，得到 %#v", got)
	}
	if got := Parse("sample.md", makeMarkdownSample()); len(got) != 1 || len(got[0].Children) != 12 {
		t.Errorf("sample.md 结构不对：len=%d", len(got))
	}
}

// TestBraceBodyScanZeroAlloc 验证函数体内部（含注释、字符串、块注释、嵌套块）额外行不增加任何堆分配。
func TestBraceBodyScanZeroAlloc(t *testing.T) {
	if testutil.Race {
		t.Skip("-race 下运行时自己会偶尔多分配（small=2, large=4 这样），分配计数不可比")
	}
	bodyBlock := strings.Join([]string{
		`    // 行注释 {`,
		`    /* 跨行块注释`,
		`       void fake() { }`,
		`    */`,
		`    const char* s = "hello { \"world\" }";`,
		`    char c = '{';`,
		`    int n = 1'000'000;`,
		`    if (n > 0) {`,
		`        n--;`,
		`    }`,
	}, "\n")
	small := "void f() {\n" + bodyBlock + "\n}\n"
	large := "void f() {\n" + strings.Repeat(bodyBlock+"\n", 20) + "}\n"
	aSmall := testing.AllocsPerRun(50, func() { _ = cppBrace.parse(small) })
	aLarge := testing.AllocsPerRun(50, func() { _ = cppBrace.parse(large) })
	if aLarge != aSmall {
		t.Errorf("函数体扩充 20 倍后分配次数增加：small=%v, large=%v", aSmall, aLarge)
	}
}

// TestBraceRandomEquivalence 用确定性随机生成的混合代码片段对比 braceLang.parse 与参考实现，确保边界等价。
func TestBraceRandomEquivalence(t *testing.T) {
	fragments := []string{
		"class C {",
		"struct S {",
		"namespace N {",
		"void f() {",
		"int g(int x);",
		"C() {",
		"~C() {}",
		"if (a) {",
		"} else {",
		"}",
		"} void after() {",
		"/* block",
		"end */",
		"/* inline */ #if 0",
		"// comment {",
		`const char* s = "\"{}\"";`,
		`char c = '{';`,
		`int n = 1'000'000;`,
		`String t = """`,
		`""";`,
		`""" #if 0`,
		`var v = @"a ""{""`,
		`var iv = @$"b ""}}"" {`,
		`end";`,
		`#if 0`,
		`#else`,
		`#endif`,
		`#define M { \`,
		`    x++; \`,
		`#Preview {`,
		"    ",
		"\t\u00a0#if 0",
		"return foo();",
		";",
		"(",
		")",
	}
	langs := []*braceLang{cBrace, cppBrace, javaBrace, kotlinBrace, swiftBrace, csBrace}
	var seed uint64 = 0x9e3779b97f4a7c15
	nextInt := func(n int) int {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return int(seed % uint64(n))
	}
	for li, bl := range langs {
		for trial := range 60 {
			lines := 5 + nextInt(40)
			var b strings.Builder
			for range lines {
				b.WriteString(fragments[nextInt(len(fragments))])
				if nextInt(4) == 0 {
					b.WriteByte(' ')
					b.WriteString(fragments[nextInt(len(fragments))])
				}
				b.WriteByte('\n')
			}
			src := b.String()
			got := bl.parse(src)
			want := refBraceParse(bl, src)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("lang=%d trial=%d 不一致\nsrc:\n%s\ngot:  %#v\nwant: %#v", li, trial, src, got, want)
			}
		}
	}
}
