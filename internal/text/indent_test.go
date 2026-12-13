package text

import (
	"fmt"
	"strings"
	"testing"
)

// 看文件里用的缩进：不跟语言的习惯走；续行、对齐、块注释、空行不带偏；看不出来才按语言，再没有是 4 个空格。
func TestBufferIndent(t *testing.T) {
	nest := func(u string, n int) string { // n 个两层的块
		return strings.Repeat("a {\n"+u+"b {\n"+u+u+"c\n"+u+"}\n}\n", n)
	}
	for _, c := range []struct {
		name, lang, src string
		size            int
		tabs            bool
	}{
		{"JS 里用 4 格", "JavaScript", nest("    ", 3), 4, false},
		{"Python 里用 2 格", "Python", "def f():\n  if a:\n    return 1\n", 2, false},
		{"TS 里用 Tab", "TypeScript", nest("\t", 3), 2, true},
		{"Go 里用空格", "Go", nest("  ", 3), 2, false},
		{"新文件按语言", "Go", "", 4, true},
		{"没有缩进的行按语言", "JavaScript", "a\nb\n", 2, false},
		{"不认识的语言", "", "a\nb\n", 4, false},
		{"2 格的文件里续行缩 4 格", "JavaScript", strings.Repeat("a(\n    b,\n    c)\nif (x) {\n  d\n}\n", 5), 2, false},
		{"4 格的文件里有几处 2 格", "JavaScript", nest("    ", 6) + "a\n  b\n", 4, false},
		{"对齐的续行", "Python", nest("    ", 3) + "foo(a,\n   b)\nfoo(a,\n   b)\n", 4, false},
		{"块注释", "C", "/*\n * 一\n * 二\n * 三\n * 四\n */\nint f() {\n\treturn 1;\n}\n", 4, true},
		{"空行上的空白不算", "JavaScript", "a\n        \n        \n        \n" + nest("    ", 1), 4, false},
		{"一行很长", "JavaScript", "a {\n    " + strings.Repeat("x", 1<<20) + "\n}\n", 4, false},
	} {
		b := NewBuffer(c.src)
		if l := LanguageNamed(c.lang); l != nil {
			b.SetLanguage(l)
		} else if c.lang != "" {
			t.Fatalf("没有语言 %s", c.lang)
		}
		want, tabs := c.size, c.tabs
		if c.tabs { // 用 Tab 时几格是语言说的
			want = 4
			if n, _, _ := LanguageIndent(b.Language()); n > 0 {
				want = n
			}
		}
		if size, hard := b.Indent(); size != want || hard != tabs {
			t.Errorf("%s：%d %v，要 %d %v", c.name, size, hard, want, tabs)
		}
	}
}

// 一块块走出来的每行开头和一行行取的一样：改过很多次（切成很多块）、有长行、最后一行没有换行时也是。
func TestEachHead(t *testing.T) {
	b := NewBuffer(strings.Repeat("  ab\n\n\tcd\n", 400) + strings.Repeat("长", 500) + "\n尾")
	for i := range 200 {
		at := b.Offset(Pos{Line: i * 6})
		b.Edit(Edit{Start: at, End: at, Text: "    x" + strings.Repeat("y", i) + "\n  "})
	}
	s := b.Snapshot()
	for _, n := range []int{1, 7, 900, s.LineCount(), s.LineCount() + 5} {
		var got []string
		s.eachHead(n, func(h string) { got = append(got, h) })
		if len(got) != min(n, s.LineCount()) {
			t.Fatalf("要 %d 行得到 %d 行，一共 %d 行", n, len(got), s.LineCount())
		}
		for i, h := range got {
			l := s.Line(i)
			if want := l[:min(len(l), indentHead)]; h != want {
				t.Fatalf("第 %d 行 %q，要 %q", i, h, want)
			}
		}
	}
}

func BenchmarkBufferIndent(b *testing.B) {
	var s strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&s, "func f%d() {\n    if x {\n        return %d\n    }\n}\n", i, i)
	}
	buf := NewBuffer(s.String())
	b.ReportAllocs()
	for b.Loop() {
		buf.Indent()
	}
}
