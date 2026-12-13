package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// splitShape 是拆分树一个节点现在的样子：分开、收起都是就地改节点，所以看的是里面的东西，不是节点的指针。
type splitShape[T comparable] struct {
	leaf T
	row  bool
	a, b *app.SplitNode[T]
}

// drawSplitNode 画通用的二分拆分树（编辑器组 EdNode 与终端分屏 TermNode 共用）：叶子调 drawLeaf，内部节点沿 Row
// （左右）或列（上下）排开两半，中间一条可拖的 splitDivider。分开、收起时只重做变了的那个节点以下；拖缝只改两半的比例。
// 放它的地方得是 Row 或 Column（每一块靠 Grow 撑满）。
func drawSplitNode[T comparable](n *app.SplitNode[T], drawLeaf func(T)) {
	remake(func() splitShape[T] { return splitShape[T]{n.Leaf, n.Row, n.A, n.B} }, func(k splitShape[T]) {
		var zero T
		if k.leaf != zero {
			drawLeaf(k.leaf)
			return
		}
		ratio := n.Share()
		share := read(func() float32 { return *ratio })
		fill := s.Of(s.Basis(0), s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch))
		box := wui.Column()
		if k.row {
			box = wui.Row()
		}
		box.Style(fill, s.Grow(1)).Children(func() {
			wui.Column().Style(fill, s.Grow(share)).Children(func() { drawSplitNode(k.a, drawLeaf) })
			splitDivider(k.row, ratio, box)
			wui.Column().Style(fill, s.Grow(func() float32 { return 1 - share.Get() })).Children(func() { drawSplitNode(k.b, drawLeaf) })
		})
	})
}

// splitDivider 是分屏两半之间 4 pt 的材质缝（终端的格、编辑器组）：拖了改 A 占的比例（12%–88%），双击回到一半一半。
// split 是放着两半的那个元素。拖它不抢键盘。
func splitDivider(row bool, ratio *float32, split wui.Element) {
	var d wui.Element
	if row {
		d = wui.Row().Style(s.Width(splitGap), s.Cursor(s.CursorResizeColumn))
	} else {
		d = wui.Column().Style(s.Height(splitGap), s.Cursor(s.CursorResizeRow))
	}
	d.Style(s.NoShrink(true), s.Justify(s.Center), s.Align(s.Stretch)).KeepFocus().Label(i18n.T("拖动调整分屏大小"))
	gapLine(d, row)
	var from wui.Point
	var was float32
	drag := false
	d.OnPointer(act1(func(ev wui.PointerEvent) {
		switch ev.Kind {
		case wui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				*ratio = 0.5
			}
			from, was, drag = ev.Window, *ratio, true
		case wui.PointerMove:
			if !drag {
				return
			}
			b := split.LayoutBounds()
			size, delta := b.H-splitGap, ev.Window.Y-from.Y
			if row {
				size, delta = b.W-splitGap, ev.Window.X-from.X
			}
			if size > 0 {
				*ratio = min(max(was+delta/size, 0.12), 0.88)
			}
		default:
			drag = false
		}
	}))
}
