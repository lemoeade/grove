package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件把命令注册表变成菜单栏。菜单项一律不置灰（原生菜单的可用状态要每帧同步，
// 不值得）：点了不能用的命令什么都不做。勾选状态和仓库名变了才重建整个菜单（SyncMenu 每帧比对），终端的几个键跟着键盘在不在终端里（menuAccel）。
// 菜单栏是整个应用的：几个窗口时只有前台的那个同步它（换到前台时 Windows.Focus 让它重建），
// 点了交给 Click 带来的那个窗口（target），不是建菜单的那个。

// menuSignature 是决定菜单长什么样的状态：勾选项、仓库列表、移除了的仓库、最近和开着的工作区、终端配置、语言、快捷键。
func (a *App) menuSignature() string {
	var b strings.Builder
	add := func(parts ...string) {
		for _, p := range parts {
			b.WriteString(p)
			b.WriteByte(0)
		}
		b.WriteByte('\n')
	}
	for _, c := range Commands {
		if c.Checked != nil && c.Checked(a) {
			add(c.ID)
		}
	}
	for _, r := range a.Ws.Repos {
		add("repo", r.Root, r.Name)
	}
	for _, h := range a.Repos().HiddenRepos() {
		add("hidden", h.Root)
	}
	add(a.W.Shared.RecentWs...)
	for _, w := range a.Space().RecentWorkspaces() { // 磁盘上没有了、又接回来了：灰着、能点
		if w.Gone {
			add("gone", w.Path)
		}
	}
	for _, o := range a.Space().peers() { // 开着的工作区不进程序坞菜单
		add("open", o.Ws.WsPath)
	}
	for _, p := range a.W.Shared.Settings.TermProfiles {
		add("term", p.Name, p.Shell)
		add(p.Args...)
	}
	km := a.W.Proc.Keys() // 改了快捷键、正在录键（keybind.go）
	add(i18n.Lang(), strconv.Itoa(km.rev), strconv.FormatBool(km.recording))
	return b.String()
}

// menuBar 是菜单栏现在照什么建的（SyncMenu）。
type menuBar struct {
	sig  string // menuSignature；空的下一跳重建
	term bool   // 写着终端的键（menuAccel）
}

// SyncMenu 在菜单需要变的时候重建它；每帧在 View 里调。没有菜单栏（测试）或不是前台窗口时什么都不做。
func (a *App) SyncMenu() {
	if !a.ownsMenu() {
		return
	}
	if sig := a.menuSignature(); sig != a.Ws.menu.sig { // Windows.Focus / Show 置空：切回前台时重建
		a.Ws.menu.sig = sig
		mygo.App.SetMenu(a.BuildMenu())
		mygo.App.Dock.SetMenu(a.DockMenu())
		a.Ws.menu.term = a.Term().TermHasFocus()
	}
	a.syncTermKeys()
}

// ownsMenu 是菜单栏归这个窗口管：有菜单栏（测试里没有），它是前台窗口。
func (a *App) ownsMenu() bool {
	return a.W.HasMenu && (a.W.Windows == nil || a.W.Windows.Focused() == a)
}

// syncTermKeys 让菜单里终端的几个键跟着键盘在不在终端里（menuAccel）：只换这几项，不重建整个菜单。画完一跳也调（EndFrame）：
// 键盘离开终端不一定还有下一跳，等到下次按 ⌘D 就晚了，菜单已经接走了。
func (a *App) syncTermKeys() {
	on := a.Term().TermHasFocus()
	if !a.ownsMenu() || a.Ws.menu.term == on {
		return
	}
	a.Ws.menu.term = on
	for _, c := range Commands {
		if c.Context == Terminal && c.Group != "" {
			if it := mygo.App.Menu().ItemByID(c.ID); it != nil {
				it.SetAccelerator(a.menuAccel(c))
			}
		}
	}
}

// menuAccel 是命令 c 在菜单里写着的键。菜单先于焦点里的元素接到按键，所以终端的键只在键盘在终端里时写：⌘D 在编辑器里是
// 选中下一处、在文件树里是创建副本，菜单占着它们就收不到了。和别的菜单项同键的（⌘W 是文件菜单的“关闭标签”）不写，一个键不写两处；
// 按了照样先归终端（RunKey）。正在录键时都不写。
func (a *App) menuAccel(c *Command) string {
	if a.W.Proc.Keys().recording || !a.keyInMenu(c) {
		return ""
	}
	return c.Accel()
}

func (a *App) keyInMenu(c *Command) bool {
	return c.Key != 0 && (c.Context != Terminal || a.Term().TermHasFocus() && !menuTaken(Commands)(c.Mods, c.Key))
}

// BuildMenu 是整个菜单栏。
func (a *App) BuildMenu() *mygo.Menu {
	top := []*mygo.MenuItem{a.appMenu()}
	for _, group := range Menus {
		var items []*mygo.MenuItem
		for _, c := range Commands {
			if c.Group != group {
				continue
			}
			if c.ID == "file.clearRecent" { // 在"最近的工作区"子菜单里
				continue
			}
			if c.ID == "term.newProfile" { // 换成子菜单：默认 + 每个配置；没有配置不放
				if m := a.profileMenu(); m != nil {
					items = append(items, m)
				}
				continue
			}
			if c.Sep && len(items) > 0 {
				items = append(items, mygo.Separator())
			}
			if c.ID == "repo.showHidden" { // 有移除过的时换成子菜单：放回哪一个
				if m := a.hiddenMenu(); m != nil {
					items = append(items, m)
					continue
				}
			}
			if item := a.menuItem(c); item != nil {
				items = append(items, item)
			}
			if c.ID == "file.openWsFile" {
				items = append(items, a.recentMenu())
			}
			if c.ID == "repo.9" { // 第 10 个起的仓库没有快捷键
				for i := 9; i < len(a.Ws.Repos); i++ {
					items = append(items, &mygo.MenuItem{Label: a.Ws.Repos[i].Name, ToolTip: a.Ws.Repos[i].Root,
						Click: func(_ *mygo.MenuItem, win *mygo.Window) {
							t := a.Space().target(win)
							t.W.Update(func() { t.JumpRepo(i) })
						}})
				}
			}
		}
		top = append(top, &mygo.MenuItem{Label: i18n.T(group), Submenu: items})
		if group == "文件" {
			top = append(top, &mygo.MenuItem{Role: mygo.RoleEditMenu})
		}
	}
	return mygo.NewMenu(append(top, &mygo.MenuItem{Role: mygo.RoleWindowMenu}))
}

// recentItem 是菜单栏、程序坞菜单里的一个最近的工作区，点了跑 open；磁盘上找不到它的灰着，悬停说为什么。
func (a *App) recentItem(w RecentWorkspace, open func(t *App)) *mygo.MenuItem {
	if w.Gone {
		return &mygo.MenuItem{Label: WsLabel(w.Path), ToolTip: w.Path + "\n" + WsGone(), Disabled: true}
	}
	return &mygo.MenuItem{Label: WsLabel(w.Path), ToolTip: w.Path,
		Click: func(_ *mygo.MenuItem, win *mygo.Window) {
			t := a.Space().target(win)
			t.W.Update(func() { open(t) })
		}}
}

// recentMenu 是文件菜单里的"最近的工作区"：点了换过去，最后是"清除最近工作区"。
func (a *App) recentMenu() *mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, w := range a.Space().RecentWorkspaces() {
		items = append(items, a.recentItem(w, func(t *App) { t.Space().OpenWorkspace(w.Path) }))
	}
	if len(items) > 0 {
		items = append(items, mygo.Separator())
	}
	items = append(items, a.menuItem(Find("file.clearRecent")))
	return &mygo.MenuItem{Label: i18n.T("最近的工作区"), Submenu: items}
}

// DockMenu 是右键程序坞图标时的菜单：最近的工作区里还没开着的（开着的窗口系统自己会列），点了在新窗口里打开
// （和从访达交进来的一样走 Route），再是"新建窗口"。
func (a *App) DockMenu() *mygo.Menu {
	var items []*mygo.MenuItem
	for _, w := range a.Space().RecentWorkspaces() {
		if slices.ContainsFunc(a.Space().peers(), func(o *App) bool { return o.Ws.WsPath == w.Path }) {
			continue
		}
		items = append(items, a.recentItem(w, func(t *App) { t.openFromDock(w.Path) }))
	}
	if len(items) > 0 {
		items = append([]*mygo.MenuItem{{Label: i18n.T("最近的工作区"), Disabled: true}}, items...)
		items = append(items, mygo.Separator())
	}
	items = append(items, a.menuItem(Find("file.newWindow")))
	return mygo.NewMenu(items)
}

// openFromDock 打开程序坞菜单里点的工作区 p：有窗口注册表时和外面交进来的一样（Route：开新窗口，
// 前台是空工作区就在它里面开）；没有（测试）时在这个窗口里换。
func (a *App) openFromDock(p string) {
	if a.W.Windows == nil {
		a.Space().OpenWorkspace(p)
		return
	}
	a.W.Windows.Route([]string{p})
}

// hiddenMenu 是仓库菜单里的"显示移除的工作区仓库"：点哪个放回哪个，不止一个时最后一条是全部；没有移除过的是 nil。
func (a *App) hiddenMenu() *mygo.MenuItem {
	hidden := a.Repos().HiddenRepos()
	if len(hidden) == 0 {
		return nil
	}
	on := func(fn func(ReposMod)) func(*mygo.MenuItem, *mygo.Window) {
		return func(_ *mygo.MenuItem, win *mygo.Window) {
			t := a.Space().target(win)
			t.W.Update(func() { fn(t.Repos()) })
		}
	}
	var items []*mygo.MenuItem
	for _, h := range hidden {
		items = append(items, &mygo.MenuItem{Label: h.Label, ToolTip: h.Root, Click: on(func(rm ReposMod) { rm.ShowRepo(h.Root) })})
	}
	if len(hidden) > 1 {
		items = append(items, mygo.Separator(), &mygo.MenuItem{Label: i18n.T("全部"), Click: on(ReposMod.ShowAllRepos)})
	}
	return &mygo.MenuItem{Label: i18n.T("显示移除的工作区仓库"), Submenu: items}
}

// profileMenu 是终端菜单里的"用配置新建终端"：默认的 shell，再是设置里的每个终端配置，点了在当前仓库开一个；
// 一个配置都没有为 nil。
func (a *App) profileMenu() *mygo.MenuItem {
	profs := a.W.Shared.Settings.Profiles()
	if len(profs) == 0 {
		return nil
	}
	open := func(name string) func(*mygo.MenuItem, *mygo.Window) {
		return func(_ *mygo.MenuItem, win *mygo.Window) {
			t := a.Space().target(win)
			t.W.Update(func() { t.Term().NewTerminalProfile(t.Term().TermRepo(), "", name) })
		}
	}
	items := []*mygo.MenuItem{{Label: i18n.T("默认"), Click: open("")}, mygo.Separator()}
	for _, p := range profs {
		items = append(items, &mygo.MenuItem{Label: p.Name, ToolTip: strings.Join(p.Command(), " "), Click: open(p.Name)})
	}
	return &mygo.MenuItem{Label: i18n.T("用配置新建终端"), Submenu: items}
}

// appMenu 是菜单栏最左边的应用菜单：应用分组的命令（关于 Grove、设置…），加上系统的服务、隐藏、退出。
// "关于"是自己的窗口（版本、日志目录、许可），不用系统的关于面板。
func (a *App) appMenu() *mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, c := range Commands {
		if c.Group == AppGroup {
			if c.Sep && len(items) > 0 {
				items = append(items, mygo.Separator())
			}
			items = append(items, a.menuItem(c))
		}
	}
	items = append(items, mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleServices}, mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleHide}, &mygo.MenuItem{Role: mygo.RoleHideOthers}, &mygo.MenuItem{Role: mygo.RoleUnhide},
		mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleQuit})
	return &mygo.MenuItem{Label: mygo.App.Name(), Submenu: items}
}

func (a *App) menuItem(c *Command) *mygo.MenuItem {
	item := &mygo.MenuItem{ID: c.ID, Label: c.Label(), Accelerator: a.menuAccel(c),
		Click: func(_ *mygo.MenuItem, win *mygo.Window) {
			t := a.Space().target(win)
			t.W.Update(func() { t.menuRun(c) })
		}}
	if c.Checked != nil {
		item.Type, item.Checked = mygo.MenuItemCheckbox, c.Checked(a)
	}
	if n, _ := strings.CutPrefix(c.ID, "repo."); len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
		i := int(n[0] - '1')
		if i >= len(a.Ws.Repos) {
			return nil
		}
		item.Label, item.ToolTip = a.Ws.Repos[i].Name, a.Ws.Repos[i].Root
	}
	return item
}

// menuRun 执行菜单项：有快捷键的按键分派（菜单的快捷键先于焦点里的编辑器接到按键，
// ⌥⌘F 在文件标签里要落到编辑器的替换上）。菜单里没写键的只能是点的，直接做：键盘在文件树里点“左右分屏”不能变成创建副本。
func (a *App) menuRun(c *Command) {
	if !a.keyInMenu(c) || !a.RunKey(c.Mods, c.Key) {
		a.run(c)
	}
}
