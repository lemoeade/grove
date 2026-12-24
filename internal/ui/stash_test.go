package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 临时仓库上走一遍 Git 栏的贮藏列表：段头的条数、悬停的"应用贮藏"（贮藏留着）、右键"弹出贮藏"、
// "丢弃贮藏…"先问、问完发现序号挪了就不丢；还有 origin 在 GitHub 上时的"在 GitHub 打开"（仓库、文件、提交）。
func TestStashAndWeb(t *testing.T) {
	repo := testutil.NewRepo(t, "stash")
	repo.Write("a.txt", "原来\n")
	repo.Commit("初始提交")
	repo.Git("remote", "add", "origin", "git@github.com:me/stash-demo.git") // 假的地址：只用来推网页，不连网
	for _, s := range []string{"一", "二"} {
		repo.Write("a.txt", s+"\n")
		repo.Git("stash", "push", "-q", "-m", "第"+s+"个")
	}
	other := testutil.NewRepo(t, "other") // 两个仓库：有段头
	ws := testutil.Workspace(t, repo.Root, other.Root)

	a, tt, wait := newUI(t, ws, "")
	showGroups(a)
	var opened []string
	uitest.OnOpenURL(a, func(u string) error { opened = append(opened, u); return nil })
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if n := len(uitest.Extra(r).Stashes); n != 2 || uitest.Extra(r).Stashes[0].Message != "On main: 第二个" || uitest.Extra(r).Web.Site() != "GitHub" {
		t.Fatalf("贮藏 / 网页没读对: %+v", uitest.Extra(r))
	}
	// 干净的仓库段默认收着，段头上有条数；展开后贮藏组也默认收着（标题上有条数），点开列出两条（只显示用户写的说明）
	if _, ok := tt.Find("2 条贮藏"); !ok {
		t.Fatalf("段头没有贮藏条数: %q", tt.Texts())
	}
	a.Git().ToggleGitRepo(r)
	tt.Frame()
	if tt.HasText("第二个") || !shows(tt, "贮藏") {
		t.Fatalf("贮藏组应默认收着、标题上有条数: %q", tt.Texts())
	}
	mustClickRow(t, tt, "展开 贮藏")
	mustText(t, tt, "第二个")
	mustText(t, tt, "第一个")
	read := func() string { b, _ := os.ReadFile(filepath.Join(repo.Root, "a.txt")); return string(b) }
	hover := func(s string) {
		t.Helper()
		box, ok := tt.Find(s)
		if !ok {
			t.Fatalf("没有 %q: %q", s, tt.Texts())
		}
		tt.Move(box.X+box.W/2, box.Y+box.H/2)
		tt.Frame()
	}

	// 悬停的"应用"：改动放回工作区，贮藏还在
	first := uitest.Extra(r).Stashes[1].Hash
	hover("第一个")
	mustClickRow(t, tt, "应用贮藏")
	wait("应用贮藏", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 1 })
	if read() != "一\n" || len(uitest.Extra(r).Stashes) != 2 {
		t.Fatalf("应用后 a.txt=%q，贮藏 %d 条", read(), len(uitest.Extra(r).Stashes))
	}
	if !slices.Contains(outputTitles(a), "$ git stash apply "+first) { // 按提交应用，不按会挪的序号
		t.Errorf("输出栏没记这条命令: %q", outputTitles(a))
	}
	repo.Git("checkout", "--", ".")
	// 键盘停在贮藏上（指针在别处）也出按钮，和变更行一样
	mustClickRow(t, tt, "第一个")
	tt.Move(1200, 800)
	tt.Frame()
	if !tt.HasText("应用贮藏") {
		t.Error("列表有键盘时选中的贮藏没出按钮")
	}
	mustClickRow(t, tt, "第一个")

	// 右键"弹出贮藏"：放回后这条贮藏没了
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("干净", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 0 })
	mustRightClickRow(t, tt, "第二个", "弹出贮藏")
	wait("弹出贮藏", func() bool { return uitest.Idle(r)() && len(uitest.Extra(r).Stashes) == 1 })
	if read() != "二\n" || uitest.Extra(r).Stashes[0].Message != "On main: 第一个" {
		t.Fatalf("弹出后 a.txt=%q，贮藏 %+v", read(), uitest.Extra(r).Stashes)
	}
	repo.Git("checkout", "--", ".")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("干净", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 0 })

	// 丢弃先问，取消不动；问完 stash@{0} 已经不是它了就不丢
	hover("第一个")
	mustClickRow(t, tt, "丢弃贮藏…")
	wait("数里面有几个文件", func() bool { tt.Frame(); return tt.HasText("stash：丢弃贮藏“第一个”？") })
	mustText(t, tt, "里面 1 个文件的改动会丢掉，只能在丢完的提示上马上撤销。")
	mustClickRow(t, tt, "取消")
	if n := len(strings.Fields(repo.Git("stash", "list", "--format=%H"))); n != 1 {
		t.Fatalf("取消后应还有 1 条贮藏，有 %d 条", n)
	}
	moved := uitest.Extra(r).Stashes[0]
	moved.Hash = strings.Repeat("0", 40)
	a.Git().StashDrop(r, moved)
	wait("问", func() bool { tt.Frame(); return a.Win().Confirming() != nil })
	mustClickRow(t, tt, "丢弃")
	wait("核对", func() bool {
		return uitest.Idle(r)() && a.Win().Alerting() != nil && uitest.AlertMsg(a) == "贮藏列表刚变过，stash@{0} 已经不是那一条了；看一眼再试"
	})
	mustClickRow(t, tt, "好")
	if n := len(strings.Fields(repo.Git("stash", "list", "--format=%H"))); n != 1 {
		t.Fatalf("序号对不上时不该丢，还剩 %d 条", n)
	}
	mustRightClickRow(t, tt, "第一个", "丢弃贮藏…")
	wait("问", func() bool { tt.Frame(); return a.Win().Confirming() != nil })
	mustClickRow(t, tt, "丢弃")
	wait("丢弃贮藏", func() bool { return uitest.Idle(r)() && len(uitest.Extra(r).Stashes) == 0 })
	if out := repo.Git("stash", "list"); out != "" {
		t.Errorf("丢弃后还有贮藏: %s", out)
	}
	if !slices.Contains(outputTitles(a), "$ git stash drop -q stash@{0}") {
		t.Errorf("输出栏没记这条命令: %q", outputTitles(a))
	}

	// 在 GitHub 打开：仓库；HEAD 还没推送时文件看默认分支上的、提交不能开；"推送"后钉在 HEAD 上
	mustRightClickRow(t, tt, "stash（仓库）", "更多", "在 GitHub 打开")
	head := repo.Git("rev-parse", "HEAD")
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	wait("历史", func() bool {
		return uitest.HistReady(app.HistOf(r)) && len(uitest.Commits(app.HistOf(r))) == 1
	})
	if err := rightClickRow(tt, "初始提交"); err != nil {
		t.Fatal(err)
	}
	if err := chooseMenu(t, tt, "在 GitHub 打开"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("没推送的提交不该能在 GitHub 打开: %v", err)
	}
	closeMenu(t, tt)
	repo.Git("update-ref", "refs/remotes/origin/main", "HEAD") // 当它推送过了（只改本地的远程分支引用）
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("推送后的状态", func() bool { return uitest.Idle(r)() && uitest.Extra(r).HeadPushed() })
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Tree().EnsureFiles(r)
	tt.Frame()
	wait("文件树", func() bool { return uitest.Files(r).Loaded && tt.HasText("a.txt") })
	mustRightClickRow(t, tt, "a.txt", "更多", "在 GitHub 打开")
	mustClickRow(t, tt, "初始提交")
	wait("展开", func() bool { return uitest.CommitsRead(app.HistOf(r)) })
	mustClickRow(t, tt, "在 GitHub 打开")
	want := []string{"https://github.com/me/stash-demo", "https://github.com/me/stash-demo/blob/" + head + "/a.txt",
		"https://github.com/me/stash-demo/commit/" + head}
	if !slices.Equal(opened, want) {
		t.Errorf("打开的网页 %q，应为 %q", opened, want)
	}
}

// 设置里的"在 Git 栏显示工作树 / 贮藏"默认都关：段头没有贮藏数、工作树数，展开后没有贮藏组、工作树组；
// 干净但有工作树的仓库不自动展开。打开开关后都回来。全在临时仓库上。
func TestGitGroupsHiddenByDefault(t *testing.T) {
	repo := testutil.NewRepo(t, "proj")
	repo.Write("a.txt", "原来\n")
	repo.Commit("初始提交")
	feat := filepath.Join(filepath.Dir(repo.Root), "proj-feat")
	repo.Git("worktree", "add", "-q", "-b", "wt/feat", feat)
	repo.Git("-C", feat, "commit", "-q", "--allow-empty", "-m", "工作树里的提交") // 领先 1：开着时是"可合并"
	repo.Write("a.txt", "改\n")
	repo.Git("stash", "push", "-q", "-m", "一条")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root, testutil.NewRepo(t, "other").Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool {
		return uitest.Idle(r)() && len(uitest.Worktrees(r)) == 1 && len(uitest.Extra(r).Stashes) == 1
	})
	tt.Frame()
	if a.Git().GitOpen(r) {
		t.Error("干净、只有工作树的仓库不该自动展开")
	}
	for _, s := range []string{"1 条贮藏", "1 个工作树"} {
		if shows(tt, s) {
			t.Errorf("关着时不该有 %q", s)
		}
	}
	a.Git().ToggleGitRepo(r)
	tt.Frame()
	for _, s := range []string{"贮藏", "工作树"} {
		if shows(tt, s) {
			t.Errorf("展开后关着时也不该有 %q 组：%q", s, tt.Texts())
		}
	}
	uitest.SetGitFold(r, app.FoldAuto) // 回到自动：打开开关后有工作树就自动展开

	showGroups(a)
	wait("贮藏组、工作树组回来", func() bool { return a.Git().GitOpen(r) && shows(tt, "贮藏") && shows(tt, "工作树") })
}

// 贮藏的框：标题说几个文件、跟着勾选变，底下是命令；说明里回车就贮藏，提示上的"弹出"弹回来。右键选中的文件只贮藏它们。
// 有两条时"弹出贮藏"先挑：默认最新的，↓ 换一条，回车弹出。
func TestStashDialogs(t *testing.T) {
	repo := testutil.NewRepo(t, "stash")
	repo.Write("a.txt", "原来\n")
	repo.Write("b.txt", "原来\n")
	repo.Commit("初始提交")
	repo.Write("a.txt", "改\n")
	repo.Write("b.txt", "改\n")
	repo.Write("新的.txt", "n\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	showGroups(a)
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Frame()

	a.Exec("git.stash")
	tt.Frame()
	mustText(t, tt, "贮藏 3 个文件") // 只有一个仓库：标题前不写它的名字
	mustText(t, tt, "git stash push -u")
	tt.Type("先放一放") // 键盘一开始就在说明里
	tt.Frame()
	mustText(t, tt, `git stash push -u -m "先放一放"`)
	mustClickRow(t, tt, "连 1 个新文件一起")
	tt.Frame()
	mustText(t, tt, "贮藏 2 个文件")
	mustText(t, tt, `git stash push -m "先放一放"`)
	mustClickRow(t, tt, "连 1 个新文件一起")
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	wait("贮藏", func() bool {
		tt.Frame()
		return uitest.Idle(r)() && uitest.Status(r).Count == 0 && tt.HasText("贮藏了 3 个文件")
	})
	mustClickRow(t, tt, "弹出")
	wait("弹回来", func() bool {
		tt.Frame()
		return uitest.Idle(r)() && uitest.Status(r).Count == 3 && len(uitest.Extra(r).Stashes) == 0
	})

	mustRightClickRow(t, tt, "b.txt", "贮藏这个文件…")
	mustText(t, tt, "贮藏 1 个文件")
	if tt.HasText("连 1 个新文件一起") {
		t.Error("自己选的文件不该再问新文件")
	}
	mustClick(t, tt, "贮藏 1 个文件") // 点标题不关框
	tt.Key(0, wui.KeyEnter)
	wait("贮藏一个", func() bool { tt.Frame(); return uitest.Idle(r)() && len(uitest.Extra(r).Stashes) == 1 })
	a.Exec("git.stash")
	tt.Frame()
	tt.Type("后来的")
	tt.Key(0, wui.KeyEnter)
	wait("贮藏剩下的", func() bool { tt.Frame(); return uitest.Idle(r)() && len(uitest.Extra(r).Stashes) == 2 })
	mustClickRow(t, tt, "展开 贮藏")
	wait("没写说明的写文件名", func() bool { tt.Frame(); return shows(tt, "b.txt") && shows(tt, "后来的") })

	a.Exec("git.stashPop")
	tt.Frame()
	mustText(t, tt, "弹出哪条贮藏？")
	mustText(t, tt, "git stash pop stash@{0}")
	tt.Key(0, wui.KeyDown)
	mustText(t, tt, "git stash pop stash@{1}")
	tt.Key(0, wui.KeyEnter)
	wait("弹出挑的那条", func() bool { tt.Frame(); return uitest.Idle(r)() && tt.HasText("弹出了“b.txt”") })
	if ss := uitest.Extra(r).Stashes; len(ss) != 1 || ss[0].Note() != "后来的" {
		t.Errorf("剩下 %+v", ss)
	}
}
