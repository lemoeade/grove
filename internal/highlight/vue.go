package highlight

import (
	"strings"
	"sync"

	"github.com/lemoeade/grove/internal/text"
)

// Vue 单文件组件（.vue）的高亮。mygo 把 .vue 当 HTML：<script> 一律按 JavaScript 分（lang="ts" 不管），
// 模板里的 {{ }} 是普通文字，v-if、:prop、@click、#slot 这些指令的值是普通字符串。这里自己分外层的标签，
// 里面的代码交给 mygo 的 TypeScript / JavaScript / CSS 分词器：<script lang="ts">（或 tsx）按 TypeScript，
// 别的 <script> 按 JavaScript，<style>（不管 lang）按 CSS，{{ }} 和指令的值按 TypeScript（JavaScript 的超集）。

type vueLexer struct {
	js, ts, css text.Tokenizer
}

// vueState 是分到一处的状态。压成一个数（pack）时第 0–3 位是 mode，第 4–5 位 embed，第 6 位 ts，第 7–8 位 attr，
// 第 24–63 位 inner（mygo 的分词器最多用 40 位：模式 8、括号深度 8、括号栈 24）。
type vueState struct {
	mode  int    // 在哪里面（下面的 v*）
	embed int    // 正在分的标签打开什么（vueEmbed*）
	ts    bool   // <script> 带了 lang="ts"
	attr  int    // 刚分完名字的属性是什么（vueAttr*）
	inner uint64 // 里面那段代码的分词器的状态
}

const vueInnerShift = 24

func unpackVue(s uint64) vueState {
	return vueState{mode: int(s & 0xf), embed: int(s >> 4 & 3), ts: s>>6&1 == 1, attr: int(s >> 7 & 3), inner: s >> vueInnerShift}
}

func (s vueState) pack() uint64 {
	n := uint64(s.mode) | uint64(s.embed)<<4 | uint64(s.attr)<<7 | s.inner<<vueInnerShift
	if s.ts {
		n |= 1 << 6
	}
	return n
}

const (
	vText = iota
	vTag
	vComment
	vDouble     // 普通属性值，在 "" 里
	vSingle     // 在 '' 里
	vExprDouble // 指令的值（代码），在 "" 里
	vExprSingle
	vInterp // {{ }} 里
	vScript
	vStyle
)

const (
	vueEmbedNone = iota
	vueEmbedScript
	vueEmbedStyle
)

const (
	vueAttrPlain = iota
	vueAttrLang
	vueAttrDirective
)

// vueLine 是正在分的一行：line[:i] 已经分成了 toks。
type vueLine struct {
	vueState
	line    string
	i       int
	toks    []text.Token
	scratch []text.Token // 里面的分词器先写在这里
}

// add 让词分到 end：和 mygo 的一样，同类的接上，到不了更后面的不要。
func (l *vueLine) add(end int, k text.TokenKind) {
	if end <= 0 {
		return
	}
	if n := len(l.toks); n > 0 {
		last := &l.toks[n-1]
		if last.End >= end {
			return
		}
		if last.Kind == k {
			last.End = end
			return
		}
	}
	l.toks = append(l.toks, text.Token{End: end, Kind: k})
}

// take 把接下来的 n 个字节算成 k。
func (l *vueLine) take(n int, k text.TokenKind) {
	l.i += n
	l.add(l.i, k)
}

// code 用 t 分接下来的 n 个字节（-1 是到行尾都没收尾），没分到的算普通文字；回收尾了没有。
func (l *vueLine) code(t text.Tokenizer, n int) bool {
	part := l.line[l.i:]
	if n >= 0 {
		part = part[:n]
	}
	if t != nil && part != "" {
		l.scratch, l.inner = t.Tokenize(part, l.inner, l.scratch[:0])
		for _, tk := range l.scratch {
			l.add(l.i+tk.End, tk.Kind)
		}
	}
	l.take(len(part), text.TokenText)
	if n >= 0 {
		l.inner = 0
	}
	return n >= 0
}

// until 把接下来的 n 个字节连同后面 end 个字节的收尾算成 k，换到 next；n 为 -1 是到行尾都没收尾。
func (l *vueLine) until(n, end int, k text.TokenKind, next int) {
	if n < 0 {
		l.take(len(l.line)-l.i, k)
		return
	}
	l.take(n+end, k)
	l.mode = next
}

func (v *vueLexer) Tokenize(line string, state uint64, tokens []text.Token) ([]text.Token, uint64) {
	l := vueLine{vueState: unpackVue(state), line: line, toks: tokens}
	for l.i < len(line) {
		rest := line[l.i:]
		switch l.mode {
		case vScript:
			t := v.js
			if l.ts {
				t = v.ts
			}
			if l.code(t, indexFold(rest, "</script")) {
				l.mode, l.ts = vText, false
			}
		case vStyle:
			if l.code(v.css, indexFold(rest, "</style")) {
				l.mode = vText
			}
		case vInterp:
			if l.code(v.ts, strings.Index(rest, "}}")) {
				l.take(2, text.TokenPunctuation)
				l.mode = vText
			}
		case vExprDouble, vExprSingle:
			if l.code(v.ts, strings.IndexByte(rest, l.quote())) {
				l.take(1, text.TokenString)
				l.mode = vTag
			}
		case vDouble, vSingle:
			l.until(strings.IndexByte(rest, l.quote()), 1, text.TokenString, vTag)
		case vComment:
			l.until(strings.Index(rest, "-->"), 3, text.TokenComment, vText)
		case vTag:
			l.inTag(rest)
		default:
			l.inText(rest)
		}
	}
	return l.toks, l.pack()
}

// quote 是正在分的属性值用哪种引号收尾。
func (l *vueLine) quote() byte {
	if l.mode == vSingle || l.mode == vExprSingle {
		return '\''
	}
	return '"'
}

// inText 分标签外面的一个词：注释、{{、标签的开头、实体，或一段普通文字。
func (l *vueLine) inText(rest string) {
	next := byte(0)
	if len(rest) > 1 {
		next = rest[1]
	}
	switch {
	case strings.HasPrefix(rest, "<!--"):
		l.take(4, text.TokenComment)
		l.mode = vComment
	case strings.HasPrefix(rest, "{{"):
		l.take(2, text.TokenPunctuation)
		l.mode, l.inner = vInterp, 0
	case rest[0] == '<' && (next == '!' || next == '?'):
		n := strings.IndexAny(rest, "> ")
		if n < 0 {
			n = len(rest)
		}
		l.take(n, text.TokenMeta)
		l.mode = vTag
	case rest[0] == '<' && (next == '/' || isLetter(next)):
		l.openTag(rest)
	case rest[0] == '&':
		n := 1
		for n < len(rest) && n < 32 && (isIdentByte(rest[n]) || rest[n] == '#') {
			n++
		}
		if n < len(rest) && rest[n] == ';' {
			l.take(n+1, text.TokenEscape)
		} else {
			l.take(1, text.TokenText)
		}
	default:
		n := 1
		for n < len(rest) && rest[n] != '<' && rest[n] != '&' && !strings.HasPrefix(rest[n:], "{{") {
			n++
		}
		l.take(n, text.TokenText)
	}
}

// openTag 分 < 或 </ 和标签名，记下 <script>、<style> 里面是什么。
func (l *vueLine) openTag(rest string) {
	l.mode, l.embed, l.attr, l.ts = vTag, vueEmbedNone, vueAttrPlain, false
	name, closing := strings.CutPrefix(rest[1:], "/")
	l.take(len(rest)-len(name), text.TokenPunctuation)
	n := 0
	for n < len(name) && (isIdentByte(name[n]) || name[n] == '-' || name[n] == ':' || name[n] == '.') {
		n++
	}
	l.take(n, text.TokenTag)
	switch name = name[:n]; {
	case closing:
	case strings.EqualFold(name, "script"):
		l.embed = vueEmbedScript
	case strings.EqualFold(name, "style"):
		l.embed = vueEmbedStyle
	}
}

// inTag 分标签里的一个词：> 或 />、属性名、等号、属性值开头的引号，或一个空白。
func (l *vueLine) inTag(rest string) {
	switch c := rest[0]; {
	case c == '>':
		l.take(1, text.TokenPunctuation)
		switch l.embed {
		case vueEmbedScript:
			l.mode = vScript
		case vueEmbedStyle:
			l.mode = vStyle
		default:
			l.mode = vText
		}
		l.embed, l.attr, l.ts = vueEmbedNone, vueAttrPlain, l.ts && l.mode == vScript
	case strings.HasPrefix(rest, "/>"):
		l.take(2, text.TokenPunctuation)
		l.mode, l.embed, l.attr, l.ts = vText, vueEmbedNone, vueAttrPlain, false
	case c == '"' || c == '\'':
		l.take(1, text.TokenString)
		l.openValue(c, rest[1:])
	case c == '=':
		l.take(1, text.TokenOperator)
	case c == ' ' || c == '\t' || c == '\r':
		l.take(1, text.TokenText)
	default:
		n := strings.IndexAny(rest, " \t\r=>/\"'")
		if n < 0 {
			n = len(rest)
		}
		n = max(n, 1) // 后面不是 > 的 /
		l.take(n, text.TokenAttribute)
		l.attr = attrKind(rest[:n])
	}
}

// openValue 是属性值开头的引号 q 分完了，后面是 rest：指令的值按代码分，<script> 的 lang 看是不是 ts。
func (l *vueLine) openValue(q byte, rest string) {
	if l.attr == vueAttrLang && l.embed == vueEmbedScript {
		val, _, _ := strings.Cut(rest, string(rune(q)))
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "ts", "tsx", "typescript":
			l.ts = true
		default:
			l.ts = false
		}
	}
	switch code := l.attr == vueAttrDirective; {
	case code && q == '"':
		l.mode = vExprDouble
	case code:
		l.mode = vExprSingle
	case q == '"':
		l.mode = vDouble
	default:
		l.mode = vSingle
	}
	l.attr = vueAttrPlain
}

// attrKind 是叫 name 的属性的值怎么分：v-xxx、:xxx（v-bind）、@xxx（v-on）、#xxx（v-slot）的是代码，lang 要看是不是 ts。
func attrKind(name string) int {
	switch {
	case strings.HasPrefix(name, "v-") || strings.HasPrefix(name, ":") || strings.HasPrefix(name, "@") || strings.HasPrefix(name, "#"):
		return vueAttrDirective
	case strings.EqualFold(name, "lang"):
		return vueAttrLang
	}
	return vueAttrPlain
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isIdentByte(c byte) bool { return isLetter(c) || c >= '0' && c <= '9' || c == '_' }

// indexFold 是 sub（小写）在 s 里第一次出现的地方，不管 s 里 ASCII 字母的大小写；没有为 -1。
func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

// vue 是 Vue 这种语言：缩进、括号、注释都照 mygo 的 HTML，分词换成 vueLexer。
var vue = sync.OnceValue(func() *text.Language {
	html := text.LanguageNamed("HTML")
	l := &text.Language{Name: "Vue", Extensions: []string{".vue"}, BlockComment: [2]string{"<!--", "-->"}, TabSize: 2}
	if html != nil {
		c := *html
		c.Name, c.Extensions, c.Filenames = "Vue", []string{".vue"}, nil
		l = &c
	}
	tok := func(name string) text.Tokenizer {
		if x := text.LanguageNamed(name); x != nil {
			return x.Tokenizer
		}
		return nil
	}
	l.Tokenizer = &vueLexer{js: tok("JavaScript"), ts: tok("TypeScript"), css: tok("CSS")}
	return l
})

// Vue 是 Vue 单文件组件这种语言（同一个指针）。
func Vue() *text.Language { return vue() }
