package ged

import (
	"cmp"
	"slices"
	"sort"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 单栏编辑器的改动竖条（Style.Changes）和诊断的波浪线（Style.Squiggles）。

// changeW 是改动竖条多宽：紧挨着行号右边、折叠箭头左边。
const changeW = 3

// paintChange 画第 line 行行号右边的改动竖条；删的画在删掉的地方下面那一行的顶上（最后一行后面删的画在最后一行底下）。
func (d *diffLayer) paintChange(p *wui.Painter, x0, y, h float32, line int, g geom, s *Style) {
	cs := s.Changes
	if len(cs) == 0 {
		return
	}
	x := x0 + g.numR + 4
	k := sort.Search(len(cs), func(i int) bool { return cs[i].End > line || cs[i].Start >= line })
	for ; k < len(cs) && cs[k].Start <= line+1; k++ {
		c := cs[k]
		switch {
		case c.Kind == ChangeDeleted && c.Start == line:
			deletedMark(p, x, y, g.lh, s.Code.Deleted)
		case c.Kind == ChangeDeleted && c.Start == line+1 && line+1 == len(d.lines[1]):
			deletedMark(p, x, y+h, g.lh, s.Code.Deleted)
		case c.Kind != ChangeDeleted && c.Start <= line && line < c.End:
			col := s.Code.Added
			if c.Kind == ChangeModified {
				col = s.Code.Modified
			}
			p.Fill(wui.Rect{X: x, Y: y, W: changeW, H: h}, col, 0)
		}
	}
}

// deletedMark 是删掉的行留下的记号：行与行之间朝右的红三角（VS Code 那样）。
func deletedMark(p *wui.Painter, x, y, lh float32, c style.Color) {
	k := min(lh*0.25, 4)
	pts := [4][2]float32{{x, y - k}, {x + k + 1, y}, {x, y + k}, {x, y - k}}
	p.StrokePolyline(pts[:], 1.5, c)
	p.Fill(wui.Rect{X: x, Y: y - k/2, W: k * 0.6, H: k}, c, 0)
}

func cmpSquiggle(a, b Squiggle) int {
	return cmp.Or(cmp.Compare(a.AL, b.AL), cmp.Compare(a.BL, b.BL))
}

// prepMarks 每帧画之前保证诊断波浪线（按 AL 升序）和行尾淡字（按 Line 升序）有序并写入 g，
// 通过 lc.marks 按 (ptr, len, first, last) 缓存排序结果与前缀最大 BL（lc.sqMax），
// 稳态帧零分配、不重排、也不拷贝整个 Style。
func prepMarks(g *geom, s *Style, lc *layoutCache) {
	mm := &lc.marks
	sq := s.Squiggles
	if n := len(sq); n == 0 {
		mm.sqPtr, mm.sqLen, mm.squiggles = nil, 0, nil
		g.squiggles, g.sqMax = nil, nil
	} else {
		ptr := unsafe.SliceData(sq)
		first, last := sq[0], sq[n-1]
		if mm.sqPtr == ptr && mm.sqLen == n && mm.sqFirst == first && mm.sqLast == last && len(lc.sqMax) == n {
			if mm.squiggles != nil {
				g.squiggles = mm.squiggles
			} else {
				g.squiggles = sq
			}
			g.sqMax = lc.sqMax
		} else {
			sorted := sq
			if n > 1 && !slices.IsSortedFunc(sq, cmpSquiggle) {
				sorted = slices.Clone(sq)
				slices.SortFunc(sorted, cmpSquiggle)
				mm.squiggles = sorted
			} else {
				mm.squiggles = nil
			}
			var maxBL []int
			if cap(lc.sqMax) >= n {
				maxBL = lc.sqMax[:n]
			} else {
				maxBL = make([]int, n)
			}
			hi := -1
			for i, q := range sorted {
				hi = max(hi, q.BL)
				maxBL[i] = hi
			}
			lc.sqMax = maxBL
			mm.sqPtr, mm.sqLen, mm.sqFirst, mm.sqLast = ptr, n, first, last
			g.squiggles, g.sqMax = sorted, maxBL
		}
	}

	ns := s.Notes
	if n := len(ns); n == 0 {
		mm.ntPtr, mm.ntLen, mm.notes = nil, 0, nil
		g.notes = nil
	} else {
		ptr := unsafe.SliceData(ns)
		first, last := ns[0], ns[n-1]
		if mm.ntPtr == ptr && mm.ntLen == n && mm.ntFirst == first && mm.ntLast == last {
			if mm.notes != nil {
				g.notes = mm.notes
			} else {
				g.notes = ns
			}
		} else {
			sorted := ns
			if n > 1 && !slices.IsSortedFunc(ns, func(a, b Note) int { return cmp.Compare(a.Line, b.Line) }) {
				sorted = slices.Clone(ns)
				slices.SortFunc(sorted, func(a, b Note) int { return cmp.Compare(a.Line, b.Line) })
				mm.notes = sorted
			} else {
				mm.notes = nil
			}
			mm.ntPtr, mm.ntLen, mm.ntFirst, mm.ntLast = ptr, n, first, last
			g.notes = sorted
		}
	}
}

// paintSquiggles 画第 line 行上诊断的波浪线（在字的下沿）。g.squiggles 已按 AL 升序，二分跳到可能覆盖 line 的位置。
func (d *diffLayer) paintSquiggles(p *wui.Painter, l *lineLayout, line int, sx, y float32, g geom, s *Style) {
	sq := g.squiggles
	if sq == nil {
		sq = s.Squiggles
	}
	if len(sq) == 0 || !l.l.ok() {
		return
	}
	// 用 g.sqMax（前缀最大 BL）二分跳过所有在 line 之前已结束的诊断；未构建索引时直接二分 AL（或按单行定位）。
	k := 0
	if len(g.sqMax) == len(sq) {
		k = sort.Search(len(sq), func(i int) bool { return g.sqMax[i] >= line })
	} else {
		k = sort.Search(len(sq), func(i int) bool { return sq[i].BL >= line || sq[i].AL >= line })
	}
	if k >= len(sq) || sq[k].AL > line {
		return
	}
	text := clean(d.lines[1][line])
	for ; k < len(sq) && sq[k].AL <= line; k++ {
		q := sq[k]
		if q.BL < line {
			continue
		}
		a, b := 0, len(text)
		if q.AL == line {
			a = q.AO
		}
		if q.BL == line {
			b = q.BO
		}
		a, b = min(max(a, 0), len(text)), min(max(b, 0), len(text))
		if b <= a { // 一个点：画到这个词的末尾，至少一个字（行尾时往前退一个）
			b = a
			for b < len(text) {
				r, w := utf8.DecodeRuneInString(text[b:])
				if b > a && !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
					break
				}
				b += w
			}
			if b == a && a > 0 {
				_, w := utf8.DecodeLastRuneInString(text[:a])
				a -= w
			}
			if b == a {
				b = a + 1 // 空行：画一个字宽
			}
		}
		lo, hi := l.runeAt(a), l.runeAt(b)
		if hi > lo {
			l.eachRect(a, b, y, g.lh, func(rx, ry, rw float32) {
				squiggle(p, sx+rx, sx+rx+max(rw, 2), ry+g.lh-2.5, q.Color)
			})
		} else {
			cr := l.l.Caret(lo)
			squiggle(p, sx+cr.X, sx+cr.X+max(g.cw, 2), l.lineY(y, g.lh, cr.Y)+g.lh-2.5, q.Color)
		}
	}
}

// squiggle 是 x0 到 x1 之间、以 y 为中线的一道波浪线（每 4 pt 一个来回）；常见长度走栈上数组零分配。
func squiggle(p *wui.Painter, x0, x1, y float32, c style.Color) {
	const step, amp = 2, 1.2
	var stack [64][2]float32
	pts := stack[:0]
	if need := int((x1-x0)/step) + 2; need > len(stack) {
		pts = make([][2]float32, 0, need)
	}
	up := true
	for x := x0; ; x += step {
		if x > x1 {
			x = x1
		}
		dy := float32(amp)
		if up {
			dy = -amp
		}
		pts = append(pts, [2]float32{x, y + dy})
		up = !up
		if x >= x1 {
			break
		}
	}
	p.StrokePolyline(pts, 1, c)
}

// paintNotes 画第 line 行行尾后面的淡字（g.notes 已按 Line 升序，二分查找；走排字缓存避免每帧调用 CoreText）。
func paintNotes(p *wui.Painter, lc *layoutCache, l *lineLayout, line int, sx, y float32, g geom, s *Style) {
	ns := g.notes
	if ns == nil {
		ns = s.Notes
	}
	if len(ns) == 0 || !l.l.ok() {
		return
	}
	k := sort.Search(len(ns), func(i int) bool { return ns[i].Line >= line })
	for ; k < len(ns) && ns[k].Line == line; k++ {
		n := ns[k]
		if n.Text == "" {
			continue
		}
		cr := l.l.Caret(l.runeAt(int(l.srcLen)))
		base := l.lineY(y, g.lh, cr.Y) + (g.lh-(g.asc+g.desc))/2 + g.asc
		p.Glyphs(lc.shapeCached(n.Text, s.Font), sx+cr.X, base, s.NoteColor)
	}
}

// paintMarks 画第 line 行上的 Style.LineMarks（找到的字那样的底，在选中的字下面）。
func (d *diffLayer) paintMarks(p *wui.Painter, l *lineLayout, line int, sx, y float32, g geom, s *Style) {
	if s.LineMarks == nil || !l.l.ok() {
		return
	}
	for _, m := range s.LineMarks(line) {
		l.eachRect(m.Start, m.End, y, g.lh, func(rx, ry, rw float32) {
			p.Fill(wui.Rect{X: sx + rx, Y: ry + 1, W: rw, H: g.lh - 2}, m.Color, 2)
		})
	}
}
