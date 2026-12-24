package app

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 做完了说结果，一口气做完的和停下来继续完的说同一句；不说"继续合并完成"。
func TestLandedSayings(t *testing.T) {
	t.Run("合并", func(t *testing.T) {
		repo := testutil.ConflictRepo(t, "m", "a.txt", "1\n", "本地\n", "对方\n")
		repo.Git("merge", "--abort")
		a, r, wait := dailyApp(t, repo)
		a.Ops().Merge(r, branchNamed(t, r, "feature"))
		wait("停在冲突上", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
		repo.Write("a.txt", "两边\n")
		repo.Git("add", "a.txt")
		refresh(a, r, wait)
		a.Ops().ContinueOngoing(r)
		wait("继续合并", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
		if got := a.Said(); got.Kind != SayingDone || got.Text != "feature 合并进了 main" {
			t.Errorf("继续完说的是 %+v", got)
		}
		a.Ops().Merge(r, branchNamed(t, r, "feature"))
		wait("再合并一次", idle(r))
		if got := a.Said().Text; got != "feature 的提交 main 里都有了" {
			t.Errorf("已经在里面的说的是 %q", got)
		}
	})
	t.Run("还原、拣选", func(t *testing.T) {
		repo := testutil.NewRepo(t, "p")
		repo.Write("a.txt", "1\n")
		repo.Commit("base")
		repo.Write("b.txt", "b\n")
		repo.Commit("add b")
		a, r, wait := dailyApp(t, repo)
		cm := git.Commit{Hash: repo.Git("rev-parse", "HEAD"), Short: repo.Git("rev-parse", "--short", "HEAD"), Subject: "add b", Parents: []string{repo.Git("rev-parse", "HEAD~1")}}
		a.Ops().Revert(r, cm)
		if a.Win().Confirming() != nil {
			a.Win().Accept()
		}
		wait("还原", func() bool { return idle(r)() && strings.HasPrefix(repo.Git("log", "-1", "--format=%s"), "Revert") })
		if got := a.Said().Text; got != "还原了 "+cm.Short {
			t.Errorf("还原说的是 %q", got)
		}
	})
}

// 变基改写了推送过的提交：提示里给"强制推送…"，点了照样先问；没推送过的没有这个按钮。
func TestLandedForcePush(t *testing.T) {
	repo := testutil.RebaseRepo(t, "r")
	repo.Git("rebase", "--abort")
	repo.Git("switch", "-q", "main")
	bareRemote(t, repo)
	repo.Git("switch", "-q", "topic")
	repo.Git("push", "-q", "-u", "origin", "topic")
	a, r, wait := dailyApp(t, repo)
	if Rewrote(r) {
		t.Fatal("还没变基就说改写过了")
	}
	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	confirm(t, a, wait, "把 topic 变基到 main？")
	wait("变基", func() bool { return idle(r)() && (r.Extra.Ongoing != git.NoOp || r.Status.Behind > 0) })
	for r.Extra.Ongoing != git.NoOp { // 有冲突的一处处解决
		if Rewrote(r) || PushWhy(r) != "先处理进行中的变基" || PushForceWhy(r) != "先处理进行中的变基" {
			t.Errorf("停着时：改写过 %v，推送 %q，强制推送 %q", Rewrote(r), PushWhy(r), PushForceWhy(r))
		}
		repo.Git("checkout", "--theirs", "--", ".")
		repo.Git("add", "-A")
		refresh(a, r, wait)
		head := r.Extra.Progress.Head
		a.Ops().ContinueOngoing(r)
		wait("继续", func() bool { return idle(r)() && r.Extra.Progress.Head != head })
	}
	got := a.Said()
	if got.Kind != SayingDone || got.Text != "topic 变基到 main 了，和推送过的不一样了" || got.Action != "强制推送…" {
		t.Fatalf("说的是 %+v", got)
	}
	if !Rewrote(r) || PushWhy(r) != "推送过的提交改写过了，要用强制推送" || PushForceWhy(r) != "" || a.Ws.TotalBehind() != 0 {
		t.Errorf("改写过 %v，推送 %q，强制推送 %q，落后 %d", Rewrote(r), PushWhy(r), PushForceWhy(r), a.Ws.TotalBehind())
	}
	got.Run()
	if q := a.Win().Confirming(); q == nil || !q.Danger || !strings.HasPrefix(q.Title, "强制推送 topic") {
		t.Fatalf("该先问：%+v", q)
	}
	a.Win().Accept()
	wait("强制推送", func() bool { return idle(r)() && r.Status.Behind == 0 && r.Status.Ahead == 0 })
	if Rewrote(r) {
		t.Error("推完了还说改写过")
	}
}

// 中止：说回到了哪，不说"中止变基完成"；要改回去的文件里没保存的先点名，中止以后照磁盘重读，别的没保存的不动。
func TestAbortUnsaved(t *testing.T) {
	repo := testutil.ConflictRepo(t, "m", "a.txt", "1\n", "本地\n", "对方\n")
	repo.Git("merge", "--abort")
	repo.Write("other.txt", "别的\n")
	repo.Commit("other")
	a, r, wait := dailyApp(t, repo)
	a.Ops().Merge(r, branchNamed(t, r, "feature"))
	wait("停在冲突上", func() bool { return idle(r)() && r.Status.Conflicts == 1 })

	a.Ops().AbortOngoing(r)
	if q := a.Win().Confirming(); q == nil || strings.Contains(q.Message, "没保存") {
		t.Fatalf("都存了，不该说没保存：%+v", q)
	}
	a.Win().Cancel()

	d, other := a.Ed().OpenFile(r, "a.txt", true), a.Ed().OpenFile(r, "other.txt", true)
	wait("打开", func() bool { return !d.Loading && !other.Loading && d.Buf != nil && other.Buf != nil })
	d.Buf.Set("解决到一半\n")
	other.Buf.Set("改了别的\n")
	if !d.Modified() || !other.Modified() {
		t.Fatal("该有没保存的")
	}
	a.Ops().AbortOngoing(r)
	q := a.Win().Confirming()
	if q == nil || !strings.Contains(q.Message, "编辑器里没保存的也会丢掉：a.txt。") {
		t.Fatalf("没点名：%+v", q)
	}
	a.Win().Accept()
	wait("中止", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp && !d.Loading && !d.Modified() })
	if got := d.Buf.String(); got != "本地\n" || d.Conflict {
		t.Errorf("中止后标签上是 %q，和磁盘冲突 %v", got, d.Conflict)
	}
	if got := other.Buf.String(); got != "改了别的\n" || !other.Modified() {
		t.Errorf("没动到的文件：%q", got)
	}
	if got := a.Said(); got.Text != "main 回到了合并之前" {
		t.Errorf("说的是 %+v", got)
	}
}
