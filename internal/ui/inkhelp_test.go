package ui

import (
	"image"
	"image/color"
	"slices"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/uitest"
)

// inkRun 是一个元素里连在一起的一块墨迹（图标或一段文字）：横向从 x0 到 x1（像素），竖向墨迹的上下沿。
type inkRun struct {
	x0, x1, top, bottom int
}

// centre 是墨迹竖向的中心（DIP）。
func (r inkRun) centre(scale float32) float32 { return float32(r.top+r.bottom+1) / 2 / scale }

// inkDist 是两个像素 RGB 差的和。
func inkDist(a, b color.RGBA) int {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R) + d(a.G, b.G) + d(a.B, b.B)
}

// inkRuns 逐列扫 rect（DIP）里和底色 bg 差得多的像素，横向隔开 gap DIP 以上的算两块。
func inkRuns(img *image.RGBA, rect wui.Rect, scale float32, bg color.RGBA, gap float32) []inkRun {
	return inkRunsOver(img, rect, scale, bg, gap, 90)
}

// inkRunsOver 是和底色差过 thr（inkDist）就算墨迹的 inkRuns：量淡的东西用（彩色底块和底色只差 30–80）。
func inkRunsOver(img *image.RGBA, rect wui.Rect, scale float32, bg color.RGBA, gap float32, thr int) []inkRun {
	x0, y0 := int(rect.X*scale), int(rect.Y*scale)
	x1, y1 := int((rect.X+rect.W)*scale), int((rect.Y+rect.H)*scale)
	ink := func(x, y int) bool { return inkDist(img.RGBAAt(x, y), bg) > thr }
	var runs []inkRun
	cur := (*inkRun)(nil)
	empty := 0
	for x := x0; x < x1; x++ {
		top, bottom := -1, -1
		for y := y0; y < y1; y++ {
			if ink(x, y) {
				if top < 0 {
					top = y
				}
				bottom = y
			}
		}
		if top < 0 {
			empty++
			if cur != nil && float32(empty) >= gap*scale {
				runs = append(runs, *cur)
				cur = nil
			}
			continue
		}
		empty = 0
		if cur == nil {
			cur = &inkRun{x0: x, x1: x, top: top, bottom: bottom}
			continue
		}
		cur.x1 = x
		cur.top, cur.bottom = min(cur.top, top), max(cur.bottom, bottom)
	}
	if cur != nil {
		runs = append(runs, *cur)
	}
	return runs
}

// hasPrefixText 是界面上有以 p 开头的字。
func hasPrefixText(tt *uitest.Tester, p string) bool {
	return slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, p) })
}
