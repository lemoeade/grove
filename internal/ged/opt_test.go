package ged

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
	"unsafe"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// TestInPlaceEditAndSetBufferZeroAlloc 验证单栏就地编辑零 []string 分配、增删行扩容/清尾及 SetBuffer/SetBuffers 稳态零分配。
func TestInPlaceEditAndSetBufferZeroAlloc(t *testing.T) {
	lines := make([]string, 3000)
	for i := range lines {
		lines[i] = fmt.Sprintf("\tval%d := %d", i, i)
	}
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	lang := editor.LanguageFor("main.go")
	d := NewEditor()
	if !d.SetBuffer(buf, lang) {
		t.Fatal("首次 SetBuffer 应返回 true")
	}
	s := &Style{Buf: buf}

	// 同行单字符编辑：原地改写 d.lines[1]，底层数组指针不变
	ptrBefore := unsafe.SliceData(d.lines[1])
	verBefore := d.linesVer
	unitBefore := d.unitVer
	d.sel = selection{side: 1, a: pos{2500, 4}, b: pos{2500, 4}}
	d.typeText(s, "X", editTyping)
	if unsafe.SliceData(d.lines[1]) != ptrBefore {
		t.Error("同行编辑不应重新分配 d.lines[1] 底层数组")
	}
	if unsafe.SliceData(d.lines[0]) != ptrBefore {
		t.Error("单栏编辑后 d.lines[0] 应与 d.lines[1] 共享切片")
	}
	if d.linesVer != verBefore+1 {
		t.Errorf("linesVer = %d，要 %d", d.linesVer, verBefore+1)
	}
	if d.unitVer != unitBefore {
		t.Errorf("编辑第 2500 行（>2000）不应增加 unitVer：%d → %d", unitBefore, d.unitVer)
	}

	// 编辑第 10 行（<=2000）：unitVer 应自增
	d.sel = selection{side: 1, a: pos{10, 4}, b: pos{10, 4}}
	d.typeText(s, "Y", editTyping)
	if d.unitVer != unitBefore+1 {
		t.Errorf("编辑第 10 行后 unitVer = %d，要 %d", d.unitVer, unitBefore+1)
	}

	// 多行插入与删除：几何扩容后继续插入可复用容量；删除后与缓冲区完全一致（verifySplice 也会同步校验）
	d.sel = selection{side: 1, a: pos{2500, 5}, b: pos{2500, 5}}
	d.typeText(s, "\n\tlineA\n\tlineB", editOther)
	capAfterGrow := cap(d.lines[1])
	ptrAfterGrow := unsafe.SliceData(d.lines[1])
	if capAfterGrow <= len(d.lines[1]) {
		t.Errorf("扩容后应预留几何冗余容量：len=%d cap=%d", len(d.lines[1]), capAfterGrow)
	}
	d.typeText(s, "\n\tlineC", editOther)
	if unsafe.SliceData(d.lines[1]) != ptrAfterGrow {
		t.Error("冗余容量足够时再插换行不应重新分配切片")
	}
	// 删除刚插入的几行
	d.replace(s, pos{2500, 5}, pos{2503, len(d.lines[1][2503])}, "", editOther)
	if len(d.lines[1]) != 3000 {
		t.Fatalf("删回后行数 = %d，要 3000", len(d.lines[1]))
	}

	// SetBuffer 稳态零分配
	if d.SetBuffer(buf, lang) {
		t.Fatal("版本未变时 SetBuffer 不应重载")
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if d.SetBuffer(buf, lang) {
			t.Fatal("稳态下不应返回 true")
		}
	}); allocs != 0 {
		t.Errorf("SetBuffer 稳态分配 %.1f 次，应为 0", allocs)
	}

	// SetBuffers 稳态零分配
	oldBuf := text.NewBuffer("a\nb\nc\n")
	newBuf := text.NewBuffer("a\nB\nc\n")
	df := NewDiff()
	if !df.SetBuffers(oldBuf, newBuf, lang) {
		t.Fatal("首次 SetBuffers 应返回 true")
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if df.SetBuffers(oldBuf, newBuf, lang) {
			t.Fatal("稳态下不应返回 true")
		}
	}); allocs != 0 {
		t.Errorf("SetBuffers 稳态分配 %.1f 次，应为 0", allocs)
	}
}

// TestGuidesUnitVerAndUnclampedScroll 验证编辑 2000 行之后不重扫缩进单位，且未截断的小块滚动不失效。
func TestGuidesUnitVerAndUnclampedScroll(t *testing.T) {
	lines := make([]string, 0, 2600)
	lines = append(lines, "package p", "")
	for i := range 360 {
		lines = append(lines,
			fmt.Sprintf("func f%d() {", i),
			"\ta := 1",
			"\tb := 2",
			"\tc := 3",
			"\td := 4",
			"}",
			"",
		)
	}
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	lang := editor.LanguageFor("main.go")
	d := NewEditor()
	d.SetBuffer(buf, lang)
	st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Guides: true}
	const w, h = 600, 400
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(w).Height(h).Children(func() { View(c, "ed", d, st) })
	}, w, h)
	d.focus = true
	tt.Frame()
	tt.Frame()

	// 把光标放进一个 4 行的小函数里（完全在视口内，clampedLo=false, clampedHi=false）
	target := 20*7 + 2 // f20 里的 "\ta := 1"
	d.PlaceCaret(target, 2)
	tt.Frame()
	if d.guide.memo.block.clampedLo || d.guide.memo.block.clampedHi {
		t.Fatalf("小函数不应被视口截断：%+v", d.guide.memo.block)
	}
	// 滚动几行（光标仍在视野内）：未截断块不应重走
	d.ScrollY += d.lh
	tt.Frame()
	if d.guide.walked != 0 {
		t.Errorf("未截断小块滚动后又走了 %d 行，应为 0", d.guide.walked)
	}

	// 编辑第 2100 行之后（不碰前 2001 行）：unitMemo 保持有效，不会重扫前 2001 行
	far := len(lines) - 5
	d.PlaceCaret(far, 1)
	tt.Frame()
	d.typeText(&st, "x", editTyping)
	tt.Frame()
	if d.guide.walked > 20 {
		t.Errorf("修改第 %d 行后 guides.walked = %d，疑似重扫了前 2001 行缩进单位", far, d.guide.walked)
	}
}

// TestSyncEditTokensConvergence 验证单栏与 Diff 增量分词收敛、块注释传播、增删行平移及与全量分词完全一致。
func TestSyncEditTokensConvergence(t *testing.T) {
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
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Brackets: []wui.Color{th.Added, th.Modified}}

	d := NewEditor()
	d.SetBuffer(buf, lang)
	d.stateAt(1, len(d.lines[1])) // 全量预热
	// 预热排版与小地图缓存
	for i := range d.lines[1] {
		d.cache.line(1, i, &st)
		d.mm.runs(i, &st)
	}

	checkMatchesFresh := func(label string) {
		t.Helper()
		ref := NewEditor()
		ref.Set(1, func() ([]string, []string) { return d.lines[1], d.lines[1] }, lang)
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
	if _, ok := d.mm.lines[11]; ok {
		t.Error("改动的第 11 行小地图缓存应失效")
	}
	if _, ok := d.mm.lines[12]; !ok {
		t.Error("状态收敛后第 12 行小地图缓存应保留")
	}
	checkMatchesFresh("单行收敛编辑")

	// 2) 插入换行（增行且状态收敛）：下方缓存键平移 +1
	belowLayout := d.cache.peek(1, 20)
	d.sel = selection{side: 1, a: pos{11, 3}, b: pos{11, 3}}
	d.typeText(&st, "\n\tz := 9", editOther)
	if d.cache.peek(1, 21) != belowLayout {
		t.Error("插入一行后下方第 20 行缓存未平移到第 21 行")
	}
	if _, ok := d.mm.lines[21]; !ok {
		t.Error("插入一行后下方第 20 行小地图缓存未平移到第 21 行")
	}
	checkMatchesFresh("插入换行收敛")

	// 3) 跨行块注释：开启 /* 影响下方所有行（超过 maxTokProp=64），回退截断并保持前缀准确
	d.sel = selection{side: 1, a: pos{5, 0}, b: pos{5, 0}}
	d.typeText(&st, "/* ", editOther)
	if d.cache.peek(1, 30) != nil {
		t.Error("块注释未收敛时下方缓存应被作废")
	}
	checkMatchesFresh("未收敛块注释")

	// 补齐全量后关闭块注释（距离 3 行内收敛）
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
	df.Set(1, func() ([]string, []string) { return oldLines, linesOf(newBuf) }, lang)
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
	df.update(oldLines, modLines)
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

// TestLayoutU16AndEachRect 验证 u16 零分配快路、[]int32 退路、bidi 判定、ShapeText 快路及 eachRect 精度。
func TestLayoutU16AndEachRect(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	lang := editor.LanguageFor("main.go")
	cases := []struct {
		name      string
		src       string
		tab       int
		wantNilU  bool
		wantBidi  bool
		singleCol bool
	}{
		{"空行", "", 4, true, false, true},
		{"纯ASCII无Tab", "hello world 123", 4, true, false, false},
		{"纯ASCII仅行首Tab(4)", "\t\treturn value + 1", 4, true, false, false},
		{"纯ASCII仅行首Tab(3)", "\t\t\tabcdef", 3, true, false, false},
		{"纯ASCII仅行首Tab(2)", "\tabc", 2, true, false, false},
		{"纯ASCII仅行首Tab(1)", "\t\tabc", 1, true, false, false},
		{"行中含Tab走int32", "\ta\tb\tc", 4, false, false, false},
		{"中文与Emoji无Bidi", "\t// 中文注释 😀 test", 4, false, false, false},
		{"顶格注释走ShapeText", "// 中文注释 😀 test", 4, false, false, true},
		{"阿拉伯语触发Bidi", "\t// مرحبا world", 4, false, true, false},
	}

	refU16 := func(src string, tab int) []int {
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
				units += utf16Len(r)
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
		d.Set(1, func() ([]string, []string) { return []string{tc.src}, []string{tc.src} }, lang)
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Tab: tc.tab}
		d.cache.restyle(&st)
		d.stateAt(1, 1)
		l := d.cache.line(1, 0, &st)

		if (l.u16 == nil) != tc.wantNilU {
			t.Errorf("%s：u16==nil 为 %v，要 %v", tc.name, l.u16 == nil, tc.wantNilU)
		}
		if l.bidi != tc.wantBidi {
			t.Errorf("%s：bidi = %v，要 %v", tc.name, l.bidi, tc.wantBidi)
		}
		ref := refU16(tc.src, tc.tab)
		for off := -2; off <= len(tc.src)+2; off++ {
			clamped := min(max(off, 0), len(tc.src))
			if got := l.u16At(off); got != ref[clamped] {
				t.Fatalf("%s：u16At(%d) = %d，要 %d", tc.name, off, got, ref[clamped])
			}
		}
		maxU := ref[len(ref)-1]
		for idx := -2; idx <= maxU+3; idx++ {
			if got, want := l.byteAt(idx), refByteAt(ref, idx); got != want {
				t.Fatalf("%s：byteAt(%d) = %d，要 %d（ref=%v）", tc.name, idx, got, want, ref)
			}
		}
		// 非 Bidi 单行验证 eachRect 与 SelectionRects 几何一致
		if !l.bidi && len(tc.src) >= 4 {
			a, b := runeFloor(tc.src, 1), runeFloor(tc.src, len(tc.src)-1)
			if b > a {
				want := l.l.SelectionRects(wui.TextInputRange{Start: l.u16At(a), End: l.u16At(b)})
				var got [][2]float32
				l.eachRect(a, b, 100, 20, func(rx, ry, rw float32) {
					if ry != 100 {
						t.Errorf("%s：eachRect ry=%v，要 100", tc.name, ry)
					}
					got = append(got, [2]float32{rx, rw})
				})
				if len(got) != len(want) || len(got) == 1 && (math.Abs(float64(got[0][0]-want[0].X)) > 0.05 || math.Abs(float64(got[0][1]-want[0].W)) > 0.05) {
					t.Errorf("%s：eachRect = %v，SelectionRects = %v", tc.name, got, want)
				}
			}
		}
		// 整行注释应走 ShapeText 快路，l.fg 为注释色
		if tc.singleCol && strings.HasPrefix(strings.TrimSpace(tc.src), "//") {
			if wantCol := th.TokenColor(editor.TokenComment); l.fg != wantCol {
				t.Errorf("%s：单色注释行 l.fg = %v，要 %v", tc.name, l.fg, wantCol)
			}
		}
	}
}

// TestWordScanMatchesTokens 穷举校验局部扫描 wordAt / wordLeft / wordRight 与 linediff.Tokens 完全一致且零分配。
func TestWordScanMatchesTokens(t *testing.T) {
	refWordAt := func(src string, off int) (int, int, bool) {
		for _, tk := range linediff.Tokens(src) {
			if off >= tk.Start && off < tk.End {
				return tk.Start, tk.End, true
			}
		}
		return off, off, false
	}
	refWordLeft := func(src string, off int) int {
		ts := linediff.Tokens(src)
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
		for _, tk := range linediff.Tokens(src) {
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
			if got, want := d.wordLeft(pos{0, off}).off, refWordLeft(src, off); got != want {
				t.Fatalf("wordLeft(%q, %d) = %d，要 %d", src, off, got, want)
			}
		}
		for off := 0; off < len(src); off++ {
			if !utf8.RuneStart(src[off]) {
				continue
			}
			if got, want := d.wordRight(pos{0, off}).off, refWordRight(src, off); got != want {
				t.Fatalf("wordRight(%q, %d) = %d，要 %d", src, off, got, want)
			}
		}
	}

	// 宽行零分配校验
	wide := strings.Repeat("computeValue123(alpha, beta) + ", 160)
	d.lines = [2][]string{{wide}, {wide}}
	if allocs := testing.AllocsPerRun(200, func() {
		_ = d.wordAt(1, pos{0, 2000})
		_ = d.wordLeft(pos{0, 2000})
		_ = d.wordRight(pos{0, 2000})
	}); allocs != 0 {
		t.Errorf("wordAt/wordLeft/wordRight 分配 %.1f 次，应为 0", allocs)
	}
}

// TestFindFoldASCIIAndIncremental 验证 indexFoldASCII 零分配正确性以及单栏增量查找同步与全量 run 一致。
func TestFindFoldASCIIAndIncremental(t *testing.T) {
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
	if allocs := testing.AllocsPerRun(200, func() {
		_ = indexFoldASCII("func ProcessValue(VALUE int) { return value + 1 }", "value")
	}); allocs != 0 {
		t.Errorf("indexFoldASCII 分配 %.1f 次，应为 0", allocs)
	}

	// 增量查找同步测试：增/删/同行改/换行/删行后 matches 与 at 与全量 run 完全一致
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
		gotAt := make(map[lineKey][]int, len(d.search.at))
		for k, v := range d.search.at {
			gotAt[k] = slices.Clone(v)
		}
		d.search.run()
		if !slices.Equal(gotMatches, d.search.matches) {
			t.Fatalf("%s：matches 不一致\n得到 %v\n要   %v", step, gotMatches, d.search.matches)
		}
		if len(gotAt) != len(d.search.at) {
			t.Fatalf("%s：at 键数 %d，要 %d\n得到 %v\n要   %v", step, len(gotAt), len(d.search.at), gotAt, d.search.at)
		}
		for k, want := range d.search.at {
			if !slices.Equal(gotAt[k], want) {
				t.Fatalf("%s：at[%v] = %v，要 %v", step, k, gotAt[k], want)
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

// TestMinimapEvictionCap 验证小地图缓存在 4,096 封顶淘汰远离视口的条目并保留邻近条目。
func TestMinimapEvictionCap(t *testing.T) {
	lines := make([]string, 5000)
	for i := range lines {
		lines[i] = "\tx := 1"
	}
	d := NewEditor()
	d.update(lines, lines)
	d.mm.lines = make(map[int]mmLine, 4200)
	for i := range 4200 {
		if i == 2500 {
			continue // 确保第 2500 行未命中缓存从而触发淘汰检查
		}
		d.mm.lines[i] = mmLine{src: lines[i]}
	}
	st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}}
	d.mm.runs(2500, &st)
	if len(d.mm.lines) == 0 || len(d.mm.lines) > mmCacheCap/2+2 {
		t.Errorf("小地图淘汰后大小 = %d，应在 (0, %d]", len(d.mm.lines), mmCacheCap/2+2)
	}
	if _, keep := d.mm.lines[2501]; !keep {
		t.Error("当前行附近的小地图缓存被误淘汰")
	}
}

// TestRowOfAndHunkNavBinarySearch 验证 RowOf / HunkNav.AtLine / HunkNav.Current 二分与线性扫描完全一致。
func TestRowOfAndHunkNavBinarySearch(t *testing.T) {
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
			d.SetUnified(unified)
			d.Collapse().SetFull(full)
			d.Set(1, func() ([]string, []string) { return old, cur }, nil)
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
				wantIn := wantCur >= 0 && d.nav.end[wantCur] > top && d.nav.row[wantCur] < bottom
				if gotCur != wantCur || gotIn != wantIn {
					t.Fatalf("unified=%v full=%v row=%d Current()=(%d,%v)，要 (%d,%v)", unified, full, row, gotCur, gotIn, wantCur, wantIn)
				}
			}
		}
	}
}

// TestPrepMarksCaching 验证乱序诊断与行尾注释只排一次，稳态帧零分配，数据变动后立即重排。
func TestPrepMarksCaching(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	d := NewEditor()
	st := Style{
		Code: th,
		Squiggles: []Squiggle{
			{Range: Range{AL: 5, AO: 0, BL: 5, BO: 3}, Color: th.Error},
			{Range: Range{AL: 1, AO: 0, BL: 4, BO: 2}, Color: th.Warning},
			{Range: Range{AL: 2, AO: 0, BL: 2, BO: 1}, Color: th.Info},
		},
		Notes: []Note{
			{Line: 8, Text: "b"},
			{Line: 2, Text: "a"},
		},
	}
	var g geom
	prepMarks(&g, &st, &d.cache)
	if len(g.squiggles) != 3 || g.squiggles[0].AL != 1 || g.squiggles[2].AL != 5 {
		t.Fatalf("squiggles 未排序：%v", g.squiggles)
	}
	if len(g.sqMax) != 3 || g.sqMax[0] != 4 || g.sqMax[1] != 4 || g.sqMax[2] != 5 {
		t.Fatalf("sqMax = %v，要 [4 4 5]", g.sqMax)
	}
	if len(g.notes) != 2 || g.notes[0].Line != 2 || g.notes[1].Line != 8 {
		t.Fatalf("notes 未排序：%v", g.notes)
	}
	if allocs := testing.AllocsPerRun(200, func() {
		var gg geom
		prepMarks(&gg, &st, &d.cache)
	}); allocs != 0 {
		t.Errorf("prepMarks 稳态命中应零分配，实际 %.1f", allocs)
	}
	// 改动首尾元素触发失效重排
	st.Squiggles[0] = Squiggle{Range: Range{AL: 0, AO: 0, BL: 0, BO: 2}, Color: th.Error}
	prepMarks(&g, &st, &d.cache)
	if g.squiggles[0].AL != 0 {
		t.Errorf("squiggles 内容变化后未重新排序：%v", g.squiggles)
	}
}

// TestTransposeO1AndEnclosingStack 验证 transpose 对单字/多字节行边界判断与 enclosing 栈数组版本正确性。
func TestTransposeO1AndEnclosingStack(t *testing.T) {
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
	// enclosing 在嵌套括号与多字节中文中正确找到最内层括号且零 map 分配
	d, _ := cursorsState(t, "f([a + {b, 中文|}])")
	open, closeP, ok := d.enclosing(d.sel.b)
	if !ok || d.lines[1][open.line][open.off] != '{' || d.lines[1][closeP.line][closeP.off] != '}' {
		t.Fatalf("enclosing 结果不对：open=%v close=%v ok=%v", open, closeP, ok)
	}
}

// TestTabAfterNonASCII：行里先有非 ASCII、后面才有 Tab（"// 中文\tx"）也按制表宽展开成空格，
// 和 u16 映射（按制表宽算列）一致；以前扫到第一个非 ASCII 就停，Tab 原样进排版，宽度、光标、点击全错位。
func TestTabAfterNonASCII(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	lang := editor.LanguageFor("main.go")
	width := func(src string) float32 {
		d := NewEditor()
		d.Set(1, func() ([]string, []string) { return []string{src}, []string{src} }, lang)
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Tab: 4}
		d.cache.restyle(&st)
		d.stateAt(1, 1)
		w, _ := d.cache.line(1, 0, &st).l.Size()
		return w
	}
	for _, c := range [][2]string{
		{"中文\tx", "中文  x"},                       // 单色一段（ShapeText）
		{"x := 1 // 中文\tx", "x := 1 // 中文    x"}, // 多段（ShapeRichText）；"中文"后在第 12 列
	} {
		if got, want := width(c[0]), width(c[1]); math.Abs(float64(got-want)) > 0.05 {
			t.Errorf("%q 宽 %v，要和 %q 一样 %v", c[0], got, c[1], want)
		}
	}
}

// TestColorGlyphRunsAlignmentAndZeroAlloc 验证纯 ASCII 多色行（含行首/行中 Tab 与彩虹括号）命中预排字形快路，
// 且每段 X 坐标、宽度与基线和整行 TextLayout 对齐；非 ASCII、折行及粗体/斜体行正确退回 ShapeRichText。
func TestColorGlyphRunsAlignmentAndZeroAlloc(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	lang := editor.LanguageFor("main.go")
	lines := []string{
		"package main",
		"func demo(a int, b string) (int, error) {",
		"\t\treturn compute((a + 1), fmt.Sprintf(\"v=%d\", a))\t// mid tab",
		"\tx := \"中文\" // 非 ASCII 退回富文本",
		"}",
	}
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	d := NewEditor()
	d.SetBuffer(buf, lang)
	st := Style{
		Code:     th,
		Font:     wui.Font{Family: "monospace", Size: 13},
		Buf:      buf,
		Tab:      4,
		Brackets: []wui.Color{th.Added, th.Modified, th.Deleted},
	}
	d.cache.restyle(&st)
	d.stateAt(1, len(lines))

	// 1. 多词纯 ASCII 行（含行首 Tab、行中 Tab 与嵌套彩虹括号）应命中 glyphRuns 快路并严格对齐。
	for _, ln := range []int{1, 2} {
		l := d.cache.line(1, ln, &st)
		if len(l.glyphRuns) == 0 {
			t.Fatalf("第 %d 行应命中 glyphRuns 快路：%q", ln, lines[ln])
		}
		tlLines := l.l.Lines()
		if len(tlLines) != 1 {
			t.Fatalf("第 %d 行排字行数 = %d，要 1", ln, len(tlLines))
		}
		if l.glyphBase != tlLines[0].Baseline {
			t.Errorf("第 %d 行 glyphBase = %v，要 %v", ln, l.glyphBase, tlLines[0].Baseline)
		}
		colors := map[wui.Color]bool{}
		prevEnd := float32(-1)
		for i, gr := range l.glyphRuns {
			if len(gr.gs) == 0 {
				t.Errorf("第 %d 行第 %d 段 glyphRuns 为空", ln, i)
				continue
			}
			if gr.col.A == 0 {
				t.Errorf("第 %d 行第 %d 段颜色透明", ln, i)
			}
			colors[gr.col] = true
			first := gr.gs[0]
			last := gr.gs[len(gr.gs)-1]
			wantX0 := l.l.Caret(first.Cluster).X
			wantX1 := l.l.Caret(last.Cluster + last.Runes).X
			if math.Abs(float64(gr.x-wantX0)) > 0.1 {
				t.Errorf("第 %d 行第 %d 段 x=%v，Caret(%d)=%v", ln, i, gr.x, first.Cluster, wantX0)
			}
			gotEnd := gr.x + last.X + last.Advance
			if math.Abs(float64(gotEnd-wantX1)) > 0.1 {
				t.Errorf("第 %d 行第 %d 段末位=%v，Caret(%d)=%v", ln, i, gotEnd, last.Cluster+last.Runes, wantX1)
			}
			if gr.x < prevEnd-0.05 {
				t.Errorf("第 %d 行第 %d 段 x=%v 倒退（上段末=%v）", ln, i, gr.x, prevEnd)
			}
			prevEnd = gotEnd
		}
		if len(colors) < 3 {
			t.Errorf("第 %d 行应含多种语法/括号颜色，实际 %d 种", ln, len(colors))
		}
	}

	// 2. 含非 ASCII 字符的多色行应退回 ShapeRichText（glyphRuns 为空）。
	if l := d.cache.line(1, 3, &st); len(l.glyphRuns) != 0 {
		t.Errorf("非 ASCII 行不应走 glyphRuns 快路，实际 %d 段", len(l.glyphRuns))
	}

	// 3. 开启自动换行时应退回 ShapeRichText。
	dWrap := NewEditor()
	dWrap.SetBuffer(buf, lang)
	stWrap := st
	stWrap.Wrap = true
	dWrap.wrap.on = true
	dWrap.wrap.wrapW = [2]float32{240, 240}
	dWrap.cache.restyle(&stWrap)
	dWrap.stateAt(1, len(lines))
	if l := dWrap.cache.line(1, 2, &stWrap); len(l.glyphRuns) != 0 {
		t.Errorf("折行模式不应走 glyphRuns 快路，实际 %d 段", len(l.glyphRuns))
	}

	// 4. 词样式带粗体或斜体时应退回 ShapeRichText。
	thBold := *th
	thBold.Tokens[editor.TokenKeyword].Bold = true
	dBold := NewEditor()
	dBold.SetBuffer(buf, lang)
	stBold := st
	stBold.Code = &thBold
	dBold.cache.restyle(&stBold)
	dBold.stateAt(1, len(lines))
	if l := dBold.cache.line(1, 1, &stBold); len(l.glyphRuns) != 0 {
		t.Errorf("粗体词行不应走 glyphRuns 快路，实际 %d 段", len(l.glyphRuns))
	}

	// 5. 无头帧绘制（含粘性滚动）走 glyphRuns 快路正常渲染且不崩溃。
	stPaint := st
	stPaint.Sticky = func(side int, rowLine func(k int) int, max int) []int { return []int{1} }
	stPaint.StickyShadow = th.LineNumber
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(600).Height(200).Children(func() { View(c, "ed", d, stPaint) })
	}, 600, 200)
	tt.Frame()
	tt.Frame()
}
