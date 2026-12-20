// Package mdprep 在 Markdown 交给 mygo 解析之前先整理一遍源码，处理 mygo 不认、README 里又常见的几种写法：
//
//   - 文件开头的 front matter（--- YAML --- 或 +++ TOML +++）：mygo 会把它读成一条分隔线加一个 setext 标题。
//   - GitHub 的 emoji 短代码（:tada:）：换成 emoji 字符（internal/emoji），代码里的不换。
//   - 跨了几个块的 HTML 容器：<details> … </details>、<div align="center"> … </div>、<p align>、<center>。
//     开标签和闭标签之间隔着空行写 Markdown 时，CommonMark 把开、闭标签各读成一个 HTML 块，中间的照常是 Markdown，
//     容器的效果（折叠、居中）就没了。
//
// 做法是把这样的一段换成一个围栏代码块，信息串写成 "grove-region N 口令"，第 N 段的内容另外记在 Regions 里；
// 预览按信息串认出它，自己画（front matter 画成一张键值卡，容器里的 Markdown 用嵌套的视图画）。
// 只换掉开头、结尾那一行，行数不变：源码的第 k 行在整理后还是第 k 行，大纲跳转、同步滚动按行对得上。
package mdprep

import (
	"crypto/rand"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/emoji"
	"github.com/lemoeade/grove/internal/textenc"
)

// Lang 是整理出来的围栏代码块的语言。
const Lang = "grove-region"

// Kind 是一段的种类。
type Kind uint8

const (
	FrontMatter Kind = iota // 文件开头的 front matter
	Container               // 跨块的 HTML 容器
)

// KV 是 front matter 里的一项。
type KV struct{ Key, Value string }

// Region 是换成围栏代码块的一段。
type Region struct {
	Kind Kind
	// Line 是这一段在源码里从第几行开始（从 0 数），Lines 是一共几行（含开头、结尾那两行）
	Line, Lines int
	// Code 是围栏代码块里的内容（mygo 的 CodeBlockView.Code()，换行都是 \n）
	Code string

	// front matter：Format 是 "yaml" 或 "toml"，Meta 是读出来的顶层键值（读不出来时为空，照原文显示）
	Format string
	Meta   []KV

	// 容器：Tag 是标签名（小写），Open 是从开标签起的那个 HTML 块（可能带着 <summary>），Body 是中间的 Markdown。
	// Before 是同一个 HTML 块里写在开标签前面的几行（<hr>、一行图片），画在容器上面；多半没有
	Tag    string
	Before string
	Open   string
	Body   string

	first, last string // 换成围栏的那两行原来写的：见 Restore
}

// Opener 是容器的开标签那个 HTML 块里写的。
type Opener struct {
	Align   string // "center"、"right"、"left" 或者没写
	Summary string // <details> 的 <summary> 里的字
	Open    bool   // <details open>
	HTML    string // 去掉开标签和 <summary> 剩下的
}

var (
	reOpenTag = regexp.MustCompile(`(?is)^\s*<[a-z]+[^>]*>`)
	reAlign   = regexp.MustCompile(`(?i)[^\w-]align\s*=\s*["']?(center|middle|right|left)`)
	reOpen    = regexp.MustCompile(`(?i)\sopen(?:[\s=/>]|$)`) // open 这个属性：open-x、opened 不是
	reQuoted  = regexp.MustCompile(`"[^"]*"|'[^']*'`)         // 属性的值：里面的 open 是字
	reSummary = regexp.MustCompile(`(?is)<summary[^>]*>(.*?)</summary>`)
	reTag     = regexp.MustCompile(`<[^>]*>`)
)

// Opener 读容器的开标签。
func (r *Region) Opener() Opener {
	tag := reOpenTag.FindString(r.Open)
	rest := r.Open[len(tag):]
	var o Opener
	if m := reAlign.FindStringSubmatch(tag); m != nil {
		o.Align = strings.ToLower(m[1])
	}
	if r.Tag == "center" || o.Align == "middle" {
		o.Align = "center"
	}
	if r.Tag == "details" {
		o.Open = reOpen.MatchString(reQuoted.ReplaceAllString(tag, `""`))
		if m := reSummary.FindStringSubmatchIndex(rest); m != nil {
			text := html.UnescapeString(reTag.ReplaceAllString(rest[m[2]:m[3]], ""))
			o.Summary = strings.Join(strings.Fields(text), " ")
			rest = rest[:m[0]] + rest[m[1]:]
		}
	}
	o.HTML = strings.TrimSpace(rest)
	return o
}

// Doc 是整理过的源码。
type Doc struct {
	Src     string // 交给 mygo 的源码
	Regions []Region
	// Defs 是源码里的链接引用定义（[名字]: 地址 …），按名字（parser.NormalizeLabel）放：见 WithDefs
	Defs map[string]string
	// Footnotes 是有脚注定义（[^x]: …）：分块画时脚注编号和跳转会断，有它就不分块
	Footnotes bool

	raw string // 整理之前的源码
	// token 是随机的口令，写在每个换出来的围栏后面：正文里自己写的 ```grove-region 0（引用块、列表里的，反斜杠转义的）
	// 冒充不了真的。没有 Region 时为空
	token string
}

// Region 返回围栏代码块 info / code 对应的那一段；不是整理出来的返回 nil。
func (d *Doc) Region(info, code string) *Region {
	if r := d.named(info); r != nil && r.Code == textenc.LF(code) {
		return r
	}
	return nil
}

// named 是信息串 info 说的那一段，没有是 nil。
func (d *Doc) named(info string) *Region {
	f := strings.Fields(info)
	if d == nil || len(f) != 3 || f[0] != Lang || f[2] != d.token {
		return nil
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 || n >= len(d.Regions) {
		return nil
	}
	return &d.Regions[n]
}

// Restore 把 Src 或其中的一截（整段整段的）换回源码里写的，复制时用：围栏换回原来的两行。整份的就是原来的源码。
func (d *Doc) Restore(src string) string {
	if d == nil || len(d.Regions) == 0 && src != d.Src {
		return src
	}
	if src == d.Src {
		return d.raw
	}
	s := scanner{lines: strings.SplitAfter(src, "\n")}
	for i, ln := range s.lines {
		_, info := fenceLine(ln)
		if r := d.named(info); r != nil && i+r.Lines <= len(s.lines) {
			s.replace(i, r.first)
			s.replace(i+r.Lines-1, r.last)
		}
	}
	return strings.Join(s.lines, "")
}

// reLabelBreak 是链接名字里的换行，连着下一行的缩进和引用块的 >。
var reLabelBreak = regexp.MustCompile(`\r?\n[ \t>]*`)

// WithDefs 给 Src 里的一截 s 接上它用到的链接引用定义：大文件的一段、容器的正文、表格的单元格都单独解析，
// 看不到写在别处（多半是文末）的定义。只接用到的：几百个版本的更新日志有几百条，每段都接全部就是几十 MB。
func (d *Doc) WithDefs(s string) string {
	if d == nil || len(d.Defs) == 0 {
		return s
	}
	var b strings.Builder
	added := map[string]bool{}
	open := -1 // 名字从哪起：离得最近的 [ 后面
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			open = i + 1
		case ']':
			if open < 0 {
				continue
			}
			name := parser.NormalizeLabel(reLabelBreak.ReplaceAllString(s[open:i], " "))
			if def := d.Defs[name]; def != "" && !added[name] {
				added[name] = true
				b.WriteString(def + "\n")
			}
			open = -1
		}
	}
	if b.Len() == 0 {
		return s
	}
	return s + closeFence(s) + "\n\n" + b.String()
}

// closeFence 是接定义之前要补上的那行围栏：s 停在没闭的围栏代码块里时（文末正在写的那块），接上去的定义会成了代码。
// 补的和开头那串一样，代码块的内容不变；不在围栏里是空的。
func closeFence(s string) string {
	fence := "" // 先按行粗看（不管列表、引用）：多半一眼就知道不在围栏里
	for ln := range strings.SplitSeq(s, "\n") {
		mark, info := fenceLine(ln)
		switch {
		case mark == "":
		case fence == "":
			if mark[0] == '~' || !strings.Contains(info, "`") {
				fence = mark
			}
		case strings.HasPrefix(mark, fence) && strings.TrimSpace(info) == "":
			fence = ""
		}
	}
	if fence == "" {
		return ""
	}
	doc := parser.New(parser.Default) // 粗看说在：再问解析器，列表项、引用里没闭的围栏到它们完了就完了
	doc.Set(s)
	last := -1
	for i := range doc.Children(0) {
		last = i
	}
	if last < 0 {
		return ""
	}
	b := doc.Block(last)
	if b.Kind != parser.CodeBlock || !b.Fenced || !b.Open {
		return ""
	}
	first, _, _ := strings.Cut(s[b.Start:], "\n")
	mark, _ := fenceLine(first)
	if mark != "" && !strings.HasSuffix(s, "\n") {
		mark = "\n" + mark
	}
	return mark
}

// Next 整理 src；d 是改之前那份的结果，第一次是 nil。口令沿用 d 的（src 里有它才换）：没动过的围栏行一个字不变，
// 预览才认得出那些块还是原来的。没有要整理的地方时 Src 就是 src。
func (d *Doc) Next(src string) *Doc {
	s := scanner{lines: strings.SplitAfter(src, "\n"), one: parser.New(parser.Default)}
	next := &Doc{Src: src, raw: src}
	start := 0
	if r, ok := frontMatter(s.lines); ok {
		next.Regions = append(next.Regions, r)
		start = r.Lines
	}
	s.scan(start)
	next.Regions = append(next.Regions, s.containers(start)...)
	next.Defs, next.Footnotes = s.defs(next.Regions)
	if len(next.Regions) > 0 {
		next.token = rand.Text()
		if d != nil && d.token != "" && !strings.Contains(src, d.token) {
			next.token = d.token
		}
		for i := range next.Regions {
			r := &next.Regions[i]
			fence := fenceFor(r.Code)
			r.first = s.replace(r.Line, fence+Lang+" "+strconv.Itoa(i)+" "+next.token)
			r.last = s.replace(r.Line+r.Lines-1, fence)
		}
		next.Src = strings.Join(s.lines, "")
	}
	next.Src = emoji.Replace(next.Src) // 围栏里的不换：容器里的 Markdown 另外整理时再换
	return next
}

// containerTags 是认的跨块容器。
var containerTags = [...]string{"details", "div", "center", "p", "section", "article", "figure", "blockquote"}

// scanner 一趟走完源码，找跨块的容器、链接引用定义和脚注。每种标签记着到当前行为止开、闭标签的差（depth），在自己那个
// HTML 块里没配平的开标签等在 pending 里；差降到它前面的 base 时就定了它。开标签再多也不各自往后找闭标签。
type scanner struct {
	lines   []string // 带着换行
	openers []*opener
	closed  int // 上一个围栏代码块、跨行的注释后面那一行
	depth   [len(containerTags)]int
	pending [len(containerTags)][]*opener // base 越往后越大
	notes   []note
	one     *parser.Document // definition、blockStart 用：单独解析一行、几行
}

// opener 是一个开标签。
type opener struct {
	tag       int // containerTags 里的第几个
	line, end int // 在哪一行，它所在的 HTML 块到哪一行为止（不含）
	base      int // 这一行之前的 depth
	last      int // 配上的闭标签在哪一行，0 是没有
	from      int // 它所在的 HTML 块不会早于这一行（scanner.closed）
}

// note 是第 line 行的链接引用定义；def 为空的是脚注。
type note struct {
	line      int
	name, def string
}

func (s *scanner) scan(i int) {
	fence := "" // 在围栏代码块里：开头那一串 ` 或 ~
	comment := false
	raw := false                            // 在 <pre>、<script> 这样的块里
	s.closed = i                            // 前面的 front matter 换成了围栏
	blank, list, code := true, false, false // 上一行是空行（或开头）；前面有还可能没完的列表项；这一行是缩进代码块里的
	for ; i < len(s.lines); i++ {
		ln := strings.TrimRight(s.lines[i], "\r\n")
		empty := strings.TrimSpace(ln) == ""
		// 缩进 4 格以上的行是缩进代码块里的：上一行是空行，或者也是这样的行（接在段落下面的是续行）。列表项里的内容本来
		// 就缩进着，分不清，不算；空行后面缩进不到 2 格、又不是列表项的行出了列表
		switch {
		case empty, fence != "", comment, raw:
			code = false
		case !list && (blank || code) && indented(ln):
			code = true
		case listMark(ln):
			code, list = false, true
		default:
			code, list = false, list && !(blank && shallow(ln))
		}
		blank = empty
		mark, info := fenceLine(ln)
		after, isComment := strings.CutPrefix(unindent(ln), "<!--")
		opens := mark != "" && (mark[0] == '~' || !strings.Contains(info, "`")) // 围栏的开头
		multi := isComment && !strings.Contains(after, "-->")                   // 跨行注释的开头
		switch {
		case fence != "":
			if strings.HasPrefix(mark, fence) && strings.TrimSpace(info) == "" {
				fence, s.closed = "", i+1
			}
		case comment:
			comment, s.closed = !strings.Contains(ln, "-->"), i+1
		case raw:
			raw, s.closed = !rawClose(ln), i+1
		case (opens || multi) && s.inHTML(i): // 不是围栏、注释块：closed 不能记它，它下面紧跟着的容器也还在这个块里
			i = s.htmlBlock(i) - 1
		case opens:
			fence = mark
		case isComment:
			comment = multi
		case rawOpen(ln) && s.blockStart(i, s.closed) == i: // <img> 下面紧跟着的 <pre> 还在那个块里，到空行就完了
			raw, s.closed = !rawClose(ln), i+1
		case openTag(s.lines[i]) >= 0:
			i = s.htmlBlock(i) - 1
		default:
			if name, def := s.definition(i); def != "" {
				s.notes = append(s.notes, note{i, name, def})
			} else if t := strings.TrimLeft(ln, " "); strings.HasPrefix(t, "[^") && strings.Contains(t, "]:") {
				s.notes = append(s.notes, note{line: i})
			}
			if !code { // 缩进代码块里的标签是代码：数了它，单写着闭标签的一行就成了容器的结尾，换成围栏
				s.count(i)
			}
		}
	}
}

// inHTML 是第 i 行写在上面顶格起的 HTML 块里：<h1>、<img>、没配上的 </div> 这样的行下面没隔空行。CommonMark 的这种块
// 到空行为止，里面的 ``` 和 <!-- 不另起一块。缩进着起的块可能是列表项里的，接不到顶格的行上，不算。
func (s *scanner) inHTML(i int) bool {
	at := s.blockStart(i, s.closed)
	return at != i && strings.HasPrefix(s.lines[at], "<")
}

// htmlBlock 看从第 i 行起的 HTML 块（到空行为止），返回它后面那一行。里面每个开标签行都可能是一段的开头：外层没配上时
// 里层自己配。
func (s *scanner) htmlBlock(i int) int {
	var opens []*opener
	for ; i < len(s.lines) && strings.TrimSpace(s.lines[i]) != ""; i++ {
		if t := openTag(s.lines[i]); t >= 0 {
			opens = append(opens, &opener{tag: t, line: i, base: s.depth[t], from: s.closed})
		}
		s.count(i)
	}
	opens = slices.DeleteFunc(opens, func(o *opener) bool { return s.depth[o.tag] <= o.base }) // 块里就配平了
	for _, o := range opens {
		o.end = i
	}
	s.openers = append(s.openers, opens...)
	slices.SortStableFunc(opens, func(a, b *opener) int { return a.base - b.base })
	for _, o := range opens {
		s.pending[o.tag] = append(s.pending[o.tag], o)
	}
	return i
}

// count 数第 i 行里的开、闭标签，定下差降到了 base 的开标签：正好等于、这一行又只写着闭标签的才算配上。
func (s *scanner) count(i int) {
	var delta [len(containerTags)]int
	for rest := s.lines[i]; ; {
		_, after, ok := strings.Cut(rest, "<")
		if !ok {
			break
		}
		name, closing := strings.CutPrefix(after, "/")
		switch t, end := tagAt(name); {
		case t < 0:
		case !closing:
			delta[t]++
		case end == '>':
			delta[t]--
		}
		rest = after
	}
	for t, n := range delta {
		s.depth[t] += n
		if n >= 0 {
			continue
		}
		alone := strings.EqualFold(strings.TrimSpace(s.lines[i]), "</"+containerTags[t]+">")
		p := s.pending[t]
		for len(p) > 0 && p[len(p)-1].base >= s.depth[t] {
			if o := p[len(p)-1]; alone && o.base == s.depth[t] {
				o.last = i
			}
			p = p[:len(p)-1]
		}
		s.pending[t] = p
	}
}

// containers 从前往后取配上了的，从第 next 行看起；取了的那一段里面的不再看，那一段另外整理。
func (s *scanner) containers(next int) []Region {
	var rs []Region
	for _, o := range s.openers {
		if o.last == 0 || o.line < next {
			continue
		}
		start := s.blockStart(o.line, max(o.from, next))
		rs = append(rs, Region{
			Kind:   Container,
			Line:   start,
			Lines:  o.last - start + 1,
			Code:   textenc.LF(strings.Join(s.lines[start+1:o.last], "")),
			Tag:    containerTags[o.tag],
			Before: strings.Join(s.lines[start:o.line], ""),
			Open:   strings.Join(s.lines[o.line:o.end], ""),
			Body:   strings.Join(s.lines[o.end:o.last], ""),
		})
		next = o.last + 1
	}
	return rs
}

// blockStart 是第 i 行的开标签所在的 HTML 块从哪一行起，不早于 from。<hr>、配平了的 <p>… 下面紧跟着的 <div> 还在上面那个块里：
// 围栏写在 HTML 块中间不算数，得从块的第一行起换。
func (s *scanner) blockStart(i, from int) int {
	at := i
	for at > from && strings.TrimSpace(s.lines[at-1]) != "" {
		at--
	}
	if at == i {
		return i
	}
	src := strings.Join(s.lines[at:i+1], "")
	s.one.Set(src)
	last := s.one.Block(s.one.Len() - 1)
	if last.Kind != parser.HTMLBlock {
		return i
	}
	return at + strings.Count(src[:last.Start], "\n")
}

// defs 是 rs 外面的链接引用定义，以及外面有没有脚注。
func (s *scanner) defs(rs []Region) (defs map[string]string, footnotes bool) {
	defs = map[string]string{}
	for _, n := range s.notes {
		for len(rs) > 0 && rs[0].Line+rs[0].Lines <= n.line {
			rs = rs[1:]
		}
		switch {
		case len(rs) > 0 && rs[0].Line <= n.line:
		case n.def == "":
			footnotes = true
		case defs[n.name] == "": // 写了几遍的算头一条
			defs[n.name] = n.def
		}
	}
	return defs, footnotes
}

// replace 把第 i 行换成 text，换行照旧；返回原来的（不带换行）。
func (s *scanner) replace(i int, text string) string {
	ln := s.lines[i]
	old := strings.TrimRight(ln, "\r\n")
	s.lines[i] = text + ln[len(old):]
	return old
}

// FrontMatterLines 是 src 开头的 front matter 占几行（连同两头的分隔线），没有为 0。预览把这几行画成一张卡片；大纲也
// 跳过它们：照 Markdown 认的话，结尾的 --- 把上面的键值变成一个 setext 标题，里面的 # 注释是一级标题。
func FrontMatterLines(src string) int {
	var lines []string
	for ln := range strings.Lines(src) {
		if lines = append(lines, ln); len(lines) == 400 { // frontMatter 只看这么多行
			break
		}
	}
	if len(lines) == 0 {
		return 0
	}
	r, ok := frontMatter(lines)
	if !ok {
		return 0
	}
	return r.Lines
}

// frontMatter 认第一行起的 front matter。
func frontMatter(lines []string) (Region, bool) {
	open := strings.TrimRight(lines[0], " \t\r\n")
	if open != "---" && open != "+++" {
		return Region{}, false
	}
	for i := 1; i < min(len(lines), 400); i++ {
		ln := strings.TrimRight(lines[i], " \t\r\n")
		if ln != open && (open != "---" || ln != "...") {
			continue
		}
		raw := strings.Join(lines[1:i], "")
		r := Region{Kind: FrontMatter, Lines: i + 1, Code: textenc.LF(raw)}
		if open == "+++" {
			r.Format, r.Meta = "toml", tomlMeta(raw)
			return r, i > 1
		}
		r.Format, r.Meta = "yaml", yamlMeta(raw)
		return r, r.Meta != nil // 读不出一个键：多半是分隔线加 setext 标题
	}
	return Region{}, false
}

// yamlMeta 读 YAML 的顶层键值：key: value；值是缩进的列表（- a）时用逗号连起来；块标量（| 和 >）和嵌套的映射
// 照原样拼成一行。读不出一个键时返回 nil。
func yamlMeta(raw string) []KV {
	var kv []KV
	for ln := range strings.Lines(raw) {
		ln = strings.TrimRight(ln, " \t\r\n")
		item := strings.TrimSpace(ln)
		if item == "" || item == "-" && len(kv) > 0 || strings.HasPrefix(item, "#") {
			continue
		}
		if strings.ContainsAny(ln[:1], " \t-") { // 接着上一个键
			if len(kv) == 0 {
				return nil
			}
			last := &kv[len(kv)-1]
			sep := " "
			if s, ok := strings.CutPrefix(item, "- "); ok {
				item, sep = unquote(strings.TrimSpace(s)), ", "
			}
			switch last.Value {
			case "", "|", ">", "|-", ">-":
				last.Value = item
			default:
				last.Value += sep + item
			}
			continue
		}
		k, v, ok := strings.Cut(ln, ":")
		if !ok || strings.ContainsAny(k, " \t") && !strings.HasPrefix(k, `"`) {
			return nil
		}
		kv = append(kv, KV{unquote(strings.TrimSpace(k)), metaValue(v)})
	}
	return kv
}

// tomlMeta 读 TOML 的键值：key = value；[表] 下的键写成 表.key。
func tomlMeta(raw string) []KV {
	var kv []KV
	table := ""
	for ln := range strings.Lines(raw) {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			table = strings.Trim(ln, "[] ") + "."
			continue
		}
		if k, v, ok := strings.Cut(ln, "="); ok {
			kv = append(kv, KV{unquote(table + strings.TrimSpace(k)), metaValue(v)})
		}
	}
	return kv
}

// metaValue 是写着的值：[a, b] 去掉方括号，引号去掉。
func metaValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) < 2 || v[0] != '[' || v[len(v)-1] != ']' {
		return unquote(v)
	}
	parts := strings.Split(v[1:len(v)-1], ",")
	for i, p := range parts {
		parts[i] = unquote(strings.TrimSpace(p))
	}
	return strings.Join(parts, ", ")
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// indented 是 ln 缩进了 4 格以上（3 格以内接着一个 tab 也是）。
func indented(ln string) bool {
	s := strings.TrimLeft(ln, " ")
	return len(ln)-len(s) > 3 || strings.HasPrefix(s, "\t")
}

// shallow 是不空的 ln 缩进不到 2 格：接不到上面隔了空行的列表项里。
func shallow(ln string) bool {
	return ln[0] != '\t' && (ln[0] != ' ' || len(ln) > 1 && ln[1] != ' ' && ln[1] != '\t')
}

// listMark 是 ln 以列表项的记号开头：-、*、+，或者 1. 1) 这样的，后面是空白或行尾。
func listMark(ln string) bool {
	s := strings.TrimLeft(ln, " \t")
	n := 0
	for n < len(s) && n < 9 && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	switch {
	case n == len(s):
		return false
	case n > 0 && (s[n] == '.' || s[n] == ')'), n == 0 && strings.IndexByte("-*+", s[0]) >= 0:
		n++
	default:
		return false
	}
	return n == len(s) || s[n] == ' ' || s[n] == '\t'
}

// unindent 去掉行首最多 3 个空格；缩进更多的不是块的开头，返回空的。
func unindent(ln string) string {
	s := strings.TrimLeft(ln, " ")
	if len(ln)-len(s) > 3 {
		return ""
	}
	return s
}

// fenceLine 认围栏代码块的开头、结尾：3 个以上的 ` 或 ~，和后面的信息串；不是时返回空的。
func fenceLine(ln string) (mark, info string) {
	s := unindent(ln)
	if !strings.HasPrefix(s, "```") && !strings.HasPrefix(s, "~~~") {
		return "", ""
	}
	info = strings.TrimLeft(s, s[:1])
	return s[:len(s)-len(info)], info
}

// fenceFor 是包得住 code 的围栏：比里面最长的一串 ` 还长一个，至少 3 个。
func fenceFor(code string) string {
	longest, run := 0, 0
	for i := range len(code) {
		if code[i] != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return strings.Repeat("`", max(3, longest+1))
}

// definition 认第 i 行起的链接引用定义（[名字]: 地址，地址可以写在下一行；不是脚注 [^x]:），给出名字和写成一行的定义；
// 不是时都是空的。[注意]: 后面跟着一句话的不是，接到别处就成了多出来的一段字。
func (s *scanner) definition(i int) (name, def string) {
	def = strings.TrimSpace(unindent(s.lines[i]))
	if !strings.HasPrefix(def, "[") {
		return "", ""
	}
	name, dest, ok := strings.Cut(def[1:], "]:")
	if ok && dest == "" && i+1 < len(s.lines) {
		def += " " + strings.TrimSpace(s.lines[i+1])
	}
	if s.one.Set(def); !ok || s.one.Len() > 1 { // 定义不留下块
		return "", ""
	}
	return parser.NormalizeLabel(name), def
}

// rawTags 起头的 HTML 块（CommonMark 的第 1 种）到写着其中一个闭标签的那行为止，空行不断开它：里面的 <div>、</div>、
// ``` 都是它的字，不是容器、围栏。
var rawTags = [...]string{"pre", "script", "style", "textarea"}

// rawOpen 认第 0 列起的 <pre、<script、<style、<textarea（后面是空白、> 或行尾）。缩进着的可能是列表项里的，到列表项
// 完了就完了，不算。
func rawOpen(ln string) bool {
	rest, ok := strings.CutPrefix(ln, "<")
	for _, t := range rawTags {
		if ok && len(rest) >= len(t) && strings.EqualFold(rest[:len(t)], t) &&
			(len(rest) == len(t) || strings.IndexByte(" \t>", rest[len(t)]) >= 0) {
			return true
		}
	}
	return false
}

// rawClose 是这一行写着 rawTags 里哪个的闭标签（不必和开头的是同一种）。
func rawClose(ln string) bool {
	for rest := ln; ; {
		_, after, ok := strings.Cut(rest, "</")
		if !ok {
			return false
		}
		for _, t := range rawTags {
			if len(after) > len(t) && strings.EqualFold(after[:len(t)], t) && after[len(t)] == '>' {
				return true
			}
		}
		rest = after
	}
}

// openTag 认第 0 列起的容器开标签，返回它是 containerTags 里的第几个；不是返回 -1。
func openTag(ln string) int {
	if !strings.HasPrefix(ln, "<") {
		return -1
	}
	t, _ := tagAt(ln[1:])
	return t
}

// tagAt 认 s 开头的容器标签名，返回它是 containerTags 里的第几个和后面那个字符（空白或 >）；不是返回 -1。
func tagAt(s string) (tag int, end byte) {
	k := strings.IndexAny(s[:min(len(s), len("blockquote")+1)], "> \t\r\n")
	if k < 0 {
		return -1, 0
	}
	return slices.IndexFunc(containerTags[:], func(t string) bool { return strings.EqualFold(s[:k], t) }), s[k]
}
