package app

import (
	"time"

	"github.com/lemoeade/grove/internal/workspace"
)

// 禅模式（view.zen ⌃⌘Z）：三个面板全关，编辑器组在窗口中间（ui/view.go 的 center），标题栏、标签条、状态栏留着。
// 每个窗口各自的，不持久：进的时候记下三个面板的开关，存 state.json 时写的是记下的（Flush），退出来照原样恢复。
// 禅模式里手动开面板照常能开，不拦、不记。

const (
	ZenWidth  = 1000 // 编辑器组最宽多少 DIP
	ZenMargin = 40   // 窗口宽不到 ZenWidth + 2 × ZenMargin 就不留白
	zenEscGap = time.Second
)

// ZenMode 是禅模式的状态。
type ZenMode struct {
	On  bool
	was [3]bool   // 进禅模式时侧栏、右栏、底栏的开关
	esc time.Time // 禅模式里上一下没人接的 Esc
}

// ZenOn 是在禅模式里。
func (wi WinMod) ZenOn() bool { return wi.a.Ws.Zen.On }

// zenKept 是要记下的布局：禅模式里记进之前的三个面板（禅模式不持久）。
func (wi WinMod) zenKept(p workspace.Panels) workspace.Panels {
	if z := &wi.a.Ws.Zen; z.On {
		p.Sidebar, p.RightBar, p.BottomBar = z.was[0], z.was[1], z.was[2]
	}
	return p
}

// ToggleZen 进 / 出禅模式。
func (wi WinMod) ToggleZen() {
	if wi.a.Ws.Zen.On {
		wi.a.Ws.Zen.On = false
		wi.a.W.Lay.Sidebar, wi.a.W.Lay.RightBar, wi.a.W.Lay.BottomBar = wi.a.Ws.Zen.was[0], wi.a.Ws.Zen.was[1], wi.a.Ws.Zen.was[2]
	} else {
		wi.a.Ws.Zen.On = true
		wi.a.Ws.BottomMax = false
		wi.a.Ws.Zen.was = [3]bool{wi.a.W.Lay.Sidebar, wi.a.W.Lay.RightBar, wi.a.W.Lay.BottomBar}
		wi.a.W.Lay.Sidebar, wi.a.W.Lay.RightBar, wi.a.W.Lay.BottomBar = false, false, false
		wi.RequestFocus(FocusEditor)
	}
	wi.a.Ws.Zen.esc = time.Time{}
	wi.a.MarkDirty()
}

// ZenEsc 是禅模式里一下没人接的 Esc（编辑器没东西可取消、没有对话框）：和上一下隔不到 1 s 就退出禅模式，
// 退了返回 true。
func (wi WinMod) ZenEsc(now time.Time) bool {
	if !wi.a.Ws.Zen.On {
		return false
	}
	if !wi.a.Ws.Zen.esc.IsZero() && now.Sub(wi.a.Ws.Zen.esc) <= zenEscGap {
		wi.ToggleZen()
		return true
	}
	wi.a.Ws.Zen.esc = now
	return false
}
