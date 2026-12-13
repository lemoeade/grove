package ged

import (
	"slices"
	"sort"
	"strings"

	wui "github.com/egoist/mygo/ui"
)

// 查找：在 Diff 里找字（不分大小写，只折 ASCII 的大小写：中日韩没有大小写，别的折了字节数会变）。找的是看得见的字各一遍：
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
	FocusWith bool
}

type match struct {
	side, line int
	start, end int // 那一行里的字节
	nl         int // 在新的一边的哪一行（旧的一边的行算它后面那一行）：从视口往下找第一处时按它比
}

// Search 是查找条背后的查找：按查找条的字找到的几处、当前那处、在选区里查找，和替换。查找条的样子（开着没有、
// 输入框里的字）在 Diff.Find 里，由调用方画；它每帧把输入框的字交给 Set。
type Search struct {
	d       *Diff
	q       string // matches 是按它找的
	matches []match
	at      map[lineKey][]int // 每行里的几处（matches 的下标）
	cur     int               // 当前那处（matches 的下标），-1 没有
	want    bool              // 下一帧把当前那处滚进视图
	box     wui.Rect          // 查找条在哪（本地坐标，上一帧量的）
	scope   *[2]pos           // 在选区里查找：只找 [scope[0], scope[1]) 里的（单栏）
}

// Search 是视图的查找（开查找条、找、跳、替换）。
func (d *Diff) Search() *Search { return &d.search }

// findMax 是最多记几处：再多数字也只写到这，免得一个字母把整个大文件找一遍卡住。
const findMax = 20000

// Open 开查找条、把键盘给输入框。选中了一行之内的字时拿它当要找的。
func (sr *Search) Open() {
	d := sr.d
	if t := d.Selected(); t != "" && !strings.Contains(t, "\n") {
		d.Find.Text = t
	}
	d.Find.Open, d.Find.Focus, d.Find.Replace = true, true, false
	sr.q = "\x00" // 下一次 Set 重新找、跳到视口往下的第一处
}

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
	with := strings.ReplaceAll(strings.ReplaceAll(d.Find.With, "\r\n", "\n"), "\r", "\n")
	s := &Style{Buf: d.buf}
	d.replace(s, pos{m.line, m.start}, pos{m.line, m.end}, with, editOther)
	// replace 重新对齐时已经重找过：从换进去的字后面找下一处新的一边的（支持多行替换）
	at := after(pos{m.line, m.start}, with)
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
	q := foldASCII(sr.q)
	if q == "" || q == "\x00" {
		return 0
	}
	with := strings.ReplaceAll(strings.ReplaceAll(d.Find.With, "\r\n", "\n"), "\r", "\n")
	nlPerHit := strings.Count(with, "\n")
	tailLen := len(with)
	if nlPerHit > 0 {
		tailLen = len(with) - 1 - strings.LastIndexByte(with, '\n')
	}
	sc := sr.scope
	lines := d.lines[1]
	out := make([]string, len(lines))
	n, first, last, endHits, lastEndHitEnd := 0, -1, -1, 0, 0
	for i, t := range lines {
		out[i] = t
		if sc != nil && (i < sc[0].line || i > sc[1].line) {
			continue
		}
		src := clean(t)
		var b strings.Builder
		w := 0 // t 里写到哪了
		for at := 0; ; {
			k := indexFoldASCII(src[at:], q)
			if k < 0 {
				break
			}
			s, e := at+k, at+k+len(q)
			at = e
			if sc != nil && (pos{i, s}.less(sc[0]) || sc[1].less(pos{i, e})) {
				continue
			}
			b.WriteString(t[w:s])
			b.WriteString(with)
			w = e
			n++
			if sc != nil && i == sc[1].line {
				endHits++
				lastEndHitEnd = e
			}
		}
		if w == 0 {
			continue
		}
		b.WriteString(t[w:])
		out[i] = b.String()
		if first < 0 {
			first = i
		}
		last = i
	}
	if n == 0 {
		return 0
	}
	if sc != nil { // 选区里换过的字长短或行数变了：选区的尾跟着挪，还是框着换过的那些
		sc[1].line += n * nlPerHit
		if nlPerHit == 0 {
			sc[1].off = max(sc[1].off+endHits*(len(with)-len(q)), 0)
		} else if endHits > 0 {
			sc[1].off = max(tailLen+(sc[1].off-lastEndHitEnd), 0)
		}
	}
	c := d.sel.b
	s := &Style{Buf: d.buf}
	d.rewriteLines(s, first, last, out[first:last+1], nil)
	p := d.clampPos(c)
	d.sel = selection{side: 1, a: p, b: p}
	return n
}

// Close 关查找条，键盘还给视图。找到的也清掉：关着时内容一变就重找（view.go）是白做，大文件每敲一个字都卡；
// 再开时 Open 会重找。
func (sr *Search) Close() {
	d := sr.d
	d.Find.Open, sr.scope = false, nil
	sr.q, sr.matches, sr.at, sr.cur = "", sr.matches[:0], nil, -1
	d.focus = true
}

// toggleScope 开 / 关“在选区里查找”：开的时候只找现在选中的那段（没选字时不开），开查找条。
func (sr *Search) toggleScope() {
	d := sr.d
	if sr.scope != nil {
		sr.scope = nil
	} else if !d.sel.empty() {
		a, b := d.sel.span()
		sr.scope = &[2]pos{a, b}
		d.Find.Open, d.Find.Focus = true, true
	}
	sr.q = "\x00"
}

// InSelection 是查找只找选区里的（开着“在选区里查找”）。
func (sr *Search) InSelection() bool { return sr.scope != nil }

// Set 按 q 找（和上次一样不重找，返回 false）；q 变了时当前那处换成视口顶上往下的第一处，滚过去。
func (sr *Search) Set(q string) bool {
	if q == sr.q {
		return false
	}
	sr.q = q
	sr.run()
	sr.cur = -1
	if len(sr.matches) == 0 {
		return true
	}
	top := sr.topLine()
	sr.cur = 0
	for i, m := range sr.matches {
		if m.nl >= top {
			sr.cur = i
			break
		}
	}
	sr.reveal()
	return true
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
	return true
}

// Status 是第几处（从 1 起，还没跳过是 0）、一共几处；more 是多到没记全。
func (sr *Search) Status() (cur, total int, more bool) {
	return sr.cur + 1, len(sr.matches), len(sr.matches) >= findMax
}

// run 按 findQ 重新找一遍（零分配 ASCII 大小写折叠匹配）。
func (sr *Search) run() {
	d := sr.d
	sr.matches, sr.at = sr.matches[:0], map[lineKey][]int{}
	q := foldASCII(sr.q)
	if q == "" || q == "\x00" {
		return
	}
	add := func(side, line, nl int) {
		src := clean(d.lines[side][line])
		for at := 0; len(sr.matches) < findMax; {
			k := indexFoldASCII(src[at:], q)
			if k < 0 {
				return
			}
			s := at + k
			if sc := sr.scope; sc != nil && (pos{line, s}.less(sc[0]) || sc[1].less(pos{line, s + len(q)})) {
				at = s + len(q)
				continue
			}
			sr.at[lineKey{side, line}] = append(sr.at[lineKey{side, line}], len(sr.matches))
			sr.matches = append(sr.matches, match{side: side, line: line, start: s, end: s + len(q), nl: nl})
			at = s + len(q)
		}
	}
	if d.plain { // 单栏只有一份行
		for i := range d.lines[1] {
			add(1, i, i)
		}
		return
	}
	next := 0 // 新的一边的下一行
	for _, r := range d.aligned {
		if r.Old >= 0 && (r.Kind != Same || !d.sameText(r)) {
			add(0, r.Old, next)
		}
		if r.New >= 0 {
			add(1, r.New, r.New)
			next = r.New + 1
		}
	}
}

// applyPlainEdit 在单栏编辑器内容局部改动 [at, at+del) → [at, at+add) 时增量更新查找结果，
// 避免在开着查找条时每次敲字扫描整篇文件；达到 findMax 或开着选区查找时回退全量 run()。
func (sr *Search) applyPlainEdit(at, del, add int) {
	d := sr.d
	if sr.q == "" || sr.q == "\x00" {
		return
	}
	if !d.plain || sr.scope != nil || len(sr.matches) >= findMax {
		sr.run()
		sr.cur = min(sr.cur, len(sr.matches)-1)
		return
	}
	q := foldASCII(sr.q)
	if q == "" {
		sr.matches, sr.at, sr.cur = sr.matches[:0], map[lineKey][]int{}, -1
		return
	}
	oldEnd := at + del
	delta := add - del
	lo := sort.Search(len(sr.matches), func(i int) bool { return sr.matches[i].line >= at })
	hi := sort.Search(len(sr.matches), func(i int) bool { return sr.matches[i].line >= oldEnd })

	var newHits []match
	for line := at; line < at+add; line++ {
		src := clean(d.lines[1][line])
		for off := 0; ; {
			k := indexFoldASCII(src[off:], q)
			if k < 0 {
				break
			}
			s := off + k
			newHits = append(newHits, match{side: 1, line: line, start: s, end: s + len(q), nl: line})
			off = s + len(q)
			if len(sr.matches)-(hi-lo)+len(newHits) >= findMax {
				sr.run()
				sr.cur = min(sr.cur, len(sr.matches)-1)
				return
			}
		}
	}
	if sr.at == nil {
		sr.at = map[lineKey][]int{}
	}
	// 同行且本段匹配数不变快路：原地更新该几行，其余全部匹配与索引完全不动
	if delta == 0 && len(newHits) == hi-lo {
		copy(sr.matches[lo:hi], newHits)
		for line := at; line < oldEnd; line++ {
			delete(sr.at, lineKey{1, line})
		}
		for i, m := range newHits {
			k := lineKey{1, m.line}
			sr.at[k] = append(sr.at[k], lo+i)
		}
		sr.cur = min(sr.cur, len(sr.matches)-1)
		return
	}

	idxDelta := len(newHits) - (hi - lo)
	oldTotal := len(sr.matches)
	newTotal := oldTotal + idxDelta
	if idxDelta > 0 {
		sr.matches = slices.Grow(sr.matches, idxDelta)[:newTotal]
		copy(sr.matches[lo+len(newHits):], sr.matches[hi:oldTotal])
	} else if idxDelta < 0 {
		copy(sr.matches[lo+len(newHits):], sr.matches[hi:oldTotal])
		sr.matches = sr.matches[:newTotal]
	}
	copy(sr.matches[lo:], newHits)
	if delta != 0 {
		for i := lo + len(newHits); i < len(sr.matches); i++ {
			sr.matches[i].line += delta
			sr.matches[i].nl += delta
		}
	}

	// 更新每行索引 sr.at：删除被改行，平移下方行号及匹配下标，写入新命中
	for line := at; line < oldEnd; line++ {
		delete(sr.at, lineKey{1, line})
	}
	if delta == 0 {
		for k, idxs := range sr.at {
			if k.line >= oldEnd {
				for j := range idxs {
					idxs[j] += idxDelta
				}
			}
		}
	} else {
		type moved struct {
			k    lineKey
			idxs []int
		}
		var shift []moved
		for k, idxs := range sr.at {
			if k.line >= oldEnd {
				delete(sr.at, k)
				if idxDelta != 0 {
					for j := range idxs {
						idxs[j] += idxDelta
					}
				}
				k.line += delta
				shift = append(shift, moved{k, idxs})
			}
		}
		for _, mv := range shift {
			sr.at[mv.k] = mv.idxs
		}
	}
	for i, m := range newHits {
		k := lineKey{1, m.line}
		sr.at[k] = append(sr.at[k], lo+i)
	}
	sr.cur = min(sr.cur, len(sr.matches)-1)
}

// indexFoldASCII 在 hay 里按 ASCII 不分大小写找已小写的 lowNeedle，零分配，找不到返回 -1。
func indexFoldASCII(hay, lowNeedle string) int {
	n := len(lowNeedle)
	if n == 0 {
		return 0
	}
	limit := len(hay) - n
	if limit < 0 {
		return -1
	}
	c0 := lowNeedle[0]
	if c0 < 'a' || c0 > 'z' {
		for i := 0; i <= limit; {
			off := strings.IndexByte(hay[i:limit+1], c0)
			if off < 0 {
				return -1
			}
			i += off
			if matchFoldASCII(hay[i+1:i+n], lowNeedle[1:]) {
				return i
			}
			i++
		}
		return -1
	}
	for i := 0; i <= limit; i++ {
		if hay[i]|0x20 != c0 {
			continue
		}
		if matchFoldASCII(hay[i+1:i+n], lowNeedle[1:]) {
			return i
		}
	}
	return -1
}

// matchFoldASCII 判断等长串 a 经 ASCII 小写折叠后是否等于已小写的 lowB。
func matchFoldASCII(a, lowB string) bool {
	for i := 0; i < len(lowB); i++ {
		cb := lowB[i]
		ca := a[i]
		if ca == cb {
			continue
		}
		if cb >= 'a' && cb <= 'z' && ca|0x20 == cb {
			continue
		}
		return false
	}
	return true
}

// foldASCII 把 ASCII 的大写字母换成小写（字节数不变）。
func foldASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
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
	if d.wrap.on {
		return
	}
	side := m.side
	if d.unified {
		side, d.side = 0, m.side
	}
	x0 := l.l.Caret(l.runeAt(m.start)).X
	x1 := l.l.Caret(l.runeAt(m.end)).X
	room := g.paneW[m.side] - g.textX - g.right
	if x0 < d.scrollX[side] || x1 > d.scrollX[side]+room {
		x := max(0, x0-room/3)
		d.scrollX = [2]float32{x, x} // 两边横着一起滚
	}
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
	return sr.at[lineKey{side, lineOf(row, side)}]
}

// sameText 是没改的行两边的字一模一样（忽略行首行尾空白时，只改了空白的行也算没改，但字不一样）。
func (d *diffLayer) sameText(r Row) bool {
	return r.Old >= 0 && r.New >= 0 && r.Old < len(d.lines[0]) && r.New < len(d.lines[1]) && d.lines[0][r.Old] == d.lines[1][r.New]
}
