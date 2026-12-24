// Package linediff 是按行比两份文字的模型：两边按行对齐、改了的行里改了哪几个字、没改的长段折起来、排成统一的
// 一栏、一处处改动。不碰界面、不认缓冲区，ged 画 Diff、docs 的 Diff 模型（没画的时候数改动、行级暂存）都用它。
package linediff

import (
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RowKind 是并排 Diff 里一行的种类。
type RowKind uint8

const (
	Same    RowKind = iota // 两边一样
	Changed                // 两边都有、内容不同（一处改动里对着放的两行，见 PairRows）
	Deleted                // 只有旧的一边有，新的一边留空
	Added                  // 只有新的一边有，旧的一边留空
	Fold                   // 折起来的一段没改的行
)

// Row 是并排 Diff 的一行。Old / New 是两边的行号（从 0 起），那一边没有时是 -1；
// Fold 行的 Old / New 是折起来的第一行，N 是折了几行。
type Row struct {
	Kind     RowKind
	Old, New int
	N        int
}

// Span 是一行里的一段字节 [Start, End)。
type Span struct{ Start, End int }

const (
	// diffMax 是按行 Myers 最多算到多少处不同；再多（几乎整个都换了）就把中间整段当成一处删加。
	diffMax = 1000
	// wordDiffMax 是行内按词比最多算到多少处不同：压缩过的长行几乎都换了时不值得细比。
	wordDiffMax = 256
)

// Align 把两边的行对齐成并排的行：一样的一行对一行；一处改动里像的两行配成对（Changed），多出来的行对面留空
// （Deleted / Added），见 PairRows。
func Align(old, new []string) []Row { return AlignTrim(old, new, false) }

// AlignTrim 和 Align 一样，trim 时比的是去掉行首行尾空白的行（VS Code 的“忽略行首行尾空白”）：只改了缩进、
// 行尾空格的行算没改。这样的行两边的字还是各自的（画的时候各画各的）。
func AlignTrim(old, new []string, trim bool) []Row {
	da, db := changedLines(old, new, trim)
	return appendRows(make([]Row, 0, max(len(old), len(new))), da, db, func(rows []Row, i, ti, j, tj int) []Row {
		return appendPairs(rows, i, j, old[i:ti], new[j:tj])
	})
}

// changedLines 标出两边改了的行。头尾一样的行不编号，从中间比起：几万行里只改一处时，编号是最费时间的。
func changedLines(old, new []string, trim bool) (da, db []bool) {
	da, db = make([]bool, len(old)), make([]bool, len(new))
	if emptySide(da, db, old, new) {
		return da, db
	}
	pre, endA, endB := 0, len(old), len(new)
	for pre < endA && pre < endB && sameLine(old[pre], new[pre], trim) {
		pre++
	}
	for endA > pre && endB > pre && sameLine(old[endA-1], new[endB-1], trim) {
		endA, endB = endA-1, endB-1
	}
	a, b, n := intern(old[pre:endA], new[pre:endB], trim)
	d := differ{a: a, b: b, da: da[pre:endA], db: db[pre:endB], recs: make([]record, n)}
	d.histogram(0, len(a), 0, len(b), 0)
	compact(da, db, old, trim)
	compact(db, da, new, trim)
	return da, db
}

// emptySide 在有一边整个是空的（只有一行空的：新文件、删掉的文件、清空了的）时标好 da、db，返回 true：另一边全是加的、删的，
// 里面的空行不拿来和它配；以换行结尾的最后还有一行空的，那一行两边都有。
func emptySide(da, db []bool, old, new []string) bool {
	empty := func(lines []string) bool { return len(lines) == 1 && lines[0] == "" }
	if !empty(old) && !empty(new) {
		return false
	}
	for i := range da {
		da[i] = true
	}
	for i := range db {
		db[i] = true
	}
	if i, j := len(old)-1, len(new)-1; i >= 0 && j >= 0 && old[i] == new[j] {
		da[i], db[j] = false, false
	}
	return true
}

// sameLine 是两行一样；trim 时不看行首行尾的空白。
func sameLine(a, b string, trim bool) bool {
	return a == b || trim && strings.TrimSpace(a) == strings.TrimSpace(b)
}

// appendRows 把标好的两边（da、db 是改了的行）排成并排的行，接在 rows 后面；一处改动（旧的第 i 到 ti 行、新的第 j 到 tj 行）
// 怎么对着放由 pair 接上。
func appendRows(rows []Row, da, db []bool, pair func(rows []Row, i, ti, j, tj int) []Row) []Row {
	i, j := 0, 0
	for i < len(da) || j < len(db) {
		if i < len(da) && j < len(db) && !da[i] && !db[j] {
			rows = append(rows, Row{Kind: Same, Old: i, New: j})
			i, j = i+1, j+1
			continue
		}
		ti, tj := i, j
		for ti < len(da) && da[ti] {
			ti++
		}
		for tj < len(db) && db[tj] {
			tj++
		}
		rows = pair(rows, i, ti, j, tj)
		i, j = ti, tj
	}
	return rows
}

// DiffHunks 是两边的一处处改动。不排成行，Row0、Row1 是 0。
func DiffHunks(old, new []string, trim bool) (out []Hunk) {
	da, db := changedLines(old, new, trim)
	for i, j := 0, 0; i < len(da) || j < len(db); {
		if i < len(da) && j < len(db) && !da[i] && !db[j] {
			i, j = i+1, j+1
			continue
		}
		h := Hunk{OldStart: i, NewStart: j}
		for i < len(da) && da[i] {
			i++
		}
		for j < len(db) && db[j] {
			j++
		}
		h.OldEnd, h.NewEnd = i, j
		out = append(out, h)
	}
	return out
}

// Reveal 是一段折叠展开了多少（VS Code 折叠条上的“往下 / 往上再露 20 行”）：Top 是接着上面那处改动往下露几行，
// Bottom 是接着下面那处改动往上露几行，All 整段展开。
type Reveal struct {
	Top, Bottom int
	All         bool
}

// FoldInfo 是一个 Fold 行的来历：key 是那段没改的行在旧的一边的第一行（open 按它记），up / down 是上面、下面挨着改动
// （开头那段只能往上露、结尾那段只能往下露）。
type FoldInfo struct {
	Key      int
	Up, Down bool
}

// FoldMin 是至少藏几行才折：折叠条自己占一行，为两三行打断一次不值。
const FoldMin = 4

// FoldRows 把长段没改的行折成一行 Fold：改动前后各留 context 行，开头、结尾那段只在挨着改动的一头留，open 里的段
// （按那段没改的行在旧的一边的第一行算）照它展开。没有改动时不折；藏的不到 FoldMin 行的也不折。infos 按 Fold 行的 Old
// （折起来的第一行，唯一）记来历。一段都没折时返回的就是 rows 本身。
func FoldRows(rows []Row, context int, open map[int]Reveal) (out []Row, infos map[int]FoldInfo) {
	context = max(context, 0)
	for i := 0; i < len(rows); {
		e, lo, hi := stretch(rows, i, context, open)
		out = append(out, rows[i:lo]...)
		if lo < hi {
			out = append(out, Row{Kind: Fold, Old: rows[lo].Old, New: rows[lo].New, N: hi - lo})
			if infos == nil {
				infos = map[int]FoldInfo{}
			}
			infos[rows[lo].Old] = FoldInfo{Key: rows[i].Old, Up: i > 0, Down: e < len(rows)}
		}
		out = append(out, rows[hi:e]...)
		i = e
	}
	if infos == nil {
		return rows, nil
	}
	return out, infos
}

// stretch 是从第 i 行起连着的一段 [i, e)：都是没改的，或者都是改了的。没改的那段要折时折 [lo, hi)，不折时 lo == hi。
// 整篇都没改时不折。
func stretch(rows []Row, i, context int, open map[int]Reveal) (e, lo, hi int) {
	same := rows[i].Kind == Same
	e = i + 1
	for e < len(rows) && (rows[e].Kind == Same) == same {
		e++
	}
	if !same || i == 0 && e == len(rows) {
		return e, e, e
	}
	rv := open[rows[i].Old]
	lo, hi = i+max(rv.Top, 0), e-max(rv.Bottom, 0)
	if i > 0 {
		lo += context
	}
	if e < len(rows) {
		hi -= context
	}
	if hi-lo < FoldMin || rv.All {
		return e, e, e
	}
	return e, lo, hi
}

// Words 是改了的一对行里两边各自改了的字（按词比：字母数字下划线连成一个词，空白连成一段，别的一个字符一个），
// 挨着的、只隔着一点碎字的（joinChanges）合成一段。两行几乎全不一样时（一样的不到两成）一段都没有：整行的底色已经说了，
// 再标深反倒比只改了几个字的行还显眼。
func Words(old, new string) (o, n []Span) {
	ta, tb := Tokens(old), Tokens(new)
	a, b, _ := intern(tokenTexts(old, ta), tokenTexts(new, tb), false)
	pairs := wordMatches(old, ta, a, b)
	same := 0
	for _, p := range pairs {
		same += ta[p[0]].End - ta[p[0]].Start
	}
	if len(old)+len(new) > 0 && same*2*5 < len(old)+len(new) {
		return nil, nil
	}
	var cs []wordChange
	i, j := 0, 0
	for _, p := range append(pairs, [2]int{len(ta), len(tb)}) {
		if p[0] > i || p[1] > j {
			cs = append(cs, wordChange{i, p[0], j, p[1]})
		}
		i, j = p[0]+1, p[1]+1
	}
	for _, c := range joinChanges(old, ta, tb, cs) {
		o, n = addSpan(o, ta, c.o0, c.o1), addSpan(n, tb, c.n0, c.n1)
	}
	return o, n
}

// tokenTexts 是 s 里每个词的字。
func tokenTexts(s string, ts []Span) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = s[t.Start:t.End]
	}
	return out
}

// wordChange 是一处词级改动：旧的 [o0, o1) 这几个词换成了新的 [n0, n1)。
type wordChange struct{ o0, o1, n0, n1 int }

// joinChanges 把中间只隔着一点一样的字的两处改动并成一处，照 VS Code（heuristicSequenceOptimizations.ts）：隔着不到三个字符
// 总是并（碰巧一样的“-”“=”、一两个汉字，不并就是一块块碎的）；两头都改得很长时，隔着二十个字符以内也并。
func joinChanges(old string, ta, tb []Span, cs []wordChange) []wordChange {
	if len(cs) < 2 {
		return cs
	}
	size := func(ts []Span, from, to int) float64 {
		if from >= to {
			return 0
		}
		return math.Pow(min(float64(ts[to-1].End-ts[from].Start), joinCap), 1.5)
	}
	long := func(c wordChange) float64 { return math.Pow(size(ta, c.o0, c.o1)+size(tb, c.n0, c.n1), 1.5) }
	out := cs[:1]
	for _, c := range cs[1:] {
		last := &out[len(out)-1]
		gap := old[ta[last.o1].Start:ta[c.o0-1].End]
		if utf8.RuneCountInString(gap) <= 2 ||
			utf8.RuneCountInString(strings.TrimSpace(gap)) <= 20 && long(*last)+long(c) > 1.3*math.Pow(joinCap, 2.25) {
			last.o1, last.n1 = c.o1, c.n1
			continue
		}
		out = append(out, c)
	}
	return out
}

// joinCap 是 joinChanges 里一处改动最多算多长（VS Code 的 2 * 40 + 50）。
const joinCap = 130

func addSpan(dst, ts []Span, from, to int) []Span {
	if from >= to {
		return dst
	}
	s := Span{ts[from].Start, ts[to-1].End}
	if k := len(dst) - 1; k >= 0 && dst[k].End == s.Start {
		dst[k].End = s.End
		return dst
	}
	return append(dst, s)
}

// CharEnd 是 s 从 at 起的那个字到哪：看得见的一个字算一个，后面的组合记号、变体选择符、肤色、零宽连接符接着的 emoji、
// 旗帜的另一半都是它的。CharStart 是在 end 结束的那个字从哪起。
func CharEnd(s string, at int) int {
	r, w := utf8.DecodeRuneInString(s[at:])
	at += w
	flag := regional(r)
	for at < len(s) && s[at] >= utf8.RuneSelf {
		next, w := utf8.DecodeRuneInString(s[at:])
		if !extends(next) && r != joiner && !(flag && regional(next)) {
			break
		}
		r, flag = next, false
		at += w
	}
	return at
}

func CharStart(s string, end int) int {
	for end > 0 {
		r, w := utf8.DecodeLastRuneInString(s[:end])
		end -= w
		if r < utf8.RuneSelf {
			break
		}
		before := s[:end]
		if extends(r) || strings.HasSuffix(before, string(joiner)) {
			continue
		}
		if regional(r) { // 两个一组，从这一串的头上数：前面剩单数个时它是后一半
			n := len(before) - len(strings.TrimRightFunc(before, regional))
			if n/w%2 == 1 {
				end -= w
			}
		}
		break
	}
	return end
}

// joiner 是零宽连接符：把前后两个 emoji 接成一个字。
const joiner = '\u200d'

// extends 是 r 和它前面的字合成一个字：组合记号（变体选择符也是）、零宽连接符和不连字符、肤色、旗帜的标签。
func extends(r rune) bool {
	return unicode.IsMark(r) || r == joiner || r == '\u200c' || r >= 0x1F3FB && r <= 0x1F3FF || r >= 0xE0020 && r <= 0xE007F
}

// regional 是拼旗帜的字母，两个一面旗。
func regional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// Class 是 s 从 at 起的那个字归哪类：连着的字母、数字、下划线（1）是一个词，连着的空白（2）是一个词，
// 标点和中日韩的字（0）一个字一个词。
func Class(s string, at int) int {
	r, _ := utf8.DecodeRuneInString(s[at:])
	switch {
	case r == '_' || unicode.IsLetter(r) && r < 0x2E80 || unicode.IsDigit(r):
		return 1
	case unicode.IsSpace(r):
		return 2
	}
	return 0
}

// Tokens 把一行切成词（见 Class）。
func Tokens(s string) []Span {
	var out []Span
	start, class := 0, 0
	for i := 0; i < len(s); i = CharEnd(s, i) {
		c := Class(s, i)
		if i > 0 && (c == 0 || c != class) {
			out = append(out, Span{start, i})
			start = i
		}
		class = c
	}
	if start < len(s) {
		out = append(out, Span{start, len(s)})
	}
	return out
}

// intern 把两边的字符串换成编号（一样的一个数，从 0 起），trim 时先去掉首尾空白（含行尾的 \r）；n 是有几个不同的。
func intern(a, b []string, trim bool) (ia, ib []int32, n int) {
	ids := make(map[string]int32, len(a))
	conv := func(ss []string) []int32 {
		out := make([]int32, len(ss))
		for i, s := range ss {
			out[i] = idOf(ids, s, trim)
		}
		return out
	}
	ia, ib = conv(a), conv(b)
	return ia, ib, len(ids)
}

// idOf 是 s 的编号，没见过就编下一个。
func idOf(ids map[string]int32, s string, trim bool) int32 {
	if trim {
		s = strings.TrimSpace(s)
	}
	id, ok := ids[s]
	if !ok {
		id = int32(len(ids))
		ids[s] = id
	}
	return id
}

// sameEnds 是 a、b 开头、结尾各有几个一样（两段不重叠）。
func sameEnds(a, b []int32) (pre, suf int) {
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	return pre, suf
}

// withEnds 把去掉头尾以后配上的位置 mid 连上头尾：开头 pre 个、从 endA、endB 起的 suf 个。
func withEnds(mid [][2]int, pre, suf, endA, endB int) [][2]int {
	out := make([][2]int, 0, pre+len(mid)+suf)
	for i := range pre {
		out = append(out, [2]int{i, i})
	}
	for _, p := range mid {
		out = append(out, [2]int{p[0] + pre, p[1] + pre})
	}
	for k := range suf {
		out = append(out, [2]int{endA + k, endB + k})
	}
	return out
}

// Myers 是 a、b 的最长公共子序列里配上的下标对（按顺序）；编辑距离超过 diffMax 时 ok 为假。
func Myers(a, b []string) ([][2]int, bool) {
	ia, ib, _ := intern(a, b, false)
	return myers(ia, ib, diffMax)
}

// myers 是 a、b 的最长公共子序列（Myers 的 O(ND)），配上的位置按顺序；超过 maxD 步 ok 为假。
func myers(a, b []int32, maxD int) (pairs [][2]int, ok bool) {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return nil, n+m <= maxD
	}
	limit := min(n+m, maxD)
	off := limit + 1
	v := make([]int32, 2*limit+2)
	var trace [][]int32 // trace[d] 是走第 d 步之前 k 在 [-d, d] 上的 v；走满 1000 步是 4 MB
	for d := 0; d <= limit; d++ {
		trace = append(trace, slices.Clone(v[off-d:off+d+1]))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				x = int(v[off+k+1])
			} else {
				x = int(v[off+k-1]) + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[off+k] = int32(x)
			if x >= n && y >= m {
				return backtrack(trace, n, m), true
			}
		}
	}
	return nil, false
}

// backtrack 从两边的末尾 (x, y) 沿 trace 走回开头，收下走过的斜线（配上的位置）。
func backtrack(trace [][]int32, x, y int) [][2]int {
	var out [][2]int
	for d := len(trace) - 1; d > 0; d-- {
		v := trace[d] // 下标 k+d
		k := x - y
		pk := k - 1
		if k == -d || k != d && v[k-1+d] < v[k+1+d] {
			pk = k + 1
		}
		px := int(v[pk+d])
		py := px - pk
		for x > px && y > py {
			x, y = x-1, y-1
			out = append(out, [2]int{x, y})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		x, y = x-1, y-1
		out = append(out, [2]int{x, y})
	}
	slices.Reverse(out)
	return out
}

// Hunk 是一处改动：对齐后的行里连着的不是 Same 的那几行，Row0、Row1 是它们在 Align 结果里的 [Row0, Row1)。
// OldStart / OldEnd、NewStart / NewEnd 是两边的行 [Start, End)（从 0 起，和 text.DiffHunk 一样）；
// 一边没有行时 Start = End，是插在那一边的哪一行前面。
type Hunk struct {
	Row0, Row1                         int
	OldStart, OldEnd, NewStart, NewEnd int
}

// Hunks 是 Align 结果里的一处处改动，按顺序。
func Hunks(aligned []Row) []Hunk {
	var out []Hunk
	oi, ni := 0, 0 // 下一行旧的、新的是第几行
	for i := 0; i < len(aligned); {
		r := aligned[i]
		if r.Kind == Same || r.Kind == Fold {
			oi, ni = oi+1, ni+1
			if r.Kind == Fold {
				oi, ni = r.Old+r.N, r.New+r.N
			}
			i++
			continue
		}
		h := Hunk{Row0: i, OldStart: oi, NewStart: ni}
		for i < len(aligned) && aligned[i].Kind != Same && aligned[i].Kind != Fold {
			if aligned[i].Old >= 0 {
				oi++
			}
			if aligned[i].New >= 0 {
				ni++
			}
			i++
		}
		h.Row1, h.OldEnd, h.NewEnd = i, oi, ni
		out = append(out, h)
	}
	return out
}

// Unified 把并排的行（Align 或 Folded 的结果）排成统一的一栏：每处改动先列旧的一边的行（Deleted，New 为 -1），
// 再列新的一边的行（Added，Old 为 -1），和 git diff、VS Code 的内联视图一样；没改的行、折叠照旧。
func Unified(rows []Row) []Row {
	out := make([]Row, 0, len(rows))
	for i := 0; i < len(rows); {
		if k := rows[i].Kind; k == Same || k == Fold {
			out = append(out, rows[i])
			i++
			continue
		}
		e := i
		for e < len(rows) && rows[e].Kind != Same && rows[e].Kind != Fold {
			e++
		}
		for _, r := range rows[i:e] {
			if r.Old >= 0 {
				out = append(out, Row{Kind: Deleted, Old: r.Old, New: -1})
			}
		}
		for _, r := range rows[i:e] {
			if r.New >= 0 {
				out = append(out, Row{Kind: Added, Old: -1, New: r.New})
			}
		}
		i = e
	}
	return out
}
