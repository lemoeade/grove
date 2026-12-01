package ged

import (
	"github.com/lemoeade/grove/internal/text"
	"slices"
	"strings"
	"testing"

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
	d.update(lines, linesOf(buf))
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

// 几个光标一起打字是一步撤销；撤销后回到一个光标。
func TestMultiCursorTypeUndo(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := cursorsState(t, "a|\nb|\nc|")
	d.editInput(wui.InputEvent{Kind: wui.InputText, Text: "x"}, g, s)
	d.editInput(wui.InputEvent{Kind: wui.InputText, Text: "y"}, g, s)
	if got := cursorsText(d); got != "axy|\nbxy|\ncxy|" {
		t.Fatalf("打字：%q", got)
	}
	d.editInput(wui.InputEvent{Kind: wui.InputCommand, Text: "undo"}, g, s)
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
	s.Copy = func(t string) { copied = t }
	d.editInput(wui.InputEvent{Kind: wui.InputCommand, Text: "cut"}, g, s)
	if copied != "ab\ncd" || cursorsText(d) != "| |" {
		t.Fatalf("剪切：拷了 %q，剩 %q", copied, cursorsText(d))
	}
	s.Paste = func() string { return "1\n2" }
	d.editInput(wui.InputEvent{Kind: wui.InputCommand, Text: "paste"}, g, s)
	if got := cursorsText(d); got != "1| 2|" {
		t.Fatalf("一个光标一行：%q", got)
	}
	s.Paste = func() string { return "z" }
	d.editInput(wui.InputEvent{Kind: wui.InputCommand, Text: "paste"}, g, s)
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

// 大小写转换的几种写法。
func TestCaseFuncs(t *testing.T) {
	for _, c := range []struct {
		cmd      editor.Command
		in, want string
	}{
		{editor.TitleCase, "hello world", "Hello World"},
		{editor.SnakeCase, "helloWorld", "hello_world"},
		{editor.CamelCase, "hello_world", "helloWorld"},
		{editor.KebabCase, "HelloWorld", "hello-world"},
	} {
		f := caseFunc(c.cmd)
		if f == nil {
			t.Errorf("%v：没有转换", c.cmd)
			continue
		}
		if got := f(c.in); got != c.want {
			t.Errorf("%v(%q) = %q，应为 %q", c.cmd, c.in, got, c.want)
		}
	}
}

// 在选中的字里查找：只找选区里的。
func TestFindInSelection(t *testing.T) {
	d, _ := cursorsState(t, "ab\n^ab\nab|\nab")
	d.search.toggleScope()
	if !d.search.InSelection() {
		t.Fatal("没开在选中的字里查找")
	}
	d.search.q = "ab"
	d.search.run()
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
	n := len(d.hist.undos)
	d.exec(editor.SortLines, d.sel.b, g, s)
	d.replace(s, pos{1, 0}, pos{1, 1}, "b", editOther) // 换成一样的字（替换成和匹配一样的）
	if got := s.Buf.String(); got != "a\nb\ncxy" {
		t.Fatalf("after no-op edits: %q", got)
	}
	if len(d.hist.undos) != n {
		t.Fatalf("no-op edit recorded an undo step: %v", d.hist.undos)
	}
	d.hist.undo(s, false)
	if got := s.Buf.String(); got != "a\nb\nc" {
		t.Fatalf("undo after no-op edit = %q, want the whole typing group undone", got)
	}

	// 多光标里每个都没改字：也不记
	d, s = cursorsState(t, "a|\nb|\nc")
	n = len(d.hist.undos)
	d.eachCursor(s, func(i int) { d.replace(s, pos{i, 0}, pos{i, 1}, d.lines[1][i][:1], editOther) })
	if len(d.hist.undos) != n {
		t.Fatalf("no-op multi-cursor edit recorded an undo step: %v", d.hist.undos)
	}
}
