package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestUnstageBeforeFirstCommit：还没有提交的仓库里也能一个个取消暂存（git restore --staged 这时没有 HEAD 可比，会失败）。
func TestUnstageBeforeFirstCommit(t *testing.T) {
	r0 := testutil.NewRepo(t, "unborn")
	r0.Write("[a].txt", "a\n")
	r0.Write("a.txt", "a\n")
	r0.Git("add", "-A")
	a, r, wait := dailyApp(t, r0)
	a.Ops().Unstage(r, "[a].txt")
	wait("取消暂存", idle(r))
	if a.Win().Alerting() != nil {
		t.Fatalf("取消暂存失败：%s", a.Win().AlertShown().Msg)
	}
	if got := r0.Git("status", "--porcelain"); got != "A  a.txt\n?? [a].txt" {
		t.Errorf("取消暂存后\n%s", got)
	}
}
