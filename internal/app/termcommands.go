package app

import "github.com/egoist/mygo/ui"

// 终端模块的命令（登记表见 commands.go 的 buildCommands，它按这里给的顺序插进去）。

// termKeyCommands 是只有键的：键盘在终端里时归终端（RunKey 先看终端的，⌘F / ⌘G / ⇧⌘G 就盖过同键的全局和编辑器命令；⌘K 窗口不登记，
// 由终端视图的 OnKey 交过来，terminals.go）。⇧⌘[ / ⇧⌘]、⌥⌘← / ⌥⌘→ 窗口上登记的是切编辑器标签（view.prevTab 等），键盘在终端里时
// 终端的先：前两个切终端标签，后两个（和 ⌥⌘↑ / ⌥⌘↓）在拆开的几格之间走，和 VS Code 一样，只有一格时还是切标签（StepPane）。
// 编辑器区的终端里切标签切的是编辑器标签（StepTermTab）。⌘\ 拆分也照 VS Code，⌘D 是 iTerm 的习惯，留着。
// 查找和清屏在终端菜单里（termMenuCommands）。
func termKeyCommands() []*Command {
	cmd, shift, alt := ui.Cmd, ui.Shift, ui.Alt
	return []*Command{
		{ID: "term.findNext", Title: "查找下一个", Mods: cmd, Key: ui.KeyG, Context: Terminal, Run: func(a *App) { a.Term().StepTermFind(1) }},
		{ID: "term.findPrev", Title: "查找上一个", Mods: shift | cmd, Key: ui.KeyG, Context: Terminal, Run: func(a *App) { a.Term().StepTermFind(-1) }},
		{ID: "term.prevTab", Title: "上一个终端标签", Mods: shift | cmd, Key: ui.KeyBracketLeft, Context: Terminal, Run: func(a *App) { a.Term().StepTermTab(-1) }},
		{ID: "term.nextTab", Title: "下一个终端标签", Mods: shift | cmd, Key: ui.KeyBracketRight, Context: Terminal, Run: func(a *App) { a.Term().StepTermTab(1) }},
		{ID: "term.prevPane", Title: "上一格终端", Mods: alt | cmd, Key: ui.KeyLeft, Context: Terminal, Run: func(a *App) { a.Term().StepPane(-1) }},
		{ID: "term.nextPane", Title: "下一格终端", Mods: alt | cmd, Key: ui.KeyRight, Context: Terminal, Run: func(a *App) { a.Term().StepPane(1) }},
		{ID: "term.prevPaneAlt", Title: "上一格终端", Mods: alt | cmd, Key: ui.KeyUp, Context: Terminal, Run: func(a *App) { a.Term().StepPane(-1) }},
		{ID: "term.nextPaneAlt", Title: "下一格终端", Mods: alt | cmd, Key: ui.KeyDown, Context: Terminal, Run: func(a *App) { a.Term().StepPane(1) }},
		{ID: "term.splitRightAlt", Title: "向右拆分终端", Mods: cmd, Key: ui.KeyD, Context: Terminal, Run: func(a *App) { a.Term().SplitTerm(true) }},
	}
}

// panelViewCommands 是菜单栏“视图”里底栏的输出和终端（问题面板是 problemsMenuCommands），次序、键和 VS Code 的一样。
func panelViewCommands() []*Command {
	return []*Command{
		{ID: "view.output", Title: "输出", Group: "视图", Mods: ui.Shift | ui.Cmd, Key: ui.KeyU,
			Checked: func(a *App) bool { return a.Win().OutputShown() }, Run: func(a *App) { a.Win().ToggleOutput() }},
		{ID: "view.terminal", Title: "终端", Group: "视图", Mods: ui.Ctrl, Key: ui.KeyBackquote,
			Checked: func(a *App) bool { return a.Term().TermShown() }, Run: func(a *App) { a.Term().ToggleTerm() }},
	}
}

// termMenuCommands 是菜单栏“终端”里的：对有键盘的那一格（TermMod.ActivePane：编辑器区的终端里的，或当前仓库底栏当前标签的）。
// Context 是 Terminal 的几个，键盘在别处时菜单里点了照样做，键只在终端里归它们（⌘\ 在别处是拆分编辑器，⇧⌘D 在编辑器里不是它），
// 菜单里的键也只在那时写着（menuAccel）。
func termMenuCommands() []*Command {
	cmd, shift, ctrl := ui.Cmd, ui.Shift, ui.Ctrl
	return []*Command{
		{ID: "term.new", Title: "新建终端", Group: "终端", Mods: ctrl | shift, Key: ui.KeyBackquote,
			Run: withTermRepo(func(a *App, r *Repo) { a.Term().NewTerminal(r, "") })},
		{ID: "term.newEditor", Title: "在编辑器区新建终端", Group: "终端", Mods: ctrl | shift | cmd, Key: ui.KeyBackquote,
			Run: withTermRepo(func(a *App, r *Repo) { a.Term().NewEditorTerminal(r) })},
		{ID: "term.newProfile", Title: "用配置新建终端…", Group: "终端", Enabled: hasProfiles, Run: func(a *App) { a.Palette().FindWith(">term ") }},
		{ID: "task.run", Title: "运行任务…", Group: "终端", Mods: shift | cmd, Key: ui.KeyB, Run: func(a *App) { a.Palette().FindWith("!") }},
		{ID: "term.splitRight", Title: "向右拆分终端", Short: "向右拆分", Group: "终端", Sep: true, Mods: cmd, Key: ui.KeyBackslash, Context: Terminal,
			Run: func(a *App) { a.Term().SplitTerm(true) }},
		{ID: "term.splitDown", Title: "向下拆分终端", Short: "向下拆分", Group: "终端", Mods: shift | cmd, Key: ui.KeyD, Context: Terminal,
			Run: func(a *App) { a.Term().SplitTerm(false) }},
		{ID: "term.closePane", Title: "关闭这一格", Writes: true, Group: "终端", Mods: cmd, Key: ui.KeyW, Context: Terminal, Enabled: hasTermTab,
			Run: func(a *App) { a.Term().CloseActivePane() }},
		{ID: "term.rename", Title: "重命名终端标签…", Short: "重命名…", Group: "终端", Sep: true, Enabled: hasTermTab,
			Run: func(a *App) { a.Term().RenameActiveTab() }},
		{ID: "term.restart", Title: "重新启动终端", Writes: true, Group: "终端", Enabled: hasTermTab, Run: func(a *App) { a.Term().RestartActive() }},
		{ID: "term.closeTab", Title: "关闭终端标签", Writes: true, Group: "终端", Enabled: hasTermTab,
			Run: func(a *App) { a.Term().CloseActiveTab() }},
		{ID: "term.find", Title: "在终端里查找…", Group: "终端", Sep: true, Mods: cmd, Key: ui.KeyF, Context: Terminal, Enabled: hasTermOutput,
			Run: func(a *App) { a.Term().FindInTerm() }},
		{ID: "term.clear", Title: "清屏", Writes: true, Group: "终端", Mods: cmd, Key: ui.KeyK, Context: Terminal, Enabled: hasTermOutput,
			Run: func(a *App) { a.Term().ClearTerm() }},
		{ID: "term.openText", Title: "把终端内容开成标签", Group: "终端", Mods: shift | cmd, Key: ui.KeyC, Context: Terminal, Enabled: hasTermOutput,
			Run: func(a *App) { a.Term().OpenTermText() }},
		{ID: "term.copyAll", Title: "复制全部输出", Group: "终端", Enabled: hasTermOutput, Run: func(a *App) { a.Term().CopyAllOutput() }},
		{ID: "term.daemonStop", Title: "停止终端后台进程…", Writes: true, Group: "终端", Sep: true, Enabled: termdRunning, Run: func(a *App) { a.Term().StopTermDaemon() }},
	}
}
