package ui

import (
	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件让面板（侧栏、底栏、放在右边的终端、右栏）放得进窗口：每帧按窗口大小算出能给面板的地方，
// 交给 workspace.Panels.Fit 收开着的面板，中间的编辑区至少留 mainMinW × mainMinH；拖条最多拖到窗口还放得下的地方。

const (
	mainMinW = 320 // 面板占满时中间的编辑区最少留这么宽
	mainMinH = 120 // 底栏拉到最高时编辑区最少留这么高
)

// fitPanels 按窗口大小 win 收开着的面板（lay 里的大小已经有了，见 App.PanelSize），返回各个拖条的上限。
// 一排是侧栏、主区、（右边的终端）、右栏，中间和右边各一道缝；一列是标题栏、主区、底栏、状态栏，上下各一道缝。
// 窗口还没量出大小（0）时不收，拖条按固定的范围。
func fitPanels(win ui.Rect, lay *workspace.Panels, termRight bool) workspace.PanelRoom {
	if win.W <= 0 || win.H <= 0 {
		return workspace.PanelRoom{Side: workspace.SidebarMaxW, Bottom: workspace.BottomMaxH, Term: workspace.TermMaxW, Right: workspace.RightMaxW}
	}
	return lay.Fit(win.W-mainMinW-4*cardGap, win.H-barHeight-statusHeight-3*cardGap-mainMinH, termRight)
}
