package outline

import "strings"

// JavaScript / TypeScript 的大纲：先切成词（jsLex：跳过注释、字符串、模板、正则），再认声明——函数、类和它的方法、接口、类型、枚举、
// 命名空间、`const x = (…) => …`。和按行套正则比：类里的方法认得出（get()、handle = () => {}），写在注释和模板里的不会当真，
// 每一个到哪一行为止也是准的（粘性滚动、面包屑用）。写到一半的文件括号常常配不上：配不上的当作没有，别的照认。

// jsKind 是一个词的种类。
type jsKind uint8

const (
	jsWord  jsKind = iota // 名字、关键字、数字
	jsPunct               // 标点；=> 是一个，别的带 = 的运算符（==、>=、+=…）也是一个
	jsText                // 字符串、模板、正则：里面不看
)

type jsTok struct {
	kind       jsKind
	first      bool // 是它那一行的第一个词
	start, end int32
	line       int32
	last       int32 // 最后一个字在哪一行（模板能跨行）
	match      int32 // 括号和 <：配对的那个在第几个，没有配上的为 -1（> 上不记）
}

// jsParser 是一个文件的词，和认声明的那些函数。
type jsParser struct {
	text string
	toks []jsTok
	bare map[int]bool // 只有签名、没有函数体的写在哪几行（重载、抽象方法、.d.ts）
}

func parseJS(text string) []Symbol {
	p := jsParser{text: text, toks: jsLex(text), bare: map[int]bool{}}
	p.pair()
	p.pairAngles()
	return p.walk(0, len(p.toks))
}

// jsRegexAfter 是后面跟着的 / 是正则、不是除号的词。
var jsRegexAfter = map[string]bool{"return": true, "typeof": true, "case": true, "in": true, "of": true, "delete": true, "void": true,
	"throw": true, "new": true, "else": true, "do": true, "yield": true, "await": true, "instanceof": true}

func isJSWord(c byte) bool { return isWord(c) || c == '$' || c >= 0x80 }

// jsLex 把 text 切成词。
func jsLex(text string) []jsTok {
	toks := make([]jsTok, 0, len(text)/5)
	line, first := int32(0), true
	var ends jsEnds
	badTemplate := false // 有一个 ` 找不到收尾：后面的 ` 都当普通的字，不再一个个找到文件末尾
	add := func(kind jsKind, from, to int) {
		t := jsTok{kind: kind, first: first, start: int32(from), end: int32(to), line: line, match: -1}
		if kind == jsText {
			line += int32(strings.Count(text[from:to], "\n"))
		}
		t.last, first = line, false
		toks = append(toks, t)
	}
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\n':
			i, line, first = i+1, line+1, true
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
		case strings.HasPrefix(text[i:], "//") && !(i > 1 && text[i-1] == ':' && isJSWord(text[i-2])), // JSX 里的 https://… 不是注释
			i == 0 && strings.HasPrefix(text, "#!"):
			n := strings.IndexByte(text[i:], '\n')
			if n < 0 {
				return toks
			}
			i += n
		case strings.HasPrefix(text[i:], "/*"):
			n := strings.Index(text[i+2:], "*/")
			if n < 0 {
				return toks
			}
			line += int32(strings.Count(text[i:i+2+n], "\n"))
			i += n + 4
		case isJSWord(c) || c == '#' && i+1 < len(text) && isJSWord(text[i+1]):
			j := i + 1
			for j < len(text) && isJSWord(text[j]) {
				j++
			}
			add(jsWord, i, j)
			i = j
		case (c == '"' || c == '\'') && !(i > 0 && isJSWord(text[i-1])): // 紧跟着字的（JSX 里的 Don't）不是字符串
			j := ends.quote(text, i+1, c)
			if j < 0 {
				add(jsPunct, i, i+1)
				i++
				continue
			}
			add(jsText, i, j)
			i = j
		case c == '`' && !badTemplate:
			j := jsTemplate(text, i, &ends)
			if badTemplate = j < 0; badTemplate {
				add(jsPunct, i, i+1)
				i++
				continue
			}
			add(jsText, i, j)
			i = j
		case c == '/' && jsRegexOK(text, toks, i):
			j := ends.regex(text, i+1)
			if j < 0 {
				j = i + 1
				add(jsPunct, i, j)
			} else {
				add(jsText, i, j)
			}
			i = j
		default:
			j := i + 1
			switch {
			case c == '=' && j < len(text) && text[j] == '>':
				j++
			case strings.IndexByte("=!<>+-*/%&|^?", c) >= 0:
				for j < len(text) && text[j] == '=' {
					j++
				}
			}
			add(jsPunct, i, j)
			i = j
		}
	}
	return toks
}

// jsEnds 找引号和正则收尾的地方，记着找过、没有的那一段：同一段里后面的不再一个个找到行尾（压缩过的文件一行就是整个文件）。
type jsEnds struct{ dq, sq, re jsSpan }

type jsSpan struct{ from, to int }

func (s jsSpan) has(i int) bool { return s.from <= i && i <= s.to && s.to > 0 }

// quote 从 i 起找同一行里收尾的引号 q（\ 能接到下一行），返回它后面一个；没有为 -1。
func (e *jsEnds) quote(text string, i int, q byte) int {
	none := &e.sq
	if q == '"' {
		none = &e.dq
	}
	if none.has(i) {
		return -1
	}
	from := i
	for ; i < len(text) && text[i] != '\n'; i++ {
		switch text[i] {
		case '\\':
			i++
		case q:
			return i + 1
		}
	}
	*none = jsSpan{from, i}
	return -1
}

// regex 是从 i 起的正则到哪为止（收尾的 / 后面一个），这一行里没收尾为 -1。[…] 里的 / 不收尾。
func (e *jsEnds) regex(text string, i int) int {
	if e.re.has(i) {
		return -1
	}
	from, set := i, false
	for ; i < len(text) && text[i] != '\n'; i++ {
		switch text[i] {
		case '\\':
			i++
		case '[':
			set = true
		case ']':
			set = false
		case '/':
			if !set {
				return i + 1
			}
		}
	}
	e.re = jsSpan{from, i}
	return -1
}

// jsTemplate 是 text[i]（一个 `）开头的模板到哪为止，没收尾为 -1。${…} 里还能有字符串和模板。
func jsTemplate(text string, i int, ends *jsEnds) int {
	in := []byte{'`'} // 从外到里：` 在模板的字里，{ 在 ${…} 或者它里面的花括号里
	for i++; i < len(text); i++ {
		c, top := text[i], in[len(in)-1]
		switch {
		case c == '\\':
			i++
		case c == top && top == '`' || c == '}' && top == '{':
			if in = in[:len(in)-1]; len(in) == 0 {
				return i + 1
			}
		case c == '`':
			in = append(in, '`')
		case top == '`' && c == '$' && i+1 < len(text) && text[i+1] == '{':
			in = append(in, '{')
			i++
		case top == '{' && c == '{':
			in = append(in, '{')
		case top == '{' && (c == '"' || c == '\''):
			if j := ends.quote(text, i+1, c); j > 0 {
				i = j - 1
			}
		case top == '{' && c == '/' && strings.IndexByte("(,=:[!&|?{", text[i-1]) >= 0: // 正则：里面的引号和括号不算
			if j := ends.regex(text, i+1); j > 0 {
				i = j - 1
			}
		}
	}
	return -1
}

// jsRegexOK 是 text[i] 的 / 能不能是正则的开头：前面是名字、数字、字符串、收尾的括号时是除号；</ 和 /> 是 JSX 的标签。
func jsRegexOK(text string, toks []jsTok, i int) bool {
	if i+1 < len(text) && text[i+1] == '>' {
		return false
	}
	if len(toks) == 0 {
		return true
	}
	t := toks[len(toks)-1]
	s := text[t.start:t.end]
	switch t.kind {
	case jsWord:
		return jsRegexAfter[s]
	case jsPunct:
		return s != ")" && s != "]" && s != "}" && s != "<"
	}
	return false
}

// pair 给括号配对。写到一半的：} 收掉里面没关的 ( [，) 和 ] 不跨过 { 去配，没有开头的收尾不管。
func (p *jsParser) pair() {
	const round, square, curly = 0, 1, 2
	type opened struct{ at, kind, prev int } // 第几个词；哪种括号；外面同一种的在 open 的第几个
	var open []opened
	last := [3]int{-1, -1, -1} // 每种括号没关的里面最里面的一个在 open 的第几个：不一个个往外找
	for i := range p.toks {
		if p.toks[i].kind != jsPunct {
			continue
		}
		c := p.text[p.toks[i].start]
		kind := round
		switch c {
		case '[', ']':
			kind = square
		case '{', '}':
			kind = curly
		}
		switch c {
		case '(', '[', '{':
			open = append(open, opened{i, kind, last[kind]})
			last[kind] = len(open) - 1
		case ')', ']', '}':
			k := last[kind]
			if k < 0 || k < last[curly] {
				continue
			}
			p.toks[i].match, p.toks[open[k].at].match = int32(open[k].at), int32(i)
			for n := len(open) - 1; n >= k; n-- {
				last[open[n].kind] = open[n].prev
			}
			open = open[:k]
		}
	}
}

// maxAngle 是一对 < … > 里最多有几个词（括号里的算一个）：隔得更远的多半是小于和大于，不是一对。
const maxAngle = 512

// pairAngles 给 < 找配对的 >：在同一层括号里，中间没有 ; 和多出来的收尾括号。一遍配完：等用到了再从每个 < 往后找的话，
// 一串配不上的（f<f<f<…）每个都要白看 maxAngle 个词。
func (p *jsParser) pairAngles() {
	type angle struct{ at, n int } // 第几个词，是这一层的第几个
	type level struct {
		n    int
		open []angle
	}
	levels := []level{{}} // 从外到里：配上的括号一对是一层
	for i := range p.toks {
		if p.toks[i].kind == jsText {
			levels[len(levels)-1].n++
			continue
		}
		in, m := &levels[len(levels)-1], int(p.toks[i].match)
		switch s := p.s(i); s {
		case ")", "]", "}":
			if m >= 0 { // 这一层完了
				levels = levels[:len(levels)-1]
				continue
			}
			in.open = in.open[:0]
		case ";":
			in.open = in.open[:0]
		case "<":
			in.open = append(in.open, angle{i, in.n})
		case ">":
			if k := len(in.open) - 1; k >= 0 {
				if o := in.open[k]; in.n-o.n < maxAngle {
					p.toks[o.at].match = int32(i)
				}
				in.open = in.open[:k]
			}
		}
		in.n++
		if m > i { // 开头的括号，配得上（< 的这时还没记）
			levels = append(levels, level{})
		}
	}
}

// s 是第 i 个词的字，出了文件为空；字符串、模板只给开头的引号，免得和关键字、标点混。
func (p *jsParser) s(i int) string {
	if i < 0 || i >= len(p.toks) {
		return ""
	}
	t := p.toks[i]
	if t.kind == jsText {
		return p.text[t.start : t.start+1]
	}
	return p.text[t.start:t.end]
}

// name 是第 i 个词是不是一个名字（不是数字、标点）。
func (p *jsParser) name(i int) bool {
	return i >= 0 && i < len(p.toks) && p.toks[i].kind == jsWord && (p.text[p.toks[i].start] < '0' || p.text[p.toks[i].start] > '9')
}

// after 是第 i 个词（开头的括号）配对的收尾后面一个；没配上的到 hi 为止。
func (p *jsParser) after(i, hi int) int {
	if m := int(p.toks[i].match); m > i && m < hi {
		return m + 1
	}
	return hi
}

// jsBracket 是开头的括号。
func jsBracket(s string) bool { return s == "(" || s == "[" || s == "{" }

// skip 是第 i 个词后面一个；它是开头的括号就跳到收尾后面，没配上的只跳过它自己。
func (p *jsParser) skip(i int) int {
	if jsBracket(p.s(i)) {
		if m := int(p.toks[i].match); m > i {
			return m + 1
		}
	}
	return i + 1
}

// starts 是第 i 个词在不在一句话的开头：一行的第一个，或者在 ; { } 后面。
func (p *jsParser) starts(i int) bool {
	if i == 0 || p.toks[i].first {
		return true
	}
	prev := p.s(i - 1)
	return prev == ";" || prev == "{" || prev == "}"
}

// walk 认 [lo, hi) 里的声明：回调、if 里面的也认（挂在外面那一层的符号下面），函数和类里面的由它们自己认。
func (p *jsParser) walk(lo, hi int) (out []Symbol) {
	for i := lo; i < hi; {
		if p.starts(i) {
			if s, next, ok := p.decl(i, hi); ok {
				out, i = p.add(out, s), next
				continue
			}
		}
		i++
	}
	return out
}

// add 把 s 接在 out 后面。TypeScript 的重载一个名字写好几遍，只有最后一遍有函数体：只留有函数体的那个，都没有的留第一个。
func (p *jsParser) add(out []Symbol, s Symbol) []Symbol {
	if n := len(out); n > 0 && out[n-1].Name == s.Name && out[n-1].Detail == s.Detail && p.bare[out[n-1].Line] {
		if p.bare[s.Line] {
			return out
		}
		out = out[:n-1]
	}
	return append(out, s)
}

// maxMods 是一条声明前面最多几个修饰词（export default abstract async…），maxDecorators 是最多几个装饰器：
// 接连写的一长串，不从每一个起都看到头。
const (
	maxMods       = 5
	maxDecorators = 64
)

// decl 认从第 i 个词起的一条声明，next 是它后面一个词。
func (p *jsParser) decl(i, hi int) (s Symbol, next int, ok bool) {
	i = p.decorators(i, hi)
	from, exportDefault := i, false
	for ; i < min(hi, from+maxMods); i++ {
		switch p.s(i) {
		case "export", "declare", "abstract", "async":
			continue
		case "default":
			exportDefault = true
			continue
		}
		break
	}
	n := i + 1
	if n >= hi || !p.name(i) || p.toks[n].first { // 名字和关键字在同一行
		return s, i, false
	}
	s.Line = int(p.toks[from].line)
	kw := p.s(i)
	switch kw {
	case "function":
		if p.s(n) == "*" {
			n++
		}
		if !p.name(n) || p.s(n+1) != "(" && p.s(n+1) != "<" {
			return s, i, false
		}
		s.Name, s.Kind = p.s(n), Func
		return p.body(s, n+1, hi)
	case "class", "interface", "enum":
		if !p.name(n) || p.s(n) == "extends" {
			return s, i, false
		}
		s.Name, s.Kind, s.Detail = p.s(n), keywordKind(kw), kw
		open := p.block(n+1, hi)
		if open < 0 {
			return s, i, false
		}
		next = p.after(open, hi)
		if kw == "class" {
			s.Children = p.members(open+1, next)
		}
		s.End = p.endLine(next)
		return s, next, true
	case "type":
		if !p.name(n) || p.s(n+1) != "=" && p.s(n+1) != "<" {
			return s, i, false
		}
		s.Name, s.Kind, s.Detail = p.s(n), Type, kw
		if n++; p.s(n) == "<" {
			if n = p.angle(n, hi); p.s(n) != "=" {
				return s, i, false
			}
		}
		next = p.expr(n+1, hi, true)
		s.End = p.endLine(next)
		return s, next, true
	case "namespace", "module":
		s.Name, s.Kind, s.Detail = p.s(n), Section, kw
		if p.toks[n].kind == jsText {
			s.Name = strings.Trim(p.text[p.toks[n].start:p.toks[n].end], `"'`)
			n++
		} else if p.name(n) {
			for n++; p.s(n) == "." && p.name(n+1); n += 2 {
				s.Name += "." + p.s(n+1)
			}
		} else {
			return s, i, false
		}
		if n >= hi || p.s(n) != "{" {
			return s, i, false
		}
		next = p.after(n, hi)
		s.Children, s.End = p.walk(n+1, next), p.endLine(next)
		return s, next, true
	case "const", "let", "var":
		if exportDefault {
			return s, i, false
		}
		if p.s(n) == "enum" && p.name(n+1) { // const enum
			e, next, ok := p.decl(n, hi)
			e.Line = s.Line
			return e, next, ok
		}
		if !p.name(n) {
			return s, i, false
		}
		s.Name, s.Kind = p.s(n), Func
		return p.assigned(s, n+1, hi)
	}
	return s, i, false
}

// decorators 跳过从第 i 个词起的装饰器（@Component({…})）。
func (p *jsParser) decorators(i, hi int) int {
	for n := 0; n < maxDecorators && p.s(i) == "@" && i+1 < hi; n++ {
		if i++; p.s(i) == "(" {
			i = p.after(i, hi)
			continue
		}
		for i++; p.s(i) == "." && p.name(i+1); i += 2 {
		}
		if p.s(i) == "(" && !p.toks[i].first {
			i = p.after(i, hi)
		}
	}
	return min(i, hi)
}

// jsDecls 是一条声明打头的词。
var jsDecls = map[string]bool{"export": true, "import": true, "function": true, "class": true, "interface": true, "enum": true, "type": true,
	"namespace": true, "const": true, "let": true, "var": true, "async": true, "declare": true, "abstract": true}

// stmt 是第 i 个词起了一行新的声明，不会是上一行没写完的接着写：写到一半的 const f = (a) => 不把后面的声明都吞进去。
// function、class、async 能写在 = 和 => 后面，不算。
func (p *jsParser) stmt(i int) bool {
	if !p.toks[i].first {
		return false
	}
	switch p.s(i) {
	case "export", "const", "let", "var":
		return true
	case "declare", "interface", "enum", "type", "namespace", "module": // 也能是变量名：后面跟着名字的才是
		return p.name(i+1) && !p.toks[i+1].first && !jsTypeOps[p.s(i+1)] && p.s(i+1) != "instanceof"
	}
	return false
}

// block 是类、接口、枚举的名字后面自己的 { 在第几个词；先遇到 ; 或者下一条声明的为 -1。
// extends Base<{ a: string }> 里的花括号不是。
func (p *jsParser) block(i, hi int) int {
	for i < hi {
		switch s := p.s(i); {
		case s == "{":
			return i
		case s == "<":
			i = p.angle(i, hi)
		case s == ";" || s == "}" || s == ")" || s == "=" || p.toks[i].first && jsDecls[s]:
			return -1
		default:
			i = p.skip(i)
		}
	}
	return -1
}

// angle 是第 i 个词（<）配对的 > 后面一个；配不上的（或者配到 hi 外面去的）是 i+1。
func (p *jsParser) angle(i, hi int) int {
	if m := int(p.toks[i].match); m > i && m < hi {
		return m + 1
	}
	return i + 1
}

// params 是第 i 个词起的 [<类型参数>](参数)[: 返回类型] 后面一个；不是这个样子为 -1。
func (p *jsParser) params(i, hi int) int {
	if p.s(i) == "<" {
		i = p.angle(i, hi)
	}
	if i >= hi || p.s(i) != "(" || p.toks[i].match < 0 {
		return -1
	}
	if i = p.after(i, hi); i < hi && p.s(i) == ":" {
		i = p.typeEnd(i+1, hi, false)
	}
	return i
}

// jsTypeOps 是类型里后面还要接着写的词。
var jsTypeOps = map[string]bool{":": true, "|": true, "&": true, "=>": true, ",": true, "<": true, "?": true, ".": true, "=": true,
	"extends": true, "is": true, "keyof": true, "readonly": true, "typeof": true, "unique": true, "infer": true, "asserts": true,
	"new": true, "abstract": true, "implements": true, "in": true, "as": true, "satisfies": true}

// typeEnd 是从第 i 个词起的类型后面一个。{ 前面还缺一个类型时它是类型（: { a: string }），不缺时是函数体；=> 在 arrow 时接着算
// 类型（变量的 : (e: Event) => void），不然是箭头函数自己的那个。
func (p *jsParser) typeEnd(i, hi int, arrow bool) int { return p.typeWithin(i, hi, arrow, hi) }

// typeWithin 是最多看 most 个词（括号里的算一个）的 typeEnd，看不到头为 hi。
func (p *jsParser) typeWithin(i, hi int, arrow bool, most int) int {
	need := true // 还缺一个类型
	for ; i < hi && most > 0; most-- {
		s := p.s(i)
		switch {
		case s == ";" || s == ")" || s == "]" || s == "}" || s == "=" || s == ",":
			return i
		case s == "{" && !need || p.stmt(i):
			return i
		case s == "=>" && !arrow && p.s(i-1) != ")":
			return i
		case s == "=>" && !arrow && !p.arrowType(i, hi):
			return i
		case s == "<":
			i, need = p.angle(i, hi), false
			continue
		case !need && p.toks[i].first && !jsTypeOps[s]: // 没写分号，下一行是别的
			return i
		}
		need = jsTypeOps[s]
		i = p.skip(i)
	}
	return hi
}

// maxArrow 是 arrowType 最多往后看几个词。
const maxArrow = 128

// arrowType 是返回类型里 ) 后面的 => 是不是类型自己的：(a): (b: B) => C => body，后面还有一个 => 或者 { 才是。
func (p *jsParser) arrowType(i, hi int) bool {
	end := p.typeWithin(i+1, hi, true, maxArrow)
	return end < hi && (p.s(end) == "{" || p.s(end) == "=>")
}

// jsMods 是类的成员前面的修饰词。
var jsMods = map[string]bool{"public": true, "private": true, "protected": true, "static": true, "readonly": true, "abstract": true,
	"override": true, "async": true, "declare": true, "accessor": true, "get": true, "set": true}

// members 认类里（[lo, hi)）的方法，和值是函数的字段；别的字段不列。
func (p *jsParser) members(lo, hi int) (out []Symbol) {
	if hi > lo && p.s(hi-1) == "}" {
		hi--
	}
	for i := lo; i < hi; {
		from := p.decorators(i, hi)
		n, detail := from, ""
		for ; n+1 < hi && jsMods[p.s(n)] && (p.name(n+1) || p.toks[n+1].kind == jsText || p.s(n+1) == "[" || p.s(n+1) == "*" || p.s(n+1) == "{"); n++ {
			if w := p.s(n); w == "get" || w == "set" {
				detail = w
			}
		}
		if p.s(n) == "{" { // static { … }
			i = p.after(n, hi)
			continue
		}
		if p.s(n) == "*" {
			n++
		}
		if n >= hi {
			break
		}
		s := Symbol{Name: p.s(n), Kind: Method, Detail: detail, Line: int(p.toks[from].line)}
		switch t := p.toks[n]; {
		case p.s(n) == "[" && t.match > int32(n):
			s.Name = p.text[t.start:p.toks[t.match].end]
			n = int(t.match) + 1
		case t.kind == jsText:
			s.Name = strings.Trim(p.text[t.start:t.end], `"'`)
			n++
		case t.kind == jsWord:
			n++
		default:
			i = max(p.skip(n), i+1)
			continue
		}
		for p.s(n) == "?" || p.s(n) == "!" {
			n++
		}
		var ok bool
		if p.s(n) == "(" || p.s(n) == "<" {
			s, n, ok = p.body(s, n, hi)
		} else {
			s, n, ok = p.assigned(s, n, hi)
			if !ok { // 普通的字段：到它的值写完为止
				n = p.expr(max(n-1, from), hi, true)
			}
		}
		if ok {
			out = p.add(out, s)
		}
		i = max(n, i+1)
	}
	return out
}

// body 是名字后面的参数和函数体：从第 i 个词（< 或 (）起。没有 { 的（重载、抽象方法、.d.ts）到这一句为止。
func (p *jsParser) body(s Symbol, i, hi int) (Symbol, int, bool) {
	n := p.params(i, hi)
	if n < 0 {
		return s, i, false
	}
	if n < hi && p.s(n) == "{" {
		next := p.after(n, hi)
		s.Children, s.End = p.walk(n+1, next), p.endLine(next)
		return s, next, true
	}
	s.End, p.bare[s.Line] = p.endLine(n), true
	return s, n, true
}

// assigned 是名字后面的 [: 类型] = 函数：值是箭头函数或 function 的才算，从第 i 个词起。
func (p *jsParser) assigned(s Symbol, i, hi int) (Symbol, int, bool) {
	if i < hi && p.s(i) == ":" {
		i = p.typeEnd(i+1, hi, true)
	}
	if i >= hi || p.s(i) != "=" {
		return s, i, false
	}
	n := i + 1
	if p.s(n) == "async" && !(p.s(n+1) == "=>") {
		n++
	}
	if p.s(n) == "function" {
		if n++; p.s(n) == "*" {
			n++
		}
		if p.name(n) {
			n++
		}
		f, next, ok := p.body(s, n, hi)
		return f, next, ok && p.s(next-1) == "}"
	}
	if p.name(n) && p.s(n+1) == "=>" {
		n++
	} else if n = p.params(n, hi); n < 0 {
		return s, i, false
	}
	if n >= hi || p.s(n) != "=>" {
		return s, i, false
	}
	next := 0
	if n++; n < hi && p.s(n) == "{" {
		next = p.after(n, hi)
	} else {
		next = p.expr(n, hi, false)
	}
	s.Children, s.End = p.walk(n, next), p.endLine(next)
	return s, next, true
}

// expr 是从第 i 个词起的一个表达式或类型后面一个：到 , ; 和外面的收尾括号为止；没写分号的，到一行看着写完了、
// 下一行又不像接着写的为止。typ 时 < … > 里的逗号不算（表达式里的 < 是小于）。
func (p *jsParser) expr(i, hi int, typ bool) int {
	for from := i; i < hi; {
		switch s := p.s(i); s {
		case ";", ",", ")", "]", "}":
			return i
		case "<":
			if typ {
				i = p.angle(i, hi)
				continue
			}
		default:
			if p.stmt(i) {
				return i
			}
			if i == from || !p.toks[i].first {
				break
			}
			if prev := p.toks[i-1]; prev.kind == jsPunct && !strings.Contains(")]}>", p.s(i-1)) || jsTypeOps[p.s(i-1)] || jsRegexAfter[p.s(i-1)] && p.s(i-1) != "void" {
				break // 上一行没写完
			}
			if t := p.toks[i]; t.kind == jsPunct && s != "@" && s != "{" && s != "#" || jsTypeOps[s] && t.kind == jsWord || s == "instanceof" {
				break // 接着上一行写的：.then(、| B、? a、: b
			}
			return i
		}
		i = p.skip(i)
	}
	return hi
}

// endLine 是前一个词（第 next-1 个）在哪一行的下一行：到 next 为止的一段的 End。
func (p *jsParser) endLine(next int) int {
	if next < 1 || len(p.toks) == 0 {
		return 1
	}
	return int(p.toks[min(next, len(p.toks))-1].last) + 1
}
