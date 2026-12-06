package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件把命令注册表变成菜单栏。菜单项一律不置灰（原生菜单的可用状态要每帧同步，
// 不值得）：点了不能用的命令什么都不做。勾选状态和仓库名变了才重建整个菜单（SyncMenu 每帧比对）。
// 菜单栏是整个应用的：几个窗口时只有前台的那个同步它（换到前台时 Windows.Focus 让它重建），
// 点了交给 Click 带来的那个窗口（target），不是建菜单的那个。

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

// fnv64 是零分配的 FNV-1a 64 位哈希（供 menuSignature、GitRows 缓存等热路径使用）。
type fnv64 uint64

func newFNV64() fnv64 { return fnv64(fnvOffset64) }

func (h *fnv64) writeByte(b byte) {
	*h = fnv64((uint64(*h) ^ uint64(b)) * fnvPrime64)
}

func (h *fnv64) writeString(s string) {
	v := uint64(*h)
	for i := 0; i < len(s); i++ {
		v ^= uint64(s[i])
		v *= fnvPrime64
	}
	*h = fnv64(v)
}

func (h *fnv64) writeUint64(x uint64) {
	v := uint64(*h)
	for range 8 {
		v ^= x & 0xff
		v *= fnvPrime64
		x >>= 8
	}
	*h = fnv64(v)
}

// menuSignature 是决定菜单长什么样的状态签名（FNV-1a 64 位哈希，零堆分配）：勾选项、仓库列表、最近工作区、终端配置、语言、快捷键。
func (a *App) menuSignature() uint64 {
	h := newFNV64()
	for _, c := range Commands {
		if c.Checked != nil && c.Checked(a) {
			h.writeString(c.ID)
			h.writeByte(';')
		}
	}
	h.writeByte('|')
	for _, r := range a.Ws.Repos {
		h.writeString(r.Root)
		h.writeByte(0)
		h.writeString(r.Name)
		h.writeByte(';')
	}
	h.writeByte('|')
	for _, p := range a.W.Shared.RecentWs {
		h.writeString(p)
		h.writeByte(';')
	}
	h.writeByte('|')
	if a.W.Windows != nil {
		for _, o := range a.W.Windows.Apps { // 开着的工作区不进程序坞菜单
			h.writeString(o.Ws.WsPath)
			h.writeByte(';')
		}
	} else {
		h.writeString(a.Ws.WsPath)
		h.writeByte(';')
	}
	h.writeByte('|')
	for i := range a.W.Shared.Settings.TermProfiles {
		p := &a.W.Shared.Settings.TermProfiles[i]
		h.writeString(p.Name)
		h.writeByte(0)
		h.writeString(p.Shell)
		h.writeByte(0)
		for _, arg := range p.Args {
			h.writeString(arg)
			h.writeByte(0)
		}
		h.writeByte(';')
	}
	h.writeByte('|')
	h.writeString(i18n.Lang())
	h.writeByte('|')
	km := a.W.Proc.Keys()
	h.writeUint64(uint64(km.rev))
	if km.recording {
		h.writeByte(1)
	} else {
		h.writeByte(0)
	}
	return uint64(h)
}

// SyncMenu 在菜单需要变的时候重建它；每帧在 View 里调。没有菜单栏（测试）或不是前台窗口时什么都不做。
func (a *App) SyncMenu() {
	if !a.W.HasMenu || a.W.Windows != nil && a.W.Windows.Focused() != a {
		return
	}
	if sig := a.menuSignature(); a.Ws.menuSig == "" || sig != a.Ws.life.menuHash {
		a.Ws.life.menuHash = sig
		a.Ws.menuSig = "1" // 非空哨兵：Windows.Focus / Show 置 "" 强制切回前台时重建菜单栏
		mygo.App.SetMenu(a.BuildMenu())
		mygo.App.Dock.SetMenu(a.DockMenu())
	}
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

// recentMenu 是文件菜单里的"最近的工作区"：点了换过去，最后是"清除最近工作区"。
func (a *App) recentMenu() *mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, p := range a.Space().RecentWorkspaces() {
		items = append(items, &mygo.MenuItem{Label: WsLabel(p), ToolTip: p,
			Click: func(_ *mygo.MenuItem, win *mygo.Window) {
				t := a.Space().target(win)
				t.W.Update(func() { t.Space().OpenWorkspace(p) })
			}})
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
	for _, p := range a.Space().RecentWorkspaces() {
		if slices.ContainsFunc(a.Space().peers(), func(o *App) bool { return o.Ws.WsPath == p }) {
			continue
		}
		items = append(items, &mygo.MenuItem{Label: WsLabel(p), ToolTip: p,
			Click: func(_ *mygo.MenuItem, win *mygo.Window) {
				t := a.Space().target(win)
				t.W.Update(func() { t.openFromDock(p) })
			}})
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
	accel := c.Accel()
	if a.W.Proc.Keys().recording {
		accel = ""
	}
	item := &mygo.MenuItem{ID: c.ID, Label: c.Label(), Accelerator: accel,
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
// ⌥⌘F 在文件标签里要落到编辑器的替换上）。
func (a *App) menuRun(c *Command) {
	if c.Key == 0 || !a.RunKey(c.Mods, c.Key) {
		a.run(c)
	}
}
