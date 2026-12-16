package outline

import (
	"slices"
	"strings"
)

// braceLang 是按花括号嵌套的语言（C、C++、Java、Kotlin、Swift、C#）的写法：rules 按行认符号，
// 其余几项告诉 blank 哪些是注释和字符串。
type braceLang struct {
	rules    []rule
	triple   bool // """…""" 多行字符串（Java 文本块、Kotlin、Swift、C# 原始字符串）
	verbatim bool // C# 的 @"…"（"" 是一个引号，可以跨行）
	rawStr   bool // C++ 的 R"delim(…)delim"（前面可以带 u8 / u / U / L，可以跨行，里面的 " { } 都是字）
	pre      bool // # 开头的是预处理行（C、C++、C#）
	ppIf     bool // 只有 #if / #elseif / #else / #endif 是（Swift：#Preview { 之类是代码）
}

// frameKind 是花括号里的那一层是什么：打开时入栈，关上时出栈。
type frameKind int

const (
	frameFunc   frameKind = iota // 函数体：里面的都不认
	frameType                    // 类、结构体、extension……：里面认成员，别的花括号块（属性、初始化块）不看
	frameNS                      // 命名空间：和文件那一层一样
	frameOpaque                  // 不认识的块，在类型或函数里：里面不看
	frameClear                   // 不认识的块，在文件或命名空间那一层（extern "C" {、宏后面的块）：照常认、父节点往外找
)

type frame struct {
	kind frameKind
	node int // 符号在 nodes 里的下标，块为 -1
	body int // 里面的层数：层数掉到它以下就出栈
}

// pending 是认出来、还没等到自己那个 { 的符号。
type pending struct {
	sym           Symbol
	parent, node  int // node < 0：还没放进大纲（rule.body：等 { 来了才算）
	depth, parens int
	ns            bool // namespace：里面是 frameNS
}

// notNames 不会是符号的名字（控制语句、关键字被正则当成"类型 名字("的时候）。
var notNames = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true, "sizeof": true, "alignof": true,
	"decltype": true, "typeof": true, "defined": true, "else": true, "do": true, "try": true, "new": true, "delete": true,
	"throw": true, "case": true, "using": true, "typedef": true, "static_assert": true, "when": true, "guard": true,
	"repeat": true, "foreach": true, "lock": true, "fixed": true, "checked": true, "unchecked": true, "nameof": true,
	"synchronized": true, "super": true, "this": true, "var": true, "let": true, "val": true, "func": true, "fun": true,
	"operator": true, "class": true, "struct": true, "__attribute__": true, "__declspec": true, "alignas": true, "asm": true,
	"__asm__": true, "_Static_assert": true,
}

// cWords 是顶格的"名字("不会是的 C 关键字（void (*(f(void)))(int) 这种返回函数指针的写法）。
var cWords = map[string]bool{"void": true, "int": true, "char": true, "short": true, "long": true, "float": true, "double": true,
	"unsigned": true, "signed": true, "const": true, "static": true, "extern": true, "inline": true, "volatile": true, "bool": true,
	"auto": true, "struct": true, "union": true, "enum": true, "return": true}

// notTypes 是"类型"那一段的第一个词不会是的（return foo(、new Foo(、else if (……）。
var notTypes = map[string]bool{
	"return": true, "new": true, "throw": true, "else": true, "case": true, "goto": true, "delete": true, "await": true,
	"yield": true, "co_return": true, "co_await": true, "co_yield": true, "using": true, "typedef": true, "if": true,
	"while": true, "for": true, "switch": true, "do": true, "package": true, "import": true, "val": true, "var": true,
	"let": true, "sizeof": true, "friend": true, "operator": true,
}

// contWords 是接着上一行的签名写的行的开头：签名写完了、{ 还没来时，下一行是这些开头的才接着等，不然就不等了。
var contWords = []string{"{", ":", ",", ")", "->", "&&", "||", "throws", "rethrows", "where", "const", "noexcept",
	"override", "final", "requires", "async", "implements", "extends", "permits"}

// braceParser 是 parse 一趟的状态。
type braceParser struct {
	bl            *braceLang
	nodes         []Symbol // 认出来的符号，先父后子
	parents       []int    // 各个符号的父节点在 nodes 里的下标，顶层为 -1
	stack         []frame
	pend          *pending
	until         string // 跨行的注释 / 字符串等着的收尾（见 blank）
	pp            []ppFrame
	ppCont        bool // 上一行是以 \ 结尾的预处理行
	depth, parens int
	tail          byte // 上一个不空的代码行最后一个字
}

// parse 是 bl 这种语言的大纲：数花括号的层数，认出来的符号挂在它所在的类 / 结构体 / 命名空间下面，
// 函数体里的都不要；Func 在类型里面算 Method。
func (bl *braceLang) parse(text string) []Symbol {
	p := braceParser{bl: bl}
	n := 0
	for raw := range strings.SplitSeq(text, "\n") {
		p.line(n, raw)
		n++
	}
	return p.tree(n)
}

// line 看第 i 行 raw。
func (p *braceParser) line(i int, raw string) {
	code := p.bl.blank(raw, &p.until)
	trimmed := strings.TrimSpace(code)
	if p.preprocessor(raw, trimmed) || trimmed == "" {
		return
	}
	// 上面那个符号的签名写完了还没等到 {：这一行不像是接着写的，就不等了
	if p.pend != nil && p.parens == p.pend.parens && !strings.ContainsRune(",:(", rune(p.tail)) && !startsCont(trimmed) {
		p.pend = nil
	}
	if ok, parent, inType := p.scope(); ok {
		p.declare(i, code, trimmed, parent, inType)
	}
	p.braces(i, code)
	p.tail = trimmed[len(trimmed)-1]
}

// preprocessor 看 trimmed（raw 抹掉注释、去掉首尾空白）是不是预处理行或者在不看的 #if 分支里：是的话这一行不认、不数花括号。
// #if 只跟第一个分支（#if 0 跟 #else），免得两边各一个 { 把层数数乱。
func (p *braceParser) preprocessor(raw, trimmed string) bool {
	if p.bl.pre && (p.ppCont || p.bl.isPP(trimmed)) {
		if !p.ppCont {
			p.pp = ppDirective(p.pp, trimmed)
		}
		p.ppCont = strings.HasSuffix(strings.TrimRight(raw, " \t\r"), "\\")
		return true
	}
	return ppSkipping(p.pp)
}

// scope 是现在能不能认符号；能的话父节点是谁（-1 为顶层），它是不是类型。
func (p *braceParser) scope() (ok bool, parent int, inType bool) {
	for _, f := range slices.Backward(p.stack) {
		switch f.kind {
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

// declare 认第 i 行上的符号：马上放进大纲，或者等它的 {。
func (p *braceParser) declare(i int, code, trimmed string, parent int, inType bool) {
	typeName := ""
	if inType {
		typeName = p.nodes[parent].Name
	}
	s, now := p.bl.match(code, typeName)
	if s == nil {
		return
	}
	s.parent, s.node, s.depth, s.parens, s.sym.Line = parent, -1, p.depth, p.parens, i
	if s.ns && strings.HasSuffix(trimmed, ";") {
		// C# 的文件级命名空间（namespace A;）：一直到文件末尾都在它里面
		p.stack = append(p.stack, frame{frameNS, p.emit(s), p.depth})
		p.pend = nil
		return
	}
	if now {
		s.node = p.emit(s)
	}
	p.pend = s
}

// emit 把 s 放进大纲，返回它在 nodes 里的下标。
func (p *braceParser) emit(s *pending) int {
	p.nodes, p.parents = append(p.nodes, s.sym), append(p.parents, s.parent)
	return len(p.nodes) - 1
}

// braces 数第 i 行 code 里的括号，跟着进出各层。
func (p *braceParser) braces(i int, code string) {
	for j := 0; j < len(code); j++ {
		switch code[j] {
		case '(':
			p.parens++
		case ')':
			p.parens = max(p.parens-1, 0)
		case '{':
			p.open()
		case '}':
			p.close(i)
		case ';':
			if p.waiting() {
				p.pend = nil
			}
		}
	}
}

// waiting 是有没有一个符号在等它的 {，而且现在就在它签名的那一层。
func (p *braceParser) waiting() bool {
	return p.pend != nil && p.depth == p.pend.depth && p.parens == p.pend.parens
}

// open 是遇到了一个 {：等着的那个符号的，或者不认识的块的。
func (p *braceParser) open() {
	f := frame{frameOpaque, -1, p.depth + 1}
	if p.waiting() {
		if p.pend.node < 0 {
			p.pend.node = p.emit(p.pend)
		}
		f.node = p.pend.node
		switch {
		case p.pend.ns:
			f.kind = frameNS
		case p.pend.sym.Kind == Func || p.pend.sym.Kind == Method:
			f.kind = frameFunc
		default:
			f.kind = frameType
		}
		p.pend = nil
	} else if ok, _, inType := p.scope(); ok && !inType {
		f.kind = frameClear
	}
	p.stack = append(p.stack, f)
	p.depth++
}

// close 是在第 i 行遇到了一个 }：关上的那几层的符号到这一行为止。
func (p *braceParser) close(i int) {
	p.depth = max(p.depth-1, 0)
	for n := len(p.stack); n > 0 && p.stack[n-1].body > p.depth; n-- {
		if f := p.stack[n-1]; f.node >= 0 {
			p.nodes[f.node].End = i + 1
		}
		p.stack = p.stack[:n-1]
	}
	if p.pend != nil && p.depth < p.pend.depth {
		p.pend = nil
	}
}

// tree 把 nodes 按 parents 串成树；lines 是文件有几行。
func (p *braceParser) tree(lines int) []Symbol {
	for _, f := range p.stack { // 到文件末尾都没关上的（C# 的文件级命名空间也是）
		if f.node >= 0 {
			p.nodes[f.node].End = lines
		}
	}
	// 从后往前：轮到一个符号时，它的子项都已经（倒着）挂上了
	var roots []Symbol
	for i, s := range slices.Backward(p.nodes) {
		if s.End == 0 { // 没有自己的 {}：原型、类里的声明、Kotlin 的 fun f() = …
			s.End = s.Line + 1
		}
		slices.Reverse(s.Children)
		if up := p.parents[i]; up >= 0 {
			p.nodes[up].Children = append(p.nodes[up].Children, s)
		} else {
			roots = append(roots, s)
		}
	}
	slices.Reverse(roots)
	return roots
}

// match 按顺序套 bl.rules，第一条认出来的算：返回那个符号（还没定位置），now 为马上放进大纲
// （不用等它的 {）。typeName 是所在的类型的名字（构造函数要和它同名），不在类型里面为空。
func (bl *braceLang) match(code, typeName string) (p *pending, now bool) {
	first := firstWord(code)
	for i := range bl.rules {
		r := &bl.rules[i]
		if r.ctor && typeName == "" {
			continue
		}
		m := r.find(code, first)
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
		if r.ctor && strings.TrimPrefix(name, "~") != typeName {
			continue
		}
		s := Symbol{Name: name, Kind: r.kind}
		kw := ""
		if r.keyword > 0 {
			f := strings.Fields(strings.TrimPrefix(m[r.keyword], "@"))
			kw, s.Kind = strings.Join(f, " "), keywordKind(f[0])
			if s.Kind != Func {
				s.Detail = kw
			}
		}
		if r.detail > 0 && m[r.detail] != "" {
			s.Detail, s.Kind = strings.TrimSuffix(m[r.detail], "::"), Method
		}
		if s.Kind == Func && typeName != "" {
			s.Kind = Method
		}
		return &pending{sym: s, ns: kw == "namespace"}, !r.body || r.decl && typeName != ""
	}
	return nil, false
}

// isPP 是 line（去掉了首尾空白）是不是预处理行。
func (bl *braceLang) isPP(line string) bool {
	if !strings.HasPrefix(line, "#") {
		return false
	}
	if !bl.ppIf {
		return true
	}
	f := strings.Fields(line[1:])
	return len(f) > 0 && (f[0] == "if" || f[0] == "elseif" || f[0] == "else" || f[0] == "endif")
}

// startsCont 是 line（去掉了首尾空白）像不像接着上一行的签名写的。
func startsCont(line string) bool {
	for _, w := range contWords {
		if strings.HasPrefix(line, w) {
			if rest := line[len(w):]; rest == "" || !isWord(w[len(w)-1]) || !isWord(rest[0]) {
				return true
			}
		}
	}
	return false
}

func isWord(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// blank 把 line 里注释和字符串、字符的内容换成空格（长度不变，引号留着）。until 是跨行的那段（注释、多行字符串）等着的收尾，
// 不在里面为空：*/、三个引号、C++ 原始字符串的 )delim"，一个 " 是 C# 的 @"…"。单行的字符串没收尾就到行末为止。
func (bl *braceLang) blank(line string, until *string) string {
	if *until == "" && !strings.ContainsAny(line, `/"'`) {
		return line
	}
	b := []byte(line)
	clear := func(from, to int) {
		for k := from; k < min(to, len(b)); k++ {
			b[k] = ' '
		}
	}
	for i := 0; i < len(b); {
		if *until != "" {
			end := closing(line, i, *until)
			if end < 0 {
				clear(i, len(b))
				break
			}
			next := end + len(*until)
			if *until == "*/" {
				clear(i, next)
			} else {
				clear(i, next-len(`"`))
			}
			i, *until = next, ""
			continue
		}
		rest, c := line[i:], line[i]
		switch {
		case strings.HasPrefix(rest, "//"):
			clear(i, len(b))
			return string(b)
		case strings.HasPrefix(rest, "/*"):
			clear(i, i+2)
			i, *until = i+2, "*/"
		case bl.triple && strings.HasPrefix(rest, `"""`):
			i, *until = i+3, `"""`
		case bl.rawStr && c == '"' && rawStrEnd(line, i) != "":
			i, *until = i+1, rawStrEnd(line, i)
		case bl.verbatim && strings.HasPrefix(rest, `@"`):
			i, *until = i+2, `"`
		case bl.verbatim && strings.HasPrefix(rest, `@$"`):
			i, *until = i+3, `"`
		case c == '\'' && i > 0 && '0' <= b[i-1] && b[i-1] <= '9':
			i++ // C++14 的数字分隔（1'000'000）
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(b) && b[j] != c {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			clear(i+1, j)
			i = j + 1
		default:
			i++
		}
	}
	return string(b)
}

// closing 从 line[i] 起找收尾的 until，返回它从哪起，这一行没有为 -1。C# 的 @"…" 里 "" 是一个引号，不是收尾。
func closing(line string, i int, until string) int {
	for {
		k := strings.Index(line[i:], until)
		if k < 0 {
			return -1
		}
		i += k
		if until != `"` || !strings.HasPrefix(line[i:], `""`) {
			return i
		}
		i += 2
	}
}

// rawStrEnd 是 line[i]（一个 "）开头的 C++ 原始字符串的收尾 )delim"；它不是原始字符串的开头时为空。开头要是 R"delim(，
// R 前面可以带 u8 / u / U / L，再前面不是标识符的字，delim 最多 16 个字。
func rawStrEnd(line string, i int) string {
	before, ok := strings.CutSuffix(line[:i], "R")
	if !ok {
		return ""
	}
	for _, enc := range []string{"u8", "u", "U", "L"} {
		if b, ok := strings.CutSuffix(before, enc); ok {
			before = b
			break
		}
	}
	if before != "" && isWord(before[len(before)-1]) {
		return ""
	}
	delim, _, ok := strings.Cut(line[i+1:min(len(line), i+18)], "(")
	if !ok || strings.ContainsAny(delim, " \t)\\\"") {
		return ""
	}
	return ")" + delim + `"`
}

// ppFrame 是一层 #if：taken 为已经跟过一个分支，skip 为现在这个分支不看。
type ppFrame struct{ taken, skip, outer bool }

// ppDirective 按预处理行 line（# 开头）改 #if 的栈。
func ppDirective(pp []ppFrame, line string) []ppFrame {
	f := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "#")))
	if len(f) == 0 {
		return pp
	}
	switch f[0] {
	case "if", "ifdef", "ifndef":
		zero := f[0] == "if" && len(f) > 1 && f[1] == "0"
		return append(pp, ppFrame{taken: !zero, skip: zero, outer: ppSkipping(pp)})
	case "elif", "else", "elseif":
		if n := len(pp); n > 0 {
			pp[n-1].skip = pp[n-1].taken
			pp[n-1].taken = true
		}
	case "endif":
		if n := len(pp); n > 0 {
			pp = pp[:n-1]
		}
	}
	return pp
}

// ppSkipping 是现在在不看的 #if 分支里。
func ppSkipping(pp []ppFrame) bool {
	n := len(pp)
	return n > 0 && (pp[n-1].skip || pp[n-1].outer)
}
