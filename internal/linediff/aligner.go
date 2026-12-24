package linediff

import "slices"

// Aligner 反复对齐同两份文字：新的一边一次只改几行（就地编辑 Diff 时每打一个字一次）。行的编号、标记和排出来的行
// 都留着下次用，只给改了的几行重新编号；算法和 AlignTrim 是同一个，结果逐行一样。
type Aligner struct {
	trim bool
	ids  map[string]int32 // 行 → 编号
	d    differ           // a、b 是两边每行的编号
	rows []Row
	// pairs、was 是这一次、上一次排的每处改动里两边的行怎么对着放，按旧的一边从哪行起：打字只动其中一处，别的不用重算。
	pairs, was map[int]paired
}

// paired 是一处改动的 PairRows：旧的一边到第 end 行，新的一边是编号为 new 的这几行（PairRows 不看空白，编号一样就一样）。
type paired struct {
	end  int
	new  []int32
	rows []Row
}

// NewAligner 给两边的行编好号。
func NewAligner(old, new []string, trim bool) *Aligner {
	al := &Aligner{trim: trim}
	al.renumber(old, new)
	return al
}

func (al *Aligner) renumber(old, new []string) {
	al.ids = make(map[string]int32, max(len(old), len(new)))
	al.pairs, al.was = map[int]paired{}, map[int]paired{}
	al.d = differ{a: al.number(nil, old), b: al.number(nil, new)}
}

// number 把 lines 的编号接在 dst 后面。
func (al *Aligner) number(dst []int32, lines []string) []int32 {
	for _, s := range lines {
		dst = append(dst, idOf(al.ids, s, al.trim))
	}
	return dst
}

// Edit 说新的一边第 at 行起的 del 行换成了 add 行，new 是换好以后的全部行。
func (al *Aligner) Edit(new []string, at, del, add int) {
	al.d.b = slices.Replace(al.d.b, at, at+del, al.number(nil, new[at:at+add])...)
}

// Rows 对齐 old、new（和编号时、Edit 以后的是同样的行）。返回的切片下次 Rows 会改写。
func (al *Aligner) Rows(old, new []string) []Row {
	if len(al.ids) > len(old)+len(new)+1024 { // 改过的行的旧样子还占着编号：攒多了重编
		al.renumber(old, new)
	}
	d := &al.d
	d.da, d.db = cleared(d.da, len(old)), cleared(d.db, len(new))
	if !emptySide(d.da, d.db, old, new) {
		d.recs = append(d.recs, make([]record, max(len(al.ids)-len(d.recs), 0))...)
		d.histogram(0, len(old), 0, len(new), 0)
		compact(d.da, d.db, old, al.trim)
		compact(d.db, d.da, new, al.trim)
	}
	al.pairs, al.was = al.was, al.pairs
	clear(al.pairs)
	al.rows = appendRows(al.rows[:0], d.da, d.db, func(rows []Row, i, ti, j, tj int) []Row {
		p, ok := al.was[i]
		if now := d.b[j:tj]; !ok || p.end != ti || !slices.Equal(p.new, now) {
			p = paired{end: ti, new: slices.Clone(now), rows: PairRows(old[i:ti], new[j:tj])}
		}
		al.pairs[i] = p
		for _, r := range p.rows {
			if r.Old >= 0 {
				r.Old += i
			}
			if r.New >= 0 {
				r.New += j
			}
			rows = append(rows, r)
		}
		return rows
	})
	return al.rows
}

// cleared 是 n 个假，够大就用 s 那块。
func cleared(s []bool, n int) []bool {
	s = slices.Grow(s[:0], n)[:n]
	clear(s)
	return s
}
