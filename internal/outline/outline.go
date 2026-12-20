// Package outline 从文件的文字里列出大纲：Markdown 的标题、Go 的声明（go/parser），Python、JS / TS、Rust、
// Shell、YAML 按行用正则认，C、C++、Java、Kotlin、Swift、C# 按行认、数花括号嵌套（brace.go）。
// 纯函数，不碰界面；侧栏的大纲模式和命令面板的 @ 用它。
package outline

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	mdparser "github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/mdprep"
	"github.com/lemoeade/grove/internal/textenc"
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
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return parseMarkdown
	case ".go":
		return parseGo
	case ".py", ".pyw":
		return parsePython
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return byLine(jsRules)
	case ".rs":
		return byLine(rustRules)
	case ".sh", ".bash", ".zsh":
		return byLine(shellRules)
	case ".yaml", ".yml":
		return byLine(yamlRules)
	case ".c":
		return cBrace.parse
	case ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx", ".ino":
		return cppBrace.parse // .h 也可能是 C++：C 的写法 C++ 的规则都认
	case ".java":
		return javaBrace.parse
	case ".kt", ".kts":
		return kotlinBrace.parse
	case ".swift":
		return swiftBrace.parse
	case ".cs", ".csx":
		return csBrace.parse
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

// Parse 是 name 这个文件（文字 text）的大纲：没有大纲的语言、超过 MaxBytes 的文本为 nil。行号和缓冲区的一样：
// \r\n、单独的 \r（老 Mac 的文件）也各是一行。
func Parse(name, text string) []Symbol {
	p := lang(name)
	if p == nil || len(text) > MaxBytes {
		return nil
	}
	return Cap(p(textenc.LF(text))) // 磁盘上的原文；缓冲区里的已经都是 \n，LF 原样返回
}

// Cap 把多于 MaxSymbols 的符号截掉（按出现的顺序数，嵌套的也算），末尾加一项"…还有 N 个"：语言服务器给的大纲也照这个上限。
func Cap(syms []Symbol) []Symbol {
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

// Flat 是摊平的大纲里的一项（先根后子）：Path 是带上祖先的名字（"父 › 子"，命令面板的 @ 用；祖先那一段太长时见 clip），
// Key 认出同一个符号（Path 加上同名的第几个），侧栏的展开和选中跟着它；Depth 从 0 起，Parent 是父项的下标（顶层 -1）。
type Flat struct {
	Symbol
	Path, Key string
	Depth     int
	Parent    int
}

// Tree 是一个文件的大纲：Syms 是原样的树，Flat 摊平（"…还有 N 个"那项不要），Roots / Kids 按 Key 给侧栏的 Outline。
type Tree struct {
	Syms  []Symbol
	Flat  []Flat
	Roots []string
	Kids  map[string][]string
	ByKey map[string]int // Key → 在 Flat 里的下标
	More  string         // 截掉了的说明（"…还有 N 个"），没截为空
}

// maxPrefix 是 Path 里祖先那一段最多几个字节。不封顶的话每个符号都把所有祖先的名字再抄一遍：嵌 2000 层、名字 500 个字的
// 一个 1 MB 的文件，Path 加起来是 1 GB；一个 300 KB 的标题下面 2000 个小标题是 600 MB。
const maxPrefix = 1024

// clip 把要做前缀的路径 p 缩到 maxPrefix 上下：从外层去掉祖先，写成 "… › 里面的几层"；最里面那个名字自己就超了的留它的开头。
func clip(p string) string {
	if len(p) <= maxPrefix {
		return p
	}
	const sep = " › "
	if _, in, ok := strings.Cut(p[len(p)-maxPrefix:], sep); ok {
		return "…" + sep + in
	}
	lead := ""
	if i := strings.LastIndex(p, sep); i >= 0 {
		lead, p = "…"+sep, p[i+len(sep):]
	}
	if len(p) > maxPrefix {
		k := maxPrefix
		for k > 0 && !utf8.RuneStart(p[k]) {
			k--
		}
		p = p[:k] + "…"
	}
	return lead + p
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
			if kids := walk(s.Children, clip(p), depth+1, i); len(kids) > 0 {
				t.Kids[key] = kids
			}
		}
		return keys
	}
	t.Roots = walk(syms, "", 0, -1)
	return t
}

// At 是第 line 行所在的最里层的符号在 Flat 里的下标：行在 line 之前或就是 line 的符号里最靠后的一个
// （一样靠后的取更深的）；line 在所有符号之前为 -1。
func (t *Tree) At(line int) int {
	best := -1
	for i, f := range t.Flat {
		if f.Line <= line && (best < 0 || f.Line > t.Flat[best].Line || f.Line == t.Flat[best].Line && f.Depth > t.Flat[best].Depth) {
			best = i
		}
	}
	return best
}

// parseMarkdown 是 Markdown 的标题，按级别嵌套（跳级也嵌在上一个更高级的下面）。开头的 front matter 不是正文，
// 和预览一样（mdprep）不照 Markdown 认：换成一样多的空行，行号不变。
func parseMarkdown(text string) []Symbol {
	if n := mdprep.FrontMatterLines(text); n > 0 {
		end := 0
		for range n {
			k := strings.IndexByte(text[end:], '\n')
			if k < 0 { // 结尾的分隔线是最后一行，后面没有换行
				end = len(text)
				break
			}
			end += k + 1
		}
		text = strings.Repeat("\n", strings.Count(text[:end], "\n")) + text[end:]
	}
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
	for _, o := range stack {
		o.sym.End = lineCount(text)
	}
	return roots
}

// lineCount 是 text 有几行（和编辑器数的一样：末尾的换行后面还有一个空行）。
func lineCount(text string) int { return strings.Count(text, "\n") + 1 }

// parseGo 是 Go 文件的顶层声明：函数、类型（这个文件里的方法挂在它下面，别处的类型的方法平铺成 "(T) M"）、
// const / var（一组一项，名字做子项）。有语法错误的文件用 go/parser 给的那部分。
func parseGo(text string) []Symbol {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "", text, parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	// 物理行号（不按 //line 指令改：生成的文件里常有，按它算会跳到别处、甚至超出文件末尾）
	lineOf := func(p token.Pos) int { return fset.PositionFor(p, false).Line - 1 }
	// End 是最后一个字后面：还在最后那一行。少了收尾的 } 或 ) 的声明，go/parser 把收尾记在文件末尾，End 是它后面一个，
	// 出了文件、行号算出来是 0：按文件末尾算
	eof := token.Pos(fset.Base() - 1)
	endOf := func(n ast.Node) int { return lineOf(min(n.End(), eof)) + 1 }
	types := map[string]bool{}
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.TYPE {
			for _, sp := range g.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok && ts.Name != nil {
					types[ts.Name.Name] = true
				}
			}
		}
	}
	var out []Symbol
	at := map[string]int{} // 类型名 → 在 out 里的下标
	methods := map[string][]Symbol{}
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
			if types[recv] {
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
				if d.Tok == token.VAR {
					kind = Var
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
					out = append(out, Symbol{Name: d.Tok.String() + " (…)", Kind: Section, Line: lineOf(d.Pos()), End: endOf(d), Children: names})
				} else {
					out = append(out, names...)
				}
			}
		}
	}
	for name, ms := range methods {
		if i, ok := at[name]; ok {
			out[i].Children = append(out[i].Children, ms...)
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

var pyDef = rule{re: regexp.MustCompile(`^(\s*)(?:async\s+)?(def|class)\s+(\w+)`), first: []string{"def", "class", "async"}}

// parsePython 是 def / class，按缩进嵌套（类里的 def 是方法）；一个到缩进不比它深的下一行（空行、只有注释的行不算）为止。
func parsePython(text string) []Symbol {
	type open struct {
		indent int
		sym    *Symbol
	}
	var roots []Symbol
	var stack []open
	quote := "" // 在没收尾的三引号字符串里：那几行的缩进不算
	i := -1
	for line := range strings.SplitSeq(text, "\n") {
		i++
		inStr := quote != ""
		quote = pyQuote(line, quote)
		code := strings.TrimSpace(line)
		if inStr || code == "" || code[0] == '#' {
			continue
		}
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		indent := len(lead) + 3*strings.Count(lead, "\t") // 一个 tab 算 4 格
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack[len(stack)-1].sym.End = i
			stack = stack[:len(stack)-1]
		}
		m := pyDef.find(line, firstWord(line))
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
		o.sym.End = lineCount(text)
	}
	return roots
}

// pyQuote 扫一行 Python，返回行末还没收尾的三引号，没有为空；quote 是行首就在里面的那个。
// 注释里的、单行字符串里的三引号不算。
func pyQuote(line, quote string) string {
	i := 0
	if quote == "" {
		if i = strings.IndexAny(line, `"'#`); i < 0 {
			return ""
		}
	}
	for i < len(line) {
		rest := line[i:]
		switch {
		case quote != "" && rest[0] == '\\':
			i += 2
		case quote != "" && strings.HasPrefix(rest, quote):
			i, quote = i+len(quote), ""
		case quote != "":
			i++
		case rest[0] == '#':
			return ""
		case strings.HasPrefix(rest, `"""`), strings.HasPrefix(rest, "'''"):
			i, quote = i+3, rest[:3]
		case rest[0] == '"', rest[0] == '\'':
			i, quote = i+1, rest[:1]
		default:
			i++
		}
	}
	if len(quote) == 1 { // 单行的字符串到行末为止
		return ""
	}
	return quote
}

// rule 是按行认一种符号的正则：name 是名字在第几组，kind 是种类；keyword > 0 时那一组（关键字）定种类、写进 Detail。
// body 起的几项只有数花括号的语言（braceLang）用。
type rule struct {
	re      *regexp.Regexp
	name    int
	kind    Kind
	keyword int

	// 跑正则之前的筛子，只为快（工作区的符号索引要把每个源文件过一遍，大多数行不是声明）：正则认得的行一定过得了。
	first []string // 行里的第一个词是其中一个
	need  string   // 行里有这一段

	body     bool   // 等到它自己的 { 才算（C / C++ 的函数和类：分号结尾的是原型、前置声明、调用）
	decl     bool   // 在类型里面不用等 {（类里的 void f(); 也列）
	ctor     bool   // 名字（去掉 ~）要和所在的类型同名：构造 / 析构函数
	noMacro  bool   // 全大写的名字不算（顶格的 FOO(…) 多半是宏）
	fallback string // 名字那一组是空的时候用它（Kotlin 的 companion object）
	typ      int    // "类型"那一段在第几组：第一个词在 notTypes 里的不算（return f(、new Foo(）
	detail   int    // 这一组（去掉末尾的 ::）写进 Detail，种类算 Method（C++ 的 Foo::bar）
}

// find 用 r 认 line，返回各组，不是为 nil；first 是 line 的第一个词（firstWord）。
func (r *rule) find(line, first string) []string {
	if r.first != nil && !slices.Contains(r.first, first) || !strings.Contains(line, r.need) {
		return nil
	}
	return r.re.FindStringSubmatch(line)
}

// firstWord 是 line 去掉前导空白后打头的那个词（\w+），不是词打头的为空。
func firstWord(line string) string {
	line = strings.TrimLeft(line, " \t\r\f")
	n := 0
	for n < len(line) && isWord(line[n]) {
		n++
	}
	return line[:n]
}

var jsRules = []rule{
	{re: regexp.MustCompile(`^\s*(export\s+)?(default\s+)?(async\s+)?(function\*?|class)\s+(\w+)`), name: 5, kind: Func, keyword: 4, first: []string{"export", "default", "async", "function", "class"}},
	{re: regexp.MustCompile(`^\s*(export\s+)?(const|let|var)\s+(\w+)\s*=\s*(async\s*)?\(.*\)\s*=>`), name: 3, kind: Func, need: "=>"},
}

var rustRules = []rule{
	{re: regexp.MustCompile(`^\s*(pub(\([\w:]+\))?\s+)?((async|const|unsafe)\s+)*(fn|struct|enum|trait|impl|mod)\s+(\w+)`), name: 6, kind: Func, keyword: 5, first: []string{"pub", "async", "const", "unsafe", "fn", "struct", "enum", "trait", "impl", "mod"}},
}

var shellRules = []rule{
	{re: regexp.MustCompile(`^(\w[\w-]*)\s*\(\)`), name: 1, kind: Func, need: "()"},
	{re: regexp.MustCompile(`^function\s+(\w[\w-]*)`), name: 1, kind: Func, first: []string{"function"}},
}

var yamlRules = []rule{
	{re: regexp.MustCompile(`^([\w.-]+):`), name: 1, kind: Var, need: ":"},
}

// byLine 是按行套 rules 的平铺大纲（每行第一个认出来的那条算）。
func byLine(rules []rule) func(string) []Symbol {
	return func(text string) []Symbol {
		var out []Symbol
		i := -1
		for line := range strings.SplitSeq(text, "\n") {
			i++
			first := firstWord(line)
			for k := range rules {
				r := &rules[k]
				m := r.find(line, first)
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
			out[n-1].End = lineCount(text)
		}
		return out
	}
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
	cFunc  = rule{re: regexp.MustCompile(cAttr + cType + cName), name: 2, kind: Func, need: "(", typ: 1, body: true, decl: true}
	krFunc = rule{re: regexp.MustCompile(`^([A-Za-z_]\w*)\s*\(`), name: 1, kind: Func, need: "(", body: true, noMacro: true} // 返回类型在上一行

	cBrace = &braceLang{pre: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:typedef\s+)?(struct|union|enum)\s+(?:[A-Za-z_]\w*\s+)*?([A-Za-z_]\w*)\s*(?:\{.*)?$`), name: 2, kind: Type, keyword: 1, first: []string{"typedef", "struct", "union", "enum"}, body: true},
		cFunc, krFunc,
	}}
	cppBrace = &braceLang{pre: true, rawStr: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:inline\s+)?(namespace)\s+([\w:]+)\s*(?:\{.*)?$`), name: 2, kind: Section, keyword: 1, need: "namespace", body: true},
		{re: regexp.MustCompile(`^\s*(?:template\s*<[^;{}]*>\s*)?(?:typedef\s+)?(class|struct|union|enum(?:\s+class|\s+struct)?)\s+(?:[A-Za-z_]\w*\s+)*?([A-Za-z_]\w*)\s*(?:final\s*)?(?::[^;{]*)?(?:\{.*)?$`), name: 2, kind: Class, keyword: 1, first: []string{"template", "typedef", "class", "struct", "union", "enum"}, body: true},
		{re: regexp.MustCompile(cAttr + `((?:[A-Za-z_][\w:]*(?:<[^;{}()=]*>)?[\s\*&]+)*)((?:\w+(?:<[^;{}()=]*>)?::)+)` + cName), name: 3, kind: Func, need: "::", typ: 1, detail: 2, body: true},
		{re: regexp.MustCompile(`^\s*(?:(?:explicit|inline|constexpr|consteval|virtual)\s+)*(~?\w+)\s*\(`), name: 1, kind: Func, need: "(", ctor: true, body: true, decl: true},
		cFunc, krFunc,
	}}
	javaBrace = &braceLang{triple: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|sealed|non-sealed|strictfp)\s+)*(class|interface|enum|record|@interface)\s+(\w+)`), name: 2, kind: Class, keyword: 1},
		{re: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private)\s+)*(\w+)\s*\(`), name: 1, kind: Func, need: "(", ctor: true},
		{re: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|synchronized|native|default|strictfp)\s+)*(?:<[\w\s,.?<>\[\]&]*>\s+)?([\w.$]+(?:<[\w\s,.?<>\[\]&]*>)?(?:\[\])*)\s+(\w+)\s*\(`), name: 2, kind: Func, need: "(", typ: 1},
	}}
	kotlinBrace = &braceLang{triple: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(companion\s+object)\b(?:\s+(\w+))?`), name: 2, kind: Class, keyword: 1, need: "companion", fallback: "Companion"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(class|interface|object)\s+(\w+)`), name: 2, kind: Class, keyword: 1},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?fun\s+(?:<[^>]*>\s*)?(?:[\w.<>?, *]+\.)?(\w+|` + "`[^`]+`" + `)\s*\(`), name: 1, kind: Func, need: "fun"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(constructor)\s*\(`), name: 1, kind: Func, need: "constructor"},
	}}
	swiftBrace = &braceLang{triple: true, pre: true, ppIf: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?func\s+([^\s(<]+)`), name: 1, kind: Func, need: "func"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(init|deinit)\b`), name: 1, kind: Func, need: "init"},
		{re: regexp.MustCompile(`^\s*(?:[@\w]+(?:\([^)]*\))?\s+)*?(class|struct|enum|protocol|extension|actor)\s+([\w.]+)`), name: 2, kind: Class, keyword: 1},
	}}
	csBrace = &braceLang{triple: true, verbatim: true, pre: true, rules: []rule{
		{re: regexp.MustCompile(`^\s*(namespace)\s+([\w.]+)\s*(?:[{;].*)?$`), name: 2, kind: Section, keyword: 1, need: "namespace"},
		{re: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|unsafe|new|file|ref)\s+)*(class|struct|interface|enum|record(?:\s+(?:class|struct))?)\s+(\w+)`), name: 2, kind: Class, keyword: 1},
		{re: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|extern|unsafe)\s+)*(~?\w+)\s*\(`), name: 1, kind: Func, need: "(", ctor: true},
		{re: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|virtual|override|abstract|sealed|async|extern|unsafe|new|partial|readonly|ref)\s+)*([\w.]+(?:<[\w\s,.?<>\[\]&]*>)?(?:\[,*\])*\??)\s+([\w.]*\w)\s*(?:<[\w\s,.?<>\[\]&]*>)?\s*\(`), name: 2, kind: Func, need: "(", typ: 1},
	}}
)
