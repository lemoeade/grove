// Package fuzzy 是快速打开和命令面板用的模糊匹配：查询里的字按顺序出现在目标里就算匹配（不分大小写，
// 空格忽略），再按"连着命中、命中在词首、命中在文件名里、越短越靠前"打分。
//
// 每个目标只扫两遍（先从左往右找到最早能匹配完的位置，再从那里往回找最短的一段），
// 一万多个文件每敲一个字也只要几毫秒。
package fuzzy

import (
	"slices"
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
	return p.MatchInto(s, name, nil)
}

// MatchInto 和 Match 一样，命中的下标放进 dst 的底层数组（容量够时不分配）。
func (p Pattern) MatchInto(s string, name int, dst []int) (score int, hits []int, ok bool) {
	return p.match(s, name, name > 0, dst)
}

// MatchPath 和 Match 一样，给仓库里的相对路径用（文件树的筛选）：name 为 0 是仓库根下的文件，整个 s 就是文件名，
// 也算全部命中在文件名里（Match 把 0 当成没有名字）。
func (p Pattern) MatchPath(s string, name int) (score int, hits []int, ok bool) {
	return p.match(s, name, true, nil)
}

// Score 和 Match 一样，只要分、不要命中的字：不分配。
func (p Pattern) Score(s string, name int) (score int, ok bool) {
	return p.find(s, name, name > 0, nil)
}

// ScorePath 和 MatchPath 一样，只要分、不要命中的字：不分配，筛选几万个文件时先用它打分，留下的再 MatchPath。
func (p Pattern) ScorePath(s string, name int) (score int, ok bool) {
	return p.find(s, name, true, nil)
}

// ScorePathBytes 和 ScorePath 一样，给在缓冲里拼出来的路径用（快速打开的"仓库/路径"），省得每个文件拼一个字符串。
func (p Pattern) ScorePathBytes(s []byte, name int) (score int, ok bool) {
	return p.ScorePath(unsafe.String(unsafe.SliceData(s), len(s)), name)
}

// match 先只打分：大多数目标匹配不上，匹配得上的才要放命中的地方。
func (p Pattern) match(s string, name int, named bool, dst []int) (int, []int, bool) {
	sc, ok := p.find(s, name, named, nil)
	if !ok || p.Empty() {
		return sc, nil, ok
	}
	hits := slices.Grow(dst[:0], len(p.runes))[:len(p.runes)]
	p.find(s, name, named, hits)
	return sc, hits, true
}

// find 匹配一遍并打分，hits 不是 nil 时（长度是查询的字数）记下命中的位置。named 是 s[name:] 算名字：
// 能只在名字里匹配完就只在名字里匹配，另外加分。
func (p Pattern) find(s string, name int, named bool, hits []int) (int, bool) {
	if p.Empty() {
		return 0, true
	}
	named = named && name >= 0 && name < len(s)
	if !p.wide {
		return p.findASCII(s, name, named, hits)
	}
	m, ok := toNFC(s)
	if !ok {
		return p.findRunes(s, name, named, hits)
	}
	sc, ok := p.findRunes(m.s, m.fwd(name), named, hits)
	if ok {
		for i, h := range hits {
			hits[i] = m.back(h)
		}
	}
	return sc, ok
}

// findASCII 是查询全是 ASCII 时的 find（几乎都是）：一个字节一个字节地比，不解码。每敲一个字所有文件都要过一遍，
// 十万个文件几毫秒。
func (p Pattern) findASCII(s string, name int, named bool, hits []int) (int, bool) {
	first, end := scan(s, p.text)
	if end < 0 {
		return 0, false
	}
	from, sc := 0, len(p.text)*scoreHit
	if named && first < name { // 从头找到的有在名字前面的：只在名字里再找一次
		if _, e := scan(s[name:], p.text); e >= 0 {
			first, end = name, name+e
		}
	}
	if named && first >= name {
		from = name
		sc += bonusName
	}
	// 从结尾往回：最短的一段（让命中尽量挤在一起）
	next := end
	for i, q := end-1, len(p.text)-1; q >= 0; i-- {
		if lowerASCII[s[i]] != p.text[q] {
			continue
		}
		if hits != nil {
			hits[q] = i
		}
		if next < end {
			sc += gapBonus(s[i+1 : next])
		}
		if i == from {
			sc += startBonus(q)
		} else {
			sc += boundaryBonus(rune(s[i-1]), rune(s[i])) // 前一个字不是 ASCII 时拿到的是它的最后一个字节，一样算交界
		}
		next = i
		q--
	}
	return sc + p.tail(s, from), true
}

// lowerASCII 是每个字节的小写，非 ASCII 的是它自己。
var lowerASCII = func() (t [256]byte) {
	for i := range t {
		t[i] = byte(i)
		if 'A' <= i && i <= 'Z' {
			t[i] += 'a' - 'A'
		}
	}
	return t
}()

// scan 从 s 的开头往右找 ASCII 的小写查询 q：first 是第一个字命中在哪里，end 是最早在哪里能匹配完（匹配不上为 -1）。
func scan(s, q string) (first, end int) {
	qi, want := 0, q[0]
	for i := 0; i < len(s); i++ {
		if lowerASCII[s[i]] != want {
			continue
		}
		if qi == 0 {
			first = i
		}
		if qi++; qi == len(q) {
			return first, i + 1
		}
		want = q[qi]
	}
	return 0, -1
}

// findRunes 是查询里有非 ASCII 的字时的 find：一个字一个字地比，s 已经是 NFC。
func (p Pattern) findRunes(s string, name int, named bool, hits []int) (int, bool) {
	from, end, sc := 0, p.scanRunes(s), len(p.runes)*scoreHit
	if end < 0 {
		return 0, false
	}
	if named {
		if e := p.scanRunes(s[name:]); e >= 0 {
			from, end = name, name+e
			sc += bonusName
		}
	}
	next := end
	for i, q := end, len(p.runes)-1; q >= 0; {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		i -= n
		if unicode.ToLower(r) != p.runes[q] {
			continue
		}
		if hits != nil {
			hits[q] = i
		}
		if next < end {
			sc += gapBonus(s[i+n : next])
		}
		if i == from {
			sc += startBonus(q)
		} else {
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			sc += boundaryBonus(prev, r)
		}
		next = i
		q--
	}
	return sc + p.tail(s, from), true
}

// scanRunes 是从 s 的开头往右，最早在哪里（字节下标）能把查询匹配完；匹配不上为 -1。
func (p Pattern) scanRunes(s string) int {
	qi := 0
	for i, r := range s {
		if unicode.ToLower(r) != p.runes[qi] {
			continue
		}
		if qi++; qi == len(p.runes) {
			// 非法字节 range 给的是 U+FFFD（RuneLen 3），实际只占 1 个字节：按真实长度算
			_, n := utf8.DecodeRuneInString(s[i:])
			return i + n
		}
	}
	return -1
}

// startBonus 是查询的第 q 个字命中在目标开头加的分。
func startBonus(q int) int {
	if q == 0 {
		return bonusFirst + bonusBoundary
	}
	return bonusBoundary
}

// boundaryBonus 是命中的字 r 前面是 prev 时加的分。
func boundaryBonus(prev, r rune) int {
	switch {
	case prev == '/':
		return bonusSlash
	case boundary(prev, r):
		return bonusBoundary
	}
	return 0
}

// gapBonus 是两个命中之间隔着 gap 的分：紧挨着加分，隔得越远扣得越多。
func gapBonus(gap string) int {
	if gap == "" {
		return bonusRun
	}
	return -min(utf8.RuneCountInString(gap)*penaltyGap, penaltyGapMax)
}

// tail 是命中以外的分：文件名（s[from:] 里最后一个 / 之后）就是查询、或以它开头时加分，目标越长扣得越多。
func (p Pattern) tail(s string, from int) int {
	return p.nameBonus(s[max(from, strings.LastIndexByte(s, '/')+1):]) - len(s)/penaltyLengthD*penaltyLength
}

// nameBonus 是文件名 name 就是查询（去不去扩展名都行）、或以它开头加的分。
func (p Pattern) nameBonus(name string) int {
	if p.wide {
		name = strings.ToLower(name)
	}
	if len(name) < len(p.text) {
		return 0
	}
	for i := range len(p.text) {
		if lowerASCII[name[i]] != p.text[i] {
			return 0
		}
	}
	if ext := name[len(p.text):]; ext == "" || strings.LastIndexByte(ext, '.') == 0 {
		return bonusExact
	}
	return bonusNamePref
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
