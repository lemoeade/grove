package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// stashBox 是开着的“贮藏改动…”框。
func stashBox(t *testing.T, a *App) *StashDialog {
	t.Helper()
	for _, x := range a.Win().Dialogs() {
		if d, ok := x.(*StashDialog); ok {
			return d
		}
	}
	t.Fatal("没开贮藏的框")
	return nil
}

// stashNow 在开着的框里什么也不填，直接贮藏。
func stashNow(t *testing.T, a *App) {
	t.Helper()
	d := stashBox(t, a)
	a.Win().Dismiss(d)
	a.Git().RunStash(d)
}

// stashConflict 弹出一条和手上的提交冲突的贮藏：有冲突，但没有进行中的操作。
func stashConflict(t *testing.T, repo *testutil.Repo) {
	t.Helper()
	repo.Write("f.txt", "贮藏的\n")
	repo.Git("stash", "push", "-q")
	repo.Write("f.txt", "别的\n")
	repo.Commit("other")
	if _, err := git.RunCtx(t.Context(), repo.Root, "stash", "pop"); err == nil {
		t.Fatal("该有冲突")
	}
}

func porcelain(repo *testutil.Repo) string { return repo.Git("status", "--porcelain") }

// 贮藏：框里默认带上新文件、说明可以不填，说贮藏了几个文件，按钮弹回来；只有新文件时也行；不勾就把新文件留在原处。
func TestStashDialog(t *testing.T) {
	repo := testutil.NewRepo(t, "st")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.Write("a.txt", "2\n")
	repo.Write("docs/x.md", "x\n")
	repo.Write("docs/y.md", "y\n")
	a, r, wait := dailyApp(t, repo)

	a.Git().Stash(r)
	d := stashBox(t, a)
	if n, fresh := d.Count(); !d.New || n != 3 || fresh != 2 {
		t.Fatalf("新文件 %v，%d 个，新的 %d 个", d.New, n, fresh)
	}
	if got := d.Command(); got != "git stash push -u" {
		t.Errorf("命令 %q", got)
	}
	d.Message = " 试试 "
	if got := d.Command(); got != `git stash push -u -m "试试"` {
		t.Errorf("命令 %q", got)
	}
	a.Win().Dismiss(d)
	a.Git().RunStash(d)
	wait("贮藏", func() bool { return idle(r)() && len(r.Extra.Stashes) == 1 && r.Status.Count == 0 })
	got := a.Said()
	if got.Kind != SayingDone || got.Text != "贮藏了 3 个文件" || got.Action != "弹出" {
		t.Fatalf("说的是 %+v", got)
	}
	if name, own := StashName(r, r.Extra.Stashes[0]); name != "试试" || !own {
		t.Errorf("名字 %q %v", name, own)
	}
	got.Run()
	wait("弹回来", func() bool { return idle(r)() && len(r.Extra.Stashes) == 0 && r.Status.Count > 0 })
	if got := a.Said().Text; got != "弹出了“试试”" {
		t.Errorf("说的是 %q", got)
	}

	// 不勾：新文件留着
	a.Git().Stash(r)
	d = stashBox(t, a)
	d.New = false
	if n, _ := d.Count(); n != 1 || d.Command() != "git stash push" {
		t.Errorf("%d 个，%q", n, d.Command())
	}
	stashNow(t, a)
	wait("贮藏", func() bool { return idle(r)() && len(r.Extra.Stashes) == 1 })
	if got := porcelain(repo); got != "?? docs/" {
		t.Errorf("新文件该留着：%q", got)
	}

	// 只剩新文件：git stash 平时说没有可贮藏的，这里照样贮藏
	a.Git().Stash(r)
	stashNow(t, a)
	wait("贮藏新文件", func() bool { return idle(r)() && len(r.Extra.Stashes) == 2 && r.Status.Count == 0 })
	if got := a.Said().Text; got != "贮藏了 2 个文件" {
		t.Errorf("说的是 %q", got)
	}
}

// 框开着的时候改动没了：git 说没有可贮藏的也算做成，界面上不能说贮藏了。
func TestStashNothingLeft(t *testing.T) {
	repo := testutil.NewRepo(t, "st")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.Write("a.txt", "2\n")
	a, r, wait := dailyApp(t, repo)
	a.Git().Stash(r)
	repo.Write("a.txt", "1\n")
	stashNow(t, a)
	wait("说没有", func() bool { return idle(r)() && a.Said().Text != "" })
	if got := a.Said(); got.Kind != SayingNot || got.Text != "没有可贮藏的改动" || got.Action != "" {
		t.Errorf("说的是 %+v", got)
	}
}

// 只贮藏选中的文件：别的留在原处。暂存了的删除和改名、git add -N 的、没跟踪的目录里的一个文件，git stash 自己都贮藏不了
// 或者会多带，照样只贮藏选中的；弹出来还是那些改动。
func TestStashChosen(t *testing.T) {
	for _, c := range []struct {
		name       string
		edit       func(repo *testutil.Repo)
		pick       []string
		n          int
		left, back string // 贮藏后、弹出后的 git status --porcelain
	}{
		{"改了的一个", func(repo *testutil.Repo) {
			repo.Write("a.txt", "改\n")
			repo.Write("b.txt", "改\n")
			repo.Write("new.txt", "n\n")
		}, []string{"a.txt"}, 1, " M b.txt\n?? new.txt", " M a.txt\n M b.txt\n?? new.txt"},
		{"暂存了一半的", func(repo *testutil.Repo) {
			repo.Write("a.txt", "一半\n")
			repo.Git("add", "a.txt")
			repo.Write("a.txt", "全部\n")
			repo.Write("b.txt", "改\n")
		}, []string{"a.txt"}, 1, " M b.txt", " M a.txt\n M b.txt"},
		{"暂存了的删除", func(repo *testutil.Repo) {
			repo.Git("rm", "-q", "a.txt")
			repo.Write("b.txt", "改\n")
		}, []string{"a.txt"}, 1, " M b.txt", " D a.txt\n M b.txt"},
		{"暂存了的改名", func(repo *testutil.Repo) {
			repo.Git("mv", "long.txt", "moved.txt")
			repo.Write("b.txt", "改\n")
		}, []string{"moved.txt"}, 1, " M b.txt", " M b.txt\n D long.txt\n?? moved.txt"},
		{"没暂存的删除", func(repo *testutil.Repo) {
			os.Remove(filepath.Join(repo.Root, "a.txt"))
			repo.Write("b.txt", "改\n")
		}, []string{"a.txt"}, 1, " M b.txt", " D a.txt\n M b.txt"},
		{"整个新目录", func(repo *testutil.Repo) {
			repo.Write("docs/x.md", "x\n")
			repo.Write("docs/y.md", "y\n")
			repo.Write("b.txt", "改\n")
		}, []string{"docs/"}, 2, " M b.txt", " M b.txt\n?? docs/"},
		{"别的文件是 git add -N 的", func(repo *testutil.Repo) {
			repo.Write("a.txt", "改\n")
			repo.Write("n.txt", "n\n")
			repo.Git("add", "-N", "n.txt")
		}, []string{"a.txt"}, 1, " A n.txt", " M a.txt\n A n.txt"},
		{"选中的是 git add -N 的", func(repo *testutil.Repo) {
			repo.Write("a.txt", "改\n")
			repo.Write("n.txt", "n\n")
			repo.Git("add", "-N", "n.txt")
		}, []string{"n.txt"}, 1, " M a.txt", " M a.txt\n?? n.txt"},
		{"名字像通配符", func(repo *testutil.Repo) {
			repo.Write("x[1].txt", "n\n")
			repo.Write("x1.txt", "n\n")
		}, []string{"x[1].txt"}, 1, "?? x1.txt", "?? x1.txt\n?? x[1].txt"},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := testutil.NewRepo(t, "st")
			repo.Write("a.txt", "1\n")
			repo.Write("b.txt", "1\n")
			repo.Write("long.txt", strings.Repeat("一行字\n", 20))
			repo.Commit("base")
			c.edit(repo)
			a, r, wait := dailyApp(t, repo)
			var rows []ChangeRow
			for _, ch := range r.Status.Changes {
				for _, p := range c.pick {
					if ch.Path == p {
						rows = append(rows, ChangeRow{Kind: RowChange, Repo: r, Change: ch})
					}
				}
			}
			if n, why := CanStash(rows); n != len(c.pick) || why != "" {
				t.Fatalf("能贮藏 %d 个，%q", n, why)
			}
			a.Git().StashChanges(rows)
			d := stashBox(t, a)
			if n, _ := d.Count(); n != c.n || !d.Chosen() {
				t.Errorf("框里说 %d 个，该 %d 个", n, c.n)
			}
			stashNow(t, a)
			wait("贮藏", func() bool { return idle(r)() && len(r.Ops.Queue) == 0 && len(r.Extra.Stashes) == 1 })
			if a.Win().Alerting() != nil {
				t.Fatalf("出错：%+v", a.Win().AlertShown())
			}
			if got := a.Said().Text; got != fmt.Sprintf("贮藏了 %d 个文件", c.n) {
				t.Errorf("说的是 %q", got)
			}
			if got := strings.Trim(porcelain(repo), "\n"); got != strings.Trim(c.left, "\n") && got != strings.TrimSpace(c.left) {
				t.Errorf("贮藏后剩 %q，该剩 %q", got, c.left)
			}
			a.Git().StashPop(r)
			wait("弹出", func() bool { return idle(r)() && len(r.Extra.Stashes) == 0 })
			if got := strings.Trim(porcelain(repo), "\n"); got != strings.TrimSpace(c.back) {
				t.Errorf("弹出后是 %q，该是 %q", got, c.back)
			}
		})
	}
}

// 没跟踪的目录展开后选中里面一个文件：只贮藏那一个。
func TestStashInUntrackedDir(t *testing.T) {
	repo := testutil.NewRepo(t, "st")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.Write("docs/x.md", "x\n")
	repo.Write("docs/y.md", "y\n")
	a, r, wait := dailyApp(t, repo)
	a.Git().StashChanges([]ChangeRow{{Kind: RowChange, Repo: r, InDir: "docs/", Change: git.Change{Kind: git.Untracked, Path: "docs/x.md", Code: '?'}}})
	if n, _ := stashBox(t, a).Count(); n != 1 {
		t.Fatalf("%d 个", n)
	}
	stashNow(t, a)
	wait("贮藏", func() bool { return idle(r)() && len(r.Extra.Stashes) == 1 })
	if got := repo.Git("status", "--porcelain", "-uall"); got != "?? docs/y.md" {
		t.Errorf("剩 %q", got)
	}
}

// 跨仓库选中的：一个框，每个仓库各一条；子模块和冲突的不算。
func TestStashAcrossRepos(t *testing.T) {
	r1, r2, _, ws := testutil.ThreeRepos(t)
	roots := []string{r1.Root, r2.Root}
	a, wait := newTestApp(t, ws)
	var rows []ChangeRow
	for i, r := range a.Ws.Repos[:2] {
		if err := os.WriteFile(filepath.Join(roots[i], "stash-me.txt"), []byte("n\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.Repos().RefreshRepo(r, WhyManual)
		wait("读状态", func() bool { _, ok := r.ChangeOf("stash-me.txt"); return idle(r)() && ok })
		ch, _ := r.ChangeOf("stash-me.txt")
		rows = append(rows, ChangeRow{Kind: RowChange, Repo: r, Change: ch},
			ChangeRow{Kind: RowChange, Repo: r, Change: git.Change{Kind: git.Conflict, Path: "x"}},
			ChangeRow{Kind: RowChange, Repo: r, Change: git.Change{Kind: git.Unstaged, Path: "lib", Sub: "C"}})
	}
	if n, why := CanStash(rows); n != 2 || why != "" {
		t.Fatalf("%d 个，%q", n, why)
	}
	if n, why := CanStash(rows[1:3]); n != 0 || why != "没有可贮藏的改动" {
		t.Errorf("只有冲突和子模块：%d %q", n, why)
	}
	before := []int{len(a.Ws.Repos[0].Extra.Stashes), len(a.Ws.Repos[1].Extra.Stashes)}
	a.Git().StashChanges(rows)
	if d := stashBox(t, a); len(d.Repos()) != 2 {
		t.Fatalf("仓库 %v", d.Repos())
	}
	stashNow(t, a)
	for i, r := range a.Ws.Repos[:2] {
		wait("贮藏", func() bool { return idle(r)() && len(r.Extra.Stashes) == before[i]+1 })
	}
}

// 有好几条时弹出先挑一条，默认最新的；挑的那条不在了就说一句。没写说明的按里面的文件叫。
func TestStashPopPick(t *testing.T) {
	repo := testutil.NewRepo(t, "st")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	for i, names := range [][]string{{"旧/one.txt"}, {"cart.ts", "login.ts"}, {"a1", "a2", "a3"}} {
		for _, n := range names {
			repo.Write(n, "x\n")
		}
		if i == 0 {
			repo.Git("stash", "push", "-q", "-u", "-m", "最早的")
		} else {
			repo.Git("stash", "push", "-q", "-u")
		}
	}
	a, r, wait := dailyApp(t, repo)
	pick := func() *StashPick {
		a.Git().StashPop(r)
		for _, x := range a.Win().Dialogs() {
			if d, ok := x.(*StashPick); ok {
				return d
			}
		}
		t.Fatal("有好几条该先挑")
		return nil
	}
	d := pick()
	ss := r.Extra.Stashes
	if d.Hash != ss[0].Hash {
		t.Errorf("默认该是最新的")
	}
	wait("读里面的文件", func() bool { return len(PanelOf(r).StashPeek) == 3 })
	var names []string
	for _, s := range ss {
		n, _ := StashName(r, s)
		names = append(names, n)
	}
	if got := strings.Join(names, " | "); got != "a1 等 3 个文件 | cart.ts、login.ts | 最早的" {
		t.Errorf("名字 %q", got)
	}
	d.Hash = ss[2].Hash
	a.Win().Dismiss(d)
	a.Git().PopPicked(d)
	wait("弹出", func() bool { return idle(r)() && len(r.Extra.Stashes) == 2 })
	if got := a.Said().Text; got != "弹出了“最早的”" || readFile(t, repo.Root, "旧/one.txt") != "x\n" {
		t.Errorf("弹错了：%q", got)
	}
	a.TakeSaid()

	d = pick()
	repo.Git("stash", "drop", "-q")
	refresh(a, r, wait)
	a.Win().Dismiss(d)
	a.Git().PopPicked(d)
	if got := a.Said(); got.Kind != SayingNot || got.Text != "那条贮藏已经不在了" {
		t.Errorf("说的是 %+v", got)
	}
}

// 丢弃：说里面有几个文件，丢完能撤销，回来的还是原来那条、名字不变。
func TestStashDropUndo(t *testing.T) {
	a, r, repo, wait := stashFiles(t, true)
	s := r.Extra.Stashes[0]
	a.Git().StashDrop(r, s)
	if q := confirm(t, a, wait, "丢弃贮藏“两个文件”？"); !strings.Contains(q.Message, " 3 个文件") {
		t.Errorf("问的是 %q", q.Message)
	}
	wait("丢掉", func() bool { return idle(r)() && len(r.Extra.Stashes) == 0 })
	got := a.Said()
	if got.Text != "丢弃了贮藏“两个文件”" || got.Action != "撤销" {
		t.Fatalf("说的是 %+v", got)
	}
	got.Run()
	wait("撤销", func() bool { return idle(r)() && len(r.Extra.Stashes) == 1 })
	if b := r.Extra.Stashes[0]; b.Hash != s.Hash || b.Message != s.Message || b.New != s.New {
		t.Errorf("回来的是 %+v，原来是 %+v", b, s)
	}
	if got := a.Said().Text; got != "贮藏“两个文件”回来了" {
		t.Errorf("说的是 %q", got)
	}
	if n := len(strings.Fields(repo.Git("stash", "list", "--format=%H"))); n != 1 {
		t.Errorf("%d 条", n)
	}
}

// 贮藏列表读不出来时说原因，不当成没有；不止列出来的那些时最后写还有几条。
func TestStashListNotes(t *testing.T) {
	a, r, _, _ := stashFiles(t, false)
	notes := func() (out []string) {
		for _, cr := range a.Git().GitRows() {
			if cr.Kind == RowNote && cr.Repo == r && cr.Stash.Hash == "" && cr.InDir == "" {
				out = append(out, cr.Title)
			}
		}
		return out
	}
	r.Extra.StashMore = 3
	if got := notes(); len(got) == 0 || got[len(got)-1] != "还有 3 条更早的" {
		t.Errorf("%q", got)
	}
	r.Extra.Stashes, r.Extra.StashMore, r.Extra.StashErr = nil, 0, fmt.Errorf("坏了")
	if got := notes(); len(got) == 0 || got[len(got)-1] != "贮藏读不出来：坏了" {
		t.Errorf("%q", got)
	}
}
