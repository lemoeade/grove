package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestScreenshotDialogs 是对话框和界面打磨的截图（WORKBENCH_SHOT=目录 时才跑），浅色、深色各一套（-light / -dark），临时仓库 demo：
//
//	danger    删分支 feature 的问话：红的警告块、红的"删除分支"
//	reset     软重置的问话：问号、强调色按钮
//	error     出错：红的 ✕、一个"好"
//	branch    新建分支：分支名、底下会跑的命令
//	tag       新建标签的表单
//	deltag    删标签 v1：红的、"同时删除远程上的"勾选
//	worktree  新建工作树的表单（新分支 / 已有分支两段）
//	wtremove  移除有改动的工作树：会丢几处、锁着、命令里的 --force
//	closetab  关改过没存的 b.txt
//	diff      a.txt 的 Diff 标签：标签条右端 ↑ ↓、只看改动附近、并排 / 统一，状态栏"第 2 / 3 处改动"
//	toggles   搜索栏的 Aa / ab / .*、右栏历史头上的全部分支 / 图
//	banner    lossy.txt 的编码横幅：动作是链接
func TestScreenshotDialogs(t *testing.T) {
	dir := shotDir(t)
	repo := testutil.NewRepo(t, "demo")
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("第 %d 行", i))
	}
	repo.Write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("b.txt", "第一行\n第二行\n")
	if err := os.WriteFile(filepath.Join(repo.Root, "lossy.txt"), []byte{0xD6, 0xD0, 0xCE, 0xC4, 0x80, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	repo.Commit("初始")
	repo.Git("tag", "v1")
	repo.Git("switch", "-q", "-c", "feature")
	repo.Write("f.txt", "f\n")
	repo.Commit("feature 上的一个提交")
	repo.Git("switch", "-q", "main")
	repo.Write("b.txt", "第一行\n第二行改了\n")
	repo.Commit("第二版")
	for _, i := range []int{5, 30, 55} {
		lines[i-1] = fmt.Sprintf("改了第 %d 行", i)
	}
	repo.Write("a.txt", strings.Join(lines, "\n")+"\n")
	side := filepath.Join(filepath.Dir(repo.Root), "demo-search")
	repo.Git("worktree", "add", "-q", "-b", "wt/search", side)
	repo.Git("worktree", "lock", "--reason", "在 U 盘上", side)
	repo.In(side).Write("b.txt", "还没提交\n")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	tt.SetScale(2)
	tt.SetTitleBar(shotBar)
	uitest.SetBottomBar(a, false) // 测试里不起 shell，空终端占地方
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && len(uitest.Worktrees(r)) == 1 })
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	branch := func(name string) git.Branch {
		for _, b := range uitest.Branches(r) {
			if b.Name == name {
				return b
			}
		}
		t.Fatalf("没有分支 %s", name)
		return git.Branch{}
	}
	cs, err := git.Log(t.Context(), repo.Root, 0, 10, git.LogQuery{})
	if err != nil || len(cs) < 2 {
		t.Fatalf("git log：%v %d", err, len(cs))
	}
	shot := func(name string, dark bool) {
		t.Helper()
		tt.Frame()
		suffix := "-light.png"
		if dark {
			suffix = "-dark.png"
		}
		writeShot(t, tt, dir, name+suffix)
	}
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		a.Ed().ShowSidebar(workspace.ModeGit)
		a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "a.txt"}, true)
		wait("a.txt 的 diff", func() bool { return diffDoc(a, "") != nil })
		tt.Frame()
		a.Exec("diff.nextHunk")
		a.Exec("diff.nextHunk")
		shot("diff", dark)

		a.Ops().DeleteBranch(r, branch("feature"))
		wait("删分支的问话", func() bool { return a.Win().Confirming() != nil })
		shot("danger", dark)
		a.Win().Cancel()

		a.Ops().ResetTo(r, cs[1], app.ResetSoft)
		wait("软重置的问话", func() bool { return a.Win().Confirming() != nil })
		shot("reset", dark)
		a.Win().Cancel()

		a.Fail("推送失败", errors.New("! [rejected] main -> main (fetch first)\n远程有本地没有的提交，先拉取再推送。"))
		shot("error", dark)
		a.Win().Dismiss(a.Win().Alerting())

		a.Exec("git.newBranch")
		tt.Frame()
		tt.Type("fix-dialog")
		shot("branch", dark)
		a.Win().Dismiss(a.Ops().RefDlg())

		a.Ops().OpenNewTag(r, "")
		tt.Frame()
		tt.Type("v2")
		shot("tag", dark)
		a.Win().Dismiss(a.Ops().RefDlg())

		a.Ops().OpenDeleteTag(r, git.Tag{Name: "v1"})
		shot("deltag", dark)
		a.Win().Dismiss(a.Ops().RefDlg())

		a.Wt().NewWorktree(r)
		tt.Frame()
		tt.Type("try-it")
		shot("worktree", dark)
		a.Win().Dismiss(a.Wt().WtDlg())

		a.Wt().RemoveWorktree(r, uitest.Worktrees(r)[0])
		wait("会丢什么", func() bool { return uitest.WtLossRead(a) })
		shot("wtremove", dark)
		a.Win().Dismiss(a.Wt().WtDlg())

		d := a.Ed().OpenFile(r, "b.txt", true)
		wait("b.txt", func() bool { return uitest.Buf(d) != nil })
		uitest.Buf(d).Set("x" + uitest.Text(d))
		a.Exec("file.close")
		shot("closetab", dark)
		a.Win().Dismiss(a.Win().CloseAsking())
		uitest.Buf(d).Undo()

		a.Ed().ShowSidebar(workspace.ModeSearch)
		uitest.SetSearchText(a, "改了")
		a.Search().SearchNow()
		wait("搜索", func() bool { return uitest.SearchDone(a) })
		shot("toggles", dark)

		l := a.Ed().OpenFile(r, "lossy.txt", true)
		wait("lossy.txt", func() bool { return uitest.Buf(l) != nil })
		shot("banner", dark)
	}
}
