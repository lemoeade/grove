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
			if strings.IndexByte(ln, ':') >= 0 {
				last = line(&b, src, off, end, last)
			}
		}
		blank = empty && fc == 0
		off = end
	}
	if last == 0 {
		return src
	}
	b.WriteString(src[last:])
	return b.String()
}

// line 换 src[off:end] 这一行里的短代码，跳过行内代码；写进 b 的部分到哪儿了由 last 记着。
func line(b *strings.Builder, src string, off, end, last int) int {
	for i := off; i < end; i++ {
		switch src[i] {
		case '`': // 行内代码：找一样长的一串反引号收尾，找不到就当普通字
			n := 1
			for i+n < end && src[i+n] == '`' {
				n++
			}
			ticks := src[i : i+n]
			j := i + n
			for {
				k := strings.Index(src[j:end], ticks)
				if k < 0 {
					j = -1
					break
				}
				j += k
				m := len(ticks)
				for j+m < end && src[j+m] == '`' {
					m++
				}
				if m == len(ticks) {
					break
				}
				j += m
			}
			if j < 0 {
				i += n - 1
			} else {
				i = j + n - 1
			}
		case '\\': // \: 是转义的冒号
			i++
		case ':':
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
	return last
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
