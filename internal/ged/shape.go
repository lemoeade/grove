package ged

import (
	"sort"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 这个文件把 mygo 排好的一段字包成能存进字段的类型：wui.ShapeText 返回的是 mygo 的 internal/text.Layout，
// 这边写不出它的名字，只能按用到的方法存成接口，画和问选区时由泛型函数从 Painter 的方法推出原来的类型。

// shaped 是排好的字给几何用的那几个方法（都按第几个字（rune）数，不是 UTF-16）。
type shaped interface {
	Caret(i int) (x, y, h float32)
	IndexAt(x, y float32) int
}

// textLayout 是排好的一段字。
type textLayout struct {
	l    shaped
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
func (t *textLayout) Caret(i int) wui.Point {
	x, y, _ := t.l.Caret(i)
	return wui.Point{X: x, Y: y}
}

// IndexAt 是离 p 最近的光标位置在第几个字前。
func (t *textLayout) IndexAt(p wui.Point) int { return t.l.IndexAt(p.X, p.Y) }

// rects 是第 from 到第 to 个字盖着的几块（折行、双向文字时不止一块）。
func (t *textLayout) rects(from, to int) []wui.Rect {
	return rectsOf((*wui.Painter).Text, t.l, from, to)
}

// paint 在 (x, y) 画这段字；colorAt 给了时每个字先问它，没有颜色的用 c。
func (t *textLayout) paint(p *wui.Painter, x, y float32, c style.Color, colorAt func(int) (style.Color, bool)) {
	if colorAt != nil {
		paintColored((*wui.Painter).TextColored, p, t.l, x, y, c, colorAt)
		return
	}
	paintPlain((*wui.Painter).Text, p, t.l, x, y, c)
}

func paintPlain[L any](text func(*wui.Painter, L, float32, float32, style.Color), p *wui.Painter, l shaped, x, y float32, c style.Color) {
	text(p, l.(L), x, y, c)
}

func paintColored[L any](text func(*wui.Painter, L, float32, float32, style.Color, func(int) (style.Color, bool)),
	p *wui.Painter, l shaped, x, y float32, c style.Color, colorAt func(int) (style.Color, bool)) {
	text(p, l.(L), x, y, c, colorAt)
}

// rectsOf 的第一个参数只用来推出 L（排好的字原来的类型）。
func rectsOf[L interface{ Selection(from, to int) []R }, R ~struct{ X, Y, W, H float32 }](
	_ func(*wui.Painter, L, float32, float32, style.Color), l shaped, from, to int) []wui.Rect {
	rs := l.(L).Selection(from, to)
	out := make([]wui.Rect, len(rs))
	for i, r := range rs {
		out[i] = wui.Rect(r)
	}
	return out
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
