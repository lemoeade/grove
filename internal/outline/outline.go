// Package outline 从文件的文字里列出大纲：Markdown 的标题、Go 的声明（go/parser），Python、JS / TS、Rust、
// Shell、YAML 按行用正则认，C、C++、Java、Kotlin、Swift、C# 按行认、数花括号嵌套（brace.go）。
// 纯函数，不碰界面；侧栏的大纲模式和命令面板的 @ 用它。
package outline

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	mdparser "github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/i18n"
)

// MaxBytes 是肯解析的最大文本：再大的没有大纲。
const MaxBytes = 1 << 20

// MaxSymbols 是一个文件最多列的符号（嵌套的也算）；多的截掉，末尾一项说还有几个。
const MaxSymbols = 2000

// Kind 是符号的种类。
type Kind uint8

const (
	Heading Kind = iota // Markdown 标题
	Func
	Method
	Type
	Const
	Var
	Class
	Section // 一组（Go 的 const ( … )、Rust 的 impl / mod）或"…还有 N 个"
)

// Symbol 是大纲里的一项：Line 从 0 起，Detail 是名字后面灰着写的（Go 方法的接收者、Rust 的关键字）。
// End 是它到哪一行为止（不含）：Go 按语法树、数花括号的语言到配对的 } 那行、Python 按缩进、Markdown 到下一个同级或更高级的标题、
// 别的按行认的到下一个符号；最后一个到文件末尾。粘性滚动（Sticky）用它。
type Symbol struct {
	Name, Detail string
	Kind         Kind
	Line, End    int
	Children     []Symbol
}

// lang 是文件名对应的大纲解析器，没有大纲的语言为 nil。
func lang(name string) func(string) []Symbol {
	ext := path.Ext(name)
	if len(ext) == 0 || len(ext) > len(".markdown") {
		return nil
	}
	var low [len(".markdown")]byte
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		low[i] = c
	}
	switch string(low[:len(ext)]) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return parseMarkdown
	case ".go":
		return parseGo
	case ".py", ".pyw":
		return parsePython
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return parseJS
	case ".rs":
		return parseRust
	case ".sh", ".bash", ".zsh":
		return parseShell
	case ".yaml", ".yml":
		return parseYAML
	case ".c":
		return parseC
	case ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx", ".ino":
		return parseCpp // .h 也可能是 C++：C 的写法 C++ 的规则都认
	case ".java":
		return parseJava
	case ".kt", ".kts":
		return parseKotlin
	case ".swift":
		return parseSwift
	case ".cs", ".csx":
		return parseCSharp
	}
	return nil
}

// exts 是有大纲的语言（editor.Language 的 Name）认大纲用的扩展名：状态栏手动换了语言时按它挑解析器。
var exts = map[string]string{"Markdown": ".md", "Go": ".go", "Python": ".py", "JavaScript": ".js", "TypeScript": ".ts",
	"Rust": ".rs", "Shell": ".sh", "YAML": ".yaml", "C": ".c", "C++": ".cpp", "Java": ".java", "Kotlin": ".kt",
	"Swift": ".swift", "C#": ".cs"}

// Ext 是 language 这种语言认大纲用的扩展名；没有大纲的为 ""。
func Ext(language string) string { return exts[language] }

// Supported 是 name 这种文件有没有大纲。
func Supported(name string) bool { return lang(name) != nil }

// Parse 是 name 这个文件（文字 text）的大纲：没有大纲的语言、超过 MaxBytes 的文本为 nil。
func Parse(name, text string) []Symbol {
	p := lang(name)
	if p == nil || len(text) > MaxBytes {
		return nil
	}
	return capSymbols(p(text))
}

// Cap 把多于 MaxSymbols 的符号截掉（同 Parse 里的做法）：语言服务器给的大纲也照这个上限。
func Cap(syms []Symbol) []Symbol { return capSymbols(syms) }

// capSymbols 把多于 MaxSymbols 的截掉（按出现的顺序数，嵌套的也算），末尾加一项"…还有 N 个"。
func capSymbols(syms []Symbol) []Symbol {
	total := count(syms)
	if total <= MaxSymbols {
		return syms
	}
	left := MaxSymbols
	syms = cut(syms, &left)
	return append(syms, Symbol{Name: i18n.Tf("…还有 %d 个", total-MaxSymbols), Kind: Section, Line: -1})
}

func count(syms []Symbol) int {
	n := len(syms)
	for _, s := range syms {
		n += count(s.Children)
	}
	return n
}

func cut(syms []Symbol, left *int) []Symbol {
	for i := range syms {
		if *left == 0 {
			return syms[:i]
		}
		*left--
		syms[i].Children = cut(syms[i].Children, left)
	}
	return syms
}

// Flat 是摊平的大纲里的一项（先根后子）：Path 是带上祖先的名字（"父 › 子"，命令面板的 @ 用），
// Key 认出同一个符号（Path 加上同名的第几个），侧栏的展开和选中跟着它；Depth 从 0 起，Parent 是父项的下标（顶层 -1）。
type Flat struct {
	Symbol
	Path, Key string
	Depth     int
	Parent    int
}

// Tree 是一个文件的大纲：Syms 是原样的树，Flat 摊平（"…还有 N 个"那项不要），Roots / Kids 按 Key 给侧栏的 Outline。
type Tree struct {
	Syms         []Symbol
	Flat         []Flat
	Roots        []string
	Kids         map[string][]string
	ByKey        map[string]int // Key → 在 Flat 里的下标
	More         string         // 截掉了的说明（"…还有 N 个"），没截为空
	byLine       []int          // Flat 下标按 (Line, Depth, 下标) 排好：Sticky / Scope 单趟查
	prefixMaxEnd []int          // byLine[0..i] 中 max(End, Line+1) 的前缀最大值，用来二分跳过已结束的符号
}

// Build 把 syms 摊平成 Tree。
func Build(syms []Symbol) *Tree {
	t := &Tree{Syms: syms, Kids: map[string][]string{}, ByKey: map[string]int{}}
	seen := map[string]int{}
	var walk func(syms []Symbol, prefix string, depth, parent int) []string
	walk = func(syms []Symbol, prefix string, depth, parent int) []string {
		var keys []string
		for _, s := range syms {
			if s.Line < 0 {
				t.More = s.Name
				continue
			}
			p := s.Name
			if prefix != "" {
				p = prefix + " › " + s.Name
			}
			key := p
			if n := seen[p]; n > 0 {
				key = p + "\x00" + strconv.Itoa(n)
			}
			seen[p]++
			i := len(t.Flat)
			t.Flat = append(t.Flat, Flat{Symbol: s, Path: p, Key: key, Depth: depth, Parent: parent})
			t.Flat[i].Children = nil
			t.ByKey[key] = i
			keys = append(keys, key)
			if kids := walk(s.Children, p, depth+1, i); len(kids) > 0 {
				t.Kids[key] = kids
			}
		}
		return keys
	}
	t.Roots = walk(syms, "", 0, -1)
	if n := len(t.Flat); n > 0 {
		t.byLine = make([]int, n)
		for i := range n {
			t.byLine[i] = i
		}
		slices.SortFunc(t.byLine, func(a, b int) int {
			fa, fb := &t.Flat[a], &t.Flat[b]
			if c := cmp.Compare(fa.Line, fb.Line); c != 0 {
				return c
			}
			if c := cmp.Compare(fa.Depth, fb.Depth); c != 0 {
				return c
			}
			return cmp.Compare(a, b)
		})
		t.prefixMaxEnd = make([]int, n)
		hi := 0
		for i, idx := range t.byLine {
			f := &t.Flat[idx]
			hi = max(hi, max(f.End, f.Line+1))
			t.prefixMaxEnd[i] = hi
		}
	}
	return t
}

// At 是第 line 行所在的最里层的符号在 Flat 里的下标：行在 line 之前或就是 line 的符号里最靠后的一个
// （一样靠后的取更深的，同深度取先出现的）；line 在所有符号之前为 -1。
func (t *Tree) At(line int) int {
	if t == nil || len(t.Flat) == 0 {
		return -1
	}
	if len(t.byLine) == len(t.Flat) {
		// byLine 按 (Line, Depth, idx) 升序：先二分找第一个 Line > line 的位置，
		// 它前面那项拥有最大的 (Line, Depth)，再二分回同 (Line, Depth) 里最先出现的 idx。
		hi := sort.Search(len(t.byLine), func(k int) bool {
			return t.Flat[t.byLine[k]].Line > line
		})
		if hi == 0 {
			return -1
		}
		top := &t.Flat[t.byLine[hi-1]]
		lo := sort.Search(hi, func(k int) bool {
			f := &t.Flat[t.byLine[k]]
			return f.Line == top.Line && f.Depth == top.Depth
		})
		return t.byLine[lo]
	}
	best := -1
	for i, f := range t.Flat {
		if f.Line <= line && (best < 0 || f.Line > t.Flat[best].Line || f.Line == t.Flat[best].Line && f.Depth > t.Flat[best].Depth) {
			best = i
		}
	}
	return best
}

// parseMarkdown 是 Markdown 的标题，按级别嵌套（跳级也嵌在上一个更高级的下面）。
func parseMarkdown(text string) []Symbol {
	doc := mdparser.Parse(text)
	type open struct {
		level int
		sym   *Symbol
	}
	var roots []Symbol
	var stack []open
	line, at := 0, 0
	for i := 1; i < doc.Len(); i++ {
		b := doc.Block(i)
		if b.Kind != mdparser.Heading {
			continue
		}
		line += strings.Count(text[at:b.Start], "\n")
		at = b.Start
		s := Symbol{Name: strings.TrimSpace(mdparser.PlainText(doc.Inlines(i))), Kind: Heading, Line: line}
		if s.Name == "" {
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].level >= b.Level {
			stack[len(stack)-1].sym.End = line
			stack = stack[:len(stack)-1]
		}
		var sym *Symbol
		if len(stack) == 0 {
			roots = append(roots, s)
			sym = &roots[len(roots)-1]
		} else {
			p := stack[len(stack)-1].sym
			p.Children = append(p.Children, s)
			sym = &p.Children[len(p.Children)-1]
		}
		stack = append(stack, open{b.Level, sym})
	}
	if len(stack) > 0 {
		end := line + strings.Count(text[at:], "\n") + 1
		for _, o := range stack {
			o.sym.End = end
		}
	}
	return roots
}

// parseGo 是 Go 文件的顶层声明：函数、类型（这个文件里的方法挂在它下面，别处的类型的方法平铺成 "(T) M"）、
// const / var（一组一项，名字做子项）。有语法错误的文件用 go/parser 给的那部分。
func parseGo(text string) []Symbol {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "", text, parser.SkipObjectResolution)
	if f == nil || len(f.Decls) == 0 {
		return nil
	}
	tf := fset.File(f.Pos())
	// 物理行号（不按 //line 指令改：生成的文件里常有，按它算会跳到别处、甚至超出文件末尾）
	lineOf := func(p token.Pos) int {
		if tf != nil && p.IsValid() {
			return tf.PositionFor(p, false).Line - 1
		}
		return fset.PositionFor(p, false).Line - 1
	}
	endOf := func(n ast.Node) int { return lineOf(n.End()) + 1 } // End 是最后一个字后面：还在最后那一行
	var at map[string]int                                        // 类型名 → 在 out 里的下标（pass 1 先占坑 -1）
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.TYPE {
			for _, sp := range g.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok && ts.Name != nil {
					if at == nil {
						at = map[string]int{}
					}
					at[ts.Name.Name] = -1
				}
			}
		}
	}
	var out []Symbol
	var methods map[string][]Symbol
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name == nil {
				continue
			}
			if d.Recv == nil || len(d.Recv.List) == 0 {
				out = append(out, Symbol{Name: d.Name.Name, Kind: Func, Line: lineOf(d.Pos()), End: endOf(d)})
				continue
			}
			recv, ptr := recvType(d.Recv.List[0].Type)
			detail := recv
			if ptr {
				detail = "*" + recv
			}
			m := Symbol{Name: d.Name.Name, Detail: detail, Kind: Method, Line: lineOf(d.Pos()), End: endOf(d)}
			if _, ok := at[recv]; ok {
				if methods == nil {
					methods = map[string][]Symbol{}
				}
				methods[recv] = append(methods[recv], m)
			} else {
				m.Name, m.Detail = "("+detail+") "+m.Name, ""
				out = append(out, m)
			}
		case *ast.GenDecl:
			switch d.Tok {
			case token.TYPE:
				for _, sp := range d.Specs {
					if ts, ok := sp.(*ast.TypeSpec); ok && ts.Name != nil {
						at[ts.Name.Name] = len(out)
						out = append(out, Symbol{Name: ts.Name.Name, Kind: Type, Line: lineOf(ts.Pos()), End: endOf(ts)})
					}
				}
			case token.CONST, token.VAR:
				kind := Const
				groupName := "const (…)"
				if d.Tok == token.VAR {
					kind = Var
					groupName = "var (…)"
				}
				var names []Symbol
				for _, sp := range d.Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok {
						for _, n := range vs.Names {
							if n.Name != "_" {
								names = append(names, Symbol{Name: n.Name, Kind: kind, Line: lineOf(n.Pos()), End: endOf(vs)})
							}
						}
					}
				}
				if d.Lparen.IsValid() {
					out = append(out, Symbol{Name: groupName, Kind: Section, Line: lineOf(d.Pos()), End: endOf(d), Children: names})
				} else {
					out = append(out, names...)
				}
			}
		}
	}
	for name, ms := range methods {
		if i, ok := at[name]; ok && i >= 0 {
			if len(out[i].Children) == 0 {
				out[i].Children = ms
			} else {
				out[i].Children = append(out[i].Children, ms...)
			}
		}
	}
	return out
}

// recvType 是方法接收者的类型名（去掉 * 和类型参数），ptr 是不是指针接收者。
func recvType(e ast.Expr) (name string, ptr bool) {
	if s, ok := e.(*ast.StarExpr); ok {
		e, ptr = s.X, true
	}
	switch t := e.(type) {
	case *ast.IndexExpr:
		e = t.X
	case *ast.IndexListExpr:
		e = t.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name, ptr
	}
	return "?", ptr
}

// parsePython 是 def / class，按缩进嵌套（类里的 def 是方法）；一个到缩进不比它深的下一行（空行、只有注释的行不算）为止。
func parsePython(text string) []Symbol {
	type open struct {
		indent int
		sym    *Symbol
	}
	var roots []Symbol
	var stackBuf [16]open
	stack := stackBuf[:0]
	quote := "" // 在没收尾的三引号字符串里：那几行的缩进不算
	i := 0
	for rest, more := text, true; more; i++ {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line, rest = rest[:nl], rest[nl+1:]
		} else {
			line, more = rest, false
		}
		if quote != "" {
			quote = scanPyTriple(line, quote)
			continue
		}
		indent, leadEnd := 0, 0
		for leadEnd < len(line) {
			switch line[leadEnd] {
			case ' ':
				indent++
				leadEnd++
				continue
			case '\t':
				indent += 4
				leadEnd++
				continue
			}
			break
		}
		var first byte
		if leadEnd < len(line) && line[leadEnd] > ' ' && line[leadEnd] < 0x80 {
			first = line[leadEnd]
		} else {
			code := strings.TrimSpace(line[leadEnd:])
			if code == "" {
				continue
			}
			first = code[0]
		}
		if first == '#' {
			continue
		}
		quote = scanPyTriple(line[leadEnd:], "")
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack[len(stack)-1].sym.End = i
			stack = stack[:len(stack)-1]
		}
		if first != 'd' && first != 'c' && first != 'a' {
			continue
		}
		kw, name, ok := matchPyDef(line[leadEnd:])
		if !ok {
			continue
		}
		s := Symbol{Name: name, Kind: Func, Line: i}
		if kw == "class" {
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
		o.sym.End = i
	}
	return roots
}

// matchPyDef 等价于 ^(\s*)(?:async\s+)?(def|class)\s+(\w+)，零分配。
func matchPyDef(s string) (kw, name string, ok bool) {
	p := skipRE2Space(s)
	if strings.HasPrefix(s[p:], "async") && p+5 < len(s) && isRE2Space(s[p+5]) {
		p += 5 + skipRE2Space(s[p+5:])
	}
	switch {
	case strings.HasPrefix(s[p:], "def"):
		kw = "def"
		p += 3
	case strings.HasPrefix(s[p:], "class"):
		kw = "class"
		p += 5
	default:
		return "", "", false
	}
	if p >= len(s) || !isRE2Space(s[p]) {
		return "", "", false
	}
	p += skipRE2Space(s[p:])
	start := p
	for p < len(s) && isWord(s[p]) {
		p++
	}
	if p == start {
		return "", "", false
	}
	return kw, s[start:p], true
}

// scanPyTriple 按 Python 词法扫一行，更新跨行三引号状态：不在三引号里时遇 # 注释停下，单行引号里的三引号和 # 也不算数。
func scanPyTriple(line, quote string) string {
	for i := 0; i < len(line); {
		if quote != "" {
			q0 := quote[0]
			for i < len(line) {
				c := line[i]
				if c == '\\' {
					i += 2
					continue
				}
				if c == q0 && i+2 < len(line) && line[i+1] == q0 && line[i+2] == q0 {
					quote = ""
					i += 3
					break
				}
				i++
			}
			continue
		}
		for i < len(line) {
			c := line[i]
			if c == '#' {
				return ""
			}
			if c != '"' && c != '\'' {
				i++
				continue
			}
			if i+2 < len(line) && line[i+1] == c && line[i+2] == c {
				quote = line[i : i+3]
				i += 3
				break
			}
			// 单行字符串：跳过里面的引号和 #
			i++
			for i < len(line) && line[i] != c {
				if line[i] == '\\' {
					i++
				}
				i++
			}
			if i < len(line) {
				i++
			}
		}
	}
	return quote
}

// rule 是按行认一种符号的正则：name 是名字在第几组，kind 是种类；keyword > 0 时那一组（关键字）定种类、写进 Detail。
// col0 / needByte / needStr / firstWords 是正则前的廉价预过滤条件（不改变匹配结果）；其余几项只有数花括号的语言（braceLang）用。
type rule struct {
	re      *regexp.Regexp
	name    int
	kind    Kind
	keyword int

	col0       bool     // 正则从第 0 列起（不允许前导空白，且首字符是词字符）
	needByte   byte     // 行内必须包含的字节（如 '('）
	needStr    string   // 行内必须包含的子串（如 "=>"、"::"）
	firstWords []string // 跳过前导空白后的第一个词必须在此列表里

	body     bool   // 等到它自己的 { 才算（C / C++ 的函数和类：分号结尾的是原型、前置声明、调用）
	decl     bool   // 在类型里面不用等 {（类里的 void f(); 也列）
	ctor     bool   // 名字（去掉 ~）要和所在的类型同名：构造 / 析构函数
	noMacro  bool   // 全大写的名字不算（顶格的 FOO(…) 多半是宏）
	fallback string // 名字那一组是空的时候用它（Kotlin 的 companion object）
	typ      int    // "类型"那一段在第几组：第一个词在 notTypes 里的不算（return f(、new Foo(）
	detail   int    // 这一组（去掉末尾的 ::）写进 Detail，种类算 Method（C++ 的 Foo::bar）
}

// parseByLine 按行调用 match 构造平铺大纲（每项 End 指向下一项行号，最后一项到文件末尾）。
func parseByLine(text string, match func(line string) (Symbol, bool)) []Symbol {
	var out []Symbol
	i := 0
	for rest, more := text, true; more; i++ {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line, rest = rest[:nl], rest[nl+1:]
		} else {
			line, more = rest, false
		}
		s, ok := match(line)
		if !ok {
			continue
		}
		s.Line = i
		if n := len(out); n > 0 {
			out[n-1].End = i
		}
		out = append(out, s)
	}
	if n := len(out); n > 0 {
		out[n-1].End = i
	}
	return out
}

func parseJS(text string) []Symbol    { return parseByLine(text, matchJS) }
func parseRust(text string) []Symbol  { return parseByLine(text, matchRust) }
func parseShell(text string) []Symbol { return parseByLine(text, matchShell) }
func parseYAML(text string) []Symbol  { return parseByLine(text, matchYAML) }

// matchJS 匹配 JS / TS 声明：
//  1. ^\s*(export\s+)?(default\s+)?(async\s+)?(function\*?|class)\s+(\w+)
//  2. ^\s*(export\s+)?(const|let|var)\s+(\w+)\s*=\s*(async\s*)?\(.*\)\s*=>
func matchJS(line string) (Symbol, bool) {
	p := skipRE2Space(line)
	if p >= len(line) {
		return Symbol{}, false
	}
	q := p
	if strings.HasPrefix(line[q:], "export") && q+6 < len(line) && isRE2Space(line[q+6]) {
		q += 6 + skipRE2Space(line[q+6:])
	}
	// 规则 0
	r0 := q
	if strings.HasPrefix(line[r0:], "default") && r0+7 < len(line) && isRE2Space(line[r0+7]) {
		r0 += 7 + skipRE2Space(line[r0+7:])
	}
	if strings.HasPrefix(line[r0:], "async") && r0+5 < len(line) && isRE2Space(line[r0+5]) {
		r0 += 5 + skipRE2Space(line[r0+5:])
	}
	kw := ""
	switch {
	case strings.HasPrefix(line[r0:], "function"):
		r0 += 8
		if r0 < len(line) && line[r0] == '*' {
			r0++
		}
		kw = "function"
	case strings.HasPrefix(line[r0:], "class"):
		r0 += 5
		kw = "class"
	}
	if kw != "" && r0 < len(line) && isRE2Space(line[r0]) {
		r0 += skipRE2Space(line[r0:])
		start := r0
		for r0 < len(line) && isWord(line[r0]) {
			r0++
		}
		if r0 > start {
			s := Symbol{Name: line[start:r0], Kind: keywordKind(kw)}
			if s.Kind != Func {
				s.Detail = kw
			}
			return s, true
		}
	}
	// 规则 1：箭头函数
	if !strings.Contains(line[q:], "=>") {
		return Symbol{}, false
	}
	r1 := q
	switch {
	case strings.HasPrefix(line[r1:], "const"):
		r1 += 5
	case strings.HasPrefix(line[r1:], "let"):
		r1 += 3
	case strings.HasPrefix(line[r1:], "var"):
		r1 += 3
	default:
		return Symbol{}, false
	}
	if r1 >= len(line) || !isRE2Space(line[r1]) {
		return Symbol{}, false
	}
	r1 += skipRE2Space(line[r1:])
	start := r1
	for r1 < len(line) && isWord(line[r1]) {
		r1++
	}
	if r1 == start {
		return Symbol{}, false
	}
	name := line[start:r1]
	r1 += skipRE2Space(line[r1:])
	if r1 >= len(line) || line[r1] != '=' {
		return Symbol{}, false
	}
	r1++
	r1 += skipRE2Space(line[r1:])
	if strings.HasPrefix(line[r1:], "async") {
		after := r1 + 5
		after += skipRE2Space(line[after:])
		if after < len(line) && line[after] == '(' {
			r1 = after
		}
	}
	if r1 >= len(line) || line[r1] != '(' {
		return Symbol{}, false
	}
	rest := line[r1+1:]
	for off := 0; off < len(rest); {
		idx := strings.Index(rest[off:], "=>")
		if idx < 0 {
			return Symbol{}, false
		}
		arrow := off + idx
		k := arrow - 1
		for k >= 0 && isRE2Space(rest[k]) {
			k--
		}
		if k >= 0 && rest[k] == ')' {
			return Symbol{Name: name, Kind: Func}, true
		}
		off = arrow + 2
	}
	return Symbol{}, false
}

// matchRust 匹配 Rust 声明：^\s*(pub(\([\w:]+\))?\s+)?((async|const|unsafe)\s+)*(fn|struct|enum|trait|impl|mod)\s+(\w+)
func matchRust(line string) (Symbol, bool) {
	p := skipRE2Space(line)
	if p >= len(line) {
		return Symbol{}, false
	}
	if strings.HasPrefix(line[p:], "pub") {
		q := p + 3
		if q < len(line) && line[q] == '(' {
			q++
			start := q
			for q < len(line) && (isWord(line[q]) || line[q] == ':') {
				q++
			}
			if q == start || q >= len(line) || line[q] != ')' {
				return Symbol{}, false
			}
			q++
		}
		if q >= len(line) || !isRE2Space(line[q]) {
			return Symbol{}, false
		}
		p = q + skipRE2Space(line[q:])
	}
	for {
		adv := 0
		switch {
		case strings.HasPrefix(line[p:], "async"):
			adv = 5
		case strings.HasPrefix(line[p:], "const"):
			adv = 5
		case strings.HasPrefix(line[p:], "unsafe"):
			adv = 6
		}
		if adv == 0 || p+adv >= len(line) || !isRE2Space(line[p+adv]) {
			break
		}
		p += adv + skipRE2Space(line[p+adv:])
	}
	kw := ""
	switch {
	case strings.HasPrefix(line[p:], "fn"):
		kw = "fn"
	case strings.HasPrefix(line[p:], "struct"):
		kw = "struct"
	case strings.HasPrefix(line[p:], "enum"):
		kw = "enum"
	case strings.HasPrefix(line[p:], "trait"):
		kw = "trait"
	case strings.HasPrefix(line[p:], "impl"):
		kw = "impl"
	case strings.HasPrefix(line[p:], "mod"):
		kw = "mod"
	default:
		return Symbol{}, false
	}
	p += len(kw)
	if p >= len(line) || !isRE2Space(line[p]) {
		return Symbol{}, false
	}
	p += skipRE2Space(line[p:])
	start := p
	for p < len(line) && isWord(line[p]) {
		p++
	}
	if p == start {
		return Symbol{}, false
	}
	s := Symbol{Name: line[start:p], Kind: keywordKind(kw)}
	if s.Kind != Func {
		s.Detail = kw
	}
	return s, true
}

// matchShell 匹配 Shell 函数：^(\w[\w-]*)\s*\(\) 或 ^function\s+(\w[\w-]*)
func matchShell(line string) (Symbol, bool) {
	if len(line) == 0 || !isWord(line[0]) {
		return Symbol{}, false
	}
	j := 1
	for j < len(line) && (isWord(line[j]) || line[j] == '-') {
		j++
	}
	k := j + skipRE2Space(line[j:])
	if k+1 < len(line) && line[k] == '(' && line[k+1] == ')' {
		return Symbol{Name: line[:j], Kind: Func}, true
	}
	if j == 8 && line[:8] == "function" && j < len(line) && isRE2Space(line[j]) {
		if k < len(line) && isWord(line[k]) {
			start := k
			k++
			for k < len(line) && (isWord(line[k]) || line[k] == '-') {
				k++
			}
			return Symbol{Name: line[start:k], Kind: Func}, true
		}
	}
	return Symbol{}, false
}

// matchYAML 匹配 YAML 顶格键：^([\w.-]+):
func matchYAML(line string) (Symbol, bool) {
	j := 0
	for j < len(line) {
		c := line[j]
		if isWord(c) || c == '.' || c == '-' {
			j++
			continue
		}
		break
	}
	if j == 0 || j >= len(line) || line[j] != ':' {
		return Symbol{}, false
	}
	return Symbol{Name: line[:j], Kind: Var}, true
}

// isRE2Space 判断 c 是否属于 RE2 正则的 \s（[\t\n\f\r ]）。
func isRE2Space(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// skipRE2Space 返回 s 开头连续 RE2 空白的长度。
func skipRE2Space(s string) int {
	i := 0
	for i < len(s) && isRE2Space(s[i]) {
		i++
	}
	return i
}

// firstIdent 返回 s 开头连续的 ASCII 词字符（\w）。
func firstIdent(s string) string {
	i := 0
	for i < len(s) && isWord(s[i]) {
		i++
	}
	return s[:i]
}

// hasWord 判断 w 是否在 words 里。
func hasWord(words []string, w string) bool {
	if w == "" {
		return false
	}
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

// subStr 按 FindStringSubmatchIndex 的下标取第 k 个捕获组。
func subStr(s string, loc []int, k int) string {
	a, b := loc[2*k], loc[2*k+1]
	if a < 0 {
		return ""
	}
	return s[a:b]
}

// keywordKind 是关键字对应的种类。
func keywordKind(kw string) Kind {
	switch kw {
	case "class", "interface", "record", "object", "companion", "protocol", "actor":
		return Class
	case "struct", "enum", "trait", "union":
		return Type
	case "impl", "mod", "namespace", "extension":
		return Section
	}
	return Func // fn、function、fun、func
}

// C / C++ 的"类型… 名字("：类型是一个或几个词（可以带 :: 和 <…>，空格、* 和 & 隔开），名字可以是 ~析构、operator…
const (
	cAttr = `^\s*(?:\[\[[^\]]*\]\]\s*)*`
	cType = `((?:[A-Za-z_][\w:]*(?:<[^;{}()=]*>)?[\s\*&]+)+)`
	cName = `(~?\w+|operator\s*(?:\(\)|[^\s(]+))\s*\(`
)

var (
	cFunc  = rule{re: regexp.MustCompile(cAttr + cType + cName), name: 2, kind: Func, needByte: '(', typ: 1, body: true, decl: true}
	krFunc = rule{re: regexp.MustCompile(`^([A-Za-z_]\w*)\s*\(`), name: 1, kind: Func, col0: true, needByte: '(', body: true, noMacro: true} // 返回类型在上一行

	cBrace = &braceLang{pre: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:typedef\s+)?(struct|union|enum)\s+(?:[A-Za-z_]\w*\s+)*?([A-Za-z_]\w*)\s*(?:\{.*)?$`), name: 2, kind: Type, keyword: 1, firstWords: []string{"typedef", "struct", "union", "enum"}, body: true},
		cFunc, krFunc,
	}}
	cppBrace = &braceLang{pre: true, rawStr: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:inline\s+)?(namespace)\s+([\w:]+)\s*(?:\{.*)?$`), name: 2, kind: Section, keyword: 1, needStr: "namespace", firstWords: []string{"inline", "namespace"}, body: true},
		{re: regexp.MustCompile(`^\s*(?:template\s*<[^;{}]*>\s*)?(?:typedef\s+)?(class|struct|union|enum(?:\s+class|\s+struct)?)\s+(?:[A-Za-z_]\w*\s+)*?([A-Za-z_]\w*)\s*(?:final\s*)?(?::[^;{]*)?(?:\{.*)?$`), name: 2, kind: Class, keyword: 1, firstWords: []string{"template", "typedef", "class", "struct", "union", "enum"}, body: true},
		{re: regexp.MustCompile(cAttr + `((?:[A-Za-z_][\w:]*(?:<[^;{}()=]*>)?[\s\*&]+)*)((?:\w+(?:<[^;{}()=]*>)?::)+)` + cName), name: 3, kind: Func, needByte: '(', needStr: "::", typ: 1, detail: 2, body: true},
		{re: regexp.MustCompile(`^\s*(?:(?:explicit|inline|constexpr|consteval|virtual)\s+)*(~?\w+)\s*\(`), name: 1, kind: Func, needByte: '(', ctor: true, body: true, decl: true},
		cFunc, krFunc,
	}}
	javaBrace = &braceLang{triple: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|sealed|non-sealed|strictfp)\s+)*(class|interface|enum|record|@interface)\s+(\w+)`), name: 2, kind: Class, keyword: 1},
		{re: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private)\s+)*(\w+)\s*\(`), name: 1, kind: Func, needByte: '(', ctor: true},
		{re: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|synchronized|native|default|strictfp)\s+)*(?:<[\w\s,.?<>\[\]&]*>\s+)?([\w.$]+(?:<[\w\s,.?<>\[\]&]*>)?(?:\[\])*)\s+(\w+)\s*\(`), name: 2, kind: Func, needByte: '(', typ: 1},
	}}
	kotlinBrace = &braceLang{triple: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(companion\s+object)\b(?:\s+(\w+))?`), name: 2, kind: Class, keyword: 1, needStr: "companion", fallback: "Companion"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(class|interface|object)\s+(\w+)`), name: 2, kind: Class, keyword: 1},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?fun\s+(?:<[^>]*>\s*)?(?:[\w.<>?, *]+\.)?(\w+|` + "`[^`]+`" + `)\s*\(`), name: 1, kind: Func, needByte: '(', needStr: "fun"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(constructor)\s*\(`), name: 1, kind: Func, needByte: '(', needStr: "constructor"},
	}}
	swiftBrace = &braceLang{triple: true, pre: true, ppIf: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?func\s+([^\s(<]+)`), name: 1, kind: Func, needStr: "func"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(init|deinit)\b`), name: 1, kind: Func, needStr: "init"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(class|struct|enum|protocol|extension|actor)\s+([\w.]+)`), name: 2, kind: Class, keyword: 1},
	}}
	csBrace = &braceLang{triple: true, verbatim: true, pre: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(namespace)\s+([\w.]+)\s*(?:[{;].*)?$`), name: 2, kind: Section, keyword: 1, needStr: "namespace", firstWords: []string{"namespace"}},
		{re: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|unsafe|new|file|ref)\s+)*(class|struct|interface|enum|record(?:\s+(?:class|struct))?)\s+(\w+)`), name: 2, kind: Class, keyword: 1},
		{re: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|extern|unsafe)\s+)*(~?\w+)\s*\(`), name: 1, kind: Func, needByte: '(', ctor: true},
		{re: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|virtual|override|abstract|sealed|async|extern|unsafe|new|partial|readonly|ref)\s+)*([\w.]+(?:<[\w\s,.?<>\[\]&]*>)?(?:\[,*\])*\??)\s+([\w.]*\w)\s*(?:<[\w\s,.?<>\[\]&]*>)?\s*\(`), name: 2, kind: Func, needByte: '(', typ: 1},
	}}

	// 预绑定花括号语言的方法值，避免每次 lang / Supported / Parse 分配闭包。
	parseC      = cBrace.parse
	parseCpp    = cppBrace.parse
	parseJava   = javaBrace.parse
	parseKotlin = kotlinBrace.parse
	parseSwift  = swiftBrace.parse
	parseCSharp = csBrace.parse
)
