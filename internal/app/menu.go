package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件把命令注册表变成菜单栏。勾选状态和仓库名变了才重建整个菜单（SyncMenu 每帧比对）；能不能做、写不写键随时在变，
// 只改那几项（syncItems）。现在做不了的灰着，灰着的不写键：AppKit 里灰着的菜单项照样吞掉它的键，什么也不做，焦点里的元素和
// 窗口就都收不到了。没写键的由窗口根接（PressKey），按了照样说为什么。
// 菜单栏是整个应用的：几个窗口时只有前台的那个同步它，现在的菜单栏不是它最后建的（别的窗口到过前台、换过工作区）才重建
// （menuStale）；点了交给 Click 带来的那个窗口（target），不是建菜单的那个。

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

// menuBar 是菜单栏现在的样子（SyncMenu）。
type menuBar struct {
	sig   string // menuSignature；空的是还没建过
	build int    // 进程里第几次建的菜单栏（procState.menuBuilds）；不是最近的那次，就是别的窗口、别的工作区建过了
	items map[string]itemState
}

// itemState 是菜单项里随时在变的：灰不灰、写着什么键。
type itemState struct {
	gray  bool
	accel string
}

// SyncMenu 在菜单需要变的时候重建它；每帧在 View 里调。没有菜单栏（测试）、不是前台窗口、窗口还没画出第一帧时什么都不做。
func (a *App) SyncMenu() {
	if !a.ownsMenu() {
		return
	}
	if a.menuWaits() {
		a.W.Windows.holdAtMost(a, a.W.Proc.MenuWait)
		return
	}
	if sig := a.menuSignature(); a.menuStale(sig) {
		a.menuBuilt(sig)
		a.W.Proc.SetMenus(a.BuildMenu(), a.DockMenu())
		return
	}
	a.syncItems()
}

// menuWaits 是菜单栏先不建：窗口还没画出第一帧（Windows.Ready），最多等 Proc.MenuWait。建一次要主线程上几毫秒，让窗口先出来；
// 带着文件夹启动时头一跳还是空工作区，那时建的转眼就要重建。没有注册表（测试里只有一个窗口）的不等。
func (a *App) menuWaits() bool { return a.W.Windows != nil && a.W.Windows.held(a) }

// menuStale 是菜单栏该重建了：样子变了（sig），或者现在的菜单栏不是这个工作区最后建的（别的窗口到过前台、换过工作区）。
// 自己建的、样子没变的，回到前台不重建：换一次菜单栏在主线程上是几毫秒到二十几毫秒，从别的应用切回来不该等它。
func (a *App) menuStale(sig string) bool {
	return sig != a.Ws.menu.sig || a.Ws.menu.build != a.W.Proc.shared.menuBuilds
}

// menuBuilt 记下菜单栏照 sig 重建了：最后建它的是这个工作区。
func (a *App) menuBuilt(sig string) {
	a.W.Proc.shared.menuBuilds++
	a.Ws.menu = menuBar{sig: sig, build: a.W.Proc.shared.menuBuilds, items: map[string]itemState{}}
}

// ownsMenu 是菜单栏归这个窗口管：有菜单栏（测试里没有），它是前台窗口。
func (a *App) ownsMenu() bool {
	return a.W.HasMenu && (a.W.Windows == nil || a.W.Windows.Focused() == a)
}

// syncItems 让菜单项的灰和键跟上现在：只改变了的几项，不重建整个菜单。画完一跳也调（EndFrame）：键盘离开终端不一定还有下一跳，
// 等到下次按 ⌘D 就晚了，菜单已经接走了。
func (a *App) syncItems() {
	if !a.ownsMenu() || a.Ws.menu.items == nil {
		return
	}
	var bar *mygo.Menu
	for _, c := range Commands {
		was, ok := a.Ws.menu.items[c.ID]
		if !ok {
			continue
		}
		now := a.itemState(c)
		if now == was {
			continue
		}
		if bar == nil {
			bar = mygo.App.Menu()
		}
		a.Ws.menu.items[c.ID] = now
		it := bar.ItemByID(c.ID)
		if it == nil {
			continue
		}
		if now.accel != was.accel {
			it.SetAccelerator(now.accel)
		}
		if now.gray != was.gray {
			it.SetEnabled(!now.gray)
		}
	}
}

// itemState 是命令 c 的菜单项现在的样子。做不了、但点了会说清楚缺什么的语言功能（Tells）不灰。
func (a *App) itemState(c *Command) itemState {
	st := itemState{gray: !a.CanRun(c) && !(c.Tells && a.WhyNot(c) != "")}
	if !a.W.Proc.Keys().recording && a.keyInMenu(c) { // 正在录键时都不写
		st.accel = c.Accel()
	}
	return st
}

// keyInMenu 是命令 c 的键现在写在菜单里。菜单先于焦点里的元素接到按键，所以只写在现在按了就是它的那一条上（keyOwner）：
// 做不了的、同一个键现在归别的命令的都不写。⌘W 键盘在终端里时写在“关闭终端”那条上，别处写在“关闭标签”上；⌘D 在编辑器里是选中
// 下一处、在文件树里是创建副本，只有键盘在终端里时才写着。用户在设置窗口那边时不写编辑器和历史的：⌘F 是在设置里查找。
func (a *App) keyInMenu(c *Command) bool {
	return c.Key != 0 && a.keyOwner(c.Mods, c.Key) == c && (c.Context != Editor && c.Context != HistoryList || !a.Win().inSettings())
}

// closesFront 是在窗口 win 里点了命令 c 的菜单项（keyed：按的是它的键）该关掉的是 win 自己：设置、关于窗口里的“关闭标签”和“关闭窗口”。
// 那里没有标签，⌘W 关的是窗口，不是后面工作台窗口里的标签。键照着“关闭标签”的认：键盘之前在终端里时，⌘W 写在终端那条上。
func (a *App) closesFront(c *Command, win *mygo.Window, keyed bool) bool {
	shut := Find("file.close")
	return a.Space().aside(win) && (c == shut || c.ID == "file.closeWindow" || keyed && c.Mods == shut.Mods && c.Key == shut.Key)
}

// tabsBehind 是在设置、关于窗口里点了命令 c 的菜单项，c 关的却是后面工作台窗口里的一批标签：什么都不做。在设置窗口里它们本来就灰着
// （tabsInFront），关于窗口不报自己在不在前面，只能到这里认。
func (a *App) tabsBehind(c *Command, win *mygo.Window) bool {
	return a.Space().aside(win) && (c.ID == "file.closeAll" || c.ID == "file.closeSaved")
}

// BuildMenu 是整个菜单栏。编辑和帮助是系统认得的两个：编辑里系统的撤销、剪切那些在前面，帮助最前面系统自己放一个搜索框，
// 能按名字找到每一条菜单。
func (a *App) BuildMenu() *mygo.Menu {
	top := []*mygo.MenuItem{a.appMenu()}
	for _, group := range Menus {
		items := a.groupItems(group)
		switch group {
		case editMenu:
			top = append(top, &mygo.MenuItem{Role: mygo.RoleEditMenu, Submenu: editItems(items)})
		case helpMenu:
			top = append(top, &mygo.MenuItem{Role: mygo.RoleWindowMenu}, &mygo.MenuItem{Role: mygo.RoleHelp, Submenu: items})
		default:
			top = append(top, &mygo.MenuItem{Label: i18n.T(group), Submenu: items})
		}
	}
	return mygo.NewMenu(top)
}

// editItems 是编辑菜单：系统给的那些（mygo 默认的编辑菜单），中间是我们的 ours（查找、替换…），语音还在最后。
func editItems(ours []*mygo.MenuItem) []*mygo.MenuItem {
	role := func(r mygo.MenuRole) *mygo.MenuItem { return &mygo.MenuItem{Role: r} }
	items := []*mygo.MenuItem{role(mygo.RoleUndo), role(mygo.RoleRedo), mygo.Separator(),
		role(mygo.RoleCut), role(mygo.RoleCopy), role(mygo.RolePaste), role(mygo.RolePasteAndMatchStyle), role(mygo.RoleDelete), role(mygo.RoleSelectAll),
		mygo.Separator()}
	items = append(items, ours...)
	return append(items, mygo.Separator(), &mygo.MenuItem{Label: i18n.T("语音"), Submenu: []*mygo.MenuItem{role(mygo.RoleStartSpeaking), role(mygo.RoleStopSpeaking)}})
}

// groupItems 是菜单 group 里的命令，按命令表的次序；Sub 相同、挨着的几条收进一个子菜单。
func (a *App) groupItems(group string) []*mygo.MenuItem {
	var items []*mygo.MenuItem
	var sub *mygo.MenuItem // 正在往里放的子菜单
	inSub := ""            // 它是哪个（Command.Sub）
	for _, c := range Commands {
		if c.Group != group || c.ID == "file.clearRecent" { // 清除最近工作区在"最近的工作区"子菜单里
			continue
		}
		if c.Sub != "" {
			if c.Sub != inSub {
				if c.Sep && len(items) > 0 {
					items = append(items, mygo.Separator())
				}
				sub = &mygo.MenuItem{Label: i18n.T(c.Sub)}
				inSub, items = c.Sub, append(items, sub)
			} else if c.Sep {
				sub.Submenu = append(sub.Submenu, mygo.Separator())
			}
			item := a.menuItem(c)
			item.Label = MenuLabel(c.ID)
			sub.Submenu = append(sub.Submenu, item)
			continue
		}
		inSub = ""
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
	return items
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
	st := a.itemState(c)
	item := &mygo.MenuItem{ID: c.ID, Label: c.Label(), Accelerator: st.accel, Disabled: st.gray,
		Click: func(it *mygo.MenuItem, win *mygo.Window) {
			t, keyed := a.Space().target(win), it.Accelerator != ""
			if t.closesFront(c, win, keyed) {
				win.Close()
				return
			}
			if t.tabsBehind(c, win) {
				return
			}
			t.W.Update(func() { t.menuRun(c, keyed) })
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
	if a.Ws.menu.items != nil {
		a.Ws.menu.items[c.ID] = st
	}
	return item
}

// menuRun 执行菜单项。写着键的（keyed）可能是按键来的，按键分派（RunKey）：菜单先接到按键，焦点可能刚换过，和弦的第二下也走这里。
// 没写键的只能是点的，直接做。
func (a *App) menuRun(c *Command, keyed bool) {
	if !keyed || !a.RunKey(c.Mods, c.Key) {
		a.run(c)
	}
}
