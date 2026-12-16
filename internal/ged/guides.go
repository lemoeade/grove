package ged

import (
	wui "github.com/egoist/mygo/ui"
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
	actCol   int  // 那道线在第几格
	actLines [2]int
	walked   int   // 这一帧 prep 看了几行（测试量开销用）
	last     block // 上次找的光标那一块：内容变了时清掉（changed）
}

// block 是光标那一块。光标不在眼前、块又很长（大 JSON、长函数）时每帧从头走到两头太慢：这几个数没变、
// 光标还在块里，就还是上次那一块。
type block struct {
	tab, unit int
	lo, hi    int    // 走到哪为止（光标在眼前时是看得见的两头）
	col       int    // 线在第几格
	lines     [2]int // 从哪行到哪行
}

// indentCols 是这一行开头的空白占几格（Tab 补到下一个 tab 的整数倍）；整行空白（或空行）返回 -1。
func indentCols(s string, tab int) int {
	cols := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			cols++
		case '\t':
			cols += tab - cols%tab
		case '\r', '\n':
		default:
			return cols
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
	*gu = guides{d: d, on: s.Guides && s.Code.IndentGuide.A > 0, last: gu.last}
	if !gu.on {
		return
	}
	gu.tab = s.tabSize()
	u := d.indentUnit(s)
	if gu.unit = max(len(u), 1); u == "\t" {
		gu.unit = gu.tab
	}
	if d.buf == nil || !d.focused || d.sel.side != 1 || len(d.lines[1]) == 0 {
		return
	}
	line := min(d.sel.b.line, len(d.lines[1])-1)
	c := gu.cols(1, line)
	if c <= 0 {
		return
	}
	// 光标在眼前时只走到看得见的两头（外面的行不画，在不在这一块不用管）；不在眼前时走到这一块的两头
	b := block{tab: gu.tab, unit: gu.unit, hi: len(d.lines[1]) - 1, col: (c - 1) / gu.unit * gu.unit} // 光标那一行最里面那道线
	if first, last, ok := gu.seen(); ok && line >= first && line <= last {
		b.lo, b.hi = first, last
	}
	b.lines = gu.last.lines
	if b != gu.last || line < b.lines[0] || line > b.lines[1] {
		from, to := line, line
		for from > b.lo && gu.cols(1, from-1) > b.col {
			from--
		}
		for to < b.hi && gu.cols(1, to+1) > b.col {
			to++
		}
		gu.walked = to - from + 1
		b.lines = [2]int{from, to}
		gu.last = b
	}
	gu.act, gu.actCol, gu.actLines = true, b.col, b.lines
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

// paint 在一格里画缩进参考线。
func (gu *guides) paint(c *cell) {
	if !gu.on || c.g.cw <= 0 {
		return
	}
	act := gu.act && c.side == 1 && c.line >= gu.actLines[0] && c.line <= gu.actLines[1]
	cols := gu.cols(c.side, c.line)
	for col := 0; col < cols; col += gu.unit {
		color := c.s.Code.IndentGuide
		if act && col == gu.actCol {
			color = c.s.Code.ActiveIndentGuide
		}
		c.p.Fill(wui.Rect{X: c.sx + float32(col)*c.g.cw, Y: c.box.Y, W: 1, H: c.box.H}, color, 0)
	}
}
