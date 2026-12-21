package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// preCommit 给仓库装一个 pre-commit 钩子。
func preCommit(t *testing.T, r *Repo, script string) {
	t.Helper()
	dir := filepath.Join(r.Root, ".git", "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pre-commit"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// 两个仓库的钩子都没过：两个框都看得到，标题上写着是哪个仓库，先失败的先露；同一个仓库再失败一次换掉它自己的。
func TestTwoReposFail(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, wait := newTestApp(t, ws)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	commit := func(r *Repo, why string) {
		t.Helper()
		preCommit(t, r, "echo "+why+" >&2; exit 1")
		a.Repos().RefreshRepo(r, WhyManual)
		wait("读状态", idle(r))
		PanelOf(r).CommitMsg = "改动"
		a.Git().Commit(r)
		wait("提交跑完", idle(r))
	}
	shown := func() string {
		t.Helper()
		var al *Alert
		for _, d := range a.Win().Dialogs() {
			if x, ok := d.(*Alert); ok {
				if al != nil {
					t.Fatalf("同时露着两个出错框：%q、%q", al.Title, x.Title)
				}
				al = x
			}
		}
		if al == nil {
			return ""
		}
		a.Win().Dismiss(al)
		return al.Title + "|" + al.Msg
	}
	commit(alpha, "lint-old")
	commit(beta, "lint-beta")
	commit(alpha, "lint-alpha")
	first, second, third := shown(), shown(), shown()
	if !strings.HasPrefix(first, "beta：提交失败|") || !strings.Contains(first, "lint-beta") {
		t.Errorf("第一个框 %q，要 beta 的", first)
	}
	if !strings.HasPrefix(second, "alpha：提交失败|") || !strings.Contains(second, "lint-alpha") {
		t.Errorf("第二个框 %q，要 alpha 后来那次的", second)
	}
	if third != "" {
		t.Errorf("多出一个框 %q", third)
	}
}

// 钩子把提交的文件重新排版却没 git add：提交成功了，得说有几个文件没进去；接着自动推送的也说。
// 钩子自己 add 了的、提交前就改着的不算。
func TestHookEditsSaid(t *testing.T) {
	repo := testutil.NewRepo(t, "app")
	for _, f := range []string{"a.go", "b.go", "dirty.go"} {
		repo.Write(f, "package p\n")
	}
	repo.Commit("init")
	bareRemote(t, repo)
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	commit := func(hook string, push bool) string {
		t.Helper()
		preCommit(t, r, hook)
		n := r.Status.HeadOID
		for _, f := range []string{"a.go", "b.go"} {
			repo.Write(f, "package p // "+n+"\n")
		}
		repo.Git("add", "a.go", "b.go")
		repo.Write("dirty.go", "package p // 还没写完 "+n+"\n")
		a.Repos().RefreshRepo(r, WhyManual)
		wait("读状态", idle(r))
		PanelOf(r).CommitMsg = "改 " + n
		a.Ws.saying = Saying{}
		a.Git().commit(r, push)
		wait("提交完", idle(r))
		if al := a.Win().Alerting(); al != nil {
			t.Fatalf("出错了：%s %s", al.Title, al.Msg)
		}
		return a.Ws.saying.Text
	}
	const format = "for f in a.go b.go; do echo '// 排版' >> $f; done"
	if got := commit(format, false); got != "提交完成，2 个文件在提交时又改了，没进这次提交" {
		t.Errorf("钩子改了两个没 add：%q", got)
	}
	repo.Git("checkout", "--", "a.go", "b.go")
	if got := commit(format+"; git add a.go b.go", false); got != "提交完成" {
		t.Errorf("钩子自己 add 了：%q", got)
	}
	if got := commit(format+"; git add a.go", true); got != "推送完成，1 个文件在提交时又改了，没进这次提交" {
		t.Errorf("提交并推送：%q", got)
	}
}

// 工作区里有几个仓库时，git 命令的结果写上是哪个仓库的。
func TestResultNamesRepo(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, wait := newTestApp(t, ws)
	beta := a.Ws.Repos[1]
	a.Repos().RefreshRepo(beta, WhyManual)
	wait("读状态", idle(beta))
	a.Ops().RunOp(beta, "推送", "status")
	wait("跑完", idle(beta))
	if got := a.Ws.saying.Text; got != "beta：推送完成" {
		t.Errorf("提示是 %q", got)
	}
}
