package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestDialogFrame 看对话框框：关着不画；头上的图标块按 Kind 上色；居中略偏上、宽度照给的；
// ⏎ 是主按钮（只一次），Esc、点遮罩把 open 置 false；底部按钮在提示前面（按名字找先找到按钮）。
func TestDialogFrame(t *testing.T) {
	open := false
	var th *wui.Theme
	enter, clicked, cancel := 0, 0, 0
	tt := newTester(t, func() {
		live(nil, nil, func(*winHook) {
			th = theme()
			wui.Column().Style(style.Grow(1)).Children(func() { wui.Text("底下的界面") })
			when(func() bool { return open }, func() {
				o := dialogOpts{Kind: dlgDanger, Title: "删除 x？", Note: "删了找不回来。", Repo: "demo", Width: dlgConfirm, Hint: "删除",
					Enter: func() { enter++ }}
				dialogFrame(o, func() { open = false }, nil, func() {
					dlgButton("取消", btnPlain, nil, false, func() { cancel++; open = false })
					dlgButton("删除", btnDanger, nil, true, func() { clicked++ })
				})
			})
		})
	}, 1000, 700)
	tt.Frame()
	if tt.HasText("删除 x？") || tt.HasText("Esc") {
		t.Fatalf("关着也画了：%q", tt.Texts())
	}

	open = true
	tt.Frame()
	tt.Frame()
	for _, s := range []string{"删除 x？", "删了找不回来。", "demo", "Esc", "⏎"} {
		mustText(t, tt, s)
	}
	panel, ok := tt.AccessByRole(wui.RoleDialog, "删除 x？")
	if !ok {
		t.Fatalf("没有对话框：%+v", tt.AccessAll())
	}
	b := panel.Bounds
	if b.W != dlgConfirm || b.X+b.W/2 < 499 || b.X+b.W/2 > 501 {
		t.Errorf("宽 %v、中线 %v，要 %v 宽居中", b.W, b.X+b.W/2, dlgConfirm)
	}
	if b.Y < 700*0.15 || b.Y > 700*0.4 {
		t.Errorf("顶边在 %v，要在窗高的三成上下", b.Y)
	}
	// 按名字找"删除"找到的是按钮，不是左下角的"⏎ 删除"
	mustClick(t, tt, "删除")
	if clicked != 1 || !open {
		t.Fatalf("点删除：clicked=%d open=%v", clicked, open)
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if enter+clicked != 2 {
		t.Errorf("⏎ 应按一次主按钮：enter=%d clicked=%d", enter, clicked)
	}
	// 按住的 ⏎ 连发的不算：命令面板、菜单里按 ⏎ 开的确认，手还没松就替人点了"删除"
	tt.KeyRepeat(0, wui.KeyEnter)
	if enter+clicked != 2 {
		t.Errorf("连发的 ⏎ 按了主按钮：enter=%d clicked=%d", enter, clicked)
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if open {
		t.Error("Esc 没关")
	}
	// Tab 换到"取消"，⏎ 是取消，不是主按钮
	open = true
	tt.Frame()
	tt.Key(0, wui.KeyTab)
	if !tt.Focused("取消") {
		t.Fatal("Tab 没到\"取消\"")
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if enter+clicked != 2 || cancel != 1 || open {
		t.Errorf("焦点在\"取消\"上按 ⏎：enter=%d clicked=%d cancel=%d open=%v", enter, clicked, cancel, open)
	}
	cancel = 0
	open = true
	tt.Frame()
	tt.ClickAt(10, 10)
	tt.Frame()
	if open {
		t.Error("点遮罩没关")
	}
	open = true
	tt.Frame()
	mustClick(t, tt, "取消")
	if open || cancel != 1 {
		t.Errorf("点取消：open=%v cancel=%d", open, cancel)
	}

	// 图标块的颜色：问的、提示是强调色，警告、危险、出错是红的，表单没有
	for k, want := range map[dlgKind]style.Color{dlgInfo: th.Accent, dlgQuestion: th.Accent, dlgWarning: th.Danger, dlgDanger: th.Danger, dlgError: th.Danger} {
		if ic, fg := dlgIcon(th, k); ic == nil || fg != want {
			t.Errorf("Kind %d：图标 %v 颜色 %v，要 %v", k, ic != nil, fg, want)
		}
	}
	if ic, _ := dlgIcon(th, dlgPlain); ic != nil {
		t.Error("表单不该有图标块")
	}
}

// 按住的 ⏎ 连发的那几下不算输入框里的回车：菜单里按 ⏎ 开的"锁定工作树"（原因可空）手没松就锁了，
// 命令面板里选一条跑过的 git 命令（填回输入框，再按一次 ⏎ 才跑）手没松就跑了。
func TestHeldReturn(t *testing.T) {
	repo := testutil.NewRepo(t, "held")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始")
	wt := filepath.Join(filepath.Dir(repo.Root), "held-wt")
	repo.Git("worktree", "add", "-q", "-b", "side", wt)
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("工作树", func() bool { return uitest.Idle(r)() && len(uitest.Worktrees(r)) == 1 })

	// 文件树里、终端标签上的重命名：菜单里按 ⏎ 开的输入框不该一闪就没了
	a.Tree().StartRename(r, "a.txt", false)
	wait("文件改名的输入框", func() bool { return tt.Focused("新名字") })
	tt.KeyRepeat(0, wui.KeyEnter)
	if uitest.TreeEdit(a) == nil {
		t.Error("连发的 ⏎ 收起了文件改名的输入框")
	}
	tt.Key(0, wui.KeyEscape)
	tab := uitest.TermTabs(r)[0]
	a.Term().StartRenameTerm(r, tab)
	wait("标签改名的输入框", func() bool { return tt.Focused("终端标签的名字") })
	tt.KeyRepeat(0, wui.KeyEnter)
	if a.Term().TermRenaming(tab) == nil {
		t.Error("连发的 ⏎ 收起了标签改名的输入框")
	}
	tt.Key(0, wui.KeyEscape)

	a.Wt().LockWorktree(r, uitest.Worktrees(r)[0])
	tt.Frame()
	if !tt.Focused("锁定的原因") {
		t.Fatal("键盘应在原因框里")
	}
	tt.KeyRepeat(0, wui.KeyEnter)
	if a.Wt().WtDlg() == nil {
		t.Error("连发的 ⏎ 把工作树锁了")
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if a.Wt().WtDlg() != nil {
		t.Error("按一下 ⏎ 应锁定、关掉对话框")
	}
	wait("锁上", uitest.Idle(r))

	a.Palette().RunCommand(r, "rev-parse HEAD")
	wait("跑完", uitest.Idle(r))
	a.Exec("git.command")
	tt.Frame()
	tt.KeyPress(0, wui.KeyEnter)
	if got := uitest.PaletteText(a); got != ">git rev-parse HEAD" {
		t.Fatalf("选跑过的命令应填回输入框：%q", got)
	}
	tt.KeyRepeat(0, wui.KeyEnter)
	if !uitest.PaletteOpen(a) {
		t.Error("连发的 ⏎ 把填回的命令跑了")
	}
	tt.KeyRelease(0, wui.KeyEnter)
	tt.Key(0, wui.KeyEnter)
	if uitest.PaletteOpen(a) {
		t.Error("再按一次 ⏎ 应跑、关掉面板")
	}
	wait("跑完", uitest.Idle(r))
}

// 真窗口里记过一笔：在窗口左边点遮罩，"新建分支"没关、改名的关了。换成 dialogFrame 后两种开法（⇧⌘B、命令）、
// 左边和右上角点遮罩都关，关了以后状态清空（再开名字是空的）。
func TestBranchDialogBackdrop(t *testing.T) {
	r := testutil.NewRepo(t, "bd")
	r.Write("a.txt", "a\n")
	r.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	repo := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(repo, app.WhyManual)
	wait("git status", uitest.Idle(repo))
	a.Ed().ShowSidebar(workspace.ModeGit)
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	for i, at := range [][2]float32{{40, 440}, {1400, 60}, {720, 860}, {20, 440}} {
		if i == 0 {
			tt.Key(wui.Alt|wui.Shift|wui.Cmd, wui.KeyB)
		} else {
			a.Exec("git.newBranch")
		}
		tt.Frame()
		tt.Frame()
		if a.Ops().RefDlg() == nil {
			t.Fatalf("第 %d 次没开", i)
		}
		mustText(t, tt, i18n.Tf("在 %s 里从 %s 新建并切换过去", uitest.RepoName(repo), uitest.Status(repo).Branch))
		tt.Type("x")
		tt.Frame()
		tt.ClickAt(at[0], at[1])
		tt.Frame()
		if a.Ops().RefDlg() != nil || tt.HasText(i18n.T("分支名")) {
			t.Errorf("点遮罩 %v 没关：open=%v", at, a.Ops().RefDlg() != nil)
		}
	}
}

// TestGoToHunk 看 Diff 标签条上的上 / 下一处改动：到头灰掉（点了不动），状态栏的"第 i / n 处改动"跟着光标，旁边是加了删了几行；命令面板的也能用。
func TestGoToHunk(t *testing.T) {
	r := testutil.NewRepo(t, "hunks")
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("第 %d 行", i))
	}
	r.Write("a.txt", strings.Join(lines, "\n")+"\n")
	r.Commit("初始")
	for _, i := range []int{5, 30, 55} {
		lines[i-1] = fmt.Sprintf("改了第 %d 行", i)
	}
	r.Write("a.txt", strings.Join(lines, "\n")+"\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	repo := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(repo, app.WhyManual)
	wait("git status", uitest.Idle(repo))
	a.Ed().OpenDiff(repo, git.Change{Kind: git.Unstaged, Code: 'M', Path: "a.txt"}, true)
	wait("a.txt 的 diff", func() bool { return diffDoc(a, "") != nil })
	d := diffDoc(a, "")
	if n := len(uitest.DiffModel(d).Hunks()); n != 3 {
		t.Fatalf("a.txt 应有 3 处改动，有 %d", n)
	}
	prev := app.Tip(i18n.T("上一处改动"), "diff.prevHunk")
	next := app.Tip(i18n.T("下一处改动"), "diff.nextHunk")
	at := func(want string) {
		t.Helper()
		tt.Frame()
		mustText(t, tt, want)
	}
	at(i18n.Tf("%d 处改动", 3)) // 光标在第一处之前
	at("+3")
	at("−3")
	if app.CanGoToHunk(d, -1) || !app.CanGoToHunk(d, 1) {
		t.Fatal("在第一处之前：上一处该灰、下一处该能点")
	}
	mustClick(t, tt, next)
	at(i18n.Tf("第 %d / %d 处改动", 1, 3))
	mustClick(t, tt, prev) // 第一处里面：没有上一处了
	at(i18n.Tf("第 %d / %d 处改动", 1, 3))
	mustClick(t, tt, next)
	mustClick(t, tt, next)
	at(i18n.Tf("第 %d / %d 处改动", 3, 3))
	if app.CanGoToHunk(d, 1) {
		t.Error("最后一处：下一处该灰")
	}
	mustClick(t, tt, next)
	at(i18n.Tf("第 %d / %d 处改动", 3, 3))
	mustClick(t, tt, prev)
	at(i18n.Tf("第 %d / %d 处改动", 2, 3))
	c := app.Find("diff.prevHunk")
	if !uitest.CmdRunnable(c) || !uitest.CmdLocal(c) || !uitest.CmdEnabled(a, c) {
		t.Fatalf("diff.prevHunk 要给命令面板（Run）、键留给编辑器（Local）：%+v", c)
	}
	uitest.RunCmd(a, c)
	at(i18n.Tf("第 %d / %d 处改动", 1, 3))
	accessCheck(t, tt, "Diff 标签条")
}

// 给里面有工作区里别的仓库的文件夹改名：回车以后输入框收起、弹出确认，回车就是确认；Esc 取消、确认完，键盘都在文件树里
// （输入框没了，不接着给的话哪也不在）。
func TestRenameAroundRepoKeyboard(t *testing.T) {
	outer := testutil.NewRepo(t, "outer")
	outer.Write("pkg/own.txt", "own\n")
	outer.Write("z.txt", "z\n")
	outer.Commit("1")
	inner := filepath.Join(outer.Root, "pkg", "inner")
	outer.Git("init", "-q", inner)
	outer.Write("pkg/inner/a.txt", "a\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, outer.Root, inner), "")
	r := uitest.Repos(a)[0]
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Files(r).Loaded && tt.HasText("z.txt") })
	rename := func() {
		t.Helper()
		a.Tree().StartRename(r, "pkg", true)
		wait("输入框", func() bool { return tt.Focused("新名字") })
		tt.Type("lib") // 名字全选着，打字就换掉
		tt.Frame()
		tt.Key(0, wui.KeyEnter)
		tt.Frame()
		if uitest.ConfirmTitle(a) != "把“pkg”改名为“lib”？" || uitest.TreeEdit(a) != nil {
			t.Fatalf("回车以后：问的 %q，输入框 %+v", uitest.ConfirmTitle(a), uitest.TreeEdit(a))
		}
	}
	inTree := func(what string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if uitest.ConfirmTitle(a) != "" {
			t.Fatalf("%s：确认框还在", what)
		}
		was := uitest.TreeSel(a)
		tt.Key(0, wui.KeyDown)
		tt.Frame()
		if uitest.TreeSel(a) == was {
			t.Errorf("%s：键盘不在文件树里", what)
		}
	}
	rename()
	tt.Key(0, wui.KeyEscape)
	inTree("取消")
	rename()
	tt.Key(0, wui.KeyEnter)
	wait("改好", func() bool { return uitest.Files(r).Loaded && tt.HasText("lib") })
	inTree("确认")
}

// agent 运行中的记号不动：它一跑几个小时，转着的圈让窗口一直出帧，帧内存也放不掉。
func TestAgentMarkStill(t *testing.T) {
	kind := app.AgentRunning
	tt := newTester(t, func() { live(nil, nil, func(*winHook) { agentMark(func() app.AgentKind { return kind }, nil) }) }, 100, 60)
	for range 3 {
		tt.Frame()
	}
	if !strings.Contains(fmt.Sprint(accessTree(t, tt)), "agent 运行中") {
		t.Fatalf("没画运行中的记号：%v", accessTree(t, tt))
	}
	if tt.Animating() || tt.FramePending() {
		t.Error("agent 在跑时窗口一直在出帧")
	}
}
