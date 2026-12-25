package ged

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/words"
)

// TestEditKeepsLinesBelow：改了字，分词状态和从头算的一样（块注释开了、关了也是）；颜色没变的行不重排，只挪行号。
func TestEditKeepsLinesBelow(t *testing.T) {
	lines := make([]string, 0, 120)
	lines = append(lines, "package p", "")
	for i := range 25 {
		lines = append(lines,
			fmt.Sprintf("func f%d() {", i),
			"\tx := (1 + 2)",
			"\ty := x * 3",
			"}",
		)
	}
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	lang := editor.LanguageFor("main.go")
	th := DefaultTheme(wui.LightTheme())
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Brackets: []style.Color{th.Added, th.Modified}}

	d := NewEditor()
	d.SetBuffer(buf, lang)
	d.stateAt(1, len(d.lines[1])) // 全量预热
	for i := range d.lines[1] {
		d.cache.line(1, i, &st)
	}

	checkMatchesFresh := func(label string) {
		t.Helper()
		ref := NewEditor()
		ref.setLines(d.lines[1], d.lines[1], lang)
		ref.stateAt(1, len(d.lines[1]))
		// d.states[1] 可能只算到已收敛或截断前缀，但所有已存条目必须与从头分词逐项一致
		if len(d.states[1]) != len(d.depths[1]) {
			t.Fatalf("%s：states(%d) 与 depths(%d) 长度不等", label, len(d.states[1]), len(d.depths[1]))
		}
		for i := range d.states[1] {
			if d.states[1][i] != ref.states[1][i] || d.depths[1][i] != ref.depths[1][i] {
				t.Fatalf("%s：第 %d 行不一致：got=(%d,%d) want=(%d,%d)",
					label, i, d.states[1][i], d.depths[1][i], ref.states[1][i], ref.depths[1][i])
			}
		}
	}

	// 1) 单行普通编辑：状态立即收敛，仅作废第 11 行缓存，10 与 12 行保留
	d.sel = selection{side: 1, a: pos{11, 2}, b: pos{11, 2}}
	d.typeText(&st, "a", editTyping)
	if d.cache.peek(1, 11) != nil {
		t.Error("改动的第 11 行缓存应失效")
	}
	if d.cache.peek(1, 10) == nil || d.cache.peek(1, 12) == nil {
		t.Error("状态收敛后相邻未改行 10 / 12 的排版缓存应保留")
	}
	checkMatchesFresh("单行收敛编辑")

	// 2) 插入换行（增行且状态收敛）：下方缓存键平移 +1
	belowLayout := d.cache.peek(1, 20)
	d.sel = selection{side: 1, a: pos{11, 3}, b: pos{11, 3}}
	d.typeText(&st, "\n\tz := 9", editOther)
	if d.cache.peek(1, 21) != belowLayout {
		t.Error("插入一行后下方第 20 行缓存未平移到第 21 行")
	}
	checkMatchesFresh("插入换行收敛")

	// 3) 跨行块注释：下面的行颜色都变了
	d.sel = selection{side: 1, a: pos{5, 0}, b: pos{5, 0}}
	d.typeText(&st, "/* ", editOther)
	if d.cache.peek(1, 30) != nil {
		t.Error("块注释未收敛时下方缓存应被作废")
	}
	checkMatchesFresh("未收敛块注释")

	// 都算好以后在下面几行关掉块注释
	d.stateAt(1, len(d.lines[1]))
	for i := range d.lines[1] {
		d.cache.line(1, i, &st)
	}
	d.sel = selection{side: 1, a: pos{8, 0}, b: pos{8, 0}}
	d.typeText(&st, "*/ ", editOther)
	checkMatchesFresh("关闭块注释后")

	// 4) Diff 就地编辑新边：旧边缓存完好，新边增量收敛
	oldLines := slices.Clone(lines)
	newBuf := text.NewBuffer(strings.Join(lines, "\n"))
	df := NewDiff()
	df.setLines(oldLines, text.Lines(newBuf), lang)
	df.stateAt(0, len(oldLines))
	df.stateAt(1, len(oldLines))
	for i := range 30 {
		df.cache.line(0, i, &st)
		df.cache.line(1, i, &st)
	}
	oldL15 := df.cache.peek(0, 15)
	newL15 := df.cache.peek(1, 15)
	modLines := slices.Clone(oldLines)
	modLines[10] = "\tx := (1 + 99)"
	df.setLines(oldLines, modLines, df.lang)
	if df.cache.peek(0, 15) != oldL15 {
		t.Error("Diff 编辑新边不应作废旧边缓存")
	}
	if df.cache.peek(1, 10) != nil {
		t.Error("Diff 新边被改行缓存应作废")
	}
	if df.cache.peek(1, 15) != newL15 {
		t.Error("Diff 新边状态收敛后下方第 15 行缓存应保留")
	}
}

// TestLineOffsets：原文的字节和排出来的字互相换算（Tab 展开、中文、表情、从右到左的字），盖着一段字的几块。
func TestLineOffsets(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	lang := editor.LanguageFor("main.go")
	cases := []struct {
		src string
		tab int
	}{
		{"", 4},
		{"hello world 123", 4},
		{"\t\treturn value + 1", 4},
		{"\t\t\tabcdef", 3},
		{"\t\tabc", 1},
		{"\ta\tb\tc", 4},
		{"\t// 中文注释 😀 test", 4},
		{"// 中文注释 😀 test", 4},
		{"\t// مرحبا world", 4},
		{"bad \xff\xfe bytes", 4},
	}

	refRunes := func(src string, tab int) []int {
		out := make([]int, len(src)+1)
		col, units := 0, 0
		for i := 0; i < len(src); {
			r, w := utf8.DecodeRuneInString(src[i:])
			for j := range w {
				out[i+j] = units
			}
			if r == '\t' {
				n := tab - col%tab
				col, units = col+n, units+n
			} else {
				col++
				units += 1
			}
			i += w
		}
		out[len(src)] = units
		return out
	}
	refByteAt := func(u16 []int, idx int) int {
		b := 0
		for b < len(u16) && u16[b] < idx {
			b++
		}
		if b >= len(u16) {
			return len(u16) - 1
		}
		if u16[b] > idx && b > 0 {
			p := b - 1
			for p > 0 && u16[p-1] == u16[p] {
				p--
			}
			if idx-u16[p] < u16[b]-idx {
				return p
			}
		}
		return b
	}

	for _, tc := range cases {
		d := NewEditor()
		d.setLines([]string{tc.src}, []string{tc.src}, lang)
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Tab: tc.tab}
		d.cache.restyle(&st)
		d.stateAt(1, 1)
		l := d.cache.line(1, 0, &st)

		ref := refRunes(tc.src, tc.tab)
		for off := -2; off <= len(tc.src)+2; off++ {
			clamped := min(max(off, 0), len(tc.src))
			if got := l.runeAt(off); got != ref[clamped] {
				t.Fatalf("%q：runeAt(%d) = %d，要 %d", tc.src, off, got, ref[clamped])
			}
		}
		maxU := ref[len(ref)-1]
		for idx := -2; idx <= maxU+3; idx++ {
			if got, want := l.byteAt(idx), refByteAt(ref, idx); got != want {
				t.Fatalf("%q：byteAt(%d) = %d，要 %d（ref=%v）", tc.src, idx, got, want, ref)
			}
		}
		a, b := runeFloor(tc.src, 1), runeFloor(tc.src, len(tc.src)-1)
		rs := l.rects(a, b, 100, 20, 18)
		if len(rs) == 0 != (a >= b) {
			t.Errorf("%q：%d 到 %d 盖着 %v", tc.src, a, b, rs)
		}
		for _, r := range rs {
			if r.X < 100 || r.X+r.W > 100+l.w+0.5 || r.Y != 20 || r.H != 18 {
				t.Errorf("%q：一块 %v 不在这一行里（宽 %v）", tc.src, r, l.w)
			}
		}
		if from, to := l.caretAt(a, 100, 20, 18), l.caretAt(b, 100, 20, 18); len(rs) == 1 &&
			(math.Abs(float64(rs[0].X-from.X)) > 0.05 || math.Abs(float64(rs[0].X+rs[0].W-to.X)) > 0.05) {
			t.Errorf("%q：盖着 %v，光标在 %v 和 %v", tc.src, rs[0], from, to)
		}
	}
}

// TestWordScanMatchesWords：从哪个字上双击、往左 / 右一个词，都和从行头一个词一个词（words.End）切出来的一样。
func TestWordScanMatchesWords(t *testing.T) {
	split := func(src string) (out []Span) {
		for at := 0; at < len(src); {
			end := words.End(src, at)
			out = append(out, Span{Start: at, End: end})
			at = end
		}
		return out
	}
	refWordAt := func(src string, off int) (int, int, bool) {
		for _, tk := range split(src) {
			if off >= tk.Start && off < tk.End {
				return tk.Start, tk.End, true
			}
		}
		return off, off, false
	}
	refWordLeft := func(src string, off int) int {
		ts := split(src)
		for i := len(ts) - 1; i >= 0; i-- {
			tk := ts[i]
			if tk.Start >= off {
				continue
			}
			if isSpace(src[tk.Start:tk.End]) && i > 0 && tk.Start > 0 {
				continue
			}
			return tk.Start
		}
		return 0
	}
	refWordRight := func(src string, off int) int {
		for _, tk := range split(src) {
			if tk.End <= off {
				continue
			}
			if isSpace(src[tk.Start:tk.End]) && tk.End < len(src) {
				continue
			}
			return tk.End
		}
		return len(src)
	}

	samples := []string{
		"",
		"   ",
		"\t\t",
		"foo",
		"  foo_bar123   baz  ",
		"\treturn fmt.Errorf(\"err: %v\", x) // 中文注释😀",
		"a..b(c, d)[0] + 1",
		"你好世界 hello_world  \r",
		"foo(func() { x := []int{1, 2}[:1] });",
		"把购物车里的价钱加起来，然后保存。",
		"   \u00a0foo\u00a0bar   ",
		strings.Repeat("alpha_123 + beta(x, y); ", 200),
	}

	d := NewEditor()
	for _, src := range samples {
		d.lines = [2][]string{{src}, {src}}
		csrc := clean(src)
		// 逐字节位置（含多字节中间）测试 wordAt
		for off := 0; off <= len(csrc); off++ {
			got := d.wordAt(1, pos{0, off})
			wa, wb, _ := refWordAt(csrc, off)
			if got.a.off != wa || got.b.off != wb {
				t.Fatalf("wordAt(%q, %d) = [%d,%d)，要 [%d,%d)", src, off, got.a.off, got.b.off, wa, wb)
			}
		}
		// 逐字符边界测试 wordLeft / wordRight
		for off := 1; off <= len(src); off++ {
			if off < len(src) && !utf8.RuneStart(src[off]) {
				continue
			}
			if got, want := d.wordLeft(pos{0, off}, false).off, refWordLeft(src, off); got != want {
				t.Fatalf("wordLeft(%q, %d) = %d，要 %d", src, off, got, want)
			}
		}
		for off := 0; off < len(src); off++ {
			if !utf8.RuneStart(src[off]) {
				continue
			}
			if got, want := d.wordRight(pos{0, off}, false).off, refWordRight(src, off); got != want {
				t.Fatalf("wordRight(%q, %d) = %d，要 %d", src, off, got, want)
			}
		}
	}
}

// TestFindWhileEditing：不分大小写找；开着查找条改字，找到的几处和重新找一遍的一样。
func TestFindWhileEditing(t *testing.T) {
	hays := []string{
		"",
		"Hello World",
		"aaAAbbBBccCC",
		"func ProcessValue(VALUE int) { return value + 1 }",
		"中文FooBar混合FOO",
		"---foo---FOO---",
	}
	needles := []string{"", "h", "hello", "WORLD", "value", "FOO", "---", "中文foo", "missing", "verylongneedleexceedinghay"}
	for _, h := range hays {
		fh := foldASCII(h)
		for _, nd := range needles {
			low := foldASCII(nd)
			if got, want := indexFoldASCII(h, low), strings.Index(fh, low); got != want {
				t.Fatalf("indexFoldASCII(%q, %q) = %d，要 %d", h, low, got, want)
			}
		}
	}

	src := "alpha foo beta\nFOO bar\nno hit here\nfoo FOO foo\ntail foo"
	buf := text.NewBuffer(src)
	d := NewEditor()
	d.SetBuffer(buf, nil)
	d.Find.Open = true
	d.search.Set("foo")
	s := &Style{Buf: buf}

	assertSync := func(step string) {
		t.Helper()
		gotMatches := slices.Clone(d.search.matches)
		gotAt := d.search.at
		d.search.run()
		if !slices.Equal(gotMatches, d.search.matches) {
			t.Fatalf("%s：matches 不一致\n得到 %v\n要   %v", step, gotMatches, d.search.matches)
		}
		for side := range 2 {
			if !slices.Equal(gotAt[side], d.search.at[side]) {
				t.Fatalf("%s：at[%d] = %v，要 %v", step, side, gotAt[side], d.search.at[side])
			}
		}
	}

	// 1) 同行编辑不改变命中数
	d.replace(s, pos{0, 0}, pos{0, 5}, "ALPHA", editTyping)
	assertSync("同行命中数不变")
	// 2) 同行新增命中
	d.replace(s, pos{2, 0}, pos{2, 0}, "FOO ", editTyping)
	assertSync("同行新增命中")
	// 3) 同行删掉命中
	d.replace(s, pos{1, 0}, pos{1, 3}, "baz", editTyping)
	assertSync("同行删除命中")
	// 4) 插入多行（含新命中，平移下方所有命中与索引）
	d.replace(s, pos{1, 3}, pos{1, 3}, "\nfoo mid\nFOO mid2", editOther)
	assertSync("插入多行")
	// 5) 删除跨多行
	d.replace(s, pos{1, 0}, pos{4, 0}, "", editOther)
	assertSync("删除跨多行")
}

// TestRowOfAndHunkNav：RowOf、HunkNav.AtLine、HunkNav.Current 和一行行找的一样。
func TestRowOfAndHunkNav(t *testing.T) {
	var old, cur []string
	for i := range 160 {
		s := fmt.Sprintf("line %03d", i)
		old = append(old, s)
		switch {
		case i == 10 || i == 11:
			cur = append(cur, "changed "+s)
		case i >= 40 && i < 45:
			// 纯删除
		case i == 80:
			cur = append(cur, s, "added1", "added2", "added3")
		case i >= 120 && i < 123:
			cur = append(cur, "mod "+s)
			if i == 122 {
				cur = append(cur, "extra_add")
			}
		default:
			cur = append(cur, s)
		}
	}

	refRowOf := func(d *Diff, line float64) float64 {
		l := max(int(line), 0)
		frac := max(line-float64(l), 0)
		i := d.nrows()
		for k := range d.nrows() {
			if d.row(k).New >= l {
				i = k
				break
			}
		}
		if i >= d.nrows() || d.row(i).New != l {
			frac = 0
		}
		t0, t1 := d.wrap.etop(i), d.wrap.etop(min(i+1, d.nrows()))
		return float64(t0) + min(frac, 1)*float64(t1-t0)
	}
	refAtLine := func(hn *HunkNav, side, line int) int {
		for i, h := range hn.list {
			s, e := h.OldStart, h.OldEnd
			if side == 1 {
				s, e = h.NewStart, h.NewEnd
			}
			if e > line || s >= line {
				return i
			}
		}
		return len(hn.list) - 1
	}

	for _, unified := range []bool{false, true} {
		for _, full := range []bool{false, true} {
			d := NewDiff()
			d.SetLayout(layoutOf(unified))
			d.Collapse().SetFull(full)
			d.setLines(old, cur, nil)
			d.lh, d.h = 20, 200

			for l := 0; l <= len(cur)+2; l++ {
				for _, frac := range []float64{0, 0.5} {
					v := float64(l) + frac
					if got, want := d.Viewport().RowOf(v), refRowOf(d, v); got != want {
						t.Fatalf("unified=%v full=%v RowOf(%.1f) = %v，要 %v", unified, full, v, got, want)
					}
				}
			}
			for side := range 2 {
				for l := -1; l <= max(len(old), len(cur))+2; l++ {
					if got, want := d.HunkNav().AtLine(side, l), refAtLine(d.HunkNav(), side, l); got != want {
						t.Fatalf("unified=%v full=%v AtLine(%d,%d) = %d，要 %d", unified, full, side, l, got, want)
					}
				}
			}
			d.nav.cur = -1
			for row := 0; row < d.nrows(); row++ {
				d.ScrollY = float32(row) * d.lh
				gotCur, gotIn := d.HunkNav().Current()
				top := row
				bottom := d.wrap.rowIndex(int((d.ScrollY + d.h) / d.lh))
				wantCur := -1
				for i, r := range d.nav.row {
					if r > top+Context {
						break
					}
					wantCur = i
				}
				if wantCur < 0 && d.nav.row[0] < bottom { // 前面一处都没有，第一处看得见：就是它
					wantCur = 0
				}
				wantIn := wantCur >= 0 && d.nav.end[wantCur] > top && d.nav.row[wantCur] < bottom
				if gotCur != wantCur || gotIn != wantIn {
					t.Fatalf("unified=%v full=%v row=%d Current()=(%d,%v)，要 (%d,%v)", unified, full, row, gotCur, gotIn, wantCur, wantIn)
				}
			}
		}
	}
}

// TestTransposeAndEnclosing：对调两个字（一个字的行不动，中文也行）；包着光标的那对括号。
func TestTransposeAndEnclosing(t *testing.T) {
	// 单字符（ASCII / 中文）不交换，双字符中文正常交换
	for _, tc := range []struct {
		in, want string
	}{
		{"|", "|"},
		{"a|", "a|"},
		{"你|", "你|"},
		{"你|好", "好你|"},
		{"你好|", "好你|"},
	} {
		d, s := cursorsState(t, tc.in)
		d.transpose(s, d.sel.b)
		if got := cursorsText(d); got != tc.want {
			t.Errorf("transpose(%q) = %q，要 %q", tc.in, got, tc.want)
		}
	}
	d, _ := cursorsState(t, "f([a + {b, 中文|}])")
	open, closeP, ok := d.enclosing(d.sel.b)
	if !ok || d.lines[1][open.line][open.off] != '{' || d.lines[1][closeP.line][closeP.off] != '}' {
		t.Fatalf("enclosing 结果不对：open=%v close=%v ok=%v", open, closeP, ok)
	}
}

// TestTabAfterNonASCII：行里先有非 ASCII、后面才有 Tab（"// 中文\tx"）也按制表宽展开成空格，
// 和光标位置的换算（按制表宽算列）一致；以前扫到第一个非 ASCII 就停，Tab 原样进排版，宽度、光标、点击全错位。
func TestTabAfterNonASCII(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	lang := editor.LanguageFor("main.go")
	width := func(src string) float32 {
		d := NewEditor()
		d.setLines([]string{src}, []string{src}, lang)
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Tab: 4}
		d.cache.restyle(&st)
		d.stateAt(1, 1)
		w := d.cache.line(1, 0, &st).l.w
		return w
	}
	for _, c := range [][2]string{
		{"中文\tx", "中文  x"},                       // 单色一段
		{"x := 1 // 中文\tx", "x := 1 // 中文    x"}, // 几段颜色；"中文"后在第 12 列
	} {
		if got, want := width(c[0]), width(c[1]); math.Abs(float64(got-want)) > 0.05 {
			t.Errorf("%q 宽 %v，要和 %q 一样 %v", c[0], got, c[1], want)
		}
	}
}

// TestColorRuns：一行按词分段，一样颜色、字重的并成一段；括号单独一段、按层上色；关键字可以是粗体；没有高亮的整行一段。
func TestColorRuns(t *testing.T) {
	th := *DefaultTheme(wui.LightTheme())
	th.Tokens[editor.TokenKeyword].Bold = true
	st := Style{Code: &th, Brackets: []style.Color{th.Added, th.Modified}}
	d := NewEditor()
	src := "return f((1)) // ok"
	d.setLines([]string{src}, []string{src}, editor.LanguageFor("a.go"))
	runs, ok := d.colorRuns(1, 0, src, &st)
	if !ok || len(runs) == 0 || runs[0] != (colorRun{end: len("return"), col: th.TokenColor(editor.TokenKeyword), bold: true}) {
		t.Fatalf("关键字那段：%+v %v", runs, ok)
	}
	at := 0
	look := make([]colorRun, len(src)) // 每个字节是哪段
	for _, r := range runs {
		if r.end <= at {
			t.Fatalf("段没往后走：%+v", runs)
		}
		for ; at < r.end; at++ {
			look[at] = r
		}
	}
	if at != len(src) {
		t.Fatalf("分到第 %d 个字节，一共 %d 个", at, len(src))
	}
	open := strings.Index(src, "((")
	for off, want := range map[int]style.Color{open: th.Added, open + 1: th.Modified, open + 3: th.Modified, open + 4: th.Added, len(src) - 1: th.TokenColor(editor.TokenComment)} {
		if look[off].col != want {
			t.Errorf("第 %d 个字节 %q 的颜色 %v，要 %v", off, src[off], look[off].col, want)
		}
	}
	d.setLines([]string{src}, []string{src}, nil)
	if runs, ok := d.colorRuns(1, 0, src, &st); !ok || !slices.Equal(runs, []colorRun{{end: len(src), col: th.Text}}) {
		t.Errorf("没有高亮：%+v %v", runs, ok)
	}
}

// 行尾的空格也占地方：光标走到它们后面，选中的底色盖住它们（没有语法的整行一种颜色，也一样）。
func TestTrailingBlanks(t *testing.T) {
	_, d, _ := editable(t, "word\nword  \t\n")
	end := len("word  \t")
	word, _ := d.CharBox(1, 4)
	last, ok := d.CharBox(1, end)
	if want := word.X + 4*word.W; !ok || last.X < want-1 || last.X > want+1 {
		t.Errorf("行尾的空格后面的光标在 x=%v，该在 %v（四格以后）", last.X, want)
	}
	l := d.cache.line(1, 1, &d.style)
	if rs := l.rects(4, end, 0, 0, 20); len(rs) != 1 || rs[0].W < 3.5*word.W {
		t.Errorf("行尾的空格选中的底色是 %v", rs)
	}
}

// 排好的行：制表符宽变了重排；留太多时扔掉远的、留着附近的；换了语言、换了内容，小地图重画。
func TestLayoutCacheDrops(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	buf := text.NewBuffer(strings.Repeat("\tfoo\n", 50))
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Tab: 4, Buf: buf}
	if !d.cache.restyle(&st) {
		t.Fatal("首次 restyle 应返回 true")
	}
	if d.cache.restyle(&st) {
		t.Fatal("未变化时 restyle 应返回 false")
	}
	st.Tab = 2
	if !d.cache.restyle(&st) {
		t.Fatal("Tab 变化后 restyle 应返回 true")
	}

	// 填充超过上限的缓存，访问第 2500 行应保留附近条目而不整表清空；自动换行时留得多（上面的行高靠它）
	d2 := NewEditor()
	lines := make([]string, 5000)
	for i := range lines {
		lines[i] = "x"
	}
	d2.setLines(lines, lines, d2.lang)
	for _, wrap := range []bool{false, true} {
		d2.wrap.on = wrap
		d2.cache.m = make(map[lineKey]*lineLayout, 4050)
		sentinel := &lineLayout{}
		for i := range 4050 {
			d2.cache.m[lineKey{1, i}] = sentinel
		}
		delete(d2.cache.m, lineKey{1, 2500})
		d2.cache.line(1, 2500, &st)
		if n, most := len(d2.cache.m), d2.cache.most(); n == 0 || n > most/2+1 {
			t.Errorf("换行 %v：部分淘汰后大小 = %d，应在 (0, %d]", wrap, n, most/2+1)
		}
		if d2.cache.peek(1, 2501) == nil {
			t.Errorf("换行 %v：当前行附近缓存被误清", wrap)
		}
	}

	// 小地图缓存在语言变化和 !keep 时清空
	d.mm.lines = map[int]mmLine{0: {src: "x"}}
	d.SetBuffer(buf, editor.LanguageFor("a.py"))
	if d.mm.lines != nil {
		t.Error("语言变化后 d.mm.lines 应清空")
	}
	d.mm.lines = map[int]mmLine{0: {src: "x"}}
	d.aligned = nil
	d.setLines([]string{"other"}, []string{"other"}, d.lang)
	if d.mm.lines != nil {
		t.Error("!keep 后 d.mm.lines 应清空")
	}
}

// 跳到屏幕外很靠右的地方：横着也滚过去。
func TestSelectionScrollsSideways(t *testing.T) {
	d := NewEditor()
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = strings.Repeat("x", 200)
	}
	d.setLines(lines, lines, d.lang)
	d.lh, d.h = 20, 200
	d.reveal = false
	d.SetSelection(Range{AL: 80, AO: 150, BL: 80, BO: 150}, true)
	if !d.reveal {
		t.Error("SetSelection 滚到屏幕外时应置 d.reveal = true")
	}
}

// 诊断、行尾的淡字不按顺序给、跨好几行也画得出来。
func TestDecorationsAnyOrder(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	d := NewEditor()
	d.SetBuffer(text.NewBuffer("line0\nline1\nline2\nline3\nline4\n"), editor.LanguageFor("a.go"))
	st := Style{
		Code: th,
		Font: wui.Font{Family: "monospace", Size: 13},
		Squiggles: []Squiggle{
			{Range: Range{AL: 3, AO: 0, BL: 3, BO: 4}, Color: th.Modified},
			{Range: Range{AL: 0, AO: 0, BL: 4, BO: 4}, Color: th.Deleted}, // 跨全部行的重叠诊断（乱序放在后面）
			{Range: Range{AL: 1, AO: 1, BL: 2, BO: 3}, Color: th.Modified},
		},
		Notes: []Note{
			{Line: 3, Text: "later"},
			{Line: 1, Text: "earlier"},
		},
	}
	tt := mounted(d, func() Style { return st }, 400, 200)
	tt.Frame()
}

// TrimCaches 只放掉排好的字、小地图、对齐：滚动、选区、折叠、查找都留着，下一帧照样画。
func TestTrimCachesKeepsView(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	buf := text.NewBuffer("func f() {\n\tx := (1 + 2)\n\ty := 3\n}\n" + strings.Repeat("var pad = 0\n", 40))
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Minimap: true}
	tt := mounted(d, func() Style { return st }, 600, 200)
	d.fold.fold(0)
	d.ScrollY = 24
	d.sel = selection{side: 1, a: pos{0, 2}, b: pos{0, 5}}
	d.Find.Open, d.Find.Text = true, "func"
	for range 2 {
		tt.Frame()
		if len(d.cache.m) == 0 || len(d.mm.lines) == 0 {
			t.Fatalf("画过以后没有留下排好的：%d 行、小地图 %d 行", len(d.cache.m), len(d.mm.lines))
		}
		TrimCaches(d)
		if d.cache.m != nil || d.mm.lines != nil {
			t.Errorf("TrimCaches 没放掉：%d 行、小地图 %d 行", len(d.cache.m), len(d.mm.lines))
		}
		if d.ScrollY != 24 || d.sel.a != (pos{0, 2}) || d.sel.b != (pos{0, 5}) || !d.fold.has(0) || !d.Find.Open || d.Find.Text != "func" {
			t.Errorf("TrimCaches 动了别的：scroll=%v sel=%v fold=%v find=%+v", d.ScrollY, d.sel, d.fold.folded, d.Find)
		}
	}
	TrimCaches(nil) // 没有视图也行
}

// 换字号以后最宽的行按新字号重新算，不沿用旧的。
func TestRestyleResetsWidest(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	buf := text.NewBuffer("\t" + strings.Repeat("wideToken ", 20) + "\n")
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))

	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 20}, Tab: 8, Buf: buf}
	d.cache.restyle(&st)
	d.cache.line(1, 0, &st)
	if d.cache.widest[1] <= 0 {
		t.Fatalf("排版后 widest[1] 应大于 0，得 %v", d.cache.widest)
	}
	oldWidest := d.cache.widest[1]

	// 换小字号：restyle 必须清零 widest，重新排版后不再沿用旧的最大宽
	st.Font.Size = 10
	if !d.cache.restyle(&st) {
		t.Fatal("字号变化后 restyle 应返回 true")
	}
	if d.cache.widest != ([2]float32{}) {
		t.Fatalf("restyle 后 widest 未清零：%v", d.cache.widest)
	}
	d.cache.line(1, 0, &st)
	if d.cache.widest[1] <= 0 || d.cache.widest[1] >= oldWidest {
		t.Fatalf("缩小字号后 widest[1]=%v，应小于旧值 %v", d.cache.widest[1], oldWidest)
	}
}

// 在最宽的那行中间打字：横着滚的位置不动（光标不跳到最右边）；那行删短了，能横着滚多远跟着缩回来。
func TestWidestAfterEdit(t *testing.T) {
	tt, d, b := editable(t, "short\n"+strings.Repeat("word ", 100)+"\nshort\n")
	d.focus = true
	d.PlaceCaret(1, 250)
	tt.Frame()
	d.scrollX = [2]float32{1750, 1750}
	tt.Frame()
	at, _ := d.CharBox(1, 250)
	tt.Type("x")
	tt.Frame()
	if d.scrollX[1] != 1750 {
		t.Errorf("在长行中间打了一个字，横着从 1750 滚到了 %v", d.scrollX[1])
	}
	if now, _ := d.CharBox(1, 250); now.X != at.X {
		t.Errorf("打字以后那个字从 x=%v 挪到了 %v", at.X, now.X)
	}
	line := b.Offset(text.Pos{Line: 1})
	b.Edit(text.Edit{Start: line, End: line + 480})
	d.SetBuffer(b, nil)
	tt.Frame()
	tt.Frame()
	if d.scrollX[1] != 0 {
		t.Errorf("最宽的行删短以后还能横着滚到 %v", d.scrollX[1])
	}
}
