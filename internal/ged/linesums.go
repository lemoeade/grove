package ged

import (
	"math/bits"
	"slices"
)

// lineSums 是每个 Row 占几个屏幕行（n）和它们的前缀和，用树状数组存：改一行的数、求前 i 行的和、
// 按屏幕行找是哪一行都是 O(log n)，自动换行时排出一行、和估的不一样只改它自己，不用把整个文件重算一遍。
type lineSums struct {
	n    []int32 // 每个 Row 占几个屏幕行（都 ≥ 1）
	tree []int32 // 树状数组，下标从 1 开始，长度 len(n)+1
}

func (ls *lineSums) len() int { return len(ls.n) }

// build 按 n 重建树：O(n)，只有整数加法。
func (ls *lineSums) build() {
	m := len(ls.n)
	if cap(ls.tree) < m+1 {
		ls.tree = make([]int32, m+1)
	}
	ls.tree = ls.tree[:m+1]
	ls.tree[0] = 0
	copy(ls.tree[1:], ls.n)
	for i := 1; i <= m; i++ {
		if j := i + i&-i; j <= m {
			ls.tree[j] += ls.tree[i]
		}
	}
}

// set 把第 i 行改成占 v 个屏幕行。
func (ls *lineSums) set(i int, v int32) {
	dv := v - ls.n[i]
	if dv == 0 {
		return
	}
	ls.n[i] = v
	for j := i + 1; j < len(ls.tree); j += j & -j {
		ls.tree[j] += dv
	}
}

// sum 是前 i 行一共几个屏幕行（i 夹到 0..len）。
func (ls *lineSums) sum(i int) int {
	s := 0
	for j := min(max(i, 0), len(ls.n)); j > 0; j -= j & -j {
		s += int(ls.tree[j])
	}
	return s
}

// find 是第 v 个屏幕行在第几行：前面的和不超过 v 的最后一处；过了总数是 len。
func (ls *lineSums) find(v int) int {
	m := len(ls.n)
	if m == 0 || v < 0 {
		return 0
	}
	pos := 0
	for step := 1 << (bits.Len(uint(m)) - 1); step > 0; step >>= 1 {
		if next := pos + step; next <= m && int(ls.tree[next]) <= v {
			pos = next
			v -= int(ls.tree[next])
		}
	}
	return pos
}

// splice 把从第 at 行起的 del 行换成 add 行（数先记 1，调用方再填），然后重建树。
func (ls *lineSums) splice(at, del, add int) {
	tail := len(ls.n) - at - del
	newLen := at + add + tail
	if grow := add - del; grow > 0 {
		ls.n = slices.Grow(ls.n, grow)[:newLen]
	}
	copy(ls.n[at+add:], ls.n[at+del:at+del+tail])
	ls.n = ls.n[:newLen]
	for i := at; i < at+add; i++ {
		ls.n[i] = 1
	}
	ls.build()
}
