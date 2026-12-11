package ged

import (
	"slices"
	"strings"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 单栏编辑器的折叠照 VS Code 没有语法树时的做法（和 mygo 的编辑器一样）：行尾是开括号的，折到配对的闭括号前一行
// （闭括号那行留着）；别的折到后面缩进比它深的行（末尾的空行不算）。折起来时那一行后面画一个“⋯”，点它或点行号
// 右边的箭头展开；光标挪进折起来的行里时自动展开。

// folder 是单栏编辑器的折叠：折起来的段、手动折叠标记、行号右边的箭头和行尾的“⋯”。折了、展开了以后让 Diff 重排行（refold）。
type folder struct {
	d        *Diff
	folded   map[int]int      // 折起来的：头一行 → 藏到第几行（含）
	manual   map[int]bool     // FoldSelection 手动折起来的头一行：在范围外编辑时保留，不被 fix 清掉
	hover    bool             // 指针在行号那块上（画能折的箭头）
	ellipses map[int]wui.Rect // 这一帧折起来的行后面那个“⋯”在哪（本地坐标）
	canCache map[int]bool     // 按行缓存 can(line) 结果，避免悬停装订线时每帧重复分词和括号扫描
	canVer   uint64           // canCache 对应的 linesVer
	canTab   int
	canLang  *editor.Language
}

// clearCanCache 清空 can(line) 缓存。
func (fo *folder) clearCanCache() {
	fo.canCache = nil
	fo.canVer = 0
}

// sorted 是折起来的行（头一行，从小到大）。
func (fo *folder) sorted() []int {
	out := make([]int, 0, len(fo.folded))
	for l := range fo.folded {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// rows 是单栏的行：每行一个 Same，折起来的段藏掉（头一行留着）；什么都没折时是 nil（不存，见 row）。
func (fo *folder) rows() []Row {
	d := fo.d
	if len(fo.folded) == 0 {
		return nil
	}
	n := len(d.lines[1])
	rows := make([]Row, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, Row{Kind: Same, Old: i, New: i})
		if end, ok := fo.folded[i]; ok && end > i {
			i = end
		}
	}
	return rows
}

// end 是第 line 行能折到第几行（含），不能折 ok 为 false。
func (fo *folder) end(line int) (int, bool) {
	d := fo.d
	if d.bare {
		return 0, false
	}
	lines := d.lines[1]
	n := len(lines)
	if line < 0 || line >= n-1 {
		return 0, false
	}
	s := lines[line]
	tab := d.tabSize()
	in := indentCols(s, tab)
	if in < 0 {
		return 0, false
	}
	if open, ok := d.trailingOpener(line, s); ok {
		if _, m, ok := d.matchBracket(1, pos{line, open}); ok {
			switch {
			case m.line > line+1:
				return m.line - 1, true
			case m.line == line+1:
				return 0, false
			}
		}
	}
	end := line
	for i := line + 1; i < n; i++ {
		c := indentCols(lines[i], tab)
		if c < 0 {
			continue
		}
		if c <= in {
			break
		}
		end = i
	}
	return end, end > line
}

// can 是第 line 行能不能折（画行号右边的箭头用，按行缓存结果，按 linesVer / 语言 / 制表符校验）。
func (fo *folder) can(line int) bool {
	d := fo.d
	if d.bare {
		return false
	}
	lines := d.lines[1]
	if line < 0 || line >= len(lines)-1 {
		return false
	}
	tab := d.tabSize()
	if fo.canCache == nil || fo.canVer != d.linesVer || fo.canTab != tab || fo.canLang != d.lang {
		fo.canCache = nil
		fo.canVer, fo.canTab, fo.canLang = d.linesVer, tab, d.lang
	}
	if v, ok := fo.canCache[line]; ok {
		return v
	}
	res := fo.computeCan(line, lines, tab)
	if fo.canCache == nil || len(fo.canCache) >= 4096 {
		fo.canCache = make(map[int]bool, 64)
	}
	fo.canCache[line] = res
	return res
}

func (fo *folder) computeCan(line int, lines []string, tab int) bool {
	d := fo.d
	in := indentCols(lines[line], tab)
	if in < 0 {
		return false
	}
	if open, ok := d.trailingOpener(line, lines[line]); ok {
		if _, m, ok := d.matchBracket(1, pos{line, open}); ok {
			switch {
			case m.line > line+1:
				return true
			case m.line == line+1:
				return false
			}
		}
	}
	for i := line + 1; i < min(len(lines), line+50); i++ {
		if c := indentCols(lines[i], tab); c >= 0 {
			return c > in
		}
	}
	return false
}

// has 是第 line 行折起来了没有（它后面的行藏着）。
func (fo *folder) has(line int) bool { _, ok := fo.folded[line]; return ok }

// fold 折起第 line 行（能折的话），返回折了没有。光标在藏起来的行里时挪到这一行的行尾。
func (fo *folder) fold(line int) bool {
	d := fo.d
	if !d.plain || fo.has(line) {
		return false
	}
	end, ok := fo.end(line)
	if !ok {
		return false
	}
	fo.folded[line] = end
	delete(fo.manual, line)
	fo.after()
	return true
}

// unfold 展开第 line 行（折着的话），返回展开了没有。
func (fo *folder) unfold(line int) bool {
	d := fo.d
	if _, ok := fo.folded[line]; !ok {
		return false
	}
	delete(fo.folded, line)
	delete(fo.manual, line)
	d.refold()
	return true
}

// toggle 折起或展开第 line 行。
func (fo *folder) toggle(line int) bool {
	if fo.has(line) {
		return fo.unfold(line)
	}
	return fo.fold(line)
}

// foldAll 把能折的都折起（里面的也折，展开外层时里面的还折着，像 VS Code），UnfoldAll 都展开。
func (fo *folder) foldAll() { fo.level(0) }

func (fo *folder) unfoldAll() {
	d := fo.d
	if len(fo.folded) == 0 {
		return
	}
	clear(fo.folded)
	clear(fo.manual)
	d.refold()
}

// foldRange 是能折的一段：第 start 行折到第 end 行（含），depth 是第几层（最外层是 1）。
type foldRange struct{ start, end, depth int }

// ranges 是能折的每一段，按头一行从小到大。缩进折叠用单调栈一次 O(N) 算齐，避免全缩进文件 O(N^2)。
func (fo *folder) ranges() []foldRange {
	d := fo.d
	lines := d.lines[1]
	n := len(lines)
	if d.bare || n < 2 {
		return nil
	}
	tab := d.tabSize()
	indentEnd := make([]int, n)
	type indItem struct{ line, ind int }
	var indStack []indItem
	lastNonBlank := -1
	for i, s := range lines {
		in := indentCols(s, tab)
		if in < 0 {
			continue
		}
		for len(indStack) > 0 && indStack[len(indStack)-1].ind >= in {
			top := indStack[len(indStack)-1]
			indStack = indStack[:len(indStack)-1]
			if lastNonBlank > top.line {
				indentEnd[top.line] = lastNonBlank
			}
		}
		indStack = append(indStack, indItem{i, in})
		lastNonBlank = i
	}
	for _, top := range indStack {
		if lastNonBlank > top.line {
			indentEnd[top.line] = lastNonBlank
		}
	}

	var out []foldRange
	var stack []int // 包着现在这行的那几段的末行
	for i := 0; i < n-1; i++ {
		for len(stack) > 0 && stack[len(stack)-1] < i {
			stack = stack[:len(stack)-1]
		}
		s := lines[i]
		if indentCols(s, tab) < 0 {
			continue
		}
		end, ok := indentEnd[i], indentEnd[i] > i
		if open, hasOpen := d.trailingOpener(i, s); hasOpen {
			if _, m, found := d.matchBracket(1, pos{i, open}); found {
				switch {
				case m.line > i+1:
					end, ok = m.line-1, true
				case m.line == i+1:
					ok = false
				}
			}
		}
		if ok {
			out = append(out, foldRange{i, end, len(stack) + 1})
			stack = append(stack, end)
		}
	}
	return out
}

// level 折起第 level 层的（0 是每一层都折）；别的折叠先都展开（VS Code 的“折叠级别 n”）。
func (fo *folder) level(level int) {
	d := fo.d
	if !d.plain {
		return
	}
	clear(fo.folded)
	clear(fo.manual)
	for _, f := range fo.ranges() {
		if level == 0 || f.depth == level {
			fo.folded[f.start] = f.end
		}
	}
	fo.after()
}

// blockAt 是包着第 line 行的、最里面那段能折的（line 自己能折就是它）：头一行和末行。
func (fo *folder) blockAt(line int) (start, end int, ok bool) {
	for l := line; l >= 0; l-- {
		if e, can := fo.end(l); can && e >= line {
			return l, e, true
		}
		if line-l > 5000 { // 太远了不找（大文件里一直往上扫）
			break
		}
	}
	return 0, 0, false
}

// foldRecursive 折起光标那一块和它里面的每一块；UnfoldRecursive 展开光标那一块和它里面的。
func (fo *folder) foldRecursive() bool {
	d := fo.d
	h, end, ok := fo.blockAt(d.sel.b.line)
	if !ok {
		return false
	}
	for i := h; i <= end; i++ {
		if e, can := fo.end(i); can {
			fo.folded[i] = e
			delete(fo.manual, i)
		}
	}
	fo.after()
	return true
}

func (fo *folder) unfoldRecursive() bool {
	d := fo.d
	line := d.sel.b.line
	h, end, ok := fo.blockAt(line)
	if f, folded := fo.folded[line]; folded {
		h, end, ok = line, f, true
	}
	if !ok {
		return false
	}
	changed := false
	for l := range fo.folded {
		if l >= h && l <= end {
			delete(fo.folded, l)
			delete(fo.manual, l)
			changed = true
		}
	}
	if changed {
		d.refold()
	}
	return changed
}

// command 做折叠的命令（单栏编辑器），ok 是 cmd 是折叠的命令；done 是做了什么。
func (fo *folder) command(cmd editor.Command) (done, ok bool) {
	d := fo.d
	line := d.sel.b.line
	switch cmd {
	case editor.Fold:
		return fo.foldAt(), true
	case editor.Unfold:
		if !fo.unfoldAt() {
			if h, ok := fo.hiddenBy(line); ok {
				return fo.unfold(h), true
			}
			return false, true
		}
		return true, true
	case editor.ToggleFold:
		if fo.unfoldAt() {
			return true, true
		}
		return fo.foldAt(), true
	case editor.FoldAll:
		fo.foldAll()
		return true, true
	case editor.UnfoldAll:
		fo.unfoldAll()
		return true, true
	case editor.FoldRecursive:
		return fo.foldRecursive(), true
	case editor.UnfoldRecursive:
		return fo.unfoldRecursive(), true
	case editor.FoldSelection:
		a, b := d.sel.span()
		if b.line > a.line {
			fo.folded[a.line] = b.line
			if fo.manual == nil {
				fo.manual = map[int]bool{}
			}
			fo.manual[a.line] = true
			fo.after()
		}
		return true, true
	}
	if cmd >= editor.FoldLevel1 && cmd <= editor.FoldLevel9 {
		fo.level(int(cmd-editor.FoldLevel1) + 1)
		return true, true
	}
	return false, false
}

// foldAt 折起光标所在的那一块：光标那一行能折就折它，不然往上找包着它的那一行（最多往上扫 5000 行）。
func (fo *folder) foldAt() bool {
	d := fo.d
	line := d.sel.b.line
	for l := line; l >= 0 && line-l <= 5000; l-- {
		if end, ok := fo.end(l); ok && end >= line && !fo.has(l) {
			return fo.fold(l)
		}
	}
	return false
}

// unfoldAt 展开光标那一行（折着的话）。
func (fo *folder) unfoldAt() bool { return fo.unfold(fo.d.sel.b.line) }

// after 折了以后重排行，光标、选中的字在藏起来的行里就挪到头一行的行尾。多光标里别的光标也一样挪
// （留在藏着的行里，打字、删行就改了看不见的字），挪到一处的并成一个。
func (fo *folder) after() {
	d := fo.d
	d.refold()
	hide := func(p *pos) {
		if h, ok := fo.hiddenBy(p.line); ok {
			*p = pos{h, len(d.lines[1][h])}
		}
	}
	hide(&d.sel.a)
	hide(&d.sel.b)
	if len(d.extra) > 0 {
		for i := range d.extra {
			hide(&d.extra[i].a)
			hide(&d.extra[i].b)
		}
		normalizeCursors(d, false)
	}
}

// hiddenBy 是第 line 行藏在哪一行的折叠里（最外层的头一行）。
func (fo *folder) hiddenBy(line int) (int, bool) {
	best, ok := 0, false
	for h, end := range fo.folded {
		if line > h && line <= end && (!ok || h < best) {
			best, ok = h, true
		}
	}
	return best, ok
}

// fix 在内容变了以后丢掉不再成立的折叠（头一行没了、变成不能折了），折到哪按现在的字重算；
// FoldSelection 手动折起来的只要行范围仍有效就保留。
func (fo *folder) fix() {
	n := len(fo.d.lines[1])
	for h, curEnd := range fo.folded {
		if fo.manual[h] {
			if h < 0 || h >= n-1 || curEnd <= h {
				delete(fo.folded, h)
				delete(fo.manual, h)
			} else if curEnd >= n {
				fo.folded[h] = n - 1
			}
			continue
		}
		end, ok := fo.end(h)
		if !ok {
			delete(fo.folded, h)
			continue
		}
		fo.folded[h] = end
	}
}

// reveal 让第 line 行露出来（展开藏着它的折叠），返回展开了没有。
func (fo *folder) reveal(line int) bool {
	d := fo.d
	changed := false
	for {
		h, ok := fo.hiddenBy(line)
		if !ok {
			break
		}
		delete(fo.folded, h)
		delete(fo.manual, h)
		changed = true
	}
	if changed {
		d.refold()
	}
	return changed
}

// foldGutterW 是单栏编辑器行号右边放折叠箭头的那一格多宽。
const foldGutterW = 16

// inGutter 是 x（本地坐标）在折叠箭头那一格里。
func (fo *folder) inGutter(x float32, g geom) bool {
	d := fo.d
	return d.plain && !d.bare && x >= g.numR+4 && x < g.numR+4+foldGutterW
}

// paintMark 画第 line 行行号右边的折叠箭头：折着的一直画（›），能折的指针在行号那块上时才画（⌄），像 VS Code。
func (fo *folder) paintMark(p *wui.Painter, x0, y float32, line int, g geom, s *Style) {
	folded := fo.has(line)
	if !folded {
		if !fo.hover {
			return
		}
		// can 要这一行的分词状态（行尾的括号是不是在注释、字符串里）：画的时候只用这一帧的预算算，没算到的先不画箭头
		// （下一帧接着算）——不然刚跳到大文件末尾时指针一进行号那块，这一帧就同步从头分到这里，卡住几百毫秒。
		if _, _, ok := fo.d.stateNow(1, line); !ok || !fo.can(line) {
			return
		}
	}
	c := s.Code.LineNumber
	cx, cy := x0+g.numR+4+foldGutterW/2, y+g.lh/2
	const k = 3.5
	if folded {
		pts := [3][2]float32{{cx - k/2, cy - k}, {cx + k/2, cy}, {cx - k/2, cy + k}}
		p.StrokePolyline(pts[:], 1.3, c)
		return
	}
	pts := [3][2]float32{{cx - k, cy - k/2}, {cx, cy + k/2}, {cx + k, cy - k/2}}
	p.StrokePolyline(pts[:], 1.3, c)
}

// paintEllipsis 在折起来的那一行的字后面画一个“⋯”的小框（点了展开），记下它在哪（本地坐标）。
func (fo *folder) paintEllipsis(p *wui.Painter, r wui.Rect, l *lineLayout, line int, sx, y float32, g geom, s *Style) {
	if !fo.has(line) {
		return
	}
	x := sx + l.w + g.cw
	box := wui.Rect{X: x, Y: y + 3, W: 2.4 * g.cw, H: g.lh - 6}
	p.Fill(box, s.Code.LineNumber.Alpha(0.18), 3)
	gs := fo.d.cache.dotsGlyphs(s.Font)
	base := y + (g.lh-(g.asc+g.desc))/2 + g.asc
	p.Glyphs(gs, box.X+(box.W-glyphsW(gs))/2, base, s.Code.LineNumber)
	if fo.ellipses == nil {
		fo.ellipses = map[int]wui.Rect{}
	}
	fo.ellipses[line] = wui.Rect{X: box.X - r.X, Y: box.Y - r.Y, W: box.W, H: box.H}
}

// ellipsisAt 是 (x, y)（本地坐标）点在哪一行的“⋯”上。
func (fo *folder) ellipsisAt(x, y float32) (int, bool) {
	for line, b := range fo.ellipses {
		if b.Contains(wui.Point{X: x, Y: y}) && fo.has(line) {
			return line, true
		}
	}
	return 0, false
}

// shiftRange 按已知编辑区间 [at, at+del) → [at, at+add) 挪折叠并校验，避免在已知范围时再扫整篇行切片。
func (fo *folder) shiftRange(at, del, add int) {
	if len(fo.folded) == 0 {
		return
	}
	delta := add - del
	oneLine := del == 1 && add == 1 // 只改了第 at 行，行数没变
	editEnd := at + del
	out := map[int]int{}
	var outManual map[int]bool
	markManual := func(h int) {
		if outManual == nil {
			outManual = map[int]bool{}
		}
		outManual[h] = true
	}
	for h, end := range fo.folded {
		man := fo.manual[h]
		switch {
		case h < at:
			if man && end >= editEnd {
				end += delta
			}
			out[h] = end
			if man {
				markManual(h)
			}
		case h == at && oneLine:
			out[h] = end
			if man {
				markManual(h)
			}
		case h >= editEnd:
			out[h+delta] = end + delta
			if man {
				markManual(h + delta)
			}
		}
	}
	fo.folded, fo.manual = out, outManual
	fo.fix()
}

// shift 在内容从 before 变成 now 以后挪折叠：改的那段前面的不动，后面的跟着挪行号，头一行在改的那段里的丢掉
// ——只改了头一行这一行的（在折起来的那行上打字，光标就在那里）留着；然后按现在的字重算每个折到哪（不能折了的丢掉）。
func (fo *folder) shift(before, now []string) {
	if len(fo.folded) == 0 {
		return
	}
	first, del, add := diffSpan(before, now)
	fo.shiftRange(first, del, add)
}

// imports 折起前 200 行里第一段能折的导入（import ( / import { / use {……），折了返回 true。
func (fo *folder) imports() bool {
	d := fo.d
	lines := d.lines[1]
	for i := 0; i < len(lines) && i < 200; i++ {
		t := strings.TrimSpace(lines[i])
		if (strings.HasPrefix(t, "import") || strings.HasPrefix(t, "use ") || strings.HasPrefix(t, "from ")) && fo.can(i) {
			return fo.fold(i)
		}
	}
	return false
}
