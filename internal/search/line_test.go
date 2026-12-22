package search

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestFindLine：一行一行地找到的和搜索页（Find）在一行内找到的是同一些，换成的字也和 Replace 的一样。
func TestFindLine(t *testing.T) {
	lines := []string{
		"foo Foo foobar", "", "\tid ids id", "Éa éa ÉA 中文 中文字", "a.b axb", "key=value; k2=v2", "x\xffy foo",
	}
	data := []byte(strings.Join(lines, "\n"))
	for _, q := range []Query{
		{Text: "foo"}, {Text: "foo", CaseSensitive: true}, {Text: "foo", WholeWord: true}, {Text: "éa"}, {Text: "éa", CaseSensitive: true},
		{Text: "中文"}, {Text: "中文", WholeWord: true}, {Text: "a.b"}, {Text: "a.b", Regexp: true}, {Text: "id|ids", Regexp: true, WholeWord: true},
		{Text: `(\w+)=(\w+)`, Regexp: true}, {Text: "^", Regexp: true}, {Text: `^[ \t]*id`, Regexp: true}, {Text: `(?<=k2=)v\d`, Regexp: true},
		{Text: `(\w)o\1?`, Regexp: true, WholeWord: true}, {Text: "\xff"},
	} {
		m, err := Compile(q)
		if err != nil {
			t.Fatal(q, err)
		}
		var got, want []string
		var repl []string
		for i, l := range lines {
			at := 0
			var b strings.Builder
			if err := m.FindLine(l, func(s, e int) {
				got = append(got, fmt.Sprint(i, s, e))
				b.WriteString(l[at:s] + m.ExpandLine(l, s, "<$1>"))
				at = e
			}); err != nil {
				t.Fatal(q, err)
			}
			repl = append(repl, b.String()+l[at:])
		}
		ms := m.Find(data)
		for _, mt := range ms {
			want = append(want, fmt.Sprint(mt.Line, mt.Col, mt.Col+mt.Span))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%+v：一行一行地找到 %v，整个找到 %v", q, got, want)
		}
		if out, _, _ := m.Replace(data, ms, "<$1>"); string(out) != strings.Join(repl, "\n") {
			t.Errorf("%+v：换成 %q，整个换成 %q", q, strings.Join(repl, "\n"), out)
		}
	}
}

// 回溯爆炸的高级正则在一行上很快就停，报错。
func TestFindLineTimeout(t *testing.T) {
	m, err := Compile(Query{Text: `(?=a)(a+)+$`, Regexp: true})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := m.FindLine(strings.Repeat("a", 3000)+"!", func(int, int) {}); err == nil {
		t.Error("没报超时")
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Errorf("用了 %v", el)
	}
}
