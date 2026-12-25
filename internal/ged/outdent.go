package ged

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// 打完 else、end、case 这样的词，这一行退到它该在的那一档。只动回车给的缩进：自己挪过的行不管。

// dedent 是刚退过缩进的一行：光标停在 at，原来的缩进是 was。
type dedent struct {
	at  pos
	was string
}

// 各语言里打完哪些字要退。括号由 alignCloser 管；有 DecreaseIndent 的语言（Shell、Ruby、Lua、HTML……）按它。
var (
	labelEnd  = regexp.MustCompile(`^\s*(case\b.*|default\s*)(:|->)$`)
	labelLine = regexp.MustCompile(`^\s*(case\b.*|default\s*):\s*(//.*)?$`)
	label     = regexp.MustCompile(`^\s*(case\b[^:]*|default\s*)(:|->)`)
	switches  = regexp.MustCompile(`\b(switch|select)\b`)
	pyEnd     = regexp.MustCompile(`^\s*(else|finally|except|(?:elif|except|case)\s.*)\s*:$`)
)

// pyAbove 是 Python 里这个词接在哪些词那一行的下面。
var pyAbove = map[string][]string{
	"elif":    {"if", "elif"},
	"else":    {"if", "elif", "for", "while", "except"},
	"except":  {"try", "except"},
	"finally": {"try", "except", "else"},
	"case":    {"case"},
}

// longer 是前半截就是另一个词的：打到 "elsei" 还不知道是不是 elseif，不急着退回去。
var longer = []string{"elif", "elsif", "elseif"}

// labels 是这种语言用 case 1: 分支，first 是头一个 case 就和 switch 那一行对齐。
func labels(l *editor.Language) (first, ok bool) {
	if l == nil {
		return false, false
	}
	switch l.Name {
	case "Go", "Swift":
		return true, true
	case "C", "C++", "C#", "Java", "JavaScript", "TypeScript", "PHP", "Dart":
		return false, true
	}
	return false, false
}

// outdents 是 t（一行里光标前的字）正好打完了要退的词。
func outdents(l *editor.Language, t string) bool {
	if _, ok := labels(l); ok {
		return labelEnd.MatchString(t)
	}
	if l.Name == "Python" {
		return pyEnd.MatchString(t)
	}
	return l.DecreaseIndent != nil && l.DecreaseIndent.MatchString(t)
}

// outdent 在刚打了 typed 以后看这一行要不要退，要退的记下接着做（later）。
func (d *Diff) outdent(s *Style, typed string) {
	c := d.sel.b
	t := d.lines[1][c.line]
	if d.lang == nil || c.off > 200 || strings.Trim(t[c.off:], " \t)]}") != "" || len(typed) > c.off {
		return
	}
	now, was := t[:c.off], t[:c.off-len(typed)]
	hit, had := outdents(d.lang, now), outdents(d.lang, was)
	ind := indentOf(t)
	switch {
	case hit && !had:
		if k := d.tokenAt(c); k == editor.TokenString || k == editor.TokenComment || ind != d.freshIndent(s, c.line) {
			return
		}
		if want, ok := d.outdentTo(s, c.line, now); ok && want != ind {
			d.later(func() {
				d.reindent(s, want)
				d.dedents = append(d.dedents, dedent{d.sel.b, ind})
			})
		}
	case had && !hit && d.lang.DecreaseIndent != nil: // end 接着打成了 endpoint
		word := strings.TrimSpace(now)
		for _, w := range longer {
			if strings.HasPrefix(w, word) {
				return
			}
		}
		for _, x := range d.dedents {
			if x.at == (pos{c.line, len(was)}) {
				d.later(func() { d.reindent(s, x.was) })
			}
		}
	}
}

// freshIndent 是在上一行（跳过空行）末尾回车，第 line 行会有的缩进。
func (d *diffLayer) freshIndent(s *Style, line int) string {
	lines := d.lines[1]
	for line--; line >= 0; line-- {
		if t := lines[line]; !isSpace(t) {
			if d.opensIndent(t) {
				return indentOf(t) + d.indentUnit(s)
			}
			return indentOf(t)
		}
	}
	return ""
}

// outdentTo 是第 line 行打完了 now 该有的缩进；看不出来 ok 为 false。
func (d *diffLayer) outdentTo(s *Style, line int, now string) (ind string, ok bool) {
	lines := d.lines[1]
	if first, ok := labels(d.lang); ok {
		return d.labelIndent(line, first)
	}
	word := strings.TrimSpace(now)
	var above []string // 只认这些词开头的行；nil 是哪一行都行
	switch {
	case d.lang.Name == "Python":
		word = firstWord(word)
		above = pyAbove[word]
	case word == "esac":
		above = []string{"case"}
	}
	// 往上一档一档地走：每次到头一个缩进更浅的行
	lim := columns(indentOf(lines[line]), s.tabSize())
	for i, n := line-1, 0; i >= 0 && n < bracketScan; i, n = i-1, n+1 {
		if isSpace(lines[i]) {
			continue
		}
		in := indentOf(lines[i])
		col := columns(in, s.tabSize())
		if col >= lim {
			continue
		}
		lim = col
		w := firstWord(lines[i][len(in):])
		if above == nil || hasWord(above, w) {
			return in, true
		}
		if word == "case" && w == "match" { // 头一个 case：回车给的就对
			return "", false
		}
	}
	return "", false
}

// labelIndent 是 switch 里第 line 行的 case 该有的缩进：和同一个 switch 里头一个 case 对齐；自己就是头一个时，
// first 的语言和 switch 那一行对齐，别的不动（两种写法都有）。
func (d *diffLayer) labelIndent(line int, first bool) (string, bool) {
	lines := d.lines[1]
	open, ok := d.opener(pos{line, 0})
	if !ok || lines[open.line][open.off] != '{' {
		return "", false
	}
	head := open.line
	if t := lines[head][:open.off]; isSpace(t) && head > 0 { // { 自己占一行
		head--
	}
	if !switches.MatchString(lines[head]) {
		return "", false
	}
	if first {
		return indentOf(lines[head]), true
	}
	for i := open.line + 1; i < line; i++ {
		if label.MatchString(lines[i]) {
			return indentOf(lines[i]), true
		}
	}
	return "", false
}

// firstWord 是 t 开头的那个词（字母）；async for 这样的看后面那个。
func firstWord(t string) string {
	t = strings.TrimPrefix(t, "async ")
	return t[:len(t)-len(strings.TrimLeft(t, "abcdefghijklmnopqrstuvwxyz"))]
}

func hasWord(ws []string, w string) bool {
	for _, x := range ws {
		if x == w {
			return true
		}
	}
	return false
}

// reindent 把光标那一行的缩进换成 want，光标跟着那个字。
func (d *Diff) reindent(s *Style, want string) {
	c := d.sel.b
	have := indentOf(d.lines[1][c.line])
	if want == have {
		return
	}
	d.replace(s, pos{c.line, 0}, pos{c.line, len(have)}, want, editOther)
	p := pos{c.line, c.off - len(have) + len(want)}
	d.sel = selection{side: 1, a: p, b: p}
}

// columns 是 t 占几列（Tab 按 tab 格对齐）。
func columns(t string, tab int) int {
	col := 0
	for _, r := range t {
		if r == '\t' {
			col += tab - col%tab
		} else {
			col++
		}
	}
	return col
}
