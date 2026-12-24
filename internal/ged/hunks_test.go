package ged

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// hunkLines 是 n 行字，at 里的几行改过。
func hunkLines(n int, at ...int) (before, after []string) {
	for i := range n {
		s := fmt.Sprintf("line %03d", i)
		before = append(before, s)
		if slices.Contains(at, i) {
			s += " changed"
		}
		after = append(after, s)
	}
	return before, after
}

func hunkStyle(st Style) func() Style {
	st.Code, st.Font = DefaultTheme(wui.LightTheme()), wui.Font{Size: 13}
	st.FoldLabel = func(n int) string { return fmt.Sprint(n, " 行") }
	return func() Style { return st }
}

// 刚打开时第一处就是当前的（离开头再远也是），下一处是第二处；到头了是 -1；上面只有折叠条时停在最上面。
func TestHunkNext(t *testing.T) {
	for _, full := range []bool{false, true} {
		d := NewDiff()
		d.Collapse().SetFull(full)
		before, after := hunkLines(300, 100, 150, 280)
		d.setLines(before, after, nil)
		if cur, in := d.nav.Current(); cur != 0 || !in || d.nav.Next(1) != 1 || d.nav.Next(-1) != -1 {
			t.Errorf("full=%v 还没画过：第 %d 处 %v，下一处 %d，上一处 %d", full, cur, in, d.nav.Next(1), d.nav.Next(-1))
		}
		d.nav.GoTo(0)
		tt := mounted(d, hunkStyle(Style{}), 700, 300)
		tt.Frame()
		if cur, in := d.nav.Current(); cur != 0 || !in {
			t.Errorf("full=%v 刚打开：第 %d 处 %v", full, cur, in)
		}
		if top := d.ScrollY == 0; top == full {
			t.Errorf("full=%v 刚打开滚到 %v", full, d.ScrollY)
		}
		for want := 1; want < 3; want++ {
			if got := d.nav.Next(1); got != want {
				t.Fatalf("full=%v 下一处 %d，要 %d", full, got, want)
			}
			d.nav.Jump(want)
			tt.Frame()
		}
		if got := d.nav.Next(1); got != -1 {
			t.Errorf("full=%v 最后一处再往下是 %d", full, got)
		}
		if got := d.nav.Next(-1); got != 1 {
			t.Errorf("full=%v 最后一处往上是 %d", full, got)
		}
	}
}

// 就地编辑时光标点到改动外面：下一处、上一处从光标那行算；滚走了看不见光标时按视口算；跳过去以后光标跟着。
func TestHunkNextFromCaret(t *testing.T) {
	before, after := hunkLines(60, 5, 10, 15, 50)
	b := text.NewBuffer(strings.Join(after, "\n"))
	d := NewDiff()
	d.Collapse().SetFull(true)
	d.SetBuffers(text.NewBuffer(strings.Join(before, "\n")), b, nil)
	tt := mounted(d, hunkStyle(Style{Buf: b}), 900, 400)
	tt.Frame()
	for _, c := range []struct{ line, next, prev int }{{2, 0, -1}, {7, 1, 0}, {12, 2, 1}, {17, 3, 2}} {
		tt.ClickAt(charAt(t, d, c.line, 3))
		if next, prev := d.nav.Next(1), d.nav.Next(-1); next != c.next || prev != c.prev {
			t.Errorf("光标在第 %d 行：下一处 %d、上一处 %d，要 %d、%d", c.line, next, prev, c.next, c.prev)
		}
	}
	tt.ClickAt(charAt(t, d, 10, 3)) // 点在改动上：那处是当前的
	if next, prev := d.nav.Next(1), d.nav.Next(-1); next != 2 || prev != 0 {
		t.Errorf("光标在第二处：下一处 %d、上一处 %d", next, prev)
	}
	tt.ClickAt(charAt(t, d, 2, 3))
	d.nav.Jump(0)
	tt.Frame()
	if line, off, _ := d.Caret(); line != 5 || off != len("line 005") {
		t.Errorf("跳过去以后光标在 %d:%d", line, off)
	}
	if got := d.nav.Next(1); got != 1 {
		t.Errorf("跳到第一处以后，下一处是 %d", got)
	}
}

// 改了的字在一行很靠右的地方：跳过去也横着滚到那里；下一处在行首附近，滚回行首。
func TestHunkJumpSideways(t *testing.T) {
	long := strings.Repeat("word ", 80)
	before := []string{"a", long + "tail", "b", "c", "x = 1", "d"}
	after := []string{"a", long + "new tail", "b", "c", "x = 2", "d"}
	for _, unified := range []bool{false, true} {
		d := NewDiff()
		d.SetLayout(layoutOf(unified))
		d.setLines(before, after, nil)
		d.nav.GoTo(0)
		tt := mounted(d, hunkStyle(Style{}), 900, 300)
		tt.Frame()
		if x := d.ScrollX(1); x < 1000 || x != d.ScrollX(0) {
			t.Errorf("unified=%v 没横着滚过去：%v", unified, d.scrollX)
		}
		if b, ok := d.CharBox(1, len(long)); !ok || b.X < d.geomNow(&d.style).paneX[1]+d.geomNow(&d.style).textX || b.X > 900 {
			t.Errorf("unified=%v 改了的词没露出来：%+v %v", unified, b, ok)
		}
		d.nav.Jump(1)
		tt.Frame()
		if x := d.ScrollX(1); x != 0 {
			t.Errorf("unified=%v 下一处在行首附近，横着还停在 %v", unified, x)
		}
	}
}

// 当前这一处的行号是深的；整个文件就是一处时不标。
func TestHunkMarked(t *testing.T) {
	d := NewDiff()
	before, after := hunkLines(40, 5, 20)
	d.setLines(before, after, nil)
	tt := mounted(d, hunkStyle(Style{}), 700, 300)
	tt.Frame()
	if got := d.nav.marked(); got != 0 {
		t.Errorf("刚打开标的是第 %d 处", got)
	}
	d.nav.Jump(1)
	tt.Frame()
	if got := d.nav.marked(); got != 1 {
		t.Errorf("跳到第二处以后标的是第 %d 处", got)
	}
	d = NewDiff()
	d.setLines(nil, after, nil)
	tt = mounted(d, hunkStyle(Style{}), 700, 300)
	tt.Frame()
	if got := d.nav.marked(); got != -1 {
		t.Errorf("新文件标了第 %d 处", got)
	}
}

// 暂存、取消暂存、丢弃的和弦交给外面：能改的、只看的、新的一边是空的（删掉的文件）都一样；菜单栏先接到第二个键时由 ChordKey 接。
func TestChangeKeys(t *testing.T) {
	before, after := hunkLines(40, 5, 20)
	want := []editor.Command{text.StageChange, text.UnstageChange, text.DiscardChange, text.StageChange}
	for name, c := range map[string]struct {
		new  string
		edit bool
	}{"能改": {strings.Join(after, "\n"), true}, "只看": {strings.Join(after, "\n"), false}, "删掉的": {"", false}} {
		var got []editor.Command
		b := text.NewBuffer(c.new)
		st := Style{Fallback: func(c editor.Command) bool { got = append(got, c); return true }}
		if c.edit {
			st.Buf = b
		}
		d := NewDiff()
		d.SetBuffers(text.NewBuffer(strings.Join(before, "\n")), b, nil)
		tt := mounted(d, hunkStyle(st), 700, 300)
		tt.Frame()
		tt.ClickAt(wui.Point{X: 300, Y: 50})
		for _, k := range []text.Binding{{Mods: wui.Alt | wui.Cmd, Key: wui.KeyS}, {Mods: wui.Cmd, Key: wui.KeyN}, {Mods: wui.Cmd, Key: wui.KeyR}} {
			tt.Key(wui.Cmd, wui.KeyK)
			if d.Chord().Key != wui.KeyK {
				t.Fatalf("%s：⌘K 以后没在等", name)
			}
			tt.Key(k.Mods, k.Key)
		}
		tt.Key(wui.Cmd, wui.KeyK)
		if !d.ChordKey(text.Binding{Mods: wui.Alt | wui.Cmd, Key: wui.KeyS}) || d.ChordKey(text.Binding{Mods: wui.Cmd, Key: wui.KeyN}) {
			t.Errorf("%s：ChordKey 应当只接紧跟着 ⌘K 的那一下", name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s：交出来的是 %v", name, got)
		}
		if got := b.String(); got != c.new {
			t.Errorf("%s：文字变了 %q", name, got)
		}
	}
}

// ⌘F8 / ⇧⌘F8 在 Diff 里交给外面（走到头要换文件），有没有光标都一样。
func TestHunkKeysFallback(t *testing.T) {
	before, after := hunkLines(40, 5, 20)
	keys := []text.Binding{{Mods: wui.Cmd, Key: wui.KeyF8, Command: editor.NextHunk}, {Mods: wui.Cmd | wui.Shift, Key: wui.KeyF8, Command: editor.PreviousHunk}}
	for _, edit := range []bool{false, true} {
		var got []editor.Command
		st := Style{Bindings: keys, Fallback: func(c editor.Command) bool { got = append(got, c); return true }}
		b := text.NewBuffer(strings.Join(after, "\n"))
		if edit {
			st.Buf = b
		}
		d := NewDiff()
		d.SetBuffers(text.NewBuffer(strings.Join(before, "\n")), b, nil)
		tt := mounted(d, hunkStyle(st), 700, 300)
		tt.Frame()
		tt.ClickAt(charAt(t, d, 4, 2))
		if _, _, ok := d.Caret(); ok != edit {
			t.Fatalf("edit=%v 有光标 = %v", edit, ok)
		}
		tt.Key(wui.Cmd, wui.KeyF8)
		tt.Key(wui.Cmd|wui.Shift, wui.KeyF8)
		if want := []editor.Command{editor.NextHunk, editor.PreviousHunk}; !slices.Equal(got, want) {
			t.Errorf("edit=%v 交出来的是 %v", edit, got)
		}
	}
}
