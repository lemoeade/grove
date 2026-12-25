package ged

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/words"
)

// 多光标：主光标是 d.sel，别的在 d.extra（都在新的一边，按位置排好、不重叠）。改字的命令在每个光标上各做一遍
// （从下往上，eachCursor），一个光标改的字把别的光标跟着挪（change.mapPos），整个命令是一步撤销
// （undoLog）。按行的命令（挪行、复制行、缩进、注释……）先把行挨着的光标并成一块，每块做一遍（eachBlock）。
// 查找、跳行、补全这些一次性的只照主光标做，先收成一个光标。

// multiState 是多光标的状态。
type multiState struct {
	sel      selection     // 主光标
	extra    []selection   // 别的光标（不含主光标）
	goals    []float32     // 每个光标（按位置排）上下挪时停在的 x，-1 没记着；光标换过以后是 nil
	inMulti  bool          // 正在一个个光标上做（命令看见的 d.sel 只是其中一个）
	block    *[2]int       // eachBlock 正在做的那块是第几行到第几行（含）；块里只有一个光标、没在做时是 nil
	recs     []change      // inMulti 时在这个光标上改了哪些字
	pending  []lineEdit    // 新的一边改了、别的还没跟上的（flush 用掉）：inMulti 时几个光标的攒在一起
	kept     *steadied     // pending 里第一处改动以前正看着的样子（steady.go），单栏编辑器是 nil
	cutParts []string      // inMulti 时 CutToLineEnd 剪下的字（从下往上），做完一起放进剪贴板
	selUndo  [][]selection // 撤销选区变化：以前的光标们（最后一个是主光标）
	selRedo  [][]selection
	larger   [][]selection // 扩大选区前的光标们（缩小选区时一层层退回去）
	wordy    []selection   // 没选字按 ⌘D 选出来的光标们：还是它们时接着只找整个的词（selectNext）
}

// change 是一次改字：[a, b) 换成了到 e 为止的字。
type change struct{ a, b, e pos }

// mapPos 把改字前的位置 p 挪到改字后：在前面的不动，在后面的跟着挪，在换掉的那段里的放到开头。
func (c change) mapPos(p pos) pos {
	switch {
	case p.less(c.a):
		return p
	case !p.less(c.b):
		if p.line == c.b.line {
			return pos{c.e.line, c.e.off + p.off - c.b.off}
		}
		return pos{p.line + c.e.line - c.b.line, p.off}
	}
	return c.a
}

func (s selection) mapped(c change) selection {
	return selection{side: s.side, a: c.mapPos(s.a), b: c.mapPos(s.b)}
}

// cursors 是所有光标按位置排好，prim 是主光标是第几个。
func (m *multiState) cursors() (all []selection, prim int) {
	all = append(slices.Clone(m.extra), m.sel)
	prim = len(all) - 1
	all, prim = sortSels(all, prim)
	return all, prim
}

// sortSels 按开头排好、把重叠（或一样）的并起来；prim 跟着主光标走。
func sortSels(all []selection, prim int) ([]selection, int) {
	if len(all) <= 1 {
		return all, 0
	}
	type item struct {
		s    selection
		prim bool
	}
	items := make([]item, len(all))
	for i, s := range all {
		items[i] = item{s, i == prim}
	}
	slices.SortStableFunc(items, func(x, y item) int {
		xa, _ := x.s.span()
		ya, _ := y.s.span()
		switch {
		case xa.less(ya):
			return -1
		case ya.less(xa):
			return 1
		}
		return 0
	})
	out := items[:0]
	for _, it := range items {
		if n := len(out); n > 0 {
			la, lb := out[n-1].s.span()
			a, b := it.s.span()
			if a.less(lb) || a == la || a == lb && (it.s.empty() || out[n-1].s.empty()) { // 重叠、一样、挨着光标的并起来
				if lb.less(b) {
					lb = b
				}
				// 光标在哪一头听主光标的（都不是时听后一个的，它没选字就听另一个的）：不然 ⇧↑ 选到并起来以后，再按就往回缩了
				by, other := it.s, out[n-1].s
				if out[n-1].prim {
					by, other = other, by
				}
				if by.empty() {
					by = other
				}
				if by.b.less(by.a) {
					la, lb = lb, la
				}
				out[n-1] = item{selection{side: 1, a: la, b: lb}, out[n-1].prim || it.prim}
				continue
			}
		}
		out = append(out, it)
	}
	sels := make([]selection, len(out))
	prim = len(out) - 1
	for i, it := range out {
		sels[i] = it.s
		if it.prim {
			prim = i
		}
	}
	return sels, prim
}

// setCursors 换上所有光标（排好、并好），all[prim] 是主光标，滚到看得见。
func (d *editLayer) setCursors(all []selection, prim int) {
	d.place(all, prim)
	d.side, d.reveal = 1, true
}

func (d *editLayer) place(all []selection, prim int) {
	all, prim = sortSels(all, prim)
	d.sel, d.extra, d.goals = all[prim], slices.Concat(all[:prim], all[prim+1:]), nil
}

// placeGoals 同 setCursors，goals 是 all 里每个光标上下挪时停在的 x（all、goals 都按位置排）。有并掉的就不记了。
func (d *editLayer) placeGoals(all []selection, prim int, goals []float32) {
	d.setCursors(all, prim)
	d.goalX = goals[prim]
	if len(d.extra)+1 == len(goals) {
		d.goals = goals
	}
}

// cursorGoals 是 n 个光标（按位置排）上下挪时停在的 x，没记着的是 -1。
func (d *editLayer) cursorGoals(n int) []float32 {
	switch n {
	case 1:
		return []float32{d.goalX}
	case len(d.goals):
		return slices.Clone(d.goals)
	}
	return slices.Repeat([]float32{-1}, n)
}

// clampCursors 在行变了、折叠了以后把光标们夹到现在的行里，到了一处的并成一个。
func (d *Diff) clampCursors() {
	if d.sel.side != 1 {
		return
	}
	all := d.snapSel()
	for i, c := range all {
		all[i] = selection{side: 1, a: d.clampPos(c.a), b: d.clampPos(c.b)}
	}
	d.place(all, len(all)-1)
}

// follow 在别处改了新的一边的字以后让光标们（和“在选区里查找”框着的那段）跟着挪，move 是改之前的位置到了哪。
func (d *editLayer) follow(move func(pos) pos) {
	d.search.follow(move)
	if d.sel.side != 1 {
		return
	}
	d.sel.a, d.sel.b = move(d.sel.a), move(d.sel.b)
	for i, c := range d.extra {
		d.extra[i].a, d.extra[i].b = move(c.a), move(c.b)
	}
}

// dropCursor 去掉在 p 的那个光标（或者选中的字里有 p 的那个），至少留一个。没有去掉返回 false。
func (d *editLayer) dropCursor(p pos) bool {
	all := d.snapSel()
	i := slices.IndexFunc(all, func(c selection) bool {
		a, b := c.span()
		return !p.less(a) && !b.less(p)
	})
	if i < 0 || len(all) == 1 {
		return false
	}
	d.place(slices.Delete(all, i, i+1), len(all)-2)
	return true
}

// collapse 只留主光标。
func (d *editLayer) collapse() { d.extra = nil }

// Selections 是所有光标 / 选中的字（新的一边），按位置排好，主光标是最后一个。
func (d *editLayer) Selections() []Range {
	out := make([]Range, 0, len(d.extra)+1)
	for _, s := range d.extra {
		out = append(out, Range{s.a.line, s.a.off, s.b.line, s.b.off})
	}
	return append(out, d.Selection())
}

// SetSelections 换上几个光标（最后一个是主光标），reveal 同 SetSelection。只给一个时和 SetSelection 一样。
func (d *Diff) SetSelections(rs []Range, reveal bool) {
	if len(rs) == 0 {
		return
	}
	d.SetSelection(rs[len(rs)-1], reveal)
	if len(rs) == 1 {
		return
	}
	all := make([]selection, 0, len(rs))
	for _, r := range rs {
		a, b := d.clampPos(pos{r.AL, r.AO}), d.clampPos(pos{r.BL, r.BO})
		if d.plain {
			d.fold.reveal(a.line)
			d.fold.reveal(b.line)
		}
		all = append(all, selection{side: 1, a: a, b: b})
	}
	d.setCursors(all, len(all)-1)
	d.fold.show(d.extra) // 两处折叠交错着时，后面展开的那处会让前面看过的行又藏起来
	d.reveal = reveal && d.reveal
}

// noteSel 记下改之前的光标们（撤销选区变化用）：before 和现在不一样时压进 selUndo；在旧的一边选的字不记。
func (d *editLayer) noteSel(before []selection) {
	if before[0].side != 1 || slices.Equal(d.snapSel(), before) {
		return
	}
	d.selUndo = append(d.selUndo, before)
	if len(d.selUndo) > 100 {
		d.selUndo = d.selUndo[1:]
	}
	d.selRedo = nil
}

// snapSel 是现在的光标们（主光标最后）。
func (d *editLayer) snapSel() []selection { return append(slices.Clone(d.extra), d.sel) }

// stepSel 撤销（redo 时重做）一次选区变化；clamp 把记下的位置夹到现在的行里。
func (d *editLayer) stepSel(redo bool, clamp func(pos) pos) {
	from, to := &d.selUndo, &d.selRedo
	if redo {
		from, to = to, from
	}
	if len(*from) == 0 {
		return
	}
	prev := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, d.snapSel())
	for i := range prev {
		prev[i] = selection{side: 1, a: clamp(prev[i].a), b: clamp(prev[i].b)}
	}
	d.setCursors(prev, len(prev)-1)
}

// eachCursor 在每个光标上做一遍 f（i 是这个光标按位置排第几个），从下往上：改的字不动上面还没做的。
func (d *Diff) eachCursor(s *Style, f func(i int)) {
	all, prim := d.cursors()
	if len(all) == 1 {
		f(0)
		d.setCursors([]selection{d.sel}, 0)
		return
	}
	goals := d.cursorGoals(len(all))
	m := movedSels{all: all, upTo: make([]int, len(all))}
	d.together(s, func() {
		for i := len(all) - 1; i >= 0; i-- {
			d.sel, d.goalX, d.recs = all[i], goals[i], d.recs[:0]
			f(i)
			all[i], goals[i] = d.sel, d.goalX
			m.follow(d.recs, i, i)
		}
	})
	m.finish()
	if len(d.cutParts) > 0 {
		slices.Reverse(d.cutParts) // 按文件里的顺序拼
		s.Copy(text.Copied{Text: strings.Join(d.cutParts, "\n")})
		d.cutParts = nil
	}
	d.placeGoals(all, prim, goals)
}

// together 让 f 里在几个光标上改的字合成一步撤销；都改完了视图才跟上（flush）。
func (d *Diff) together(s *Style, f func()) {
	d.inMulti, d.hist.some = true, false
	f()
	d.inMulti = false
	d.verify()
	d.flush()
}

// movedSels 是从下往上一处处改字时别的光标跟着挪。下面做过的光标大多只是行号差几行，攒着（lines），最后一起加：
// 每改一处都全挪一遍的话，几千个光标时打一个字要几百毫秒。同一行里做过的光标（一行压缩过的 JSON 里选中所有相同的）
// 也一样攒着（cols）：all[from:end] 都从 row 这一行开始，行里的位置还差 cols-colTo[j] 没加。
type movedSels struct {
	all   []selection
	upTo  []int // all[i] 的行号加到 lines 是几的时候了
	lines int   // 到现在一共多了几行

	row, from, end int   // 攒着行里位置的那一行和那些光标；end 是 0 时没有
	cols           int   // row 这一行里到现在一共多了几个字节
	colTo          []int // all[j] 行里的位置加到 cols 是几的时候了
}

// follow 在第 i0 到 i1 个光标（它们自己已经挪好了）改了 cs 以后挪别的光标。
func (m *movedSels) follow(cs []change, i0, i1 int) {
	for _, c := range cs {
		for j := i0 - 1; j >= 0; j-- { // 上面的：改到它那里才动
			if _, end := m.all[j].span(); end.less(c.a) {
				break
			}
			m.all[j] = m.all[j].mapped(c)
		}
		n := c.e.line - c.b.line
		if !m.sameRow(c, i1) {
			m.settle()
			for j := i1 + 1; j < len(m.all); j++ { // 下面的：和改的末尾在一行的，行里的位置也要挪
				m.catchUp(j)
				if start, _ := m.all[j].span(); start.line > c.b.line {
					break
				}
				m.all[j] = m.all[j].mapped(c)
				m.upTo[j] += n
			}
			if n != 0 || c.a.line != c.b.line { // 行拆了 / 并了：攒着的那些不一定还在那一行
				m.end = 0
			}
		}
		m.lines += n
	}
	for i := i0; i <= i1; i++ {
		m.upTo[i] = m.lines
	}
	m.join(i0, i1)
}

// sameRow 看 c 是不是只在攒着的那一行里、在那些光标前面改了字（行数没变）：是的话它们都往后挪一样多，记在 cols 里。
func (m *movedSels) sameRow(c change, i1 int) bool {
	if m.end == 0 || m.from != i1+1 || c.a.line != m.row || c.b.line != m.row || c.e.line != m.row {
		return false
	}
	if first, _ := m.all[m.from].span(); first.off+m.cols-m.colTo[m.from] < c.b.off {
		return false
	}
	if m.end < len(m.all) { // 这一行后面还有没攒着的光标：照老办法一个个挪
		m.catchUp(m.end)
		if start, _ := m.all[m.end].span(); start.line <= m.row {
			return false
		}
	}
	m.cols += c.e.off - c.b.off
	return true
}

// join 把刚做完的光标（只有一个时）接到攒着的那些前面；不在同一行、或者跑到它们后面去了的，从它重新攒。
func (m *movedSels) join(i0, i1 int) {
	if i0 != i1 {
		m.settle()
		m.end = 0
		return
	}
	if m.colTo == nil {
		m.colTo = make([]int, len(m.all))
	}
	start, end := m.all[i0].span()
	if m.end > 0 && m.from == i0+1 && start.line == m.row && end.line == m.row {
		if first, _ := m.all[m.from].span(); end.off <= first.off+m.cols-m.colTo[m.from] {
			m.from, m.colTo[i0] = i0, m.cols
			return
		}
	}
	m.settle()
	m.row, m.from, m.end, m.cols, m.colTo[i0] = start.line, i0, i0+1, 0, 0
}

// settle 把攒着的行里位置加上（那些光标还算在这一行里攒着）。
func (m *movedSels) settle() {
	if m.end == 0 {
		return
	}
	for j := m.from; j < m.end; j++ {
		if n := m.cols - m.colTo[j]; n != 0 {
			if m.all[j].a.line == m.row {
				m.all[j].a.off += n
			}
			if m.all[j].b.line == m.row {
				m.all[j].b.off += n
			}
		}
		m.colTo[j] = m.cols
	}
}

func (m *movedSels) catchUp(j int) {
	n := m.lines - m.upTo[j]
	m.all[j].a.line += n
	m.all[j].b.line += n
	m.upTo[j] = m.lines
}

func (m *movedSels) finish() {
	m.settle()
	for j := range m.all {
		m.catchUp(j)
	}
}

// collapseCmd 是多光标时先收成一个光标、只照主光标做的命令（全选、撤销、查找、跳行、补全……）。
func collapseCmd(cmd editor.Command) bool {
	switch cmd {
	case editor.SelectAll, editor.Undo, editor.Redo, editor.Find, editor.FindReplace, editor.GoToLine,
		editor.ShowCompletions, editor.GoToDefinition, editor.ShowHover, editor.TrimTrailingWhitespace:
		return true
	}
	return false
}

// blockCmd 是按行做的命令：多光标时行挨着的光标并成一块，每块做一遍。
func blockCmd(cmd editor.Command) bool {
	switch cmd {
	case editor.MoveLinesUp, editor.MoveLinesDown, editor.DuplicateLinesUp, editor.DuplicateLinesDown, editor.DeleteLine,
		editor.Indent, editor.Outdent, editor.Backtab, editor.ToggleComment, editor.ToggleBlockComment, editor.JoinLines,
		editor.SortLines, editor.SortLinesCaseInsensitive, editor.ReverseLines, editor.UniqueLines:
		return true
	}
	return false
}

// cursorCmd 是在每个光标上各做一遍的命令（挪光标、删字、换行……）。
func cursorCmd(cmd editor.Command) bool {
	switch cmd {
	case editor.MoveLeft, editor.SelectLeft, editor.MoveRight, editor.SelectRight, editor.MoveUp, editor.SelectUp,
		editor.MoveDown, editor.SelectDown, editor.MoveWordLeft, editor.MoveSubwordLeft, editor.SelectWordLeft,
		editor.SelectSubwordLeft, editor.MoveWordRight, editor.MoveSubwordRight, editor.SelectWordRight,
		editor.SelectSubwordRight, editor.MoveLineStart, editor.SelectLineStart, editor.MoveLineEnd, editor.SelectLineEnd,
		editor.MoveDocStart, editor.SelectDocStart, editor.MoveDocEnd, editor.SelectDocEnd, editor.MoveParagraphUp,
		editor.SelectParagraphUp, editor.MoveParagraphDown, editor.SelectParagraphDown, editor.MoveToBracket,
		editor.SelectToBracket, editor.MovePageUp, editor.SelectPageUp, editor.MovePageDown, editor.SelectPageDown,
		editor.SelectLine, editor.Backspace, editor.Delete, editor.DeleteWordLeft,
		editor.DeleteSubwordLeft, editor.DeleteWordRight, editor.DeleteSubwordRight, editor.DeleteToLineStart,
		editor.DeleteToLineEnd, editor.CutToLineEnd, editor.Newline, editor.NewlineBelow, editor.NewlineAbove,
		editor.Transpose, editor.Tab, editor.Uppercase, editor.Lowercase, editor.TitleCase, editor.SnakeCase,
		editor.KebabCase, editor.CamelCase, editor.PascalCase:
		return true
	}
	return false
}

// eachBlock 做按行的命令：行重叠、挨着的光标一块，每块（从下往上）把整块的行当选中的做一遍。块里只有一个光标时和
// 单光标一样；有几个时各自按自己那一行挪（行号跟着块挪，行里的位置跟着那一行多出 / 少了的字挪）；删行、合并行
// 以后一块只剩一个光标。
func (d *Diff) eachBlock(cmd editor.Command, g geom, s *Style) bool {
	all, prim := d.cursors()
	type block struct{ i0, i1, l0, l1 int }
	var blocks []block
	for i, c := range all {
		l0, l1 := spanLines(c)
		if n := len(blocks); n > 0 && l0 <= blocks[n-1].l1+1 {
			blocks[n-1].i1, blocks[n-1].l1 = i, max(blocks[n-1].l1, l1)
			continue
		}
		blocks = append(blocks, block{i, i, l0, l1})
	}
	ok := false
	drop := map[int]bool{}
	m := movedSels{all: all, upTo: make([]int, len(all))}
	d.together(s, func() {
		for k := len(blocks) - 1; k >= 0; k-- {
			b := blocks[k]
			oldBlock := slices.Clone(d.lines[1][b.l0 : b.l1+1])
			one := b.i0 == b.i1
			union := all[b.i0]
			if !one { // 最后一行是空行时选区看不出包不包着它（选到行头的那一行不算）：另外记着是哪几行
				union = selection{side: 1, a: pos{b.l0, 0}, b: pos{b.l1, len(oldBlock[b.l1-b.l0])}}
				d.block = &[2]int{b.l0, b.l1}
			}
			d.sel, d.recs = union, d.recs[:0]
			if d.runEdit(cmd, union.b, g, s) {
				ok = true
			}
			d.block = nil
			ua, _ := union.span()
			na, _ := d.sel.span()
			shift := na.line - ua.line
			for j := b.i0; j <= b.i1; j++ {
				switch {
				case one || cmd == editor.DeleteLine || cmd == editor.JoinLines:
					all[j] = d.sel
					if j > b.i0 {
						drop[j] = true
					}
				default:
					all[j] = selection{side: 1, a: lineMapped(all[j].a, shift, b.l0, oldBlock, d.lines[1]),
						b: lineMapped(all[j].b, shift, b.l0, oldBlock, d.lines[1])}
				}
			}
			m.follow(d.recs, b.i0, b.i1)
		}
	})
	m.finish()
	keep := all[:0]
	np := 0
	for j, c := range all {
		if drop[j] && j != prim {
			continue
		}
		if j == prim {
			np = len(keep)
		}
		keep = append(keep, c)
	}
	d.setCursors(keep, np)
	return ok
}

// spanLines 是一个选择占的几行（选到下一行行头的那一行不算）。
func spanLines(s selection) (l0, l1 int) {
	a, b := s.span()
	l1 = b.line
	if b.line > a.line && b.off == 0 {
		l1--
	}
	return a.line, l1
}

// lineMapped 是按行的命令以后 p 在哪：行号挪 shift，行里的位置跟着那一行前面多出 / 少了的字挪。old 是改之前从第
// base 行起的几行，now 是现在的全部行。
func lineMapped(p pos, shift, base int, old, now []string) pos {
	to := lineShifted(p, shift, now)
	if k := p.line - base; k >= 0 && k < len(old) && to.line == p.line+shift {
		ot, nt := old[k], now[to.line]
		pre := 0
		for pre < len(ot) && pre < len(nt) && ot[pre] == nt[pre] {
			pre++
		}
		if p.off >= pre {
			to.off = runeFloor(nt, max(pre, p.off+len(nt)-len(ot)))
		}
	}
	return to
}

// lineShifted 是 p 往下挪 n 行；过了最后一行的（选到下一行行头的那一头，挪到底以后没有下一行了）放到最后一行的行尾，
// 不然最后那行就不在选中的里面了。
func lineShifted(p pos, n int, lines []string) pos {
	p.line = max(p.line+n, 0)
	if last := len(lines) - 1; p.line > last {
		return pos{last, len(lines[last])}
	}
	p.off = runeFloor(lines[p.line], p.off)
	return p
}

// selectNext 是 ⌘D（prev 时是加选上一个）：没选字时选中每个光标处的词；选了时在主光标后面（前面）下一处一样的字上多加
// 一个光标。从没选字开始的一路只找整个的词，光标在 i 上不会选到 if 里的 i；自己选的字照原样找。
func (d *Diff) selectNext(all []selection, prim int, prev bool) {
	whole := d.wholeNext(all[prim])
	d.setCursors(d.nextCursors(all, prim, prev, whole))
	d.wordy = nil
	if whole {
		d.wordy = d.snapSel()
	}
}

// wholeNext 是接着找一样的字时只算整个的词：c（主光标）没选字，或者现在选中的都是从没选字开始的 ⌘D 选出来的。
func (m *multiState) wholeNext(c selection) bool {
	return c.empty() || len(m.wordy) == len(m.extra)+1 && slices.Equal(append(slices.Clone(m.extra), m.sel), m.wordy)
}

// nextCursors 是 ⌘D 以后的光标们（见 selectNext）；已经有光标的那处跳过，whole 时不是整个词的也跳过。
func (d *diffLayer) nextCursors(all []selection, prim int, prev, whole bool) ([]selection, int) {
	if all[prim].empty() {
		for i := range all {
			if all[i].empty() {
				all[i] = d.wordBy(all[i].b)
			}
		}
		return all, prim
	}
	taken := make(map[[2]pos]bool, len(all))
	for _, c := range all {
		a, b := c.span()
		taken[[2]pos{a, b}] = true
	}
	t := d.textOf(all[prim])
	start, from := all[prim].span()
	find := d.nextOccurrence
	if prev {
		start, from = from, start
		find = d.prevOccurrence
	}
	for round := 0; ; { // 找到绕回来又过了起点为止
		n, ok := find(t, from)
		if !ok {
			return all, prim
		}
		if n.a.less(from) != prev { // 绕过了头（尾）
			round++
		}
		if round > 1 || round == 1 && n.a.less(start) == prev {
			return all, prim
		}
		if !taken[[2]pos{n.a, n.b}] && (!whole || d.wholeWord(n)) {
			return append(all, n), len(all)
		}
		if from = n.b; prev {
			from = n.a
		}
	}
}

// wordBy 是 p 处的词；p 刚好在一个词的末尾、后面不是词时是前面那个。旁边没有词时是 p 处的标点，再没有是空的。
func (d *diffLayer) wordBy(p pos) selection {
	src := clean(d.lines[1][p.line])
	at := pos{p.line, min(p.off, len(src))}
	if at.off > 0 && (at.off == len(src) || !words.Named(src, at.off)) {
		if q := linediff.CharStart(src, at.off); words.Named(src, q) {
			return d.wordAt(1, pos{p.line, q})
		}
	}
	w := d.wordAt(1, at)
	if a, b := w.span(); strings.TrimSpace(src[a.off:b.off]) == "" {
		return selection{side: 1, a: p, b: p}
	}
	return w
}

// wholeWord 是 n（在一行里）两头都断在词的边上。
func (d *diffLayer) wholeWord(n selection) bool {
	return words.Whole(clean(d.lines[1][n.a.line]), n.a.off, n.b.off)
}

// prevOccurrence 是 from 往前（到头绕回末尾）上一处 t（新的一边）。
func (d *diffLayer) prevOccurrence(t string, from pos) (selection, bool) {
	if t == "" || strings.Contains(t, "\n") {
		return selection{}, false
	}
	lines := d.lines[1]
	for k := 0; k <= len(lines); k++ {
		l := ((from.line-k)%len(lines) + len(lines)) % len(lines)
		src := lines[l]
		if k == 0 {
			src = src[:min(from.off, len(src))]
		}
		if i := strings.LastIndex(src, t); i >= 0 {
			return selection{side: 1, a: pos{l, i}, b: pos{l, i + len(t)}}, true
		}
	}
	return selection{}, false
}

// allMatchesMax 是“选中所有相同的”最多加几个光标。
const allMatchesMax = 10000

// allMatches 是“选中所有相同的”以后的光标们：c 选中的字（没选是光标处的词）每一处一个，prim 是原来那处；
// 没有可找的字时 all 为 nil。
func (d *Diff) allMatches(c selection) (all []selection, prim int) {
	whole := d.wholeNext(c) // 同 ⌘D：没选字时只算整个的词
	if c.empty() {
		c = d.wordBy(c.b)
	}
	t := d.textOf(c)
	if t == "" || strings.Contains(t, "\n") {
		return nil, 0
	}
	pa, _ := c.span()
	for l, src := range d.lines[1] {
		for at := 0; len(all) < allMatchesMax; {
			i := strings.Index(src[at:], t)
			if i < 0 {
				break
			}
			s := selection{side: 1, a: pos{l, at + i}, b: pos{l, at + i + len(t)}}
			at += i + len(t)
			if whole && !d.wholeWord(s) {
				continue
			}
			if s.a == pa {
				prim = len(all)
			}
			all = append(all, s)
		}
	}
	return all, prim
}

// splitLines 把跨几行的选择拆成每行一个（选中那一行里的那段）。
func (d *diffLayer) splitLines(all []selection) []selection {
	var out []selection
	for _, c := range all {
		a, b := c.span()
		if a.line == b.line {
			out = append(out, c)
			continue
		}
		for l := a.line; l <= b.line; l++ {
			s, e := 0, len(d.lines[1][l])
			if l == a.line {
				s = a.off
			}
			if l == b.line {
				if b.off == 0 {
					break
				}
				e = b.off
			}
			out = append(out, selection{side: 1, a: pos{l, s}, b: pos{l, e}})
		}
	}
	return out
}

// convertCase 把选中的字（没选是光标处的词）换成 f 转出来的，选中换上的字。
func (d *Diff) convertCase(s *Style, f func(string) string) {
	if d.sel.empty() {
		w := d.wordBy(d.sel.b)
		if w.empty() {
			return
		}
		d.sel = w
	}
	t := d.Selected()
	n := f(t)
	if n == t {
		return
	}
	a, b := d.sel.span()
	d.replace(s, a, b, n, editOther)
	d.sel = selection{side: 1, a: a, b: after(a, n)}
}

// caseFunc 是大小写命令的转法。
func caseFunc(cmd editor.Command) func(string) string {
	switch cmd {
	case editor.Uppercase:
		return strings.ToUpper
	case editor.Lowercase:
		return strings.ToLower
	case editor.TitleCase:
		return titleCase
	case editor.SnakeCase:
		return func(t string) string { return joinWords(t, "_", strings.ToLower) }
	case editor.KebabCase:
		return func(t string) string { return joinWords(t, "-", strings.ToLower) }
	case editor.CamelCase:
		return func(t string) string { return camel(t, false) }
	case editor.PascalCase:
		return func(t string) string { return camel(t, true) }
	}
	return nil
}

// titleCase 把每个词的头一个字母大写、别的小写。
func titleCase(t string) string {
	var b strings.Builder
	start := true
	for _, r := range t {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if start {
				b.WriteRune(unicode.ToUpper(r))
			} else {
				b.WriteRune(unicode.ToLower(r))
			}
			start = false
		default:
			b.WriteRune(r)
			start = r != '\''
		}
	}
	return b.String()
}

// splitWords 把 t 按词拆开：空白、_、- 隔开的，小写接大写（fooBar）、连着的大写接小写（HTTPServer）处也拆。
func splitWords(t string) []string {
	var out []string
	from := 0
	flush := func(to int) {
		if to > from {
			out = append(out, t[from:to])
		}
	}
	for i, r := range t {
		if r == '_' || r == '-' || unicode.IsSpace(r) {
			flush(i)
			from = i + utf8.RuneLen(r)
			continue
		}
		// 大写接在标点、汉字后面的不拆（a.B 还是一个词）
		if p, _ := utf8.DecodeLastRuneInString(t[from:i]); (unicode.IsLower(p) || unicode.IsUpper(p) || unicode.IsDigit(p)) && words.Hump(t, i) {
			flush(i)
			from = i
		}
	}
	flush(len(t))
	return out
}

// joinWords 把 t 拆成词，每个词用 f 转了以后用 sep 接起来（行里的缩进、行尾留着）。
func joinWords(t, sep string, f func(string) string) string {
	return eachLine(t, func(line string) string {
		ws := splitWords(line)
		for i, w := range ws {
			ws[i] = f(w)
		}
		return strings.Join(ws, sep)
	})
}

// camel 把 t 转成 camelCase（upper 时 PascalCase）。
func camel(t string, upper bool) string {
	return eachLine(t, func(line string) string {
		ws := splitWords(line)
		var b strings.Builder
		for i, w := range ws {
			w = strings.ToLower(w)
			if i > 0 || upper {
				r, n := utf8.DecodeRuneInString(w)
				w = string(unicode.ToUpper(r)) + w[n:]
			}
			b.WriteString(w)
		}
		return b.String()
	})
}

// eachLine 对 t 的每一行（去掉开头的空白和行尾的空白后）用 f 转，空白原样放回去。
func eachLine(t string, f func(string) string) string {
	lines := strings.Split(t, "\n")
	for i, l := range lines {
		ind := indentOf(l)
		rest := l[len(ind):]
		body := strings.TrimRight(rest, " \t")
		if body == "" {
			continue
		}
		lines[i] = ind + f(body) + rest[len(body):]
	}
	return strings.Join(lines, "\n")
}

// manipLines 排序 / 反转 / 去重：选中的几行（没选字、只有一个光标时是整篇）换成 f 转出来的。
func (d *Diff) manipLines(s *Style, f func([]string) []string) {
	l0, l1 := d.lineSpan()
	if d.sel.empty() && !d.inMulti {
		l0, l1 = 0, len(d.lines[1])-1
		for l1 > 0 && d.lines[1][l1] == "" { // 末尾的空行（文件末尾的换行）不动
			l1--
		}
	}
	if l1 <= l0 {
		return
	}
	in := slices.Clone(d.lines[1][l0 : l1+1])
	out := f(slices.Clone(in))
	if slices.Equal(in, out) {
		return
	}
	sel := d.sel
	d.rewriteLines(s, l0, l1, out, nil)
	if len(out) == len(in) {
		d.sel = selection{side: 1, a: d.clampPos(sel.a), b: d.clampPos(sel.b)}
	} else {
		d.sel = selection{side: 1, a: pos{l0, 0}, b: pos{l0 + len(out) - 1, len(out[len(out)-1])}}
	}
}

// lineFunc 是排序、反转、去重几个命令对行做什么。
func lineFunc(cmd editor.Command) func([]string) []string {
	switch cmd {
	case editor.SortLines:
		return func(ls []string) []string { slices.Sort(ls); return ls }
	case editor.SortLinesCaseInsensitive:
		return func(ls []string) []string {
			slices.SortStableFunc(ls, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
			return ls
		}
	case editor.ReverseLines:
		return func(ls []string) []string { slices.Reverse(ls); return ls }
	case editor.UniqueLines:
		return func(ls []string) []string {
			seen := map[string]bool{}
			out := ls[:0]
			for _, l := range ls {
				if !seen[l] {
					seen[l] = true
					out = append(out, l)
				}
			}
			return out
		}
	}
	return nil
}

// selectLarger 用 grow 把每个选区扩大一层（词 → 括号里面 → 连括号 → 整行 → 全部，diffLayer.larger1）；
// selectSmaller 一层层退回去，clamp 把记下的位置夹到现在的行里。
func (d *editLayer) selectLarger(grow func(selection) selection) {
	before := d.snapSel()
	all, prim := d.cursors()
	for i, c := range all {
		all[i] = grow(c)
	}
	d.setCursors(all, prim)
	if !slices.Equal(d.snapSel(), before) {
		d.larger = append(d.larger, before)
	}
}

func (d *editLayer) selectSmaller(clamp func(pos) pos) {
	if len(d.larger) == 0 {
		return
	}
	prev := d.larger[len(d.larger)-1]
	d.larger = d.larger[:len(d.larger)-1]
	for i := range prev {
		prev[i] = selection{side: 1, a: clamp(prev[i].a), b: clamp(prev[i].b)}
	}
	d.setCursors(prev, len(prev)-1)
}

// larger1 是比 c 大一层的选区。
func (d *diffLayer) larger1(c selection) selection {
	a, b := c.span()
	bigger := func(x, y pos) bool { return (x.less(a) || x == a) && (b.less(y) || b == y) && (x != a || y != b) }
	if a.line == b.line {
		if w := d.wordAt(1, a); !w.empty() { // 标点不算词：连着的 ")}" 选中了，括号就只剩一半
			wa, wb := w.span()
			if r, _ := utf8.DecodeRuneInString(d.lines[1][wa.line][wa.off:]); identRune(r) && bigger(wa, wb) {
				return selection{side: 1, a: wa, b: wb}
			}
		}
	}
	for from := a; ; {
		open, close, ok := d.enclosing(from)
		if !ok {
			break
		}
		in0, in1 := d.right(open), close
		if bigger(in0, in1) {
			return selection{side: 1, a: in0, b: in1}
		}
		out1 := d.right(close)
		if bigger(open, out1) {
			return selection{side: 1, a: open, b: out1}
		}
		from = open
	}
	l0, l1 := pos{a.line, 0}, pos{b.line, len(d.lines[1][b.line])}
	if bigger(l0, l1) {
		return selection{side: 1, a: l0, b: l1}
	}
	last := len(d.lines[1]) - 1
	return selection{side: 1, a: pos{}, b: pos{last, len(d.lines[1][last])}}
}

// enclosing 是包着 p 的那对括号（p 前面没配上的左括号和它配对的右括号）；p 正在一个左括号上时不算它。
func (d *diffLayer) enclosing(p pos) (open, close pos, ok bool) {
	open, ok = d.opener(p)
	if !ok {
		return pos{}, pos{}, false
	}
	_, close, ok = d.matchBracket(1, open)
	if !ok || close.less(open) {
		return pos{}, pos{}, false
	}
	return open, close, true
}

// opener 是 p 前面没配上的左括号，右边那个写没写都算。
func (d *diffLayer) opener(p pos) (open pos, ok bool) {
	lines := d.lines[1]
	var depth [128]int
	var pairs [128]byte
	var opens [128]bool
	for _, bp := range d.brackets() {
		if len(bp.Open) == 1 && len(bp.Close) == 1 && bp.Open != bp.Close && bp.Open[0] < 128 && bp.Close[0] < 128 {
			pairs[bp.Close[0]] = bp.Open[0]
			opens[bp.Open[0]] = true
		}
	}
	for l, n := p.line, 0; l >= 0 && n < bracketScan; l, n = l-1, n+1 {
		t := clean(lines[l])
		i := len(t) - 1
		if l == p.line {
			i = min(p.off, len(t)) - 1
		}
		for ; i >= 0; i-- {
			ch := t[i]
			if ch >= 128 {
				continue
			}
			if o := pairs[ch]; o != 0 {
				depth[o]++
				continue
			}
			if opens[ch] {
				if depth[ch] > 0 {
					depth[ch]--
					continue
				}
				return pos{l, i}, true
			}
		}
	}
	return pos{}, false
}

// nextChange 是光标后面（dir 1）/ 前面（-1）下一处改动从第几行起（到头绕回去）；没有改动 ok 为 false。
func nextChange(changes []Change, line, dir int) (int, bool) {
	if len(changes) == 0 {
		return 0, false
	}
	if dir > 0 {
		for _, c := range changes {
			if c.Start > line {
				return c.Start, true
			}
		}
		return changes[0].Start, true
	}
	from := line // 光标在一处改动里时从那处的开头往前找
	for _, c := range changes {
		if c.Start <= line && line < max(c.End, c.Start+1) {
			from = c.Start
		}
	}
	for i := len(changes) - 1; i >= 0; i-- {
		if changes[i].Start < from {
			return changes[i].Start, true
		}
	}
	return changes[len(changes)-1].Start, true
}

// sel 是选区、多光标、按选中的字查找、跳改动（单栏编辑器和就地编辑的 Diff 都认）。
func (r command) sel() bool {
	d, cmd, g, s := r.d, r.cmd, r.g, r.s
	switch cmd {
	case editor.SelectAll:
		d.SelectAll(1)
	case editor.SelectLine: // 选中光标所在的行（连着换行）；已经是整行时往下多选一行
		a, b := d.sel.span()
		d.sel = selection{side: 1, a: pos{a.line, 0}, b: d.lineAt(1, b.line).b}
		d.reveal = true
	case editor.SelectNext, editor.SelectPrevious:
		all, prim := d.cursors()
		d.selectNext(all, prim, cmd == editor.SelectPrevious)
	case editor.SelectAllMatches:
		if all, prim := d.allMatches(d.sel); all != nil {
			d.setCursors(all, prim)
		}
	case editor.AddCursorAbove, editor.AddCursorBelow: // 最上 / 最下那个光标的上 / 下一行同一列处多加一个，新的是主光标
		all, _ := d.cursors()
		goals := d.cursorGoals(len(all))
		from, dir, at := len(all)-1, 1, len(all) // 照哪个光标加、新的排第几个
		if cmd == editor.AddCursorAbove {
			from, dir, at = 0, -1, 0
		}
		c := all[from].b
		if t := c.line + dir; t < 0 || t >= len(d.lines[1]) {
			return true
		}
		d.goalX = goals[from]
		d.vertical(c, dir, false, s)
		d.placeGoals(slices.Insert(all, at, d.sel), at, slices.Insert(goals, at, d.goalX))
	case editor.SplitSelectionIntoLines:
		all, _ := d.cursors()
		out := d.splitLines(all)
		d.setCursors(out, len(out)-1)
	case editor.SelectLarger:
		d.selectLarger(d.larger1)
	case editor.SelectSmaller:
		d.selectSmaller(d.clampPos)
	case editor.UndoSelection, editor.RedoSelection:
		d.stepSel(cmd == editor.RedoSelection, d.clampPos)
	case editor.DuplicateSelection: // 每处选中的字复制一份接在后面（选中后面那份）；有光标没选字时复制行
		if s.ReadOnly {
			return true
		}
		all, _ := d.cursors()
		if slices.ContainsFunc(all, selection.empty) {
			if len(all) > 1 {
				d.eachBlock(editor.DuplicateLinesDown, g, s)
			} else {
				d.duplicateLines(s, true)
			}
			return true
		}
		d.eachCursor(s, func(int) {
			t := d.Selected()
			_, b := d.sel.span()
			d.replace(s, b, b, t, editOther)
			d.sel = selection{side: 1, a: b, b: after(b, t)}
		})
	case editor.UseSelectionForFind: // ⌘E：选中的字（没选是光标处的词）放进查找框，不开查找条
		sel := d.sel
		if sel.empty() {
			sel = d.wordBy(d.sel.b)
		}
		d.search.seed(sel)
	case editor.FindInSelection:
		d.search.ToggleScope()
	case editor.NextHunk, editor.PreviousHunk:
		if !d.plain { // Diff 里跳的是它自己的改动，走到头去哪由外面定（Fallback）
			return false
		}
		l, ok := nextChange(s.Changes, d.sel.b.line, map[bool]int{true: 1, false: -1}[cmd == editor.NextHunk])
		if !ok {
			return true
		}
		d.moveTo(pos{l, 0}, false)
		d.keyed = true
	default:
		return false
	}
	return true
}
