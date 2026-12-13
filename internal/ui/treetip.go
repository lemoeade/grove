package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

const (
	// treeTipDelay 是指针在文件树的一行上停多久才出那行的提示（大小 · 改动时间 · 状态），和 VS Code 差不多。
	// 出来以后在行间移动，新的一行的提示直接出；按下、右键收掉，指针离开那行之前不再出（都是 mygo 的 Tooltip 管的）。
	treeTipDelay = 500 * time.Millisecond
	treeTipGap   = 2 // 提示离行底边多远
	tipEdge      = 4 // 提示离窗口边至少多远
)

// treeTipText 是一行的提示：name 不空是被省略号截断的名字的全名，放在第一行。
type treeTipText struct{ name, text string }

// treeTip 给文件树的一行 el 装上悬停提示，画在行的下方、从 left（名字那一列）起，不盖住上一行；窗口底下放不下时翻到上方。
// text 只在指针在行上时才问（文件要 stat 一次），之后跟着应用的状态更新（目录的大小是后台数的）。
// 行里自己带提示的小图标在指针下面时出它们的。
func treeTip(el wui.Element, left float32, text func() treeTipText) {
	over := wui.NewSignal(false)
	el.OnHover(over.Set)
	tip := read(func() treeTipText {
		if !over.Get() {
			return treeTipText{}
		}
		return text()
	})
	full := func() string {
		v := tip.Get()
		if v.name == "" || v.text == "" {
			return v.name + v.text
		}
		return v.name + "\n" + v.text
	}
	win := wui.Current().Size()
	wui.TooltipBase(el, full, func(panel wui.Element) {
		// mygo 把提示摆在行的上方正中：排好以后整个挪到下面
		panel.Style(tipStyle(theme()), style.Gap(2), style.Dynamic(func() style.Attr {
			size, w := panel.Size().Get(), win.Get()
			row, at := el.Bounds(), panel.LayoutBounds()
			x, y := min(row.X+left, w.Width-size.Width-tipEdge), row.Y+row.H+treeTipGap
			if y+size.Height > w.Height-tipEdge {
				y = row.Y - treeTipGap - size.Height
			}
			return style.Pose(style.Transform{X: max(x, tipEdge) - at.X, Y: y - at.Y})
		}))
		wui.Show(func() bool { return tip.Get().name != "" }, func() {
			wui.Text(func() string { return tip.Get().name }).Style(style.FontWeight(600))
		})
		wui.Show(func() bool { return tip.Get().text != "" }, func() {
			wui.Text(func() string { return tip.Get().text })
		})
	})
}

// cutName 是名字元素被省略号截断时的全名 s，没截断是 ""。size 是它的字号。
func cutName(name wui.Element, s string, size float32) string {
	if !name.Valid() || wui.ShapeText(s, style.FontSize(size), 0).Width <= name.Bounds().W+0.5 {
		return ""
	}
	return s
}
