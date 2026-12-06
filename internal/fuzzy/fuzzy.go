// Package fuzzy 是快速打开和命令面板用的模糊匹配：查询里的字按顺序出现在目标里就算匹配（不分大小写，
// 空格忽略），再按"连着命中、命中在词首、命中在文件名里、越短越靠前"打分。
//
// 每个目标只扫两遍（先从左往右找到最早能匹配完的位置，再从那里往回找最短的一段），
// 一万多个文件每敲一个字也只要几毫秒。
package fuzzy

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/text/unicode/norm"
)

// 打分的权重。
const (
	scoreHit       = 16  // 每个命中的字
	bonusRun       = 12  // 紧接着上一个命中
	bonusBoundary  = 10  // 命中在词首：开头、/ _ - . 空格之后、小写后的大写、字母和数字交界
	bonusSlash     = 14  // 命中在路径一段的开头（/ 之后）
	bonusFirst     = 8   // 第一个字就命中在目标开头
	bonusName      = 60  // 全部命中在文件名（最后一个 / 之后）里
	bonusNamePref  = 40  // 文件名以查询开头
	bonusExact     = 80  // 文件名（去不去扩展名都行）或命令名就是查询
	penaltyGap     = 2   // 两个命中之间每隔一个字
	penaltyGapMax  = 20  // 一处间隔最多扣这么多
	penaltyLength  = 1   // 目标每多 8 个字节扣 1
	penaltyLengthD = 8   //
	maxQuery       = 128 // 查询太长就只看前这么多字
)

// Pattern 是准备好的查询：小写、去掉空格、NFC。
type Pattern struct {
	runes []rune
	text  string // 小写、去掉空格后的查询
	// wide 是查询里有非 ASCII 的字：这时目标也按 NFC 比（macOS 的文件名常是 NFD，é 存成 e + U+0301，
	// 键盘打出来的是 NFC 的 é，逐字比永远对不上，M52）。全 ASCII 的查询和原来一样逐字比，不多花一点时间。
	wide bool
}

// ASCII 词界类别位：低 4 位是当前字节的类别，高 4 位是作为前一字节时能触发词界的目标类别掩码。
const (
	clsAny   byte = 1 << iota // 任意 ASCII 字节（给分隔符配对用）
	clsLower                  // a..z
	clsUpper                  // A..Z
	clsDigit                  // 0..9
)

// charClass 是 256 字节无分支词界表：(charClass[prev]>>4)&charClass[c] != 0 即为词界。
var charClass [256]byte

func init() {
	for i := range 128 {
		charClass[i] = clsAny
	}
	for _, c := range []byte{'_', '-', '.', ' ', '\\', ':'} {
		charClass[c] |= clsAny << 4
	}
	for c := byte('a'); c <= 'z'; c++ {
		charClass[c] = clsAny | clsLower | (clsUpper|clsDigit)<<4
	}
	for c := byte('A'); c <= 'Z'; c++ {
		charClass[c] = clsAny | clsUpper | clsDigit<<4
	}
	for c := byte('0'); c <= '9'; c++ {
		charClass[c] = clsAny | clsDigit | (clsLower|clsUpper)<<4
	}
}

// New 准备查询 q。
func New(q string) Pattern {
	var rs []rune
	for _, r := range norm.NFC.String(strings.ToLower(q)) {
		if unicode.IsSpace(r) {
			continue
		}
		rs = append(rs, r)
		if len(rs) == maxQuery {
			break
		}
	}
	text := string(rs)
	return Pattern{runes: rs, text: text, wide: !isASCII(text)}
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// caseMask 返回 ASCII 小写目标字节的大小写折叠掩码：'a'..'z' 为 0x20，其余为 0。
// 对所有 256 种字节 (c | mask) == want 精确成立（保留最高位，非 ASCII 字节永远不相等）。
func caseMask(want uint32) uint32 {
	if want-'a' <= 'z'-'a' {
		return 0x20
	}
	return 0
}

// Empty 是查询里没有字。
func (p Pattern) Empty() bool { return len(p.runes) == 0 }

// Match 在 s 里找查询；ok 时 hits 是命中的每个字在 s 里的字节下标（升序），score 越大越好
// （分数一样时调用方让短的靠前）。
// name 是 s 里"名字"开始的字节下标（文件名在路径里的位置；命令就是 0）：全部命中在名字里加分。
func (p Pattern) Match(s string, name int) (score int, hits []int, ok bool) {
	return p.matchHits(s, name, false, nil)
}

// MatchInto 和 Match 一样，但复用 dst 的底层数组存放命中下标（容量够时零分配）。
func (p Pattern) MatchInto(s string, name int, dst []int) (score int, hits []int, ok bool) {
	return p.matchHits(s, name, false, dst)
}

// MatchPath 和 Match 一样，给仓库里的相对路径用（文件树的筛选）：name 为 0 是仓库根下的文件，整个 s 就是文件名，
// 也算全部命中在文件名里（Match 把 0 当成没有名字）。
func (p Pattern) MatchPath(s string, name int) (score int, hits []int, ok bool) {
	return p.matchHits(s, name, true, nil)
}

// Score 和 Match 一样，只要分、不要命中的字：不分配，也不清零栈缓冲。
func (p Pattern) Score(s string, name int) (score int, ok bool) {
	return p.scoreOnly(s, name, false)
}

// ScorePath 和 MatchPath 一样，只要分、不要命中的字：不分配，筛选几万个文件时先用它打分，留下的再 MatchPath。
func (p Pattern) ScorePath(s string, name int) (score int, ok bool) {
	return p.scoreOnly(s, name, true)
}

// ScorePathBytes 和 ScorePath 一样，直接读 b 而不拷贝成 string；调用期间不逃逸或保留。
func (p Pattern) ScorePathBytes(b []byte, name int) (score int, ok bool) {
	return p.scoreOnly(unsafe.String(unsafe.SliceData(b), len(b)), name, true)
}

// scoreOnly 是 Score / ScorePath / ScorePathBytes 的扁平热路径：ASCII 直接前扫 + 反向内联算分，零子调用、零栈缓冲。
func (p *Pattern) scoreOnly(s string, name int, path bool) (int, bool) {
	text := p.text
	n := len(text)
	if n == 0 {
		return 0, true
	}
	if p.wide {
		return p.scoreUnicode(s, name, path)
	}
	if len(s) < n {
		return 0, false
	}

	// 单遍前向扫描 s[0:]，同时累最高位检测非 ASCII。
	want0 := uint32(text[0])
	mask0 := caseMask(want0)
	var hi uint32
	i := 0
	for ; i < len(s); i++ {
		c := uint32(s[i])
		hi |= c
		if (c | mask0) == want0 {
			break
		}
	}
	if i == len(s) {
		if hi >= utf8.RuneSelf {
			return p.scoreUnicode(s, name, path)
		}
		return 0, false
	}
	first := i
	end0 := i + 1
	if n > 1 {
		qi := 1
		want := uint32(text[1])
		mask := caseMask(want)
		end0 = -1
		rest := s[first+1:]
		for k := 0; k < len(rest); k++ {
			c := uint32(rest[k])
			hi |= c
			if (c | mask) != want {
				continue
			}
			qi++
			if qi == n {
				end0 = first + k + 2
				break
			}
			want = uint32(text[qi])
			mask = caseMask(want)
		}
		if hi >= utf8.RuneSelf {
			return p.scoreUnicode(s, name, path)
		}
		if end0 < 0 {
			return 0, false
		}
	} else if hi >= utf8.RuneSelf {
		return p.scoreUnicode(s, name, path)
	}

	// 判断能否全部落在文件名（s[name:]）里：first >= name 时无需再扫，直接加 bonusName。
	from, end, bonus := 0, end0, 0
	skipNameScore := false
	if (name > 0 || path) && name >= 0 && name < len(s) {
		if first >= name {
			from, bonus = name, bonusName
		} else if len(s)-name >= n {
			tail := s[name:]
			var hiN uint32
			j := 0
			for ; j < len(tail); j++ {
				c := uint32(tail[j])
				hiN |= c
				if (c | mask0) == want0 {
					break
				}
			}
			if j < len(tail) {
				endN := j + 1
				if n > 1 {
					qi := 1
					want := uint32(text[1])
					mask := caseMask(want)
					endN = -1
					trest := tail[j+1:]
					for k := 0; k < len(trest); k++ {
						c := uint32(trest[k])
						hiN |= c
						if (c | mask) != want {
							continue
						}
						qi++
						if qi == n {
							endN = j + k + 2
							break
						}
						want = uint32(text[qi])
						mask = caseMask(want)
					}
				}
				if hiN >= utf8.RuneSelf {
					return p.scoreUnicode(s, name, path)
				}
				if endN >= 0 {
					from, end, bonus = name, name+endN, bonusName
				} else if s[name-1] == '/' {
					// s[name:] 不含查询子序列，其后任何文件名段都不可能以查询为前缀，省去 LastIndexByte 和文件名比对。
					skipNameScore = true
				}
			} else {
				if hiN >= utf8.RuneSelf {
					return p.scoreUnicode(s, name, path)
				}
				if s[name-1] == '/' {
					skipNameScore = true
				}
			}
		} else if name > 0 && s[name-1] == '/' {
			skipNameScore = true
		}
	} else if name == len(s) && name > 0 && s[name-1] == '/' {
		skipNameScore = true
	}

	// 反向扫 sub := s[from:end] 同时直接累计分数（零栈缓冲、无边界检查）。
	sub := s[from:end]
	qi := n - 1
	sc := n*scoreHit + bonus - len(s)/penaltyLengthD*penaltyLength
	j := len(sub) - 1
	if j == 0 {
		sc += bonusFirst + bonusBoundary
	} else {
		c := sub[j]
		if prev := sub[j-1]; prev == '/' {
			sc += bonusSlash
		} else if boundaryASCII(prev, c) {
			sc += bonusBoundary
		}
		nextJ := j
		qi--
		if qi >= 0 {
			want := uint32(text[qi])
			mask := caseMask(want)
			for j--; j >= 0; j-- {
				c := sub[j]
				if (uint32(c) | mask) != want {
					continue
				}
				if gap := nextJ - j - 1; gap == 0 {
					sc += bonusRun
				} else {
					sc -= min(gap*penaltyGap, penaltyGapMax)
				}
				if j == 0 {
					sc += bonusFirst + bonusBoundary
					break
				}
				if prev := sub[j-1]; prev == '/' {
					sc += bonusSlash
				} else if boundaryASCII(prev, c) {
					sc += bonusBoundary
				}
				nextJ = j
				qi--
				if qi < 0 {
					break
				}
				want = uint32(text[qi])
				mask = caseMask(want)
			}
		}
	}
	if !skipNameScore {
		fname := s[from:]
		if i := strings.LastIndexByte(fname, '/'); i >= 0 {
			fname = fname[i+1:]
		}
		sc += scoreNameASCII(fname, text)
	}
	return sc, true
}

// matchHits 是 Match / MatchPath / MatchInto 的扁平热路径：先扫确认命中，再按需分配或复用 dst，反向一遍填表并算分。
func (p *Pattern) matchHits(s string, name int, path bool, dst []int) (int, []int, bool) {
	text := p.text
	n := len(text)
	if n == 0 {
		return 0, nil, true
	}
	if p.wide {
		return p.matchUnicode(s, name, path, dst)
	}
	if len(s) < n {
		return 0, nil, false
	}

	want0 := uint32(text[0])
	mask0 := caseMask(want0)
	var hi uint32
	i := 0
	for ; i < len(s); i++ {
		c := uint32(s[i])
		hi |= c
		if (c | mask0) == want0 {
			break
		}
	}
	if i == len(s) {
		if hi >= utf8.RuneSelf {
			return p.matchUnicode(s, name, path, dst)
		}
		return 0, nil, false
	}
	first := i
	end0 := i + 1
	if n > 1 {
		qi := 1
		want := uint32(text[1])
		mask := caseMask(want)
		end0 = -1
		rest := s[first+1:]
		for k := 0; k < len(rest); k++ {
			c := uint32(rest[k])
			hi |= c
			if (c | mask) != want {
				continue
			}
			qi++
			if qi == n {
				end0 = first + k + 2
				break
			}
			want = uint32(text[qi])
			mask = caseMask(want)
		}
		if hi >= utf8.RuneSelf {
			return p.matchUnicode(s, name, path, dst)
		}
		if end0 < 0 {
			return 0, nil, false
		}
	} else if hi >= utf8.RuneSelf {
		return p.matchUnicode(s, name, path, dst)
	}

	from, end, bonus := 0, end0, 0
	skipNameScore := false
	if (name > 0 || path) && name >= 0 && name < len(s) {
		if first >= name {
			from, bonus = name, bonusName
		} else if len(s)-name >= n {
			tail := s[name:]
			var hiN uint32
			j := 0
			for ; j < len(tail); j++ {
				c := uint32(tail[j])
				hiN |= c
				if (c | mask0) == want0 {
					break
				}
			}
			if j < len(tail) {
				endN := j + 1
				if n > 1 {
					qi := 1
					want := uint32(text[1])
					mask := caseMask(want)
					endN = -1
					trest := tail[j+1:]
					for k := 0; k < len(trest); k++ {
						c := uint32(trest[k])
						hiN |= c
						if (c | mask) != want {
							continue
						}
						qi++
						if qi == n {
							endN = j + k + 2
							break
						}
						want = uint32(text[qi])
						mask = caseMask(want)
					}
				}
				if hiN >= utf8.RuneSelf {
					return p.matchUnicode(s, name, path, dst)
				}
				if endN >= 0 {
					from, end, bonus = name, name+endN, bonusName
				} else if s[name-1] == '/' {
					skipNameScore = true
				}
			} else {
				if hiN >= utf8.RuneSelf {
					return p.matchUnicode(s, name, path, dst)
				}
				if s[name-1] == '/' {
					skipNameScore = true
				}
			}
		} else if name > 0 && s[name-1] == '/' {
			skipNameScore = true
		}
	} else if name == len(s) && name > 0 && s[name-1] == '/' {
		skipNameScore = true
	}

	out := allocHits(dst, n)
	sub := s[from:end]
	qi := n - 1
	sc := n*scoreHit + bonus - len(s)/penaltyLengthD*penaltyLength
	j := len(sub) - 1
	out[qi] = from + j
	if j == 0 {
		sc += bonusFirst + bonusBoundary
	} else {
		c := sub[j]
		if prev := sub[j-1]; prev == '/' {
			sc += bonusSlash
		} else if boundaryASCII(prev, c) {
			sc += bonusBoundary
		}
		nextJ := j
		qi--
		if qi >= 0 {
			want := uint32(text[qi])
			mask := caseMask(want)
			for j--; j >= 0; j-- {
				c := sub[j]
				if (uint32(c) | mask) != want {
					continue
				}
				out[qi] = from + j
				if gap := nextJ - j - 1; gap == 0 {
					sc += bonusRun
				} else {
					sc -= min(gap*penaltyGap, penaltyGapMax)
				}
				if j == 0 {
					sc += bonusFirst + bonusBoundary
					break
				}
				if prev := sub[j-1]; prev == '/' {
					sc += bonusSlash
				} else if boundaryASCII(prev, c) {
					sc += bonusBoundary
				}
				nextJ = j
				qi--
				if qi < 0 {
					break
				}
				want = uint32(text[qi])
				mask = caseMask(want)
			}
		}
	}
	if !skipNameScore {
		fname := s[from:]
		if i := strings.LastIndexByte(fname, '/'); i >= 0 {
			fname = fname[i+1:]
		}
		sc += scoreNameASCII(fname, text)
	}
	return sc, out, true
}

func allocHits(dst []int, n int) []int {
	if cap(dst) >= n {
		return dst[:n]
	}
	return make([]int, n)
}

// scoreNameASCII 先检查前缀（绝大多数在首字节即淘汰），命中前缀后再判整名或去扩展名精确匹配；
// 若前缀比对中遇到非 ASCII 字节，回退到 Unicode 比对以保持与通用路径一致。
func scoreNameASCII(name, lowText string) int {
	n := len(lowText)
	if len(name) < n {
		return 0
	}
	for i := 0; i < n; i++ {
		c := uint32(name[i])
		want := uint32(lowText[i])
		if (c | caseMask(want)) != want {
			if c >= utf8.RuneSelf {
				return scoreNameUnicode(name, lowText)
			}
			return 0
		}
	}
	if len(name) == n {
		return bonusExact
	}
	if name[n] == '.' && strings.IndexByte(name[n+1:], '.') < 0 {
		return bonusExact
	}
	return bonusNamePref
}

//go:noinline
func scoreNameUnicode(name, lowText string) int {
	low := strings.ToLower(name)
	stem := low
	if i := strings.LastIndexByte(low, '.'); i > 0 {
		stem = low[:i]
	}
	switch {
	case low == lowText || stem == lowText:
		return bonusExact
	case strings.HasPrefix(low, lowText):
		return bonusNamePref
	}
	return 0
}

func boundaryASCII(prev, c byte) bool {
	return (charClass[prev]>>4)&charClass[c] != 0
}

// scoreUnicode 是含非 ASCII 查询或目标时的冷路径打分，单独不内联以免污染 ASCII 热路径栈帧。
//
//go:noinline
func (p *Pattern) scoreUnicode(s string, name int, path bool) (int, bool) {
	if p.wide {
		if m, ok := toNFC(s); ok {
			return p.scoreUnicodeIn(m.s, m.fwd(name), path)
		}
	}
	return p.scoreUnicodeIn(s, name, path)
}

func (p *Pattern) scoreUnicodeIn(s string, name int, path bool) (int, bool) {
	end0 := p.end(s, 0)
	if end0 < 0 {
		return 0, false
	}
	if (name > 0 || path) && name >= 0 && name < len(s) {
		if name == 0 {
			return p.scoreFromEndUnicode(s, 0, end0) + bonusName, true
		}
		if endN := p.end(s, name); endN >= 0 {
			return p.scoreFromEndUnicode(s, name, endN) + bonusName, true
		}
	}
	return p.scoreFromEndUnicode(s, 0, end0), true
}

// matchUnicode 是含非 ASCII 查询或目标时的冷路径匹配（返回命中下标）。
//
//go:noinline
func (p *Pattern) matchUnicode(s string, name int, path bool, dst []int) (int, []int, bool) {
	if p.wide {
		if m, ok := toNFC(s); ok {
			sc, out, ok := p.matchUnicodeIn(m.s, m.fwd(name), path, dst)
			if ok {
				for i, h := range out {
					out[i] = m.back(h)
				}
			}
			return sc, out, ok
		}
	}
	return p.matchUnicodeIn(s, name, path, dst)
}

func (p *Pattern) matchUnicodeIn(s string, name int, path bool, dst []int) (int, []int, bool) {
	end0 := p.end(s, 0)
	if end0 < 0 {
		return 0, nil, false
	}
	from, end, bonus := 0, end0, 0
	if (name > 0 || path) && name >= 0 && name < len(s) {
		if name == 0 {
			bonus = bonusName
		} else if endN := p.end(s, name); endN >= 0 {
			from, end, bonus = name, endN, bonusName
		}
	}
	out := allocHits(dst, len(p.runes))
	return p.matchFromEnd(s, from, end, out) + bonus, out, true
}

// nfcMap 是一个不是 NFC 的字符串换成的 NFC（s），和每一段在两边从哪里开始（换回原来的下标用）。
type nfcMap struct {
	s    string
	segs []nfcSeg
}

// nfcSeg 是 norm.Iter 的一段：在 NFC 里从 out 开始、在原来的里从 in 开始；same 是这段没变（里面的下标一一对应）。
type nfcSeg struct {
	out, in int
	same    bool
}

// toNFC 把 s 换成 NFC；一眼看得出 s 本来就是 NFC（全 ASCII 的、QuickSpan 看完的，几乎都是）时 ok 为假，不分配。
func toNFC(s string) (nfcMap, bool) {
	if isASCII(s) || norm.NFC.QuickSpanString(s) == len(s) {
		return nfcMap{}, false
	}
	var it norm.Iter
	it.InitString(norm.NFC, s)
	b := make([]byte, 0, len(s))
	var segs []nfcSeg
	for !it.Done() {
		in := it.Pos()
		seg := it.Next()
		segs = append(segs, nfcSeg{len(b), in, string(seg) == s[in:it.Pos()]})
		b = append(b, seg...)
	}
	return nfcMap{string(b), segs}, true
}

// back 是 NFC 里的字节下标 k 在原来的里是哪里：变了的那段（e + U+0301 合成的 é）都算在段的开头。
func (m nfcMap) back(k int) int {
	i := max(sort.Search(len(m.segs), func(i int) bool { return m.segs[i].out > k })-1, 0)
	g := m.segs[i]
	if g.same {
		return g.in + k - g.out
	}
	return g.in
}

// fwd 是原来的里的字节下标 k（文件名的开头，/ 之后）在 NFC 里是哪里。
func (m nfcMap) fwd(k int) int {
	if len(m.segs) == 0 || k <= 0 {
		return 0
	}
	i := max(sort.Search(len(m.segs), func(i int) bool { return m.segs[i].in > k })-1, 0)
	g := m.segs[i]
	if i == len(m.segs)-1 && !g.same && k > g.in {
		return len(m.s)
	}
	if g.same {
		return g.out + k - g.in
	}
	return g.out
}

// end 是从 s[from:] 的开头往右，最早在哪里（s 里的字节下标）能把查询匹配完；匹配不上为 -1。
func (p *Pattern) end(s string, from int) int {
	qi := 0
	for i, r := range s[from:] {
		if unicode.ToLower(r) == p.runes[qi] {
			qi++
			if qi == len(p.runes) {
				// 非法字节 range 给的是 U+FFFD（RuneLen 3），实际只占 1 个字节：按真实长度算
				_, n := utf8.DecodeRuneInString(s[from+i:])
				return from + i + n
			}
		}
	}
	return -1
}

func (p *Pattern) match(s string, from int, hits []int) (int, bool) {
	// 从左往右：最早在哪里能把查询匹配完
	end := p.end(s, from)
	if end < 0 {
		return 0, false
	}
	return p.matchFromEnd(s, from, end, hits), true
}

func (p *Pattern) scoreFromEndUnicode(s string, from, end int) int {
	qi := len(p.runes) - 1
	sc := len(p.runes) * scoreHit
	nextH := -1
	for i := end; i > from && qi >= 0; {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		i -= n
		if unicode.ToLower(r) != p.runes[qi] {
			continue
		}
		if nextH >= 0 {
			if nextH == i+n {
				sc += bonusRun
			} else {
				gap := utf8.RuneCountInString(s[i+n : nextH])
				sc -= min(gap*penaltyGap, penaltyGapMax)
			}
		}
		if i == from {
			if qi == 0 {
				sc += bonusFirst
			}
			sc += bonusBoundary
		} else {
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			switch {
			case prev == '/':
				sc += bonusSlash
			case boundary(prev, r):
				sc += bonusBoundary
			}
		}
		nextH = i
		qi--
	}
	return sc + p.scoreTailUnicode(s, from)
}

func (p *Pattern) matchFromEnd(s string, from, end int, hits []int) int {
	// 从结尾往回：最短的一段（让命中尽量挤在一起）
	qi := len(p.runes) - 1
	for i := end; i > from && qi >= 0; {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		i -= n
		if unicode.ToLower(r) == p.runes[qi] {
			hits[qi] = i
			qi--
		}
	}
	return p.score(s, from, hits)
}

// score 给一组命中打分。
func (p *Pattern) score(s string, from int, hits []int) int {
	sc := 0
	prevEnd := -1
	for k, h := range hits {
		r, n := utf8.DecodeRuneInString(s[h:])
		sc += scoreHit
		switch {
		case h == prevEnd:
			sc += bonusRun
		case prevEnd >= 0:
			gap := utf8.RuneCountInString(s[prevEnd:h])
			sc -= min(gap*penaltyGap, penaltyGapMax)
		}
		if h == from {
			if k == 0 {
				sc += bonusFirst
			}
			sc += bonusBoundary
		} else {
			prev, _ := utf8.DecodeLastRuneInString(s[:h])
			switch {
			case prev == '/':
				sc += bonusSlash
			case boundary(prev, r):
				sc += bonusBoundary
			}
		}
		prevEnd = h + n
	}
	return sc + p.scoreTailUnicode(s, from)
}

func (p *Pattern) scoreTailUnicode(s string, from int) int {
	name := s[from:]
	if i := strings.LastIndexByte(s, '/'); i >= from {
		name = s[i+1:]
	}
	var sc int
	if !p.wide && isASCII(name) {
		sc = scoreNameASCII(name, p.text)
	} else {
		sc = scoreNameUnicode(name, p.text)
	}
	return sc - len(s)/penaltyLengthD*penaltyLength
}

// boundary 是 r 在 prev 之后算不算一个词的开头。
func boundary(prev, r rune) bool {
	switch {
	case prev == '_' || prev == '-' || prev == '.' || prev == ' ' || prev == '\\' || prev == ':':
		return true
	case unicode.IsLower(prev) && unicode.IsUpper(r):
		return true
	case unicode.IsLetter(prev) != unicode.IsLetter(r) && (unicode.IsDigit(prev) || unicode.IsDigit(r)):
		return true
	case prev < utf8.RuneSelf && r >= utf8.RuneSelf, prev >= utf8.RuneSelf && r < utf8.RuneSelf:
		return true // ASCII 和中文的交界
	}
	return false
}
