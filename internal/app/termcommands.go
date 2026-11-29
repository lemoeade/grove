package app

import "github.com/egoist/mygo/ui"

// 终端模块的命令（登记表见 commands.go 的 buildCommands，它按这里给的顺序插进去）。

// termKeyCommands 是键盘在终端里时归终端的键。排在登记表最前，RunKey 先看到它们，⌘W / ⌘K / ⌘F / ⌘G / ⇧⌘G 就盖过同键的
// 全局和编辑器命令；⌘D、⇧⌘D 窗口不登记（编辑器自己要 ⌘D），由终端视图的 OnKey 交过来（terminals.go）。
// ⇧⌘[ / ⇧⌘]、⌥⌘← / ⌥⌘→ 窗口上登记的是切编辑器标签（view.prevTab 等），键盘在终端里时终端的 OnKey 先接、RunKey 也先看到这里的。
func termKeyCommands() []*Command {
	cmd, shift, alt := ui.Cmd, ui.Shift, ui.Alt
	return []*Command{
		{ID: "term.closePane", Title: "关闭终端", Mods: cmd, Key: ui.KeyW, Context: Terminal, Run: withTermRepo((*App).CloseActivePane)},
		{ID: "term.clear", Title: "清屏", Mods: cmd, Key: ui.KeyK, Context: Terminal, Run: (*App).ClearTerm},
		{ID: "term.find", Title: "在终端里查找…", Mods: cmd, Key: ui.KeyF, Context: Terminal, Run: (*App).FindInTerm},
		{ID: "term.findNext", Title: "查找下一个", Mods: cmd, Key: ui.KeyG, Context: Terminal, Run: func(a *App) { a.StepTermFind(1) }},
		{ID: "term.findPrev", Title: "查找上一个", Mods: shift | cmd, Key: ui.KeyG, Context: Terminal, Run: func(a *App) { a.StepTermFind(-1) }},
		{ID: "term.splitRight", Title: "左右分屏", Mods: cmd, Key: ui.KeyD, Context: Terminal,
			Run: withTermRepo(func(a *App, r *Repo) { a.SplitTerm(r, true) })},
		{ID: "term.splitDown", Title: "上下分屏", Mods: shift | cmd, Key: ui.KeyD, Context: Terminal,
			Run: withTermRepo(func(a *App, r *Repo) { a.SplitTerm(r, false) })},
		{ID: "term.prevTab", Title: "上一个终端标签", Mods: shift | cmd, Key: ui.KeyBracketLeft, Context: Terminal, Run: func(a *App) { a.StepTermTab(-1) }},
		{ID: "term.nextTab", Title: "下一个终端标签", Mods: shift | cmd, Key: ui.KeyBracketRight, Context: Terminal, Run: func(a *App) { a.StepTermTab(1) }},
		{ID: "term.prevTabAlt", Title: "上一个终端标签", Mods: alt | cmd, Key: ui.KeyLeft, Context: Terminal, Run: func(a *App) { a.StepTermTab(-1) }},
		{ID: "term.nextTabAlt", Title: "下一个终端标签", Mods: alt | cmd, Key: ui.KeyRight, Context: Terminal, Run: func(a *App) { a.StepTermTab(1) }},
		{ID: "term.openText", Title: "把终端内容开成标签", Mods: shift | cmd, Key: ui.KeyC, Context: Terminal, Run: (*App).OpenTermText},
	}
}

// termMenuCommands 是菜单栏“终端”里的：对当前仓库当前终端标签里有键盘的那一格。“运行任务…”也在这个菜单里。
func termMenuCommands() []*Command {
	cmd, shift, ctrl := ui.Cmd, ui.Shift, ui.Ctrl
	return []*Command{
		{ID: "term.new", Title: "新建终端", Group: "终端", Mods: ctrl | shift, Key: ui.KeyBackquote,
			Run: withTermRepo(func(a *App, r *Repo) { a.NewTerminal(r, "") })},
		{ID: "term.newEditor", Title: "在编辑器区新建终端", Group: "终端", Mods: ctrl | shift | cmd, Key: ui.KeyBackquote,
			Run: withTermRepo(func(a *App, r *Repo) { a.NewEditorTerminal(r) })},
		{ID: "term.newProfile", Title: "用配置新建终端…", Group: "终端", Enabled: hasProfiles, Run: func(a *App) { a.OpenPalette(">term ") }},
		{ID: "task.run", Title: "运行任务…", Group: "终端", Mods: shift | cmd, Key: ui.KeyB, Run: func(a *App) { a.OpenPalette("!") }},
		{ID: "term.splitH", Title: "左右分屏", Group: "终端", Sep: true,
			Run: withTermRepo(func(a *App, r *Repo) { a.SplitTerm(r, true) })},
		{ID: "term.splitV", Title: "上下分屏", Group: "终端",
			Run: withTermRepo(func(a *App, r *Repo) { a.SplitTerm(r, false) })},
		{ID: "term.closeSplit", Title: "关闭这一格分屏", Group: "终端", Enabled: hasSplit, Run: withTermRepo((*App).CloseActivePane)},
		{ID: "term.rename", Title: "重命名终端标签…", Group: "终端", Sep: true, Enabled: hasTermTab,
			Run: withTermRepo(func(a *App, r *Repo) { a.showTerm(r); a.StartRenameTerm(r, a.CurTermTab(r)) })},
		{ID: "term.restart", Title: "重新启动终端", Group: "终端", Enabled: hasTermTab, Run: withTermRepo((*App).RestartTerm)},
		{ID: "term.closeTab", Title: "关闭终端标签", Group: "终端", Enabled: hasTermTab,
			Run: withTermRepo(func(a *App, r *Repo) { a.CloseTermTab(r, a.CurTermTab(r)) })},
		{ID: "term.outputTab", Title: "把终端内容开成标签", Group: "终端", Sep: true, Enabled: hasTermOutput, Run: (*App).OpenTermText},
		{ID: "term.copyAll", Title: "复制全部输出", Group: "终端", Enabled: hasTermOutput, Run: (*App).CopyAllOutput},
		{ID: "term.daemonStop", Title: "停止终端后台进程…", Group: "终端", Sep: true, Enabled: termdRunning, Run: (*App).StopTermDaemon},
	}
}
