package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// stripHidden 是标签条的滚动区比标签条高出的那一截，里面是 mygo 的滚动条，被裁掉。
const stripHidden = 12

// scrollStrip 是卡片头里横向滚动的一排标签（编辑器、底栏的终端）。mygo 的横向滚动条 6 pt 宽、盖在标签的字上，宽度是整个窗口
// 一份的主题设置、单改不了这一个：所以滚动区比标签条高出 stripHidden、连同里面的滚动条裁掉，自己在底边画一条 2 pt 的细条，
// 指针在标签条上才有（VS Code 那样）。grow：占满剩下的地方；不然只有标签那么宽（标签少时后面的东西紧跟着最后一个标签），
// 挤不下了再缩、滚。
func scrollStrip(st *wui.ScrollState, grow bool, fn func()) {
	hover := wui.NewSignal(false)
	box := wui.Box().Style(s.MinWidth(0), s.Shrink(1), s.Height(headerHeight), s.Overflow(s.Clip)).OnHover(hover.Set)
	if grow {
		box.Style(s.Grow(1))
	}
	box.Children(func() {
		// 左上的圆角同卡片：Metal 只有最里层的裁剪是圆的，外层的（卡片）只按矩形裁，贴着卡片左边的标签（滚动后
		// 哪一个都可能）的方底色会在卡片的角上露出一个尖。无头截图的软件光栅没这个差别，看不出来。
		wui.Row().TrackScroll(st).Style(s.Overflow(s.ScrollX), s.Height(headerHeight+stripHidden), s.NoShrink(true), s.Padding(0, 0, stripHidden, 0), s.Radius(cardRadius-1, 0, 0, 0), s.Align(s.Center)).Children(fn)
		width := box.Size()
		thumb := func() float32 {
			w := width.Get().Width
			return min(w, max(w*w/(w+st.MaxX()), 24))
		}
		wui.Show(func() bool { return hover.Get() && st.MaxX() > 0 && width.Get().Width > 0 }, func() {
			wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Bottom(0), s.Height(2), s.Radius(1), s.Background(theme().TextMuted.Alpha(0.45)), s.Width(thumb), s.Left(func() float32 {
				return max(0, (width.Get().Width-thumb())*min(st.X()/max(st.MaxX(), 1), 1))
			}))
		})
	})
}

// stripTab 给标签条里的一个标签 el（tab）加上它们都有的：
//   - 点了调 click，twice 是双击的第二下（× 上的点不到这里，拖走了的也不算）；
//   - 换成当前标签时（点、新开的、关掉别的、后退 / 前进）滚到看得见；
//   - 能拖、能接别的标签：拖到哪个标签上就放到它的位置（drop），index 里没有的（别的组的）插在它左边。
//
// 返回拖着的标签会放在哪边，给 dropMark 画。
func stripTab[T comparable](el wui.Element, tab T, active *wui.Memo[bool], index func(T) int, click func(twice bool), drop func(T)) *wui.Signal[dropAt] {
	twice := false
	el.OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			twice = ev.Button == 0 && ev.Clicks == 2
		}
	})
	el.OnClick(func() { click(twice) })
	wui.Watch(active.Get, func(on, _ bool) {
		if on {
			el.ScrollIntoView(wui.ScrollIntoViewOptions{NearestContainer: true})
		}
	})
	at, dragging := wui.NewSignal(dropNone), wui.NewSignal(false)
	dragFrom(el, func() any { return tab }, dragging.Set).Style(s.Opacity(func() float32 {
		if dragging.Get() {
			return 0.5
		}
		return 1
	}))
	el.OnDragOver(scoped2(func(v T, in bool) {
		switch i := index(v); {
		case !in || v == tab:
			at.Set(dropNone)
		case i < 0 || i > index(tab):
			at.Set(dropLeft)
		default:
			at.Set(dropRight)
		}
	})).OnDrop(scoped2(act2(func(v T, _ wui.Point) {
		if v != tab {
			drop(v)
		}
	})))
	return at
}

// dropAt 是拖着的标签放下去的位置在这个标签的哪一边。
type dropAt uint8

const (
	dropNone dropAt = iota
	dropLeft
	dropRight
)

// dropMark 在标签里画拖着的标签放下去的位置：那一边一条 2 pt 的强调色竖线。
func dropMark(at *wui.Signal[dropAt]) {
	wui.DynamicOn(at.Get, func(v dropAt) {
		side := s.Left(0)
		switch v {
		case dropNone:
			return
		case dropRight:
			side = s.Right(0)
		}
		wui.Box().Style(s.Position(s.Absolute), s.Top(4), s.Bottom(4), s.Width(2), s.Radius(1), s.Background(s.Palette.Accent), side)
	})
}
