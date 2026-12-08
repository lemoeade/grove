package ged

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// 多光标：主光标是 d.sel，别的在 d.extra（都在新的一边，按位置排好、不重叠）。改字的命令在每个光标上各做一遍
// （从下往上，eachCursor），一个光标改的字把别的光标跟着挪（change.mapPos），整个命令是一步撤销
// （Buffer.Transact）。按行的命令（挪行、复制行、缩进、注释……）先把行挨着的光标并成一块，每块做一遍（eachBlock）。
// 查找、跳行、补全这些一次性的只照主光标做，先收成一个光标。

// multiState 是多光标的状态。
type multiState struct {
	sel        selection     // 主光标
	extra      []selection   // 别的光标（不含主光标）
	recOn      bool          // replace 把改动记进 recs
	recs       []change      // 这次在一个光标上做时改了哪些字
	inMulti    bool          // 正在一个个光标上做（命令看见的 d.sel 只是其中一个）
	batchOn    bool          // eachCursor 批量收集改动中（不逐个改缓冲区）
	batchAbort bool          // 遇到重叠改动或二次改动，中止批量退回逐光标执行
	batchIdx   int           // 当前收集的是第几个光标
	batch      []batchEdit   // 批量收集到的改动（按光标升序、互不重叠）
	cutParts   []string      // 多光标 CutToLineEnd 汇总的剪切文本
	selUndo    [][]selection // 撤销选区变化：以前的光标们（最后一个是主光标）
	selRedo    [][]selection
	larger     [][]selection // 扩大选区前的光标们（缩小选区时一层层退回去）
}

// batchEdit 是多光标批量收集到的一处改动（改动前的坐标）。
type batchEdit struct {
	a, b pos
	ins  string
	kind editKind
	idx  int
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

// sortSels 按开头排好、把重叠（或一样）的并起来；prim 跟着主光标走。已经严格有序且互不重叠时零分配直接返回。
func sortSels(all []selection, prim int) ([]selection, int) {
	if len(all) <= 1 {
		return all, 0
	}
	ordered := true
	_, prevB := all[0].span()
	prevEmpty := all[0].empty()
	for i := 1; i < len(all); i++ {
		a, b := all[i].span()
		curEmpty := all[i].empty()
		if a.less(prevB) || a == prevB && (curEmpty || prevEmpty) {
			ordered = false
			break
		}
		prevB, prevEmpty = b, curEmpty
	}
	if ordered {
		return all, prim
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
				merged := out[n-1].s
				if la != lb || merged.a != merged.b {
					merged = selection{side: 1, a: la, b: lb}
				}
				out[n-1] = item{merged, out[n-1].prim || it.prim}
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

// setCursors 换上所有光标（排好、并好），all[prim] 是主光标。
func (d *editLayer) setCursors(all []selection, prim int) {
	all, prim = sortSels(all, prim)
	d.sel = all[prim]
	d.extra = append(d.extra[:0], all[:prim]...)
	d.extra = append(d.extra, all[prim+1:]...)
	if len(d.extra) == 0 {
		d.extra = nil
	}
	d.side, d.reveal = 1, true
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
	d.reveal = reveal && d.reveal
}

// noteSel 记下改之前的光标们（撤销选区变化用）：before 和现在不一样时压进 selUndo。
func (d *editLayer) noteSel(before []selection) {
	now := append(slices.Clone(d.extra), d.sel)
	if slices.Equal(now, before) {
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

// eachCursor 在每个光标上做一遍 f（i 是这个光标按位置排第几个）：多光标时先按升序收集全部改动，
// 互不重叠时一次 Buffer.Edit + 一次行拼接和 update + O(C) 累积平移光标；遇到重叠等情况自动退回逐光标事务。
func (d *editLayer) eachCursor(s *Style, f func(i int)) {
	all, prim := d.cursors()
	diff := d.hist.d
	if diff == nil || len(all) <= 1 || s.Buf == nil || s.ReadOnly {
		runEachCursorSeq(d, s, all, prim, f)
		return
	}
	d.inMulti = true
	d.batchOn = true
	d.batchAbort = false
	d.batch = d.batch[:0]
	d.cutParts = d.cutParts[:0]

	localSel := make([]selection, len(all))
	for i := range all {
		d.sel = all[i]
		d.goalX = -1
		d.batchIdx = i
		f(i)
		if d.batchAbort {
			break
		}
		localSel[i] = d.sel
	}
	aborted := d.batchAbort
	edits := d.batch
	cuts := d.cutParts
	d.inMulti, d.batchOn, d.batchAbort = false, false, false

	if aborted {
		d.batch = d.batch[:0]
		d.cutParts = d.cutParts[:0]
		runEachCursorSeq(d, s, all, prim, f)
		return
	}
	if len(cuts) > 0 && s.Copy != nil {
		s.Copy(strings.Join(cuts, "\n"))
	}
	d.cutParts = d.cutParts[:0]

	if len(edits) == 0 {
		d.setCursors(localSel, prim)
		return
	}

	// 过滤掉内容完全未变的空改动，避免记下无意义的撤销步。
	lines := diff.lines[1]
	realEdits := edits[:0]
	bufEdits := make([]text.Edit, 0, len(edits))
	hasReal := make([]bool, len(all))
	const noKind editKind = 255
	batchKind := noKind
	for _, e := range edits {
		if e.a.line == e.b.line && e.a.line < len(lines) && lines[e.a.line][e.a.off:e.b.off] == e.ins {
			continue
		}
		if batchKind == noKind {
			batchKind = e.kind
		} else if batchKind != e.kind {
			batchKind = editOther
		}
		realEdits = append(realEdits, e)
		hasReal[e.idx] = true
		startOff := s.Buf.Offset(text.Pos{Line: e.a.line, Col: e.a.off})
		endOff := startOff
		if e.b != e.a {
			endOff = s.Buf.Offset(text.Pos{Line: e.b.line, Col: e.b.off})
		}
		bufEdits = append(bufEdits, text.Edit{
			Start: startOff,
			End:   endOff,
			Text:  e.ins,
		})
	}
	if len(bufEdits) > 0 {
		pre := s.Buf.Version()
		d.hist.edit(s.Buf, batchKind, func() { s.Buf.Edit(bufEdits...) })
		editedBatch(diff, s, pre, realEdits)
	}

	// 单趟 O(C) 累积平移全部光标：处理第 i 个光标前，(lineDelta, lastOrigLine, colDelta) 是前面所有改动对后续坐标的偏移。
	lineDelta, lastOrigLine, colDelta := 0, -1, 0
	shiftPos := func(p pos) pos {
		if p.line == lastOrigLine {
			return pos{p.line + lineDelta, p.off + colDelta}
		}
		return pos{p.line + lineDelta, p.off}
	}
	ei := 0
	for i := range all {
		ls := localSel[i]
		all[i] = selection{side: 1, a: shiftPos(ls.a), b: shiftPos(ls.b)}
		if hasReal[i] {
			e := realEdits[ei]
			ei++
			sa := shiftPos(e.a)
			se := after(sa, e.ins)
			lineDelta = se.line - e.b.line
			lastOrigLine = e.b.line
			colDelta = se.off - e.b.off
		}
	}
	d.batch = d.batch[:0]
	d.setCursors(all, prim)
}

// runEachCursorSeq 是逐光标从下往上执行的回退路径（单光标、只读、或存在重叠改动的命令）。
func runEachCursorSeq(d *editLayer, s *Style, all []selection, prim int, f func(i int)) {
	edits := 0
	mark := d.hist.mark(s.Buf)
	d.cutParts = d.cutParts[:0]
	run := func() {
		d.inMulti = len(all) > 1
		defer func() { d.inMulti, d.recOn = false, false }()
		for i := len(all) - 1; i >= 0; i-- {
			d.sel = all[i]
			if len(all) > 1 {
				d.goalX = -1
			}
			d.recs, d.recOn = d.recs[:0], true
			f(i)
			d.recOn = false
			all[i] = d.sel
			edits += len(d.recs)
			for _, c := range d.recs {
				for j := range all {
					if j != i {
						all[j] = all[j].mapped(c)
					}
				}
			}
		}
	}
	if s.Buf != nil && len(all) > 1 {
		s.Buf.Transact(run)
	} else {
		run()
	}
	if len(d.cutParts) > 0 && s.Copy != nil {
		slices.Reverse(d.cutParts) // 从下往上收集的，反过来按文件顺序拼
		s.Copy(strings.Join(d.cutParts, "\n"))
	}
	d.cutParts = d.cutParts[:0]
	if len(all) > 1 && edits > 1 { // 几次 Edit 在一个 Transact 里：撤销时是一步
		d.hist.squash(mark)
	}
	d.setCursors(all, prim)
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
		editor.SelectToBracket, editor.SelectLine, editor.Backspace, editor.Delete, editor.DeleteWordLeft,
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
	run := func() {
		d.inMulti = true
		defer func() { d.inMulti, d.recOn = false, false }()
		for k := len(blocks) - 1; k >= 0; k-- {
			b := blocks[k]
			oldBlock := slices.Clone(d.lines[1][b.l0 : b.l1+1])
			one := b.i0 == b.i1
			union := all[b.i0]
			if !one {
				union = selection{side: 1, a: pos{b.l0, 0}, b: pos{b.l1, len(oldBlock[b.l1-b.l0])}}
			}
			d.sel = union
			d.recs, d.recOn = d.recs[:0], true
			if d.runEdit(cmd, union.b, g, s) {
				ok = true
			}
			d.recOn = false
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
					all[j] = selection{side: 1, a: lineMappedBlock(all[j].a, shift, b.l0, oldBlock, d.lines[1]),
						b: lineMappedBlock(all[j].b, shift, b.l0, oldBlock, d.lines[1])}
				}
			}
			for _, c := range d.recs {
				for j := range all {
					if j < b.i0 || j > b.i1 {
						all[j] = all[j].mapped(c)
					}
				}
			}
		}
	}
	if s.Buf != nil {
		d.hist.group(s.Buf, func() { s.Buf.Transact(run) })
	} else {
		run()
	}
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

// lineMapped 是按行的命令以后 p 在哪：行号挪 shift，行里的位置跟着那一行（old → now）前面多出 / 少了的字挪。
func lineMapped(p pos, shift int, old, now []string) pos {
	nl := min(max(p.line+shift, 0), len(now)-1)
	if p.line < 0 || p.line >= len(old) || nl < 0 {
		return pos{}
	}
	return lineMappedText(p.off, nl, old[p.line], now[nl])
}

// lineMappedBlock 同 lineMapped，但 oldBlock 仅克隆了 [base, base+len(oldBlock)) 这一块行切片。
func lineMappedBlock(p pos, shift, base int, oldBlock, now []string) pos {
	nl := min(max(p.line+shift, 0), len(now)-1)
	if nl < 0 {
		return pos{}
	}
	idx := p.line - base
	if idx < 0 || idx >= len(oldBlock) {
		return pos{nl, runeFloor(now[nl], p.off)}
	}
	return lineMappedText(p.off, nl, oldBlock[idx], now[nl])
}

func lineMappedText(off, nl int, ot, nt string) pos {
	pre := 0
	for pre < len(ot) && pre < len(nt) && ot[pre] == nt[pre] {
		pre++
	}
	if off >= pre {
		off = max(pre, off+len(nt)-len(ot))
	}
	return pos{nl, runeFloor(nt, off)}
}

// nextCursors 是 ⌘D 以后的光标们：没选字时选中每个光标处的词；选了时在主光标后面下一处一样的字上多加一个光标
// （已经有光标的那处跳过）。prev 时往前找（加选上一个相同的）。
func (d *diffLayer) nextCursors(all []selection, prim int, prev bool) ([]selection, int) {
	if all[prim].empty() {
		for i := range all {
			if all[i].empty() {
				w := d.wordAt(1, all[i].b)
				w.side = 1
				all[i] = w
			}
		}
		return all, prim
	}
	t := d.textOf(all[prim])
	a, b := all[prim].span()
	taken := func(n selection) bool {
		for _, c := range all {
			ca, cb := c.span()
			if ca == n.a && cb == n.b {
				return true
			}
		}
		return false
	}
	from := b
	if prev {
		from = a
	}
	for range len(all) + 1 {
		var n selection
		var ok bool
		if prev {
			n, ok = d.prevOccurrence(t, from)
		} else {
			n, ok = d.nextOccurrence(t, from)
		}
		if !ok {
			break
		}
		if !taken(n) {
			return append(all, n), len(all)
		}
		if prev {
			from = n.a
		} else {
			from = n.b
		}
	}
	return all, prim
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
func (d *diffLayer) allMatches(c selection) (all []selection, prim int) {
	if c.empty() {
		c = d.wordAt(1, c.b)
		c.side = 1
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
			if s.a == pa {
				prim = len(all)
			}
			all = append(all, s)
			at += i + len(t)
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
		w := d.wordAt(1, d.sel.b)
		if w.empty() {
			return
		}
		w.side = 1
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
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}
	rs := []rune(t)
	for i, r := range rs {
		switch {
		case r == '_' || r == '-' || unicode.IsSpace(r):
			flush()
		case unicode.IsUpper(r) && len(cur) > 0 && (unicode.IsLower(cur[len(cur)-1]) || unicode.IsDigit(cur[len(cur)-1]) ||
			i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(cur[len(cur)-1])):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return words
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
		if w := d.wordAt(1, a); !w.empty() {
			wa, wb := w.span()
			if bigger(wa, wb) {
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
				at := pos{l, i}
				_, m, found := d.matchBracket(1, at)
				if !found || m.less(at) {
					return pos{}, pos{}, false
				}
				return at, m, true
			}
		}
	}
	return pos{}, pos{}, false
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

// selCommand 是选区、多光标、按选中的字查找、跳改动的命令（单栏编辑器和就地编辑的 Diff 都认）。
func (d *Diff) selCommand(cmd editor.Command, g geom, s *Style) bool {
	switch cmd {
	case editor.SelectAllMatches:
		if all, prim := d.allMatches(d.sel); all != nil {
			d.setCursors(all, prim)
		}
	case editor.AddCursorAbove, editor.AddCursorBelow: // 最上 / 最下那个光标的上 / 下一行同一列处多加一个，新的是主光标
		all, _ := d.cursors()
		from, dir := all[len(all)-1], 1
		if cmd == editor.AddCursorAbove {
			from, dir = all[0], -1
		}
		if t := from.b.line + dir; t < 0 || t >= len(d.lines[1]) {
			return true
		}
		keep, goal := d.sel, d.goalX
		d.goalX = -1
		d.vertical(from.b, dir, false, s)
		all = append(all, d.sel)
		d.sel, d.goalX = keep, goal
		d.setCursors(all, len(all)-1)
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
		t := d.Selected()
		if t == "" {
			w := d.wordAt(1, d.sel.b)
			w.side = 1
			keep := d.sel
			d.sel = w
			t = d.Selected()
			d.sel = keep
		}
		if t == "" || strings.Contains(t, "\n") {
			return true
		}
		d.Find.Text, d.search.q = t, "\x00"
	case editor.FindInSelection:
		d.search.toggleScope()
	case editor.NextHunk, editor.PreviousHunk:
		if !d.plain { // Diff 里跳的就是它自己的改动
			d.nav.step(d.sel.b.line, map[bool]int{true: 1, false: -1}[cmd == editor.NextHunk])
			return true
		}
		l, ok := nextChange(s.Changes, d.sel.b.line, map[bool]int{true: 1, false: -1}[cmd == editor.NextHunk])
		if !ok {
			return true
		}
		d.moveTo(pos{l, 0}, false)
		d.keyed = true
	}
	return true
}
