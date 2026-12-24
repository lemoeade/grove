package ged

import (
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 查找：在 Diff 里找字，一行一行地找。平时不分大小写、一个字一个字地比（ASCII 的字 ged 自己找）；开了区分大小写、全字、正则，
// 或者要找的字不全是 ASCII 时交给 Style.Finder。找的是看得见的字各一遍：
// 新的一边的每一行，加上旧的一边删掉、改掉的行（没改的行两边一样，算新的一边的；并排时左边也一样涂）。
// 按对齐的顺序排，同一行旧的在前。查找条由调用方画（Style.FindBar），输入框绑在 Diff.Find.Text 上。

// Find 是查找条的状态。
type Find struct {
	Open  bool   // 查找条开着
	Text  string // 输入框里的字
	Focus bool   // 下一帧把键盘给输入框、全选里面的字（调用方画输入框时用掉）
	// Replace 是查找条下面多一行替换（就地编辑时才有），With 是替换框里的字；FocusWith 下一帧把键盘给替换框。
	Replace   bool
	With      string
	KeepCase  bool // 换成的字大小写跟着原来的（text.KeepCase）
	FocusWith bool
	// FindOptions 是三个开关，改了以后下一次 Set 重找。
	FindOptions
}

// FindOptions 是怎么找：区分大小写、全字匹配、正则。
type FindOptions struct{ Case, Word, Regexp bool }

// Finder 是编译好的查找条件，在一行里找（字节位置）。ged 不认识搜索页的那套规则，由外面给（Style.Finder）。
type Finder interface {
	// FindLine 把 line 里的每一处按顺序交给 emit；太慢、没找完时报错。
	FindLine(line string, emit func(start, end int)) error
	// ExpandLine 是 line 里从 start 起的那一处换成 with 之后的文字（正则的 $1 在这里展开）。
	ExpandLine(line string, start int, with string) string
}

// ErrFindSlow 是正则太慢、没找完：这时当什么都没找到（只找到一半的数字、替换是错的）。
var ErrFindSlow = errors.New("ged: find took too long")

// findBudget 是整篇最多找多久：找是在界面线程上的。ged 自己找和字面的都快得多，只有写得很绕的正则会到；测试里调短。
var findBudget = time.Second

type match struct {
	side, line int
	start, end int // 那一行里的字节
	nl         int // 在新的一边的哪一行（旧的一边的行算它后面那一行）：从视口往下找第一处时按它比
}

// Search 是查找条背后的查找：按查找条的字找到的几处、当前那处、在选区里查找，和替换。查找条的样子（开着没有、
// 输入框里的字）在 Diff.Find 里，由调用方画；它每帧把输入框的字交给 Set。
type Search struct {
	d       *Diff
	q       string // matches 是按它找的；"\x00" 是下一次 Set 时一定重找
	by      FindOptions
	low     string // ged 自己找时要找的字（小写）；"" 是不找，或者交给 finder
	finder  Finder
	bad     error     // q 编不了（正则写错了）
	slow    error     // 找到一半太慢（ErrFindSlow）
	began   time.Time // 这一遍从什么时候开始找的
	matches []match
	at      [2][]int // 每边的几处（matches 的下标），行号从小到大
	cur     int      // 当前那处（matches 的下标），-1 没有
	want    bool     // 下一帧把当前那处滚进视图
	box     wui.Rect // 查找条在哪（本地坐标，上一帧量的）
	scope   *[2]pos  // 在选区里查找：只找新的一边 [scope[0], scope[1]) 里的

	from     selection // 下一次 Set 从这一处开始（开查找条时选着的字）；空的是从视口往下的第一处
	kept     selection // 开查找条、最后一次跳的时候视图里选着的：和现在的不一样就是人又动过光标
	moved    bool      // 开了以后找过、跳过：关的时候光标到当前那处
	replaced int       // 刚全部替换了几处（那以后的版本是 repVer）；再找就清掉
	repVer   uint64
}

// Search 是视图的查找（开查找条、找、跳、替换）。
func (d *Diff) Search() *Search { return &d.search }

// findMax 是最多记几处：再多数字也只写到这，免得一个字母把整个大文件找一遍卡住。
const findMax = 20000

// Open 开查找条、把键盘给输入框。选中了一行之内的字时从那里开始找，拿它当要找的（seed）；已经开着、选着的没换过时
// 框里的字和当前那处都不动。
func (sr *Search) Open() {
	d, find := sr.d, &sr.d.Find
	fresh := !find.Open
	if fresh || d.sel != sr.kept {
		sr.seed(d.sel)
	}
	if fresh {
		sr.q = "\x00" // 下一次 Set 重新找
	}
	sr.kept = d.sel
	find.Open, find.Focus, find.Replace = true, true, false
}

// seed 从 sel（一行之内选中的字）开始找：它已经是框里的字找得到的一处时框里的不动（正则不会被它找到的字盖掉），不是就拿它当
// 要找的（开着正则时先转义）。下一次 Set 重找，当前那处是它。
func (sr *Search) seed(sel selection) {
	t := sr.d.textOf(sel)
	if t == "" || strings.Contains(t, "\n") {
		return
	}
	find := &sr.d.Find
	if !sr.hits(sel) {
		if find.Regexp {
			t = regexp.QuoteMeta(t)
		}
		find.Text = t
	}
	sr.q, sr.from, sr.moved = "\x00", sel, false
}

// hits 是 sel 正好是按框里的字和开关找得到的一处（不管在选区里查找）。
func (sr *Search) hits(sel selection) bool {
	find, sc := &sr.d.Find, sr.scope
	sr.q, sr.by, sr.scope = find.Text, find.FindOptions, nil
	defer func() { sr.q, sr.scope = "\x00", sc }()
	sr.compile()
	sr.start()
	line := sel.a.line
	return slices.ContainsFunc(sr.scan(nil, sel.side, line, line), func(m match) bool { return m.sel().same(sel) })
}

// sel 是选中 m。
func (m match) sel() selection {
	return selection{side: m.side, a: pos{m.line, m.start}, b: pos{m.line, m.end}}
}

// same 是选着一样的字，从哪头选的不管。
func (s selection) same(o selection) bool {
	a, b := s.span()
	oa, ob := o.span()
	return s.side == o.side && a == oa && b == ob
}

// went 记下跳过了：关的时候光标到当前那处（除非之后人又动过光标）。
func (sr *Search) went() { sr.moved, sr.kept, sr.replaced = true, sr.d.sel, 0 }

// OpenReplace 开查找条和下面的替换（不在就地编辑时只开查找）。查找框里已经有字时键盘给替换框。
func (sr *Search) OpenReplace() {
	d := sr.d
	sr.Open()
	if !d.editable {
		return
	}
	d.Find.Replace = true
	if d.Find.Text != "" {
		d.Find.Focus, d.Find.FocusWith = false, true
	}
}

// CanReplace 是能替换：就地编辑着、查找条开着替换。
func (sr *Search) CanReplace() bool {
	d := sr.d
	return d.editable && d.buf != nil && d.Find.Open && d.Find.Replace
}

// ReplaceOne 把当前那处换成 Find.With，跳到下一处（VS Code 的“替换”）：当前那处不在新的一边（旧的一边只能看）
// 或还没跳过时，先跳到下一处新的一边的，不换。换了返回 true。
func (sr *Search) ReplaceOne() bool {
	d := sr.d
	if !sr.CanReplace() || len(sr.matches) == 0 {
		return false
	}
	if sr.cur < 0 || sr.matches[sr.cur].side != 1 {
		sr.stepNew(sr.cur)
		return false
	}
	m := sr.matches[sr.cur]
	d.collapse()
	d.replace(&Style{Buf: d.buf}, pos{m.line, m.start}, pos{m.line, m.end}, sr.with(m), editOther)
	// replace 重新对齐时已经重找过：从换进去的字后面（光标在那里）找下一处新的一边的
	at := d.sel.b
	sr.cur = -1
	for i, n := range sr.matches {
		if n.side == 1 && !(pos{n.line, n.start}).less(at) {
			sr.cur = i
			break
		}
	}
	if sr.cur < 0 {
		sr.stepNew(-1)
	}
	sr.reveal()
	sr.went()
	return true
}

// stepNew 从 from 往后（到尾绕回）跳到下一处新的一边的。
func (sr *Search) stepNew(from int) {
	n := len(sr.matches)
	for k := 1; k <= n; k++ {
		i := ((from+k)%n + n) % n
		if sr.matches[i].side == 1 {
			sr.cur = i
			sr.reveal()
			sr.went()
			return
		}
	}
}

// ReplaceAll 把新的一边找到的都换成 Find.With（一步撤销），返回换了几处。换的和 run 找的是同一些：开着“在选区里查找”时
// 只换选区里的，一行只看前 lineMax 字节（clean；后面的查找看不到，也就不换）。不受 findMax 限制。
func (sr *Search) ReplaceAll() int {
	d := sr.d
	if !sr.CanReplace() {
		return 0
	}
	n := 0
	var from, at pos // 第一处从哪起、换到哪了
	var b strings.Builder
	sr.start()
	for i := range d.lines[1] {
		for _, m := range sr.scan(nil, 1, i, i) {
			start := pos{i, m.start}
			if n == 0 {
				from = start
			} else {
				b.WriteString(d.textOf(selection{side: 1, a: at, b: start}))
			}
			b.WriteString(sr.with(m))
			at = pos{i, m.end}
			n++
		}
	}
	if n == 0 || sr.slow != nil { // 没找完：一处都不换
		return 0
	}
	d.collapse()
	c := d.sel.b
	d.replace(&Style{Buf: d.buf}, from, at, b.String(), editOther)
	p := d.clampPos(c)
	d.sel = selection{side: 1, a: p, b: p}
	sr.replaced, sr.repVer = n, d.buf.Version()
	return n
}

// Replaced 是刚全部替换了几处；之后又找、又跳、又改过字（撤销也算）是 0。
func (sr *Search) Replaced() int {
	if d := sr.d; sr.replaced > 0 && d.buf != nil && d.buf.Version() == sr.repVer {
		return sr.replaced
	}
	return 0
}

// with 是 m 换成的字：Find.With，正则时展开 $1，Find.KeepCase 时大小写跟着原来的。
func (sr *Search) with(m match) string {
	with, line := textenc.LF(sr.d.Find.With), clean(sr.d.lines[m.side][m.line])
	if sr.finder != nil {
		with = sr.finder.ExpandLine(line, m.start, with)
	}
	if sr.d.Find.KeepCase {
		with = text.KeepCase(line[m.start:m.end], with)
	}
	return with
}

// Close 关查找条，键盘还给视图，光标到当前那处、选中它（只是开了又关，或者跳过以后人又动过光标的，留在原地）。
// 找到的也清掉：关着时内容一变就重找（view.go）是白做，大文件每敲一个字都卡；再开时 Open 会重找。
func (sr *Search) Close() {
	d := sr.d
	if at := sr.cur; sr.moved && d.sel == sr.kept && at >= 0 && at < len(sr.matches) {
		d.collapse()
		d.sel = sr.matches[at].sel()
		if d.style.Changed != nil { // 从查找条关的不经过视图的输入
			d.style.Changed()
		}
	}
	sr.moved, sr.from, sr.replaced = false, selection{}, 0
	d.Find.Open, sr.scope = false, nil
	sr.q, sr.low, sr.finder, sr.bad, sr.slow = "", "", nil, nil, nil
	sr.matches, sr.at, sr.cur = nil, [2][]int{}, -1
	d.focus = true
}

// command 做查找条的编辑器命令（单栏编辑器的；Diff 的查找由 App 的命令开），不是的返回 false。
func (sr *Search) command(cmd editor.Command) bool {
	switch find := &sr.d.Find; {
	case cmd == editor.FindReplace:
		sr.OpenReplace()
	case cmd == editor.Find, (cmd == editor.FindNext || cmd == editor.FindPrevious) && (!find.Open || find.Text == ""):
		sr.Open()
	case cmd == editor.FindNext:
		sr.Step(1)
	case cmd == editor.FindPrevious:
		sr.Step(-1)
	default:
		return false
	}
	return true
}

// Scoped 是正在选区里查找；CanScope 是能开（新的一边选着字，不正好是找到的一处：只在它里面找没有意思）或者能关。
func (sr *Search) Scoped() bool { return sr.scope != nil }
func (sr *Search) CanScope() bool {
	sel := sr.d.sel
	return sr.scope != nil || !sel.empty() && sel.side == 1 && sr.indexOf(sel) < 0
}

// ToggleScope 开 / 关“在选区里查找”：开的时候只找现在选中的那段（没选字时不开），开查找条。
func (sr *Search) ToggleScope() {
	d := sr.d
	if sr.scope != nil {
		sr.scope = nil
	} else if sr.CanScope() {
		a, b := d.sel.span()
		sr.scope = &[2]pos{a, b}
		d.Find.Open, d.Find.Focus, sr.kept = true, true, d.sel
	}
	sr.q = "\x00"
}

// follow 在新的一边改了字以后让框着的选区跟着挪（move 是改之前的位置到了哪）。
func (sr *Search) follow(move func(pos) pos) {
	if sc := sr.scope; sc != nil {
		sr.scope = &[2]pos{move(sc[0]), move(sc[1])}
	}
}

// Set 按 q 和 Find 的三个开关找（和上次一样不重找，返回 false）；变了时当前那处换成开查找条时选着的那一处，没有的话是视口
// 顶上往下的第一处，滚过去。
func (sr *Search) Set(q string) bool {
	by := sr.d.Find.FindOptions
	if q == sr.q && by == sr.by {
		return false
	}
	typed, from := sr.q != "\x00", sr.from
	sr.q, sr.by, sr.from = q, by, selection{}
	sr.compile()
	sr.run()
	if sr.cur = -1; typed {
		sr.went()
	}
	sr.replaced = 0
	if len(sr.matches) == 0 {
		return true
	}
	if sr.cur = sr.indexOf(from); sr.cur < 0 {
		top := sr.topLine()
		sr.cur = max(0, slices.IndexFunc(sr.matches, func(m match) bool { return m.nl >= top }))
	}
	sr.reveal()
	return true
}

// indexOf 是 sel 是第几处（matches 的下标），不是找到的是 -1。没改的行旧的一边选着的算新的一边的那一处。
func (sr *Search) indexOf(sel selection) int {
	if sel.empty() {
		return -1
	}
	if d := sr.d; sel.side == 0 {
		if i := d.rowOfLine(0, sel.a.line); i >= 0 && d.row(i).Kind == Same && d.sameText(d.row(i)) {
			sel.side, sel.a.line, sel.b.line = 1, d.row(i).New, d.row(i).New
		}
	}
	return slices.IndexFunc(sr.matches, func(m match) bool { return m.sel().same(sel) })
}

// Step 跳到下一处（dir 1）/ 上一处（-1），到头了绕回去；在折起来的段里时展开那段。没有找到的返回 false。
func (sr *Search) Step(dir int) bool {
	n := len(sr.matches)
	if n == 0 {
		return false
	}
	switch {
	case sr.cur < 0 && dir < 0:
		sr.cur = n - 1
	case sr.cur < 0:
		sr.cur = 0
	default:
		sr.cur = ((sr.cur+dir)%n + n) % n
	}
	sr.reveal()
	sr.went()
	return true
}

// Status 是第几处（从 1 起，还没跳过是 0）、一共几处；more 是多到没记全。
func (sr *Search) Status() (cur, total int, more bool) {
	return sr.cur + 1, len(sr.matches), len(sr.matches) >= findMax
}

// Err 是没找成的原因：正则写错了（Style.Finder 报的）或者 ErrFindSlow；找成了是 nil。
func (sr *Search) Err() error {
	if sr.bad != nil {
		return sr.bad
	}
	return sr.slow
}

// compile 按 q 和开关定怎么找：ged 自己找，还是交给 Style.Finder。
func (sr *Search) compile() {
	sr.low, sr.finder, sr.bad = "", nil, nil
	compile := sr.d.style.Finder
	switch {
	case sr.q == "" || sr.q == "\x00":
	case compile == nil || sr.by == (FindOptions{}) && isASCII(sr.q):
		sr.low = foldASCII(sr.q)
	default:
		sr.finder, sr.bad = compile(sr.q, sr.by)
	}
}

// start 开始找一遍：重新计时。
func (sr *Search) start() { sr.slow, sr.began = nil, time.Now() }

// scan 找 side 那边第 line 行，接在 ms 后面；开着在选区里查找时只要选区里的。
func (sr *Search) scan(ms []match, side, line, nl int) []match {
	src, sc := clean(sr.d.lines[side][line]), sr.scope
	add := func(a, b int) {
		if sc == nil || side == 1 && !(pos{line, a}).less(sc[0]) && !sc[1].less(pos{line, b}) {
			ms = append(ms, match{side: side, line: line, start: a, end: b, nl: nl})
		}
	}
	switch {
	case sr.q == "\x00" || sr.slow != nil:
	case sr.finder != nil && sr.bad == nil:
		if sr.finder.FindLine(src, add) != nil || line%64 == 0 && time.Since(sr.began) > findBudget {
			sr.slow = ErrFindSlow
		}
	default:
		for at := 0; sr.low != ""; at += len(sr.low) {
			k := indexFoldASCII(src[at:], sr.low)
			if k < 0 {
				break
			}
			at += k
			add(at, at+len(sr.low))
		}
	}
	return ms
}

// run 重新找一遍。
func (sr *Search) run() {
	d := sr.d
	sr.start()
	var ms []match
	if d.plain { // 单栏只有一份行
		for i := 0; i < len(d.lines[1]) && len(ms) < findMax; i++ {
			ms = sr.scan(ms, 1, i, i)
		}
		sr.set(ms)
		return
	}
	next := 0 // 新的一边的下一行
	for _, r := range d.aligned {
		if len(ms) >= findMax {
			break
		}
		if r.Old >= 0 && (r.Kind != Same || !d.sameText(r)) {
			ms = sr.scan(ms, 0, r.Old, next)
		}
		if r.New >= 0 {
			ms = sr.scan(ms, 1, r.New, r.New)
			next = r.New + 1
		}
	}
	sr.set(ms)
}

// again 在内容变了以后重找。上一遍太慢的不再试（不然每敲一个字卡 findBudget），改了要找的字、开关再说。
func (sr *Search) again() {
	if sr.slow == nil {
		sr.run()
	}
}

// set 换上找到的几处（最多 findMax 处；没找完时一处都没有）；当前那处还是第几处，夹到新的个数里。
func (sr *Search) set(ms []match) {
	if sr.slow != nil {
		ms = nil
	}
	sr.matches = ms[:min(len(ms), findMax)]
	sr.at = [2][]int{}
	for i, m := range sr.matches {
		sr.at[m.side] = append(sr.at[m.side], i)
	}
	sr.cur = min(sr.cur, len(sr.matches)-1)
}

// edited 在新的一边改了 e 以后重找：单栏只找改了的那几行，后面的挪行号（大文件开着查找条打字时每个字都整篇找一遍
// 要好几毫秒）。
func (sr *Search) edited(e lineEdit) {
	if !sr.d.plain || sr.scope != nil || sr.slow != nil || len(sr.matches) >= findMax {
		sr.again()
		return
	}
	sr.start()
	ms := sr.matches
	from := sort.Search(len(ms), func(i int) bool { return ms[i].line >= e.at })
	to := sort.Search(len(ms), func(i int) bool { return ms[i].line >= e.at+e.del })
	for i := to; i < len(ms); i++ {
		ms[i].line += e.add - e.del
		ms[i].nl = ms[i].line
	}
	var hits []match
	for line := e.at; line < e.at+e.add; line++ {
		hits = sr.scan(hits, 1, line, line)
	}
	sr.set(slices.Replace(ms, from, to, hits...))
}

// indexFoldASCII 在 s 里找 low（小写），不分 ASCII 的大小写，没有是 -1。
func indexFoldASCII(s, low string) int {
	near := 0 // 对上了又差一个字的那些一共对了多少字节
next:
	for i := 0; i+len(low) <= len(s); i++ {
		for k := range len(low) {
			if c := s[i+k]; c != low[k] && (c < 'A' || c > 'Z' || c+'a'-'A' != low[k]) {
				// 老是对上一长段才差一个字（一长串一样的字里找差不多的一长串）：一个个位置试是 s 的长度乘 low 的长度，
				// 剩下的换成小写交给 strings.Index（不会这样）
				if near += k; near > 4*len(s) {
					if j := strings.Index(foldASCII(s[i+1:]), low); j >= 0 {
						return i + 1 + j
					}
					return -1
				}
				continue next
			}
		}
		return i
	}
	return -1
}

func isASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) < 0
}

// foldASCII 把 ASCII 的大写字母换成小写（字节数不变）。
func foldASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// topLine 是视口顶上那一行在新的一边是第几行（那行是旧的一边才有的，往下找第一行新的）。
func (sr *Search) topLine() int {
	d := sr.d
	i := 0
	if d.lh > 0 {
		i = d.wrap.rowIndex(int(d.ScrollY / d.lh))
	}
	for ; i < d.nrows(); i++ {
		if l := d.row(i).New; l >= 0 {
			return l
		}
	}
	return len(d.lines[1])
}

// reveal 展开当前那处所在的折叠段，下一帧把它滚进视图（revealFind）。
func (sr *Search) reveal() {
	d := sr.d
	if sr.cur < 0 || sr.cur >= len(sr.matches) {
		return
	}
	m := sr.matches[sr.cur]
	d.nav.pick(d.rowOfLine(m.side, m.line))
	sr.want = true
}

// scroll 把当前那处滚进视图：竖着在视口外时滚到离顶上三行，横着滚那一边（不换行时）。
func (sr *Search) scroll(g geom, s *Style) {
	d := sr.d
	if !sr.want || g.lh <= 0 || d.h <= 0 {
		return
	}
	sr.want = false
	if sr.cur < 0 || sr.cur >= len(sr.matches) {
		return
	}
	m := sr.matches[sr.cur]
	i := d.rowOfLine(m.side, m.line)
	if i < 0 {
		return
	}
	l := d.cache.line(m.side, m.line, s)
	y := float32(d.wrap.top(i)+l.caretRow(m.start)) * g.lh
	if y < d.ScrollY || y+g.lh > d.ScrollY+g.h {
		d.ScrollY = max(0, y-Context*g.lh)
	}
	if d.unified {
		d.side = m.side
	}
	if !d.wrap.on {
		x0 := l.l.Caret(l.runeAt(m.start)).X
		x1 := l.l.Caret(l.runeAt(m.end)).X
		room := g.paneW[m.side] - g.textX - g.right
		if at := d.scrollX[m.side]; x0 < at || x1 > at+room {
			x := max(0, x0-room/3)
			d.scrollX = [2]float32{x, x} // 两边横着一起滚
		}
	}
	// 上边让开吸着的行，右上角让开查找条。吸几行跟着滚到哪变，算几遍到不再变。
	g.content = float32(d.wrap.top(d.nrows())) * g.lh
	for range stickyMax + 1 {
		cover := float32(len(d.sticky.want(m.side, g, s))) * g.lh
		if _, right := sr.curX(g, s); right > sr.box.X && sr.box.W > 0 {
			cover = max(cover, sr.box.Y+sr.box.H+barGap)
		}
		if y >= d.ScrollY+cover || d.ScrollY <= 0 {
			break
		}
		d.ScrollY = max(0, y-cover)
	}
}

// barGap 是查找条和让开它的东西（当前那处、改动上的按钮）之间留多少。
const barGap = 4

// curX 是当前那处在视图里从哪到哪（本地坐标；折行时是末尾那一段）。
func (sr *Search) curX(g geom, s *Style) (left, right float32) {
	d, m := sr.d, sr.matches[sr.cur]
	sx := g.paneX[m.side] + g.textX - d.scrollX[m.side]
	for _, r := range d.cache.line(m.side, m.line, s).rects(m.start, m.end, sx, 0, g.lh) {
		left, right = r.X, r.X+r.W
	}
	return left, right
}

// barY 是查找条（宽高 w、h，左边在 x）放在多高：平时在 findTop；已经滚到顶了，当前那处还在它底下时放到那处下面。
func (sr *Search) barY(x, h float32, g geom, s *Style) float32 {
	d := sr.d
	if d.ScrollY > 0 || g.lh <= 0 || !d.Find.Open || sr.cur < 0 || sr.cur >= len(sr.matches) {
		return findTop
	}
	m := sr.matches[sr.cur]
	i := d.rowShown(m.side, m.line)
	if i < 0 {
		return findTop
	}
	y := float32(d.wrap.top(i)+d.cache.line(m.side, m.line, s).caretRow(m.start)) * g.lh
	if _, right := sr.curX(g, s); right <= x || y >= findTop+h {
		return findTop
	}
	return y + g.lh + barGap
}

// spans 是 side 那边第 line 行里找到的几处（matches 的下标）；没改的行旧的一边借新的一边的。
func (sr *Search) spans(side int, row Row) []int {
	d := sr.d
	if !d.Find.Open || len(sr.matches) == 0 {
		return nil
	}
	if side == 0 && row.Kind == Same && d.sameText(row) {
		side = 1
	}
	at, line := sr.at[side], lineOf(row, side)
	first := sort.Search(len(at), func(k int) bool { return sr.matches[at[k]].line >= line })
	end := first
	for end < len(at) && sr.matches[at[end]].line == line {
		end++
	}
	return at[first:end]
}

// sameText 是没改的行两边的字一模一样（忽略行首行尾空白时，只改了空白的行也算没改，但字不一样）。
func (d *diffLayer) sameText(r Row) bool {
	return r.Old >= 0 && r.New >= 0 && r.Old < len(d.lines[0]) && r.New < len(d.lines[1]) && d.lines[0][r.Old] == d.lines[1][r.New]
}
