package ui

import (
	"slices"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/workspace"
)

// winState 是 ui 自己的每窗口状态，挂在 a.W.View 上（app 不看）：几个窗口在主线程上轮流画，放在包级变量里会被
// 各个窗口改来改去。
//
// 只跟着一个元素走的状态（悬停、展开着、按到一半）不放在这里：视图只建一次，写成建它的那个函数里的变量或信号就行。
// 这里和 wsView、repoView、groupView 里的，是元素没了还要记着的（关了再开的侧栏滚到哪），或者几处要一起看的。
type winState struct {
	hook   *winHook // 窗口的接头（live.go），View 装上
	mdIdle mdIdle   // 开着几个 Markdown 预览（mdpreview.go）
	// bareStart 让起始页画成空的（测试的开关，newUI 置上：起始页上的文件名、"工作树"这些字不和侧栏、右栏里的撞，
	// Tester 按字找元素；测起始页的测试自己关掉）
	bareStart bool
	room      workspace.PanelRoom // 面板拖条现在最多能拖到多大（fitWindow）
	out       *wui.ScrollState    // 底栏的输出滚到哪
	// ws 是跟着工作区的那部分：换了工作区（a.Ws 变了）重来
	ws wsView
}

// wsView 是 ui 自己的、跟着窗口里当前工作区的状态。
type wsView struct {
	of      *app.Workspace
	scrolls map[app.ListID]*wui.ScrollState // 各个列表滚到哪：换页、收起侧栏再回来还在那里
	repos   map[*app.Repo]*repoView         // 按仓库的（prune 去掉没了的）
	groups  map[*app.Group]*groupView       // 按编辑器组的（prune 去掉没了的）

	tree *fileTree // 建着的文件树，没有是 nil

	probs probView // 问题页
}

// winOf 是窗口 w 的 winState，第一次用时建。
func winOf(w *app.Window) *winState {
	if s, ok := w.View.(*winState); ok {
		return s
	}
	s := &winState{out: wui.NewScrollState()}
	*w.ViewSlot() = s
	return s
}

// wsOf 是窗口 w 上工作区 space 的 wsView；工作区换了时先清空。
func wsOf(w *app.Window, space *app.Workspace) *wsView {
	s := winOf(w)
	if s.ws.of != space {
		s.ws = wsView{of: space, probs: probView{errsOnly: wui.NewSignal(false), cur: wui.NewSignal(probKey{}), was: -1}}
	}
	return &s.ws
}

// repoView 是一个仓库在界面上的视图状态。
type repoView struct {
	strip *wui.ScrollState // 底栏终端标签条的横向滚动
	hist  *wui.ScrollState // 右栏历史滚到哪
}

// groupView 是一个编辑器组在界面上的视图状态。
type groupView struct {
	strip *wui.ScrollState // 标签条的横向滚动
}

// scroll 是列表 l 的滚动位置。
func (v *wsView) scroll(l app.ListID) *wui.ScrollState {
	return keep(&v.scrolls, l, wui.NewScrollState)
}

// repo 是仓库 r 的视图状态。
func (v *wsView) repo(r *app.Repo) *repoView {
	return keep(&v.repos, r, func() *repoView { return &repoView{strip: wui.NewScrollState(), hist: wui.NewScrollState()} })
}

// group 是编辑器组 g 的视图状态。
func (v *wsView) group(g *app.Group) *groupView {
	return keep(&v.groups, g, func() *groupView { return &groupView{strip: wui.NewScrollState()} })
}

// keep 是 (*m)[k]，没有时用 mk 建一个放进去。
func keep[K comparable, V any](m *map[K]*V, k K, mk func() *V) *V {
	if v := (*m)[k]; v != nil {
		return v
	}
	if *m == nil {
		*m = map[K]*V{}
	}
	v := mk()
	(*m)[k] = v
	return v
}

// prune 去掉已经不在工作区里的仓库、编辑器组的视图状态（每次跳之前）：不然移走的仓库、收掉的组一直被留着。
func (v *wsView) prune(repos []*app.Repo, gs []*app.Group) {
	for r := range v.repos {
		if !slices.Contains(repos, r) {
			delete(v.repos, r)
		}
	}
	for g := range v.groups {
		if !slices.Contains(gs, g) {
			delete(v.groups, g)
		}
	}
}
