package main

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/ui"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件建窗口：工作台窗口（newWindow）、设置和关于窗口（auxWindows），和它们的位置、材质。

// newWindow 给 a 建一个工作台窗口、接上它的事件；from 不为 nil（新开的，不是启动时开回来的）时错开 from 的窗口放。
func newWindow(wins *app.Windows, aux *auxWindows, a, from *app.App, plain bool) {
	opts := mygo.WindowOptions{
		Title:     a.Space().Title(),
		Width:     1440,
		Height:    880,
		MinWidth:  960,
		MinHeight: 600,
		StateKey:  a.Space().StateKey(),
		Hidden:    from != nil, // 挪好位置再显示
		// 紧凑的 38 pt 标题栏：红绿灯挪到和标题栏的图标一条中线上（不用 HiddenInset 那 66 pt 高的）
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &ui.TrafficLights,
		Vibrancy:             vibrancy(&a.W.Shared.Settings),
		Content:              wui.View(ui.View(a)),
	}
	// 调试：WORKBENCH_PLAIN=1 用普通标题栏、不要毛玻璃（窗口底选了通透也不透），用来对比内存。
	if plain {
		opts.TitleBarStyle, opts.Vibrancy = mygo.TitleBarDefault, mygo.VibrancyNone
	}
	win := mygo.NewWindow(opts)
	a.W.Win = win
	a.W.SetUpdate(win.Update)
	win.OnReadyToShow(func() { wins.Ready(a) }) // 画完第一帧：还原时隔一会儿开下一个窗口（只来一次）
	if from != nil {
		if from.W.Win != nil && !from.W.Win.IsDestroyed() {
			win.SetBounds(cascade(from.W.Win.Bounds()))
		}
		win.Show()
	}
	// 有没保存的文件、有 git 写命令在跑时先问再关窗口（app.RequestLeave）。
	win.OnClose(func(e *mygo.CloseEvent) {
		if !wins.CanClose(a) {
			e.PreventDefault()
		}
	})
	win.OnClosed(func() {
		aux.closeOf(a)
		wins.Closed(a)
	})
	// 到前台：菜单栏换成它的；文件监听停了的仓库顺手刷新一次（兜底；在监听的仓库不用）。
	win.OnFocus(func() {
		wins.Focus(a)
		a.W.Update(a.Repos().RefreshOnFocus)
	})
	// 切走时存一下标签和展开状态，崩了也不至于全丢；自动保存是"切走时"的话保存改过的文件。
	win.OnBlur(func() { a.W.Update(a.Prefs().OnBlur) })
	// 从访达拖进窗口、没落在文件树目录行上的（那儿是复制进去，见 ui.treeDropTarget）：照命令行参数的规矩开，
	// 文件开标签，目录跳到它的仓库或问要不要加进来。
	win.OnFileDrop(func(e *mygo.FileDropEvent) {
		paths := e.Paths
		a.W.Update(func() { a.Space().OpenArgs(paths, "") })
	})
}

// auxWindows 是设置、关于窗口：各只有一个，跟着打开它的那个工作台窗口（关掉那个窗口时一起关，再按 ⌘, 由别的窗口重开）。
type auxWindows struct {
	settings, about       *mygo.Window
	settingsApp, aboutApp *app.App
}

// showSettings 打开设置窗口，开着就叫到前面。
func (x *auxWindows) showSettings(a *app.App) {
	if x.settings != nil && !x.settings.IsDestroyed() {
		x.settings.Show()
		x.settings.Focus()
		return
	}
	x.settingsApp = a
	x.settings = mygo.NewWindow(mygo.WindowOptions{
		Title:           i18n.T("设置"),
		Width:           860,
		Height:          640,
		MinWidth:        640,
		MinHeight:       400,
		StateKey:        "settings-sidebar", // 换了侧栏布局换个键：老的 "settings" 记的是顶上一排页签时的大小（多半 640×480），用在侧栏上太小
		DisableMaximize: true,
		Hidden:          true, // 挪到打开它的工作台窗口正中再显示（showOver）
		Content:         wui.View(ui.SettingsView(a)),
	})
	a.W.Main.SettingsWin = x.settings
	// 录着键时关了设置窗口：快捷键页那份状态跟着窗口没了，不会再来关录键，菜单栏的快捷键得在这里还回去
	// 命令框里打了没按回车的字也在这里存（ui.SettingsClosed）
	x.settings.OnClosed(func() {
		a.Prefs().SetKeyRecording(false)
		ui.SettingsClosed(a.W.Proc, a.LSP().LSPSetCommand)
	})
	showOver(x.settings, a.W.Win)
}

// showAbout 打开关于窗口，开着就叫到前面。
func (x *auxWindows) showAbout(a *app.App) {
	if x.about != nil && !x.about.IsDestroyed() {
		x.about.Show()
		x.about.Focus()
		return
	}
	licenses := ""
	if res, err := mygo.App.Path(mygo.PathResources); err == nil {
		if p := filepath.Join(res, "licenses"); isDir(p) {
			licenses = p
		}
	}
	x.aboutApp = a
	x.about = mygo.NewWindow(mygo.WindowOptions{
		Title:           i18n.T("关于 Grove"),
		Width:           ui.AboutWidth,
		Height:          ui.AboutHeight,
		MinWidth:        400,
		MinHeight:       420,
		StateKey:        "about",
		DisableMaximize: true,
		Hidden:          true,
		Content:         wui.View(ui.AboutView(a.W.Settings(), a.W.Hooks(), a.W.FromMain(), a.Fail, a.Prefs().ZoomFactor, licenses)),
	})
	showOver(x.about, a.W.Win)
}

// closeOf 关掉跟着 a 的设置、关于窗口；a 为 nil 时都关。
func (x *auxWindows) closeOf(a *app.App) {
	if x.settings != nil && (a == nil || x.settingsApp == a) {
		x.settings.Destroy()
		x.settingsApp.W.Main.SettingsWin = nil
		x.settings, x.settingsApp = nil, nil
	}
	if x.about != nil && (a == nil || x.aboutApp == a) {
		x.about.Destroy()
		x.about, x.aboutApp = nil, nil
	}
}

// retitle 把设置、关于窗口的标题换成现在的界面语言。
func (x *auxWindows) retitle() {
	if x.settings != nil && !x.settings.IsDestroyed() {
		x.settings.SetTitle(i18n.T("设置"))
	}
	if x.about != nil && !x.about.IsDestroyed() {
		x.about.SetTitle(i18n.T("关于 Grove"))
	}
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// showOver 把刚建好（Hidden）的设置 / 关于窗口挪到 parent（打开它的工作台窗口）正中再显示。
// StateKey 只留下上回的大小：位置每次都重新算，不然它总回到上回拖到的地方，和工作台窗口对不上。
func showOver(win, parent *mygo.Window) {
	if parent != nil && !parent.IsDestroyed() {
		p := parent.Bounds()
		win.SetBounds(centerIn(p, win.Bounds(), mygo.Screen.DisplayMatching(p).WorkArea))
	}
	win.Show()
}

// centerIn 是 r 摆在 parent 正中的位置，大小不变；出了 area（parent 所在屏幕的可用区）就推回来，比 area 大就缩到 area 那么大。
func centerIn(parent, r, area mygo.Rectangle) mygo.Rectangle {
	r.X = parent.X + (parent.Width-r.Width)/2
	r.Y = parent.Y + (parent.Height-r.Height)/2
	if area.Width <= 0 || area.Height <= 0 {
		return r
	}
	r.Width, r.Height = min(r.Width, area.Width), min(r.Height, area.Height)
	r.X = max(area.X, min(r.X, area.X+area.Width-r.Width))
	r.Y = max(area.Y, min(r.Y, area.Y+area.Height-r.Height))
	return r
}

// cascade 是新窗口的位置：错开 r（前台窗口）右下 24 pt、一样大；出了 r 所在屏幕的可用区就回到它的左上角。
func cascade(r mygo.Rectangle) mygo.Rectangle {
	area := mygo.Screen.DisplayMatching(r).WorkArea
	if area.Width <= 0 || area.Height <= 0 {
		return mygo.Rectangle{X: r.X + 24, Y: r.Y + 24, Width: r.Width, Height: r.Height}
	}
	n := mygo.Rectangle{X: r.X + 24, Y: r.Y + 24, Width: min(r.Width, area.Width), Height: min(r.Height, area.Height)}
	if n.X+n.Width > area.X+area.Width {
		n.X = area.X
	}
	if n.Y+n.Height > area.Y+area.Height {
		n.Y = area.Y
	}
	return n
}

// vibrancy 是主窗口的材质：设置里"窗口底"选了通透才透出桌面，用设置里"材质"选的那种（默认侧栏）；
// 柔和（默认）、纯色没有材质，界面自己画底。调试：WORKBENCH_MATERIAL=hud 之类压过设置里的材质（不是通透时照样不透）。
func vibrancy(s *workspace.Settings) mygo.Vibrancy {
	if s.Backdrop != "vibrancy" || s.Look == "" { // VS Code 风格不透
		return mygo.VibrancyNone
	}
	if m := os.Getenv("WORKBENCH_MATERIAL"); m != "" {
		return mygo.Vibrancy(m)
	}
	if s.Material != "" {
		return mygo.Vibrancy(s.Material)
	}
	return mygo.VibrancySidebar
}

// themeSource 是设置里的外观对应的 mygo 主题来源；没选过跟系统走。
func themeSource(theme string) mygo.ThemeSource {
	switch theme {
	case "light":
		return mygo.ThemeLight
	case "dark":
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}
