package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 终端测试都在 t.TempDir() 的临时仓库里，shell 用 /bin/sh（不读用户的 zsh 配置，起得快）。

// termUI 是终端测试的界面，在终端页；仓库都开始读状态。
func termUI(t *testing.T, ws, stateDir string) (*app.App, *uitest.Tester, func(string, func() bool)) {
	t.Helper()
	a, tt, wait := newUI(t, ws, stateDir)
	uitest.SetBottomTab(a, app.BottomTerminal)
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	return a, tt, wait
}

// readyPane 画一帧（有键盘的那一格在这时才启动 shell）、把键盘给它、等出提示符。
func readyPane(t *testing.T, a *app.App, tt *uitest.Tester) *app.TermPane {
	t.Helper()
	a.Win().RequestTermFocus(nil)
	tt.Frame()
	_, _, p := a.Term().ActivePane()
	if p == nil || uitest.Term(p) == nil {
		t.Fatalf("终端没起来：%+v", p)
	}
	testutil.WaitTermReady(t, tt, uitest.Term(p), 300*time.Millisecond, 15*time.Second)
	tt.Frame()
	return p
}

// typeLine 在有键盘的终端里敲一行、回车，等屏幕上出现 want。
func typeLine(t *testing.T, tt *uitest.Tester, p *app.TermPane, line, want string) {
	t.Helper()
	tt.Type(line)
	tt.Key(0, wui.KeyEnter)
	testutil.WaitTerm(t, tt, uitest.Term(p), want, 15*time.Second)
}

// 懒启动：底栏关着一个 shell 都不起；打开底栏只起当前仓库的；切到别的仓库才起那个仓库的。
func TestTermLazyStart(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := termUI(t, ws, termState(t, false))
	wait("读完状态", uitest.AllLoaded(a))
	for range 5 {
		tt.Frame()
	}
	if n := a.Term().StartedPanes(); n != 0 {
		t.Fatalf("底栏关着起了 %d 个 shell", n)
	}
	a.Exec("view.bottom")
	tt.Frame()
	if n := a.Term().StartedPanes(); n != 1 || uitest.RepoRoot(a.Ws.Current()) != alpha.Root {
		t.Fatalf("打开底栏后起了 %d 个 shell（当前 %s），应只起 alpha 的", n, uitest.RepoName(a.Ws.Current()))
	}
	a.UseRepo(a.RepoFor(beta.Root))
	tt.Frame()
	if n := a.Term().StartedPanes(); n != 2 {
		t.Fatalf("切到 beta 后起了 %d 个 shell，应为 2", n)
	}
	mustText(t, tt, "beta") // 仓库名写在终端标签前面，标签上不写
	if tt.HasText("终端 · beta") {
		t.Error("标签上还写着仓库名")
	}
}

// 多个终端标签：⌃⇧` 新建、点标签切换、⇧⌘] / ⇧⌘[ 轮换、双击改名（Esc 不改、回车改）；名字、顺序和目录记进会话，
// 重开窗口时标签按原样回来，shell 还是到显示时才起。
func TestTermTabs(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.Mkdir(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := termState(t, true)
	a, tt, wait := termUI(t, ws, state)
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	p1 := readyPane(t, a, tt)
	mustText(t, tt, "终端")

	tt.Key(wui.Ctrl|wui.Shift, wui.KeyBackquote)
	tt.Frame()
	if len(uitest.TermTabs(r)) != 2 || uitest.TermSel(r) != 1 {
		t.Fatalf("⌃⇧` 之后 %d 个标签、当前第 %d 个", len(uitest.TermTabs(r)), uitest.TermSel(r))
	}
	mustText(t, tt, "终端 2")
	p2 := readyPane(t, a, tt)
	if p2 == p1 {
		t.Fatal("新标签用的还是第一个终端")
	}
	typeLine(t, tt, p2, "cd docs && echo 二号", "\n二号")
	if strings.Contains(uitest.Term(p1).Text(), "二号") {
		t.Fatal("敲进了第一个标签")
	}

	mustClick(t, tt, "终端")
	if uitest.TermSel(r) != 0 {
		t.Fatalf("点第一个标签后当前是第 %d 个", uitest.TermSel(r))
	}
	readyPane(t, a, tt)
	tt.Key(wui.Cmd|wui.Shift, wui.KeyBracketRight) // 终端视图的 OnKey 交给命令
	wait("下一个终端标签", func() bool { return uitest.TermSel(r) == 1 })
	tt.Frame()
	tt.Key(wui.Cmd|wui.Shift, wui.KeyBracketLeft)
	wait("上一个终端标签", func() bool { return uitest.TermSel(r) == 0 })

	// 双击"终端 2"改名：Esc 不改
	at, ok := tt.Find("终端 2")
	if !ok {
		t.Fatalf("找不到终端 2；texts=%q", tt.Texts())
	}
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.Frame()
	if a.Term().TermRenaming(uitest.TermTabs(r)[1]) == nil || !tt.Focused("终端标签的名字") {
		t.Fatalf("双击没进改名：rename=%+v", uitest.TermRename(a))
	}
	tt.Type("不要")
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.TermRename(a) != nil || uitest.TermName(uitest.TermTabs(r)[1]) != "" {
		t.Fatalf("Esc 之后名字是 %q", uitest.TermName(uitest.TermTabs(r)[1]))
	}
	// 右键 → 重命名…，回车改
	if err := tt.RightClick("终端 2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := chooseMenu(t, tt, "重命名…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("构建")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.TermName(uitest.TermTabs(r)[1]) != "构建" || !tt.HasText("构建") {
		t.Fatalf("改名后是 %q", uitest.TermName(uitest.TermTabs(r)[1]))
	}
	// 右键 → 向左移：顺序换了，当前跟着走
	mustRightClick(t, tt, "构建", "向左移")
	if a.Term().Label(uitest.TermTabs(r)[0]) != "构建" || uitest.TermSel(r) != 0 {
		t.Fatalf("左移后顺序：%q %q，当前 %d", a.Term().Label(uitest.TermTabs(r)[0]), a.Term().Label(uitest.TermTabs(r)[1]), uitest.TermSel(r))
	}

	// 关窗口：会话里记名字、顺序和 shell 现在的目录（lsof 读的），不记内容。目录按进程号读：先等两个 shell 的都认领到，
	// 没认领到的那一格记的是它起来时的目录
	wait("认领到 shell 的进程号", func() bool { return p1.Job() == "" && p2.Job() == "" })
	a.Term().NoteTermDirs()
	a.Flush()
	st, err := uitest.LoadState(state)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions[ws]
	if s == nil || s.Terms[uitest.RepoRoot(r)] == nil {
		t.Fatalf("会话里没记终端：%+v", s)
	}
	ts := s.Terms[uitest.RepoRoot(r)]
	if len(ts.Tabs) != 2 || ts.Tabs[0].Name != "构建" || ts.Tabs[1].Name != "" || ts.Active != 0 {
		t.Fatalf("记下的终端标签：%+v", ts)
	}
	if testutil.RealPath(t, ts.Tabs[0].Dir) != testutil.RealPath(t, filepath.Join(root, "docs")) || ts.Tabs[1].Dir != "" {
		t.Fatalf("记下的目录：%q %q", ts.Tabs[0].Dir, ts.Tabs[1].Dir)
	}
	a.Close()

	setBar(t, state, false)
	b, tt2, wait2 := termUI(t, ws, state)
	r2 := uitest.Repos(b)[0]
	wait2("git status", uitest.Idle(r2))
	tt2.Frame()
	if got := []string{b.Term().Label(b.Term().TermTabs(r2)[0]), b.Term().Label(b.Term().TermTabs(r2)[1])}; !slices.Equal(got, []string{"构建", "终端"}) { // 没起名的只剩一个：不写编号
		t.Fatalf("重开后的标签：%q", got)
	}
	if n := b.Term().StartedPanes(); n != 0 {
		t.Fatalf("底栏关着，重开后起了 %d 个 shell", n)
	}
	uitest.SetBottomBar(b, true)
	p := readyPane(t, b, tt2)
	typeLine(t, tt2, p, "pwd -P", "\n"+testutil.RealPath(t, filepath.Join(root, "docs")))
	if n := b.Term().StartedPanes(); n != 1 {
		t.Fatalf("只显示了一个标签，却起了 %d 个 shell", n)
	}
}

// 关闭：前台没命令直接关；有命令在跑（sleep）先问，取消不关，确认才关。⌘W 键盘在终端里时关终端、不关编辑器标签。
func TestTermCloseConfirm(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "README.md", true)
	wait("README 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	readyPane(t, a, tt)
	docs := len(uitest.Docs(a))

	tt.Key(wui.Ctrl|wui.Shift, wui.KeyBackquote)
	p := readyPane(t, a, tt)
	wait("认领到 shell 的进程号", func() bool { return p.Job() == "" })
	tt.Key(wui.Cmd, wui.KeyW)
	tt.Frame()
	if a.Win().Confirming() != nil || len(uitest.TermTabs(r)) != 1 {
		t.Fatalf("没命令在跑也问了，或没关：confirm=%v tabs=%d", a.Win().Confirming(), len(uitest.TermTabs(r)))
	}
	if len(uitest.Docs(a)) != docs {
		t.Fatal("键盘在终端里，⌘W 关了编辑器的标签")
	}

	p = readyPane(t, a, tt)
	tt.Type("sleep 30")
	tt.Key(0, wui.KeyEnter)
	wait("sleep 在前台", func() bool { return p.Job() == "sleep" })
	title := "关闭“" + a.Term().Label(uitest.TermTabs(r)[0]) + "”？" // 问的是哪个标签；跑久了它叫 sleep
	tt.Key(wui.Cmd, wui.KeyW)
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText(title) || !tt.HasText("“sleep”还在运行，关掉终端会结束它。") {
		t.Fatalf("没问：confirm=%+v texts=%q", a.Win().Confirming(), tt.Texts())
	}
	mustClick(t, tt, "取消")
	if len(uitest.TermTabs(r)) != 1 || uitest.Term(p) == nil {
		t.Fatal("取消了还是关了")
	}
	// 从列表移除仓库也先问（会结束终端里的命令）
	a.Repos().RemoveRepo(r)
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText("从列表移除 demo？") || !tt.HasText("“sleep”还在运行，关掉终端会结束它。") {
		t.Fatalf("移除仓库没问：confirm=%+v texts=%q", a.Win().Confirming(), tt.Texts())
	}
	mustClick(t, tt, "取消")
	if len(uitest.Repos(a)) != 1 || uitest.Term(p) == nil {
		t.Fatal("取消了还是移除了")
	}
	// 标签上的 × 也问
	mustClick(t, tt, "关闭终端标签")
	if a.Win().Confirming() == nil {
		t.Fatal("点 × 没问")
	}
	mustClick(t, tt, "关闭")
	tt.Frame()
	if len(uitest.TermTabs(r)) != 0 || uitest.Term(p) != nil {
		t.Fatalf("确认后没关：tabs=%d", len(uitest.TermTabs(r)))
	}
	if uitest.BottomBar(a) {
		t.Fatal("最后一个终端关了，底栏没收起")
	}
	// 换到一个终端都关掉了的仓库时才看得到空的底栏
	uitest.SetBottomBar(a, true)
	tt.Frame()
	mustText(t, tt, "没有打开的终端")
	mustClick(t, tt, "新建终端")
	if len(uitest.TermTabs(r)) != 1 {
		t.Fatal("空的底栏里点新建终端没开")
	}
	readyPane(t, a, tt)
}

// 分屏：⌘D 左右、⇧⌘D 上下，新的一格从原来那格 shell 现在的目录起；拖缝改比例、双击回到一半；⌘W 一格一格关，回到单格。
func TestTermSplit(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	p1 := readyPane(t, a, tt)
	wait("认领到 shell 的进程号", func() bool { return p1.Job() == "" })
	typeLine(t, tt, p1, "cd sub && echo 到了", "\n到了")
	tab := a.Term().CurTermTab(r)

	tt.Key(wui.Cmd, wui.KeyD)
	wait("左右分屏", func() bool { return len(tab.Panes()) == 2 })
	if uitest.NodePane(uitest.TermRoot(tab)) != nil || !uitest.NodeRow(uitest.TermRoot(tab)) || uitest.TermActive(tab) == p1 {
		t.Fatalf("分屏的树不对：%+v", uitest.TermRoot(tab))
	}
	p2 := readyPane(t, a, tt)
	typeLine(t, tt, p2, "pwd -P", "\n"+testutil.RealPath(t, filepath.Join(root, "sub")))
	if !tt.HasText("拖动调整分屏大小") {
		t.Fatal("没有分屏的缝")
	}

	// 拖缝：往右 100 点，左边那格变宽
	div, _ := tt.Find("拖动调整分屏大小")
	tt.Press(div.X+div.W/2, div.Y+div.H/2)
	tt.Move(div.X+div.W/2+50, div.Y+div.H/2)
	tt.Move(div.X+div.W/2+100, div.Y+div.H/2)
	tt.Release(div.X+div.W/2+100, div.Y+div.H/2)
	tt.Frame()
	if uitest.NodeRatio(uitest.TermRoot(tab)) <= 0.55 {
		t.Fatalf("拖了缝比例还是 %.2f", uitest.NodeRatio(uitest.TermRoot(tab)))
	}
	if !tt.Focused("Terminal") {
		t.Error("拖缝把键盘从终端拿走了")
	}
	tt.ClickAt(div.X+div.W/2+100, div.Y+div.H/2)
	tt.ClickAt(div.X+div.W/2+100, div.Y+div.H/2)
	tt.Frame()
	if uitest.NodeRatio(uitest.TermRoot(tab)) != 0.5 {
		t.Fatalf("双击缝后比例 %.2f", uitest.NodeRatio(uitest.TermRoot(tab)))
	}

	readyPane(t, a, tt)
	tt.Key(wui.Cmd|wui.Shift, wui.KeyD)
	wait("上下分屏", func() bool { return len(tab.Panes()) == 3 })
	if uitest.NodePane(uitest.NodeB(uitest.TermRoot(tab))) != nil || uitest.NodeRow(uitest.NodeB(uitest.TermRoot(tab))) {
		t.Fatalf("右边那格该上下分开：%+v", uitest.NodeB(uitest.TermRoot(tab)))
	}
	p3 := readyPane(t, a, tt)

	// 分了屏：“更多”里有“关闭这一格”，终端菜单里"关闭这一格"能点；指针所在那格右上角有 ×
	closeActive := func() bool {
		t.Helper()
		mustClick(t, tt, "更多底栏操作")
		defer tt.Key(0, wui.KeyEscape)
		return slices.ContainsFunc(shownMenu(t, tt), func(it string) bool { return strings.Contains(it, "关闭这一格") })
	}
	if !closeActive() {
		t.Fatal("分屏时没有关一格的菜单")
	}
	tt.Frame()
	if tt.HasText("关闭这一格") {
		t.Fatal("指针不在格上时不该有 ×")
	}
	// 最下面那格（右边那半的下半）：点它右上角的 ×
	wait("认领到 shell 的进程号", func() bool { return p3.Job() == "" })
	div, _ = tt.Find("拖动调整分屏大小")
	tt.Move(div.X+80, div.Y+div.H/2+20) // 它的头两行：× 只在指针到了那儿才出来
	tt.Frame()
	mustClick(t, tt, "关闭这一格")
	tt.Frame()
	if len(tab.Panes()) != 2 || uitest.Term(p3) != nil {
		t.Fatalf("点 × 之后 %d 格", len(tab.Panes()))
	}

	// ⌘W：关掉有键盘的那格，回到单格（还是一开始那个 shell）；单格时没有关一格的按钮
	p2 = readyPane(t, a, tt)
	if p2 == p1 {
		t.Fatal("关掉一格后键盘该在右边那格")
	}
	wait("认领到 shell 的进程号", func() bool { return p2.Job() == "" })
	tt.Key(wui.Cmd, wui.KeyW)
	tt.Frame()
	if uitest.NodePane(uitest.TermRoot(tab)) != p1 || len(uitest.TermTabs(r)) != 1 {
		t.Fatalf("没回到单格：%+v", uitest.TermRoot(tab))
	}
	if tt.HasText("拖动调整分屏大小") || closeActive() || tt.HasText("关闭这一格") {
		t.Fatal("单格了还有缝或关一格的按钮")
	}
}

// zshState 是 shell 用 zsh、底栏开着的状态目录；没有 zsh 就跳过。ZDOTDIR 指着一个只有 .zshrc 的目录：不读开发机上的
// zsh 配置。.zshrc（rc 是里面别的几行）关掉历史文件：macOS 的 /etc/zshrc 把它设成 $ZDOTDIR/.zsh_history，zsh 在终端关了
// 以后才写，赶上测试删这个临时目录就是"目录非空"。
func zshState(t *testing.T, rc string) string {
	t.Helper()
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("没有 /bin/zsh")
	}
	zdot := t.TempDir()
	if err := os.WriteFile(filepath.Join(zdot, ".zshrc"), []byte("unset HISTFILE\n"+rc), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", zdot)
	state := termState(t, true)
	st, err := uitest.LoadState(state)
	if err != nil {
		t.Fatal(err)
	}
	st.Settings.Shell = "/bin/zsh"
	if err := workspace.SaveState(state, st); err != nil {
		t.Fatal(err)
	}
	return state
}

// 本地的 zsh 带着 shell 集成：cd 之后自己报目录（OSC 7，Term.Dir 只从这里来，不是 lsof 问的）。
func TestTermZshReportsDir(t *testing.T) {
	state := zshState(t, "")
	root, ws := testutil.TempRepo(t)
	if err := os.MkdirAll(filepath.Join(root, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := termUI(t, ws, state)
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	p := readyPane(t, a, tt)
	want := testutil.RealPath(t, filepath.Join(root, "sub dir"))
	typeLine(t, tt, p, "cd 'sub dir' && echo 到了", "\n到了")
	wait("zsh 报目录", func() bool { return uitest.Term(p).Dir() == want })
}

// 一格终端的右键菜单：终端插件自己的几项后面接着查找、分屏、开成标签、复制全部输出、关闭，带着命令的键；
// 点的是右键点的那一格，不是有键盘的那一格。
func TestTermPaneMenu(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	p1 := readyPane(t, a, tt)
	wait("认领到 shell 的进程号", func() bool { return p1.Job() == "" })
	tab := a.Term().CurTermTab(r)
	label := func(id string) string { return app.Find(id).Label() }

	view, ok := tt.Find("Terminal")
	if !ok {
		t.Fatal("没有终端视图")
	}
	tt.RightClickAt(view.X+view.W/2, view.Y+view.H/2)
	tt.Frame()
	items := shownMenu(t, tt)
	for _, id := range []string{"term.find", "term.splitRight", "term.splitDown", "term.openText", "term.copyAll", "term.closePane"} {
		want := label(id)
		if id == "term.closePane" { // 只有一格：关的就是这个终端
			want = "关闭终端"
		}
		if !slices.Contains(items, want) {
			t.Fatalf("右键菜单里没有 %q：%q", want, items)
		}
	}
	if items[0] == label("term.find") {
		t.Fatalf("终端自己的拷贝、粘贴这几项该在前面：%q", items)
	}
	if err := chooseMenu(t, tt, label("term.splitRight")); err != nil {
		t.Fatal(err)
	}
	wait("左右分屏", func() bool { return len(tab.Panes()) == 2 })
	p2 := readyPane(t, a, tt)
	if p2 == p1 || uitest.TermActive(tab) != p2 {
		t.Fatal("分出来的那格该有键盘")
	}
	wait("认领到 shell 的进程号", func() bool { return p2.Job() == "" })

	// 键盘在右边那格，右键左边那格关掉：关的是左边的
	div, _ := tt.Find("拖动调整分屏大小")
	tt.RightClickAt(div.X-60, div.Y+div.H/2)
	tt.Frame()
	if err := chooseMenu(t, tt, label("term.closePane")); err != nil {
		t.Fatalf("%v；菜单=%q", err, shownMenu(t, tt))
	}
	wait("关掉左边那格", func() bool { return len(tab.Panes()) == 1 })
	if uitest.NodePane(uitest.TermRoot(tab)) != p2 || uitest.Term(p1) != nil {
		t.Fatalf("该留下右边那格：%+v", uitest.TermRoot(tab))
	}
}

// ⌘K：键盘在终端里清屏（回看也清）。⌘F 在终端里查找：数匹配、Esc 关掉。
// 切到别的仓库再切回来，回看里的输出还在。
func TestTermClearFindScrollback(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("读完状态", uitest.AllLoaded(a))
	p := readyPane(t, a, tt)
	typeLine(t, tt, p, "for i in $(seq 1 300); do echo 行$i; done", "\n行300")

	a.UseRepo(a.RepoFor(beta.Root))
	readyPane(t, a, tt)
	a.UseRepo(a.RepoFor(alpha.Root))
	if q := readyPane(t, a, tt); q != p {
		t.Fatal("切回 alpha 换了一个终端")
	}
	// 找回看里早就滚出屏幕的那几行
	tt.Key(wui.Cmd, wui.KeyF)
	tt.Frame()
	if !uitest.TermFindOpen(p) || !tt.Focused("在终端里查找") {
		t.Fatalf("⌘F 没开查找条：%v", uitest.TermFindOpen(p))
	}
	tt.Type("行10")
	tt.Frame()
	wait("找到 行10", func() bool { st := uitest.Term(p).SearchStatus(); return !st.Searching && st.Total > 0 })
	if st := uitest.Term(p).SearchStatus(); st.Total < 11 { // 行10、行100–109，加上命令那一行里没有
		t.Fatalf("回看里只找到 %d 个 行10：%+v", st.Total, st)
	}
	mustText(t, tt, "1 / ")

	// 查找条开着时切到别的标签再切回来：键盘给终端（不是哪儿都不在），查找条还在；再按 ⌘F 回到它里面
	a.Exec("term.new")
	readyPane(t, a, tt)
	a.Exec("term.prevTab")
	tt.Frame()
	tt.Frame()
	if !tt.Focused("Terminal") || !uitest.TermFindOpen(p) {
		t.Fatalf("切回来后键盘不在终端里（查找条开着 %v）", uitest.TermFindOpen(p))
	}
	tt.Key(wui.Cmd, wui.KeyF)
	tt.Frame()
	if !tt.Focused("在终端里查找") {
		t.Fatal("⌘F 没回到查找条")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.TermFindOpen(p) {
		t.Fatal("Esc 没关查找条")
	}

	readyPane(t, a, tt)
	tt.Key(wui.Cmd, wui.KeyK)
	tt.Frame()
	testutil.WaitTermGone(t, tt, uitest.Term(p), "行300", 15*time.Second)
	uitest.Term(p).Search("行1")
	wait("清屏后找 行1", func() bool { return !uitest.Term(p).SearchStatus().Searching })
	if st := uitest.Term(p).SearchStatus(); st.Total > 1 { // 只剩命令那一行
		t.Fatalf("清屏后回看里还有 %d 个 行1", st.Total)
	}
	uitest.Term(p).EndSearch()
}

// 终端的输出只重画终端自己：输出再多也不让整个窗口重读应用的状态。
func TestTermOutputNoBeat(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("读完状态", uitest.AllLoaded(a))
	p := readyPane(t, a, tt)
	tt.Type("seq 1 20000; echo do''ne")
	beats := 0
	var beat func()
	beat = a.W.OnChanged(func() { beats++; beat() })
	tt.Key(0, wui.KeyEnter)
	for end := time.Now().Add(15 * time.Second); !strings.Contains(uitest.Term(p).Text(), "\ndone"); {
		if time.Now().After(end) {
			t.Fatalf("没输出完：\n%s", uitest.Term(p).Text())
		}
		tt.Tester.Frame() // 不经过 uitest 的 Frame：那个每次都先 Beat
		time.Sleep(5 * time.Millisecond)
	}
	if beats > 0 {
		t.Fatalf("终端输出让窗口重读了 %d 次", beats)
	}
}

// 命令面板 > 后敲的不是命令：最后一项"在终端运行"，选了把它放进当前仓库的终端，不回车。
func TestPaletteRunInTerminal(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	a.Palette().OpenPalette(">echo 面板来的")
	a.Palette().UpdatePalette()
	items := uitest.PaletteItems(a)
	if len(items) == 0 || uitest.ItemKind(items[len(items)-1]) != app.ItemTerm || uitest.ItemText(items[len(items)-1]) != "在终端运行：echo 面板来的" {
		t.Fatalf("没有在终端运行：%+v", items)
	}
	a.Palette().AcceptPalette(len(items) - 1)
	tt.Frame()
	if !uitest.BottomBar(a) || uitest.PaletteOpen(a) {
		t.Fatalf("底栏没开或面板没关：bar=%v", uitest.BottomBar(a))
	}
	_, _, p := a.Term().ActivePane()
	wait("命令进了输入行", func() bool {
		tt.Frame()
		return uitest.Term(p) != nil && strings.Contains(uitest.Term(p).Text(), "echo 面板来的")
	})
	for range 20 {
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
	}
	if strings.Contains(uitest.Term(p).Text(), "\n面板来的") {
		t.Fatalf("自己回车了：\n%s", uitest.Term(p).Text())
	}
	a.Win().RequestTermFocus(nil)
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	testutil.WaitTerm(t, tt, uitest.Term(p), "\n面板来的", 15*time.Second)
}

// >git 里要人输入的命令：提示行先说会去终端；回车后不进队列，在当前仓库的终端里敲好、回车跑，
// 命令历史照记。当前那一格前台有命令在跑、shell cd 出了仓库就新开一个标签。用 bisect log：转终端，但不开编辑器。
func TestRunCommandToTerminal(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	a.Palette().OpenPalette(">git bisect log")
	a.Palette().UpdatePalette()
	if it := uitest.PaletteItems(a); uitest.PaletteNote(a) != "这条会在终端里跑：要交互" || len(it) == 0 || !strings.HasSuffix(uitest.ItemDetail(it[0]), "的终端里运行") {
		t.Fatalf("提示：%q %+v", uitest.PaletteNote(a), it)
	}
	out := len(uitest.Output(a))
	a.Palette().AcceptPalette(0)
	if uitest.Toast(a) != "git bisect log：要交互，已在终端里运行" || !uitest.BottomBar(a) || uitest.BottomTab(a) != app.BottomTerminal || len(uitest.Queued(r)) != 0 {
		t.Fatalf("toast %q，底栏 %v，队列 %d", uitest.Toast(a), uitest.BottomBar(a), len(uitest.Queued(r)))
	}
	// 敲的字在输入行里、回了车（后面又出了提示符）
	ran := func(p *app.TermPane, cmd string) func() bool {
		return func() bool {
			tt.Frame()
			if uitest.Term(p) == nil {
				return false
			}
			text := uitest.Term(p).Text()
			i := strings.LastIndex(text, cmd)
			return i >= 0 && strings.Contains(text[i+len(cmd):], "$")
		}
	}
	_, _, p := a.Term().ActivePane()
	wait("终端里跑了", ran(p, "git bisect log"))
	if len(uitest.Output(a)) != out || len(uitest.Queued(r)) != 0 || !slices.Contains(uitest.PaletteHistory(a), "bisect log") {
		t.Fatalf("输出栏 %d → %d，历史 %v", out, len(uitest.Output(a)), uitest.PaletteHistory(a))
	}

	// 前台在跑命令：不往里敲，新开一个标签
	uitest.Term(p).Paste("sleep 30")
	uitest.Term(p).Send([]byte("\r"))
	wait("sleep 在跑", func() bool { tt.Frame(); return p.Job() == "sleep" })
	a.Palette().RunCommand(r, "bisect log")
	if n := len(a.Term().TermTabs(r)); n != 2 {
		t.Fatalf("前台有命令时 %d 个标签", n)
	}
	q := a.Term().CurTermTab(r).Current()
	wait("新标签里跑了", ran(q, "git bisect log"))

	// shell cd 出了仓库：也新开（/bin/sh 不报目录，按进程号用 lsof 读）
	wait("认领到进程号", func() bool { tt.Frame(); return q.Job() != "?" })
	uitest.Term(q).Paste("cd /")
	uitest.Term(q).Send([]byte("\r"))
	wait("cd 走了", ran(q, "cd /"))
	a.Palette().RunCommand(r, "bisect log")
	if n := len(a.Term().TermTabs(r)); n != 3 {
		t.Fatalf("cd 走了 %d 个标签", n)
	}
	wait("又一个新标签里跑了", ran(a.Term().CurTermTab(r).Current(), "git bisect log"))
}

// 在此打开终端：文件树里目录的右键、面包屑的目录段，都新开一个终端标签、shell 在那个目录。
func TestTermOpenHere(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "n.md"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := termUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Tree().EnsureFiles(r)
	wait("树里有 notes", func() bool { return uitest.Idle(r)() && uitest.Files(r).Loaded && tt.HasText("notes") })
	if n := a.Term().StartedPanes(); n != 0 {
		t.Fatalf("底栏关着起了 %d 个 shell", n)
	}
	mustRightClickRow(t, tt, "notes", "在此打开终端")
	if !uitest.BottomBar(a) || len(uitest.TermTabs(r)) != 2 || uitest.TermSel(r) != 1 {
		t.Fatalf("没开新终端：bar=%v tabs=%d sel=%d", uitest.BottomBar(a), len(uitest.TermTabs(r)), uitest.TermSel(r))
	}
	p := readyPane(t, a, tt)
	typeLine(t, tt, p, "pwd -P", "\n"+testutil.RealPath(t, filepath.Join(root, "notes")))
	if n := a.Term().StartedPanes(); n != 1 {
		t.Fatalf("默认的终端标签没显示过，却起了 %d 个 shell", n)
	}

	// 面包屑：打开 notes/n.md，点 notes 段 → 在此打开终端
	a.Ed().OpenFile(r, "notes/n.md", true)
	wait("n.md 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	tt.Frame()
	mustClick(t, tt, "位置 demo/notes")
	if err := tt.ChooseMenuItem("在此打开终端"); err != nil {
		t.Fatalf("%v；菜单 %q", err, tt.Menu())
	}
	tt.Frame()
	if len(uitest.TermTabs(r)) != 3 || uitest.TermSel(r) != 2 {
		t.Fatalf("面包屑没开新终端：tabs=%d sel=%d", len(uitest.TermTabs(r)), uitest.TermSel(r))
	}
	p = readyPane(t, a, tt)
	typeLine(t, tt, p, "pwd -P", "\n"+testutil.RealPath(t, filepath.Join(root, "notes")))
}

// 改名的框占着名字和 × 的地方：一改名标签不变宽，接着打才跟着字变宽；到头就不再宽，字在框里滚。
func TestTermRenameWidth(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)
	plus := func() float32 {
		t.Helper()
		b, ok := tt.Find("新建终端（⌃⇧`）")
		if !ok {
			t.Fatalf("找不到 +：%q", tt.Texts())
		}
		return b.X
	}
	was := plus()
	a.Term().StartRenameTerm(r, uitest.TermTabs(r)[0])
	tt.Frame()
	if x := plus(); max(x-was, was-x) > 1 {
		t.Errorf("一改名后面的按钮从 %.1f 挪到 %.1f", was, x)
	}
	tt.Type("一个长一点的名字")
	tt.Frame()
	long := plus()
	if long <= was+20 {
		t.Errorf("字多了标签没变宽：%.1f → %.1f", was, long)
	}
	tt.Type(strings.Repeat("很长", 40))
	tt.Frame()
	if x := plus(); x > was+panelTabMaxW {
		t.Errorf("标签宽得没有头：%.1f", x)
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if x := plus(); x != was {
		t.Errorf("Esc 之后是 %.1f，原来 %.1f", x, was)
	}
}

// 标签的右键菜单：新建、分屏、标签自己的、输出、会停掉 shell 的，和格子里的右键菜单一个次序。从这里分一个不是当前的标签，切过去再分。
func TestTermTabMenu(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)
	a.Exec("term.new")
	readyPane(t, a, tt)
	if err := tt.RightClick("终端"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := []string{"新建终端", "左右分屏", "上下分屏", "重命名…", "向左移", "向右移", "挪到编辑器区", "把终端内容开成标签", "复制全部输出", "重新启动", "关闭终端标签"}
	if got := shownMenu(t, tt); !slices.Equal(got, want) {
		t.Fatalf("菜单是 %q", got)
	}
	if err := chooseMenu(t, tt, "上下分屏"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tab := uitest.TermTabs(r)[0]; uitest.TermSel(r) != 0 || tab.PaneCount() != 2 {
		t.Fatalf("当前第 %d 个，%d 格", uitest.TermSel(r), tab.PaneCount())
	}
	readyPane(t, a, tt)
}

// 分屏时查找条开在哪一格，关掉它键盘就回哪一格。
func TestFindBarKeyboardBack(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	p1 := readyPane(t, a, tt)
	tab := a.Term().CurTermTab(r)
	tt.Key(wui.Cmd, wui.KeyD)
	tt.Frame()
	p2 := readyPane(t, a, tt)
	if p1 == p2 || uitest.TermActive(tab) != p2 {
		t.Fatal("没分出右边那格")
	}
	div, _ := tt.Find("拖动调整分屏大小")
	open := func() {
		t.Helper()
		tt.RightClickAt(div.X-60, div.Y+div.H/2)
		tt.Frame()
		if err := chooseMenu(t, tt, app.Find("term.find").Label()); err != nil {
			t.Fatal(err)
		}
		wait("查找条打开", func() bool { return uitest.TermFindOpen(p1) })
		tt.Frame()
		tt.Frame()
	}
	// 键盘在右边，右键左边那格查找：Esc 后在左边
	open()
	tt.Type("zz")
	tt.Frame()
	if uitest.TermFindText(p1) != "zz" {
		t.Fatalf("没敲进左边的查找条：%q %q", uitest.TermFindText(p1), uitest.TermFindText(p2))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if _, _, p := a.Term().ActivePane(); p != p1 || !a.Term().TermHasFocus() {
		t.Errorf("Esc 之后键盘该在左边：在右边 %v", p == p2)
	}
	// 查找条开在左边，键盘回到右边，再点左边查找条的 ×：键盘不动
	open()
	tt.ClickAt(div.X+80, div.Y+div.H/2)
	tt.Frame()
	if uitest.TermActive(tab) != p2 || !uitest.TermFindOpen(p1) {
		t.Fatalf("点了右边：右边 %v，查找条开着 %v", uitest.TermActive(tab) == p2, uitest.TermFindOpen(p1))
	}
	mustClick(t, tt, "关闭查找")
	tt.Frame()
	tt.Frame()
	if _, _, p := a.Term().ActivePane(); uitest.TermFindOpen(p1) || !a.Term().TermHasFocus() || p != p2 {
		t.Errorf("点左边查找条的 ×：开着 %v，键盘在右边 %v", uitest.TermFindOpen(p1), p == p2)
	}
}

// 命令面板里的“在终端里查找”“清屏”：底栏关着、停在问题页时先把终端露出来，查找条拿到键盘。
func TestFindTermFromPalette(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("git status", uitest.Idle(uitest.Repos(a)[0]))
	p := readyPane(t, a, tt)
	typeLine(t, tt, p, "echo 甲$((2+3))", "甲5")
	a.Exec("view.problems")
	a.Exec("view.bottom")
	tt.Frame()
	if uitest.BottomBar(a) {
		t.Fatal("底栏该关着")
	}
	pick := func(title string) {
		t.Helper()
		a.Exec("palette.commands")
		tt.Frame()
		tt.Type(title)
		tt.Frame()
		tt.Key(0, wui.KeyEnter)
		tt.Frame()
		tt.Frame()
	}
	pick("在终端里查找")
	if !uitest.BottomBar(a) || !uitest.TermFindOpen(p) {
		t.Fatalf("底栏 %v，查找条 %v", uitest.BottomBar(a), uitest.TermFindOpen(p))
	}
	tt.Type("甲5")
	tt.Frame()
	if uitest.TermFindText(p) != "甲5" {
		t.Fatalf("没敲进查找条：%q", uitest.TermFindText(p))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	pick("清屏")
	wait("清了", func() bool { return !strings.Contains(uitest.Term(p).Text(), "甲5") })
}
