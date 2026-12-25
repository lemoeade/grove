package ged

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// 回车时接着写：注释里的 // 和 *，Markdown 里的列表记号和引用。换行还是换行，记号是接着补的一步（helps.go），按一次 ⌘Z
// 就只剩换行。空的一行上再回车是写完了：去掉记号，不换行。

// goOn 接着写着换行；不在注释、列表里时什么也不做，返回 false。below 是 ⌘↩：总要多一行，空的也接着写。
func (d *Diff) goOn(s *Style, below bool) bool {
	switch {
	case d.lang == nil:
		return false
	case d.lang.Name == "Markdown":
		return d.goOnList(s, below)
	}
	return d.goOnLine(s, below) || d.goOnBlock(s)
}

// breakWith 换行，新的一行缩进 ind，再记下接着补 mark：光标后面的空白换成它。
func (d *Diff) breakWith(s *Style, ind, mark string) {
	d.typeText(s, "\n"+ind, editOther)
	d.later(func() { d.put(s, d.pastBlanks(d.sel.b), mark, "") })
}

// pastBlanks 是 p 后面的空白之后。
func (d *diffLayer) pastBlanks(p pos) pos {
	return pos{p.line, p.off + len(indentOf(d.lines[1][p.line][p.off:]))}
}

// ---------------------------------------------------------------- 行注释

// directive 是 //go:build 这样给工具看的：一行就是一行。
var directive = regexp.MustCompile(`^[a-z0-9]+:[a-z0-9]`)

// lineMark 是 t（去掉了缩进）开头的行注释记号和它后面的空白；不是行注释、不该接着写时 mark 是空的。
func lineMark(l *editor.Language, t string, line int) (mark, space string) {
	mark = l.LineComment
	if mark == "" || !strings.HasPrefix(t, mark) {
		return "", ""
	}
	rest := t[len(mark):]
	last := mark[len(mark)-1:]
	switch n := len(rest) - len(strings.TrimLeft(rest, last)); {
	case n == 1: // ///、##、---
		mark += last
	case n > 1: // 一整行的 //////：下一行写普通的
		return mark, " "
	case strings.HasPrefix(rest, "!"):
		if line == 0 && mark == "#" { // #!/bin/sh
			return "", ""
		}
		if mark == "//" { // Rust 的 //!
			mark += "!"
		}
	case directive.MatchString(rest):
		return "", ""
	}
	rest = t[len(mark):]
	if isSpace(rest) {
		return mark, " "
	}
	return mark, indentOf(rest)
}

// commentFrom 是第 line 行里到 off 为止的那段注释从哪起；off 不在注释里时是 -1。
func (d *diffLayer) commentFrom(p pos) int {
	if d.tokenAt(p) != editor.TokenComment {
		return -1
	}
	from, end := -1, 0
	for _, t := range d.toks { // tokenAt 刚切好的，一个挨一个
		if t.Kind != editor.TokenComment {
			from = -1
		} else if from < 0 {
			from = end
		}
		if end = t.End; p.off <= end {
			break
		}
	}
	return from
}

// lineCont 是在第 line 行里回车，新的一行开头写什么（缩进和记号）；这一行里没有行注释时 mark 是空的。from 是注释从哪起，
// 前面有字的是写在代码后面的。
func (d *diffLayer) lineCont(line int) (ind, mark string, from int) {
	t := d.lines[1][line]
	ind = indentOf(t)
	from = len(ind)
	if d.lang.LineComment == "" || !strings.Contains(t, d.lang.LineComment) {
		return ind, "", from
	}
	if !strings.HasPrefix(t[from:], d.lang.LineComment) {
		if from = d.commentFrom(pos{line, len(t)}); from < 0 {
			return ind, "", from
		}
	} else if d.tokenAt(pos{line, from + len(d.lang.LineComment)}) != editor.TokenComment {
		return ind, "", from // 多行字符串里的
	}
	m, sp := lineMark(d.lang, t[from:], line)
	if m == "" {
		return ind, "", from
	}
	return ind, m + sp, from
}

func (d *Diff) goOnLine(s *Style, below bool) bool {
	a, b := d.sel.span()
	lines := d.lines[1]
	t := lines[a.line]
	ind, mark, from := d.lineCont(a.line)
	if mark == "" || a.off < from+len(strings.TrimRight(mark, " \t")) {
		return false
	}
	if from > len(ind) && isSpace(lines[b.line][b.off:]) { // 写在代码后面的，光标在最后：接下来是代码
		return false
	}
	if a == b && !below && a.off >= len(ind)+len(mark) && t == ind+mark && a.line > 0 {
		// 上一行接着写就是这样的：是回车补上的，不要了。自己打的 // 空行是分段，接着写
		prevInd, prev, _ := d.lineCont(a.line - 1)
		next := ""
		if a.line+1 < len(lines) {
			_, next, _ = d.lineCont(a.line + 1)
		}
		if prevInd == ind && prev == mark && next == "" {
			d.endWith(s, pos{a.line, len(ind)}, "")
			return true
		}
	}
	d.breakWith(s, ind, mark)
	return true
}

// endWith 把 p 到行尾换成 t，光标停在最后。
func (d *Diff) endWith(s *Style, p pos, t string) {
	d.sel = selection{side: 1, a: p, b: p}
	d.put(s, pos{p.line, len(d.lines[1][p.line])}, t, "")
}

// ---------------------------------------------------------------- 块注释

// goOnBlock 在 /* … */ 里换行：开头那一行后面接 " * "，还没写 */ 的补上；* 开头的行接着写 *。空的 * 行也接着写：
// 分段用的，注释到 */ 才完。Go 的 /* 里不写 *（gofmt 的包注释就是这样），只认 /**。
func (d *Diff) goOnBlock(s *Style) bool {
	if d.lang.BlockComment[0] != "/*" {
		return false
	}
	a, b := d.sel.span()
	lines := d.lines[1]
	ind := indentOf(lines[a.line])
	before, after := lines[a.line][:a.off], strings.TrimLeft(lines[b.line][b.off:], " \t")
	if len(before) <= len(ind) || d.tokenAt(a) != editor.TokenComment {
		return false
	}
	body := before[len(ind):]
	closes := strings.HasPrefix(after, "*/")
	if star, ok := strings.CutPrefix(body, "*"); ok && !strings.Contains(body, "*/") {
		if closes { // */ 自己占一行
			d.sel.a, d.sel.b = a, d.pastBlanks(b)
			d.typeText(s, "\n"+ind, editOther)
			return true
		}
		sp := " "
		if t := lines[a.line][len(ind)+1:]; !isSpace(t) {
			sp = indentOf(t)
		}
		if star != "" && star[0] != ' ' && star[0] != '\t' { // *foo* 不像是排着写的 *
			return false
		}
		d.breakWith(s, ind, "*"+sp)
		return true
	}
	if !strings.HasPrefix(body, "/*") || strings.Contains(body[2:], "*/") || d.lang.Name == "Go" && !strings.HasPrefix(body, "/**") {
		return false
	}
	if closes {
		d.breakBlock(s, ind, "")
		return true
	}
	if !d.closedBlock(b) {
		d.breakBlock(s, ind, " */")
		return true
	}
	if !strings.HasPrefix(body, "/**") && b.line+1 < len(lines) && !strings.Contains(after, "*/") {
		if next := strings.TrimLeft(lines[b.line+1], " \t"); !strings.HasPrefix(next, "*") { // 不写 * 的
			return false
		}
	}
	d.breakWith(s, ind, " * ")
	return true
}

// breakBlock 在 /* 那一行里换行，光标后面的字接在 * 后面，*/ 自己占一行：end 是补上的，空的是已经在光标后面了。
func (d *Diff) breakBlock(s *Style, ind, end string) {
	d.typeText(s, "\n"+ind, editOther)
	d.later(func() {
		p := d.pastBlanks(d.sel.b)
		if end == "" {
			d.put(s, p, " * ", "\n"+ind+" ")
			return
		}
		t := d.lines[1][p.line]
		d.put(s, pos{p.line, len(t)}, " * ", t[p.off:]+"\n"+ind+end)
	})
}

// closedBlock 是 p 所在的块注释后面有它的 */：先碰上另一个 /* 就是没有。
func (d *diffLayer) closedBlock(p pos) bool {
	lines := d.lines[1]
	for i, off := p.line, p.off; i < min(len(lines), p.line+bracketScan); i, off = i+1, 0 {
		t := lines[i][off:]
		end, open := strings.Index(t, "*/"), strings.Index(t, "/*")
		if end >= 0 || open >= 0 {
			return end >= 0 && (open < 0 || end < open)
		}
	}
	return false
}

// blockIndent 是光标停在写了几行的块注释的 */ 后面时，下一行该有的缩进：开头那一行的，不是 " */" 的。
func (d *diffLayer) blockIndent(p pos) (ind string, ok bool) {
	lines := d.lines[1]
	t := lines[p.line][:p.off]
	if d.lang == nil || d.lang.BlockComment[0] != "/*" || !strings.HasSuffix(t, "*/") || strings.Contains(t, "/*") || d.tokenAt(p) != editor.TokenComment {
		return "", false
	}
	for i := p.line - 1; i >= max(0, p.line-bracketScan); i-- {
		if strings.Contains(lines[i], "/*") {
			return indentOf(lines[i]), true
		}
	}
	return "", false
}

// ---------------------------------------------------------------- Markdown 的列表和引用

// item 是 Markdown 一行开头的引用记号和列表记号。
type item struct {
	lead  string // 引用前面的缩进
	quote string // 引用记号，一层写成 "> "
	ind   string // 引用里面、列表记号前面的缩进
	mark  string // - * + 1. 1)，不是列表的一项时是空的
	space string // 记号后面的空白
	box   string // 任务的 "[ ] "
	in    int    // 引用记号后面从哪起
	body  int    // 正文从哪起
}

var (
	quoteMark = regexp.MustCompile(`^[ \t]*(?:>[ ]?)+`)
	listMark  = regexp.MustCompile(`^([ \t]*)([-*+]|\d{1,9}[.)])([ \t]+)(\[[ xX]\][ \t]+)?`)
	ruleLine  = regexp.MustCompile(`^[ \t]*(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,})$`) // 分隔线，不是列表
)

func itemOf(t string) (it item) {
	if q := quoteMark.FindString(t); q != "" {
		it.lead = indentOf(t)
		it.quote = strings.Repeat("> ", strings.Count(q, ">"))
		it.in, it.body = len(q), len(q)
	}
	t = t[it.body:]
	m := listMark.FindStringSubmatch(t)
	if m == nil || ruleLine.MatchString(t) {
		return it
	}
	it.ind, it.mark, it.space = m[1], m[2], m[3]
	if len(it.space) > 4 || len(m[0]) == len(t) && m[4] == "" { // 后面缩进得多的是代码，不是记号的一部分
		it.space = " "
	}
	if m[4] != "" {
		it.box = "[ ] "
	}
	it.body += len(m[0])
	return it
}

// num 是记号里的序号；不是数字的 ok 为 false。
func (it item) num() (n int, ok bool) {
	n, err := strconv.Atoi(strings.TrimRight(it.mark, ".)"))
	return n, err == nil && it.mark != ""
}

// goOnList 在 Markdown 的列表、引用里换行。
func (d *Diff) goOnList(s *Style, below bool) bool {
	a, b := d.sel.span()
	lines := d.lines[1]
	t := lines[a.line]
	it := itemOf(t)
	if it.mark == "" && it.quote == "" || a.off < it.body || d.stateAt(1, a.line) != 0 { // 代码块里的不是列表
		return false
	}
	if a == b && !below && isSpace(t[it.body:]) && d.endItem(s, a.line, it) {
		return true
	}
	mark := it.quote + it.ind
	if it.mark != "" {
		mark += d.nextMark(a.line, it) + it.space + it.box
	}
	ind := indentOf(it.lead + mark)
	d.breakWith(s, ind, (it.lead + mark)[len(ind):])
	return true
}

// nextMark 是接在第 line 行那一项 it 后面的一项的记号：序号加一，前面几项写的都是同一个序号时照着写。
func (d *diffLayer) nextMark(line int, it item) string {
	n, ok := it.num()
	if !ok {
		return it.mark
	}
	if up, _, ok := d.itemAbove(line, it, false); ok {
		if m, ok := up.num(); ok && m == n {
			return it.mark
		}
	}
	return strconv.Itoa(n+1) + it.mark[len(it.mark)-1:]
}

// itemAbove 是第 line 行上面离得最近的同一级的一项，outer 是要包着它的那一项。
func (d *diffLayer) itemAbove(line int, it item, outer bool) (up item, at int, ok bool) {
	for i := line - 1; i >= max(0, line-bracketScan); i-- {
		t := d.lines[1][i]
		if isSpace(t) {
			continue
		}
		up := itemOf(t)
		if up.quote != it.quote {
			return up, i, false
		}
		in := len(up.ind)
		if up.mark == "" {
			in = len(indentOf(t[up.body:]))
		}
		switch {
		case in > len(it.ind):
		case up.mark == "" && in == 0 && i+1 < line && isSpace(d.lines[1][i+1]): // 空行上面顶格的一段：列表在它后面才开始
			return up, i, false
		case up.mark == "":
		case in == len(it.ind):
			if !outer {
				return up, i, true
			}
		default:
			return up, i, outer
		}
	}
	return up, 0, false
}

// endItem 在空的一项、空的一行引用上回车：去掉记号；嵌在另一项里的回到外面那一级。返回 false 是这一行还要接着写。
func (d *Diff) endItem(s *Style, line int, it item) bool {
	t := d.lines[1][line]
	if it.mark == "" {
		// 只有上一行接着写就是这样的才去掉：自己打的一行 > 是引用里的空行
		if line == 0 || t != it.lead+it.quote {
			return false
		}
		if up := itemOf(d.lines[1][line-1]); up.quote != it.quote || up.lead != it.lead {
			return false
		}
		if line+1 < len(d.lines[1]) && itemOf(d.lines[1][line+1]).quote != "" {
			return false
		}
		d.endWith(s, pos{line, 0}, "")
		return true
	}
	mark := ""
	if up, at, ok := d.itemAbove(line, it, true); ok {
		mark = up.ind + d.nextMark(at, up) + up.space + up.box
	}
	d.endWith(s, pos{line, it.in}, mark)
	return true
}
