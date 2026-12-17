package uikit

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const tick = 17 * time.Millisecond

// sideRow 是测试列表的一行高；每 50 行有一行高一些（仓库行），列表估的行高和量到的不一样。
const sideRow = 24

func sideList(t *testing.T) (*ui.Tester, *SideScroll, *ui.ListElement[int, int]) {
	t.Helper()
	items := make([]int, 400)
	for i := range items {
		items[i] = i
	}
	s := &SideScroll{S: ui.NewScrollState()}
	var l *ui.ListElement[int, int]
	tt := ui.NewTester(func() {
		box := ui.Column().Style(style.Grow(1), style.MinHeight(0))
		box.Children(func() {
			l = ui.List(items, func(i int) int { return i }, func(i int, _ ui.ListRow) {
				h := sideRow
				if i%50 == 0 {
					h = 30
				}
				ui.Text(fmt.Sprint("row ", i)).Style(style.Height(h))
			})
			l.Style(style.Grow(1), style.MinHeight(0))
		})
		s.Attach(box, l.Element, func() float32 { return sideRow })
	}, 300, 600)
	t.Cleanup(tt.Close)
	return tt, s, l
}

func wheel(tt *ui.Tester, rows float32) {
	tt.Wheel(ui.Point{X: 100, Y: 300}, 0, rows*WheelLine, false, 0)
}

func near(a, b, by float32) bool { return a-b <= by && b-a <= by }

// 一格走一个行高；连续几格之间不停、每帧不超过两行，最后正好几行；加速的照走、封顶 6 行；触控板的跟手。
func TestSideScrollWheel(t *testing.T) {
	tt, s, _ := sideList(t)
	var ys []float32
	for range 3 {
		wheel(tt, 1)
		for range 5 {
			tt.Advance(tick)
			ys = append(ys, s.S.Y())
		}
	}
	for range 20 {
		tt.Advance(tick)
		ys = append(ys, s.S.Y())
	}
	prev := float32(0)
	for i, v := range ys {
		if d := v - prev; d > 2*sideRow {
			t.Errorf("第 %d 帧一下走了 %.1f", i, d)
		} else if i < 15 && d <= 0.01 {
			t.Errorf("第 %d 帧没动（连续几格之间停了）：%v", i, ys[:15])
		}
		prev = v
	}
	if got := ys[len(ys)-1]; !near(got, 3*sideRow, 0.5) {
		t.Errorf("三格走了 %.1f，要 %d", got, 3*sideRow)
	}
	before := s.S.Y()
	wheel(tt, 100)
	tt.Advance(time.Second)
	if got := s.S.Y() - before; !near(got, WheelMaxRows*sideRow, 0.5) {
		t.Errorf("100 行的一格走了 %.1f，要封顶 %d", got, WheelMaxRows*sideRow)
	}
	before = s.S.Y()
	tt.Wheel(ui.Point{X: 100, Y: 300}, 0, -10, true, 0)
	tt.Frame()
	if got := before - s.S.Y(); !near(got, 10, 0.5) {
		t.Errorf("触控板滚 10 走了 %.1f", got)
	}
}

// 到头：再往下不动；反过来一格，下一帧就往上走，一格走满一行。
func TestSideScrollEnds(t *testing.T) {
	tt, s, st := sideList(t)
	st.ScrollToEnd()
	for range 4 {
		tt.Frame()
	}
	end := s.S.Y()
	if !near(end, s.S.MaxY(), 0.5) {
		t.Fatalf("没滚到底：%.1f / %.1f", end, s.S.MaxY())
	}
	wheel(tt, 1)
	wheel(tt, -1)
	tt.Advance(tick)
	if s.S.Y() >= end-0.01 {
		t.Errorf("到底后反向一格，下一帧没动：%.1f", s.S.Y())
	}
	tt.Advance(time.Second)
	if got := end - s.S.Y(); !near(got, sideRow, 1) {
		t.Errorf("到底后往上一格走了 %.2f，要一行", got)
	}
}

// 跳到底（上面的行还没量过）往上滚：列表量到新行修正偏移时滑动不断，每格都走得动。
func TestSideScrollWhileMeasuring(t *testing.T) {
	tt, s, st := sideList(t)
	st.ScrollToEnd()
	for range 4 {
		tt.Frame()
	}
	start := s.S.Y()
	for i := range 100 {
		before := s.S.Y()
		wheel(tt, -1)
		tt.Advance(3 * time.Millisecond)
		for range 15 {
			tt.Advance(tick)
		}
		if got := before - s.S.Y(); got < sideRow/2 {
			t.Fatalf("第 %d 格只走了 %.2f（%.1f -> %.1f）", i, got, before, s.S.Y())
		}
	}
	if s.S.Y() >= start-90*sideRow {
		t.Fatalf("100 格只走了 %.1f", start-s.S.Y())
	}
}

// 滑的时候列表自己滚到一行：滑动让给它。
func TestSideScrollYields(t *testing.T) {
	tt, s, st := sideList(t)
	wheel(tt, 3)
	tt.Advance(tick)
	if !s.S.Scrolling() {
		t.Fatal("应该在滑")
	}
	st.ScrollTo(100, style.Start)
	tt.Advance(time.Second)
	if _, ok := tt.Find("row 100"); !ok {
		t.Fatalf("没滚到第 100 行：%q", tt.Texts())
	}
	if r, _ := tt.Find("row 100"); r.Y > sideRow {
		t.Fatalf("第 100 行在 %v，该在最上面", r)
	}
}
