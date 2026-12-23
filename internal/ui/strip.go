package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// scrollStrip 是卡片头里横向滚动的一排标签（编辑器、底栏的终端）。mygo 的横向滚动条 6 pt 宽、盖在标签的字上：滚动区关掉
// 它（Scrollbars(false)，滚轮、ScrollIntoView 照常），自己在底边画一条 2 pt 的细条，指针在标签条上才有（VS Code 那样），
// 不接点击。哪一边还有没露出来的标签，那一边就淡下去（edgeFade），
// 不悬停也看得出能滚。grow：占满剩下的地方；不然只有标签那么宽（标签少时后面的东西紧跟着最后一个标签），
// 挤不下了再缩、滚。fn 画标签，拿到的 tabScroller 交给每个 stripTab。
func scrollStrip(st *wui.ScrollState, grow bool, fn func(sc *tabScroller)) {
	hover := wui.NewSignal(false)
	box := wui.Box().Style(s.MinWidth(0), s.Shrink(1), s.Height(headerHeight)).OnHover(hover.Set)
	if grow {
		box.Style(s.Grow(1))
	}
	width := box.Size()
	sc := &tabScroller{st: st, width: wui.NewMemo(func() float32 { return width.Get().Width }), hover: hover}
	box.Children(func() {
		wui.Row().TrackScroll(st).Scrollbars(false).Style(s.Overflow(s.ScrollX), s.Height(headerHeight), s.NoShrink(true), s.Align(s.Center)).Children(func() { fn(sc) })
		type hidden struct{ left, right float32 } // 两边各还有多少没露出来（最多算 fade）
		more := wui.NewMemo(func() hidden { return hidden{min(st.X(), sc.fade()), min(st.MaxX()-st.X(), sc.fade())} })
		fade := wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(1), s.Bottom(1), s.Left(0), s.Right(0)) // 上下两道线照画
		fade.Draw(func(p *wui.Painter, r wui.Rect) {
			if w := more.Peek().left; w > 0 {
				edgeFade(p, wui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, sideBg(p.Theme()), false)
			}
			if w := more.Peek().right; w > 0 {
				edgeFade(p, wui.Rect{X: r.X + r.W - w, Y: r.Y, W: w, H: r.H}, sideBg(p.Theme()), true)
			}
		})
		wui.Watch(more.Get, func(_, _ hidden) { fade.Repaint() })
		thumb := func() float32 {
			w := sc.width.Get()
			return min(w, max(w*w/(w+st.MaxX()), 24))
		}
		wui.Show(func() bool { return hover.Get() && st.MaxX() > 0 && sc.width.Get() > 0 }, func() {
			wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Bottom(0), s.Height(2), s.Radius(pillRadius), s.Background(offInk(theme())), s.Width(thumb), s.Left(func() float32 {
				return max(0, (sc.width.Get()-thumb())*min(st.X()/max(st.MaxX(), 1), 1))
			}))
		})
	})
}

// stripFade 是标签条淡下去的那一段最宽多少；标签条很窄时（底栏在右边、拖到最窄）最多占它的六分之一。
const stripFade = 24

// tabScroller 是一排标签的滚动：多宽、滚到哪了、指针在不在上面。
type tabScroller struct {
	st    *wui.ScrollState
	width *wui.Memo[float32]
	hover *wui.Signal[bool]
}

// fade 是现在淡下去的那一段最宽多少。
func (sc *tabScroller) fade() float32 {
	if w := sc.width.Get(); w > 0 {
		return min(stripFade, w/6)
	}
	return stripFade
}

// stripTab 给标签条里的一个标签 el（tab）加上它们都有的：
//   - 点了调 click，twice 是双击的第二下（× 上的点不到这里，拖走了的也不算）；
//   - 换成当前标签时（点、新开的、关掉别的、后退 / 前进）滚到看得见；标签条变窄、标签改了名把它挤出去了时也滚回来，
//     指针在标签条上（正在翻别的标签）时不动；
//   - 能拖、能接别的标签：拖到哪个标签上就放到它的位置（drop），index 里没有的（别的组的）插在它左边。
//
// 返回拖着的标签会放在哪边，给 dropMark 画。
func stripTab[T comparable](sc *tabScroller, el wui.Element, tab T, active *wui.Memo[bool], index func(T) int, click func(twice bool), drop func(T)) *wui.Signal[dropAt] {
	twice := false
	el.OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			twice = ev.Button == 0 && ev.Clicks == 2
		}
	})
	el.OnClick(func() { click(twice) })
	// around 比标签两边各宽一点（beside）：滚到看得见时旁边的标签也露一点，当前标签不在淡下去的那一段里。标签条放不下那么宽就少露点
	var around wui.Element
	size := el.Size()
	beside := wui.NewMemo(func() float32 {
		w, own := sc.width.Get(), size.Get().Width
		if w == 0 || own == 0 {
			return stripFade
		}
		return max(0, min(sc.fade(), (w-own)/2))
	})
	out := func() float32 { return -beside.Get() }
	el.Children(func() {
		around = wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(out), s.Right(out))
	})
	show := func(on, _ bool) {
		if on {
			around.ScrollIntoView(wui.ScrollIntoViewOptions{NearestContainer: true})
		}
	}
	show(active.Peek(), false)
	wui.Watch(active.Get, show)
	type layout struct{ width, more, around float32 }
	box := around.Size() // 量出来的，不是 beside：beside 刚变时 around 还没排到新的地方，那时滚就滚早了
	wui.Watch(func() layout { return layout{sc.width.Get(), sc.st.MaxX(), box.Get().Width} }, func(_, _ layout) {
		if !sc.hover.Peek() {
			show(active.Peek(), false)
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

// dropMark 在标签里画拖着的标签放下去的位置：那一边一条强调色的竖线（dropLineW）。
func dropMark(at *wui.Signal[dropAt]) {
	wui.DynamicOn(at.Get, func(v dropAt) {
		side := s.Left(0)
		switch v {
		case dropNone:
			return
		case dropRight:
			side = s.Right(0)
		}
		wui.Box().Style(s.Position(s.Absolute), s.Top(4), s.Bottom(4), s.Width(dropLineW), s.Radius(pillRadius), s.Background(accentLine(theme())), side)
	})
}
