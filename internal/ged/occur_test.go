package ged

import (
	"github.com/lemoeade/grove/internal/text"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
)

// 光标停在一个词上 OccurRest 以后涂这个词的别处（整词、分大小写，光标下那处自己不涂）；改了字、不在词上、多光标不涂。
func TestWordOccurrences(t *testing.T) {
	d := NewEditor()
	b := text.NewBuffer("foo := bar(foo)\nfoox foo_ foo\n")
	lt := wui.LightTheme()
	th := DefaultTheme(lt)
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b}
	}, 600, 400)
	tt.Frame()
	d.PlaceCaret(0, 1) // 停在第一个 foo 里
	tt.Frame()
	if d.occ.text != "" {
		t.Fatal("刚挪过去还没停稳就涂了")
	}
	tt.Advance(OccurRest + 10*time.Millisecond)
	if d.occ.text != "foo" || !d.occ.word {
		t.Fatalf("停稳以后该涂光标下的词：occ = %q", d.occ.text)
	}
	if got := d.Occurrences(1, 0); len(got) != 1 || got[0] != 11 {
		t.Errorf("同一行另一处 foo（光标下那处自己不算）：%v", got)
	}
	if got := d.Occurrences(1, 1); len(got) != 1 || got[0] != 10 {
		t.Errorf("整词才算：foox、foo_ 不涂，%v", got)
	}
	d.PlaceCaret(1, 13) // 同一个词的另一处（在末尾）：接着涂，不重新计时
	tt.Frame()
	if d.occ.text != "foo" {
		t.Fatalf("同一个词换一处该接着涂：occ = %q", d.occ.text)
	}
	if got := d.Occurrences(1, 0); len(got) != 2 {
		t.Errorf("换到第二行以后第一行两处都涂：%v", got)
	}
	b.Edit(text.Edit{Start: 0, End: 0, Text: "x"}) // 改了字：先不涂
	tt.Frame()
	if d.occ.text != "" {
		t.Fatal("改了字还在涂")
	}
	d.PlaceCaret(0, 5) // 停在 := 上：不是词
	tt.Advance(OccurRest + 10*time.Millisecond)
	if d.occ.text != "" {
		t.Fatalf("不在词上不该涂：%q", d.occ.text)
	}
	d.PlaceCaret(0, 9) // 多光标：不涂
	d.extra = []selection{{side: 1}}
	tt.Advance(OccurRest + 10*time.Millisecond)
	if d.occ.text != "" {
		t.Fatalf("多光标时不该涂：%q", d.occ.text)
	}
}

// 光标在词里、刚好在词尾都算这个词；下划线连着的算一个，数字开头的不算，off 越界的夹到头。
func TestIdentAt(t *testing.T) {
	for _, c := range []struct {
		src  string
		off  int
		a, b int
	}{
		{"foo bar", 0, 0, 3}, {"foo bar", 3, 0, 3}, {"foo bar", 4, 4, 7}, {"a := 1", 2, 2, 2},
		{"x 123", 3, 3, 3}, {"变量名 = 1", 3, 0, 9}, {"", 0, 0, 0},
		{"foo_bar baz", 2, 0, 7}, {"foo_bar baz", 7, 0, 7}, {"x 9abc", 3, 3, 3}, {"a  b", 2, 2, 2},
		{"(abc)", 0, 0, 0}, {"(abc)", 1, 1, 4}, {"abc", -5, 0, 3}, {"abc", 99, 0, 3},
	} {
		if a, b := identAt(c.src, c.off); a != c.a || b != c.b {
			t.Errorf("identAt(%q, %d) = %d, %d；要 %d, %d", c.src, c.off, a, b, c.a, c.b)
		}
	}
}
