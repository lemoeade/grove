package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是命令注册表：每个动作只在这里定义一次（id、中文名、分组、快捷键、上下文、
// 能不能用、执行）。菜单栏（menu.go）、窗口快捷键（BindShortcuts）、工具提示里的快捷键（Tip）
// 和 docs/shortcuts.md 都由它生成；快捷键冲突由 commands_test.go 的表测试保证。

// Context 是快捷键生效的焦点上下文。
type Context int

const (
	Global     Context = iota // 整个窗口
	Editor                    // 编辑器有焦点
	DiffTab                   // 当前标签是 Diff 标签
	FileTree                  // 侧栏文件树有焦点
	Terminal                  // 终端有焦点
	CommitBox                 // Git 栏的提交信息框有焦点
	SearchList                // 侧栏搜索页的结果列表有焦点
	GitList                   // 侧栏 Git 栏的变更列表有焦点
)

var contextNames = [...]string{"全局", "编辑器", "Diff", "文件树", "终端", "提交框", "搜索结果", "Git 栏"}

func (c Context) String() string { return contextNames[c] }

// Command 是一个命令。
type Command struct {
	ID    string
	Title string // 菜单项和命令面板里的名字
	Group string // 菜单栏里的菜单（文件 / 视图 / 终端 / Git / 仓库）；空 = 不进菜单栏（局部快捷键，只进文档）
	Sep   bool   // 菜单里在它前面画一条分隔线

	Mods    ui.Modifiers
	Key     ui.Key // 0 = 没有快捷键
	Context Context
	Section string // 命令面板里分组的后半截（"编辑器 · 折叠"的"折叠"）；空 = 只写菜单或上下文
	Hint    string // Key 为 0 时命令面板里显示的键：编辑器自己接的（mygo 的默认键），这里只显示、不登记

	Enabled func(a *App) bool // nil = 总能用
	// Why 是 Git 操作现在不能做的原因（gitwhy.go，空 = 能做）：不空时也算不能用，命令面板把它写在灰着的命令后面，
	// 从菜单栏点了提示它。Enabled 管"有没有当前仓库"这种前提，Why 管仓库的状态。
	Why     func(a *App) string
	Checked func(a *App) bool // 非 nil = 菜单里是勾选项
	Run     func(a *App)      // nil = 由界面元素自己处理（如提交框的 ⌘↩），这里只登记快捷键
	Local   bool              // 有 Run 也不在窗口上登记键：键由界面元素自己接（编辑器的 ⇧⌥F、编辑器自带的命令），Run 给命令面板

	// 快捷键自定义（keybind.go）：Mods / Key / Hint 是生效的键，默认的另存
	Custom   bool           // keybindings.json 里改过（包括去掉）
	Shadowed string         // 键被别的命令的自定义键顶掉了：那条命令的 id
	ed       editor.Command // 编辑器里对应的 mygo 命令（editor.* 和查找那几条）：改键时拿走 mygo 的默认键
	hintMods ui.Modifiers   // Hint 那条默认键（单键的；和弦为 0）：编辑器自带命令按它算冲突
	hintKey  ui.Key
}

// Menus 是菜单栏里自定义菜单的顺序（夹在系统的应用 / 编辑 / 窗口菜单之间）。
var Menus = []string{"文件", "视图", "终端", "Git", "仓库"}

// AppGroup 是放进应用菜单（菜单栏最左边，系统的关于、隐藏、退出那个）的命令的分组。
const AppGroup = "应用"

// withRepo 把对当前仓库的操作包成命令的 Run。
func withRepo(fn func(a *App, r *Repo)) func(a *App) {
	return func(a *App) {
		if r := a.Current(); r != nil {
			fn(a, r)
		}
	}
}

// withTermRepo 是对底栏终端所在仓库（TermRepo：没有仓库时是家目录）做的命令。
func withTermRepo(fn func(a *App, r *Repo)) func(a *App) {
	return func(a *App) { fn(a, a.TermRepo()) }
}

func hasRepo(a *App) bool     { return a.Current() != nil }
func hasWs(a *App) bool       { return a.WsPath != "" }
func hasTermTab(a *App) bool  { _, t, _ := a.ActivePane(); return t != nil }
func hasProfiles(a *App) bool { return len(a.St.Settings.Profiles()) > 0 }
func hasSplit(a *App) bool    { _, t, _ := a.ActivePane(); return t != nil && t.Root.Pane == nil }
func hasDoc(a *App) bool      { return a.CurrentDoc() != nil }
func onDiffTab(a *App) bool {
	d := a.CurrentDoc()
	return d != nil && d.IsDiffView() // 替换预览、比较也是 diff：J / K、⌥⌘L、⌥⌘F 照用
}

// hasGitRepo 是列表里有 Git 仓库（不全是普通文件夹）。
func hasGitRepo(a *App) bool {
	return slices.ContainsFunc(a.Repos, func(r *Repo) bool { return !r.Plain })
}

// hasEditor 是当前标签是读好了的文件或历史版本（有编辑器，Diff 标签没有）。
func hasEditor(a *App) bool {
	d := a.CurrentDoc()
	return d != nil && d.Kind != docs.Diff && d.Buf != nil
}

// gedFind 是当前标签的查找条是 ged 的：ged 画的 Diff，或 ged 的单栏编辑器画的文件。
func gedFind(a *App) bool { return findGed(a) != nil }

// findGed 是当前标签上画着的 ged（Diff 的或单栏编辑器的）；mygo 的编辑器、没有标签是 nil。
func findGed(a *App) *ged.Diff {
	d := a.CurrentDoc()
	switch {
	case d == nil:
		return nil
	case d.Kind == docs.Diff && d.UsingGed():
		return d.Ged
	case d.Kind != docs.Diff && d.UsingEd():
		return d.Ed
	}
	return nil
}

func canFind(a *App) bool { return hasEditor(a) || gedFind(a) }

// canReplace 是替换能按：文件编辑器，或就地编辑着的 ged 的 Diff（查找条下面开替换）。
func canReplace(a *App) bool {
	if g := findGed(a); g != nil && a.CurrentDoc().Kind == docs.Diff {
		return g.CanEdit()
	}
	return hasEditor(a)
}

func replaceIn(a *App) {
	if g := findGed(a); g != nil {
		g.OpenReplace()
		return
	}
	a.CurrentDoc().St.Run(editor.FindReplace)
}

// findIn 是查找、查找下一个的 Run：ged（Diff 或单栏编辑器）上开它的查找条（dir 0）或跳到下一处（查找条没开、
// 没字时先开），别的在编辑器里执行 cmd。
func findIn(cmd editor.Command, dir int) func(a *App) {
	return func(a *App) {
		g := findGed(a)
		if g == nil {
			a.CurrentDoc().St.Run(cmd)
			return
		}
		if dir == 0 || !g.Find.Open || g.Find.Text == "" {
			g.OpenFind()
			return
		}
		g.FindStep(dir)
	}
}

// goToLine 是跳到行的 Run：ged 上开命令面板的 ":"（Diff 跳的是新的一边的行），别的在编辑器里开它的跳行条。
func goToLine(a *App) {
	if gedFind(a) {
		a.OpenPalette(":")
		return
	}
	a.CurrentDoc().St.Run(editor.GoToLine)
}

// inEditor 把编辑器的命令包成命令的 Run：在当前标签的编辑器里执行（查找条、跳行条由编辑器自己画）。
func inEditor(cmd editor.Command) func(a *App) {
	return func(a *App) { a.CurrentDoc().Run(cmd) }
}
func sidebarIs(mode string) func(a *App) bool {
	return func(a *App) bool { return a.St.Sidebar && a.St.SidebarMode == mode }
}

// Commands 是全部命令，按菜单里的顺序。在 init 里建：终端的 OnKey（termKey）也查这张表，直接初始化会成环。
var Commands []*Command

func init() { Commands = buildCommands() }

func buildCommands() []*Command {
	cmd, shift, alt, ctrl := ui.Cmd, ui.Shift, ui.Alt, ui.Ctrl
	cs := []*Command{
		// 终端：键盘在终端里时这几个键归终端。排在最前，RunKey 先看到它们，⌘W / ⌘K / ⌘F / ⌘G / ⇧⌘G 就盖过同键的
		// 全局和编辑器命令；⌘D、⇧⌘D 窗口不登记（编辑器自己要 ⌘D），由终端视图的 OnKey 交过来（terminals.go）。
		// ⇧⌘[ / ⇧⌘]、⌥⌘← / ⌥⌘→ 窗口上登记的是切编辑器标签（view.prevTab 等），键盘在终端里时终端的 OnKey 先接、RunKey 也先看到这里的。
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

		// 文件
		{ID: "file.new", Title: "新建文件…", Group: "文件", Mods: cmd, Key: ui.KeyN, Enabled: hasRepo, Run: func(a *App) { a.NewHere(false) }},
		{ID: "file.newFolder", Title: "新建文件夹…", Group: "文件", Mods: shift | cmd, Key: ui.KeyN, Enabled: hasRepo, Run: func(a *App) { a.NewHere(true) }},
		{ID: "file.open", Title: "打开文件…", Group: "文件", Sep: true, Run: (*App).ChooseFiles},
		{ID: "file.openFolder", Title: "打开文件夹…", Group: "文件", Mods: cmd, Key: ui.KeyO, Run: (*App).ChooseFolder},
		{ID: "file.openWsFile", Title: "打开工作区文件…", Group: "文件", Run: (*App).ChooseWsFile},
		{ID: "file.clearRecent", Title: "清除最近工作区", Group: "文件", Enabled: func(a *App) bool { return len(a.St.RecentWs) > 0 }, Run: (*App).ClearRecentWs},
		{ID: "file.newWindow", Title: "新建窗口", Group: "文件", Sep: true, Mods: alt | cmd, Key: ui.KeyN, Run: (*App).NewWindow},
		{ID: "file.openFolderNewWindow", Title: "在新窗口中打开文件夹…", Group: "文件", Mods: alt | cmd, Key: ui.KeyO, Run: (*App).ChooseFolderNewWindow},
		{ID: "file.openWsFileNewWindow", Title: "在新窗口中打开工作区文件…", Group: "文件", Run: (*App).ChooseWsFileNewWindow},
		{ID: "file.quickOpen", Title: "快速打开…", Group: "文件", Sep: true, Mods: cmd, Key: ui.KeyP, Run: func(a *App) { a.OpenPalette("") }},
		{ID: "palette.commands", Title: "命令面板…", Group: "文件", Mods: shift | cmd, Key: ui.KeyP, Run: func(a *App) { a.OpenPalette(">") }},
		{ID: "palette.symbols", Title: "跳到工作区里的符号…", Group: "文件", Mods: cmd, Key: ui.KeyT, Run: func(a *App) { a.OpenPalette("#") }},
		{ID: "file.save", Title: "保存", Group: "文件", Sep: true, Mods: cmd, Key: ui.KeyS,
			Enabled: func(a *App) bool {
				d := a.CurrentDoc()
				return d != nil && (d.Editable() || d.EditDoc != nil && d.EditDoc.Editable())
			},
			Run: func(a *App) { a.Save(a.CurrentDoc()) }},
		{ID: "file.saveAll", Title: "全部保存", Group: "文件", Mods: alt | cmd, Key: ui.KeyS,
			Enabled: func(a *App) bool { return a.DirtyDocs() > 0 }, Run: (*App).SaveEach},
		{ID: "file.close", Title: "关闭标签", Group: "文件", Mods: cmd, Key: ui.KeyW, Run: (*App).CloseCurrent},
		{ID: "file.closeAll", Title: "关闭全部标签", Group: "文件", Mods: shift | cmd, Key: ui.KeyW,
			Enabled: hasDoc, Run: func(a *App) { a.CloseOthers(nil) }},
		{ID: "file.closeSaved", Title: "关闭已保存的标签", Group: "文件", Mods: alt | cmd, Key: ui.KeyW,
			Enabled: hasDoc, Run: (*App).CloseSaved},
		{ID: "file.reopen", Title: "重新打开关闭的标签", Group: "文件", Mods: shift | cmd, Key: ui.KeyT,
			Enabled: (*App).CanReopen, Run: (*App).ReopenClosed},
		{ID: "tree.undo", Title: "撤销上次文件操作", Group: "文件", Enabled: (*App).CanUndoFile, Run: (*App).UndoFile},
		{ID: "file.localHistory", Title: "查看本地历史", Group: "文件", Sep: true, Enabled: (*App).CanShowLocalHistory,
			Run: func(a *App) { a.ShowLocalHistory(a.CurrentDoc().Abs) }},
		{ID: "file.restoreFromHistory", Title: "从本地历史恢复文件…", Group: "文件", Enabled: hasLocalHist,
			Run: func(a *App) { a.OpenPalette(">restore ") }},
		{ID: "file.clearLocalHistory", Title: "清理本地历史…", Group: "文件", Enabled: hasLocalHist, Run: (*App).ClearAllLocalHistory},
		{ID: "git.refresh", Title: "刷新 Git 状态", Group: "文件", Sep: true, Mods: cmd, Key: ui.KeyR, Run: func(a *App) { a.RefreshAll(WhyManual) }},
		{ID: "git.command", Title: "运行 git 命令…", Group: "文件", Mods: cmd, Key: ui.KeyK,
			Enabled: hasRepo, Run: func(a *App) { a.OpenPalette(">git ") }},

		// 视图
		{ID: "view.sidebar", Title: "侧栏", Group: "视图", Mods: cmd, Key: ui.KeyB,
			Checked: func(a *App) bool { return a.St.Sidebar }, Run: func(a *App) { a.ToggleArea(&a.St.Sidebar) }},
		{ID: "view.bottom", Title: "底栏（终端 / 输出）", Group: "视图", Mods: cmd, Key: ui.KeyJ,
			Checked: func(a *App) bool { return a.St.BottomBar }, Run: func(a *App) { a.ToggleArea(&a.St.BottomBar) }},
		{ID: "view.maximizeBottom", Title: "最大化底栏", Group: "视图", Mods: shift | cmd, Key: ui.KeyJ,
			Checked: (*App).BottomMaxed, Run: (*App).ToggleBottomMax},
		{ID: "view.problems", Title: "问题面板", Group: "视图", Mods: shift | cmd, Key: ui.KeyM,
			Checked: (*App).ProblemsShown, Run: (*App).ToggleProblems},
		{ID: "lint.clear", Title: "清空问题", Group: "视图", Enabled: (*App).HasProblems, Run: (*App).ClearProblems},
		{ID: "view.right", Title: "右栏（历史）", Group: "视图", Mods: alt | cmd, Key: ui.KeyB,
			Checked: func(a *App) bool { return a.St.RightBar }, Run: func(a *App) { a.ToggleArea(&a.St.RightBar) }},
		{ID: "view.zen", Title: "禅模式", Group: "视图", Mods: ctrl | cmd, Key: ui.KeyZ,
			Checked: func(a *App) bool { return a.Zen }, Run: (*App).ToggleZen},
		{ID: "view.zoomIn", Title: "放大", Group: "视图", Sep: true, Mods: cmd, Key: ui.KeyEqual, Run: (*App).ZoomIn},
		{ID: "view.zoomOut", Title: "缩小", Group: "视图", Mods: cmd, Key: ui.KeyMinus, Run: (*App).ZoomOut},
		{ID: "view.zoomReset", Title: "实际大小", Group: "视图", Mods: cmd, Key: ui.Key0, Enabled: (*App).Zoomed, Run: (*App).ZoomReset},
		{ID: "view.files", Title: "文件", Group: "视图", Sep: true, Mods: shift | cmd, Key: ui.KeyE,
			Checked: sidebarIs(workspace.ModeFiles), Run: func(a *App) { a.ToggleSidebarMode(workspace.ModeFiles) }},
		{ID: "file.revealCurrent", Title: "在文件树里定位当前文件", Group: "视图", Mods: alt | shift | cmd, Key: ui.KeyE,
			Enabled: (*App).CanRevealCurrent, Run: (*App).RevealCurrent},
		{ID: "view.search", Title: "搜索", Group: "视图", Mods: shift | cmd, Key: ui.KeyF,
			Checked: sidebarIs(workspace.ModeSearch), Run: (*App).ShowSearch},
		{ID: "view.replace", Title: "搜索并替换", Group: "视图", Mods: shift | cmd, Key: ui.KeyH, Run: (*App).ShowReplace},
		{ID: "search.replaceAll", Title: "全部替换…", Group: "视图",
			Enabled: func(a *App) bool { return a.Search.Replacing && a.Search.CanReplace() && len(a.Search.Rows) > 0 }, Run: (*App).ReplaceAll},
		{ID: "search.undoReplace", Title: "撤销上次替换或重构…", Group: "视图",
			Enabled: func(a *App) bool { return a.Search.CanUndoReplace() }, Run: (*App).UndoReplace},
		{ID: "search.openInEditor", Title: "在编辑器里打开搜索结果", Group: "视图",
			Enabled: func(a *App) bool { return a.Search.CanOpenSearchEditor() }, Run: (*App).OpenSearchEditor},
		{ID: "view.git", Title: "Git", Group: "视图", Mods: shift | cmd, Key: ui.KeyG,
			Checked: sidebarIs(workspace.ModeGit), Run: func(a *App) { a.ToggleSidebarMode(workspace.ModeGit) }},
		{ID: "view.outline", Title: "大纲", Group: "视图",
			Checked: sidebarIs(workspace.ModeOutline), Run: func(a *App) { a.ToggleSidebarMode(workspace.ModeOutline) }},
		{ID: "nav.back", Title: "后退", Group: "视图", Sep: true, Mods: ctrl, Key: ui.KeyMinus,
			Enabled: (*App).CanBack, Run: (*App).Back},
		{ID: "nav.forward", Title: "前进", Group: "视图", Mods: ctrl | shift, Key: ui.KeyMinus,
			Enabled: (*App).CanForward, Run: (*App).Forward},
		{ID: "view.prevTab", Title: "上一个标签", Group: "视图", Sep: true, Mods: shift | cmd, Key: ui.KeyBracketLeft,
			Enabled: hasTabs, Run: func(a *App) { a.StepTab(-1) }},
		{ID: "view.nextTab", Title: "下一个标签", Group: "视图", Mods: shift | cmd, Key: ui.KeyBracketRight,
			Enabled: hasTabs, Run: func(a *App) { a.StepTab(1) }},
		{ID: "view.recentTab", Title: "上一个用过的标签", Group: "视图", Mods: ctrl, Key: ui.KeyTab,
			Enabled: hasTabs, Run: func(a *App) { a.StepTabByUse(1) }},
		{ID: "view.oldestTab", Title: "最久没用的标签", Group: "视图", Mods: ctrl | shift, Key: ui.KeyTab,
			Enabled: hasTabs, Run: func(a *App) { a.StepTabByUse(-1) }},
		// ⌥⌘← / ⌥⌘→ 是 ⇧⌘[ / ⇧⌘] 的另一组键（菜单项只能挂一个键，所以不进菜单；窗口照样登记，不要求编辑器有焦点）
		{ID: "view.prevTabAlt", Title: "上一个标签（备用键）", Mods: alt | cmd, Key: ui.KeyLeft, Context: Editor,
			Enabled: hasTabs, Run: func(a *App) { a.StepTab(-1) }},
		{ID: "view.nextTabAlt", Title: "下一个标签（备用键）", Mods: alt | cmd, Key: ui.KeyRight, Context: Editor,
			Enabled: hasTabs, Run: func(a *App) { a.StepTab(1) }},
		{ID: "view.splitRight", Title: "向右拆分编辑器", Group: "视图", Sep: true, Mods: cmd, Key: ui.KeyBackslash,
			Enabled: hasDoc, Run: func(a *App) { a.SplitEditor(true) }},
		{ID: "view.splitDown", Title: "向下拆分编辑器", Group: "视图", Mods: alt | cmd, Key: ui.KeyBackslash,
			Enabled: hasDoc, Run: func(a *App) { a.SplitEditor(false) }},
		{ID: "view.openInOtherGroup", Title: "在另一组里再开一份", Group: "视图", Mods: shift | cmd, Key: ui.KeyBackslash,
			Enabled: func(a *App) bool { return a.CanMirror(a.CurrentDoc()) }, Run: (*App).OpenMirrorCurrent},
		{ID: "view.mergeGroups", Title: "合并所有编辑器组", Group: "视图", Enabled: (*App).Split, Run: (*App).MergeGroups},
		{ID: "diff.unified", Title: "统一 diff", Group: "视图", Sep: true, Mods: alt | cmd, Key: ui.KeyL, Context: DiffTab,
			Checked: func(a *App) bool { return a.St.Unified }, Run: (*App).ToggleLayout},
		{ID: "diff.full", Title: "全文 diff", Group: "视图", Mods: alt | cmd, Key: ui.KeyF, Context: DiffTab,
			Checked: func(a *App) bool { return a.St.FullDiff }, Run: (*App).ToggleScope},
		{ID: "diff.ignoreTrim", Title: "忽略行首行尾空白", Group: "视图", Context: DiffTab,
			Enabled: func(a *App) bool { d := a.CurrentDoc(); return d != nil && d.UsingGed() },
			Checked: func(a *App) bool { return a.St.DiffTrim }, Run: (*App).ToggleDiffTrim},
		{ID: "diff.editInPlace", Title: "在 Diff 里就地编辑", Group: "视图", Context: DiffTab,
			Enabled: func(a *App) bool { d := a.CurrentDoc(); return DiffEditing(d) || a.CanEditDiff(d) },
			Checked: func(a *App) bool { return DiffEditing(a.CurrentDoc()) },
			Run:     func(a *App) { a.ToggleDiffEdit(a.CurrentDoc()) }},
		{ID: "diff.nextFile", Title: "下一个文件", Group: "视图", Mods: alt, Key: ui.KeyJ, Context: DiffTab,
			Run: func(a *App) { a.StepFile(1) }},
		{ID: "diff.prevFile", Title: "上一个文件", Group: "视图", Mods: alt, Key: ui.KeyK, Context: DiffTab,
			Run: func(a *App) { a.StepFile(-1) }},
		{ID: "diff.compareWithSel", Title: "比较当前文件与已选项目", Group: "视图", Enabled: (*App).CanCompareCurrent, Run: (*App).CompareCurrentWithSel},
		{ID: "view.softWrap", Title: "软换行", Group: "视图", Sep: true, Mods: alt, Key: ui.KeyZ,
			Enabled: func(a *App) bool { return canWrap(a.CurrentDoc()) },
			Checked: func(a *App) bool { d := a.CurrentDoc(); return canWrap(d) && a.WrapOf(d) }, Run: (*App).ToggleSoftWrap},
		{ID: "view.whitespace", Title: "显示空白字符", Group: "视图",
			Checked: func(a *App) bool { return a.St.Settings.Whitespace == "all" }, Run: (*App).ToggleWhitespace},
		{ID: "view.stickyScroll", Title: "粘性滚动", Group: "视图",
			Checked: func(a *App) bool { return !a.St.Settings.NoStickyScroll }, Run: (*App).ToggleStickyScroll},
		{ID: "files.ignored", Title: "显示被忽略的文件", Group: "视图",
			Checked: func(a *App) bool { return a.St.Settings.ShowIgnored }, Run: (*App).ToggleShowIgnored},
		{ID: "view.openEditors", Title: "打开的编辑器", Group: "视图", // 侧栏文件模式上面那一段，和设置 → 文件树那一项是同一个
			Checked: func(a *App) bool { return a.St.Settings.ShowOpenEditors }, Run: (*App).ToggleOpenEditors},
		{ID: "tree.expandChangedAll", Title: "展开所有仓库有改动的目录", Group: "视图", // 和文件树空白处右键的那一项一样，侧栏切到文件
			Enabled: func(a *App) bool { return slices.ContainsFunc(a.Repos, HasChanges) },
			Run:     func(a *App) { a.ShowSidebar(workspace.ModeFiles); a.ExpandAllChanged() }},
		{ID: "view.markdownPreview", Title: "Markdown / SVG 预览", Group: "视图", Mods: shift | cmd, Key: ui.KeyV,
			Enabled: func(a *App) bool { d := a.CurrentDoc(); return d != nil && d.CanPreview() },
			Checked: func(a *App) bool { d := a.CurrentDoc(); return d != nil && d.Preview }, Run: (*App).TogglePreview},
		{ID: "view.markdownSidePreview", Title: "在旁边预览 Markdown", Group: "视图", Mods: alt | shift | cmd, Key: ui.KeyV,
			Enabled: func(a *App) bool { return a.CanSidePreview() },
			Checked: (*App).sidePreviewOn, Run: (*App).ToggleSidePreview},
		{ID: "view.markdownLockPreview", Title: "锁定 Markdown 预览", Group: "视图", // 锁定的并排预览不跟着换到别的 Markdown 标签
			Enabled: func(a *App) bool { return a.lockTarget() != nil },
			Checked: func(a *App) bool { pv := a.lockTarget(); return pv != nil && pv.MDLocked }, Run: (*App).ToggleLockPreview},
		{ID: "view.hex", Title: "以十六进制查看", Group: "视图",
			Enabled: func(a *App) bool { return a.CanHex(a.CurrentDoc()) }, Checked: (*App).hexOn, Run: (*App).ToggleHex},
		{ID: "view.blame", Title: "显示 blame 装订线", Group: "视图", Mods: ctrl | cmd, Key: ui.KeyB,
			Enabled: func(a *App) bool { return a.CanBlame(a.CurrentDoc()) },
			Checked: func(a *App) bool { d := a.CurrentDoc(); return d != nil && d.ShowBlame }, Run: (*App).ToggleBlame},
		{ID: "view.inlineBlame", Title: "显示行内 blame", Group: "视图", // 所有标签一起，和设置 Git 页那一项是同一个
			Checked: func(a *App) bool { return a.St.Settings.InlineBlame }, Run: (*App).ToggleInlineBlame},

		// 终端（菜单栏）：对当前仓库当前终端标签里有键盘的那一格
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

		// Git
		{ID: "git.fetch", Title: "抓取（fetch --prune）", Group: "Git", Enabled: hasRepo, Why: repoWhy(FetchWhy), Run: withRepo((*App).Fetch)},
		{ID: "git.pull", Title: "拉取", Group: "Git", Mods: shift | cmd, Key: ui.KeyU,
			Enabled: hasRepo, Why: repoWhy(PullWhy), Run: withRepo((*App).Pull)},
		{ID: "git.push", Title: "推送", Group: "Git", Mods: alt | cmd, Key: ui.KeyP, Enabled: hasRepo, Why: repoWhy(PushWhy), Run: withRepo((*App).Push)},
		{ID: "git.pushForce", Title: "强制推送（--force-with-lease）…", Group: "Git",
			Enabled: hasRepo, Why: repoWhy(PushForceWhy), Run: withRepo((*App).PushForce)},
		{ID: "git.sync", Title: "同步（拉取再推送）", Group: "Git", Enabled: hasRepo, Why: repoWhy(SyncWhy), Run: withRepo((*App).Sync)},
		{ID: "git.fetchAll", Title: "全部抓取", Group: "Git", Sep: true, Mods: shift | cmd, Key: ui.KeyR,
			Enabled: hasGitRepo, Run: (*App).FetchAll},
		{ID: "git.pullAll", Title: "全部拉取", Group: "Git", Mods: alt | shift | cmd, Key: ui.KeyU,
			Enabled: hasGitRepo, Run: (*App).PullAll},
		{ID: "git.cancel", Title: "取消正在跑的 git 命令", Group: "Git",
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.Running() != nil }, Run: withRepo((*App).CancelOp)},
		{ID: "git.stopAll", Title: "停止全部抓取 / 拉取", Group: "Git",
			Enabled: func(a *App) bool { return a.Batch != nil }, Run: (*App).StopBatch},
		{ID: "git.stageAll", Title: "暂存全部", Group: "Git", Sep: true, Enabled: hasRepo, Why: repoWhy(StageAllWhy), Run: withRepo((*App).StageAll)},
		{ID: "git.unstageAll", Title: "取消全部暂存", Group: "Git", Enabled: hasRepo, Why: repoWhy(UnstageAllWhy), Run: withRepo((*App).UnstageAll)},
		{ID: "git.discardAll", Title: "丢弃所有未暂存改动…", Group: "Git", Enabled: hasRepo, Why: repoWhy(DiscardAllWhy), Run: withRepo((*App).DiscardAll)},
		{ID: "git.commitPush", Title: "提交并推送", Group: "Git", Sep: true, Enabled: hasRepo, Why: repoWhy(CommitPushWhy), Run: withRepo((*App).CommitPush)},
		{ID: "git.amend", Title: "修改上一次提交…", Group: "Git",
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.Extra.Head != "" },
			Checked: func(a *App) bool { r := a.Current(); return r != nil && r.Amend },
			Run:     withRepo(func(a *App, r *Repo) { a.SetAmend(r, !r.Amend); a.ShowCommit(r) })},
		{ID: "git.undoCommit", Title: "撤销上次提交", Group: "Git",
			Enabled: hasRepo, Why: repoWhy(UndoWhy), Run: withRepo((*App).UndoCommit)},
		{ID: "git.continue", Title: "继续合并 / 变基", Group: "Git",
			Enabled: func(a *App) bool {
				r := a.Current()
				return r != nil && r.Extra.Ongoing != git.NoOp && r.Status.Conflicts == 0
			},
			Run: withRepo((*App).ContinueOngoing)},
		{ID: "git.skip", Title: "跳过这个提交…", Group: "Git",
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.Extra.Ongoing.SkipArgs() != nil },
			Run:     withRepo((*App).SkipOngoing)},
		{ID: "git.abort", Title: "中止合并 / 变基…", Group: "Git",
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.Extra.Ongoing != git.NoOp },
			Run:     withRepo((*App).AbortOngoing)},
		{ID: "git.rebaseInteractive", Title: "交互式变基…", Group: "Git", Enabled: canRebaseHere, Run: (*App).RebaseHere},
		{ID: "git.stash", Title: "贮藏改动（stash）", Group: "Git", Sep: true, Enabled: hasRepo, Why: repoWhy(StashWhy), Run: withRepo((*App).Stash)},
		{ID: "git.stashPop", Title: "弹出贮藏（stash pop）", Group: "Git",
			Enabled: hasRepo, Why: repoWhy(StashPopWhy), Run: withRepo((*App).StashPop)},
		{ID: "git.openWeb", Title: "在网页打开仓库", Group: "Git", Sep: true,
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.Extra.Web.OK() },
			Run:     withRepo(func(a *App, r *Repo) { a.OpenWeb(a.WebOf(r).Base) })},
		{ID: "git.newBranch", Title: "新建分支…", Group: "Git", Sep: true, Mods: alt | shift | cmd, Key: ui.KeyB, // 不用 ⇧⌘B（给了运行任务）
			Enabled: hasRepo, Run: func(a *App) { a.OpenNewBranch(nil, "") }},
		{ID: "git.newWorktree", Title: "新建工作树…", Group: "Git", Sep: true,
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.Loaded && r.Err == nil },
			Run:     withRepo((*App).NewWorktree)},
		{ID: "git.refreshWorktrees", Title: "刷新工作树", Group: "Git", Enabled: hasRepo, Run: withRepo((*App).RefreshWorktrees)},
		{ID: "git.pruneWorktrees", Title: "清理失效的工作树…", Group: "Git",
			Enabled: func(a *App) bool { r := a.Current(); return r != nil && r.HasWorktrees() }, Run: withRepo((*App).PruneWorktrees)},
	}

	// 仓库：⌘1–9 切仓库，文件树和 Git 栏滚到它那一段（菜单里显示仓库名，见 menu.go）
	for i := range 9 {
		cs = append(cs, &Command{ID: fmt.Sprintf("repo.%d", i+1), Title: fmt.Sprintf("跳到第 %d 个仓库", i+1), Group: "仓库",
			Mods: cmd, Key: ui.Key0 + ui.Key(i+1),
			Enabled: func(a *App) bool { return i < len(a.Repos) },
			Run:     func(a *App) { a.JumpRepo(i) }})
	}
	cs = append(cs,
		&Command{ID: "repo.add", Title: "添加仓库…", Group: "仓库", Sep: true, Mods: shift | cmd, Key: ui.KeyO, Enabled: hasWs, Run: (*App).ChooseRepoDir},
		&Command{ID: "repo.clone", Title: "克隆仓库…", Group: "仓库", Run: (*App).OpenClone}, // 空工作区也能克隆：克隆完当工作区打开
		&Command{ID: "repo.showHidden", Title: "显示移除的工作区仓库", Group: "仓库",
			Enabled: func(a *App) bool { return len(a.St.Hidden) > 0 }, Run: (*App).ShowAllRepos},

		// 应用菜单（菜单栏最左边那个）
		&Command{ID: "app.about", Title: "关于 Grove", Group: AppGroup, Run: func(a *App) {
			if a.OpenAbout != nil {
				a.OpenAbout()
			}
		}},
		&Command{ID: "app.checkUpdates", Title: "检查更新…", Group: AppGroup,
			Enabled: func(*App) bool { return Updates != nil }, Run: (*App).CheckUpdates},
		&Command{ID: "app.settings", Title: "设置…", Group: AppGroup, Sep: true, Mods: cmd, Key: ui.KeyComma, Run: func(a *App) {
			if a.OpenSettings != nil {
				a.OpenSettings()
			}
		}},
		&Command{ID: "app.settingsJSON", Title: "编辑设置文件（JSON）…", Group: AppGroup, Run: (*App).OpenSettingsDoc},
		&Command{ID: "app.settingsExport", Title: "导出设置…", Group: AppGroup, Run: func(a *App) { a.ExportSettings(a.Win) }},
		&Command{ID: "app.settingsImport", Title: "导入设置…", Group: AppGroup, Run: func(a *App) { a.ImportSettings(a.Win) }},
		&Command{ID: "app.settingsReset", Title: "恢复默认设置…", Group: AppGroup, Run: (*App).ResetSettings},

		// 编辑器：编辑器有焦点时它自己接这些键；没焦点（焦点在文件树、终端）或从命令面板来时走这里。
		// 不进菜单栏：⌥⌘F 在菜单里是 Diff 的全文 diff，同一个键按当前标签分派（RunKey）
		// ged 画的 Diff 标签也走这两条：开它自己的查找条、跳下一处（mygo 那个 Diff 有焦点时自己接）
		&Command{ID: "edit.find", Title: "查找…", Mods: cmd, Key: ui.KeyF, Context: Editor, Enabled: canFind, Run: findIn(editor.Find, 0), ed: editor.Find},
		&Command{ID: "edit.replace", Title: "替换…", Mods: alt | cmd, Key: ui.KeyF, Context: Editor, Enabled: canReplace, Run: replaceIn, ed: editor.FindReplace},
		&Command{ID: "edit.findNext", Title: "查找下一个", Mods: cmd, Key: ui.KeyG, Context: Editor, Enabled: canFind, Run: findIn(editor.FindNext, 1), ed: editor.FindNext},
		&Command{ID: "edit.goToLine", Title: "跳到行…", Mods: ctrl, Key: ui.KeyG, Context: Editor, Enabled: canFind, Run: goToLine, ed: editor.GoToLine},
		// ⇧⌘O 是添加仓库，跳到符号换成 ⌃⇧O
		&Command{ID: "editor.symbol", Title: "跳到符号…", Mods: ctrl | shift, Key: ui.KeyO, Context: Editor, Enabled: hasEditor,
			Run: func(a *App) { a.OpenPalette("@") }},
		// 查找引用（references.go）：光标处的名字在侧栏搜索里整词搜整个工作区
		&Command{ID: "editor.findReferences", Title: "查找引用", Mods: shift, Key: ui.KeyF12, Context: Editor,
			Enabled: func(a *App) bool { return CanGoToDefinition(a.CurrentDoc()) },
			Run:     func(a *App) { d := a.CurrentDoc(); a.FindReferences(d, d.St.Cursor()) }},
		// 签名帮助（lspsig.go）：语言服务器开着、就绪时；不然灰着，后面写原因
		&Command{ID: "editor.signatureHelp", Title: "签名帮助", Mods: shift | cmd, Key: ui.KeySpace, Context: Editor,
			Enabled: func(a *App) bool { return a.SignatureWhy(a.CurrentDoc()) == "" },
			Why:     func(a *App) string { return a.SignatureWhy(a.CurrentDoc()) },
			Run:     func(a *App) { a.SignatureHelp(a.CurrentDoc()) }},
		// 语言服务器的写操作（lsprename.go、lspaction.go）：开着、就绪、支持时；不然灰着，后面写原因。改到别的文件先开预览，
		// 按“应用”才写（lspedit.go）。F2 在文件树里是重命名文件：键盘在文件树时文件树自己先接
		&Command{ID: "editor.rename", Title: "重命名符号…", Key: ui.KeyF2, Context: Editor,
			Why: func(a *App) string { return a.RenameSymbolWhy(a.CurrentDoc()) },
			Run: func(a *App) { a.RenameSymbol(a.CurrentDoc()) }},
		&Command{ID: "editor.codeAction", Title: "代码操作…", Mods: cmd, Key: ui.KeyPeriod, Context: Editor,
			Why: func(a *App) string { return a.CodeActionWhy(a.CurrentDoc()) },
			Run: func(a *App) { a.CodeAction(a.CurrentDoc()) }},
		// 外部命令（app/format.go）；这种语言没有命令时照样能按，提示里说为什么。键由编辑器自己接（ui.docKeys）：
		// 登记在窗口上的话编辑器拿不到这个键，macOS 照样把 ⇧⌥F 打出的 Ï 送进编辑器
		&Command{ID: "editor.format", Title: "格式化文档", Mods: shift | alt, Key: ui.KeyF, Context: Editor, Local: true,
			Enabled: func(a *App) bool { return CanFormat(a.CurrentDoc()) }, Run: func(a *App) { a.Format(a.CurrentDoc()) }},
		// 检查（lint.go）：不看“保存时检查”开没开；没有命令时照样能按，提示里说
		&Command{ID: "lint.run", Title: "检查当前文件", Context: Editor,
			Enabled: func(a *App) bool { return CanLint(a.CurrentDoc()) }, Run: func(a *App) { a.Lint(a.CurrentDoc()) }},
		// 代码片段（snippets.go）：命令面板里列当前语言和所有语言的，回车插到光标处；敲前缀时补全里也有
		&Command{ID: "edit.insertSnippet", Title: "插入片段…", Context: Editor,
			Enabled: (*App).CanInsertSnippet, Run: func(a *App) { a.OpenPalette(">snip ") }},
		// 语言服务器（lsp.go）：只进命令面板，没有快捷键；开关是设置里那一项（存进 state.json）
		&Command{ID: "lsp.restart", Title: "重启语言服务器", Context: Editor, Run: func(a *App) { a.LSPRestart("") }},
		&Command{ID: "lsp.stop", Title: "停止所有语言服务器", Context: Editor, Run: func(a *App) { a.LSPStop("") }},
		&Command{ID: "lsp.log", Title: "显示语言服务器日志", Context: Editor, Run: (*App).ShowLSPLog},
		lspToggle(lsp.Gopls, "启用 Go 语言服务器"),
		lspToggle(lsp.TSServer, "启用 TypeScript 语言服务器"),
		lspToggle(lsp.Clangd, "启用 C/C++ 语言服务器"),
		lspToggle(lsp.RustAnalyzer, "启用 Rust 语言服务器"),
		lspToggle(lsp.TyServer, "启用 Python 语言服务器"),
		lspToggle(lsp.Ruff, "启用 ruff 语言服务器"),

		// 局部快捷键：由对应的界面元素处理，这里登记好让冲突测试和快捷键文档覆盖到
		&Command{ID: "merge.next", Title: "下一处冲突", Mods: alt, Key: ui.KeyF7, Context: Editor},
		&Command{ID: "merge.prev", Title: "上一处冲突", Mods: alt | shift, Key: ui.KeyF7, Context: Editor},
		&Command{ID: "merge.nextAlt", Title: "下一处冲突", Mods: ctrl | alt, Key: ui.KeyDown, Context: Editor},
		&Command{ID: "merge.prevAlt", Title: "上一处冲突", Mods: ctrl | alt, Key: ui.KeyUp, Context: Editor},
		&Command{ID: "merge.ours", Title: "冲突：用我的", Mods: ctrl | alt, Key: ui.Key1, Context: Editor},
		&Command{ID: "merge.theirs", Title: "冲突：用他们的", Mods: ctrl | alt, Key: ui.Key2, Context: Editor},
		&Command{ID: "merge.both", Title: "冲突：两个都要", Mods: ctrl | alt, Key: ui.Key3, Context: Editor},
		// 行级暂存：Diff 里点行号选几行以后，底下那一栏的按钮和命令面板里的这几个
		&Command{ID: "diff.stageLines", Title: "暂存选中的行", Context: DiffTab,
			Enabled: func(a *App) bool { s, _, _ := LinesOps(a.CurrentDoc()); return s }, Run: func(a *App) { a.StageLines(a.CurrentDoc()) }},
		&Command{ID: "diff.unstageLines", Title: "取消暂存选中的行", Context: DiffTab,
			Enabled: func(a *App) bool { _, u, _ := LinesOps(a.CurrentDoc()); return u }, Run: func(a *App) { a.UnstageLines(a.CurrentDoc()) }},
		&Command{ID: "diff.discardLines", Title: "丢弃选中的行…", Context: DiffTab,
			Enabled: func(a *App) bool { _, _, d := LinesOps(a.CurrentDoc()); return d }, Run: func(a *App) { a.DiscardLines(a.CurrentDoc()) }},
		// J / K 由 mygo 的 Diff 自己接（ui/tabs.go hunkKeys；ged 的并排 Diff 是 ui/gedview.go gedKeys），Run 给命令面板和标签条上的按钮
		&Command{ID: "diff.nextHunk", Title: "下一处改动", Key: ui.KeyJ, Context: DiffTab, Local: true,
			Enabled: func(a *App) bool { return CanGoToHunk(a.CurrentDoc(), 1) }, Run: func(a *App) { a.GoToHunk(a.CurrentDoc(), 1) }},
		&Command{ID: "diff.prevHunk", Title: "上一处改动", Key: ui.KeyK, Context: DiffTab, Local: true,
			Enabled: func(a *App) bool { return CanGoToHunk(a.CurrentDoc(), -1) }, Run: func(a *App) { a.GoToHunk(a.CurrentDoc(), -1) }},
		// 编辑器装订线上的改动块（peek.go）：不配默认键，光标在块里时可用；点改动条是同一件事
		&Command{ID: "diff.peekHunk", Title: "就地看这处改动", Context: Editor,
			Enabled: func(a *App) bool {
				d := a.CurrentDoc()
				return d != nil && d.Buf != nil && HunkAt(DocHunks(d), d.St.CursorPos().Line, d.Buf.LineCount()) >= 0
			},
			Run: func(a *App) { d := a.CurrentDoc(); a.TogglePeek(d, d.St.CursorPos().Line) }},
		&Command{ID: "commit", Title: "提交", Mods: cmd, Key: ui.KeyEnter, Context: CommitBox},
		&Command{ID: "search.replaceOne", Title: "替换选中的一处 / 文件", Mods: cmd, Key: ui.KeyEnter, Context: SearchList},
		&Command{ID: "search.dismiss", Title: "排除选中的一处 / 文件", Key: ui.KeyBackspace, Context: SearchList},
		// Git 栏的列表有焦点时由列表自己接键（ui/gitbar.go），作用于选中的变更；Run 也给命令面板
		&Command{ID: "changes.toggleStage", Title: "暂存 / 取消暂存选中的变更", Key: ui.KeySpace, Context: GitList,
			Enabled: func(a *App) bool { return a.CanToggleStage(a.KeyChanges()) }, Run: (*App).ToggleStageChosen},
		&Command{ID: "changes.discard", Title: "丢弃选中的改动…", Mods: cmd, Key: ui.KeyBackspace, Context: GitList,
			Enabled: func(a *App) bool { return CountChanges(a.KeyChanges(), CanStage) > 0 }, Run: (*App).DiscardChosen},
		&Command{ID: "tree.expand", Title: "展开目录 / 仓库", Key: ui.KeyRight, Context: FileTree},
		&Command{ID: "tree.collapse", Title: "收起目录 / 仓库，或走到上一级", Key: ui.KeyLeft, Context: FileTree},
		&Command{ID: "tree.open", Title: "固定打开文件", Key: ui.KeyEnter, Context: FileTree},
		&Command{ID: "tree.openSide", Title: "在侧边打开", Mods: alt, Key: ui.KeyEnter, Context: FileTree},
		&Command{ID: "tree.quickLook", Title: "快速查看", Key: ui.KeySpace, Context: FileTree},
		&Command{ID: "tree.rename", Title: "重命名…", Key: ui.KeyF2, Context: FileTree},
		&Command{ID: "tree.trash", Title: "移到废纸篓…", Mods: cmd, Key: ui.KeyBackspace, Context: FileTree},
		&Command{ID: "tree.copy", Title: "复制文件", Mods: cmd, Key: ui.KeyC, Context: FileTree},
		&Command{ID: "tree.paste", Title: "粘贴文件", Mods: cmd, Key: ui.KeyV, Context: FileTree},
		// ⌘D 在菜单栏里是终端的"左右分屏"：菜单接到按键、RunKey 分派，键盘在文件树里时落到这里
		&Command{ID: "tree.duplicate", Title: "创建副本", Mods: cmd, Key: ui.KeyD, Context: FileTree, Run: (*App).DuplicateChosen},
		// ⌘Z 在窗口里先被菜单栏"编辑"的撤销接走，键盘在文件树里时 treeCommands 接（没有菜单栏时文件树自己接），
		// 这里只进文档；命令面板和菜单栏用的是"文件"里的 tree.undo
		&Command{ID: "tree.undoKey", Title: "撤销上次文件操作", Mods: cmd, Key: ui.KeyZ, Context: FileTree},
	)
	cs = append(cs, editorCommands(cs)...)
	// 当前仓库是普通文件夹（不是 Git 仓库）时 git 命令都不能用；刷新、取消、全部抓取 / 拉取 / 停止不看当前仓库，
	// "运行 git 命令…"留着（能 git init，别的命令 RunCommand 会说不行）。
	for _, c := range cs {
		switch c.ID {
		case "git.refresh", "git.command", "git.cancel", "git.fetchAll", "git.pullAll", "git.stopAll":
			continue
		}
		if en := c.Enabled; strings.HasPrefix(c.ID, "git.") {
			c.Enabled = func(a *App) bool { r := a.Current(); return r != nil && !r.Plain && (en == nil || en(a)) }
		}
	}
	return cs
}

// edFlags 是编辑器自带命令的限制：edits 会改文字（只读的标签上不能用），hunk 要有 HEAD 基准，
// whole 扫一遍整篇文字、在主线程上（超过 MaxWholeTextBytes 不能用）。
type edFlags uint8

const (
	edits edFlags = 1 << iota
	hunk
	whole
)

// MaxWholeTextBytes 是扫整篇文字的编辑器命令能用的最大文件：mygo 的全部折叠在主线程上算所有折叠范围，
// 1 MB 真代码约 0.2 s、折叠范围密的约 1.5 s，64 MB 要一分多钟；把全选拆成每行一个光标 64 MB 要 19 s。
const MaxWholeTextBytes = 1 << 20

// editorTable 是编辑器自带、只进命令面板的命令（mygo 的 editor.Command）。
var editorTable = []struct {
	cmd     editor.Command
	title   string
	section string
	flags   edFlags
}{
	{editor.Fold, "折叠", "折叠", 0},
	{editor.Unfold, "展开", "折叠", 0},
	{editor.ToggleFold, "折叠 / 展开", "折叠", 0},
	{editor.FoldAll, "全部折叠", "折叠", whole},
	{editor.UnfoldAll, "全部展开", "折叠", 0},
	{editor.FoldRecursive, "递归折叠", "折叠", whole},
	{editor.UnfoldRecursive, "递归展开", "折叠", 0},
	{editor.FoldSelection, "折叠选中的行", "折叠", 0},
	{editor.FoldLevel1, "折叠到第 1 级", "折叠", whole},
	{editor.FoldLevel2, "折叠到第 2 级", "折叠", whole},
	{editor.FoldLevel3, "折叠到第 3 级", "折叠", whole},
	{editor.FoldLevel4, "折叠到第 4 级", "折叠", whole},
	{editor.FoldLevel5, "折叠到第 5 级", "折叠", whole},
	{editor.FoldLevel6, "折叠到第 6 级", "折叠", whole},
	{editor.FoldLevel7, "折叠到第 7 级", "折叠", whole},

	{editor.AddCursorAbove, "在上一行加光标", "多光标与选择", 0},
	{editor.AddCursorBelow, "在下一行加光标", "多光标与选择", 0},
	{editor.SelectNext, "加选下一个相同的", "多光标与选择", 0},
	{editor.SelectPrevious, "加选上一个相同的", "多光标与选择", 0},
	{editor.SelectAllMatches, "选中所有相同的", "多光标与选择", whole},
	{editor.SplitSelectionIntoLines, "把选区拆成每行一个光标", "多光标与选择", whole},
	{editor.SelectLine, "选中当前行", "多光标与选择", 0},
	{editor.SelectLarger, "扩大选区", "多光标与选择", 0},
	{editor.SelectSmaller, "缩小选区", "多光标与选择", 0},
	{editor.UndoSelection, "撤销选区变化", "多光标与选择", 0},
	{editor.RedoSelection, "重做选区变化", "多光标与选择", 0},
	{editor.MoveToBracket, "跳到匹配的括号", "多光标与选择", 0},
	{editor.SelectToBracket, "选到匹配的括号", "多光标与选择", 0},

	{editor.MoveLinesUp, "上移行", "行", edits},
	{editor.MoveLinesDown, "下移行", "行", edits},
	{editor.DuplicateLinesUp, "向上复制行", "行", edits},
	{editor.DuplicateLinesDown, "向下复制行", "行", edits},
	{editor.DuplicateSelection, "重复选中的内容", "行", edits},
	{editor.DeleteLine, "删除行", "行", edits},
	{editor.JoinLines, "合并行", "行", edits},
	{editor.Transpose, "对调光标两边的字符", "行", edits},
	{editor.Indent, "增加缩进", "行", edits},
	{editor.Outdent, "减少缩进", "行", edits},
	{editor.ToggleComment, "切换行注释", "行", edits},
	{editor.ToggleBlockComment, "切换块注释", "行", edits},
	{editor.SortLines, "按升序排列行", "行", edits},
	{editor.SortLinesCaseInsensitive, "按升序排列行（不分大小写）", "行", edits},
	{editor.ReverseLines, "反转行的顺序", "行", edits},
	{editor.UniqueLines, "删掉重复的行", "行", edits},
	{editor.TrimTrailingWhitespace, "去掉行尾空白", "行", edits},

	{editor.Uppercase, "转成大写", "大小写", edits},
	{editor.Lowercase, "转成小写", "大小写", edits},
	{editor.TitleCase, "转成词首大写", "大小写", edits},
	{editor.SnakeCase, "转成 snake_case", "大小写", edits},
	{editor.KebabCase, "转成 kebab-case", "大小写", edits},
	{editor.CamelCase, "转成 camelCase", "大小写", edits},
	{editor.PascalCase, "转成 PascalCase", "大小写", edits},

	{editor.FindPrevious, "查找上一个", "查找", 0},
	{editor.UseSelectionForFind, "用选中的文字查找", "查找", 0},
	{editor.FindInSelection, "在选区里查找", "查找", 0},

	{editor.GoToDefinition, "跳到定义", "代码", 0},
	{editor.ShowHover, "显示悬停提示", "代码", 0},
	{editor.ShowCompletions, "提示补全", "代码", edits},

	{editor.ScrollCursorCenter, "把光标滚到中间", "其他", 0},
	{editor.NextHunk, "下一处改动", "其他", hunk},
	{editor.PreviousHunk, "上一处改动", "其他", hunk},
	{editor.RevertHunk, "丢弃这一块", "其他", edits | hunk},
}

// editorCommands 把 editorTable 注册成命令，ID 是 "editor." 加 mygo 的英文名（命令面板也按英文名搜）。
// Key 留 0、Local：不进菜单栏和窗口快捷键，编辑器有焦点时按键由它自己接；Hint 是它的默认键里第一下不归菜单的那条
// （菜单的快捷键先于编辑器接到按键，⌘K 是"运行 git 命令…"，所以 ⌘K 开头的和弦都不显示）。改了键的（keybind.go）
// Key 是新键，由 EditorBindings 交给编辑器。State.Run 不管 ReadOnly，所以 Run 自己再查一遍 Enabled，不只靠面板灰掉。
func editorCommands(menu []*Command) []*Command {
	defs, taken := editor.DefaultBindings(), menuTaken(menu)
	var cs []*Command
	for _, e := range editorTable {
		en := hasEditor
		if f := e.flags; f != 0 {
			en = func(a *App) bool {
				d := a.CurrentDoc()
				return hasEditor(a) && (f&edits == 0 || d.Editable()) && (f&hunk == 0 || d.Base != nil && !d.NoBase) &&
					(f&whole == 0 || d.Buf.Len() <= MaxWholeTextBytes)
			}
		}
		hint, b, ok := edHint(defs, e.cmd, taken)
		if !ok || b.ThenKey != 0 {
			b.Key = 0
		}
		cs = append(cs, &Command{ID: "editor." + e.cmd.String(), Title: e.title, Context: Editor, Section: e.section,
			Hint: hint, Enabled: en, Run: inEditorChecked(en, func(d *docs.Doc) { d.Run(e.cmd) }), Local: true, ed: e.cmd,
			hintMods: b.Mods, hintKey: b.Key})
	}
	// 折叠导入不是 mygo 的命令（打开文件时编辑器可以自己折一次），排在折叠那几条后面
	imports := &Command{ID: "editor.foldImports", Title: "折叠导入", Context: Editor, Section: "折叠", Enabled: hasEditor,
		Run: inEditorChecked(hasEditor, foldImports)}
	i := slices.IndexFunc(cs, func(c *Command) bool { return c.Section != "折叠" })
	return slices.Insert(cs, i, imports)
}

// inEditorChecked 是编辑器自带命令的 Run：先查 Enabled（只读的标签上改文字的命令什么都不做），
// 再在当前标签的编辑器里执行；面板关掉后键盘回到编辑器，多光标、选中的结果能接着敲。
func inEditorChecked(en func(a *App) bool, fn func(d *docs.Doc)) func(a *App) {
	return func(a *App) {
		if !en(a) {
			return
		}
		fn(a.CurrentDoc())
		a.FocusDoc = true
	}
}

// foldImports 折起文件开头的导入：ged 的单栏编辑器折第一段 import，mygo 的编辑器自己认。
func foldImports(d *docs.Doc) {
	if d.UsingEd() {
		d.Ed.FoldImports()
		return
	}
	d.St.FoldImports()
}

// Find 是 id 对应的命令；没有为 nil。
func Find(id string) *Command {
	for _, c := range Commands {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Exec 按 id 执行命令（按钮、菜单、快捷键都走这里）；不能用时什么都不做。
func (a *App) Exec(id string) {
	c := Find(id)
	if c == nil {
		panic("没有命令 " + id)
	}
	a.run(c)
}

func (a *App) run(c *Command) {
	if c.Run == nil {
		return
	}
	if !a.CanRun(c) {
		if why := a.WhyNot(c); why != "" { // 菜单栏不置灰：点了不能做的 Git 操作说为什么
			a.Toast = why
		}
		return
	}
	c.Run(a)
}

// CanRun 是命令现在能不能用：上下文对、Enabled 为真。
func (a *App) CanRun(c *Command) bool {
	if c.Context == DiffTab && !onDiffTab(a) || c.Context == Terminal && !a.TermFocused || c.Context == FileTree && !a.TreeFocused {
		return false
	}
	return (c.Enabled == nil || c.Enabled(a)) && a.WhyNot(c) == ""
}

// WhyNot 是命令现在不能做的原因（Why，只在 Enabled 为真时算）；没有原因或能做为空。
func (a *App) WhyNot(c *Command) string {
	if c.Why == nil || c.Enabled != nil && !c.Enabled(a) {
		return ""
	}
	return c.Why(a)
}

// windowKey 是快捷键由窗口（菜单栏或窗口根）分派的命令：全局、Diff 标签和编辑器的。
func windowKey(c *Command) bool {
	return c.Key != 0 && c.Run != nil && !c.Local && (c.Context == Global || c.Context == DiffTab || c.Context == Editor)
}

// RunKey 执行 mods+key 对应的、现在能用的第一个命令（如 ⌥⌘F：Diff 标签里是全文 diff，文件标签里是替换；
// ⌘W：键盘在终端里是关终端，否则关标签；⌘D：终端里是分屏，文件树里是创建副本），返回有没有执行。
func (a *App) RunKey(mods ui.Modifiers, key ui.Key) bool {
	for _, c := range Commands {
		if (windowKey(c) || (c.Context == Terminal || c.Context == FileTree) && c.Run != nil) && c.Mods == mods && c.Key == key && a.CanRun(c) {
			c.Run(a)
			return true
		}
	}
	return false
}

// BindShortcuts 在窗口根上登记全局、Diff 标签和编辑器的快捷键（同一个键只登记一次，由 RunKey 分派）；
// 在 View 的根上调。焦点里的元素先接键（编辑器有焦点时它自己处理查找、跳行）。
// 有菜单栏时菜单的快捷键先接到按键，这里是没有菜单（测试、WORKBENCH_PLAIN）时的同一套。
func (a *App) BindShortcuts(c *ui.Context) {
	type combo struct {
		mods ui.Modifiers
		key  ui.Key
	}
	seen := map[combo]bool{}
	for _, cmd := range Commands {
		k := combo{cmd.Mods, cmd.Key}
		if !windowKey(cmd) || seen[k] {
			continue
		}
		seen[k] = true
		c.OnShortcut(k.mods, k.key, func() { a.RunKey(k.mods, k.key) })
	}
}

var keyNames = map[ui.Key][2]string{ // 菜单快捷键里的名字、显示的符号
	ui.KeyEnter: {"Enter", "↩"}, ui.KeyMinus: {"-", "-"}, ui.KeyComma: {",", ","}, ui.KeyBackslash: {"\\", "\\"},
	ui.KeyLeft: {"Left", "←"}, ui.KeyRight: {"Right", "→"}, ui.KeyUp: {"Up", "↑"}, ui.KeyDown: {"Down", "↓"},
	ui.KeySpace: {"Space", "空格"}, ui.KeyBracketLeft: {"[", "["}, ui.KeyBracketRight: {"]", "]"},
	ui.KeyBackspace: {"Backspace", "⌫"}, ui.KeyEscape: {"Escape", "Esc"},
	ui.KeySlash: {"/", "/"}, ui.KeySemicolon: {";", ";"}, ui.KeyPeriod: {".", "."},
	ui.KeyBackquote: {"`", "`"}, ui.KeyEqual: {"=", "="}, ui.KeyQuote: {"'", "'"},
	// 默认键里没有、自定义（keybind.go）能用的
	ui.KeyTab: {"Tab", "⇥"}, ui.KeyDelete: {"Delete", "⌦"}, ui.KeyInsert: {"Insert", "Ins"}, ui.KeyHome: {"Home", "↖"},
	ui.KeyEnd: {"End", "↘"}, ui.KeyPageUp: {"PageUp", "⇞"}, ui.KeyPageDown: {"PageDown", "⇟"},
}

func keyName(k ui.Key, display bool) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return "F" + strconv.Itoa(int(k-ui.KeyF1)+1)
	}
	n := keyNames[k]
	if display {
		return i18n.T(n[1])
	}
	return n[0]
}

// Accel 是命令在菜单里的快捷键写法，如 "Cmd+Alt+L"；没有快捷键为空。
func (c *Command) Accel() string {
	if c.Key == 0 {
		return ""
	}
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Super, "Cmd"}, {ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if c.Mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, keyName(c.Key, false)), "+")
}

// Keys 是命令快捷键的显示写法，按 macOS 的顺序（⌃⌥⇧⌘），如 "⌥⌘L"；没有快捷键为空。
func (c *Command) Keys() string {
	if c.Key == 0 {
		return ""
	}
	return keysOf(c.Mods, c.Key)
}

func keysOf(mods ui.Modifiers, key ui.Key) string {
	var b strings.Builder
	for _, m := range []struct {
		mod  ui.Modifiers
		sign string
	}{{ui.Ctrl, "⌃"}, {ui.Alt, "⌥"}, {ui.Shift, "⇧"}, {ui.Super, "⌘"}} {
		if mods&m.mod != 0 {
			b.WriteString(m.sign)
		}
	}
	b.WriteString(keyName(key, true))
	return b.String()
}

// Tip 是按钮的工具提示：text（已经过 i18n.T 的）后面带上命令的快捷键，如 "刷新（⌘R）"。
func Tip(text, id string) string {
	c := Find(id)
	if c == nil {
		panic("没有命令 " + id)
	}
	if k := c.Keys(); k != "" {
		return text + i18n.Paren(k)
	}
	return text
}

// KeyText 是命令 id 现在的快捷键（⇧⌘P 这样，keybindings.json 改过的跟着变），没绑键是空串。
func KeyText(id string) string {
	c := Find(id)
	if c == nil {
		panic("没有命令 " + id)
	}
	return c.Keys()
}

// KeyHint 是讲到快捷键的提示文案：命令 id 有键时是 with（格式串，args 后面再跟一个 %s 是键），
// 没键时是 without（同一句去掉讲键的那段，只用 args），不会剩下一对空括号。两句都是原文，这里过 i18n。
// 键只在括号里、整段去掉就行的用 Tip。
func KeyHint(id, with, without string, args ...any) string {
	if k := KeyText(id); k != "" {
		return i18n.Tf(with, append(slices.Clip(args), k)...)
	}
	return i18n.Tf(without, args...)
}

// KeyList 是几个命令现在的快捷键连成的一句列举（⌘S、⌥⌘S），没绑键的不列；都没有是空串。
func KeyList(ids ...string) string {
	var keys []string
	for _, id := range ids {
		if k := KeyText(id); k != "" {
			keys = append(keys, k)
		}
	}
	return i18n.List(keys)
}

// Label 是命令在菜单和命令面板里显示的名字（当前语言的）。
func (c *Command) Label() string {
	if n, ok := strings.CutPrefix(c.ID, "repo."); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
		return i18n.Tf("跳到第 %d 个仓库", int(n[0]-'0'))
	}
	return i18n.T(c.Title)
}

// ShortcutDoc 是 docs/shortcuts.md 的内容，由注册表生成（commands_test.go 用 -update 写文件、平时比对）。
func ShortcutDoc() string {
	en := func(s string) string { // 文档是英文的：命令名、菜单、分组都用 en.json 里的译文
		if t := i18n.English()[s]; t != "" {
			return t
		}
		return s
	}
	var b strings.Builder
	b.WriteString("# Keyboard shortcuts\n\nThis file is generated from the command registry (`internal/app/commands.go`) by " +
		"`go test ./internal/app -run TestShortcutDoc -update`. Do not edit it by hand.\n\n")
	b.WriteString("⌘P (Quick Open) and ⇧⌘P (Command Palette) are the same overlay: input starting with `>` runs a command, " +
		"`>git ` runs a git command in the current repository (⌘K opens the palette with it already typed, even when the editor " +
		"has focus, because the menu gets ⌘K first), `:line` jumps to a line in the current file, and `name:line` opens a file " +
		"at that line; ⌥↩ on a file item opens it to the side. Esc closes dialogs and panels.\n\n" +
		"The same key can mean different commands in different contexts, dispatched by the current tab: ⌥⌘F is the full-file " +
		"diff in a Diff tab and Replace in a file tab. The editor's built-in ⇧⌘G (Find Previous) shares its key with the Git " +
		"sidebar: when there is a menu bar the menu gets it first, so it opens the Git sidebar; use ⇧↩ in the find bar for " +
		"Find Previous. The editor's built-in ⇧⌘H (Replace) likewise yields to the sidebar's search and replace (all " +
		"repositories); to replace only in the current file use ⌥⌘F.\n\n" +
		"⌘-click in the terminal: a file path (`path:line[:col]`, relative to the shell's current directory; `~/` and `file://` " +
		"also work) opens pinned in the editor at that line, a directory inside a repository is revealed in the file tree, and a " +
		"URL opens in the system browser.\n\n" +
		"While the keyboard is in a terminal, the keys in the Terminal section below belong to the terminal and override global " +
		"and editor commands on the same key: ⌘W closes the focused pane (with a single pane it closes the tab, asking first if " +
		"a command is running), ⌘K clears the screen (instead of opening the Command Palette with `>git `), and ⌘F / ⌘G / ⇧⌘G " +
		"search the terminal's scrollback. ⌃⇧` (new terminal tab) works wherever the keyboard is.\n\n" +
		"⌘= / ⌘- / ⌘0 zoom the interface (View menu; applies to all windows, and the status bar shows the zoom when it is not " +
		"100%). This also holds in the terminal: its own font-size keys (⌘= ⇧⌘= ⌘- ⌘0) are given up for interface zoom; change " +
		"the terminal font size on the Terminal page of Settings. In the Settings window ⌘F focuses the search field, and Esc " +
		"clears it when it has text.\n")
	for ctx := Global; ctx <= GitList; ctx++ {
		var rows []string
		for _, c := range Commands {
			if c.Context == ctx && c.Key != 0 {
				title := en(c.Title)
				if n, ok := strings.CutPrefix(c.ID, "repo."); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
					title = fmt.Sprintf(en("跳到第 %d 个仓库"), int(n[0]-'0'))
				}
				if c.Group != "" {
					title = en(c.Group) + " › " + title
				}
				rows = append(rows, fmt.Sprintf("| %s | %s |", strings.ReplaceAll(en(c.Keys()), "空格", "Space"), title))
			}
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n| Shortcut | Command |\n| --- | --- |\n%s\n", en(ctx.String()), strings.Join(rows, "\n"))
	}
	var rows []string
	for _, c := range Commands {
		if c.Section != "" {
			rows = append(rows, fmt.Sprintf("| %s | %s | %s |", strings.ReplaceAll(cmp.Or(c.Hint, "—"), "空格", "Space"), en(c.Section), en(c.Title)))
		}
	}
	fmt.Fprintf(&b, "\n## Built into the editor (mygo default keys)\n\n"+
		"The editor's own (mygo) commands are all in the ⇧⌘P Command Palette, searchable by their display name or their "+
		"English id (such as `foldAll`), grouped like \"Editor · Folding\". While the editor has focus you can also press the "+
		"keys in the table below (the editor handles them itself; they are not in the menu bar). Rows marked \"—\" are mygo "+
		"default keys whose first stroke is taken by the menu bar, so they can only be run from the Command Palette: ⌘K is "+
		"\"Run Git Command…\" and the menu gets it first, so mygo's ⌘K chords (⌘K ⌘0 fold all, ⌘K ⌘L toggle fold, ⌘K ⌘/ block "+
		"comment…) do not work in the window; ⇧⌘U (redo after undoing a selection change) is Pull, ⌥⌘L (find in selection) is "+
		"the unified diff, and ⇧⌘G (Find Previous) is the Git sidebar.\n\n"+
		"Commands that change text are unavailable in read-only tabs (history versions, big files); jumping to and reverting "+
		"changes needs a HEAD comparison; Fold All, Fold Level N, Fold Recursively, Select All Occurrences and Split Selection "+
		"into Lines scan the whole text and are unavailable on files over %d MB.\n\n| Shortcut | Group | Command |\n| --- | --- | --- |\n%s\n",
		MaxWholeTextBytes>>20, strings.Join(rows, "\n"))
	b.WriteString("\n## Customizing\n\n" +
		"The keys above are the defaults and can be changed: in Settings → Keyboard Shortcuts select a command, click " +
		"\"Change…\" and press the new key (⌫ removes the shortcut, Esc cancels), or edit `<state dir>/keybindings.json` " +
		"directly (normally `~/Library/Application Support/Grove/keybindings.json`; on the shortcuts page, ⋯ at the top right → " +
		"Open keybindings.json). The file is an array, one entry per command:\n\n```json\n" +
		`[
  {"command": "palette.commands", "key": "cmd+k"},
  {"command": "git.command", "key": ""}
]` + "\n```\n\n" +
		"- `command` is the command id: hover a command name on the shortcuts page to see it, and that page's search field " +
		"also matches ids. An empty `key` removes the command's shortcut; deleting the entry (or clicking \"Reset\" on the " +
		"shortcuts page) restores the default.\n" +
		"- `key` is modifiers plus a key joined by `+`, case-insensitive: modifiers `cmd` (`command`, `meta`, `⌘`), " +
		"`ctrl` (`control`, `⌃`), `alt` (`option`, `opt`, `⌥`), `shift` (`⇧`); symbols written at the front need no `+` " +
		"(`⇧⌘P`). Keys are `a`–`z`, `0`–`9`, `f1`–`f12`, `enter`, `escape` (`esc`), `backspace`, `tab`, `space`, `delete`, " +
		"`insert`, `home`, `end`, `pageup`, `pagedown`, `left`, `right`, `up`, `down` and `` - = , . / ; ' [ ] \\ ` `` " +
		"(or `minus`, `equal`, `comma`, `period`, `slash`, `semicolon`, `quote`, `bracketleft`, `bracketright`, " +
		"`backslash`, `backquote`).\n" +
		"- Conflicts are counted per receiver: the window (global, Diff tab, editor), the terminal, the file tree, the commit " +
		"box and the search results are each one receiver. Within one receiver the same key conflicts only if the contexts " +
		"match or one of them is global (⌥⌘F being one command in Diff tabs and another in the editor is fine): the changed " +
		"binding wins, the displaced command loses its key, and its row on the shortcuts page says what took it; if two " +
		"entries in the file use the same key, the later one wins.\n" +
		"- The editor's built-in commands (`editor.*`, the previous table) can be rebound too; once changed, mygo's default " +
		"key stops working.\n" +
		"- There are no chords (two-stroke keys like ⌘K ⌘0) and no `when` conditions.\n" +
		"- When the shortcuts page writes this file it rewrites it whole, one entry per line, so comments in the file are lost; " +
		"entries it cannot understand are kept as they are and listed at the top of the shortcuts page, while the rest take " +
		"effect. If the whole file cannot be read (it is not a JSON array) all default keys are used and the shortcuts page does " +
		"not write to it, so nothing is overwritten; after you fix it in the editor and save, it takes effect immediately.\n")
	return b.String()
}
