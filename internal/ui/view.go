package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	_ "github.com/egoist/mygo/locales/zh-Hans" // mygo 自己的文案（编辑器的查找条、跳行条，系统菜单）的简体中文

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// View 是窗口的内容：建一次，之后跟着 App 的状态走（live.go）。
//
//	标题栏
//	侧栏 ┆ [主区（标签 + 编辑器 / Diff）] ┆ [右栏（历史）]
//	     ┆ [底栏（终端 / 输出）]          ┆
//	状态栏
//
// [ ] 是卡片，┆ 是露出材质的缝（拖着改大小）。
func View(a *app.App) func() {
	return func() {
		size := wui.Current().Size()
		for _, p := range [...]struct {
			p   app.Panel
			def float32
		}{{app.PanelSidebar, defaultSidebarW}, {app.PanelBottom, defaultBottomH}, {app.PanelTerm, defaultTermW}, {app.PanelRight, defaultRightW}} {
			a.PanelSize(p.p, p.def) // 没记过的先换成默认的，下面才好按窗口收
		}
		begin := func() {
			wsOf(a.W, a.Ws).prune(a.Ws.Repos, a.Ed().Groups())
			fitWindow(a.W, size.Peek())
			a.BeginFrame() // 菜单、自动保存、要画的编辑器标签的同步（app/frame.go）
		}
		live(begin, a.EndFrame, func(h *winHook) {
			winOf(a.W).hook = h
			a.W.OnChanged(h.changed)
			wui.OnCleanup(func() { a.W.OnChanged(nil) })
			wui.Watch(size.Get, func(sz, _ wui.Size) { // 窗口改了大小：面板当场收，不等下一次跳
				fitWindow(a.W, sz)
				h.pulse.Beat()
			})
			setupWindow(a.W.Settings, a.Prefs().ZoomFactor)
			windowFloor(a.W.Settings)
			wui.DynamicOn(read(func() rootKey { return rootKeyOf(a.W.Settings(), a.Ws) }).Get, func(rootKey) { root(a) })
			wui.ToastViewport(func(v wui.Element) { // 底部居中，让出状态栏
				v.Style(s.AlignSelf(s.Center), s.Margin(s.AutoMargin, 16, statusHeight+cardGap+8, 16))
			})
			onBeat(func() {
				if m := a.TakeToast(); m != "" {
					h.c.Toast(m)
				}
			})
		})
	}
}

// rootKey 是变了要重建整个窗口的那些（见 live.go）：换了工作区，或者外观、语言、快捷键变了——字和颜色到处都是，
// 一年变不了几回，不值得处处跟着。
type rootKey struct {
	ws         *app.Workspace
	look       lookKey
	plainIcons bool
	keys       int
}

func rootKeyOf(set *workspace.Settings, wsp *app.Workspace) rootKey {
	return rootKey{ws: wsp, look: lookKeyOf(set), plainIcons: set.TreeIconsPlain, keys: app.KeysRev()}
}

// lookKey 是外观和语言：设置、关于窗口只跟这些重建。
type lookKey struct {
	theme    *wui.Theme
	lang     string
	mono     string
	backdrop string
	solid    bool
	frost    int
	vibrant  bool
}

func lookKeyOf(set *workspace.Settings) lookKey {
	c := wui.Current()
	return lookKey{theme: c.Theme(), lang: i18n.Lang(), mono: fonts.Mono(), backdrop: set.Backdrop, solid: set.SolidSelection, frost: set.FrostPercent(), vibrant: c.Vibrancy().Get()}
}

// setupWindow 是三种窗口（工作台、设置、关于）的内容共有的：主题、缩放、菜单画在窗口里、提示框的样子。
func setupWindow(settings func() *workspace.Settings, zoom func() float32) {
	c := wui.Current()
	// 所有右键菜单、按钮菜单以及文本框/可选中文字的编辑菜单统一由 mygo 原生 PopoverMenus 画在窗口里；
	// 菜单栏、程序坞菜单仍由系统呈现
	c.SetMenuPresentation(wui.PopoverMenus)
	followTheme(settings)
	wui.Watch(read(zoom).Get, func(z, _ float32) { c.SetZoom(z) }) // 界面缩放（⌘= ⌘- ⌘0）：按窗口的，每个窗口自己设
	observe(c.Root())
	wui.Watch(c.Theme, func(t, _ *wui.Theme) { c.SetTooltipStyle(tipStyle(t)) })
}

// windowFloor 是工作台的窗口底：标题栏、侧栏、状态栏直接画在上面，编辑器组、底栏、右栏是放在上面的卡片。默认是柔和底
// （底色上几团淡淡的颜色），可以是纯色，或者通透（整个窗口是一块材质，Vibrancy；系统不给材质时是纯色）。
func windowFloor(settings func() *workspace.Settings) {
	c := wui.Current()
	wui.Watch(read(func() lookKey { return lookKeyOf(settings()) }).Get, func(lookKey, lookKey) {
		t := theme()
		c.Root().Style(s.Background(rootBg(t)))
		if softBackdrop(settings()) {
			c.Root().Draw(func(p *wui.Painter, r wui.Rect) { paintBackdrop(p, r, t) })
		} else {
			c.Root().Draw(nil)
		}
	})
}

// rootBg 是窗口根的底色：通透时透明，不然是 windowBg。
func rootBg(t *wui.Theme) s.Color {
	if wui.Untrack(wui.Current().Vibrancy().Get) {
		return s.Transparent
	}
	return windowBg(t)
}

func root(a *app.App) {
	for _, k := range app.WindowKeys() { // 窗口快捷键（没菜单栏时的那套，app/commands.go）
		wui.Shortcut(k.Mods, k.Key, func() { a.RunKey(k.Mods, k.Key) })
	}
	// 焦点在能打字的地方（编辑器、Diff）时 mygo 把 ⌥ 加字母留给打字（∆、Ω），不问上面的 Shortcut：它们没接的在这里补
	// （⌥J 下一个文件、⌥Z 软换行）
	altKeys := func(k wui.KeyEvent) bool {
		return k.Mods&wui.Alt != 0 && k.Mods&(wui.Super|wui.Ctrl) == 0 && a.RunKey(k.Mods, k.Key)
	}
	keyboardBack(a.W, a.Ed(), a.Win())
	mn := &ctxMenus{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), hist: a.Hist(), md: a.MD(), ops: a.Ops(), palette: a.Palette(),
		repos: a.Repos(), search: a.Search(), space: a.Space(), term: a.Term(), tree: a.Tree(), focus: a.Win(), wt: a.Wt()}
	wui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).OnKey(altKeys).Children(func() {
		titleBar(a, mn)
		mid := wui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch))
		if vscode() { // VS Code：标题栏底下一道线（编辑器组贴着它，自己的上边线和它重合）
			mid.Draw(drawVSTopLine)
		}
		mid.Children(func() {
			when(func() bool { return a.W.Lay.Sidebar }, func() {
				sidebar(a, mn)
				resizer(i18n.T("调整侧栏宽度"), true, true, a.PanelSize(app.PanelSidebar, defaultSidebarW), workspace.SidebarMinW, func() float32 { return winOf(a.W).room.Side }, a.MarkDirty)
			})
			center(a, mn)
		})
		statusBar(a)
	})
	dialogs(a)
}

// panels 是窗口里开着哪些面板；built 分开第一次（Watch 建的时候先跑一遍，之前的是零值）和后来变了。
type panels struct{ built, side, right, bottom, maxed, dockRight bool }

// keyboardBack 在收起的那块面板（⌘B、⌥⌘B、⌘J、最大化底栏盖掉编辑器…）带走键盘时把它交出去：给编辑器，底栏最大化着时给终端。
// 不交的话焦点哪也不在，接着打的字没人收。要在画面板的 when 之前登记：Watch 按登记的先后跑，这时面板还在、问得出键盘在不在。
func keyboardBack(win *app.Window, ed app.EdMod, focus app.WinMod) {
	h := hook()
	wui.Watch(read(func() panels {
		lay := win.Layout()
		return panels{true, lay.Sidebar, lay.RightBar, lay.BottomBar, focus.BottomMaxed(), win.Shared.Settings.TermDock == "right"}
	}).Get, func(_, was panels) {
		if !was.built || !h.c.Root().FocusWithin() {
			return
		}
		h.c.Post(func() {
			if h.c.Root().FocusWithin() || h.c.FocusInOverlay() || focus.Focusing().To != app.FocusNone {
				return
			}
			switch {
			case focus.BottomMaxed() && win.BottomTab == app.BottomTerminal:
				focus.RequestFocus(app.FocusTerminal)
			case !focus.BottomMaxed() && ed.CurrentDoc() != nil:
				focus.RequestFocus(app.FocusEditor)
			}
			h.changed()
		})
	})
}

// fitWindow 照窗口大小收开着的面板，记下各个拖条现在最多能拖到多大（fitPanels）。
func fitWindow(win *app.Window, size wui.Size) {
	winOf(win).room = fitPanels(wui.Rect{W: size.Width, H: size.Height}, win.Layout(), win.Shared.Settings.TermDock == "right")
}

// panelSize 是面板 p 现在画多大。
func panelSize(a panelSizeActs, p app.Panel, def float32) *wui.Memo[float32] {
	return read(func() float32 { return *a.PanelSize(p, def) })
}

// center 是侧栏右边的卡片：编辑器组和它下面的底栏，最右是右栏；卡片之间、卡片和窗口边之间是 6 pt 的缝，
// 侧栏和卡片之间的缝是 root 里那个拖条；卡片底下的缝算在状态栏里（statusBar），底栏文字在卡片底边和窗口底边中间。
func center(a *app.App, mn *ctxMenus) {
	gap := lookSize(cardGap, 0) // VS Code 风格：卡片贴着标题栏、窗口右边，不留缝
	lay := a.W.Layout
	right := func() bool { return a.W.Shared.Settings.TermDock == "right" }
	maxed := a.Win().BottomMaxed // 底栏最大化：不画主区和它旁边的拖条，底栏占掉那块地方
	// 禅模式：窗口够宽时编辑器组最宽 ZenWidth、放在中间，两边露出窗口底；面板都关着时，连按两下没人接的 Esc 退出
	// （登记在叠层上：编辑器的取消、查找条、对话框先拿 Esc，见 app.ZenEsc）
	size := wui.Current().Size()
	zen := read(func() bool { return a.Ws.Zen.On && size.Get().Width >= app.ZenWidth+2*app.ZenMargin })
	row := wui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), look(func() s.Attr {
		left := float32(0)
		if !lay().Sidebar {
			left = gap
		}
		pad := s.Padding(gap, gap, 0, left)
		if zen.Get() {
			return s.Of(pad, s.Justify(s.Center))
		}
		return pad
	}))
	row.Children(func() {
		when(func() bool { return a.Ws.Zen.On && !lay().Sidebar && !lay().RightBar && !lay().BottomBar }, func() {
			wui.Shortcut(0, wui.KeyEscape, func() { a.Win().ZenEsc(wui.Current().Now()) })
		})
		when(func() bool { return !(maxed() && right()) }, func() {
			col := wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch), s.Dynamic(func() s.Attr {
				if zen.Get() {
					return s.MaxWidth(app.ZenWidth)
				}
				return s.Attr{}
			}))
			col.Children(func() {
				when(func() bool { return !maxed() }, func() {
					m := &area{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), hist: a.Hist(), lsp: a.LSP(), md: a.MD(), ops: a.Ops(),
						palette: a.Palette(), prefs: a.Prefs(), repos: a.Repos(), search: a.Search(), term: a.Term(), tree: a.Tree(), focus: a.Win(), menus: mn}
					m.view()
				})
				when(func() bool { return lay().BottomBar && !right() }, func() {
					when(func() bool { return !maxed() }, func() {
						resizer(i18n.T("调整底栏高度"), false, false, a.PanelSize(app.PanelBottom, defaultBottomH), workspace.BottomMinH, func() float32 { return winOf(a.W).room.Bottom }, a.MarkDirty)
					})
					bottomBar(a)
				})
			})
		})
		when(func() bool { return lay().BottomBar && right() }, func() { // 设置里把终端放在右边：底栏整个挪到主区右边
			when(func() bool { return !maxed() }, func() {
				resizer(i18n.T("调整终端宽度"), true, false, a.PanelSize(app.PanelTerm, defaultTermW), workspace.TermMinW, func() float32 { return winOf(a.W).room.Term }, a.MarkDirty)
			})
			bottomBar(a)
		})
		when(func() bool { return lay().RightBar }, func() {
			resizer(i18n.T("调整右栏宽度"), true, false, a.PanelSize(app.PanelRight, defaultRightW), workspace.RightMinW, func() float32 { return winOf(a.W).room.Right }, a.MarkDirty)
			rightBar(a, mn)
		})
	})
}
