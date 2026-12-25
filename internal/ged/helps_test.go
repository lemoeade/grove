package ged

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// typeKeys 一个字一个字地打，\n 是回车，\b 是退格；和真的输入走一样的路。
func typeKeys(d *Diff, s *Style, keys string) {
	g := geom{h: 400, lh: 20}
	for _, r := range keys {
		switch r {
		case '\n':
			d.exec(editor.Newline, d.sel.b, g, s)
		case '\b':
			d.exec(editor.Backspace, d.sel.b, g, s)
		default:
			d.typeIn(s, string(r))
		}
		d.leavePairs()
	}
}

// helpState 是两个开关都开着的。
func helpState(t *testing.T, src, file string) (*Diff, *Style) {
	d, s := editState(t, src, file)
	s.Continue, s.CloseTags, s.Tags = true, true, TagsIn(d.lang, file)
	return d, s
}

// typedCase 是在 in 上打 typed 得到 want，再按一次 ⌘Z 得到 undo（空的不查）。
type typedCase struct {
	name, file, in, typed, want, undo string
}

func runTyped(t *testing.T, cases []typedCase) {
	t.Helper()
	for _, c := range cases {
		d, s := helpState(t, c.in, c.file)
		typeKeys(d, s, c.typed)
		if got := editText(d); got != c.want {
			t.Errorf("%s：\n得到 %q\n应为 %q", c.name, got, c.want)
			continue
		}
		if c.undo == "" {
			continue
		}
		d.undo(s, false)
		if got := editText(d); got != c.undo {
			t.Errorf("%s，撤一步：\n得到 %q\n应为 %q", c.name, got, c.undo)
		}
	}
}

// 用空格缩进时退格退到上一档，只在行首的缩进里。
func TestBackspaceIndent(t *testing.T) {
	js := "if (a) {\n    b\n}\n"
	runTyped(t, []typedCase{
		{"退一档", "a.js", js + "        |x", "\b", js + "    |x", ""},
		{"不在档上先退到档上", "a.js", js + "      |x", "\b", js + "    |x", ""},
		{"只剩一个", "a.js", js + "     |x", "\b", js + "    |x", ""},
		{"退到头", "a.js", js + "    |", "\b", js + "|", ""},
		{"字后面的空格一个个删", "a.js", js + "x    |", "\b", js + "x   |", ""},
		{"Tab 缩进照旧", "a.go", "\t\t|x", "\b", "\t|x", ""},
		{"混着 Tab 的只删空格", "a.js", js + "\t  |x", "\b", js + "\t|x", ""},
	})
}

// 光标走出去过、文件里本来就有的右括号照常打。
func TestCloserMemory(t *testing.T) {
	d, s := helpState(t, "f|\nx", "a.go")
	typeKeys(d, s, "(")
	d.moveTo(pos{1, 0}, false)
	d.leavePairs()
	d.moveTo(pos{0, 2}, false)
	typeKeys(d, s, ")")
	if got := editText(d); got != "f()|)\nx" {
		t.Errorf("走出去再回来：%q", got)
	}
	d, s = helpState(t, "f|", "a.go")
	typeKeys(d, s, "(")
	s.Buf.Edit(text.Edit{Text: "// 别处改的\n"})
	d.catchUp(s.Buf, false, true)
	d.sel = selection{side: 1, a: pos{1, 2}, b: pos{1, 2}}
	typeKeys(d, s, "a)")
	if got := editText(d); got != "// 别处改的\nf(a)|" {
		t.Errorf("别处改过以后：%q", got)
	}
	// 几个光标一起
	d, s = helpState(t, "|\n\n", "a.go")
	d.extra = []selection{caretAt(1, 0), caretAt(2, 0)}
	typeKeys(d, s, `f("a")`)
	if got := strings.Join(d.lines[1], "|"); got != `f("a")|f("a")|f("a")` {
		t.Errorf("几个光标：%q", got)
	}
}

func caretAt(line, off int) selection {
	return selection{side: 1, a: pos{line, off}, b: pos{line, off}}
}

// 打完 case、else、end 自动退一档；自己挪过的不动，接着打成别的词就退回去。
func TestOutdent(t *testing.T) {
	runTyped(t, []typedCase{
		{"Go 的 case", "a.go", "\tswitch x {\n\t\t|\n\t}", "case 1:", "\tswitch x {\n\tcase 1:|\n\t}", "\tswitch x {\n\t\tcase 1:|\n\t}"},
		{"Go 的 case，} 还没写", "a.go", "\tswitch x {\n\t\t|", "case 1:", "\tswitch x {\n\tcase 1:|", ""},
		{"Go 的第二个 case", "a.go", "\tswitch x {\n\tcase 1:\n\t\ty()\n\t\t|\n\t}", "default:", "\tswitch x {\n\tcase 1:\n\t\ty()\n\tdefault:|\n\t}", ""},
		{"Go 的 case 后面回车缩一级", "a.go", "\tswitch x {\n\tcase 1:|\n\t}", "\ny()", "\tswitch x {\n\tcase 1:\n\t\ty()|\n\t}", ""},
		{"Go 的 select", "a.go", "select {\n\t|\n}", "case <-c:", "select {\ncase <-c:|\n}", ""},
		{"不在 switch 里的不动", "a.go", "m := map[int]int{\n\t|\n}", "case 1:", "m := map[int]int{\n\tcase 1:|\n}", ""},
		{"JS 头一个 case 不动", "a.js", "switch (x) {\n  |\n}", "case 1:", "switch (x) {\n  case 1:|\n}", ""},
		{"JS 第二个和头一个对齐", "a.js", "switch (x) {\n  case 1:\n    y()\n    |\n}", "case 2:", "switch (x) {\n  case 1:\n    y()\n  case 2:|\n}", "switch (x) {\n  case 1:\n    y()\n    case 2:|\n}"},
		{"JS 顶着 switch 写的", "a.js", "switch (x) {\ncase 1:\n  y()\n  |\n}", "default:", "switch (x) {\ncase 1:\n  y()\ndefault:|\n}", ""},
		{"Java 的箭头", "a.java", "switch (x) {\n    case 1 -> a();\n    |\n}", "case 2 ->", "switch (x) {\n    case 1 -> a();\n    case 2 ->|\n}", ""},
		{"Python 的 else", "a.py", "if a:\n    b\n    |", "else:", "if a:\n    b\nelse:|", "if a:\n    b\n    else:|"},
		{"Python 的 else 接最近的 if", "a.py", "for x in y:\n    if a:\n        b\n        |", "else:", "for x in y:\n    if a:\n        b\n    else:|", ""},
		{"Python 的 elif 不接 for", "a.py", "if q:\n    for x in y:\n        b\n        |", "elif z:", "if q:\n    for x in y:\n        b\nelif z:|", ""},
		{"Python 的 except", "a.py", "try:\n    a\n    |", "except E as e:", "try:\n    a\nexcept E as e:|", ""},
		{"Python 字典里的 else 不动", "a.py", "x = 1\n|", "else:", "x = 1\nelse:|", ""},
		{"Python 的 case", "a.py", "match x:\n    case 1:\n        a\n        |", "case 2:", "match x:\n    case 1:\n        a\n    case 2:|", ""},
		{"Python 头一个 case 不动", "a.py", "match x:\n    |", "case 1:", "match x:\n    case 1:|", ""},
		{"Ruby 的 end", "a.rb", "def a\n  b\n  |", "end", "def a\n  b\nend|", "def a\n  b\n  end|"},
		{"Ruby 的 end 接着打成别的词", "a.rb", "def a\n  b\n  |", "endpoint", "def a\n  b\n  endpoint|", ""},
		{"Ruby 的 else 到 elsif", "a.rb", "if a\n  b\n  |", "elsif c", "if a\n  b\nelsif c|", ""},
		{"Shell 的 fi", "a.sh", "if a; then\n  b\n  |", "fi", "if a; then\n  b\nfi|", ""},
		{"Shell 的 esac", "a.sh", "case $x in\n  a)\n    b\n    ;;\n    |", "esac", "case $x in\n  a)\n    b\n    ;;\nesac|", ""},
		{"Lua 的 elseif", "a.lua", "if a then\n  b\n  |", "elseif c then", "if a then\n  b\nelseif c then|", ""},
		{"HTML 的结束标签", "a.html", "<div>\n  <p>a</p>\n  |", "</", "<div>\n  <p>a</p>\n</|", ""},
		{"自己挪过的不动", "a.rb", "def a\n  b\n    |", "end", "def a\n  b\n    end|", ""},
		{"后面还有字的不动", "a.rb", "def a\n  b\n  | + 1", "end", "def a\n  b\n  end| + 1", ""},
		{"撤掉以后接着打不再退", "a.rb", "def a\n  b\n  |", "end", "def a\n  b\nend|", "def a\n  b\n  end|"},
	})
}

// 在注释里回车接着写 // 和 *；空的一行上再回车就去掉。
func TestGoOnComment(t *testing.T) {
	runTyped(t, []typedCase{
		{"接着写 //", "a.go", "\t// 说明|", "\n", "\t// 说明\n\t// |", "\t// 说明\n\t|"},
		{"从中间断开", "a.go", "// 前面| 后面", "\n", "// 前面\n// |后面", ""},
		{"空的再回车就去掉", "a.go", "\t// 说明|", "\n\n", "\t// 说明\n\t|", "\t// 说明\n\t// |"},
		{"去掉以后回车照常", "a.go", "// 说明|", "\n\n\n", "// 说明\n\n|", ""},
		{"自己打的空 // 是分段", "a.go", "// 说明\n//|", "\n", "// 说明\n//\n// |", ""},
		{"夹在中间的空行接着写", "a.go", "// 一\n// |\n// 二", "\n", "// 一\n// \n// |\n// 二", ""},
		{"没留空格的照着写", "a.go", "//a|", "\n", "//a\n//|", ""},
		{"///", "a.rs", "/// 文档|", "\n", "/// 文档\n/// |", ""},
		{"//!", "a.rs", "//! 文档|", "\n", "//! 文档\n//! |", ""},
		{"一整行的 /", "a.js", "//////////|", "\n", "//////////\n// |", ""},
		{"#", "a.py", "    # 说明|", "\n", "    # 说明\n    # |", ""},
		{"--", "a.sql", "-- 说明|", "\n", "-- 说明\n-- |", ""},
		{"#! 不接", "a.sh", "#!/bin/sh|", "\n", "#!/bin/sh\n|", ""},
		{"给工具看的不接", "a.go", "//go:build darwin|", "\n", "//go:build darwin\n|", ""},
		{"网址不是注释", "a.go", `x := "http://a|"`, "\n", "x := \"http://a\n|\"", ""},
		{"多行字符串里的不接", "a.go", "x := `\n// a|\n`", "\n", "x := `\n// a\n|\n`", ""},
		{"光标在 // 前面不接", "a.go", "|// a", "\n", "\n|// a", ""},
		{"代码后面的，光标在最后不接", "a.go", "\tx() // 说明|", "\n", "\tx() // 说明\n\t|", ""},
		{"代码后面的从中间断开", "a.go", "\tx() // 前面 |后面", "\n", "\tx() // 前面 \n\t// |后面", ""},
		{"以 { 结尾的注释不多缩", "a.go", "// 像 {|", "\n", "// 像 {\n// |", ""},

		{"/** 补上 */", "a.js", "  /**|\n  f()", "\n", "  /**\n   * |\n   */\n  f()", "  /**\n  |\n  f()"},
		{"/** 后面有字", "a.js", "/** 前面| 后面", "\n", "/** 前面\n * |后面\n */", ""},
		{"/**|*/", "a.js", "/**|*/", "\n", "/**\n * |\n */", "/**\n|*/"},
		{"/** | */", "a.ts", "\t/** | */", "\n", "\t/** \n\t * |\n\t */", ""},
		{"已经有 */", "a.js", "/**|\n * a\n */", "\n", "/**\n * |\n * a\n */", ""},
		{"接着写 *", "a.js", "/**\n * a|\n */", "\n", "/**\n * a\n * |\n */", "/**\n * a\n |\n */"},
		{"空的 * 接着写", "a.js", "/**\n * a\n * |\n */", "\n", "/**\n * a\n * \n * |\n */", ""},
		{"* 后面缩进照着写", "a.js", "/**\n *   a|\n */", "\n", "/**\n *   a\n *   |\n */", ""},
		{"*/ 前面回车", "a.js", "/**\n * a|*/", "\n", "/**\n * a\n |*/", ""},
		{"*/ 后面回到注释的缩进", "a.js", "  /**\n   * a\n   */|", "\n", "  /**\n   * a\n   */\n  |", ""},
		{"CSS 的 /*", "a.css", "/*|", "\n", "/*\n * |\n */", ""},
		{"Go 的 /* 里不写 *", "a.go", "/*|\n*/", "\n", "/*\n|\n*/", ""},
		{"不写 * 的块注释", "a.c", "/*|\n  a\n*/", "\n", "/*\n|\n  a\n*/", ""},
		{"一行写完的后面照常", "a.js", "/* a */|", "\n", "/* a */\n|", ""},
		{"乘号不是", "a.go", "x := a\n* b|", "\n", "x := a\n* b\n|", ""},
	})
	d, s := editState(t, "// a|", "a.go") // 开关关着
	typeKeys(d, s, "\n")
	if got := editText(d); got != "// a\n|" {
		t.Errorf("关着：%q", got)
	}
}

// Markdown 源码里回车接着写列表和引用，空的一项再回车就结束。
func TestGoOnList(t *testing.T) {
	runTyped(t, []typedCase{
		{"-", "a.md", "- 一|", "\n", "- 一\n- |", "- 一\n|"},
		{"*", "a.md", "  * 一|", "\n", "  * 一\n  * |", ""},
		{"序号", "a.md", "9. 九|", "\n", "9. 九\n10. |", ""},
		{"1)", "a.md", "1) 一|", "\n", "1) 一\n2) |", ""},
		{"都写 1. 的照着写", "a.md", "1. 一\n1. 二|", "\n", "1. 一\n1. 二\n1. |", ""},
		{"任务", "a.md", "- [x] 做完了|", "\n", "- [x] 做完了\n- [ ] |", ""},
		{"断开一项", "a.md", "- 一| 二", "\n", "- 一\n- |二", ""},
		{"空的再回车结束", "a.md", "- 一|", "\n\n", "- 一\n|", "- 一\n- |"},
		{"空的任务也算空", "a.md", "- [ ] 一\n- [ ] |", "\n", "- [ ] 一\n|", ""},
		{"嵌套的回到外面一级", "a.md", "1. 一\n   - 二\n   - |", "\n", "1. 一\n   - 二\n2. |", ""},
		{"再回车才结束", "a.md", "- 一\n  - 二|", "\n\n\n", "- 一\n  - 二\n|", ""},
		{"引用", "a.md", "> 一|", "\n", "> 一\n> |", ""},
		{"引用空的再回车去掉", "a.md", "> 一|", "\n\n", "> 一\n|", ""},
		{"自己打的空引用接着写", "a.md", "> 一\n>|", "\n", "> 一\n>\n> |", ""},
		{"引用里的列表", "a.md", "> - 一|", "\n", "> - 一\n> - |", ""},
		{"引用里的列表结束", "a.md", "> - 一|", "\n\n", "> - 一\n> |", ""},
		{"两层引用", "a.md", ">> 一|", "\n", ">> 一\n> > |", ""},
		{"分隔线不是列表", "a.md", "- - -|", "\n", "- - -\n|", ""},
		{"代码块里不接", "a.md", "```\n- 一|\n```", "\n", "```\n- 一\n|\n```", ""},
		{"光标在记号前面不接", "a.md", "|- 一", "\n", "\n|- 一", ""},
		{"粗体不是", "a.md", "**粗**|", "\n", "**粗**\n|", ""},
	})
}

// 打完开始标签的 > 补上结束标签；标签中间回车分成三行。
func TestCloseTag(t *testing.T) {
	runTyped(t, []typedCase{
		{"HTML", "a.html", "<div|", ">", "<div>|</div>", "<div>|"},
		{"属性", "a.html", `<a href="b>c" x=1|`, ">", `<a href="b>c" x=1>|</a>`, ""},
		{"写了几行", "a.html", "<div\n  a=\"b\"|", ">", "<div\n  a=\"b\">|</div>", ""},
		{"没有结束标签的", "a.html", "<br|", ">", "<br>|", ""},
		{"已经有了", "a.html", "<p|</p>", ">", "<p>|</p>", ""},
		{"下面已经关了", "a.html", "<div|\n  a\n</div>", ">", "<div>|\n  a\n</div>", ""},
		{"外面那个的不算", "a.html", "<div>\n  <div|\n</div>", ">", "<div>\n  <div>|</div>\n</div>", ""},
		{"结束标签不补", "a.html", "</div|", ">", "</div>|", ""},
		{"自己关的不补", "a.html", "<a /|", ">", "<a />|", ""},
		{"注释里不补", "a.html", "<!-- <div| -->", ">", "<!-- <div>| -->", ""},
		{"script 里的大于号", "a.html", "<script>\nif (a <b && c |", ">", "<script>\nif (a <b && c >|", ""},
		{"Vue 的组件", "a.vue", `<Input v-if="a > b"|`, ">", `<Input v-if="a > b">|</Input>`, ""},
		{"XML", "a.xml", "<link|", ">", "<link>|</link>", ""},
		{"Svelte", "a.svelte", "<button on:click={() => a}|", ">", "<button on:click={() => a}>|</button>", ""},

		{"JSX", "a.jsx", "return <div className=\"a\"|", ">", "return <div className=\"a\">|</div>", ""},
		{"JSX 的花括号", "a.tsx", "(<Foo.Bar on={() => a > b} {...p}|", ">", "(<Foo.Bar on={() => a > b} {...p}>|</Foo.Bar>", ""},
		{"JSX 的 <>", "a.tsx", "return <|", ">", "return <>|</>", ""},
		{"JSX 里跟在字后面", "a.jsx", "<p>a<b|</p>", ">", "<p>a<b>|</b></p>", ""},
		{"泛型", "a.tsx", "const a: Array<string|", ">", "const a: Array<string>|", ""},
		{"泛型函数", "a.tsx", "const f = <T extends object|", ">", "const f = <T extends object>|", ""},
		{"箭头", "a.tsx", "const f = (a) =|", ">", "const f = (a) =>|", ""},
		{"比大小", "a.js", "if (a <b && c |", ">", "if (a <b && c >|", ""},
		{".ts 里没有标签", "a.ts", "const a = <any|", ">", "const a = <any>|", ""},
		{"Go 里没有标签", "a.go", "a <b|", ">", "a <b>|", ""},

		{"标签中间回车", "a.html", "  <div>|</div>", "\n", "  <div>\n    |\n  </div>", ""},
		{"JSX 标签中间回车", "a.jsx", "  <div>|</div>", "\n", "  <div>\n    |\n  </div>", ""},
		{"JSX 标签后面回车", "a.jsx", "  <div>|", "\n", "  <div>\n    |", ""},
		{"几行写的标签后面回车", "a.jsx", "  <div\n    a=\"b\"\n  >|</div>", "\n", "  <div\n    a=\"b\"\n  >\n    |\n  </div>", ""},
	})
	d, s := editState(t, "<div|", "a.html") // 开关关着，中间回车照旧分开
	s.Tags = HTMLTags
	typeKeys(d, s, ">")
	if got := editText(d); got != "<div>|" {
		t.Errorf("关着：%q", got)
	}
}

// 几个光标一起：接着做的那几下一步撤掉，光标还是那几个。
func TestHelpsAtCarets(t *testing.T) {
	d, s := helpState(t, "// a|\n// b\n<x", "a.go")
	d.extra = []selection{caretAt(1, 4)}
	typeKeys(d, s, "\nc")
	if got := strings.Join(d.lines[1], "\n"); got != "// a\n// c\n// b\n// c\n<x" {
		t.Errorf("注释：%q", got)
	}
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "<p%d\n", i)
	}
	d, s = helpState(t, strings.TrimSuffix(b.String(), "\n"), "a.html")
	d.sel = caretAt(0, 3)
	for i := 1; i < 40; i++ {
		d.extra = append(d.extra, caretAt(i, len(d.lines[1][i])))
	}
	typeKeys(d, s, ">x")
	if got := d.lines[1][0] + d.lines[1][39]; got != "<p0>x</p0><p39>x</p39>" || len(d.extra) != 39 {
		t.Errorf("标签：%q，%d 个光标", got, len(d.extra)+1)
	}
	d.undo(s, false)
	d.undo(s, false)
	if got := d.lines[1][0] + d.lines[1][39]; got != "<p0><p39>" {
		t.Errorf("撤掉补的：%q", got)
	}
}
