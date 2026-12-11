package ged

import (
	"slices"
	"strings"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 单栏的文件编辑器：和 Diff 共用一套排字、画、光标、编辑、查找、换行、粘性滚动、缩进参考线（view.go、edit.go、keys.go……），
// 只是没有旧的一边——不对齐、不折没改的段、没有 + −、一列行号。NewEditor 建的 Diff 是“纯的”（plain），
// 两边的行是同一份，行都是 Same（Old == New）；就地编辑的 Style.Buf 就是文件的缓冲区。折叠在 fold.go（folder）。

// NewEditor 建一个空的单栏编辑器（见上）。
func NewEditor() *Diff {
	d := NewDiff()
	d.plain, d.unified, d.coll.full = true, true, true
	d.fold.folded = map[int]int{}
	return d
}

// Plain 是单栏的文件编辑器（NewEditor 建的）。
func (d *diffLayer) Plain() bool { return d.plain }

// SetText 换上内容（单栏编辑器用）：key 和上次一样就什么都不做（拿缓冲区的版本号当 key），返回内容变了没有。
// 光标、选中的字、折叠、滚动都留着（夹到新的行里）。
func (d *Diff) SetText(key any, load func() []string, lang *editor.Language) bool {
	return d.Set(key, func() (old, new []string) { l := load(); return l, l }, lang)
}

// Lines 是现在的每一行（单栏编辑器的内容）。
func (d *diffLayer) Lines() []string { return d.lines[1] }

// trailingOpener 是 s 末尾（去掉空白和行尾注释）的开括号在第几个字节。同一行最多分词一次。
func (d *diffLayer) trailingOpener(line int, s string) (int, bool) {
	src := clean(s)
	t := strings.TrimRight(src, " \t")
	var toks []editor.Token
	tokReady := false
	kindAt := func(off int) editor.TokenKind {
		if d.lang == nil || d.lang.Tokenizer == nil || off < 0 {
			return editor.TokenText
		}
		if !tokReady {
			st := d.stateAt(1, line)
			d.toks, _ = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
			toks = d.toks
			tokReady = true
		}
		for _, tk := range toks {
			if off < tk.End {
				return tk.Kind
			}
		}
		return editor.TokenText
	}
	if d.lang != nil && d.lang.LineComment != "" {
		lc := d.lang.LineComment
		// 从左到右找第一处真正属于注释的 LineComment（避免字符串里的 // 或注释里再次出现的 // 干扰）
		for from := 0; from <= len(t)-len(lc); {
			j := strings.Index(t[from:], lc)
			if j < 0 {
				break
			}
			i := from + j
			if kindAt(i) == editor.TokenComment {
				t = strings.TrimRight(t[:i], " \t")
				break
			}
			from = i + len(lc)
		}
	}
	if t == "" {
		return 0, false
	}
	c := t[len(t)-1]
	for _, p := range d.brackets() {
		if len(p.Open) == 1 && p.Open[0] == c && c != '<' {
			if k := kindAt(len(t) - 1); k == editor.TokenString || k == editor.TokenComment {
				return 0, false
			}
			return len(t) - 1, true
		}
	}
	return 0, false
}

// TabWidth 是上一帧画的时候一个制表符几格（Style.Tab，没设为 4）。
func (d *viewCore) TabWidth() int { return d.tabSize() }

func (d *viewCore) tabSize() int { return d.style.tabSize() }

func indentWidth(s string, tab int) int {
	cols, _ := scanIndent(s, tab)
	return cols
}

// Folded 是折起来的行（头一行，从小到大）。
func (d *diffLayer) Folded() []int { return d.fold.sorted() }

// plainNumbersW 是单栏编辑器行号那一格的右边（按行数的位数）。
func plainNumbersW(n int, cw float32) float32 {
	return 18 + float32(digitCount(max(n, 1)))*cw
}

// plainRow 是第 line 行在 rows 里是第几行（单栏，藏着的返回 -1）：rows 按行号从小到大，二分找。
func (d *diffLayer) plainRow(line int) int {
	i, ok := d.plainSearch(line)
	if !ok {
		return -1
	}
	return i
}

// plainSearch 是单栏第 line 行在显示的行里是第几行（没有时是该插进去的位置，ok 为 false）：rows 按行号从小到大，二分找。
func (d *diffLayer) plainSearch(line int) (int, bool) {
	if d.rows == nil {
		n := len(d.lines[1])
		return min(max(line, 0), n), line >= 0 && line < n
	}
	return slices.BinarySearchFunc(d.rows, line, func(r Row, l int) int { return r.New - l })
}

// stepLine 是从第 line 行往下（n > 0）/ 往上走 n 个看得见的行到第几行：单栏编辑器跳过折起来藏着的行，别的就是 line + n。
func (d *diffLayer) stepLine(line, n int) int {
	if !d.plain || len(d.fold.folded) == 0 {
		return line + n
	}
	i := d.plainRow(line)
	if i < 0 {
		return line + n
	}
	j := i + n
	switch {
	case j < 0:
		return -1
	case j >= d.nrows():
		return len(d.lines[1])
	}
	return d.row(j).New
}

// firstDiff 是 a、b 从第几行开始不一样（一样长且全一样时是长度）。
func firstDiff(a, b []string) int {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	return p
}

// Selection 是选择（新的一边）：起点 (AL, AO)、光标那头 (BL, BO)。
func (d *editLayer) Selection() Range {
	return Range{d.sel.a.line, d.sel.a.off, d.sel.b.line, d.sel.b.off}
}

// SetSelection 设选择（夹到现在的行里；在折起来的行里的展开）。reveal 时把光标滚进视图：本来看不见的滚到离顶上三行
// （跳到定义、搜索结果那样跳得远的），看得见的不动。键盘焦点不动。
func (d *Diff) SetSelection(r Range, reveal bool) {
	a, b := d.clampPos(pos{r.AL, r.AO}), d.clampPos(pos{r.BL, r.BO})
	if d.plain {
		d.fold.reveal(a.line)
		d.fold.reveal(b.line)
	}
	d.sel = selection{side: 1, a: a, b: b}
	d.extra = nil
	d.side, d.goalX = 1, -1
	d.hist.cut()
	if !reveal {
		return
	}
	if first, last := d.vp.VisibleLines(); d.lh > 0 && b.line >= first && b.line <= last {
		d.reveal = true
		return
	}
	if i := d.rowOfLine(1, b.line); i >= 0 {
		d.vp.want = i
		d.reveal = true
	}
}

// lineAtRow 是第 v 个屏幕行对着第几行（带小数）：top / index 是排出来的（TopLine）或估的（LineAtRow）。
func (d *diffLayer) lineAtRow(v float64, top, index func(int) int) float64 {
	v = max(v, 0)
	i := min(index(int(v)), d.nrows()-1)
	frac := 0.0
	if t0, t1 := top(i), top(i+1); t1 > t0 {
		frac = min(max((v-float64(t0))/float64(t1-t0), 0), 1)
	}
	for k := i; k >= 0; k-- {
		if l := d.row(k).New; l >= 0 {
			if k != i {
				frac = 0 // 那里是旧的一边才有的行：算到它上面那一行的开头
			}
			return float64(l) + frac
		}
	}
	return 0
}

// CharBox 是第 line 行第 off 个字节那个字在视图里的框（本地坐标，按上一帧的滚动）：悬停提示、补全列表跟着它摆。
// 那一行藏着、还没画过时 ok 为 false。
func (d *Diff) CharBox(line, off int) (wui.Rect, bool) {
	if !d.hasStyle() || d.lh <= 0 || line < 0 || line >= len(d.lines[1]) {
		return wui.Rect{}, false
	}
	i := d.diffRow(1, line)
	if i < 0 {
		return wui.Rect{}, false
	}
	s := &d.style
	g := d.geomNow(s)
	l := d.cache.line(1, line, s)
	cr := l.l.Caret(l.runeAt(off))
	x := g.paneX[1] + g.textX - d.scrollX[1] + cr.X
	y := float32(d.wrap.top(i)+l.caretRow(off))*g.lh - d.ScrollY
	return wui.Rect{X: x, Y: y, W: g.cw, H: g.lh}, true
}

// Focused 是上一帧视图有键盘焦点。
func (d *editLayer) Focused() bool { return d.focused }

// Focus 让视图下一帧拿到键盘焦点。
func (d *editLayer) Focus() { d.focus = true }

// Command 执行一个编辑器命令（菜单、命令面板来的，和按了它的键一样），做了返回 true；ged 不做的交给 Style.Fallback。
// 还没画过（没有 Style）或新的一边为空时什么都不做。
func (d *Diff) Command(cmd editor.Command) bool {
	if !d.hasStyle() || d.w <= 0 || len(d.lines[1]) == 0 {
		return false
	}
	s := &d.style
	g := d.geomNow(s)
	c, ok := d.caret(s)
	if !ok {
		c = d.sel.b
	}
	if !d.exec(cmd, c, g, s) {
		return false
	}
	d.vp.clamp(g)
	if s.Changed != nil {
		s.Changed()
	}
	return true
}

// FoldImports 折起前 200 行里第一段能折的导入（docs.EditorView 要的；见 folder.imports）。
func (d *Diff) FoldImports() bool { return d.fold.imports() }
