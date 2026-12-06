// Package emoji 把 Markdown 里 GitHub 的 emoji 短代码（:tada:、:+1:）换成 emoji 字符，照 GitHub 和 VS Code 的预览。
//
// 短代码表 gemoji.txt 是 GitHub 的 gemoji（github/gemoji，MIT，许可见 resources/licenses/gemoji.txt）的 db.json 里
// 每个别名一行（别名 TAB emoji）。围栏代码块（引用块里的也算）、缩进代码块、行内代码里的不换；冒号两边挨着字母、数字的（10:100:20、a:b:c）不当短代码。
// 只换一行里面的字，不增删换行：换完源码的第 k 行还是第 k 行（同步滚动、跳转按行对）。
package emoji

import (
	_ "embed"
	"strings"
	"sync"
)

//go:embed gemoji.txt
var table string

var (
	once  sync.Once
	names map[string]string
)

func load() {
	names = make(map[string]string, 1800)
	for ln := range strings.Lines(table) {
		k, v, ok := strings.Cut(strings.TrimRight(ln, "\n"), "\t")
		if ok {
			names[k] = v
		}
	}
}

// Lookup 返回短代码 name（不带冒号）对应的 emoji。
func Lookup(name string) (string, bool) {
	once.Do(load)
	e, ok := names[name]
	return e, ok
}

// Replace 换掉 src 里的短代码。没有可换的时候返回 src 本身（同一个字符串）。
func Replace(src string) string {
	if strings.IndexByte(src, ':') < 0 {
		return src
	}
	var b strings.Builder
	last := 0 // src[last:] 还没写进 b
	var fc byte
	var fn int
	// 缩进代码块：空行（或开头）后面缩进 4 格以上的行，接着的缩进行、空行也是。列表里缩进 4 格的多半是列表项的段落，
	// 不算（列表里的代码块要缩进得更多，这里不细分，照旧换）。引用块（>）里的看去掉 > 以后的。
	blank, code, list := true, false, false
	inStyle, inMath := false, false
	for off := 0; off < len(src); {
		end := strings.IndexByte(src[off:], '\n')
		if end < 0 {
			end = len(src)
		} else {
			end += off + 1
		}
		ln := src[off:end]
		body := unquote(ln)
		ind := indent(body)
		empty := strings.TrimSpace(body) == ""
		switch c, n, rest := fence(body); {
		case fc != 0:
			if c == fc && n >= fn && strings.TrimSpace(rest) == "" {
				fc = 0
			}
		case inStyle:
			if after, closed := findCloseStyle(src, off, end); closed {
				inStyle = false
				if sub := src[after:end]; len(sub) > 0 && (strings.IndexByte(sub, ':') >= 0 || strings.IndexByte(sub, '<') >= 0 && containsFoldASCII(sub, "<style")) {
					last, inStyle = line(&b, src, after, end, last)
				}
			}
		case inMath:
			if idx := strings.Index(body, "$$"); idx >= 0 {
				inMath = false
				after := off + (len(ln) - len(body)) + idx + 2
				if sub := src[after:end]; len(sub) > 0 && (strings.IndexByte(sub, ':') >= 0 || strings.IndexByte(sub, '<') >= 0 && containsFoldASCII(sub, "<style")) {
					last, inStyle = line(&b, src, after, end, last)
				}
			}
		case empty:
		case ind >= 4 && !list && (blank || code):
			code = true
		case c != 0 && (c == '~' || !strings.Contains(rest, "`")):
			fc, fn, code = c, n, false
		default:
			code = false
			if listItem(body) {
				list = true
			} else if blank && ind == 0 {
				list = false
			}
			// 多行 $$…$$ 块级公式：整行以 $$ 开头且本行没有第二个 $$
			if trimmed := strings.TrimSpace(body); strings.HasPrefix(trimmed, "$$") && !strings.Contains(trimmed[2:], "$$") {
				inMath = true
				break
			}
			if strings.IndexByte(ln, ':') >= 0 || strings.IndexByte(ln, '<') >= 0 && containsFoldASCII(ln, "<style") {
				last, inStyle = line(&b, src, off, end, last)
			}
		}
		blank = empty && fc == 0 && !inStyle && !inMath
		off = end
	}
	if last == 0 {
		return src
	}
	b.WriteString(src[last:])
	return b.String()
}

// line 换 src[off:end] 这一行里的短代码，跳过行内代码、URL（://…）、HTML 标签/属性、<style>…</style> 和 $…$ / $$…$$ 公式；
// 写进 b 的部分到哪儿了由 last 记着；若本行开了未闭合的 <style> 返回 openStyle = true。
func line(b *strings.Builder, src string, off, end, last int) (int, bool) {
	// 惰性索引本行反引号串：≤ 8 段时走栈上线性数组零分配；超过 8 段切回按长度索引的 map，
	// 保证大量未闭合的不同长度反引号仍是 O(L)，不会退化成 O(L^1.5)。
	type tickRun struct{ pos, n int }
	var smallTicks [8]tickRun
	smallCount := 0
	smallMode := false
	var tickIdx map[int][]int
	var tickPos map[int]int
	indexedTicks := false
	noSingleMath, noDoubleMath := false, false

	for i := off; i < end; i++ {
		switch src[i] {
		case '`': // 行内代码：找一样长的一串反引号收尾，找不到就当普通字
			if !indexedTicks {
				indexedTicks = true
				smallMode = true
				for p := i; p < end; {
					j := strings.IndexByte(src[p:end], '`')
					if j < 0 {
						break
					}
					p += j
					q := p + 1
					for q < end && src[q] == '`' {
						q++
					}
					l := q - p
					if smallMode {
						if smallCount < len(smallTicks) {
							smallTicks[smallCount] = tickRun{pos: p, n: l}
							smallCount++
							p = q
							continue
						}
						smallMode = false
						tickIdx = make(map[int][]int, 4)
						tickPos = make(map[int]int, 4)
						for k := 0; k < smallCount; k++ {
							r := smallTicks[k]
							tickIdx[r.n] = append(tickIdx[r.n], r.pos)
						}
					}
					tickIdx[l] = append(tickIdx[l], p)
					p = q
				}
			}
			n := 1
			for i+n < end && src[i+n] == '`' {
				n++
			}
			if smallMode {
				found := -1
				for k := 0; k < smallCount; k++ {
					if smallTicks[k].pos > i && smallTicks[k].n == n {
						found = smallTicks[k].pos
						break
					}
				}
				if found >= 0 {
					i = found + n - 1
				} else {
					i += n - 1
				}
				continue
			}
			runs := tickIdx[n]
			cur := tickPos[n]
			for cur < len(runs) && runs[cur] <= i {
				cur++
			}
			tickPos[n] = cur
			if cur < len(runs) {
				i = runs[cur] + n - 1
			} else {
				i += n - 1
			}
		case '\\': // \: / \$ 等转义字符
			i++
		case '<': // HTML 注释、标签（含属性与尖括号自动链接）以及 <style>…</style>
			if strings.HasPrefix(src[i:end], "<!--") {
				if k := strings.Index(src[i+4:end], "-->"); k >= 0 {
					i += 4 + k + 2
				}
				continue
			}
			if tagEnd, isStyle, selfClose := scanHTMLTag(src, i, end); tagEnd >= 0 {
				if isStyle && !selfClose {
					if after, closed := findCloseStyle(src, tagEnd+1, end); closed {
						i = after - 1
						continue
					}
					return last, true
				}
				i = tagEnd
				continue
			}
		case '$': // 行内公式 $…$ 与行内/单行 $$…$$
			if i+1 < end && src[i+1] == '$' {
				if noDoubleMath {
					i++
					continue
				}
				if closePos := findDoubleDollar(src, i+2, end); closePos >= 0 {
					i = closePos + 1
					continue
				}
				noDoubleMath = true
				i++
				continue
			}
			if noSingleMath {
				continue
			}
			// 按 GitHub/Pandoc 规则：开 $ 后面不能是空白；闭 $ 前面不能是空白、后面不能是数字（免得 $5 和 $10 误判成公式）。
			if i+1 >= end || isSpaceByte(src[i+1]) {
				continue
			}
			if closePos := findSingleDollar(src, i+1, end); closePos >= 0 {
				i = closePos
				continue
			}
			noSingleMath = true
		case ':':
			// URL 里的 ://（http://、https://、file://、://…）：整段 URL 跳过，里面的 :id: / :tada: 不换。
			if i+2 < end && src[i+1] == '/' && src[i+2] == '/' {
				i = scanURLEnd(src, i+3, end) - 1
				continue
			}
			if i > off && word(src[i-1]) {
				continue
			}
			j := i + 1
			for j < end && name(src[j]) {
				j++
			}
			if j == i+1 || j >= end || src[j] != ':' || (j+1 < end && word(src[j+1])) {
				continue
			}
			e, ok := Lookup(src[i+1 : j])
			if !ok {
				continue
			}
			if b.Len() == 0 {
				b.Grow(len(src))
			}
			b.WriteString(src[last:i])
			b.WriteString(e)
			last = j + 1
			i = j
		}
	}
	return last, false
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func isASCIIAlpha(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// scanURLEnd 从 :// 之后往后扫到 URL 末尾（空白、引号、尖括号、反引号或未配对的 ) / ] 为止）。
func scanURLEnd(src string, i, end int) int {
	parens, brackets := 0, 0
	for i < end {
		switch src[i] {
		case ' ', '\t', '\r', '\n', '<', '>', '"', '\'', '`':
			return i
		case '(':
			parens++
		case ')':
			if parens == 0 {
				return i
			}
			parens--
		case '[':
			brackets++
		case ']':
			if brackets == 0 {
				return i
			}
			brackets--
		}
		i++
	}
	return end
}

// scanHTMLTag 识别 src[i:end] 处的一个 HTML 标签或尖括号自动链接（<tag …>、</tag>、<https://…>）。
// 识别成功返回闭合 '>' 的下标、是否是 <style> 开标签以及是否自闭合；不是合法标签返回 -1。
func scanHTMLTag(src string, i, end int) (tagEnd int, isStyle, selfClose bool) {
	if i+2 >= end || src[i] != '<' {
		return -1, false, false
	}
	j := i + 1
	closing := false
	switch src[j] {
	case '/':
		closing = true
		j++
		if j >= end || !isASCIIAlpha(src[j]) {
			return -1, false, false
		}
	case '!', '?':
		// <!DOCTYPE ...> / <?...?>
	default:
		if !isASCIIAlpha(src[j]) {
			return -1, false, false
		}
	}
	nameStart := j
	if isASCIIAlpha(src[j]) {
		j++
		for j < end && (isASCIIAlpha(src[j]) || src[j] >= '0' && src[j] <= '9' || src[j] == '-' || src[j] == '.' || src[j] == '+') {
			j++
		}
		if j >= end {
			return -1, false, false
		}
		// 标签名后面必须是 >、/、空白，或 :（尖括号自动链接 <https://…>）
		if c := src[j]; c != '>' && c != '/' && c != ':' && !isSpaceByte(c) {
			return -1, false, false
		}
		if !closing && j-nameStart == len("style") && strings.EqualFold(src[nameStart:j], "style") && src[j] != ':' {
			isStyle = true
		}
	}
	var quote byte
	for ; j < end; j++ {
		c := src[j]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '<':
			// 引号外又遇到 '<' 说明前面那个 '<' 不是合法标签（如 a<b && c<d>e）
			return -1, false, false
		case '>':
			if !closing && j > i+1 && src[j-1] == '/' {
				selfClose = true
			}
			return j, isStyle, selfClose
		}
	}
	return -1, false, false
}

// findCloseStyle 在 src[from:end] 里找 </style...>（不区分 ASCII 大小写），返回闭合 '>' 之后的下标。
func findCloseStyle(src string, from, end int) (int, bool) {
	const pat = "</style"
	for i := from; i+len(pat) < end; i++ {
		if src[i] != '<' || src[i+1] != '/' {
			continue
		}
		if !strings.EqualFold(src[i:i+len(pat)], pat) {
			continue
		}
		j := i + len(pat)
		for j < end && isSpaceByte(src[j]) {
			j++
		}
		if j < end && src[j] == '>' {
			return j + 1, true
		}
	}
	return -1, false
}

// findSingleDollar 找与行内 $ 配对的闭 $（转义的 \$ 不算，闭 $ 前非空白、后非数字）。
func findSingleDollar(src string, from, end int) int {
	for j := from; j < end; j++ {
		if src[j] == '\\' {
			j++
			continue
		}
		if src[j] == '$' {
			if j+1 < end && src[j+1] == '$' {
				j++ // 跳过 $$
				continue
			}
			if !isSpaceByte(src[j-1]) && !(j+1 < end && src[j+1] >= '0' && src[j+1] <= '9') {
				return j
			}
		}
	}
	return -1
}

// findDoubleDollar 找与 $$ 配对的闭 $$（转义的 \$ 不算）。
func findDoubleDollar(src string, from, end int) int {
	for j := from; j+1 < end; j++ {
		if src[j] == '\\' {
			j++
			continue
		}
		if src[j] == '$' && src[j+1] == '$' {
			return j
		}
	}
	return -1
}

func containsFoldASCII(s, sub string) bool {
	if len(s) < len(sub) {
		return false
	}
	first := sub[0]
	// 首字节非字母（如 "<style" 的 '<'）时直接用 SIMD IndexByte 定位。
	if first < 'a' || first > 'z' {
		for off := 0; off+len(sub) <= len(s); {
			j := strings.IndexByte(s[off:], first)
			if j < 0 || off+j+len(sub) > len(s) {
				return false
			}
			off += j
			if strings.EqualFold(s[off:off+len(sub)], sub) {
				return true
			}
			off++
		}
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		if strings.EqualFold(s[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

func name(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '+' || c == '-'
}

func word(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// unquote 去掉行首的引用标记（最多缩进 3 格的 >，后面可以跟一个空格；套几层去几层）。
func unquote(ln string) string {
	for {
		i := 0
		for i < len(ln) && i < 3 && ln[i] == ' ' {
			i++
		}
		if i >= len(ln) || ln[i] != '>' {
			return ln
		}
		ln = ln[i+1:]
		if ln != "" && ln[0] == ' ' {
			ln = ln[1:]
		}
	}
}

// indent 是行首空白有几格（制表符跳到下一个 4 的倍数）。
func indent(ln string) int {
	n := 0
	for i := 0; i < len(ln); i++ {
		switch ln[i] {
		case ' ':
			n++
		case '\t':
			n += 4 - n%4
		default:
			return n
		}
	}
	return n
}

// listItem 是这一行开头是列表项的标记（最多缩进 3 格的 - * +，或 1. 1)，后面是空白或行尾）。
func listItem(ln string) bool {
	s := strings.TrimRight(ln, "\r\n")
	i := 0
	for i < len(s) && i < 3 && s[i] == ' ' {
		i++
	}
	switch {
	case i < len(s) && (s[i] == '-' || s[i] == '*' || s[i] == '+'):
		i++
	default:
		j := i
		for i < len(s) && i-j < 9 && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == j || i >= len(s) || s[i] != '.' && s[i] != ')' {
			return false
		}
		i++
	}
	return i == len(s) || s[i] == ' ' || s[i] == '\t'
}

// fence 认围栏代码块的开头、结尾一行（最多缩进 3 格，三个以上 ` 或 ~），返回字符、个数和后面的部分。
func fence(ln string) (byte, int, string) {
	s := strings.TrimRight(ln, "\r\n")
	i := 0
	for i < len(s) && i < 4 && s[i] == ' ' {
		i++
	}
	if i > 3 || i >= len(s) || (s[i] != '`' && s[i] != '~') {
		return 0, 0, ""
	}
	c, n := s[i], 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	return c, n, s[i+n:]
}
