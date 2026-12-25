package ged

import (
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// lineLayout 是一行排好后的几何，和原文的字节、排出来的字（rune）之间的换算。
type lineLayout struct {
	l       textLayout
	runes   []int32                       // 原文每个字节在第几个字（比字节数多一个，最后是总字数）：制表符展开成几个空格就算几个字
	fg      style.Color                   // 整行一种颜色时是它
	colorAt func(int) (style.Color, bool) // 颜色不止一种时第几个字是什么颜色（一种时是 nil）
	w       float32
	lt      float32 // 排出来的一行多高（画的时候按行高 lh 摆：第 k 行的顶是 k·lh）
	n       int     // 折成了几行（不换行时是 1）
}

// size 是原文（clean 过的，连着输入法正拼着的字）几个字节。
func (l *lineLayout) size() int { return len(l.runes) - 1 }

// runeAt 把原文第 off 个字节（夹到范围里）换算成排出来的第几个字。
func (l *lineLayout) runeAt(off int) int { return int(l.runes[min(max(off, 0), l.size())]) }

// byteAt 是排出来的第 idx 个字对着原文的第几个字节：落在展开的制表符中间时取近的那头（一样近取右）。
func (l *lineLayout) byteAt(idx int) int {
	runes := l.runes
	b := sort.Search(len(runes), func(k int) bool { return int(runes[k]) >= idx })
	if b >= len(runes) {
		return l.size()
	}
	if int(runes[b]) > idx && b > 0 {
		p := b - 1
		for p > 0 && runes[p-1] == runes[p] { // 退到那个字的开头
			p--
		}
		if idx-int(runes[p]) < int(runes[b])-idx {
			return p
		}
	}
	return b
}

// lineY 把排出来的 y（第几行的顶）换成画的 y：第 k 个折出来的行画在 y + k·lh。
func (l *lineLayout) lineY(y, lh, ly float32) float32 {
	if l.n <= 1 || l.lt <= 0 {
		return y
	}
	return y + float32(math.Round(float64(ly/l.lt)))*lh
}

// caretAt 是原文第 off 个字节前的光标画在哪（那一行的顶）：这一行的字从 (sx, y) 画起、行高 lh。
func (l *lineLayout) caretAt(off int, sx, y, lh float32) wui.Point {
	return l.caretOn(off, false, sx, y, lh)
}

// caretOn 同 caretAt；tail 见 selection。
func (l *lineLayout) caretOn(off int, tail bool, sx, y, lh float32) wui.Point {
	c := l.l.caret(l.runeAt(off), tail)
	return wui.Point{X: sx + c.X, Y: l.lineY(y, lh, c.Y)}
}

// rects 是原文 [a, b) 字节盖着的几块（折行、双向文字时不止一块），坐标同 caretAt。
func (l *lineLayout) rects(a, b int, sx, y, lh float32) []wui.Rect {
	from, to := l.runeAt(a), l.runeAt(b)
	if to <= from {
		return nil
	}
	rs := l.l.rects(from, to)
	for i, r := range rs {
		rs[i] = wui.Rect{X: sx + r.X, Y: l.lineY(y, lh, r.Y), W: r.W, H: lh}
	}
	return rs
}

// paint 在 (x, y) 画这一行的字。
func (l *lineLayout) paint(p *wui.Painter, x, y float32) { l.l.paint(p, x, y, l.fg, l.colorAt) }

// layoutCache 是排好的行：按 (边, 行) 留着，换了字体、深浅色、制表符宽、括号颜色、折行的宽或者行变了就作废（整个或者一段）。
// widest 是排过的行里最宽的（横着滚到哪为止），跟着一起作废。
type layoutCache struct {
	d           *Diff
	m           map[lineKey]*lineLayout
	font        wui.Font // m 是按这个字体、这套颜色、这个制表符宽排的
	theme       Theme
	tab         int
	brackColors []style.Color
	widest      [2]float32
	dropped     bool // 扔掉过最宽的行：画完这一帧重算 widest（narrow）
}

// TrimCaches 放掉不看的标签排好的字、小地图、对齐（滚动位置、选区、折叠、查找都留着）。
func TrimCaches(d *Diff) {
	if d == nil {
		return
	}
	d.cache.m, d.mm.lines, d.al = nil, nil, nil
}

// reset 把排好的都扔掉（换了内容、换了折行的宽）。
func (lc *layoutCache) reset() { lc.m, lc.widest, lc.dropped = nil, [2]float32{}, false }

// edited 在新的一边改了几处以后跟上：改了的行和颜色跟着变了的扔掉，它们后面的挪行号，别的不动。
func (lc *layoutCache) edited(edits []lineEdit) {
	kept := make(map[lineKey]*lineLayout, len(lc.m))
	for k, l := range lc.m {
		ok := true
		if k.side == 1 {
			k.line, ok = movedLine(k.line, edits)
		}
		if ok {
			kept[k] = l
		} else if l.w >= lc.widest[1] {
			lc.dropped = true
		}
	}
	lc.m = kept
}

// movedLine 是原来的第 line 行改完 edits 以后在第几行；那行改了、或者颜色跟着变了时 ok 为 false。
func movedLine(line int, edits []lineEdit) (now int, ok bool) {
	for _, e := range edits {
		if line < e.at {
			continue
		}
		if line += e.add - e.del; line < e.same {
			return 0, false
		}
	}
	return line, true
}

// narrow 在最宽的那行改了、删了以后按排着的行重算 widest，变窄了返回 true（横着能滚的范围跟着缩）。要等这一帧的行排完
// 才算：改了的行还没重排就缩的话，在长行中间打字时横着滚的位置会先被夹回去，光标跳到最右边。
func (lc *layoutCache) narrow() bool {
	if !lc.dropped {
		return false
	}
	old := lc.widest
	lc.widest, lc.dropped = [2]float32{}, false
	for k, l := range lc.m {
		lc.widest[k.side] = max(lc.widest[k.side], l.w)
	}
	return lc.widest[0] < old[0] || lc.widest[1] < old[1]
}

// restyle 是这一帧的字体、深浅色、制表符宽、括号的颜色和排的时候不一样：排好的扔掉，记下新的。
func (lc *layoutCache) restyle(s *Style) bool {
	tab := s.tabSize()
	if lc.font == s.Font && lc.theme == *s.Code && lc.tab == tab && slices.Equal(lc.brackColors, s.Brackets) {
		return false
	}
	lc.reset()
	lc.font, lc.theme, lc.tab, lc.brackColors = s.Font, *s.Code, tab, slices.Clone(s.Brackets)
	return true
}

// peek 是排好的那一行，没排过为 nil（不排）。
func (lc *layoutCache) peek(side, line int) *lineLayout { return lc.m[lineKey{side, line}] }

// most 是最多留几行排好的：一行四五 KB，一屏两边也就一二百行。自动换行时多留：一行折成几行，没排着的只能估，
// 扔早了改字以后上面那些行的高度变回估的，滚动位置会跟着挪。
func (lc *layoutCache) most() int {
	if lc.d.wrap.on {
		return 4000
	}
	return 600
}

// composing 是 side 那边第 line 行正插着输入法拼的字：line 排出来的是光标那里插了 d.compose 的一行，
// 里面的字节位置过了光标就比缓冲区里的多 len(d.compose)（posAt 换回来）。
func (d *Diff) composing(side, line int) bool {
	return side == 1 && d.compose != "" && d.sel.side == 1 && line == d.sel.b.line
}

// line 排一行字：语法高亮的颜色、制表符展开成空格。排好的留着。
func (lc *layoutCache) line(side, line int, s *Style) *lineLayout {
	d := lc.d
	k := lineKey{side, line}
	composing := d.composing(side, line) // 输入法拼着的字排进去，不留
	if l := lc.m[k]; l != nil && !composing {
		return l
	}
	src := clean(d.lines[side][line])
	if composing {
		o := min(d.sel.b.off, len(src))
		src = src[:o] + d.compose + src[o:]
	}
	var width float32
	if d.wrap.on {
		width = d.wrap.wrapW[side]
	}
	runs, ready := d.colorRuns(side, line, src, s)
	l := shapeLine(src, runs, s, width)
	lc.widest[side] = max(lc.widest[side], l.w)
	if composing || !ready { // 没分到词的没有颜色，下一帧重排
		return l
	}
	if most := lc.most(); len(lc.m) >= most { // 太多了：扔掉离这一行远的
		maps.DeleteFunc(lc.m, func(k lineKey, _ *lineLayout) bool { return k.line < line-most/5 || k.line > line+most/5 })
	}
	if lc.m == nil {
		lc.m = map[lineKey]*lineLayout{}
	}
	lc.m[k] = l
	if d.wrap.on && l.n != d.wrap.estimate(side, line, s) { // 估的不对：tops 里这一行按排出来的改
		d.wrap.shaped(side, line, s)
	}
	return l
}

// colorRun 是一行里从上一段末尾到第 end 个字节的一段：颜色、字重、斜体都一样。
type colorRun struct {
	end          int
	col          style.Color
	bold, italic bool
}

// colorRuns 把第 line 行（字是 src）按颜色分成一段段（colorFrom）；这一帧还没分词分到这一行时整行一段，ok 为 false。
func (d *diffLayer) colorRuns(side, line int, src string, s *Style) (runs []colorRun, ok bool) {
	st, depth, ok := d.stateNow(side, line)
	if !ok {
		return []colorRun{{end: len(src), col: s.Code.Text}}, false
	}
	runs, _, _ = d.colorFrom(src, st, depth, s)
	return runs, true
}

// colorFrom 按语法高亮和括号的层把一行 src 分成一段段；开头的分词状态、括号层数是 st、depth，返回下一行开头的。
func (d *diffLayer) colorFrom(src string, st uint64, depth int, s *Style) ([]colorRun, uint64, int) {
	plain := colorRun{col: s.Code.Text}
	if d.lang == nil || d.lang.Tokenizer == nil {
		plain.end = len(src)
		return []colorRun{plain}, st, depth
	}
	d.toks, st = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
	if src == "" {
		return []colorRun{plain}, st, depth
	}
	var runs, brackets []colorRun // 括号按层上色，每个单独一段
	if len(s.Brackets) > 0 {
		depth = d.walkBrackets(src, d.toks, depth, func(off, level int) {
			brackets = append(brackets, colorRun{end: off + 1, col: s.Brackets[level%len(s.Brackets)]})
		})
	}
	at := 0
	add := func(end int, look colorRun) {
		if end <= at {
			return
		}
		at, look.end = end, end
		if n := len(runs); n > 0 && runs[n-1].col == look.col && runs[n-1].bold == look.bold && runs[n-1].italic == look.italic {
			runs[n-1].end = end
			return
		}
		runs = append(runs, look)
	}
	fill := func(end int, look colorRun) {
		for ; len(brackets) > 0 && brackets[0].end <= end; brackets = brackets[1:] {
			add(brackets[0].end-1, look)
			add(brackets[0].end, colorRun{col: brackets[0].col, bold: look.bold, italic: look.italic})
		}
		add(end, look)
	}
	for _, t := range d.toks {
		if t.End <= len(src) {
			ts := s.Code.Tokens[t.Kind]
			fill(t.End, colorRun{col: s.Code.TokenColor(t.Kind), bold: ts.Bold, italic: ts.Italic})
		}
	}
	fill(len(src), plain) // 词后面没分到词的
	return runs, st, depth
}

// shapeLine 把 src 按 runs 排成一行，width 不是 0 时按它折行。
func shapeLine(src string, runs []colorRun, s *Style, width float32) *lineLayout {
	tab := s.tabSize()
	l := &lineLayout{runes: make([]int32, len(src)+1), fg: runs[0].col, n: 1}
	spans := make([]wui.Span, 0, len(runs))
	cols := make([]runeColor, 0, len(runs))
	at, n := 0, 0 // 到了原文第几个字节、排出来第几个字（也是第几格：制表符按它补到下一格）
	var b strings.Builder
	for _, r := range runs {
		b.Reset()
		for at < r.end {
			c, w := utf8.DecodeRuneInString(src[at:])
			for j := range w {
				l.runes[at+j] = int32(n)
			}
			if c == '\t' {
				spaces := tab - n%tab
				b.WriteString(strings.Repeat(" ", spaces))
				n += spaces
			} else {
				b.WriteString(src[at : at+w])
				n++
			}
			at += w
		}
		sp := wui.Span{Text: b.String()}
		if r.bold || r.italic {
			as := []style.Attr{style.Italic(r.italic)}
			if r.bold {
				as = append(as, style.FontWeight(600))
			}
			sp.Style = style.Of(as...)
		}
		spans = append(spans, sp)
		cols = append(cols, runeColor{end: n, col: r.col})
	}
	l.runes[len(src)] = int32(n)
	if len(cols) > 1 {
		l.colorAt = runeColors(cols)
	}
	l.l = shapeSpans(spans, s.Font, s.lineHeight(), width)
	if width > 0 {
		l.n = max(1, l.l.n)
	}
	l.w, l.lt = l.l.w, l.l.h/float32(l.n)
	return l
}
