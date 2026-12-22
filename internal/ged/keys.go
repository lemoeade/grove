package ged

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// 就地编辑时的键：和 Grove 的编辑器（mygo 的 editor）用一张键位表（Style.Bindings 叠在 editor.DefaultBindings 上，
// 改过的键两处一起变），认出是哪个命令以后 ged 自己做，多光标也一样。ged 不做的命令（补全、跳到定义、丢弃这一块……）
// 交给 Style.Fallback，没给 Fallback 时键交回去。和弦（⌘K ⌘L 这种）、折叠只在单栏编辑器里认。

var defaultBindings = text.DefaultBindings

// ChordWait 是按了和弦的第一个键以后等第二个键的时长（和 VS Code 一样）。
const ChordWait = 5 * time.Second

// keymap 是查键位表：记着按了一半的和弦。
type keymap struct {
	chord text.Binding // 按了和弦的第一个键（on 时）
	on    bool
	since time.Time // 从哪一刻起等的；零值是还没开始算（下一次 tick 时算）
}

// lookup 是 ev 在键位表里对应的命令。改过的键（Style.Bindings）先查，绑到 NoCommand 的键算拿走了。
// 和弦（⌘K ⌘L 这种）：第一个键只是记下来（返回 chordPending），下一个键和它一起查。查不到时，带 ⌘ / ⌃ 的照它自己的意思算
// （⌘K 以后按 ⌘S 还是保存），别的吃掉（不打成字）。
// 和弦只在单栏编辑器（plain）里认（Diff 里 ⌘K 没有要接的）。
func (k *keymap) lookup(ev InputEvent, s *Style, plain bool) editor.Command {
	mods := ev.Mods & (wui.Shift | wui.Ctrl | wui.Alt | wui.Super)
	if ev.Key == wui.KeyUnknown { // 只按了修饰键
		return editor.NoCommand
	}
	if k.on {
		k.on = false
		if cmd := k.second(mods, ev.Key, s); cmd != editor.NoCommand {
			return cmd
		}
		if mods&(wui.Super|wui.Ctrl) == 0 {
			return chordDropped
		}
	}
	prefix := false
	for _, list := range [][]text.Binding{s.Bindings, defaultBindings()} {
		for _, b := range list {
			if b.Mods != mods || b.Key != ev.Key {
				continue
			}
			if b.ThenKey == 0 {
				return b.Command
			}
			prefix = true
		}
		if prefix {
			break
		}
	}
	if prefix && plain {
		k.chord, k.on, k.since = text.Binding{Mods: mods, Key: ev.Key}, true, time.Time{}
		return chordPending
	}
	return editor.NoCommand
}

// second 是和弦的第一个键后面接 mods+key 是哪个命令；没有这个和弦是 NoCommand。
func (k *keymap) second(mods wui.Modifiers, key wui.Key, s *Style) editor.Command {
	for _, list := range [][]text.Binding{s.Bindings, defaultBindings()} {
		for _, b := range list {
			if b.ThenKey != 0 && b.Mods == k.chord.Mods && b.Key == k.chord.Key && b.ThenMods == mods && b.ThenKey == key {
				return b.Command
			}
		}
	}
	return editor.NoCommand
}

// tick 等到 ChordWait 就不等了；返回还要等多久（0 是没在等）。
func (k *keymap) tick(now time.Time) time.Duration {
	if !k.on {
		return 0
	}
	if k.since.IsZero() {
		k.since = now
	}
	if wait := ChordWait - now.Sub(k.since); wait > 0 {
		return wait
	}
	k.cancel()
	return 0
}

// Chord 是正等着第二个键的那个和弦的第一个键；没在等时 Key 为 0。
func (d *Diff) Chord() text.Binding {
	if !d.keys.on {
		return text.Binding{}
	}
	return d.keys.chord
}

// ChordKey 把 stroke（只看 Mods 和 Key）当和弦的第二个键接了，返回接了没有：菜单栏先于编辑器收到按键，⌘K ⌘0 的 ⌘0 到的是"实际大小"，
// 分派菜单快捷键的先来问一声。没在等、接上去不是和弦的不接（那个和弦也不等了）。
func (d *Diff) ChordKey(stroke text.Binding) bool {
	if !d.keys.on || !d.focused {
		return false
	}
	d.keys.on = false
	cmd := d.keys.second(stroke.Mods, stroke.Key, &d.style)
	return cmd != editor.NoCommand && d.Command(cmd)
}

// cancel 丢掉按了一半的和弦：第一个键以后点了、打了字、焦点走了，下一个键照它自己的意思算。
func (k *keymap) cancel() { k.on = false }

// 和弦的第一个键、和弦没查到：command 返回的假命令（键吃掉，什么都不做）。
const (
	chordPending editor.Command = 0xFFFF - iota
	chordDropped
)

// exec 做一个编辑器命令：几个光标时各自做（multiCmd）；记下选区变化（撤销选区变化用）。
func (d *Diff) exec(cmd editor.Command, c pos, g geom, s *Style) bool {
	before := d.snapSel()
	var ok bool
	switch {
	case len(d.extra) == 0:
		ok = d.runEdit(cmd, c, g, s)
	case s.ReadOnly && mutating(cmd):
		ok = true
	case cmd == editor.Cancel:
		d.collapse()
		d.reveal, ok = true, true
	case collapseCmd(cmd): // 一次性的命令只照主光标做
		d.collapse()
		ok = d.runEdit(cmd, d.sel.b, g, s)
	case blockCmd(cmd):
		ok = d.eachBlock(cmd, g, s)
	case cursorCmd(cmd):
		// 往前、往后删的先都按现在的字算好删到哪、并掉重叠的：一个个删的话，后做的会照已经删过的字算，删到别的词、别的行
		if _, ok := d.deleteEnd(cmd, c); ok {
			all, prim := d.cursors()
			for i, c := range all {
				if c.empty() {
					all[i].b, _ = d.deleteEnd(cmd, c.b)
				}
			}
			d.place(all, prim)
		}
		y := d.ScrollY
		d.eachCursor(s, func(int) {
			d.ScrollY = y // 翻页的命令跟着滚：几个光标只滚一次
			if d.runEdit(cmd, d.sel.b, g, s) {
				ok = true
			}
		})
	default:
		ok = d.runEdit(cmd, d.sel.b, g, s)
	}
	d.fold.show(d.extra)
	if cmd != editor.UndoSelection && cmd != editor.RedoSelection {
		d.noteSel(before)
	}
	if cmd != editor.SelectLarger && cmd != editor.SelectSmaller && cmd != chordPending {
		d.larger = nil
	}
	return ok
}

// runEdit 做一个编辑器命令；ged 不做的返回 false。
func (d *Diff) runEdit(cmd editor.Command, c pos, g geom, s *Style) bool {
	if len(d.lines[1]) == 0 {
		return false
	}
	if d.plain {
		if done, ok := d.fold.command(cmd); ok {
			return done
		}
		if d.search.command(cmd) {
			return true
		}
	}
	if s.ReadOnly {
		switch cmd {
		case editor.Tab, editor.Backtab: // 只读的编辑器里 Tab / ⇧Tab 挪键盘焦点（和 mygo 的只读编辑器一样）
			return false
		}
		if mutating(cmd) {
			return true // 改字的命令吞掉，什么都不做
		}
	}
	r := command{d: d, cmd: cmd, c: c, g: g, s: s}
	if r.move() || r.sel() || r.delete() || r.line() {
		return true
	}
	switch cmd {
	case chordPending, chordDropped:
	case editor.Uppercase, editor.Lowercase, editor.TitleCase, editor.SnakeCase, editor.KebabCase, editor.CamelCase,
		editor.PascalCase:
		d.convertCase(s, caseFunc(cmd))
	case editor.Undo, editor.Redo:
		d.hist.undo(s, cmd == editor.Redo)
	case editor.Cancel:
		if d.sel.empty() {
			return false
		}
		d.moveTo(d.sel.b, false)
	case editor.Transpose:
		d.transpose(s, c)
	case editor.ToggleComment:
		return d.toggleComment(s)
	case editor.ToggleBlockComment:
		return d.toggleBlockComment(s)
	case editor.ScrollCursorCenter:
		if i := d.rowOfLine(1, c.line); i >= 0 {
			d.ScrollY = max(0, float32(d.wrap.top(i))*g.lh-g.h/2)
		}
	case editor.ScrollLineUp:
		d.ScrollY -= g.lh
	case editor.ScrollLineDown:
		d.ScrollY += g.lh
	default:
		return cmd != editor.NoCommand && s.Fallback != nil && s.Fallback(cmd)
	}
	return true
}

// command 是正在光标 c 上做的一个编辑器命令。move、sel、delete、line 各做一类，不是那一类的返回 false。
type command struct {
	d   *Diff
	cmd editor.Command
	c   pos
	g   geom
	s   *Style
}

// extends 是带着选的挪光标命令。
func (r command) extends() bool {
	switch r.cmd {
	case editor.SelectLeft, editor.SelectRight, editor.SelectUp, editor.SelectDown, editor.SelectWordLeft, editor.SelectSubwordLeft,
		editor.SelectWordRight, editor.SelectSubwordRight, editor.SelectLineStart, editor.SelectLineEnd, editor.SelectDocStart,
		editor.SelectDocEnd, editor.SelectParagraphUp, editor.SelectParagraphDown, editor.SelectPageUp, editor.SelectPageDown:
		return true
	}
	return false
}

// move 挪光标（连着带选的）：从 c 挪到 to。
func (r command) move() bool {
	d, c, g, s := r.d, r.c, r.g, r.s
	lines, sel := d.lines[1], r.extends()
	a, b := d.sel.span()
	page := max(1, int((g.h-2*g.lh)/max(g.lh, 1)))
	to := c
	if up, down := r.cmd == editor.MoveUp || r.cmd == editor.MovePageUp, r.cmd == editor.MoveDown || r.cmd == editor.MovePageDown; (up || down) && !d.sel.empty() {
		c, d.goalX = b, -1 // 选了字时从选中的那段的头 / 尾往上 / 下，不管光标在哪一头
		if up {
			c = a
		}
	}
	switch r.cmd {
	case editor.MoveLeft, editor.SelectLeft:
		if to = d.left(c); !sel && !d.sel.empty() { // 有选中的字：收到前头
			to = a
		}
	case editor.MoveRight, editor.SelectRight:
		if to = d.right(c); !sel && !d.sel.empty() {
			to = b
		}
	case editor.MoveUp, editor.SelectUp:
		d.vertical(c, -1, sel, s)
		return true
	case editor.MoveDown, editor.SelectDown:
		d.vertical(c, 1, sel, s)
		return true
	case editor.MovePageUp, editor.SelectPageUp:
		d.ScrollY -= float32(page) * g.lh
		d.vertical(c, -page, sel, s)
		return true
	case editor.MovePageDown, editor.SelectPageDown:
		d.ScrollY += float32(page) * g.lh
		d.vertical(c, page, sel, s)
		return true
	case editor.MoveWordLeft, editor.MoveSubwordLeft, editor.SelectWordLeft, editor.SelectSubwordLeft:
		to = d.wordLeft(c)
	case editor.MoveWordRight, editor.MoveSubwordRight, editor.SelectWordRight, editor.SelectSubwordRight:
		to = d.wordRight(c)
	case editor.MoveLineStart, editor.SelectLineStart:
		to.off = d.home(c)
	case editor.MoveLineEnd, editor.SelectLineEnd:
		to.off = len(lines[c.line])
	case editor.MoveDocStart, editor.SelectDocStart:
		to = pos{}
	case editor.MoveDocEnd, editor.SelectDocEnd:
		to = pos{len(lines) - 1, len(lines[len(lines)-1])}
	case editor.MoveParagraphUp, editor.SelectParagraphUp:
		to = d.paragraph(c, -1)
	case editor.MoveParagraphDown, editor.SelectParagraphDown:
		to = d.paragraph(c, 1)
	case editor.MoveToBracket, editor.SelectToBracket:
		at, m, ok := d.matchBracket(1, c)
		switch {
		case !ok:
			return true
		case r.cmd == editor.MoveToBracket:
			to = m
		default: // 连着两个括号一起选
			if m.less(at) {
				at, m = m, at
			}
			d.sel = selection{side: 1, a: at, b: d.right(m)}
			d.reveal = true
			return true
		}
	default:
		return false
	}
	d.moveTo(to, sel)
	return true
}

// delete 删字：有选中的字时删选中的，没有时从光标删到哪看命令。
func (r command) delete() bool {
	d, c, s := r.d, r.c, r.s
	switch r.cmd {
	case editor.Backspace:
		switch {
		case !d.sel.empty():
			d.typeText(s, "", editOther)
		case d.inPair(c):
			d.replace(s, d.left(c), d.right(c), "", editOther)
		default:
			from := d.left(c)
			if r, w := utf8.DecodeLastRuneInString(d.lines[1][c.line][:c.off]); unicode.IsMark(r) && !unicode.Is(unicode.Variation_Selector, r) {
				from = pos{c.line, c.off - w} // 组合记号一个个删，和系统、VS Code 一样
			}
			d.replace(s, from, c, "", editDeleting)
		}
	case editor.Delete:
		if !d.sel.empty() {
			d.typeText(s, "", editOther)
		} else {
			d.replace(s, c, d.right(c), "", editDeleting)
		}
	default:
		to, ok := d.deleteEnd(r.cmd, c)
		if !ok {
			return false
		}
		if d.sel.empty() {
			d.sel = selection{side: 1, a: c, b: to}
		}
		if t := d.Selected(); r.cmd == editor.CutToLineEnd && s.Copy != nil && t != "" {
			if d.inMulti { // 几个光标时先攒着，做完一起放进剪贴板
				d.cutParts = append(d.cutParts, t)
			} else {
				s.Copy(t)
			}
		}
		d.typeText(s, "", editOther)
	}
	return true
}

// deleteEnd 是没选字时从 c 往前、往后删的命令删到哪；别的命令 ok 为 false。
func (d *diffLayer) deleteEnd(cmd editor.Command, c pos) (to pos, ok bool) {
	end := pos{c.line, len(d.lines[1][c.line])}
	switch cmd {
	case editor.DeleteWordLeft, editor.DeleteSubwordLeft:
		return d.wordLeft(c), true
	case editor.DeleteWordRight, editor.DeleteSubwordRight:
		return d.wordRight(c), true
	case editor.DeleteToLineStart: // 已经在行头、行尾时删掉换行，接到上一行、把下一行接上来
		if c.off == 0 {
			return d.left(c), true
		}
		return pos{c.line, 0}, true
	case editor.DeleteToLineEnd, editor.CutToLineEnd:
		if c == end {
			end = d.right(c)
		}
		return end, true
	}
	return c, false
}

// line 按行改：换行、缩进、挪行、复制行、删行……。
func (r command) line() bool {
	d, c, s := r.d, r.c, r.s
	line := d.lines[1][c.line]
	switch r.cmd {
	case editor.Newline:
		d.newline(s)
	case editor.NewlineBelow: // 同在行尾按 ↩：开括号后面多缩一级
		end := pos{c.line, len(line)}
		d.sel = selection{side: 1, a: end, b: end}
		d.newline(s)
	case editor.NewlineAbove:
		start, ind := pos{c.line, 0}, indentOf(line)
		d.replace(s, start, start, ind+"\n", editOther)
		p := pos{c.line, len(ind)}
		d.sel = selection{side: 1, a: p, b: p}
	case editor.DeleteLine:
		d.deleteLines(s)
	case editor.MoveLinesUp:
		d.moveLines(s, -1)
	case editor.MoveLinesDown:
		d.moveLines(s, 1)
	case editor.DuplicateLinesUp, editor.DuplicateLinesDown:
		d.duplicateLines(s, r.cmd == editor.DuplicateLinesDown)
	case editor.JoinLines:
		d.joinLines(s)
	case editor.SortLines, editor.SortLinesCaseInsensitive, editor.ReverseLines, editor.UniqueLines:
		d.manipLines(s, lineFunc(r.cmd))
	case editor.Tab:
		switch a, b := d.sel.span(); {
		case a.line != b.line:
			d.indentLines(s, 1)
		case a != b && a.off == 0 && b.off == len(line): // 整行都选中了也是缩进这一行，不拿 Tab 换掉它；还选着整行，再按再缩
			d.indentLines(s, 1)
			sel := selection{side: 1, a: a, b: pos{a.line, len(d.lines[1][a.line])}}
			if d.sel.b.less(d.sel.a) {
				sel.a, sel.b = sel.b, sel.a
			}
			d.sel = sel
		default:
			d.typeText(s, d.indentAt(s, a, d.indentUnit(s)), editTyping)
		}
	case editor.Indent:
		d.indentLines(s, 1)
	case editor.Outdent, editor.Backtab:
		d.indentLines(s, -1)
	case editor.TrimTrailingWhitespace:
		d.trimTrailing(s)
	default:
		return false
	}
	return true
}

// paragraph 是往上 / 下（dir）到下一个空行（没有就到头）。
func (d *diffLayer) paragraph(c pos, dir int) pos {
	lines := d.lines[1]
	for i := c.line + dir; i >= 0 && i < len(lines); i += dir {
		if strings.TrimSpace(lines[i]) == "" && strings.TrimSpace(lines[i-dir]) != "" {
			return pos{i, 0}
		}
	}
	if dir < 0 {
		return pos{}
	}
	return pos{len(lines) - 1, len(lines[len(lines)-1])}
}

// lineSpan 是选中的字占的几行（从 l0 到 l1，两头都算）：选到下一行行头的，那一行不算。几个光标的一块是它记着的那几行。
func (d *editLayer) lineSpan() (l0, l1 int) {
	if d.block != nil {
		return d.block[0], d.block[1]
	}
	return spanLines(d.sel)
}

// rewriteLines 把新的一边第 l0 到 l1 行换成 out（一步撤销）；选中的字两头按那一行在 at[k] 处多出 / 少了的字挪
// （at 为 nil 时光标放在 out 最后一行的行尾）。
func (d *Diff) rewriteLines(s *Style, l0, l1 int, out []string, at []int) {
	old := slices.Clone(d.lines[1][l0 : l1+1])
	sel := d.sel
	d.replace(s, pos{l0, 0}, pos{l1, len(d.lines[1][l1])}, strings.Join(out, "\n"), editOther)
	if at == nil || len(out) != len(old) {
		return
	}
	fix := func(p pos) pos {
		if p.line < l0 || p.line > l1 {
			return p
		}
		k := p.line - l0
		if p.off >= at[k] {
			p.off = max(at[k], p.off+len(out[k])-len(old[k]))
		}
		return d.clampPos(p)
	}
	d.sel = selection{side: 1, a: fix(sel.a), b: fix(sel.b)}
}

// indentOf 是一行开头的空白。
func indentOf(t string) string { return t[:len(t)-len(strings.TrimLeft(t, " \t"))] }

// indentUnit 是缩进一级打什么：Style.Indent 定了按它，没定（自动）时看这个文件里用的（text.IndentIn，和状态栏写的、
// 交给格式化的是同一个）。
func (d *diffLayer) indentUnit(s *Style) string {
	switch s.Indent {
	case "tab":
		return "\t"
	case "", "auto":
	default:
		if n, err := strconv.Atoi(s.Indent); err == nil && n > 0 {
			return strings.Repeat(" ", n)
		}
	}
	ls := d.lines[1]
	if size, tabs := text.IndentIn(d.lang, len(ls), func(i int) string { return ls[i] }); !tabs {
		return strings.Repeat(" ", size)
	}
	return "\t"
}

// indentAt 是在 p 按 Tab 打进去的：用 Tab 缩进时是一个 Tab，用空格时补到下一格。u 是缩进一级打什么。
func (d *diffLayer) indentAt(s *Style, p pos, u string) string {
	if u == "\t" {
		return u
	}
	tab := s.tabSize()
	col := 0
	for _, r := range d.lines[1][p.line][:p.off] {
		if r == '\t' {
			col += tab - col%tab
		} else {
			col++
		}
	}
	return strings.Repeat(" ", len(u)-col%len(u))
}

// indentLines 给选中的几行（没选是光标那一行）加（dir 1）/ 减（-1）一级缩进；空行不加。
func (d *Diff) indentLines(s *Style, dir int) {
	l0, l1 := d.lineSpan()
	u := d.indentUnit(s)
	step := len(u)
	if u == "\t" {
		step = s.tabSize()
	}
	lines := d.lines[1]
	out := make([]string, 0, l1-l0+1)
	at := make([]int, 0, l1-l0+1)
	for _, t := range lines[l0 : l1+1] {
		at = append(at, 0)
		switch {
		case dir > 0 && t != "":
			t = u + t
		case dir < 0 && strings.HasPrefix(t, "\t"):
			t = t[1:]
		case dir < 0:
			n := len(t) - len(strings.TrimLeft(t, " "))
			t = t[min(n, max(step, 1)):]
		}
		out = append(out, t)
	}
	if slices.Equal(out, lines[l0:l1+1]) {
		return
	}
	d.rewriteLines(s, l0, l1, out, at)
}

// deleteLines 删掉选中的几行（没选是光标那一行），光标留在原来那一格、下一行（删的是最后几行时上一行）。
func (d *Diff) deleteLines(s *Style) {
	l0, l1 := d.lineSpan()
	lines := d.lines[1]
	col := utf8.RuneCountInString(lines[d.sel.b.line][:d.sel.b.off]) // 第几个字，不是第几个字节：中文一个字三个字节
	switch {
	case l1+1 < len(lines):
		d.replace(s, pos{l0, 0}, pos{l1 + 1, 0}, "", editOther)
	case l0 > 0:
		d.replace(s, pos{l0 - 1, len(lines[l0-1])}, pos{l1, len(lines[l1])}, "", editOther)
		l0--
	default:
		d.replace(s, pos{}, pos{l1, len(lines[l1])}, "", editOther)
	}
	p := pos{l0, len(d.lines[1][l0])}
	for i := range d.lines[1][l0] {
		if col--; col < 0 {
			p.off = i
			break
		}
	}
	d.sel = selection{side: 1, a: p, b: p}
}

// moveLines 把选中的几行（没选是光标那一行）往上（dir -1）/ 下挪一行，选中的字跟着。
func (d *Diff) moveLines(s *Style, dir int) {
	l0, l1 := d.lineSpan()
	lines := d.lines[1]
	if dir < 0 && l0 == 0 || dir > 0 && l1+1 >= len(lines) {
		return
	}
	sel := d.sel
	block := slices.Clone(lines[l0 : l1+1])
	if dir < 0 {
		d.replace(s, pos{l0 - 1, 0}, pos{l1, len(lines[l1])}, strings.Join(append(block, lines[l0-1]), "\n"), editOther)
	} else {
		d.replace(s, pos{l0, 0}, pos{l1 + 1, len(lines[l1+1])}, strings.Join(append([]string{lines[l1+1]}, block...), "\n"), editOther)
	}
	d.sel = selection{side: 1, a: lineShifted(sel.a, dir, d.lines[1]), b: lineShifted(sel.b, dir, d.lines[1])}
}

// duplicateLines 把选中的几行（没选是光标那一行）复制一份放在下面；down 时选中的字跟到下面那份。
func (d *Diff) duplicateLines(s *Style, down bool) {
	l0, l1 := d.lineSpan()
	lines := d.lines[1]
	sel := d.sel
	d.replace(s, pos{l1, len(lines[l1])}, pos{l1, len(lines[l1])}, "\n"+strings.Join(lines[l0:l1+1], "\n"), editOther)
	if down {
		n := l1 - l0 + 1
		sel.a.line += n
		sel.b.line += n
	}
	d.sel = selection{side: 1, a: d.clampPos(sel.a), b: d.clampPos(sel.b)}
}

// joinLines 把光标那一行和下一行（选了几行时是选中的几行）接成一行，和文件标签的编辑器一样：下一行开头的空白
// 换成一个空格（空行后、右括号前、左括号后不加），两行都是行注释时去掉下一行的注释记号。光标放在头一个接缝处。
func (d *Diff) joinLines(s *Style) {
	l0, l1 := d.lineSpan()
	lines := d.lines[1]
	l1 = max(l1, l0+1)
	if l1 >= len(lines) {
		return
	}
	comment := ""
	if d.lang != nil {
		comment = d.lang.LineComment
	}
	t := lines[l0]
	at := len(strings.TrimRight(t, " \t"))
	for _, next := range lines[l0+1 : l1+1] {
		rest := strings.TrimLeft(next, " \t")
		cur := strings.TrimRight(t, " \t")
		if comment != "" && strings.HasPrefix(strings.TrimLeft(cur, " \t"), comment) && strings.HasPrefix(rest, comment) {
			rest = strings.TrimLeft(rest[len(comment):], " \t")
		}
		sep := " "
		if cur == "" || rest == "" || strings.HasPrefix(rest, ")") || strings.HasPrefix(rest, "]") || strings.HasSuffix(cur, "(") || strings.HasSuffix(cur, "[") {
			sep = ""
		}
		t = cur + sep + rest
	}
	d.replace(s, pos{l0, 0}, pos{l1, len(lines[l1])}, t, editOther)
	p := d.clampPos(pos{l0, at})
	d.sel = selection{side: 1, a: p, b: p}
}

// transpose 把光标两边的字对调（在行尾时对调前面两个），光标往后一个。
func (d *Diff) transpose(s *Style, c pos) {
	t := d.lines[1][c.line]
	if c.off > 0 && c.off == len(t) {
		c = d.left(c)
	}
	if !d.sel.empty() || c.off == 0 {
		return
	}
	l := d.left(c)
	r := d.right(c)
	d.replace(s, l, r, t[c.off:r.off]+t[l.off:c.off], editOther)
}

// newline 换行：接着这一行的缩进；前面是开括号（或语言说这行之后要缩进）时多缩一级，光标正夹在一对括号中间时
// 右括号挪到再下一行、和这一行对齐。
func (d *Diff) newline(s *Style) {
	a, b := d.sel.span()
	lines := d.lines[1]
	before, after := lines[a.line][:a.off], lines[b.line][b.off:]
	ind := indentOf(before)
	text := "\n" + ind
	if d.opensIndent(before) {
		u := d.indentUnit(s)
		if d.closesFirst(after) {
			d.replace(s, a, b, "\n"+ind+u+"\n"+ind, editOther)
			p := pos{a.line + 1, len(ind + u)}
			d.sel = selection{side: 1, a: p, b: p}
			return
		}
		text += u
	}
	d.typeText(s, text, editOther)
}

// opensIndent 是光标前面这段字之后下一行该多缩一级：以开括号结尾，或语言的 IncreaseIndent 认。
func (d *diffLayer) opensIndent(before string) bool {
	t := strings.TrimRight(before, " \t")
	if t == "" {
		return false
	}
	if d.lang != nil && d.lang.IncreaseIndent != nil && d.lang.IncreaseIndent.MatchString(t) {
		return true
	}
	for _, p := range d.brackets() {
		if strings.HasSuffix(t, p.Open) {
			return true
		}
	}
	return false
}

// closesFirst 是光标后面这段字以右括号开头。
func (d *diffLayer) closesFirst(after string) bool {
	t := strings.TrimLeft(after, " \t")
	for _, p := range d.brackets() {
		if strings.HasPrefix(t, p.Close) {
			return true
		}
	}
	return false
}

var plainBrackets = []editor.BracketPair{{Open: "(", Close: ")"}, {Open: "[", Close: "]"}, {Open: "{", Close: "}"}}

// brackets 是这种语言配对的括号（不认识的语言是 () [] {}）。
func (d *diffLayer) brackets() []editor.BracketPair {
	if d.lang != nil && len(d.lang.Brackets) > 0 {
		return d.lang.Brackets
	}
	return plainBrackets
}

// autoPairs 是打了左边那个自动补上右边那个的几对（引号也在里面）。
func (d *diffLayer) autoPairs() []editor.BracketPair {
	if d.lang != nil && len(d.lang.AutoClose) > 0 {
		return d.lang.AutoClose
	}
	return plainBrackets
}

// runeAround 是光标前、后挨着的那个字（没有是 ""）。
func (d *diffLayer) runeAround(c pos) (prev, next string) {
	t := d.lines[1][c.line]
	if c.off > 0 {
		_, w := utf8.DecodeLastRuneInString(t[:c.off])
		prev = t[c.off-w : c.off]
	}
	if c.off < len(t) {
		_, w := utf8.DecodeRuneInString(t[c.off:])
		next = t[c.off : c.off+w]
	}
	return prev, next
}

// inPair 是光标正夹在一对空的括号 / 引号中间（退格两个一起删）。
func (d *diffLayer) inPair(c pos) bool {
	prev, next := d.runeAround(c)
	for _, p := range d.autoPairs() {
		if prev == p.Open && next == p.Close {
			return true
		}
	}
	return false
}

// typeChar 打一个字：打的是右括号 / 引号、光标后面正好是它时跳过去；打的是左括号 / 引号时补上右边那个
// （选了字时把选中的字括起来）；别的照常打。
func (d *Diff) typeChar(s *Style, text string) {
	if utf8.RuneCountInString(text) != 1 {
		d.typeText(s, text, editTyping)
		return
	}
	a, b := d.sel.span()
	prev, next := d.runeAround(b)
	pairs := d.autoPairs()
	if d.sel.empty() && next == text {
		for _, p := range pairs {
			if p.Close == text {
				d.moveTo(d.right(b), false)
				return
			}
		}
	}
	for _, p := range pairs {
		if p.Open != text {
			continue
		}
		if !d.sel.empty() { // 括起选中的字，括完还选着里面的
			inner := d.Selected()
			d.replace(s, a, b, p.Open+inner+p.Close, editOther)
			e := after(pos{a.line, a.off + len(p.Open)}, inner)
			d.sel = selection{side: 1, a: pos{a.line, a.off + len(p.Open)}, b: e}
			return
		}
		quote := p.Open == p.Close
		if next != "" && !isSpace(next) && !d.isCloser(next) {
			break
		}
		if quote && prev != "" && (wordRune(prev) || prev == p.Open) {
			break
		}
		if len(p.NotIn) > 0 && slices.Contains(p.NotIn, d.tokenAt(b)) { // 字符串、注释里打引号不补
			break
		}
		d.replace(s, b, b, p.Open+p.Close, editTyping)
		c := pos{b.line, b.off + len(p.Open)}
		d.sel = selection{side: 1, a: c, b: c}
		return
	}
	d.typeText(s, text, editTyping)
	if d.isCloser(text) { // 一行里头一个打的是右括号：和配对的左括号那一行一样缩进
		d.alignCloser(s)
	}
}

// tokenAt 是新的一边 p 前面那个字在哪种词里（字符串、注释……）；没有语法高亮是 TokenText。
func (d *diffLayer) tokenAt(p pos) editor.TokenKind {
	if d.lang == nil || d.lang.Tokenizer == nil || p.off == 0 {
		return editor.TokenText
	}
	src := clean(d.lines[1][p.line])
	d.toks, _ = d.lang.Tokenizer.Tokenize(src, d.stateAt(1, p.line), d.toks[:0])
	for _, t := range d.toks { // 词一个挨一个，只记着到哪
		if p.off <= t.End {
			return t.Kind
		}
	}
	return editor.TokenText
}

func (d *diffLayer) isCloser(t string) bool {
	for _, p := range d.autoPairs() {
		if p.Close == t && p.Open != p.Close {
			return true
		}
	}
	return false
}

func wordRune(t string) bool {
	r, _ := utf8.DecodeRuneInString(t)
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// alignCloser 在刚打了右括号、它前面只有空白时，把这一行的缩进改成配对的左括号那一行的。
func (d *Diff) alignCloser(s *Style) {
	c := d.sel.b
	t := d.lines[1][c.line]
	if c.off == 0 || strings.TrimSpace(t[:c.off-1]) != "" {
		return
	}
	at := d.left(c)
	_, m, ok := d.matchBracket(1, at)
	if !ok || m.line == c.line {
		return
	}
	want := indentOf(d.lines[1][m.line])
	have := indentOf(t)
	if want == have {
		return
	}
	d.replace(s, pos{c.line, 0}, pos{c.line, len(have)}, want, editOther)
	p := pos{c.line, c.off - len(have) + len(want)}
	d.sel = selection{side: 1, a: p, b: p}
}

// toggleComment 注释 / 取消注释选中的几行（没选是光标那一行）：都注释了就都去掉，不然在最浅的缩进处都加上，
// 空行不加——只有空行时才加（在空行上先按 ⌘/ 再写注释）。
// 语言没有行注释时用块注释；都没有（纯文本）不接。
func (d *Diff) toggleComment(s *Style) bool {
	if d.lang == nil {
		return false
	}
	tok := d.lang.LineComment
	if tok == "" {
		return d.toggleBlockComment(s)
	}
	l0, l1 := d.lineSpan()
	lines := d.lines[1]
	least, all, any := -1, true, false
	for _, t := range lines[l0 : l1+1] {
		if strings.TrimSpace(t) == "" {
			continue
		}
		any = true
		n := len(indentOf(t))
		if least < 0 || n < least {
			least = n
		}
		if !strings.HasPrefix(t[n:], tok) {
			all = false
		}
	}
	out := make([]string, 0, l1-l0+1)
	at := make([]int, 0, l1-l0+1)
	for _, t := range lines[l0 : l1+1] {
		n := len(indentOf(t))
		switch {
		case !any:
			at = append(at, len(t))
			t += tok + " "
		case strings.TrimSpace(t) == "":
			at = append(at, len(t))
		case all:
			rest := strings.TrimPrefix(t[n+len(tok):], " ")
			t = t[:n] + rest
			at = append(at, n)
		default:
			t = t[:least] + tok + " " + t[least:]
			at = append(at, least)
		}
		out = append(out, t)
	}
	d.rewriteLines(s, l0, l1, out, at)
	return true
}

// toggleBlockComment 用块注释括起 / 去掉选中的几行（没选是光标那一行）。语言没有块注释不接。
func (d *Diff) toggleBlockComment(s *Style) bool {
	if d.lang == nil || d.lang.BlockComment[0] == "" {
		return false
	}
	open, close := d.lang.BlockComment[0], d.lang.BlockComment[1]
	l0, l1 := d.lineSpan()
	out := slices.Clone(d.lines[1][l0 : l1+1])
	first := out[0]
	n := len(indentOf(first))
	sel := d.sel
	shift := len(open) + 1 // 第一行缩进后面的字挪了几个字节
	if isBlockComment(strings.TrimRight(strings.Join(out, "\n")[n:], " \t"), open, close) {
		rest := first[n+len(open):]
		out[0] = first[:n] + strings.TrimPrefix(rest, " ")
		shift = -(len(first) - n - len(strings.TrimPrefix(rest, " ")))
		e := strings.TrimRight(out[len(out)-1], " \t")
		out[len(out)-1] = strings.TrimSuffix(strings.TrimSuffix(e, close), " ")
	} else {
		out[0] = first[:n] + open + " " + first[n:]
		out[len(out)-1] += " " + close
	}
	d.rewriteLines(s, l0, l1, out, nil)
	fix := func(p pos) pos {
		if p.line == l0 && (p.off > n || p.off == n && sel.empty()) { // 光标正在字前面的也跟着字走：空行上括起来以后在注释里面
			p.off = max(n, p.off+shift)
		}
		return d.clampPos(p)
	}
	d.sel = selection{side: 1, a: fix(sel.a), b: fix(sel.b)}
	return true
}

// isBlockComment 是 t 从头到尾是不是一个块注释。"/* a */ x /* b */" 头尾也是这两个记号，但不是一个：头一个在中间就
// 结束了，去掉头尾会留下半个。里面套的成对的不算结束（括起本来就有注释的几行以后再按一次要能去掉）。
func isBlockComment(t, open, close string) bool {
	if len(t) < len(open)+len(close) || !strings.HasPrefix(t, open) || !strings.HasSuffix(t, close) {
		return false
	}
	t = t[len(open) : len(t)-len(close)]
	for depth := 1; t != ""; {
		switch {
		case strings.HasPrefix(t, close): // 先认结束：头尾是同一个记号的语言没有套的
			if depth--; depth == 0 {
				return false
			}
			t = t[len(close):]
		case strings.HasPrefix(t, open):
			depth++
			t = t[len(open):]
		default:
			t = t[1:]
		}
	}
	return true
}

// trimTrailing 去掉每一行行尾的空白（一步撤销）。
func (d *Diff) trimTrailing(s *Style) {
	lines := d.lines[1]
	out := make([]string, len(lines))
	changed := false
	for i, t := range lines {
		out[i] = strings.TrimRight(t, " \t")
		changed = changed || out[i] != t
	}
	if !changed {
		return
	}
	c := d.sel.b
	d.rewriteLines(s, 0, len(lines)-1, out, nil)
	p := d.clampPos(c)
	d.sel = selection{side: 1, a: p, b: p}
}

// nextOccurrence 是 from 往后（到尾绕回开头）下一处 t（新的一边）。
func (d *diffLayer) nextOccurrence(t string, from pos) (selection, bool) {
	if t == "" || strings.Contains(t, "\n") {
		return selection{}, false
	}
	lines := d.lines[1]
	for k := 0; k <= len(lines); k++ {
		l := (from.line + k) % len(lines)
		start := 0
		if k == 0 {
			start = from.off
		}
		if start > len(lines[l]) {
			continue
		}
		if i := strings.Index(lines[l][start:], t); i >= 0 {
			o := start + i
			return selection{side: 1, a: pos{l, o}, b: pos{l, o + len(t)}}, true
		}
	}
	return selection{}, false
}

// bracketScan 是找配对括号最多看多少行。
const bracketScan = 5000

// matchBracket 是 side 那边 p 挨着的括号（先看后面那个字，再看前面那个）和配对的那个括号（字节位置）。
// 只认单个字的括号；字符串、注释里的括号也算（不看高亮），找不到、太远返回 false。
func (d *diffLayer) matchBracket(side int, p pos) (at, match pos, ok bool) {
	lines := d.lines[side]
	if p.line < 0 || p.line >= len(lines) {
		return
	}
	t := lines[p.line]
	try := func(off int) bool {
		if off < 0 || off >= len(t) {
			return false
		}
		ch := t[off : off+1]
		for _, bp := range d.brackets() {
			if len(bp.Open) != 1 || len(bp.Close) != 1 || bp.Open == bp.Close {
				continue
			}
			switch ch {
			case bp.Open:
				if m, found := d.scanBracket(side, pos{p.line, off}, bp.Open[0], bp.Close[0], 1); found {
					at, match, ok = pos{p.line, off}, m, true
					return true
				}
			case bp.Close:
				if m, found := d.scanBracket(side, pos{p.line, off}, bp.Close[0], bp.Open[0], -1); found {
					at, match, ok = pos{p.line, off}, m, true
					return true
				}
			}
		}
		return false
	}
	if !try(p.off) {
		try(p.off - 1)
	}
	return
}

// scanBracket 从 from 那个括号（self）往 dir 找配对的 other（中间同样的括号成对跳过）。
func (d *diffLayer) scanBracket(side int, from pos, self, other byte, dir int) (pos, bool) {
	lines := d.lines[side]
	depth := 0
	for l, n := from.line, 0; l >= 0 && l < len(lines) && n < bracketScan; l, n = l+dir, n+1 {
		t := clean(lines[l])
		i := len(t) - 1
		if dir > 0 {
			i = 0
		}
		if l == from.line {
			i = from.off
		}
		for ; i >= 0 && i < len(t); i += dir {
			switch t[i] {
			case self:
				depth++
			case other:
				depth--
				if depth == 0 {
					return pos{l, i}, true
				}
			}
		}
	}
	return pos{}, false
}

// mutating 是改字的编辑命令（Style.ReadOnly 时 runEdit 不做）。
func mutating(cmd editor.Command) bool {
	switch cmd {
	case editor.Backspace, editor.Delete, editor.DeleteWordLeft, editor.DeleteSubwordLeft, editor.DeleteWordRight,
		editor.DeleteSubwordRight, editor.DeleteToLineStart, editor.DeleteToLineEnd, editor.CutToLineEnd, editor.DeleteLine,
		editor.Newline, editor.NewlineBelow, editor.NewlineAbove, editor.MoveLinesUp, editor.MoveLinesDown,
		editor.DuplicateLinesUp, editor.DuplicateLinesDown, editor.JoinLines, editor.Transpose, editor.Tab, editor.Indent,
		editor.Outdent, editor.Backtab, editor.ToggleComment, editor.ToggleBlockComment, editor.TrimTrailingWhitespace,
		editor.Undo, editor.Redo, editor.DuplicateSelection, editor.SortLines, editor.SortLinesCaseInsensitive,
		editor.ReverseLines, editor.UniqueLines, editor.Uppercase, editor.Lowercase, editor.TitleCase, editor.SnakeCase,
		editor.KebabCase, editor.CamelCase, editor.PascalCase, editor.RevertHunk:
		return true
	}
	return false
}
