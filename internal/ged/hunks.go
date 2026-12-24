package ged

import "sort"

// HunkNav 是一处处改动和在它们之间跳：改动在显示的行里从哪到哪、显示的每行属于哪处、当前的那处（标签条的上 / 下一处、
// 底栏的“第 i / n 处改动”、改动上那排按钮都按它）。单栏编辑器没有改动，都是空的。
type HunkNav struct {
	d    *Diff
	list []Hunk
	row  []int // 每处改动的第一行在 rows 里是第几行
	end  []int // 每处改动最后一行的下一行在 rows 里是第几行
	of   []int // rows 的每一行是第几处改动的，-1 不是
	cur  int   // 上次跳到、点过的那处改动，-1 没有
	away bool  // 光标从那以后挪到了改动外面的一行上：下一处、上一处从光标那行算（Next）
	want int   // 下一帧把这处改动里第一个改了的词横着滚进视图（Viewport.apply 竖着滚好以后），-1 没有
}

// HunkNav 是改动和在它们之间跳。
func (d *Diff) HunkNav() *HunkNav { return &d.nav }

// Hunks 是一处处改动。
func (d *diffLayer) Hunks() []Hunk { return d.nav.list }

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
	hn.of, hn.row, hn.end = make([]int, d.nrows()), make([]int, n), make([]int, n)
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
			if rows := [2]int{hk.OldEnd - hk.OldStart, hk.NewEnd - hk.NewStart}; d.one {
				left = rows[1-d.emptySide()]
			} else if d.unified {
				left = rows[0] + rows[1]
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
	hn.away = h < 0
	return h
}

// Next 是往下（dir > 0）/ 往上的那处改动，到头了是 -1。光标在改动外面、还看得见时从光标那行算（点了别处再按下一处，
// 去的是光标后面那处），不然从当前的那处算；视图停在两处之间时，往上是前面那处。
func (hn *HunkNav) Next(dir int) int {
	d, n := hn.d, len(hn.list)
	if n == 0 {
		return -1
	}
	if hn.away && d.buf != nil && d.sel.side == 1 {
		line := d.sel.b.line
		if row, top, bottom := d.rowShown(1, line), hn.first(), hn.last(); row >= top && row <= bottom {
			at := func(k int) int { return d.clampPos(pos{line: hn.list[k].NewStart}).line } // 删掉的在文件末尾时夹到最后一行
			if dir < 0 {
				return sort.Search(n, func(k int) bool { return at(k) >= line }) - 1
			}
			if i := sort.Search(n, func(k int) bool { return at(k) > line }); i < n {
				return i
			}
			return -1
		}
	}
	cur, inside := hn.Current()
	switch {
	case dir > 0 && cur+1 < n:
		return cur + 1
	case dir < 0 && inside:
		return cur - 1
	case dir < 0:
		return cur
	}
	return -1
}

// first、last 是视图最上面、最下面露着的是第几行。
func (hn *HunkNav) first() int { return hn.d.wrap.rowIndex(int(hn.d.ScrollY / hn.d.lh)) }
func (hn *HunkNav) last() int  { return hn.d.wrap.rowIndex(int((hn.d.ScrollY + hn.d.h) / hn.d.lh)) }

// GoTo 把第 i 处改动滚到离顶上三行的地方，记成当前的那处（Current）。
func (hn *HunkNav) GoTo(i int) {
	if i < 0 || i >= len(hn.list) {
		return
	}
	hn.cur, hn.want, hn.away = i, i, false
	row := hn.row[i] // 从删掉的看起
	if row == Context+1 && hn.d.row(0).Kind == Fold {
		row = 0 // 上面只有折叠条和三行：和刚打开时一样停在最上面，不为它一条滚掉一行
	}
	hn.d.vp.goTo(row, 0)
}

// Jump 是 GoTo，正在就地编辑、有光标时光标也跟过去：改动第一行里第一个改了的词前面，整行都是新的就在行首。
func (hn *HunkNav) Jump(i int) {
	if i < 0 || i >= len(hn.list) {
		return
	}
	if d := hn.d; d.buf != nil && d.sel.side == 1 {
		off := 0
		if side, _, sp := hn.word(i); side == 1 {
			off = sp.Start
		}
		d.PlaceCaret(hn.list[i].NewStart, off)
	}
	hn.GoTo(i)
}

// word 是第 i 处改动第一行里第一个改了的词：在哪边、第几行、从哪到哪。新的一边有就用它的，没有（那行只删了字）用旧的；
// 那行整行是新的、删掉的，没有标出来的词，side 是 -1。
func (hn *HunkNav) word(i int) (side, line int, sp Span) {
	d := hn.d
	row := d.row(hn.row[i])
	words := d.rowWords(row)
	for _, side := range []int{1, 0} {
		l := lineOf(row, side)
		if d.unified && l < 0 && row.Kind != Same { // 一栏时改了的一对分成两行，这一行只有旧的
			if other, ok := d.pairOf(1-side, lineOf(row, 1-side)); ok {
				l = other
			}
		}
		if l >= 0 && len(words[side]) > 0 {
			return side, l, words[side][0]
		}
	}
	return -1, -1, Span{}
}

// scroll 把刚跳到的那处改动里第一个改了的词横着滚进视图；它本来就露着、折行时不动，回到行首就露得出来时回到行首。
func (hn *HunkNav) scroll(g geom, s *Style) {
	d, i := hn.d, hn.want
	if i < 0 || g.lh <= 0 || d.h <= 0 {
		return
	}
	hn.want = -1
	if i >= len(hn.list) || d.wrap.on {
		return
	}
	var x0, x1 float32
	side, line, sp := hn.word(i)
	if side >= 0 {
		l := d.cache.line(side, line, s)
		x0, x1 = l.l.Caret(l.runeAt(sp.Start)).X, l.l.Caret(l.runeAt(sp.End)).X
	} else {
		side = 1
	}
	room := g.hroom(side)
	x1 = min(x1, x0+room/2) // 很长的一段：露出开头就行
	if at := d.scrollX[side]; side >= 0 && x0 >= at && x1 <= at+room {
		return
	}
	x := max(0, x0-room/3)
	if x1 <= room {
		x = 0
	}
	d.scrollX = [2]float32{x, x} // 两边横着一起滚
}

// Refocus 把当前的那处改动滚回视图（折起、展开之后）；还没有当前的那处时返回 false。
func (hn *HunkNav) Refocus() bool {
	if hn.cur < 0 {
		return false
	}
	hn.GoTo(hn.cur)
	return true
}

// Show 把当前的那处改动滚进视图；它的第一行已经露着、或者正看着它中间时不动。
func (hn *HunkNav) Show() {
	d, i := hn.d, hn.cur
	if i < 0 || i >= len(hn.list) || d.lh <= 0 || d.h <= 0 {
		return
	}
	top, end := float32(d.wrap.top(hn.row[i]))*d.lh, float32(d.wrap.top(hn.end[i]))*d.lh
	if top >= d.ScrollY && top+d.lh <= d.ScrollY+d.h || top < d.ScrollY && end > d.ScrollY+d.h/2 {
		return
	}
	hn.GoTo(i)
}

// AtLine 是 side（0 旧、1 新）那边第 line 行所在的、或者它后面的第一处改动；都在它前面时是最后一处，没有改动是 -1。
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
// 不然按视口，顶上往下三行以前开始的最后一处（inside 是它还看得见）；一处都没有时是第一处，它要看得见（刚打开），不然是 -1。
func (hn *HunkNav) Current() (cur int, inside bool) {
	d := hn.d
	if len(hn.list) == 0 {
		return -1, false
	}
	if d.lh <= 0 || d.h <= 0 { // 还没画过
		return max(hn.cur, 0), true
	}
	top, bottom := hn.first(), hn.last()
	seen := func(i int) bool { return hn.end[i] > top && hn.row[i] < bottom }
	if hn.cur >= 0 && hn.cur < len(hn.list) && seen(hn.cur) {
		return hn.cur, true
	}
	cur = sort.Search(len(hn.row), func(i int) bool { return hn.row[i] > top+Context }) - 1
	if cur < 0 && seen(0) {
		return 0, true
	}
	return cur, cur >= 0 && seen(cur)
}

// marked 是行号画深的那处改动：当前的那处，看不见时没有（-1）。整个文件就是一处的（新文件、删掉的文件）不标。
func (hn *HunkNav) marked() int {
	if len(hn.list) == 1 && hn.row[0] == 0 && hn.end[0] >= hn.d.nrows() {
		return -1
	}
	if cur, inside := hn.Current(); inside {
		return cur
	}
	return -1
}

// bar 是哪处改动上放那排按钮：指针下的那处；指针不在改动上时是当前的那处（还看得见的话）。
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
	if cur, inside := hn.Current(); inside {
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
