package ged

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// 往左 / 右一个词、名字里的一段、删到那里：每个键从哪到哪。写法见 cursorsState。
func TestWordKeys(t *testing.T) {
	for _, c := range []struct {
		name     string
		cmd      editor.Command
		in, want string
	}{
		{"连着的标点是一步", editor.MoveWordRight, "foo(a|});", "foo(a});|"},
		{"往左也是一步", editor.MoveWordLeft, "x := []int{}|", "x := []int|{}"},
		{":= 是一步", editor.MoveWordRight, "x| := 1", "x :=| 1"},
		{"整个名字", editor.MoveWordRight, "|getUserName_byId()", "getUserName_byId|()"},
		{"中文按词", editor.MoveWordRight, "把|购物车里的价钱", "把购物车|里的价钱"},
		{"中文往左按词", editor.MoveWordLeft, "把购物车|里的价钱", "把|购物车里的价钱"},
		{"中文按词删", editor.DeleteWordLeft, "把购物车|里的价钱", "把|里的价钱"},
		{"一段往右", editor.MoveSubwordRight, "get|UserName_byId", "getUser|Name_byId"},
		{"下划线跟着后面", editor.MoveSubwordRight, "getUserName|_byId", "getUserName_by|Id"},
		{"一段往左", editor.MoveSubwordLeft, "getUserName_by|Id", "getUserName|_byId"},
		{"缩写后面的词", editor.MoveSubwordRight, "|HTTPServer", "HTTP|Server"},
		{"一段一段选", editor.SelectSubwordRight, "get|UserName", "get^User|Name"},
		{"往左删一段", editor.DeleteSubwordLeft, "getUserName|()", "getUser|()"},
		{"往右删一段", editor.DeleteSubwordRight, "get|UserName()", "get|Name()"},
		{"几个光标各删一段", editor.DeleteSubwordLeft, "fooBar|\nbazQux|", "foo|\nbaz|"},
	} {
		d, s := cursorsState(t, c.in)
		d.exec(c.cmd, d.sel.b, geom{h: 400, lh: 20}, s)
		if got := cursorsText(d); got != c.want {
			t.Errorf("%s：得到 %q，要 %q", c.name, got, c.want)
		}
	}
}

// 扩大选区不把连着的标点当一个词：在 “)}” 中间先选到里面那对括号，不是先选 “)}”。
func TestLargerSkipsPunct(t *testing.T) {
	d, s := cursorsState(t, "{f(a, (b)|)}")
	d.exec(editor.SelectLarger, d.sel.b, geom{h: 400, lh: 20}, s)
	if got := cursorsText(d); strings.Contains(got, ")^)") || strings.Contains(got, "^)") {
		t.Errorf("得到 %q", got)
	}
}

// wrapped 是一个开着自动换行、能改字的编辑器，字是 src。
func wrapped(t *testing.T, src string, w, h float32) (*tester, *Diff, *Style) {
	t.Helper()
	d := NewEditor()
	st := &Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Wrap: true, Buf: text.NewBuffer(src)}
	d.SetBuffer(st.Buf, nil)
	tt := mounted(d, func() Style { return *st }, w, h)
	tt.Frame()
	return tt, d, st
}

// 软换行：⌘→ 先到折出来的这一行的尾，再按到整行的尾；⌘← 反过来。折行处的光标画在哪一行跟着走的方向。
func TestWrapLineEnds(t *testing.T) {
	src := strings.TrimSpace(strings.Repeat("word ", 60))
	tt, d, st := wrapped(t, src+"\nnext", 400, 300)
	l := d.cache.line(1, 0, st)
	if l.n < 3 {
		t.Fatalf("只折了 %d 行", l.n)
	}
	row := func() int { return l.rowOf(d.sel.b.off, d.sel.tail) }
	press := func(cmd editor.Command) { d.exec(cmd, d.sel.b, d.geomNow(st), st); tt.Frame() }
	d.moveTo(pos{0, 7}, false)

	press(editor.MoveLineEnd)
	_, end, tail := l.rowSpan(0)
	if d.sel.b.off != end || !tail || row() != 0 {
		t.Fatalf("⌘→ 到了 %d（第 %d 行），该是第 0 行的尾 %d", d.sel.b.off, row(), end)
	}
	press(editor.MoveLineEnd)
	if d.sel.b.off != len(src) {
		t.Errorf("再按 ⌘→ 到了 %d，该是整行的尾 %d", d.sel.b.off, len(src))
	}
	last, _, _ := l.rowSpan(l.n - 1)
	press(editor.MoveLineStart)
	if d.sel.b.off != last || row() != l.n-1 {
		t.Errorf("⌘← 到了 %d（第 %d 行），该是最后一行的头 %d", d.sel.b.off, row(), last)
	}
	press(editor.MoveLineStart)
	if d.sel.b.off != 0 {
		t.Errorf("再按 ⌘← 到了 %d，该是 0", d.sel.b.off)
	}

	// 从第 0 行的尾选：⇧⌘→ 同样两步；打一个字，光标不再留在上一行的尾
	press(editor.SelectLineEnd)
	if d.sel.a.off != 0 || d.sel.b.off != end || row() != 0 {
		t.Errorf("⇧⌘→ 选了 %v", d.sel)
	}
	press(editor.MoveRight)
	if d.sel.tail {
		t.Error("光标挪了，还记着在行尾")
	}
}

// 软换行：从一行的尾往下、往上，一次走一行，不跳过中间的；点在行尾右边的空白里，光标在点的那一行。
func TestWrapRowsUpDown(t *testing.T) {
	src := strings.TrimSpace(strings.Repeat("word ", 90))
	tt, d, st := wrapped(t, src, 400, 400)
	l := d.cache.line(1, 0, st)
	row := func() int { return l.rowOf(d.sel.b.off, d.sel.tail) }
	press := func(cmd editor.Command) { d.exec(cmd, d.sel.b, d.geomNow(st), st); tt.Frame() }
	press(editor.MoveLineEnd)
	for k := 1; k < l.n-1; k++ {
		if press(editor.MoveDown); row() != k {
			t.Fatalf("第 %d 次 ↓ 到了第 %d 行", k, row())
		}
	}
	for k := l.n - 3; k >= 0; k-- {
		if press(editor.MoveUp); row() != k {
			t.Fatalf("↑ 到了第 %d 行，该是第 %d 行", row(), k)
		}
	}

	g := d.geomNow(st)
	tt.ClickAt(wui.Point{X: d.Bounds().X + g.w - g.right - 1, Y: d.Bounds().Y + 1.5*g.lh - d.ScrollY})
	tt.Frame()
	if row() != 1 {
		t.Errorf("点在第 1 行右边，光标到了第 %d 行（%v）", row(), d.sel)
	}
}

// 软换行：翻一页走的是看得见的一屏，不是一屏那么多个长行；翻回来还在原处。没有折行时照样是一屏。
func TestPageByRows(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("word ", 60))
	tt, d, st := wrapped(t, strings.TrimSuffix(strings.Repeat(long+"\n", 40), "\n"), 400, 400)
	g := d.geomNow(st)
	page := int((g.h - 2*g.lh) / g.lh)
	at := func() int {
		return d.wrap.top(d.sel.b.line) + d.cache.line(1, d.sel.b.line, st).rowOf(d.sel.b.off, d.sel.tail)
	}
	d.moveTo(pos{0, 3}, false)
	for i := 1; i <= 3; i++ {
		d.exec(editor.MovePageDown, d.sel.b, g, st)
		tt.Frame()
		if at() != i*page {
			t.Fatalf("翻 %d 页到了第 %d 个屏幕行，该是 %d", i, at(), i*page)
		}
	}
	for range 3 {
		d.exec(editor.MovePageUp, d.sel.b, g, st)
		tt.Frame()
	}
	if d.sel.b != (pos{0, 3}) {
		t.Errorf("翻回来在 %v", d.sel.b)
	}
	for range 40 {
		d.exec(editor.MovePageDown, d.sel.b, g, st)
	}
	if want := (pos{39, len(long)}); d.sel.b != want {
		t.Errorf("翻到底在 %v，该是 %v", d.sel.b, want)
	}
}
