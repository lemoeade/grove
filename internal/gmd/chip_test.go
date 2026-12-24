package gmd

import (
	"image"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// 行内代码的底左右比字多出来的一样宽，不管挨着什么字：全角标点和西文之间 Core Text 会收紧，字往标点那边挪了，底还在原处。
func TestCodeChipEven(t *testing.T) {
	th := markdown.DefaultTheme(wui.LightTheme())
	th.CodeFont = "Menlo"
	th.Code = style.RGB(0, 0, 0)
	th.CodeBackground = style.RGB(255, 224, 0)
	pads := func(src string) (left, right int) {
		tt := show(t, src, &Options{Theme: th}, 400, 60, false)
		tt.SetScale(4)
		tt.Frame()
		left, right = chipPads(tt.Image())
		if left == 0 {
			t.Fatalf("%q：没有画出行内代码的底", src)
		}
		return left, right
	}
	wantL, wantR := pads("前面的`HIH`后面")
	if wantL < 4 || max(wantL-wantR, wantR-wantL) > 2 {
		t.Fatalf("挨着汉字时底左边多出 %d、右边 %d", wantL, wantR)
	}
	for _, src := range []string{"前面。`HIH`后面", "前面，`HIH`后面", "前面（`HIH`）", "前面的`HIH`。后面", "前面、`HIH`、`D`", "**粗的。**`HIH`后面",
		"[链接。](x)`HIH`后面", "前面。<code>HIH</code>后面", "前面。\n`HIH`后面"} {
		if l, r := pads(src); max(l-wantL, wantL-l) > 1 || max(r-wantR, wantR-r) > 1 {
			t.Errorf("%q：底左边多出 %d、右边 %d，应为 %d、%d", src, l, r, wantL, wantR)
		}
	}
}

// chipPads 是第一块黄底（TestCodeChipEven 的行内代码）左右比里面的字各多出多少像素。
func chipPads(img *image.RGBA) (left, right int) {
	b := img.Bounds()
	yellow := func(x, y int) bool { c := img.RGBAAt(x, y); return c.R > 240 && c.G > 200 && c.B < 90 }
	x0, y0 := b.Max.X, b.Max.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < x0; x++ {
			if yellow(x, y) {
				x0, y0 = x, y
			}
		}
	}
	y1 := y0
	for y1 < b.Max.Y && yellow(x0, y1) { // 最左一列，圆角以内
		y1++
	}
	// 一列里有黄的就还在底里，全黄的是字以外的；没找到底时 x1 就是 x0，两个都是 0
	in, full := func(x int) bool {
		for y := y0; y < y1; y++ {
			if yellow(x, y) {
				return true
			}
		}
		return false
	}, func(x int) bool {
		for y := y0; y < y1; y++ {
			if !yellow(x, y) {
				return false
			}
		}
		return true
	}
	x1 := x0
	for x1 < b.Max.X && in(x1) {
		x1++
	}
	for x0+left < x1 && full(x0+left) {
		left++
	}
	for x1-1-right > x0 && full(x1-1-right) {
		right++
	}
	return left, right
}
