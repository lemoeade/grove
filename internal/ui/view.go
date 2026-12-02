package ui

import (
	wui "github.com/egoist/mygo/ui"

	_ "github.com/egoist/mygo/locales/zh-Hans" // mygo 自己的文案（编辑器的查找条、跳行条，系统菜单）的简体中文

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// View 是窗口的内容：每帧从 App 的状态画出整个界面。
//
//	标题栏
//	侧栏 ┆ [主区（标签 + 编辑器 / Diff）] ┆ [右栏（历史）]
//	     ┆ [底栏（终端 / 输出）]          ┆
//	状态栏
//
// [ ] 是卡片，┆ 是露出材质的缝（拖着改大小）。
func View(a *app.App) func(c *wui.Context) {
	return func(c *wui.Context) { root(a, c) }
}

func root(a *app.App, c *wui.Context) {
	wsOf(a.W, a.Ws).prune(a.Ws.Repos, a.Ed().Groups(), a.Ed().GroupDocs, a.LSP().RefactorSel)
	t := c.Theme()
	applyAccent(a.W.Settings(), t)
	c.SetZoom(a.Prefs().ZoomFactor()) // 界面缩放（⌘= ⌘- ⌘0）：按窗口的，每个窗口自己设
	// mygo 自己建的菜单（编辑器的右键菜单、文本框和可选中文字的编辑菜单）和还没换成 Grove 菜单的 ContextMenu / Menu
	// 画在窗口里（issue #58），不和 Grove 画的菜单混着出系统菜单；菜单栏、程序坞菜单还是系统的
	c.SetMenuPresentation(wui.PopoverMenus)
	// Grove 菜单上一帧之后选了的项在建树之前执行（和系统菜单在下一帧建到那个元素时执行差不多）：换工作区、重搜这类
	// 换掉列表状态的动作要是在树建完以后做，这一帧的布局还拿着旧的列表
	chose := gmenuRunChoice(wsOf(a.W, a.Ws), c)
	for _, k := range app.WindowKeys() { // 窗口快捷键（没菜单栏时的那套，app/commands.go）
		c.OnShortcut(k.Mods, k.Key, func() { a.RunKey(k.Mods, k.Key) })
	}
	a.BeginFrame() // 菜单、自动保存、要画的编辑器标签的每帧同步（app/frame.go）
	for _, p := range [...]struct {
		p   app.Panel
		def float32
	}{{app.PanelSidebar, defaultSidebarW}, {app.PanelBottom, defaultBottomH}, {app.PanelTerm, defaultTermW}, {app.PanelRight, defaultRightW}} {
		a.PanelSize(p.p, p.def) // 没记过的先换成默认的，下面才好按窗口收
	}
	winOf(a.W).room = fitPanels(c.Root().Bounds(), a.W.Layout(), a.W.Shared.Settings.TermDock == "right")
	wui.Column(c).Fill().Children(func() {
		titleBar(a, c.Key("title"))
		mid := wui.Row(c).Grow(1).MinHeight(0).AlignItems(wui.Stretch)
		if vscode() { // VS Code：标题栏底下一道线（编辑器组贴着它，自己的上边线和它重合）
			line := vsLine(t)
			mid.Draw(func(p *wui.Painter, r wui.Rect) { p.Fill(wui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, line, 0) })
		}
		mid.Children(func() {
			if a.W.Lay.Sidebar {
				w := a.PanelSize(app.PanelSidebar, defaultSidebarW)
				sidebar(a, c.Key("sidebar"))
				resizer(c.Key("sideResize"), i18n.T("调整侧栏宽度"), true, true, w, workspace.SidebarMinW, winOf(a.W).room.Side, a.MarkDirty)
			}
			center(a, c.Key("center"))
		})
		statusBar(a, c.Key("status"))
	})
	gmenuView(wsOf(a.W, a.Ws), a.Win().RequestFocus, c, chose) // Grove 画的菜单（右键、按钮的）
	dialogs(a, c)
	if a.EndFrame() { // AfterFrame 排的事（要等列表画完的）做了、或者半路换了要画的标签：再画一帧
		c.Invalidate()
	}
	if m := a.TakeToast(); m != "" {
		c.Toast(m)
	}
	// 标题栏、侧栏、状态栏直接画在窗口底上，编辑器组、底栏、右栏是放在上面的卡片。窗口底默认是柔和底（底色上几团
	// 淡淡的颜色），可以是纯色，或者通透（整个窗口是一块材质，Vibrancy；系统不给材质时是纯色）。
	// 卡片换过主题会重设根的底色，所以放在最后（布局时才建的列表行换主题以后由 withTheme 设回窗口底）。
	switch {
	case softBackdrop(a.W.Settings(), c):
		c.Root().Background(rootBg(c, t)).Draw(func(p *wui.Painter, r wui.Rect) { paintBackdrop(p, r, t) })
	default:
		c.Root().Background(rootBg(c, t)).Draw(nil)
	}
}

// rootBg 是窗口根的底色：通透时透明，不然是 windowBg。
func rootBg(c *wui.Context, t *wui.Theme) wui.Color {
	if c.Vibrancy() {
		return wui.Transparent
	}
	return windowBg(t)
}

// center 是侧栏右边的卡片：编辑器组和它下面的底栏，最右是右栏；卡片之间、卡片和窗口边之间是 6 pt 的缝，
// 侧栏和卡片之间的缝是 root 里那个拖条；卡片底下的缝算在状态栏里（statusBar），底栏文字在卡片底边和窗口底边中间。
func center(a *app.App, c *wui.Context) {
	left, gap := float32(0), float32(cardGap)
	if vscode() { // VS Code 风格：卡片贴着标题栏、窗口右边，不留缝
		gap = 0
	}
	if !a.W.Lay.Sidebar {
		left = gap
	}
	row := wui.Row(c).Grow(1).MinWidth(0).AlignItems(wui.Stretch).Padding(gap, gap, 0, left)
	// 禅模式：窗口够宽时编辑器组最宽 ZenWidth、放在中间，两边露出窗口底；面板都关着时，连按两下没人接的 Esc 退出
	// （登记在叠层上：编辑器的取消、查找条、对话框先拿 Esc，见 app.ZenEsc）
	zen := a.Ws.Zen.On && c.Root().Bounds().W >= app.ZenWidth+2*app.ZenMargin
	if zen {
		row.Justify(wui.Center)
	}
	if a.Ws.Zen.On && !a.W.Lay.Sidebar && !a.W.Lay.RightBar && !a.W.Lay.BottomBar && row.OverlayShortcut(0, wui.KeyEscape) {
		a.Win().ZenEsc(c.Now())
	}
	row.Children(func() {
		right := a.W.Shared.Settings.TermDock == "right"
		maxed := a.Win().BottomMaxed() // 底栏最大化：不画主区和它旁边的拖条，底栏占掉那块地方
		if !(maxed && right) {
			col := wui.Column(c).Grow(1).MinWidth(0).MinHeight(0).AlignItems(wui.Stretch)
			if zen {
				col.MaxWidth(app.ZenWidth)
			}
			col.Children(func() {
				if !maxed {
					mainArea(a.W, a.Ws, a, a.Ed(), a.Git(), a.Hist(), a.LSP(), a.MD(), a.Ops(), a.Palette(), a.Prefs(), a.Repos(), a.Search(), a.Term(), a.Tree(), a.Win(), a.Wt(), c.Key("main"))
				}
				if a.W.Lay.BottomBar && !right {
					h := a.PanelSize(app.PanelBottom, defaultBottomH)
					if !maxed {
						resizer(c.Key("bottomResize"), i18n.T("调整底栏高度"), false, false, h, workspace.BottomMinH, winOf(a.W).room.Bottom, a.MarkDirty)
					}
					bottomBar(a, c.Key("bottom"))
				}
			})
		}
		if a.W.Lay.BottomBar && right { // 设置里把终端放在右边：底栏整个挪到主区右边
			w := a.PanelSize(app.PanelTerm, defaultTermW)
			if !maxed {
				resizer(c.Key("termResize"), i18n.T("调整终端宽度"), true, false, w, workspace.TermMinW, winOf(a.W).room.Term, a.MarkDirty)
			}
			bottomBar(a, c.Key("bottom"))
		}
		if a.W.Lay.RightBar {
			w := a.PanelSize(app.PanelRight, defaultRightW)
			resizer(c.Key("rightResize"), i18n.T("调整右栏宽度"), true, false, w, workspace.RightMinW, winOf(a.W).room.Right, a.MarkDirty)
			rightBar(a, c.Key("right"))
		}
	})
}
