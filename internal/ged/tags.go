package ged

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// 标签：打完 <div> 补上 </div>，在 <div>|</div> 中间回车分成三行。不建语法树：从 > 往前找它的 <，中间正好是一个开始标签才算；
// JSX 写在代码里，和小于号、泛型分不清的一律当不是。

// TagKind 是一个文件里的标签怎么写。
type TagKind uint8

const (
	NoTags   TagKind = iota
	HTMLTags         // HTML、Vue、Svelte、ERB：<br> 这样的没有结束标签
	XMLTags          // 每个都要关
	JSXTags          // 写在 JavaScript / TypeScript 里
)

// TagsIn 是 path 里的标签怎么写。.ts 里没有标签：<T>x 是类型断言。
func TagsIn(l *editor.Language, path string) TagKind {
	if l == nil {
		return NoTags
	}
	switch l.Name {
	case "HTML", "Svelte", "ERB":
		return HTMLTags
	case "XML":
		return XMLTags
	case "JavaScript":
		return JSXTags
	case "TypeScript":
		if strings.EqualFold(filepath.Ext(path), ".tsx") {
			return JSXTags
		}
	}
	return NoTags
}

const (
	tagLines  = 100   // 一个开始标签最多写几行
	tagBytes  = 8192  // 往前最多看几个字节（压成一行的文件）
	tagStarts = 64    // 最多试几个 <
	tagScope  = 10000 // 数开了几个、关了几个时上下各看几行
)

// voidTags 是 HTML 里没有结束标签的。
var voidTags = strings.Fields("area base br col embed hr img input link meta param source track wbr")

func tagByte(c byte) bool {
	return c >= 0x80 || c == '_' || c == '$' || c == '-' || c == ':' || c == '.' || '0' <= c && c <= '9' || tagFirst(c)
}

func tagFirst(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// tagName 是 t 开头的标签名字；开头不是字母时是空的。
func tagName(t string) string {
	if t == "" || !tagFirst(t[0]) {
		return ""
	}
	i := 1
	for i < len(t) && tagByte(t[i]) {
		i++
	}
	return t[:i]
}

// tagScan 从开始标签的名字后面往后走到它的 >，一行一行地给。jsx 是只认 JSX 里属性的写法。
type tagScan struct {
	jsx   bool
	quote byte
	depth int  // 在几层 {} 里
	last  byte // 引号和 {} 外面上一个不是空白的字
	bad   bool // 不是标签
}

// line 走一行，到了 > 返回它后面的位置；没到是 -1。
func (g *tagScan) line(t string) int {
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case g.quote != 0:
			if c == g.quote {
				g.quote = 0
			}
		case g.depth > 0:
			switch c {
			case '"', '\'', '`':
				g.quote = c
			case '{':
				g.depth++
			case '}':
				g.depth--
			}
		case c == '>':
			return i + 1
		case c == '"' || c == '\'' || c == '{':
			if g.jsx && c != '{' && g.last != '=' {
				g.bad = true
				return -1
			}
			if g.last = c; c == '{' {
				g.depth = 1
			} else {
				g.quote = c
			}
		case c == '<':
			k := -1
			if strings.HasPrefix(t[i:], "<%") { // ERB 写在属性里的
				k = strings.Index(t[i:], "%>")
			}
			if k < 0 {
				g.bad = true
				return -1
			}
			i, g.last = i+k+1, '%'
		case c == ' ' || c == '\t':
		default:
			if g.jsx && (g.last == '=' || !tagByte(c) && c != '=' && c != '/') {
				g.bad = true
				return -1
			}
			g.last = c
		}
	}
	return -1
}

// tagBefore 是正好在 p 结束（前一个字是它的 >）的开始标签：名字（JSX 的 <> 是空的）和它从哪开始。结束标签、<br>、<a/>
// 和注释、字符串里的都不算。
func (d *diffLayer) tagBefore(s *Style, p pos) (name string, from pos, ok bool) {
	lines := d.lines[1]
	t := lines[p.line][:p.off]
	if s.Tags == NoTags || !strings.HasSuffix(t, ">") || strings.HasSuffix(t, "/>") || strings.HasSuffix(t, "=>") {
		return "", p, false
	}
	if k := d.tokenAt(p); k == editor.TokenComment || k == editor.TokenString {
		return "", p, false
	}
	if s.Tags == JSXTags && strings.HasSuffix(t, "<>") {
		return "", pos{p.line, p.off - 2}, true
	}
	left := tagBytes
	for line, n := p.line, 0; line >= max(0, p.line-tagLines) && left > 0; line-- {
		t := lines[line]
		if line == p.line {
			t = t[:p.off]
		}
		low := max(0, len(t)-left)
		left -= len(t) - low
		for i := len(t); n < tagStarts; n++ {
			if i = strings.LastIndexByte(t[low:i], '<'); i < 0 {
				break
			}
			i += low
			if name := tagName(t[i+1:]); name != "" && d.startsTag(s, pos{line, i}, p, name) {
				void := s.Tags != XMLTags && slices.Contains(voidTags, name) || s.Tags == HTMLTags && slices.Contains(voidTags, strings.ToLower(name)) && name == strings.ToUpper(name)
				return name, pos{line, i}, !void
			}
		}
	}
	return "", p, false
}

// startsTag 是从 from 的 < 到 to 正好是一个开始标签 name。
func (d *diffLayer) startsTag(s *Style, from, to pos, name string) bool {
	lines := d.lines[1]
	jsx := s.Tags == JSXTags
	g := tagScan{jsx: jsx}
	for line, off := from.line, from.off+1+len(name); line <= to.line; line, off = line+1, 0 {
		if end := g.line(lines[line][off:]); g.bad {
			return false
		} else if end >= 0 {
			if line != to.line || off+end != to.off || g.last == '/' {
				return false
			}
			break
		}
	}
	if !jsx {
		k := d.tokenAt(pos{from.line, from.off + 2})
		return d.lang.Tokenizer == nil || k == editor.TokenTag
	}
	// <T extends X>(…) 和 Array<T> 是泛型
	if rest := strings.TrimLeft(lines[from.line][from.off+1+len(name):], " \t"); strings.HasPrefix(rest, "extends ") {
		return false
	}
	before := lines[from.line][:from.off]
	if before == "" || !tagByte(before[len(before)-1]) && !strings.HasSuffix(before, ")") && !strings.HasSuffix(before, "]") {
		return true
	}
	i := strings.LastIndexByte(before, '>') // 紧跟在字后面：<p>写着的字<b>
	return i > 0 && before[i-1] != '=' && !strings.ContainsAny(before[i+1:], "=;(){}<")
}

// closesTag 是 t 以 name 的结束标签开头。
func closesTag(t, name string) bool {
	t, ok := strings.CutPrefix(t, "</"+name)
	return ok && strings.HasPrefix(strings.TrimLeft(t, " \t"), ">")
}

// openTag 是文件里 name 开了的比关了的多（刚打的这个还没关）。一次按键里只数一遍：几千个光标打的多半是同一个标签。
func (d *Diff) openTag(s *Style, name string, line int) bool {
	if v, ok := d.opened[name]; ok {
		return v
	}
	lines := d.lines[1]
	lines = lines[max(0, line-tagScope):min(len(lines), line+tagScope)]
	n := 0
	for i, t := range lines {
		if name == "" {
			n += strings.Count(t, "<>") - strings.Count(t, "</>")
			continue
		}
		for at := 0; ; {
			k := strings.IndexByte(t[at:], '<')
			if k < 0 {
				break
			}
			at += k + 1
			if rest, ok := strings.CutPrefix(t[at:], "/"); ok {
				if tagName(rest) == name {
					n--
				}
			} else if tagName(rest) == name && !closesSelf(lines[i:min(len(lines), i+tagLines)], at+len(name)) {
				n++
			}
		}
	}
	if d.opened == nil {
		d.opened = map[string]bool{}
	}
	d.opened[name] = n > 0
	return n > 0
}

// closesSelf 是名字到 lines[0][off] 为止的那个开始标签写成了 <a …/>。
func closesSelf(lines []string, off int) bool {
	var g tagScan
	for _, t := range lines {
		if end := g.line(t[off:]); g.bad {
			return false
		} else if end >= 0 {
			return g.last == '/'
		}
		off = 0
	}
	return false
}

// closeTag 在刚打了 typed 以后看是不是打完了一个开始标签，是就接着补上结束标签，光标留在中间。几个光标都打完了再看：
// 从下往上打的时候，上面那行的标签还没写完，下面的看着就像它的属性。
func (d *Diff) closeTag(s *Style, typed string) {
	if !s.CloseTags || s.Tags == NoTags || !strings.HasSuffix(typed, ">") {
		return
	}
	d.later(func() {
		c := d.sel.b
		if name, _, ok := d.tagBefore(s, c); ok && !closesTag(d.lines[1][c.line][c.off:], name) && d.openTag(s, name, c.line) {
			d.put(s, c, "", "</"+name+">")
		}
	})
}

// put 把光标到 to 换成 left 和 right，光标停在中间。
func (d *Diff) put(s *Style, to pos, left, right string) {
	c := d.sel.b
	d.replace(s, c, to, left+right, editOther)
	p := pos{c.line, c.off + len(left)}
	d.sel = selection{side: 1, a: p, b: p}
}
