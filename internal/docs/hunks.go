package docs

import (
	"slices"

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
	r := diffRevs(prev, now)
	if r.pre == r.oldEnd && r.pre == r.newEnd {
		return t.hunks // 撤销又重做回同样的字
	}
	// 改动替换了上一版的 lo..hi 行，成了这一版的 from..to 行（都含两头）；后面的块跟着挪 delta 行。
	// 挨着改动的块也算碰到：在删掉的地方又打回那几行，可能就是原来那几行，一起重比。
	lo, hi := prev.LineOf(r.pre), prev.LineOf(r.oldEnd)
	from, to := now.LineOf(r.pre), now.LineOf(r.newEnd)
	delta := (to - from) - (hi - lo)
	t.redo(old.Snapshot(), now, lo, hi, from, to, delta)
	if len(t.hunks) > 0 && backToOld(old.Snapshot(), now, t.hunks) {
		// 只重比了改动附近：重复的行里（空行、一样的行）前面留下的块和这次比出的块各自都对，合起来却是这头加几行、
		// 那头删一样的几行，文字其实和旧的一样了（多半是撤销回去的）。一样就是没有块。
		t.hunks = nil
	}
	return t.hunks
}

// backToOld 是 nw 和 old 的文字一样了；hs 是它们之间对得上的块，不空。块外面的行本来就一样，长度、行数一样时只按字节
// 比第一块到最后一块之间那一段：平常就是改动附近的几行，不整篇比。
func backToOld(old, nw text.Snapshot, hs []text.DiffHunk) bool {
	if old.Len() != nw.Len() || old.LineCount() != nw.LineCount() {
		return false
	}
	from, to := nw.Len(), nw.Len()
	if l := hs[0].NewStart; l < nw.LineCount() {
		from = nw.LineStart(l)
	}
	if l := hs[len(hs)-1].NewEnd; l < nw.LineCount() {
		to = nw.LineStart(l)
	}
	part := func(s text.Snapshot) (out []string) {
		s.Chunks(from, to, func(c string) bool {
			if c != "" {
				out = append(out, c)
			}
			return true
		})
		return out
	}
	pre, _ := linediff.Ends(part(old), part(nw))
	return pre == to-from
}

// full 整篇比。
func (t *HunkTracker) full(old, nw text.Snapshot) {
	t.fulls++
	t.hunks = lineHunks(snapLines(old, 0, old.LineCount()), snapLines(nw, 0, nw.LineCount()), 0, 0)
}

// redo 把新文字的 from..to 行（含两头，上一版是 lo..hi，后面的行都挪了 delta）连同前后几行没改的、碰到的块重比：
// 范围放大到没有块跨过它的两头，这样它前后的行在两边是对得上的。块按行号排好、互不重叠。
func (t *HunkTracker) redo(old, nw text.Snapshot, lo, hi, from, to, delta int) {
	nNew, nOld := nw.LineCount(), old.LineCount()
	newFrom, newTo := max(0, from-hunkPad), min(nNew, to+1+hunkPad)
	var before, after []text.DiffHunk // 在改动前面、后面的
	for _, h := range t.hunks {
		switch {
		case h.NewEnd < lo:
			before = append(before, h)
		case h.NewStart > hi+1:
			h.NewStart, h.NewEnd = h.NewStart+delta, h.NewEnd+delta
			after = append(after, h)
		default:
			newFrom = max(0, min(newFrom, h.NewStart-1))
			newTo = min(nNew, max(newTo, h.NewEnd+delta+1))
		}
	}
	for n := len(before); n > 0 && before[n-1].NewEnd >= newFrom; n-- {
		newFrom, before = min(newFrom, before[n-1].NewStart), before[:n-1]
	}
	for len(after) > 0 && after[0].NewStart <= newTo {
		newTo, after = max(newTo, after[0].NewEnd), after[1:]
	}
	if newTo-newFrom > hunkMaxRegion {
		t.full(old, nw)
		return
	}
	// 范围两头在旧文字的哪一行：看挨着的块，没有的从头尾数
	oldFrom, oldTo := newFrom, nOld-(nNew-newTo)
	if n := len(before); n > 0 {
		oldFrom += before[n-1].OldEnd - before[n-1].NewEnd
	}
	if len(after) > 0 {
		oldTo = newTo + after[0].OldStart - after[0].NewStart
	}
	if oldFrom < 0 || oldTo < oldFrom || oldTo > nOld {
		t.full(old, nw)
		return
	}
	mid := lineHunks(snapLines(old, oldFrom, oldTo), snapLines(nw, newFrom, newTo), oldFrom, newFrom)
	slideHunks(mid, nw, newFrom, newTo, from, to+1)
	t.hunks = mergeHunks(slices.Concat(before, mid, after))
}

// slideHunks 挪一挪 hs（[first, last) 行里重比出来的块）里只加了行的块：插进来的行在好几处都说得通时（一堆空行里多一行
// 空的）标在改的 [from, to) 行那里，回车开出来的那行是加的。
func slideHunks(hs []text.DiffHunk, nw text.Snapshot, first, last, from, to int) {
	for i := range hs {
		h := &hs[i]
		if h.OldStart != h.OldEnd {
			continue
		}
		n := h.NewEnd - h.NewStart
		lo, hi := h.NewStart, h.NewStart // 能挪到 lo..hi，不碰前后的块
		minLo, maxHi := first, last-n
		if i > 0 {
			minLo = max(minLo, hs[i-1].NewEnd+1)
		}
		if i+1 < len(hs) {
			maxHi = min(maxHi, hs[i+1].NewStart-1-n)
		}
		for lo > minLo && nw.Line(lo-1) == nw.Line(lo-1+n) {
			lo--
		}
		for hi < maxHi && nw.Line(hi) == nw.Line(hi+n) {
			hi++
		}
		best := h.NewStart
		for p := lo; p <= hi; p++ {
			if overlap(p, p+n, from, to) > overlap(best, best+n, from, to) {
				best = p
			}
		}
		d := best - h.NewStart
		h.OldStart, h.OldEnd, h.NewStart, h.NewEnd = h.OldStart+d, h.OldEnd+d, h.NewStart+d, h.NewEnd+d
	}
}

// mergeHunks 把挨着的块并成一块，去掉空的；hs 按行号排好，就地改。
func mergeHunks(hs []text.DiffHunk) []text.DiffHunk {
	out := hs[:0]
	for _, h := range hs {
		if h.OldStart == h.OldEnd && h.NewStart == h.NewEnd {
			continue
		}
		if n := len(out); n > 0 && out[n-1].OldEnd == h.OldStart && out[n-1].NewEnd == h.NewStart {
			out[n-1].OldEnd, out[n-1].NewEnd = h.OldEnd, h.NewEnd
			continue
		}
		out = append(out, h)
	}
	return out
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
	case nw.Len() == 0 && h.OldStart == 0 && h.OldEnd == old.LineCount():
		// 新的一边空了、旧的整篇都在这一块里（HunkTracker 的分法：空文字没有行，LineCount 却是 1）：
		// 换回的就是旧的整篇，不再添换行
		return text.Edit{Text: s}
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
