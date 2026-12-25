package ged

import (
	"fmt"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 双击按在一个词的后半个字上，选的是那个词，不是它后面的标点；拖到标点、别的词上也按指针下的那个字算。
func TestDoubleClickTakesCharUnderPointer(t *testing.T) {
	tt, d, _ := editable(t, "foo.bar(x)\n")
	half := charAt(t, d, 0, 1).X - charAt(t, d, 0, 0).X
	right := func(off int) wui.Point { // 第 off 个字的右半边
		p := charAt(t, d, 0, off)
		p.X += half*0.8 - 1
		return p
	}
	tt.PressButton(right(2), 0, 2)
	if got := d.Selected(); got != "foo" {
		t.Errorf("双击在 foo 的第二个 o 的右半边：选了 %q", got)
	}
	tt.MoveTo(right(3))
	if got := d.Selected(); got != "foo." {
		t.Errorf("拖到点的右半边：选了 %q", got)
	}
	tt.MoveTo(charAt(t, d, 0, 5))
	if got := d.Selected(); got != "foo.bar" {
		t.Errorf("拖到 bar 里：选了 %q", got)
	}
	tt.ReleaseButton(charAt(t, d, 0, 5), 0)
}

// 拖选按在外面不动：一直往那边滚，选到的跟着，离得越远滚得越快；回到里面、松开、滚到头就停（不再要帧）。
func TestDragOutsideKeepsScrolling(t *testing.T) {
	var src strings.Builder
	for i := range 400 {
		fmt.Fprintf(&src, "line %d\n", i)
	}
	tt, d, _ := editable(t, src.String())
	run := func(dt time.Duration) float32 { // 按着不动过了 dt，滚了多远
		was := d.ScrollY
		for ; dt > 0; dt -= 16 * time.Millisecond {
			tt.Tester.Advance(16 * time.Millisecond)
		}
		return d.ScrollY - was
	}
	top := func() float32 { return d.Bounds().Y }
	bottom := func() float32 { return d.Bounds().Y + d.Bounds().H }
	x := charAt(t, d, 0, 3).X

	tt.Press(charAt(t, d, 2, 3), 0)
	tt.MoveTo(wui.Point{X: x, Y: bottom() + 5})
	near := run(480 * time.Millisecond)
	if near < d.lh {
		t.Fatalf("按在下面 5 个点的地方不动：480 毫秒滚了 %v", near)
	}
	last := d.vp.rowAt(d.h-1, d.geomNow(&d.style))
	if b := d.sel.b.line; d.sel.a != (pos{2, 3}) || b < last-1 {
		t.Errorf("滚着的时候选的是 %+v，应从 2:3 选到露着的最后一行（第 %d 行）", d.sel, last)
	}
	tt.MoveTo(wui.Point{X: x, Y: bottom() + 100})
	if far := run(480 * time.Millisecond); far < 2*near {
		t.Errorf("按得远：480 毫秒滚了 %v，近的时候是 %v", far, near)
	}
	tt.MoveTo(wui.Point{X: x, Y: bottom() - 50})
	if n := run(200 * time.Millisecond); n != 0 {
		t.Errorf("回到里面还在滚：%v", n)
	}
	tt.MoveTo(wui.Point{X: x, Y: top() - 300})
	run(3 * time.Second)
	if d.ScrollY != 0 || d.sel.b.line != 0 || d.sel.a != (pos{2, 3}) {
		t.Errorf("按在上面：滚到 %v，选的是 %+v，应滚到头、选到第 0 行", d.ScrollY, d.sel)
	}
	if d.out || d.m.moving.Running() {
		t.Error("滚到头了还在要帧")
	}
	tt.MoveTo(wui.Point{X: x, Y: bottom() + 50})
	run(50 * time.Millisecond)
	tt.Release(wui.Point{X: x, Y: bottom() + 50})
	if n := run(200 * time.Millisecond); n != 0 || d.m.moving.Running() {
		t.Errorf("松开了还在滚：%v", n)
	}
}

// 拖在行号上选行，按在外面不动也一直滚。
func TestPickLinesOutsideKeepsScrolling(t *testing.T) {
	d := NewDiff()
	var before, after []string
	for i := range 200 {
		before, after = append(before, fmt.Sprint("a ", i)), append(after, fmt.Sprint("b ", i))
	}
	d.setLines(before, after, nil)
	th := DefaultTheme(wui.LightTheme())
	var picked [2]int
	tt := mounted(d, func() Style {
		return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13},
			Lines:    func() (int, int, int, bool) { return 1, picked[0], picked[1], true },
			SetLines: func(_, a, b int, _ bool) { picked = [2]int{a, b} }}
	}, 700, 300)
	tt.Frame()
	x := d.LineX(1) - 10
	tt.Press(wui.Point{X: x, Y: d.Bounds().Y + d.lh/2}, 0)
	if !d.picking {
		t.Fatal("按在行号上没开始选行")
	}
	tt.MoveTo(wui.Point{X: x, Y: d.Bounds().Y + d.Bounds().H + 40})
	for range 60 {
		tt.Tester.Advance(16 * time.Millisecond)
	}
	if d.ScrollY < 5*d.lh || picked[0] != 0 || picked[1] < 20 {
		t.Errorf("按在外面一秒：滚到 %v，选了第 %d 到 %d 行", d.ScrollY, picked[0], picked[1])
	}
	tt.Release(wui.Point{X: x, Y: d.Bounds().Y + d.Bounds().H + 40})
}

// ⌥ 点已经有的光标去掉它，最后一个去不掉；⌥ 双击多选一个词，别的光标都在；⌥ 拖着盖住了别的光标，松开后并成一个。
func TestAltClickCarets(t *testing.T) {
	tt, d, _ := editable(t, "foo bar baz\nqux\n")
	alt := func(line, off, clicks int) {
		p := charAt(t, d, line, off)
		p.X-- // 正好在缝上
		tt.HoldModifiers(wui.Alt)
		for n := 1; n <= clicks; n++ {
			tt.PressButton(p, 0, n)
			tt.ReleaseButton(p, 0)
		}
		tt.HoldModifiers(0)
	}
	check := func(what, want string) {
		t.Helper()
		if got := cursorsText(d); got != want {
			t.Errorf("%s：%q，应为 %q", what, got, want)
		}
	}
	tt.ClickAt(charAt(t, d, 0, 1))
	alt(0, 5, 1)
	alt(1, 2, 1)
	check("⌥ 点了两处", "f|oo b|ar baz\nqu|x\n")
	alt(0, 5, 1)
	check("⌥ 点已有的那个", "f|oo bar baz\nqu|x\n")
	tt.MoveTo(charAt(t, d, 0, 9)) // 没按着
	check("去掉以后指针一动", "f|oo bar baz\nqu|x\n")
	alt(1, 2, 1)
	alt(0, 1, 1)
	check("最后一个去不掉", "f|oo bar baz\nqux\n")
	alt(0, 9, 2)
	check("⌥ 双击", "f|oo bar ^baz|\nqux\n")
	alt(0, 10, 1)
	check("⌥ 点选中的词里", "f|oo bar baz\nqux\n")

	tt.HoldModifiers(wui.Alt)
	p := charAt(t, d, 0, 8)
	tt.Press(p, wui.Alt)
	tt.MoveTo(charAt(t, d, 0, 0))
	tt.Release(charAt(t, d, 0, 0))
	tt.HoldModifiers(0)
	if len(d.extra) != 0 || d.Selected() != "foo bar " {
		t.Errorf("⌥ 拖着盖住别的光标，松开后 %q", cursorsText(d))
	}
}

// ⌥⇧ 拖出方的一块：画出来的每行一段，短得够不到的行跳过，都够不到时每行尾一个光标；主光标是指针那一行的。
func TestBlockDrag(t *testing.T) {
	src := "alpha one\nbeta\n\ngamma three\ndelta four\n"
	tt, d, b := editable(t, src)
	drag := func(from, to wui.Point) {
		tt.HoldModifiers(wui.Alt | wui.Shift)
		tt.Press(from, wui.Alt|wui.Shift)
		tt.MoveTo(to)
		tt.Release(to)
		tt.HoldModifiers(0)
	}
	check := func(what, want string) {
		t.Helper()
		if got := cursorsText(d); got != want {
			t.Errorf("%s：%q，应为 %q", what, got, want)
		}
	}
	drag(charAt(t, d, 0, 6), charAt(t, d, 4, 8))
	check("往右下拖", "alpha ^on|e\nbeta\n\ngamma ^th|ree\ndelta ^fo|ur\n")
	if d.sel.b.line != 4 {
		t.Errorf("主光标在第 %d 行，应在指针那行", d.sel.b.line)
	}
	tt.Type("X")
	if want := "alpha Xe\nbeta\n\ngamma Xree\ndelta Xur\n"; b.String() != want {
		t.Errorf("在方的一块上打字：%q，应为 %q", b.String(), want)
	}
	tt.Key(wui.Cmd, wui.KeyZ)

	drag(charAt(t, d, 4, 3), charAt(t, d, 0, 1))
	check("往左上拖", "a|lp^ha one\nb|et^a\n\ng|am^ma three\nd|el^ta four\n")
	if d.sel.b.line != 0 {
		t.Errorf("主光标在第 %d 行，应在指针那行", d.sel.b.line)
	}
	drag(charAt(t, d, 0, 2), charAt(t, d, 3, 2))
	check("直着往下拖", "al|pha one\nbe|ta\n\nga|mma three\ndelta four\n")

	far := func(line int) wui.Point { p := charAt(t, d, line, 0); p.X += 300; return p }
	drag(far(0), far(3))
	check("在行尾右边直着拖", "alpha one|\nbeta|\n|\ngamma three|\ndelta four\n")

	drag(charAt(t, d, 0, 2), charAt(t, d, 0, 2))
	check("按了没拖", "al|pha one\nbeta\n\ngamma three\ndelta four\n")
}

// 自动换行时方的一块按画出来的行算：折出来的每一行一段。
func TestBlockDragWrapped(t *testing.T) {
	tt, d, s := wrapped(t, strings.Repeat("abcdefgh ", 30)+"\nxy\n", 300, 300)
	if d.cache.line(1, 0, s).n < 4 {
		t.Fatal("没折成几行")
	}
	at := func(row int, col float32) wui.Point {
		return wui.Point{X: d.LineX(1) + col*d.geomNow(s).cw + 1, Y: d.Bounds().Y + (float32(row)+0.5)*d.lh}
	}
	tt.HoldModifiers(wui.Alt | wui.Shift)
	tt.Press(at(0, 1), wui.Alt|wui.Shift)
	tt.MoveTo(at(2, 4))
	tt.Release(at(2, 4))
	tt.HoldModifiers(0)
	all, _ := d.cursors()
	if len(all) != 3 {
		t.Fatalf("三行选出 %d 段：%+v", len(all), all)
	}
	for i, c := range all {
		from, _, _ := d.cache.line(1, 0, s).rowSpan(i)
		if c.a != (pos{0, from + 1}) || c.b != (pos{0, from + 4}) {
			t.Errorf("第 %d 行选的是 %+v，应是 %d 到 %d", i, c, from+1, from+4)
		}
	}
}

// 没选字按 ⌘D 一路只找整个的词；自己选的字照原样找。光标刚好在词尾时选前面那个词，旁边没有词时不选空白。
func TestSelectNextWholeWords(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		name, src string
		cmds      []editor.Command
		want      string
	}{
		{"跳过别的词里的", "i| if int i x.i", []editor.Command{editor.SelectNext, editor.SelectNext, editor.SelectNext}, "^i| if int ^i| x.^i|"},
		{"绕回来", "i if int i|", []editor.Command{editor.SelectNext, editor.SelectNext, editor.SelectNext}, "^i| if int ^i|"},
		{"往前找", "i if int i|", []editor.Command{editor.SelectPrevious, editor.SelectPrevious}, "^i| if int ^i|"},
		{"自己选的照原样", "^i| if int i", []editor.Command{editor.SelectNext}, "^i| ^i|f int i"},
		{"选中所有：没选字", "|i if int i", []editor.Command{editor.SelectAllMatches}, "^i| if int ^i|"},
		{"选中所有：自己选的", "^i| if int i", []editor.Command{editor.SelectAllMatches}, "^i| ^i|f ^i|nt ^i|"},
		{"选中所有：先按过 ⌘D", "|i if int i", []editor.Command{editor.SelectNext, editor.SelectAllMatches}, "^i| if int ^i|"},
		{"词尾挨着标点", "foo|.bar foo", []editor.Command{editor.SelectNext, editor.SelectNext}, "^foo|.bar ^foo|"},
		{"行尾", "foo bar|", []editor.Command{editor.SelectNext}, "foo ^bar|"},
		{"标点上", "a |:= b := c", []editor.Command{editor.SelectNext, editor.SelectNext}, "a ^:=| b ^:=| c"},
		{"空白里", "a   |  b", []editor.Command{editor.SelectNext}, "a   |  b"},
		{"中文夹着的名字", "按i|d查找 id idx", []editor.Command{editor.SelectNext, editor.SelectNext, editor.SelectNext}, "按^id|查找 ^id| idx"},
	} {
		d, s := cursorsState(t, c.src)
		for _, cmd := range c.cmds {
			d.exec(cmd, d.sel.b, g, s)
		}
		if got := cursorsText(d); got != c.want {
			t.Errorf("%s：%q，应为 %q", c.name, got, c.want)
		}
	}
	// 选出来以后点了别处、自己选了一样的字：不算接着的
	d, s := cursorsState(t, "i| if i")
	d.exec(editor.SelectNext, d.sel.b, g, s)
	received{InputEvent{Clicks: 1}, d, geom{}, s}.pressText(1, pos{0, 5}, false)
	d.sel = selection{side: 1, a: pos{0, 0}, b: pos{0, 1}}
	d.exec(editor.SelectNext, d.sel.b, g, s)
	if got := cursorsText(d); got != "^i| ^i|f i" {
		t.Errorf("自己选的照原样：%q", got)
	}
}
