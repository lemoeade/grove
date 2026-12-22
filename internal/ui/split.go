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

// splitEdge 是两半之间那道 1 pt 的线是谁画的。
type splitEdge uint8

const (
	splitLine  splitEdge = iota // 每一块没有边（终端的格）：后一半的左边 / 上边留 1 pt 画线
	splitCards                  // 每一块自己有一圈边（编辑器组的卡片）：挨着的两道边叠成一道
)

// drawSplitNode 画通用的二分拆分树（编辑器组 EdNode 与终端分屏 TermNode 共用）：叶子调 drawLeaf，内部节点沿 Row
// （左右）或列（上下）排开两半，中间一道 1 pt 的线（edge），上面盖着能拖的 splitDivider。分开、收起时只重做变了的那个
// 节点以下；拖线只改两半的比例。放它的地方得是 Row 或 Column（每一块靠 Grow 撑满）。
func drawSplitNode[T comparable](n *app.SplitNode[T], edge splitEdge, drawLeaf func(T)) {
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
			wui.Column().Style(fill, s.Grow(share)).Children(func() { drawSplitNode(k.a, edge, drawLeaf) })
			d := splitDivider(k.row, ratio, box)
			b := wui.Column().Style(fill, s.Grow(func() float32 { return 1 - share.Get() })).Children(func() { drawSplitNode(k.b, edge, drawLeaf) })
			// 拖条自己不占地方：正中对着那道线。线在后一半里头时后一半从前一半的尽头起；叠着的边要后一半往前挪 1 pt
			before, after := float32(grabW-1)/2, float32(grabW+1)/2
			if edge == splitCards {
				before = after
			}
			if k.row {
				d.Style(s.Margin(0, -after, 0, -before))
			} else {
				d.Style(s.Margin(-before, 0, -after, 0))
			}
			if edge == splitLine {
				if k.row {
					b.Style(s.BorderWidth(0, 0, 0, 1))
				} else {
					b.Style(s.BorderWidth(1, 0, 0, 0))
				}
				b.Style(s.BorderColor(lineColor(theme())))
			}
		})
	})
}

// splitDivider 是分屏两半之间盖在线上的拖条（终端的格、编辑器组）：拖了改 A 占的比例（12%–88%），双击回到一半一半。
// split 是放着两半的那个元素。拖它不抢键盘。
func splitDivider(row bool, ratio *float32, split wui.Element) wui.Element {
	var d wui.Element
	if row {
		d = wui.Row().Style(s.Width(grabW), s.Cursor(s.CursorResizeColumn))
	} else {
		d = wui.Column().Style(s.Height(grabW), s.Cursor(s.CursorResizeRow))
	}
	d.Style(s.NoShrink(true), s.Justify(s.Center), s.Align(s.Stretch), s.ZIndex(1)).KeepFocus().Label(i18n.T("拖动调整分屏大小"))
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
			size, delta := b.H, ev.Window.Y-from.Y
			if row {
				size, delta = b.W, ev.Window.X-from.X
			}
			if size > 0 {
				*ratio = min(max(was+delta/size, 0.12), 0.88)
			}
		default:
			drag = false
		}
	}))
	return d
}
