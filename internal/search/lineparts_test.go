package search

import (
	"strings"
	"testing"
)

// TestLineParts：一行里的几处拼回来就是这一行（去掉开头的空白），每一处都单独给出来。
func TestLineParts(t *testing.T) {
	join := func(line, find string) (string, int) {
		m, err := Compile(Query{Text: find, CaseSensitive: true})
		if err != nil {
			t.Fatal(err)
		}
		ms := m.Find([]byte(line))
		before, parts := LineParts(ms)
		text := before
		for _, p := range parts {
			if p.Hit != find {
				t.Errorf("%q 里的一处是 %q", line, p.Hit)
			}
			text += "[" + p.Hit + "]" + p.After
		}
		return text, len(parts)
	}
	long := strings.Repeat("长 ", 60) // 240 字节：比预览往前看的多，也比往后看的多
	for _, c := range []struct{ line, find, want string }{
		{"\tfoo(foo, foo)", "foo", "[foo]([foo], [foo])"},
		{"foofoo", "foo", "[foo][foo]"},
		{"a, b", ", ", "a[, ]b"},
		{"  a  ", " ", "[ ][ ]a[ ][ ]"},
		{"x" + strings.Repeat(".", 150) + "x", "x", "[x]" + strings.Repeat(".", 150) + "[x]"},
	} {
		if got, _ := join(c.line, c.find); got != c.want {
			t.Errorf("%q → %q，要 %q", c.line, got, c.want)
		}
	}
	// 隔得比预览还远：中间写"…"，两头的字都在
	got, _ := join("foo "+long+"END foo tail", "foo")
	if !strings.HasPrefix(got, "[foo] 长 长") || !strings.Contains(got, "…") || !strings.HasSuffix(got, "长 END [foo] tail") {
		t.Errorf("隔得远的两处：%q", got)
	}
	// 一行几千处：拼到够长就停
	if got, n := join(strings.Repeat("foo ", 5000), "foo"); n > linePartsHits || len(got) > 4*linePartsMax {
		t.Errorf("一行 5000 处给了 %d 处、%d 字节", n, len(got))
	}
}
