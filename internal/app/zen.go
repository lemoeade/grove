package app

import "time"

// 禅模式（view.zen ⌃⌘Z）：三个面板全关，编辑器组在窗口中间（ui/view.go 的 center），标题栏、标签条、状态栏留着。
// 每个窗口各自的，不持久：进的时候记下三个面板的开关，存 state.json 时写的是记下的（Flush），退出来照原样恢复。
// 禅模式里手动开面板照常能开，不拦、不记。

const (
	ZenWidth  = 1000 // 编辑器组最宽多少 DIP
	ZenMargin = 40   // 窗口宽不到 ZenWidth + 2 × ZenMargin 就不留白
	zenEscGap = time.Second
)

// ToggleZen 进 / 出禅模式。
func (a *App) ToggleZen() {
	if a.Ws.Zen {
		a.Ws.Zen = false
		a.W.Lay.Sidebar, a.W.Lay.RightBar, a.W.Lay.BottomBar = a.Ws.zenWas[0], a.Ws.zenWas[1], a.Ws.zenWas[2]
	} else {
		a.Ws.Zen = true
		a.Ws.BottomMax = false
		a.Ws.zenWas = [3]bool{a.W.Lay.Sidebar, a.W.Lay.RightBar, a.W.Lay.BottomBar}
		a.W.Lay.Sidebar, a.W.Lay.RightBar, a.W.Lay.BottomBar = false, false, false
		a.RequestFocus(FocusEditor)
	}
	a.Ws.zenEsc = time.Time{}
	a.MarkDirty()
}

// ZenEsc 是禅模式里一下没人接的 Esc（编辑器没东西可取消、没有对话框）：和上一下隔不到 1 s 就退出禅模式，
// 退了返回 true。
func (a *App) ZenEsc(now time.Time) bool {
	if !a.Ws.Zen {
		return false
	}
	if !a.Ws.zenEsc.IsZero() && now.Sub(a.Ws.zenEsc) <= zenEscGap {
		a.ToggleZen()
		return true
	}
	a.Ws.zenEsc = now
	return false
}
