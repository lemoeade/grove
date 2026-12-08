package app

import "github.com/egoist/mygo/ui"

// 历史模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// localHistCommands 是菜单栏“文件”里的历史：当前标签的文件历史、本地历史，从本地历史恢复。
func localHistCommands() []*Command {
	return []*Command{
		{ID: "file.history", Title: "查看文件历史", Group: "文件", Sep: true, Enabled: func(a *App) bool { return a.Hist().CanShowDocHistory(a.Hist().edTabs().CurrentDoc()) },
			Run: func(a *App) { a.Hist().ShowDocHistory(a.Hist().edTabs().CurrentDoc()) }},
		{ID: "file.localHistory", Title: "查看本地历史", Group: "文件", Enabled: func(a *App) bool { return a.Hist().CanShowLocalHistory() },
			Run: func(a *App) { a.Hist().ShowLocalHistory(a.Hist().edTabs().CurrentDoc().Abs) }},
		{ID: "file.restoreFromHistory", Title: "从本地历史恢复文件…", Group: "文件", Enabled: hasLocalHist,
			Run: func(a *App) { a.Hist().palette().OpenPalette(">restore ") }},
	}
}

// blameCommands 是菜单栏“视图”里的 blame：装订线（当前标签）和行内 blame（所有标签）。
func blameCommands() []*Command {
	cmd, ctrl := ui.Cmd, ui.Ctrl
	return []*Command{
		{ID: "view.blame", Title: "显示 blame 装订线", Group: "视图", Mods: ctrl | cmd, Key: ui.KeyB,
			Enabled: func(a *App) bool { return a.Hist().CanBlame(a.Hist().edTabs().CurrentDoc()) },
			Checked: func(a *App) bool { d := a.Hist().edTabs().CurrentDoc(); return d != nil && BlameOf(d).Show }, Run: func(a *App) { a.Hist().ToggleBlame() }},
		{ID: "view.inlineBlame", Title: "显示行内 blame", Group: "视图", // 所有标签一起，和设置 Git 页那一项是同一个
			Checked: func(a *App) bool { return !a.W.Shared.Settings.NoInlineBlame }, Run: func(a *App) { a.Hist().ToggleInlineBlame() }},
	}
}
