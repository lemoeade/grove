package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
)

// 什么都没暂存时提交全部：未跟踪的也进提交，信息清掉。
func TestCommitAll(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	if !CommitsAll(r) || r.Status.Untracked == 0 {
		t.Fatalf("该提交全部：%+v", r.Status)
	}
	PanelOf(r).CommitMsg = "全部"
	if why := CommitWhy(r); why != "" {
		t.Fatalf("不该拦：%q", why)
	}
	a.Git().Commit(r)
	wait("提交完", func() bool { return idle(r)() && r.Status.Count == 0 })
	if a.Win().Alerting() != nil {
		t.Fatalf("提交全部报错：%q", a.Win().AlertShown().Msg)
	}
	if PanelOf(r).CommitMsg != "" {
		t.Errorf("提交后框里还有 %q", PanelOf(r).CommitMsg)
	}
	if got := testutil.GitOut(t, root, "log", "-1", "--format=%s"); got != "全部" {
		t.Errorf("最新提交 %q", got)
	}

	// 提交跑着（钩子慢）的时候在框里写下一条：跑完了还在
	if err := os.WriteFile(filepath.Join(root, "new2.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", func() bool { return idle(r)() && r.Status.Count == 1 })
	PanelOf(r).CommitMsg = "第二个"
	a.Git().Commit(r)
	PanelOf(r).CommitMsg = "第三个的信息"
	wait("提交完", func() bool { return idle(r)() && r.Status.Count == 0 })
	if got := testutil.GitOut(t, root, "log", "-1", "--format=%s"); got != "第二个" || PanelOf(r).CommitMsg != "第三个的信息" {
		t.Errorf("最新提交 %q，框里 %q", got, PanelOf(r).CommitMsg)
	}
}

// 暂存排在合并后面，合并停在了冲突上：点的时候还没有冲突，没问过，不能把冲突的文件连同标记标成已解决。
func TestStageQueuedBehindConflict(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "原来\n", "我的\n", "他们的\n")
	repo.Git("merge", "--abort")
	a, r, wait := dailyApp(t, repo)
	for _, tc := range []struct {
		what string
		do   func()
	}{
		{"暂存全部", func() { a.Ops().StageAll(r) }},
		{"组头的 +", func() { a.Ops().StageUnstaged(r) }},
		{"暂存这个文件", func() { a.Ops().Stage(r, "new.txt", "c.txt") }},
	} {
		repo.Write("new.txt", "新的\n")
		refresh(a, r, wait)
		a.Ops().RunOp(r, "合并", "merge", "feature")
		tc.do()
		wait(tc.what, idle(r))
		if repo.Git("ls-files", "-u") == "" {
			t.Errorf("%s 把冲突标成已解决了：%q", tc.what, readFile(t, repo.Root, "c.txt"))
		}
		for a.Win().Alerting() != nil {
			a.Win().Dismiss(a.Win().Alerting())
		}
		repo.Git("merge", "--abort")
	}
}

// 暂存全部先问了"包括 1 个有冲突的文件"，问着的时候终端里换了一次合并、又多出来一个：没说过它，不能标成已解决。
func TestStageAllAskedConflicts(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "原来\n", "我的\n", "他们的\n")
	repo.Git("merge", "--abort")
	repo.Write("d.txt", "我的\n")
	repo.Commit("加 d")
	repo.Git("switch", "-q", "-c", "both", "feature")
	repo.Write("d.txt", "他们的\n")
	repo.Commit("也加 d")
	repo.Git("switch", "-q", "main")
	repo.GitFails("merge", "feature")
	a, r, wait := dailyApp(t, repo)
	a.Ops().StageAll(r)
	wait("问", func() bool { return a.Win().Confirming() != nil })
	repo.Git("merge", "--abort")
	repo.GitFails("merge", "both")
	refresh(a, r, wait)
	a.Win().Accept()
	wait("跑完", idle(r))
	if got := repo.Git("diff", "--name-only", "--diff-filter=U"); got != "c.txt\nd.txt" || a.Win().Alerting() == nil {
		t.Errorf("冲突还剩 %q，提示 %+v", got, a.Win().Alerting())
	}
}

// 合并等着提交的时候取消全部暂存：合并还在进行（MERGE_HEAD 还在），再提交出来的还是合并提交。有冲突没解决的，冲突也还在；
// 排在合并后面、合并停在了冲突上：点的时候没有冲突，不动。
func TestUnstageAllKeepsMerge(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "原来\n", "我的\n", "他们的\n")
	repo.Git("merge", "--abort")
	repo.Git("switch", "-q", "-c", "clean", "main")
	repo.Write("d.txt", "干净的\n")
	repo.Commit("加 d")
	repo.Git("switch", "-q", "main")
	repo.Write("m.txt", "主线的\n")
	repo.Commit("加 m")
	merging := func() bool {
		_, err := os.Stat(filepath.Join(repo.Root, ".git", "MERGE_HEAD"))
		return err == nil
	}
	a, r, wait := dailyApp(t, repo)

	repo.Git("merge", "-q", "--no-commit", "--no-ff", "clean")
	refresh(a, r, wait)
	a.Ops().UnstageAll(r)
	wait("取消全部暂存", idle(r))
	if r.Status.Staged != 0 || !merging() || a.Win().Alerting() != nil {
		t.Errorf("还暂存着 %d 个，合并还在 %v", r.Status.Staged, merging())
	}
	os.Remove(filepath.Join(repo.Root, "d.txt"))
	repo.Git("merge", "--abort")

	repo.GitFails("merge", "feature")
	repo.Write("new.txt", "新的\n")
	repo.Git("add", "new.txt")
	refresh(a, r, wait)
	a.Ops().UnstageAll(r)
	wait("有冲突时取消全部暂存", idle(r))
	if r.Status.Staged != 0 || r.Status.Conflicts != 1 || !merging() {
		t.Errorf("还暂存着 %d 个，冲突 %d 个，合并还在 %v", r.Status.Staged, r.Status.Conflicts, merging())
	}
	repo.Git("merge", "--abort")

	repo.Git("add", "new.txt")
	refresh(a, r, wait)
	a.Ops().RunOp(r, "合并", "merge", "--autostash", "feature") // 不带 --autostash 时有暂存的改动就不肯合并
	a.Ops().UnstageAll(r)
	wait("排在合并后面", idle(r))
	if repo.Git("ls-files", "-u") == "" || !merging() {
		t.Error("合并停下来的冲突被抹掉了")
	}
}

// 用户设了 status.showUntrackedFiles=no（整个主目录当仓库的常这么设）：Git 栏里没有未跟踪的文件，
// 提交全部、暂存全部、组头的 + 也不能把它们带上。
func TestStageAllSkipsHiddenUntracked(t *testing.T) {
	repo := testutil.NewRepo(t, "home")
	repo.Write("a.txt", "1\n")
	repo.Commit("first")
	repo.Git("config", "status.showUntrackedFiles", "no")
	repo.Write("secret.txt", "没列出来的\n")
	a, r, wait := dailyApp(t, repo)
	for _, tc := range []struct {
		what string
		do   func()
	}{
		{"暂存全部", func() { a.Ops().StageAll(r) }},
		{"组头的 +", func() { a.Ops().StageUnstaged(r) }},
		{"提交全部", func() { PanelOf(r).CommitMsg = "全部"; a.Git().Commit(r) }},
	} {
		repo.Write("a.txt", tc.what+"\n")
		repo.Git("reset", "-q")
		refresh(a, r, wait)
		tc.do()
		wait(tc.what, idle(r))
		if got := repo.Git("ls-files"); got != "a.txt" {
			t.Errorf("%s 带上了没列出来的：%q", tc.what, got)
		}
	}
	if got := repo.Git("log", "-1", "--format=%s", "--", "a.txt"); got != "全部" {
		t.Errorf("没提交 a.txt：%q", got)
	}
}

// 暂存失败（index.lock 被占着）就不提交：信息留着，HEAD 不动。
func TestCommitAllStageFails(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	head := testutil.GitOut(t, root, "rev-parse", "HEAD")
	lock := filepath.Join(root, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	PanelOf(r).CommitMsg = "不该提交"
	a.Git().Commit(r)
	wait("暂存失败", func() bool { return r.Ops.Busy == "" && len(r.Ops.Queue) == 0 && a.Win().Alerting() != nil })
	os.Remove(lock)
	wait("读完状态", idle(r))
	if got := testutil.GitOut(t, root, "rev-parse", "HEAD"); got != head {
		t.Errorf("暂存失败还提交了：%s", got)
	}
	if PanelOf(r).CommitMsg != "不该提交" {
		t.Errorf("信息丢了：%q", PanelOf(r).CommitMsg)
	}
}

// 有 git 命令在跑、状态在读时不提交全部：那时候的改动数不算数。
func TestCommitAllBlocked(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	head := testutil.GitOut(t, root, "rev-parse", "HEAD")
	PanelOf(r).CommitMsg = "等等"
	r.Loading = true
	a.Git().Commit(r)
	r.Loading = false
	if a.Ws.saying.Text != i18n.T("正在读状态，稍后再提交") {
		t.Errorf("读状态时的提示：%q", a.Ws.saying.Text)
	}
	r.Ops.Queue = []*Op{{Label: "别的命令"}}
	other, _ := r.Ops.Next(context.Background())
	if why := CommitWhy(r); why != i18n.T("有 git 命令在跑") {
		t.Errorf("跑命令时的原因：%q", why)
	}
	a.Git().Commit(r)
	r.Ops.Finish(other)
	if a.Ws.saying.Text != i18n.T("有 git 命令在跑") {
		t.Errorf("跑命令时的提示：%q", a.Ws.saying.Text)
	}
	if got := testutil.GitOut(t, root, "rev-parse", "HEAD"); got != head || len(r.Ops.Queue) != 0 {
		t.Errorf("被拦的提交跑了：%s 队列 %d", got, len(r.Ops.Queue))
	}
}

// 有冲突、修改上一次提交、合并停在一半时都不走提交全部。
func TestCommitAllRefused(t *testing.T) {
	r := &Repo{}
	r.Status.Count, r.Status.Unstaged = 2, 2
	PanelOf(r).CommitMsg = "信息"
	if !CommitsAll(r) {
		t.Fatal("只有未暂存的改动该提交全部")
	}
	PanelOf(r).Amend = true
	if CommitsAll(r) {
		t.Error("修改上一次提交不暂存全部")
	}
	PanelOf(r).Amend = false
	r.Status.Conflicts = 1
	if CommitsAll(r) {
		t.Error("有冲突不暂存全部")
	}
	if why := CommitWhy(r); why != i18n.T("有冲突的文件，先解决") {
		t.Errorf("有冲突的原因：%q", why)
	}
	r.Status.Conflicts = 0
	r.Extra.Ongoing = git.Rebasing
	if CommitsAll(r) {
		t.Error("变基停在一半不暂存全部")
	}
}

// 提交并推送：自动推送关着也推；不能推时写原因，不提交。
func TestCommitPush(t *testing.T) {
	repo := testutil.NewRepo(t, "push")
	repo.Write("a.txt", "a\n")
	repo.Commit("第一次")
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", bare)
	repo.Git("remote", "add", "origin", bare)
	repo.Git("push", "-q", "-u", "origin", "main")
	repo.Write("a.txt", "b\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	a.W.Shared.Settings.AutoPush = false
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	if why := CommitPushWhy(r); why != i18n.T("还没写提交信息") {
		t.Errorf("没写信息的原因：%q", why)
	}
	PanelOf(r).CommitMsg = "推上去"
	PanelOf(r).Amend = true
	if why := CommitPushWhy(r); why != i18n.T("修改后的提交要强推") {
		t.Errorf("修改提交的原因：%q", why)
	}
	PanelOf(r).Amend = false
	behind := r.Status.Behind
	r.Status.Behind = 2
	if why := CommitPushWhy(r); !strings.Contains(why, "2") {
		t.Errorf("落后时的原因：%q", why)
	}
	r.Status.Behind = behind
	if why := CommitPushWhy(r); why != "" {
		t.Fatalf("不该拦：%q", why)
	}
	a.Git().CommitPush(r)
	wait("推完", func() bool {
		return idle(r)() && r.Status.Count == 0 && repo.Git("rev-parse", "origin/main") == repo.Git("rev-parse", "HEAD")
	})
	if got := repo.Git("--git-dir", bare, "log", "-1", "--format=%s", "main"); got != "推上去" {
		t.Errorf("远程最新提交 %q", got)
	}
}
