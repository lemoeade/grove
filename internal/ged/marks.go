package ged

import (
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 单栏编辑器的改动竖条（Style.Changes）、诊断的波浪线（Style.Squiggles）和行尾的淡字（Style.Notes）。

// changeW 是改动竖条多宽：紧挨着行号右边、折叠箭头左边。
const changeW = 3

// paintChange 画这一行行号右边的改动竖条；删的画在删掉的地方下面那一行的顶上（最后一行后面删的画在最后一行底下）。
func (c *cell) paintChange() {
	cs, s := c.s.Changes, c.s
	x := c.box.X + c.g.numR + 4
	k := sort.Search(len(cs), func(i int) bool { return cs[i].End > c.line || cs[i].Start >= c.line })
	for ; k < len(cs) && cs[k].Start <= c.line+1; k++ {
		ch := cs[k]
		switch {
		case ch.Kind == ChangeDeleted && ch.Start == c.line:
			deletedMark(c.p, x, c.box.Y, c.g.lh, changeColor(s.Code, ch.Kind))
		case ch.Kind == ChangeDeleted && ch.Start == c.line+1 && c.line+1 == len(c.d.lines[1]):
			deletedMark(c.p, x, c.box.Y+c.box.H, c.g.lh, changeColor(s.Code, ch.Kind))
		case ch.Kind != ChangeDeleted && ch.Start <= c.line && c.line < ch.End:
			c.p.Fill(wui.Rect{X: x, Y: c.box.Y, W: changeW, H: c.box.H}, changeColor(s.Code, ch.Kind), 0)
		}
	}
}

// changeColor 是一种改动的颜色（竖条和概览标尺一样）。
func changeColor(t *Theme, kind int) style.Color {
	switch kind {
	case ChangeAdded:
		return t.Added
	case ChangeDeleted:
		return t.Deleted
	}
	return t.Modified
}

// deletedMark 是删掉的行留下的记号：行与行之间朝右的红三角（VS Code 那样）。
func deletedMark(p *wui.Painter, x, y, lh float32, c style.Color) {
	k := min(lh*0.25, 4)
	p.StrokePolyline([][2]float32{{x, y - k}, {x + k + 1, y}, {x, y + k}, {x, y - k}}, 1.5, c)
	p.Fill(wui.Rect{X: x, Y: y - k/2, W: k * 0.6, H: k}, c, 0)
}

// found 是要画的 Style.Found：单栏编辑器、查找条没在找字时。
func (d *Diff) found() []Range {
	if !d.plain || d.Find.Open && d.Find.Text != "" {
		return nil
	}
	return d.style.Found
}

// foundOn 是 Style.Found 落在这一行上的几段（跨行的切成一行一段）。
func (c *cell) foundOn() (out [][2]int) {
	fs := c.d.found()
	if c.side != 1 {
		return nil
	}
	i := sort.Search(len(fs), func(i int) bool { return fs[i].BL >= c.line })
	for ; i < len(fs) && fs[i].AL <= c.line; i++ {
		a, b := 0, len(c.d.lines[1][c.line])
		if fs[i].AL == c.line {
			a = fs[i].AO
		}
		if fs[i].BL == c.line {
			b = fs[i].BO
		}
		if a < b {
			out = append(out, [2]int{a, b})
		}
	}
	return out
}

// paintSquiggles 画这一行上诊断的波浪线（在字的下沿），后给的盖住先给的。
func (c *cell) paintSquiggles() {
	for _, q := range c.s.Squiggles {
		if c.line < q.AL || c.line > q.BL {
			continue
		}
		t := clean(c.d.lines[1][c.line])
		a, b := 0, len(t)
		if q.AL == c.line {
			a = min(max(q.AO, 0), b)
		}
		if q.BL == c.line {
			b = min(max(q.BO, 0), b)
		}
		if b <= a {
			a, b = pointSpan(t, a)
		}
		rs := c.l.rects(a, b, c.sx, c.box.Y, c.g.lh)
		if len(rs) == 0 { // 空行：画一个字宽
			at := c.l.caretAt(a, c.sx, c.box.Y, c.g.lh)
			rs = []wui.Rect{{X: at.X, Y: at.Y, W: c.g.cw, H: c.g.lh}}
		}
		for _, r := range rs {
			squiggle(c.p, r.X, r.X+max(r.W, 2), r.Y+r.H-2.5, q.Color)
		}
	}
}

// pointSpan 是只给了一个点（t 的第 at 个字节）的诊断画在哪段上：到这个词的末尾，至少一个字；在行尾时是前面那个字。
func pointSpan(t string, at int) (a, b int) {
	b = at
	for b < len(t) {
		r, w := utf8.DecodeRuneInString(t[b:])
		if b > at && !identRune(r) {
			break
		}
		b += w
	}
	if b == at {
		_, w := utf8.DecodeLastRuneInString(t[:at])
		at -= w
	}
	return at, b
}

// squiggle 是 x0 到 x1 之间、以 y 为中线的一道波浪线（每 4 pt 一个来回）。
func squiggle(p *wui.Painter, x0, x1, y float32, c style.Color) {
	const step, amp = 2, 1.2
	dy := float32(-amp)
	pts := [][2]float32{{x0, y + dy}}
	for x := x0; x < x1; {
		x, dy = min(x+step, x1), -dy
		pts = append(pts, [2]float32{x, y + dy})
	}
	p.StrokePolyline(pts, 1, c)
}

// Notes 是现在行尾上的淡字（Style.Notes）。
func (d *Diff) Notes() []Note { return d.style.Notes }

// paintNotes 画这一行行尾后面的淡字；正文右边放不下时截短、补“…”，只剩一两个字宽就不画。
func (c *cell) paintNotes() {
	for _, n := range c.s.Notes {
		if n.Line != c.line || n.Text == "" {
			continue
		}
		at := c.l.caretAt(c.l.size(), c.sx, c.box.Y, c.g.lh)
		gs := c.g.note(n, at.X-c.box.X, c.s)
		col := n.Color
		if !col.IsSet() {
			col = c.s.NoteColor
		}
		c.p.Glyphs(gs, at.X, c.g.baseline(at.Y), col)
	}
}

// note 是行尾淡字 n 画出来的字：正文在视图里的 x 处完，放不下的截短，太短的是空的。画和认指针在不在它上面都照它。
func (g geom) note(n Note, x float32, s *Style) []wui.Glyph {
	return fitGlyphs(n.Text, s.Font, g.w-g.right-x-g.cw)
}

// fitGlyphs 是 t 排好的字；比 w 宽时截短、最后是“…”，截得只剩几个字就是空的。
func fitGlyphs(t string, f wui.Font, w float32) []wui.Glyph {
	gs := wui.Shape(t, f)
	if glyphsW(gs) <= w {
		return gs
	}
	dots := wui.Shape("…", f)
	n := sort.Search(len(gs), func(i int) bool { return gs[i].X+gs[i].Advance > w-glyphsW(dots) })
	if n < noteLeast {
		return nil
	}
	end := glyphsW(gs[:n])
	for i := range dots {
		dots[i].X += end
	}
	return append(slices.Clip(gs[:n]), dots...)
}

// noteLeast 是截短了的行尾淡字至少剩几个字（算上隔开的空格）；更少就不画。
const noteLeast = 8
