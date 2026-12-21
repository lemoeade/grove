package ui

import (
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// git 操作跑完、监听报 .git 变了的重读一般几十毫秒就完：读满 readWait 之前段头照旧显示原来的改动数，
// 状态栏也不换成"正在刷新…"，不然每做一次 git 操作段头右边就在转圈和数字之间跳一下，拉取 / 推送按钮跟着挪。
// 读得久的、还没读过的、手动刷新的照样转圈。
func TestRepoReadSpinnerWaits(t *testing.T) {
	repo := testutil.NewRepo(t, "readwait")
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	repo.Write("a.txt", "b\n")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.UseRepo(r)
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	if a.Git().GitOpen(r) { // 收着的段头上才写改动数
		a.Git().ToggleGitRepo(r)
	}
	tt.Frame()
	// 段头的改动数（状态栏里也有一处，按个数比）
	count := func() int { return countText(tt, changeSummary(uitest.Status(r))) }
	idle := count()
	if idle == 0 {
		t.Fatalf("段头没有改动数：texts=%q", tt.Texts())
	}

	reading := func(why string, since time.Duration) {
		t.Cleanup(uitest.FakeLoading(r, why, since))
		tt.Frame()
	}

	// 刚开始读（git 操作之后）：不转圈
	reading(app.WhyOp, 0)
	if count() != idle || tt.HasText("正在刷新…") {
		t.Fatalf("刚开始读就换成了在读：texts=%q", tt.Texts())
	}
	reading(app.WhyWatchGit, readWait/2)
	if count() != idle || tt.HasText("正在刷新…") {
		t.Fatalf("监听来的重读不到 readWait 就换成了在读：texts=%q", tt.Texts())
	}

	// 读满 readWait：转圈
	reading(app.WhyOp, readWait+100*time.Millisecond)
	if count() != idle-1 || !tt.HasText("正在刷新…") {
		t.Fatalf("读了很久还不显示在读：texts=%q", tt.Texts())
	}

	// 手动刷新：马上转圈
	reading(app.WhyManual, 0)
	if count() != idle-1 || !tt.HasText("正在刷新…") {
		t.Fatalf("手动刷新没马上显示在读：texts=%q", tt.Texts())
	}
}
