package uikit

import (
	"math"
	"time"

	ui "github.com/egoist/mygo/ui"
)

// SideScroll 是一个侧栏列表的滚动（界面的 sideList 用，issue #58）：鼠标滚轮一格走一个行高（mygo 一行是 40，
// 等于 1.67 个树行），往累计的目标滑过去。触控板（Precise）的照旧交给 mygo。
//
// 滑动用 ScrollState.ScrollTo 的动画：列表量到新行修正偏移、列表滚到某一行（定位当前文件、点吸顶栈、键盘挪光标）
// 打断它，都由 mygo 管。
type SideScroll struct {
	S  *ui.ScrollState
	to float32 // 这一段滑到哪
}

// 滚轮的手感：一格走一个行高；系统加速后一次事件好几行，照走，最多 WheelMaxRows 行；一段滑 WheelGlide。
const (
	WheelLine    = 40 // mygo 给非 Precise 滚轮的一行是多少 DIP
	WheelMaxRows = 6
	WheelGlide   = 160 * time.Millisecond
)

func NewSideScroll() *SideScroll { return &SideScroll{S: ui.NewScrollState()} }

// WheelRows 把一次滚轮事件的 dy（DIP，mygo 一行 40）换成走几行：一行走一行，加速后的 n 行走 n 行、最多 WheelMaxRows；
// 不到一行的（Tester、细分的滚轮）照比例。
func WheelRows(dy float32) float32 {
	r := math.Min(math.Abs(float64(dy))/WheelLine, WheelMaxRows)
	if dy < 0 {
		r = -r
	}
	return float32(r)
}

// Gliding 报滚轮的滑动还在路上。
func (s *SideScroll) Gliding() bool { return s.S.Scrolling() }

// Attach 让 list 照 s 滚，滚轮由包着它的 box 接（它先听到，不接的才轮到列表；直接挂在列表上会把列表自己的滚动整个换掉，
// 触控板就不动了）。rowH 是一行多高，滚的时候问。
func (s *SideScroll) Attach(box, list ui.Element, rowH func() float32) {
	list.TrackScroll(s.S)
	box.OnScroll(func(ev ui.ScrollEvent) bool { return s.wheel(ev, rowH()) })
}

// wheel 是滚轮的一格：滑着的时候同方向接着累加（连续几格接成一段），反方向从现在的位置重来（立刻转向）；
// 目标夹在 0..MaxY 里。报有没有接：触控板的、带 ⇧（横着滚）和 ⌃ 的不接；到头了也算接了，不交给 mygo 再滑一下。
func (s *SideScroll) wheel(ev ui.ScrollEvent, rowH float32) bool {
	if ev.Precise || ev.Mods&(ui.Shift|ui.Ctrl) != 0 || ev.DY == 0 || s.S.MaxY() <= 0 {
		return false
	}
	step := WheelRows(ev.DY) * rowH
	cur := s.S.Y()
	from := cur
	if s.S.Scrolling() && (s.to-cur)*step > 0 {
		from = s.to // 同方向还没走完：接着累加
	}
	to := min(max(from+step, 0), s.S.MaxY())
	if to == cur {
		return true
	}
	s.to = to
	s.S.ScrollTo(s.S.X(), to, ui.Animation{Duration: WheelGlide, Ease: ui.EaseOut})
	return true
}
