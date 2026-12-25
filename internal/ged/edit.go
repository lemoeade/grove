package ged

import (
	"strings"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/words"
)

// 这个文件是就地编辑：Style.Buf 给了时新的一边能放光标、打字、删、粘贴、撤销，改的直接是那个缓冲区
// （和文件标签共用一个，撤销、保存都是它的）。光标就是新的一边选中的字的 b 头（a == b 时是一个点），
// 所以点、拖、⇧ 点、双击照旧，选中的字打字时被替换。旧的一边只能选、复制。

// caret 是光标（新的一边的位置）；不在编辑、选的是旧的一边、新的一边是空的时 ok 为 false。
func (d *Diff) caret(s *Style) (pos, bool) {
	if s.Buf == nil || d.sel.side != 1 || len(d.lines[1]) == 0 {
		return pos{}, false
	}
	return d.sel.b, true
}

// Caret 是光标在新的一边第几行（从 0 起）第几个字节前；没有光标时 ok 为 false。给测试用。
func (d *editLayer) Caret() (line, off int, ok bool) {
	if d.sel.side != 1 || !d.sel.empty() || d.buf == nil {
		return 0, 0, false
	}
	return d.sel.b.line, d.sel.b.off, true
}

// PlaceCaret 把光标放到新的一边第 line 行第 off 个字节前（就地编辑时），滚到看得见。
func (d *Diff) PlaceCaret(line, off int) {
	p := d.clampPos(pos{line, off})
	d.sel, d.extra = selection{side: 1, a: p, b: p}, nil
	d.side, d.goalX, d.reveal = 1, -1, true
	d.hist.cut()
}

func (d *diffLayer) clampPos(p pos) pos {
	lines := d.lines[1]
	if len(lines) == 0 {
		return pos{}
	}
	p.line = min(max(p.line, 0), len(lines)-1)
	p.off = runeFloor(lines[p.line], p.off)
	return p
}

// moveTo 把光标挪到 p；extend 时起点不动（⇧ 加方向键扩大选中的字）。
func (d *Diff) moveTo(p pos, extend bool) {
	p = d.clampPos(p)
	if extend {
		d.sel.b, d.sel.tail = p, false
	} else {
		d.sel = selection{side: 1, a: p, b: p}
	}
	d.side, d.goalX, d.goals, d.reveal = 1, -1, nil, true
	d.hist.cut()
}

// moveToRow 把光标挪到第 line 行折出来的第 k 行里横着在 x 的地方；那一行的尾要画在这一行上，不画到下一行的头去。
func (d *Diff) moveToRow(line int, l *lineLayout, k int, x float32, extend bool) {
	off, tail := l.indexOnRow(k, x)
	d.moveTo(pos{line, off}, extend)
	d.sel.tail = tail
}

// left / right 是往左 / 右一个字（行头往上一行的行尾，行尾往下一行的行头）；emoji、带组合记号的字母是一个字。
func (d *diffLayer) left(p pos) pos {
	if p.off > 0 {
		return pos{p.line, linediff.CharStart(d.lines[1][p.line], p.off)}
	}
	if p.line > 0 {
		return pos{p.line - 1, len(d.lines[1][p.line-1])}
	}
	return p
}

func (d *diffLayer) right(p pos) pos {
	t := d.lines[1][p.line]
	if p.off < len(t) {
		return pos{p.line, linediff.CharEnd(t, p.off)}
	}
	if p.line+1 < len(d.lines[1]) {
		return pos{p.line + 1, 0}
	}
	return p
}

// wordLeft / wordRight 是往左 / 右一个词（跳过中间的空白），行头行尾跨到上下一行；part 时走名字里的一段（getUserName 的 User）。
// 词怎么分见 words。
func (d *diffLayer) wordLeft(p pos, part bool) pos {
	t := d.lines[1][p.line]
	if p.off <= 0 {
		return d.left(p)
	}
	start := words.Start
	if part {
		start = words.PartStart
	}
	end := min(p.off, len(t))
	at := start(t, end)
	if at > 0 && isSpace(t[at:end]) {
		at = start(t, at)
	}
	return pos{p.line, at}
}

func (d *diffLayer) wordRight(p pos, part bool) pos {
	t := d.lines[1][p.line]
	if p.off >= len(t) {
		return d.right(p)
	}
	end := words.End
	if part {
		end = words.PartEnd
	}
	from := runeFloor(t, p.off)
	at := end(t, from)
	if at < len(t) && isSpace(t[from:at]) {
		at = end(t, at)
	}
	return pos{p.line, at}
}

func isSpace(s string) bool { return strings.TrimSpace(s) == "" }

// home 是这一行“行头”：先到缩进后面，已经在那就到最前（和 VS Code 一样）。
func (d *diffLayer) home(p pos) int {
	t := d.lines[1][p.line]
	ind := len(t) - len(strings.TrimLeft(t, " \t"))
	if p.off == ind {
		return 0
	}
	return ind
}

// atTail 是 c 就是光标，而且画在折行处上一行的尾（见 selection）：有选中的字时从它的头 / 尾走，c 可以不是光标。
func (d *editLayer) atTail(c pos) bool { return d.sel.tail && c == d.sel.b }

// rowEdge 是光标所在的那个屏幕行的头（dir < 0）或尾：软换行时一行折成几行，先到折出来的这一行的头尾，已经在那了再到整行的。
func (d *Diff) rowEdge(c pos, dir int, s *Style) (off int, tail bool) {
	if d.wrap.on {
		l, now := d.cache.line(1, c.line, s), d.atTail(c)
		if k := l.rowOf(c.off, now); dir < 0 && k > 0 {
			if from, _, _ := l.rowSpan(k); from != c.off {
				return from, false
			}
		} else if dir > 0 && k < l.n-1 {
			if _, to, tail := l.rowSpan(k); to != c.off || tail != now {
				return to, tail
			}
		}
	}
	if dir < 0 {
		return d.home(c), false
	}
	return len(d.lines[1][c.line]), false
}

// vertical 往上 / 往下（dir）挪一个屏幕行，横着尽量停在 goalX（第一次上下挪时记下的光标的 x）。
func (d *Diff) vertical(c pos, dir int, extend bool, s *Style) {
	lines := d.lines[1]
	l := d.cache.line(1, c.line, s)
	row := l.rowOf(c.off, d.atTail(c))
	if d.goalX < 0 {
		d.goalX = l.l.caret(l.runeAt(c.off), d.atTail(c)).X
	}
	goal := d.goalX
	if k := row + dir; k >= 0 && k < l.n { // 折行了：先在这一行折出来的几行里上下走
		d.moveToRow(c.line, l, k, goal, extend)
		d.goalX = goal
		return
	}
	t := d.stepLine(c.line, dir)
	switch {
	case t < 0:
		d.moveTo(pos{0, 0}, extend)
	case t >= len(lines):
		d.moveTo(pos{len(lines) - 1, len(lines[len(lines)-1])}, extend)
	default:
		l, k := d.cache.line(1, t, s), 0
		if dir < 0 { // 往上走到上一行折出来的最后一行
			k = l.n - 1
		}
		d.moveToRow(t, l, k, goal, extend)
	}
	d.goalX = goal
}

// page 往上 / 往下（dir）翻一屏：滚 n 个屏幕行，光标也挪 n 个屏幕行，横着停在 goalX。按屏幕行算，不按文件里的行：
// 软换行时一行折成几行，折起来的、只在旧的一边有的行各占它们看得见的那几行。
func (d *Diff) page(c pos, dir int, extend bool, g geom, s *Style) {
	n := max(1, int((g.h-2*g.lh)/max(g.lh, 1)))
	d.ScrollY += float32(dir*n) * g.lh
	i := d.rowOfLine(1, c.line)
	if i < 0 {
		return
	}
	l := d.cache.line(1, c.line, s)
	if d.goalX < 0 {
		d.goalX = l.l.caret(l.runeAt(c.off), d.atTail(c)).X
	}
	goal := d.goalX
	v := d.wrap.top(i) + l.rowOf(c.off, d.atTail(c)) + dir*n
	lines := d.lines[1]
	switch j := d.wrap.rowIndex(max(v, 0)); {
	case v < 0:
		d.moveTo(pos{}, extend)
	case j >= d.nrows():
		d.moveTo(pos{len(lines) - 1, len(lines[len(lines)-1])}, extend)
	default:
		k := v - d.wrap.top(j)
		for j >= 0 && j < d.nrows() && (d.row(j).Kind == Fold || d.row(j).New < 0) { // 折叠条、只有旧的一边有的行：接着往前找
			j += dir
			k = map[bool]int{true: 0, false: 1 << 30}[dir > 0]
		}
		if j < 0 || j >= d.nrows() {
			return
		}
		t := d.row(j).New
		l := d.cache.line(1, t, s)
		d.moveToRow(t, l, min(k, l.n-1), goal, extend)
	}
	d.goalX = goal
}

// typeText 把选中的字换成 text（没选就是在光标处插进去）。
func (d *Diff) typeText(s *Style, text string, kind editKind) {
	a, b := d.sel.span()
	d.replace(s, a, b, text, kind)
}

// replace 把新的一边 [a, b) 换成 ins，光标放到换进去的字后面。改的是 Style.Buf，改完马上重新对齐
// （一帧里可能连着来好几个键）。
func (d *Diff) replace(s *Style, a, b pos, ins string, kind editKind) {
	if s.ReadOnly {
		return
	}
	ins = textenc.LF(ins)
	a, b = d.clampPos(a), d.clampPos(b)
	if b.less(a) {
		a, b = b, a
	}
	if a == b && ins == "" {
		return
	}
	if kind == editTyping && strings.Contains(ins, "\n") {
		kind = editOther
	}
	ed := text.Edit{Start: s.Buf.Offset(text.Pos{Line: a.line, Col: a.off}), End: s.Buf.Offset(text.Pos{Line: b.line, Col: b.off}), Text: ins}
	d.hist.edit(s.Buf, kind, d.inMulti, ed)
	c := after(a, ins)
	if d.inMulti {
		d.recs = append(d.recs, change{a, b, c})
	}
	d.catchUp(s.Buf, false, true)
	d.sel = selection{side: 1, a: c, b: c}
	d.side, d.goalX, d.reveal = 1, -1, true
}

// after 是从 p 插进 text 以后光标在哪。
func after(p pos, text string) pos {
	i := strings.LastIndexByte(text, '\n')
	if i < 0 {
		return pos{p.line, p.off + len(text)}
	}
	return pos{p.line + strings.Count(text, "\n"), len(text) - i - 1}
}

// editInput 接就地编辑时的字、输入法、编辑菜单的剪切 / 粘贴 / 撤销 / 重做；不是这些（或不在编辑）返回 handled 为 false。
func (d *Diff) editInput(ev InputEvent, g geom, s *Style) (took, handled bool) {
	if s.Buf == nil {
		return false, false
	}
	_, ok := d.caret(s)
	ok = ok && !s.ReadOnly // 只读：打字、输入法、剪切、粘贴、删都吞掉，不改
	switch ev.Kind {
	case InputText:
		if !ok {
			return false, true
		}
		d.compose = ""
		d.eachCursor(s, func(int) { d.typeChar(s, ev.Text) })
	case InputCompose:
		if !ok {
			return false, true
		}
		if ev.Text != "" && d.compose == "" { // 开始拼字：先删掉选中的字
			d.eachCursor(s, func(int) {
				if !d.sel.empty() {
					d.typeText(s, "", editOther)
				}
			})
		}
		d.compose, d.composeCaret = ev.Text, ev.Caret
		d.reveal = true
	case InputCommand:
		switch ev.Text {
		case "cut":
			t := d.copyText(d.snapSel())
			if !ok || t == "" {
				return false, true
			}
			if s.Copy != nil {
				s.Copy(t)
			}
			d.eachCursor(s, func(int) { d.typeText(s, "", editOther) })
		case "paste", "pasteAndMatchStyle":
			if !ok || s.Paste == nil {
				return false, true
			}
			// 几个光标、贴的字正好几行时一个光标一行，不然每个光标处都贴整段
			if t := s.Paste(); t != "" {
				parts := strings.Split(strings.TrimSuffix(textenc.LF(t), "\n"), "\n")
				n := len(d.extra) + 1
				d.eachCursor(s, func(i int) {
					if n > 1 && len(parts) == n {
						d.typeText(s, parts[i], editOther)
					} else {
						d.typeText(s, t, editOther)
					}
				})
			}
		case "delete":
			if !ok || d.copyText(d.snapSel()) == "" {
				return false, true
			}
			d.eachCursor(s, func(int) { d.typeText(s, "", editOther) })
		case "undo", "redo":
			d.collapse()
			d.undo(s, ev.Text == "redo")
		default:
			return false, false
		}
	default:
		return false, false
	}
	d.vp.clamp(g)
	return true, true
}

// copyText 是复制的字：光标们（snapSel）选中的字按位置一行一个（没选字的光标不算）。
func (d *diffLayer) copyText(all []selection) string {
	all, _ = sortSels(all, len(all)-1)
	var parts []string
	for _, c := range all {
		if !c.empty() {
			parts = append(parts, d.textOf(c))
		}
	}
	return strings.Join(parts, "\n")
}

// revealCaret 在光标挪过、改过字以后把它滚进视图（光标在折起来的段里时先展开那段）。
func (d *Diff) revealCaret(g geom, s *Style) {
	if !d.reveal || g.lh <= 0 || d.h <= 0 {
		return
	}
	d.reveal = false
	c, ok := d.caret(s)
	if !ok {
		return
	}
	i := d.rowOfLine(1, c.line)
	if i < 0 {
		return
	}
	d.nav.pick(i) // 光标走进另一处改动、打出一处来：当前的就是它
	l := d.cache.line(1, c.line, s)
	g.content = float32(d.wrap.top(d.nrows())) * g.lh
	y := float32(d.wrap.top(i)+l.rowOf(c.off, d.sel.tail)) * g.lh
	// 键盘挪的光标上下各留 min(5 行, 视图高的 1/5) 的余量（像 VS Code 的 cursorSurroundingLines、Vim 的 scrolloff）；
	// 点的、外面放的不留，Diff 里打字、光标没换行时也不留（正在改的那行不动）。上边还要让开吸着的行：吸几行跟着滚到哪变，算几遍到不再变。
	var margin float32
	if d.keyed && c.line != d.typed {
		margin = min(5*g.lh, g.h/5, max(0, (g.h-g.lh)/2))
	}
	d.keyed, d.typed = false, -1
	if y+g.lh+margin > d.ScrollY+g.h {
		d.ScrollY = y + g.lh + margin - g.h
	}
	for range stickyMax + 1 {
		stuck := float32(len(d.sticky.want(1, g, s))) * g.lh
		if y-margin >= d.ScrollY+stuck {
			break
		}
		d.ScrollY = max(0, y-margin-stuck)
	}
	if d.unified {
		d.side = 1
	}
	if d.wrap.on {
		return
	}
	x := l.l.caret(l.runeAt(c.off), d.sel.tail).X
	room := g.paneW[1] - g.textX - g.right
	if x < d.scrollX[1] {
		d.scrollX[1] = max(0, x-4*g.cw)
	} else if x > d.scrollX[1]+room-g.cw {
		d.scrollX[1] = x - room + 4*g.cw
	}
}

// rowOfLine 是 side 那边第 line 行在 rows 里是第几行；在折起来的段里时展开那段。没有是 -1。
func (d *Diff) rowOfLine(side, line int) int {
	if d.plain {
		d.fold.reveal(line)
		return d.plainRow(line)
	}
	for {
		i := d.diffSearch(side, line)
		if i >= len(d.rows) {
			if d.one && !d.last && side != d.emptySide() && line == len(d.lines[side])-1 { // 没画的末尾那行（oneSide）
				d.last = true
				d.refold()
				continue
			}
			return -1
		}
		r := d.rows[i]
		l := lineOf(r, side)
		switch {
		case r.Kind == Fold && l <= line && line < l+r.N:
			d.coll.Expand(i)
		case r.Kind != Fold && l == line:
			return i
		default:
			return -1
		}
	}
}

// rowShown 同 rowOfLine，只是折起来的不展开：在折起来的段里也是 -1。
func (d *Diff) rowShown(side, line int) int {
	if d.plain {
		if _, hidden := d.fold.hiddenBy(line); hidden {
			return -1
		}
		return d.plainRow(line)
	}
	if i := d.diffSearch(side, line); i < len(d.rows) && d.rows[i].Kind != Fold && lineOf(d.rows[i], side) == line {
		return i
	}
	return -1
}
