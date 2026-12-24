package app

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// stashClash 是一个仓库：贮藏里改了 a.txt、b.txt、加了 n.txt，之后 main 上又改了 a.txt 的同一行。
func stashClash(t *testing.T) *testutil.Repo {
	repo := testutil.NewRepo(t, "st")
	repo.Write("a.txt", "1\n")
	repo.Write("b.txt", "b\n")
	repo.Write("c.txt", "c\n")
	repo.Commit("base")
	repo.Write("a.txt", "贮藏的\n")
	repo.Write("b.txt", "也改了\n")
	repo.Write("n.txt", "新的\n")
	repo.Git("add", "n.txt")
	repo.Git("stash", "push", "-q", "-m", "wip")
	repo.Write("a.txt", "主线上的\n")
	repo.Commit("main change")
	return repo
}

func kindsOf(r *Repo) map[string]git.Kind {
	m := map[string]git.Kind{}
	for _, ch := range r.Status.Changes {
		m[ch.Path] = ch.Kind
	}
	return m
}

// 弹出贮藏时有冲突：不是失败，只说一句，按钮打开那个文件；没冲突的文件照样是没暂存的，解决完的也是；都解决了说贮藏还留着，
// 按钮去丢掉它（先问）。
func TestStashPopConflict(t *testing.T) {
	repo := stashClash(t)
	repo.Write("c.txt", "放回之前就暂存着\n")
	repo.Git("add", "c.txt")
	a, r, wait := dailyApp(t, repo)
	a.Git().StashPop(r)
	wait("弹出", func() bool { return idle(r)() && r.Status.Conflicts == 1 && kindsOf(r)["b.txt"] == git.Unstaged })
	got := a.Said()
	if a.Win().Alerting() != nil || got.Kind != SayingNot || got.Text != "放回的改动里 1 个文件有冲突，贮藏还留着" || got.Action != "打开 a.txt" {
		t.Fatalf("说的是 %+v，出错框 %+v", got, a.Win().AlertShown())
	}
	if k := kindsOf(r); k["n.txt"] != git.Staged || k["c.txt"] != git.Staged {
		t.Errorf("新加的、原来就暂存着的该还是暂存：%v", k)
	}
	got.Run()
	d := a.Ed().CurrentDoc()
	if d == nil || d.Rel != "a.txt" {
		t.Fatalf("按钮该打开 a.txt：%+v", d)
	}
	wait("读完", func() bool { return !d.Loading && d.Buf != nil })

	repo.Write("a.txt", "两边\n")
	refresh(a, r, wait)
	wait("标签跟上磁盘", func() bool { return d.Buf.String() == "两边\n" })
	a.TakeSaid()
	a.Ops().MarkResolvedPath(r, "a.txt")
	wait("解决完", func() bool { return idle(r)() && r.Status.Conflicts == 0 && a.Said().Action == "丢弃贮藏…" })
	if k := kindsOf(r); k["a.txt"] != git.Unstaged {
		t.Errorf("解决完的该是没暂存的：%v", k)
	}
	if got := a.Said().Text; got != "冲突都解决了，那份贮藏还留着" {
		t.Errorf("说的是 %q", got)
	}
	a.Said().Run()
	if q := confirm(t, a, wait, "丢弃贮藏“wip”？"); !q.Danger || !strings.Contains(q.Message, " 3 个文件") {
		t.Fatalf("丢贮藏该先问、说里面有几个文件：%+v", q)
	}
	wait("丢掉", func() bool { return idle(r)() && len(r.Extra.Stashes) == 0 })
}

// 应用贮藏时有冲突：同样说一句；贮藏本来就留着，解决完不问要不要丢。
func TestStashApplyConflict(t *testing.T) {
	repo := stashClash(t)
	a, r, wait := dailyApp(t, repo)
	a.Git().StashApply(r, r.Extra.Stashes[0])
	wait("应用", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
	if got := a.Said(); got.Kind != SayingNot || got.Action != "打开 a.txt" || a.Win().Alerting() != nil {
		t.Fatalf("说的是 %+v，出错框 %+v", got, a.Win().AlertShown())
	}
	repo.Write("a.txt", "两边\n")
	refresh(a, r, wait)
	a.Ops().MarkResolvedPath(r, "a.txt")
	wait("解决完", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if got := a.Said(); got.Action == "丢弃贮藏…" || len(r.Extra.Stashes) != 1 {
		t.Errorf("应用的不该问丢不丢：%+v，还有 %d 份", got, len(r.Extra.Stashes))
	}
	if k := kindsOf(r); k["a.txt"] != git.Unstaged {
		t.Errorf("解决完的该是没暂存的：%v", k)
	}
}

// 没冲突的弹出照旧：说完成，贮藏没了，改动没暂存。
func TestStashPopClean(t *testing.T) {
	repo := stashClash(t)
	repo.Git("reset", "-q", "--hard", "HEAD~1")
	a, r, wait := dailyApp(t, repo)
	a.Git().StashPop(r)
	wait("弹出", func() bool { return idle(r)() && len(r.Extra.Stashes) == 0 && len(r.Status.Changes) == 3 })
	if got := a.Said(); got.Kind != SayingDone || a.Win().Alerting() != nil {
		t.Errorf("说的是 %+v", got)
	}
	if k := kindsOf(r); k["a.txt"] != git.Unstaged || k["b.txt"] != git.Unstaged {
		t.Errorf("该是没暂存的：%v", k)
	}
}

// 变基完放回自动贮藏时有冲突：解决完是没暂存的，问的正是留下来的那份自动贮藏，不是别的。
func TestAutostashResolved(t *testing.T) {
	repo := testutil.NewRepo(t, "au")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.Git("switch", "-q", "-c", "topic")
	repo.Write("t.txt", "t\n")
	repo.Commit("topic")
	repo.Git("switch", "-q", "main")
	repo.Write("a.txt", "main\n")
	repo.Commit("main change")
	repo.Git("switch", "-q", "topic")
	repo.Write("t.txt", "先前的\n")
	repo.Git("stash", "push", "-q", "-m", "先前的一份")
	repo.Write("a.txt", "本地\n")
	a, r, wait := dailyApp(t, repo)
	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	confirm(t, a, wait, "把 topic 变基到 main？")
	wait("变基", func() bool { return idle(r)() && r.Status.Conflicts == 1 && len(r.Extra.Stashes) == 2 })
	repo.Write("a.txt", "两边\n")
	refresh(a, r, wait)
	a.Ops().MarkResolvedPath(r, "a.txt")
	wait("解决完", func() bool { return idle(r)() && r.Status.Conflicts == 0 && a.Said().Action == "丢弃贮藏…" })
	if k := kindsOf(r); k["a.txt"] != git.Unstaged {
		t.Errorf("解决完的该是没暂存的：%v", k)
	}
	a.Said().Run()
	wait("问丢不丢", func() bool { return a.Win().Confirming() != nil })
	a.Win().Accept()
	wait("丢掉", func() bool { return idle(r)() && len(r.Extra.Stashes) == 1 })
	if got := r.Extra.Stashes[0].Message; !strings.Contains(got, "先前的一份") {
		t.Errorf("丢错了，留下的是 %q", got)
	}
}

// 合并停在冲突上的照旧：标记为已解决是暂存。
func TestResolveStagesInMerge(t *testing.T) {
	repo := testutil.ConflictRepo(t, "m", "a.txt", "1\n", "本地\n", "对方\n")
	a, r, wait := dailyApp(t, repo)
	repo.Write("a.txt", "两边\n")
	refresh(a, r, wait)
	a.Ops().MarkResolvedPath(r, "a.txt")
	wait("解决完", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if k := kindsOf(r); k["a.txt"] != git.Staged {
		t.Errorf("合并里解决完的该暂存：%v", k)
	}
}
