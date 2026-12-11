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
	w.topsDirty, w.etopsDirty = true, true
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
	if ww != w.wrapW {
		w.wrapW = ww
		d.cache.reset()
		w.topsDirty, w.etopsDirty = true, true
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
	cw := charWidth(s.Font)
	// 快路：行首的制表符之后没有制表符时，显示的格数最多是行首几格加上字节数（宽字三四个字节才两格），
	// 这样都放得下就是一行，不用一个个字地数（大文件折行时每行都估一次）
	lead := 0
	for lead < len(src) && src[lead] == '\t' {
		lead++
	}
	if strings.IndexByte(src[lead:], '\t') < 0 && float32(lead*tab+len(src)-lead)*cw <= w.wrapW[side] {
		return 1
	}
	// ASCII 字节快路：遇到首个非 ASCII 字节再切回 rune 解码与宽字符判定
	col := lead * tab
	for i := lead; i < len(src); i++ {
		c := src[i]
		if c == '\t' {
			col += tab - col%tab
		} else if c < 0x80 {
			col++
		} else {
			for _, r := range src[i:] {
				switch {
				case r == '\t':
					col += tab - col%tab
				case wide(r):
					col += 2
				default:
					col++
				}
			}
			break
		}
	}
	return max(1, int(math.Ceil(float64(float32(col)*cw/w.wrapW[side]))))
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

// buildTops 重算 tops。s 只用来估（制表符几格、字体）；排过的行不用它。
func (w *wrapState) buildTops(s *Style) {
	d := w.d
	n := d.nrows()
	w.tops.n = growTo(w.tops.n, n)
	for ri := range n {
		w.tops.n[ri] = int32(w.rowLines(d.row(ri), s, false))
	}
	w.tops.build()
	w.topsDirty = false
}

func growTo(s []int32, n int) []int32 {
	if cap(s) < n {
		return make([]int32, n)
	}
	return s[:n]
}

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
	if w.topsDirty || w.tops.len() != d.nrows() {
		w.topsDirty = true
		return
	}
	if i := d.diffRow(side, line); i >= 0 {
		w.tops.set(i, int32(w.rowLines(d.row(i), s, false)))
	}
}

// wrapEdit 是单栏改了字：从第 at 行起旧的 del 行换成了新的 add 行，前后别的行原样。
type wrapEdit struct{ at, del, add int }

// edited 在单栏改了字、没有折叠（行就是 Row）时只换 tops、etops 里改了的那几行：
// 行数未变（del == add）直接 O(log N) 单点更新树状数组，不触发 O(N) 重建；
// 行数变化时原地 splice 并重建；本来就要重算或行数对不上的照旧整个重算。
func (w *wrapState) edited(e wrapEdit) {
	d := w.d
	s := &d.style
	n := d.nrows()
	for k, ls := range [2]*lineSums{&w.tops, &w.etops} {
		dirty := &w.topsDirty
		if k == 1 {
			dirty = &w.etopsDirty
		}
		if !w.on || *dirty || ls.len()-e.del+e.add != n || e.at+e.del > ls.len() {
			*dirty = true
			continue
		}
		if e.del != e.add {
			ls.splice(e.at, e.del, e.add)
		}
		for i := e.at; i < e.at+e.add; i++ {
			ls.set(i, int32(w.rowLines(d.row(i), s, k == 1)))
		}
	}
}

// top 是 rows[i] 从第几个屏幕行开始（i 可以是 len(rows)：总共几个屏幕行）。
func (w *wrapState) top(i int) int {
	if !w.on {
		return i
	}
	w.ensureTops()
	return w.tops.sum(i)
}

// etop 同 top，但每行都按估的折行数算：只看字和宽，不看排没排过，所以滚动时不变（RowOf / LineAtRow 用）。
func (w *wrapState) etop(i int) int {
	if !w.on {
		return i
	}
	w.ensureETops()
	return w.etops.sum(i)
}

func (w *wrapState) ensureETops() {
	d := w.d
	if !w.etopsDirty && w.etops.len() == d.nrows() {
		return
	}
	s := &d.style
	n := d.nrows()
	w.etops.n = growTo(w.etops.n, n)
	for ri := range n {
		w.etops.n[ri] = int32(w.rowLines(d.row(ri), s, true))
	}
	w.etops.build()
	w.etopsDirty = false
}

// rowIndex 是第 v 个屏幕行在哪个 Row 里；过了最后一行是 len(rows)。
func (w *wrapState) rowIndex(v int) int {
	d := w.d
	if !w.on {
		return max(0, min(v, d.nrows()))
	}
	w.ensureTops()
	return w.tops.find(v)
}

func (w *wrapState) ensureTops() {
	d := w.d
	if w.topsDirty || w.tops.len() != d.nrows() {
		w.buildTops(&d.style)
	}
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
func (l *lineLayout) caretRow(off int) int {
	if l.n <= 1 || l.lt <= 0 {
		return 0
	}
	c := l.l.Caret(l.runeAt(off))
	return min(l.n-1, int(math.Round(float64(c.Y/l.lt))))
}

// indexOnRow 是折出来的第 k 行里横着在 x 的位置（第几个字节前）。
func (l *lineLayout) indexOnRow(k int, x float32) int {
	return l.byteAt(l.l.IndexAt(wui.Point{X: max(x, 0), Y: (float32(k) + 0.5) * l.lt}))
}

// RowTop 是 rows[i] 的顶在整个内容里的 y（上一帧的行高；i 可以是 len(rows)）。给测试用。
func (d *Diff) RowTop(i int) float32 { return float32(d.wrap.top(i)) * d.lh }
