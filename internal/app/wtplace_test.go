package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 一个仓库这一段里各行的种类，挨着一样的只留一个。
func rowKinds(rows []ChangeRow, r *Repo) (ks []RowKind) {
	for _, cr := range rows {
		if cr.Repo == r {
			ks = append(ks, cr.Kind)
		}
	}
	return slices.Compact(ks)
}

// 工作树在改动下面、贮藏上面；只有一个仓库又干净时照样写“没有未提交的改动”，不管下面列着什么。
func TestWorktreePlace(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	m.Git("worktree", "add", "-q", "-b", "wt/x", filepath.Join(t.TempDir(), "proj-x"))
	m.Write("a.txt", "二\n")
	m.Git("stash", "push", "-q")
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "一个", m.Root))
	showGroups(a)
	a.Repos().RefreshAll(WhyOpen)
	r := a.Ws.Repos[0]
	wait("读完", idle(r))
	if got, want := rowKinds(a.Git().GitRows(), r), []RowKind{RowNote, RowWorktrees, RowStashes}; !slices.Equal(got, want) {
		t.Errorf("干净的：%v，该是 %v", got, want)
	}
	if rows := a.Git().GitRows(); rows[0].Title != "没有未提交的改动" {
		t.Errorf("第一行 %+v", rows[0])
	}
	m.Write("a.txt", "三\n")
	refresh(a, r, wait)
	if got, want := rowKinds(a.Git().GitRows(), r), []RowKind{RowCommit, RowGroup, RowChange, RowWorktrees, RowStashes}; !slices.Equal(got, want) {
		t.Errorf("有改动的：%v，该是 %v", got, want)
	}
}

// 工作树自己也打开成一段时，同一批工作树只在主仓库那一段列；主仓库移除了，那一段自己列起来、接着算状态和盯目录，
// 再打开又不列了。
func TestWorktreeListedOnce(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	x, y := filepath.Join(t.TempDir(), "proj-x"), filepath.Join(t.TempDir(), "proj-y")
	m.Git("worktree", "add", "-q", "-b", "wt/x", x)
	m.Git("worktree", "add", "-q", "-b", "wt/y", y)
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "两段", m.Root, x))
	showGroups(a)
	a.Ws.life.watching = true
	a.Repos().RefreshAll(WhyOpen)
	mr, lr := a.Ws.Repos[0], a.Ws.Repos[1]
	wait("读完", func() bool { return idle(mr)() && idle(lr)() })
	PanelOf(lr).WtOpen = true // 上次点开过
	PanelOf(lr).ver++
	a.Git().SyncWtAuto()
	if hasRow(a.Git().GitRows(), lr, RowWorktrees) || a.Git().wtTracked(lr) || lr.Wt.Info != nil || lr.Wt.Watched() != 0 {
		t.Errorf("主仓库开着：又列了一遍，或在算 %v、在盯 %d", lr.Wt.Info, lr.Wt.Watched())
	}
	if !hasRow(a.Git().GitRows(), mr, RowWorktrees) {
		t.Error("主仓库那一段没列")
	}

	a.Repos().RemoveRepo(mr)
	if c := a.Win().Confirming(); c != nil {
		a.Win().Accept()
	}
	wait("主仓库移除了", func() bool { return len(a.Ws.Repos) == 1 })
	a.Git().SyncWtAuto()
	if !hasRow(a.Git().GitRows(), lr, RowWorktree) {
		t.Fatal("主仓库不在了，自己该列")
	}
	wait("算状态、盯目录", func() bool { a.Git().SyncWtAuto(); return lr.Wt.Info != nil && !lr.Wt.Loading && lr.Wt.Watched() == 2 })

	a.Repos().AddRepoDirs([]string{m.Root}, func([]string) {})
	wait("又打开了", func() bool { return len(a.Ws.Repos) == 2 && idle(a.Ws.Repos[0])() && idle(a.Ws.Repos[1])() })
	a.Git().SyncWtAuto()
	if hasRow(a.Git().GitRows(), lr, RowWorktrees) || lr.Wt.Watched() != 0 {
		t.Errorf("又列了一遍，或还在盯 %d", lr.Wt.Watched())
	}
}
