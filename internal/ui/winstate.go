package ui

import (
	"slices"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/uikit"
	"github.com/lemoeade/grove/internal/workspace"
)

// winState 是 ui 自己的每窗口状态，挂在 a.W.View 上（app 不看）：几个窗口在主线程上轮流画，放在包级变量里会被
// 各个窗口改来改去。
type winState struct {
	// 测试的开关（平常都是零值）：bareStart 让起始页画成空的（newUI 置上：起始页上的文件名、"工作树"这些字不和侧栏、
	// 右栏里的撞，Tester 按字找元素；测起始页的测试自己关掉）；beforeFrame 不是 nil 时每一帧建界面之前先调它（这时
	// Tester.Image 还是上一帧画的，要看每一帧的测试在这里取像素）；mdPass 不是 nil 时预览每帧重排之前拿上一帧排出的
	// 块调它（Tester 一次 Frame 连跑几帧，只看最后一帧看不出中间闪了一下）。
	bareStart   bool
	beforeFrame func()
	mdPass      func(v *mdView)
	// mdThemes 是这个窗口里 Markdown 预览用过的排版主题（mdTheme 记的，同一个主题、字体给同一个指针）。
	mdThemes map[mdThemeKey]*markdown.Theme

	// sigH 是上次量到的签名卡片高度：卡片上一帧没画（刚开、或被补全列表挤掉）时拿它估放不放得下，
	// 免得按太小的估计画出来、下一帧又放不下收掉，来回闪
	sigH float32
	// startRows 是这一帧起始页上已经画了几行（startRow 数，FocusBind 的值）
	startRows int
	// outList 是底栏的输出列表（跟着最新一条；输出跟着窗口，换工作区不清）
	outList wui.ListState
	// lastBar 是上一帧的 c.TitleBar()（红绿灯占的位置变了记日志用）
	lastBar wui.TitleBar
	// room 是这一帧面板拖条最多能拖到多大（root 开头按窗口大小算，fitPanels）
	room workspace.PanelRoom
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
	fileList    wui.ListState // 文件树
	changeList  wui.ListState // Git 栏：所有仓库的变更，一个仓库一段
	gitChose    bool          // Git 栏：正按着的这一下换了选中（松开时那一行报的单击不算"点已经选着的那行"，见 gitFrame.again）
	histList    wui.ListState // 右栏当前仓库的历史
	allHist     wui.ListState // 右栏"所有仓库"视图
	localList   wui.ListState // 右栏的本地历史
	probList    wui.ListState // 底栏的问题列表
	searchList  wui.ListState // 侧栏搜索结果
	paletteList wui.ListState // 命令面板
	histField   wui.Handle    // 右栏历史的搜索框
	searchField wui.Handle    // 侧栏搜索框
	replField   wui.Handle    // 侧栏搜索的替换框
	multiQ      bool          // 搜索框是多行的：⇧⏎ 换过行，清空之前一直是
	multiR      bool          // 替换框是多行的
	caretQ      int           // 换成多行的框那一帧把搜索框的光标放在第几个字后面，加 1（0 是不放）
	caretR      int           // 替换框的，同上
	histFind    bool          // 右栏历史头部的搜索框展开着（点放大镜开，Esc 收起）
	// 命令面板：开着（上一帧画了，用来认出刚打开）和指针上一帧在面板里的位置——鼠标真的动了，选中才跟到指针下面那行；
	// 面板开在不动的指针下面、上下键移走选中、滚轮滚列表时都不算动
	palShown         bool
	palPtrX, palPtrY float32
	palPtrIn         bool
	searchHover      int                       // 这一帧指针所在的搜索结果行，用来区分点击和键盘移动
	repos            map[*app.Repo]*repoView   // 按仓库的（prune 去掉没了的）
	groups           map[*app.Group]*groupView // 按编辑器组的（prune 去掉没了的）
	renameLife       inputLife                 // 终端标签改名的输入框
	editLife         inputLife                 // 文件树里新建 / 重命名的输入框
	startFocus       int                       // 起始页（没打开文件时的编辑区）上键盘在第几行（从 1 数，0 为不在起始页上）；↑↓ 改它
	refactorDoc      *docs.Doc                 // refactorList 是哪个重构预览的（换了预览就从头来）
	refactorList     wui.ListState             // 重构预览左边的文件列表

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

// winOf 是窗口 w 的 winState，第一次用时建。
func winOf(w *app.Window) *winState {
	if s, ok := w.View.(*winState); ok {
		return s
	}
	s := &winState{}
	s.outList.FollowEnd = true // 输出栏跟着最新一条
	*w.ViewSlot() = s
	return s
}

// wsOf 是窗口 w 上工作区 space 的 wsView；工作区换了时先清空。
func wsOf(w *app.Window, space *app.Workspace) *wsView {
	s := winOf(w)
	if s.ws.of != space {
		s.ws = wsView{of: space}
	}
	return &s.ws
}

// repoView 是一个仓库在界面上的视图状态。
type repoView struct {
	strip     wui.ScrollState // 底栏终端标签条的横向滚动
	termShown int             // 上次滚到看得见的终端标签的 Num：换了当前标签才再滚一次（记编号不记指针，关掉的标签连同回看不被留着）
}

// groupView 是一个编辑器组在界面上的视图状态。
type groupView struct {
	strip    wui.ScrollState // 标签条的横向滚动
	tabShown *docs.Doc       // 标签条上一次滚进视图的当前标签：当前标签换了就再滚一次
	hadFocus bool            // 上一帧键盘在不在这组里：键盘进来的那一帧把它当成有键盘的组
}

// repo 是仓库 r 的视图状态。
func (v *wsView) repo(r *app.Repo) *repoView {
	if v.repos == nil {
		v.repos = map[*app.Repo]*repoView{}
	}
	s := v.repos[r]
	if s == nil {
		s = &repoView{}
		v.repos[r] = s
	}
	return s
}

// group 是编辑器组 g 的视图状态。
func (v *wsView) group(g *app.Group) *groupView {
	if v.groups == nil {
		v.groups = map[*app.Group]*groupView{}
	}
	s := v.groups[g]
	if s == nil {
		s = &groupView{}
		v.groups[g] = s
	}
	return s
}

// prune 去掉已经不在工作区里的仓库、编辑器组的视图状态（每帧开头一次）：不然移走的仓库、收掉的组连同它们的文档一直被留着。
// 组里关掉了的标签也不再记着（tabShown）：底栏最大化时编辑区不画，标签条没机会换成新的当前标签。
func (v *wsView) prune(repos []*app.Repo, gs []*app.Group, groupDocs func(g *app.Group) ([]*docs.Doc, int), refactorSel func(d *docs.Doc) *int) {
	if len(v.repos) > len(repos) {
		for r := range v.repos {
			if !slices.Contains(repos, r) {
				delete(v.repos, r)
			}
		}
	}
	if len(v.groups) > len(gs) {
		for g := range v.groups {
			if !slices.Contains(gs, g) {
				delete(v.groups, g)
			}
		}
	}
	for g, gv := range v.groups {
		if gv.tabShown != nil {
			if ds, _ := groupDocs(g); !slices.Contains(ds, gv.tabShown) {
				gv.tabShown = nil
			}
		}
	}
	if v.refactorDoc != nil && refactorSel(v.refactorDoc) == nil { // 预览关了：别留着那个文档
		v.refactorDoc, v.refactorList = nil, wui.ListState{}
	}
}

// listReq 照做应用对列表 l 的请求（app.ListDo）：built 为假时在建列表之前调（滚动），为真时在建好之后调（扩选，再画一帧）。
func listReq(takeListReq func(l app.ListID, built bool) (app.ListReq, bool), c *wui.Context, l app.ListID, ls *wui.ListState, built bool) {
	r, ok := takeListReq(l, built)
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

// inputLife 是一个就地输入框（文件树里的名字、终端标签改名）从出现到收起的界面状态：of 换了（开始了新的一次）就重来。
type inputLife struct {
	edit    any
	started bool // 输入框建过了（第一帧给它键盘、选好要改的那段）
	focused bool // 输入框拿到过键盘（之后丢了键盘就是点到别处去了）
}

// of 是这一次输入（x 是应用里那次编辑的指针）的状态。
func (l *inputLife) of(x any) *inputLife {
	if l.edit != x {
		*l = inputLife{edit: x}
	}
	return l
}
