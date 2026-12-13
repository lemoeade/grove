// Package mdprep 在 Markdown 交给 mygo 解析之前先整理一遍源码，处理 mygo 不认、README 里又常见的几种写法：
//
//   - 文件开头的 front matter（--- YAML --- 或 +++ TOML +++）：mygo 会把它读成一条分隔线加一个 setext 标题。
//   - GitHub 的 emoji 短代码（:tada:）：换成 emoji 字符（internal/emoji），代码里的不换。
//   - 跨了几个块的 HTML 容器：<details> … </details>、<div align="center"> … </div>、<p align>、<center>。
//     开标签和闭标签之间隔着空行写 Markdown 时，CommonMark 把开、闭标签各读成一个 HTML 块，中间的照常是 Markdown，
//     容器的效果（折叠、居中）就没了。
//
// 做法是把这样的一段换成一个围栏代码块，信息串写成 "grove-region N"，第 N 段的内容另外记在 Regions 里；
// 预览按信息串认出它，自己画（front matter 画成一张键值卡，容器里的 Markdown 用嵌套的视图画）。
// 只换掉开头、结尾那一行，行数不变：源码的第 k 行在整理后还是第 k 行，大纲跳转、同步滚动按行对得上。
package mdprep

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"html"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/emoji"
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
	// Code 是围栏代码块里的内容（mygo 的 CodeBlockView.Code()）：拿它核对，正文里恰好也写了 grove-region 的代码块不认
	Code string

	// front matter：Format 是 "yaml" 或 "toml"，Raw 是两条分隔线之间的原文，Meta 是读出来的顶层键值（读不出来时为空，照原文显示）
	Format string
	Raw    string
	Meta   []KV

	// 容器：Tag 是标签名（小写），Open 是开标签所在的那个 HTML 块（可能带着 <summary>），Body 是中间的 Markdown
	Tag  string
	Open string
	Body string

	// 容器开标签块的预解析元数据（由 Prepare 在解析期算好，预览渲染直接读取、无需每帧跑正则）：
	// Align 是对齐（"center" / "right" / "left" / ""；<center> 与 align="middle" 归一为 "center"），
	// Summary 是 <details> 里 <summary> 的纯文本（去标签、解实体、压空白；没有或为空时为 ""），
	// OpenAttr 是 <details> 开标签是否带 open 属性，
	// HeadHTML 是去掉开标签（以及 <details> 的 <summary>…）并裁去首尾空白后剩余的 HTML。
	Align    string
	Summary  string
	OpenAttr bool
	HeadHTML string
	parsed   bool
}

// ParsedContainer 返回容器开标签块的预解析元数据（对齐、摘要、open 属性、开标签块剩余 HTML）。
// Prepare 产出的 Region 已在解析期填好并只读复用（零分配、并发安全）；手工构造的 Region 则按需解析。
func (r *Region) ParsedContainer() (align, summary string, open bool, headHTML string) {
	if r == nil {
		return "", "", false, ""
	}
	if r.parsed {
		return r.Align, r.Summary, r.OpenAttr, r.HeadHTML
	}
	return parseContainerOpen(r.Tag, r.Open)
}

// Doc 是整理过的源码。
type Doc struct {
	Src     string // 交给 mygo 的源码
	Regions []Region
	// Defs 是源码里的链接引用定义（[名字]: 地址 …），一行一个：分块画（每块单独解析）时接在每块后面
	Defs string
	// Footnotes 是有脚注定义（[^x]: …）：分块画时脚注编号和跳转会断，有它就不分块
	Footnotes bool

	// token 是防伪造的 8 字节随机十六进制口令：只要文档整理出了任何 Region 就无条件生成并附在围栏信息串末尾，
	// 改了再整理时沿用（Next），
	// 防止正文（含引用块、列表里嵌套的转义围栏，如 > ```grove\-region 0）冒充真正的容器或 front matter。
	token string
}

// Region 返回围栏代码块 info / code 对应的那一段；不是整理出来的返回 nil。
func (d *Doc) Region(info, code string) *Region {
	if d == nil || len(d.Regions) == 0 || d.token == "" {
		return nil
	}
	rest, ok := strings.CutPrefix(info, Lang+" ")
	if !ok {
		return nil
	}
	f := strings.Fields(rest)
	if len(f) != 2 || f[1] != d.token {
		return nil
	}
	n, err := strconv.Atoi(f[0])
	if err != nil || n < 0 || n >= len(d.Regions) || d.Regions[n].Code != normalizeLF(code) {
		return nil
	}
	return &d.Regions[n]
}

// RegionAt 同 Region，但同时校验代码块在源码里的起始行号（从 0 数）。
func (d *Doc) RegionAt(info, code string, line int) *Region {
	r := d.Region(info, code)
	if r == nil || r.Line != line {
		return nil
	}
	return r
}

// normalizeLF 把 \r\n 和单独的 \r 统一成 \n（与 CommonMark 解析器输出的 CodeBlockView.Code() 一致）。
func normalizeLF(s string) string {
	if strings.IndexByte(s, '\r') < 0 {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// newToken 生成一个不在 src 里出现的随机十六进制口令。
func newToken(src string) string {
	var b [8]byte
	for {
		_, _ = rand.Read(b[:])
		tok := hex.EncodeToString(b[:])
		if !strings.Contains(src, tok) {
			return tok
		}
	}
}

// containerTags 是认的跨块容器，closeTags 是对应的闭标签（静态表，避免循环里拼字符串）。
var (
	containerTags = [...]string{"details", "div", "center", "p", "section", "article", "figure", "blockquote"}
	closeTags     = [...]string{"</details>", "</div>", "</center>", "</p>", "</section>", "</article>", "</figure>", "</blockquote>"}
)

// Prepare 整理 src。没有要整理的地方时 Src 就是 src 本身（同一个字符串）。
func Prepare(src string) *Doc { return (*Doc)(nil).Next(src) }

// Next 整理改过的 src，沿用 d 的口令（src 里有它才换）：没动过的围栏行一个字不变，预览才认得出那些块还是原来的。
func (d *Doc) Next(src string) *Doc {
	token := ""
	if d != nil && !strings.Contains(src, d.token) {
		token = d.token
	}
	d = prepare(src, token)
	d.Src = emoji.Replace(d.Src) // 整理出来的围栏块（front matter、容器）里的不换：容器里的 Markdown 另外整理时再换
	return d
}

// nextLine 返回从 off 起这一行的结束偏移（包含 '\n'；最后一行无换行时为 len(src)）。
func nextLine(src string, off int) int {
	if j := strings.IndexByte(src[off:], '\n'); j >= 0 {
		return off + j + 1
	}
	return len(src)
}

// trimEOL 去掉行尾所有的 \r 和 \n，零分配。
func trimEOL(s string) string {
	n := len(s)
	for n > 0 && (s[n-1] == '\n' || s[n-1] == '\r') {
		n--
	}
	return s[:n]
}

// trimSpaceRight 去掉行尾空格、制表符、\r 和 \n，零分配。
func trimSpaceRight(s string) string {
	n := len(s)
	for n > 0 {
		switch s[n-1] {
		case ' ', '\t', '\r', '\n':
			n--
		default:
			return s[:n]
		}
	}
	return ""
}

// prepare 整理 src；token 不为空时围栏用它，不另生成。
func prepare(src, token string) *Doc {
	d := &Doc{Src: src}
	if !strings.Contains(src, "---") && !strings.Contains(src, "+++") && !strings.Contains(src, "<") && !strings.Contains(src, "]:") {
		return d
	}
	type replacement struct {
		start, end int
		fence      string
		regionIdx  int // ≥ 0 表示开围栏并输出 "<Lang> <idx> <token>"；< 0 表示闭围栏
	}
	var reps []replacement
	ensureToken := func() {
		if d.token == "" {
			if token == "" {
				token = newToken(src)
			}
			d.token = token
		}
	}
	startLine := 0
	off := 0
	if r, line0End, endLine, endStart, endEnd, ok := frontMatter(src); ok {
		r.Line, r.Lines = 0, endLine+1
		r.Code = normalizeLF(r.Raw)
		fence := fenceFor(r.Code)
		ensureToken()
		reps = append(reps,
			replacement{0, line0End, fence, len(d.Regions)},
			replacement{endStart, endEnd, fence, -1},
		)
		d.Regions = append(d.Regions, r)
		startLine = endLine + 1
		off = endEnd
	}

	// 一趟流式走完（不预先 strings.SplitAfter）：每种容器标签记着到这一行为止开、闭标签的差（total），
	// 没配平的开标签压在那个标签的栈上（base 是它开之前的差）；差降到某个开标签的 base 时就定了它：
	// 正好等于、这一行又只写着闭标签就是一段，否则不是。
	type cand struct {
		i, last      int
		iStart, iEnd int
		endOff       int
		lastStart    int
		lastEnd      int
		tag          string
		ok           bool
	}
	type pend struct{ c, base int }
	var cands []cand
	var total [len(containerTags)]int
	var stacks [len(containerTags)][]pend
	var deltas [len(containerTags)]int
	step := func(k, kStart, kEnd int, ln string) {
		if !tagDeltas(ln, deltas[:]) {
			return
		}
		for t, dt := range deltas {
			if dt == 0 {
				continue
			}
			total[t] += dt
			st := stacks[t]
			for dt < 0 && len(st) > 0 && st[len(st)-1].base >= total[t] {
				top := st[len(st)-1]
				st = st[:len(st)-1]
				c := &cands[top.c]
				c.last = k
				c.lastStart = kStart
				c.lastEnd = kEnd
				c.ok = top.base == total[t] && eqFoldASCII(strings.TrimSpace(ln), closeTags[t])
			}
			stacks[t] = st
		}
	}
	type note struct {
		i    int
		def  string
		foot bool
	}
	var notes []note

	var fc byte // 在围栏代码块里：围栏的字符和长度
	var fn int
	comment := false
	lineIdx := startLine
	for off < len(src) {
		lineEnd := nextLine(src, off)
		ln := trimEOL(src[off:lineEnd])
		if fc != 0 {
			if c, n, info := fenceLine(ln); c == fc && n >= fn && strings.TrimSpace(info) == "" {
				fc = 0
			}
			lineIdx++
			off = lineEnd
			continue
		}
		if comment {
			if strings.Contains(ln, "-->") {
				comment = false
			}
			lineIdx++
			off = lineEnd
			continue
		}
		if c, n, info := fenceLine(ln); c != 0 && (c == '~' || strings.IndexByte(info, '`') < 0) {
			fc, fn = c, n
			lineIdx++
			off = lineEnd
			continue
		}
		if s, ok := trimIndent3(ln); ok && strings.HasPrefix(s, "<!--") {
			comment = !strings.Contains(s[4:], "-->")
			lineIdx++
			off = lineEnd
			continue
		}
		if isDef(ln) {
			notes = append(notes, note{i: lineIdx, def: strings.TrimSpace(ln)})
		}
		if hasFootnoteDef(ln) {
			notes = append(notes, note{i: lineIdx, foot: true})
		}
		if openTagIdx(ln) < 0 {
			step(lineIdx, off, lineEnd, ln)
			lineIdx++
			off = lineEnd
			continue
		}
		// 开标签所在的 HTML 块（到空行为止）：里面每个开标签行都可能是一段的开头（外层没配上时里层自己配）
		type opener struct{ line, start, end, t, base int }
		var openBuf [4]opener
		opens := openBuf[:0]
		curLine, curOff := lineIdx, off
		for curOff < len(src) {
			curEnd := nextLine(src, curOff)
			rawLn := src[curOff:curEnd]
			if strings.TrimSpace(rawLn) == "" {
				break
			}
			lnTrim := trimEOL(rawLn)
			if t := openTagIdx(lnTrim); t >= 0 {
				opens = append(opens, opener{curLine, curOff, curEnd, t, total[t]})
			}
			step(curLine, curOff, curEnd, lnTrim)
			curLine++
			curOff = curEnd
		}
		// 记录每个标签在追加这一块前栈有多长，一块追加完再对新增（或乱序）部分稳定排序，避免循环里 slices.Insert 退化成 O(N²)。
		var touched [len(containerTags)]bool
		var oldLens [len(containerTags)]int
		for _, o := range opens {
			if total[o.t] <= o.base {
				continue // 块里就配平了
			}
			if !touched[o.t] {
				touched[o.t] = true
				oldLens[o.t] = len(stacks[o.t])
			}
			cands = append(cands, cand{
				i:      o.line,
				iStart: o.start,
				iEnd:   o.end,
				endOff: curOff,
				last:   -1,
				tag:    containerTags[o.t],
			})
			stacks[o.t] = append(stacks[o.t], pend{len(cands) - 1, o.base})
		}
		for t, ok := range touched {
			if !ok {
				continue
			}
			st := stacks[t]
			from := oldLens[t]
			// 检查新增部分是否已经单调非降（绝大多数情况都是，O(K) 直接过）
			sorted := true
			for k := max(from, 1); k < len(st); k++ {
				if st[k].base < st[k-1].base {
					sorted = false
					break
				}
			}
			if !sorted {
				startSort := from
				if from > 0 {
					for k := from; k < len(st); k++ {
						if st[k].base < st[from-1].base {
							startSort = 0
							break
						}
					}
				}
				slices.SortStableFunc(st[startSort:], func(a, b pend) int { return cmp.Compare(a.base, b.base) })
			}
		}
		lineIdx = curLine
		off = curOff
	}

	// 从前往后取配上了的，取了的那一段里面的不再看
	next := startLine
	var defs strings.Builder
	n := 0
	for _, c := range cands {
		if !c.ok || c.i < next {
			continue
		}
		for ; n < len(notes) && notes[n].i < c.i; n++ {
			if notes[n].foot {
				d.Footnotes = true
			} else {
				defs.WriteString(notes[n].def)
				defs.WriteByte('\n')
			}
		}
		for n < len(notes) && notes[n].i <= c.last {
			n++
		}
		openStr := src[c.iStart:c.endOff]
		align, summary, openAttr, headHTML := parseContainerOpen(c.tag, openStr)
		r := Region{
			Kind:     Container,
			Tag:      c.tag,
			Open:     openStr,
			Body:     src[c.endOff:c.lastStart],
			Line:     c.i,
			Lines:    c.last - c.i + 1,
			Code:     normalizeLF(src[c.iEnd:c.lastStart]),
			Align:    align,
			Summary:  summary,
			OpenAttr: openAttr,
			HeadHTML: headHTML,
			parsed:   true,
		}
		fence := fenceFor(r.Code)
		ensureToken()
		reps = append(reps,
			replacement{c.iStart, c.iEnd, fence, len(d.Regions)},
			replacement{c.lastStart, c.lastEnd, fence, -1},
		)
		d.Regions = append(d.Regions, r)
		next = c.last + 1
	}
	for ; n < len(notes); n++ {
		if notes[n].foot {
			d.Footnotes = true
		} else {
			defs.WriteString(notes[n].def)
			defs.WriteByte('\n')
		}
	}
	if len(reps) > 0 {
		var out strings.Builder
		out.Grow(len(src) + 48*len(reps))
		var numBuf [20]byte
		prev := 0
		for _, rep := range reps {
			out.WriteString(src[prev:rep.start])
			out.WriteString(rep.fence)
			if rep.regionIdx >= 0 {
				out.WriteString(Lang)
				out.WriteByte(' ')
				out.Write(strconv.AppendInt(numBuf[:0], int64(rep.regionIdx), 10))
				out.WriteByte(' ')
				out.WriteString(d.token)
			}
			orig := src[rep.start:rep.end]
			if strings.HasSuffix(orig, "\r\n") {
				out.WriteString("\r\n")
			} else if strings.HasSuffix(orig, "\n") {
				out.WriteByte('\n')
			}
			prev = rep.end
		}
		out.WriteString(src[prev:])
		d.Src = out.String()
	}
	d.Defs = defs.String()
	return d
}

// frontMatter 流式认第一行起的 front matter，返回它与首尾行字节偏移（不拆行数组）。
func frontMatter(src string) (r Region, line0End, endLine, endStart, endEnd int, ok bool) {
	if src == "" {
		return Region{}, 0, 0, 0, 0, false
	}
	line0End = nextLine(src, 0)
	first := trimSpaceRight(src[:line0End])
	var closer1, closer2 string
	format := ""
	switch first {
	case "---":
		closer1, closer2, format = "---", "...", "yaml"
	case "+++":
		closer1, format = "+++", "toml"
	default:
		return Region{}, 0, 0, 0, 0, false
	}
	off := line0End
	for i := 1; off < len(src) && i < 400; i++ {
		end := nextLine(src, off)
		ln := trimSpaceRight(src[off:end])
		if ln == closer1 || (closer2 != "" && ln == closer2) {
			if i == 1 {
				return Region{}, 0, 0, 0, 0, false // 空的：--- 紧跟 --- 不当 front matter
			}
			raw := src[line0End:off]
			r = Region{Kind: FrontMatter, Format: format, Raw: raw}
			if format == "yaml" {
				r.Meta = yamlMeta(raw)
			} else {
				r.Meta = tomlMeta(raw)
			}
			if format == "yaml" && r.Meta == nil {
				return Region{}, 0, 0, 0, 0, false // 读不出一个键：多半是分隔线加 setext 标题，不是 front matter
			}
			return r, line0End, i, off, end, true
		}
		off = end
	}
	return Region{}, 0, 0, 0, 0, false
}

// yamlMeta 读 YAML 的顶层键值：key: value；值是缩进的列表（- a）时用逗号连起来；块标量（| 和 >）和嵌套的映射
// 照原样拼成一行。读不出一个键时返回 nil。
func yamlMeta(raw string) []KV {
	var kv []KV
	for ln := range strings.Lines(raw) {
		ln = strings.TrimRight(ln, " \t\r\n")
		if ln == "" || strings.HasPrefix(strings.TrimSpace(ln), "#") {
			continue
		}
		if ln[0] == ' ' || ln[0] == '\t' || ln[0] == '-' {
			if len(kv) == 0 {
				return nil
			}
			last := &kv[len(kv)-1]
			item := strings.TrimSpace(ln)
			if s, ok := strings.CutPrefix(item, "- "); ok {
				item = unquote(strings.TrimSpace(s))
			} else if item == "-" {
				continue
			}
			if last.Value == "" || last.Value == "|" || last.Value == ">" || last.Value == "|-" || last.Value == ">-" {
				last.Value = item
			} else {
				sep := ", "
				if !strings.HasPrefix(strings.TrimSpace(ln), "- ") {
					sep = " "
				}
				last.Value += sep + item
			}
			continue
		}
		k, v, ok := strings.Cut(ln, ":")
		if !ok || strings.ContainsAny(k, " \t") && !strings.HasPrefix(k, `"`) {
			return nil
		}
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
			parts := strings.Split(v[1:len(v)-1], ",")
			for j := range parts {
				parts[j] = unquote(strings.TrimSpace(parts[j]))
			}
			v = strings.Join(parts, ", ")
		} else {
			v = unquote(v)
		}
		kv = append(kv, KV{unquote(strings.TrimSpace(k)), v})
	}
	return kv
}

// tomlMeta 读 TOML 的键值：key = value；[表] 下的键写成 表.key。
func tomlMeta(raw string) []KV {
	var kv []KV
	table := ""
	for ln := range strings.Lines(raw) {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			table = strings.Trim(ln, "[] ")
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if table != "" {
			k = table + "." + k
		}
		if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
			parts := strings.Split(v[1:len(v)-1], ",")
			for j := range parts {
				parts[j] = unquote(strings.TrimSpace(parts[j]))
			}
			v = strings.Join(parts, ", ")
		} else {
			v = unquote(v)
		}
		kv = append(kv, KV{unquote(k), v})
	}
	return kv
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// trimIndent3 去掉行首最多 3 个空格（CommonMark 块级语法允许的缩进）；缩进 4 格以上返回 ok=false。
func trimIndent3(ln string) (string, bool) {
	i := 0
	for i < len(ln) && i < 4 && ln[i] == ' ' {
		i++
	}
	if i > 3 {
		return "", false
	}
	return ln[i:], true
}

// fenceLine 认围栏代码块的开头、结尾：最多 3 个空格的缩进，再 3 个以上 ` 或 ~。返回字符、个数和后面的信息串。
func fenceLine(ln string) (byte, int, string) {
	s := ln
	for k := 0; k < 3 && strings.HasPrefix(s, " "); k++ {
		s = s[1:]
	}
	if len(s) < 3 || s[0] != '`' && s[0] != '~' {
		return 0, 0, ""
	}
	c := s[0]
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	return c, n, s[n:]
}

// fenceFor 是包得住 code 的围栏：比里面最长的一串 ` 还长一个，至少 3 个。
func fenceFor(code string) string {
	longest, run := 0, 0
	for i := 0; i < len(code); i++ {
		if code[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	switch longest {
	case 0, 1, 2:
		return "```"
	case 3:
		return "````"
	}
	return strings.Repeat("`", longest+1)
}

// isDef 是一行链接引用定义：[名字]: 地址（不是脚注 [^x]:）。
func isDef(ln string) bool {
	i := 0
	for i < len(ln) && i < 4 && ln[i] == ' ' {
		i++
	}
	if i > 3 || i >= len(ln) || ln[i] != '[' || (i+1 < len(ln) && ln[i+1] == '^') {
		return false
	}
	s := ln[i:]
	j := strings.Index(s, "]:")
	return j > 1 && strings.IndexByte(s[1:j], ']') < 0
}

// hasFootnoteDef 判断行是否以任意前导空格 + "[^" 开头且包含 "]:"。
func hasFootnoteDef(ln string) bool {
	i := 0
	for i < len(ln) && ln[i] == ' ' {
		i++
	}
	return i+2 <= len(ln) && ln[i] == '[' && ln[i+1] == '^' && strings.Contains(ln[i+2:], "]:")
}

// eqFoldASCII 按 ASCII 不区分大小写比较 s 与全小写串 want，零分配。
func eqFoldASCII(s, want string) bool {
	if len(s) != len(want) {
		return false
	}
	for i := 0; i < len(want); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != want[i] {
			return false
		}
	}
	return true
}

// openTag 认第 0 列起的容器开标签，返回标签名（小写）。
func openTag(ln string) string {
	if idx := openTagIdx(ln); idx >= 0 {
		return containerTags[idx]
	}
	return ""
}

// openTagIdx 认第 0 列起的容器开标签，返回它在 containerTags 里的下标，不是返回 -1；零分配。
func openTagIdx(ln string) int {
	if len(ln) < 3 || ln[0] != '<' {
		return -1
	}
	rest := ln[1:]
	for i, t := range containerTags {
		n := len(t)
		if len(rest) < n {
			continue
		}
		if len(rest) > n {
			if c := rest[n]; c != '>' && c != ' ' && c != '\t' {
				continue
			}
		}
		if eqFoldASCII(rest[:n], t) {
			return i
		}
	}
	return -1
}

// tagDeltas 把行 ln 里每种容器标签开、闭的差写进 out（和 containerTags 一一对应）；没有 '<' 时返回 false、out 不动。
// 开标签是 "<tag" 后面跟空格、制表符或 '>'，闭标签是 "</tag>"，大小写不论。
func tagDeltas(ln string, out []int) bool {
	if strings.IndexByte(ln, '<') < 0 {
		return false
	}
	clear(out)
	for k := 0; k < len(ln); k++ {
		j := strings.IndexByte(ln[k:], '<')
		if j < 0 {
			break
		}
		k += j
		rest := ln[k+1:]
		closing := strings.HasPrefix(rest, "/")
		if closing {
			rest = rest[1:]
		}
		for t, tag := range containerTags {
			if len(rest) <= len(tag) || !eqFoldASCII(rest[:len(tag)], tag) {
				continue
			}
			if c := rest[len(tag)]; closing && c == '>' {
				out[t]--
			} else if !closing && (c == ' ' || c == '\t' || c == '>') {
				out[t]++
			} else {
				continue
			}
			k += len(tag)
			break
		}
	}
	return true
}

func isASCIIAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isWordByte(c byte) bool   { return isASCIIAlpha(c) || c >= '0' && c <= '9' || c == '_' }
func isASCIIWS(c byte) bool    { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// parseContainerOpen 不用正则解析容器开标签块：拆出开标签与剩余 HTML、提取 align / <details open> / <summary>。
func parseContainerOpen(tag, open string) (align, summary string, openAttr bool, headHTML string) {
	openTagStr, rest := splitLeadingTag(open)

	if tag == "center" {
		align = "center"
	} else {
		align = parseAlignAttr(openTagStr)
		if align == "" && openTagStr == "" {
			align = parseAlignAttr(open)
		}
	}

	if tag == "details" {
		openAttr = hasDetailsOpen(openTagStr)
		if sStart, sGt, sClose, ok := findSummarySpan(rest); ok {
			summary = parseSummaryText(rest[sGt+1 : sClose])
			after := sClose + len("</summary>")
			beforeTrim := strings.TrimSpace(rest[:sStart])
			afterTrim := strings.TrimSpace(rest[after:])
			switch {
			case beforeTrim == "":
				headHTML = afterTrim
			case afterTrim == "":
				headHTML = beforeTrim
			default:
				headHTML = strings.TrimSpace(rest[:sStart] + rest[after:])
			}
			return align, summary, openAttr, headHTML
		}
	}
	headHTML = strings.TrimSpace(rest)
	return align, summary, openAttr, headHTML
}

// splitLeadingTag 剥离 s 开头空白后的第一个 HTML 开标签（等价于 (?is)^\s*<[a-z]+[^>]*>）。
func splitLeadingTag(s string) (tagStr, rest string) {
	i := 0
	for i < len(s) && isASCIIWS(s[i]) {
		i++
	}
	if i+2 >= len(s) || s[i] != '<' || !isASCIIAlpha(s[i+1]) {
		return "", s
	}
	j := i + 2
	for j < len(s) && isASCIIAlpha(s[j]) {
		j++
	}
	gt := strings.IndexByte(s[j:], '>')
	if gt < 0 {
		return "", s
	}
	end := j + gt + 1
	return s[i:end], s[end:]
}

// parseAlignAttr 从开标签里提取 align=center|middle|right|left（不区分大小写，middle 归一成 center）。
func parseAlignAttr(s string) string {
	const key = "align"
	for i := 0; i+len(key) < len(s); i++ {
		c := s[i]
		if c != 'a' && c != 'A' {
			continue
		}
		if i > 0 && (isWordByte(s[i-1]) || s[i-1] == '-') {
			continue
		}
		if !eqFoldASCII(s[i:i+len(key)], key) {
			continue
		}
		j := i + len(key)
		for j < len(s) && isASCIIWS(s[j]) {
			j++
		}
		if j >= len(s) || s[j] != '=' {
			continue
		}
		j++
		for j < len(s) && isASCIIWS(s[j]) {
			j++
		}
		if j < len(s) && (s[j] == '"' || s[j] == '\'') {
			j++
		}
		val := s[j:]
		switch {
		case len(val) >= 6 && eqFoldASCII(val[:6], "center"):
			return "center"
		case len(val) >= 6 && eqFoldASCII(val[:6], "middle"):
			return "center"
		case len(val) >= 5 && eqFoldASCII(val[:5], "right"):
			return "right"
		case len(val) >= 4 && eqFoldASCII(val[:4], "left"):
			return "left"
		}
	}
	return ""
}

// hasDetailsOpen 检查 <details ...> 开标签里是否带 open 属性（等价于 (?i)^\s*<details[^>]*\sopen\b）。
func hasDetailsOpen(tagStr string) bool {
	if len(tagStr) < len("<details open>") || tagStr[0] != '<' || tagStr[len(tagStr)-1] != '>' {
		return false
	}
	if !eqFoldASCII(tagStr[1:8], "details") {
		return false
	}
	attrs := tagStr[8 : len(tagStr)-1]
	for i := 0; i+5 <= len(attrs); i++ {
		if !isASCIIWS(attrs[i]) {
			continue
		}
		if eqFoldASCII(attrs[i+1:i+5], "open") && (i+5 == len(attrs) || !isWordByte(attrs[i+5])) {
			return true
		}
	}
	return false
}

// findSummarySpan 查找 s 中第一个 <summary[^>]*>...</summary>（不区分大小写）的字节位置。
func findSummarySpan(s string) (start, openGt, closeStart int, ok bool) {
	const openPat = "<summary"
	const closePat = "</summary>"
	for i := 0; i < len(s); {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			return 0, 0, 0, false
		}
		i += j
		if i+len(openPat) <= len(s) && eqFoldASCII(s[i:i+len(openPat)], openPat) {
			gt := strings.IndexByte(s[i+len(openPat):], '>')
			if gt < 0 {
				return 0, 0, 0, false
			}
			openGt = i + len(openPat) + gt
			// 找第一个 </summary>
			for k := openGt + 1; k+len(closePat) <= len(s); {
				m := strings.IndexByte(s[k:], '<')
				if m < 0 {
					return 0, 0, 0, false
				}
				k += m
				if k+len(closePat) <= len(s) && eqFoldASCII(s[k:k+len(closePat)], closePat) {
					return i, openGt, k, true
				}
				k++
			}
			return 0, 0, 0, false
		}
		i++
	}
	return 0, 0, 0, false
}

// parseSummaryText 去掉 <summary> 里的 HTML 标签、解码实体并把连续空白压成单个空格。
func parseSummaryText(raw string) string {
	s := raw
	if strings.IndexByte(s, '<') >= 0 {
		var b strings.Builder
		b.Grow(len(s))
		for i := 0; i < len(s); {
			if s[i] == '<' {
				if j := strings.IndexByte(s[i+1:], '>'); j >= 0 {
					i += j + 2
					continue
				}
			}
			b.WriteByte(s[i])
			i++
		}
		s = b.String()
	}
	if strings.IndexByte(s, '&') >= 0 {
		s = html.UnescapeString(s)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	clean := true
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ':
			if prevSpace {
				clean = false
			}
			prevSpace = true
		case c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			clean = false
		case c >= 0x80:
			r, sz := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				clean = false
			} else {
				prevSpace = false
				i += sz - 1
			}
		default:
			prevSpace = false
		}
		if !clean {
			break
		}
	}
	if clean {
		return s
	}
	return strings.Join(strings.Fields(s), " ")
}
