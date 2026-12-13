package linediff

import "strings"

// Aligner 反复对齐同两份文字：新的一边一次只改几行（就地编辑 Diff 时每打一个字一次）。行的编号、标记、草稿和排出来的行
// 都留着下次用，只给改了的几行重新编号；算法和 AlignTrim 是同一个，结果逐行一样。
type Aligner struct {
	ids    map[string]int32 // 行（trim 时是去掉首尾空白的）→ 编号
	a, b   []int32          // 两边每行的编号
	da, db []bool
	d      differ
	rows   []Row
	trim   bool
}

// NewAligner 给两边的行编好号。
func NewAligner(old, new []string, trim bool) *Aligner {
	al := &Aligner{trim: trim, a: make([]int32, len(old)), b: make([]int32, len(new))}
	al.renumber(old, new)
	return al
}

func (al *Aligner) renumber(old, new []string) {
	al.ids = make(map[string]int32, max(len(old), len(new)))
	al.b = growN(al.b, len(new))
	for i, s := range old {
		al.a[i] = al.id(s)
	}
	for i, s := range new {
		al.b[i] = al.id(s)
	}
	al.d = differ{next: al.d.next}
}

func (al *Aligner) id(s string) int32 {
	if al.trim {
		s = strings.TrimSpace(s)
	}
	id, ok := al.ids[s]
	if !ok {
		id = int32(len(al.ids))
		al.ids[s] = id
	}
	return id
}

// Edit 说新的一边第 at 行起的 del 行换成了 add 行，new 是换好以后的全部行。
func (al *Aligner) Edit(new []string, at, del, add int) {
	n := len(al.b)
	if add != del {
		tail := al.b[at+del : n]
		b := al.b
		if n-del+add > cap(b) {
			b = make([]int32, n-del+add, n+n/4+add+16)
			copy(b, al.b[:at])
		}
		b = b[:n-del+add]
		copy(b[at+add:], tail)
		al.b = b
	}
	for i := at; i < at+add; i++ {
		al.b[i] = al.id(new[i])
	}
}

// Rows 对齐 old、new（和编号时、Edit 以后的是同样的行）。返回的切片下次 Rows 会改写。
func (al *Aligner) Rows(old, new []string) []Row {
	nOld, nNew := len(al.a), len(al.b)
	if len(al.ids) > nOld+nNew+1024 { // 改过的行的旧样子还占着编号：攒多了重编
		al.renumber(old, new)
	}
	pre, suf := 0, 0
	for pre < nOld && pre < nNew && al.a[pre] == al.b[pre] {
		pre++
	}
	for suf < nOld-pre && suf < nNew-pre && al.a[nOld-1-suf] == al.b[nNew-1-suf] {
		suf++
	}
	al.da, al.db = growN(al.da, nOld), growN(al.db, nNew)
	clear(al.da)
	clear(al.db)
	if pre < nOld || pre < nNew {
		d := &al.d
		d.a, d.b, d.da, d.db = al.a, al.b, al.da, al.db
		if len(d.recs) < len(al.ids) { // stamp 接着往上数，新的、旧的记录都不会和它撞
			d.recs = append(d.recs, make([]histRec, len(al.ids)-len(d.recs))...)
		}
		d.histogram(pre, nOld-suf, pre, nNew-suf, 0)
		minA, maxA := compact(al.da, al.db, pre, nOld-suf, lineEq{ids: al.a, lines: old, trim: al.trim})
		minB, maxB := compact(al.db, al.da, minA, nNew-suf, lineEq{ids: al.b, lines: new, trim: al.trim})
		pre, suf = minB, min(nOld-maxA, nNew-maxB)
	}
	al.rows = appendRows(al.rows[:0], al.da, al.db, pre, suf)
	return al.rows
}

// growN 是 n 长的 s（内容不管），不够大时多留一点。
func growN[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n, n+n/8)
	}
	return s[:n]
}
