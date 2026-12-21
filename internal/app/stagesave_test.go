package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// stageTab 打开 r 的 p，把内容改成 s，不保存。
func stageTab(a *App, r *Repo, wait func(string, func() bool), p, s string) *docs.Doc {
	d := a.Ed().OpenFile(r, p, true)
	wait("读 "+p, func() bool { return d.Buf != nil && !d.Loading })
	d.Buf.Set(s)
	return d
}

// 按整个文件暂存的每个入口：要暂存的文件在编辑器里改了没保存，先存盘，进暂存区（提交）的是看到的。
// 不在要暂存的里面的（磁盘上没改过，Git 栏里没列着）不存；磁盘上删掉了的照删掉暂存，不写回来。
func TestStageSavesFirst(t *testing.T) {
	for _, tc := range []struct {
		what string
		all  bool // 连 new/ 和删掉的一起
		do   func(a *App, r *Repo)
	}{
		{"暂存这个文件", false, func(a *App, r *Repo) { a.Ops().Stage(r, "a.txt") }},
		{"暂存选中的", true, func(a *App, r *Repo) { a.Git().StageChanges(a.Git().GitRows()) }},
		{"组头的 +", true, func(a *App, r *Repo) { a.Ops().StageUnstaged(r) }},
		{"暂存全部", true, func(a *App, r *Repo) { a.Ops().StageAll(r) }},
		{"提交全部", true, func(a *App, r *Repo) {
			PanelOf(r).CommitMsg = "全部"
			a.Git().Commit(r)
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			repo := testutil.NewRepo(t, "stage")
			for _, f := range []string{"a.txt", "clean.txt", "gone.txt"} {
				repo.Write(f, "提交的\n")
			}
			repo.Commit("初始")
			repo.Write("a.txt", "磁盘上的\n")
			repo.Write("new/n.txt", "磁盘上的\n")
			a, r, wait := dailyApp(t, repo)
			d := stageTab(a, r, wait, "a.txt", "看到的\n")
			stageTab(a, r, wait, "new/n.txt", "看到的\n")
			clean := stageTab(a, r, wait, "clean.txt", "写到一半\n")
			stageTab(a, r, wait, "gone.txt", "写到一半\n")
			if err := os.Remove(filepath.Join(repo.Root, "gone.txt")); err != nil {
				t.Fatal(err)
			}
			refresh(a, r, wait)

			tc.do(a, r)
			wait("跑完", idle(r))
			index := func(p, want string) {
				t.Helper()
				if got := repo.Git("show", ":"+p); got+"\n" != want {
					t.Errorf("暂存区里的 %s 是 %q，看到的是 %q", p, got, want)
				}
			}
			index("a.txt", "看到的\n")
			if d.Modified() {
				t.Error("a.txt 还没保存")
			}
			index("clean.txt", "提交的\n")
			if !clean.Modified() || readFile(t, repo.Root, "clean.txt") != "提交的\n" {
				t.Error("没点着它的文件也存了")
			}
			if _, err := os.Stat(filepath.Join(repo.Root, "gone.txt")); err == nil {
				t.Error("删掉的文件又写回来了")
			}
			if tc.all {
				index("new/n.txt", "看到的\n")
				if got := repo.Git("ls-files", "gone.txt"); got != "" {
					t.Errorf("删掉的没暂存：%q", got)
				}
			}
			if a.Win().Alerting() != nil || a.Win().Confirming() != nil {
				t.Errorf("弹了框：%+v %+v", a.Win().Alerting(), a.Win().Confirming())
			}
		})
	}
}

// 要存的文件在磁盘上又被别的程序改过：先问要不要覆盖。不覆盖就什么都不暂存、不提交；覆盖了才存、才暂存。
func TestStageAsksOverwrite(t *testing.T) {
	for _, commit := range []bool{false, true} {
		repo := testutil.NewRepo(t, "stage")
		repo.Write("a.txt", "提交的\n")
		repo.Write("b.txt", "提交的\n")
		repo.Commit("初始")
		repo.Write("a.txt", "磁盘上的\n")
		repo.Write("b.txt", "磁盘上的\n")
		a, r, wait := dailyApp(t, repo)
		stageTab(a, r, wait, "a.txt", "看到的\n")
		repo.Write("a.txt", "别的程序写的，更长\n")
		refresh(a, r, wait)
		do := func() { a.Ops().StageAll(r) }
		if commit {
			PanelOf(r).CommitMsg = "全部"
			do = func() { a.Git().Commit(r) }
		}
		do()
		if c := a.Win().Confirming(); c == nil || c.Title != "覆盖 a.txt？" {
			t.Fatalf("该先问要不要覆盖：%+v", c)
		}
		a.Win().Cancel()
		wait("取消之后", idle(r))
		if got := repo.Git("diff", "--cached", "--name-only"); got != "" || repo.Git("rev-list", "--count", "HEAD") != "1" {
			t.Errorf("不覆盖也暂存了 %q", got)
		}
		if got := readFile(t, repo.Root, "a.txt"); got != "别的程序写的，更长\n" {
			t.Errorf("不覆盖也写了：%q", got)
		}
		do()
		a.Win().Accept()
		wait("跑完", idle(r))
		if a, b := repo.Git("show", ":a.txt"), repo.Git("show", ":b.txt"); a != "看到的" || b != "磁盘上的" {
			t.Errorf("覆盖之后暂存的是 %q、%q", a, b)
		}
		if n := repo.Git("rev-list", "--count", "HEAD"); commit != (n == "2") {
			t.Errorf("提交了 %s 次", n)
		}
	}
}

// 冲突在编辑器里解决了还没保存就“暂存全部”：进暂存区的是解决了的，不是磁盘上带标记的。
func TestStageAllSavesResolved(t *testing.T) {
	a, r, d, wait := conflictApp(t, "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	a.Ops().ResolveConflict(d, 0, docs.TakeTheirs)
	a.Ops().StageAll(r)
	a.Win().Accept() // 有冲突的文件，先问
	wait("暂存全部", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if got := testutil.GitOut(t, r.Root, "show", ":c.txt"); got != "1\n他们的\n3" {
		t.Errorf("暂存区里是 %q", got)
	}
}
