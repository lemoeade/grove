package app

import (
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/workspace"
)

// 控件绑定：立即模式的控件每帧要一个地址不变的值来改——输入框改字、开关切换、列表随键盘和点击改选中——
// 这些值是应用的状态，界面从这里（和 SearchInputs）拿它们的指针交给控件，改完调对应的"变了"方法
// （SearchEdited、HistQueryChanged、SetFilter…）。别的改动都走有名字的方法，界面不直接给应用的字段赋值。

// ListSel 是列表 l 选中的行（-1 为无）；ListHistory 是仓库 r 的，别的列表不看 r。
func (a *App) ListSel(l ListID, r *Repo) *int {
	switch l {
	case ListFiles:
		return a.Ws.Tree.selRef()
	case ListChanges:
		return a.Ws.Git.selRef()
	case ListHistory:
		return HistOf(r).selRef()
	case ListAllHist:
		return a.Ws.Hist.allSelRef()
	case ListLocal:
		return a.Ws.Hist.localSelRef()
	case ListProblems:
		return a.Ws.Probs.SelRef()
	case ListPalette:
		return a.Ws.Palette.selRef()
	case ListSearch:
		return a.Ws.Search.selRef()
	}
	panic("app: ListSel: 不认识的列表")
}

// HistQueryInput 是右栏历史搜索框里的字（变了调 HistQueryChanged）。
func (a *App) HistQueryInput() *string { return a.Ws.Hist.queryRef() }

// Panel 是一块能拖着改大小的面板（侧栏、底栏、右边的终端、右栏）。
type Panel int

const (
	PanelSidebar Panel = iota + 1 // 侧栏宽
	PanelBottom                   // 底栏高
	PanelTerm                     // 终端放在右边时的宽
	PanelRight                    // 右栏宽
)

// PanelSize 是面板 p 的大小（拖条绑着它，拖完调 MarkDirty）；还没定过（0）时先定成 def。
func (a *App) PanelSize(p Panel, def float32) *float32 {
	var v *float32
	switch p {
	case PanelSidebar:
		v = &a.W.Lay.SidebarW
	case PanelBottom:
		v = &a.W.Lay.BottomH
	case PanelTerm:
		v = &a.W.Lay.TermW
	case PanelRight:
		v = &a.W.Lay.RightW
	default:
		panic("app: PanelSize: 不认识的面板")
	}
	if *v == 0 {
		*v = def
	}
	return v
}

// Share 是编辑器组拆分的两半里 A 占的比例（拖缝绑着它）；不在 (0, 1) 里时先放回一半。
func (n *EdNode) Share() *float32 {
	if n.Ratio <= 0 || n.Ratio >= 1 {
		n.Ratio = 0.5
	}
	return &n.Ratio
}

// Share 是终端分屏的两半里 A 占的比例，同 EdNode.Share。
func (n *TermNode) Share() *float32 {
	if n.Ratio <= 0 || n.Ratio >= 1 {
		n.Ratio = 0.5
	}
	return &n.Ratio
}

// SettingsInput 是设置页改的那份设置：只交给 workspace 设置表的 Set、Settings 有名字的方法去改（改完调 SettingsChanged）。
func (a *App) SettingsInput() *workspace.Settings { return &a.W.Shared.Settings }

// ViewSlot 是界面挂自己每窗口状态的地方（应用不看里面是什么）。
func (w *Window) ViewSlot() *any { return &w.View }

// CredInputs 是凭据框绑到控件上的几项。
type CredInputs struct{ User, Pass, Answer *string }

// Inputs 是凭据框 q 的输入框。
func (q *CredReq) Inputs() CredInputs { return CredInputs{&q.User, &q.Pass, &q.Answer} }

// CloneInputs 是克隆框绑到控件上的几项（目录名每帧由 Sync 跟着地址推）。
type CloneInputs struct {
	URL, Parent, Name *string
	Sub               *bool
}

// Inputs 是克隆框 d 的输入框和开关。
func (d *CloneDialog) Inputs() CloneInputs { return CloneInputs{&d.URL, &d.Parent, &d.Name, &d.Sub} }

// NameInput 是新建分支框里的分支名。
func (b *BranchDialog) NameInput() *string { return &b.Name }

// RefInputs 是分支 / 标签 / 远程框绑到控件上的几项。
type RefInputs struct {
	Name, Text *string
	Also       *bool
}

// Inputs 是 d 的输入框和开关。
func (d *RefDialog) Inputs() RefInputs { return RefInputs{&d.Name, &d.Text, &d.Also} }

// WtInputs 是工作树框绑到控件上的几项（分支名、已有分支变了调 WtDirFollow，目录改了调 WtDirEdited）。
type WtInputs struct {
	Name, Existing, Dir, Reason *string
	OpenAfter, DeleteBranch     *bool
}

// Inputs 是 d 的输入框、选择框和开关。
func (d *WorktreeDialog) Inputs() WtInputs {
	return WtInputs{&d.Name, &d.Existing, &d.Dir, &d.Reason, &d.OpenAfter, &d.DeleteBranch}
}

// 界面读的几份状态：画的函数拿它们的指针，不拿整个 App（ui 写 app 的字段照样被 arch 的 ui/state-writes 数出来）。

// Settings 是这个窗口用的设置（进程共享的那份）。
func (w *Window) Settings() *workspace.Settings { return &w.Shared.Settings }

// Layout 是这个窗口的布局。
func (w *Window) Layout() *workspace.Panels { return &w.Lay }

// Hooks 是这个窗口和系统打交道的接缝（测试里换掉的那份）。
func (w *Window) Hooks() *Host { return &w.Host }

// FromMain 是 main 给的钩子（设置和关于窗口、日志目录、上次崩溃）。
func (w *Window) FromMain() MainHooks { return w.Main }

// TreeState 是文件树模块的状态。
func (ws *Workspace) TreeState() *TreeState { return &ws.Tree }

// HistState 是右栏历史面板的状态。
func (ws *Workspace) HistState() *HistPanel { return &ws.Hist }

// PaletteView 是命令面板的状态。
func (ws *Workspace) PaletteView() *PaletteState { return &ws.Palette }

// SearchView 是侧栏搜索的状态。
func (ws *Workspace) SearchView() *SearchState { return &ws.Search }

// NetView 是抓取 / 拉取、克隆这些网络活儿的状态。
func (ws *Workspace) NetView() *NetJobs { return &ws.Net }

// GitView 是 Git 栏的状态。
func (ws *Workspace) GitView() *GitPanel { return &ws.Git }

// ProbView 是检查报的问题。
func (ws *Workspace) ProbView() *problems.State { return &ws.Probs }
