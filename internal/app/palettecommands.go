package app

import "github.com/egoist/mygo/ui"

// 命令面板模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// paletteMenuCommands 是菜单栏“文件”里开面板的几个：快速打开、命令面板、跳到工作区里的符号。
func paletteMenuCommands() []*Command {
	cmd, shift := ui.Cmd, ui.Shift
	return []*Command{
		{ID: "file.quickOpen", Title: "快速打开…", Group: "文件", Sep: true, Mods: cmd, Key: ui.KeyP, Run: func(a *App) { a.Palette().OpenPalette("") }},
		{ID: "palette.commands", Title: "命令面板…", Group: "文件", Mods: shift | cmd, Key: ui.KeyP, Run: func(a *App) { a.Palette().OpenPalette(">") }},
		{ID: "palette.symbols", Title: "跳到工作区里的符号…", Group: "文件", Mods: cmd, Key: ui.KeyT, Run: func(a *App) { a.Palette().OpenPalette("#") }},
	}
}
