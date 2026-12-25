package ged

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
)

// 拖选中的字：同一个文件里挪过去，按着 ⌥ 是复制一份，放下的字选中，一步撤销；放在自己里面不动。
func TestDragSelection(t *testing.T) {
	const src = "one two three\nfour\nfive\n"
	for _, c := range []struct {
		name     string
		a, b     pos // 选中的
		to       pos
		mods     wui.Modifiers
		want     string
		selected string
	}{
		{"往后挪", pos{0, 4}, pos{0, 8}, pos{0, 13}, 0, "one threetwo \nfour\nfive\n", "two "},
		{"往前挪", pos{0, 4}, pos{0, 8}, pos{0, 0}, 0, "two one three\nfour\nfive\n", "two "},
		{"挪到下面的行", pos{0, 4}, pos{0, 8}, pos{1, 2}, 0, "one three\nfotwo ur\nfive\n", "two "},
		{"整行挪到下面", pos{0, 0}, pos{1, 0}, pos{2, 0}, 0, "four\none two three\nfive\n", "one two three\n"},
		{"整行挪到上面", pos{1, 0}, pos{2, 0}, pos{0, 0}, 0, "four\none two three\nfive\n", "four\n"},
		{"⌥ 复制", pos{0, 4}, pos{0, 8}, pos{1, 0}, wui.Alt, "one two three\ntwo four\nfive\n", "two "},
		{"⌥ 放在自己边上", pos{0, 4}, pos{0, 8}, pos{0, 8}, wui.Alt, "one two two three\nfour\nfive\n", "two "},
		{"放在自己里面", pos{0, 4}, pos{0, 8}, pos{0, 6}, 0, src, "two "},
		{"放在自己边上", pos{0, 4}, pos{0, 8}, pos{0, 8}, 0, src, "two "},
	} {
		t.Run(c.name, func(t *testing.T) {
			tt, d, b := editable(t, src)
			tt.ClickAt(charAt(t, d, 2, 0))
			d.sel = selection{side: 1, a: c.a, b: c.b}
			d.Refresh()
			tt.Frame()
			from := charAt(t, d, c.a.line, c.a.off)
			tt.Press(from, 0)
			if d.Selected() != c.selected {
				t.Fatalf("按下就没选中了：%q", d.Selected())
			}
			tt.MoveTo(wui.Point{X: from.X + 2, Y: from.Y})
			if d.carry.on {
				t.Error("手抖一下就算拖开了")
			}
			to := charAt(t, d, c.to.line, c.to.off)
			tt.HoldModifiers(c.mods)
			tt.MoveTo(wui.Point{X: to.X - 9, Y: to.Y})
			tt.MoveTo(to)
			if land := c.want != src; d.land.on != land || land && d.land.p != c.to {
				t.Errorf("要放在 %+v，应为 %+v", d.land, c.to)
			}
			if b.String() != src {
				t.Fatalf("还没松手就改了：%q", b.String())
			}
			tt.Release(to)
			tt.HoldModifiers(0)
			if b.String() != c.want || d.Selected() != c.selected || d.land.on || d.carry.armed {
				t.Fatalf("得到 %q，选着 %q，应为 %q", b.String(), d.Selected(), c.want)
			}
			if c.want == src {
				return
			}
			tt.Command("undo")
			if b.String() != src {
				t.Errorf("撤一步：%q", b.String())
			}
		})
	}
}

// 按在选中的字上没拖开就松手是点一下；Esc、按着的元素没了就不放；几处选中的、行尾右边的空白照旧重新选。
func TestDragSelectionNot(t *testing.T) {
	const src = "one two three\nfour\nfive\n"
	tt, d, b := editable(t, src)
	pick := func(a, z pos) {
		d.collapse()
		d.sel = selection{side: 1, a: a, b: z}
		d.Refresh()
		tt.Frame()
	}
	tt.ClickAt(charAt(t, d, 2, 0))
	pick(pos{0, 4}, pos{0, 8})
	tt.ClickAt(charAt(t, d, 0, 6))
	if got := d.sel; got != (selection{side: 1, a: pos{0, 6}, b: pos{0, 6}}) {
		t.Errorf("点在选中的字上：%+v", got)
	}

	pick(pos{0, 4}, pos{0, 8})
	tt.Press(charAt(t, d, 0, 5), 0)
	tt.MoveTo(charAt(t, d, 1, 2))
	if !d.land.on || d.m.shape.Peek() != style.CursorDefault {
		t.Fatalf("没拖起来：%+v", d.land)
	}
	tt.Key(0, wui.KeyEscape)
	if d.land.on || d.carry.armed || d.Selected() != "two " || d.m.shape.Peek() != 0 {
		t.Errorf("Esc 以后：%+v，选着 %q", d.land, d.Selected())
	}
	tt.Release(charAt(t, d, 1, 2))
	if b.String() != src {
		t.Errorf("Esc 以后松手还是放了：%q", b.String())
	}

	pick(pos{0, 4}, pos{1, 2})
	end := charAt(t, d, 0, 12)
	tt.Press(wui.Point{X: end.X + 120, Y: end.Y}, 0)
	if d.carry.armed || !d.sel.empty() {
		t.Errorf("按在行尾右边：%+v", d.sel)
	}
	tt.Release(wui.Point{X: end.X + 120, Y: end.Y})

	d.SetSelections([]Range{{0, 0, 0, 3}, {1, 0, 1, 4}}, false)
	d.Refresh()
	tt.Frame()
	tt.Press(charAt(t, d, 0, 1), 0)
	if d.carry.armed {
		t.Error("几处选中的也拖起来了")
	}
	tt.Release(charAt(t, d, 0, 1))
}

// 拖到旁边另一个编辑器里是复制，那边选中放下的字、拿到键盘；只读的那边放不下，从只读的拖出来可以。
func TestDragSelectionAcross(t *testing.T) {
	bs := [2]*text.Buffer{text.NewBuffer("left side\n"), text.NewBuffer("right\n")}
	ds := [2]*Diff{NewEditor(), NewEditor()}
	th := DefaultTheme(wui.LightTheme())
	var ro [2]bool
	changed := [2]int{}
	tt := &tester{d: ds[0], Tester: wui.NewTester(func() {
		wui.Row().Style(style.Width(800), style.Height(300)).Children(func() {
			for i, d := range ds {
				wui.Column().Style(style.Width(400), style.Height(300)).Children(func() {
					View(d, func() Style {
						d.SetBuffer(bs[i], nil)
						return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: bs[i], ReadOnly: ro[i],
							Others: func() []*Diff { return ds[:] }, Changed: func() { changed[i]++ }}
					})
				})
			}
		})
	}, 800, 300)}
	tt.Frame()
	drag := func(i int, from, to wui.Point) {
		t.Helper()
		ds[i].sel = selection{side: 1, a: pos{0, 0}, b: pos{0, 4}}
		ds[i].Refresh()
		tt.Frame()
		tt.Press(from, 0)
		tt.MoveTo(to)
		tt.Release(to)
		tt.Frame()
	}
	tt.ClickAt(charAt(t, ds[0], 0, 6))
	changed[1] = 0
	drag(0, charAt(t, ds[0], 0, 1), charAt(t, ds[1], 0, 2))
	if bs[0].String() != "left side\n" || bs[1].String() != "rileftght\n" || ds[1].Selected() != "left" {
		t.Errorf("拖过去：%q、%q，那边选着 %q", bs[0].String(), bs[1].String(), ds[1].Selected())
	}
	if !ds[1].focused || changed[1] == 0 || ds[1].land.on {
		t.Errorf("那边有键盘 %v，说了 %d 次变了，还画着 %v", ds[1].focused, changed[1], ds[1].land.on)
	}

	ro[1] = true
	ds[1].Refresh()
	tt.Frame()
	drag(0, charAt(t, ds[0], 0, 1), charAt(t, ds[1], 0, 2))
	if bs[1].String() != "rileftght\n" || bs[0].String() != "left side\n" {
		t.Errorf("放进只读的：%q、%q", bs[0].String(), bs[1].String())
	}
	drag(1, charAt(t, ds[1], 0, 1), charAt(t, ds[0], 0, 5))
	if bs[1].String() != "rileftght\n" || bs[0].String() != "left rileside\n" {
		t.Errorf("从只读的拖出来：%q、%q", bs[0].String(), bs[1].String())
	}
}

// 拖到视图外面按着不动，一直往那边滚；松在外面放在露着的最边上那行。
func TestDragSelectionScrolls(t *testing.T) {
	src := "pick me\n" + strings.Repeat("line\n", 300)
	tt, d, b := editable(t, src)
	tt.ClickAt(charAt(t, d, 2, 0))
	d.sel = selection{side: 1, a: pos{0, 0}, b: pos{0, 4}}
	d.Refresh()
	tt.Frame()
	x := charAt(t, d, 0, 1).X
	tt.Press(charAt(t, d, 0, 1), 0)
	below := wui.Point{X: x, Y: d.Bounds().Y + d.Bounds().H + 40}
	tt.MoveTo(below)
	for range 40 {
		tt.Tester.Advance(16e6)
	}
	if d.ScrollY < 10*d.lh || !d.land.on || d.land.p.line < 20 {
		t.Fatalf("滚到 %v，要放在 %+v", d.ScrollY, d.land)
	}
	at := d.land.p.line
	tt.Release(below)
	if got := strings.Split(b.String(), "\n"); got[0] != " me" || !strings.Contains(got[at], "pick") {
		t.Errorf("放在第 %d 行：%q", at, got[at])
	}
	if d.m.moving.Running() && d.out {
		t.Error("松手了还在滚")
	}
}

// 别的应用拖来的字放在松手的地方。
func TestDropText(t *testing.T) {
	tt, d, b := editable(t, "one\ntwo\n")
	tt.ClickAt(charAt(t, d, 0, 0))
	if !d.DropText(charAt(t, d, 1, 1), "A\r\nB") || b.String() != "one\ntA\nBwo\n" || d.Selected() != "A\nB" {
		t.Errorf("放下以后 %q，选着 %q", b.String(), d.Selected())
	}
	if d.DropText(wui.Point{X: -5, Y: 10}, "x") {
		t.Error("外面也放下了")
	}
}
