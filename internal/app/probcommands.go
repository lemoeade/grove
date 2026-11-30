package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/problems"
)

// 问题模块（internal/app/problems）的命令，在拼装层：commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变。

// problemsMenuCommands 是菜单栏“视图”里的问题面板和清空问题。
func problemsMenuCommands() []*Command {
	cmd, shift := ui.Cmd, ui.Shift
	return []*Command{
		{ID: "view.problems", Title: "问题面板", Group: "视图", Mods: shift | cmd, Key: ui.KeyM,
			Checked: func(a *App) bool { return a.Probs().ProblemsShown() }, Run: func(a *App) { a.Probs().ToggleProblems() }},
		{ID: "lint.clear", Title: "清空问题", Group: "视图", Enabled: func(a *App) bool { return a.Probs().HasProblems() }, Run: func(a *App) { a.Probs().ClearProblems() }},
	}
}

// lintEditorCommands 是编辑器里的“检查当前文件”。
func lintEditorCommands() []*Command {
	return []*Command{
		// 检查（problems/problems.go）：不看“保存时检查”开没开；没有命令时照样能按，提示里说
		{ID: "lint.run", Title: "检查当前文件", Context: Editor,
			Enabled: func(a *App) bool { return problems.CanLint(a.Ed().CurrentDoc()) }, Run: func(a *App) { a.Probs().Lint(a.Ed().CurrentDoc()) }},
	}
}
