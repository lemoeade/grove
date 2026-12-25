package ged

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
)

// 自动换行（Style.Wrap）：长行按那边正文的宽折成几行，一个 Row 占几个“屏幕行”（lh 高的一条）按两边折出来多的那边算
// （统一视图按那一行自己）。tops 是每个 Row 从第几个屏幕行开始的前缀和；没排过的行按字数估（等宽字体，宽字算两格），
// 排出来和估的不一样就重算 tops（看得见的行画的时候都排了，所以看得见的那段是准的；上面没看过的按估的，滚过去时会挪一点）。
// 不换行时 top(i) 就是 i，别的都和原来一样。

// set 开、关自动换行：排好的字作废，滚动位置留在顶上那一行。
func (w *wrapState) set(on bool) {
	d := w.d
	if w.on == on {
		return
	}
	at := -1
	if d.lh > 0 {
		at = w.rowIndex(int(d.ScrollY / d.lh))
	}
	w.on = on
	d.cache.reset()
	w.wrapW = [2]float32{}
	w.redo()
	d.scrollX = [2]float32{}
	if at >= 0 && at < d.nrows() && d.vp.want < 0 {
		w.wrapAt = at // 知道宽了再滚过去（applyWant）
	}
}

// setWidth 按这一帧的版面定两边折行的宽：变了（窗口拉宽、拉窄）排好的字作废。
func (w *wrapState) setWidth(g geom) {
	d := w.d
	var ww [2]float32
	for side := range 2 {
		room := g.paneW[side] - g.textX - 8
		if side == 1 || d.unified { // 右边那格让出概览条
			room = g.paneW[side] - g.textX - g.right - 4
		}
		ww[side] = max(room, 10*g.cw)
	}
	if ww != w.wrapW || g.cw != w.cw {
		w.wrapW, w.cw = ww, g.cw
		d.cache.reset()
		w.redo()
	}
}

// estimate 是 side 那边第 line 行大概折成几行：按显示的格数（制表符展开，宽字两格）乘一个数字的宽。
func (w *wrapState) estimate(side, line int, s *Style) int {
	d := w.d
	if !w.on || w.wrapW[side] <= 0 {
		return 1
	}
	tab := s.tabSize()
	src := clean(d.lines[side][line])
	// 行首的制表符之后没有制表符时，显示的格数最多是行首几格加上字节数（宽字三四个字节才两格），这样都放得下就是
	// 一行，不用一个个字地数（大文件折行时每行都估一次）
	lead := 0
	for lead < len(src) && src[lead] == '\t' {
		lead++
	}
	if strings.IndexByte(src[lead:], '\t') < 0 && float32(lead*tab+len(src)-lead)*w.cw <= w.wrapW[side] {
		return 1
	}
	col := 0
	for _, r := range src {
		switch {
		case r == '\t':
			col += tab - col%tab
		case wide(r):
			col += 2
		default:
			col++
		}
	}
	return max(1, int(math.Ceil(float64(float32(col)*w.cw/w.wrapW[side]))))
}

// wide 是 East Asian 宽字（中日韩、全角标点、表情）：等宽字体里占两格。
func wide(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 ||
		r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe4f || r >= 0xff00 && r <= 0xff60 ||
		r >= 0xffe0 && r <= 0xffe6 || r >= 0x1f300 && r <= 0x1faff || r >= 0x20000 && r < utf8.MaxRune)
}

// lineCount 是 side 那边第 line 行折成几行：排过的按排的，没排过的估。
func (w *wrapState) lineCount(side, line int, s *Style) int {
	d := w.d
	if l := d.cache.peek(side, line); l != nil {
		return l.n
	}
	return w.estimate(side, line, s)
}

// rowLines 是 row 占几个屏幕行；est 时排过的行也按估的算。
func (w *wrapState) rowLines(r Row, s *Style, est bool) int {
	d := w.d
	if r.Kind == Fold {
		return 1
	}
	n := 1
	for side := range 2 {
		if d.unified && side != rowSide(r) {
			continue
		}
		if l := lineOf(r, side); l >= 0 && l < len(d.lines[side]) {
			if est {
				n = max(n, w.estimate(side, l, s))
			} else {
				n = max(n, w.lineCount(side, l, s))
			}
		}
	}
	return n
}

// sums 是显示的每一行占几个屏幕行：est 为真时是按估的折行数算的那份。行变了就重算。s 只用来估（制表符几格）。
func (w *wrapState) sums(s *Style, est bool) *lineSums {
	ls, d := &w.tops, w.d
	if est {
		ls = &w.etops
	}
	if n := d.nrows(); ls.dirty || len(ls.n) != n {
		ls.n, ls.dirty = ls.n[:0], false
		for i := range n {
			ls.n = append(ls.n, int32(w.rowLines(d.row(i), s, est)))
		}
		ls.build()
	}
	return ls
}

// redo 让每行占几个屏幕行下次用到时重算。
func (w *wrapState) redo() { w.tops.dirty, w.etops.dirty = true, true }

// diffSearch 在非单栏 rows 里二分定位 side 那边包含或达到 line 的第一行下标（含 Fold）。
func (d *diffLayer) diffSearch(side, line int) int {
	return sort.Search(len(d.rows), func(k int) bool {
		r := d.rows[k]
		if r.Kind == Fold {
			return lineOf(r, side)+r.N > line
		}
		if l := lineOf(r, side); l >= 0 {
			return l >= line
		}
		h := d.nav.at(k)
		if h < 0 {
			return false
		}
		hk := d.nav.list[h]
		if side == 0 {
			return hk.OldEnd > line
		}
		if d.unified {
			return hk.NewStart > line
		}
		return hk.NewEnd > line
	})
}

// diffRow 是 side 那边第 line 行在当前 rows 里的下标（没有或折起来了为 -1），单栏与 Diff（并排、统一）均为 O(log N)。
func (d *diffLayer) diffRow(side, line int) int {
	if d.plain {
		return d.plainRow(line)
	}
	i := d.diffSearch(side, line)
	if i < len(d.rows) && d.rows[i].Kind != Fold && lineOf(d.rows[i], side) == line {
		return i
	}
	return -1
}

// shaped 是 side 那边第 line 行刚排出来，折的行数和估的不一样：单栏和 Diff 都在 tops 里单行 O(log N) 更新。
func (w *wrapState) shaped(side, line int, s *Style) {
	d := w.d
	if w.tops.dirty || len(w.tops.n) != d.nrows() {
		w.tops.dirty = true
		return
	}
	if i := d.diffRow(side, line); i >= 0 {
		w.tops.set(i, int32(w.rowLines(d.row(i), s, false)))
	}
}

// edited 在单栏改了字、没有折叠（行就是 Row）时只换 tops、etops 里改了的那几行；本来就要重算的照旧整个重算。
func (w *wrapState) edited(e lineEdit) {
	if !w.on {
		return
	}
	for _, est := range []bool{false, true} {
		ls := &w.tops
		if est {
			ls = &w.etops
		}
		if ls.dirty || len(ls.n)-e.del+e.add != w.d.nrows() {
			ls.dirty = true
			continue
		}
		if e.del != e.add {
			ls.splice(e.at, e.del, e.add)
		}
		for i := e.at; i < e.at+e.add; i++ {
			ls.set(i, int32(w.rowLines(w.d.row(i), &w.d.style, est)))
		}
	}
}

// top 是 rows[i] 从第几个屏幕行开始（i 可以是 len(rows)：总共几个屏幕行）。
func (w *wrapState) top(i int) int {
	if !w.on {
		return i
	}
	return w.sums(&w.d.style, false).sum(i)
}

// etop 同 top，但每行都按估的折行数算：只看字和宽，不看排没排过，所以滚动时不变（RowOf / LineAtRow 用）。
func (w *wrapState) etop(i int) int {
	if !w.on {
		return i
	}
	return w.sums(&w.d.style, true).sum(i)
}

// rowIndex 是第 v 个屏幕行在哪个 Row 里；过了最后一行是 len(rows)。
func (w *wrapState) rowIndex(v int) int {
	d := w.d
	if !w.on {
		return max(0, min(v, d.nrows()))
	}
	return w.sums(&d.style, false).find(v)
}

// rowH 是 rows[i] 画出来多高：折行时先把它两边排了（排了才知道折成几行）。
func (w *wrapState) rowH(i int, s *Style, g geom) float32 {
	d := w.d
	if !w.on {
		return g.lh
	}
	r := d.row(i)
	for side := range 2 {
		if d.unified && side != rowSide(r) {
			continue
		}
		if l := lineOf(r, side); l >= 0 && r.Kind != Fold {
			d.cache.line(side, l, s)
		}
	}
	return float32(w.top(i+1)-w.top(i)) * g.lh
}

// caretRow 是第 off 个字节前的光标在折出来的第几行。
func (l *lineLayout) caretRow(off int) int { return l.rowOf(off, false) }

// rowOf 同 caretRow；tail 见 selection：off 在折行处时算上一行的尾，不算下一行的头。
func (l *lineLayout) rowOf(off int, tail bool) int {
	if l.n <= 1 || l.lt <= 0 {
		return 0
	}
	return min(l.n-1, l.l.row(l.runeAt(off), tail))
}

// rowSpan 是折出来的第 k 行的字从哪到哪；tail 是光标放在 to 上时要画在这一行的尾（to 也是下一行的头）。
func (l *lineLayout) rowSpan(k int) (from, to int, tail bool) {
	a, b := l.l.span(k)
	from = sort.Search(l.size(), func(i int) bool { return int(l.runes[i]) >= a })
	to = sort.Search(l.size(), func(i int) bool { return int(l.runes[i+1]) > b }) // 折在展开的制表符中间时停在它前面
	return from, to, l.rowOf(to, false) > k
}

// indexOnRow 是折出来的第 k 行里横着在 x 的位置（第几个字节前）；tail 同 rowSpan。
func (l *lineLayout) indexOnRow(k int, x float32) (off int, tail bool) {
	off = l.byteAt(l.l.IndexAt(wui.Point{X: max(x, 0), Y: (float32(k) + 0.5) * l.lt}))
	return off, l.rowOf(off, false) > k
}

// RowTop 是 rows[i] 的顶在整个内容里的 y（上一帧的行高；i 可以是 len(rows)）。给测试用。
func (d *Diff) RowTop(i int) float32 { return float32(d.wrap.top(i)) * d.lh }
