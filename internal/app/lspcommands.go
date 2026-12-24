package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/langserver"
)

// 语言服务器模块的命令（commands.go 的 buildCommands 按原来的位置插进去，菜单、快捷键文档不变）。

// lspEditorCommands 是编辑器里光标处的语言功能：跳到实现、跳到类型定义、查找引用、签名帮助、重命名符号、代码操作，和格式化文档。
func lspEditorCommands() []*Command {
	cmd, shift, alt := ui.Cmd, ui.Shift, ui.Alt
	return []*Command{
		// 跳到实现、类型定义（langclient 的 definition.go）：只有语言服务器知道，没有时灰着，后面写原因；按了键弹的那句
		// 带着能当场解决的按钮（Tells，lspwhy.go），下面几个一样
		{ID: "editor.implementation", Title: "跳到实现", Mods: cmd, Key: ui.KeyF12, Context: Editor, Tells: true,
			Why: func(a *App) string { return a.LSP().ImplementationWhy(a.Ed().CurrentDoc()) },
			Run: func(a *App) { a.LSP().GoToImplementation(a.Ed().CurrentDoc()) }},
		{ID: "editor.typeDefinition", Title: "跳到类型定义", Context: Editor, Tells: true,
			Why: func(a *App) string { return a.LSP().TypeDefinitionWhy(a.Ed().CurrentDoc()) },
			Run: func(a *App) { a.LSP().GoToTypeDefinition(a.Ed().CurrentDoc()) }},
		// 查找引用（langclient 的 references.go，下面的文件也在那里）：光标处的名字在侧栏搜索里整词搜整个工作区
		{ID: "editor.findReferences", Title: "查找引用", Mods: shift, Key: ui.KeyF12, Context: Editor,
			Enabled: func(a *App) bool { return langclient.CanGoToDefinition(a.Ed().CurrentDoc()) },
			Run:     func(a *App) { d := a.Ed().CurrentDoc(); a.LSP().FindReferences(d, d.Caret()) }},
		// 签名帮助（lspsig.go）：语言服务器开着、就绪时；不然灰着，后面写原因
		{ID: "editor.signatureHelp", Title: "签名帮助", Mods: shift | cmd, Key: ui.KeySpace, Context: Editor, Tells: true,
			Why: func(a *App) string { return a.LSP().SignatureWhy(a.Ed().CurrentDoc()) },
			Run: func(a *App) { a.LSP().SignatureHelp(a.Ed().CurrentDoc()) }},
		// 语言服务器的写操作（lsprename.go、lspaction.go）：开着、就绪、支持时；不然灰着，后面写原因。改到别的文件先开预览，
		// 按“应用”才写（lspedit.go）。F2 在文件树里是重命名文件：键盘在文件树时文件树自己先接
		{ID: "editor.rename", Title: "重命名符号…", Key: ui.KeyF2, Context: Editor, Tells: true,
			Why: func(a *App) string { return a.LSP().RenameSymbolWhy(a.Ed().CurrentDoc()) },
			Run: func(a *App) { a.LSP().RenameSymbol(a.Ed().CurrentDoc()) }},
		{ID: "editor.codeAction", Title: "代码操作…", Mods: cmd, Key: ui.KeyPeriod, Context: Editor, Tells: true,
			Why: func(a *App) string { return a.LSP().CodeActionWhy(a.Ed().CurrentDoc()) },
			Run: func(a *App) { a.LSP().CodeAction(a.Ed().CurrentDoc()) }},
		// 外部命令（format.go）；这种语言没有命令时照样能按，提示里说为什么。键由编辑器自己接（ui.docKeys）：
		// 登记在窗口上的话编辑器拿不到这个键，macOS 照样把 ⇧⌥F 打出的 Ï 送进编辑器
		{ID: "editor.format", Title: "格式化文档", Writes: true, Mods: shift | alt, Key: ui.KeyF, Context: Editor, Local: true,
			Enabled: func(a *App) bool { return langclient.CanFormat(a.Ed().CurrentDoc()) }, Run: func(a *App) { a.LSP().Format(a.Ed().CurrentDoc()) }},
	}
}

// lspServerCommands 是代码片段和语言服务器本身的：插入片段、重启、停止、日志、各个服务器的开关。
func lspServerCommands() []*Command {
	return []*Command{
		// 代码片段（snippets.go）：命令面板里列当前语言和所有语言的，回车插到光标处；敲前缀时补全里也有
		{ID: "edit.insertSnippet", Title: "插入片段…", Context: Editor,
			Enabled: func(a *App) bool { return a.LSP().CanInsertSnippet() }, Run: func(a *App) { a.Palette().FindWith(">snip ") }},
		// 语言服务器（lsp.go）：只进命令面板，没有快捷键；开关是设置里那一项（存进 state.json）
		{ID: "lsp.restart", Title: "重启语言服务器", Writes: true, Context: Editor, Run: func(a *App) { a.LSP().LSPRestart("") }},
		{ID: "lsp.stop", Title: "停止所有语言服务器", Writes: true, Context: Editor, Run: func(a *App) { a.LSP().LSPStop("") }},
		{ID: "lsp.log", Title: "显示语言服务器日志", Context: Editor, Run: func(a *App) { a.LSP().ShowLSPLog() }},
		lspToggle(langserver.Gopls, "启用 Go 语言服务器"),
		lspToggle(langserver.TSServer, "启用 TypeScript 语言服务器"),
		lspToggle(langserver.Clangd, "启用 C/C++ 语言服务器"),
		lspToggle(langserver.RustAnalyzer, "启用 Rust 语言服务器"),
		lspToggle(langserver.TyServer, "启用 Python 语言服务器"),
		lspToggle(langserver.Ruff, "启用 ruff 语言服务器"),
	}
}

// lspToggle 是命令面板里开 / 关一个内置语言服务器的命令（勾着的是开着）。和别的开关一样没有 Why：关着也能开。
func lspToggle(name, title string) *Command {
	return &Command{ID: "lsp.toggle." + name, Title: title, Writes: true, Context: Editor,
		Checked: func(a *App) bool { return a.LSP().LSPOn(name) }, Run: func(a *App) { a.LSP().LSPToggle(name) }}
}
