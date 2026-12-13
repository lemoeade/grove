// Package linediff 是按行比两份文字的模型：两边按行对齐、改了的行里改了哪几个字、没改的长段折起来、排成统一的
// 一栏、一处处改动。不碰界面、不认缓冲区，ged 画 Diff、docs 的 Diff 模型（没画的时候数改动、行级暂存）都用它。
package linediff

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RowKind 是并排 Diff 里一行的种类。
type RowKind uint8

const (
	Same    RowKind = iota // 两边一样
	Changed                // 两边都有、内容不同（一处改动里删几行加几行，前面配成对的那几行）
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
	// wordDiffMax 是行内词级 Myers 的步数上限：把压缩长行的回溯表封在约 256 KB，超过即回退整行高亮。
	wordDiffMax = 256
)

// sameTrim 判断两行去掉首尾空白后是否相等；字节完全一样时跳过 TrimSpace。
func sameTrim(a, b string) bool {
	return a == b || strings.TrimSpace(a) == strings.TrimSpace(b)
}

// computeDiff 先剥掉头尾相同的行，只对中间段做去空白、编号与 histogram，再在完整上下文里做缩进启发式滑动；
// 两边完全相同时 da、db 均为 nil。返回滑动后两端仍全为未改的前后缀长度 pre、suf。
func computeDiff(old, new []string, trim bool) (da, db []bool, pre, suf int) {
	nOld, nNew := len(old), len(new)
	if !trim {
		for pre < nOld && pre < nNew && old[pre] == new[pre] {
			pre++
		}
	} else {
		for pre < nOld && pre < nNew && sameTrim(old[pre], new[pre]) {
			pre++
		}
	}
	if pre == nOld && pre == nNew {
		return nil, nil, pre, 0
	}
	if !trim {
		for suf < nOld-pre && suf < nNew-pre && old[nOld-1-suf] == new[nNew-1-suf] {
			suf++
		}
	} else {
		for suf < nOld-pre && suf < nNew-pre && sameTrim(old[nOld-1-suf], new[nNew-1-suf]) {
			suf++
		}
	}

	da = make([]bool, nOld)
	db = make([]bool, nNew)
	endA, endB := nOld-suf, nNew-suf
	mo, mn := old[pre:endA], new[pre:endB]

	var ia, ib []int32
	switch {
	case len(mo) == 0:
		for i := pre; i < endB; i++ {
			db[i] = true
		}
	case len(mn) == 0:
		for i := pre; i < endA; i++ {
			da[i] = true
		}
	default:
		ko, kn := mo, mn
		if trim {
			ko, kn = trimmed(mo), trimmed(mn)
		}
		var numIDs int
		ia, ib, numIDs = intern(ko, kn)
		d := differ{
			a:    ia,
			b:    ib,
			da:   da[pre:endA],
			db:   db[pre:endB],
			recs: make([]histRec, numIDs),
		}
		d.histogram(0, len(ia), 0, len(ib), 0)
	}

	minA, maxA := compact(da, db, pre, endA, lineEq{ids: ia, lines: old, base: pre, trim: trim})
	minB, maxB := compact(db, da, minA, endB, lineEq{ids: ib, lines: new, base: pre, trim: trim})
	return da, db, minB, min(nOld-maxA, nNew-maxB)
}

// Align 把两边的行对齐成并排的行：一样的一行对一行；一处改动删 d 行、加 a 行时，前 min(d, a) 行配成对（Changed），
// 多出来的那几行对面留空（Deleted / Added），和 VS Code、GitHub 的并排视图一样。
func Align(old, new []string) []Row { return AlignTrim(old, new, false) }

// AlignTrim 和 Align 一样，trim 时比的是去掉行首行尾空白的行（VS Code 的“忽略行首行尾空白”）：只改了缩进、
// 行尾空格的行算没改。这样的行两边的字还是各自的（画的时候各画各的）。
func AlignTrim(old, new []string, trim bool) []Row {
	da, db, pre, suf := computeDiff(old, new, trim)
	if da == nil && db == nil {
		rows := make([]Row, len(old))
		for i := range rows {
			rows[i] = Row{Kind: Same, Old: i, New: i}
		}
		return rows
	}
	return appendRows(make([]Row, 0, max(len(old), len(new))), da, db, pre, suf)
}

// appendRows 把两边改了的行（da、db；头 pre 行、尾 suf 行都没改）排成并排的行，接在 rows 后面。
func appendRows(rows []Row, da, db []bool, pre, suf int) []Row {
	for i := range pre {
		rows = append(rows, Row{Kind: Same, Old: i, New: i})
	}
	endA, endB := len(da)-suf, len(db)-suf
	i, j := pre, pre
	for i < endA || j < endB {
		if i < endA && j < endB && !da[i] && !db[j] {
			rows = append(rows, Row{Kind: Same, Old: i, New: j})
			i, j = i+1, j+1
			continue
		}
		ti, tj := i, j
		for ti < endA && da[ti] {
			ti++
		}
		for tj < endB && db[tj] {
			tj++
		}
		for i < ti || j < tj {
			switch {
			case i < ti && j < tj:
				rows = append(rows, Row{Kind: Changed, Old: i, New: j})
				i, j = i+1, j+1
			case i < ti:
				rows = append(rows, Row{Kind: Deleted, Old: i, New: -1})
				i++
			default:
				rows = append(rows, Row{Kind: Added, Old: -1, New: j})
				j++
			}
		}
	}
	for k := range suf {
		rows = append(rows, Row{Kind: Same, Old: endA + k, New: endB + k})
	}
	return rows
}

// DiffHunks 直接算两边的一处处改动，结果和 Hunks(AlignTrim(old, new, trim)) 完全一致，
// 但跳过构造整篇并排 Row 切片（完全相同时零分配返回 nil）。
func DiffHunks(old, new []string, trim bool) []Hunk {
	da, db, pre, suf := computeDiff(old, new, trim)
	if da == nil && db == nil {
		return nil
	}
	endA, endB := len(old)-suf, len(new)-suf
	var out []Hunk
	i, j, row := pre, pre, pre
	for i < endA || j < endB {
		if i < endA && j < endB && !da[i] && !db[j] {
			i, j, row = i+1, j+1, row+1
			continue
		}
		h := Hunk{Row0: row, OldStart: i, NewStart: j}
		for i < endA && da[i] {
			i++
		}
		for j < endB && db[j] {
			j++
		}
		row += max(i-h.OldStart, j-h.NewStart)
		h.Row1, h.OldEnd, h.NewEnd = row, i, j
		out = append(out, h)
	}
	return out
}

// Folded 把长段没改的行折成一行 Fold：改动前后各留 context 行，开头、结尾那段只在挨着改动的一头留。
// open 里的段（按那段没改的行在旧的一边的第一行算）整段不折。没有改动时不折；只多一行的也不折。
func Folded(rows []Row, context int, open map[int]bool) []Row {
	rv := make(map[int]Reveal, len(open))
	for k, v := range open {
		if v {
			rv[k] = Reveal{All: true}
		}
	}
	out, _ := FoldRows(rows, context, rv)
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

// FoldRows 按 open 折；infos 按 Fold 行的 Old（折起来的第一行，唯一）记来历。一段都没折时返回的就是 rows 本身。
func FoldRows(rows []Row, context int, open map[int]Reveal) (out []Row, infos map[int]FoldInfo) {
	context = max(context, 0)
	n, folds := 0, 0 // 先数折完剩几行：大文件只改几处时，折完的行比原来的少得多
	for i := 0; i < len(rows); {
		e, lo, hi := stretch(rows, i, context, open)
		n += e - i
		if lo < hi {
			n -= hi - lo - 1
			folds++
		}
		i = e
	}
	if folds == 0 {
		return rows, nil
	}
	out = make([]Row, 0, n)
	infos = make(map[int]FoldInfo, folds)
	for i := 0; i < len(rows); {
		e, lo, hi := stretch(rows, i, context, open)
		if lo < hi {
			out = append(out, rows[i:lo]...)
			out = append(out, Row{Kind: Fold, Old: rows[lo].Old, New: rows[lo].New, N: hi - lo})
			infos[rows[lo].Old] = FoldInfo{Key: rows[i].Old, Up: i > 0, Down: e < len(rows)}
			out = append(out, rows[hi:e]...)
		} else {
			out = append(out, rows[i:e]...)
		}
		i = e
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
	lo, hi = i, e
	if i > 0 {
		lo += context + max(rv.Top, 0)
	}
	if e < len(rows) {
		hi -= context + max(rv.Bottom, 0)
	}
	if hi-lo <= 1 || rv.All {
		return e, e, e
	}
	return e, lo, hi
}

// Words 是改了的一对行里两边各自改了的字（按词比：字母数字下划线连成一个词，空白连成一段，别的一个字符一个），
// 挨着的、只隔着一点碎字的（joinChanges）合成一段。两行几乎全不一样时（一样的不到两成）两边都整行算改了：一个个零碎的字看着更乱。
func Words(old, new string) (o, n []Span) {
	if old == new {
		return nil, nil
	}
	ta, tb := Tokens(old), Tokens(new)
	pre := 0
	for pre < len(ta) && pre < len(tb) && old[ta[pre].Start:ta[pre].End] == new[tb[pre].Start:tb[pre].End] {
		pre++
	}
	suf := 0
	for suf < len(ta)-pre && suf < len(tb)-pre &&
		old[ta[len(ta)-1-suf].Start:ta[len(ta)-1-suf].End] == new[tb[len(tb)-1-suf].Start:tb[len(tb)-1-suf].End] {
		suf++
	}
	ma := ta[pre : len(ta)-suf]
	mb := tb[pre : len(tb)-suf]
	if len(ma) == 0 && len(mb) == 0 {
		return nil, nil
	}
	same := 0
	if pre > 0 {
		same += ta[pre-1].End
	}
	if suf > 0 {
		same += len(old) - ta[len(ta)-suf].Start
	}
	var pairs [][2]int
	if len(ma) > 0 && len(mb) > 0 {
		ids := make(map[string]int32, len(ma))
		ia := make([]int32, len(ma))
		for i, t := range ma {
			tok := old[t.Start:t.End]
			id, ok := ids[tok]
			if !ok {
				id = int32(len(ids))
				ids[tok] = id
			}
			ia[i] = id
		}
		ib := make([]int32, len(mb))
		for i, t := range mb {
			tok := new[t.Start:t.End]
			id, ok := ids[tok]
			if !ok {
				id = int32(len(ids))
				ids[tok] = id
			}
			ib[i] = id
		}
		pairs, _ = myersLimit(ia, ib, wordDiffMax)
		for _, p := range pairs {
			same += ma[p[0]].End - ma[p[0]].Start
		}
	}
	if len(old)+len(new) > 0 && same*2*5 < len(old)+len(new) {
		return whole(old), whole(new)
	}
	var cs []wordChange
	i, j := 0, 0
	for _, p := range append(pairs, [2]int{len(ma), len(mb)}) {
		if p[0] > i || p[1] > j {
			cs = append(cs, wordChange{i, p[0], j, p[1]})
		}
		i, j = p[0]+1, p[1]+1
	}
	for _, c := range joinChanges(old, ma, mb, cs) {
		o, n = addSpan(o, ma, c.o0, c.o1), addSpan(n, mb, c.n0, c.n1)
	}
	return o, n
}

// wordChange 是一处词级改动：旧的 [o0, o1) 这几个词换成了新的 [n0, n1)。
type wordChange struct{ o0, o1, n0, n1 int }

// joinChanges 把中间只隔着一点一样的字的两处改动并成一处，照 VS Code（heuristicSequenceOptimizations.ts）：隔着不到三个字符
// 总是并（碰巧一样的“-”“=”、一两个汉字，不并就是一块块碎的）；两头都改得很长时，隔着二十个字符以内也并。
func joinChanges(old string, ma, mb []Span, cs []wordChange) []wordChange {
	if len(cs) < 2 {
		return cs
	}
	size := func(ts []Span, from, to int) float64 {
		if from >= to {
			return 0
		}
		return math.Pow(min(float64(ts[to-1].End-ts[from].Start), joinCap), 1.5)
	}
	long := func(c wordChange) float64 { return math.Pow(size(ma, c.o0, c.o1)+size(mb, c.n0, c.n1), 1.5) }
	out := cs[:1]
	for _, c := range cs[1:] {
		last := &out[len(out)-1]
		gap := old[ma[last.o1].Start:ma[c.o0-1].End]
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

// whole 是整行算改了时涂的那段：去掉行首的缩进和行尾的空白（VS Code 也不涂它们）。
func whole(s string) []Span {
	a := len(s) - len(strings.TrimLeft(s, " \t"))
	b := len(strings.TrimRight(s, " \t\r"))
	if b <= a {
		return nil
	}
	return []Span{{a, b}}
}

// asciiClass 是 ASCII 字节在 Tokens 里的类别：1 字母数字下划线，2 空白，0 标点/控制字符。
var asciiClass = func() (t [128]uint8) {
	for r := rune(0); r < 128; r++ {
		switch {
		case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			t[r] = 1
		case unicode.IsSpace(r):
			t[r] = 2
		}
	}
	return t
}()

func runeClass(r rune) uint8 {
	switch {
	case r == '_' || unicode.IsLetter(r) && r < 0x2E80 || unicode.IsDigit(r):
		return 1
	case unicode.IsSpace(r):
		return 2
	}
	return 0 // 标点和中日韩的字：一个字一个词
}

// Tokens 把一行切成词：字母数字下划线连成一个，空白连成一个，别的每个字符一个。
func Tokens(s string) []Span {
	if len(s) == 0 {
		return nil
	}
	out := make([]Span, 0, min(len(s)/3+4, 256))
	for i := 0; i < len(s); {
		var c uint8
		var e int
		if b := s[i]; b < utf8.RuneSelf {
			c, e = asciiClass[b], i+1
		} else {
			r, w := utf8.DecodeRuneInString(s[i:])
			c, e = runeClass(r), i+w
		}
		if c != 0 {
			for e < len(s) {
				if b := s[e]; b < utf8.RuneSelf {
					if asciiClass[b] != c {
						break
					}
					e++
				} else {
					r2, w2 := utf8.DecodeRuneInString(s[e:])
					if runeClass(r2) != c {
						break
					}
					e += w2
				}
			}
		}
		out = append(out, Span{i, e})
		i = e
	}
	return out
}

// trimmed 是每行去掉首尾空白（含行尾的 \r）的一份。
func trimmed(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimSpace(l)
	}
	return out
}

// intern 把两边的字符串换成 int32 编号（一样的一个数），并返回不同字符串的个数。
func intern(a, b []string) (ia, ib []int32, n int) {
	ids := make(map[string]int32, len(a))
	ia = make([]int32, len(a))
	for i, s := range a {
		id, ok := ids[s]
		if !ok {
			id = int32(len(ids))
			ids[s] = id
		}
		ia[i] = id
	}
	ib = make([]int32, len(b))
	for i, s := range b {
		id, ok := ids[s]
		if !ok {
			id = int32(len(ids))
			ids[s] = id
		}
		ib[i] = id
	}
	return ia, ib, len(ids)
}

// matches 是 a、b 里配上的位置（按顺序），先去掉头尾一样的，中间用 Myers；不同超过 diffMax 时中间一个都不配。
func matches(a, b []int32) [][2]int {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	pairs, _ := myers(a[pre:len(a)-suf], b[pre:len(b)-suf])
	out := make([][2]int, 0, pre+len(pairs)+suf)
	for i := range pre {
		out = append(out, [2]int{i, i})
	}
	for _, p := range pairs {
		out = append(out, [2]int{p[0] + pre, p[1] + pre})
	}
	for k := suf; k > 0; k-- {
		out = append(out, [2]int{len(a) - k, len(b) - k})
	}
	return out
}

// Myers 是 a、b 的最长公共子序列里配上的下标对（按顺序）；编辑距离超过 diffMax 时 ok 为假。
func Myers(a, b []string) ([][2]int, bool) {
	if len(a) == 0 || len(b) == 0 {
		return nil, len(a)+len(b) <= diffMax
	}
	ia, ib, _ := intern(a, b)
	return myers(ia, ib)
}

// myers 是 a、b 的最长公共子序列（Myers 的 O(ND)），配上的位置按顺序；超过 diffMax 步 ok 为假。
func myers(a, b []int32) ([][2]int, bool) { return myersLimit(a, b, diffMax) }

// myersLimit 是带步数上限 maxD 的 Myers，v 与 slab 用 int32 减半内存。
func myersLimit(a, b []int32, maxD int) ([][2]int, bool) {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return nil, n+m <= maxD
	}
	limit := min(n+m, maxD)
	off := limit + 1
	v := make([]int32, 2*limit+2)
	// trace 摊平到一整块 slab：第 d 步占 slab[d*d : (d+1)*(d+1)]，避免上千次小切片分配。
	initCap := min((limit+1)*(limit+1), 256)
	slab := make([]int32, 0, initCap)
	for d := 0; d <= limit; d++ {
		slab = append(slab, v[off-d:off+d+1]...)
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
				return backtrack(slab, d, a, b), true
			}
		}
	}
	return nil, false
}

func backtrack(slab []int32, steps int, a, b []int32) [][2]int {
	x, y := len(a), len(b)
	out := make([][2]int, 0, max((x+y-steps)/2, 0))
	for d := steps; d > 0; d-- {
		v := slab[d*d : (d+1)*(d+1)] // 下标 k+d
		k := x - y
		var pk int
		if k == -d || k != d && v[k-1+d] < v[k+1+d] {
			pk = k + 1
		} else {
			pk = k - 1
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
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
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
