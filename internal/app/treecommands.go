package app

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lemoeade/grove/internal/workspace"
)

// 文件树模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// treeKeyCommands 是键盘在文件树里时的键（列表自己接，这里登记给快捷键文档和命令面板）。
func treeKeyCommands() []*Command {
	cmd, alt := ui.Cmd, ui.Alt
	return []*Command{
		{ID: "tree.expand", Title: "展开目录 / 仓库", Key: ui.KeyRight, Context: FileTree},
		{ID: "tree.collapse", Title: "收起目录 / 仓库，或走到上一级", Key: ui.KeyLeft, Context: FileTree},
		{ID: "tree.open", Title: "固定打开文件", Short: "打开", Key: ui.KeyEnter, Context: FileTree},
		{ID: "tree.openSide", Title: "在侧边打开", Mods: alt, Key: ui.KeyEnter, Context: FileTree},
		{ID: "tree.quickLook", Title: "快速查看", Key: ui.KeySpace, Context: FileTree},
		{ID: "tree.rename", Title: "重命名…", Key: ui.KeyF2, Context: FileTree},
		{ID: "tree.trash", Title: "移到废纸篓…", Mods: cmd, Key: ui.KeyBackspace, Context: FileTree},
		{ID: "tree.copy", Title: "复制文件", Short: "复制", Mods: cmd, Key: ui.KeyC, Context: FileTree},
		{ID: "tree.paste", Title: "粘贴文件", Short: "粘贴", Mods: cmd, Key: ui.KeyV, Context: FileTree},
		// ⌘D 键盘在终端里时是"向右拆分终端"，菜单里那时才写着（keyInMenu）；在文件树里时落到这里
		{ID: "tree.duplicate", Title: "创建副本", Writes: true, Mods: cmd, Key: ui.KeyD, Context: FileTree, Run: func(a *App) { a.Tree().DuplicateChosen() }},
		// ⌘Z 在窗口里先被菜单栏"编辑"的撤销接走，键盘在文件树里时 treeCommands 接（没有菜单栏时文件树自己接），
		// 这里只进文档；命令面板和菜单栏用的是"文件"里的 tree.undo
		{ID: "tree.undoKey", Title: "撤销上次文件操作", Mods: cmd, Key: ui.KeyZ, Context: FileTree},
	}
}

// treeUndoCommands 是菜单栏“文件”里的撤销上次文件操作。
func treeUndoCommands() []*Command {
	return []*Command{
		{ID: "tree.undo", Title: "撤销上次文件操作", Writes: true, Group: "文件", Enabled: func(a *App) bool { return a.Tree().CanUndoFile() }, Run: func(a *App) { a.Tree().UndoFile() }},
	}
}

// treeRevealCommands 是菜单栏“前往”里的在文件树里显示当前文件。
func treeRevealCommands() []*Command {
	cmd, shift, alt := ui.Cmd, ui.Shift, ui.Alt
	return []*Command{
		{ID: "file.revealCurrent", Title: "在文件树里显示当前文件", Short: "在文件树里显示", Group: "前往", Sep: true, Mods: alt | shift | cmd, Key: ui.KeyE,
			Enabled: func(a *App) bool { return a.Tree().CanRevealCurrent() }, Run: func(a *App) { a.Tree().RevealCurrent() }},
	}
}

// treeExpandCommands 是菜单栏“仓库”里的展开所有仓库有改动的目录。
func treeExpandCommands() []*Command {
	return []*Command{
		{ID: "tree.expandChangedAll", Title: "展开所有仓库有改动的目录", Group: "仓库", Sep: true, // 和文件树空白处右键的那一项一样，侧栏切到文件
			Enabled: func(a *App) bool { return slices.ContainsFunc(a.Ws.Repos, HasChanges) },
			Run:     func(a *App) { a.Ed().ShowSidebar(workspace.ModeFiles); a.Tree().ExpandAllChanged() }},
	}
}
