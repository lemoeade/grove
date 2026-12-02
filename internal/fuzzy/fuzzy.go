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

// Empty 是查询里没有字。
func (p Pattern) Empty() bool { return len(p.runes) == 0 }

// Match 在 s 里找查询；ok 时 hits 是命中的每个字在 s 里的字节下标（升序），score 越大越好
// （分数一样时调用方让短的靠前）。
// name 是 s 里"名字"开始的字节下标（文件名在路径里的位置；命令就是 0）：全部命中在名字里加分。
func (p Pattern) Match(s string, name int) (score int, hits []int, ok bool) {
	return p.matchHits(s, name, false)
}

// MatchPath 和 Match 一样，给仓库里的相对路径用（文件树的筛选）：name 为 0 是仓库根下的文件，整个 s 就是文件名，
// 也算全部命中在文件名里（Match 把 0 当成没有名字）。
func (p Pattern) MatchPath(s string, name int) (score int, hits []int, ok bool) {
	return p.matchHits(s, name, true)
}

// ScorePath 和 MatchPath 一样，只要分、不要命中的字：不分配，筛选几万个文件时先用它打分，留下的再 MatchPath。
func (p Pattern) ScorePath(s string, name int) (score int, ok bool) {
	if len(p.runes) == 0 {
		return 0, true
	}
	var buf [maxQuery]int
	return p.find(s, name, true, buf[:len(p.runes)])
}

func (p Pattern) matchHits(s string, name int, path bool) (int, []int, bool) {
	if len(p.runes) == 0 {
		return 0, nil, true
	}
	hits := make([]int, len(p.runes))
	sc, ok := p.find(s, name, path, hits)
	if !ok {
		return 0, nil, false
	}
	return sc, hits, true
}

// find 是 Match / MatchPath 的匹配，命中的字记进 hits（长度是查询的字数）。path 为真时 name 为 0 也算有名字（整个 s）。
// 查询里有非 ASCII 的字、s 又不是 NFC 时，在 s 的 NFC 上找，命中的位置换回 s 里的。
func (p Pattern) find(s string, name int, path bool, hits []int) (int, bool) {
	if p.wide {
		if m, ok := toNFC(s); ok {
			sc, ok := p.findIn(m.s, m.fwd(name), path, hits)
			if ok {
				for i, h := range hits {
					hits[i] = m.back(h)
				}
			}
			return sc, ok
		}
	}
	return p.findIn(s, name, path, hits)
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

// findIn 是 find 在已经和查询一样是 NFC（或者查询全是 ASCII）的 s 上找。
func (p Pattern) findIn(s string, name int, path bool, hits []int) (int, bool) {
	// 整个 s 都匹配不上的（大多数）只从左往右扫一遍；匹配得上的先试只在名字里匹配，不行再在整个 s 里
	if p.end(s, 0) < 0 {
		return 0, false
	}
	if (name > 0 || path) && name < len(s) {
		if sc, ok := p.match(s, name, hits); ok {
			return sc + bonusName, true
		}
		if name == 0 {
			return 0, false
		}
	}
	return p.match(s, 0, hits)
}

// end 是从 s[from:] 的开头往右，最早在哪里（s 里的字节下标）能把查询匹配完；匹配不上为 -1。
func (p Pattern) end(s string, from int) int {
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

func (p Pattern) match(s string, from int, hits []int) (int, bool) {
	// 从左往右：最早在哪里能把查询匹配完
	end := p.end(s, from)
	if end < 0 {
		return 0, false
	}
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
	return p.score(s, from, hits), true
}

// score 给一组命中打分。
func (p Pattern) score(s string, from int, hits []int) int {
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
	name := s[from:]
	if i := strings.LastIndexByte(s, '/'); i >= from {
		name = s[i+1:]
	}
	low := strings.ToLower(name)
	stem := low
	if i := strings.LastIndexByte(low, '.'); i > 0 {
		stem = low[:i]
	}
	switch {
	case low == p.text || stem == p.text:
		sc += bonusExact
	case strings.HasPrefix(low, p.text):
		sc += bonusNamePref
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
