package ged

import (
	"fmt"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 一边是空的（新文件、删掉的文件）：有字的那边一行一行全是改动，另一边的那行空的、末尾换行后面的那行空的都不画，
// 里面、开头的空行不当成没改的；只有一列行号，整个是一处改动。
func TestLayoutOne(t *testing.T) {
	for _, src := range []string{"a\nb\n", "a\nb", "\na\n", "a\n\nb", "\n\n", "a"} {
		lines := textenc.SplitLines(src)
		shown := len(lines)
		if strings.HasSuffix(src, "\n") {
			shown--
		}
		for side, kind := range []RowKind{Deleted, Added} {
			d := NewDiff()
			two := [2]string{}
			two[side] = src
			d.SetBuffers(text.NewBuffer(two[0]), text.NewBuffer(two[1]), nil)
			d.SetLayout(LayoutOne)
			for i := range d.nrows() {
				if r := d.row(i); r.Kind != kind || lineOf(r, side) != i || d.nav.at(i) != 0 {
					t.Errorf("%q 第 %d 行是 %+v，算第 %d 处改动", src, i, r, d.nav.at(i))
				}
			}
			if d.nrows() != shown || len(d.Hunks()) != 1 {
				t.Errorf("%q：画了 %d 行、%d 处改动，应为 %d 行、一处", src, d.nrows(), len(d.Hunks()), shown)
			}
			one := d.geom(&d.style, 800, 400, 1)
			d.SetLayout(LayoutUnified)
			if two := d.geom(&d.style, 800, 400, 1); one.textX >= two.textX || one.numR != one.numR2 {
				t.Errorf("一列行号：字从 %v 起，两列时从 %v 起", one.textX, two.textX)
			}
		}
	}

	// 两边都空：就那一行
	d := NewDiff()
	d.SetLayout(LayoutOne)
	d.SetBuffers(text.NewBuffer(""), text.NewBuffer(""), nil)
	if d.nrows() != 1 || len(d.Hunks()) != 0 {
		t.Errorf("两边都空：%d 行、%d 处改动", d.nrows(), len(d.Hunks()))
	}
}

// 就地编辑新文件：光标走到末尾，没画的那行空的就露出来，在那接着写；全删光、打头一个字时还是这个样子。
func TestLayoutOneTail(t *testing.T) {
	b := text.NewBuffer("a\nb\n")
	d := NewDiff()
	d.SetLayout(LayoutOne)
	d.SetBuffers(text.NewBuffer(""), b, nil)
	tt := mounted(d, hunkStyle(Style{Buf: b}), 700, 300)
	tt.Frame()
	if d.nrows() != 2 {
		t.Fatalf("刚打开画了 %d 行", d.nrows())
	}
	tt.ClickAt(wui.Point{X: 200, Y: d.lh / 2})
	tt.Key(wui.Cmd, wui.KeyDown)
	tt.Frame()
	if d.nrows() != 3 || d.sel.b.line != 2 {
		t.Fatalf("光标到了末尾：画了 %d 行，光标在第 %d 行", d.nrows(), d.sel.b.line)
	}
	tt.Type("c")
	tt.Frame()
	if b.String() != "a\nb\nc" || d.nrows() != 3 || d.row(2).Kind != Added {
		t.Errorf("在末尾接着写：%q，%d 行，最后一行 %+v", b.String(), d.nrows(), d.row(d.nrows()-1))
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	tt.Type("x")
	tt.Frame()
	if b.String() != "x" || d.nrows() != 1 || !d.one {
		t.Errorf("全删光再写：%q，%d 行", b.String(), d.nrows())
	}
}

// 折叠条：字在整行正中，指针在上面时写点了会怎样；箭头只在左边的行号旁，右边那栏的行号旁点了是整段展开。
func TestFoldBar(t *testing.T) {
	for _, unified := range []bool{false, true} {
		var hint string
		open := func() (*Diff, *tester) {
			before, after := hunkLines(120, 60)
			d := NewDiff()
			d.SetLayout(layoutOf(unified))
			d.setLines(before, after, nil)
			tt := mounted(d, hunkStyle(Style{FoldHint: func(n, dir int) string {
				hint = fmt.Sprint(n, " ", dir)
				return hint
			}}), 900, 300)
			tt.Frame()
			return d, tt
		}
		d, tt := open()
		if r := d.row(0); r.Kind != Fold || r.N != 57 {
			t.Fatalf("第一行是 %+v", r)
		}
		g, y := d.geomNow(&d.style), d.lh/2
		arrow := d.foldArrows(0, g)[0]
		at := g.paneX[0] + arrow.x + arrow.w/2
		if hint != "" {
			t.Errorf("指针不在上面时就写了 %q", hint)
		}
		tt.MoveTo(wui.Point{X: 450, Y: y})
		tt.Frame()
		if hint != "57 0" {
			t.Errorf("指针在条上：%q", hint)
		}
		tt.MoveTo(wui.Point{X: at, Y: y})
		tt.Frame()
		if hint != "20 1" {
			t.Errorf("指针在箭头上：%q", hint)
		}
		tt.ClickAt(wui.Point{X: at, Y: y})
		if r := d.row(0); r.N != 37 {
			t.Errorf("点箭头露 20 行：%+v", r)
		}
		if !unified {
			d, tt = open()
			tt.ClickAt(wui.Point{X: g.paneW[0], Y: y}) // 字正好在两栏中间那道线上：点的是折叠条，不是拖线
			if d.row(0).Kind == Fold || d.split.drag {
				t.Errorf("点折叠条正中：%+v，拖着线 %v", d.row(0), d.split.drag)
			}
			d, tt = open()
			tt.ClickAt(wui.Point{X: g.paneX[1] + arrow.x + arrow.w/2, Y: y})
			if d.row(0).Kind == Fold && d.row(0).N == 37 {
				t.Error("右边那栏没有箭头，点了应整段展开")
			}
		}
	}
}
