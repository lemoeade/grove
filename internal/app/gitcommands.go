package app

import "github.com/egoist/mygo/ui"

// Git 栏模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// gitPanelKeyCommands 是提交信息框和 Git 栏列表有焦点时的键。
func gitPanelKeyCommands() []*Command {
	cmd := ui.Cmd
	return []*Command{
		{ID: "commit", Title: "提交", Mods: cmd, Key: ui.KeyEnter, Context: CommitBox},
		// Git 栏的列表有焦点时由列表自己接键（ui/gitbar.go），作用于选中的变更；Run 也给命令面板
		{ID: "changes.open", Title: "查看选中改动的 diff", Short: "查看 diff", Key: ui.KeyEnter, Context: GitList},
		{ID: "changes.toggleStage", Title: "暂存 / 取消暂存选中的变更", Writes: true, Key: ui.KeySpace, Context: GitList,
			Enabled: func(a *App) bool { return a.Git().CanToggleStage(a.Git().KeyChanges()) }, Run: func(a *App) { a.Git().ToggleStageChosen() }},
		{ID: "changes.discard", Title: "丢弃选中的改动…", Writes: true, Danger: true, Mods: cmd, Key: ui.KeyBackspace, Context: GitList,
			Enabled: func(a *App) bool { return CountChanges(a.Git().KeyChanges(), CanStage) > 0 }, Run: func(a *App) { a.Git().DiscardChosen() }},
	}
}
