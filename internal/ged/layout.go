package ged

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// shapedCacheCap 是折叠条与行尾淡字排字缓存的最大条目数。
const shapedCacheCap = 256

// spaces64 是展开制表符用的静态空白串，避免每遇到 Tab 调用 strings.Repeat 分配。
const spaces64 = "                                                                "

type shapedKey struct {
	font wui.Font
	text string
}

// colorGlyphRun 是单行纯 ASCII 多色快路里按色分段的预排字形，绘制时直接调 p.Glyphs 避免每帧构建 spanPaint。
type colorGlyphRun struct {
	gs  []wui.Glyph
	x   float32
	col style.Color
}

// lineLayout 是一行排好后的几何与字节↔字（rune）映射。
// 纯 ASCII 且无行中 Tab 时 runes 留 nil（零分配），通过 srcLen / leadTabs / tab O(1) 换算。
type lineLayout struct {
	l         textLayout
	runes     []int32                       // 非纯 ASCII 或含行中 Tab 时存每字节对应的是第几个字（长度 srcLen+1）
	glyphRuns []colorGlyphRun               // 单行纯 ASCII 普通样式多色行的预排字形段（非空时跳过逐字问颜色）
	glyphBase float32                       // glyphRuns 相对 ty 的基线偏移（等于排出来的第一行的 Baseline）
	colorAt   func(int) (style.Color, bool) // 多色行里第几个字是什么颜色（nil 是整行 fg）
	fg        style.Color                   // ShapeText 单色快路的前景色（多段富文本时为 ct.Text）
	w         float32
	lt        float32 // 排出来的一行多高（画的时候按行高 lh 摆：第 k 行的顶是 k·lh）
	n         int     // 折成了几行（不换行时是 1）
	srcLen    int32   // 原文 clean 后的字节数
	leadTabs  int16   // 纯 ASCII 快路下行首 Tab 个数
	tab       int16   // 制表符宽度
	bidi      bool    // 含潜在 RTL/双向字符（为假且单行时 eachRect 走 O(log L) Caret 快路）
}

// runeAt 把原文第 off 个字节（自动夹到 [0, srcLen]）换算成排字结果里的第几个字（rune）。
func (l *lineLayout) runeAt(off int) int {
	n := int(l.srcLen)
	if off < 0 {
		off = 0
	} else if off > n {
		off = n
	}
	if l.runes != nil {
		return int(l.runes[off])
	}
	lead := int(l.leadTabs)
	tab := int(l.tab)
	if off <= lead {
		return off * tab
	}
	return lead*tab + (off - lead)
}

// byteAt 是排出来的字里第 idx 个字（rune）对着原文的第几个字节：落在展开的制表符中间时取近的那头（平局取右）。
func (l *lineLayout) byteAt(idx int) int {
	if l.runes == nil {
		if idx <= 0 {
			return 0
		}
		lead := int(l.leadTabs)
		tab := int(l.tab)
		leadUnits := lead * tab
		if idx < leadUnits {
			q := idx / tab
			rem := idx % tab
			if 2*rem < tab {
				return q
			}
			return q + 1
		}
		off := lead + (idx - leadUnits)
		if off > int(l.srcLen) {
			return int(l.srcLen)
		}
		return off
	}
	runes := l.runes
	b := sort.Search(len(runes), func(k int) bool { return int(runes[k]) >= idx })
	if b >= len(runes) {
		return len(runes) - 1
	}
	if int(runes[b]) > idx && b > 0 {
		p := b - 1
		for p > 0 && runes[p-1] == runes[p] { // 退到那个字的开头
			p--
		}
		if idx-int(runes[p]) < int(runes[b])-idx {
			return p
		}
	}
	return b
}

// lineY 把排出来的 y（第几行的顶）换成画的 y：第 k 个折出来的行画在 y + k·lh。
func (l *lineLayout) lineY(y, lh, ly float32) float32 {
	if l.n <= 1 || l.lt <= 0 {
		return y
	}
	return y + float32(math.Round(float64(ly/l.lt)))*lh
}

// eachRect 对原文 [a, b) 字节区间在排字结果里的每段视觉矩形调用 fn(rx, ry, rw)（rx 相对正文起点 sx，ry 为画布 y）。
// 单行且无双向文字时直接用 O(log L) 零分配的 Caret(u0)..Caret(u1)，避免 rects 的切片分配与逐字扫描。
func (l *lineLayout) eachRect(a, b int, y, lh float32, fn func(rx, ry, rw float32)) {
	n := int(l.srcLen)
	a, b = min(max(a, 0), n), min(max(b, 0), n)
	if b <= a {
		return
	}
	u0, u1 := l.runeAt(a), l.runeAt(b)
	if u1 <= u0 {
		return
	}
	if l.n <= 1 && !l.bidi {
		x0 := l.l.Caret(u0).X
		x1 := l.l.Caret(u1).X
		if x1 > x0 {
			fn(x0, y, x1-x0)
		}
		return
	}
	for _, rc := range l.l.rects(u0, u1) {
		fn(rc.X, l.lineY(y, lh, rc.Y), rc.W)
	}
}

// isBidiRune 判定 r 是否属于 RTL 文字或双向控制字符（CJK/表情均返回 false，不退化到 rects）。
func isBidiRune(r rune) bool {
	return r >= 0x0590 && r <= 0x08FF ||
		r == 0x200F || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 ||
		r >= 0xFB1D && r <= 0xFDFF || r >= 0xFE70 && r <= 0xFEFF ||
		r >= 0x10800 && r <= 0x10FFF || r >= 0x1E800 && r <= 0x1EFFF
}

// brkMemo 是光标处配对括号查找的跨帧缓存（按内容版本号、语言与光标位置校验，不钉住旧的 lines 切片）。
type brkMemo struct {
	ver  uint64
	lang *editor.Language
	p    pos
	at   pos
	m    pos
	ok   bool
	set  bool
}

// marksMemo 缓存排好序的诊断波浪线和行尾淡字（按数据指针、长度、首尾元素校验），稳态帧零分配零重排。
type marksMemo struct {
	sqPtr     *Squiggle
	sqLen     int
	sqFirst   Squiggle
	sqLast    Squiggle
	squiggles []Squiggle // nil 表示原切片已有序，直接复用

	ntPtr   *Note
	ntLen   int
	ntFirst Note
	ntLast  Note
	notes   []Note // nil 表示原切片已有序，直接复用
}

// rulerMemo 缓存概览标尺上合并后的改动区间，输入未变时稳态帧 O(1) 复用。
type rulerMemo struct {
	buf       [2][]rulerRun
	refoldVer uint64
	totalV    int
	y0        float32
	scale     float32
	mh        float32
	valid     bool
}

// runSeg 是合并完相邻同样式词之后的单段。
type runSeg struct {
	start, end int
	col        style.Color
	weight     int
	italic     bool
}

// layoutCache 是排好的行：按 (边, 行) 留着，换了字体、深浅色、括号颜色、折行的宽或者行变了就作废（整个或者一段）。
// widest 是排过的行里最宽的（横着滚到哪为止），跟着一起作废。
type layoutCache struct {
	d           *Diff
	m           map[lineKey]*lineLayout
	font        wui.Font // m 是按这个字体、这套颜色、这个 Tab 宽排的
	theme       Theme
	tab         int
	brackColors []style.Color
	widest      [2]float32
	hasStyle    bool // viewCore.style 已经设置过

	glyphFont   wui.Font                  // digits/plus/minus/dots 对应的字体
	glyphsReady bool                      // 常用装订线字形是否已排好
	digits      [10][]wui.Glyph           // '0'..'9'
	digitAdv    [10]float32               // '0'..'9' 各自排字后的总步进宽（兼容非等宽字体）
	plus        []wui.Glyph               // '+'
	minus       []wui.Glyph               // '−'
	dots        []wui.Glyph               // '⋯'
	shaped      map[shapedKey][]wui.Glyph // 折叠条与行尾淡字的短文本排字缓存
	brk         brkMemo                   // 光标配对括号的跨帧缓存
	sqMax       []int                     // prepMarks 复用的前缀最大 BL 切片
	marks       marksMemo                 // 诊断与行尾注释排序缓存
	ruler       rulerMemo                 // 概览标尺合并区间缓存
	markBuf     []int                     // line() 复用的括号位置与层数缓冲
	runBuf      []runSeg                  // line() 复用的合并样式段缓冲
	spanBuf     []wui.Span                // line() 复用的富文本 Span 缓冲（用后清零不钉住字符串）
}

// TrimCaches 释放非活跃标签的排字与小地图缓存（保留滚动位置、选区、折叠与查找状态）。
func TrimCaches(d *Diff) {
	if d == nil {
		return
	}
	d.cache.m = nil
	d.cache.shaped = nil
	d.cache.brk = brkMemo{}
	d.cache.sqMax = nil
	d.cache.marks = marksMemo{}
	d.cache.ruler = rulerMemo{}
	d.cache.markBuf = nil
	d.cache.runBuf = nil
	d.cache.spanBuf = nil
	d.mm.lines = nil
	d.fold.clearCanCache()
}

// digitCount 返回正整数 n 的十进制位数（零分配）。
func digitCount(n int) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}

// ensureGlyphs 为字体 f 一次性排好数字 0-9、+、−、⋯ 字形并预计算各数字总步进宽。
func (lc *layoutCache) ensureGlyphs(f wui.Font) {
	if lc.glyphsReady && lc.glyphFont == f {
		return
	}
	for i := range 10 {
		gs := wui.Shape(string(rune('0'+i)), f)
		lc.digits[i] = gs
		var adv float32
		if len(gs) > 0 {
			last := gs[len(gs)-1]
			adv = last.X + last.Advance
		}
		lc.digitAdv[i] = adv
	}
	lc.plus = wui.Shape("+", f)
	lc.minus = wui.Shape("−", f)
	lc.dots = wui.Shape("⋯", f)
	lc.glyphFont = f
	lc.glyphsReady = true
}

// paintNumber 用缓存的 0-9 字形按各数字实际步进（缺失时退回 cw）右对齐画行号 n（不调 wui.Shape，也不做 strconv.Itoa 分配）。
func (lc *layoutCache) paintNumber(p *wui.Painter, n int, xRight, base, cw float32, f wui.Font, c style.Color) {
	if n <= 0 {
		return
	}
	lc.ensureGlyphs(f)
	var ds [20]uint8
	nd := 0
	for v := n; v > 0; v /= 10 {
		ds[nd] = uint8(v % 10)
		nd++
	}
	var stack [24]wui.Glyph
	buf := stack[:0]
	var curX float32
	for i := nd - 1; i >= 0; i-- {
		d := ds[i]
		gs := lc.digits[d]
		for _, gl := range gs {
			gl.X += curX
			buf = append(buf, gl)
		}
		adv := lc.digitAdv[d]
		if adv <= 0 {
			adv = cw
		}
		curX += adv
	}
	if len(buf) > 0 {
		p.Glyphs(buf, xRight-curX, base, c)
	}
}

// signGlyphs 返回缓存的 "+"（added=true）或 "−" 字形。
func (lc *layoutCache) signGlyphs(added bool, f wui.Font) []wui.Glyph {
	lc.ensureGlyphs(f)
	if added {
		return lc.plus
	}
	return lc.minus
}

// dotsGlyphs 返回缓存的 "⋯" 字形。
func (lc *layoutCache) dotsGlyphs(f wui.Font) []wui.Glyph {
	lc.ensureGlyphs(f)
	return lc.dots
}

// shapeCached 缓存折叠条或行尾淡字的排字结果，超限后清空重建。
func (lc *layoutCache) shapeCached(text string, f wui.Font) []wui.Glyph {
	if text == "" {
		return nil
	}
	k := shapedKey{font: f, text: text}
	if gs, ok := lc.shaped[k]; ok {
		return gs
	}
	if lc.shaped == nil || len(lc.shaped) >= shapedCacheCap {
		lc.shaped = make(map[shapedKey][]wui.Glyph, 32)
	}
	gs := wui.Shape(text, f)
	lc.shaped[k] = gs
	return gs
}

// clearBrk 清空配对括号缓存。
func (lc *layoutCache) clearBrk() { lc.brk = brkMemo{} }

// matchBracket 按 (linesVer, 语言, 光标位置) 缓存新的一边光标处的括号配对结果。
func (lc *layoutCache) matchBracket(p pos) (at, m pos, ok bool) {
	d := lc.d
	bm := &lc.brk
	if bm.set && bm.ver == d.linesVer && bm.lang == d.lang && bm.p == p {
		return bm.at, bm.m, bm.ok
	}
	at, m, ok = d.matchBracket(1, p)
	*bm = brkMemo{ver: d.linesVer, lang: d.lang, p: p, at: at, m: m, ok: ok, set: true}
	return at, m, ok
}

// reset 把排好的都扔掉（换了内容、换了折行的宽）。
func (lc *layoutCache) reset() { lc.m, lc.widest = nil, [2]float32{} }

// dropFrom 扔掉 first 行往后排好的（单栏改了字：前面的还对）。
func (lc *layoutCache) dropFrom(first int) {
	var wide [2]bool
	for k, v := range lc.m {
		if k.line >= first {
			wide[k.side] = wide[k.side] || lc.isWidest(k.side, v)
			delete(lc.m, k)
		}
	}
	for side, w := range wide {
		if w {
			lc.rewiden(side)
		}
	}
}

// dropSideFrom 扔掉 side 那边 first 行往后排好的。
func (lc *layoutCache) dropSideFrom(side, first int) {
	wide := false
	for k, v := range lc.m {
		if k.side == side && k.line >= first {
			wide = wide || lc.isWidest(side, v)
			delete(lc.m, k)
		}
	}
	if wide {
		lc.rewiden(side)
	}
}

// dropSide 扔掉 side 那边排好的。
func (lc *layoutCache) dropSide(side int) {
	for k := range lc.m {
		if k.side == side {
			delete(lc.m, k)
		}
	}
	lc.widest[side] = 0
}

// isWidest 是扔掉的这行可能就是 side 那边最宽的（横向能滚多远按它算）。
func (lc *layoutCache) isWidest(side int, v *lineLayout) bool {
	return v != nil && v.w >= lc.widest[side]
}

// rewiden 是最宽的那行被扔了（改短了、删了）：按还排着的行重算 side 那边的最宽，横向滚动的范围跟着缩回来；
// 改了的行下一帧重排时再按新的宽算进来。
func (lc *layoutCache) rewiden(side int) {
	w := float32(0)
	for k, v := range lc.m {
		if k.side == side {
			w = max(w, v.w)
		}
	}
	lc.widest[side] = w
}

// applyEdit 在 side 那边增量分词收敛后精确作废脏行并平移下方缓存键：
// delta == 0 时只删 [at, dirtyEnd)（单行编辑 O(1) 不遍历 map）；
// delta != 0 时删 [at, dirtyEnd-delta) 并把 >= dirtyEnd-delta 的缓存键平移 delta。
func (lc *layoutCache) applyEdit(side, at, del, add, dirtyEnd int) {
	if len(lc.m) == 0 {
		return
	}
	delta := add - del
	wide := false
	defer func() {
		if wide {
			lc.rewiden(side)
		}
	}()
	if delta == 0 {
		if dirtyEnd-at <= 64 {
			for line := at; line < dirtyEnd; line++ {
				k := lineKey{side, line}
				if v, ok := lc.m[k]; ok {
					wide = wide || lc.isWidest(side, v)
					delete(lc.m, k)
				}
			}
			return
		}
		for k, v := range lc.m {
			if k.side == side && k.line >= at && k.line < dirtyEnd {
				wide = wide || lc.isWidest(side, v)
				delete(lc.m, k)
			}
		}
		return
	}
	oldCleanStart := dirtyEnd - delta
	type moved struct {
		k lineKey
		v *lineLayout
	}
	var shift []moved
	for k, v := range lc.m {
		if k.side != side {
			continue
		}
		if k.line >= at && k.line < oldCleanStart {
			wide = wide || lc.isWidest(side, v)
			delete(lc.m, k)
		} else if k.line >= oldCleanStart {
			delete(lc.m, k)
			k.line += delta
			shift = append(shift, moved{k, v})
		}
	}
	for _, m := range shift {
		lc.m[m.k] = m.v
	}
}

// restyle 是这一帧的字体、深浅色、制表符宽、括号的颜色和排的时候不一样：排好的扔掉，记下新的。
func (lc *layoutCache) restyle(s *Style) bool {
	tab := s.tabSize()
	if lc.font == s.Font && lc.theme == *s.Code && lc.tab == tab && slices.Equal(lc.brackColors, s.Brackets) {
		return false
	}
	lc.m, lc.widest, lc.font, lc.theme, lc.tab, lc.brackColors = nil, [2]float32{}, s.Font, *s.Code, tab, slices.Clone(s.Brackets)
	lc.glyphsReady, lc.shaped = false, nil
	return true
}

// peek 是排好的那一行，没排过为 nil（不排）。
func (lc *layoutCache) peek(side, line int) *lineLayout { return lc.m[lineKey{side, line}] }

// writeSpaces 用静态 spaces64 往 Builder 写入 n 个空格，零临时分配。
func writeSpaces(b *strings.Builder, n int) {
	for n > 0 {
		k := min(n, len(spaces64))
		b.WriteString(spaces64[:k])
		n -= k
	}
}

// expandTabs 把 segText 里的制表符按当前列 col 和制表宽 tab 展开成空格，返回展开后的字符串和新的列号。
// 不含 Tab 时直接返回原切片零拷贝；若整段都是行首 Tab 且总宽 ≤ 64，直接切 spaces64 零分配。
func expandTabs(b *strings.Builder, segText string, col, tab int, pureASCII bool) (string, int) {
	firstTab := strings.IndexByte(segText, '\t')
	if firstTab < 0 {
		if pureASCII {
			return segText, col + len(segText)
		}
		return segText, col + utf8.RuneCountInString(segText)
	}
	// 纯行首 Tab 零分配快路（Go 缩进极常见）
	if col%tab == 0 && firstTab == 0 {
		allTab := true
		for i := 1; i < len(segText); i++ {
			if segText[i] != '\t' {
				allTab = false
				break
			}
		}
		if allTab {
			n := len(segText) * tab
			if n <= len(spaces64) {
				return spaces64[:n], col + n
			}
		}
	}
	b.Reset()
	chunkStart := 0
	for i := 0; i < len(segText); {
		c := segText[i]
		if c == '\t' {
			if i > chunkStart {
				b.WriteString(segText[chunkStart:i])
			}
			n := tab - col%tab
			writeSpaces(b, n)
			col += n
			i++
			chunkStart = i
		} else if c < 0x80 {
			col++
			i++
		} else {
			_, w := utf8.DecodeRuneInString(segText[i:])
			col++
			i += w
		}
	}
	if chunkStart < len(segText) {
		b.WriteString(segText[chunkStart:])
	}
	return b.String(), col
}

// isASCIIBlank 判断非空切片是否全为空格或制表符（无可见字形，合并到相邻同字重/斜体段不影响像素输出）。
func isASCIIBlank(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return len(s) > 0
}

// isPrintableASCII 判断展开 Tab 后的 ASCII 串是否全为可打印字符（0x20..0x7e），排除控制字符对排字的影响。
func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// runsPlainStyle 判断所有样式段是否都是常规字重且非斜体。
func runsPlainStyle(runs []runSeg) bool {
	for _, r := range runs {
		if r.weight != 0 || r.italic {
			return false
		}
	}
	return true
}

// expandedASCIIOff 把纯 ASCII 原文字节偏移 off 换算成 Tab 展开后的偏移（等同第几个字）。
func expandedASCIIOff(off int, runes []int32, leadTabs, tab int) int {
	if runes != nil {
		return int(runes[off])
	}
	if off <= leadTabs {
		return off * tab
	}
	return leadTabs*tab + (off - leadTabs)
}

// line 排一行字：语法高亮的颜色、制表符展开成空格。排好的留着，留太多了优先淘汰远离当前行的一半，避免整表清空引起卡顿。
func (lc *layoutCache) line(side, line int, s *Style) *lineLayout {
	d := lc.d
	if lc.m == nil {
		lc.m = map[lineKey]*lineLayout{}
	} else if len(lc.m) > 4000 {
		for ek := range lc.m {
			if ek.line < line-500 || ek.line > line+500 {
				delete(lc.m, ek)
				if len(lc.m) <= 2000 {
					break
				}
			}
		}
		if len(lc.m) > 2000 {
			for ek := range lc.m {
				if ek.line < line-100 || ek.line > line+100 {
					delete(lc.m, ek)
					if len(lc.m) <= 2000 {
						break
					}
				}
			}
		}
	}
	k := lineKey{side, line}
	composing := side == 1 && d.compose != "" && d.sel.side == 1 && line == d.sel.b.line // 输入法拼着的字排进去，不留
	if l := lc.m[k]; l != nil && !composing {
		return l
	}
	src := clean(d.lines[side][line])
	if composing {
		o := min(d.sel.b.off, len(src))
		src = src[:o] + d.compose + src[o:]
	}
	ct := s.Code
	// 直接把词段与括号染色合并进复用缓冲 lc.runBuf，省掉中间 segs 切片分配并让单色行命中 ShapeText 快路。
	runs := lc.runBuf[:0]
	appendRun := func(start, end int, kind editor.TokenKind, tok bool, level int) {
		col := ct.Text
		weight := 0
		italic := false
		if tok {
			ts := ct.Tokens[kind]
			col, italic = ct.TokenColor(kind), ts.Italic
			if ts.Bold {
				weight = 600
			}
		}
		if level >= 0 && len(s.Brackets) > 0 {
			col = s.Brackets[level%len(s.Brackets)]
		}
		if n := len(runs); n > 0 {
			last := &runs[n-1]
			if last.col == col && last.weight == weight && last.italic == italic {
				last.end = end
				return
			}
			// 纯空白段无可见像素：字重与斜体相同时直接并入相邻段，减少 Span 数量并让缩进单色行命中 ShapeText 快路
			if weight == 0 && !italic && last.weight == 0 && !last.italic {
				if isASCIIBlank(src[start:end]) {
					last.end = end
					return
				}
				if isASCIIBlank(src[last.start:last.end]) {
					last.end = end
					last.col = col
					return
				}
			}
		}
		runs = append(runs, runSeg{start: start, end: end, col: col, weight: weight, italic: italic})
	}

	st, depth, ready := d.stateNow(side, line) // 这一帧没分到这一行：先不高亮，排好的不留
	at := 0
	if ready && d.lang != nil && d.lang.Tokenizer != nil {
		var toks []editor.Token
		toks, _ = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
		d.toks = toks
		marks := lc.markBuf[:0] // 括号：在哪、第几层，一对一对
		if len(s.Brackets) > 0 {
			d.walkBrackets(src, toks, depth, func(off, level int) { marks = append(marks, off, level) })
		}
		lc.markBuf = marks
		for _, t := range toks {
			if t.End <= at || t.End > len(src) {
				continue
			}
			for len(marks) > 0 && marks[0] < t.End { // 这个词里的括号单独一段
				if marks[0] > at {
					appendRun(at, marks[0], t.Kind, true, -1)
				}
				appendRun(marks[0], marks[0]+1, t.Kind, true, marks[1])
				at, marks = marks[0]+1, marks[2:]
			}
			if t.End > at {
				appendRun(at, t.End, t.Kind, true, -1)
			}
			at = t.End
		}
		for len(marks) > 0 { // 词后面没分到词的括号
			if marks[0] > at {
				appendRun(at, marks[0], 0, false, -1)
			}
			appendRun(marks[0], marks[0]+1, 0, false, marks[1])
			at, marks = marks[0]+1, marks[2:]
		}
	}
	if len(runs) == 0 || at < len(src) {
		appendRun(at, len(src), 0, false, -1)
	}
	lc.runBuf = runs

	// 单遍扫描检查纯 ASCII 与行首 Tab：满足条件时跳过 runes 切片分配（0 B），否则只分配半宽 []int32。
	tab := s.tabSize()
	leadTabs := 0
	for leadTabs < len(src) && src[leadTabs] == '\t' {
		leadTabs++
	}
	pureASCII := true
	hasMidTab := false
	// 两样都知道了才停：先碰到非 ASCII 就停会漏掉后面的 Tab（"中文\tx"），Tab 不展开，和下面按制表宽算的 runes 对不上
	for i := leadTabs; i < len(src) && (pureASCII || !hasMidTab); i++ {
		c := src[i]
		if c == '\t' {
			hasMidTab = true
		} else if c >= 0x80 {
			pureASCII = false
		}
	}
	var runes []int32
	bidi := false
	if !pureASCII || hasMidTab || leadTabs > math.MaxInt16 || tab > math.MaxInt16 {
		runes = make([]int32, len(src)+1)
		col, units := 0, int32(0)
		for i := 0; i < len(src); {
			c := src[i]
			if c < 0x80 {
				runes[i] = units
				if c == '\t' {
					n := tab - col%tab
					col += n
					units += int32(n)
				} else {
					col++
					units++
				}
				i++
				continue
			}
			r, w := utf8.DecodeRuneInString(src[i:])
			if !bidi && isBidiRune(r) {
				bidi = true
			}
			for j := range w {
				runes[i+j] = units
			}
			col++
			units++
			i += w
		}
		runes[len(src)] = units
	}

	f := s.Font
	var ww float32
	if d.wrap.on {
		ww = d.wrap.wrapW[side]
	}

	var b strings.Builder
	var tl textLayout
	var glyphRuns []colorGlyphRun
	var glyphBase float32
	var colorAt func(int) (style.Color, bool)
	fg := ct.Text
	hasAnyTab := leadTabs > 0 || hasMidTab
	if len(runs) == 1 {
		// 单段同色快路：走 ShapeText，画的时候不用逐字问颜色
		r := runs[0]
		if r.weight != 0 {
			f.Weight = r.weight
		}
		if r.italic {
			f.Italic = true
		}
		txt := src[r.start:r.end]
		if hasAnyTab {
			txt, _ = expandTabs(&b, txt, 0, tab, pureASCII)
		}
		tl = shapeText(txt, f, s.lineHeight(), ww)
		fg = r.col
	} else {
		// 多色普通样式单行纯 ASCII 快路：整行用 ShapeText 保留几何与光标信息，
		// 再用一次 wui.Shape(fullTxt, f) 按色切分字形段并与整行 Caret 校验；一致时绘制直接调 p.Glyphs 零分配。
		if !d.wrap.on && !bidi && pureASCII && runsPlainStyle(runs) {
			fullTxt := src
			if hasAnyTab {
				fullTxt, _ = expandTabs(&b, src, 0, tab, true)
			}
			if isPrintableASCII(fullTxt) {
				cand := shapeText(fullTxt, f, s.lineHeight(), 0)
				if cand.n == 1 && !cand.rtl {
					allGlyphs := wui.Shape(fullTxt, f)
					grs := make([]colorGlyphRun, 0, len(runs))
					gi := 0
					prevCluster := 0
					ok := true
					for _, r := range runs {
						e0 := expandedASCIIOff(r.start, runes, leadTabs, tab)
						e1 := expandedASCIIOff(r.end, runes, leadTabs, tab)
						for gi < len(allGlyphs) && allGlyphs[gi].Cluster < e0 {
							if allGlyphs[gi].Cluster+allGlyphs[gi].Runes > e0 {
								ok = false
								break
							}
							gi++
						}
						if !ok {
							break
						}
						startG := gi
						for gi < len(allGlyphs) && allGlyphs[gi].Cluster < e1 {
							g := allGlyphs[gi]
							if g.RTL || g.Runes <= 0 || g.Cluster < prevCluster || g.Cluster+g.Runes > e1 {
								ok = false
								break
							}
							prevCluster = g.Cluster
							gi++
						}
						if !ok {
							break
						}
						sub := allGlyphs[startG:gi]
						// 去掉段头尾空格：空格无可见字形，且 u0/u1 仍通过整行 cand.Caret 精确定位。
						u0, u1 := e0, e1
						for u0 < u1 && fullTxt[u0] == ' ' {
							u0++
						}
						for u1 > u0 && fullTxt[u1-1] == ' ' {
							u1--
						}
						for len(sub) > 0 && sub[0].Runes == 1 && fullTxt[sub[0].Cluster] == ' ' {
							sub = sub[1:]
						}
						for len(sub) > 0 && sub[len(sub)-1].Runes == 1 && fullTxt[sub[len(sub)-1].Cluster] == ' ' {
							sub = sub[:len(sub)-1]
						}
						if u0 >= u1 {
							if len(sub) != 0 {
								ok = false
								break
							}
							continue
						}
						if len(sub) == 0 || sub[0].Cluster != u0 || sub[len(sub)-1].Cluster+sub[len(sub)-1].Runes != u1 {
							ok = false
							break
						}
						x0 := sub[0].X
						last := sub[len(sub)-1]
						segAdv := (last.X + last.Advance) - x0
						wantX0 := cand.Caret(u0).X
						wantW := cand.Caret(u1).X - wantX0
						if math.Abs(float64(x0-wantX0)) > 0.1 || math.Abs(float64(segAdv-wantW)) > 0.1 {
							ok = false
							break
						}
						for i := range sub {
							sub[i].X -= x0
						}
						col := r.col
						if col.A == 0 {
							col = fg
						}
						grs = append(grs, colorGlyphRun{gs: sub, x: x0, col: col})
					}
					if ok && len(grs) > 0 {
						tl = cand
						glyphRuns = grs
						glyphBase = cand.base
					}
				}
			}
		}
		if !tl.ok() {
			spans := lc.spanBuf[:0]
			cols := make([]runeColor, 0, len(runs))
			col, end := 0, 0
			for _, r := range runs {
				txt := src[r.start:r.end]
				if hasAnyTab {
					txt, col = expandTabs(&b, txt, col, tab, pureASCII)
				}
				sp := wui.Span{Text: txt}
				if r.weight != 0 || r.italic {
					sp.Style = style.Of(style.FontWeight(style.Weight(r.weight)), style.Italic(r.italic))
				}
				spans = append(spans, sp)
				end += utf8.RuneCountInString(txt)
				cols = append(cols, runeColor{end: end, col: r.col})
			}
			tl = shapeSpans(spans, f, s.lineHeight(), ww)
			colorAt = runeColors(cols)
			clear(spans) // 清除 Text 引用，避免缓冲长期钉住旧行字符串
			lc.spanBuf = spans[:0]
		}
	}

	w, th := tl.w, tl.h
	n := 1
	if d.wrap.on {
		n = max(1, tl.n)
	}
	l := &lineLayout{
		l:         tl,
		runes:     runes,
		glyphRuns: glyphRuns,
		glyphBase: glyphBase,
		colorAt:   colorAt,
		fg:        fg,
		w:         w,
		lt:        th / float32(n),
		n:         n,
		srcLen:    int32(len(src)),
		leadTabs:  int16(min(leadTabs, math.MaxInt16)),
		tab:       int16(min(tab, math.MaxInt16)),
		bidi:      bidi,
	}
	if !composing && ready {
		lc.m[k] = l
		if d.wrap.on && n != d.wrap.estimate(side, line, s) { // 估的不对：tops 按排出来的单行改
			d.wrap.shaped(side, line, s)
		}
	}
	lc.widest[side] = max(lc.widest[side], w)
	return l
}
