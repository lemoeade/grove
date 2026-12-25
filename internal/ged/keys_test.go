package ged

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// editState 拿一段字造一个就地编辑着的 Diff：“|” 是光标，“^” 是选中的字的起点（没有就是没选）。
func editState(t *testing.T, src, file string) (*Diff, *Style) {
	t.Helper()
	var a, b pos
	hasA := false
	var lines []string
	for i, l := range strings.Split(src, "\n") {
		for {
			ka, kb := strings.IndexByte(l, '^'), strings.IndexByte(l, '|')
			switch {
			case ka >= 0 && (kb < 0 || ka < kb):
				a, hasA = pos{i, ka}, true
				l = l[:ka] + l[ka+1:]
				continue
			case kb >= 0:
				b = pos{i, kb}
				l = l[:kb] + l[kb+1:]
				continue
			}
			break
		}
		lines = append(lines, l)
	}
	if !hasA {
		a = b
	}
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	s := &Style{Buf: buf}
	d := NewDiff()
	if file != "" {
		d.lang = editor.LanguageFor(file)
	}
	d.setLines(lines, text.Lines(buf), d.lang)
	d.editable = true
	d.sel = selection{side: 1, a: a, b: b}
	return d, s
}

// editText 是 Diff 新的一边现在的字，光标、选中的起点照 editState 的写法标回去。
func editText(d *Diff) string {
	lines := append([]string(nil), d.lines[1]...)
	mark := func(p pos, m string) {
		lines[p.line] = lines[p.line][:p.off] + m + lines[p.line][p.off:]
	}
	a, b := d.sel.a, d.sel.b
	if a == b {
		mark(b, "|")
	} else if b.less(a) {
		mark(a, "^")
		mark(b, "|")
	} else {
		mark(b, "|")
		mark(a, "^")
	}
	return strings.Join(lines, "\n")
}

func TestEditCommands(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		name, file string
		cmd        editor.Command
		in, want   string
	}{
		{"⌥↓ 挪行", "a.go", editor.MoveLinesDown, "a|\nb\nc", "b\na|\nc"},
		{"⌥↑ 挪几行", "a.go", editor.MoveLinesUp, "x\n^a\nb|\nc", "^a\nb|\nx\nc"},
		{"⌥↑ 到顶不动", "a.go", editor.MoveLinesUp, "a|\nb", "a|\nb"},
		{"选到下一行行头不算那行", "a.go", editor.MoveLinesDown, "^a\n|b\nc", "b\n^a\n|c"},
		{"⇧⌥↓ 复制行", "a.go", editor.DuplicateLinesDown, "a|b\nc", "ab\na|b\nc"},
		{"⇧⌥↑ 复制行光标不动", "a.go", editor.DuplicateLinesUp, "a|b\nc", "a|b\nab\nc"},
		{"⇧⌘K 删行", "a.go", editor.DeleteLine, "a\nb|cd\ne", "a\ne|"},
		{"⇧⌘K 删最后一行", "a.go", editor.DeleteLine, "a\nb|", "a|"},
		{"⇧⌘K 光标留在第几个字", "a.go", editor.DeleteLine, "中文|字\nabcdef", "ab|cdef"},
		{"⌥↓ 整行挪到最后还选着整行", "a.go", editor.MoveLinesDown, "^a\nbc\n|d", "d\n^a\nbc|"},
		{"⌘↩ 下面开一行", "a.go", editor.NewlineBelow, "\tfo|o\nx", "\tfoo\n\t|\nx"},
		{"⌘↩ 开括号后面多缩一级", "a.go", editor.NewlineBelow, "if |x {\n}", "if x {\n\t|\n}"},
		{"⇧⌘↩ 上面开一行", "a.go", editor.NewlineAbove, "x\n\tfo|o", "x\n\t|\n\tfoo"},
		{"⌘] 缩进", "a.go", editor.Indent, "^a\nb|", "\t^a\n\tb|"},
		{"⌘[ 减缩进", "a.go", editor.Outdent, "\ta|\n  b", "a|\n  b"},
		{"空格缩进的文件按空格", "a.py", editor.Indent, "def f():\n  re|turn 1", "def f():\n    re|turn 1"},
		{"Tab 插到下一格", "a.py", editor.Tab, "x = 1\n  y|", "x = 1\n  y |"},
		{"Tab 选了几行是缩进", "a.go", editor.Tab, "^a\nb|", "\t^a\n\tb|"},
		{"Tab 选了整行也是缩进", "a.go", editor.Tab, "x\n|ab^", "x\n|\tab^"},
		{"Tab 选了半行是换掉", "a.go", editor.Tab, "a^b|", "a\t|"},
		{"⇧Tab 减缩进", "a.go", editor.Backtab, "\t\tx|", "\tx|"},
		{"⌘/ 注释", "a.go", editor.ToggleComment, "\t^a\n\t\tb|", "\t// ^a\n\t// \tb|"},
		{"⌘/ 取消注释", "a.go", editor.ToggleComment, "\t// a|\n\t// b", "\ta|\n\t// b"},
		{"⌘/ 空行也加记号", "a.go", editor.ToggleComment, "a\n\t|\nb", "a\n\t// |\nb"},
		{"⌘/ 有字的几行里空行不加", "a.go", editor.ToggleComment, "^a\n\nb|", "// ^a\n\n// b|"},
		{"⌘/ CSS 用块注释", "a.css", editor.ToggleComment, "a { co|lor: red }", "/* a { co|lor: red } */"},
		{"⌘/ 纯文本不接", "", editor.ToggleComment, "a|", "a|"},
		{"⇧⌥A 空行上光标在注释里面", "a.go", editor.ToggleBlockComment, "\t|", "\t/* | */"},
		{"⇧⌥A 去掉块注释", "a.go", editor.ToggleBlockComment, "\t/* ^a\n\tb| */", "\t^a\n\tb|"},
		{"⇧⌥A 两个挨着的块注释不是一个", "a.go", editor.ToggleBlockComment, "/* a */| /* b */", "/* /* a */| /* b */ */"},
		{"⇧⌥A 再按一次还原", "a.go", editor.ToggleBlockComment, "/* /* a */| /* b */ */", "/* a */| /* b */"},
		{"⇧⌥A 头尾两行各是一个块注释", "a.go", editor.ToggleBlockComment, "^/* a */\nx\n/* b */|", "^/* /* a */\nx\n/* b */| */"},
		{"⇧⌥A 选到了上面的空行", "a.go", editor.ToggleBlockComment, "^\n/* a */|", "^/* \n/* a */| */"},
		{"⇧⌥A 开头和结尾不是同一个记号", "a.go", editor.ToggleBlockComment, "/*/|", "/* /*/| */"},
		{"⌃J 接行", "a.go", editor.JoinLines, "fo|o(\n\tx)", "foo(|x)"},
		{"⌃J 合并行注释", "a.go", editor.JoinLines, "// a|\n// b", "// a| b"},
		{"⌃J 两边都有字加空格", "a.go", editor.JoinLines, "a|\n   b", "a| b"},
		{"⌃J 空行和下一行不加空格", "a.go", editor.JoinLines, "x\n|\n\tfoo()\ny", "x\n|foo()\ny"},
		{"⌃J 接三行光标在头一个接缝", "a.go", editor.JoinLines, "^\na\nb|", "|a b"},
		{"⌃T 对调", "a.go", editor.Transpose, "a|bc", "ba|c"},
		{"⌃T 行尾对调前两个", "a.go", editor.Transpose, "ab|", "ba|"},
		{"⌃K 剪到行尾", "a.go", editor.CutToLineEnd, "a|bc\nd", "a|\nd"},
		{"⌃K 行尾剪换行", "a.go", editor.CutToLineEnd, "abc|\nd", "abc|d"},
		{"⌘⌫ 删到行头", "a.go", editor.DeleteToLineStart, "abc|d", "|d"},
		{"⌘⌫ 行头接到上一行", "a.go", editor.DeleteToLineStart, "ab\n|cd", "ab|cd"},
		{"⌘⌦ 删到行尾", "a.go", editor.DeleteToLineEnd, "a|bc\nd", "a|\nd"},
		{"⌘⌦ 行尾把下一行接上来", "a.go", editor.DeleteToLineEnd, "ab|\ncd", "ab|cd"},
		{"⌥⌫ 删一个词", "a.go", editor.DeleteWordLeft, "foo bar|", "foo |"},
		{"退格删一对空括号", "a.go", editor.Backspace, "f(|)", "f|"},
		{"↩ 括号里拆成三行", "a.go", editor.Newline, "\tif x {|}", "\tif x {\n\t\t|\n\t}"},
		{"↩ 开括号后多缩一级", "a.go", editor.Newline, "func f() {|", "func f() {\n\t|"},
		{"↩ Python 冒号后缩进", "a.py", editor.Newline, "def f():|", "def f():\n    |"},
		{"↩ 接着缩进", "a.go", editor.Newline, "\tx := 1|", "\tx := 1\n\t|"},
		{"⌘L 选行", "a.go", editor.SelectLine, "a\nb|c\nd", "a\n^bc\n|d"},
		{"⌘L 再按多选一行", "a.go", editor.SelectLine, "a\n^bc\n|d\ne", "a\n^bc\nd\n|e"},
		{"⌘D 选光标处的词", "a.go", editor.SelectNext, "foo ba|r bar", "foo ^bar| bar"},
		{"⌘D 选下一处", "a.go", editor.SelectNext, "foo ^bar| bar", "foo bar ^bar|"},
		{"⌘D 到尾绕回", "a.go", editor.SelectNext, "bar\nfoo ^bar|", "^bar|\nfoo bar"},
		{"⇧⌘\\ 到配对括号", "a.go", editor.MoveToBracket, "f|(a(b))", "f(a(b)|)"},
		{"⌃↓ 下一段", "a.go", editor.MoveParagraphDown, "a|\nb\n\nc", "a\nb\n|\nc"},
		{"去掉行尾空白", "a.go", editor.TrimTrailingWhitespace, "a  \nb|\t", "a\nb|"},
		{"⌘← 到缩进后", "a.go", editor.MoveLineStart, "\tab|c", "\t|abc"},
		{"⇧⌘→ 选到行尾", "a.go", editor.SelectLineEnd, "a|bc", "a^bc|"},
	} {
		d, s := editState(t, c.in, c.file)
		d.runEdit(c.cmd, d.sel.b, g, s)
		if got := editText(d); got != c.want {
			t.Errorf("%s：\n得到 %q\n应为 %q", c.name, got, c.want)
		}
	}
}

// 选了字时按 ↑ / ↓：从选中的那段的头往上、尾往下，不管光标在哪一头；⇧ 的还是挪光标那一头。
func TestVerticalFromSelection(t *testing.T) {
	for _, c := range []struct {
		cmd      editor.Command
		in, want string
	}{
		{editor.MoveUp, "ab\nc^d\nef\ng|h", "a|b\ncd\nef\ngh"},
		{editor.MoveDown, "ab\nc^d\nef\ng|h\nij", "ab\ncd\nef\ngh\ni|j"},
		{editor.MoveDown, "ab\nc^d\ne|f\ngh", "ab\ncd\nef\ng|h"},
		{editor.SelectUp, "ab\nc^d\nef\ng|h", "ab\nc^d\ne|f\ngh"},
	} {
		d, s := editState(t, c.in, "")
		s.Code, s.Font = DefaultTheme(wui.LightTheme()), wui.Font{Family: "monospace", Size: 13}
		d.exec(c.cmd, d.sel.b, geom{h: 400, lh: 20}, s)
		if got := editText(d); got != c.want {
			t.Errorf("%q：%q，应为 %q", c.in, got, c.want)
		}
	}
	// 光标在头上时（从下往上选的）往下，也从尾走
	d, s := editState(t, "ab\nc|d\nef\ngh", "")
	s.Code, s.Font = DefaultTheme(wui.LightTheme()), wui.Font{Family: "monospace", Size: 13}
	d.sel.a = pos{2, 1}
	d.exec(editor.MoveDown, d.sel.b, geom{h: 400, lh: 20}, s)
	if got := editText(d); got != "ab\ncd\nef\ng|h" {
		t.Errorf("从下往上选的往下：%q", got)
	}
}

// 打括号、引号自动补上另一半，打右边那个时跳过去，选了字时括起来。
func TestAutoClose(t *testing.T) {
	for _, c := range []struct {
		name, file, typed string
		in, want          string
	}{
		{"补右括号", "a.go", "(", "f|", "f(|)"},
		{"跳过补上的右括号", "a.go", "()", "f|", "f()|"},
		{"跳过补上的引号", "a.go", `"a"`, "x := |", `x := "a"|`},
		{"文件里的右括号不跳", "a.go", ")", "f(|)", "f()|)"},
		{"一层一层跳", "a.go", "(())", "f|", "f(())|"},
		{"里面补的跳完，外面本来就有的不跳", "a.go", "g())", "f(|)", "f(g())|)"},
		{"字前面不补", "a.go", "(", "|x", "(|x"},
		{"补引号", "a.go", `"`, "x := |", `x := "|"`},
		{"词后面的引号不补", "a.go", "'", "don|", "don'|"},
		{"字符串里的引号不补", "a.go", "'", `s := "a |"`, `s := "a '|"`},
		{"括起选中的字", "a.go", "[", "^ab|", "[^ab|]"},
		{"右括号对齐到左括号那一行", "a.go", "}", "\tif x {\n\t\ty()\n\t\t|", "\tif x {\n\t\ty()\n\t}|"},
		{"纯文本也补括号", "", "{", "|", "{|}"},
	} {
		d, s := editState(t, c.in, c.file)
		typeKeys(d, s, c.typed)
		if got := editText(d); got != c.want {
			t.Errorf("%s：\n得到 %q\n应为 %q", c.name, got, c.want)
		}
	}
}

// 一个命令改了好几处（挪行、注释）也只是一步撤销。
func TestEditCommandUndo(t *testing.T) {
	d, s := editState(t, "a|\nb\nc", "a.go")
	g := geom{h: 400, lh: 20}
	d.runEdit(editor.MoveLinesDown, d.sel.b, g, s)
	d.runEdit(editor.ToggleComment, d.sel.b, g, s)
	if got := editText(d); got != "b\n// a|\nc" {
		t.Fatalf("改完：%q", got)
	}
	d.undo(s, false)
	if got := strings.Join(d.lines[1], "\n"); got != "b\na\nc" {
		t.Fatalf("撤一步：%q", got)
	}
	d.undo(s, false)
	if got := strings.Join(d.lines[1], "\n"); got != "a\nb\nc" {
		t.Fatalf("撤两步：%q", got)
	}
}

// 键位表：改过的键先查，绑到 NoCommand 的键算拿走了，没改的按 mygo 的默认键。
func TestCommandLookup(t *testing.T) {
	s := &Style{}
	d := NewDiff()
	command := func(ev InputEvent, s *Style) editor.Command { return d.keys.lookup(ev, s, d.plain) }
	if got := command(InputEvent{Key: wui.KeyDown, Mods: wui.Alt}, s); got != editor.MoveLinesDown {
		t.Errorf("⌥↓ = %v，应为挪行", got)
	}
	if got := command(InputEvent{Key: wui.KeySlash, Mods: wui.Super}, s); got != editor.ToggleComment {
		t.Errorf("⌘/ = %v，应为注释", got)
	}
	s.Bindings = []text.Binding{
		{Mods: wui.Alt, Key: wui.KeyDown},                                       // 拿走
		{Mods: wui.Ctrl | wui.Shift, Key: wui.KeyD, Command: editor.DeleteLine}, // 换了键
	}
	if got := command(InputEvent{Key: wui.KeyDown, Mods: wui.Alt}, s); got != editor.NoCommand {
		t.Errorf("拿走的键还是 %v", got)
	}
	if got := command(InputEvent{Key: wui.KeyD, Mods: wui.Ctrl | wui.Shift}, s); got != editor.DeleteLine {
		t.Errorf("改过的键 = %v", got)
	}
}

// 配对括号：光标挨着的括号（先看后面再看前面），中间成对的跳过。
func TestMatchBracket(t *testing.T) {
	d, _ := editState(t, "f(a, g(b)) {\n\tx[1]\n}|", "a.go")
	for _, c := range []struct {
		p, at, m pos
		ok       bool
	}{
		{pos{0, 1}, pos{0, 1}, pos{0, 9}, true},
		{pos{0, 10}, pos{0, 9}, pos{0, 1}, true},
		{pos{0, 11}, pos{0, 11}, pos{2, 0}, true},
		{pos{2, 1}, pos{2, 0}, pos{0, 11}, true},
		{pos{1, 1}, pos{}, pos{}, false},
	} {
		at, m, ok := d.matchBracket(1, c.p)
		if ok != c.ok || ok && (at != c.at || m != c.m) {
			t.Errorf("%v：得到 %v %v %v，应为 %v %v %v", c.p, at, m, ok, c.at, c.m, c.ok)
		}
	}
}

// 查找条上的替换：只换新的一边的；当前那处在旧的一边时先跳到新的一边的；全部替换一步撤销。
func TestReplace(t *testing.T) {
	d, s := editState(t, "foo := Foo|\nbar(foo)", "a.go")
	d.lines[0] = []string{"foo := 1", "bar(foo)"} // 旧的一边第一行不一样：那行里的 foo 也算找到的
	d.align()
	d.buf = s.Buf
	d.editable = true
	d.search.OpenReplace()
	if !d.Find.Replace || !d.search.CanReplace() {
		t.Fatal("就地编辑时 OpenReplace 该开替换")
	}
	d.Find.With = "x"
	d.search.Set("foo")
	if _, total, _ := d.search.Status(); total != 4 { // 旧的 foo、新的 foo、Foo、第二行的 foo
		t.Fatalf("找到 %d 处", total)
	}
	d.search.cur = 0 // 旧的一边那处
	if d.search.ReplaceOne() {
		t.Fatal("当前那处在旧的一边：该先跳过去，不换")
	}
	if m := d.search.matches[d.search.cur]; m.side != 1 || m.line != 0 || m.start != 0 {
		t.Fatalf("跳到了 %+v", m)
	}
	if !d.search.ReplaceOne() {
		t.Fatal("没换")
	}
	if got := strings.Join(d.lines[1], "\n"); got != "x := Foo\nbar(foo)" {
		t.Fatalf("换一处：%q", got)
	}
	if m := d.search.matches[d.search.cur]; m.side != 1 || m.line != 0 || m.start != len("x := ") {
		t.Fatalf("换完该到下一处：%+v", m)
	}
	if n := d.search.ReplaceAll(); n != 2 {
		t.Fatalf("全部替换换了 %d 处", n)
	}
	if got := strings.Join(d.lines[1], "\n"); got != "x := x\nbar(x)" {
		t.Fatalf("全部替换：%q", got)
	}
	d.undo(s, false)
	if got := strings.Join(d.lines[1], "\n"); got != "x := Foo\nbar(foo)" {
		t.Fatalf("全部替换该一步撤销：%q", got)
	}
	d.search.Open()
	if d.Find.Replace {
		t.Error("⌘F 收起替换")
	}
}

// 和弦：单栏编辑器里 ⌘K 先记着，⌘L 一起认成折叠 / 展开；Diff 里只认它自己的三条，两边互相不认。
func TestChord(t *testing.T) {
	s := &Style{}
	d := NewEditor()
	k := InputEvent{Key: wui.KeyK, Mods: wui.Super}
	if got := d.keys.lookup(k, s, d.plain); got != text.ChordPending {
		t.Fatalf("⌘K = %v，应为等第二个键", got)
	}
	if got := d.keys.lookup(InputEvent{Key: wui.KeyL, Mods: wui.Super}, s, d.plain); got != editor.ToggleFold {
		t.Errorf("⌘K ⌘L = %v，应为折叠 / 展开", got)
	}
	d.keys.lookup(k, s, d.plain)
	if got := d.keys.lookup(InputEvent{Key: wui.KeyQ}, s, d.plain); got != text.ChordDropped {
		t.Errorf("⌘K Q = %v，应为吃掉", got)
	}
	if got := d.keys.lookup(InputEvent{Key: wui.KeyDown, Mods: wui.Alt}, s, d.plain); got != editor.MoveLinesDown {
		t.Errorf("和弦以后 ⌥↓ = %v", got)
	}
	stage := InputEvent{Key: wui.KeyS, Mods: wui.Alt | wui.Super}
	d.keys.lookup(k, s, true)
	if got := d.keys.lookup(stage, s, true); got != editor.NoCommand {
		t.Errorf("单栏编辑器里 ⌘K ⌥⌘S = %v，应当不认", got)
	}
	df := NewDiff()
	pair := func(s *Style, second InputEvent) editor.Command {
		if got := df.keys.lookup(k, s, false); got != text.ChordPending {
			t.Fatalf("Diff 里 ⌘K = %v，应为等第二个键", got)
		}
		return df.keys.lookup(second, s, false)
	}
	if got := pair(s, stage); got != text.StageChange {
		t.Errorf("Diff 里 ⌘K ⌥⌘S = %v，应为暂存", got)
	}
	if got := pair(s, InputEvent{Key: wui.KeyL, Mods: wui.Super}); got == editor.ToggleFold {
		t.Errorf("Diff 里 ⌘K ⌘L 认成了折叠")
	}
	// 改了键的那条：旧的和弦拿走，另两条照旧；⌘K 给了窗口上的命令就都不等了
	mine := &Style{Bindings: []text.Binding{{Mods: wui.Super, Key: wui.KeyK, ThenMods: stage.Mods, ThenKey: stage.Key}}}
	if got := pair(mine, stage); got != editor.NoCommand {
		t.Errorf("拿走以后 ⌘K ⌥⌘S = %v", got)
	}
	if got := pair(mine, InputEvent{Key: wui.KeyR, Mods: wui.Super}); got != text.DiscardChange {
		t.Errorf("⌘K ⌘R = %v，应为丢弃", got)
	}
	if got := df.keys.lookup(k, &Style{Bindings: []text.Binding{{Mods: wui.Super, Key: wui.KeyK}}}, false); got != editor.NoCommand {
		t.Errorf("⌘K 给了别的命令，还在等：%v", got)
	}
}

// 只读（Style.ReadOnly）：光标照样挪、选，改字的命令、打字、粘贴、撤销都不改缓冲区；Tab 不接（交给焦点切换）。
func TestReadOnly(t *testing.T) {
	g := geom{h: 400, lh: 20}
	d, s := editState(t, "ab|c\nd", "a.go")
	s.ReadOnly = true
	d.editable = false
	s.Paste = func() text.Copied { return text.Copied{Text: "X"} }
	ver := s.Buf.Version()
	for _, cmd := range []editor.Command{editor.Backspace, editor.Newline, editor.DeleteLine, editor.MoveLinesDown, editor.ToggleComment, editor.Indent} {
		if !d.runEdit(cmd, d.sel.b, g, s) {
			t.Errorf("命令 %v 没吞掉", cmd)
		}
	}
	if d.runEdit(editor.Tab, d.sel.b, g, s) || d.runEdit(editor.Backtab, d.sel.b, g, s) {
		t.Error("只读时 Tab / ⇧Tab 被编辑器接了")
	}
	d.editInput(InputEvent{Kind: InputText, Text: "z"}, g, s)
	d.editInput(InputEvent{Kind: InputCommand, Text: "paste"}, g, s)
	d.editInput(InputEvent{Kind: InputCommand, Text: "undo"}, g, s)
	if s.Buf.Version() != ver || editText(d) != "ab|c\nd" {
		t.Fatalf("只读时改了字：%q", editText(d))
	}
	d.runEdit(editor.MoveRight, d.sel.b, g, s)
	d.runEdit(editor.SelectRight, d.sel.b, g, s)
	if got := editText(d); got != "abc^\n|d" {
		t.Errorf("只读时光标挪不动：%q", got)
	}
}

// 按了和弦的第一个键（⌘K）以后点了一下、打了字（输入法）、焦点走了：不再等第二个键，下一个 ⌘L 是它自己（选中一行），
// 不当成 ⌘K ⌘L（折叠）。
func TestChordCancelled(t *testing.T) {
	buf := text.NewBuffer(strings.Join(goSrc, "\n"))
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("main.go"))
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf}
	const w, h = 600, 400
	var other wui.Element // 编辑器上面的另一样，焦点给它
	tt := &tester{wui.NewTester(func() {
		wui.Column().Style(style.Width(w), style.Height(h)).Children(func() {
			other = wui.Box().Style(style.Height(10)).Focusable()
			View(d, func() Style { return s })
		})
	}, w, h), d}
	tt.Frame()
	const line = 7 // func main() {：⌘K ⌘L 会把它折起来
	key := func(k wui.Key) { d.input(InputEvent{Kind: InputKeyDown, Key: k, Mods: wui.Super}, &s) }
	selected := func(what string) {
		t.Helper()
		if d.fold.has(line) {
			t.Fatalf("%s以后 ⌘L 当成了 ⌘K ⌘L：折起来了", what)
		}
		if d.sel.a != (pos{line, 0}) || d.sel.b != (pos{line + 1, 0}) {
			t.Fatalf("%s以后 ⌘L 该选中第 %d 行：%+v", what, line, d.sel)
		}
	}
	x := d.LineX(1) - d.box.X + 20
	y := d.RowTop(line) - d.ScrollY + d.lh/2
	d.PlaceCaret(0, 0)
	key(wui.KeyK)
	if !d.keys.On {
		t.Fatal("⌘K 没等第二个键")
	}
	d.input(InputEvent{Kind: InputPointerDown, X: x, Y: y, Clicks: 1}, &s)
	d.input(InputEvent{Kind: InputPointerUp, X: x, Y: y}, &s)
	key(wui.KeyL)
	selected("点了一下")

	d.PlaceCaret(line, 0)
	key(wui.KeyK)
	d.input(InputEvent{Kind: InputCompose, Text: "a"}, &s)
	d.input(InputEvent{Kind: InputCompose}, &s)
	key(wui.KeyL)
	selected("输入法拼了字")

	d.PlaceCaret(line, 0)
	d.focus = true
	tt.Frame()
	if !d.Focused() {
		t.Fatal("编辑器没拿到焦点")
	}
	key(wui.KeyK)
	other.Focus()
	tt.Frame()
	if d.Focused() {
		t.Fatal("焦点没走")
	}
	key(wui.KeyL)
	selected("焦点不在编辑器上")

	// 中间什么都没有：照旧是和弦
	d.PlaceCaret(line, 0)
	key(wui.KeyK)
	key(wui.KeyL)
	if !d.fold.has(line) {
		t.Error("⌘K ⌘L 没折起来")
	}
}

// 新的一边一行也没有时，命令、改字什么也不做。
func TestCommandsOnNoLines(t *testing.T) {
	d := NewDiff()
	s := &Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}}
	d.style = *s
	d.w, d.lh = 400, 20
	if d.Command(editor.SelectAll) {
		t.Error("空 Diff 执行 Command 应返回 false")
	}
	if d.runEdit(editor.Backspace, pos{0, 0}, geom{h: 200, lh: 20}, s) {
		t.Error("空 Diff 执行 runEdit 应返回 false")
	}
}

// 缩进用空格时，减少缩进去掉行首最多一格宽的空格。
func TestOutdentSpaces(t *testing.T) {
	d, s := editState(t, "    code|", "a.go")
	s.Tab = 4
	d.exec(editor.Outdent, d.sel.b, geom{h: 200, lh: 20}, s)
	if d.lines[1][0] != "code" {
		t.Errorf("Tab 模式 Outdent 空格 = %q，要 \"code\"", d.lines[1][0])
	}
}
