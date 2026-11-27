package lsp

import (
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Text 是一份文档的只读文本，偏移按字节、行从 0 起，换行一律是 \n。
// mygo 编辑器的 editor.Snapshot 直接满足它（方法签名照它来）；测试和别处用 TextOf(string)。
// 实现要能在任意 goroutine 上读（Snapshot 是不可变的，满足这一点）。
type Text interface {
	Len() int
	LineCount() int
	LineStart(i int) int // 第 i 行开头的字节
	LineEnd(i int) int   // 第 i 行结尾、换行之前的字节
	LineOf(off int) int  // 字节 off 所在的行
	Slice(start, end int) string
}

// StringText 是字符串上的 Text。
type StringText struct {
	s      string
	starts []int // 每行开头的字节；最后一行没有换行也算一行，"a\n" 是两行
}

// TextOf 把 s 包成 Text。
func TextOf(s string) *StringText {
	starts := []int{0}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &StringText{s: s, starts: starts}
}

func (t *StringText) String() string { return t.s }
func (t *StringText) Len() int       { return len(t.s) }
func (t *StringText) LineCount() int { return len(t.starts) }

func (t *StringText) LineStart(i int) int {
	if i < 0 {
		return 0
	}
	if i >= len(t.starts) {
		return len(t.s)
	}
	return t.starts[i]
}

func (t *StringText) LineEnd(i int) int {
	if i < 0 {
		return t.LineEnd(0)
	}
	if i+1 >= len(t.starts) {
		return len(t.s)
	}
	return t.starts[i+1] - 1
}

func (t *StringText) LineOf(off int) int {
	return max(0, sort.SearchInts(t.starts, off+1)-1)
}

func (t *StringText) Slice(start, end int) string {
	start = min(max(start, 0), len(t.s))
	end = min(max(end, start), len(t.s))
	return t.s[start:end]
}

// Encoding 是 Position.Character 的数法，initialize 时用 general.positionEncodings 协商。
type Encoding string

const (
	UTF8  Encoding = "utf-8"  // 按字节数（gopls 选这个）
	UTF16 Encoding = "utf-16" // 按 UTF-16 码元数，协议的默认（tsserver 只支持这个）
)

// units16 是一个 rune 占几个 UTF-16 码元：码点大于 0xFFFF 的 2 个；非法字节和 U+FFFD 都是 1 个。
func units16(r rune) int {
	if r > 0xFFFF {
		return 2
	}
	return 1
}

// ToPos 把字节偏移换成 Position。off 越界时截到 [0, Len]；off 应落在字符边界上（落在一个字符中间时，
// 那个字符剩下的字节各算一个码元）。
func ToPos(t Text, off int, enc Encoding) Position {
	off = min(max(off, 0), t.Len())
	line := t.LineOf(off)
	ls := t.LineStart(line)
	if enc == UTF8 {
		return Position{Line: line, Character: off - ls}
	}
	n := 0
	s := t.Slice(ls, off)
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		n += units16(r)
		i += w
	}
	return Position{Line: line, Character: n}
}

// ToOff 把 Position 换成字节偏移：行在文档前面截到 0，在最后一行之后截到 Len；列超过行尾截到行尾（换行之前）；
// 落在一个字符中间（UTF-16 的代理对中间、UTF-8 的多字节中间）时退到这个字符开头。
func ToOff(t Text, p Position, enc Encoding) int {
	if p.Line < 0 {
		return 0
	}
	if p.Line >= t.LineCount() {
		return t.Len()
	}
	ls, le := t.LineStart(p.Line), t.LineEnd(p.Line)
	ch := max(p.Character, 0)
	if enc == UTF8 {
		off := ls + min(ch, le-ls)
		// 退到字符开头：最多退 3 个字节
		for k := 0; k < 3 && off > ls && off < le; k++ {
			b := t.Slice(off, off+1)
			if b == "" || utf8.RuneStart(b[0]) {
				break
			}
			off--
		}
		return off
	}
	s := t.Slice(ls, le)
	n := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		u := units16(r)
		if n+u > ch {
			return ls + i
		}
		n += u
		i += w
	}
	return le
}

// FileURI 是绝对路径 abs 的 file:// URI（按 RFC 3986 转义空格、#、? 和非 ASCII 字符）。
func FileURI(abs string) DocumentURI {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Clean(abs))}
	return DocumentURI(u.String())
}

// Path 是 file:// URI 指的绝对路径；不是 file URI（或不是本机、不是绝对路径）时 ok 为 false。
func (u DocumentURI) Path() (path string, ok bool) {
	p, err := url.Parse(string(u))
	if err != nil || !strings.EqualFold(p.Scheme, "file") {
		return "", false
	}
	if p.Host != "" && !strings.EqualFold(p.Host, "localhost") {
		return "", false
	}
	path = filepath.Clean(filepath.FromSlash(p.Path))
	if !filepath.IsAbs(path) {
		return "", false
	}
	return path, true
}
