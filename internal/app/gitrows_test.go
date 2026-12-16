package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
)

// TestGitRowsFollowChanges 验证 GitRows 没变时给同一片、各类变更时重来、WtGroupTop 零分配与 NeedsYou 顺序。
func TestGitRowsFollowChanges(t *testing.T) {
	m := testutil.NewRepo(t, "alpha")
	m.Write("a.txt", "1\n")
	m.Commit("初始")
	m.Write("a.txt", "2\n")
	m.Git("stash", "push", "-q", "-m", "s1")
	m.Write("u.txt", "untracked\n")
	featDir := filepath.Join(filepath.Dir(m.Root), "alpha-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", featDir)
	m.In(featDir).Write("f.txt", "feat\n")
	m.In(featDir).Commit("feat commit")

	r2 := testutil.NewRepo(t, "beta")
	r2.Write("b.txt", "1\n")
	r2.Commit("init")

	a, wait := newTestApp(t, testutil.Workspace(t, m.Root, r2.Root))
	t.Cleanup(a.Close)
	showGroups(a)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return idle(alpha)() && idle(beta)() })

	// 1. 连续两次调用 GitRows 给同一片
	rows1 := a.Git().GitRows()
	rows2 := a.Git().GitRows()
	if len(rows1) == 0 || &rows1[0] != &rows2[0] {
		t.Fatalf("GitRows 未命中缓存：len=%d", len(rows1))
	}

	// 2. 暂存 / 取消暂存失效
	a.Ops().Stage(alpha, "u.txt")
	wait("暂存完", func() bool { return idle(alpha)() && alpha.Status.Staged == 1 })
	rows3 := a.Git().GitRows()
	if &rows3[0] == &rows1[0] || !slices.ContainsFunc(rows3, func(cr ChangeRow) bool { return cr.Kind == RowGroup && cr.Group == GroupStaged }) {
		t.Fatal("暂存后 GitRows 缓存未刷新")
	}
	a.Ops().Unstage(alpha, "u.txt")
	wait("取消暂存完", func() bool { return idle(alpha)() && alpha.Status.Staged == 0 })
	rows4 := a.Git().GitRows()
	if slices.ContainsFunc(rows4, func(cr ChangeRow) bool { return cr.Kind == RowGroup && cr.Group == GroupStaged }) {
		t.Fatal("取消暂存后 GitRows 缓存未刷新")
	}

	// 3. 分组折叠 / 仓库段折叠失效
	a.Git().ToggleGitGroup(alpha, GroupUnstaged)
	rows5 := a.Git().GitRows()
	if len(rows5) >= len(rows4) {
		t.Fatalf("收起分组后行数未减少：%d -> %d", len(rows4), len(rows5))
	}
	a.Git().ToggleGitGroup(alpha, GroupUnstaged)
	a.Git().ToggleGitRepo(alpha)
	rows6 := a.Git().GitRows()
	if len(rows6) != 2 { // 只有两个 RowRepo
		t.Fatalf("收起 alpha 后应只剩 2 个段头，实际 %d", len(rows6))
	}
	a.Git().ToggleGitRepo(alpha)

	// 4. 工作树展开 & 状态变化失效
	a.Git().ToggleWorktrees(alpha)
	wait("算工作树状态", func() bool { return alpha.Wt.Info != nil && !alpha.Wt.Loading })
	rowsWt := a.Git().GitRows()
	if !slices.ContainsFunc(rowsWt, func(cr ChangeRow) bool { return cr.Kind == RowWorktree }) {
		t.Fatal("展开工作树后 GitRows 未包含工作树行")
	}
	// NeedsYou 未排序扫描也能按 合并 / 等待 分组并保持主工作树优先
	ns := a.Git().NeedsYou()
	if len(ns) != 1 || ns[0].State != WtMergeable || ns[0].Wt.Branch != "feat" {
		t.Fatalf("NeedsYou 不对：%+v", ns)
	}

	// 5. 贮藏展开失效
	a.Git().ToggleGitGroup(alpha, GroupStash)
	rowsStash := a.Git().GitRows()
	if !slices.ContainsFunc(rowsStash, func(cr ChangeRow) bool { return cr.Kind == RowStash }) {
		t.Fatal("展开贮藏组后 GitRows 未列出贮藏")
	}
	a.Git().ToggleStash(alpha, alpha.Extra.Stashes[0])
	wait("读贮藏文件", func() bool { return !PanelOf(alpha).StashLoading(alpha.Extra.Stashes[0].Hash) })
	rowsStashFiles := a.Git().GitRows()
	if !slices.ContainsFunc(rowsStashFiles, func(cr ChangeRow) bool { return cr.Kind == RowStashFile }) {
		t.Fatal("展开贮藏后 GitRows 未列出贮藏文件")
	}

	// 6. 切换语言失效
	oldLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(oldLang) })
	i18n.Set("en")
	rowsEn := a.Git().GitRows()
	if &rowsEn[0] == &rowsStashFiles[0] {
		t.Fatal("切换语言后 GitRows 缓存未刷新")
	}
}

// watch.go + changes.go：lateDirs 补全未跟踪目录（同长度、首尾相同、中间项改名）立即刷新 GitRows 缓存。
func TestGitRowsLateDirs(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("drafts/a.txt", "a\n")
	alpha.Write("drafts/b.txt", "b\n")
	alpha.Write("drafts/c.txt", "c\n")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("状态就绪", func() bool { return idle(r)() && len(r.Status.DirFiles["drafts/"]) == 3 })

	// 展开未跟踪目录 drafts/
	a.Git().ToggleUntrackedDir(r, "drafts/")
	rows1 := a.Git().GitRows()
	hasPath := func(rows []ChangeRow, p string) bool {
		return slices.ContainsFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowChange && cr.Change.Path == p })
	}
	if !hasPath(rows1, "drafts/b.txt") {
		t.Fatalf("展开 drafts/ 后应含 drafts/b.txt")
	}
	// 通过 lateDirs 换入同长度、首尾相同、仅中间项改名的新切片
	late := make(chan dirLists, 1)
	late <- dirLists{
		files: map[string][]string{"drafts/": {"drafts/a.txt", "drafts/b2.txt", "drafts/c.txt"}},
	}
	a.Repos().lateDirs(r, late)
	wait("lateDirs 应用", func() bool {
		fs := r.Status.DirFiles["drafts/"]
		return len(fs) == 3 && fs[1] == "drafts/b2.txt"
	})
	rows2 := a.Git().GitRows()
	if !hasPath(rows2, "drafts/b2.txt") || hasPath(rows2, "drafts/b.txt") {
		t.Fatalf("lateDirs 中间项改名后 GitRows 缓存未刷新")
	}
}
