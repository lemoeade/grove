package search

import (
	"bytes"
	"errors"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2/v2"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/textenc"
)

// Matcher 是编译好的搜索条件：lit、re、adv 里用一个。
type Matcher struct {
	lit    needle         // 字面搜索
	re     *regexp.Regexp // 正则，或跨行的、带非 ASCII 字母又不区分大小写的字面搜索
	must   []needle       // 匹配到的文字里一定有的几段（字面的就是它，正则的见 required）：缺一段的文件不用往下看
	first  *regexp.Regexp // 钉在开头的 re，整个匹配是第 1 组；全字时后面还要是词尾。matchAt 用
	pinned *regexp.Regexp // 同 first，前面多配一个字
	atZero bool           // re 里有只在文件开头成立的断言（\A、不带 m 的 ^）：不能从中间的行首接着找（resumeAt）
	expand bool           // 真的是正则：替换的文字按 $1 展开（re 是转义过的字面时不展开）
	whole  bool
	// adv 是 RE2 编不了的正则（反向引用、环视）：regexp2 的回溯引擎，一次匹配最多跑 advTimeout；
	// quick 是同一个表达式、超时很短，每帧给结果预览展开替换的文字，回溯爆炸的表达式卡不住界面。
	adv, quick *regexp2.Regexp
}

// Compile 检查并编译 q：空的、正则写错的报错。
func Compile(q Query) (*Matcher, error) {
	if q.Text == "" {
		return nil, ErrEmpty
	}
	m := &Matcher{whole: q.WholeWord}
	flags := ""
	if !q.CaseSensitive {
		flags = "(?i)"
	}
	var err error
	switch {
	case q.Regexp:
		m.expand = true
		if err = m.compileRE("(?m)" + flags + q.Text); err != nil && advancedSyntax(q.Text) {
			return m, m.compileAdvanced(q)
		}
	case !utf8.ValidString(q.Text): // 正则不收坏字节：一个字节一个字节地比
		m.lit = needle{text: []byte(q.Text)}
	case strings.Contains(q.Text, "\n"):
		// 多行的字面：走正则，换行配 \n 和 \r\n
		text := regexp.QuoteMeta(strings.ReplaceAll(q.Text, "\r", ""))
		err = m.compileRE(flags + strings.ReplaceAll(text, "\n", `\r?\n`))
	case q.CaseSensitive || !hasCase(q.Text):
		m.lit = needle{text: []byte(q.Text)}
	case isASCII(q.Text):
		m.lit = needle{text: []byte(strings.ToLower(q.Text)), fold: true}
	default:
		err = m.compileRE(flags + regexp.QuoteMeta(q.Text))
	}
	if err != nil {
		return nil, errors.New(i18n.Tf("正则写错了：%s", strings.TrimPrefix(err.Error(), "error parsing regexp: ")))
	}
	if m.lit.text != nil {
		m.must = []needle{m.lit}
	}
	return m, nil
}

// compileRE 编 expr 放进 re，连同 must 和 pinned。
func (m *Matcher) compileRE(expr string) error {
	re, err := regexp.Compile(expr)
	if err != nil {
		return err
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return err
	}
	// 用语法树的写法：expr 里可能有没配对的 \Q，直接套括号会把括号也引进去
	body := "(" + tree.String() + ")"
	if m.whole {
		body += `(?:\z|[^` + wordClass + `])`
	}
	first, err := regexp.Compile(`\A` + body)
	if err != nil {
		return err
	}
	pinned, err := regexp.Compile(`\A(?s:.)` + body)
	if err != nil {
		return err
	}
	m.re, m.must, m.first, m.pinned, m.atZero = re, required(tree), first, pinned, hasBeginText(tree)
	return nil
}

// hasBeginText 是 re 里有没有 \A（不带 m 的 ^ 也是它）。
func hasBeginText(re *syntax.Regexp) bool {
	return re.Op == syntax.OpBeginText || slices.ContainsFunc(re.Sub, hasBeginText)
}

// matchAt 是 re 在 b 的 s 处那一处匹配和各组的位置（同 FindSubmatchIndex），那里配不上时是 nil；全字时是到词尾为止的那一处。
// 不能从 s 切开再配：^、\b、\B 要看前一个字。
func (m *Matcher) matchAt(b []byte, s int) []int {
	re, from := m.first, s
	if s > 0 {
		_, prev := utf8.DecodeLastRune(b[:s])
		re, from = m.pinned, s-prev
	}
	loc := re.FindSubmatchIndex(b[from:])
	if loc == nil {
		return nil
	}
	loc = loc[2:] // 最外面那组连着前后那个字
	for i := range loc {
		if loc[i] >= 0 {
			loc[i] += from
		}
	}
	return loc
}

// words 给全字的正则包一层 emit：正则在一个位置只给一种配法（id|ids 先配上 id），它后面接着字时不是整词，
// 可是那里也许有另一种到词尾的（ids），换成那一处；换来的长了，落在它里面的后面几处不要。
func (m *Matcher) words(data []byte, emit func(s, e int) bool) func(s, e int) bool {
	end := 0
	return func(s, e int) bool {
		if s < end {
			return true
		}
		if e > s && !wordBefore(data, s) && wordAfter(data, e) {
			if loc := m.matchAt(data, s); loc != nil && loc[1] > s {
				e, end = loc[1], loc[1]
			}
		}
		return emit(s, e)
	}
}

// file 找 data 里最多 limit 处匹配，填好行、列、预览（仓库和路径由调用方填）。只有高级正则超时会报错。
func (m *Matcher) file(data []byte, limit int) ([]Match, error) {
	// 开头的 BOM 编辑器里没有：不算进第一行的列，^、\b 也不该看到它
	data = data[textenc.BOMLen(data):]
	// 先筛照原文看就够了（必含的字面里没有换行），除了带换行的字面（有坏字节、没法走正则的多行查找）：
	// 它要配的换行在只用 \r 换行的文件里是 \r，得先照编辑器的读法换过来再筛，不然这样的文件整个被筛掉
	lines, read := data, false
	if m.lit.text != nil && bytes.IndexByte(m.lit.text, '\n') >= 0 {
		lines, read = m.Breaks(data), true
	}
	for _, n := range m.must {
		if !n.in(lines) {
			return nil, nil
		}
	}
	if !read {
		lines = m.Breaks(data)
	}
	c := collector{data: lines, whole: m.whole, limit: limit}
	switch {
	case m.adv != nil:
		t := m.lf(c.data)
		if err := eachAdv(m.adv, t.text, func(s, e int) bool { return c.add(t.raw(s), t.raw(e)) }); err != nil {
			return nil, err
		}
	case m.re != nil:
		t := m.lf(c.data)
		emit := func(s, e int) bool { return c.add(t.raw(s), t.raw(e)) }
		if m.whole {
			emit = m.words(t.text, emit)
		}
		if err := m.eachRE(t.text, emit); err != nil {
			return nil, err
		}
	default:
		m.lit.each(c.data, func(i int) bool { return c.add(i, i+len(m.lit.text)) })
	}
	return c.out, nil
}

// RE2 的正则在一个文件上的两个数。
var (
	// reTimeout 是一个文件最多配多久，超时的文件当跳过（和高级正则的 advTimeout 一样报"正则超时"）；测试里调短。
	// RE2 找一处是线性的，可是 `x[\s\S]*y|x` 这样的每一处都要扫到文件尾才知道前一半配不上：处数 × 文件大小，
	// 全是 x 的 256 KB 要 50 秒，中间停不下来。
	reTimeout = 2 * time.Second
	// reProbe 是先一次取几处：大多数文件没有这么多，取完就完了。
	reProbe = 8
)

// errRETimeout 是正则在一个文件上跑过了 reTimeout。
var errRETimeout = errors.New("search: regexp timed out")

// reStop 是 eachRE 从 ReplaceAllFunc 的回调里出来用的 panic：够数了（err 为 nil）或者超时了。
type reStop struct{ err error }

// eachRE 把 re 在 data 里的每一处按顺序交给 emit，emit 返回假就停；在这个文件上超过 reTimeout 报 errRETimeout。
func (m *Matcher) eachRE(data []byte, emit func(s, e int) bool) (err error) {
	locs := m.re.FindAllIndex(data, reProbe)
	for _, loc := range locs {
		if !emit(loc[0], loc[1]) {
			return nil
		}
	}
	if len(locs) < reProbe {
		return nil
	}
	// 处数多的一处一处走，不把位置都取出来（`.` 在 2 MB 的文件里有两百万处），隔一会儿看一眼表。
	// ReplaceAllFunc 一处一处交出来，交出来的是它那段文字的切片，起点从 cap 算出来；从 cut 起走，起头 skip 处是
	// 上面交过的。它没有中途停的办法，够数了、超时了从回调里 panic 出来：回调是在两次匹配之间调的，标准库这时
	// 手里没有拿着要还的东西。
	defer func() {
		if r := recover(); r != nil {
			stop, ok := r.(reStop)
			if !ok {
				panic(r)
			}
			err = stop.err
		}
	}()
	cut, skip := m.resumeAt(data, locs)
	rest := data[cut:len(data):len(data)]
	start := time.Now()
	n, stride, check, last := 0, 1, skip+1, start
	m.re.ReplaceAllFunc(rest, func(hit []byte) []byte {
		if n++; n <= skip {
			return nil
		}
		if at := len(data) - cap(hit); !emit(at, at+len(hit)) {
			panic(reStop{})
		}
		if n >= check { // 走得快就隔远点再看表：一处只有几十纳秒时每处都看要慢一成
			now := time.Now()
			if now.Sub(start) > reTimeout {
				panic(reStop{errRETimeout})
			}
			if now.Sub(last) < time.Millisecond {
				stride = min(2*stride, 1024)
			} else {
				stride = 1
			}
			check, last = n+stride, now
		}
		return nil
	})
	return nil
}

// resumeAt 是接着 locs（re 在 data 里的头几处）往下找时从哪里起（cut）、从那里起头几处是 locs 里已经有的（skip）。
// RE2 不能从任意位置接着找：^、\b、\B 要看前一个字，从中间切开它们当自己在文件开头。行首不一样：前一个字是换行，
// 这三样在行首和在文件开头看到的相同。所以从 locs 最后两处之间的一个行首起（没有就再往前一个空当找）：那里不在
// 哪一处匹配里面，从它起找到的就是从头找到的那些。没有这样的行首（一行很长）、re 里有只认文件开头的断言时从头走。
func (m *Matcher) resumeAt(data []byte, locs [][]int) (cut, skip int) {
	if !m.atZero {
		for k := len(locs) - 2; k >= 0; k-- {
			if i := bytes.LastIndexByte(data[locs[k][1]:locs[k+1][0]], '\n'); i >= 0 {
				return locs[k][1] + i + 1, len(locs) - 1 - k
			}
		}
	}
	return 0, len(locs)
}

// collector 把 data 里一处一处的匹配（按位置递增）收成 Match，最多 limit 处。
type collector struct {
	data  []byte
	whole bool // 整词：两边是字的不收
	limit int
	out   []Match

	line, lineStart int // 扫到的行和它的起点：往前数换行就行
	seen            int // lineStart 到 seen 之间没有换行：一行很长、匹配很多时不每处都从行首数
	eol             lineEnds
}

// add 收 data 里 s 到 e 的一处（空的、整词模式下不是整词的不收）；够数了返回假。
func (c *collector) add(s, e int) bool {
	if e <= s || c.whole && !wordBounded(c.data, s, e) {
		return true
	}
	between := c.data[c.seen:s]
	if n := bytes.Count(between, []byte("\n")); n > 0 {
		c.line += n
		c.lineStart = c.seen + bytes.LastIndexByte(between, '\n') + 1
	}
	c.seen = s
	p, pc, n := matchPreview(c.data, c.lineStart, s, e, &c.eol)
	cr := bytes.Count(c.data[s:e], []byte("\r\n"))
	c.out = append(c.out, Match{Line: c.line, Col: s - c.lineStart, Len: n, Span: e - s, CR: cr, Preview: p, PreviewCol: pc})
	return len(c.out) < c.limit
}

// lineEnds 记着上一次找的行尾：from 到 end 之间没有换行，所以这中间任何位置往后的第一个换行（没有时是 len(data)）都是 end。
// 一行很长、上面有很多处匹配时，每处找行尾不用都从匹配扫到行尾（那样是平方的）。
type lineEnds struct{ from, end int }

// at 是 data 里 i 往后第一个 \n 的位置，没有时是 len(data)。
func (c *lineEnds) at(data []byte, i int) int {
	if c.end > 0 && i >= c.from && i <= c.end {
		return c.end
	}
	end := len(data)
	if j := bytes.IndexByte(data[i:], '\n'); j >= 0 {
		end = i + j
	}
	c.from, c.end = i, end
	return end
}

// matchPreview 是 data 里 s 到 e 那一处（lineStart 是它那一行的起点）的预览、匹配在预览里的起点和标出来的长度。
// 一行内的照 preview；跨行的是第一行匹配前的那段、匹配本身（换行画成 ⏎，太长截到 previewAfter）、最后一行匹配后的那段。
func matchPreview(data []byte, lineStart, s, e int, eol *lineEnds) (p string, pc, n int) {
	lineEnd := eol.at(data, s)
	if e <= lineEnd {
		p, pc = preview(data[lineStart:lineEnd], s-lineStart, e-lineStart)
		return p, pc, e - s
	}
	head, pc := preview(data[lineStart:lineEnd], s-lineStart, lineEnd-lineStart)
	head = head[:min(pc, len(head))] // 第一行匹配后面的都是匹配
	hit := strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\t", " ").Replace(string(data[s:e]))
	if len(hit) > previewAfter {
		cut := RuneFloor(hit, previewAfter)
		return head + hit[:cut] + "…", pc, cut
	}
	lastEnd := eol.at(data, e)
	after := data[e:lastEnd]
	cut := len(after) > previewAfter
	if cut {
		after = after[:RuneFloor(after, previewAfter)]
	}
	tail := strings.TrimRight(strings.ReplaceAll(string(after), "\t", " "), " \r")
	if cut {
		tail += "…"
	}
	return head + hit + tail, pc, len(hit)
}

// preview 把一行截成预览：匹配前最多 previewBefore 字节、后面最多 previewAfter 字节（在字符边界上），
// 制表符换成空格，去掉开头的空白；返回预览和匹配在预览里的起点。
func preview(line []byte, s, e int) (string, int) {
	if n := len(line); n > 0 && line[n-1] == '\r' && e < n {
		line = line[:n-1] // \r\n 换行的 \r：编辑器里没有它，预览不该因为它多个"…"
	}
	from, to := RuneFloor(line, max(0, s-previewBefore)), RuneCeil(line, min(len(line), e+previewAfter))
	cut := from > 0
	for from < s && (line[from] == ' ' || line[from] == '\t') {
		from++
	}
	text := strings.ReplaceAll(string(line[from:to]), "\t", " ")
	// 只去匹配后面的空白：匹配本身在行尾空白里（跨行正则从行尾空格起）时，去了它 pre 就越过文字末尾
	keep := min(e-from, len(text))
	text = text[:keep] + strings.TrimRight(text[keep:], " \r")
	pre := s - from
	if cut {
		text, pre = "…"+text, pre+len("…")
	}
	if to < len(line) {
		text += "…"
	}
	return text, pre
}

func wordBounded(data []byte, s, e int) bool { return !wordBefore(data, s) && !wordAfter(data, e) }

// wordBefore 是 i 前面那个字、wordAfter 是 i 后面那个字算词里的字。
func wordBefore(data []byte, i int) bool {
	r, _ := utf8.DecodeLastRune(data[:i])
	return isWord(r) // 没有字时是 U+FFFD，不算
}

func wordAfter(data []byte, i int) bool {
	r, _ := utf8.DecodeRune(data[i:])
	return isWord(r)
}

// wordClass 是 isWord 写成正则的字符类（不带方括号）。
const wordClass = `_\p{L}\p{Nd}`

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// hasCase 是文字里有分大小写的字母（中文没有，这时区不区分大小写都一样，走最快的字面搜索）。
func hasCase(s string) bool {
	for _, r := range s {
		if unicode.ToLower(r) != unicode.ToUpper(r) {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
