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
	// outList 是底栏的输出列表（跟着最新一条；输出跟着窗口，换工作区不清）
	outList wui.ListState
	// lastBar 是上一帧的 c.TitleBar()（红绿灯占的位置变了记日志用）
	lastBar wui.TitleBar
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

	// 列表和输入框的控件状态（滚动、焦点句柄）：地址要稳，所以放在这里而不是每帧新建；应用要滚动它们时发列表请求（app.ListDo）
	fileList    wui.ListState                   // 文件树
	changeList  wui.ListState                   // Git 栏：所有仓库的变更，一个仓库一段
	histList    wui.ListState                   // 右栏当前仓库的历史
	allHist     wui.ListState                   // 右栏"所有仓库"视图
	localList   wui.ListState                   // 右栏的本地历史
	probList    wui.ListState                   // 底栏的问题列表
	searchList  wui.ListState                   // 侧栏搜索结果
	paletteList wui.ListState                   // 命令面板
	histField   wui.Handle                      // 右栏历史的搜索框
	searchField wui.Handle                      // 侧栏搜索框
	replField   wui.Handle                      // 侧栏搜索的替换框
	termStrips  map[*app.Repo]*wui.ScrollState  // 底栏终端标签条的横向滚动，按仓库
	tabStrips   map[*app.Group]*wui.ScrollState // 编辑器组标签条的横向滚动

	// 文件树上一帧画成什么样（吸顶栈、⇧F10 找光标那行、拖动的光标用）
	treeSpans    map[int]wui.Rect // 这一帧建了的行上一帧画在哪（窗口坐标），按这一帧的行号：吸顶栈看哪行在顶上、谁被顶出去、光标那行被盖住没有（每帧清空重写）
	treeRootH    float32          // 上一帧仓库行的高
	treeRowH     float32          // 上一帧目录 / 文件行的高
	treeYield    treeYield        // 吸顶栈给光标那行让位的状态（每帧更新）
	treeDropCopy bool             // 这一帧拖着停在一个松手会复制的目标上（别的仓库来的、按着 ⌥）；行画完后挪进 treeCopying
	treeCopying  bool             // 上一帧的 treeDropCopy：拖着的行画复制光标
	treeDropNone bool             // 这一帧拖着停在一个不接的地方（只有目录拖到编辑器上）；行画完后挪进 treeNoDrop
	treeNoDrop   bool             // 上一帧的 treeDropNone：拖着的行画不可放的光标
}

// treeYield 记吸顶栈该不该给光标那行让位：光标换到 Sel 那行、那行落进列表（Landed）之后列表滚动过（Scrolled）就不让了。
type treeYield struct {
	Sel      app.FileKey
	Y        float32 // 落进列表时列表的偏移
	Landed   bool
	Scrolled bool
}

// winOf 是窗口 a 的 winState，第一次用时建。
func winOf(a *app.App) *winState {
	if s, ok := a.W.View.(*winState); ok {
		return s
	}
	s := &winState{}
	s.outList.FollowEnd = true // 输出栏跟着最新一条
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

// termStrip 是仓库 r 的底栏终端标签条的滚动状态。
func (v *wsView) termStrip(r *app.Repo) *wui.ScrollState {
	if v.termStrips == nil {
		v.termStrips = map[*app.Repo]*wui.ScrollState{}
	}
	s := v.termStrips[r]
	if s == nil {
		s = &wui.ScrollState{}
		v.termStrips[r] = s
	}
	return s
}

// tabStrip 是编辑器组 g 的标签条的滚动状态。
func (v *wsView) tabStrip(g *app.Group) *wui.ScrollState {
	if v.tabStrips == nil {
		v.tabStrips = map[*app.Group]*wui.ScrollState{}
	}
	s := v.tabStrips[g]
	if s == nil {
		s = &wui.ScrollState{}
		v.tabStrips[g] = s
	}
	return s
}

// listReq 照做应用对列表 l 的请求（app.ListDo）：built 为假时在建列表之前调（滚动），为真时在建好之后调（扩选，再画一帧）。
func listReq(a *app.App, c *wui.Context, l app.ListID, ls *wui.ListState, built bool) {
	r, ok := a.TakeListReq(l, built)
	if !ok {
		return
	}
	switch r.Op {
	case app.ScrollIntoView:
		ls.ScrollIntoView(r.Row)
	case app.ScrollStart:
		ls.ScrollTo(r.Row, wui.Start)
	case app.ScrollCenter:
		ls.ScrollTo(r.Row, wui.Center)
	case app.ExtendTo:
		ls.ExtendTo(r.Row)
		c.AnimationFrame()
	}
}
