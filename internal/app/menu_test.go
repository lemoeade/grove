package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestMenuSignature 验证 menuSignature 在勾选项、语言、终端配置变更时变化（快捷键见 TestMenuFollowsKeys）。
func TestMenuSignature(t *testing.T) {
	a := Blank()
	a.Ws.Repos = []*Repo{repo.New("/tmp/r1")}
	a.W.Shared.RecentWs = []string{"/tmp/ws1"}
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fish", Shell: "/bin/sh", Args: []string{"-l"}}}

	s0 := a.menuSignature()

	// 勾选项变化
	a.W.Lay.Sidebar = !a.W.Lay.Sidebar
	s1 := a.menuSignature()
	if s1 == s0 {
		t.Fatal("勾选项（侧栏开关）变化后 menuSignature 未变")
	}

	// 语言变化
	oldLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(oldLang) })
	i18n.Set("en")
	s2 := a.menuSignature()
	if s2 == s1 {
		t.Fatal("语言变化后 menuSignature 未变")
	}
	i18n.Set(oldLang)

	// 终端配置变化（包括 Args）
	a.W.Shared.Settings.TermProfiles[0].Args = []string{"-i"}
	s3 := a.menuSignature()
	if s3 == s1 {
		t.Fatal("终端配置参数变化后 menuSignature 未变")
	}
}

// barItems 是菜单栏里的命令，按 id（子菜单里的也算；系统的、最近的工作区这些没有 id 的不算）。
func barItems(a *App) map[string]*mygo.MenuItem {
	out := map[string]*mygo.MenuItem{}
	var walk func(items []*mygo.MenuItem)
	walk = func(items []*mygo.MenuItem) {
		for _, it := range items {
			if it.ID != "" {
				out[it.ID] = it
			}
			walk(it.Submenu)
		}
	}
	walk(a.BuildMenu().Items())
	return out
}

// 菜单栏里每一条：灰着的正好是现在做不了的，灰着的不写键（AppKit 里灰着的照样吞掉它的键），写着键的按了就是它，一个键只写一处。
// 键盘在编辑器、终端、文件树、历史、设置窗口里各看一遍。
func TestMenuKeys(t *testing.T) {
	a := Blank()
	r := repo.New("/x/alpha")
	a.Ws.WsPath, a.Ws.Repos = "/x", []*Repo{r}
	a.Term().CurTermTab(r)
	file := &docs.Doc{Kind: docs.File, Document: &docs.Document{}}
	diff := &docs.Doc{Kind: docs.Diff, Document: &docs.Document{}}
	for _, c := range []struct {
		name                                string
		doc                                 *docs.Doc
		term, tree, hist, settings, writing bool
	}{
		{name: "没有标签"}, {name: "文件", doc: file}, {name: "Diff", doc: diff}, {name: "终端", doc: diff, term: true},
		{name: "文件树", doc: file, tree: true}, {name: "历史", doc: file, hist: true}, {name: "设置窗口", doc: diff, settings: true},
		{name: "从终端去了设置窗口", doc: file, term: true, settings: true}, {name: "从历史去了设置窗口", doc: file, hist: true, settings: true},
		{name: "录键", doc: file, writing: true},
	} {
		a.Ws.Editor.Docs = nil
		if c.doc != nil {
			a.Ws.Editor.Docs = []*docs.Doc{c.doc}
		}
		a.Ws.Term.focused, a.Ws.Tree.focused, a.Ws.Hist.focused = c.term, c.tree, c.hist
		a.W.settings.front, a.W.Proc.Keys().recording = c.settings, c.writing
		at := map[string]string{}
		for id, it := range barItems(a) {
			cmd := Find(id)
			if it.Disabled == a.CanRun(cmd) && !cmd.Tells {
				t.Errorf("%s：%s 灰着 %v，能做 %v", c.name, id, it.Disabled, a.CanRun(cmd))
			}
			if it.Accelerator == "" {
				continue
			}
			if it.Disabled || c.writing {
				t.Errorf("%s：%s 还写着 %s", c.name, id, it.Accelerator)
			}
			if a.keyOwner(cmd.Mods, cmd.Key) != cmd {
				t.Errorf("%s：%s 写着 %s，按了不是它", c.name, id, it.Accelerator)
			}
			if other := at[it.Accelerator]; other != "" {
				t.Errorf("%s：%s 写在 %s 和 %s 上", c.name, it.Accelerator, other, id)
			}
			at[it.Accelerator] = id
			if here := cmd.Context == Editor || cmd.Context == Terminal || cmd.Context == HistoryList; here && c.settings {
				t.Errorf("在设置窗口里 %s 还占着 %s", id, it.Accelerator)
			}
		}
		// 反过来：做得了、按了就是它的，菜单里写着
		for id, it := range barItems(a) {
			cmd := Find(id)
			if cmd.Key != 0 && it.Accelerator == "" && !c.writing && !(c.settings && (cmd.Context == Editor || cmd.Context == HistoryList)) && a.keyOwner(cmd.Mods, cmd.Key) == cmd {
				t.Errorf("%s：%s 按了就是它，菜单里没写", c.name, id)
			}
		}
	}
	a.W.Proc.Keys().recording = false
}

// 建好以后只改变了的几项：键盘进了终端，⌘W 从“关闭标签”换到终端那条上，灰着的亮起来；别的不动。
func TestMenuFollowsState(t *testing.T) {
	a := Blank()
	r := repo.New("/x/alpha")
	a.Ws.WsPath, a.Ws.Repos = "/x", []*Repo{r}
	a.Term().CurTermTab(r)
	a.W.HasMenu = true
	old := mygo.App.Menu()
	t.Cleanup(func() { mygo.App.SetMenu(old) })
	a.menuBuilt(a.menuSignature()) // SyncMenu 建的那样；程序坞的菜单要主线程，测试里没有
	mygo.App.SetMenu(a.BuildMenu())
	bar := mygo.App.Menu()
	item := func(id string) *mygo.MenuItem {
		it := bar.ItemByID(id)
		if it == nil {
			t.Fatalf("菜单里没有 %s", id)
		}
		return it
	}
	check := func(when, id string, gray bool, accel string) {
		t.Helper()
		if it := item(id); it.Disabled != gray || it.Accelerator != accel {
			t.Errorf("%s：%s 灰着 %v、写着 %q，应为 %v、%q", when, id, it.Disabled, it.Accelerator, gray, accel)
		}
	}
	check("一开始", "file.close", false, "Cmd+W")
	check("一开始", "term.closePane", false, "")
	check("一开始", "diff.unified", true, "")
	a.Ws.Term.focused = true
	a.SyncMenu()
	check("键盘在终端里", "file.close", false, "")
	check("键盘在终端里", "term.closePane", false, "Cmd+W")
	a.Ws.Term.focused = false
	a.Ws.Editor.Docs = []*docs.Doc{{Kind: docs.Diff, Document: &docs.Document{}}}
	a.EndFrame()
	check("Diff 标签", "file.close", false, "Cmd+W")
	check("Diff 标签", "diff.unified", false, "Cmd+Ctrl+L")
	if mygo.App.Menu() != bar {
		t.Error("只是灰和键变了，不该重建整个菜单")
	}
}

// 设置、关于窗口在前面时，"关闭标签"和它的键关的是那个窗口，不是后面工作台窗口里的标签；键盘之前在终端里（⌘W 写在终端那条上）
// 也一样。工作台窗口在前面、没有窗口在前面时照旧；别的菜单项、点的终端那条不变。
func TestCloseFrontWindow(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a, b := h.w.Apps[0], h.w.Open(ws[1], nil)
	a.W.Win, b.W.Win = new(mygo.Window), new(mygo.Window)
	other := new(mygo.Window) // 设置、关于
	tab, pane, all, whole := Find("file.close"), Find("term.closePane"), Find("file.closeAll"), Find("file.closeWindow")
	for _, c := range []struct {
		name  string
		cmd   *Command
		win   *mygo.Window
		keyed bool
		want  bool
	}{
		{"设置里按 ⌘W", tab, other, true, true}, {"设置里点关闭标签", tab, other, false, true},
		{"设置里按 ⌘W，写在终端那条上", pane, other, true, true}, {"设置里点关闭终端", pane, other, false, false},
		{"设置里按 ⇧⌘W", whole, other, true, true}, {"设置里点关闭窗口", whole, other, false, true}, {"设置里点关闭全部", all, other, false, false},
		{"前台的工作台窗口", tab, b.W.Win, true, false}, {"另一个工作台窗口", tab, a.W.Win, true, false}, {"没有窗口在前面", tab, nil, true, false},
	} {
		if got := b.closesFront(c.cmd, c.win, c.keyed); got != c.want {
			t.Errorf("%s：关前面的窗口 %v，应为 %v", c.name, got, c.want)
		}
	}
	saved := Find("file.closeSaved")
	for _, c := range []struct {
		name string
		cmd  *Command
		win  *mygo.Window
		want bool
	}{
		{"设置、关于里点关闭全部", all, other, true}, {"设置、关于里按 ⌥⌘W", saved, other, true}, {"设置、关于里按 ⌘W", tab, other, false},
		{"工作台窗口", all, b.W.Win, false}, {"没有窗口在前面", saved, nil, false},
	} {
		if got := b.tabsBehind(c.cmd, c.win); got != c.want {
			t.Errorf("%s：不动后面的标签 %v，应为 %v", c.name, got, c.want)
		}
	}
}

// 菜单栏归最后到前台的工作台窗口，设置窗口跟着的可能是另一个：用户去了设置窗口，它的菜单也不写编辑器、终端的键，⌘W 写在“关闭标签”上。
func TestMenuKeysInSettings(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a, b := h.w.Apps[0], h.w.Open(ws[1], nil)
	b.Term().CurTermTab(b.Ws.Repos[0])
	b.Ws.Editor.Docs, b.Ws.Editor.Sel = []*docs.Doc{{Kind: docs.File, Document: &docs.Document{}}}, 0
	b.Ws.Term.focused = true
	check := func(when, id string, want bool) {
		t.Helper()
		if got := b.keyInMenu(Find(id)); got != want {
			t.Errorf("%s：%s 写着键 %v，应为 %v", when, id, got, want)
		}
	}
	check("键盘在终端里", "term.closePane", true)
	check("键盘在终端里", "file.close", false)
	check("键盘在终端里", "file.closeWindow", true)
	check("键盘在终端里", "file.closeSaved", true)
	a.Win().AtSettings(true)
	for _, id := range []string{"term.closePane", "term.splitRight", "term.clear", "edit.find", "file.closeAll", "file.closeSaved"} {
		check("在设置窗口里", id, false)
	}
	check("在设置窗口里", "file.close", true)
	check("在设置窗口里", "file.closeWindow", true)
	a.Win().AtSettings(false)
	check("回来了", "term.closePane", true)
	check("回来了", "file.closeSaved", true)
}

// 灰着的菜单项不写键，按键就到窗口根上：能说原因的说，说不出的也算接了（⌥J 不在文件里打出 ∆、⌃- 不交给 shell）；
// 不归菜单栏的键照常往下走。
func TestPressGrayKey(t *testing.T) {
	a := Blank()
	r := repo.New("/x/alpha")
	a.Ws.WsPath, a.Ws.Repos = "/x", []*Repo{r}
	a.Ws.Editor.Docs = []*docs.Doc{{Kind: docs.File, Document: &docs.Document{}}}
	for _, id := range []string{"diff.nextFile", "nav.back", "file.save"} {
		c := Find(id)
		if a.CanRun(c) || a.RunKey(c.Mods, c.Key) {
			t.Fatalf("%s 现在不该能做", id)
		}
		for _, inTerm := range []bool{false, true} {
			a.Ws.Term.focused = inTerm
			if !a.PressKey(c.Mods, c.Key) {
				t.Errorf("按了 %s（键盘在终端里 %v）没接住", c.Keys(), inTerm)
			}
		}
		a.Ws.Term.focused = false
	}
	if c := Find("edit.goToLine"); a.CanRun(c) || a.PressKey(c.Mods, c.Key) {
		t.Errorf("没有编辑器时 %s 该往下走", c.Keys())
	}
	pull := Find("git.pull")
	old := pull.Why
	t.Cleanup(func() { pull.Why = old })
	on := pull.Enabled
	t.Cleanup(func() { pull.Enabled = on })
	pull.Enabled, pull.Why = nil, func(*App) string { return "没有上游" }
	a.TakeSaid()
	if !a.PressKey(pull.Mods, pull.Key) || a.TakeSaid().Text != "没有上游" {
		t.Error("按了灰着的“拉取”的键没说为什么")
	}
}

// 菜单栏等窗口画出第一帧再建：画出来以前的一跳不建，画出来了（Ready）归它管的窗口要一跳去建，之后回到前台不重建；
// 不归它管的窗口画出来了不用为菜单栏再跳一次；一直不报第一帧的最多等 MenuWait。没有注册表的（只有一个窗口的测试）不等。
func TestMenuWaitsForFirstFrame(t *testing.T) {
	if Blank().menuWaits() {
		t.Error("没有注册表的窗口不该等第一帧")
	}
	ws, _ := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.idle()
	a.W.HasMenu, b.W.HasMenu = true, true
	beats := map[*App]int{}
	for _, o := range []*App{a, b} {
		post := o.W.Update
		o.W.Update = func(fn func()) { beats[o]++; post(fn) }
	}
	if !a.menuWaits() || !b.menuWaits() {
		t.Fatalf("还没画出第一帧：菜单栏该等着（甲 %v、乙 %v）", a.menuWaits(), b.menuWaits())
	}
	set := 0 // 换了几次菜单栏
	b.W.Proc.SetMenus = func(bar, dock *mygo.Menu) {
		if bar == nil || dock == nil {
			t.Error("换上的菜单栏、程序坞菜单是空的")
		}
		set++
	}
	b.SyncMenu() // 乙在前台、归它管，还等着：不建
	if set != 0 || b.Ws.menu.items != nil {
		t.Errorf("没画出第一帧就建了菜单栏：换了 %d 次", set)
	}
	h.w.Ready(a) // 甲不在前台：不等了，也不用为菜单栏跳
	h.q.Drain()
	if a.menuWaits() || beats[a] != 0 {
		t.Errorf("甲画出第一帧：等着 %v、多跳了 %d 次", a.menuWaits(), beats[a])
	}
	h.w.Ready(b)
	h.w.Ready(b) // 只算一次
	h.q.Drain()
	if b.menuWaits() || beats[b] != 1 {
		t.Errorf("乙画出第一帧：等着 %v、跳了 %d 次，应为不等、1 次", b.menuWaits(), beats[b])
	}
	b.SyncMenu()
	if set != 1 || b.Ws.menu.items == nil {
		t.Errorf("画出第一帧以后的一跳该建菜单栏：换了 %d 次", set)
	}
	h.w.Focus(b) // 从别的应用切回来：自己建的、样子没变，不重建
	b.SyncMenu()
	b.SyncMenu()
	if set != 1 {
		t.Errorf("回到前台、样子没变：菜单栏换了 %d 次，应为 1 次", set)
	}
	b.W.Lay.Sidebar = !b.W.Lay.Sidebar // 勾选项变了
	b.SyncMenu()
	if set != 2 {
		t.Errorf("勾选项变了：菜单栏换了 %d 次，应为 2 次", set)
	}

	c := h.w.Open("", b) // 一直不报第一帧的：到了前台也等着，最多等 MenuWait
	c.W.HasMenu, c.W.Proc.MenuWait = true, time.Millisecond
	cset := 0
	c.W.Proc.SetMenus = func(bar, dock *mygo.Menu) { cset++ }
	h.w.Focus(c)
	c.SyncMenu()
	c.SyncMenu() // 只约一次
	if !c.menuWaits() || cset != 0 {
		t.Errorf("新窗口没画出第一帧：等着 %v、菜单栏换了 %d 次", c.menuWaits(), cset)
	}
	h.wait("菜单栏不再等第一帧", func() bool { return !c.menuWaits() })
	c.SyncMenu()
	if cset != 1 {
		t.Errorf("等够了该建菜单栏：换了 %d 次", cset)
	}

	d := h.w.Open("", c) // 没画出第一帧就关了的：不留在等着的表里，约好的计时器收掉
	d.W.HasMenu, d.W.Proc.MenuWait = true, time.Hour
	d.SyncMenu()
	if h.w.frames[d] == nil {
		t.Fatal("等着第一帧的窗口该约好最多等多久")
	}
	h.close(d)
	if len(h.w.frames) != 0 {
		t.Errorf("等第一帧的表里还有 %d 个窗口", len(h.w.frames))
	}
}
