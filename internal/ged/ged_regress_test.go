package ged

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 三击最后一行不越界 panic，正确选中整行（覆盖单行、多行、空文件）。
func TestTripleClickLastLine(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	for _, src := range []string{"only", "first\nlast", ""} {
		buf := text.NewBuffer(src)
		d := NewEditor()
		d.SetBuffer(buf, editor.LanguageFor("a.txt"))
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf}
		tt := wui.NewTester(func(c *wui.Context) {
			wui.Column(c).Width(400).Height(200).Children(func() { View(c, "ed", d, st) })
		}, 400, 200)
		tt.Frame()
		g := d.geomNow(&st)
		last := len(d.lines[1]) - 1
		ev := wui.InputEvent{
			Kind:   wui.InputPointerDown,
			Button: 0,
			Clicks: 3,
			X:      g.paneX[1] + g.textX + 2,
			Y:      float32(last)*g.lh + g.lh/2,
		}
		if !d.input(ev, &st) {
			t.Fatalf("%q：三击未处理", src)
		}
		wantEnd := pos{last, len(d.lines[1][last])}
		if d.sel.a != (pos{last, 0}) || d.sel.b != wantEnd {
			t.Errorf("%q：三击选区 = %v..%v，要 %v..%v", src, d.sel.a, d.sel.b, pos{last, 0}, wantEnd)
		}
	}
}

// update() 在 keep && plain 时夹紧并去重 d.extra；!keep、PlaceCaret、GoToLine、⌘点、右键外部均清空 d.extra。
func TestExtraCursorsClampedAndCleared(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	d, s := cursorsState(t, "abcdef|\n123456|\nxyz|")
	// 模拟外部修改让文件缩短为 1 行 "ab"（keep=true）
	d.update([]string{"ab"}, []string{"ab"})
	if len(d.extra) != 0 {
		t.Errorf("缩成同一位置后 d.extra 应去重为空，得到 %v", d.extra)
	}
	if d.sel.b != (pos{0, 2}) {
		t.Errorf("主光标 = %v，要 {0 2}", d.sel.b)
	}

	// !keep 时直接清空 d.extra
	d, _ = cursorsState(t, "a|\nb|\nc|")
	d.aligned = nil
	d.update([]string{"a", "b", "c"}, []string{"a", "b", "c"})
	if len(d.extra) != 0 {
		t.Errorf("!keep 应清空 d.extra：%v", d.extra)
	}

	// PlaceCaret 清空 d.extra
	d, s = cursorsState(t, "a|\nb|\nc|")
	d.PlaceCaret(0, 0)
	if len(d.extra) != 0 {
		t.Errorf("PlaceCaret 后 d.extra = %v", d.extra)
	}

	// GoToLine 清空 d.extra
	d, _ = cursorsState(t, "a|\nb|\nc|")
	d.GoToLine(1)
	if len(d.extra) != 0 {
		t.Errorf("GoToLine 后 d.extra = %v", d.extra)
	}

	// ⌘点（跳转定义）清空 d.extra；右键选区外也清空 d.extra
	d, s = cursorsState(t, "alpha|\nbeta|\ngamma|")
	s.Code = th
	s.Font = wui.Font{Family: "monospace", Size: 13}
	jumped := false
	s.Definition = func(line, off int) { jumped = true }
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(400).Height(200).Children(func() { View(c, "ed", d, *s) })
	}, 400, 200)
	tt.Frame()
	g := d.geomNow(s)
	d.input(wui.InputEvent{
		Kind:   wui.InputPointerDown,
		Button: 0,
		Clicks: 1,
		Mods:   wui.Super,
		X:      g.paneX[1] + g.textX + 2,
		Y:      g.lh / 2,
	}, s)
	if !jumped || len(d.extra) != 0 {
		t.Errorf("⌘点：jumped=%v extra=%v", jumped, d.extra)
	}

	d, s = cursorsState(t, "alpha|\nbeta|\ngamma|")
	s.Code = th
	s.Font = wui.Font{Family: "monospace", Size: 13}
	d.setStyle(*s)
	d.w, d.lh = 400, 20
	d.menu.at(wui.InputEvent{X: g.paneX[1] + g.textX + 2, Y: g.lh / 2}, g, s)
	if len(d.extra) != 0 {
		t.Errorf("右键后 d.extra = %v", d.extra)
	}
}

// Diff.Command 与 runEdit 在新的一边为空（len(d.lines[1]) == 0）时安全返回不 panic。
func TestEmptyLinesCommandAndRunEditSafe(t *testing.T) {
	d := NewDiff()
	s := &Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}}
	d.setStyle(*s)
	d.w, d.lh = 400, 20
	if d.Command(editor.SelectAll) {
		t.Error("空 Diff 执行 Command 应返回 false")
	}
	if d.runEdit(editor.Backspace, pos{0, 0}, geom{h: 200, lh: 20}, s) {
		t.Error("空 Diff 执行 runEdit 应返回 false")
	}
}

// 1,000+ 光标批量编辑：验证文本、所有光标位置、单步撤销、splice 一致性以及无 O(C*N) 性能退化。
func TestMultiCursorBatch1000(t *testing.T) {
	prevVerify := verifySplice
	verifySplice = true
	defer func() { verifySplice = prevVerify }()

	const n = 1000
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "item_%04d", i)
	}
	buf := text.NewBuffer(b.String())
	s := &Style{Buf: buf}
	d := NewEditor()
	d.lang = editor.LanguageFor("a.go")
	d.update(linesOf(buf), linesOf(buf))
	d.editable = true
	sels := make([]selection, n)
	for i := range n {
		p := pos{i, len("item_0000")}
		sels[i] = selection{side: 1, a: p, b: p}
	}
	d.setCursors(sels, n-1)
	g := geom{h: 600, lh: 20}

	start := time.Now()
	// 1) 打字
	d.editInput(wui.InputEvent{Kind: wui.InputText, Text: "_ok"}, g, s)
	// 2) 退格
	d.exec(editor.Backspace, d.sel.b, g, s)
	// 3) 粘贴
	s.Paste = func() string { return "K!" }
	d.editInput(wui.InputEvent{Kind: wui.InputCommand, Text: "paste"}, g, s)
	// 4) 换行
	d.exec(editor.Newline, d.sel.b, g, s)
	elapsed := time.Since(start)

	if len(d.lines[1]) != 2*n {
		t.Fatalf("换行后行数 = %d，要 %d", len(d.lines[1]), 2*n)
	}
	for i := range n {
		want := fmt.Sprintf("item_%04d_oK!", i)
		if d.lines[1][2*i] != want || d.lines[1][2*i+1] != "" {
			t.Fatalf("第 %d 组行不对：%q / %q（要 %q / \"\"）", i, d.lines[1][2*i], d.lines[1][2*i+1], want)
		}
	}
	gotSels := d.snapSel()
	if len(gotSels) != n {
		t.Fatalf("光标数 = %d，要 %d", len(gotSels), n)
	}
	for i, c := range gotSels {
		want := pos{2*i + 1, 0}
		if c.a != want || c.b != want {
			t.Fatalf("光标 %d = %v..%v，要 %v", i, c.a, c.b, want)
		}
	}
	if !testutil.Race && elapsed > testutil.Budget(500*time.Millisecond) {
		t.Errorf("1000 光标 4 次批量编辑耗时 %v，疑似退化", elapsed)
	}

	// 单步撤销撤回最后一次批量换行
	d.exec(editor.Undo, d.sel.b, g, s)
	if len(d.lines[1]) != n {
		t.Fatalf("撤销换行后行数 = %d，要 %d", len(d.lines[1]), n)
	}
}

func BenchmarkMultiCursor1000(b *testing.B) {
	const n = 1000
	var sb strings.Builder
	for i := range n {
		if i > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "func line%04d() { return %d }", i, i)
	}
	src := sb.String()
	g := geom{h: 600, lh: 20}
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		buf := text.NewBuffer(src)
		s := &Style{Buf: buf}
		d := NewEditor()
		d.update(linesOf(buf), linesOf(buf))
		d.editable = true
		sels := make([]selection, n)
		for i := range n {
			p := pos{i, 4}
			sels[i] = selection{side: 1, a: p, b: p}
		}
		d.setCursors(sels, n-1)
		b.StartTimer()
		d.editInput(wui.InputEvent{Kind: wui.InputText, Text: "x"}, g, s)
	}
}

// 多光标重叠编辑（如配对括号退格、同行删到行首、闭括号对齐）安全回退顺序执行不乱位。
func TestMultiCursorOverlapAndCutToLineEnd(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		name     string
		cmd      editor.Command
		in, want string
	}{
		{"括号间双光标退格", editor.Backspace, "a(|)|", "a|"},
		{"同行双光标删到行首", editor.DeleteToLineStart, "ab|cd|", "|"},
		{"同行双光标向右删词", editor.DeleteWordRight, "a|b|c", "a|"},
	} {
		d, s := cursorsState(t, c.in)
		d.exec(c.cmd, d.sel.b, g, s)
		if got := cursorsText(d); got != c.want {
			t.Errorf("%s：得到 %q，要 %q", c.name, got, c.want)
		}
	}

	// CutToLineEnd 多光标把各处剪掉的文字按行拼进剪贴板
	var copied string
	d, s := cursorsState(t, "a|bc\nd|ef\ng|h")
	s.Copy = func(text string) { copied = text }
	d.exec(editor.CutToLineEnd, d.sel.b, g, s)
	if got := cursorsText(d); got != "a|\nd|\ng|" {
		t.Errorf("CutToLineEnd 文本 = %q", got)
	}
	if copied != "bc\nef\nh" {
		t.Errorf("CutToLineEnd 剪贴板 = %q，要 %q", copied, "bc\nef\nh")
	}
}

// Diff 模式下开启折行时，wrapState.shaped 单行 O(log N) 更新 tops（不置 topsDirty），结果与全量重建一致。
func TestDiffWrapShapedNoRebuild(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	long := strings.Repeat("token ", 50)
	var old, cur []string
	for i := range 200 {
		old = append(old, fmt.Sprintf("line %03d short", i))
		if i == 10 || i == 11 {
			cur = append(cur, fmt.Sprintf("line %03d %s", i, long))
		} else {
			cur = append(cur, fmt.Sprintf("line %03d short", i))
		}
	}
	for _, unified := range []bool{false, true} {
		d := NewDiff()
		d.SetUnified(unified)
		d.Set(1, func() ([]string, []string) { return old, cur }, nil)
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Wrap: true}
		tt := wui.NewTester(func(c *wui.Context) {
			wui.Column(c).Width(500).Height(300).Children(func() { View(c, "diff", d, st) })
		}, 500, 300)
		tt.Frame()
		d.wrap.ensureTops()
		// 模拟第 10 行排完后视觉行数与估算不同：修改已存估算再调 shaped
		rowIdx := d.diffRow(1, 10)
		if rowIdx < 0 {
			t.Fatalf("unified=%v：diffRow(1, 10) < 0", unified)
		}
		d.wrap.tops.set(rowIdx, 1) // 故意改小，迫使 shaped 触发增量更新
		d.wrap.topsDirty = false
		d.wrap.shaped(1, 10, &st)
		if d.wrap.topsDirty {
			t.Errorf("unified=%v：Diff 模式下 shaped 不应触发全表 topsDirty", unified)
		}
		got := slices.Clone(d.wrap.tops.n)
		d.wrap.topsDirty = true
		d.wrap.ensureTops()
		if !slices.Equal(got, d.wrap.tops.n) {
			t.Errorf("unified=%v：增量更新后的 tops 与全量重建不一致", unified)
		}
	}
}

// wordsOf 超长行先截到 lineMax 再算词级差异，且 d.words 超过 2000 条时自动清理。
func TestWordsOfTruncateAndEvict(t *testing.T) {
	d := NewDiff()
	prefix := strings.Repeat("a", lineMax)
	old := []string{prefix + "OLD_TAIL"}
	cur := []string{prefix + "NEW_TAIL"}
	d.update(old, cur)
	// lineMax 之后的不同截断后相同，词级差异为空
	if ws := d.wordsOf(d.row(0)); len(ws[0]) != 0 || len(ws[1]) != 0 {
		t.Errorf("超过 lineMax 的尾部不应参与词级差异：%v", ws)
	}
	// 超过 2000 条时触发清理，不会无限增长
	const n = 2200
	o2, c2 := make([]string, n), make([]string, n)
	for i := range n {
		o2[i] = "foo " + strconv.Itoa(i)
		c2[i] = "bar " + strconv.Itoa(i)
	}
	d2 := NewDiff()
	d2.update(o2, c2)
	for i := range n {
		d2.wordsOf(d2.row(i))
	}
	if len(d2.words) > 2001 {
		t.Errorf("d.words 未封顶：%d", len(d2.words))
	}
}

// rulerRuns 按 hunk 迭代与逐行扫描在并排、统一、含折叠 Diff 下结果完全一致。
func TestRulerRunsMatchesFullScan(t *testing.T) {
	var old, cur []string
	for i := range 120 {
		old = append(old, fmt.Sprintf("line %03d", i))
		cur = append(cur, fmt.Sprintf("line %03d", i))
	}
	cur[5] = "changed 5"
	cur[6] = "changed 6"
	cur = slices.Delete(cur, 40, 43)             // 纯删除块
	cur = slices.Insert(cur, 80, "ins1", "ins2") // 纯新增块

	scanRef := func(d *Diff, off, scale, minH float32) [2][]rulerRun {
		var runs [2][]rulerRun
		push := func(side int, y0, y1 float32) {
			rs := runs[side]
			if n := len(rs); n > 0 && y0 <= rs[n-1].y1 {
				if y1 > rs[n-1].y1 {
					rs[n-1].y1 = y1
				}
				return
			}
			runs[side] = append(rs, rulerRun{y0, y1})
		}
		for i := range d.nrows() {
			r := d.row(i)
			if r.Kind == Same || r.Kind == Fold {
				continue
			}
			y0 := off + float32(d.wrap.top(i))*scale
			y1 := max(off+float32(d.wrap.top(i+1))*scale, y0+minH)
			if r.Kind == Deleted || r.Kind == Changed {
				push(0, y0, y1)
			}
			if r.Kind == Added || r.Kind == Changed {
				push(1, y0, y1)
			}
		}
		return runs
	}

	for _, unified := range []bool{false, true} {
		d := NewDiff()
		d.SetUnified(unified)
		d.Set(1, func() ([]string, []string) { return old, cur }, nil)
		scale := float32(400) / float32(d.nrows())
		got := rulerRuns(d, 0, scale, max(2, scale))
		want := scanRef(d, 0, scale, max(2, scale))
		if !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
			t.Errorf("unified=%v：\n得到 %v\n要   %v", unified, got, want)
		}
	}
}

// layoutCache：Style.Tab 变化触发 restyle 失效；超过 4000 条时部分淘汰且保留当前行附近缓存；语言变化 / !keep 清空小地图缓存。
func TestLayoutCacheTabEvictAndMinimapReset(t *testing.T) {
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

	// 填充超过 4000 条缓存，访问第 2500 行应保留附近条目而不整表清空
	d2 := NewEditor()
	lines := make([]string, 5000)
	for i := range lines {
		lines[i] = "x"
	}
	d2.update(lines, lines)
	d2.cache.m = make(map[lineKey]*lineLayout, 4050)
	sentinel := &lineLayout{}
	for i := range 4050 {
		d2.cache.m[lineKey{1, i}] = sentinel
	}
	d2.cache.line(1, 2500, &st)
	if len(d2.cache.m) == 0 || len(d2.cache.m) > 2050 {
		t.Errorf("部分淘汰后大小 = %d，应在 (0, 2050]", len(d2.cache.m))
	}
	if d2.cache.peek(1, 2501) == nil {
		t.Error("当前行附近缓存被误清")
	}

	// 小地图缓存在语言变化和 !keep 时清空
	d.mm.lines = map[int]mmLine{0: {src: "x"}}
	d.SetBuffer(buf, editor.LanguageFor("a.py"))
	if d.mm.lines != nil {
		t.Error("语言变化后 d.mm.lines 应清空")
	}
	d.mm.lines = map[int]mmLine{0: {src: "x"}}
	d.aligned = nil
	d.update([]string{"other"}, []string{"other"})
	if d.mm.lines != nil {
		t.Error("!keep 后 d.mm.lines 应清空")
	}
}

// fold：缩进折叠 ranges() O(N) 与 fo.end 一致且万行很快；foldAt 向上扫描有 5000 行上限；FoldSelection 在范围外编辑时保留并随行偏移。
func TestFoldFastRangesCapAndManualPreserved(t *testing.T) {
	// 1) 万行缩进文件：ranges() O(N) 快速算完并与逐行 end() 一致
	const n = 10000
	lines := make([]string, n)
	for i := range n {
		switch i % 10 {
		case 0:
			lines[i] = "def f():"
		case 1, 2, 3, 4:
			lines[i] = "    if x:"
		case 5, 6, 7, 8:
			lines[i] = "        pass"
		case 9:
			lines[i] = ""
		}
	}
	d := NewEditor()
	d.update(lines, lines)
	start := time.Now()
	rs := d.fold.ranges()
	elapsed := time.Since(start)
	if !testutil.Race && elapsed > testutil.Budget(250*time.Millisecond) {
		t.Errorf("10000 行缩进折叠 ranges() 耗时 %v", elapsed)
	}
	if len(rs) == 0 {
		t.Fatal("ranges() 为空")
	}
	// 抽样校验前 50 个区间与 end() 完全一致
	for _, r := range rs[:min(50, len(rs))] {
		end, ok := d.fold.end(r.start)
		if !ok || end != r.end {
			t.Fatalf("line %d：ranges 给 %d，end 给 %d %v", r.start, r.end, end, ok)
		}
	}

	// 2) foldAt 向上扫描超过 5000 行上限时停止返回 false
	deep := make([]string, 6000)
	deep[0] = "root"
	for i := 1; i < len(deep); i++ {
		deep[i] = "    child"
	}
	d2 := NewEditor()
	d2.update(deep, deep)
	d2.sel = selection{side: 1, a: pos{5900, 0}, b: pos{5900, 0}}
	if d2.fold.foldAt() {
		t.Error("超过 5000 行的 foldAt 应提前放弃")
	}

	// 3) FoldSelection 在折叠范围外编辑时保留并正确平移行号
	buf := text.NewBuffer("line0\nline1\nline2\nline3\nline4\nline5")
	d3 := NewEditor()
	s3 := &Style{Buf: buf}
	d3.SetBuffer(buf, editor.LanguageFor("a.txt"))
	d3.editable = true
	d3.sel = selection{side: 1, a: pos{3, 0}, b: pos{5, 0}}
	if done, _ := d3.fold.command(editor.FoldSelection); !done {
		t.Fatal("FoldSelection 失败")
	}
	if d3.fold.folded[3] != 5 || !d3.fold.manual[3] {
		t.Fatalf("手动折叠状态不对：%v %v", d3.fold.folded, d3.fold.manual)
	}
	// 在第 0 行插入一行，手动折叠应保留并移到 4..6
	d3.sel = selection{side: 1, a: pos{0, 0}, b: pos{0, 0}}
	d3.replace(s3, pos{0, 0}, pos{0, 0}, "inserted\n", editOther)
	if d3.fold.folded[4] != 6 || !d3.fold.manual[4] {
		t.Errorf("在范围外插入行后手动折叠丢失或未平移：folded=%v manual=%v", d3.fold.folded, d3.fold.manual)
	}
}

// minimap 滑块在文件末尾最大 ScrollY 时不超出小地图底边 g.h。
func TestMinimapSliderClampedAtEOF(t *testing.T) {
	for _, n := range []int{20, 500, 5000} {
		d := NewEditor()
		lines := make([]string, n)
		for i := range lines {
			lines[i] = "code"
		}
		d.update(lines, lines)
		g := geom{h: 400, lh: 20, content: float32(n) * 20}
		d.ScrollY = g.content - g.h + d.tail(g)
		top, h := d.mm.slider(g)
		if top < 0 || top+h > g.h+0.01 {
			t.Errorf("n=%d：滑块越界 top=%v h=%v g.h=%v", n, top, h, g.h)
		}
	}
}

// 杂项正确性回归：SetSelections 展开副光标折叠、SetSelection(off-screen, true) 置 reveal、
// 离开视图清除 sticky/fold hover、Tab 模式下 Outdent 去空格、Find 多行替换、marks 二分绘制。
func TestMiscGedRegressions(t *testing.T) {
	// 1) SetSelections 展开副光标所在折叠段
	buf := text.NewBuffer("func a() {\n\tx := 1\n\ty := 2\n}\nfunc b() {\n\tz := 3\n\tw := 4\n}")
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	d.fold.foldAll()
	if len(d.fold.folded) < 2 {
		t.Fatalf("应折起两段：%v", d.fold.folded)
	}
	d.SetSelections([]Range{{AL: 1, AO: 1, BL: 1, BO: 1}, {AL: 5, AO: 1, BL: 5, BO: 1}}, false)
	if len(d.fold.folded) != 0 {
		t.Errorf("SetSelections 后副光标所在折叠应被展开：%v", d.fold.folded)
	}

	// 2) SetSelection 跳到屏幕外时同时置 d.reveal = true 以便水平滚出
	d2 := NewEditor()
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = strings.Repeat("x", 200)
	}
	d2.update(lines, lines)
	d2.lh, d2.h = 20, 200
	d2.reveal = false
	d2.SetSelection(Range{AL: 80, AO: 150, BL: 80, BO: 150}, true)
	if !d2.reveal {
		t.Error("SetSelection 滚到屏幕外时应置 d.reveal = true")
	}

	// 3) 鼠标不在编辑器上时清除 sticky.hover 和 fold.hover
	th := DefaultTheme(wui.LightTheme())
	d3 := NewEditor()
	d3.SetBuffer(text.NewBuffer("a\nb\n"), editor.LanguageFor("a.go"))
	d3.sticky.hover, d3.fold.hover = stickyHit{side: 1, k: 0, ok: true}, true
	st3 := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}}
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(400).Height(200).Children(func() { View(c, "ed", d3, st3) })
	}, 400, 200)
	tt.Frame()
	if d3.sticky.hover != (stickyHit{}) || d3.fold.hover {
		t.Errorf("未悬停时未清状态：sticky.hover=%+v fold.hover=%v", d3.sticky.hover, d3.fold.hover)
	}

	// 4) Tab 模式下 Outdent 去掉行首最多 Tab 个空格
	d4, s4 := editState(t, "    code|", "a.go")
	s4.Tab = 4
	d4.exec(editor.Outdent, d4.sel.b, geom{h: 200, lh: 20}, s4)
	if d4.lines[1][0] != "code" {
		t.Errorf("Tab 模式 Outdent 空格 = %q，要 \"code\"", d4.lines[1][0])
	}

	// 5) Find.ReplaceOne / ReplaceAll 多行替换正确定位和更新选区
	df := replaceState(t, "foo bar foo|")
	df.Find.With = "A\nB"
	df.search.Set("foo")
	if !df.search.ReplaceOne() {
		t.Fatal("ReplaceOne 失败")
	}
	if got := strings.Join(df.lines[1], "\n"); got != "A\nB bar foo" {
		t.Errorf("ReplaceOne 多行替换 = %q", got)
	}
	df2 := replaceState(t, "x\n^foo foo|\ny")
	df2.search.toggleScope()
	df2.Find.With = "1\n2"
	df2.search.Set("foo")
	if n := df2.search.ReplaceAll(); n != 2 {
		t.Fatalf("ReplaceAll 换了 %d 处", n)
	}
	if got := strings.Join(df2.lines[1], "\n"); got != "x\n1\n2 1\n2\ny" {
		t.Errorf("ReplaceAll 多行替换 = %q", got)
	}
	if sc := df2.search.scope; sc == nil || sc[1] != (pos{3, 1}) {
		t.Errorf("多行 ReplaceAll 后 scope 尾 = %v，要 {3 1}", sc)
	}

	// 6) prepMarks + paintSquiggles / paintNotes 在乱序及跨行重叠诊断下正常绘制不漏不崩
	d5 := NewEditor()
	d5.SetBuffer(text.NewBuffer("line0\nline1\nline2\nline3\nline4\n"), editor.LanguageFor("a.go"))
	st5 := Style{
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
	tt5 := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(400).Height(200).Children(func() { View(c, "ed5", d5, st5) })
	}, 400, 200)
	tt5.Frame()
}

// trailingOpener：行尾注释含多个 // 仍识别开括号；跨行块注释第 0 列的 { 不当开括号；字符串里的 // 不截断代码。
func TestTrailingOpenerCommentAndCol0(t *testing.T) {
	d := NewEditor()
	lines := []string{
		"package p",
		"func foo() { // a // b",
		"\treturn",
		"}",
		"/*",
		"{",
		"*/",
		`if s == "http://x" { // first // second`,
		"\treturn",
		"}",
	}
	d.Set(1, func() ([]string, []string) { return lines, lines }, editor.LanguageFor("a.go"))

	if off, ok := d.trailingOpener(1, lines[1]); !ok || off != strings.IndexByte(lines[1], '{') {
		t.Errorf("func foo() { // a // b：得到 (%d, %v)，要 (%d, true)", off, ok, strings.IndexByte(lines[1], '{'))
	}
	if off, ok := d.trailingOpener(5, lines[5]); ok {
		t.Errorf("块注释内第 0 列 '{' 不应判为开括号：得到 (%d, %v)", off, ok)
	}
	if off, ok := d.trailingOpener(7, lines[7]); !ok || off != strings.IndexByte(lines[7], '{') {
		t.Errorf("字符串内含 // 的开括号：得到 (%d, %v)，要 (%d, true)", off, ok, strings.IndexByte(lines[7], '{'))
	}
}

// KeySpot 必须只读：Diff 折叠段与单栏折叠块内调 KeySpot 不得展开折叠，可见行通过 O(log N) diffRow 定位。
func TestKeySpotReadOnlyDoesNotExpandFolds(t *testing.T) {
	// 1) Diff 折叠模式
	var old, cur []string
	for i := range 60 {
		s := fmt.Sprintf("line %02d", i)
		old = append(old, s)
		cur = append(cur, s)
	}
	cur[2] = "changed 2"
	cur[57] = "changed 57"
	d := NewDiff()
	d.Set(1, func() ([]string, []string) { return old, cur }, nil)
	rowsBefore := d.nrows()
	openBefore := len(d.coll.open)
	// 把选区指向被折叠的中间行（第 30 行）
	d.Select(1, 30, 0, 30, 4)
	d.lh, d.h = 20, 200
	_, _, _ = d.ContextMenu().KeySpot()
	if d.nrows() != rowsBefore || len(d.coll.open) != openBefore {
		t.Errorf("Diff KeySpot 展开了折叠：nrows %d -> %d, open %d -> %d", rowsBefore, d.nrows(), openBefore, len(d.coll.open))
	}
	// 可见改动行（第 2 行）应准确命中
	d.Select(1, 2, 0, 2, 4)
	sp, _, _ := d.ContextMenu().KeySpot()
	if sp.Line != 2 {
		t.Errorf("Diff KeySpot 可见行 = %d，要 2", sp.Line)
	}

	// 2) 单栏编辑器折叠模式
	src := "func f() {\n\ta := 1\n\tb := 2\n\tc := 3\n}\n"
	buf := text.NewBuffer(src)
	ed := NewEditor()
	ed.SetBuffer(buf, editor.LanguageFor("a.go"))
	ed.buf = buf
	ed.lh, ed.h = 20, 200
	if !ed.fold.fold(0) {
		t.Fatal("折叠失败")
	}
	foldedBefore := len(ed.fold.folded)
	ed.sel = selection{side: 1, a: pos{2, 0}, b: pos{2, 0}} // 藏在折叠块里的行
	_, _, _ = ed.ContextMenu().KeySpot()
	if len(ed.fold.folded) != foldedBefore {
		t.Errorf("单栏 KeySpot 展开了折叠：folded %d -> %d", foldedBefore, len(ed.fold.folded))
	}
	ed.sel = selection{side: 1, a: pos{4, 0}, b: pos{4, 0}} // 可见的 '}' 行
	sp2, _, _ := ed.ContextMenu().KeySpot()
	if sp2.Line != 4 {
		t.Errorf("单栏 KeySpot 可见行 = %d，要 4", sp2.Line)
	}
}

// TrimCaches、小地图增量失活、装订线字形缓存、括号/折叠缓存及 prepMarks 缓冲复用。
func TestCachesTrimAndMemoization(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	src := "func f() {\n\tx := (1 + 2)\n\ty := 3\n}\n"
	buf := text.NewBuffer(src)
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	d.ScrollY = 40
	d.Find.Open, d.Find.Text = true, "x"
	d.fold.fold(0)

	st := Style{
		Code:      th,
		Font:      wui.Font{Family: "monospace", Size: 13},
		Buf:       buf,
		Minimap:   true,
		Notes:     []Note{{Line: 0, Text: "  blame note"}},
		NoteColor: th.LineNumber,
		Squiggles: []Squiggle{{Range: Range{AL: 0, AO: 0, BL: 0, BO: 4}, Color: th.Deleted}},
	}
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(600).Height(200).Children(func() { View(c, "ed", d, st) })
	}, 600, 200)
	tt.Frame()
	if !d.cache.glyphsReady || len(d.cache.shaped) == 0 || len(d.cache.m) == 0 {
		t.Fatalf("首帧后缓存应已建立：glyphsReady=%v shaped=%d m=%d", d.cache.glyphsReady, len(d.cache.shaped), len(d.cache.m))
	}
	sqPtr := &d.cache.sqMax[0]
	tt.Frame()
	if &d.cache.sqMax[0] != sqPtr {
		t.Error("第二帧 prepMarks 应复用 sqMax 底层切片")
	}

	// fold.can 与 matchBracket 缓存命中与失活
	d.fold.unfold(0)
	if !d.fold.can(0) || len(d.fold.canCache) == 0 {
		t.Fatalf("fold.can(0) 应返回 true 并写入缓存：%v", d.fold.canCache)
	}
	at, m, ok := d.cache.matchBracket(pos{1, strings.IndexByte(d.lines[1][1], '(')})
	if !ok || at.line != 1 || m.line != 1 || !d.cache.brk.set {
		t.Fatalf("matchBracket 缓存未生效：at=%v m=%v ok=%v set=%v", at, m, ok, d.cache.brk.set)
	}

	// 单栏编辑仅保留 first 之前的小地图缓存，删掉修改点及之后的旧行缓存
	d.mm.lines = map[int]mmLine{0: {src: d.lines[1][0]}, 1: {src: d.lines[1][1]}, 2: {src: d.lines[1][2]}, 3: {src: d.lines[1][3]}}
	edited := []string{d.lines[1][0], "\tx := (9 + 9)"}
	d.update(edited, edited)
	if _, keep0 := d.mm.lines[0]; !keep0 {
		t.Error("未改动的前缀行 0 小地图缓存应保留")
	}
	for _, k := range []int{1, 2, 3} {
		if _, stale := d.mm.lines[k]; stale {
			t.Errorf("改动点及已删除行 %d 的小地图缓存未被清理", k)
		}
	}
	if d.cache.brk.set || len(d.fold.canCache) != 0 {
		t.Error("update 后应清空括号与折叠判定缓存")
	}

	// TrimCaches 清理重缓存但保留滚动、选区、折叠与查找状态
	longBuf := text.NewBuffer("func f() {\n\tx := (1 + 2)\n\ty := 3\n}\n" + strings.Repeat("var pad = 0\n", 40))
	st.Buf = longBuf
	d.SetBuffer(longBuf, editor.LanguageFor("a.go"))
	d.fold.fold(0)
	d.ScrollY = 24
	d.sel = selection{side: 1, a: pos{0, 2}, b: pos{0, 5}}
	d.Find.Open, d.Find.Text = true, "func"
	tt.Frame()
	if d.ScrollY != 24 {
		t.Fatalf("TrimCaches 前 ScrollY 被夹紧为 %v，测试样本行数不够", d.ScrollY)
	}
	TrimCaches(d)
	if d.cache.m != nil || d.cache.shaped != nil || d.mm.lines != nil || d.fold.canCache != nil {
		t.Errorf("TrimCaches 未清干净：m=%v shaped=%v mm=%v can=%v", d.cache.m, d.cache.shaped, d.mm.lines, d.fold.canCache)
	}
	if d.ScrollY != 24 || d.sel.a != (pos{0, 2}) || d.sel.b != (pos{0, 5}) || !d.fold.has(0) || !d.Find.Open || d.Find.Text != "func" {
		t.Errorf("TrimCaches 破坏了用户状态：scroll=%v sel=%v fold=%v find=%+v", d.ScrollY, d.sel, d.fold.folded, d.Find)
	}
	TrimCaches(nil) // nil 安全
}

// 回归测试：restyle() 换字体/字号/Tab 宽时必须重置 lc.widest，同时 ensureGlyphs 预计算 0-9 的实际步进宽 digitAdv。
func TestRestyleResetsWidestAndDigitAdv(t *testing.T) {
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

	// ensureGlyphs 为 0-9 预计算正值步进宽
	d.cache.ensureGlyphs(st.Font)
	for i, adv := range d.cache.digitAdv {
		if adv <= 0 {
			t.Errorf("digitAdv[%d] = %v，应 > 0", i, adv)
		}
	}
}

// 最宽的那行改短了：排好的那行扔掉时按还排着的重算最宽，横向滚动的范围跟着缩回来（不一直停在历史最大）。
func TestWidestShrinksAfterEdit(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	buf := text.NewBuffer("short\n" + strings.Repeat("wideToken ", 40) + "\n")
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 14}, Tab: 4, Buf: buf}
	d.cache.restyle(&st)
	short := d.cache.line(1, 0, &st).w
	d.cache.line(1, 1, &st)
	if d.cache.widest[1] <= short {
		t.Fatalf("长行排好后 widest 该比短行宽：%v ≤ %v", d.cache.widest[1], short)
	}
	// 同一行内改（行数不变）、和删掉那一行（行数变）两条路都要缩
	d.cache.applyEdit(1, 1, 1, 1, 2)
	if d.cache.widest[1] != short {
		t.Errorf("改了最宽那行后 widest=%v，该回到还排着的 %v", d.cache.widest[1], short)
	}
	d.cache.line(1, 1, &st)
	d.cache.applyEdit(1, 1, 2, 1, 2)
	if d.cache.widest[1] != short {
		t.Errorf("删了最宽那行后 widest=%v，该回到还排着的 %v", d.cache.widest[1], short)
	}
}
