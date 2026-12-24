package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/workspace"
)

// 搜索模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// searchMenuCommands 是菜单栏“视图”里侧栏搜索那几项：搜索、搜索并替换、全部替换、撤销上次替换、开成搜索编辑器。
func searchMenuCommands() []*Command {
	cmd, shift := ui.Cmd, ui.Shift
	return []*Command{
		{ID: "view.search", Title: "搜索", Group: "视图", Mods: shift | cmd, Key: ui.KeyF,
			Checked: sidebarIs(workspace.ModeSearch), Run: func(a *App) { a.Search().ShowSearch() }},
		{ID: "view.replace", Title: "搜索并替换", Group: "视图", Mods: shift | cmd, Key: ui.KeyH, Run: func(a *App) { a.Search().ShowReplace() }},
		{ID: "search.replaceAll", Title: "全部替换…", Writes: true, Group: "视图",
			Enabled: func(a *App) bool {
				s := a.Search().Shown().State()
				return s.Replacing && s.CanReplace() && len(s.Rows) > 0
			},
			Run: func(a *App) { a.Search().ReplaceAll() }},
		{ID: "search.undoReplace", Title: "撤销上次替换或重构…", Writes: true, Group: "视图",
			Enabled: func(a *App) bool { return a.Ws.Search.CanUndoReplace() }, Run: func(a *App) { a.Search().UndoReplace() }},
		{ID: "search.openInEditor", Title: "在编辑器中打开搜索结果", Group: "视图",
			Enabled: func(a *App) bool { return a.Search().Shown().State().CanOpenSearchEditor() }, Run: func(a *App) { a.Search().Shown().OpenSearchEditor() }},
	}
}

// searchStepCommands 是在编辑器里去下一处 / 上一处搜索结果。
func searchStepCommands() []*Command {
	step := func(dir int) func(*App) { return func(a *App) { a.Search().Shown().StepResult(dir) } }
	return []*Command{
		{ID: "editor.nextResult", Title: "下一处搜索结果", Key: ui.KeyF4, Context: Editor, Run: step(1)},
		{ID: "editor.prevResult", Title: "上一处搜索结果", Mods: ui.Shift, Key: ui.KeyF4, Context: Editor, Run: step(-1)},
	}
}

// searchKeyCommands 是搜索结果列表有焦点时的键（列表自己接，这里登记给快捷键文档）。
func searchKeyCommands() []*Command {
	cmd := ui.Cmd
	return []*Command{
		{ID: "search.replaceOne", Title: "替换选中的一行 / 文件", Mods: cmd, Key: ui.KeyEnter, Context: SearchList},
		{ID: "search.dismiss", Title: "排除选中的一行 / 文件", Key: ui.KeyBackspace, Context: SearchList},
		{ID: "search.undoDismiss", Title: "放回上一次排除的", Mods: cmd, Key: ui.KeyZ, Context: SearchList},
	}
}
