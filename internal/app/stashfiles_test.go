package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// stashFiles 准备一个有一条贮藏的仓库（a.txt、b.txt 改了，-u 时带上没跟踪的 new.txt），展开它，返回应用和文件行。
func stashFiles(t *testing.T, untracked bool) (*App, *Repo, *testutil.Repo, func(string, func() bool)) {
	t.Helper()
	repo := testutil.NewRepo(t, "stash")
	repo.Write("a.txt", "1\n")
	repo.Write("b.txt", "1\n")
	repo.Commit("base")
	repo.Write("a.txt", "a 改了\n")
	repo.Write("b.txt", "b 改了\n")
	args := []string{"stash", "push", "-q", "-m", "两个文件"}
	if untracked {
		repo.Write("new.txt", "新的\n")
		args = append(args, "-u")
	}
	repo.Git(args...)
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Git().ToggleGitRepo(r)
	a.Git().ToggleGitGroup(r, GroupStash)
	a.Git().ToggleStash(r, r.Extra.Stashes[0])
	wait("读贮藏的文件", stashRead(r, r.Extra.Stashes[0].Hash))
	return a, r, repo, wait
}

// stashFileRow 是展开的贮藏里路径为 p 的那行。
func stashFileRow(t *testing.T, a *App, p string) ChangeRow {
	t.Helper()
	i := gitRow(a, func(cr ChangeRow) bool { return cr.Kind == RowStashFile && cr.Change.Path == p })
	if i < 0 {
		t.Fatalf("没有 %s 这行：%+v", p, a.Git().GitRows())
	}
	return a.Git().GitRows()[i]
}

func readFile(t *testing.T, root, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, p))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// 只应用贮藏里的一个文件：它回到工作区，另一个不动，暂存区不动，贮藏还在；多选两个一次应用。
func TestStashApplyFiles(t *testing.T) {
	a, r, repo, wait := stashFiles(t, false)
	cr := stashFileRow(t, a, "a.txt")
	files := a.Git().StashFileRows(cr)
	if len(files) != 1 || files[0].Path != "a.txt" {
		t.Fatalf("没多选时只管它：%+v", files)
	}
	a.Git().ApplyStashFiles(r, files)
	if a.Win().Confirming() != nil {
		t.Fatalf("工作区干净不该问：%+v", a.Win().Confirming())
	}
	wait("应用", idle(r))
	if got := readFile(t, repo.Root, "a.txt"); got != "a 改了\n" {
		t.Errorf("a.txt = %q", got)
	}
	if got := readFile(t, repo.Root, "b.txt"); got != "1\n" {
		t.Errorf("b.txt 不该动：%q", got)
	}
	if a.Ws.Toast != "已应用 1 个文件" {
		t.Errorf("Toast %q", a.Ws.Toast)
	}
	if out := repo.Git("diff", "--cached", "--name-only"); strings.TrimSpace(out) != "" {
		t.Errorf("暂存区不该动：%q", out)
	}
	if len(r.Extra.Stashes) != 1 {
		t.Errorf("贮藏该留着：%+v", r.Extra.Stashes)
	}

	// 多选同一条贮藏里的两个文件：右键其中一个，两个都管；b.txt 干净，a.txt 刚才改过 → 先问
	repo.Git("checkout", "--", "a.txt")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	ka, kb := stashFileRow(t, a, "a.txt"), stashFileRow(t, a, "b.txt")
	a.Ws.Git.Chosen.Clear()
	a.Ws.Git.Chosen.Add(ka.Key())
	a.Ws.Git.Chosen.Add(kb.Key())
	files = a.Git().StashFileRows(kb)
	if len(files) != 2 {
		t.Fatalf("多选两个：%+v", files)
	}
	a.Git().ApplyStashFiles(r, files)
	wait("应用", idle(r))
	if readFile(t, repo.Root, "a.txt") != "a 改了\n" || readFile(t, repo.Root, "b.txt") != "b 改了\n" {
		t.Errorf("两个都该回来：%q %q", readFile(t, repo.Root, "a.txt"), readFile(t, repo.Root, "b.txt"))
	}
	if a.Ws.Toast != "已应用 2 个文件" {
		t.Errorf("Toast %q", a.Ws.Toast)
	}
	// 不在选中里的行：只管它自己
	a.Ws.Git.Chosen.Clear()
	a.Ws.Git.Chosen.Add(ka.Key())
	if files := a.Git().StashFileRows(kb); len(files) != 1 || files[0].Path != "b.txt" {
		t.Errorf("右键没选中的行：%+v", files)
	}
}

// 工作区里这个文件已经有改动：先红色确认“会覆盖工作区里 a.txt 的改动”，取消就不动，确认才覆盖。
func TestStashApplyFileAsks(t *testing.T) {
	a, r, repo, wait := stashFiles(t, false)
	repo.Write("a.txt", "我手上的\n")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Git().ApplyStashFiles(r, []git.Change{stashFileRow(t, a, "a.txt").Change})
	if a.Win().Confirming() == nil || a.Win().Confirming() == nil || !a.Win().Confirming().Danger || !strings.Contains(a.Win().Confirming().Message, "会覆盖工作区里 a.txt 的改动") {
		t.Fatalf("该先问：%v %+v", a.Win().Confirming() != nil, a.Win().Confirming())
	}
	if r.Ops.Busy != "" || readFile(t, repo.Root, "a.txt") != "我手上的\n" {
		t.Fatalf("问的时候不该动：busy %q", r.Ops.Busy)
	}
	a.Win().Accept()
	wait("应用", idle(r))
	if got := readFile(t, repo.Root, "a.txt"); got != "a 改了\n" {
		t.Errorf("确认后 a.txt = %q", got)
	}
}

// 没跟踪的文件（stash -u）从贮藏的第三个父提交取，放回来还是没跟踪的；贮藏里删掉的文件菜单里灰掉，什么也不做。
func TestStashApplyUntracked(t *testing.T) {
	a, r, repo, wait := stashFiles(t, true)
	if _, err := os.Stat(filepath.Join(repo.Root, "new.txt")); err == nil {
		t.Fatal("new.txt 该在贮藏里")
	}
	cr := stashFileRow(t, a, "new.txt")
	if cr.Change.Commit == r.Extra.Stashes[0].Hash {
		t.Fatalf("没跟踪的该从第三个父提交取：%+v", cr.Change)
	}
	a.Git().ApplyStashFiles(r, a.Git().StashFileRows(cr))
	wait("应用", idle(r))
	if got := readFile(t, repo.Root, "new.txt"); got != "新的\n" {
		t.Errorf("new.txt = %q", got)
	}
	if out := repo.Git("status", "--porcelain", "--", "new.txt"); strings.TrimSpace(out) != "?? new.txt" {
		t.Errorf("该还是没跟踪的：%q", out)
	}

	busy := len(r.Ops.Queue)
	a.Git().ApplyStashFiles(r, []git.Change{{Kind: git.InCommit, Code: 'D', Path: "gone.txt", Commit: r.Extra.Stashes[0].Hash}})
	if a.Win().Confirming() != nil || len(r.Ops.Queue) != busy || r.Ops.Busy != "" {
		t.Errorf("删掉的文件不该跑命令")
	}
}

// 工作区里那个位置已经有一个 Git 没记着的文件：收成一行的未跟踪目录里的、被忽略的（stash -a 收走的 .env），
// 覆盖了就找不回来，一样先问。
func TestStashApplyOverUntracked(t *testing.T) {
	repo := testutil.NewRepo(t, "stash")
	repo.Write(".gitignore", ".env\n")
	repo.Commit("base")
	repo.Write("docs/new.md", "贮藏的\n")
	repo.Write(".env", "贮藏的\n")
	repo.Git("stash", "push", "-q", "-a")
	repo.Write("docs/new.md", "我手上的\n")
	repo.Write(".env", "我手上的\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	files, err := git.StashFiles(t.Context(), repo.Root, r.Extra.Stashes[0])
	if err != nil || len(files) != 2 {
		t.Fatalf("贮藏的文件 %+v %v", files, err)
	}
	for _, ch := range files {
		a.Git().ApplyStashFiles(r, []git.Change{ch})
		if c := a.Win().Confirming(); c == nil || !c.Danger || !strings.Contains(c.Message, ch.Path) {
			t.Errorf("%s 该先问：%+v", ch.Path, c)
		} else {
			a.Win().Dismiss(c)
		}
		wait("没跑", idle(r))
		if got := readFile(t, repo.Root, ch.Path); got != "我手上的\n" {
			t.Errorf("没答应就不该动 %s：%q", ch.Path, got)
		}
	}
}

// 点下去之后、排到它之前，别处又贮藏了一条（stash@{0} 挪成了新的那条）：弹出、丢弃按旧序号核对不上就不跑，
// 两条贮藏都还在；应用按提交走，放回的是点的那条。
func TestStashMovedBeforeRun(t *testing.T) {
	a, r, repo, wait := stashFiles(t, false)
	s := r.Extra.Stashes[0]
	repo.Write("a.txt", "后来的\n")
	repo.Git("stash", "push", "-q", "-m", "后来的")
	count := func() int { return len(strings.Fields(repo.Git("stash", "list", "--format=%H"))) }
	failed := func(what string) {
		t.Helper()
		wait(what, func() bool { return idle(r)() && a.Win().Alerting() != nil })
		if msg := a.Win().AlertShown().Msg; !strings.Contains(msg, "已经不是那一条了") {
			t.Fatalf("%s：提示 %q", what, msg)
		}
		if count() != 2 || readFile(t, repo.Root, "a.txt") != "1\n" {
			t.Fatalf("%s：序号挪了还跑了，贮藏 %d 条，a.txt=%q", what, count(), readFile(t, repo.Root, "a.txt"))
		}
		a.Win().Dismiss(a.Win().Alerting())
	}

	a.Git().StashPopRef(r, s)
	failed("弹出贮藏")
	a.Git().StashDrop(r, s)
	a.Win().Accept()
	failed("丢弃贮藏")

	a.Git().StashApply(r, s)
	wait("应用贮藏", func() bool { return idle(r)() && readFile(t, repo.Root, "a.txt") == "a 改了\n" })
	if count() != 2 || a.Win().Alerting() != nil {
		t.Fatalf("应用后贮藏 %d 条，提示 %+v", count(), a.Win().AlertShown())
	}
}
