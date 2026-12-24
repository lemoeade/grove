package app

import "github.com/egoist/mygo/ui"

// 终端模块的命令（登记表见 commands.go 的 buildCommands，它按这里给的顺序插进去）。

// termKeyCommands 是只有键的：键盘在终端里时归终端（RunKey 先看终端的，⌘F / ⌘G / ⇧⌘G 就盖过同键的全局和编辑器命令；⌘K 窗口不登记，
// 由终端视图的 OnKey 交过来，terminals.go）。⇧⌘[ / ⇧⌘]、⌥⌘← / ⌥⌘→ 窗口上登记的是切编辑器标签（view.prevTab 等），键盘在终端里时
// 终端的先。编辑器区的终端里它们还是切编辑器标签（StepTermTab）。查找和清屏在终端菜单里（termMenuCommands）。
func termKeyCommands() []*Command {
	cmd, shift, alt := ui.Cmd, ui.Shift, ui.Alt
	return []*Command{
		{ID: "term.findNext", Title: "查找下一个", Mods: cmd, Key: ui.KeyG, Context: Terminal, Run: func(a *App) { a.Term().StepTermFind(1) }},
		{ID: "term.findPrev", Title: "查找上一个", Mods: shift | cmd, Key: ui.KeyG, Context: Terminal, Run: func(a *App) { a.Term().StepTermFind(-1) }},
		{ID: "term.prevTab", Title: "上一个终端标签", Mods: shift | cmd, Key: ui.KeyBracketLeft, Context: Terminal, Run: func(a *App) { a.Term().StepTermTab(-1) }},
		{ID: "term.nextTab", Title: "下一个终端标签", Mods: shift | cmd, Key: ui.KeyBracketRight, Context: Terminal, Run: func(a *App) { a.Term().StepTermTab(1) }},
		{ID: "term.prevTabAlt", Title: "上一个终端标签", Mods: alt | cmd, Key: ui.KeyLeft, Context: Terminal, Run: func(a *App) { a.Term().StepTermTab(-1) }},
		{ID: "term.nextTabAlt", Title: "下一个终端标签", Mods: alt | cmd, Key: ui.KeyRight, Context: Terminal, Run: func(a *App) { a.Term().StepTermTab(1) }},
	}
}

// termMenuCommands 是菜单栏“终端”里的：对有键盘的那一格（TermMod.ActivePane：编辑器区的终端里的，或当前仓库底栏当前标签的）。
// Context 是 Terminal 的几个，键盘在别处时菜单里点了照样做，键只在终端里归它们（⌘D 在编辑器里是选中下一处、在文件树里是创建副本），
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
		{ID: "term.splitRight", Title: "向右拆分终端", Short: "向右拆分", Group: "终端", Sep: true, Mods: cmd, Key: ui.KeyD, Context: Terminal,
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
