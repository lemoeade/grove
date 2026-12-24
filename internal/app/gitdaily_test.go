package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// dailyApp 在仓库上开应用、读好状态。
func dailyApp(t *testing.T, repo *testutil.Repo) (*App, *Repo, func(string, func() bool)) {
	t.Helper()
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	return a, r, wait
}

// refresh 重读状态（测试里在应用外面动过仓库之后）。
func refresh(a *App, r *Repo, wait func(string, func() bool)) {
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读状态", idle(r))
}

// branchNamed 是仓库里叫 name 的分支（本地或 origin/x）。
func branchNamed(t *testing.T, r *Repo, name string) git.Branch {
	t.Helper()
	for _, b := range r.Branches {
		if b.Name == name {
			return b
		}
	}
	t.Fatalf("没有分支 %s: %+v", name, r.Branches)
	return git.Branch{}
}

// commitNamed 是所有分支里标题是 subject 的提交（带 Parents）。
func commitNamed(t *testing.T, root, subject string) git.Commit {
	t.Helper()
	cs, err := git.Log(context.Background(), root, 0, 100, git.LogQuery{All: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.Subject == subject {
			return c
		}
	}
	t.Fatalf("没有提交 %q", subject)
	return git.Commit{}
}

// confirm 等确认框出来（问话可能在后台数完提交才问），检查标题，点确认。
func confirm(t *testing.T, a *App, wait func(string, func() bool), title string) *ConfirmReq {
	t.Helper()
	wait("确认框", func() bool { return a.Win().Confirming() != nil })
	c := a.Win().Confirming()
	if c.Title != title {
		t.Fatalf("问的是 %q，不是 %q（%s）", c.Title, title, c.Message)
	}
	a.Win().Cancel()
	c.Fn()
	waitReplace(wait, a) // 确认的是全部替换时：等后台写完（别的确认没有在写的替换，直接过）
	return c
}

// bareRemote 建一个裸仓库当 origin，repo 推上去并设置上游。
func bareRemote(t *testing.T, repo *testutil.Repo) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", remote)
	repo.Git("remote", "add", "origin", remote)
	repo.Git("push", "-q", "-u", "origin", "main")
	return remote
}

// pushedByOthers 在 main 上由别人推了一个提交（把 file 写成 text），本地抓取过、没拉。不在本地的 main 上提交再退回来：
// 那样推送过的提交是本地改写掉的（Rewrote），该强制推送，不是拉取。
func pushedByOthers(repo *testutil.Repo, file, text, msg string) {
	repo.Git("switch", "-q", "-c", "others")
	repo.Write(file, text)
	repo.Commit(msg)
	repo.Git("push", "-q", "origin", "others:main")
	repo.Git("switch", "-q", "main")
	repo.Git("branch", "-q", "-D", "others")
}

// 合并：能快进的、两边都有提交的（生成合并提交）、冲突的（停在 Merging，交给横幅，不弹失败）；
// HEAD 分离、有进行中的操作时两个子菜单灰着。
func TestMergeBranch(t *testing.T) {
	repo := testutil.NewRepo(t, "merge")
	repo.Write("f.txt", "1\n2\n3\n")
	repo.Commit("base")
	repo.Git("switch", "-q", "-c", "ff")
	repo.Write("ff.txt", "ff\n")
	repo.Commit("ff one")
	repo.Git("switch", "-q", "-c", "side", "main")
	repo.Write("side.txt", "side\n")
	repo.Commit("side one")
	repo.Git("switch", "-q", "-c", "clash", "main")
	repo.Write("f.txt", "1\nC\n3\n")
	repo.Commit("clash one")
	repo.Git("switch", "-q", "main")
	a, r, wait := dailyApp(t, repo)
	if why := RefWhy(r); why != "" {
		t.Fatalf("在 main 上应能合并：%q", why)
	}

	a.Ops().Merge(r, branchNamed(t, r, "ff"))
	wait("合并 ff", idle(r))
	if a.Ws.saying.Text != "ff 合并进了 main" || a.Win().Alerting() != nil {
		t.Fatalf("toast %q alert %v %q", a.Ws.saying.Text, a.Win().Alerting() != nil, a.Win().AlertShown().Msg)
	}
	repo.Git("merge-base", "--is-ancestor", "ff", "HEAD")

	repo.Write("f.txt", "1\nM\n3\n")
	repo.Commit("main change")
	repo.Git("tag", "side", "ff") // 有同名的标签：git 先认标签，合并的还得是分支
	newer := []string{"fetch", "-q", "."}
	for i := range git.MaxTags { // 比它新的标签有一大堆，标签菜单里列不到它
		newer = append(newer, fmt.Sprintf("HEAD:refs/tags/a%03d", i))
	}
	repo.Git(newer...)
	refresh(a, r, wait)
	if slices.ContainsFunc(r.Tags, func(t git.Tag) bool { return t.Name == "side" }) {
		t.Fatal("要的是列不到的标签")
	}
	a.Ops().Merge(r, branchNamed(t, r, "side"))
	wait("合并 side", idle(r))
	if parents := strings.Fields(repo.Git("log", "-1", "--format=%P")); len(parents) != 2 {
		t.Fatalf("两边都有提交应生成合并提交：父提交 %v", parents)
	}
	if got := repo.Git("log", "-1", "--format=%s"); got != "Merge branch 'heads/side'" {
		t.Errorf("合并提交的标题 %q", got)
	}

	a.Ops().Merge(r, branchNamed(t, r, "clash"))
	wait("合并 clash", func() bool { return idle(r)() && r.Extra.Ongoing == git.Merging })
	if a.Win().Alerting() != nil || !strings.HasSuffix(a.Ws.saying.Text, "停下了：1 个文件有冲突") || a.Ws.saying.Action != "打开 f.txt" {
		t.Fatalf("冲突应交给横幅：toast %q alert %v %q", a.Ws.saying.Text, a.Win().Alerting() != nil, a.Win().AlertShown().Msg)
	}
	if r.Status.Conflicts != 1 || OngoingTitle(r) == "" {
		t.Fatalf("冲突 %d 横幅 %q", r.Status.Conflicts, OngoingTitle(r))
	}
	if why := RefWhy(r); why != "先处理进行中的合并" {
		t.Fatalf("合并中应灰：%q", why)
	}
	repo.Git("merge", "--abort")
	repo.Git("switch", "-q", "--detach", "HEAD")
	refresh(a, r, wait)
	if why := RefWhy(r); why != "HEAD 不在分支上" {
		t.Fatalf("HEAD 分离应灰：%q", why)
	}
}

// 变基到：先在后台数提交、问（N 个重写，M 个推送过），带着 --autostash，未提交的改动做完放回；
// 冲突时停在 Rebasing，交给横幅。
func TestRebaseOnto(t *testing.T) {
	repo := testutil.NewRepo(t, "rebase")
	repo.Write("f.txt", "1\n2\n3\n")
	repo.Write("g.txt", "g\n")
	repo.Commit("base")
	bareRemote(t, repo)
	repo.Git("switch", "-q", "-c", "topic")
	repo.Write("t1.txt", "t1\n")
	repo.Commit("topic one")
	repo.Git("push", "-q", "-u", "origin", "topic")
	repo.Write("t2.txt", "t2\n")
	repo.Commit("topic two")
	repo.Git("switch", "-q", "main")
	repo.Write("m.txt", "m\n")
	repo.Commit("main change")
	repo.Git("switch", "-q", "topic")
	repo.Write("g.txt", "改了没提交\n")
	repo.Git("tag", "main", "main~1") // 有同名的标签：数的、变基到的都还得是分支
	a, r, wait := dailyApp(t, repo)

	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	c := confirm(t, a, wait, "把 topic 变基到 main？")
	for _, s := range []string{"当前分支的 2 个提交会重写。", "其中 1 个推送过，做完要强制推送。", "没提交的改动先自动贮藏"} {
		if !strings.Contains(c.Message, s) {
			t.Errorf("问话里没有 %q：%s", s, c.Message)
		}
	}
	wait("变基到 main", idle(r))
	if a.Ws.saying.Text != "topic 变基到 main 了，和推送过的不一样了" || a.Win().Alerting() != nil {
		t.Fatalf("toast %q alert %v %q", a.Ws.saying.Text, a.Win().Alerting() != nil, a.Win().AlertShown().Msg)
	}
	if log := repo.Git("log", "--format=%s"); log != "topic two\ntopic one\nmain change\nbase" {
		t.Fatalf("变基后的历史:\n%s", log)
	}
	if data, _ := os.ReadFile(filepath.Join(repo.Root, "g.txt")); string(data) != "改了没提交\n" {
		t.Fatalf("自动贮藏的改动没放回：%q", data)
	}
	if s := repo.Git("stash", "list"); s != "" {
		t.Fatalf("贮藏应已放回：%s", s)
	}

	repo.Git("tag", "-d", "main")

	// 已经在 main 上面了：不问、不跑，只提示
	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	wait("数提交", func() bool { return a.Ws.saying.Text == "topic 已经在 main 上面了，不用变基" })
	if a.Win().Confirming() != nil || r.Ops.Busy != "" {
		t.Fatal("不用变基时不该问、不该跑")
	}
	// 当前分支没有自己的提交：问的是快进
	repo.Git("switch", "-q", "-c", "late", "main~1")
	refresh(a, r, wait)
	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	c = confirm(t, a, wait, "把 late 变基到 main？")
	if !strings.Contains(c.Message, "快进") {
		t.Errorf("没有要重写的提交：%s", c.Message)
	}
	wait("变基到 main", func() bool { return idle(r)() && r.Extra.Head == repo.Git("rev-parse", "main") })
	repo.Git("switch", "-q", "topic")

	repo.Git("switch", "-q", "main")
	repo.Write("f.txt", "1\nM\n3\n")
	repo.Commit("main clash")
	repo.Git("switch", "-q", "topic")
	repo.Write("f.txt", "1\nT\n3\n")
	repo.Commit("topic clash")
	refresh(a, r, wait)
	a.Ops().RebaseOnto(r, branchNamed(t, r, "main"))
	confirm(t, a, wait, "把 topic 变基到 main？")
	wait("变基停下", func() bool { return idle(r)() && r.Extra.Ongoing == git.Rebasing })
	if a.Win().Alerting() != nil || !strings.HasSuffix(a.Ws.saying.Text, "停下了：1 个文件有冲突") || a.Ws.saying.Action != "打开 f.txt" {
		t.Fatalf("冲突应交给横幅：toast %q alert %v %q", a.Ws.saying.Text, a.Win().Alerting() != nil, a.Win().AlertShown().Msg)
	}
}

// 拣选不问；HEAD、合并提交灰着。还原先问，生成反过来的提交；合并提交灰着。
func TestCherryPickRevert(t *testing.T) {
	repo := testutil.NewRepo(t, "pick")
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	repo.Git("switch", "-q", "-c", "other")
	repo.Write("x.txt", "x\n")
	repo.Commit("add x")
	repo.Git("switch", "-q", "main")
	repo.Write("b.txt", "b\n")
	repo.Commit("add b")
	repo.Git("switch", "-q", "-c", "merged")
	repo.Git("merge", "-q", "--no-ff", "-m", "merge other", "other")
	repo.Git("switch", "-q", "main")
	a, r, wait := dailyApp(t, repo)

	head := commitNamed(t, repo.Root, "add b")
	if why := PickWhy(r, head); why != "就是 HEAD" {
		t.Errorf("HEAD 的拣选应灰：%q", why)
	}
	mc := commitNamed(t, repo.Root, "merge other")
	if why := PickWhy(r, mc); why != "合并提交" {
		t.Errorf("合并提交的拣选应灰：%q", why)
	}
	if why := RevertWhy(r, mc); why != "合并提交，到终端里 revert -m" {
		t.Errorf("合并提交的还原应灰：%q", why)
	}

	x := commitNamed(t, repo.Root, "add x")
	// 右栏读着所有分支的历史：HEAD 往前的灰着，别的分支上的能拣
	cs, err := git.Log(context.Background(), repo.Root, 0, 100, git.LogQuery{All: true})
	if err != nil {
		t.Fatal(err)
	}
	HistOf(r).Commits = cs
	if why := PickWhy(r, commitNamed(t, repo.Root, "base")); why != "HEAD 里已经有了" {
		t.Errorf("HEAD 往前的提交拣选应灰：%q", why)
	}
	if why := PickWhy(r, x); why != "" {
		t.Errorf("别的分支上的提交应能拣：%q", why)
	}
	a.Ops().CherryPick(r, x)
	if a.Win().Confirming() != nil {
		t.Fatal("拣选不该问")
	}
	wait("拣选", idle(r))
	if a.Ws.saying.Text != x.Short+" 拣选到 main 了" {
		t.Fatalf("toast %q alert %q", a.Ws.saying.Text, a.Win().AlertShown().Msg)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "x.txt")); err != nil {
		t.Fatal("拣选后应有 x.txt")
	}

	b := commitNamed(t, repo.Root, "add b")
	a.Ops().Revert(r, b)
	if r.Ops.Busy != "" || len(r.Ops.Queue) != 0 {
		t.Fatal("还原没先问就跑了")
	}
	c := confirm(t, a, wait, "还原 "+b.Short+"？")
	if !strings.Contains(c.Message, "add b") {
		t.Errorf("问话 %q", c.Message)
	}
	wait("还原", idle(r))
	if got := repo.Git("log", "-1", "--format=%s"); got != `Revert "add b"` {
		t.Fatalf("还原的提交 %q", got)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "b.txt")); !os.IsNotExist(err) {
		t.Fatal("还原后 b.txt 应没了")
	}
}

// 重置三档都先问，问话带离开的提交数；硬重置带工作区里会丢的改动数（未跟踪的不算，也不动）、按钮换成"重置并丢弃改动"。
func TestResetModes(t *testing.T) {
	repo := testutil.NewRepo(t, "reset")
	repo.Write("a.txt", "1\n")
	repo.Write("b.txt", "1\n")
	repo.Commit("c1")
	repo.Write("a.txt", "2\n")
	repo.Commit("c2")
	repo.Write("a.txt", "3\n")
	repo.Commit("c3")
	tip := repo.Git("rev-parse", "HEAD")
	a, r, wait := dailyApp(t, repo)
	c1 := commitNamed(t, repo.Root, "c1")
	if why := ResetWhy(r, commitNamed(t, repo.Root, "c3")); why != "就是 HEAD" {
		t.Errorf("HEAD 的重置应灰：%q", why)
	}

	for _, tc := range []struct {
		mode             ResetMode
		name             string
		staged, unstaged int
	}{{ResetSoft, "软", 1, 0}, {ResetMixed, "混合", 0, 1}} {
		a.Ops().ResetTo(r, c1, tc.mode)
		c := confirm(t, a, wait, tc.name+"重置到 "+c1.Short+"？")
		if want := "HEAD 和分支 main 会退到 " + c1.Short + "，中间的 2 个提交只能从 reflog 找回。"; c.Message != want || c.Button != "重置" || c.Danger {
			t.Errorf("%v 问话 %q 按钮 %q 危险 %v", tc.mode, c.Message, c.Button, c.Danger)
		}
		wait("重置", idle(r))
		if r.Extra.Head != c1.Hash || r.Status.Staged != tc.staged || r.Status.Unstaged != tc.unstaged {
			t.Errorf("%v 后 HEAD %s 暂存 %d 未暂存 %d", tc.mode, git.Short(r.Extra.Head), r.Status.Staged, r.Status.Unstaged)
		}
		repo.Git("reset", "-q", "--hard", tip)
		refresh(a, r, wait)
	}

	repo.Write("a.txt", "乱改\n")
	repo.Write("new.txt", "未跟踪\n")
	refresh(a, r, wait)
	a.Ops().ResetTo(r, c1, ResetHard)
	c := confirm(t, a, wait, "硬重置到 "+c1.Short+"？")
	if !strings.Contains(c.Message, "工作区里 1 处未提交的改动也会丢，不能撤销。") || c.Button != "重置并丢弃改动" || !c.Danger {
		t.Errorf("硬重置问话 %q 按钮 %q 危险 %v", c.Message, c.Button, c.Danger)
	}
	wait("硬重置", idle(r))
	// 问着的时候别处又改了一个文件：问的 1 处里没有它，不重置
	repo.Git("reset", "-q", "--hard", tip)
	repo.Write("a.txt", "乱改\n")
	refresh(a, r, wait)
	a.Ops().ResetTo(r, c1, ResetHard)
	wait("确认框", func() bool { return a.Win().Confirming() != nil })
	repo.Write("b.txt", "agent 改的\n")
	a.Win().Accept()
	wait("不重置", idle(r))
	if data, _ := os.ReadFile(filepath.Join(repo.Root, "b.txt")); string(data) != "agent 改的\n" || repo.Git("rev-parse", "HEAD") != tip {
		t.Errorf("没问到的改动丢了：b.txt %q", data)
	}
	if a.Win().Alerting() == nil || a.Win().AlertShown().Msg != "b.txt 又有了新的改动，这次没做；看一眼再试" {
		t.Fatalf("该说一声：%+v", a.Win().AlertShown())
	}
	a.Win().Dismiss(a.Win().Alerting())
	a.Ops().ResetTo(r, c1, ResetHard)
	confirm(t, a, wait, "硬重置到 "+c1.Short+"？")
	wait("硬重置", idle(r))
	if data, _ := os.ReadFile(filepath.Join(repo.Root, "a.txt")); string(data) != "1\n" {
		t.Errorf("硬重置后 a.txt %q", data)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "new.txt")); err != nil {
		t.Error("未跟踪的文件不该动")
	}
}

// 硬重置到的提交里有、后来不再跟踪的文件（.env 先提交了，再 git rm --cached、忽略掉）：git 不说一声就盖掉磁盘上的那份，问话里要写明；
// 一样的、只是改了大小写的不写。
func TestHardResetOverUntracked(t *testing.T) {
	repo := testutil.NewRepo(t, "reset")
	repo.Write(".env", "KEY=例子\n")
	repo.Write("same.env", "一样\n")
	repo.Write("Case.txt", "1\n")
	repo.Commit("c1")
	repo.Git("rm", "-q", "--cached", ".env", "same.env")
	repo.Git("mv", "Case.txt", "case.txt")
	repo.Write(".gitignore", "*.env\n")
	repo.Commit("c2")
	repo.Write(".env", "KEY=真的\n")
	a, r, wait := dailyApp(t, repo)
	c1 := commitNamed(t, repo.Root, "c1")
	a.Ops().ResetTo(r, c1, ResetHard)
	c := confirm(t, a, wait, "硬重置到 "+c1.Short+"？")
	if !strings.Contains(c.Message, "1 个没跟踪的文件（.env）") {
		t.Errorf("没说会盖掉 .env：%q", c.Message)
	}
	wait("硬重置", idle(r))
	if got := readFile(t, repo.Root, ".env"); got != "KEY=例子\n" {
		t.Errorf("git 没盖掉 .env（%q），不用说了", got)
	}
}

// 那边新加的文件这里忽略着、磁盘上有自己的一份：合并、变基、拣选时 git 不说一声就盖掉，这里停下来说是哪个。
// 内容一样的、自己这边从跟踪里去掉的（合并不会放回来）不拦。
func TestMergeKeepsIgnored(t *testing.T) {
	repo := testutil.NewRepo(t, "merge")
	repo.Write("a.txt", "a\n")
	repo.Write("untracked.env", "一\n")
	repo.Commit("c1")
	repo.Git("switch", "-q", "-c", "theirs")
	repo.Write(".env", "KEY=例子\n")
	repo.Write("same.env", "一样\n")
	repo.Commit("加了 .env")
	repo.Git("switch", "-q", "main")
	repo.Git("rm", "-q", "--cached", "untracked.env")
	repo.Write(".gitignore", "*.env\n")
	repo.Commit("c2")
	repo.Write(".env", "KEY=真的\n")
	repo.Write("same.env", "一样\n")
	repo.Write("untracked.env", "二\n")
	a, r, wait := dailyApp(t, repo)
	head := r.Extra.Head
	for _, tc := range []struct {
		name string
		do   func()
	}{
		{"合并", func() { a.Ops().Merge(r, git.Branch{Name: "theirs"}) }},
		{"变基", func() {
			a.Ops().RebaseOnto(r, git.Branch{Name: "theirs"})
			confirm(t, a, wait, "把 main 变基到 theirs？")
		}},
		{"拣选", func() { a.Ops().CherryPick(r, commitNamed(t, repo.Root, "加了 .env")) }},
	} {
		tc.do()
		wait(tc.name, func() bool { return idle(r)() && a.Win().Alerting() != nil })
		if m := a.Win().Alerting().Msg; !strings.Contains(m, ".env") || strings.Contains(m, "same.env") || strings.Contains(m, "untracked.env") {
			t.Errorf("%s：只该说 .env：%q", tc.name, m)
		}
		a.Win().Dismiss(a.Win().Alerting())
		if got := readFile(t, repo.Root, ".env"); got != "KEY=真的\n" || r.Extra.Head != head {
			t.Errorf("%s没停下：.env 是 %q", tc.name, got)
		}
	}
	repo.Write(".env", "KEY=例子\n")
	a.Ops().Merge(r, git.Branch{Name: "theirs"})
	wait("合并", func() bool { return idle(r)() && r.Extra.Head != head })
	if got := readFile(t, repo.Root, "untracked.env"); got != "二\n" {
		t.Errorf("untracked.env 是 %q", got)
	}
}

// 优化仓库：点了确认才写，写的是 git 自己的两样缓存，设置、状态和工作区的文件都不变，之后的新文件照样看得见。
func TestOptimize(t *testing.T) {
	repo := testutil.NewRepo(t, "optimize")
	repo.Write("a.txt", "a\n")
	repo.Commit("c1")
	repo.Write("dir/new.txt", "没跟踪\n")
	a, r, wait := dailyApp(t, repo)
	graph := filepath.Join(repo.Root, ".git", "objects", "info", "commit-graph")
	cached := func() bool { return strings.Contains(readFile(t, repo.Root, ".git/index"), "UNTR") }
	config, status := readFile(t, repo.Root, ".git/config"), repo.Git("status", "--porcelain")
	a.Exec("git.optimize")
	if q := a.Win().Confirming(); q == nil || q.Danger || testutil.Exists(graph) || cached() {
		t.Fatalf("该先问：%+v", q)
	}
	a.Win().Accept()
	wait("优化仓库", func() bool { return idle(r)() && a.Ws.saying.Text == "优化仓库完成" })
	if !testutil.Exists(graph) || !cached() {
		t.Errorf("没写缓存：提交图 %v，未跟踪 %v", testutil.Exists(graph), cached())
	}
	if got := readFile(t, repo.Root, ".git/config"); got != config {
		t.Errorf("改了设置：%s", got)
	}
	if got := repo.Git("status", "--porcelain"); got != status {
		t.Errorf("状态变了：%q，原来 %q", got, status)
	}
	repo.Write("dir/second.txt", "又一个\n")
	repo.Write("top.txt", "又一个\n")
	refresh(a, r, wait)
	if r.Status.Untracked != 2 { // dir/ 和 top.txt
		t.Errorf("之后新建的文件没看见：%+v", r.Status)
	}
}

// 拉取带来一个这里忽略着的文件：git pull 不说一声就盖掉，所以抓完先核对。三种拉取方式、同步和全部拉取都停下来，文件原样；
// 挪开了再拉就拉下来，reflog 里照样是 pull。
func TestPullKeepsIgnored(t *testing.T) {
	repo := testutil.NewRepo(t, "pull")
	repo.Write("a.txt", "a\n")
	repo.Commit("c1")
	repo.Write(".gitignore", "*.env\n")
	repo.Commit("c2")
	bareRemote(t, repo)
	repo.Write(".env", "KEY=例子\n")
	repo.Git("add", "-f", ".env")
	repo.Commit("加了 .env")
	repo.Git("push", "-q", "origin", "main")
	repo.Git("reset", "-q", "--hard", "HEAD~1")
	repo.Write(".env", "KEY=真的\n")
	a, r, wait := dailyApp(t, repo)
	head := r.Extra.Head
	for _, mode := range []string{"", "merge", "rebase"} {
		a.W.Shared.Settings.PullMode = mode
		for _, cmd := range []string{"git.pull", "git.sync", "git.pullAll"} {
			a.Exec(cmd)
			wait(cmd, func() bool { return idle(r)() && a.Ws.Net.Batch == nil })
			why := a.Ws.saying.Text
			if cmd != "git.pullAll" {
				why = a.Win().AlertShown().Title + "：" + a.Win().AlertShown().Msg
				a.Win().Dismiss(a.Win().Alerting())
			}
			if !strings.Contains(why, "失败") || cmd != "git.pullAll" && !strings.Contains(why, ".env") {
				t.Errorf("%q %s 没说为什么：%q", mode, cmd, why)
			}
			if got := readFile(t, repo.Root, ".env"); got != "KEY=真的\n" || r.Extra.Head != head {
				t.Fatalf("%q %s 没停下：.env 是 %q", mode, cmd, got)
			}
		}
	}
	a.W.Shared.Settings.PullMode = ""
	if err := os.Rename(filepath.Join(repo.Root, ".env"), filepath.Join(repo.Root, "mine.env")); err != nil {
		t.Fatal(err)
	}
	a.Exec("git.pull")
	wait("拉取", func() bool { return idle(r)() && r.Extra.Head != head })
	if got := repo.Git("reflog", "-1", "--format=%gs"); got != "pull --ff-only: Fast-forward" {
		t.Errorf("reflog：%q", got)
	}
}

// 要去的分支、提交里有一个这里忽略着的文件：git switch 默认不说一声就盖掉磁盘上的那份，这里要停下来，文件原样。
func TestSwitchKeepsIgnored(t *testing.T) {
	repo := testutil.NewRepo(t, "switch")
	repo.Write(".env", "KEY=例子\n")
	repo.Commit("c1")
	repo.Git("branch", "old")
	repo.Git("rm", "-q", "--cached", ".env")
	repo.Write(".gitignore", ".env\n")
	repo.Commit("c2")
	repo.Write(".env", "KEY=真的\n")
	a, r, wait := dailyApp(t, repo)
	c1 := commitNamed(t, repo.Root, "c1")
	for _, tc := range []struct {
		name string
		do   func()
	}{
		{"切换分支", func() { a.Ops().SwitchBranch(r, git.Branch{Name: "old"}) }},
		{"新建分支", func() { a.Ops().CreateBranch(r, "fresh", c1.Hash) }},
		{"检出", func() { a.Ops().Checkout(r, c1); a.Win().Accept() }},
	} {
		tc.do()
		wait(tc.name, idle(r))
		if got := readFile(t, repo.Root, ".env"); got != "KEY=真的\n" {
			t.Errorf("%s盖掉了忽略的 .env：%q", tc.name, got)
		}
		if d := a.Win().Alerting(); d != nil {
			a.Win().Dismiss(d)
		} else {
			t.Errorf("%s没做成，该说一声", tc.name)
		}
		repo.Git("switch", "-q", "main")
		repo.Write(".env", "KEY=真的\n")
		refresh(a, r, wait)
	}
}

// 撤销上次提交：没推送过不问；改动回到暂存区，信息回到空的提交框；框里有字时不覆盖、放进提交信息历史；
// 第一个提交灰着；推送过的先问。
func TestUndoCommit(t *testing.T) {
	repo := testutil.NewRepo(t, "undo")
	repo.Write("a.txt", "1\n")
	repo.Commit("first")
	a, r, wait := dailyApp(t, repo)
	if why := UndoWhy(r); why != "第一个提交，没有上一个" {
		t.Fatalf("第一个提交应灰：%q", why)
	}

	repo.Write("a.txt", "2\n")
	repo.Git("add", "a.txt")
	repo.Git("commit", "-q", "-m", "second\n\nbody line")
	refresh(a, r, wait)
	a.Ops().UndoCommit(r)
	if a.Win().Confirming() != nil {
		t.Fatal("没推送过不该问")
	}
	wait("撤销", func() bool { return idle(r)() && PanelOf(r).CommitMsg != "" })
	if PanelOf(r).CommitMsg != "second\n\nbody line" || r.Status.Staged != 1 || !PanelOf(r).CommitOpen {
		t.Fatalf("信息 %q 暂存 %d 框开着 %v", PanelOf(r).CommitMsg, r.Status.Staged, PanelOf(r).CommitOpen)
	}
	if got := repo.Git("log", "--format=%s"); got != "first" {
		t.Fatalf("撤销后的历史 %q", got)
	}

	repo.Git("commit", "-q", "-m", "again")
	PanelOf(r).CommitMsg = "写了一半"
	refresh(a, r, wait)
	a.Ops().UndoCommit(r)
	wait("撤销", func() bool { return idle(r)() && r.Extra.HeadRoot })
	if PanelOf(r).CommitMsg != "写了一半" || a.W.Shared.CommitMsgs[0] != "again" || a.Ws.saying.Text != "信息已复制到提交信息历史（↑）" {
		t.Fatalf("有字时：框 %q 历史 %q toast %q", PanelOf(r).CommitMsg, a.W.Shared.CommitMsgs, a.Ws.saying.Text)
	}

	repo.Git("commit", "-q", "-m", "pushed")
	bareRemote(t, repo)
	refresh(a, r, wait)
	a.Ops().UndoCommit(r)
	confirm(t, a, wait, "撤销已经推送过的提交？")
	wait("撤销", func() bool { return idle(r)() && r.Extra.HeadRoot })
}

// 改写 HEAD 的几样只对点的时候（问的时候）看到的那个提交做：排到它时前面的命令或终端已经挪了 HEAD，就不跑——
// 不然撤销、修改、丢掉的是后来的那个提交。
func TestHeadMovedBeforeRun(t *testing.T) {
	queued := func(a *App, r *Repo) { a.Ops().RunOp(r, "排在前面的", "commit", "-q", "-a", "-m", "later") }
	for _, tc := range []struct {
		name string
		do   func(t *testing.T, a *App, r *Repo, repo *testutil.Repo, wait func(string, func() bool))
	}{
		{"撤销", func(t *testing.T, a *App, r *Repo, repo *testutil.Repo, wait func(string, func() bool)) {
			queued(a, r)
			a.Ops().UndoCommit(r)
		}},
		{"撤销推送过的", func(t *testing.T, a *App, r *Repo, repo *testutil.Repo, wait func(string, func() bool)) {
			bareRemote(t, repo)
			refresh(a, r, wait)
			a.Ops().UndoCommit(r)
			wait("确认框", func() bool { return a.Win().Confirming() != nil })
			queued(a, r)
			wait("后来的提交", idle(r))
			a.Win().Accept()
		}},
		{"修改", func(t *testing.T, a *App, r *Repo, repo *testutil.Repo, wait func(string, func() bool)) {
			a.Git().SetAmend(r, true)
			wait("读上一次的信息", func() bool { return PanelOf(r).CommitMsg == "second" })
			queued(a, r)
			a.Git().Commit(r)
		}},
		{"硬重置", func(t *testing.T, a *App, r *Repo, repo *testutil.Repo, wait func(string, func() bool)) {
			first := commitNamed(t, repo.Root, "first")
			a.Ops().ResetTo(r, first, ResetHard)
			wait("确认框", func() bool { return a.Win().Confirming() != nil })
			queued(a, r)
			wait("后来的提交", idle(r))
			a.Win().Accept()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := testutil.NewRepo(t, "moved")
			repo.Write("a.txt", "1\n")
			repo.Commit("first")
			repo.Write("a.txt", "2\n")
			repo.Commit("second")
			repo.Write("a.txt", "3\n")
			a, r, wait := dailyApp(t, repo)
			tc.do(t, a, r, repo, wait)
			wait("都跑完", idle(r))
			if msg := a.Win().AlertShown().Msg; msg != "仓库的 HEAD 变了，这次没做；看一眼再试" {
				t.Errorf("提示 %q", msg)
			}
			if log := repo.Git("log", "--format=%s"); log != "later\nsecond\nfirst" {
				t.Errorf("动了后来的那个提交:\n%s", log)
			}
		})
	}
}

// 强制推送用 --force-with-lease：别人推过、本地没抓取时被拒绝（弹失败）；抓取之后再推成功。没上游灰着。
func TestPushForceLease(t *testing.T) {
	repo := testutil.NewRepo(t, "force")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	if why := PushForceWhy(&Repo{}); why != "没有上游" {
		t.Fatalf("没上游应灰：%q", why)
	}
	remote := bareRemote(t, repo)
	other := testutil.NewRepo(t, "other")
	other.Git("remote", "add", "origin", remote)
	other.Git("pull", "-q", "origin", "main")
	other.Write("b.txt", "别人的\n")
	other.Commit("theirs")
	other.Git("push", "-q", "origin", "main")

	repo.Write("a.txt", "改写\n")
	repo.Git("commit", "-q", "-a", "--amend", "-m", "base rewritten")
	a, r, wait := dailyApp(t, repo)
	if why := PushForceWhy(r); why != "" {
		t.Fatalf("有上游应能强制推送：%q", why)
	}
	a.Ops().PushForce(r)
	c := confirm(t, a, wait, "强制推送 main → origin/main？")
	if !strings.Contains(c.Message, "--force-with-lease") {
		t.Errorf("问话 %q", c.Message)
	}
	wait("强制推送", idle(r))
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "强制推送失败" {
		t.Fatalf("没抓取时应被拒绝：alert %v %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title)
	}
	if got := testutil.GitOut(t, remote, "log", "-1", "--format=%s", "main"); got != "theirs" {
		t.Fatalf("被拒绝了远程不该变：%q", got)
	}
	a.Win().Dismiss(a.Win().Alerting())

	repo.Git("fetch", "-q", "origin")
	refresh(a, r, wait)
	a.Ops().PushForce(r)
	c = confirm(t, a, wait, "强制推送 main → origin/main？")
	if !strings.Contains(c.Message, "本地领先 1、落后 2") {
		t.Errorf("问话 %q", c.Message)
	}
	wait("强制推送", idle(r))
	if a.Win().Alerting() != nil || a.Ws.saying.Text != "强制推送完成" {
		t.Fatalf("抓取后应成功：alert %q toast %q", a.Win().AlertShown().Msg, a.Ws.saying.Text)
	}
	if got := testutil.GitOut(t, remote, "rev-parse", "main"); got != repo.Git("rev-parse", "HEAD") {
		t.Fatal("远程应是改写后的提交")
	}

	// 问着的时候别人又推了、这边也抓取了（排着的抓取、终端、别的工具）：--force-with-lease 照抓到的算，拦不住，
	// 会盖掉问话里没算的那个提交
	repo.Git("commit", "-q", "--amend", "-m", "base rewritten again")
	refresh(a, r, wait)
	a.Ops().PushForce(r)
	wait("确认框", func() bool { return a.Win().Confirming() != nil })
	other.Git("fetch", "-q", "origin")
	other.Git("reset", "-q", "--hard", "origin/main")
	other.Git("commit", "-q", "--allow-empty", "-m", "theirs 2")
	other.Git("push", "-q", "origin", "main")
	repo.Git("fetch", "-q", "origin")
	a.Win().Accept()
	wait("强制推送", idle(r))
	if got := testutil.GitOut(t, remote, "log", "-1", "--format=%s", "main"); got != "theirs 2" {
		t.Fatalf("盖掉了别人刚推的：%q", got)
	}
	if a.Win().Alerting() == nil || a.Win().AlertShown().Msg != "origin/main 刚更新过，这次没推；看一眼再试" {
		t.Fatalf("该说一声：%+v", a.Win().AlertShown())
	}
}

// 强制推送只推问的那个分支、推到问的那个地方：git push 不带引用时还看 push.default、remote.*.push 和 remote.pushDefault，
// 会连别的改写过的分支一起盖掉，或者推去另一个远程。
func TestPushForceOnlyAsked(t *testing.T) {
	for _, c := range []struct {
		name  string
		conf  [][]string
		title string
		dest  string // 推到哪个远程的 main
	}{
		{"matching", [][]string{{"push.default", "matching"}}, "强制推送 main → origin/main？", "origin"},
		{"remote.push", [][]string{{"remote.origin.push", "+refs/heads/*:refs/heads/*"}}, "强制推送 main → origin/main？", "origin"},
		{"推到自己的 fork", [][]string{{"remote.pushDefault", "fork"}}, "强制推送 main → fork/main？", "fork"},
		{"推到自己的 fork matching", [][]string{{"remote.pushDefault", "fork"}, {"push.default", "matching"}}, "强制推送 main → fork/main？", "fork"},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := testutil.NewRepo(t, "force")
			repo.Write("a.txt", "1\n")
			repo.Commit("base")
			repo.Git("branch", "other")
			bare := map[string]string{"origin": bareRemote(t, repo), "fork": filepath.Join(t.TempDir(), "fork.git")}
			repo.Git("init", "-q", "--bare", "-b", "main", bare["fork"])
			repo.Git("remote", "add", "fork", bare["fork"])
			for rm := range bare {
				repo.Git("push", "-q", rm, "main", "other")
			}
			for _, b := range []string{"other", "main"} {
				repo.Git("switch", "-q", b)
				repo.Git("commit", "-q", "--amend", "-m", b+" 改写了")
			}
			for _, kv := range c.conf {
				repo.Git("config", kv[0], kv[1])
			}
			a, r, wait := dailyApp(t, repo)
			a.Ops().PushForce(r)
			confirm(t, a, wait, c.title)
			wait("强制推送", idle(r))
			if a.Win().Alerting() != nil {
				t.Fatalf("没推成：%s", a.Win().AlertShown().Msg)
			}
			for rm, dir := range bare {
				want := "base"
				if rm == c.dest {
					want = "main 改写了"
				}
				if got := testutil.GitOut(t, dir, "log", "-1", "--format=%s", "main"); got != want {
					t.Errorf("%s 的 main 是 %q，该是 %q", rm, got, want)
				}
				if got := testutil.GitOut(t, dir, "log", "-1", "--format=%s", "other"); got != "base" {
					t.Errorf("没问的 %s/other 也盖掉了：%q", rm, got)
				}
			}
		})
	}
}

// 同步：拉取成功再推送；拉取失败（不能快进）就停，不推；领先落后都是 0 只提示；没上游和推送一样。
func TestSync(t *testing.T) {
	repo := testutil.NewRepo(t, "sync")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", bare)
	repo.Git("remote", "add", "origin", bare) // 有 origin、没上游：同步就是推送并设置上游
	a, r, wait := dailyApp(t, repo)
	a.Ops().Sync(r)
	if r.Ops.Busy != "推送（设置上游 origin）" && !strings.Contains(strings.Join(outputsFor(a, "sync"), "\n"), "push -u origin HEAD") {
		t.Fatalf("没上游时应和推送一样：busy %q", r.Ops.Busy)
	}
	wait("推送", idle(r))
	a.Win().Dismiss(a.Win().Alerting())

	remote := bare
	refresh(a, r, wait)
	a.Ops().Sync(r)
	if a.Ws.saying.Text != "和 origin 一致" || r.Ops.Busy != "" || len(r.Ops.Queue) != 0 {
		t.Fatalf("一致时只提示：toast %q busy %q", a.Ws.saying.Text, r.Ops.Busy)
	}

	repo.Write("a.txt", "2\n")
	repo.Commit("mine")
	refresh(a, r, wait)
	a.Ops().Sync(r)
	wait("同步", func() bool { return idle(r)() && r.Status.Ahead == 0 })
	if got := testutil.GitOut(t, remote, "rev-parse", "main"); got != repo.Git("rev-parse", "HEAD") {
		t.Fatal("同步后远程应是本地的提交")
	}

	other := testutil.NewRepo(t, "other")
	other.Git("remote", "add", "origin", remote)
	other.Git("pull", "-q", "origin", "main")
	other.Write("b.txt", "别人的\n")
	other.Commit("theirs")
	other.Git("push", "-q", "origin", "main")
	repo.Write("a.txt", "3\n")
	repo.Commit("mine again")
	repo.Git("fetch", "-q", "origin")
	refresh(a, r, wait)
	before := len(a.W.Output)
	a.W.Shared.Settings.PullMode = "" // 只快进：两边都有提交时问怎么拉
	a.Ops().Sync(r)
	wait("问怎么拉", func() bool { return idle(r)() && a.Win().Confirming() != nil })
	q := a.Win().Confirming()
	if q.Title != "main 和 origin/main 都有新提交" || q.Danger || q.Alt != "用变基拉取" || q.Button != "用合并拉取" || !strings.Contains(q.Message, "本地有 1 个，远端有 1 个") ||
		!strings.Contains(q.Message, "拉取方式") || a.Win().Alerting() != nil {
		t.Fatalf("问的是 %+v", q)
	}
	for _, e := range a.W.Output[before:] {
		if strings.Contains(e.Title, "push") {
			t.Fatalf("没拉下来不该推：%s", e.Title)
		}
	}
	if got := testutil.GitOut(t, remote, "log", "-1", "--format=%s", "main"); got != "theirs" {
		t.Fatalf("远程不该变：%q", got)
	}
	a.Win().AnswerAlt(q)
	if a.Win().Confirming() != nil {
		t.Fatal("选了变基还开着")
	}
	wait("变基拉取再推送", func() bool { return idle(r)() && r.Status.Ahead == 0 && r.Status.Behind == 0 })
	if got := testutil.GitOut(t, remote, "log", "-2", "--format=%s", "main"); got != "mine again\ntheirs" {
		t.Fatalf("同步该接着推上去：%q", got)
	}
	if a.W.Shared.Settings.PullMode != "" {
		t.Error("只这一次，设置不该变")
	}
}

// 只快进地拉取、两边都有新提交：不弹 git 的英文，问用合并还是变基；取消什么都不做。推送过的提交改写过了的说一声用强制推送。
func TestPullDiverged(t *testing.T) {
	repo := testutil.NewRepo(t, "pull")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	bareRemote(t, repo)
	pushedByOthers(repo, "b.txt", "别人的\n", "theirs")
	repo.Write("a.txt", "2\n")
	repo.Commit("mine")
	a, r, wait := dailyApp(t, repo)
	a.W.Shared.Settings.PullMode = ""
	ask := func() *ConfirmReq {
		t.Helper()
		a.Ops().Pull(r)
		wait("问怎么拉", func() bool { return idle(r)() && a.Win().Confirming() != nil })
		if a.Win().Alerting() != nil || a.Said().Text != "" {
			t.Fatalf("问的时候不该再说失败：%q，出错框 %+v", a.Said().Text, a.Win().AlertShown())
		}
		return a.Win().Confirming()
	}
	head := repo.Git("rev-parse", "HEAD")
	if q := ask(); strings.Contains(q.Message, "强制推送") {
		t.Errorf("别人推的，不该说强制推送：%s", q.Message)
	}
	a.Win().Cancel()
	if got := repo.Git("rev-parse", "HEAD"); got != head || r.Running() != nil {
		t.Error("取消了还在拉")
	}
	ask()
	a.Win().Accept()
	wait("合并拉取", func() bool { return idle(r)() && r.Status.Behind == 0 })
	if got := repo.Git("log", "-1", "--format=%P"); len(strings.Fields(got)) != 2 {
		t.Errorf("用合并拉取该有合并提交：父提交 %q", got)
	}

	repo.Git("push", "-q")
	repo.Git("commit", "-q", "--amend", "-m", "改写了")
	refresh(a, r, wait)
	a.TakeSaid()
	if q := ask(); !strings.Contains(q.Message, "改写之前的提交") {
		t.Errorf("改写过的该说用强制推送：%s", q.Message)
	}
	a.Win().Cancel()

	a.Ops().PullAll() // 全部拉取不问，改写过的跳过
	wait("全部拉取", func() bool { return a.Ws.Net.Batch == nil && idle(r)() })
	if a.Win().Confirming() != nil || a.Said().Text != "全部拉取完成：成功 0 个，跳过 1 个" {
		t.Errorf("全部拉取：%q，在问 %+v", a.Said().Text, a.Win().Confirming())
	}
}

// Git 参数注入防护、hunks/lines --whitespace=nowarn、Batch 切工作区保护。
func TestGitNamesLikeOptionsAndWhitespace(t *testing.T) {
	// 6a. FetchRemote 传 --upload-pack=... 不会执行命令（被 --end-of-options 挡成普通远程名）
	r0 := testutil.NewRepo(t, "inj")
	r0.Write("a.txt", "1\n")
	r0.Commit("init")
	pwn := filepath.Join(t.TempDir(), "pwned")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	evil := "--upload-pack=touch " + pwn
	a.Ops().FetchRemote(r, evil)
	wait("抓取失败", idle(r))
	if _, err := os.Stat(pwn); err == nil {
		t.Fatal("--upload-pack 参数注入被执行了！")
	}
	if a.Win().Alerting() != nil {
		a.Win().Dismiss(a.Win().Alerting())
	}

	// 6b. opCmdLine 省略 --end-of-options 保持输出栏整洁
	if got := opCmdLine([]string{"fetch", "--prune", "--end-of-options", "origin"}); got != "$ git fetch --prune origin" {
		t.Fatalf("opCmdLine = %q", got)
	}

	// 6c. 行级暂存
	r0.Write("a.txt", "1\n2   \n") // 带行尾空格，测试 --whitespace=nowarn
	r0.Git("config", "apply.whitespace", "error")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", idle(r))
	ch, ok := r.ChangeOf("a.txt")
	if !ok {
		t.Fatal("没有 a.txt 改动")
	}
	d := a.Ed().OpenDiff(r, ch, true)
	wait("diff", func() bool { return !d.Loading && d.DiffModel != nil && len(d.DiffModel.Hunks()) == 1 })
	d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffNew, Start: 1, End: 1}, true)
	if st, _, disc := LinesOps(d); !st || !disc {
		t.Fatalf("应允许行级操作：stage=%v discard=%v", st, disc)
	}
	// 带行尾空格的行级暂存在 apply.whitespace=error 下仍应成功（--whitespace=nowarn）
	a.Ops().StageLines(d)
	wait("行级暂存", idle(r))
	if a.Win().Alerting() != nil {
		t.Fatalf("apply.whitespace=error 下 --whitespace=nowarn 未生效：%q", a.Win().AlertShown().Msg)
	}
	if got := string(git.Blob(r0.Root, "", "a.txt")); got != "1\n2   \n" {
		t.Fatalf("行级暂存结果不对：%q", got)
	}

	// 6d. Batch（全部抓取）在工作区切换（wsScope 取消）后不得污染新工作区的 Toast
	wsCtx, wsCancel := context.WithCancel(context.Background())
	wsCancel()
	a.Say("新工作区提示")
	deadBatch := &Batch{Label: "抓取", Total: 1, repos: []*Repo{r}, ws: core.Scope{Ctx: wsCtx}}
	a.Ops().batchNext(deadBatch)
	a.Ops().batchEnd(deadBatch)
	if a.Ws.saying.Text != "新工作区提示" {
		t.Fatalf("已取消工作区的 Batch 覆盖了新工作区 Toast：%q", a.Ws.saying.Text)
	}
}
