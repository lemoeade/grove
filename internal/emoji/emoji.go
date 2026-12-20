// Package emoji 把 Markdown 里 GitHub 的 emoji 短代码（:tada:、:+1:）换成 emoji 字符，照 GitHub 和 VS Code 的预览。
//
// 短代码表 gemoji.txt 是 GitHub 的 gemoji（github/gemoji，MIT，许可见 resources/licenses/gemoji.txt）的 db.json 里
// 每个别名一行（别名 TAB emoji）。围栏代码块（引用块里的也算）、缩进代码块、行内代码里的不换；冒号两边挨着字母、数字的（10:100:20、a:b:c）不当短代码。
// 只换一行里面的字，不增删换行：换完源码的第 k 行还是第 k 行（同步滚动、跳转按行对）。
package emoji

import (
	_ "embed"
	"regexp"
	"slices"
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
	r := replacer{src: src}
	var fc byte
	var fn int
	// 缩进代码块：空行（或开头）后面缩进 4 格以上的行，接着的缩进行、空行也是。列表里缩进 4 格的多半是列表项的段落，
	// 不算（列表里的代码块要缩进得更多，这里不细分，照旧换）。引用块（>）里的看去掉 > 以后的。
	blank, code, list := true, false, false
	inStyle, inMath := false, false // 在多行的 <style>、$$ 公式里
	off := 0
	for ln := range strings.Lines(src) {
		start, end := off, off+len(ln)
		off = end
		body := unquote(ln)
		ind := indent(body)
		empty := strings.TrimSpace(body) == ""
		switch c, n, rest := fence(body); {
		case fc != 0:
			if c == fc && n >= fn && strings.TrimSpace(rest) == "" {
				fc = 0
			}
		case inStyle:
			if k := closeStyle.FindStringIndex(ln); k != nil {
				inStyle = r.line(start+k[1], end)
			}
		case inMath:
			if _, after, ok := strings.Cut(body, "$$"); ok {
				inMath = false
				inStyle = r.line(end-len(after), end)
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
			if math, ok := strings.CutPrefix(strings.TrimSpace(body), "$$"); ok && !strings.Contains(math, "$$") {
				inMath = true
			} else {
				inStyle = r.line(start, end)
			}
		}
		blank = empty && fc == 0 && !inStyle && !inMath
	}
	if r.last == 0 {
		return src
	}
	return r.out.String() + src[r.last:]
}

// replacer 换 src 里的短代码：src[:last] 的已经换好，在 out 里。
type replacer struct {
	src  string
	out  strings.Builder
	last int
}

var (
	openStyle  = regexp.MustCompile(`(?i)^<style[\s/>]`)
	closeStyle = regexp.MustCompile(`(?i)</style\s*>`)
)

// line 换 src[i:end]（一行，或者一行剩下的部分）里的短代码，跳过行内代码、公式、网址、HTML 标签和注释、<style> 的内容。
// 有 <style> 到行尾还没关时返回 true。
func (r *replacer) line(i, end int) bool {
	var open []string // 后面找不到收尾的定界符：不再找，不然一行全是没收尾的会慢成平方
	// ticks 是这一行每种长度的反引号串最后一串从哪开始，碰到头一串时扫一遍：一串反引号后面有没有一样长的来收尾，
	// 看它就知道。每种长度各往后找一遍的话，一行里长度各不相同的串都没收尾，是 串数 × 行长。
	var ticks map[int]int
	for i < end {
		s := r.src[i:end]
		switch s[0] {
		case '\\': // \:、\$ 是转义
			i += 2
		case '`', '$':
			d := delim(s)
			i += len(d)
			if d[0] == '`' {
				if ticks == nil {
					ticks = lastTicks(s, i-len(d))
				}
				if ticks[len(d)] >= i {
					i += max(0, span(s[len(d):], d))
				}
				continue
			}
			if slices.Contains(open, d) || d == "$" && i < end && space(r.src[i]) {
				continue // 开头的 $ 后面不能是空白
			}
			if n := span(s[len(d):], d); n >= 0 {
				i += n
			} else {
				open = append(open, d)
			}
		case '<':
			if after, ok := strings.CutPrefix(s, "<!--"); ok {
				i += len("<!--")
				if slices.Contains(open, "<!--") {
					continue
				}
				if k := strings.Index(after, "-->"); k >= 0 {
					i += k + len("-->")
				} else {
					open = append(open, "<!--")
				}
				continue
			}
			tag := s[:tagLen(s)]
			i += max(1, len(tag))
			if openStyle.MatchString(tag) && !strings.HasSuffix(tag, "/>") {
				k := closeStyle.FindStringIndex(r.src[i:end])
				if k == nil {
					return true
				}
				i += k[1]
			}
		case ':':
			if after, ok := strings.CutPrefix(s, "://"); ok {
				i += len("://") + urlLen(after)
				continue
			}
			name, after, closed := strings.Cut(s[1:], ":")
			e, ok := Lookup(name)
			if !closed || !ok || i > 0 && word(r.src[i-1]) || after != "" && word(after[0]) {
				i++
				continue
			}
			r.out.WriteString(r.src[r.last:i])
			r.out.WriteString(e)
			i += len(name) + 2
			r.last = i
		default:
			i++
		}
	}
	return false
}

// delim 是 s 开头的定界符：一串反引号，$ 或 $$。
func delim(s string) string {
	if s[0] == '$' {
		if strings.HasPrefix(s, "$$") {
			return "$$"
		}
		return "$"
	}
	return s[:len(s)-len(strings.TrimLeft(s, "`"))]
}

// lastTicks 是 s 里每种长度的反引号串最后一串从哪开始（at 是 s 在全文里的位置）。
func lastTicks(s string, at int) map[int]int {
	last := map[int]int{}
	for i := 0; ; {
		k := strings.IndexByte(s[i:], '`')
		if k < 0 {
			return last
		}
		i += k
		n := len(delim(s[i:]))
		last[n] = at + i
		i += n
	}
}

// span 是定界符 d 开头的一段到收尾为止有多长，s 是 d 后面的；没有收尾是 -1。
// 反引号要一样长的一串收尾。收尾的 $ 照 GitHub、Pandoc：前面不能是空白、后面不能是数字（$5 和 $10 不是公式），\$ 不算。
func span(s, d string) int {
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && d[0] == '$':
			i += 2
		case s[i] != d[0]:
			i++
		default:
			e := delim(s[i:])
			i += len(e)
			if e == d && (d != "$" || !space(s[i-2]) && !(i < len(s) && digit(s[i]))) {
				return i
			}
		}
	}
	return -1
}

// tagLen 是 s 开头的 HTML 标签（连同属性）或尖括号里的网址有多长，不是就是 0。引号外面又有 < 的不是（a<b && c<d>e）。
func tagLen(s string) int {
	i := len("<")
	if strings.HasPrefix(s, "</") {
		i++
	}
	switch {
	case i < len(s) && word(s[i]) && !digit(s[i]):
		for i < len(s) && (word(s[i]) || strings.IndexByte(".+-", s[i]) >= 0) {
			i++
		}
		if i < len(s) && s[i] != '>' && s[i] != '/' && s[i] != ':' && !space(s[i]) {
			return 0
		}
	case !strings.HasPrefix(s, "<!") && !strings.HasPrefix(s, "<?"):
		return 0
	}
	var quote byte
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '<':
			return 0
		case c == '>':
			return i + 1
		}
	}
	return 0
}

// urlLen 是 :// 后面的网址有多长：到空白、引号、尖括号、反引号或者没有配对的 ) ]（网址写在括号里）为止。
func urlLen(s string) int {
	parens, brackets := 0, 0
	for i := range len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n', '<', '>', '"', '\'', '`':
			return i
		case '(':
			parens++
		case ')':
			parens--
		case '[':
			brackets++
		case ']':
			brackets--
		}
		if parens < 0 || brackets < 0 {
			return i
		}
	}
	return len(s)
}

func space(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func digit(c byte) bool { return c >= '0' && c <= '9' }

func word(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || digit(c) }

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
