package docs

import (
	"slices"
	"sort"
	"strings"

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
	hs := slices.Clone(t.hunks)
	touched := make([]bool, len(hs))
	for i := range hs {
		h := &hs[i]
		switch {
		case h.NewEnd < lo && h.NewStart < lo:
		case h.NewStart > hi+1:
			h.NewStart += delta
			h.NewEnd += delta
		default:
			touched[i] = true
			h.NewStart = min(h.NewStart, from)
			h.NewEnd = max(h.NewEnd+delta, h.NewStart)
		}
	}
	t.hunks = hs
	t.redo(old.Snapshot(), now, from, to, touched)
	return t.hunks
}

// full 整篇比。
func (t *HunkTracker) full(old, nw text.Snapshot) {
	t.fulls++
	t.hunks = lineHunks(snapLines(old, 0, old.LineCount()), snapLines(nw, 0, nw.LineCount()), 0, 0)
}

// redo 把新文字的 from..to 行（含两头）连同前后几行没改的、碰到的块重比：范围一直放大到没有块跨过它的两头，
// 这样它前后的行在两边是对得上的。
func (t *HunkTracker) redo(old, nw text.Snapshot, from, to int, touched []bool) {
	nNew, nOld := nw.LineCount(), old.LineCount()
	newFrom := max(0, from-hunkPad)
	newTo := min(nNew, to+1+hunkPad)
	for i, h := range t.hunks {
		if touched[i] {
			newFrom = max(0, min(newFrom, h.NewStart-1))
			newTo = min(nNew, max(newTo, h.NewEnd+1))
		}
	}
	for changed := true; changed; {
		changed = false
		for i, h := range t.hunks {
			if touched[i] {
				continue
			}
			if h.NewStart < newFrom && h.NewEnd > newFrom {
				newFrom, changed = h.NewStart, true
			}
			if h.NewStart < newTo && h.NewEnd > newTo {
				newTo, changed = h.NewEnd, true
			}
		}
	}
	if newTo-newFrom > hunkMaxRegion {
		t.full(old, nw)
		return
	}
	// 范围前面、后面的块留着，里面的重比
	var before, after []text.DiffHunk
	beforeDelta, afterDelta := 0, 0
	for i, h := range t.hunks {
		if touched[i] {
			continue
		}
		switch {
		case h.NewEnd <= newFrom && (h.NewStart < newFrom || h.NewStart == h.NewEnd):
			before = append(before, h)
			beforeDelta += (h.OldEnd - h.OldStart) - (h.NewEnd - h.NewStart)
		case h.NewStart >= newTo && (h.NewEnd > newTo || h.NewStart == h.NewEnd):
			after = append(after, h)
			afterDelta += (h.OldEnd - h.OldStart) - (h.NewEnd - h.NewStart)
		}
	}
	oldFrom := newFrom + beforeDelta
	oldTo := nOld - (nNew - newTo) - afterDelta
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
		lo, hi := h.NewStart, h.NewStart
		limLo, limHi := newFrom, newTo-n
		if i > 0 {
			limLo = max(limLo, mid[i-1].NewEnd+1)
		}
		if i+1 < len(mid) {
			limHi = min(limHi, mid[i+1].NewStart-1-n)
		}
		for lo > limLo && nw.Line(lo-1) == nw.Line(lo-1+n) {
			lo--
		}
		for hi < limHi && nw.Line(hi) == nw.Line(hi+n) {
			hi++
		}
		best, bestOver := h.NewStart, overlap(h.NewStart, h.NewEnd, from, to+1)
		for p := lo; p <= hi; p++ {
			if o := overlap(p, p+n, from, to+1); o > bestOver {
				best, bestOver = p, o
			}
		}
		shift := best - h.NewStart
		h.OldStart, h.OldEnd, h.NewStart, h.NewEnd = h.OldStart+shift, h.OldEnd+shift, h.NewStart+shift, h.NewEnd+shift
	}
	t.hunks = mergeHunks(append(append(append([]text.DiffHunk{}, before...), mid...), after...))
}

func overlap(a0, a1, b0, b1 int) int { return max(0, min(a1, b1)-max(a0, b0)) }

// mergeHunks 按位置排好，把挨着的块并成一块。
func mergeHunks(hs []text.DiffHunk) []text.DiffHunk {
	sort.SliceStable(hs, func(i, j int) bool {
		return hs[i].NewStart < hs[j].NewStart || hs[i].NewStart == hs[j].NewStart && hs[i].OldStart < hs[j].OldStart
	})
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

// lineHunks 是两组行的改动块，行号加上 oldFrom、newFrom。
func lineHunks(a, b []string, oldFrom, newFrom int) []text.DiffHunk {
	hs := linediff.Hunks(linediff.Align(a, b))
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
	return strings.Split(s.Slice(s.LineStart(from), s.LineEnd(to-1)), "\n")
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
