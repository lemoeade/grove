package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// Git 栏每个仓库的段头上各有一组拉取 / 推送按钮，只作用于那个仓库（本地 bare 仓库当远端），有东西可拉、可推才在，后面写着几个：
// alpha 有上游、领先 1 → 只有推送，点了只推 alpha、推完按钮没了；回退一个提交后落后 1 → 只有拉取，点了追上；
// beta 有 origin 没上游 → 推送是"推送并设置上游"；gamma 没远程，两个都没有。
// 正在推送时再点不会多排一条。
func TestGitBarSyncButtons(t *testing.T) {
	ra, rb, _, ws := testutil.ThreeRepos(t)
	bareA := filepath.Join(t.TempDir(), "alpha.git")
	ra.Git("init", "-q", "--bare", bareA)
	ra.Git("remote", "add", "origin", bareA)
	ra.Git("push", "-q", "-u", "origin", "HEAD")
	brA := ra.Git("branch", "--show-current")
	ra.Write("more.txt", "more\n")
	ra.Commit("alpha 4") // 领先 1
	bareB := filepath.Join(t.TempDir(), "beta.git")
	rb.Git("init", "-q", "--bare", bareB)
	rb.Git("remote", "add", "origin", bareB) // 有 origin、没上游
	brB := rb.Git("branch", "--show-current")

	a, tt, wait := newUI(t, ws, "")
	uitest.SetBottomBar(a, false)
	alpha, beta, gamma := uitest.Repos(a)[0], uitest.Repos(a)[1], uitest.Repos(a)[2]
	a.Exec("view.git")
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
	tt.Frame()

	// shown 是界面上现在有哪几个
	shown := func() []string {
		tt.Frame()
		var got []string
		for _, s := range []string{"拉取 alpha", "推送 alpha", "拉取 beta", "推送 beta", "拉取 gamma", "推送 gamma"} {
			if hasLabel(tt, s) {
				got = append(got, s)
			}
		}
		return got
	}
	if got := shown(); !slices.Equal(got, []string{"推送 alpha", "推送 beta"}) {
		t.Errorf("按钮有 %q", got)
	}
	if s := syncOf(uitest.Settings(a), beta); !s.noUpstream || !s.pullOff || s.pushOff || s.pushTip != "推送并设置上游（git push -u origin）" {
		t.Errorf("beta 没上游时: %+v", s)
	}
	if s := syncOf(uitest.Settings(a), alpha); s.noUpstream || s.pullOff || s.pushOff || s.ahead != 1 || s.pushTip != "推送（git push），领先 1" {
		t.Errorf("alpha: %+v", s)
	}

	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		tt.SetScale(2)
		writeShot(t, tt, dir, "gitbar-sync.png")
		tt.SetScale(1)
		tt.Frame()
	}

	// 推送 alpha：远端追上，别的仓库没动
	open := a.Git().GitOpen(alpha)
	mustClick(t, tt, "推送 alpha")
	if a.Git().GitOpen(alpha) != open {
		t.Error("点推送把 alpha 这一段收起 / 展开了")
	}
	if a.Ws.Current() != alpha {
		t.Errorf("点了 alpha 的推送，当前仓库是 %s", uitest.RepoName(a.Ws.Current()))
	}
	wait("推送 alpha", func() bool { return uitest.Idle(alpha)() && uitest.Status(alpha).Ahead == 0 })
	if got, head := testutil.GitOut(t, bareA, "rev-parse", brA), ra.Git("rev-parse", "HEAD"); got != head {
		t.Fatalf("推送后远端 %s，本地 %s", got, head)
	}
	if uitest.Busy(beta) != "" || uitest.Busy(gamma) != "" || app.Upstream(beta) != "" {
		t.Error("推送 alpha 动了别的仓库")
	}

	if got := shown(); !slices.Equal(got, []string{"推送 beta"}) {
		t.Errorf("推完 alpha 按钮有 %q", got)
	}

	// 回退一个提交：落后 1，点拉取追上
	ra.Git("reset", "-q", "--hard", "HEAD~1")
	a.Repos().RefreshRepo(alpha, app.WhyManual)
	wait("alpha 落后 1", func() bool { return uitest.Idle(alpha)() && uitest.Status(alpha).Behind == 1 })
	if got := shown(); !slices.Equal(got, []string{"拉取 alpha", "推送 beta"}) {
		t.Errorf("alpha 落后 1 时按钮有 %q", got)
	}
	mustClick(t, tt, "拉取 alpha")
	wait("拉取 alpha", func() bool { return uitest.Idle(alpha)() && uitest.Status(alpha).Behind == 0 })
	if got, head := testutil.GitOut(t, bareA, "rev-parse", brA), ra.Git("rev-parse", "HEAD"); got != head {
		t.Fatalf("拉取后本地 %s，远端 %s", head, got)
	}

	// 推送 beta：没上游，推到 origin 并设上游
	mustClick(t, tt, "推送 beta")
	wait("推送 beta", func() bool { return uitest.Idle(beta)() && app.Upstream(beta) != "" })
	if got, head := testutil.GitOut(t, bareB, "rev-parse", brB), rb.Git("rev-parse", "HEAD"); got != head {
		t.Fatalf("beta 推送后远端 %s，本地 %s", got, head)
	}

	// 推送在排队：按钮在、灰着、点不了，不会多排一条，也不收起这一段
	uitest.FakeQueued(gamma, repo.PushOp)
	tt.Frame()
	open = a.Git().GitOpen(gamma)
	if s := syncOf(uitest.Settings(a), gamma); !s.pushing || !s.pushOff || s.pushRun || s.pushTip != "推送在排队" {
		t.Errorf("排着推送时: %+v", s)
	}
	mustClick(t, tt, "推送 gamma")
	if len(uitest.Queued(gamma)) != 1 {
		t.Errorf("推送在排队时又排了一条: %d", len(uitest.Queued(gamma)))
	}
	if a.Git().GitOpen(gamma) != open {
		t.Error("点灰着的推送把 gamma 这一段收起 / 展开了")
	}
	uitest.ClearQueue(gamma)
	tt.Frame()
}

// 上游配着、远端却没有那条分支（空仓库的克隆里第一次提交；远端的分支删了、抓取时清掉了）：提交都没推过，
// 推送的按钮在、点了推上去，不说"和 origin 一致"。
func TestPushMissingUpstream(t *testing.T) {
	repo := testutil.NewRepo(t, "solo")
	bare := filepath.Join(t.TempDir(), "empty.git")
	repo.Git("init", "-q", "--bare", bare)
	repo.Git("remote", "add", "origin", bare)
	br := repo.Git("branch", "--show-current")
	repo.Git("config", "branch."+br+".remote", "origin")
	repo.Git("config", "branch."+br+".merge", "refs/heads/"+br)
	repo.Write("a.txt", "a\n")
	repo.Commit("first")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	push := func(when string) {
		t.Helper()
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("状态", uitest.Idle(r))
		tt.Frame()
		if s := syncOf(uitest.Settings(a), r); !s.canPush() || s.pushOff || s.pushTip != "推送（git push），远端还没有这个分支" || app.SyncWhy(r) != "" || app.PushForceWhy(r) == "" {
			t.Fatalf("%s：%+v，同步 %q，强推 %q", when, s, app.SyncWhy(r), app.PushForceWhy(r))
		}
		a.Ops().Sync(r)
		wait("推完", func() bool {
			tt.Frame()
			return uitest.Idle(r)() && !syncOf(uitest.Settings(a), r).canPush()
		})
		if got, want := repo.Git("--git-dir", bare, "rev-parse", "refs/heads/"+br), repo.Git("rev-parse", "HEAD"); got != want {
			t.Errorf("%s：远端在 %s，本地 %s", when, got, want)
		}
	}
	push("第一次提交")
	repo.Git("--git-dir", bare, "update-ref", "-d", "refs/heads/"+br)
	repo.Git("fetch", "-q", "--prune", "origin")
	repo.Write("b.txt", "b\n")
	repo.Commit("second")
	push("远端的分支删了")
}

// 推送过的提交改写过了：标题栏和段头上的拉取、推送换成一个"强制推送…"，点了先问，推完就没了；"全部拉取"也不为它亮。
// 别人又推了新的就还是拉取、推送。
func TestForcePushButton(t *testing.T) {
	ra, _, _, ws := testutil.ThreeRepos(t)
	bare := filepath.Join(t.TempDir(), "alpha.git")
	ra.Git("init", "-q", "--bare", bare)
	ra.Git("remote", "add", "origin", bare)
	ra.Git("push", "-q", "-u", "origin", "HEAD")
	ra.Git("commit", "-q", "--amend", "-m", "改写了")
	a, tt, wait := newUI(t, ws, "")
	a.Exec("view.git")
	alpha := uitest.Repos(a)[0]
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("状态", uitest.AllLoaded(a))
	tt.Frame()
	for name, want := range map[string]bool{"强制推送 alpha": true, "拉取 alpha": false, "推送 alpha": false, "全部拉取": false} {
		if hasLabel(tt, name) != want {
			t.Errorf("%q 在不在：%v", name, !want)
		}
	}
	tip := "推送过的提交改写过了：远端的 1 个换成本地的 1 个（git push --force-with-lease）"
	mustClick(t, tt, tip) // 标题栏的
	if got := uitest.ConfirmTitle(a); !strings.HasPrefix(got, "alpha：强制推送") {
		t.Fatalf("该先问：%q", got)
	}
	a.Win().Cancel()
	tt.Frame()

	mustClick(t, tt, "强制推送 alpha")
	a.Win().Accept()
	wait("推完", func() bool {
		tt.Frame()
		return uitest.Idle(alpha)() && uitest.Status(alpha).Behind == 0 && !hasLabel(tt, "强制推送 alpha")
	})

	br := ra.Git("branch", "--show-current")
	ra.Git("switch", "-q", "-c", "others")
	ra.Write("theirs.txt", "x\n")
	ra.Commit("theirs")
	ra.Git("push", "-q", "origin", "others:"+br)
	ra.Git("switch", "-q", br)
	ra.Write("mine.txt", "x\n")
	ra.Commit("mine")
	a.Repos().RefreshRepo(alpha, app.WhyManual)
	wait("两边都有新的", func() bool {
		tt.Frame()
		return uitest.Idle(alpha)() && hasLabel(tt, "拉取 alpha") && hasLabel(tt, "推送 alpha")
	})
	if hasLabel(tt, "强制推送 alpha") {
		t.Error("别人推了新的，不该再给强制推送")
	}
}

// 拉取时两边都有新提交：对话框里两种做法都是按钮，取消最左；点哪个就用哪种拉这一次。
func TestPullAskDialog(t *testing.T) {
	repo := testutil.NewRepo(t, "solo")
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	bare := filepath.Join(t.TempDir(), "solo.git")
	repo.Git("init", "-q", "--bare", bare)
	repo.Git("remote", "add", "origin", bare)
	repo.Git("push", "-q", "-u", "origin", "HEAD")
	br := repo.Git("branch", "--show-current")
	repo.Git("switch", "-q", "-c", "others")
	repo.Write("theirs.txt", "x\n")
	repo.Commit("theirs")
	repo.Git("push", "-q", "origin", "others:"+br)
	repo.Git("switch", "-q", br)
	repo.Write("mine.txt", "x\n")
	repo.Commit("mine")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	a.Exec("git.pull")
	wait("问怎么拉", func() bool { tt.Frame(); return uitest.ConfirmTitle(a) != "" })
	mustText(t, tt, br+" 和 origin/"+br+" 都有新提交")
	accessCheck(t, tt, "两种做法的确认")
	var at []float32
	for _, s := range []string{"取消", "用变基拉取", "用合并拉取"} {
		r, ok := showsIn(tt, s, 0, 1e4)
		if !ok {
			t.Fatalf("没有 %q", s)
		}
		at = append(at, r.X)
	}
	if !slices.IsSorted(at) {
		t.Errorf("从左到右该是取消、变基、合并：%v", at)
	}
	mustClick(t, tt, "用变基拉取")
	wait("变基拉取", func() bool { tt.Frame(); return uitest.Idle(r)() && uitest.Status(r).Behind == 0 })
	if got := repo.Git("log", "-2", "--format=%s"); got != "mine\ntheirs" {
		t.Errorf("变基拉取后的历史：%q", got)
	}
}
