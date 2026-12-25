package ged

import (
	"sort"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 这个文件是 mygo 排好的一段字（wui.TextLayout，存在字段里画了又画，字、样子、宽变了才重排）和问它的几何。
// 位置都按第几个字（rune）数，不是 UTF-16。

// textLayout 是排好的一段字。
type textLayout struct {
	l    *wui.TextLayout
	w, h float32
	n    int // 折成了几行
}

// shapeSpans 把几段字（每段可以有自己的字重、斜体）按 f 排在一起（宽 width，0 不折行）；lh 是行高是字号的几倍。
func shapeSpans(spans []wui.Span, f wui.Font, lh, width float32) textLayout {
	l := wui.ShapeRichText(spans, fontAttr(f, lh), width)
	return textLayout{l: l, w: l.Width, h: l.Height, n: len(l.Lines)}
}

// fontAttr 把 f 和行高写成 mygo 的样式属性（零值的不写，用默认的）。
func fontAttr(f wui.Font, lh float32) style.Attr {
	as := make([]style.Attr, 0, 6)
	if f.Family != "" {
		as = append(as, style.Font(f.Family))
	}
	if f.Size > 0 {
		as = append(as, style.FontSize(f.Size))
	}
	if f.Weight != 0 {
		as = append(as, style.FontWeight(style.Weight(f.Weight)))
	}
	if f.Italic {
		as = append(as, style.Italic(true))
	}
	if f.Features != "" {
		as = append(as, style.FontFeatures(f.Features))
	}
	if lh > 0 {
		as = append(as, style.LineHeight(lh))
	}
	return style.Of(as...)
}

// Caret 是第 i 个字前的光标在哪（那一行的顶）。
func (t *textLayout) Caret(i int) wui.Point { return t.caret(i, false) }

// caret 同 Caret；tail 时折行处的光标在上一行的尾，不在下一行的头。
func (t *textLayout) caret(i int, tail bool) wui.Point {
	x, y, _ := t.l.CaretAt(wui.TextCaretPosition{Index: i, Affinity: affinity(tail)})
	return wui.Point{X: x, Y: y}
}

func affinity(tail bool) wui.TextAffinity {
	if tail {
		return wui.TextUpstream
	}
	return wui.TextDownstream
}

// row 是第 i 个字前的光标在折出来的第几行；span 是折出来的第 k 行是第几个字到第几个字。
func (t *textLayout) row(i int, tail bool) int {
	return t.l.CaretLine(wui.TextCaretPosition{Index: i, Affinity: affinity(tail)})
}

func (t *textLayout) span(k int) (from, to int) { return t.l.Lines[k].Start, t.l.Lines[k].End }

// IndexAt 是离 p 最近的光标位置在第几个字前。
func (t *textLayout) IndexAt(p wui.Point) int { return t.l.IndexAt(p.X, p.Y) }

// rects 是第 from 到第 to 个字盖着的几块（折行、双向文字时不止一块）。
func (t *textLayout) rects(from, to int) []wui.Rect {
	rs := t.l.Selection(from, to)
	out := make([]wui.Rect, len(rs))
	for i, r := range rs {
		out[i] = wui.Rect(r)
	}
	return out
}

// paint 在 (x, y) 画这段字；colorAt 给了时每个字先问它，没有颜色的用 c。
func (t *textLayout) paint(p *wui.Painter, x, y float32, c style.Color, colorAt func(int) (style.Color, bool)) {
	if colorAt != nil {
		p.TextColored(t.l, x, y, c, colorAt)
		return
	}
	p.Text(t.l, x, y, c)
}

// runeColor 是到第 end 个字（不含）为止的颜色。
type runeColor struct {
	end int
	col style.Color
}

// runeColors 给 p.TextColored 用：第 i 个字的颜色。
func runeColors(cs []runeColor) func(int) (style.Color, bool) {
	return func(i int) (style.Color, bool) {
		k := sort.Search(len(cs), func(k int) bool { return cs[k].end > i })
		if k == len(cs) {
			return style.Color{}, false
		}
		return cs[k].col, cs[k].col.A > 0
	}
}
