package docs

import (
	"sort"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// 改动块的增量：文件标签和 HEAD 比的改动（编辑器装订线上的改动条、就地卡）每帧都要，大文件每敲一个键整篇重比
// 会掉帧。HunkTracker 记着上次比的那一版新文字和块；新文字改了，拿两版比出改了哪几行（diffRevs：前后相同的部分
// 之外），只把那几行连同前后几行没改的、碰到的块重比一遍（和 mygo 原来的 diffModel 同一个办法）。旧文字改了、
// 换了缓冲区、有一边是空的才整篇重比。
//
// 行按 git 的分法：空文字没有行；以换行结尾的文字后面多一行空的（编辑器里能把光标放上去的那行）。

const (
	hunkPad       = 3     // 改动前后一起重比几行没改的
	hunkMaxRegion = 20000 // 重比的超过这么多行就整篇比
)

// HunkTracker 记着一对缓冲区上次比出的改动块。零值能用。
type HunkTracker struct {
	old, new *text.Buffer
	oldVer   uint64
	prev     text.Snapshot // 上次比的那一版新文字
	ok       bool
	hunks    []text.DiffHunk
	fulls    int
}

// Fulls 是到现在整篇比过几次（测试看打字时是不是一直增量）。
func (t *HunkTracker) Fulls() int { return t.fulls }

// Hunks 是 old 和 nw 现在的改动块（行号从 0 起）。返回的切片之后不会被改。
func (t *HunkTracker) Hunks(old, nw *text.Buffer) []text.DiffHunk {
	ov := old.Version()
	now := nw.Snapshot()
	if t.ok && t.old == old && t.new == nw && t.oldVer == ov && now.Version() == t.prev.Version() {
		return t.hunks
	}
	if !t.ok || t.old != old || t.new != nw || t.oldVer != ov || now.Len() == 0 || t.prev.Len() == 0 || old.Len() == 0 {
		t.old, t.new, t.oldVer, t.ok = old, nw, ov, true
		t.prev = now
		t.full(old.Snapshot(), now)
		return t.hunks
	}
	prev := t.prev
	t.prev = now
	r := diffSnapRevs(prev, now)
	if r.pre == r.oldEnd && r.pre == r.newEnd {
		return t.hunks // 撤销又重做回同样的字
	}
	// 改动替换了上一版的 lo..hi 行，成了这一版的 from..to 行（都含两头）；后面的块跟着挪 delta 行。
	// 挨着改动的块也算碰到：在删掉的地方又打回那几行，可能就是原来那几行，一起重比。
	lo, hi := prev.LineOf(r.pre), prev.LineOf(r.oldEnd)
	from, to := now.LineOf(r.pre), now.LineOf(r.newEnd)
	delta := (to - from) - (hi - lo)
	t.redo(old.Snapshot(), now, lo, hi, from, to, delta)
	return t.hunks
}

// full 整篇比。
func (t *HunkTracker) full(old, nw text.Snapshot) {
	t.fulls++
	t.hunks = lineHunks(snapLines(old, 0, old.LineCount()), snapLines(nw, 0, nw.LineCount()), 0, 0)
}

// redo 把新文字的 from..to 行（含两头）连同前后几行没改的、碰到的块重比：范围放大到没有块跨过它的两头，
// 这样它前后的行在两边是对得上的。原有块按新文件行号严格递增且互不重叠，用二分定位并在一次遍历中拼回。
func (t *HunkTracker) redo(old, nw text.Snapshot, lo, hi, from, to, delta int) {
	hs := t.hunks
	// [0, t0) 在改动前，[t0, t1) 碰到了改动，[t1, len(hs)) 在改动后（平移 delta）
	t0 := sort.Search(len(hs), func(i int) bool { return hs[i].NewEnd >= lo })
	t1 := t0 + sort.Search(len(hs)-t0, func(i int) bool { return hs[t0+i].NewStart > hi+1 })

	nNew, nOld := nw.LineCount(), old.LineCount()
	newFrom := max(0, from-hunkPad)
	newTo := min(nNew, to+1+hunkPad)
	for _, h := range hs[t0:t1] {
		ns := min(h.NewStart, from)
		ne := max(h.NewEnd+delta, ns)
		newFrom = max(0, min(newFrom, ns-1))
		newTo = min(nNew, max(newTo, ne+1))
	}
	// 前后未碰到的块互不重叠且有序：最多各有一个块跨过 newFrom / newTo，二分一次即定。
	bEnd := sort.Search(t0, func(i int) bool { return hs[i].NewEnd > newFrom })
	if bEnd < t0 && hs[bEnd].NewStart < newFrom {
		newFrom = hs[bEnd].NewStart
	}
	aOff := sort.Search(len(hs)-t1, func(i int) bool { return hs[t1+i].NewEnd+delta > newTo })
	if t1+aOff < len(hs) && hs[t1+aOff].NewStart+delta < newTo {
		newTo = hs[t1+aOff].NewEnd + delta
	}
	if newTo-newFrom > hunkMaxRegion {
		t.full(old, nw)
		return
	}
	// 范围前面留 hs[:bEnd]，后面留 hs[aStart:]（平移 delta）；前后净行差可直接从相邻块端点 O(1) 得到。
	aStart := t1 + sort.Search(len(hs)-t1, func(i int) bool { return hs[t1+i].NewStart+delta >= newTo })
	oldFrom := newFrom
	if bEnd > 0 {
		oldFrom = newFrom + (hs[bEnd-1].OldEnd - hs[bEnd-1].NewEnd)
	}
	oldTo := nOld - (nNew - newTo)
	if aStart < len(hs) {
		oldTo = newTo + (hs[aStart].OldStart - (hs[aStart].NewStart + delta))
	}
	if oldFrom < 0 || oldTo < oldFrom || oldTo > nOld {
		t.full(old, nw)
		return
	}
	mid := lineHunks(snapLines(old, oldFrom, oldTo), snapLines(nw, newFrom, newTo), oldFrom, newFrom)
	// 插进来的行在好几处都说得通（一堆空行里多一行空的）时，标在改的那里：回车开出来的那行是加的
	for i := range mid {
		h := &mid[i]
		if h.OldStart != h.OldEnd {
			continue
		}
		n := h.NewEnd - h.NewStart
		sl, sh := h.NewStart, h.NewStart
		limLo, limHi := newFrom, newTo-n
		if i > 0 {
			limLo = max(limLo, mid[i-1].NewEnd+1)
		}
		if i+1 < len(mid) {
			limHi = min(limHi, mid[i+1].NewStart-1-n)
		}
		for sl > limLo && nw.Line(sl-1) == nw.Line(sl-1+n) {
			sl--
		}
		for sh < limHi && nw.Line(sh) == nw.Line(sh+n) {
			sh++
		}
		best, bestOver := h.NewStart, overlap(h.NewStart, h.NewEnd, from, to+1)
		for p := sl; p <= sh; p++ {
			if o := overlap(p, p+n, from, to+1); o > bestOver {
				best, bestOver = p, o
			}
		}
		shift := best - h.NewStart
		h.OldStart, h.OldEnd, h.NewStart, h.NewEnd = h.OldStart+shift, h.OldEnd+shift, h.NewStart+shift, h.NewEnd+shift
	}
	// before、mid、after 三段已按顺序排好，单次预分配拼出并合并挨着的块。
	out := make([]text.DiffHunk, 0, bEnd+len(mid)+(len(hs)-aStart))
	appendMerged := func(h text.DiffHunk) {
		if h.OldStart == h.OldEnd && h.NewStart == h.NewEnd {
			return
		}
		if n := len(out); n > 0 && out[n-1].OldEnd == h.OldStart && out[n-1].NewEnd == h.NewStart {
			out[n-1].OldEnd, out[n-1].NewEnd = h.OldEnd, h.NewEnd
			return
		}
		out = append(out, h)
	}
	out = append(out, hs[:bEnd]...)
	for _, h := range mid {
		appendMerged(h)
	}
	if aStart < len(hs) {
		h := hs[aStart]
		h.NewStart += delta
		h.NewEnd += delta
		appendMerged(h)
		for _, h := range hs[aStart+1:] {
			h.NewStart += delta
			h.NewEnd += delta
			out = append(out, h)
		}
	}
	t.hunks = out
}

func overlap(a0, a1, b0, b1 int) int { return max(0, min(a1, b1)-max(a0, b0)) }

// lineHunks 是两组行的改动块，行号加上 oldFrom、newFrom。
func lineHunks(a, b []string, oldFrom, newFrom int) []text.DiffHunk {
	hs := linediff.DiffHunks(a, b, false)
	if len(hs) == 0 {
		return nil
	}
	out := make([]text.DiffHunk, len(hs))
	for i, h := range hs {
		out[i] = text.DiffHunk{OldStart: h.OldStart + oldFrom, OldEnd: h.OldEnd + oldFrom, NewStart: h.NewStart + newFrom, NewEnd: h.NewEnd + newFrom}
	}
	return out
}

// snapLines 是 s 的 from..to 行（不含 to，不带换行）；空文字没有行。
func snapLines(s text.Snapshot, from, to int) []string {
	if from >= to || s.Len() == 0 {
		return nil
	}
	return text.LinesRange(s, from, to)
}

// RevertHunk 把缓冲区 nw 里的改动块 h 换回 old 里那几行（一步，进撤销）。
func RevertHunk(old, nw *text.Buffer, h text.DiffHunk) {
	nw.Edit(RevertHunkEdit(old.Snapshot(), nw.Snapshot(), h))
}

// RevertHunkEdit 是把新文字 nw 里的改动块 h 换回旧文字 old 里那几行的编辑。
func RevertHunkEdit(old, nw text.Snapshot, h text.DiffHunk) text.Edit {
	s := ""
	if h.OldEnd > h.OldStart {
		s = old.Slice(old.LineStart(h.OldStart), old.LineEnd(h.OldEnd-1))
	}
	n := nw.LineCount()
	switch {
	case h.NewEnd > h.NewStart && h.OldEnd > h.OldStart:
		return text.Edit{Start: nw.LineStart(h.NewStart), End: nw.LineEnd(h.NewEnd - 1), Text: s}
	case h.NewEnd > h.NewStart:
		// 加的行连着换行一起去掉：它们自己的，在末尾的是前面那个
		switch {
		case h.NewEnd < n:
			return text.Edit{Start: nw.LineStart(h.NewStart), End: nw.LineStart(h.NewEnd)}
		case h.NewStart > 0:
			return text.Edit{Start: nw.LineEnd(h.NewStart - 1), End: nw.Len()}
		}
		return text.Edit{Start: 0, End: nw.Len()}
	case h.NewStart < n:
		at := nw.LineStart(h.NewStart)
		return text.Edit{Start: at, End: at, Text: s + "\n"}
	}
	return text.Edit{Start: nw.Len(), End: nw.Len(), Text: "\n" + s}
}
