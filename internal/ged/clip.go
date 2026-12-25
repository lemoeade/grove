package ged

import (
	"regexp"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 复制、剪切和粘贴。没选字时拿的是光标所在的整行，贴回来放在光标那一行上面。贴几行代码时整块挪到那里的缩进，块里面的
// 层次不变：贴好了再接着做（later），不合意按一次 ⌘Z 只撤掉挪的缩进。

// picked 是有没有选中的字（几个光标里有一个选了就算）。
func (d *editLayer) picked() bool {
	return !d.sel.empty() || slices.ContainsFunc(d.extra, func(c selection) bool { return !c.empty() })
}

// copied 是现在复制拿到的：选中的字按位置一行一个（没选字的光标不算）；一处都没选时是光标所在的几行。没有可拿的 ok 为 false。
func (d *Diff) copied(s *Style) (c text.Copied, ok bool) {
	all, _ := sortSels(d.snapSel(), len(d.extra))
	if d.picked() {
		var parts []string
		for _, x := range all {
			if x.empty() {
				continue
			}
			if parts = append(parts, d.textOf(x)); len(parts) == 1 {
				if a, _ := x.span(); a.line < len(d.lines[x.side]) {
					c.Indent = indentOf(d.lines[x.side][a.line])
				}
			}
		}
		c.Text = strings.Join(parts, "\n")
		if c.Own = len(parts) == 1; !c.Own {
			c.Indent = ""
		}
		return c, c.Text != ""
	}
	if _, ok := d.caret(s); !ok {
		return c, false
	}
	var out strings.Builder
	last := -1
	for _, x := range all {
		l := d.clampPos(x.b).line
		if l == last {
			continue
		}
		t := strings.TrimSuffix(d.lines[1][l], "\r")
		if last < 0 {
			c.Indent = indentOf(t)
		}
		out.WriteString(t)
		out.WriteByte('\n')
		last = l
	}
	c.Text, c.Lines, c.Own = out.String(), true, true
	return c, true
}

// cut 剪掉选中的字；一处都没选时剪掉光标所在的几行。
func (d *Diff) cut(g geom, s *Style) bool {
	c, ok := d.copied(s)
	if !ok {
		return false
	}
	if s.Copy != nil {
		s.Copy(c)
	}
	switch {
	case !c.Lines:
		d.eachCursor(s, func(int) { d.typeText(s, "", editOther) })
	case len(d.extra) == 0:
		d.deleteLines(s)
	default:
		d.eachBlock(text.DeleteLine, g, s)
	}
	return true
}

// paste 在每个光标上贴 c。几个光标、贴的正好几行时一个光标一行，不然每个光标处都贴整段。
func (d *Diff) paste(s *Style, c text.Copied) {
	c.Text = textenc.LF(c.Text)
	parts := strings.Split(strings.TrimSuffix(c.Text, "\n"), "\n")
	n := len(d.extra) + 1
	d.turn, d.helps = 0, d.helps[:0]
	all, _ := d.cursors()
	held := "" // 同一行上右边那几个光标的整行，由最左边那个一起放到这一行上面
	d.eachCursor(s, func(i int) {
		d.turn = i
		one := c
		if n > 1 && len(parts) == n {
			one = text.Copied{Text: parts[i], Lines: c.Lines}
			if c.Lines {
				one.Text += "\n"
			}
		}
		if one.Text += held; one.Lines && i > 0 && all[i].empty() {
			switch _, end := all[i-1].span(); {
			case end.line != all[i].b.line:
			case all[i-1].empty():
				held = one.Text
				return
			default: // 这一行的行头选在上一个里，要换掉的：没有“这一行上面”，贴在光标那里
				one.Lines, one.Text = false, strings.TrimSuffix(one.Text, "\n")
			}
		}
		held = ""
		d.pasteAt(s, one)
	})
	d.helpOut(s, n)
}

// pasteAt 在现在这个光标上贴 c，记下贴好以后要不要挪缩进。
func (d *Diff) pasteAt(s *Style, c text.Copied) {
	a, b := d.sel.span()
	a, b = d.clampPos(a), d.clampPos(b)
	above := c.Lines && a == b
	if c.Lines && !above && b.off > 0 { // 整行换掉行里的几个字：不多出一个换行，行中间的也不带着缩进
		if c.Text = strings.TrimSuffix(c.Text, "\n"); a.off > 0 {
			c.Text = strings.TrimLeft(c.Text, " \t")
		}
	}
	n := strings.Count(c.Text, "\n")
	var to landing
	c.Lines = above
	align := s.PasteIndent && n > 0 && d.lang != nil && !d.inLiteral(a) // 认不出语言的多半不是代码，照原样
	if align {
		to = d.landing(s, a, b, c)
	}
	if above {
		d.replace(s, pos{a.line, 0}, pos{a.line, 0}, c.Text, editOther)
		p := d.clampPos(pos{a.line + n, a.off})
		d.sel = selection{side: 1, a: p, b: p}
	} else {
		d.typeText(s, c.Text, editOther)
	}
	if align {
		d.later(func() { d.alignPasted(s, c, to, d.sel.b.line-n) })
	}
}

// landing 是一段字贴下去的那个地方，贴之前看好。
type landing struct {
	head  string   // 贴的地方左边的字
	want  string   // 头一行该有的缩进；stay 时不管
	fits  []string // 头一行已经是这样的缩进就不挪
	stay  bool     // 头一行贴在哪就在哪
	last  string   // 贴的字以换行结尾时，后面剩下的那半行该有的缩进
	fixes bool     // 剩下的那半行少了缩进，要补上 last
}

// landing 看从 a 到 b 换成 c 时那里的缩进：光标前面只有空白的按那截空白，前面有字的按那一行的缩进；在行头贴整行的和
// 下面那一行对齐（下面是右括号的比它深一级），本来就合适的不动；空行的行头不知道该多深，贴什么样就什么样。
func (d *diffLayer) landing(s *Style, a, b pos, c text.Copied) landing {
	line, end := d.lines[1][a.line], d.lines[1][b.line]
	ind := indentOf(line)
	if c.Lines { // 整行放在这一行上面
		a.off, b.off = 0, 0
	}
	l := landing{head: line[:a.off]}
	if b.off > 0 && isSpace(end[:b.off]) && !isSpace(end[b.off:]) {
		l.last, l.fixes = indentOf(end), true
	}
	switch {
	case !isSpace(l.head):
		l.want = ind
	case a.off > 0:
		if l.want = l.head; l.fixes && a == b && strings.HasSuffix(c.Text, "\n") {
			l.want = ind // 停在缩进中间
		}
	case isSpace(line):
		l.want, l.stay = ind, ind == "" || a != b
	case a != b:
		l.want, l.stay = ind, b.line == len(d.lines[1])-1 && b.off == len(end) && a.line == 0 // 全换掉的不动
	case strings.HasSuffix(c.Text, "\n"):
		fresh := d.freshIndent(s, a.line)
		if l.want = ind; d.closesFirst(line) {
			l.want = fresh
		}
		l.fits = []string{ind, fresh}
	default:
		l.stay = true
	}
	return l
}

// alignPasted 把贴在第 l0 行开始的 c 整块挪到 to 那里的缩进，用 Tab 还是空格也跟着这个文件。空行不动。
func (d *Diff) alignPasted(s *Style, c text.Copied, to landing, l0 int) {
	parts := strings.Split(c.Text, "\n")
	n := len(parts) - 1
	conv := d.indentLike(s, parts)
	level := c.Indent // 头一行原来的缩进
	if !c.Own {
		level = d.levelOf(s, parts)
	}
	tab := s.tabSize()
	own, base, want := conv(indentOf(parts[0])), conv(level), to.want
	if to.stay || own == base && slices.Contains(to.fits, own) {
		want = own
	}
	first := base
	low := -1 // 最浅的那行几列：会挪到行头左边去的话，整块按它算
	for _, t := range parts[1:] {
		if !isSpace(t) {
			if w := conv(indentOf(t)); low < 0 || columns(w, tab) < low {
				low = columns(w, tab)
				if low < columns(first, tab)-columns(want, tab) {
					base = w
				}
			}
		}
	}
	shift := func(w string) string {
		if rest, ok := strings.CutPrefix(w, base); ok {
			return want + rest
		}
		return d.indentCols(s, max(0, columns(w, tab)-columns(base, tab)+columns(want, tab)))
	}
	lines := d.lines[1][l0 : l0+n+1]
	out := slices.Clone(lines)
	from, till := -1, -1
	for k, t := range parts {
		var ind string
		switch {
		case isSpace(lines[k]) || k == n && c.Lines:
			continue
		case k == 0:
			if !isSpace(to.head) || isSpace(t) {
				continue
			}
			ind = shift(first)
		case !isSpace(t):
			ind = shift(conv(indentOf(t)))
		case k == n && to.fixes:
			ind = to.last
		default:
			continue
		}
		if have := indentOf(lines[k]); have != ind {
			out[k] = ind + lines[k][len(have):]
			if from < 0 {
				from = k
			}
			till = k
		}
	}
	if from < 0 {
		return
	}
	d.rewriteLines(s, l0+from, l0+till, out[from:till+1], make([]int, till+1-from))
}

// inLiteral 是 p 在跨行的字符串里：里面的空白是内容，贴什么就是什么。YAML 的多行字符串靠缩进，Markdown 没有字符串，都不算。
func (d *diffLayer) inLiteral(p pos) bool {
	if d.lang.Tokenizer == nil || d.lang.Name == "YAML" || d.lang.Name == "Markdown" {
		return false
	}
	_, st := d.lang.Tokenizer.Tokenize(clean(d.lines[1][p.line][:p.off]), d.stateAt(1, p.line), nil)
	toks, _ := d.lang.Tokenizer.Tokenize("x", st, nil)
	return len(toks) > 0 && toks[0].Kind == text.TokenString
}

// indentLike 是把贴来的一行的缩进换成这个文件用的那种（Tab 或空格），本来就是那种的不动。Markdown 里贴的可能是
// 别的语言的代码，不换。
func (d *diffLayer) indentLike(s *Style, parts []string) func(string) string {
	same := func(w string) string { return w }
	if d.lang.Name == "Markdown" {
		return same
	}
	tabs, spaces := false, false
	for _, t := range parts {
		tabs = tabs || strings.HasPrefix(t, "\t")
		spaces = spaces || strings.HasPrefix(t, "  ")
	}
	switch u := d.indentUnit(s); {
	case u != "\t" && tabs:
		return func(w string) string {
			n := len(w) - len(strings.TrimLeft(w, "\t"))
			return strings.Repeat(u, n) + w[n:]
		}
	case u == "\t" && spaces && !tabs:
		k := pastedUnit(parts, s.tabSize())
		return func(w string) string { return strings.Repeat("\t", len(w)/k) + w[len(w)/k*k:] }
	}
	return same
}

// indentCols 是占 n 列的缩进，用这个文件用的那种。
func (d *diffLayer) indentCols(s *Style, n int) string {
	if d.indentUnit(s) != "\t" {
		return strings.Repeat(" ", n)
	}
	return strings.Repeat("\t", n/s.tabSize()) + strings.Repeat(" ", n%s.tabSize())
}

// pastedUnit 是贴来的字用空格缩进时一级几格：看得出来（有两种深浅）按它自己的，不然是 def。
func pastedUnit(parts []string, def int) int {
	low, high := 0, 0
	for _, t := range parts[min(1, len(parts)-1):] { // 头一行可能少了缩进，不算
		if n := len(indentOf(t)); !isSpace(t) {
			if n > 1 && (low == 0 || n < low) {
				low = n
			}
			high = max(high, n)
		}
	}
	if low < high {
		def, _ = text.IndentIn(nil, len(parts)-1, func(i int) string { return parts[i+1] })
	}
	if low > 0 {
		def = min(def, low)
	}
	return max(1, def)
}

// goesOn 是这样开头的行接着上一行写，比上一行深。
var goesOn = regexp.MustCompile(`^(\.\w|\?\.|\? |: |&&|\|\||->)`)

// levelOf 猜从别处贴来的头一行原来缩进多少：它自己带着缩进就是那么多；没带（从行中间开始选的），看下面最浅的那行，
// 那行比它深一级的话再浅一级。
func (d *diffLayer) levelOf(s *Style, parts []string) string {
	head := parts[0]
	if ind := indentOf(head); ind != "" && !isSpace(head) {
		return ind
	}
	next, low, tab := "", "", s.tabSize()
	for _, t := range parts[1:] {
		if isSpace(t) {
			continue
		}
		if next == "" {
			next, low = t, indentOf(t)
		} else if ind := indentOf(t); columns(ind, tab) < columns(low, tab) {
			low = ind
		}
	}
	if low == "" || isSpace(head) || indentOf(next) != low {
		return low
	}
	col, open := d.unclosed(head, tab)
	if !open && !d.opensIndent(head) && !goesOn.MatchString(next[len(low):]) {
		return low
	}
	if up, ok := strings.CutSuffix(low, "\t"); ok {
		return up
	}
	def := len(d.indentUnit(s))
	if def == 1 {
		def = tab
	}
	u := pastedUnit(parts, def)
	if n := len(low) - col; open && n >= 0 && n%u == 0 { // 和括号里头一个字对齐的
		return low[:n]
	}
	return low[:max(0, len(low)-u)]
}

// unclosed 是 t 里最后一个没关上的左括号后面是第几列，没有 ok 为 false。
func (d *diffLayer) unclosed(t string, tab int) (col int, ok bool) {
	var open []int
	for i := range len(t) {
		for _, p := range d.brackets() {
			switch t[i : i+1] {
			case p.Open:
				open = append(open, i+1)
			case p.Close:
				open = open[:max(0, len(open)-1)]
			}
		}
	}
	if len(open) == 0 {
		return 0, false
	}
	return columns(t[:open[len(open)-1]], tab), true
}
