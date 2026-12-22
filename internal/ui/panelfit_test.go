package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 面板放得进窗口：记着的侧栏、右栏、底栏比窗口还大时按窗口收（编辑区留着），窗口缩小再收一次；
// 拖条拖不过窗口放得下的地方；记着的比放得下的大时，往小拖一下就动。终端放在右边时它和侧栏、右栏一起收。
func TestPanelsFitWindow(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	lay := a.W.Layout()
	lay.Sidebar, lay.RightBar, lay.BottomBar = true, true, true
	lay.SidebarW, lay.RightW, lay.BottomH = 800, 900, 1200
	tt.Frame()
	tt.Frame()

	find := func(label string) wui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q", label)
		}
		return r
	}
	fits := func(when string, w, h float32) {
		t.Helper()
		side, right, bottom := find("调整侧栏宽度"), find("调整右栏宽度"), find("调整底栏高度")
		if main := right.X - (side.X + side.W); main < mainMinW-1 {
			t.Errorf("%s：编辑区只剩 %.0f pt 宽（侧栏 %.0f、右栏 %.0f）", when, main, lay.SidebarW, lay.RightW)
		}
		if right.X+right.W+lay.RightW > w+1 {
			t.Errorf("%s：右栏伸出窗口：拖条在 %.0f，右栏 %.0f，窗口 %.0f", when, right.X, lay.RightW, w)
		}
		if edge := bottom.Y + grabW/2; edge-barHeight < mainMinH-1 || edge+grabW+lay.BottomH > h-statusHeight+1 { // 拖条正中对着底栏的上边
			t.Errorf("%s：底栏 %.0f 放不下：拖条在 %.0f，窗口高 %.0f", when, lay.BottomH, bottom.Y, h)
		}
		if lay.SidebarW < workspace.SidebarMinW || lay.RightW < workspace.RightMinW || lay.BottomH < workspace.BottomMinH {
			t.Errorf("%s：收过头了：侧栏 %.0f 右栏 %.0f 底栏 %.0f", when, lay.SidebarW, lay.RightW, lay.BottomH)
		}
	}
	fits("1440×880", 1440, 880)

	tt.SetSize(1000, 600)
	tt.Frame()
	tt.Frame()
	fits("1000×600", 1000, 600)

	// 侧栏拖条往右拖到底：不超过窗口放得下的
	side := find("调整侧栏宽度")
	x, y := side.X+side.W/2, side.Y+side.H/2
	tt.Press(x, y)
	for k := 1; k <= 4; k++ {
		tt.Move(x+float32(k)*200, y)
	}
	tt.Release(x+800, y)
	tt.Frame()
	fits("侧栏拖到底", 1000, 600)

	// 记着的比放得下的大（比如从别的窗口大小记的）：往小拖 20 就小 20
	lay.SidebarW = 800
	tt.Frame()
	before := lay.SidebarW
	side = find("调整侧栏宽度")
	x, y = side.X+side.W/2, side.Y+side.H/2
	tt.Press(x, y)
	tt.Move(x-10, y)
	tt.Move(x-20, y)
	tt.Release(x-20, y)
	tt.Frame()
	if d := before - lay.SidebarW; d < 15 || d > 25 {
		t.Errorf("往左拖 20，侧栏从 %.0f 变成 %.0f", before, lay.SidebarW)
	}

	// 终端放在右边：和侧栏、右栏排在一排一起收
	uitest.Settings(a).TermDock = "right"
	lay.SidebarW, lay.RightW, lay.TermW = 800, 900, 1200
	tt.Frame()
	tt.Frame()
	sideR, term, right := find("调整侧栏宽度"), find("调整终端宽度"), find("调整右栏宽度")
	if main := term.X - (sideR.X + sideR.W); main < mainMinW-1 {
		t.Errorf("终端在右边：编辑区只剩 %.0f pt（侧栏 %.0f 终端 %.0f 右栏 %.0f）", main, lay.SidebarW, lay.TermW, lay.RightW)
	}
	if right.X+right.W+lay.RightW > 1000+1 {
		t.Errorf("终端在右边：右栏伸出窗口：拖条在 %.0f，右栏 %.0f", right.X, lay.RightW)
	}

	// 窗口最小、界面放大到 200% / 300%：面板的最小值加起来比一排宽，收到最小值以下，编辑区还留着、右栏不伸出窗口
	for _, z := range []int{200, 300} {
		tt.SetSize(960, 600)
		a.Prefs().SetZoom(z)
		lay.SidebarW, lay.RightW, lay.TermW = 800, 900, 1200
		tt.Frame()
		tt.Frame()
		k := float32(z) / 100 // Find 给的是窗口里的点（缩放后），面板大小是缩放前的
		sideR, term, right = find("调整侧栏宽度"), find("调整终端宽度"), find("调整右栏宽度")
		row := float32(960)/k - 3*grabW
		if main := (term.X - (sideR.X + sideR.W)) / k; main < min(mainMinW, row/2)-1 {
			t.Errorf("%d%%：编辑区只剩 %.0f pt（侧栏 %.0f 终端 %.0f 右栏 %.0f）", z, main, lay.SidebarW, lay.TermW, lay.RightW)
		}
		if end := right.X + right.W + lay.RightW*k; end > 960+k {
			t.Errorf("%d%%：右栏伸出窗口：到 %.0f（窗口 960）", z, end)
		}
		if lay.SidebarW <= 0 || lay.TermW <= 0 || lay.RightW <= 0 {
			t.Errorf("%d%%：面板收没了：侧栏 %.0f 终端 %.0f 右栏 %.0f", z, lay.SidebarW, lay.TermW, lay.RightW)
		}
	}
	a.Prefs().SetZoom(100)
}
