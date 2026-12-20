package lsp

import (
	"math"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/langserver"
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
	for _, r := range t.Slice(ls, off) {
		n += utf16.RuneLen(r)
	}
	return Position{Line: line, Character: n}
}

// ToOff 把 Position 换成字节偏移：行在文档前面截到 0，在最后一行之后截到 Len；列超过行尾截到行尾（换行之前）；
// 落在一个字符中间（UTF-16 的代理对中间、UTF-8 的多字节中间）时退到这个字符开头。
func ToOff(t Text, p Position, enc Encoding) int { return NewPosMapper(t, enc).ToOff(p) }

// column 是一行文字 line 里第 ch 列（按 enc 数）在第几个字节，n 是它实际是第几列（越界、落在字符中间时和 ch 不一样，
// 规则见 ToOff）。
func column(line string, ch int, enc Encoding) (off, n int) {
	if enc == UTF8 {
		off = min(max(ch, 0), len(line))
		for k := 0; k < 3 && off > 0 && off < len(line) && !utf8.RuneStart(line[off]); k++ {
			off--
		}
		return off, off
	}
	for i, r := range line {
		w := utf16.RuneLen(r)
		if n+w > ch {
			return i, n
		}
		n += w
	}
	return len(line), n
}

// PosMapper 在一份文本上换算一批 Position（诊断、编辑、补全项），一批只给一个 goroutine 用。它留着上一次的那一行和换到了
// 哪一列：一批位置多半在同一行或者从前往后排，压成一行的文件里也不用每个都从行首数起。
type PosMapper struct {
	t     Text
	enc   Encoding
	line  int    // text 是哪一行，-1 是还没取过
	start int    // 这一行开头的字节
	text  string // 这一行，不含换行
	off   int    // 上一次换到 text 的第几个字节、
	col   int    // 第几列（按 enc 数）
	// marks 是这一行里数过的地方隔 posMarkStride 字节记下的一个个字符开头（只有 UTF-16 用），从前往后排
	marks []posMark
}

// posMark 是一行里的一个字符开头：第几个字节、第几列（UTF-16 码元）。
type posMark struct{ off, col int }

// posMarkStride 是一行里每隔多少字节记一个 posMark。
const posMarkStride = 256

// NewPosMapper 开始在 t 上换算一批按 enc 数的位置。
func NewPosMapper(t Text, enc Encoding) *PosMapper { return &PosMapper{t: t, enc: enc, line: -1} }

// ToOff 同包里的 ToOff。
func (m *PosMapper) ToOff(p Position) int {
	off, _, _ := m.ToOffLineCol(p)
	return off
}

// ToOffLineCol 同 ToOff，另外给出 off 在第几行、行里第几个字节（都从 0 起）。
func (m *PosMapper) ToOffLineCol(p Position) (off, line, col int) {
	if last := m.t.LineCount() - 1; p.Line < 0 {
		p = Position{}
	} else if p.Line > last {
		p = Position{Line: last, Character: math.MaxInt}
	}
	if p.Line != m.line {
		m.line, m.start = p.Line, m.t.LineStart(p.Line)
		m.text = m.t.Slice(m.start, m.t.LineEnd(p.Line))
		m.off, m.col = 0, 0
		m.marks = m.marks[:0]
	}
	if m.enc == UTF8 { // UTF-8 的列就是字节，不用数
		m.off, m.col = column(m.text, p.Character, m.enc)
	} else {
		m.seek16(p.Character)
	}
	return m.start + m.off, p.Line, m.off
}

// seek16 把 m.off、m.col 换到这一行的第 ch 列（UTF-16 码元，规则见 ToOff），结果和 column 从行首数的一样。
// 从上一次的位置接着数；在它前面的从 ch 前面最近的一个记号数起，不从行首：压成一行的文件里上万个位置来回跳
// （符号的范围和名字、换同一段的补全项、没排序的诊断）时，每个都从行首数是位置数 × 行长。
func (m *PosMapper) seek16(ch int) {
	if ch < m.col {
		m.off, m.col = 0, 0
	}
	if i := sort.Search(len(m.marks), func(i int) bool { return m.marks[i].col > ch }); i > 0 && m.marks[i-1].off > m.off {
		m.off, m.col = m.marks[i-1].off, m.marks[i-1].col
	}
	next := posMarkStride // 下一个记号最早记在哪个字节：只在最后一个记号后面接着记
	if k := len(m.marks); k > 0 {
		next += m.marks[k-1].off
	}
	base, n := m.off, m.col
	m.off = len(m.text)
	for i, r := range m.text[base:] {
		w := utf16.RuneLen(r)
		if n+w > ch {
			m.off = base + i
			break
		}
		if base+i >= next {
			m.marks = append(m.marks, posMark{base + i, n})
			next = base + i + posMarkStride
		}
		n += w
	}
	m.col = n
}

// TrimBOM 把服务器 server 给的、一个没打开的文件里的位置 p（按 enc 数）换成去掉文件开头的 BOM 之后的；那个文件真的以 BOM
// 开头时才该调。没打开的文件是服务器自己从盘上读的：gopls、clangd、ty 按原样的内容数，第一行的列里算着 BOM（UTF-8 三列、
// UTF-16 一列），tsserver 读的时候去掉了、不算。没试过的服务器按前一种。打开着的发过去的文字里就没有 BOM。
func TrimBOM(server string, p Position, enc Encoding) Position {
	if p.Line != 0 || server == langserver.TSServer {
		return p
	}
	width := 1
	if enc == UTF8 {
		width = 3
	}
	p.Character = max(0, p.Character-width)
	return p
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
