package lsp

import (
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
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

// Chunks 满足 chunker 接口，零复制交出 [start, end) 切片。
func (t *StringText) Chunks(start, end int, fn func(string) bool) {
	start = min(max(start, 0), len(t.s))
	end = min(max(end, start), len(t.s))
	if start < end {
		fn(t.s[start:end])
	}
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

// chunkScanner 复用传给 chunker.Chunks 的方法值与扫描状态，避免接口调用导致闭包与局部变量逃逸到堆。
type chunkScanner struct {
	pos     int
	n       int
	target  int
	tail    [utf8.UTFMax]byte
	tailLen int
	done    bool
	buf     [4]byte
	bufLen  int
	first   string

	scanFn  func(string) bool
	countFn func(string) bool
	read4Fn func(string) bool
	firstFn func(string) bool
}

var chunkScannerPool = sync.Pool{
	New: func() any {
		sc := &chunkScanner{}
		sc.scanFn = sc.stepScan
		sc.countFn = sc.stepCount
		sc.read4Fn = sc.stepRead4
		sc.firstFn = sc.stepFirst
		return sc
	},
}

func (sc *chunkScanner) stepFirst(s string) bool {
	if s == "" {
		return true
	}
	sc.first = s
	return false
}

func (sc *chunkScanner) stepRead4(s string) bool {
	sc.bufLen += copy(sc.buf[sc.bufLen:], s)
	return sc.bufLen < len(sc.buf)
}

func (sc *chunkScanner) stepCount(s string) bool {
	si := 0
	if sc.tailLen > 0 {
		fromPrev := sc.tailLen
		for sc.tailLen > 0 {
			if sc.tailLen < utf8.UTFMax && si < len(s) {
				k := copy(sc.tail[sc.tailLen:], s[si:])
				sc.tailLen += k
				si += k
			}
			if !utf8.FullRune(sc.tail[:sc.tailLen]) {
				return true
			}
			r, w := utf8.DecodeRune(sc.tail[:sc.tailLen])
			sc.n += units16(r)
			if w >= fromPrev {
				si -= sc.tailLen - w
				sc.tailLen = 0
				break
			}
			fromPrev -= w
			copy(sc.tail[:], sc.tail[w:sc.tailLen])
			sc.tailLen -= w
		}
	}
	for si < len(s) {
		j := si
		for j < len(s) && s[j] < utf8.RuneSelf {
			j++
		}
		sc.n += j - si
		si = j
		if si == len(s) {
			break
		}
		if len(s)-si < utf8.UTFMax && !utf8.FullRuneInString(s[si:]) {
			sc.tailLen = copy(sc.tail[:], s[si:])
			break
		}
		r, w := utf8.DecodeRuneInString(s[si:])
		sc.n += units16(r)
		si += w
	}
	return true
}

func (sc *chunkScanner) stepScan(s string) bool {
	si := 0
	if sc.tailLen > 0 {
		fromPrev := sc.tailLen
		for sc.tailLen > 0 {
			if sc.tailLen < utf8.UTFMax && si < len(s) {
				k := copy(sc.tail[sc.tailLen:], s[si:])
				sc.tailLen += k
				si += k
			}
			if !utf8.FullRune(sc.tail[:sc.tailLen]) {
				return true
			}
			r, w := utf8.DecodeRune(sc.tail[:sc.tailLen])
			u := units16(r)
			if sc.n+u > sc.target {
				sc.done = true
				return false
			}
			sc.n += u
			sc.pos += w
			if sc.n == sc.target {
				sc.done = true
				return false
			}
			if w >= fromPrev {
				si -= sc.tailLen - w
				sc.tailLen = 0
				break
			}
			fromPrev -= w
			copy(sc.tail[:], sc.tail[w:sc.tailLen])
			sc.tailLen -= w
		}
	}
	for si < len(s) {
		if s[si] < utf8.RuneSelf {
			limit := min(len(s), si+(sc.target-sc.n))
			j := si
			for j < limit && s[j] < utf8.RuneSelf {
				j++
			}
			adv := j - si
			sc.n += adv
			sc.pos += adv
			si = j
			if sc.n == sc.target {
				sc.done = true
				return false
			}
			if si == len(s) {
				break
			}
		}
		if len(s)-si < utf8.UTFMax && !utf8.FullRuneInString(s[si:]) {
			sc.tailLen = copy(sc.tail[:], s[si:])
			break
		}
		r, w := utf8.DecodeRuneInString(s[si:])
		u := units16(r)
		if sc.n+u > sc.target {
			sc.done = true
			return false
		}
		sc.n += u
		sc.pos += w
		si += w
		if sc.n == sc.target {
			sc.done = true
			return false
		}
	}
	return true
}

// utf8BackToStart 当 off 落在 UTF-8 多字节字符中间时退回字符开头（最多退 3 字节）；调用方保证 ls < off < le。
func utf8BackToStart(t Text, c chunker, ls, off int) int {
	start := max(ls, off-3)
	var buf [4]byte
	n := 0
	if c != nil {
		sc := chunkScannerPool.Get().(*chunkScanner)
		sc.bufLen = 0
		c.Chunks(start, off+1, sc.read4Fn)
		n = sc.bufLen
		buf = sc.buf
		chunkScannerPool.Put(sc)
	} else {
		n = copy(buf[:], t.Slice(start, off+1))
	}
	if n == 0 || buf[n-1] < utf8.RuneSelf || utf8.RuneStart(buf[n-1]) {
		return off
	}
	for k, i := 0, n-1; k < 3 && off > ls && i >= 0; k, i = k+1, i-1 {
		if utf8.RuneStart(buf[i]) {
			break
		}
		off--
	}
	return off
}

// utf16CountInRange 统计 [start, end) 内的 UTF-16 码元数；对支持 chunker 的 Text 零分配流式扫描。
func utf16CountInRange(t Text, c chunker, start, end int) int {
	if start >= end {
		return 0
	}
	if c == nil {
		s := t.Slice(start, end)
		n := 0
		for i := 0; i < len(s); {
			j := i
			for j < len(s) && s[j] < utf8.RuneSelf {
				j++
			}
			n += j - i
			i = j
			if i == len(s) {
				break
			}
			r, w := utf8.DecodeRuneInString(s[i:])
			n += units16(r)
			i += w
		}
		return n
	}
	sc := chunkScannerPool.Get().(*chunkScanner)
	sc.n, sc.tailLen = 0, 0
	c.Chunks(start, end, sc.countFn)
	n, tailLen, tail := sc.n, sc.tailLen, sc.tail
	chunkScannerPool.Put(sc)
	for k := 0; k < tailLen; {
		r, w := utf8.DecodeRune(tail[k:tailLen])
		n += units16(r)
		k += w
	}
	return n
}

// utf16Scan 从字符边界 startOff（当前已有 startU16 个 UTF-16 码元）向前扫到不超过 targetU16 的最大字符边界，
// 返回对应的字节偏移和精确的 UTF-16 码元列（不超过 le）。
func utf16Scan(t Text, c chunker, startOff, le, startU16, targetU16 int) (off, u16 int) {
	if startU16 >= targetU16 || startOff >= le {
		return startOff, startU16
	}
	if c == nil {
		pos, n := startOff, startU16
		// 每个 UTF-16 码元在 UTF-8 中最多占 3 字节，截断切片避免复制整条超长行
		need := targetU16 - startU16
		end := le
		if rem := le - startOff; need < (rem-utf8.UTFMax)/3 {
			end = startOff + 3*need + utf8.UTFMax
		}
		s := t.Slice(startOff, end)
		for i := 0; i < len(s); {
			if s[i] < utf8.RuneSelf {
				limit := min(len(s), i+(targetU16-n))
				j := i
				for j < limit && s[j] < utf8.RuneSelf {
					j++
				}
				adv := j - i
				n += adv
				pos += adv
				i = j
				if n == targetU16 {
					return pos, n
				}
				if i == len(s) {
					break
				}
			}
			r, w := utf8.DecodeRuneInString(s[i:])
			u := units16(r)
			if n+u > targetU16 {
				return pos, n
			}
			n += u
			pos += w
			i += w
			if n == targetU16 {
				return pos, n
			}
		}
		return pos, n
	}

	sc := chunkScannerPool.Get().(*chunkScanner)
	sc.pos, sc.n, sc.target, sc.tailLen, sc.done = startOff, startU16, targetU16, 0, false
	c.Chunks(startOff, le, sc.scanFn)
	pos, n, tailLen, done, tail := sc.pos, sc.n, sc.tailLen, sc.done, sc.tail
	chunkScannerPool.Put(sc)
	if !done && tailLen > 0 {
		for k := 0; k < tailLen; {
			r, w := utf8.DecodeRune(tail[k:tailLen])
			u := units16(r)
			if n+u > targetU16 {
				return pos, n
			}
			n += u
			pos += w
			k += w
			if n == targetU16 {
				return pos, n
			}
		}
	}
	return pos, n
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
	if off == ls {
		return Position{Line: line, Character: 0}
	}
	c, _ := t.(chunker)
	return Position{Line: line, Character: utf16CountInRange(t, c, ls, off)}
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
	ls := t.LineStart(p.Line)
	ch := max(p.Character, 0)
	if ch == 0 {
		return ls
	}
	le := t.LineEnd(p.Line)
	c, _ := t.(chunker)
	if enc == UTF8 {
		off := ls + min(ch, le-ls)
		if off > ls && off < le {
			off = utf8BackToStart(t, c, ls, off)
		}
		return off
	}
	off, _ := utf16Scan(t, c, ls, le, 0, ch)
	return off
}

const posLineCacheSize = 16 // 直接映射行边界缓存槽数（2 的幂）

type posLineEntry struct {
	linePlus1 int // 0 表示空槽，否则为 line+1
	ls, le    int
}

// utf16ScanString 在完整字符串切片 s（对应文档字节 [baseOff, baseOff+len(s))）上向前扫到 targetU16；
// complete 为 false 时说明 s 在块边界提前截断（末尾可能存在跨块多字节 UTF-8），遇到不完整尾部即停在安全字符边界。
func utf16ScanString(s string, baseOff, startU16, targetU16 int, complete bool) (off, u16 int, reached bool) {
	pos, n := baseOff, startU16
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			limit := min(len(s), i+(targetU16-n))
			j := i
			for j < limit && s[j] < utf8.RuneSelf {
				j++
			}
			adv := j - i
			n += adv
			pos += adv
			i = j
			if n == targetU16 {
				return pos, n, true
			}
			if i == len(s) {
				break
			}
		}
		if !complete && len(s)-i < utf8.UTFMax && !utf8.FullRuneInString(s[i:]) {
			return pos, n, false
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		u := units16(r)
		if n+u > targetU16 {
			return pos, n, true
		}
		n += u
		pos += w
		i += w
		if n == targetU16 {
			return pos, n, true
		}
	}
	return pos, n, complete
}

// PosMapper 在同一份不可变 Text 上缓存行边界、当前 rope 叶子切片与同行 UTF-16 扫描游标，
// 加速批量 Position → 字节偏移换算（如诊断、补全、工作区编辑）。非并发安全，单次批量换算建一个即可。
type PosMapper struct {
	t         Text
	c         chunker
	enc       Encoding
	docLen    int
	lineCount int
	fastLines bool // *StringText / *contentText 的 LineStart/LineEnd 已是 O(1) 切片访问

	line   int // 最近定位的行，-1 表示尚未定位
	ls, le int
	curOff int // line 上当前字符边界字节偏移
	curU16 int // curOff 对应的 UTF-16 码元列

	// 当前命中的文本叶子（或整串），顺序扫描多行/同行时直接索引，避免反复下降 rope
	leaf      string
	leafStart int
	leafEnd   int

	cache [posLineCacheSize]posLineEntry
}

// NewPosMapper 创建针对 t 与 enc 的批量位置换算器。
func NewPosMapper(t Text, enc Encoding) *PosMapper {
	m := &PosMapper{}
	m.init(t, enc)
	return m
}

func (m *PosMapper) init(t Text, enc Encoding) {
	m.t = t
	m.enc = enc
	m.line = -1
	if t == nil {
		return
	}
	m.docLen = t.Len()
	m.lineCount = t.LineCount()
	switch v := t.(type) {
	case *StringText:
		m.c = v
		m.fastLines = true
		m.leaf, m.leafStart, m.leafEnd = v.s, 0, len(v.s)
	case *contentText:
		m.c = v
		m.fastLines = true
		m.leaf, m.leafStart, m.leafEnd = v.s, 0, len(v.s)
	default:
		m.c, _ = t.(chunker)
	}
}

func (m *PosMapper) loadLeaf(off int) {
	if m.c == nil || off < 0 || off >= m.docLen {
		return
	}
	sc := chunkScannerPool.Get().(*chunkScanner)
	sc.first = ""
	m.c.Chunks(off, m.docLen, sc.firstFn)
	s := sc.first
	sc.first = ""
	chunkScannerPool.Put(sc)
	if len(s) > 0 {
		m.leaf, m.leafStart, m.leafEnd = s, off, off+len(s)
	}
}

func (m *PosMapper) lineBounds(line int) (ls, le int) {
	slot := &m.cache[line&(posLineCacheSize-1)]
	if slot.linePlus1 == line+1 {
		return slot.ls, slot.le
	}
	if m.fastLines || m.c == nil {
		ls, le = m.t.LineStart(line), m.t.LineEnd(line)
		slot.linePlus1 = line + 1
		slot.ls, slot.le = ls, le
		return ls, le
	}

	// rope 等 chunker 文本（换行一律为 \n）：若沿行号向前推进，优先在当前 4 KB 叶子内按 \n 步进，避免重复下降 rope
	knownLS := false
	if m.line >= 0 && line > m.line && line-m.line <= 8 {
		curLine, curLS, curLE := m.line, m.ls, m.le
		for curLine < line {
			nextLS := curLE + 1
			if nextLS >= m.docLen {
				curLine++
				curLS, curLE = m.docLen, m.docLen
				continue
			}
			if nextLS < m.leafStart || nextLS >= m.leafEnd {
				m.loadLeaf(nextLS)
				if nextLS < m.leafStart || nextLS >= m.leafEnd {
					break
				}
			}
			if idx := strings.IndexByte(m.leaf[nextLS-m.leafStart:], '\n'); idx >= 0 {
				curLine++
				curLS, curLE = nextLS, nextLS+idx
			} else if m.leafEnd == m.docLen {
				curLine++
				curLS, curLE = nextLS, m.docLen
			} else {
				if curLine+1 == line {
					ls, knownLS = nextLS, true
				}
				break
			}
		}
		if curLine == line {
			slot.linePlus1 = line + 1
			slot.ls, slot.le = curLS, curLE
			return curLS, curLE
		}
	}

	if !knownLS {
		if line == 0 {
			ls = 0
		} else {
			ls = m.t.LineStart(line)
		}
	}
	if ls >= m.docLen {
		le = m.docLen
	} else {
		if ls < m.leafStart || ls >= m.leafEnd {
			m.loadLeaf(ls)
		}
		if ls >= m.leafStart && ls < m.leafEnd {
			if idx := strings.IndexByte(m.leaf[ls-m.leafStart:], '\n'); idx >= 0 {
				le = ls + idx
			} else if m.leafEnd == m.docLen {
				le = m.docLen
			} else {
				le = m.t.LineEnd(line)
			}
		} else {
			le = m.t.LineEnd(line)
		}
	}
	slot.linePlus1 = line + 1
	slot.ls, slot.le = ls, le
	return ls, le
}

func (m *PosMapper) toOffOnLine(line, ch int) (off, ls int) {
	var le int
	if line == m.line {
		ls, le = m.ls, m.le
	} else {
		ls, le = m.lineBounds(line)
		m.line, m.ls, m.le, m.curOff, m.curU16 = line, ls, le, ls, 0
	}
	if ch == 0 {
		return ls, ls
	}
	if m.enc == UTF8 {
		off = ls + min(ch, le-ls)
		if off > ls && off < le {
			if start := max(ls, off-3); start >= m.leafStart && off+1 <= m.leafEnd {
				b := m.leaf[off-m.leafStart]
				if b >= utf8.RuneSelf && !utf8.RuneStart(b) {
					for k := 0; k < 3 && off > ls; k++ {
						if utf8.RuneStart(m.leaf[off-m.leafStart]) {
							break
						}
						off--
					}
				}
			} else {
				off = utf8BackToStart(m.t, m.c, ls, off)
			}
		}
		return off, ls
	}
	startOff, startU16 := ls, 0
	if ch >= m.curU16 {
		startOff, startU16 = m.curOff, m.curU16
	}
	if startU16 >= ch || startOff >= le {
		return startOff, ls
	}
	// 当前命中叶子直接扫描：绝大多数行完全落在单块叶子内，免去 Chunks 与对象池开销
	if startOff >= m.leafStart && startOff < m.leafEnd {
		complete := le <= m.leafEnd
		end := min(le, m.leafEnd)
		pos, u16, reached := utf16ScanString(m.leaf[startOff-m.leafStart:end-m.leafStart], startOff, startU16, ch, complete)
		if reached {
			m.curOff, m.curU16 = pos, u16
			return pos, ls
		}
		startOff, startU16 = pos, u16
	}
	off, u16 := utf16Scan(m.t, m.c, startOff, le, startU16, ch)
	if !m.fastLines && off >= m.leafEnd && off < le {
		m.loadLeaf(off)
	}
	m.curOff, m.curU16 = off, u16
	return off, ls
}

// ToOff 把 p 换成字节偏移（规则同 ToOff）。
func (m *PosMapper) ToOff(p Position) int {
	if p.Line < 0 || m.lineCount <= 0 {
		return 0
	}
	if p.Line >= m.lineCount {
		return m.docLen
	}
	off, _ := m.toOffOnLine(p.Line, max(p.Character, 0))
	return off
}

// ToOffLineCol 把 p 换成字节偏移、0 起始行号与行内字节列（与 ToOff + LineOf + off-LineStart 等价）。
func (m *PosMapper) ToOffLineCol(p Position) (off, line, col int) {
	if p.Line < 0 || m.lineCount <= 0 {
		return 0, 0, 0
	}
	if p.Line >= m.lineCount {
		last := m.lineCount - 1
		ls, _ := m.lineBounds(last)
		return m.docLen, last, m.docLen - ls
	}
	off, ls := m.toOffOnLine(p.Line, max(p.Character, 0))
	return off, p.Line, off - ls
}

// isCleanUnixPath 判断 s 是否为无需转义、无需 Clean 的标准 Unix 绝对路径（非 Unix 平台恒为 false）。
func isCleanUnixPath(s string) bool {
	if filepath.Separator != '/' || len(s) == 0 || s[0] != '/' {
		return false
	}
	if len(s) > 1 && s[len(s)-1] == '/' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '~' || c == '@' {
			continue
		}
		if c == '/' {
			if i > 0 && s[i-1] == '/' {
				return false // 含 //
			}
			continue
		}
		if c == '.' {
			if i > 0 && s[i-1] == '/' {
				// 拒绝 /.、/./、/..、/../；允许 /.env 或 /..foo
				if i+1 == len(s) || s[i+1] == '/' {
					return false
				}
				if s[i+1] == '.' && (i+2 == len(s) || s[i+2] == '/') {
					return false
				}
			}
			continue
		}
		return false
	}
	return true
}

// FileURI 是绝对路径 abs 的 file:// URI（按 RFC 3986 转义空格、#、? 和非 ASCII 字符）。
func FileURI(abs string) DocumentURI {
	if isCleanUnixPath(abs) {
		return DocumentURI("file://" + abs)
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Clean(abs))}
	return DocumentURI(u.String())
}

// Path 是 file:// URI 指的绝对路径；不是 file URI（或不是本机、不是绝对路径）时 ok 为 false。
func (u DocumentURI) Path() (path string, ok bool) {
	s := string(u)
	if strings.HasPrefix(s, "file:///") {
		p := s[len("file://"):]
		if isCleanUnixPath(p) {
			return p, true
		}
	}
	p, err := url.Parse(s)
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
