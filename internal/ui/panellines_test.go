package ui

import (
	"image/color"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 两块之间只有一道 1 pt 的线，拖条盖在上面、不另占地方：编辑器分屏、底栏和编辑器、终端分屏都是。底栏两边的线一直到底。
// 终端分屏时当前那一格顶上的线是黑的，键盘不在终端里时是灰的；没分屏时没有。最大化后标题栏底下的线从底栏上面接着画过去。
func TestPanelLines(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	const scale = 2
	tt.SetScale(scale)
	uitest.SetRightBar(a, false)
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { return uitest.Buf(d) != nil })
	first := readyPane(t, a, tt)

	line := color.RGBA{0xE0, 0xE0, 0xE4, 0xFF}
	black, off := color.RGBA{0, 0, 0, 0xFF}, color.RGBA{0xA0, 0xA0, 0xA6, 0xFF}
	find := func(label string) wui.Rect {
		t.Helper()
		b, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q：%q", label, tt.Texts())
		}
		return b
	}
	at := func(x, y float32) color.RGBA { return tt.Image().RGBAAt(int(x*scale), int(y*scale)) }
	// across 数拖条 b 横穿（vertical 时左右，不然上下）时是 c 的有几个像素：1 pt 是 scale 个
	across := func(b wui.Rect, vertical bool, at, reach float32, c color.RGBA) int {
		img, n := tt.Image(), 0
		for i := int(-reach * scale); i < int(reach*scale); i++ {
			x, y := int((b.X+b.W/2)*scale)+i, int((b.Y+at)*scale)
			if !vertical {
				x, y = int((b.X+at)*scale), int((b.Y+b.H/2)*scale)+i
			}
			if img.RGBAAt(x, y) == c {
				n++
			}
		}
		return n
	}
	still := func() { // 指针挪开，拖条不亮
		t.Helper()
		tt.Move(2, 2)
		tt.Frame()
		tt.Frame()
	}

	still()
	bottom := find("调整底栏高度")
	if bottom.H != grabW {
		t.Errorf("底栏的拖条高 %.1f", bottom.H)
	}
	if n := across(bottom, false, bottom.W-60, 8, line); n != scale {
		t.Errorf("底栏和编辑器之间的线是 %d 个像素，应是 %d", n, scale)
	}
	h := uitest.Layout(a).BottomH
	edge := bottom.Y + grabW/2
	left := bottom.X + 0.5 // 底栏和拖条一样宽
	for _, y := range []float32{edge + 10, edge + 20, edge + h - 2} {
		if got := at(left, y); got != line {
			t.Errorf("底栏左边的线在 y=%.0f 是 %v", y, got)
		}
		if got := at(bottom.X+bottom.W-0.5, y); got != line {
			t.Errorf("底栏右边的线在 y=%.0f 是 %v", y, got)
		}
	}
	top := edge + headerHeight // 标题行的下边，线在它里面最后 1 pt
	if got := at(bottom.X+bottom.W/2, top-0.5); got != line {
		t.Errorf("没分屏时标题行底下的线是 %v", got)
	}

	// 左右分：两格之间一道线；新的一格有键盘，它顶上是黑的，左边那格顶上还是灰线
	r, tab, _ := a.Term().ActivePane()
	a.Term().SplitPane(r, tab, first, true)
	readyPane(t, a, tt)
	still()
	div := find("拖动调整分屏大小")
	if div.W != grabW {
		t.Errorf("分屏的拖条宽 %.1f", div.W)
	}
	if n := across(div, true, div.H/2, 8, line); n != scale {
		t.Errorf("两格终端之间的线是 %d 个像素，应是 %d", n, scale)
	}
	mid := div.X + grabW/2
	if l, r := at(mid-40, top-0.5), at(mid+40, top-0.5); l != line || r != black {
		t.Errorf("键盘在右边那格：左 %v 右 %v", l, r)
	}
	tt.ClickAt(mid-40, top+60)
	still()
	if l, r := at(mid-40, top-0.5), at(mid+40, top-0.5); l != black || r != line {
		t.Errorf("点了左边那格：左 %v 右 %v", l, r)
	}
	mustClick(t, tt, "编辑 a.txt")
	still()
	if l, r := at(mid-40, top-0.5), at(mid+40, top-0.5); l != off || r != line {
		t.Errorf("键盘在编辑器里：左 %v 右 %v", l, r)
	}

	// 编辑器分屏：两组之间也是一道
	a.Exec("view.bottom")
	a.Ed().OpenFile(r, "README.md", true) // 一个标签的组分不出去
	a.Exec("view.splitRight")
	still()
	if div = find("拖动调整分屏大小"); div.W != grabW {
		t.Errorf("编辑器分屏的拖条宽 %.1f", div.W)
	}
	if n := across(div, true, div.H-30, 8, line); n != scale {
		t.Errorf("两组编辑器之间的线是 %d 个像素，应是 %d", n, scale)
	}

	// 最大化：标题栏底下的线从底栏上面画过去
	a.Exec("view.bottom")
	a.Exec("view.maximizeBottom")
	still()
	for _, x := range []float32{bottom.X - 20, bottom.X + 20, bottom.X + bottom.W/2, bottom.X + bottom.W - 20} {
		if got := at(x, barHeight+0.5); got != line {
			t.Errorf("最大化后标题栏底下的线在 x=%.0f 是 %v", x, got)
		}
	}
}
