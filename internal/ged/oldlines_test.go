package ged

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// textOf 是一行的几段连起来的字。
func textOf(spans []wui.Span) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.Text)
	}
	return b.String()
}

// marked 是一行里垫了底的几处（Box 一样的是一处），各是什么字。
func marked(spans []wui.Span) (out []string) {
	last := uint32(0)
	for _, sp := range spans {
		switch {
		case sp.Box == 0:
		case sp.Box == last:
			out[len(out)-1] += sp.Text
		default:
			out = append(out, sp.Text)
		}
		last = sp.Box
	}
	return out
}

// alone 是有没有一段正好是 word：它和旁边的字颜色不一样。
func alone(spans []wui.Span, word string) bool {
	return slices.ContainsFunc(spans, func(sp wui.Span) bool { return sp.Text == word })
}

// 一处改动原来的几行：对得上的只标改了的字，颜色接着改动开头那一行的（在块注释里的还是注释色），制表符按列展开；
// 多出来的行不标；只要前 most 行。
func TestOldLines(t *testing.T) {
	st := hunkStyle(Style{DeletedWord: style.Hex("#FF0000")})()
	src := "package p\n\n/*\nnew return here\n*/\nfunc f() int {\n\treturn 2\n}\n"
	d := NewEditor()
	d.SetBuffer(text.NewBuffer(src), editor.LanguageFor("a.go"))

	got := d.OldLines(&st, 6, []string{"\treturn 1", "a\tb"}, []string{"\treturn 2"}, 10)
	if len(got) != 2 || textOf(got[0]) != "    return 1" || textOf(got[1]) != "a   b" {
		t.Fatalf("旧行：%+v", got)
	}
	if m := marked(got[0]); !slices.Equal(m, []string{"1"}) || marked(got[1]) != nil {
		t.Errorf("标了 %q、%q，只该标 1", m, marked(got[1]))
	}
	if !alone(got[0], "return") {
		t.Errorf("没按语法分段：%+v", got[0])
	}

	// 从块注释里面开始：return 不是关键字，和后面的字一个颜色
	in := d.OldLines(&st, 3, []string{"old return here"}, []string{"new return here"}, 10)[0]
	if m := marked(in); !slices.Equal(m, []string{"old"}) || alone(in, "return") {
		t.Errorf("块注释里的旧行：%+v", in)
	}
	if out := d.OldLines(&st, 0, []string{"old return here"}, []string{"new return here"}, 10)[0]; !alone(out, "return") {
		t.Errorf("不在注释里的 return 该是关键字的颜色：%+v", out)
	}

	// 只要前两行；改动在文件末尾之后、没有语言时也不出错
	many := strings.Split(strings.Repeat("x\n", 50), "\n")
	if n := len(d.OldLines(&st, 99, many, nil, 2)); n != 2 {
		t.Errorf("要前 2 行，给了 %d 行", n)
	}
	d.SetBuffer(text.NewBuffer("a"), nil)
	if s := d.OldLines(&st, 0, []string{"b", ""}, []string{"a"}, 9); textOf(s[0]) != "b" || textOf(s[1]) != "" {
		t.Errorf("没有语言：%+v", s)
	}
}
