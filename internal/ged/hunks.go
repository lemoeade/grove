package ged

import (
	"slices"
	"sort"
)

// HunkNav 是一处处改动和在它们之间跳：改动在显示的行里从哪到哪、显示的每行属于哪处、当前的那处（标签条的上 / 下一处、
// 底栏的“第 i / n 处改动”、改动上那排按钮都按它）。单栏编辑器没有改动，都是空的。
type HunkNav struct {
	d    *Diff
	list []Hunk
	row  []int // 每处改动的第一行在 rows 里是第几行
	end  []int // 每处改动最后一行的下一行在 rows 里是第几行
	of   []int // rows 的每一行是第几处改动的，-1 不是
	cur  int   // 上次跳到、点过的那处改动，-1 没有
}

// HunkNav 是改动和在它们之间跳。
func (d *Diff) HunkNav() *HunkNav { return &d.nav }

// Hunks 是一处处改动。
func (d *diffLayer) Hunks() []Hunk { return d.nav.list }

// clamp 把当前的那处夹到现在的个数里（改动重算以后）。
func (hn *HunkNav) clamp() { hn.cur = min(hn.cur, len(hn.list)-1) }

// index 按显示的行重算每处改动从哪行到哪行、每行属于哪处（refold 之后）；单栏都不存（at 都是 -1）。
func (hn *HunkNav) index() {
	d := hn.d
	if d.plain {
		hn.of, hn.row, hn.end = nil, nil, nil
		return
	}
	// 改了的行折不起来，按改动的顺序挨着：第 k 个改了的行属于哪处改动按个数数（并排时一处占 Row1 - Row0 行，
	// 统一时占两边的行数之和）
	n := len(hn.list)
	hn.of = slices.Grow(hn.of[:0], d.nrows())[:d.nrows()] // 每个元素下面都重写
	hn.row = slices.Grow(hn.row[:0], n)[:n]
	hn.end = slices.Grow(hn.end[:0], n)[:n]
	h, left := -1, 0
	for i := range d.nrows() {
		r := d.row(i)
		hn.of[i] = -1
		if r.Kind == Same || r.Kind == Fold {
			continue
		}
		for left == 0 && h+1 < len(hn.list) {
			h++
			hk := hn.list[h]
			left = hk.Row1 - hk.Row0
			if d.unified {
				left = hk.OldEnd - hk.OldStart + hk.NewEnd - hk.NewStart
			}
			hn.row[h], hn.end[h] = i, i+left
		}
		hn.of[i] = h
		left--
	}
}

// at 是显示的第 i 行属于第几处改动，-1 不属于（单栏都是 -1）。
func (hn *HunkNav) at(i int) int {
	if i < 0 || i >= len(hn.of) {
		return -1
	}
	return hn.of[i]
}

// pick 在显示的第 i 行属于某处改动时把那处记成当前的，返回是第几处（-1 不属于、不动当前的）。
func (hn *HunkNav) pick(i int) int {
	h := hn.at(i)
	if h >= 0 {
		hn.cur = h
	}
	return h
}

// GoTo 把第 i 处改动滚到离顶上三行的地方，记成当前的那处（Current）。
func (hn *HunkNav) GoTo(i int) {
	if i >= 0 && i < len(hn.list) {
		hn.cur = i
		hn.d.vp.ScrollToRow(hn.row[i])
	}
}

// Jump 是 GoTo，正在就地编辑、有光标时光标也跟过去（改动的第一行行首）。
func (hn *HunkNav) Jump(i int) {
	if i < 0 || i >= len(hn.list) {
		return
	}
	if d := hn.d; d.buf != nil && d.sel.side == 1 {
		d.PlaceCaret(hn.list[i].NewStart, 0)
	}
	hn.GoTo(i)
}

// step 从新的一边第 line 行往下（dir > 0）/ 往上跳到下一处改动，到头绕回去（和编辑器的一样）。
func (hn *HunkNav) step(line, dir int) {
	n := len(hn.list)
	if n == 0 {
		return
	}
	at := func(i int) int { return hn.d.clampPos(pos{line: hn.list[i].NewStart}).line } // 删掉的在文件末尾时夹到最后一行
	i := sort.Search(n, func(k int) bool { return at(k) > line })
	if dir < 0 {
		i = sort.Search(n, func(k int) bool { return at(k) >= line }) - 1
	}
	hn.Jump((i + n) % n)
}

// Refocus 把当前的那处改动滚回视图（折起、展开之后）；还没有当前的那处时返回 false。
func (hn *HunkNav) Refocus() bool {
	if hn.cur < 0 {
		return false
	}
	hn.GoTo(hn.cur)
	return true
}

// AtLine 是 side（0 旧、1 新）那边第 line 行所在的、或者它后面的第一处改动；都在它前面时是最后一处，没有改动是 -1。O(log H)。
func (hn *HunkNav) AtLine(side, line int) int {
	if len(hn.list) == 0 {
		return -1
	}
	i := sort.Search(len(hn.list), func(k int) bool {
		h := hn.list[k]
		if side == 1 {
			return h.NewEnd > line || h.NewStart >= line
		}
		return h.OldEnd > line || h.OldStart >= line
	})
	if i >= len(hn.list) {
		return len(hn.list) - 1
	}
	return i
}

// curRow 是当前的那处改动的第一行在 rows 里是第几行，没有当前的那处是 -1。
func (hn *HunkNav) curRow() int {
	if hn.cur >= 0 && hn.cur < len(hn.row) {
		return hn.row[hn.cur]
	}
	return -1
}

// Current 是标签条的上 / 下一处、底栏的“第 i / n 处改动”按的那处：刚跳到、点过的那处还在视图里就是它（inside）；
// 不然按视口，顶上往下三行以前开始的最后一处（inside 是它还看得见），一处都没有是 -1。O(log H)。
func (hn *HunkNav) Current() (cur int, inside bool) {
	d := hn.d
	if len(hn.list) == 0 {
		return -1, false
	}
	if d.lh <= 0 || d.h <= 0 {
		return hn.cur, hn.cur >= 0
	}
	top := d.wrap.rowIndex(int(d.ScrollY / d.lh))
	bottom := d.wrap.rowIndex(int((d.ScrollY + d.h) / d.lh))
	seen := func(i int) bool { return hn.end[i] > top && hn.row[i] < bottom }
	if hn.cur >= 0 && hn.cur < len(hn.list) && seen(hn.cur) {
		return hn.cur, true
	}
	cur = sort.Search(len(hn.row), func(i int) bool { return hn.row[i] > top+Context }) - 1
	return cur, cur >= 0 && seen(cur)
}

// bar 是哪处改动上放那排按钮：指针下的那处；指针不在改动上时是刚跳到、点过的那处（还看得见的话）。
func (hn *HunkNav) bar() int {
	d := hn.d
	if d.lh <= 0 {
		return -1
	}
	if d.hover >= 0 && !d.onBar {
		if h := hn.at(d.hover); h >= 0 {
			return h
		}
	}
	if cur, inside := hn.Current(); inside && cur == hn.cur {
		return cur
	}
	return -1
}

// top 是第 i 处改动的顶在视图里的 y；顶滚出去了就贴着视图顶，直到改动的最后一行（按钮跟着改动走，不悬空）。
func (hn *HunkNav) top(i int) float32 {
	d := hn.d
	y0 := float32(d.wrap.top(hn.row[i]))*d.lh - d.ScrollY
	y1 := float32(d.wrap.top(hn.end[i]))*d.lh - d.ScrollY
	return max(min(0, y1-d.lh), y0)
}
