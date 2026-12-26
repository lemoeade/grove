package app

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/keys"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是命令注册表：每个动作只在这里定义一次（id、中文名、分组、快捷键、上下文、
// 能不能用、执行）。菜单栏（menu.go）、窗口快捷键（WindowKeys）、工具提示里的快捷键（Tip）
// 和 docs/shortcuts.md 都由它生成；快捷键冲突由 commands_test.go 的表测试保证。

// Context 是快捷键生效的焦点上下文。
type Context int

const (
	Global      Context = iota // 整个窗口
	Editor                     // 编辑器有焦点
	DiffTab                    // 当前标签是 Diff 标签
	FileTree                   // 侧栏文件树有焦点
	Terminal                   // 终端有焦点
	CommitBox                  // Git 栏的提交信息框有焦点
	SearchList                 // 侧栏搜索页的结果列表有焦点
	GitList                    // 侧栏 Git 栏的变更列表有焦点
	HistoryList                // 右栏历史里有焦点（列表、搜索框）
)

func (c Context) String() string {
	switch c {
	case Global:
		return "全局"
	case Editor:
		return "编辑器"
	case DiffTab:
		return "Diff"
	case FileTree:
		return "文件树"
	case Terminal:
		return "终端"
	case CommitBox:
		return "提交框"
	case SearchList:
		return "搜索结果"
	case GitList:
		return "Git 栏"
	case HistoryList:
		return "历史"
	}
	return ""
}

// Command 是一个命令。
type Command struct {
	ID    string
	Title string // 菜单栏和命令面板里的名字
	// Short 是右键菜单和按钮菜单里的名字：对着点中的那个，不用再说是什么（"关闭"，菜单栏里是"关闭标签"）；空 = Title。见 MenuLabel。
	Short string
	Group string // 菜单栏里的菜单（Menus 里的一个）；空 = 不进菜单栏（局部快捷键，只进文档）
	Sub   string // 菜单里收进叫这个名字的子菜单（挨着的几条放一起），子菜单里写短名字；空 = 直接在菜单里
	Sep   bool   // 菜单里在它前面画一条分隔线

	Mods ui.Modifiers
	Key  ui.Key // 0 = 没有快捷键
	// Chord 是默认的组合键（⌘K Z、⌘K ⌘W，先后两下，和 VS Code 的一样）：由窗口分派（chords.go），可以和 Key 都有；改过键的命令没有它。
	Chord   text.Binding
	Context Context
	Section string // 命令面板里分组的后半截（"编辑器 · 折叠"的"折叠"）；空 = 只写菜单或上下文
	Hint    string // Key 为 0 时命令面板里显示的键：编辑器自己接的（mygo 的默认键）和组合键（Chord），这里只显示、不登记

	Enabled func(a *App) bool // nil = 总能用
	// Why 是 Git 操作、作用在源码上的命令现在不能做的原因（gitwhy.go、sourceWhy，空 = 能做）：不空时也算不能用，命令面板把它写在灰着的命令后面，
	// 从菜单栏点了提示它。Enabled 管"有没有当前仓库"这种前提，Why 管仓库的状态。
	Why func(a *App) string
	// Tells 是 Why 不空时 Run 自己说为什么、配上能当场解决的按钮（langclient 的 lspwhy.go）：按了键、点了命令都照样跑它。
	Tells   bool
	Checked func(a *App) bool // 非 nil = 菜单里是勾选项
	Run     func(a *App)      // nil = 由界面元素自己处理（如提交框的 ⌘↩），这里只登记快捷键
	// Writes 是一跑就改文件、仓库、远程，或者停掉在跑的东西、清掉存着的记录和设置：和文件混着列时排第一也不预选（palettemix.go）。
	// 只打开一页、一个框的不算，框里还要用户自己确认；再按一次就还原的显示开关也不算。TestCommandWrites 逼着新命令表态。
	Writes bool
	// Danger 是做之前弹红的确认框的（找不回来：丢内容、改远程、改历史）：右键菜单和按钮菜单里这一项也是红的。TestCommandDanger 按源码对。
	Danger bool
	Local  bool // 有 Run 也不在窗口上登记键：键由界面元素自己接（编辑器的 ⇧⌥F、编辑器自带的命令），Run 给命令面板
	// Palette 是不进菜单栏的命令也列进命令面板（清空问题）。菜单里的、编辑器和 Diff 标签的本来就列。
	Palette bool

	// 快捷键自定义（keybind.go）：Mods / Key / Hint 是生效的键，默认的另存
	Custom   bool         // keybindings.json 里改过（包括去掉）
	Shadowed string       // 键被别的命令的自定义键顶掉了：那条命令的 id
	ed       text.Command // 编辑器里对应的 mygo 命令（editor.* 和查找那几条）：改键时拿走 mygo 的默认键
	hintMods ui.Modifiers // Hint 那条默认键（单键的；和弦为 0）：编辑器自带命令按它算冲突
	hintKey  ui.Key
}

// Menus 是菜单栏里的菜单，从左到右（最左边是应用菜单，窗口菜单在帮助前面，见 BuildMenu）：编辑和帮助是系统的菜单加上我们的几项。
// 菜单里的先后就是命令在 buildCommands 里的先后。
var Menus = []string{"文件", editMenu, "视图", "前往", "终端", "Git", "仓库", helpMenu}

const (
	editMenu = "编辑"
	helpMenu = "帮助"
)

// AppGroup 是放进应用菜单（菜单栏最左边，系统的关于、隐藏、退出那个）的命令的分组。
const AppGroup = "应用"

// withRepo 把对一个仓库的 Git 操作包成命令的 Run：最后碰过的那个（GitRepo）。
func withRepo(fn func(a *App, r *Repo)) func(a *App) {
	return func(a *App) {
		if r := a.Ws.GitRepo(); r != nil {
			fn(a, r)
		}
	}
}

// withTermRepo 是对底栏终端所在仓库（TermRepo：没有仓库时是家目录）做的命令。
func withTermRepo(fn func(a *App, r *Repo)) func(a *App) {
	return func(a *App) { fn(a, a.Term().TermRepo()) }
}

func hasRepo(a *App) bool     { return a.Ws.Current() != nil }
func hasWs(a *App) bool       { return a.Ws.WsPath != "" }
func hasTermTab(a *App) bool  { _, t, _ := a.Term().ActivePane(); return t != nil }
func hasProfiles(a *App) bool { return len(a.W.Shared.Settings.Profiles()) > 0 }
func hasDoc(a *App) bool      { return a.Ed().CurrentDoc() != nil }

// tabsInFront 是有标签，用户也不在设置窗口那边：那里没有标签，⌘K ⌘W、⌥⌘W 不该关掉后面工作台窗口里的。
func tabsInFront(a *App) bool { return hasDoc(a) && !a.Win().inSettings() }

func onDiffTab(a *App) bool {
	d := a.Ed().CurrentDoc()
	return d != nil && d.IsDiffView() // 替换预览、比较也是 diff：J / K、⌃⌘L、⌥⌘F 照用
}

// hasGitRepo 是列表里有 Git 仓库（不全是普通文件夹）。
func hasGitRepo(a *App) bool {
	return slices.ContainsFunc(a.Ws.Repos, func(r *Repo) bool { return !r.Plain })
}

// hasEditor 是当前标签是读好了的文件或历史版本（有编辑器，Diff 标签没有）。
func hasEditor(a *App) bool {
	d := a.Ed().CurrentDoc()
	return d != nil && !d.IsChangeDiff() && d.Buf != nil
}

// gedFind 是当前标签的查找条是 ged 的：ged 画的 Diff，或 ged 的单栏编辑器画的文件。
func gedFind(a *App) bool { return findGed(a) != nil }

// findGed 是当前标签上画着的部件的查找条（Diff 的或单栏编辑器的）；还没画过、没有标签是 nil。
func findGed(a *App) docs.Finder {
	d := a.Ed().CurrentDoc()
	switch {
	case d == nil:
		return nil
	case d.IsChangeDiff() && d.UsingGed():
		return d.DiffModel.View
	case !d.IsChangeDiff() && d.UsingEd():
		return d.EditorView()
	}
	return nil
}

// canFind 是查找能按；旁边的预览里查的是它的源文件。
func canFind(a *App) bool {
	return hasEditor(a) || gedFind(a) || a.Ed().shownSource(a.Ed().CurrentDoc()) != nil
}

// canReplace 是替换能按：文件编辑器，或能改的 Diff（查找条下面开替换）。
func canReplace(a *App) bool {
	if g, d := findGed(a), a.Ed().CurrentDoc(); g != nil && (d.IsChangeDiff() || IsCompare(d)) {
		return g.CanEdit()
	}
	return canFind(a)
}

func replaceIn(a *App) {
	onSource(a, func() {
		if g := findGed(a); g != nil {
			g.OpenReplace()
			return
		}
		a.Ed().CurrentDoc().Run(text.FindReplace)
	})
}

// onSource 在当前标签的源码上做 fn：显示着预览就先换回源码（findSource）；编辑器这次启动还没画过的，等它画出来。
func onSource(a *App, fn func()) {
	if a.Ed().findSource() && !a.Ed().CurrentDoc().UsingEd() {
		a.AfterFrame(fn)
		return
	}
	fn()
}

// findIn 是查找、查找下一个的 Run：ged（Diff 或单栏编辑器）上开它的查找条（dir 0）或跳到下一处（查找条没开、
// 没字时先开），别的在编辑器里执行 cmd。
func findIn(cmd text.Command, dir int) func(a *App) {
	return func(a *App) {
		onSource(a, func() {
			g := findGed(a)
			if g == nil {
				a.Ed().CurrentDoc().Run(cmd)
				return
			}
			if dir == 0 || !g.FindShown() {
				g.OpenFind()
				return
			}
			g.FindStep(dir)
		})
	}
}

// onSourceOnly 是命令作用在源码编辑器上（光标、选中的字、折行、装订线）：显示着预览时源码看不见，不能用（sourceWhy）。
// 查找、替换、跳到行自己换回源码，跳到符号在预览里滚，切标签和语言服务器的几条不碰源码。
func (c *Command) onSourceOnly() bool {
	switch c.ID {
	case "edit.find", "edit.replace", "edit.findNext", "edit.findPrev", "edit.goToLine", "editor.symbol", "view.prevTabAlt", "view.nextTabAlt",
		"lsp.restart", "lsp.stop", "lsp.log":
		return false
	case "view.softWrap", "view.blame":
		return true
	}
	return c.Context == Editor && !strings.HasPrefix(c.ID, "lsp.toggle.")
}

// sourceWhy 是当前标签显示着预览时，作用在源码上的命令不能用的原因。
func sourceWhy(a *App) string {
	if d := a.Ed().CurrentDoc(); d != nil && d.Previewing() {
		return i18n.T("先切到源码")
	}
	return ""
}

// goToLine 是跳到行的 Run：ged 上开命令面板的 ":"（Diff 跳的是新的一边的行），别的在编辑器里开它的跳行条。
func goToLine(a *App) {
	if gedFind(a) {
		a.Palette().FindWith(":")
		return
	}
	a.Ed().CurrentDoc().Run(text.GoToLine)
}

func sidebarIs(mode string) func(a *App) bool {
	return func(a *App) bool { return a.W.Lay.Sidebar && a.W.Lay.SidebarMode == mode }
}

// Commands 是全部命令，按菜单里的顺序。在 init 里建：终端的 OnKey（termKey）也查这张表，直接初始化会成环。
var Commands []*Command

// cmdReg 缓存命令表的按 ID 索引、窗口快捷键列表和终端快捷键表。
var cmdReg = &cmdRegistry{keyRev: -1}

type cmdRegistry struct {
	initHead **Command // init 时 Commands[0] 的地址，识别测试临时替换 Commands
	initLen  int
	byID     map[string]*Command

	mu       sync.RWMutex
	keyRev   int
	keyHead  **Command
	keyLen   int
	winKeys  []keys.Combo
	termKeys map[keys.Combo]*Command
	runKeys  map[keys.Combo][]*Command // 键盘不在终端里时按了可能归它们的，按命令表的次序（keyOwner）
}

func cmdHead(cs []*Command) **Command {
	if len(cs) == 0 {
		return nil
	}
	return &cs[0]
}

func (r *cmdRegistry) init(cs []*Command) {
	r.initHead, r.initLen = cmdHead(cs), len(cs)
	r.byID = make(map[string]*Command, len(cs))
	for _, c := range cs {
		r.byID[c.ID] = c
	}
}

func (r *cmdRegistry) ensureKeys(rev int) {
	head, n := cmdHead(Commands), len(Commands)
	r.mu.RLock()
	ok := r.keyRev == rev && r.keyHead == head && r.keyLen == n
	r.mu.RUnlock()
	if ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keyRev == rev && r.keyHead == head && r.keyLen == n {
		return
	}
	var wk []keys.Combo
	seen := make(map[keys.Combo]bool, len(Commands))
	tk := make(map[keys.Combo]*Command, 16)
	rk := make(map[keys.Combo][]*Command, len(Commands))
	for _, c := range Commands {
		k := keys.Combo{Mods: c.Mods, Key: c.Key}
		if windowKey(c) || c.Context == FileTree && c.Key != 0 && c.Run != nil {
			rk[k] = append(rk[k], c)
		}
		if windowKey(c) {
			if !seen[k] {
				seen[k] = true
				wk = append(wk, k)
			}
		}
		if c.Context == Terminal && c.Key != 0 && c.Run != nil {
			if _, dup := tk[k]; !dup {
				tk[k] = c
			}
		}
	}
	for _, c := range Commands {
		if k := (keys.Combo{Mods: c.Chord.Mods, Key: c.Chord.Key}); hasChord(c) && !seen[k] { // 组合键的第一下
			seen[k] = true
			wk = append(wk, k)
		}
	}
	r.winKeys, r.termKeys, r.runKeys = wk, tk, rk
	r.keyRev, r.keyHead, r.keyLen = rev, head, n
}

func (r *cmdRegistry) windowKeys(rev int) []keys.Combo {
	r.ensureKeys(rev)
	r.mu.RLock()
	wk := r.winKeys
	r.mu.RUnlock()
	return wk
}

func (r *cmdRegistry) keyed(rev int, mods ui.Modifiers, key ui.Key) []*Command {
	r.ensureKeys(rev)
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.runKeys[keys.Combo{Mods: mods, Key: key}]
}

func (r *cmdRegistry) termCommand(rev int, mods ui.Modifiers, key ui.Key) *Command {
	if key == 0 {
		return nil
	}
	r.ensureKeys(rev)
	r.mu.RLock()
	c := r.termKeys[keys.Combo{Mods: mods, Key: key}]
	r.mu.RUnlock()
	return c
}

func findTermCommand(p *Process, mods ui.Modifiers, key ui.Key) *Command {
	rev := System.Keys().rev
	if p != nil {
		rev = p.Keys().rev
	}
	return cmdReg.termCommand(rev, mods, key)
}

func init() {
	Commands = buildCommands()
	for _, c := range Commands {
		if c.Key == 0 && c.Chord.Key != 0 {
			c.Hint = chordLabel(c.Chord)
		}
	}
	cmdReg.init(Commands)
}

func buildCommands() []*Command {
	cmd, shift, alt, ctrl := ui.Cmd, ui.Shift, ui.Alt, ui.Ctrl
	// 历史的键排最前：键盘在历史里时 ⌘F 先于编辑器的查找。终端的键盖过同键的不靠次序（RunKey）
	cs := histKeyCommands()
	cs = append(cs, []*Command{
		// 文件
		{ID: "file.new", Title: "新建文件…", Group: "文件", Mods: cmd, Key: ui.KeyN, Enabled: hasRepo, Run: func(a *App) { a.Tree().NewHere(false) }},
		{ID: "file.newFolder", Title: "新建文件夹…", Group: "文件", Mods: alt | cmd, Key: ui.KeyN, Enabled: hasRepo, Run: func(a *App) { a.Tree().NewHere(true) }},
		{ID: "file.open", Title: "打开文件…", Group: "文件", Sep: true, Run: func(a *App) { a.Ed().ChooseFiles() }},
		{ID: "file.openFolder", Title: "打开文件夹…", Group: "文件", Mods: cmd, Key: ui.KeyO, Run: func(a *App) { a.Space().ChooseFolder() }},
		{ID: "file.openWsFile", Title: "打开工作区文件…", Group: "文件", Run: func(a *App) { a.Space().ChooseWsFile() }},
		{ID: "file.clearRecent", Title: "清除最近工作区", Writes: true, Group: "文件", Enabled: func(a *App) bool { return len(a.W.Shared.RecentWs) > 0 }, Run: func(a *App) { a.Space().ClearRecentWs() }},
		{ID: "file.saveWsAs", Title: "工作区另存为…", Group: "文件", Enabled: func(a *App) bool { return hasWs(a) && len(a.Ws.Repos) > 0 }, Run: func(a *App) { a.Space().SaveWsAs() }},
		{ID: "file.newWindow", Title: "新建窗口", Group: "文件", Sep: true, Mods: shift | cmd, Key: ui.KeyN, Run: func(a *App) { a.Space().NewWindow() }},
		{ID: "file.openFolderNewWindow", Title: "在新窗口中打开文件夹…", Group: "文件", Mods: alt | cmd, Key: ui.KeyO, Run: func(a *App) { a.Space().ChooseFolderNewWindow() }},
		{ID: "file.openWsFileNewWindow", Title: "在新窗口中打开工作区文件…", Group: "文件", Run: func(a *App) { a.Space().ChooseWsFileNewWindow() }},
		{ID: "file.save", Title: "保存", Writes: true, Group: "文件", Sep: true, Mods: cmd, Key: ui.KeyS,
			Enabled: func(a *App) bool {
				d := a.Ed().CurrentDoc()
				return d != nil && (d.Editable() || d.EditDoc != nil && d.EditDoc.Editable())
			},
			Run: func(a *App) { a.Ed().Save(a.Ed().CurrentDoc()) }},
		{ID: "file.saveAll", Title: "全部保存", Writes: true, Group: "文件", Mods: alt | cmd, Key: ui.KeyS,
			Enabled: func(a *App) bool { return a.Ed().DirtyDocs() > 0 }, Run: func(a *App) { a.LSP().SaveEach() }},
		{ID: "file.close", Title: "关闭标签", Short: "关闭", Group: "文件", Mods: cmd, Key: ui.KeyW, Run: func(a *App) { a.Ed().CloseCurrent() }},
		{ID: "file.closeAll", Title: "关闭全部标签", Short: "关闭全部", Group: "文件", Chord: afterK(cmd, ui.KeyW),
			Enabled: tabsInFront, Run: func(a *App) { a.Ed().CloseOthers(nil) }},
		{ID: "file.closeSaved", Title: "关闭已保存的标签", Short: "关闭已保存的", Group: "文件", Mods: alt | cmd, Key: ui.KeyW, Chord: afterK(0, ui.KeyU),
			Enabled: tabsInFront, Run: func(a *App) { a.Ed().CloseSaved() }},
		{ID: "file.closeWindow", Title: "关闭窗口", Group: "文件", Mods: shift | cmd, Key: ui.KeyW, Run: func(a *App) { a.Win().Close() }},
		{ID: "file.reopen", Title: "重新打开关闭的标签", Group: "文件", Mods: shift | cmd, Key: ui.KeyT,
			Enabled: func(a *App) bool { return a.Ed().CanReopen() }, Run: func(a *App) { a.Ed().ReopenClosed() }},
	}...)
	cs = append(cs, treeUndoCommands()...)
	cs = append(cs, []*Command{
		{ID: "diff.compareWithSel", Title: "和标记的文件比较", Group: "文件", Sep: true, Enabled: func(a *App) bool { return a.Tree().CanCompareCurrent() }, Run: func(a *App) { a.Tree().CompareCurrentWithSel() }},
	}...)
	cs = append(cs, localHistCommands()...)
	cs = append(cs, []*Command{
		{ID: "file.clearLocalHistory", Title: "清理本地历史…", Writes: true, Danger: true, Group: "文件", Enabled: hasLocalHist, Run: func(a *App) { a.Hist().ClearAllLocalHistory() }},

		// 视图
		{ID: "view.sidebar", Title: "侧栏", Group: "视图", Mods: cmd, Key: ui.KeyB,
			Checked: func(a *App) bool { return a.W.Lay.Sidebar }, Run: func(a *App) { a.Win().ToggleArea(&a.W.Lay.Sidebar) }},
		{ID: "view.bottom", Title: "底栏", Group: "视图", Mods: cmd, Key: ui.KeyJ,
			Checked: func(a *App) bool { return a.W.Lay.BottomBar }, Run: func(a *App) { a.Win().ToggleArea(&a.W.Lay.BottomBar) }},
		{ID: "view.maximizeBottom", Title: "最大化底栏", Group: "视图", Mods: shift | cmd, Key: ui.KeyJ,
			Checked: func(a *App) bool { return a.Win().BottomMaxed() }, Run: func(a *App) { a.Win().ToggleBottomMax() }},
		{ID: "view.bottomRight", Title: "底栏放在右边", Group: "视图",
			Checked: func(a *App) bool { return a.Prefs().BottomOnRight() }, Run: func(a *App) { a.Prefs().ToggleBottomDock() }},
		{ID: "view.right", Title: "右栏（历史）", Group: "视图", Mods: alt | cmd, Key: ui.KeyB,
			Checked: func(a *App) bool { return a.W.Lay.RightBar }, Run: func(a *App) { a.Win().ToggleArea(&a.W.Lay.RightBar) }},
		{ID: "view.zen", Title: "禅模式", Group: "视图", Mods: ctrl | cmd, Key: ui.KeyZ, Chord: afterK(0, ui.KeyZ),
			Checked: func(a *App) bool { return a.Win().ZenOn() }, Run: func(a *App) { a.Win().ToggleZen() }},
		{ID: "view.zoomIn", Title: "放大", Group: "视图", Sep: true, Mods: cmd, Key: ui.KeyEqual, Run: func(a *App) { a.Prefs().ZoomIn() }},
		{ID: "view.zoomOut", Title: "缩小", Group: "视图", Mods: cmd, Key: ui.KeyMinus, Run: func(a *App) { a.Prefs().ZoomOut() }},
		{ID: "view.zoomReset", Title: "实际大小", Group: "视图", Mods: cmd, Key: ui.Key0, Enabled: func(a *App) bool { return a.Prefs().Zoomed() }, Run: func(a *App) { a.Prefs().ZoomReset() }},
		{ID: "view.files", Title: "文件", Group: "视图", Sep: true, Mods: shift | cmd, Key: ui.KeyE,
			Checked: sidebarIs(workspace.ModeFiles), Run: func(a *App) { a.Win().ToggleSidebarMode(workspace.ModeFiles) }},
	}...)
	cs = append(cs, searchViewCommands()...)
	cs = append(cs, []*Command{
		{ID: "view.git", Title: "Git", Group: "视图", Mods: ctrl | shift, Key: ui.KeyG,
			Checked: sidebarIs(workspace.ModeGit), Run: func(a *App) { a.Win().ToggleSidebarMode(workspace.ModeGit) }},
		{ID: "view.outline", Title: "大纲", Group: "视图",
			Checked: sidebarIs(workspace.ModeOutline), Run: func(a *App) { a.Win().ToggleSidebarMode(workspace.ModeOutline) }},
	}...)
	cs = append(cs, problemsMenuCommands()...)
	cs = append(cs, panelViewCommands()...)
	cs = append(cs, []*Command{
		{ID: "view.splitRight", Title: "向右拆分编辑器", Short: "向右拆分", Group: "视图", Sep: true, Mods: cmd, Key: ui.KeyBackslash,
			Enabled: hasDoc, Run: func(a *App) { a.Ed().SplitEditor(true) }},
		{ID: "view.splitDown", Title: "向下拆分编辑器", Short: "向下拆分", Group: "视图", Mods: alt | cmd, Key: ui.KeyBackslash, Chord: afterK(cmd, ui.KeyBackslash),
			Enabled: hasDoc, Run: func(a *App) { a.Ed().SplitEditor(false) }},
		{ID: "view.openInOtherGroup", Title: "在另一组里再开一份", Group: "视图", Mods: ctrl | cmd, Key: ui.KeyBackslash,
			Enabled: func(a *App) bool { return a.Ed().CanMirror(a.Ed().CurrentDoc()) }, Run: func(a *App) { a.Ed().OpenMirrorCurrent() }},
		{ID: "view.mergeGroups", Title: "合并所有编辑器组", Group: "视图", Enabled: func(a *App) bool { return a.Ed().Split() }, Run: func(a *App) { a.Ed().MergeGroups() }},
		{ID: "diff.unified", Title: "统一 diff", Group: "视图", Sub: "Diff", Sep: true, Mods: ctrl | cmd, Key: ui.KeyL, Context: DiffTab,
			Enabled: func(a *App) bool { d := a.Ed().CurrentDoc(); return d != nil && !d.DiffModel.OneSided() },
			Checked: func(a *App) bool { return a.Ed().DiffUnified(a.Ed().CurrentDoc()) }, Run: func(a *App) { a.Ed().ToggleLayout() }},
		{ID: "diff.full", Title: "只看改动附近", Group: "视图", Sub: "Diff", Mods: alt | cmd, Key: ui.KeyF, Context: DiffTab,
			Enabled: func(a *App) bool { d := a.Ed().CurrentDoc(); return d != nil && !d.DiffModel.OneSided() },
			Checked: func(a *App) bool { return !a.W.Lay.FullDiff }, Run: func(a *App) { a.Ed().ToggleScope() }},
		{ID: "diff.ignoreTrim", Title: "忽略行首行尾空白", Group: "视图", Sub: "Diff", Context: DiffTab,
			Enabled: func(a *App) bool { d := a.Ed().CurrentDoc(); return d != nil && d.UsingGed() },
			Checked: func(a *App) bool { return a.W.Lay.DiffTrim }, Run: func(a *App) { a.Ed().ToggleDiffTrim() }},
		{ID: "view.markdownPreview", Title: "Markdown / SVG 预览", Group: "视图", Sub: "Markdown", Mods: shift | cmd, Key: ui.KeyV,
			Enabled: func(a *App) bool { d := a.Ed().CurrentDoc(); return d != nil && d.CanPreview() },
			Checked: func(a *App) bool { d := a.Ed().CurrentDoc(); return d != nil && d.Preview }, Run: func(a *App) { a.MD().TogglePreview() }},
		{ID: "view.markdownSidePreview", Title: "在旁边预览 Markdown", Short: "在旁边预览", Group: "视图", Sub: "Markdown", Mods: alt | shift | cmd, Key: ui.KeyV, Chord: afterK(0, ui.KeyV),
			Enabled: func(a *App) bool { return a.Ed().CanSidePreview() },
			Checked: func(a *App) bool { return a.Ed().sidePreviewOn() }, Run: func(a *App) { a.Ed().ToggleSidePreview() }},
		{ID: "view.markdownLockPreview", Title: "锁定 Markdown 预览", Short: "锁定预览", Group: "视图", Sub: "Markdown", // 锁定的并排预览不跟着换到别的 Markdown 标签
			Enabled: func(a *App) bool { return a.Ed().lockTarget() != nil },
			Checked: func(a *App) bool { return PreviewLocked(a.Ed().lockTarget()) }, Run: func(a *App) { a.Ed().ToggleLockPreview() }},
		{ID: "view.softWrap", Title: "软换行", Group: "视图", Sep: true, Mods: alt, Key: ui.KeyZ,
			Enabled: func(a *App) bool { return canWrap(a.Ed().CurrentDoc()) },
			Checked: func(a *App) bool { d := a.Ed().CurrentDoc(); return canWrap(d) && a.MD().WrapOf(d) }, Run: func(a *App) { a.MD().ToggleSoftWrap() }},
		{ID: "view.whitespace", Title: "显示空白字符", Group: "视图",
			Checked: func(a *App) bool { return a.W.Shared.Settings.Whitespace == "all" }, Run: func(a *App) { a.MD().ToggleWhitespace() }},
		{ID: "view.stickyScroll", Title: "粘性滚动", Group: "视图",
			Checked: func(a *App) bool { return !a.W.Shared.Settings.NoStickyScroll }, Run: func(a *App) { a.MD().ToggleStickyScroll() }},
		{ID: "files.ignored", Title: "显示被忽略的文件", Group: "视图",
			Checked: func(a *App) bool { return a.W.Shared.Settings.ShowIgnored }, Run: func(a *App) { a.Tree().ToggleShowIgnored() }},
		{ID: "view.openEditors", Title: "打开的编辑器", Group: "视图", // 侧栏文件模式上面那一段，和设置 → 文件树那一项是同一个
			Checked: func(a *App) bool { return a.W.Shared.Settings.ShowOpenEditors }, Run: func(a *App) { a.Ed().ToggleOpenEditors() }},
		{ID: "view.worktrees", Title: "显示工作树列表", Group: "视图", // 和设置 → Git 那两项是同一个
			Checked: func(a *App) bool { return a.W.Shared.Settings.ShowWorktrees }, Run: func(a *App) { a.Git().ToggleShowWorktrees() }},
		{ID: "view.stashes", Title: "显示贮藏列表", Group: "视图",
			Checked: func(a *App) bool { return a.W.Shared.Settings.ShowStashes }, Run: func(a *App) { a.Git().ToggleShowStashes() }},
		{ID: "view.hex", Title: "以十六进制查看", Group: "视图",
			Enabled: func(a *App) bool { return a.MD().CanHex(a.Ed().CurrentDoc()) }, Checked: func(a *App) bool { return a.MD().hexOn() }, Run: func(a *App) { a.MD().ToggleHex() }},
	}...)
	cs = append(cs, blameCommands()...)
	cs = append(cs, []*Command{
		// 编辑：系统的撤销、复制那些后面（menu.go 的 editItems）。编辑器有焦点时它自己也接这些键，没焦点（在文件树、终端里）、
		// 点菜单、从命令面板来时走这里。排在视图后面：⌥⌘F 在 Diff 标签里先是“只看改动附近”（RunKey 取第一条能用的）
		// ged 画的 Diff 标签也走这两条：开它自己的查找条、跳下一处（mygo 那个 Diff 有焦点时自己接）
		{ID: "edit.find", Title: "查找…", Group: "编辑", Sep: true, Mods: cmd, Key: ui.KeyF, Context: Editor, Enabled: canFind, Run: findIn(text.Find, 0), ed: text.Find},
		{ID: "edit.replace", Title: "替换…", Group: "编辑", Mods: alt | cmd, Key: ui.KeyF, Context: Editor, Enabled: canReplace, Run: replaceIn, ed: text.FindReplace},
		{ID: "edit.findNext", Title: "查找下一个", Group: "编辑", Mods: cmd, Key: ui.KeyG, Context: Editor, Enabled: canFind, Run: findIn(text.FindNext, 1), ed: text.FindNext},
		{ID: "edit.findPrev", Title: "查找上一个", Group: "编辑", Mods: shift | cmd, Key: ui.KeyG, Context: Editor, Enabled: canFind, Run: findIn(text.FindPrevious, -1), ed: text.FindPrevious},
	}...)
	cs = append(cs, searchEditCommands()...)
	cs = append(cs, []*Command{
		// 前往
		{ID: "nav.back", Title: "后退", Group: "前往", Mods: ctrl, Key: ui.KeyMinus,
			Enabled: func(a *App) bool { return a.Ed().CanBack() }, Run: func(a *App) { a.Ed().Back() }},
		{ID: "nav.forward", Title: "前进", Group: "前往", Mods: ctrl | shift, Key: ui.KeyMinus,
			Enabled: func(a *App) bool { return a.Ed().CanForward() }, Run: func(a *App) { a.Ed().Forward() }},
		{ID: "nav.lastEdit", Title: "回到上次改动的地方", Group: "前往",
			Enabled: func(a *App) bool { return a.Ed().CanGoToLastEdit() }, Run: func(a *App) { a.Ed().GoToLastEdit() }},
	}...)
	cs = append(cs, paletteMenuCommands()...)
	cs = append(cs, []*Command{
		{ID: "edit.goToLine", Title: "跳到行…", Group: "前往", Mods: ctrl, Key: ui.KeyG, Context: Editor, Enabled: canFind, Run: goToLine, ed: text.GoToLine},
		{ID: "view.prevTab", Title: "上一个标签", Group: "前往", Sep: true, Mods: shift | cmd, Key: ui.KeyBracketLeft,
			Enabled: hasTabs, Run: func(a *App) { a.Ed().StepTab(-1) }},
		{ID: "view.nextTab", Title: "下一个标签", Group: "前往", Mods: shift | cmd, Key: ui.KeyBracketRight,
			Enabled: hasTabs, Run: func(a *App) { a.Ed().StepTab(1) }},
		{ID: "view.recentTab", Title: "上一个用过的标签", Group: "前往", Mods: ctrl, Key: ui.KeyTab,
			Enabled: hasTabs, Run: func(a *App) { a.Ed().StepTabByUse(1) }},
		{ID: "view.oldestTab", Title: "最久没用的标签", Group: "前往", Mods: ctrl | shift, Key: ui.KeyTab,
			Enabled: hasTabs, Run: func(a *App) { a.Ed().StepTabByUse(-1) }},
		// ⌥⌘← / ⌥⌘→ 是 ⇧⌘[ / ⇧⌘] 的另一组键（菜单项只能挂一个键，所以不进菜单；窗口照样登记，不要求编辑器有焦点）
		{ID: "view.prevTabAlt", Title: "上一个标签（备用键）", Mods: alt | cmd, Key: ui.KeyLeft, Context: Editor,
			Enabled: hasTabs, Run: func(a *App) { a.Ed().StepTab(-1) }},
		{ID: "view.nextTabAlt", Title: "下一个标签（备用键）", Mods: alt | cmd, Key: ui.KeyRight, Context: Editor,
			Enabled: hasTabs, Run: func(a *App) { a.Ed().StepTab(1) }},
		{ID: "diff.nextFile", Title: "下一个文件", Group: "前往", Sep: true, Mods: alt, Key: ui.KeyJ, Context: DiffTab,
			Run: func(a *App) { a.Ops().StepFile(1) }},
		{ID: "diff.prevFile", Title: "上一个文件", Group: "前往", Mods: alt, Key: ui.KeyK, Context: DiffTab,
			Run: func(a *App) { a.Ops().StepFile(-1) }},
	}...)
	cs = append(cs, treeRevealCommands()...)
	cs = append(cs, histMenuCommands()...)
	cs = append(cs, termMenuCommands()...)
	cs = append(cs, termKeyCommands()...)
	cs = append(cs, []*Command{
		// Git
		{ID: "git.fetch", Title: "抓取（fetch --prune）", Writes: true, Group: "Git", Enabled: hasRepo, Why: repoWhy(FetchWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().Fetch(p0) })},
		{ID: "git.pull", Title: "拉取", Writes: true, Group: "Git", Mods: alt | cmd, Key: ui.KeyU,
			Enabled: hasRepo, Why: repoWhy(PullWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().Pull(p0) })},
		{ID: "git.push", Title: "推送", Writes: true, Group: "Git", Mods: alt | cmd, Key: ui.KeyP, Enabled: hasRepo, Why: repoWhy(PushWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().Push(p0) })},
		{ID: "git.pushForce", Title: "强制推送（--force-with-lease）…", Writes: true, Danger: true, Group: "Git",
			Enabled: hasRepo, Why: repoWhy(PushForceWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().PushForce(p0) })},
		{ID: "git.sync", Title: "同步（拉取再推送）", Writes: true, Group: "Git", Enabled: hasRepo, Why: repoWhy(SyncWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().Sync(p0) })},
		{ID: "git.refresh", Title: "刷新所有仓库", Group: "Git", Sep: true, Mods: cmd, Key: ui.KeyR, Run: func(a *App) { a.Repos().RefreshAll(WhyManual) }},
		{ID: "git.fetchAll", Title: "全部抓取", Writes: true, Group: "Git", Mods: shift | cmd, Key: ui.KeyR,
			Enabled: hasGitRepo, Run: func(a *App) { a.Ops().FetchAll() }},
		{ID: "git.pullAll", Title: "全部拉取", Writes: true, Group: "Git", Mods: alt | shift | cmd, Key: ui.KeyU,
			Enabled: hasGitRepo, Run: func(a *App) { a.Ops().PullAll() }},
		{ID: "git.cancel", Title: "取消正在跑的 git 命令", Writes: true, Group: "Git",
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.Running() != nil }, Run: withRepo(func(a *App, p0 *Repo) { a.Ops().CancelOp(p0) })},
		{ID: "git.stopAll", Title: "停止全部抓取 / 拉取", Writes: true, Group: "Git",
			Enabled: func(a *App) bool { return a.Ops().batchRunning() }, Run: func(a *App) { a.Ops().StopBatch() }},
		{ID: "git.stageAll", Title: "暂存全部", Writes: true, Group: "Git", Sep: true, Enabled: hasRepo, Why: repoWhy(StageAllWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().StageAll(p0) })},
		{ID: "git.unstageAll", Title: "取消全部暂存", Writes: true, Group: "Git", Enabled: hasRepo, Why: repoWhy(UnstageAllWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().UnstageAll(p0) })},
		{ID: "git.discardAll", Title: "丢弃所有未暂存改动…", Writes: true, Danger: true, Group: "Git", Enabled: hasRepo, Why: repoWhy(DiscardAllWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().DiscardAll(p0) })},
		// ⌘↩ 只在提交框里归它（框自己接，ui/commitbox.go），所以菜单里不写这个键
		{ID: "commit", Title: "提交", Writes: true, Group: "Git", Sep: true, Mods: cmd, Key: ui.KeyEnter, Context: CommitBox,
			Enabled: hasRepo, Why: repoWhy(CommitWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Git().Commit(p0) })},
		{ID: "git.commitPush", Title: "提交并推送", Writes: true, Group: "Git", Enabled: hasRepo, Why: repoWhy(CommitPushWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Git().CommitPush(p0) })},
		{ID: "git.amend", Title: "修改上一次提交…", Group: "Git",
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.Extra.Head != "" },
			Checked: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && PanelOf(r).amending() },
			Run:     withRepo(func(a *App, r *Repo) { a.Git().SetAmend(r, !PanelOf(r).amending()); a.Git().ShowCommit(r) })},
		{ID: "git.undoCommit", Title: "撤销上次提交", Writes: true, Group: "Git",
			Enabled: hasRepo, Why: repoWhy(UndoWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().UndoCommit(p0) })},
		{ID: "git.continue", Title: "继续合并 / 变基", Writes: true, Group: "Git",
			Enabled: func(a *App) bool {
				r := a.Ws.GitRepo()
				return r != nil && r.Extra.Ongoing != git.NoOp && r.Status.Conflicts == 0
			},
			Run: withRepo(func(a *App, p0 *Repo) { a.Ops().ContinueOngoing(p0) })},
		{ID: "git.skip", Title: "跳过这个提交…", Writes: true, Danger: true, Group: "Git",
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.Extra.Ongoing.SkipArgs() != nil },
			Run:     withRepo(func(a *App, p0 *Repo) { a.Ops().SkipOngoing(p0) })},
		{ID: "git.abort", Title: "中止合并 / 变基…", Writes: true, Danger: true, Group: "Git",
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.Extra.Ongoing != git.NoOp },
			Run:     withRepo(func(a *App, p0 *Repo) { a.Ops().AbortOngoing(p0) })},
		{ID: "git.rebaseInteractive", Title: "交互式变基…", Group: "Git", Enabled: canRebaseHere, Run: func(a *App) { a.Ops().RebaseHere() }},
		{ID: "git.stash", Title: "贮藏改动（stash）…", Writes: true, Group: "Git", Sep: true, Enabled: hasRepo, Why: repoWhy(StashWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Git().Stash(p0) })},
		{ID: "git.stashPop", Title: "弹出贮藏（stash pop）", Writes: true, Group: "Git",
			Enabled: hasRepo, Why: repoWhy(StashPopWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Git().StashPop(p0) })},
		{ID: "git.openWeb", Title: "在网页打开仓库", Group: "Git", Sep: true,
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.Extra.Web.OK() },
			Run:     withRepo(func(a *App, r *Repo) { a.Git().OpenWeb(a.Git().WebOf(r).Base) })},
		{ID: "git.newBranch", Title: "新建分支…", Group: "Git", Sep: true, Mods: alt | shift | cmd, Key: ui.KeyB, // 不用 ⇧⌘B（给了运行任务）
			Enabled: hasRepo, Run: func(a *App) { a.Ops().OpenNewBranch(nil, "") }},
		{ID: "git.newWorktree", Title: "新建工作树…", Group: "Git", Sep: true,
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.Loaded && r.Err == nil },
			Run:     withRepo(func(a *App, p0 *Repo) { a.Wt().NewWorktree(p0) })},
		{ID: "git.refreshWorktrees", Title: "刷新工作树", Group: "Git", Enabled: hasRepo, Run: withRepo(func(a *App, p0 *Repo) { a.Wt().RefreshWorktrees(p0) })},
		{ID: "git.pruneWorktrees", Title: "清理失效的工作树…", Writes: true, Group: "Git",
			Enabled: func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && r.HasWorktrees() }, Run: withRepo(func(a *App, p0 *Repo) { a.Wt().PruneWorktrees(p0) })},
		{ID: "git.optimize", Title: "优化仓库…", Writes: true, Group: "Git", Sep: true, Enabled: hasRepo, Why: repoWhy(OptimizeWhy), Run: withRepo(func(a *App, p0 *Repo) { a.Ops().Optimize(p0) })},
		{ID: "git.command", Title: "运行 git 命令…", Group: "Git",
			Enabled: hasRepo, Run: func(a *App) { a.Palette().FindWith(">git ") }},
	}...)

	// 仓库：⌘1–9 切仓库，文件树和 Git 栏滚到它那一段（菜单里显示仓库名，见 menu.go）
	for i := range 9 {
		cs = append(cs, &Command{ID: fmt.Sprintf("repo.%d", i+1), Title: fmt.Sprintf("跳到第 %d 个仓库", i+1), Group: "仓库",
			Mods: cmd, Key: ui.Key0 + ui.Key(i+1),
			Enabled: func(a *App) bool { return i < len(a.Ws.Repos) },
			Run:     func(a *App) { a.JumpRepo(i) }})
	}
	cs = append(cs,
		&Command{ID: "repo.add", Title: "添加仓库…", Group: "仓库", Sep: true, Mods: alt | shift | cmd, Key: ui.KeyO, Enabled: hasWs, Run: func(a *App) { a.Repos().ChooseRepoDir() }},
		&Command{ID: "repo.clone", Title: "克隆仓库…", Group: "仓库", Run: func(a *App) { a.Ops().OpenClone() }}, // 空工作区也能克隆：克隆完当工作区打开
		&Command{ID: "repo.showHidden", Title: "显示移除的工作区仓库", Group: "仓库",
			Enabled: func(a *App) bool { return len(a.Repos().HiddenRepos()) > 0 }, Run: func(a *App) { a.Repos().ShowAllRepos() }},
	)
	cs = append(cs, treeExpandCommands()...)
	cs = append(cs,

		// 应用菜单（菜单栏最左边那个）
		&Command{ID: "app.about", Title: "关于 Grove", Group: AppGroup, Run: func(a *App) {
			if a.W.Main.OpenAbout != nil {
				a.W.Main.OpenAbout()
			}
		}},
		&Command{ID: "app.checkUpdates", Title: "检查更新…", Group: AppGroup,
			Enabled: func(a *App) bool { return a.W.Proc.Updates != nil }, Run: func(a *App) { a.Space().CheckUpdates() }},
		&Command{ID: "app.settings", Title: "设置…", Group: AppGroup, Sep: true, Mods: cmd, Key: ui.KeyComma, Run: func(a *App) {
			if a.W.Main.OpenSettings != nil {
				a.W.Main.OpenSettings()
			}
		}},
		&Command{ID: "app.settingsJSON", Title: "编辑设置文件（JSON）…", Group: AppGroup, Run: func(a *App) { a.Prefs().OpenSettingsDoc() }},
		&Command{ID: "app.settingsExport", Title: "导出设置…", Group: AppGroup, Run: func(a *App) { a.Prefs().ExportSettings(a.W.Win) }},
		&Command{ID: "app.settingsImport", Title: "导入设置…", Group: AppGroup, Run: func(a *App) { a.Prefs().ImportSettings(a.W.Win) }},
		&Command{ID: "app.settingsReset", Title: "恢复默认设置…", Writes: true, Group: AppGroup, Run: func(a *App) { a.Prefs().ResetSettings() }},
	)
	cs = append(cs, cliCommands()...)
	cs = append(cs,

		// 帮助：上面的搜索框是系统的
		&Command{ID: "app.shortcuts", Title: "键盘快捷键", Group: "帮助", Chord: afterK(cmd, ui.KeyS), Run: func(a *App) {
			a.W.Proc.WantSettingsPage("快捷键")
			a.Exec("app.settings")
		}},

		&Command{ID: "editor.symbol", Title: "跳到符号…", Mods: shift | cmd, Key: ui.KeyO, Context: Editor, Enabled: hasEditor,
			Run: func(a *App) { a.Palette().FindWith("@") }},
	)
	cs = append(cs, lspEditorCommands()...)
	cs = append(cs, lintEditorCommands()...)
	cs = append(cs, searchStepCommands()...)
	cs = append(cs, lspServerCommands()...)
	cs = append(cs,

		// 局部快捷键：由对应的界面元素处理，这里登记好让冲突测试和快捷键文档覆盖到
		&Command{ID: "merge.next", Title: "下一处冲突", Mods: alt, Key: ui.KeyF7, Context: Editor},
		&Command{ID: "merge.prev", Title: "上一处冲突", Mods: alt | shift, Key: ui.KeyF7, Context: Editor},
		&Command{ID: "merge.nextAlt", Title: "下一处冲突", Mods: ctrl | alt, Key: ui.KeyDown, Context: Editor},
		&Command{ID: "merge.prevAlt", Title: "上一处冲突", Mods: ctrl | alt, Key: ui.KeyUp, Context: Editor},
		&Command{ID: "merge.ours", Title: "冲突：用我的", Short: "用我的", Mods: ctrl | alt, Key: ui.Key1, Context: Editor},
		&Command{ID: "merge.theirs", Title: "冲突：用他们的", Short: "用他们的", Mods: ctrl | alt, Key: ui.Key2, Context: Editor},
		&Command{ID: "merge.both", Title: "冲突：两个都要", Short: "两个都要", Mods: ctrl | alt, Key: ui.Key3, Context: Editor},
		// Diff 里的暂存、取消暂存、丢弃：选着行就是那几行，没选是当前那处改动（changeops.go）。ID 里的 Lines 是只管选中的行的时候起的，
		// keybindings.json 里记着，不改
		changeCommand("diff.stageLines", "暂存当前改动或选中的行", text.StageChange),
		changeCommand("diff.unstageLines", "取消暂存当前改动或选中的行", text.UnstageChange),
		changeCommand("diff.discardLines", "丢弃当前改动或选中的行", text.DiscardChange),
		// J / K 由 mygo 的 Diff 自己接（ui/tabs.go hunkKeys；ged 的并排 Diff 是 ui/gedview.go gedKeys），Run 给命令面板和标签条上的按钮
		&Command{ID: "diff.nextHunk", Title: "下一处改动", Key: ui.KeyJ, Context: DiffTab, Local: true,
			Enabled: func(a *App) bool { return a.Ops().CanGoToHunk(a.Ed().CurrentDoc(), 1) }, Run: func(a *App) { a.Ops().GoToHunk(a.Ed().CurrentDoc(), 1) }},
		&Command{ID: "diff.prevHunk", Title: "上一处改动", Key: ui.KeyK, Context: DiffTab, Local: true,
			Enabled: func(a *App) bool { return a.Ops().CanGoToHunk(a.Ed().CurrentDoc(), -1) }, Run: func(a *App) { a.Ops().GoToHunk(a.Ed().CurrentDoc(), -1) }},
		// 编辑器装订线上的改动块（peek.go）：不配默认键，光标在块里时可用；点改动条是同一件事
		&Command{ID: "diff.peekHunk", Title: "就地看这处改动", Context: Editor,
			Enabled: func(a *App) bool {
				d := a.Ed().CurrentDoc()
				return d != nil && d.Buf != nil && HunkAt(a.Ed().DocHunks(d), d.CaretPos().Line, d.Buf.LineCount()) >= 0
			},
			Run: func(a *App) { d := a.Ed().CurrentDoc(); a.Ed().TogglePeek(d, d.CaretPos().Line) }},
	)
	cs = append(cs, searchKeyCommands()...)
	cs = append(cs, gitPanelKeyCommands()...)
	cs = append(cs, treeKeyCommands()...)
	cs = append(cs, editorCommands(cs)...)
	// Git 命令管的仓库（GitRepo）是普通文件夹（不是 Git 仓库）时它们都不能用；刷新、取消、全部抓取 / 拉取 / 停止不看是哪个，
	// "交互式变基…"看的是右栏历史里选中的提交（canRebaseHere），"运行 git 命令…"留着（能 git init，别的命令 RunCommand 会说不行）。
	for _, c := range cs {
		if why := c.Why; c.onSourceOnly() {
			c.Why = func(a *App) string {
				if s := sourceWhy(a); s != "" || why == nil {
					return s
				}
				return why(a)
			}
		}
	}
	for _, c := range cs {
		if !c.onGitRepo() || c.ID == "git.command" || c.ID == "git.cancel" {
			continue
		}
		en := c.Enabled
		c.Enabled = func(a *App) bool { r := a.Ws.GitRepo(); return r != nil && !r.Plain && (en == nil || en(a)) }
	}
	return cs
}

// onGitRepo 报命令是不是在 GitRepo（最后碰过的仓库）上跑的 Git 操作。
func (c *Command) onGitRepo() bool {
	switch c.ID {
	case "git.refresh", "git.fetchAll", "git.pullAll", "git.stopAll", "git.rebaseInteractive":
		return false
	case "commit":
		return true
	}
	return strings.HasPrefix(c.ID, "git.")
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

// editorTable 是编辑器自带、只进命令面板的命令（mygo 的 text.Command）。
var editorTable = []struct {
	cmd     text.Command
	title   string
	section string
	flags   edFlags
}{
	{text.Fold, "折叠", "折叠", 0},
	{text.Unfold, "展开", "折叠", 0},
	{text.ToggleFold, "折叠 / 展开", "折叠", 0},
	{text.FoldAll, "全部折叠", "折叠", whole},
	{text.UnfoldAll, "全部展开", "折叠", 0},
	{text.FoldRecursive, "递归折叠", "折叠", whole},
	{text.UnfoldRecursive, "递归展开", "折叠", 0},
	{text.FoldSelection, "折叠选中的行", "折叠", 0},
	{text.FoldLevel1, "折叠到第 1 级", "折叠", whole},
	{text.FoldLevel2, "折叠到第 2 级", "折叠", whole},
	{text.FoldLevel3, "折叠到第 3 级", "折叠", whole},
	{text.FoldLevel4, "折叠到第 4 级", "折叠", whole},
	{text.FoldLevel5, "折叠到第 5 级", "折叠", whole},
	{text.FoldLevel6, "折叠到第 6 级", "折叠", whole},
	{text.FoldLevel7, "折叠到第 7 级", "折叠", whole},

	{text.AddCursorAbove, "在上一行加光标", "多光标与选择", 0},
	{text.AddCursorBelow, "在下一行加光标", "多光标与选择", 0},
	{text.SelectNext, "加选下一个相同的", "多光标与选择", 0},
	{text.SelectPrevious, "加选上一个相同的", "多光标与选择", 0},
	{text.SelectAllMatches, "选中所有相同的", "多光标与选择", whole},
	{text.SplitSelectionIntoLines, "把选区拆成每行一个光标", "多光标与选择", whole},
	{text.SelectLine, "选中当前行", "多光标与选择", 0},
	{text.SelectLarger, "扩大选区", "多光标与选择", 0},
	{text.SelectSmaller, "缩小选区", "多光标与选择", 0},
	{text.UndoSelection, "撤销选区变化", "多光标与选择", 0},
	{text.RedoSelection, "重做选区变化", "多光标与选择", 0},
	{text.MoveToBracket, "跳到匹配的括号", "多光标与选择", 0},
	{text.SelectToBracket, "选到匹配的括号", "多光标与选择", 0},

	{text.MoveLinesUp, "上移行", "行", edits},
	{text.MoveLinesDown, "下移行", "行", edits},
	{text.DuplicateLinesUp, "向上复制行", "行", edits},
	{text.DuplicateLinesDown, "向下复制行", "行", edits},
	{text.DuplicateSelection, "重复选中的内容", "行", edits},
	{text.DeleteLine, "删除行", "行", edits},
	{text.JoinLines, "合并行", "行", edits},
	{text.Transpose, "对调光标两边的字符", "行", edits},
	{text.Indent, "增加缩进", "行", edits},
	{text.Outdent, "减少缩进", "行", edits},
	{text.ToggleComment, "切换行注释", "行", edits},
	{text.ToggleBlockComment, "切换块注释", "行", edits},
	{text.SortLines, "按升序排列行", "行", edits},
	{text.SortLinesCaseInsensitive, "按升序排列行（不分大小写）", "行", edits},
	{text.ReverseLines, "反转行的顺序", "行", edits},
	{text.UniqueLines, "删掉重复的行", "行", edits},
	{text.TrimTrailingWhitespace, "去掉行尾空白", "行", edits},

	{text.Uppercase, "转成大写", "大小写", edits},
	{text.Lowercase, "转成小写", "大小写", edits},
	{text.TitleCase, "转成词首大写", "大小写", edits},
	{text.SnakeCase, "转成 snake_case", "大小写", edits},
	{text.KebabCase, "转成 kebab-case", "大小写", edits},
	{text.CamelCase, "转成 camelCase", "大小写", edits},
	{text.PascalCase, "转成 PascalCase", "大小写", edits},

	{text.UseSelectionForFind, "用选中的文字查找", "查找", 0},
	{text.FindInSelection, "在选区里查找", "查找", 0},

	{text.GoToDefinition, "跳到定义", "代码", 0},
	{text.ShowHover, "显示悬停提示", "代码", 0},
	{text.ShowCompletions, "提示补全", "代码", edits},

	{text.ScrollCursorCenter, "把光标滚到中间", "其他", 0},
	{text.NextHunk, "下一处改动", "其他", hunk},
	{text.PreviousHunk, "上一处改动", "其他", hunk},
	{text.RevertHunk, "丢弃这一块", "其他", edits | hunk},
}

// editorCommands 把 editorTable 注册成命令，ID 是 "editor." 加 mygo 的英文名（命令面板也按英文名搜）。
// Key 留 0、Local：不进菜单栏和窗口快捷键，编辑器有焦点时按键由它自己接；Hint 是它的默认键里第一下不归菜单的那条
// （菜单的键编辑器不接，见 editorBindings；和弦的第二下是菜单的键没关系，RunKey 先问编辑器）。改了键的（keybind.go）
// Key 是新键，由 EditorBindings 交给编辑器。State.Run 不管 ReadOnly，所以 Run 自己再查一遍 Enabled，不只靠面板灰掉。
func editorCommands(menu []*Command) []*Command {
	defs, taken := text.DefaultBindings(), menuTaken(menu)
	var cs []*Command
	for _, e := range editorTable {
		en := hasEditor
		if f := e.flags; f != 0 {
			en = func(a *App) bool {
				d := a.Ed().CurrentDoc()
				return hasEditor(a) && (f&edits == 0 || d.Editable()) && (f&hunk == 0 || d.Base != nil && !d.NoBase) &&
					(f&whole == 0 || d.Buf.Len() <= MaxWholeTextBytes)
			}
		}
		hint, b, ok := edHint(defs, e.cmd, taken)
		if !ok || b.ThenKey != 0 {
			b.Key = 0
		}
		cs = append(cs, &Command{ID: "editor." + text.CommandName(e.cmd), Title: e.title, Context: Editor, Section: e.section,
			Hint: hint, Writes: e.flags&edits != 0 && e.cmd != text.ShowCompletions, Enabled: en, Run: inEditorChecked(en, func(d *docs.Doc) { d.Run(e.cmd) }), Local: true, ed: e.cmd,
			hintMods: b.Mods, hintKey: b.Key})
	}
	// 折叠导入不是 mygo 的命令（打开文件时编辑器可以自己折一次），排在折叠那几条后面
	imports := &Command{ID: "editor.foldImports", Title: "折叠导入", Context: Editor, Section: "折叠", Enabled: hasEditor,
		Run: inEditorChecked(hasEditor, foldImports)}
	i := slices.IndexFunc(cs, func(c *Command) bool { return c.Section != "折叠" })
	return slices.Insert(cs, i, imports)
}

// changeCommand 是 Diff 里暂存、取消暂存、丢弃的命令：默认键是和弦（text.DefaultBindings），由 Diff 自己接，Hint 同编辑器自带的命令（keybind.go 跟着改过的键重算）。
func changeCommand(id, title string, act text.Command) *Command {
	hint, _, _ := edHint(text.DefaultBindings(), act, func(ui.Modifiers, ui.Key) bool { return false })
	return &Command{ID: id, Title: title, Hint: hint, Writes: true, Danger: act == text.DiscardChange, Context: DiffTab, Local: true, ed: act,
		Why: func(a *App) string { return a.Ops().ChangeWhy(a.Ed().CurrentDoc(), act) },
		Run: func(a *App) { a.Ops().DoChange(a.Ed().CurrentDoc(), act) }}
}

// inEditorChecked 是编辑器自带命令的 Run：先查 Enabled（只读的标签上改文字的命令什么都不做），
// 再在当前标签的编辑器里执行；面板关掉后键盘回到编辑器，多光标、选中的结果能接着敲。
func inEditorChecked(en func(a *App) bool, fn func(d *docs.Doc)) func(a *App) {
	return func(a *App) {
		if !en(a) {
			return
		}
		fn(a.Ed().CurrentDoc())
		a.Win().RequestFocus(FocusEditor)
	}
}

// foldImports 折起文件开头的导入：ged 的单栏编辑器折第一段 import（还没画过没有可折的）。
func foldImports(d *docs.Doc) {
	if d.UsingEd() {
		d.EditorView().FoldImports()
	}
}

// Find 是 id 对应的命令；没有为 nil。
func Find(id string) *Command {
	if len(Commands) == cmdReg.initLen && cmdHead(Commands) == cmdReg.initHead {
		return cmdReg.byID[id]
	}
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
	defer a.W.Changed() // 菜单栏来的命令不经过窗口里的输入事件
	if !a.CanRun(c) {
		if why := a.WhyNot(c); why != "" && c.Tells {
			c.Run(a)
		} else if why != "" { // 按了灰着的菜单项的键（PressKey）、从别处来的：说为什么
			a.SayNot(why)
		}
		return
	}
	c.Run(a)
}

// CanRun 是命令现在能不能用：上下文对、Enabled 为真。终端的命令键盘在别处也能用（菜单、命令面板里选的对着 ActivePane），
// 只有键要键盘在终端里才归它们（RunKey）。
func (a *App) CanRun(c *Command) bool {
	if c.Context == DiffTab && !onDiffTab(a) || c.Context == FileTree && !a.Tree().TreeHasFocus() ||
		c.Context == HistoryList && !a.Hist().HistHasFocus() {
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

// windowKey 是快捷键由窗口（菜单栏或窗口根）分派的命令：全局、Diff 标签、编辑器和历史的。
func windowKey(c *Command) bool {
	return c.Key != 0 && c.Run != nil && !c.Local && keyDomain(c.Context) == Global
}

// RunKey 执行 mods+key 对应的、现在能用的第一个命令（如 ⌥⌘F：Diff 标签里是“只看改动附近”，文件标签里是替换；
// ⌘W：键盘在终端里是关掉那一格，否则关标签；⌘D：终端里是分屏，文件树里是创建副本），返回有没有执行。键盘在终端里时终端的先。
// 等着组合键的第二下时先看它（chordSecond）。编辑器按了和弦的第一个键（⌘K）、正等着第二个时先问它：菜单先接到按键，⌘K ⌘0 的 ⌘0 到这里是"实际大小"。
func (a *App) RunKey(mods ui.Modifiers, key ui.Key) bool {
	if a.chordSecond(mods, key) {
		return true
	}
	if d := a.Ed().CurrentDoc(); d != nil && d.ChordKey(text.Binding{Mods: mods, Key: key}) {
		a.W.Changed()
		return true
	}
	if c := a.keyOwner(mods, key); c != nil {
		c.Run(a)
		a.W.Changed()
		return true
	}
	if a.Term().TermHasFocus() && findTermCommand(a.W.Proc, mods, key) != nil { // 现在做不了也不漏给别的命令：键盘在终端里
		a.W.Changed()
		return true
	}
	if a.chordFirst(mods, key) {
		return true
	}
	return a.tellWhy(mods, key)
}

// keyOwner 是现在按 mods+key 归哪个命令：键盘在终端里、终端有这个键的只看终端那条，别的取现在能做的第一个。都做不了是 nil。
// 用户在设置窗口那边时键盘不在终端里，工作台窗口里最后有键盘的还是它也不算。
func (a *App) keyOwner(mods ui.Modifiers, key ui.Key) *Command {
	if a.Term().TermHasFocus() && !a.Win().inSettings() {
		if c := findTermCommand(a.W.Proc, mods, key); c != nil {
			if a.CanRun(c) {
				return c
			}
			return nil
		}
	}
	for _, c := range cmdReg.keyed(a.W.Proc.Keys().rev, mods, key) {
		if a.CanRun(c) {
			return c
		}
	}
	return nil
}

// PressKey 是窗口根和终端收到的按键：先 RunKey；没人接、又是菜单栏命令的键时这一下也算接了，能说为什么就说。菜单项灰着时不写键
// （syncItems），按键才到这里；不接的话 ⌥J 会在文件里打出 ∆、⌃- 会交给 shell。
func (a *App) PressKey(mods ui.Modifiers, key ui.Key) bool {
	if a.RunKey(mods, key) {
		return true
	}
	for _, c := range cmdReg.keyed(a.W.Proc.Keys().rev, mods, key) {
		if menuKey(c) {
			a.run(c)
			return true
		}
	}
	return false
}

// tellWhy 是按了 mods+key、没有命令接：开着文件时，这个键是现在做不了的语言功能的就说为什么（Tells），返回说了没有。
// 键盘在终端、文件树、历史里的不算，键是按给它们的。
func (a *App) tellWhy(mods ui.Modifiers, key ui.Key) bool {
	if d := a.Ed().CurrentDoc(); d == nil || !d.IsFile() || a.Term().TermHasFocus() || a.Tree().TreeHasFocus() || a.Hist().HistHasFocus() {
		return false
	}
	for _, c := range Commands {
		if c.Tells && windowKey(c) && c.Mods == mods && c.Key == key && a.WhyNot(c) != "" {
			c.Run(a)
			a.W.Changed()
			return true
		}
	}
	return false
}

// WindowKeys 是要在窗口根上登记的快捷键：全局、Diff 标签、编辑器和历史的（同一个键只出现一次，按了调 PressKey 分派）。
// 界面在 View 的根上登记；焦点里的元素先接键（编辑器有焦点时它自己处理查找、跳行）。
// 有菜单栏时菜单先接到它写着的键，灰着的不写（menu.go）、没有菜单（测试、WORKBENCH_PLAIN）时都从这里走。
func WindowKeys() []keys.Combo {
	return cmdReg.windowKeys(System.Keys().rev)
}

// KeysRev 每改一次快捷键变一下：界面上写着快捷键的地方照它重建。
func KeysRev() int { return System.Keys().rev }

// Accel 是命令在菜单里的快捷键写法，如 "Cmd+Alt+L"；没有快捷键为空。
func (c *Command) Accel() string { return keys.Accel(c.Mods, c.Key) }

// Keys 是命令快捷键的显示写法，按 macOS 的顺序（⌃⌥⇧⌘），如 "⌥⌘L"；没有快捷键为空。
func (c *Command) Keys() string { return keys.Label(c.Mods, c.Key) }

// Tip 是按钮的工具提示：text（已经过 i18n.T 的）后面带上命令的快捷键，如 "刷新（⌘R）"。
func Tip(text, id string) string {
	c := Find(id)
	if c == nil {
		panic("没有命令 " + id)
	}
	if k := ShownKeys(c); k != "" {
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
	return ShownKeys(c)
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

// Label 是命令在菜单和命令面板里显示的名字（当前语言的）。
func (c *Command) Label() string {
	if n, ok := strings.CutPrefix(c.ID, "repo."); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
		return i18n.Tf("跳到第 %d 个仓库", int(n[0]-'0'))
	}
	return i18n.T(c.Title)
}

// MenuLabel 是命令 id 在右键菜单和按钮菜单里的名字：对着点中的那个，有短名字用短的。
func MenuLabel(id string) string {
	c := Find(id)
	if c == nil {
		return id
	}
	if c.Short != "" {
		return i18n.T(c.Short)
	}
	return c.Label()
}

// IsDanger 报命令 id 做之前会不会弹红的确认框（Command.Danger）：菜单里那一项跟着红。
func IsDanger(id string) bool {
	c := Find(id)
	return c != nil && c.Danger
}
