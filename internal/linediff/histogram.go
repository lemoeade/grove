package linediff

// 按行对齐用 git 的 histogram 算法（xhistogram.c）：在两边都有、在旧的一边出现得最少的那几行连成的最长一段上
// 锚定，前后两段再这么分下去；一段里两边共有的行都重复得太多（maxChain）时那段用 Myers。之后照 git 的
// xdl_change_compact 把一组组改了的行上下滑到空行、缩进让它读起来像整块代码的地方（缩进启发式）。
// 光用 Myers 时一堆一样的行（四十行 println(1) 里改了一行）里可能把“改一行”对成“这里加一行、四十行后删一行”，
// 一样短但不是人想看的；装订线上的改动条以前用的 mygo 也是这个算法（internal/diff，MIT），这里照它的写法改写。

// maxChain 是一行在旧的那段里最多出现几次还能拿来锚定（和 git 一样）。
const maxChain = 64

// maxDepth 是最多往下分几层，再深的那段用 Myers。
const maxDepth = 256

// differ 标记两边哪些行是改了的。
type differ struct {
	a, b      []int
	da, db    []bool // 改了的行
	next, cnt []int  // lcs 的草稿，按在 a 里的位置
	recs      map[int]record
	recsCap   int
}

type record struct{ first, count int }

// lineMatches 是两边按行配上的位置（按顺序）；la、lb 是行的原文（缩进启发式要看）。
func lineMatches(a, b []int, la, lb []string) [][2]int {
	d := differ{a: a, b: b}
	d.histogram(0, len(a), 0, len(b), 0)
	if d.da != nil {
		compact(d.da, d.db, a, la)
		compact(d.db, d.da, b, lb)
	}
	out := make([][2]int, 0, min(len(a), len(b)))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case d.da != nil && d.da[i]:
			i++
		case d.db != nil && d.db[j]:
			j++
		default:
			out = append(out, [2]int{i, j})
			i, j = i+1, j+1
		}
	}
	return out
}

func (d *differ) mark(a0, a1, b0, b1 int) {
	if a0 == a1 && b0 == b1 {
		return
	}
	if d.da == nil {
		d.da, d.db = make([]bool, len(d.a)), make([]bool, len(d.b))
	}
	for i := a0; i < a1; i++ {
		d.da[i] = true
	}
	for i := b0; i < b1; i++ {
		d.db[i] = true
	}
}

// histogram 比 a[a0:a1] 和 b[b0:b1]。
func (d *differ) histogram(a0, a1, b0, b1, depth int) {
	for {
		for a0 < a1 && b0 < b1 && d.a[a0] == d.b[b0] {
			a0, b0 = a0+1, b0+1
		}
		for a0 < a1 && b0 < b1 && d.a[a1-1] == d.b[b1-1] {
			a1, b1 = a1-1, b1-1
		}
		if a0 == a1 || b0 == b1 {
			d.mark(a0, a1, b0, b1)
			return
		}
		if depth > maxDepth {
			d.myers(a0, a1, b0, b1)
			return
		}
		la0, la1, lb0, lb1, ok := d.lcs(a0, a1, b0, b1)
		if !ok {
			d.myers(a0, a1, b0, b1)
			return
		}
		if la0 == la1 { // 一行都不共有
			d.mark(a0, a1, b0, b1)
			return
		}
		depth++
		// 小的那半递归，大的那半接着循环
		if la0-a0+lb0-b0 < a1-la1+b1-lb1 {
			d.histogram(a0, la0, b0, lb0, depth)
			a0, b0 = la1, lb1
		} else {
			d.histogram(la1, a1, lb1, b1, depth)
			a1, b1 = la0, lb0
		}
	}
}

// myers 用 Myers 比那一段，没配上的标成改了；不同太多（myers 返回 nil）时整段都算改了。
func (d *differ) myers(a0, a1, b0, b1 int) {
	pairs := myers(d.a[a0:a1], d.b[b0:b1])
	i, j := a0, b0
	for _, p := range pairs {
		d.mark(i, p[0]+a0, j, p[1]+b0)
		i, j = p[0]+a0+1, p[1]+b0+1
	}
	d.mark(i, a1, j, b1)
}

// lcs 在 a[a0:a1]、b[b0:b1] 里找两边共有的最长一段，其中最少见的那行在 a 里出现得最少。两边共有的行
// 都出现太多次时 ok 为 false（交给 Myers）。
func (d *differ) lcs(a0, a1, b0, b1 int) (la0, la1, lb0, lb1 int, ok bool) {
	n := a1 - a0
	if cap(d.next) < n {
		d.next, d.cnt = make([]int, n), make([]int, n)
	}
	next, cnt := d.next[:n], d.cnt[:n]
	if d.recs == nil || d.recsCap > 8*n+64 { // 清空按容量算钱：小段换一个新的
		d.recs, d.recsCap = make(map[int]record, n), n
	} else {
		clear(d.recs)
	}
	recs := d.recs
	for i := a1 - 1; i >= a0; i-- { // 从后往前，每条链从它第一次出现往后串
		r, seen := recs[d.a[i]]
		if seen {
			next[i-a0] = r.first
			r.count++
		} else {
			next[i-a0] = -1
			r.count = 1
		}
		r.first = i
		recs[d.a[i]] = r
	}
	// 一行多少见按它在整段里出现几次算（git 的 CNT），不是从它到段尾的次数：不然一堆空行的最后一行看着像独一份
	for i := a0; i < a1; i++ {
		cnt[i-a0] = recs[d.a[i]].count
	}
	best := maxChain + 1
	common := false
	la0, la1 = a0, a0
	for bi := b0; bi < b1; {
		bnext := bi + 1
		r, found := recs[d.b[bi]]
		if !found {
			bi = bnext
			continue
		}
		common = true
		if r.count > best {
			bi = bnext
			continue
		}
		for as := r.first; as >= 0; {
			s, bs, e, be := as, bi, as+1, bi+1
			rc := cnt[as-a0]
			for s > a0 && bs > b0 && d.a[s-1] == d.b[bs-1] {
				s, bs = s-1, bs-1
				if rc > 1 {
					rc = min(rc, cnt[s-a0])
				}
			}
			for e < a1 && be < b1 && d.a[e] == d.b[be] {
				if rc > 1 {
					rc = min(rc, cnt[e-a0])
				}
				e, be = e+1, be+1
			}
			bnext = max(bnext, be)
			if la1-la0 < e-s || rc < best {
				la0, la1, lb0, lb1, best = s, e, bs, be, rc
			}
			np := next[as-a0] // 这一段后面的下一次出现
			for np >= 0 && np < e {
				np = next[np-a0]
			}
			as = np
		}
		bi = bnext
	}
	if common && best > maxChain {
		return 0, 0, 0, 0, false
	}
	return la0, la1, lb0, lb1, true
}

// compact 把一边（r，行的编号 ids、原文 lines）的一组组改了的行在前后一样的行之间上下滑：碰上了就并起来，
// 能和另一边（ro）的一组对上就对上，不然停在缩进启发式打分最好的地方。
func compact(r, ro []bool, ids []int, lines []string) {
	g, gOther := groupInit(r), groupInit(ro)
	for {
		if g.end != g.start {
			var size, earliestEnd int
			endMatchingOther := -1
			for {
				size = g.end - g.start
				endMatchingOther = -1
				for g.slideUp(r, ids) {
					gOther.previous(ro)
				}
				earliestEnd = g.end
				if gOther.end > gOther.start {
					endMatchingOther = g.end
				}
				for g.slideDown(r, ids) {
					gOther.next(ro)
					if gOther.end > gOther.start {
						endMatchingOther = g.end
					}
				}
				if size == g.end-g.start {
					break
				}
			}
			switch {
			case g.end == earliestEnd: // 挪不动
			case endMatchingOther != -1: // 退回最后一处和另一边的一组对上的地方
				for gOther.end == gOther.start {
					if !g.slideUp(r, ids) || !gOther.previous(ro) {
						break
					}
				}
			default:
				shift := max(earliestEnd, g.end-size-1, g.end-maxSliding)
				best := -1
				var bestScore score
				for ; shift <= g.end; shift++ {
					var s score
					s.add(measure(lines, shift))
					s.add(measure(lines, shift-size))
					if best == -1 || s.cmp(bestScore) <= 0 {
						bestScore, best = s, shift
					}
				}
				for g.end > best {
					if !g.slideUp(r, ids) || !gOther.previous(ro) {
						break
					}
				}
			}
		}
		if !g.next(r) || !gOther.next(ro) {
			return
		}
	}
}

// group 是一组连着的改了的行（可以是空的），夹在没改的行中间。
type group struct{ start, end int }

func groupInit(r []bool) group {
	g := group{}
	for g.end < len(r) && r[g.end] {
		g.end++
	}
	return g
}

func (g *group) next(r []bool) bool {
	if g.end >= len(r) {
		return false
	}
	g.start = g.end + 1
	for g.end = g.start; g.end < len(r) && r[g.end]; g.end++ {
	}
	return true
}

func (g *group) previous(r []bool) bool {
	if g.start <= 0 {
		return false
	}
	g.end = g.start - 1
	for g.start = g.end; g.start > 0 && r[g.start-1]; g.start-- {
	}
	return true
}

func (g *group) slideDown(r []bool, ids []int) bool {
	if g.start < g.end && g.end < len(r) && ids[g.start] == ids[g.end] {
		r[g.start] = false
		g.start++
		r[g.end] = true
		g.end++
		for g.end < len(r) && r[g.end] {
			g.end++
		}
		return true
	}
	return false
}

func (g *group) slideUp(r []bool, ids []int) bool {
	if g.start < g.end && g.start > 0 && ids[g.start-1] == ids[g.end-1] {
		g.start--
		r[g.start] = true
		g.end--
		r[g.end] = false
		for g.start > 0 && r[g.start-1] {
			g.start--
		}
		return true
	}
	return false
}

// git 缩进启发式的权重（xdiffi.c，按一批真实改动调出来的）。
const (
	maxIndent                      = 200
	maxBlanks                      = 20
	startOfFilePenalty             = 1
	endOfFilePenalty               = 21
	totalBlankWeight               = -30
	postBlankWeight                = 6
	relativeIndentPenalty          = -4
	relativeIndentWithBlankPenalty = 10
	relativeOutdentPenalty         = 24
	relativeOutdentWithBlank       = 17
	relativeDedentPenalty          = 23
	relativeDedentWithBlank        = 17
	indentWeight                   = 60
	maxSliding                     = 100
)

// indent 是一行缩进多少（制表符到 8 的倍数），空行是 -1。
func indent(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			n++
		case '\t':
			n += 8 - n%8
		case '\r', '\n', '\f', '\v':
		default:
			return n
		}
		if n >= maxIndent {
			return maxIndent
		}
	}
	return -1
}

type split struct {
	endOfFile             bool
	indent                int
	preBlank, preIndent   int
	postBlank, postIndent int
}

func measure(lines []string, at int) split {
	var m split
	if at >= len(lines) {
		m.endOfFile, m.indent = true, -1
	} else {
		m.indent = indent(lines[at])
	}
	m.preIndent = -1
	for i := at - 1; i >= 0; i-- {
		if m.preIndent = indent(lines[i]); m.preIndent != -1 {
			break
		}
		if m.preBlank++; m.preBlank == maxBlanks {
			m.preIndent = 0
			break
		}
	}
	m.postIndent = -1
	for i := at + 1; i < len(lines); i++ {
		if m.postIndent = indent(lines[i]); m.postIndent != -1 {
			break
		}
		if m.postBlank++; m.postBlank == maxBlanks {
			m.postIndent = 0
			break
		}
	}
	return m
}

type score struct{ effectiveIndent, penalty int }

func (s *score) add(m split) {
	if m.preIndent == -1 && m.preBlank == 0 {
		s.penalty += startOfFilePenalty
	}
	if m.endOfFile {
		s.penalty += endOfFilePenalty
	}
	postBlank := 0
	if m.indent == -1 {
		postBlank = 1 + m.postBlank
	}
	totalBlank := m.preBlank + postBlank
	s.penalty += totalBlankWeight*totalBlank + postBlankWeight*postBlank
	in := m.indent
	if in == -1 {
		in = m.postIndent
	}
	blanks := totalBlank != 0
	s.effectiveIndent += in
	switch {
	case in == -1, m.preIndent == -1, in == m.preIndent:
	case in > m.preIndent:
		s.penalty += pick(blanks, relativeIndentWithBlankPenalty, relativeIndentPenalty)
	case m.postIndent != -1 && m.postIndent > in:
		s.penalty += pick(blanks, relativeOutdentWithBlank, relativeOutdentPenalty)
	default:
		s.penalty += pick(blanks, relativeDedentWithBlank, relativeDedentPenalty)
	}
}

func pick(c bool, a, b int) int {
	if c {
		return a
	}
	return b
}

func (s score) cmp(o score) int {
	c := 0
	if s.effectiveIndent > o.effectiveIndent {
		c = 1
	} else if s.effectiveIndent < o.effectiveIndent {
		c = -1
	}
	return indentWeight*c + s.penalty - o.penalty
}
