package app

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// pullRepos 建三个都跟踪远程、都落后一个提交的临时仓库（远程上改了 a.txt 的第一行），本地各有没提交的改动：
// other 改的是别的文件，clash 改的是同一行，mine 改别的文件、还有一个没推的提交（拉取要真的变基）。
func pullRepos(t *testing.T) (repos map[string]*testutil.Repo, ws string) {
	t.Helper()
	repos = map[string]*testutil.Repo{}
	var roots []string
	for _, name := range []string{"other", "clash", "mine"} {
		r := testutil.NewRepo(t, name)
		r.Write("a.txt", "1\n2\n3\n")
		r.Write("b.txt", "b\n")
		r.Commit("base")
		bareRemote(t, r)
		r.Write("a.txt", "远程\n2\n3\n")
		r.Commit("theirs")
		r.Git("push", "-q", "origin", "main")
		r.Git("reset", "-q", "--hard", "HEAD~1")
		if name == "mine" {
			r.Write("c.txt", "c\n")
			r.Commit("mine")
		}
		if name == "clash" {
			r.Write("a.txt", "本地\n2\n3\n")
		} else {
			r.Write("b.txt", "改了没提交\n")
		}
		repos[name] = r
		roots = append(roots, r.Root)
	}
	return repos, testutil.Workspace(t, roots...)
}

// 变基方式的拉取：有没提交的改动照样拉，做完放回；放回时有冲突要说出来（git 的退出码是 0），原来的改动还在贮藏里。
func TestPullRebaseAutostash(t *testing.T) {
	repos, ws := pullRepos(t)
	a, wait := newTestApp(t, ws)
	a.W.Shared.Settings.PullMode = "rebase"
	a.Repos().RefreshAll(WhyManual)
	for _, r := range a.Ws.Repos {
		wait(r.Name+" 的状态", idle(r))
	}
	repo := func(name string) *Repo {
		for _, r := range a.Ws.Repos {
			if r.Name == name {
				return r
			}
		}
		t.Fatalf("没有仓库 %s", name)
		return nil
	}

	for _, name := range []string{"other", "mine"} {
		a.Ops().Pull(repo(name))
		wait("拉取 "+name, idle(repo(name)))
		if a.Win().Alerting() != nil || a.Ws.saying.Text != name+"：拉取完成" {
			t.Fatalf("%s：toast %q，提示 %q", name, a.Ws.saying.Text, a.Win().AlertShown().Msg)
		}
		if got := readFile(t, repos[name].Root, "a.txt"); got != "远程\n2\n3\n" {
			t.Errorf("%s 没拉下来：%q", name, got)
		}
		if got := readFile(t, repos[name].Root, "b.txt"); got != "改了没提交\n" {
			t.Errorf("%s 没提交的改动没放回：%q", name, got)
		}
		if s := repos[name].Git("stash", "list"); s != "" {
			t.Errorf("%s 还留着贮藏：%s", name, s)
		}
	}
	if log := repos["mine"].Git("log", "--format=%s"); log != "mine\ntheirs\nbase" {
		t.Errorf("mine 变基后的历史：%q", log)
	}

	clash := repo("clash")
	a.Ops().Pull(clash)
	wait("拉取 clash", func() bool { return idle(clash)() && clash.Status.Conflicts == 1 })
	if al := a.Win().Alerting(); al == nil || al.Title != "clash：拉取完成，没提交的改动放回时有冲突" || !strings.Contains(al.Msg, "还在贮藏里") {
		t.Fatalf("放回有冲突没说：%+v", al)
	}
	if s := repos["clash"].Git("stash", "show", "-p", "stash@{0}"); !strings.Contains(s, "+本地") {
		t.Errorf("贮藏里没有原来的改动：%s", s)
	}
}

// 放回有冲突的那句话，git 2.55 前后两种说法都认；放回成功、没放回但没冲突的不算。装着的 git 只说其中一种，这里照抄原文。
func TestAutostashKept(t *testing.T) {
	for _, c := range []struct {
		name, out string
		want      bool
	}{
		{"2.54 及以前", "Created autostash: 1a2b3c4\nApplying autostash resulted in conflicts.\nYour changes are safe in the stash.\n" +
			"You can run \"git stash pop\" or \"git stash drop\" at any time.\n", true},
		{"2.55 起", "Created autostash: 1a2b3c4\nYour local changes are stashed, however applying them\nresulted in conflicts.  You can either resolve the conflicts\n" +
			"and then discard the stash with \"git stash drop\", or, if you\ndo not want to resolve them now, run \"git reset --hard\" and\n" +
			"apply the local changes later by running \"git stash pop\".\n", true},
		{"放回成功", "Created autostash: 1a2b3c4\nApplied autostash.\nSuccessfully rebased and updated refs/heads/main.\n", false},
		{"没试着放回", "Autostash exists; creating a new stash entry.\nYour changes are safe in the stash.\n", false},
		{"没贮藏", "Already up to date.\n", false},
	} {
		if got := autostashKept(c.out); got != c.want {
			t.Errorf("%s：%v，要 %v", c.name, got, c.want)
		}
	}
}

// 全部拉取：不挡后面的、不一个个弹，最后点名放回有冲突的那个。
func TestPullAllRebaseAutostash(t *testing.T) {
	repos, ws := pullRepos(t)
	a, wait := newTestApp(t, ws)
	a.W.Shared.Settings.PullMode = "rebase"
	a.Repos().RefreshAll(WhyManual)
	allIdle := func() bool {
		for _, r := range a.Ws.Repos {
			if !idle(r)() {
				return false
			}
		}
		return a.Ws.Net.Batch == nil
	}
	wait("状态", allIdle)
	a.Exec("git.pullAll")
	wait("全部拉取", allIdle)
	if a.Ws.saying.Text != "全部拉取完成：成功 3 个" {
		t.Errorf("汇总：%q", a.Ws.saying.Text)
	}
	al := a.Win().Alerting()
	if al == nil || !strings.HasPrefix(al.Title, "全部拉取") || !strings.HasPrefix(al.Msg, "clash：") {
		t.Fatalf("没点名放回有冲突的仓库：%+v", al)
	}
	for name, r := range repos {
		if got := r.Git("rev-list", "--count", "HEAD..origin/main"); got != "0" {
			t.Errorf("%s 还落后 %s", name, got)
		}
	}
}

// 变基到：放回有冲突时也说（同一个出口）。
func TestRebaseOntoAutostashConflict(t *testing.T) {
	repo := testutil.NewRepo(t, "onto")
	repo.Write("a.txt", "1\n2\n")
	repo.Commit("base")
	repo.Git("switch", "-q", "-c", "topic")
	repo.Write("t.txt", "t\n")
	repo.Commit("topic")
	repo.Git("switch", "-q", "main")
	repo.Write("a.txt", "main\n2\n")
	repo.Commit("main change")
	repo.Git("switch", "-q", "topic")
	repo.Write("a.txt", "本地\n2\n")
	a, r, wait := dailyApp(t, repo)
	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	confirm(t, a, wait, "把 topic 变基到 main？")
	wait("变基到 main", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
	if al := a.Win().Alerting(); al == nil || al.Title != "变基到 main 完成，没提交的改动放回时有冲突" {
		t.Fatalf("放回有冲突没说：%+v", al)
	}
}

// 拉取停在冲突上不是失败：横幅接手，说一句停在哪，不弹红框；全部拉取的汇总里单说，不算进失败的。
func TestPullStopsOnConflict(t *testing.T) {
	for _, mode := range []string{"rebase", "merge"} {
		t.Run(mode, func(t *testing.T) {
			mine := testutil.NewRepo(t, "mine")
			mine.Write("a.txt", "1\n")
			mine.Commit("base")
			bareRemote(t, mine)
			mine.Write("a.txt", "远程\n")
			mine.Commit("theirs")
			mine.Git("push", "-q", "origin", "main")
			mine.Git("reset", "-q", "--hard", "HEAD~1")
			mine.Write("a.txt", "本地\n")
			mine.Commit("mine")

			a, wait := newTestApp(t, testutil.Workspace(t, mine.Root))
			a.W.Shared.Settings.PullMode = mode
			r := a.Ws.Repos[0]
			a.Repos().RefreshRepo(r, WhyManual)
			wait("状态", idle(r))
			a.Ops().Pull(r)
			wait("拉取", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
			if al := a.Win().Alerting(); al != nil {
				t.Fatalf("停在冲突上弹了红框：%q %q", al.Title, al.Msg)
			}
			if got := a.Ws.saying; got.Kind != SayingNot || got.Text != "拉取停下了：1 个文件有冲突" || got.Action != "打开 a.txt" {
				t.Errorf("说的是 %+v", got)
			}

			if mode == "rebase" {
				mine.Git("rebase", "--abort")
			} else {
				mine.Git("merge", "--abort")
			}
			a.Repos().RefreshRepo(r, WhyManual)
			wait("中止后的状态", func() bool { return idle(r)() && r.Status.Conflicts == 0 && r.Extra.Ongoing == git.NoOp })
			a.Ws.saying = Saying{}
			a.Ops().PullAll()
			wait("全部拉取", func() bool { return a.Ws.Net.Batch == nil && idle(r)() })
			if got := a.Ws.saying; got.Kind != SayingNot || got.Text != "全部拉取完成：成功 0 个，1 个停在冲突上（mine）" {
				t.Errorf("汇总说的是 %+v", got)
			}
		})
	}
}
