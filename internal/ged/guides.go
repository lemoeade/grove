package ged

import (
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 缩进参考线（VS Code 的 editor.guides.indentation）：每一级缩进的开头一道竖线，空行接着上下两行的；
// 就地编辑时光标所在的那一块（光标那一行最里面那级缩进管着的连续几行）的那道线深一点（guides.highlightActiveIndentation）。

// guideScan 是空行往上 / 往下找有字的行最多找几行。
const guideScan = 200

// guides 是这一帧算好的：一级缩进几格、光标那一块的线。
type guides struct {
	d        *Diff
	on       bool
	unit     int // 一级几格（Tab 按 Style.Tab 算）
	tab      int
	act      bool // 有光标那一块
	actSide  int
	actCol   int // 那道线在第几格
	actLines [2]int
	walked   int       // 这一帧 prep 看了几行（测试量开销用）
	memo     guideMemo // 跨帧留着的（每帧 prep 不清）
}

// guideMemo 是上次算的一级几格和光标那一块：行没换（还是同一份行切片：行只整份换，不就地改）、条件一样就不再算——每帧从头算的话，
// 光标在一大块一样缩进的行里（大 JSON、长函数）时每帧都要走到这块的两头，一级几格每帧要看头 2001 行。
type guideMemo struct {
	unit  unitMemo
	block blockMemo
}

// unitMemo 是上次的一级打什么：行是 src、Style.Indent 是 by、语言是 lang 时算的。
type unitMemo struct {
	ok   bool
	src  []string // 记着的就是 d.lines[1]（换了行 prep 一开头就丢掉，不另外留住旧的行）
	by   string
	lang *editor.Language
	unit string
}

// blockMemo 是上次光标那一块：行是 src、tab、一级 unit 格时，从 [lo, hi] 里走出来的第 col 格那道线管着的 lines。
type blockMemo struct {
	src         []string
	tab, unit   int
	lo, hi, col int // lo、hi：走到哪为止（光标在眼前时是看得见的两头）
	lines       [2]int
}

// indentCols 是这一行开头的空白占几格（Tab 补到下一个 tab 的整数倍）；整行空白（或空行）返回 -1。
func indentCols(s string, tab int) int {
	col := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			col++
		case '\t':
			col += tab - col%tab
		case '\r', '\n':
		default:
			return col
		}
	}
	return -1
}

// cols 是 side 那边第 line 行画到第几格（这一格之前每级一道线）。空行看上下最近的有字的行：
// 两边一样深取它，不一样时取浅的那边再深一级、但不超过深的那边（VS Code 一样：块里的空行线不断，块后面的空行不多画）。
func (gu *guides) cols(side, line int) int {
	d := gu.d
	lines := d.lines[side]
	if line < 0 || line >= len(lines) {
		return 0
	}
	if c := indentCols(lines[line], gu.tab); c >= 0 {
		return c
	}
	above, below := 0, 0
	for i := line - 1; i >= 0 && i >= line-guideScan; i-- {
		if c := indentCols(lines[i], gu.tab); c >= 0 {
			above = c
			break
		}
	}
	for i := line + 1; i < len(lines) && i <= line+guideScan; i++ {
		if c := indentCols(lines[i], gu.tab); c >= 0 {
			below = c
			break
		}
	}
	return min(max(above, below), min(above, below)+gu.unit)
}

// prep 每帧画之前算一级缩进几格和光标那一块。
func (gu *guides) prep(s *Style) {
	d := gu.d
	*gu = guides{d: d, on: s.Guides && s.Code.IndentGuide.A > 0, memo: gu.memo}
	// 换了行：记着的作废，也别留住旧的行（行是从缓冲区切出来的，留着旧的就留着整份旧的字）
	if !sameSlice(gu.memo.unit.src, d.lines[1]) {
		gu.memo.unit = unitMemo{}
	}
	if !sameSlice(gu.memo.block.src, d.lines[1]) {
		gu.memo.block = blockMemo{}
	}
	if !gu.on {
		return
	}
	tab := s.Tab
	if tab <= 0 {
		tab = 4
	}
	gu.tab = tab
	if u := gu.indentUnit(s); u == "\t" {
		gu.unit = tab
	} else {
		gu.unit = max(len(u), 1)
	}
	if d.buf == nil || !d.focused || d.sel.side != 1 || len(d.lines[1]) == 0 {
		return
	}
	line := min(d.sel.b.line, len(d.lines[1])-1)
	c := gu.cols(1, line)
	if c <= 0 {
		return
	}
	col := (c - 1) / gu.unit * gu.unit // 光标那一行最里面那道线
	// 光标在眼前时只走到看得见的两头（外面的行不画，在不在这一块不用管）；不在眼前时走到这一块的两头，记下来，
	// 滚动时不再走。
	lo, hi := 0, len(d.lines[1])-1
	if v0, v1, ok := gu.seen(); ok && line >= v0 && line <= v1 {
		lo, hi = v0, v1
	}
	m := &gu.memo.block
	if !sameSlice(m.src, d.lines[1]) || m.tab != tab || m.unit != gu.unit || m.lo != lo || m.hi != hi || m.col != col ||
		line < m.lines[0] || line > m.lines[1] {
		// 同一块里的哪一行、同一道线算出来的都是这一块：光标在块里挪不用再走
		a, b := line, line
		for a > lo && gu.cols(1, a-1) > col {
			a--
		}
		for b < hi && gu.cols(1, b+1) > col {
			b++
		}
		gu.walked += b - a + 1
		*m = blockMemo{src: d.lines[1], tab: tab, unit: gu.unit, lo: lo, hi: hi, col: col, lines: [2]int{a, b}}
	}
	gu.act, gu.actSide, gu.actCol, gu.actLines = true, 1, col, m.lines
}

// seen 是这一帧最多画到的行（新的一边）：从顶上那一行起，往下一屏能放下的行数（每行至少占一个屏幕行，
// 折行估得比排出来的多时，画的时候也画不过它）。还没画过时 ok 为 false。
func (gu *guides) seen() (first, last int, ok bool) {
	d := gu.d
	if d.lh <= 0 || d.h <= 0 || d.nrows() == 0 {
		return 0, 0, false
	}
	top := min(d.wrap.rowIndex(int(d.ScrollY/d.lh)), d.nrows()-1)
	bottom := min(top+int(d.h/d.lh)+1, d.nrows()-1)
	return d.newLineAt(top), d.newLineAt(bottom), true
}

// indentUnit 是 d.indentUnit(s)，行和设置没变时用上次的（自动时它要看头 2001 行）。
func (gu *guides) indentUnit(s *Style) string {
	d, m := gu.d, &gu.memo.unit
	if !m.ok || !sameSlice(m.src, d.lines[1]) || m.by != s.Indent || m.lang != d.lang {
		*m = unitMemo{ok: true, src: d.lines[1], by: s.Indent, lang: d.lang, unit: d.indentUnit(s)}
		gu.walked += min(len(d.lines[1]), 2001)
	}
	return m.unit
}

// paint 在 side 那边第 line 行的格子里画缩进参考线：sx 是正文第 0 格的 x，y、h 是格子的顶和高（折行时几行高）。
func (gu *guides) paint(p *wui.Painter, side, line int, sx, y, h float32, g geom, s *Style) {
	if !gu.on || g.cw <= 0 {
		return
	}
	c := gu.cols(side, line)
	act := gu.act && side == gu.actSide && line >= gu.actLines[0] && line <= gu.actLines[1]
	for col := 0; col < c; col += gu.unit {
		color := s.Code.IndentGuide
		if act && col == gu.actCol {
			color = s.Code.ActiveIndentGuide
		}
		p.Fill(wui.Rect{X: sx + float32(col)*g.cw, Y: y, W: 1, H: h}, color, 0)
	}
}

// sameSlice 是 a、b 是不是同一份切片（同一块底层数组、一样长；都是空的也算）。
func sameSlice(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}
