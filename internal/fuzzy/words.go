package fuzzy

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// 这个文件是比 Match 严的一种找法：快速打开里命令、仓库和文件混着列，名字里零零散散凑得齐几个字的不算，要按词对得上。

// Words 的分：每个词 wordHit，多拆一截扣 wordSplit，命中在 s 开头、正好到一个词的结尾各加一点；整个名字就是查询的再加 WordsExact。
const (
	wordHit    = 10
	wordSplit  = 3
	wordStart  = 4
	wordWhole  = 3
	WordsExact = 100
)

// Words 按词在 s 里找 q：q 按空格分开的每个词都要找到，先后不管。一个词可以拆成几截（"stall" 是 Stage All），每一截从一个词首开始、
// 里面的字连着，拆得太碎的不算（shattered）；中文每个字都算词首。hits 是命中的字的字节下标（升序、不重复），score 越大越好。
// q 比 maxQuery 个字还长时（往框里粘了一大段）一律对不上，不白拆它。
func Words(q, s string) (score int, hits []int, ok bool) {
	if len(q) > maxQuery*utf8.UTFMax {
		return 0, nil, false
	}
	if m, changed := toNFC(s); changed { // macOS 上的名字常是拆开存的（e + U+0301），键盘打出来的是合着的
		score, hits, ok = Words(q, m.s)
		for i, h := range hits {
			hits[i] = m.back(h)
		}
		return score, hits, ok
	}
	words := strings.Fields(strings.ToLower(norm.NFC.String(q))) // 名字后面的省略号、括号里的说明不算名字的一部分（bare）
	if len(words) == 0 {
		return 0, nil, false
	}
	t := splitRunes(s)
	for _, w := range words {
		sc, at, ok := t.word([]rune(w))
		if !ok {
			return 0, nil, false
		}
		score += sc
		hits = append(hits, at...)
	}
	slices.Sort(hits)
	hits = slices.Compact(hits)
	if strings.EqualFold(strings.Join(words, " "), bare(s)) {
		score += WordsExact
	}
	return score, hits, true
}

// bare 是名字去掉末尾的省略号和括号里的说明："Fetch (--prune)" 是 "Fetch"，"重命名符号…" 是 "重命名符号"。
func bare(s string) string {
	s = strings.TrimSuffix(s, "…")
	if i := strings.IndexFunc(s, func(r rune) bool { return r == '(' || r == '（' }); i > 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// shattered 报 n 个字拆成 pieces 截是不是太碎，更像碰巧凑齐的：最多一半，短的可以两截（"gc" 是 Git Commit）。
func shattered(pieces, n int) bool { return pieces > max(2, n/2) }

// wordText 是拆成字的目标：小写的字、每个字的字节下标、是不是词首。
type wordText struct {
	rs    []rune
	at    []int
	start []bool
}

func splitRunes(s string) wordText {
	var t wordText
	prev := rune(0)
	for i, r := range s {
		t.rs, t.at = append(t.rs, unicode.ToLower(r)), append(t.at, i)
		t.start = append(t.start, i == 0 || opensWord(prev, r))
		prev = r
	}
	return t
}

// opensWord 是 r 在 prev 之后算不算词首：boundary 说的那些，加上括号、引号这些标点之后的字，和每个中文字。
func opensWord(prev, r rune) bool {
	if unicode.IsSpace(r) {
		return false
	}
	return r >= utf8.RuneSelf && unicode.IsLetter(r) && !unicode.IsUpper(r) && !unicode.IsLower(r) ||
		boundary(prev, r) || !unicode.IsLetter(prev) && !unicode.IsDigit(prev)
}

// word 找一个词 w：截数最少的一种，一样少时靠前的。
func (t wordText) word(w []rune) (score int, hits []int, ok bool) {
	n, m := len(w), len(t.rs)
	if n > m {
		return 0, nil, false
	}
	const none = 1 << 20
	// best[i][j] 是 w[i:] 从 s 的第 j 个字起（含）最少拆成几截
	best := make([][]int, n+1)
	for i := range best {
		best[i] = make([]int, m+1)
		for j := range best[i] {
			if i < n {
				best[i][j] = none
			}
		}
	}
	run := func(i, j int) (l int) { // w[i:] 和 s[j:] 开头一样的有几个字
		for i+l < n && j+l < m && w[i+l] == t.rs[j+l] {
			l++
		}
		return l
	}
	piece := func(i, j int) (l, cost int) { // 从 j 起一截，留几个字最省
		cost = none
		if !t.start[j] {
			return 0, cost
		}
		for k := run(i, j); k > 0; k-- {
			if c := 1 + best[i+k][j+k]; c < cost {
				l, cost = k, c
			}
		}
		return l, cost
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			_, c := piece(i, j)
			best[i][j] = min(best[i][j+1], c)
		}
	}
	cuts := best[0][0]
	if cuts > n || shattered(cuts, n) {
		return 0, nil, false
	}
	last := 0
	for i, j := 0, 0; i < n; {
		l, c := piece(i, j)
		if c != best[i][j] {
			j++
			continue
		}
		for k := range l {
			hits = append(hits, t.at[j+k])
		}
		i, j = i+l, j+l
		last = j
	}
	score = wordHit - wordSplit*(cuts-1)
	if hits[0] == 0 {
		score += wordStart
	}
	if last == m || t.start[last] || !unicode.IsLetter(t.rs[last]) && !unicode.IsDigit(t.rs[last]) {
		score += wordWhole
	}
	return score, hits, true
}

// Tight 报 Match 在 s 里的命中 hits 是不是成截的：除了第一截，每一截都从词首开始（第一截可以从半个词起，"til" 是 util），又没拆得太碎。
func Tight(s string, hits []int) bool {
	pieces := 1
	for k := 1; k < len(hits); k++ {
		h := hits[k]
		prev, _ := utf8.DecodeLastRuneInString(s[:h])
		r, _ := utf8.DecodeRuneInString(s[h:])
		_, n := utf8.DecodeRuneInString(s[hits[k-1]:])
		end := hits[k-1] + n
		for end < h { // 拆开存的 é：后面的 U+0301 算在这个字里
			mark, n := utf8.DecodeRuneInString(s[end:])
			if !unicode.Is(unicode.Mn, mark) {
				break
			}
			end += n
		}
		if end == h {
			continue
		}
		if pieces++; !opensWord(prev, r) {
			return false
		}
	}
	return !shattered(pieces, len(hits))
}
