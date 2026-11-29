package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uikit"
)

// winState 是 ui 自己的每窗口状态，挂在 a.W.View 上（app 不看）：几个窗口在主线程上轮流画，放在包级变量里会被
// 各个窗口改来改去。
type winState struct {
	// sigH 是上次量到的签名卡片高度：卡片上一帧没画（刚开、或被补全列表挤掉）时拿它估放不放得下，
	// 免得按太小的估计画出来、下一帧又放不下收掉，来回闪
	sigH float32
	// startRows 是这一帧起始页上已经画了几行（startRow 数，FocusBind 的值）
	startRows int
	// ws 是跟着工作区的那部分：换了工作区（a.Ws 变了）重来
	ws wsView
}

// wsView 是 ui 自己的、跟着窗口里当前工作区的状态：菜单、悬停提示、侧栏列表的滚轮。
type wsView struct {
	of          *app.Workspace
	menu        uikit.PopMenu                        // Grove 自己画的菜单（文件树和 Git 栏的右键、分支菜单；界面喂事件）
	menuShown   int                                  // 菜单开着画了几帧（画过两帧后接收层没了焦点就是窗口失去了焦点）
	menuByKey   bool                                 // 菜单是 ⇧F10 / 菜单键开的：没选就关了时键盘回到文件树
	menuKeyAt   *uikit.MenuKeyTarget                 // 这一帧有键盘、装了 Grove 右键菜单的元素：⇧F10 / 菜单键开它的菜单（每帧写、帧末用掉）
	treeTip     uikit.TreeTip                        // 文件树行的悬停提示停了多久
	sideScrolls map[*wui.ListState]*uikit.SideScroll // 侧栏列表（文件树、Git 栏、搜索结果）的滚轮状态（sideList）
}

// winOf 是窗口 a 的 winState，第一次用时建。
func winOf(a *app.App) *winState {
	if s, ok := a.W.View.(*winState); ok {
		return s
	}
	s := &winState{}
	a.W.View = s
	return s
}

// wsOf 是窗口 a 当前工作区的 wsView；工作区换了时先清空。
func wsOf(a *app.App) *wsView {
	s := winOf(a)
	if s.ws.of != a.Ws {
		s.ws = wsView{of: a.Ws}
	}
	return &s.ws
}
