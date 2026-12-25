package ged

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// cursorsState 同 editState，但可以有好几个光标：每个 “|” 是一个光标，紧挨在它前面的 “^” 是它选中的字的起点；
// 最后一个是主光标。造出来的是单栏编辑器。
func cursorsState(t *testing.T, src string) (*Diff, *Style) {
	t.Helper()
	var all []selection
	var lines []string
	var anchor *pos
	for i, l := range strings.Split(src, "\n") {
		var b strings.Builder
		for j := 0; j < len(l); j++ {
			switch l[j] {
			case '^':
				p := pos{i, b.Len()}
				anchor = &p
			case '|':
				p := pos{i, b.Len()}
				a := p
				if anchor != nil {
					a, anchor = *anchor, nil
				}
				all = append(all, selection{side: 1, a: a, b: p})
			default:
				b.WriteByte(l[j])
			}
		}
		lines = append(lines, b.String())
	}
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	s := &Style{Buf: buf}
	d := NewEditor()
	d.lang = editor.LanguageFor("a.go")
	d.setLines(lines, text.Lines(buf), d.lang)
	d.editable = true
	d.sel = all[len(all)-1]
	d.setCursors(all, len(all)-1)
	return d, s
}

// cursorsText 是现在的字，每个光标照 cursorsState 的写法标回去（选中的字倒着选时 “^” 在 “|” 后面）。
func cursorsText(d *Diff) string {
	lines := slices.Clone(d.lines[1])
	sels := d.snapSel()
	type mark struct {
		p pos
		m string
	}
	var ms []mark
	for _, c := range sels {
		ms = append(ms, mark{c.b, "|"})
		if c.a != c.b {
			ms = append(ms, mark{c.a, "^"})
		}
	}
	// 从后往前插，同一处 “^” 先插（落在 “|” 后面）
	slices.SortStableFunc(ms, func(x, y mark) int {
		if x.p != y.p {
			if x.p.less(y.p) {
				return 1
			}
			return -1
		}
		if x.m == "^" {
			return -1
		}
		return 1
	})
	for _, k := range ms {
		l := lines[k.p.line]
		lines[k.p.line] = l[:k.p.off] + k.m + l[k.p.off:]
	}
	return strings.Join(lines, "\n")
}

func TestMultiCursorCommands(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		name     string
		cmd      editor.Command
		in, want string
	}{
		{"每个光标退格", editor.Backspace, "ab|\ncd|", "a|\nc|"},
		{"同一行两个光标", editor.Backspace, "ab|cd|", "a|c|"},
		{"挪行：行挨着的并成一块", editor.MoveLinesDown, "a|\nb|\nc", "c\na|\nb|"},
		{"挪行：分开的各挪各的", editor.MoveLinesDown, "a|\nx\nb|\ny", "x\na|\ny\nb|"},
		{"挪行：一块的最后一行是空行", editor.MoveLinesUp, "x\n|a\n|", "|a\n|\nx"},
		{"删行：一块的最后一行是空行", editor.DeleteLine, "x\na|\n|\ny", "x\n|y"},
		{"复制行：一块的最后一行是空行", editor.DuplicateLinesDown, "a|\n|\ny", "a\n\na|\n|\ny"},
		{"缩进", editor.Indent, "a|\nb\nc|", "\ta|\nb\n\tc|"},
		{"注释", editor.ToggleComment, "a|\nb\nc|", "// a|\nb\n// c|"},
		{"转大写", editor.Uppercase, "^ab| ^cd|", "^AB| ^CD|"},
		{"取消：只留主光标", editor.Cancel, "a|\nb|", "a\nb|"},
		{"选中的字拆成每行一个光标", editor.SplitSelectionIntoLines, "^ab\ncd\nef|", "^ab|\n^cd|\n^ef|"},
		{"所有一样的都选上", editor.SelectAllMatches, "^ab| x ab y ab", "^ab| x ^ab| y ^ab|"},
	} {
		d, s := cursorsState(t, c.in)
		d.exec(c.cmd, d.sel.b, g, s)
		if got := cursorsText(d); got != c.want {
			t.Errorf("%s：\n得到 %q\n应为 %q", c.name, got, c.want)
		}
	}
}

// 选区往上长到并起来以后光标还在上头：再按 ⇧↑ 接着往上选，不往回缩。
func TestMergedSelectionDirection(t *testing.T) {
	d, s := cursorsState(t, "|xx\nab\ncd")
	up := []selection{{side: 1, a: pos{1, 2}, b: pos{1, 0}}, {side: 1, a: pos{2, 2}, b: pos{1, 1}}}
	down := []selection{{side: 1, a: pos{1, 0}, b: pos{2, 1}}, {side: 1, a: pos{2, 0}, b: pos{2, 2}}}
	caret := selection{side: 1, a: pos{1, 1}, b: pos{1, 1}}
	for _, c := range []struct {
		all  []selection
		want selection
	}{
		{up, selection{side: 1, a: pos{2, 2}, b: pos{1, 0}}},
		{append(slices.Clone(up), caret), selection{side: 1, a: pos{2, 2}, b: pos{1, 0}}},
		{down, selection{side: 1, a: pos{1, 0}, b: pos{2, 2}}},
	} {
		for prim := range c.all {
			d.setCursors(slices.Clone(c.all), prim)
			if len(d.extra) != 0 || d.sel != c.want {
				t.Errorf("%v 主光标是第 %d 个：并成 %v %v，应为 %v", c.all, prim, d.sel, d.extra, c.want)
			}
		}
	}
	d.setCursors(up, 1)
	d.exec(editor.SelectLeft, d.sel.b, geom{h: 400, lh: 20}, s)
	if got := cursorsText(d); got != "xx|\nab\ncd^" {
		t.Errorf("接着往前选：%q", got)
	}
}

// 几个光标一起打字是一步撤销；撤销后回到一个光标。
func TestMultiCursorTypeUndo(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := cursorsState(t, "a|\nb|\nc|")
	d.editInput(InputEvent{Kind: InputText, Text: "x"}, g, s)
	d.editInput(InputEvent{Kind: InputText, Text: "y"}, g, s)
	if got := cursorsText(d); got != "axy|\nbxy|\ncxy|" {
		t.Fatalf("打字：%q", got)
	}
	d.editInput(InputEvent{Kind: InputCommand, Text: "undo"}, g, s)
	if got := strings.Join(d.lines[1], "\n"); got != "a\nb\nc" {
		t.Fatalf("撤一步：%q", got)
	}
	if len(d.extra) != 0 {
		t.Errorf("撤销后还有 %d 个别的光标", len(d.extra))
	}
}

// 复制：每个光标选中的字一行一个；粘贴：行数和光标数一样时一个光标一行，不然每处贴整段。
func TestMultiCursorCopyPaste(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := cursorsState(t, "^ab| ^cd|")
	var copied string
	s.Copy = func(c text.Copied) { copied = c.Text }
	d.editInput(InputEvent{Kind: InputCommand, Text: "cut"}, g, s)
	if copied != "ab\ncd" || cursorsText(d) != "| |" {
		t.Fatalf("剪切：拷了 %q，剩 %q", copied, cursorsText(d))
	}
	s.Paste = func() text.Copied { return text.Copied{Text: "1\n2"} }
	d.editInput(InputEvent{Kind: InputCommand, Text: "paste"}, g, s)
	if got := cursorsText(d); got != "1| 2|" {
		t.Fatalf("一个光标一行：%q", got)
	}
	s.Paste = func() text.Copied { return text.Copied{Text: "z"} }
	d.editInput(InputEvent{Kind: InputCommand, Text: "paste"}, g, s)
	if got := cursorsText(d); got != "1z| 2z|" {
		t.Fatalf("每处贴整段：%q", got)
	}
}

// ⌘D：没选字时选中光标处的词，选了字时在下一处一样的字加一个光标（已经有光标的跳过）。
func TestSelectNextAddsCursor(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := cursorsState(t, "fo|o bar foo foo")
	for _, want := range []string{"^foo| bar foo foo", "^foo| bar ^foo| foo", "^foo| bar ^foo| ^foo|", "^foo| bar ^foo| ^foo|"} {
		d.exec(editor.SelectNext, d.sel.b, g, s)
		if got := cursorsText(d); got != want {
			t.Fatalf("得到 %q，应为 %q", got, want)
		}
	}
	// 撤销选区变化一步步退回去
	d.exec(editor.UndoSelection, d.sel.b, g, s)
	if got := cursorsText(d); got != "^foo| bar ^foo| foo" {
		t.Fatalf("撤销选区变化：%q", got)
	}
}

// 扩大选区：词 → 括号里 → 连括号 → 整行……；缩小一层层退回去。
func TestSelectLargerSmaller(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := cursorsState(t, "f(ab|c, d)")
	steps := []string{"f(^abc|, d)", "f(^abc, d|)", "f^(abc, d)|"}
	for _, want := range steps {
		d.exec(editor.SelectLarger, d.sel.b, g, s)
		if got := cursorsText(d); got != want {
			t.Fatalf("扩大：得到 %q，应为 %q", got, want)
		}
	}
	d.exec(editor.SelectSmaller, d.sel.b, g, s)
	if got := cursorsText(d); got != steps[1] {
		t.Fatalf("缩小：%q", got)
	}
}

// 排序、去重、倒序：没选字时整个文件，结尾的空行不动。
func TestManipLines(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		cmd      editor.Command
		in, want string
	}{
		{editor.SortLines, "c\na|\nb\n", "a\nb\nc\n|"},
		{editor.ReverseLines, "a\nb\nc|", "c\nb\na|"},
		{editor.UniqueLines, "^a\na\nb|\nb", "^a\nb|\nb"},
	} {
		d, s := cursorsState(t, c.in)
		d.exec(c.cmd, d.sel.b, g, s)
		if got := strings.Join(d.lines[1], "\n"); got != strings.NewReplacer("|", "", "^", "").Replace(c.want) {
			t.Errorf("%v：得到 %q，应为 %q", c.cmd, got, c.want)
		}
	}
}

// 在选中的字里查找：只找选区里的。
func TestFindInSelection(t *testing.T) {
	d, _ := cursorsState(t, "ab\n^ab\nab|\nab")
	d.search.ToggleScope()
	if d.search.scope == nil {
		t.Fatal("没开在选中的字里查找")
	}
	d.search.Set("ab")
	if n := len(d.search.matches); n != 2 {
		t.Fatalf("找到 %d 处，应为 2", n)
	}
}

// 下一处改动：从当前行往下（往上）找，到头绕回来。
func TestNextChange(t *testing.T) {
	cs := []Change{{Start: 2, End: 3}, {Start: 8, End: 10}}
	for _, c := range []struct{ line, dir, want int }{{0, 1, 2}, {2, 1, 8}, {9, 1, 2}, {5, -1, 2}, {1, -1, 8}} {
		if got, ok := nextChange(cs, c.line, c.dir); !ok || got != c.want {
			t.Errorf("从 %d 往 %d：得到 %d（%v），应为 %d", c.line, c.dir, got, ok, c.want)
		}
	}
}

// 没改动字的编辑（已经排好的再排一遍）不记撤销步：接着撤销撤的还是前面连着打的那一步。
func TestNoopEditNoUndoStep(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := cursorsState(t, "a\nb\nc|")
	d.typeText(s, "x", editTyping)
	d.typeText(s, "y", editTyping)
	if got := s.Buf.String(); got != "a\nb\ncxy" {
		t.Fatalf("typed: %q", got)
	}
	d.exec(editor.SortLines, d.sel.b, g, s)
	d.replace(s, pos{1, 0}, pos{1, 1}, "b", editOther) // 换成一样的字（替换成和匹配一样的）
	if got := s.Buf.String(); got != "a\nb\ncxy" {
		t.Fatalf("after no-op edits: %q", got)
	}
	d.undo(s, false)
	if got := s.Buf.String(); got != "a\nb\nc" || s.Buf.CanUndo() {
		t.Fatalf("undo after no-op edit = %q, want the whole typing group undone and nothing left", got)
	}

	// 多光标里每个都没改字：也不记；只有后面的光标改了字：另起一步，不并进前面打的字
	d, s = cursorsState(t, "a|\nb|\nc")
	d.eachCursor(s, func(i int) { d.replace(s, pos{i, 0}, pos{i, 1}, d.lines[1][i][:1], editOther) })
	if s.Buf.CanUndo() {
		t.Fatal("no-op multi-cursor edit recorded an undo step")
	}
	d.eachCursor(s, func(int) { d.typeText(s, "x", editTyping) })
	d.eachCursor(s, func(i int) { d.replace(s, pos{i, 0}, pos{i, 1}, []string{"A", "b"}[i], editOther) })
	if got := s.Buf.String(); got != "Ax\nbx\nc" {
		t.Fatalf("changed one line of two: %q", got)
	}
	d.undo(s, false)
	if got := s.Buf.String(); got != "ax\nbx\nc" {
		t.Fatalf("undo took back %q, want only the last command undone", got)
	}
}

// 字从外面换了：多出来的光标夹到还在的行里、叠在一起的并掉。换了内容、放光标、跳到某行、⌘ 点、在选区外右键：只剩一个光标。
func TestExtraCursorsFollowContent(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	d, _ := cursorsState(t, "abcdef|\n123456|\nxyz|")
	// 模拟外部修改让文件缩短为 1 行 "ab"（keep=true）
	d.setLines([]string{"ab"}, []string{"ab"}, d.lang)
	if len(d.extra) != 0 {
		t.Errorf("缩成同一位置后 d.extra 应去重为空，得到 %v", d.extra)
	}
	if d.sel.b != (pos{0, 2}) {
		t.Errorf("主光标 = %v，要 {0 2}", d.sel.b)
	}

	// !keep 时直接清空 d.extra
	d, _ = cursorsState(t, "a|\nb|\nc|")
	d.aligned = nil
	d.setLines([]string{"a", "b", "c"}, []string{"a", "b", "c"}, d.lang)
	if len(d.extra) != 0 {
		t.Errorf("!keep 应清空 d.extra：%v", d.extra)
	}

	// PlaceCaret 清空 d.extra
	d, _ = cursorsState(t, "a|\nb|\nc|")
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
	d, s := cursorsState(t, "alpha|\nbeta|\ngamma|")
	s.Code = th
	s.Font = wui.Font{Family: "monospace", Size: 13}
	jumped := false
	s.Definition = func(line, off int) { jumped = true }
	tt := mounted(d, func() Style { return *s }, 400, 200)
	tt.Frame()
	g := d.geomNow(s)
	d.input(InputEvent{
		Kind:   InputPointerDown,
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
	d.style = *s
	d.w, d.lh = 400, 20
	d.menu.at(InputEvent{X: g.paneX[1] + g.textX + 2, Y: g.lh / 2}, g, s)
	if len(d.extra) != 0 {
		t.Errorf("右键后 d.extra = %v", d.extra)
	}
}

// 一千个光标一起打字、退格、粘贴、换行：字、每个光标的位置都对，一步撤销，不慢。
func TestMultiCursor1000(t *testing.T) {
	prevVerify := verifyLines
	verifyLines = true
	defer func() { verifyLines = prevVerify }()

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
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	d.editable = true
	sels := make([]selection, n)
	for i := range n {
		p := pos{i, len("item_0000")}
		sels[i] = selection{side: 1, a: p, b: p}
	}
	d.setCursors(sels, n-1)
	g := geom{h: 600, lh: 20}

	start := testutil.CPUTime(t)
	// 1) 打字
	d.editInput(InputEvent{Kind: InputText, Text: "_ok"}, g, s)
	// 2) 退格
	d.exec(editor.Backspace, d.sel.b, g, s)
	// 3) 粘贴
	s.Paste = func() text.Copied { return text.Copied{Text: "K!"} }
	d.editInput(InputEvent{Kind: InputCommand, Text: "paste"}, g, s)
	// 4) 换行
	d.exec(editor.Newline, d.sel.b, g, s)
	elapsed := testutil.CPUTime(t) - start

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
		t.Errorf("1000 个光标改 4 次用了 %v CPU", elapsed)
	}

	// 单步撤销撤回最后一次批量换行
	d.exec(editor.Undo, d.sel.b, g, s)
	if len(d.lines[1]) != n {
		t.Fatalf("撤销换行后行数 = %d，要 %d", len(d.lines[1]), n)
	}
}

// 一行里几千个光标（一行压缩过的 JSON 里选中所有相同的）一起打字、退格：字、每个光标的位置都对，时间跟光标数走。
// 以前每个光标改完字都把这一行里它后面的光标一个个挪一遍（平方），一万个光标打一个字要大半秒。
func TestMultiCursorOneLine(t *testing.T) {
	prevVerify := verifyLines
	verifyLines = true
	defer func() { verifyLines = prevVerify }()

	const n = 3000
	buf := text.NewBuffer(strings.Repeat("ab,", n) + "\nab\ntail")
	s := &Style{Buf: buf}
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.txt"))
	d.editable = true
	sels := make([]selection, n+1)
	for i := range n {
		sels[i] = selection{side: 1, a: pos{0, 3 * i}, b: pos{0, 3*i + 2}}
	}
	sels[n] = selection{side: 1, a: pos{1, 0}, b: pos{1, 2}} // 别的行里也有一个
	d.setCursors(sels, n)
	g := geom{h: 600, lh: 20}
	check := func(step, word string) {
		t.Helper()
		if want := []string{strings.Repeat(word+",", n), word, "tail"}; !slices.Equal(d.lines[1], want) {
			t.Fatalf("%s以后字不对：第 0 行 %d 字节（要 %d），第 1 行 %q", step, len(d.lines[1][0]), len(want[0]), d.lines[1][1])
		}
		all, _ := d.cursors()
		if len(all) != n+1 {
			t.Fatalf("%s以后光标数 = %d，要 %d", step, len(all), n+1)
		}
		for i, c := range all {
			want := pos{0, i*(len(word)+1) + len(word)}
			if i == n {
				want = pos{1, len(word)}
			}
			if c.a != want || c.b != want {
				t.Fatalf("%s以后光标 %d = %v..%v，要 %v", step, i, c.a, c.b, want)
			}
		}
	}
	d.editInput(InputEvent{Kind: InputText, Text: "xyz"}, g, s)
	check("打字", "xyz")
	d.exec(editor.Backspace, d.sel.b, g, s)
	check("退格", "xy")
	d.exec(editor.Undo, d.sel.b, g, s) // 一步撤销撤回退格
	if want := []string{strings.Repeat("xyz,", n), "xyz", "tail"}; !slices.Equal(d.lines[1], want) {
		t.Fatalf("撤销退格以后第 0 行 %d 字节（要 %d），第 1 行 %q", len(d.lines[1][0]), len(want[0]), d.lines[1][1])
	}

	// 只量挪光标的那一步：三万个光标在一行里从后往前各插一个字
	const many = 30000
	all := make([]selection, many)
	for i := range all {
		p := pos{3, 3*i + 2}
		all[i] = selection{side: 1, a: p, b: p}
	}
	m := movedSels{all: all, upTo: make([]int, many)}
	start, cpu := time.Now(), testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
	for i := many - 1; i >= 0; i-- {
		p := all[i].b
		c := change{a: p, b: p, e: pos{p.line, p.off + 1}}
		all[i] = selection{side: 1, a: c.e, b: c.e}
		m.follow([]change{c}, i, i)
	}
	m.finish()
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(200*time.Millisecond) {
		t.Errorf("一行里 %d 个光标各改一个字，挪光标用了 %v CPU（墙上 %v）", many, el, time.Since(start))
	}
	for i, c := range all {
		if want := (pos{3, 3*i + 2 + i + 1}); c.a != want || c.b != want {
			t.Fatalf("挪完以后光标 %d = %v..%v，要 %v", i, c.a, c.b, want)
		}
	}
}

// 几个光标改的字叠在一起（配对括号退格、同行删到行首）也不乱位。
func TestMultiCursorOverlap(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		name     string
		cmd      editor.Command
		in, want string
	}{
		{"括号间双光标退格", editor.Backspace, "a(|)|", "a|"},
		{"同行双光标删到行首", editor.DeleteToLineStart, "ab|cd|", "|"},
		{"同行双光标向右删词", editor.DeleteWordRight, "a|b|c", "a|"},
		{"同行双光标剪到行尾", editor.CutToLineEnd, "ab|cd|ef", "ab|"},
		{"同一个词里双光标向左删词", editor.DeleteWordLeft, "x\nfoo|bar|", "x\n|"},
		{"同一个词里双光标向左删词，前面的词不动", editor.DeleteWordLeft, "one foo|bar|", "one |"},
		{"一个在行尾的双光标向右删词", editor.DeleteWordRight, "foo|bar|\nnext", "foo|next"},
		{"一个在行尾的双光标剪到行尾", editor.CutToLineEnd, "ab|c|\nde", "ab|de"},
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
	s.Copy = func(c text.Copied) { copied = c.Text }
	d.exec(editor.CutToLineEnd, d.sel.b, g, s)
	if got := cursorsText(d); got != "a|\nd|\ng|" {
		t.Errorf("CutToLineEnd 文本 = %q", got)
	}
	if copied != "bc\nef\nh" {
		t.Errorf("CutToLineEnd 剪贴板 = %q，要 %q", copied, "bc\nef\nh")
	}
	d, s = cursorsState(t, "ab|cd|ef") // 一行里的两个光标剪的是同一段
	s.Copy = func(c text.Copied) { copied = c.Text }
	if d.exec(editor.CutToLineEnd, d.sel.b, g, s); copied != "cdef" {
		t.Errorf("同一行两个光标 CutToLineEnd 剪贴板 = %q，要 %q", copied, "cdef")
	}
}

// 在 Diff 旧的一边选过字再回到新的一边：撤销选区变化退到新的一边上次的地方，不拿旧的一边的行号当新的。
func TestUndoSelectionSkipsOldSide(t *testing.T) {
	d, s := editState(t, "one\ntwo\nth|ree", "a.txt")
	d.buf = s.Buf
	d.lines[0] = []string{"other", "old", "lines", "here"}
	press := func(side int, p pos) { received{InputEvent{Clicks: 1}, d, geom{}, s}.pressText(side, p, false) }
	press(0, pos{3, 1})
	press(1, pos{0, 1})
	d.exec(editor.UndoSelection, d.sel.b, geom{h: 400, lh: 20}, s)
	if got := editText(d); got != "one\ntwo\nth|ree" {
		t.Errorf("得到 %q", got)
	}
}

// 几个光标上下挪、往下多加光标时各自记着自己那一列：穿过短的一行再回到长的一行还在那一列；收成一个以后照它自己的。
// 翻页时几个光标都翻，只滚一页。
func TestMultiCursorColumns(t *testing.T) {
	g := geom{h: 400, lh: 20}
	view := func(src string) (*Diff, *Style) {
		d, s := cursorsState(t, src)
		s.Code, s.Font = DefaultTheme(wui.LightTheme()), wui.Font{Family: "monospace", Size: 13}
		return d, s
	}
	src := "abcd|ef\n\nabcdef\nab|cdef\n\nabcdef"
	for _, c := range []struct {
		name     string
		cmds     []editor.Command
		in, want string
	}{
		{"往下两行", []editor.Command{editor.MoveDown, editor.MoveDown}, src, "abcdef\n\nabcd|ef\nabcdef\n\nab|cdef"},
		{"往下再收成一个", []editor.Command{editor.MoveDown, editor.Cancel, editor.MoveDown}, src, "abcdef\n\nabcdef\nabcdef\n\nab|cdef"},
		{"往左以后重新记", []editor.Command{editor.MoveDown, editor.MoveUp, editor.MoveLeft, editor.MoveDown, editor.MoveDown}, src,
			"abcdef\n\nabc|def\nabcdef\n\na|bcdef"},
		{"往下加两个", []editor.Command{editor.AddCursorBelow, editor.AddCursorBelow}, "abcd|ef\n\nabcdef", "abcd|ef\n|\nabcd|ef"},
		{"往上加两个", []editor.Command{editor.AddCursorAbove, editor.AddCursorAbove}, "abcdef\n\nabcd|ef", "abcd|ef\n|\nabcd|ef"},
		{"加了再往下", []editor.Command{editor.AddCursorBelow, editor.MoveDown}, "abcd|ef\n\nabcdef", "abcdef\n|\nabcd|ef"},
	} {
		d, s := view(c.in)
		for _, cmd := range c.cmds {
			d.exec(cmd, d.sel.b, g, s)
		}
		if got := cursorsText(d); got != c.want {
			t.Errorf("%s：得到 %q，要 %q", c.name, got, c.want)
		}
	}

	d, s := view("a|\nb|" + strings.Repeat("\nx", 100))
	d.exec(editor.MovePageDown, d.sel.b, g, s)
	if got := d.Selections(); len(got) != 2 || got[0].BL != 18 || got[1].BL != 19 || d.ScrollY != 18*g.lh {
		t.Errorf("翻一页：光标 %v，滚到 %v", got, d.ScrollY)
	}
}

// 两处折叠交错着（里面那处的头藏在外面那处里，自己又长出一截）：展开外面那处以后里面那处才管用，别的光标不能就此藏进去。
func TestSetSelectionsCrossedFolds(t *testing.T) {
	buf := text.NewBuffer("f(\nx\ny {\nz\n) w\nv\n}")
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf}
	d := NewEditor()
	mounted(d, func() Style { d.SetBuffer(buf, editor.LanguageFor("a.go")); return s }, 300, 200)
	if !d.fold.fold(2) || !d.fold.fold(0) {
		t.Fatal("折不起来")
	}
	at := func(l int) Range { return Range{AL: l, BL: l} }
	d.SetSelections([]Range{at(5), at(1), at(6)}, true)
	for _, h := range d.fold.heads() {
		if h[0] < 5 && h[1] >= 5 {
			t.Errorf("第 5 行有光标却藏着：折着 %v", d.Folded())
		}
	}
}
