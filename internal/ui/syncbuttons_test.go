package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/app"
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

	// 正在推送（排着一条）：按钮在、转圈、点不了，不会多排一条，也不收起这一段
	uitest.FakeQueued(gamma, "推送")
	tt.Frame()
	open = a.Git().GitOpen(gamma)
	if s := syncOf(uitest.Settings(a), gamma); !s.pushing || !s.pushOff || s.pushTip != "正在推送…" {
		t.Errorf("排着推送时: %+v", s)
	}
	mustClick(t, tt, "推送 gamma")
	if len(uitest.Queued(gamma)) != 1 {
		t.Errorf("正在推送时又排了一条: %d", len(uitest.Queued(gamma)))
	}
	if a.Git().GitOpen(gamma) != open {
		t.Error("点灰着的推送把 gamma 这一段收起 / 展开了")
	}
	uitest.ClearQueue(gamma)
	tt.Frame()
}
