package ged

import (
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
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

// 选中的正好是一个词时只涂整词（选 i 不涂 if 里的 i），选了词的一截照样哪里有涂哪里；查找条找着字、填代码片段时都不涂。
func TestSelectedOccurrences(t *testing.T) {
	d := NewEditor()
	b := text.NewBuffer("for i := range list {\n\tif i > min(i, 9) {\n")
	th, noOccur := DefaultTheme(wui.LightTheme()), false
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b, NoOccur: noOccur}
	}, 600, 400)
	pick := func(line, a, b int) {
		d.sel = selection{side: 1, a: pos{line, a}, b: pos{line, b}}
		d.Refresh()
		tt.Frame()
	}
	pick(0, 4, 5) // i
	if got := d.Occurrences(1, 1); len(got) != 2 || got[0] != 4 || got[1] != 12 {
		t.Errorf("选中 i：第二行只该涂两个单独的 i，得到 %v", got)
	}
	pick(0, 15, 17) // list 里的 li
	if got := d.Occurrences(1, 1); len(got) != 0 {
		t.Errorf("li 别处没有：%v", got)
	}
	pick(1, 9, 11) // min 里的 in
	if got := d.Occurrences(1, 1); len(got) != 0 {
		t.Errorf("自己那处不涂：%v", got)
	}
	pick(1, 8, 9) // min 里的 m：词的一截，不按整词
	if d.occ.whole {
		t.Error("选了词的一截不该只算整词")
	}
	pick(0, 4, 5)
	d.Find.Open, d.Find.Text = true, "if"
	d.Refresh()
	tt.Frame()
	if got := d.Occurrences(1, 1); len(got) != 0 {
		t.Errorf("查找条找着字时还涂着选中的别处：%v", got)
	}
	d.Search().Close()
	noOccur = true
	d.Refresh()
	tt.Frame()
	if got := d.Occurrences(1, 1); len(got) != 0 {
		t.Errorf("填代码片段时还涂着占位字的别处：%v", got)
	}
}

// 行号那一列至少留四位：短文件和几千行的文件，编辑器和 Diff，代码都从同一处起；五位数的才往右让。
func TestNumberColumnKeepsStill(t *testing.T) {
	const cw = 8
	for _, w := range []func(int, float32) float32{plainNumbersW, numbersW, splitTextX} {
		if a, b, c := w(1, cw), w(9999, cw), w(10000, cw); a != b || c != b+cw {
			t.Errorf("1 行 %v、9999 行 %v、10000 行 %v：前两个该一样，第三个多一位", a, b, c)
		}
	}
}

// 整个文件一屏看得完时小地图没有滑块，按上去也不滚；看不完时按在末尾滚下去。
func TestMinimapFits(t *testing.T) {
	for _, c := range []struct {
		lines int
		moves bool
	}{{5, false}, {400, true}} {
		d := NewEditor()
		b := text.NewBuffer(strings.Repeat("x := 1\n", c.lines))
		th := DefaultTheme(wui.LightTheme())
		tt := mounted(d, func() Style {
			d.SetBuffer(b, nil)
			return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b, Minimap: true}
		}, 800, 400)
		tt.Frame()
		g := d.geomNow(&d.style)
		if g.mm.W == 0 {
			t.Fatal("没有小地图")
		}
		if d.mm.fits(g) == c.moves {
			t.Errorf("%d 行：fits = %v", c.lines, d.mm.fits(g))
		}
		took, _ := d.mm.input(InputEvent{Kind: InputPointerDown, X: g.mm.X + 5, Y: 390}, g)
		if !took || d.mm.drag != c.moves || (d.ScrollY > 0) != c.moves {
			t.Errorf("%d 行按在小地图上：took %v、拖着 %v、滚到 %v", c.lines, took, d.mm.drag, d.ScrollY)
		}
	}
}
