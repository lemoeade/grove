package app

import "github.com/egoist/mygo/ui"

// 历史模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// histKeyCommands 是键盘在右栏历史里时归它的键；和终端的一样排在编辑器同键的命令（查找…）前面，RunKey 先看到它。
func histKeyCommands() []*Command {
	return []*Command{
		{ID: "history.find", Title: "在历史里搜索", Mods: ui.Cmd, Key: ui.KeyF, Context: HistoryList, Run: func(a *App) { a.Hist().OpenHistSearch() }},
	}
}

// histMenuCommands 是菜单栏“视图”里右栏下面的那一项。
func histMenuCommands() []*Command {
	return []*Command{
		{ID: "history.search", Title: "在历史里搜索", Group: "视图", Enabled: hasRepo, Run: func(a *App) { a.Hist().OpenHistSearch() }},
	}
}

// localHistCommands 是菜单栏“文件”里的历史：当前标签的文件历史、本地历史，从本地历史恢复。
func localHistCommands() []*Command {
	return []*Command{
		{ID: "file.history", Title: "查看文件历史", Group: "文件", Sep: true, Enabled: func(a *App) bool { return a.Hist().CanShowDocHistory(a.Ed().CurrentDoc()) },
			Run: func(a *App) { a.Hist().ShowDocHistory(a.Ed().CurrentDoc()) }},
		{ID: "file.localHistory", Title: "查看本地历史", Group: "文件", Enabled: func(a *App) bool { return a.Hist().CanShowLocalHistory() },
			Run: func(a *App) { a.Hist().ShowLocalHistory(a.Ed().CurrentDoc().Abs) }},
		{ID: "file.restoreFromHistory", Title: "从本地历史恢复文件…", Group: "文件", Enabled: hasLocalHist,
			Run: func(a *App) { a.Palette().OpenPalette(">restore ") }},
	}
}

// blameCommands 是菜单栏“视图”里的 blame：装订线（当前标签）和行内 blame（所有标签）。
func blameCommands() []*Command {
	cmd, ctrl := ui.Cmd, ui.Ctrl
	return []*Command{
		{ID: "view.blame", Title: "显示 blame 装订线", Group: "视图", Mods: ctrl | cmd, Key: ui.KeyB,
			Enabled: func(a *App) bool { return a.Hist().CanBlame(a.Ed().CurrentDoc()) },
			Checked: func(a *App) bool { d := a.Ed().CurrentDoc(); return d != nil && BlameOf(d).Show }, Run: func(a *App) { a.Hist().ToggleBlame() }},
		{ID: "view.inlineBlame", Title: "显示行内 blame", Group: "视图", // 所有标签一起，和设置 Git 页那一项是同一个
			Checked: func(a *App) bool { return !a.W.Shared.Settings.NoInlineBlame }, Run: func(a *App) { a.Hist().ToggleInlineBlame() }},
	}
}
