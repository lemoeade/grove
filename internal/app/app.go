// Package app 是应用状态机：工作区、当前仓库、三个区域的开关、命令注册表（菜单栏、
// 窗口快捷键、工具提示里的快捷键都从它生成）、持久化和后台任务。
//
// 界面（internal/ui）只读这里的状态、通过这里的方法和命令改状态；后台 goroutine
// 只经 App.Update 回主线程。读仓库状态都是只读的 git 命令；会改仓库的操作和保存文件
// 只在用户明确点了按钮、菜单或按了快捷键后才做。
package app

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

// StaleAfter 之后再切到一个没在监听的仓库，就顺手在后台重读一次它的状态。
const StaleAfter = 5 * time.Second

// Repo 是工作区里的一个仓库（internal/repo）：git 状态、工作树、写命令的队列、后台读的记账。
// 各模块按仓库记的状态是仓库上的挂件，由模块的访问函数取：PanelOf（Git 栏的段）、HistOf（历史）、
// TreeOf / FilesOf（文件树）、TermsOf（终端）、rebaseOf（交互式变基）。
type Repo = repo.Repo

// Worktree、WtInfo、Op 是 repo 里的（ui 照旧写 app.Worktree 这些）。
type (
	Worktree = repo.Worktree
	WtInfo   = repo.WtInfo
	Op       = repo.Op
)

// ConfirmReq 是等用户确认的一步会改仓库或丢数据的操作。
type ConfirmReq struct {
	Title, Message, Button string
	Danger                 bool // 删掉、丢掉、改写别人看得到的东西：红的警告图标和红按钮（AskDanger）
	Fn                     func()
}

// 底栏的标签。
const (
	BottomTerminal = iota
	BottomOutput
	BottomProblems // 检查报的问题（internal/app/problems）
)

// SetBottomTab 换到底栏的标签 which（终端、输出、问题）。
func (a *App) SetBottomTab(which int) { a.W.BottomTab = which }

// Window 是跟着窗口（和进程）走、换工作区不变的状态：mygo 窗口、主线程回调、渲染器、系统接口（测试换掉）、输出栏、
// 还没看完的提示。后台 goroutine、计时器、终端回调也别读 a.Update / a.Win，在主线程上先取出来（up := a.Update）再带进去。
type Window struct {
	Win        *mygo.Window
	Update     func(fn func()) // 在主线程上跑 fn、再 Changed；窗口建好后经 SetUpdate 接上 Win.Update，测试里由测试驱动
	beat       func()          // 应用的状态可能变了，界面重读一遍（ui.View 装上；窗口还没画、测试里没有界面时是 nil）
	HasMenu    bool            // 有菜单栏（测试里没有）
	Windows    *Windows        // 开着的所有窗口（windows.go）；测试里多半没有，只有这一个
	Slot       int             // 窗口的槽位（1 起，见 StateKey）；没有注册表时是 0
	Rend       *render.Renderer
	RenderOpen func() (render.Backend, error)
	StateDir   string // state.json 在这里；空则不保存
	// Shared 是 state.json 里跟着进程走的那份（设置、最近的表、提交信息和搜索历史……）：有注册表时各窗口指着同一份
	Shared *workspace.Shared
	// Lay 是这个窗口的布局（三栏开关和大小、侧栏的页、diff 和右栏历史的看法）：换工作区时换成那个工作区记的
	Lay workspace.Panels
	// View 是 ui 包自己的每窗口状态（ui.winState）：app 不看，只替它挂着
	View      any
	after     []func()    // AfterFrame 排的、这一帧画完再做的事（frame.go）
	ticked    []*docs.Doc // 这一帧 BeginFrame 同步过的标签（EndFrame 看半路换没换）
	focus     focusState  // 还没被界面拿走的焦点请求和它什么时候说的（focus.go）
	save      saveState   // state.json 的存盘排没排着、上一次是什么时候
	Host      Host        // 和系统打交道的窗口级接缝：废纸篓、访达、浏览器、快速查看、打开 / 存储面板、钟（测试里换掉）
	Main      MainHooks   // main 给的：设置和关于窗口、日志目录、上次崩溃（测试里多半没有）
	dialogs   []Dialog    // 叠着的对话框，从下到上（dialogs.go）
	Output    []LogEntry
	BottomTab int
	Proc      *Process         // 和系统打交道的接缝（剪贴板、termd、语言服务器、更新），System 的副本；测试换自己这份
	ownStore  *workspace.Store // 没有注册表时自己的 Store（store）
	lastPane  int              // 最后发出去的终端格号（TermPane.ID）：整个窗口唯一，换工作区也接着数，输出标签按它找格
}

// Host 是窗口和系统打交道的接缝：默认走 mygo.Shell / mygo.Dialog / time.Now / ps，测试里换成记录的版本，
// 不开真的访达、浏览器、面板。
type Host struct {
	Trash      func(path string) error                        // 移到废纸篓；默认 mygo.Shell.TrashItem，测试里换掉
	InFinder   func(path string)                              // 在访达里显示；默认 mygo.Shell.ShowItemInFolder，测试里换掉
	OpenURL    func(url string) error                         // 用系统浏览器 / 邮件开网址；默认 mygo.Shell.OpenExternal，测试里换掉
	Preview    func(path string) error                        // 系统的"快速查看"（访达里按空格的那个面板）；默认 mygo.Shell.PreviewItem，测试里换掉
	OpenDialog func(mygo.OpenDialogOptions) ([]string, error) // 系统的打开面板；默认 mygo.Dialog.Open，测试里换掉
	SaveDialog func(mygo.SaveDialogOptions) (string, error)   // 系统的存储面板（导出设置）；默认 mygo.Dialog.Save，测试里换掉
	ShowPath   func(path string) error                        // 用访达 / 默认程序打开目录或文件（关于窗口的日志目录、许可）；默认 mygo.Shell.OpenPath，测试里换掉
	clock      func() time.Time                               // 测试换的钟；nil 为 time.Now
	front      func() bool                                    // 测试换的"窗口在最前面"；nil 为问 mygo 窗口
	fgJobs     func([]int) map[int]string                     // 测试换的前台命令；nil 为 ps
	cwds       func([]int) map[int]string                     // 测试换的 shell 目录；nil 为 lsof（procCwds）
}

// MainHooks 是 main 给窗口的：外观和语言、设置 / 关于窗口、日志目录和上次崩溃。测试里多半是零值。
type MainHooks struct {
	OnSettings   func(s *workspace.Settings) // 外观和语言交给窗口（main 里给；测试里没有）
	OpenSettings func()                      // 打开设置窗口（⌘,；main 里给）
	OpenAbout    func()                      // 打开关于窗口（main 里给）
	SettingsWin  *mygo.Window                // 开着的设置窗口（main 里给，导出 / 导入的面板挂在它上面）；没开、测试里为 nil
	LogDir       string                      // 崩溃和错误日志的目录（main 里给；测试里空）
	LastCrash    string                      // 上次崩溃留下的日志（main 里给），没有为空
}

// App 是一个窗口的状态：跟着窗口走的（W）和这个窗口开着的工作区（Ws）。用的时候写明是哪一份（a.Ws.Repos、
// a.W.Update），看得出东西活多久；换工作区（switchTo）只换 Ws 指针，W 留着。
type App struct {
	W  *Window    // 跟着窗口走的：窗口、输出栏、对话框、设置、布局……；换工作区时留着
	Ws *Workspace // 跟着工作区走的：仓库、标签、搜索、语言服务器……；换工作区时整个换掉
}

// Workspace 是一个打开的工作区的状态：仓库、标签、各面板的选中和缓存。换工作区时整个换新的。
type Workspace struct {
	life wsLife // 这个工作区活着的这段：后台活儿的 ctx、监听、启动计时

	lsps langclient.State // 编辑器的语言功能：登记的文档、悬停缓存、工作区符号索引、补全的词、代码片段……（langclient）

	WsPath   string
	WsRoots  []string // 工作区文件里的仓库
	Repos    []*Repo
	Selected int
	// Added、Hidden 是这个工作区用"添加仓库"加进来的仓库根、从列表移除的工作区仓库（存在它的会话里）
	Added, Hidden []string
	saved         *workspace.Session // 打开时 state.json 里这个工作区的会话（restoreTabs 照它重开标签）；没有为 nil

	Editor EditorState // 编辑器模块（tabs.go）：标签、编辑器组、走过的位置、就地看的改动、自动保存

	taskVer int // 哪个仓库的 Tasks 重扫了就加一（面板 "!" 跟着重算）

	// Git 栏（changes.go）
	Git GitPanel

	// 侧栏文件树（tree.go）
	Tree TreeState

	listReqs map[ListID]ListReq // 等着界面做的列表请求（lists.go）

	// 侧栏搜索页；快速打开和命令面板
	Search  SearchState
	Palette PaletteState

	Hist HistPanel // 右栏历史（history.go）：搜索框、"所有仓库"视图的选中、本地历史路径模式

	BottomMax bool // 底栏最大化着（bottommax.go，不持久；底栏关着时不算，看 BottomMaxed）

	// 禅模式（zen.go）

	// 底栏的终端（terminals.go）
	Zen  ZenMode   // 禅模式（zen.go）
	Quit QuitState // 退出或换工作区之前在问的（workspaces.go）
	Net  NetJobs   // 全部抓取 / 拉取、记住的凭据、正在跑的克隆

	Term Terminals // 终端模块的（terminals.go）

	// 对话框和提示
	Toast string // 下一帧要显示的 toast

	Probs problems.State // 检查报的问题（internal/app/problems）：所有仓库一起，换工作区时不带过去

	menuSig string
}

// wsLife 是一个工作区从打开到关掉的那些：Close 时取消 ctx、停监听。
type wsLife struct {
	ctx         context.Context // 挂在这个工作区上的后台活儿的 ctx（scope）：Close 时取消
	stop        context.CancelFunc
	watching    bool      // StartWatching 之后、Close 之前：新加的仓库也开监听
	lastRefresh time.Time // 上一次切回窗口时重读没监听的仓库（RefreshOnFocus）
	ready       *readyLog // 启动计时还在等的几步（ready.go），打过就是 nil
}

// New 读取自己的 state.json 和工作区（.code-workspace 或目录，见 workspaceRoots），建好仓库列表；
// wsPath 为空时开最近的工作区，没有（第一次用）或都打不开是空工作区。窗口、终端和状态读取由调用方启动。
// stateDir 为空就不保存。
func New(wsPath, stateDir string) (*App, error) {
	st := workspace.Default()
	if stateDir != "" {
		var err error
		if st, err = workspace.LoadState(stateDir); err != nil {
			log.Printf("读 %s: %v", workspace.StateFile, err)
		}
	}
	var roots []string
	failed := false
	if wsPath == "" {
		wsPath, roots, failed = startWorkspace(&st)
	} else {
		wsPath = absPath(wsPath)
		var err error
		if roots, err = workspaceRoots(wsPath); err != nil {
			return nil, err
		}
	}
	a := newApp(wsPath, roots, st, newWindow())
	a.W.StateDir = stateDir
	a.defaults()
	if failed {
		a.Ws.Toast = i18n.T("最近的工作区都打不开了")
	}
	return a, nil
}

// defaults 是窗口建好之前的 Update（直接跑）和系统的废纸篓、浏览器、访达、打开 / 存储面板。
func (a *App) defaults() {
	a.W.Update = func(fn func()) { fn() }
	a.W.Host.Trash, a.W.Host.OpenURL, a.W.Host.ShowPath, a.W.Host.InFinder = mygo.Shell.TrashItem, mygo.Shell.OpenExternal, mygo.Shell.OpenPath, mygo.Shell.ShowItemInFolder
	a.W.Host.Preview = mygo.Shell.PreviewItem
	a.W.Host.OpenDialog, a.W.Host.SaveDialog = mygo.Dialog.Open, mygo.Dialog.Save
}

// SetUpdate 让 Update 经 up（Win.Update、测试的队列）回主线程，跑完 fn 就 Changed。
func (w *Window) SetUpdate(up func(fn func())) {
	w.Update = func(fn func()) { up(func() { fn(); w.Changed() }) }
}

// Changed 说应用的状态可能变了：界面攒到这个事件处理完，一起重读（ui/live.go）。只在主线程上调。
func (w *Window) Changed() {
	if w.beat != nil {
		w.beat()
	}
}

// OnChanged 装上 Changed 叫的那一个（ui.View；nil 拆掉），返回原来的：测试包一层数次数。
func (w *Window) OnChanged(fn func()) (was func()) {
	was, w.beat = w.beat, fn
	return was
}

// newWindow 是一个还没接上 mygo 窗口的 Window。
func newWindow() *Window { return &Window{Proc: newProcess()} }

// Blank 是没有工作区、没有窗口的 App，字段都是零值（Shared 是空的一份；只要设置、命令表、主题的测试用）。
func Blank() *App {
	a := &App{W: newWindow(), Ws: newWorkspace()}
	a.W.Shared = &workspace.Shared{}
	return a
}

// newWorkspace 是一个零值的 Workspace，带着自己的 ctx。
func newWorkspace() *Workspace {
	w := &Workspace{}
	w.Tree.initChosen()
	w.Git.initChosen()
	w.life.ctx, w.life.stop = context.WithCancel(context.Background())
	return w
}

// wsScope 是挂在 a 现在的工作区上的后台活儿：换工作区、关窗口（Close）之后作废。在主线程上取。
func wsScope(a *App) core.Scope { return core.Scope{Ctx: a.Ws.life.ctx, Up: a.W.Update} }

// repoScope 是挂在仓库 r 上的后台活儿：r 移除、换工作区、关窗口之后作废。在主线程上取。
func repoScope(a *App, r *Repo) core.Scope { return core.Scope{Ctx: r.Ctx(), Up: a.W.Update} }

// keepScope 是不作废的后台活儿：只回主线程，不随仓库、工作区取消（写操作做完照样要记日志、报错，
// 结果里有要收拾的连接，或者 apply 自己会认出过期）。要取消 work 的在 work 里用自己的 ctx。在主线程上取。
func keepScope(a *App) core.Scope { return core.Scope{Up: a.W.Update} }

// newApp 是窗口 w 里工作区 wsPath（仓库 roots）刚打开的样子：仓库列表、上次的当前仓库和展开状态、布局。
// 加进来和移除的仓库按工作区记在会话里；会话里没有的（老版本的 state.json）用 st 顶层的。
// wsPath 为空是空工作区：没有仓库，也没有会话。
func newApp(wsPath string, roots []string, st workspace.State, w *Window) *App {
	a := &App{W: w, Ws: newWorkspace()}
	a.Ws.WsPath, a.Ws.WsRoots = wsPath, roots
	a.W.Shared, a.W.Lay = st.Shared, st.Panels
	if w.Windows == nil && w.ownStore == nil {
		w.ownStore = workspace.NewStore("", st) // 没有注册表（测试）：别的工作区的会话从这份接着存
	}
	a.Ws.Added, a.Ws.Hidden = slices.Clone(st.Added), slices.Clone(st.Hidden) // 老版本顶层的（那时不分工作区）
	a.Ws.Editor.init()
	a.Ws.Git.init(st.Settings.ShowWorktrees, st.Settings.ShowStashes)
	a.Ws.Tree.init(st.Settings.Exclude)
	a.Ws.Probs.Init()
	a.Ws.Hist.init()
	a.Ws.Search.init()
	a.Ed().Editors()
	if wsPath == "" {
		return a
	}
	a.Tree().loadWsSettings()
	a.Ws.saved = st.Sessions[a.Space().sessionKey()]
	if s := a.Ws.saved; s != nil && (s.Added != nil || s.Hidden != nil) {
		a.Ws.Added, a.Ws.Hidden = slices.Clone(s.Added), slices.Clone(s.Hidden)
	}
	if s := a.Ws.saved; s != nil && s.Panels != nil {
		a.W.Lay = *s.Panels // 这个工作区自己的布局；没记过的沿用 st 顶层的（最近一次的）
		a.W.Lay.Clamp()
	}
	for _, root := range roots {
		if !slices.Contains(a.Ws.Hidden, root) {
			a.Ws.Repos = append(a.Ws.Repos, repo.New(root))
		}
	}
	for _, root := range a.Ws.Added {
		if a.RepoFor(root) == nil {
			a.Ws.Repos = append(a.Ws.Repos, repo.New(root))
		}
	}
	if s := a.Ws.saved; s != nil {
		a.Space().restoreTree(s)
	} else if r := a.Ws.Current(); r != nil {
		a.Tree().expandRepo(r)
	}
	return a
}

// Start 重新打开上次的标签并在后台读状态；窗口建好之后调。终端第一次要显示时才启动（terminals.go）。
func (a *App) Start() {
	a.Prefs().startKeybindings()
	a.Repos().startReadyLog()
	a.Space().restoreTabs()
	a.Repos().RefreshAll(WhyOpen)
	a.Repos().StartWatching()
	for _, r := range a.Ws.Repos {
		if a.Tree().repoExpanded(r) {
			a.Tree().EnsureFiles(r)
		}
	}
	a.Space().noteWs() // 会存一次：标签放回去之后再存，不然会话里的标签就丢了
	a.Hist().startLocalHistory()
}

// Close 关掉所有终端和文件监听、取消还在跑的 git 命令、停掉还没搜完的搜索、作废标签还在后台读的结果
// （窗口关了之后、换工作区时）。
func (a *App) Close() {
	if a.Ws.life.stop != nil {
		a.Ws.life.stop()
	}
	for _, d := range a.Ed().LiveDocs() {
		d.Gen.Cancel()      // 读回来不再往关掉的窗口里放（换工作区以前单独作废，关窗口漏了）
		a.Ed().dropHunks(d) // 改动块的缓存是进程共用的：不留这个窗口的标签
	}
	a.Ed().stopAutoSave()
	a.LSP().LSPDetach()
	a.Term().stopAgents()
	a.Repos().stopWatching()
	a.Ws.Search.close()
	a.Ws.Hist.close()
	a.Ws.Tree.close()
	for _, r := range a.Ws.Repos {
		closeRepo(r, a.W.Proc)
	}
	a.Ws.Term.close(a.W.Proc)
	a.Ops().cancelClones()
}

// WsName 是工作区的名字：工作区文件去掉 .code-workspace，目录就是目录名。
func (ws *Workspace) WsName() string { return wsName(ws.WsPath) }

// saveState 是窗口存 state.json 的进度。
type saveState struct {
	queued bool      // MarkDirty 排了一次 Flush 还没跑
	at     time.Time // 上一次 Flush 的时刻：每拍的兜底存盘按它隔开（SpaceMod.saveTick，session.go）
}

// MarkDirty 记下 state.json 要重写：同一帧里改多少次只存一次（排进 a.Update，主线程下一轮跑到时 Flush）。
// 关窗口、退出、换工作区和要读 state.json 的测试直接调 Flush。别的窗口、别的进程马上要读的（设置、终端标签、最近的表）
// 才用得着它：只是会话变了（开关标签、展开目录、换当前仓库）不调也丢不了，每拍的兜底存盘（SpaceMod.saveTick）隔一会儿存一次。
func (a *App) MarkDirty() {
	if a.W.StateDir == "" || a.W.save.queued {
		return
	}
	if a.W.Update == nil {
		a.Flush()
		return
	}
	a.W.save.queued = true
	a.W.Update(func() {
		if a.W.save.queued {
			a.Flush()
		}
	})
}

// Flush 马上把布局、设置、几张最近的表和这个工作区现在的会话（标签、展开状态、仓库增删）写进 state.json，
// 排着的 MarkDirty 就不用再存了。
// 几个窗口共用一个 Store：别的工作区的会话留着，开着的窗口记进 windows；最近的工作区 / 文件、提交信息历史、设置
// 在 Shared 里，各窗口指着同一份，谁存都是最新的。布局（三栏开关和大小、diff 视图……）
// 也记进会话（按工作区），顶层的照写，是最近存的那个窗口的。
func (a *App) Flush() {
	a.W.save.queued = false
	a.W.save.at = a.Win().now()
	if a.W.StateDir == "" {
		return
	}
	_, err := a.store().Save(func(st *workspace.State) {
		n := a.state()
		n.Sessions, n.Windows = st.Sessions, st.Windows
		if a.Ws.WsPath != "" {
			if n.Sessions == nil {
				n.Sessions = map[string]*workspace.Session{}
			}
			n.Sessions[a.Space().sessionKey()] = a.Space().session()
			n.Added, n.Hidden = nil, nil // 记在会话里了（空工作区没有会话，老版本顶层的留着）
		}
		if a.W.Windows != nil {
			n.Windows = a.W.Windows.list(n.RecentWs)
		}
		*st = n
	})
	if err != nil {
		log.Printf("写 %s: %v", workspace.StateFile, err)
	}
}

// state 是这个窗口现在要存的那份 state.json（不含会话和窗口表）：Shared 的拷贝、布局（禅模式记进之前的三个面板）、
// 老版本顶层的仓库增删。
func (a *App) state() workspace.State {
	st := workspace.State{Shared: a.W.Shared, Panels: a.keptPanels(), Added: a.Ws.Added, Hidden: a.Ws.Hidden}
	if st.Shared == nil {
		st.Shared = &workspace.Shared{}
	}
	return st.Clone()
}

// keptPanels 是要记下的布局：禅模式不持久，记的是进之前的三个面板。
func (a *App) keptPanels() workspace.Panels {
	return a.Win().zenKept(a.W.Lay)
}

// store 是存 state.json 的 Store：几个窗口共用注册表的；没有注册表（测试）时是自己的，newApp 用读到的那份建，
// 换了目录时带着已有的会话重建。
func (a *App) store() *workspace.Store {
	if a.W.Windows != nil {
		return a.W.Windows.store
	}
	if a.W.ownStore == nil || a.W.ownStore.Dir() != a.W.StateDir {
		seed := a.state()
		if a.W.ownStore != nil {
			prev := a.W.ownStore.State()
			seed.Sessions, seed.Windows = prev.Sessions, prev.Windows
		}
		a.W.ownStore = workspace.NewStore(a.W.StateDir, seed)
	}
	return a.W.ownStore
}

// Current 是当前仓库；列表空的时候是 nil。
func (ws *Workspace) Current() *Repo {
	if len(ws.Repos) == 0 {
		return nil
	}
	if ws.Selected < 0 || ws.Selected >= len(ws.Repos) {
		return ws.Repos[0]
	}
	return ws.Repos[ws.Selected]
}

// repoOfPath 是磁盘路径 abs 所在的仓库和它在仓库里的路径（嵌套仓库 / 子模块取最深匹配的那个）。
func (ws *Workspace) repoOfPath(abs string) (*Repo, string) {
	var best *Repo
	var bestRel string
	for _, r := range ws.Repos {
		if rel, err := filepath.Rel(r.Root, abs); err == nil && rel != "." && !isUp(rel) {
			if best == nil || len(r.Root) > len(best.Root) {
				best, bestRel = r, filepath.ToSlash(rel)
			}
		}
	}
	return best, bestRel
}

// RepoFor 是根目录为 root 的仓库，没有为 nil。
func (a *App) RepoFor(root string) *Repo {
	if root == "" {
		return nil
	}
	for _, r := range a.Ws.Repos {
		if r.Root == root {
			return r
		}
	}
	return nil
}

// UseRepo 把当前仓库切到 r（终端、历史、标题栏的分支胶囊跟着它）：在 Git 栏、文件树、历史的
// "所有仓库"里点到一个仓库的东西时调。好久没读的仓库顺手重读；右栏开着就读它的历史。
func (a *App) UseRepo(r *Repo) {
	i := slices.Index(a.Ws.Repos, r)
	if i < 0 || i == a.Ws.Selected && a.Ws.Current() == r {
		return
	}
	a.Ws.Selected = i
	a.Hist().ClearLocalPath() // 本地历史的路径模式：切仓库就退出
	if !r.Loading && (!r.Loaded || !r.Watching() && time.Since(r.LoadedAt) > StaleAfter) {
		a.Repos().RefreshRepo(r, WhyOpen)
	}
	if a.W.Lay.RightBar {
		a.Hist().EnsureHistory(r)
	}
}

// SelectRepo 切到第 i 个仓库并在文件树里展开它（"仓库"菜单、文件树的仓库行、添加仓库之后）。
func (a *App) SelectRepo(i int) {
	if i < 0 || i >= len(a.Ws.Repos) {
		return
	}
	r := a.Ws.Repos[i]
	a.UseRepo(r)
	if a.Tree().expandRepo(r) {
		a.Tree().EnsureFiles(r)
	}
}

// JumpRepo 是 ⌘1–9：跳到第 i 个仓库，在文件树和 Git 栏里都展开它、滚到它那一段的开头。
func (a *App) JumpRepo(i int) {
	if i < 0 || i >= len(a.Ws.Repos) {
		return
	}
	r := a.Ws.Repos[i]
	a.SelectRepo(i)
	if !a.Git().GitOpen(r) {
		PanelOf(r).unfold()
	}
	if row := a.Git().GitRowOf(r); row >= 0 {
		a.Win().ListDo(ListChanges, ScrollStart, row)
	}
	if row := slices.IndexFunc(a.Tree().TreeRows(), func(tr TreeRow) bool { return tr.Root && tr.Repo == r }); row >= 0 {
		a.Win().ListDo(ListFiles, ScrollStart, row)
	}
}

// AnyLoading 是有没有仓库正在读状态。
func (ws *Workspace) AnyLoading() bool {
	return slices.ContainsFunc(ws.Repos, func(r *Repo) bool { return r.Loading })
}

// TotalChanges 是所有仓库的变更数。
func (ws *Workspace) TotalChanges() int {
	n := 0
	for _, r := range ws.Repos {
		n += r.Status.Count
	}
	return n
}

// Ask 让用户确认一步会改仓库或丢东西的操作；点了 button 才跑 fn。
func (a *App) Ask(title, message, button string, fn func()) {
	a.Win().ShowDialog(&ConfirmReq{Title: title, Message: message, Button: button, Fn: fn})
}

// AskDanger 是 Ask 的危险版：删分支 / 标签 / 远程、丢弃改动、重置 --hard、强制推送、移除工作树、中止变基 / 合并、丢弃贮藏这一类，
// 对话框是红的警告和红按钮；保存时盖掉磁盘上别人的改动、换编码丢掉没保存的、撤销 / 修改推送过的提交也是。
func (a *App) AskDanger(title, message, button string, fn func()) {
	a.Win().ShowDialog(&ConfirmReq{Title: title, Message: message, Button: button, Fn: fn, Danger: true})
}

// inRepo 给整个仓库范围的确认（丢弃全部、强制推送、重置、删分支……）的标题前加上“仓库名：”，工作区里只有一个仓库时不加。
// 菜单栏、命令面板里的 Git 命令作用于当前仓库（它跟着上一次点的仓库走），确认框得说清是哪一个（第一原则）。
func (a *App) inRepo(r *Repo, title string) string {
	if r == nil || len(a.Ws.Repos) < 2 {
		return title
	}
	return r.Name + i18n.Colon() + title
}

// Fail 在窗口里弹一个错误提示。
func (a *App) Fail(title string, err error) {
	al := &Alert{Err: true, Title: title, Msg: i18n.T(err.Error())} // 包里的固定错误（如 search.ErrEmpty）在表里
	// 认出了 git / ssh 的原话：先一句人话，原话的最后几行放下面；我们自己写的话（humanErr）不认
	var said humanErr
	if why := git.Explain(err.Error()); why != "" && !errors.As(err, &said) {
		al.Msg, al.Detail = why, tailLines(err.Error(), alertTail)
	}
	a.Win().dismissIf(func(d Dialog) bool { _, ok := d.(*Alert); return ok }) // 同时只一个出错提示：新的换掉旧的
	a.Win().ShowDialog(al)
}

// humanErr 是已经写给人看的错误（如取消后留下锁文件的那句），Fail 照原样显示、不拿 git.Explain 认。
type humanErr string

func (e humanErr) Error() string { return string(e) }

// alertTail 是出错框里 git 原话留几行。
const alertTail = 8

// tailLines 是 s 去掉空行和 git 的 hint: 行（上面那句人话说的就是它）后的最后 n 行。
func tailLines(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if l = strings.TrimRight(l, " \r"); strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "hint:") {
			keep = append(keep, l)
		}
	}
	if len(keep) > n {
		keep = keep[len(keep)-n:]
	}
	return strings.Join(keep, "\n")
}

// LogEntry 是输出栏里的一条：git 操作、⌘K 命令的结果。
type LogEntry struct {
	Time   time.Time
	Repo   string
	Title  string // 如 "$ git push" 或 "保存 a.txt"
	Text   string // 命令的输出，可以为空
	Failed bool
}

// maxLog 是输出栏最多留的条数，maxLogText 是每条最多留的字节数（多出的截掉，末尾记"…"）。
const (
	maxLog     = 500
	maxLogText = 64 << 10
)

// Log 往输出栏记一条。
func (a *App) Log(r *Repo, title, text string, failed bool) {
	if len(text) > maxLogText {
		text = strings.ToValidUTF8(text[:maxLogText], "") + "\n…"
	}
	e := LogEntry{Time: time.Now(), Title: title, Text: text, Failed: failed}
	if r != nil {
		e.Repo = r.Name
	}
	if failed { // 失败的也记进日志文件（crash 包把 log 接到 workbench.log）
		first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
		log.Printf("%s %s: %s", e.Repo, title, first)
	}
	a.W.Output = append(a.W.Output, e)
	if len(a.W.Output) > maxLog {
		a.W.Output = slices.Delete(a.W.Output, 0, len(a.W.Output)-maxLog)
	}
}
