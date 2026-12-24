package ged

import (
	"fmt"
	"testing"

	wui "github.com/egoist/mygo/ui"
)

// 预看一行：看不见的滚过去、露在被盖着的下面，光标和选择不动；收掉时回到原处一分不差，留在那里的话接着放光标也不再滚。
func TestPeek(t *testing.T) {
	lines := make([]string, 400)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i)
	}
	d := plainEd(t, lines)
	th := DefaultTheme(wui.LightTheme())
	tt := mounted(d, func() Style { return Style{Code: th, Font: wui.Font{Size: 13}} }, 600, 600)
	tt.Frame()
	tt.Scroll(wui.Point{X: 300, Y: 200}, 0, -37)
	d.SetSelection(Range{AL: 5, AO: 1, BL: 5, BO: 3}, false)
	tt.Frame()
	from, sel := d.ScrollY, d.Selection()
	peek := func(line int, cover float32) float32 { // 那一行离视图顶上多远
		d.Viewport().Peek(line, cover)
		d.Refresh()
		tt.Frame()
		return float32(line)*d.lh - d.ScrollY
	}
	if peek(10, 0); d.ScrollY != from {
		t.Errorf("看得见的行不该滚：%v → %v", from, d.ScrollY)
	}
	if y := peek(200, 0); y < 0 || y > d.h/2 {
		t.Errorf("第 200 行该在上半边，离顶上 %v（视图高 %v）", y, d.h)
	}
	if y := peek(300, 250); y < 250 || y+d.lh > d.h {
		t.Errorf("顶上盖着 250 时第 300 行该露在下面，离顶上 %v", y)
	}
	if y := peek(300+3, 400); y < 400 || y+d.lh > d.h {
		t.Errorf("看得见但被盖着的也该让出来，离顶上 %v", y)
	}
	if y := peek(100, 590); y < 0 || y+d.lh > d.h {
		t.Errorf("盖得只剩一行都不到时当没盖着，离顶上 %v", y)
	}
	if d.Selection() != sel {
		t.Errorf("预看动了选择：%+v → %+v", sel, d.Selection())
	}
	d.Viewport().PeekEnd(true)
	d.Refresh()
	tt.Frame()
	if d.ScrollY != from {
		t.Errorf("收掉该回到 %v，在 %v", from, d.ScrollY)
	}

	peek(200, 0)
	at := d.ScrollY
	d.Viewport().PeekEnd(false)
	d.SetSelection(Range{AL: 200, BL: 200}, true)
	d.Refresh()
	tt.Frame()
	if d.ScrollY != at {
		t.Errorf("留在预看着的地方，放上光标不该再滚：%v → %v", at, d.ScrollY)
	}
	if y := peek(99999, 0); d.vp.peek.line != 399 || y < 0 {
		t.Errorf("过了头的夹到最后一行，标着第 %d 行", d.vp.peek.line)
	}
}

// 折在里面的行预看露着的那个头，不展开。
func TestPeekFolded(t *testing.T) {
	d := plainEd(t, goSrc)
	th := DefaultTheme(wui.LightTheme())
	tt := mounted(d, func() Style { return Style{Code: th, Font: wui.Font{Size: 13}} }, 600, 400)
	tt.Frame()
	d.fold.toggle(7)
	tt.Frame()
	if len(d.Folded()) != 1 {
		t.Fatalf("没折起来：%v", d.Folded())
	}
	d.Viewport().Peek(9, 0)
	d.Refresh()
	tt.Frame()
	if d.vp.peek.line != 7 || len(d.Folded()) != 1 {
		t.Errorf("该标着第 7 行、还折着：第 %d 行，折着 %v", d.vp.peek.line, d.Folded())
	}
}

// Diff 里跳到看得见的行不滚（命令面板预看过它），看不见的照旧滚到离顶上三行。
func TestGoToLineSeen(t *testing.T) {
	var a, b []string
	for i := range 300 {
		a, b = append(a, fmt.Sprintf("old %d", i)), append(b, fmt.Sprintf("new %d", i))
	}
	d := NewDiff()
	d.SetText(0, func() []string { return a }, nil)
	d.SetText(1, func() []string { return b }, nil)
	th := DefaultTheme(wui.LightTheme())
	tt := mounted(d, func() Style { return Style{Code: th, Font: wui.Font{Size: 13}} }, 600, 400)
	tt.Frame()
	d.Viewport().Peek(200, 0)
	d.Refresh()
	tt.Frame()
	at := d.ScrollY
	if at <= 0 {
		t.Fatal("预看没滚过去")
	}
	d.Viewport().PeekEnd(false)
	d.GoToLine(200)
	d.Refresh()
	tt.Frame()
	if d.ScrollY != at {
		t.Errorf("看得见的不该再滚：%v → %v", at, d.ScrollY)
	}
	d.GoToLine(20)
	d.Refresh()
	tt.Frame()
	if y := 20*d.lh - d.ScrollY; y != Context*d.lh {
		t.Errorf("看不见的滚到离顶上 %v 行，在 %v 行", Context, y/d.lh)
	}
}
