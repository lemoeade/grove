package ged

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// splitWords 按空白、_、- 拆，也在小写接大写（fooBar）、数字接大写（v2Beta）、连着的大写接小写（HTTPServer）处拆。
func TestSplitWords(t *testing.T) {
	cases := map[string][]string{
		"fooBar":              {"foo", "Bar"},
		"FooBar":              {"Foo", "Bar"},
		"HTTPServer":          {"HTTP", "Server"},
		"getHTTPResponseCode": {"get", "HTTP", "Response", "Code"},
		"IOError":             {"IO", "Error"},
		"ABC":                 {"ABC"},
		"version2Beta":        {"version2", "Beta"},
		"foo123bar":           {"foo123bar"},
		"snake_case_name":     {"snake", "case", "name"},
		"kebab-case--x":       {"kebab", "case", "x"},
		"  two words ":        {"two", "words"},
		"Été_ÇaVa":            {"Été", "Ça", "Va"},
		"":                    nil,
		"__":                  nil,
	}
	for in, want := range cases {
		if got := splitWords(in); !slices.Equal(got, want) {
			t.Errorf("splitWords(%q) = %q，要 %q", in, got, want)
		}
	}
}

// 几种大小写转换：每行单独转，行首缩进和行尾空白原样留着，空行不动。
func TestCaseConversions(t *testing.T) {
	cases := []struct {
		cmd      editor.Command
		in, want string
	}{
		{editor.CamelCase, "HTTP_SERVER", "httpServer"},
		{editor.CamelCase, "get HTTP response", "getHttpResponse"},
		{editor.PascalCase, "foo_bar-baz", "FooBarBaz"},
		{editor.PascalCase, "été_ça", "ÉtéÇa"},
		{editor.SnakeCase, "getHTTPResponse", "get_http_response"},
		{editor.SnakeCase, "Already_Snake", "already_snake"},
		{editor.KebabCase, "fooBar baz_qux", "foo-bar-baz-qux"},
		{editor.TitleCase, "o'neil's CAFÉ-bar x1y", "O'neil's Café-Bar X1y"},
		{editor.Uppercase, "héllo wörld", "HÉLLO WÖRLD"},
		{editor.Lowercase, "ÀB", "àb"},
		// 多行：缩进、行尾空白、空行
		{editor.CamelCase, "  foo bar  \n\n\tbaz_qux\t", "  fooBar  \n\n\tbazQux\t"},
		{editor.SnakeCase, "\tfooBar\n   \nBazQux", "\tfoo_bar\n   \nbaz_qux"},
	}
	for _, c := range cases {
		f := caseFunc(c.cmd)
		if f == nil {
			t.Fatalf("%v：没有转换", c.cmd)
		}
		if got := f(c.in); got != c.want {
			t.Errorf("%v(%q) = %q，要 %q", c.cmd, c.in, got, c.want)
		}
	}
	if caseFunc(editor.MoveLeft) != nil {
		t.Error("不是大小写命令的不该有转换")
	}
}

// 排序（分大小写 / 不分且稳定）、反转、去重（留第一次出现的，分大小写）。
func TestLineFuncs(t *testing.T) {
	cases := []struct {
		cmd      editor.Command
		in, want []string
	}{
		{editor.SortLines, []string{"b", "B", "a", "A", ""}, []string{"", "A", "B", "a", "b"}},
		{editor.SortLinesCaseInsensitive, []string{"b", "A", "a", "B"}, []string{"A", "a", "b", "B"}},
		{editor.ReverseLines, []string{"1", "2", "3"}, []string{"3", "2", "1"}},
		{editor.UniqueLines, []string{"b", "a", "b", "A", "a", "c"}, []string{"b", "a", "A", "c"}},
		{editor.UniqueLines, []string{"x", " x", "x "}, []string{"x", " x", "x "}},
	}
	for _, c := range cases {
		f := lineFunc(c.cmd)
		if f == nil {
			t.Fatalf("%v：没有转换", c.cmd)
		}
		if got := f(slices.Clone(c.in)); !slices.Equal(got, c.want) {
			t.Errorf("%v(%q) = %q，要 %q", c.cmd, c.in, got, c.want)
		}
	}
	if lineFunc(editor.Uppercase) != nil {
		t.Error("不是按行的命令不该有转换")
	}
}

// 命令的分类：多光标时收成一个、按行成块、每个光标各做一遍，三类不重叠；只读时挡掉的（mutating）包括所有改字的块命令和大小写转换，
// 挪光标的不算。
func TestCommandClasses(t *testing.T) {
	all := []editor.Command{
		editor.SelectAll, editor.Undo, editor.Redo, editor.Find, editor.FindReplace, editor.GoToLine,
		editor.ShowCompletions, editor.GoToDefinition, editor.ShowHover, editor.TrimTrailingWhitespace,
		editor.MoveLinesUp, editor.MoveLinesDown, editor.DuplicateLinesUp, editor.DuplicateLinesDown, editor.DeleteLine,
		editor.Indent, editor.Outdent, editor.Backtab, editor.ToggleComment, editor.ToggleBlockComment, editor.JoinLines,
		editor.SortLines, editor.SortLinesCaseInsensitive, editor.ReverseLines, editor.UniqueLines,
		editor.MoveLeft, editor.SelectRight, editor.MoveWordLeft, editor.SelectLineEnd, editor.MoveDocStart,
		editor.Backspace, editor.Delete, editor.DeleteWordLeft, editor.Newline, editor.Tab, editor.Transpose,
		editor.Uppercase, editor.CamelCase, editor.Cancel, editor.Copy, editor.SelectAllMatches,
	}
	for _, cmd := range all {
		n := 0
		for _, f := range []func(editor.Command) bool{collapseCmd, blockCmd, cursorCmd} {
			if f(cmd) {
				n++
			}
		}
		if n > 1 {
			t.Errorf("%v 落在 %d 类里", cmd, n)
		}
		if blockCmd(cmd) && !mutating(cmd) {
			t.Errorf("%v 是按行改字的，只读时该挡掉", cmd)
		}
		if caseFunc(cmd) != nil && !mutating(cmd) {
			t.Errorf("%v 是大小写转换，只读时该挡掉", cmd)
		}
	}
	for _, cmd := range []editor.Command{editor.MoveLeft, editor.SelectRight, editor.MoveWordLeft, editor.SelectLineEnd,
		editor.MoveDocStart, editor.SelectAll, editor.Find, editor.GoToLine, editor.Copy, editor.Cancel, editor.SelectAllMatches} {
		if mutating(cmd) {
			t.Errorf("%v 不改字，只读时也该能用", cmd)
		}
	}
	for _, cmd := range []editor.Command{editor.Undo, editor.Redo, editor.TrimTrailingWhitespace} {
		if !collapseCmd(cmd) || !mutating(cmd) {
			t.Errorf("%v：多光标时收成一个、只读时挡掉", cmd)
		}
	}
}

// identAt 的边角（基本情形在 occur_test.go）：下划线连着的算一个、标点挨着的、off 越界的夹到头。
func TestIdentAtEdges(t *testing.T) {
	cases := []struct {
		src  string
		off  int
		a, b int
	}{
		{"foo_bar baz", 2, 0, 7},
		{"foo_bar baz", 7, 0, 7}, // 刚好在末尾
		{"x 9abc", 3, 3, 3},      // 数字开头不算
		{"a  b", 2, 2, 2},
		{"(abc)", 0, 0, 0},
		{"(abc)", 1, 1, 4},
		{"abc", -5, 0, 3},
		{"abc", 99, 0, 3},
	}
	for _, c := range cases {
		if a, b := identAt(c.src, c.off); a != c.a || b != c.b {
			t.Errorf("identAt(%q, %d) = %d, %d，要 %d, %d", c.src, c.off, a, b, c.a, c.b)
		}
	}
}

// wholeWord：前后都不挨着标识符的字（多字节的字母也算标识符）。
func TestWholeWord(t *testing.T) {
	cases := []struct {
		src  string
		a, b int
		want bool
	}{
		{"foo foobar", 0, 3, true},
		{"foo foobar", 4, 7, false},
		{"a.b", 2, 3, true},
		{"_x", 1, 2, false},
		{"éx", 2, 3, false},
		{"x", 0, 1, true},
		{"(x)", 1, 2, true},
		{"x1", 0, 1, false},
	}
	for _, c := range cases {
		if got := wholeWord(c.src, c.a, c.b); got != c.want {
			t.Errorf("wholeWord(%q, %d, %d) = %v，要 %v", c.src, c.a, c.b, got, c.want)
		}
	}
}

func TestFoldASCII(t *testing.T) {
	for in, want := range map[string]string{"abc": "abc", "ÀBC": "Àbc", "Hello, WORLD": "hello, world", "": ""} {
		got := foldASCII(in)
		if got != want || len(got) != len(in) {
			t.Errorf("foldASCII(%q) = %q，要 %q（字节数不变）", in, got, want)
		}
	}
}

// 缩进宽度：Tab 跳到下一个 tab 位，碰到别的字就停。
func TestIndentWidth(t *testing.T) {
	cases := []struct {
		s    string
		tab  int
		want int
	}{
		{"", 4, 0},
		{"    x", 4, 4},
		{"\tx", 4, 4},
		{"\t x", 4, 5},
		{"  \tx", 4, 4},
		{" \t\t", 4, 8},
		{"\t\t", 2, 4},
		{"x\t", 4, 0},
	}
	for _, c := range cases {
		s := c.s + "y"
		if got := indentCols(s, c.tab); got != c.want {
			t.Errorf("indentCols(%q, %d) = %d，要 %d", s, c.tab, got, c.want)
		}
		if got := indentOf(s); indentCols(got+"y", c.tab) != c.want {
			t.Errorf("indentOf(%q) = %q 宽度不对", s, got)
		}
	}
	for _, s := range []string{"", " \t", "  \r"} { // 整行空白
		if got := indentCols(s, 4); got != -1 {
			t.Errorf("indentCols(%q) = %d，要 -1", s, got)
		}
	}
}

// 宽字（中日韩、全角、表情）占两格；半角片假名、拉丁字母占一格。clean 去掉行尾的 \r，超长的行在字的边界上截断。
func TestWideAndClean(t *testing.T) {
	for r, want := range map[rune]bool{'中': true, 'a': false, '😀': true, 'ｱ': false, '，': true, '한': true, 'é': false, '　': true} {
		if got := wide(r); got != want {
			t.Errorf("wide(%q) = %v，要 %v", r, got, want)
		}
	}
	if got := clean("abc\r"); got != "abc" {
		t.Errorf("clean 去 \\r：%q", got)
	}
	long := strings.Repeat("a", lineMax-1) + "日本"
	if got := clean(long); got != strings.Repeat("a", lineMax-1) {
		t.Errorf("clean 截断：长 %d，要 %d", len(got), lineMax-1)
	}
	if got := clean("x\r\r"); got != "x\r" {
		t.Errorf("clean 只去一个 \\r：%q", got)
	}
}

// lineMapped：按行的命令以后光标跟着它那一行走——行号挪 shift，行首加减的缩进让光标跟着挪，落不到字中间。
func TestLineMapped(t *testing.T) {
	cases := []struct {
		name     string
		p        pos
		shift    int
		old, now []string
		want     pos
	}{
		{"加缩进：光标在字里跟着右移", pos{0, 3}, 0, []string{"  foo"}, []string{"    foo"}, pos{0, 5}},
		{"加缩进：光标在缩进里不动", pos{0, 1}, 0, []string{"  foo"}, []string{"    foo"}, pos{0, 1}},
		{"减缩进：夹到字头", pos{0, 2}, 0, []string{"    foo"}, []string{"foo"}, pos{0, 0}},
		{"减缩进：字里的跟着左移", pos{0, 6}, 0, []string{"    foo"}, []string{"foo"}, pos{0, 2}},
		{"加注释记号", pos{0, 2}, 0, []string{"\tab"}, []string{"\t// ab"}, pos{0, 5}},
		{"挪下一行", pos{0, 1}, 1, []string{"ab", "cd"}, []string{"cd", "ab"}, pos{1, 1}},
		{"挪过头夹到最后一行", pos{1, 0}, 5, []string{"a", "b"}, []string{"a", "b"}, pos{1, 0}},
		{"挪过头夹到第一行", pos{1, 1}, -5, []string{"a", "bc"}, []string{"bc", "a"}, pos{0, 1}},
		{"新行短了：夹到行尾", pos{0, 5}, 0, []string{"abcde"}, []string{"ab"}, pos{0, 2}},
		{"不落在字中间", pos{0, 3}, 0, []string{"ab日"}, []string{"日"}, pos{0, 0}},
		{"行号超出原来的", pos{3, 0}, 0, []string{"a"}, []string{"a"}, pos{}},
	}
	for _, c := range cases {
		if got := lineMapped(c.p, c.shift, 0, c.old, c.now); got != c.want {
			t.Errorf("%s：lineMapped(%v, %d) = %v，要 %v", c.name, c.p, c.shift, got, c.want)
		}
	}
}
