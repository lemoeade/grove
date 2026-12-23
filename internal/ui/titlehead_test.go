package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 标题栏上分支那个按钮说清楚现在是什么状态：合并停在半路、变基停在半路（写正在变基的分支）、检出了一个提交。
func TestTitleBarHead(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	a, tt, wait := newUI(t, testutil.Workspace(t, root), "")
	tt.SetTitleBar(shotBar)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Frame()
	mustText(t, tt, "分支 main")

	x := uitest.Extra(r)
	x.Ongoing, x.Progress = git.Merging, git.Progress{Subject: "Merge branch 'feature'"}
	uitest.SetExtra(r, x)
	tt.Frame()
	mustText(t, tt, "分支 main · 合并中")

	st := uitest.Status(r)
	st.Branch = "(detached " + git.Short(st.HeadOID) + ")"
	uitest.SetStatus(r, st)
	x.Ongoing, x.Progress = git.Rebasing, git.Progress{Branch: "feature/order-limits", Step: 1, Total: 2, Subject: "limits"}
	uitest.SetExtra(r, x)
	tt.Frame()
	mustText(t, tt, "分支 feature/order-limits · 变基中")

	x.Ongoing, x.Progress = git.NoOp, git.Progress{}
	uitest.SetExtra(r, x)
	tt.Frame()
	mustText(t, tt, "分支 分离 HEAD · "+git.Short(st.HeadOID))
	if slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "detached") }) {
		t.Errorf("还有地方写着 detached：%q", tt.Texts())
	}
}

// 仓库读不出来：分支那里是红字"读取失败"，点开有原因、重试、复制、开终端，⋯ 还在；重试读出来了就换回分支。
func TestTitleBarBadRepo(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	a, tt, wait := newUI(t, testutil.Workspace(t, root), "")
	tt.SetTitleBar(shotBar)
	copied := ""
	a.W.Proc.CopyText = func(s string) { copied = s }
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	const why = "fatal: detected dubious ownership in repository at '/work/api-server'\nTo add an exception for this directory, call: …"
	uitest.SetRepoErr(r, errors.New(why))
	tt.Frame()
	mustText(t, tt, "Git 操作")
	if _, ok := tt.Find("分支 main"); ok {
		t.Error("读不出来还写着分支")
	}
	mustClick(t, tt, "demo 读取失败")
	if m := tt.Menu(); len(m) != 5 || !strings.HasPrefix(m[0], "fatal: detected") || strings.Contains(m[0], "exception") || m[2] != "重试" {
		t.Fatalf("菜单是 %q", m)
	}
	choose(t, tt, "复制错误")
	tt.Frame()
	if copied != why {
		t.Errorf("复制了 %q", copied)
	}
	mustClick(t, tt, "demo 读取失败")
	choose(t, tt, "重试")
	tt.Frame()
	wait("重读", func() bool { return uitest.Idle(r)() && uitest.RepoErr(r) == nil })
	tt.Frame()
	mustText(t, tt, "分支 main")
}

// 普通文件夹：写"无 Git"，点开能跑 git init，跑完重读就是仓库了。
func TestTitleBarNoGit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, dir), "")
	tt.SetTitleBar(shotBar)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读完", uitest.Idle(r))
	tt.Frame()
	if _, ok := tt.Find("Git 操作"); ok {
		t.Error("不是 Git 仓库还有 ⋯")
	}
	mustClick(t, tt, "notes 不是 Git 仓库")
	choose(t, tt, "新建仓库（git init）")
	tt.Frame()
	wait("git init", func() bool { return uitest.RepoLoaded(r) && !uitest.Plain(r) && uitest.Idle(r)() })
	tt.Frame()
	mustText(t, tt, "Git 操作")
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Error(err)
	}
}
