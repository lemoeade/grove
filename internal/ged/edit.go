package ged

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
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

// linesOf 是缓冲区的每一行（不带换行），见 text.Lines。
func linesOf(b *text.Buffer) []string { return text.Lines(b) }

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
		d.sel.b = p
	} else {
		d.sel = selection{side: 1, a: p, b: p}
	}
	d.side, d.goalX, d.reveal = 1, -1, true
	d.hist.cut()
}

// left / right 是往左 / 右一个字（行头往上一行的行尾，行尾往下一行的行头）。
func (d *diffLayer) left(p pos) pos {
	if p.off > 0 {
		_, w := utf8.DecodeLastRuneInString(d.lines[1][p.line][:p.off])
		return pos{p.line, p.off - w}
	}
	if p.line > 0 {
		return pos{p.line - 1, len(d.lines[1][p.line-1])}
	}
	return p
}

func (d *diffLayer) right(p pos) pos {
	t := d.lines[1][p.line]
	if p.off < len(t) {
		_, w := utf8.DecodeRuneInString(t[p.off:])
		return pos{p.line, p.off + w}
	}
	if p.line+1 < len(d.lines[1]) {
		return pos{p.line + 1, 0}
	}
	return p
}

// tokenClass 与 linediff.Tokens 的词分类完全一致：
// 1 = 字母/数字/下划线（不含 CJK），2 = 空白，0 = 标点与 CJK（每个字单独成词）。
func tokenClass(r rune) int {
	if r < 0x80 {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_':
			return 1
		case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f':
			return 2
		default:
			return 0
		}
	}
	switch {
	case unicode.IsLetter(r) && r < 0x2E80 || unicode.IsDigit(r):
		return 1
	case unicode.IsSpace(r):
		return 2
	}
	return 0
}

// wordLeft / wordRight 是往左 / 右一个词（跳过中间的空白，按与 linediff.Tokens 一致的局部扫描，O(wordLen) 零分配），
// 行头行尾跨到上下一行。
func (d *diffLayer) wordLeft(p pos) pos {
	t := d.lines[1][p.line]
	if p.off <= 0 {
		return d.left(p)
	}
	off := min(p.off, len(t))
	r, w := utf8.DecodeLastRuneInString(t[:off])
	cls := tokenClass(r)
	tkStart := off - w
	if cls != 0 {
		for tkStart > 0 {
			pr, pw := utf8.DecodeLastRuneInString(t[:tkStart])
			if tokenClass(pr) != cls {
				break
			}
			tkStart -= pw
		}
	}
	if cls == 2 && tkStart > 0 {
		tkEnd := off
		for tkEnd < len(t) {
			nr, nw := utf8.DecodeRuneInString(t[tkEnd:])
			if tokenClass(nr) != 2 {
				break
			}
			tkEnd += nw
		}
		if isSpace(t[tkStart:tkEnd]) {
			r2, w2 := utf8.DecodeLastRuneInString(t[:tkStart])
			cls2 := tokenClass(r2)
			s2 := tkStart - w2
			if cls2 != 0 {
				for s2 > 0 {
					pr, pw := utf8.DecodeLastRuneInString(t[:s2])
					if tokenClass(pr) != cls2 {
						break
					}
					s2 -= pw
				}
			}
			return pos{p.line, s2}
		}
	}
	return pos{p.line, tkStart}
}

func (d *diffLayer) wordRight(p pos) pos {
	t := d.lines[1][p.line]
	if p.off >= len(t) {
		return d.right(p)
	}
	off := runeFloor(t, p.off)
	r, w := utf8.DecodeRuneInString(t[off:])
	cls := tokenClass(r)
	tkEnd := off + w
	if cls != 0 {
		for tkEnd < len(t) {
			nr, nw := utf8.DecodeRuneInString(t[tkEnd:])
			if tokenClass(nr) != cls {
				break
			}
			tkEnd += nw
		}
	}
	if cls == 2 && tkEnd < len(t) {
		tkStart := off
		for tkStart > 0 {
			pr, pw := utf8.DecodeLastRuneInString(t[:tkStart])
			if tokenClass(pr) != 2 {
				break
			}
			tkStart -= pw
		}
		if isSpace(t[tkStart:tkEnd]) {
			r2, w2 := utf8.DecodeRuneInString(t[tkEnd:])
			cls2 := tokenClass(r2)
			e2 := tkEnd + w2
			if cls2 != 0 {
				for e2 < len(t) {
					nr, nw := utf8.DecodeRuneInString(t[e2:])
					if tokenClass(nr) != cls2 {
						break
					}
					e2 += nw
				}
			}
			return pos{p.line, e2}
		}
	}
	return pos{p.line, tkEnd}
}

func isSpace(s string) bool { return strings.TrimLeft(s, " \t") == "" }

// home 是这一行“行头”：先到缩进后面，已经在那就到最前（和 VS Code 一样）。
func (d *diffLayer) home(p pos) int {
	t := d.lines[1][p.line]
	ind := len(t) - len(strings.TrimLeft(t, " \t"))
	if p.off == ind {
		return 0
	}
	return ind
}

// vertical 上下挪 n 行，横着尽量停在 goalX（第一次上下挪时记下的光标的 x）。
func (d *Diff) vertical(c pos, n int, extend bool, s *Style) {
	lines := d.lines[1]
	if d.goalX < 0 {
		l := d.cache.line(1, c.line, s)
		d.goalX = l.l.Caret(l.u16At(c.off)).X
	}
	goal := d.goalX
	if n == 1 || n == -1 { // 折行了：先在这一行折出来的几行里上下走
		l := d.cache.line(1, c.line, s)
		if k := l.caretRow(c.off) + n; k >= 0 && k < l.n {
			d.moveTo(pos{c.line, l.indexOnRow(k, goal)}, extend)
			d.goalX = goal
			return
		}
	}
	t := d.stepLine(c.line, n)
	switch {
	case t < 0:
		d.moveTo(pos{0, 0}, extend)
	case t >= len(lines):
		d.moveTo(pos{len(lines) - 1, len(lines[len(lines)-1])}, extend)
	default:
		l := d.cache.line(1, t, s)
		k := 0
		if n < 0 { // 往上走到上一行折出来的最后一行
			k = l.n - 1
		}
		d.moveTo(pos{t, l.indexOnRow(k, goal)}, extend)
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
	ins = strings.ReplaceAll(strings.ReplaceAll(ins, "\r\n", "\n"), "\r", "\n")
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
	if d.batchOn {
		// 多光标批量模式：先只收进队列不改缓冲区，若与前一条重叠或同一光标二次改动则中止批量退回逐个执行。
		if n := len(d.batch); n > 0 {
			prev := d.batch[n-1]
			if prev.idx == d.batchIdx || a.less(prev.b) || (a == prev.b && prev.a == prev.b && a == b) {
				d.batchAbort = true
				return
			}
		}
		d.batch = append(d.batch, batchEdit{a: a, b: b, ins: ins, kind: kind, idx: d.batchIdx})
		c := after(a, ins)
		d.sel = selection{side: 1, a: c, b: c}
		d.side, d.goalX, d.reveal = 1, -1, true
		return
	}
	startOff := s.Buf.Offset(text.Pos{Line: a.line, Col: a.off})
	endOff := startOff
	if b != a {
		endOff = s.Buf.Offset(text.Pos{Line: b.line, Col: b.off})
	}
	pre := s.Buf.Version()
	d.hist.edit(s.Buf, kind, func() { s.Buf.Edit(text.Edit{Start: startOff, End: endOff, Text: ins}) })
	c := after(a, ins)
	if d.recOn {
		d.recs = append(d.recs, change{a, b, c})
	}
	d.edited(s, pre, a, b, ins)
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

// reload 按缓冲区现在的字重新对齐（旧的一边不变）。
func (d *Diff) reload(s *Style) { d.update(d.lines[0], linesOf(s.Buf)); d.keyTo(s.Buf) }

// changedEnd 是从 before 变成 now 时，now 里变了的那段的末尾（撤销、重做后光标放这）。
func changedEnd(before, now []string) pos {
	p, del, add := diffSpan(before, now)
	last := p + add - 1 // now 里变了的最后一行
	if last < p {       // now 里没有变了的行（整行删掉）：放到那一行的开头
		return pos{min(p, max(len(now)-1, 0)), 0}
	}
	t := now[last]
	off := len(t)
	if bl := p + del - 1; bl >= p { // 去掉和原来那行一样的尾巴
		o := before[bl]
		k := 0
		for k < len(t) && k < len(o) && t[len(t)-1-k] == o[len(o)-1-k] {
			k++
		}
		off = len(t) - k
		if last == p && bl == p { // 同一行里改的：至少在一样的开头后面
			h := 0
			for h < len(t) && h < len(o) && t[h] == o[h] {
				h++
			}
			off = max(off, min(h, len(t)))
		}
	}
	return pos{last, runeFloor(t, off)}
}

// editInput 接就地编辑时的字、输入法、编辑菜单的剪切 / 粘贴 / 撤销 / 重做；不是这些（或不在编辑）返回 handled 为 false。
func (d *Diff) editInput(ev wui.InputEvent, g geom, s *Style) (took, handled bool) {
	if s.Buf == nil {
		return false, false
	}
	_, ok := d.caret(s)
	ok = ok && !s.ReadOnly // 只读：打字、输入法、剪切、粘贴、删都吞掉，不改
	switch ev.Kind {
	case wui.InputText:
		if !ok {
			return false, true
		}
		d.compose = ""
		d.eachCursor(s, func(int) { d.typeChar(s, ev.Text) })
	case wui.InputCompose:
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
	case wui.InputCommand:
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
				parts := strings.Split(strings.TrimSuffix(strings.ReplaceAll(t, "\r\n", "\n"), "\n"), "\n")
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
			d.hist.undo(s, ev.Text == "redo")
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
	l := d.cache.line(1, c.line, s)
	g.content = float32(d.wrap.top(d.nrows())) * g.lh
	y := float32(d.wrap.top(i)+l.caretRow(c.off)) * g.lh
	// 键盘挪的光标上下各留 min(5 行, 视图高的 1/5) 的余量（像 VS Code 的 cursorSurroundingLines、Vim 的 scrolloff）；
	// 点的、外面放的不留。上边还要让开吸着的行：吸几行跟着滚到哪变，算几遍到不再变。
	var margin float32
	if d.keyed {
		margin = min(5*g.lh, g.h/5, max(0, (g.h-g.lh)/2))
	}
	d.keyed = false
	if y+g.lh+margin > d.ScrollY+g.h {
		d.ScrollY = y + g.lh + margin - g.h
	}
	var stickyBuf [stickyMax]int
	for range stickyMax + 1 {
		stuck := float32(len(d.sticky.wantInto(1, g, s, stickyBuf[:0]))) * g.lh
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
	x := l.l.Caret(l.u16At(c.off)).X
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

// sameSlice 是 a、b 是不是同一份切片（同一块底层数组、一样长；都是空的也算）。
func sameSlice(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// sameLines 是两份行一样不一样。同一底层数组直接 O(1) 返回。
func sameLines(a, b []string) bool { return sameSlice(a, b) || slices.Equal(a, b) }
