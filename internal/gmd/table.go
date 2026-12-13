package gmd

import (
	"slices"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// tableDims 是一张表的列：每列要多宽、最窄多窄，加起来（带边框）是多少，怎么对齐。
type tableDims struct {
	widths, mins   []float32
	sumMax, sumMin float32
	aligns         []parser.Align
}

func sameDims(a, b tableDims) bool {
	return slices.Equal(a.widths, b.widths) && slices.Equal(a.mins, b.mins) && slices.Equal(a.aligns, b.aligns)
}

// syncTable 让表格的行、格和列宽跟着第 j 块。
func (st *viewState) syncTable(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	cols := len(b.Align)
	padX := em(th, th.TableCellPadding[0])
	dims := tableDims{widths: make([]float32, cols), mins: make([]float32, cols), sumMax: 2, sumMin: 2, aligns: slices.Clone(b.Align)} // 2 是表格的边框
	if b.Open && r.dims != nil {
		// 还在写的表格列只变宽，填着格子不来回跳
		old := r.dims.Peek()
		copy(dims.widths, old.widths)
		copy(dims.mins, old.mins)
	}
	var rows []*blockRow
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		row := st.rowOf(r, k)
		row.setNumber(len(rows))
		cs := base
		if row.key.header {
			cs.weight = int(th.StrongWeight)
		}
		var cells []*blockRow
		for i := k + 1; i < d.Block(k).Next && len(cells) < cols; i = d.Block(i).Next {
			cell := st.rowOf(row, i)
			n := len(cells)
			cell.setNumber(n)
			st.syncPara(cell, i, cs)
			p := &cell.para
			if !p.measured {
				p.width, p.minWidth, p.measured = 0, 0, true
				for _, pc := range p.pieces {
					if pc.obj != nil {
						p.width += pc.obj.w
						p.minWidth = max(p.minWidth, pc.obj.w)
						continue
					}
					p.width += st.measure(pc.spans, "")
					p.minWidth = max(p.minWidth, st.minContent(pc.spans))
				}
				p.minWidth = min(p.minWidth, p.width)
			}
			dims.widths[n] = max(dims.widths[n], p.width+2*padX+1)
			dims.mins[n] = max(dims.mins[n], p.minWidth+2*padX+1)
			cells = append(cells, cell)
		}
		st.setKids(row, cells)
		rows = append(rows, row)
	}
	st.setKids(r, rows)
	for k := range dims.widths {
		dims.sumMax += dims.widths[k]
		dims.sumMin += dims.mins[k]
	}
	if r.dims == nil {
		r.dims = wui.NewSignalFunc(dims, sameDims)
		return
	}
	r.dims.Set(dims)
}

// table builds a table the way a browser's automatic table layout does (VS
// Code's preview is one): each column asks for the width of its widest cell
// on one line (max-content) and gives way down to its longest piece that
// cannot wrap (min-content). A table whose columns fit is as wide as they
// ask, not the view's width; one that does not fit is the view's width, the
// columns giving way in proportion to what they ask, so a long column wraps
// more than a short one and none collapses to a letter a line; only a
// table whose min-content widths do not fit scrolls sideways.
func (st *viewState) table(r *blockRow) {
	th := &st.th
	// 横着滚的栏里“占满”没有意义（v1 里那儿的宽是无穷大），所以放不下最窄的排法时才滚；这一栏多宽是上一帧排出来的。
	wrap := wui.Column()
	width := wrap.Size()
	scroll := wui.NewMemo(func() bool { return r.dims.Get().sumMin > width.Get().Width+0.5 && width.Get().Width > 0 })
	wrap.Style(s.Dynamic(func() s.Attr {
		if scroll.Get() {
			return s.Overflow(s.ScrollX)
		}
		return s.Attr{}
	}))
	wrap.Children(func() {
		grid := wui.Column().Role(wui.RoleTable).Style(s.BorderWidth(1), s.BorderColor(th.TableBorder), s.Radius(em(th, 0.3)), s.Overflow(s.Clip),
			s.NoShrink(true), s.AlignSelf(s.Start), s.Dynamic(func() s.Attr {
				dims := r.dims.Get()
				if scroll.Get() {
					return s.Width(dims.sumMin)
				}
				return s.Of(s.Width(s.Fill), s.MaxWidth(dims.sumMax), s.MinWidth(dims.sumMin))
			}))
		grid.Children(func() { wui.For(r.kids, rowKey, func(row *blockRow) { st.tableRow(r, row) }) })
	})
}

// tableRow fills a row of a table: a cell asks for its column's max-content
// width and shrinks, with the others in its row, down to the column's
// min-content width, so the columns line up row to row.
func (st *viewState) tableRow(table, row *blockRow) {
	th := &st.th
	padX, padY := em(th, th.TableCellPadding[0]), em(th, th.TableCellPadding[1])
	header := row.key.header
	el := wui.Row().Role(wui.RoleRow).Style(s.Align(s.Stretch), s.BorderColor(th.TableBorder), s.Dynamic(func() s.Attr {
		n := row.number.Get()
		var at s.Attr
		if header {
			at = s.Background(th.TableHeader)
		} else if n%2 == 1 && th.TableStripe.A > 0 {
			at = s.Background(th.TableStripe)
		}
		if n > 0 {
			at = s.Of(at, s.BorderWidth(1, 0, 0, 0))
		}
		return at
	}))
	el.Children(func() {
		wui.For(row.kids, rowKey, func(cell *blockRow) {
			role := wui.RoleCell
			if header {
				role = wui.RoleColumnHeader
			}
			box := wui.Column().Role(role).Style(s.Padding(padY, padX), s.BorderColor(th.TableBorder), s.Dynamic(func() s.Attr {
				n, dims := cell.number.Get(), table.dims.Get()
				var at s.Attr
				if n < len(dims.widths) {
					at = s.Of(s.Width(dims.widths[n]), s.MinWidth(dims.mins[n]))
				}
				if n > 0 {
					at = s.Of(at, s.BorderWidth(0, 0, 0, 1))
				}
				return at
			}))
			box.Children(func() {
				st.paragraph(cell).Style(s.TextAlign(func() s.Alignment {
					if n, dims := cell.number.Get(), table.dims.Get(); n < len(dims.aligns) {
						switch dims.aligns[n] {
						case parser.AlignCenter:
							return s.Center
						case parser.AlignRight:
							return s.End
						}
					}
					return s.Start
				}))
			})
		})
	})
}

// minContent is the width of the widest piece of spans' text that cannot
// wrap, as a browser breaks lines: at spaces, after a hyphen, and around
// each CJK character. The text shaper would break a long word between any
// two letters where it must, which is no measure of it. Only the longest
// few pieces are measured.
func (st *viewState) minContent(spans []span) float32 {
	type seg struct {
		span  int
		text  string
		runes int
	}
	var segs []seg
	most := 0
	for k, sp := range spans {
		t := sp.text
		start := -1
		cut := func(end int) {
			if start >= 0 && end > start {
				n := utf8.RuneCountInString(t[start:end])
				segs = append(segs, seg{k, t[start:end], n})
				most = max(most, n)
			}
			start = -1
		}
		for i, r := range t {
			switch {
			case unicode.IsSpace(r):
				cut(i)
			case isCJK(r):
				cut(i)
				start = i
				cut(i + utf8.RuneLen(r))
			default:
				if start < 0 {
					start = i
				}
				if r == '-' {
					cut(i + 1)
				}
			}
		}
		cut(len(t))
	}
	var w float32
	measured := 0
	for _, sg := range segs {
		if sg.runes*5 < most*3 || measured >= 8 {
			continue
		}
		sp := spans[sg.span]
		sp.text = sg.text
		w = max(w, st.measure([]span{sp}, ""))
		measured++
	}
	return w
}

// isCJK is a character a line may break before and after: Han, kana,
// Hangul and the CJK punctuation and full-width forms.
func isCJK(r rune) bool {
	return r >= 0x2E80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r) || r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF)
}
