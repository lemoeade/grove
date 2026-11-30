package ged

import (
	"slices"
	"strings"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// layoutCache 是排好的行：按 (边, 行) 留着，换了字体、深浅色、括号颜色、折行的宽或者行变了就作废（整个或者一段）。
// widest 是排过的行里最宽的（横着滚到哪为止），跟着一起作废。
type layoutCache struct {
	d           *Diff
	m           map[lineKey]*lineLayout
	font        wui.Font // m 是按这个字体、这套颜色排的
	theme       Theme
	brackColors []wui.Color
	widest      [2]float32
}

// reset 把排好的都扔掉（换了内容、换了折行的宽）。
func (lc *layoutCache) reset() { lc.m, lc.widest = nil, [2]float32{} }

// dropFrom 扔掉 first 行往后排好的（单栏改了字：前面的还对）。
func (lc *layoutCache) dropFrom(first int) {
	for k := range lc.m {
		if k.line >= first {
			delete(lc.m, k)
		}
	}
}

// dropSide 扔掉 side 那边排好的。
func (lc *layoutCache) dropSide(side int) {
	for k := range lc.m {
		if k.side == side {
			delete(lc.m, k)
		}
	}
}

// restyle 是这一帧的字体、深浅色、括号的颜色和排的时候不一样：排好的扔掉，记下新的。
func (lc *layoutCache) restyle(s *Style) bool {
	if lc.font == s.Font && lc.theme == *s.Code && slices.Equal(lc.brackColors, s.Brackets) {
		return false
	}
	lc.m, lc.font, lc.theme, lc.brackColors = nil, s.Font, *s.Code, slices.Clone(s.Brackets)
	return true
}

// peek 是排好的那一行，没排过为 nil（不排）。
func (lc *layoutCache) peek(side, line int) *lineLayout { return lc.m[lineKey{side, line}] }

// line 排一行字：语法高亮的颜色、制表符展开成空格。排好的留着，留太多了整个清掉重排。
func (lc *layoutCache) line(side, line int, s *Style) *lineLayout {
	d := lc.d
	if lc.m == nil || len(lc.m) > 4000 {
		lc.m = map[lineKey]*lineLayout{}
	}
	k := lineKey{side, line}
	composing := side == 1 && d.compose != "" && d.sel.side == 1 && line == d.sel.b.line // 输入法拼着的字排进去，不留
	if l := lc.m[k]; l != nil && !composing {
		return l
	}
	src := clean(d.lines[side][line])
	if composing {
		o := min(d.sel.b.off, len(src))
		src = src[:o] + d.compose + src[o:]
	}
	ct := s.Code
	type seg struct {
		end   int
		kind  editor.TokenKind
		tok   bool
		level int // 括号的层（上色用），不是括号是 -1
	}
	var segs []seg
	st, depth, ready := d.stateNow(side, line) // 这一帧没分到这一行：先不高亮，排好的不留
	if ready && d.lang != nil && d.lang.Tokenizer != nil {
		var toks []editor.Token
		toks, _ = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
		d.toks = toks
		var marks []int // 括号：在哪、第几层，一对一对
		if len(s.Brackets) > 0 {
			d.walkBrackets(src, toks, depth, func(off, level int) { marks = append(marks, off, level) })
		}
		at := 0
		for _, t := range toks {
			if t.End <= at || t.End > len(src) {
				continue
			}
			for len(marks) > 0 && marks[0] < t.End { // 这个词里的括号单独一段
				if marks[0] > at {
					segs = append(segs, seg{marks[0], t.Kind, true, -1})
				}
				segs = append(segs, seg{marks[0] + 1, t.Kind, true, marks[1]})
				at, marks = marks[0]+1, marks[2:]
			}
			if t.End > at {
				segs = append(segs, seg{t.End, t.Kind, true, -1})
			}
			at = t.End
		}
		for len(marks) > 0 { // 词后面没分到词的括号
			if marks[0] > at {
				segs = append(segs, seg{end: marks[0], level: -1})
			}
			segs = append(segs, seg{end: marks[0] + 1, level: marks[1]})
			at, marks = marks[0]+1, marks[2:]
		}
	}
	if len(segs) == 0 || segs[len(segs)-1].end < len(src) {
		segs = append(segs, seg{end: len(src), level: -1})
	}
	tab := s.Tab
	if tab <= 0 {
		tab = 4
	}
	u16 := make([]int, len(src)+1)
	var spans []wui.Span
	col, units, at := 0, 0, 0
	var b strings.Builder
	for _, sg := range segs {
		b.Reset()
		for i := at; i < sg.end; {
			r, w := utf8.DecodeRuneInString(src[i:])
			for j := range w {
				u16[i+j] = units
			}
			if r == '\t' {
				n := tab - col%tab
				b.WriteString(strings.Repeat(" ", n))
				col, units = col+n, units+n
			} else {
				b.WriteRune(r)
				col++
				units += utf16Len(r)
			}
			i += w
		}
		sp := wui.Span{Text: b.String(), Font: s.Font.Family, Size: s.Font.Size, Color: ct.Text}
		if sg.tok {
			ts := ct.Tokens[sg.kind]
			sp.Color, sp.Italic = ct.TokenColor(sg.kind), ts.Italic
			if ts.Bold {
				sp.Weight = 600
			}
		}
		if sg.level >= 0 && len(s.Brackets) > 0 {
			sp.Color = s.Brackets[sg.level%len(s.Brackets)]
		}
		spans = append(spans, sp)
		at = sg.end
	}
	u16[len(src)] = units
	f := s.Font
	f.LineHeight = s.lineHeight()
	var ww float32
	if d.wrap.on {
		ww = d.wrap.wrapW[side]
	}
	tl := wui.ShapeRichText(spans, f, ww)
	w, th := tl.Size()
	n := max(1, len(tl.Lines()))
	l := &lineLayout{l: tl, u16: u16, w: w, n: n, lt: th / float32(n)}
	if !composing && ready {
		lc.m[k] = l
		if d.wrap.on && n != d.wrap.estimate(side, line, s) { // 估的不对：tops 按排出来的重算
			d.wrap.topsDirty = true
		}
	}
	lc.widest[side] = max(lc.widest[side], w)
	return l
}
