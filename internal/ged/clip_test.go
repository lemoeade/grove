package ged

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// clipState 是有几个光标（写法见 cursorsState）、三个开关都开着、接着一个剪贴板的。
func clipState(t *testing.T, src, file string) (d *Diff, s *Style, clip *text.Copied) {
	t.Helper()
	d, s = cursorsState(t, src)
	d.lang = text.LanguageFor(file)
	clip = &text.Copied{}
	s.Continue, s.CloseTags, s.Tags, s.PasteIndent = true, true, TagsIn(d.lang, file), true
	s.Copy, s.Paste = func(c text.Copied) { *clip = c }, func() text.Copied { return *clip }
	return d, s, clip
}

// menuRun 走编辑菜单那条路。
func menuRun(d *Diff, s *Style, cmd string) bool {
	g, ev := geom{h: 400, lh: 20}, InputEvent{Kind: InputCommand, Text: cmd}
	if took, handled := d.editInput(ev, g, s); handled {
		return took
	}
	return received{InputEvent: ev, d: d, g: g, s: s}.menuCommand()
}

// 没选字时复制、剪切的是光标所在的整行；贴回来放在光标那一行上面，光标不动。
func TestCopyLine(t *testing.T) {
	for _, c := range []struct{ name, in, clip, cut, pasted string }{
		{"行中间", "ab\n  c|d\nef", "  cd\n", "ab\nef|", "ab\n  cd\nef|"},
		{"最后一行", "ab\nc|d", "cd\n", "a|b", "cd\na|b"},
		{"只有一行", "a|b", "ab\n", "|", "ab\n|"},
		{"空行", "a\n|\nb", "\n", "a\n|b", "a\n\n|b"},
		{"几个光标", "a|b\ncd\ne|f\ngh", "ab\nef\n", "c|d\ng|h", "ab\nc|d\nef\ng|h"},
		{"一行里两个光标", "a|b|c\nd", "abc\n", "d|", "abc\nd|"},
		{"挨着的两行", "a|b\nc|d\nef", "ab\ncd\n", "ef|", "ab\ncd\nef|"},
	} {
		d, s, clip := clipState(t, c.in, "a.txt")
		was := cursorsText(d)
		if !menuRun(d, s, "copy") || clip.Text != c.clip || !clip.Lines || cursorsText(d) != was {
			t.Errorf("%s：复制到 %+v，字成了 %q", c.name, *clip, cursorsText(d))
		}
		*clip = text.Copied{}
		if !menuRun(d, s, "cut") || clip.Text != c.clip || cursorsText(d) != c.cut {
			t.Errorf("%s：剪切到 %+v，剩下 %q，应为 %q", c.name, *clip, cursorsText(d), c.cut)
		}
		if !menuRun(d, s, "paste") || cursorsText(d) != c.pasted {
			t.Errorf("%s：贴回来 %q，应为 %q", c.name, cursorsText(d), c.pasted)
		}
		menuRun(d, s, "undo")
		menuRun(d, s, "undo")
		if got := strings.Join(d.lines[1], "\n"); got != strings.ReplaceAll(c.in, "|", "") {
			t.Errorf("%s：撤两步是 %q", c.name, got)
		}
	}

	// 有一个光标选了字：照旧只拿选中的
	d, s, clip := clipState(t, "^ab| x\ncd|", "a.txt")
	if menuRun(d, s, "copy"); clip.Text != "ab" || clip.Lines {
		t.Errorf("选了一处：%+v", *clip)
	}
	// 整行换掉选中的几个字：不多出换行和缩进
	d, s, clip = clipState(t, "x = ^old|;\n    ne|w", "a.txt")
	*clip = text.Copied{Text: "    new\n", Lines: true, Own: true, Indent: "    "}
	d.place(d.snapSel()[:1], 0)
	if menuRun(d, s, "paste"); editText(d) != "x = new|;\n    new" {
		t.Errorf("换掉选中的：%q", editText(d))
	}
	// 一行里几个光标：左边的在上面；这一行的行头选在上一个里（要换掉），就贴在光标那里
	for _, c := range []struct{ in, want string }{
		{"a|b|c\nd", "1\n2\na|b|c\nd"},
		{"x\na|b|c\nd|", "x\n1\n2\na|b|c\n3\nd|"},
		{"a^b\nc|d|e", "a1|d2|e"},
	} {
		d, s, clip = clipState(t, c.in, "a.txt")
		clip.Text, clip.Lines = "1\n2\n3\n"[:2*(len(d.extra)+1)], true
		if menuRun(d, s, "paste"); cursorsText(d) != c.want {
			t.Errorf("%q 贴整行：%q，应为 %q", c.in, cursorsText(d), c.want)
		}
	}
	// 只读的能复制，不能剪
	d, s, clip = clipState(t, "a|b\nc", "a.txt")
	s.ReadOnly = true
	if !menuRun(d, s, "copy") || clip.Text != "ab\n" {
		t.Errorf("只读的复制：%+v", *clip)
	}
	*clip = text.Copied{}
	if menuRun(d, s, "cut") || clip.Text != "" || editText(d) != "a|b\nc" {
		t.Errorf("只读的剪了：%+v %q", *clip, editText(d))
	}
}

// 贴几行代码时整块挪到那里的缩进，里面的层次不变；⌘Z 一次只撤掉挪的缩进。
func TestPasteIndent(t *testing.T) {
	own := func(ind, t string) text.Copied { return text.Copied{Text: t, Own: true, Indent: ind} }
	line := func(ind, t string) text.Copied { return text.Copied{Text: t, Own: true, Lines: true, Indent: ind} }
	from := func(t string) text.Copied { return text.Copied{Text: t} }
	js := "f() {\n    a()\n    if (b) {\n        c()\n    }\n}\n" // 四个空格的文件
	for _, c := range []struct {
		name, file, in string
		clip           text.Copied
		want, undo     string
	}{
		{"贴到里层", "a.js", js + "        |", own("", "if (x) {\n    y()\n}"), js + "        if (x) {\n            y()\n        }|", js + "        if (x) {\n    y()\n}|"},
		{"从里层贴到外层", "a.js", js + "    |", own("        ", "if (x) {\n            y()\n        }"), js + "    if (x) {\n        y()\n    }|", ""},
		{"选了行头开始的", "a.js", js + "    |", own("        ", "        x()\n        y()"), js + "    x()\n    y()|", ""},
		{"行中间按这一行", "a.js", js + "    z = |", own("", "{\n    y: 1,\n}"), js + "    z = {\n        y: 1,\n    }|", ""},
		{"空行不动", "a.js", js + "    |", own("", "x()\n\ny()"), js + "    x()\n\n    y()|", ""},
		{"有的行比头一行浅", "a.js", js + "|", own("        ", "        x()\n    }\n"), js + "        x()\n    }\n|", ""},
		{"浅的那行到行头", "a.js", js + "    |", own("        ", "        x()\n}"), js + "            x()\n    }|", ""},
		{"空行的行头照原样", "a.js", js + "|", own("    ", "    x()\n    y()"), js + "    x()\n    y()|", ""},
		{"空行的行头，头一行少了缩进", "a.js", js + "|", own("    ", "x()\n    y()"), js + "x()\ny()|", ""},
		{"已经合适", "a.js", js + "    |", own("    ", "x()\n    y()"), js + "    x()\n    y()|", js + "    |"},

		{"整行放到里层", "a.js", js + "if (q) {\n        c(|)\n}", line("", "x()\n"), js + "if (q) {\n        x()\n        c(|)\n}", js + "if (q) {\nx()\n        c(|)\n}"},
		{"右括号上面", "a.js", js + "if (q) {\n}|", line("        ", "        x()\n"), js + "if (q) {\n    x()\n}|", ""},
		{"接着上一块写", "a.py", "def f():\n    a()\ndef g():|\n", line("    ", "    b()\n"), "def f():\n    a()\n    b()\ndef g():|\n", ""},
		{"缩进里面贴整行的", "a.js", js + "    |z()", from("x()\ny()\n"), js + "    x()\n    y()\n    |z()", ""},
		{"换掉几行", "a.js", js + "^    a()\n    b()|", line("", "x()\ny()\n"), js + "    x()\n    y()|", ""},

		{"别处来的，头一行没带缩进", "a.js", js + "    |", from("if (x) {\n            y()\n        }"), js + "    if (x) {\n        y()\n    }|", ""},
		{"别处来的，没有右括号", "a.py", "if a:\n    b()\n    |", from("if x:\n            y()"), "if a:\n    b()\n    if x:\n        y()|", ""},
		{"别处来的，并排的几行", "a.js", js + "    |", from("x()\n        y()\n        z()"), js + "    x()\n    y()\n    z()|", ""},
		{"别处来的，接着点下去", "a.js", js + "    |", from("x\n    .y()\n    .z()"), js + "    x\n        .y()\n        .z()|", ""},
		{"别处来的，和括号对齐", "a.py", "if a:\n    b()\n    |", from("f(1,\n  2)"), "if a:\n    b()\n    f(1,\n      2)|", ""},
		{"空格换成 Tab", "a.go", "func f() {\n\ta()\n\t|\n}", from("if x {\n  y()\n}"), "func f() {\n\ta()\n\tif x {\n\t\ty()\n\t}|\n}", ""},
		{"Tab 换成空格", "a.js", js + "    |", from("if (x) {\n\ty()\n}"), js + "    if (x) {\n        y()\n    }|", ""},
		{"Markdown 里的代码不换", "a.md", "- a\n    - b\n\n|", from("if x {\n\ty()\n}"), "- a\n    - b\n\nif x {\n\ty()\n}|", ""},
		{"多行字符串里不动", "a.go", "func f() {\n\ta := `\n\t|`\n}", from("x\n  y\nz"), "func f() {\n\ta := `\n\tx\n  y\nz|`\n}", ""},
		{"一行的不动", "a.js", js + "    |", from("  x()"), js + "      x()|", ""},
		{"几个光标各贴整段", "a.js", js + "    |\n        |", from("if (x) {\n    y()\n}"), js + "    if (x) {\n        y()\n    }|\n        if (x) {\n            y()\n        }|", js + "    if (x) {\n    y()\n}|\n        if (x) {\n    y()\n}|"},
		{"几个光标各贴一行", "a.js", js + "    z()\n    a|\n        b|", line("", "x()\ny()\n"), js + "    z()\n    x()\n    a|\n        y()\n        b|", ""},
		{"认不出语言的照原样", "a.txt", "    |", from("a\n  b"), "    a\n  b|", ""},
	} {
		d, s, clip := clipState(t, c.in, c.file)
		*clip = c.clip
		menuRun(d, s, "paste")
		if got := cursorsText(d); got != c.want {
			t.Errorf("%s：\n得到 %q\n应为 %q", c.name, got, c.want)
			continue
		}
		if c.undo == "" {
			continue
		}
		menuRun(d, s, "undo")
		if got := cursorsText(d); got != c.undo {
			t.Errorf("%s，撤一步：\n得到 %q\n应为 %q", c.name, got, c.undo)
		}
	}

	d, s, clip := clipState(t, js+"        |", "a.js")
	s.PasteIndent, *clip = false, own("", "if (x) {\n    y()\n}")
	if menuRun(d, s, "paste"); editText(d) != js+"        if (x) {\n    y()\n}|" {
		t.Errorf("关了开关还挪：%q", editText(d))
	}
}
