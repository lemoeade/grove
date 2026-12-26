package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

func repoRoots(a *App) []string {
	var roots []string
	for _, r := range a.Ws.Repos {
		roots = append(roots, r.Root)
	}
	return roots
}

// 换工作区：会话（标签、加进来的仓库）按工作区记、换回来放回去；开着的设置窗口留着；最近的工作区；文件夹当工作区；打不开的报错、不动现在的。
func TestSwitchWorkspace(t *testing.T) {
	ra, rb, rx := testutil.NewRepo(t, "a"), testutil.NewRepo(t, "b"), testutil.NewRepo(t, "x")
	for _, r := range []*testutil.Repo{ra, rb, rx} {
		r.Write("README.md", r.Root+"\n")
		r.Commit("一")
	}
	wsA, wsB := testutil.NamedWorkspace(t, "甲", ra.Root), testutil.NamedWorkspace(t, "乙", rb.Root)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, wsA, stateDir)
	a.Start()
	wait("甲的状态", func() bool { return idle(a.Ws.Repos[0])() })
	if err := a.Repos().AddRepoDir(rx.Root); err != nil {
		t.Fatal(err)
	}
	xr := testutil.RealPath(t, rx.Root) // 加进来的仓库记的是 git 报的根（解开符号链接）
	a.Ed().OpenFile(a.Ws.Repos[0], "README.md", true)
	wait("README 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && d.Buf != nil })
	if !slices.Equal(a.W.Shared.RecentWs, []string{wsA}) || a.Space().RecentWorkspaces() != nil {
		t.Fatalf("最近的工作区：%v / %v", a.W.Shared.RecentWs, a.Space().RecentWorkspaces())
	}

	// 没有要问的：直接换。设置窗口换工作区不关，导出 / 导入的面板还要挂在它上面（只比指针）
	settingsWin := new(mygo.Window)
	a.W.Main.SettingsWin = settingsWin
	a.Space().OpenWorkspace(wsB)
	if a.W.Main.SettingsWin != settingsWin {
		t.Errorf("换工作区丢了设置窗口：%p", a.W.Main.SettingsWin)
	}
	if a.Ws.Quit.Leave != nil || a.Ws.WsPath != wsB || a.Ws.WsName() != "乙" || !slices.Equal(repoRoots(a), []string{rb.Root}) || len(a.Ws.Editor.Docs) != 0 {
		t.Fatalf("换到乙：leave=%+v ws=%s repos=%v docs=%d", a.Ws.Quit.Leave, a.Ws.WsPath, repoRoots(a), len(a.Ws.Editor.Docs))
	}
	if a.Ws.saying.Text != "已打开工作区 乙" || len(a.Ws.Added) != 0 {
		t.Errorf("toast=%q added=%v", a.Ws.saying.Text, a.Ws.Added)
	}
	if !slices.Equal(a.W.Shared.RecentWs, []string{wsB, wsA}) || !slices.Equal(a.Space().RecentWorkspaces(), []RecentWorkspace{{Path: wsA}}) {
		t.Errorf("最近的工作区：%v / %v", a.W.Shared.RecentWs, a.Space().RecentWorkspaces())
	}
	st, err := loadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if s := st.Sessions[wsA]; len(st.Added) != 0 || s == nil || !slices.Equal(s.Added, []string{xr}) || len(s.Tabs) != 1 {
		t.Errorf("甲的会话没按工作区存：顶层 added=%v 会话=%+v", st.Added, s)
	}
	wait("乙的状态", func() bool { return idle(a.Ws.Repos[0])() })

	// 换回甲：加进来的仓库和标签都回来
	a.Space().OpenWorkspace(wsA)
	if !slices.Equal(repoRoots(a), []string{ra.Root, xr}) || !slices.Equal(a.Ws.Added, []string{xr}) {
		t.Fatalf("换回甲：repos=%v added=%v", repoRoots(a), a.Ws.Added)
	}
	wait("甲的标签", func() bool { d := a.Ed().CurrentDoc(); return d != nil && d.Buf != nil })
	if d := a.Ed().CurrentDoc(); d.Abs != filepath.Join(ra.Root, "README.md") {
		t.Errorf("标签：%s", d.Abs)
	}
	a.Space().OpenWorkspace(wsA)
	if a.Ws.saying.Text != "已经开着工作区 甲" {
		t.Errorf("再开同一个：%q", a.Ws.saying.Text)
	}

	// 文件夹：是仓库就是它自己；不是就找下面一层
	wait("甲的状态", func() bool { return idle(a.Ws.Repos[0])() && idle(a.Ws.Repos[1])() })
	a.Space().OpenWorkspace(rb.Root)
	if a.Ws.WsName() != "b" || !slices.Equal(repoRoots(a), []string{testutil.RealPath(t, rb.Root)}) {
		t.Errorf("仓库目录：%s %v", a.Ws.WsName(), repoRoots(a))
	}
	wait("b 的状态", func() bool { return idle(a.Ws.Repos[0])() })
	parent := filepath.Dir(rx.Root)
	os.MkdirAll(filepath.Join(parent, ".hidden", ".git"), 0o755)
	a.Space().OpenWorkspace(parent)
	if !slices.Equal(repoRoots(a), []string{rx.Root}) {
		t.Errorf("下面一层的仓库：%v", repoRoots(a))
	}
	wait("x 的状态", func() bool { return idle(a.Ws.Repos[0])() })

	// 不是仓库、下面一层也没有仓库：当普通文件夹打开
	empty := t.TempDir()
	a.W.Shared.RecentWs = append(a.W.Shared.RecentWs, filepath.Join(empty, "没有了.code-workspace"))
	if !slices.Contains(a.Space().RecentWorkspaces(), RecentWorkspace{Path: filepath.Join(empty, "没有了.code-workspace"), Gone: true}) {
		t.Errorf("磁盘上没有的该标着：%+v", a.Space().RecentWorkspaces())
	}
	a.Space().OpenWorkspace(empty)
	if a.Win().Alerting() != nil || a.Ws.WsPath != empty || !slices.Equal(repoRoots(a), []string{empty}) {
		t.Fatalf("普通文件夹：alert=%v %q ws=%s repos=%v", a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Ws.WsPath, repoRoots(a))
	}
	wait("普通文件夹的状态", func() bool { return idle(a.Ws.Repos[0])() })
	if !a.Ws.Repos[0].Plain || a.Ws.Repos[0].Err != nil {
		t.Errorf("普通文件夹：plain=%v err=%v", a.Ws.Repos[0].Plain, a.Ws.Repos[0].Err)
	}

	// 打不开的：报错，说是找不到，还在原来的工作区；多半是硬盘没接上，最近的里面照样留着它
	gone := filepath.Join(empty, "没有了")
	a.W.Shared.RecentWs = append(a.W.Shared.RecentWs, gone)
	a.Space().OpenWorkspace(gone)
	if a.Win().Alerting() == nil || !strings.HasPrefix(a.Win().AlertShown().Msg, "找不到 "+files.Tilde(gone)+"，硬盘可能没有接上") ||
		a.Ws.WsPath != empty || !slices.Contains(a.W.Shared.RecentWs, gone) {
		t.Errorf("没有的目录：alert=%v %q ws=%s recent=%v", a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Ws.WsPath, a.W.Shared.RecentWs)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 清除：提示上能撤销，撤销之前又打开过的排在前面
	old := slices.Clone(a.W.Shared.RecentWs)
	a.Space().ClearRecentWs()
	undo := a.Ws.saying
	if undo.Text != "已清除最近工作区" || undo.Action != "撤销" || len(a.W.Shared.RecentWs) != 0 {
		t.Errorf("清除后的提示：%+v，还有 %v", undo, a.W.Shared.RecentWs)
	}
	a.W.Shared.RecentWs = []string{"/又开的", old[1]}
	undo.Run()
	if want := []string{"/又开的", old[1], old[0]}; !slices.Equal(a.W.Shared.RecentWs[:3], want) || len(a.W.Shared.RecentWs) != len(old)+1 {
		t.Errorf("撤销清除：%v，原来 %v", a.W.Shared.RecentWs, old)
	}
	a.Space().ClearRecentWs()
	if len(a.W.Shared.RecentWs) != 0 || a.Space().RecentWorkspaces() != nil {
		t.Errorf("清除后：%v", a.W.Shared.RecentWs)
	}
	if st, _ := loadState(stateDir); len(st.RecentWs) != 0 {
		t.Errorf("清除后 state.json 里还有：%v", st.RecentWs)
	}

	// 没给工作区：开最近的
	a.Space().OpenWorkspace(wsB)
	flushDir(stateDir)
	b, err := New("", stateDir)
	if err != nil || b.Ws.WsPath != wsB {
		t.Errorf("没给工作区应开最近的乙：%v %v", b, err)
	}
	b.Close()
}

// 老版本的 state.json：加进来、移除的仓库在顶层，不分工作区。归给第一个打开的工作区，存的时候挪进它的会话。
func TestLegacyAddedHidden(t *testing.T) {
	ra, rb, rx := testutil.NewRepo(t, "a"), testutil.NewRepo(t, "b"), testutil.NewRepo(t, "x")
	ws := testutil.NamedWorkspace(t, "甲", ra.Root, rb.Root)
	stateDir := t.TempDir()
	old := `{"version":3,"added":["` + rx.Root + `"],"hidden":["` + rb.Root + `"],"sessions":{"` + ws + `":{"active":-1,"repo":"` + ra.Root + `"}}}`
	if err := os.WriteFile(filepath.Join(stateDir, workspace.StateFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _ := newTestAppIn(t, ws, stateDir)
	if !slices.Equal(repoRoots(a), []string{ra.Root, rx.Root}) {
		t.Fatalf("旧的 added / hidden 没用上：%v", repoRoots(a))
	}
	a.Flush()
	st, _ := loadState(stateDir)
	if s := st.Sessions[ws]; len(st.Added)+len(st.Hidden) != 0 || !slices.Equal(s.Added, []string{rx.Root}) || !slices.Equal(s.Hidden, []string{rb.Root}) {
		t.Errorf("没挪进会话：顶层 %v %v，会话 %+v", st.Added, st.Hidden, s)
	}
}

// 退出和换工作区前问：没保存的文件（取消 / 不保存 / 全部保存）、在跑的 git 写命令（中断）。
func TestLeave(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	rb := testutil.NewRepo(t, "b")
	rb.Write("b.txt", "b\n")
	rb.Commit("b")
	wsB := testutil.NamedWorkspace(t, "乙", rb.Root)
	a, wait := newTestApp(t, ws)
	a.W.Shared.Settings.NoKeepUnsaved = true // 没保存的要问
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && d.Buf != nil })
	d := a.Ed().CurrentDoc()
	d.Buf.Set("改了\n")

	// 退出：取消
	a.Space().RequestLeave("")
	title, msg, buttons := a.Space().LeaveQuestion()
	if !a.Win().Shown(a.Ws.Quit.Leave) || a.Ws.Quit.Leave.Step != LeaveDirty || title != "退出前保存 a.txt？" || msg != "不保存的话这些改动就丢了。" ||
		!slices.Equal(buttons, []string{"取消", "不保存退出", "保存并退出"}) {
		t.Fatalf("没保存的文件：%+v %q %q %q", a.Ws.Quit.Leave, title, msg, buttons)
	}
	a.Space().LeaveAnswer(0)
	if a.Ws.Quit.Leave != nil || a.Ws.Quit.Force {
		t.Fatalf("取消了还要退出：%+v %v", a.Ws.Quit.Leave, a.Ws.Quit.Force)
	}

	// 没回答又来一次（换工作区还在问时按 ⌘Q）：换成这一次的，旧的对话框收掉；取消以后一个也不剩
	a.Space().RequestLeave(wsB)
	first := a.Ws.Quit.Leave
	a.Space().RequestLeave("")
	if n := len(a.Win().Dialogs()); n != 1 || a.Win().Shown(first) || a.Ws.Quit.Leave.To != "" {
		t.Fatalf("第二次请求后：%d 个对话框，旧的还在 %v，%+v", n, a.Win().Shown(first), a.Ws.Quit.Leave)
	}
	a.Space().LeaveAnswer(0)
	if n := len(a.Win().Dialogs()); n != 0 || a.Ws.Quit.Leave != nil {
		t.Fatalf("取消后还剩 %d 个对话框：%+v", n, a.Win().Dialogs())
	}

	// 换工作区：先问文件；全部保存了再问在跑的命令；中断了等它结束再换
	slowOp(a, r)
	a.Space().RequestLeave(wsB)
	if _, _, buttons := a.Space().LeaveQuestion(); !slices.Equal(buttons, []string{"取消", "不保存并切换", "保存并切换"}) {
		t.Fatalf("换工作区的按钮：%q", buttons)
	}
	a.Space().LeaveAnswer(2)
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "改了\n" {
		t.Errorf("全部保存没存上：%q", got)
	}
	title, msg, buttons = a.Space().LeaveQuestion()
	if a.Ws.Quit.Leave == nil || a.Ws.Quit.Leave.Step != LeaveWrites || title != "中断 git 命令再切换？" || !strings.HasPrefix(msg, "demo：慢命令 还没跑完") ||
		!slices.Equal(buttons, []string{"取消", "中断并切换"}) {
		t.Fatalf("在跑的命令：%+v %q %q %q", a.Ws.Quit.Leave, title, msg, buttons)
	}
	a.Space().LeaveAnswer(1)
	if a.Ws.Quit.Leave == nil || !a.Ws.Quit.Leave.Waiting || a.Ws.WsPath == wsB {
		t.Fatalf("应等命令结束：%+v", a.Ws.Quit.Leave)
	}
	a.Space().RequestLeave("") // 等的时候再按退出：不打断
	wait("中断后换到乙", func() bool { return a.Ws.WsPath == wsB })
	if a.Ws.Quit.Leave != nil || len(a.Ws.Editor.Docs) != 0 || !strings.Contains(a.W.Output[len(a.W.Output)-1].Text, "已取消：慢命令") {
		t.Errorf("换过去之后：leave=%+v docs=%d", a.Ws.Quit.Leave, len(a.Ws.Editor.Docs))
	}

	// 什么都没有：直接退出
	a.Space().RequestLeave("")
	if a.Ws.Quit.Leave != nil || !a.Ws.Quit.Force {
		t.Errorf("没有要问的应直接退出：%+v %v", a.Ws.Quit.Leave, a.Ws.Quit.Force)
	}
	wait("乙的状态", func() bool { return idle(a.Ws.Repos[0])() })
}

// 一次交进来好几个不在列表里的仓库和一个文件（命令行、拖进窗口）：文件开标签；仓库问一次，几个一起加，问之前不加。
func TestOpenArgsMany(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	r1, r2 := testutil.NewRepo(t, "one"), testutil.NewRepo(t, "two")
	for _, r := range []*testutil.Repo{r1, r2} {
		r.Write("f.txt", "f\n")
		r.Commit("f")
	}
	a, _ := newTestApp(t, ws)
	a.Space().OpenArgs([]string{r1.Root, r2.Root, filepath.Join(root, "a.txt")}, "")
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "添加 2 个仓库" || !strings.Contains(a.Win().Confirming().Message, testutil.RealPath(t, r1.Root)) || !strings.Contains(a.Win().Confirming().Message, testutil.RealPath(t, r2.Root)) {
		t.Fatalf("应一起问：%+v", a.Win().Confirming())
	}
	if d := a.Ed().CurrentDoc(); d == nil || d.Rel != "a.txt" || a.Ed().RepoOf(d) != a.Ws.Repos[0] || len(a.Ws.Repos) != 1 {
		t.Fatalf("问之前：标签 %+v，%d 个仓库", d, len(a.Ws.Repos))
	}
	a.Win().Accept()
	if len(a.Ws.Repos) != 3 || len(a.Ws.Added) != 2 {
		t.Errorf("没都加进来：%v %v", repoRoots(a), a.Ws.Added)
	}
}

// 没有最近的工作区（第一次用）开空工作区：没有仓库、不记进最近的，终端在家目录（不在仓库列表里）、添加仓库是灰的；
// 老版本顶层加进来的仓库不进空工作区，留给下一个打开的。空工作区里打开目录就是换到那个工作区。
// 最近的都打不开也是空工作区，toast 说一声（Greet 不盖掉它）。
func TestStartEmpty(t *testing.T) {
	ra, rx := testutil.NewRepo(t, "a"), testutil.NewRepo(t, "x")
	stateDir := t.TempDir()
	if err := workspace.SaveState(stateDir, workspace.State{Added: []string{rx.Root}}); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestAppIn(t, "", stateDir)
	t.Cleanup(a.Close)
	a.Start()
	if a.Ws.WsPath != "" || len(a.Ws.Repos) != 0 || a.Ws.saying.Text != "" {
		t.Fatalf("应是空工作区：ws=%q repos=%v toast=%q", a.Ws.WsPath, repoRoots(a), a.Ws.saying.Text)
	}
	home, _ := os.UserHomeDir()
	if r := a.Term().TermRepo(); r.Root != home || r.Name != "~" || slices.Contains(a.Ws.Repos, r) || a.Term().TermRepo() != r {
		t.Errorf("终端应在家目录、不在列表里：%+v", r)
	}
	if a.CanRun(Find("repo.add")) || !a.CanRun(Find("term.new")) || !a.CanRun(Find("file.openFolder")) {
		t.Error("空工作区：添加仓库应是灰的，新建终端、打开文件夹不是")
	}
	st, _ := loadState(stateDir)
	if len(st.RecentWs) != 0 || len(st.Sessions) != 0 || !slices.Equal(st.Added, []string{rx.Root}) {
		t.Errorf("空工作区存的：recent=%v sessions=%v added=%v", st.RecentWs, st.Sessions, st.Added)
	}

	a.Space().OpenArg(ra.Root)
	if a.Win().Confirming() != nil || a.Ws.WsPath != ra.Root || len(a.Ws.Repos) != 2 || !slices.Contains(repoRoots(a), rx.Root) {
		t.Fatalf("打开目录应换过去：confirm=%v ws=%q repos=%v", a.Win().Confirming(), a.Ws.WsPath, repoRoots(a))
	}
	wait("仓库读完", func() bool { return idle(a.Ws.Repos[0])() && idle(a.Ws.Repos[1])() })
	a.Flush()
	st, _ = loadState(stateDir)
	if s := st.Sessions[ra.Root]; len(st.Added) != 0 || s == nil || !slices.Equal(s.Added, []string{rx.Root}) || !slices.Equal(st.RecentWs, []string{ra.Root}) {
		t.Errorf("换过去以后：顶层 %v，会话 %+v，最近 %v", st.Added, s, st.RecentWs)
	}

	gone := filepath.Join(t.TempDir(), "没有了")
	stateDir = t.TempDir()
	if err := workspace.SaveState(stateDir, workspace.State{Shared: &workspace.Shared{RecentWs: []string{gone}}}); err != nil {
		t.Fatal(err)
	}
	b, _ := newTestAppIn(t, "", stateDir)
	t.Cleanup(b.Close)
	b.Space().Greet("9.9.9")
	if b.Ws.WsPath != "" || len(b.Ws.Repos) != 0 || b.Ws.saying.Text != "最近的工作区都打不开了" {
		t.Errorf("最近的都打不开：ws=%q repos=%v toast=%q", b.Ws.WsPath, repoRoots(b), b.Ws.saying.Text)
	}
}

// 布局按工作区记：甲、乙各开各的三栏和宽度，切回来是自己的；没记过的工作区接着用最近的；
// 禅模式里换走记的是进之前的；存盘时会话里各是各的，顶层是最近的。
func TestPanelsPerWorkspace(t *testing.T) {
	ra, rb := testutil.NewRepo(t, "a"), testutil.NewRepo(t, "b")
	for _, r := range []*testutil.Repo{ra, rb} {
		r.Write("README.md", r.Root+"\n")
		r.Commit("一")
	}
	wsA, wsB := testutil.NamedWorkspace(t, "甲", ra.Root), testutil.NamedWorkspace(t, "乙", rb.Root)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, wsA, stateDir)
	a.Start()
	wait("甲的状态", func() bool { return idle(a.Ws.Repos[0])() })
	a.W.Lay.BottomBar, a.W.Lay.SidebarW, a.W.Lay.Diff, a.W.Lay.SidebarMode = true, 400, workspace.DiffUnified, workspace.ModeGit

	// 乙没记过：接着用甲的
	a.Space().OpenWorkspace(wsB)
	if a.Ws.WsPath != wsB || a.W.Lay.RightBar || a.W.Lay.SidebarW != 400 || a.W.Lay.Diff != workspace.DiffUnified || a.W.Lay.SidebarMode != workspace.ModeGit {
		t.Fatalf("乙没接着用最近的：%+v", a.keptPanels())
	}
	wait("乙的状态", func() bool { return idle(a.Ws.Repos[0])() })
	a.W.Lay.RightBar, a.W.Lay.BottomBar, a.W.Lay.SidebarW, a.W.Lay.Diff, a.W.Lay.HistAll = true, false, 300, workspace.DiffAuto, true
	a.W.Lay.SidebarMode, a.W.Lay.BottomH = workspace.ModeFiles, 500

	a.Space().OpenWorkspace(wsA)
	if p := a.keptPanels(); p.RightBar || !p.BottomBar || p.SidebarW != 400 || p.Diff != workspace.DiffUnified || p.SidebarMode != workspace.ModeGit || p.HistAll || p.BottomH != 0 {
		t.Fatalf("回到甲不是甲的：%+v", p)
	}
	wait("甲的状态", func() bool { return idle(a.Ws.Repos[0])() })

	// 禅模式里换走：甲记的是进之前的三个面板
	a.Win().ToggleZen()
	a.Space().OpenWorkspace(wsB)
	if p := a.keptPanels(); a.Ws.Zen.On || !p.RightBar || p.BottomBar || !p.Sidebar || p.SidebarW != 300 || p.Diff == workspace.DiffUnified || !p.HistAll || p.BottomH != 500 {
		t.Fatalf("回到乙不是乙的：zen=%v %+v", a.Ws.Zen.On, p)
	}
	wait("乙的状态", func() bool { return idle(a.Ws.Repos[0])() })
	a.Flush()
	st, err := loadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	pa, pb := st.Sessions[wsA].Panels, st.Sessions[wsB].Panels
	if pa == nil || !pa.Sidebar || pa.RightBar || !pa.BottomBar || pa.SidebarW != 400 {
		t.Errorf("甲存的：%+v", pa)
	}
	if pb == nil || pb.SidebarW != 300 || !pb.HistAll || st.SidebarW != 300 || !st.HistAll || st.BottomH != 500 {
		t.Errorf("乙存的：%+v，顶层 %v %v", pb, st.SidebarW, st.HistAll)
	}

	// 不合理的值换回默认
	bad := workspace.Panels{Sidebar: true, SidebarMode: "x", SidebarW: 5, RightW: 2000, TermW: 300}
	bad.Clamp()
	if bad.SidebarMode != workspace.ModeFiles || bad.SidebarW != 0 || bad.RightW != 0 || bad.TermW != 300 || !bad.Sidebar {
		t.Errorf("没换回默认：%+v", bad)
	}
}

// 中断 git 命令再换工作区（或退出）：早就开着的出错提示（克隆失败之类）不拦着，等完了照样换过去；
// 中断后留下了锁文件（这时才弹的提示）才停下来先让人看。
func TestLeaveWithOldAlert(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	rb := testutil.NewRepo(t, "b")
	rb.Write("b.txt", "b\n")
	rb.Commit("b")
	wsB := testutil.NamedWorkspace(t, "乙", rb.Root)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	// 留下锁文件：停下，不换
	slowOp(a, r)
	a.Space().RequestLeave(wsB)
	a.Space().LeaveAnswer(1)
	if l := a.Ws.Quit.Leave; l == nil || !l.Waiting {
		t.Fatalf("应等命令结束：%+v", l)
	}
	lock := filepath.Join(root, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wait("中断完", func() bool { return a.Ws.Quit.Leave == nil })
	if a.Ws.WsPath == wsB || a.Win().Alerting() == nil || a.Win().Alerting().Title != "取消后留下了锁文件" {
		t.Fatalf("留下锁文件还是换过去了：%s %+v", a.Ws.WsPath, a.Win().Alerting())
	}
	os.Remove(lock)

	// 提示还开着（上面那个），再中断一次：没有新的提示，换过去
	wait("状态", idle(r))
	slowOp(a, r)
	a.Space().RequestLeave(wsB)
	a.Space().LeaveAnswer(1)
	if l := a.Ws.Quit.Leave; l == nil || !l.Waiting {
		t.Fatalf("应等命令结束：%+v", l)
	}
	wait("中断后换到乙", func() bool { return a.Ws.WsPath == wsB })
	wait("乙的状态", func() bool { return idle(a.Ws.Repos[0])() })
}
