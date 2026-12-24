package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestFoldGitRow：Git 栏里的 ← →。→ 展开选中的那行，已经展开的不动；← 先收起，收着的、不能展开的走到上一层：
// 贮藏里的文件 → 贮藏 → 组头，目录里的文件 → 目录 → 组头，工作树 → 组头。回车在组头上收起 / 展开它。
func TestFoldGitRow(t *testing.T) {
	r := testutil.NewRepo(t, "alpha")
	r.Write("a.txt", "1\n")
	r.Commit("初始")
	r.Write("a.txt", "2\n")
	r.Git("stash", "push", "-q", "-m", "s1")
	r.Write("new/u.txt", "u\n")
	r.Write("new/v.txt", "v\n")
	r.Git("worktree", "add", "-q", "-b", "feat", filepath.Join(filepath.Dir(r.Root), "alpha-feat"))

	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	showGroups(a)
	pr := a.Ws.Repos[0]
	a.Repos().RefreshRepo(pr, WhyManual)
	wait("读完", func() bool { return idle(pr)() && len(pr.Status.DirFiles["new/"]) == 2 })

	at := func(kind RowKind, path string) {
		t.Helper()
		rows := a.Git().GitRows()
		i := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == kind && (path == "" || cr.Change.Path == path) })
		if i < 0 {
			t.Fatalf("没有这一行 %v %q：%s", kind, path, rowsSummary(rows))
		}
		pickGit(a, i, PickKeys)
	}
	on := func(what string, kind RowKind, path string) {
		t.Helper()
		rows, i := a.Git().GitRows(), a.Git().GitSelRow()
		if i < 0 || rows[i].Kind != kind || path != "" && rows[i].Change.Path != path {
			t.Fatalf("%s：停在 %d，要 %v %q：%s", what, i, kind, path, rowsSummary(rows))
		}
	}
	left, right := func() { a.Git().FoldGitRow(false) }, func() { a.Git().FoldGitRow(true) }

	// 未跟踪目录
	at(RowChange, "new/")
	right()
	on("展开目录", RowChange, "new/")
	if !PanelOf(pr).DirOpen["new/"] {
		t.Fatal("→ 没有展开目录")
	}
	right()
	if !PanelOf(pr).DirOpen["new/"] {
		t.Fatal("已经展开的再按 → 收起来了")
	}
	at(RowChange, "new/v.txt")
	left()
	on("目录里的文件上按 ←", RowChange, "new/")
	left()
	if PanelOf(pr).DirOpen["new/"] {
		t.Fatal("← 没有收起目录")
	}
	left()
	on("收着的目录上按 ←", RowGroup, "")
	left()
	on("收起这一组", RowGroup, "")
	if PanelOf(pr).GroupOpen(GroupUnstaged) {
		t.Fatal("组头上 ← 没有收起")
	}
	left() // 已经在最上一层
	on("组头上再按 ←", RowGroup, "")
	a.Git().PickGitRow(a.Git().GitRows()[a.Git().GitSelRow()].Key(), PickEnter)
	on("回车展开这一组", RowGroup, "")
	if !PanelOf(pr).GroupOpen(GroupUnstaged) {
		t.Fatal("组头上回车没有展开")
	}

	// 工作树
	at(RowWorktrees, "")
	right()
	wait("算状态", func() bool { return pr.Wt.Info != nil && !pr.Wt.Loading })
	on("展开工作树这一段", RowWorktrees, "")
	at(RowWorktree, "")
	if a.Git().st().WtExp != nil {
		t.Error("方向键停上去就展开了")
	}
	left()
	on("收着的工作树上按 ←", RowWorktrees, "")

	// 贮藏
	at(RowStashes, "")
	right()
	at(RowStash, "")
	right()
	s := pr.Extra.Stashes[0]
	wait("读贮藏的文件", func() bool { return !stashLoading(pr, s.Hash) })
	at(RowStashFile, "a.txt")
	left()
	on("贮藏里的文件上按 ←", RowStash, "")
	left()
	on("收起贮藏", RowStash, "")
	if PanelOf(pr).StashOpen[s.Hash] {
		t.Fatal("← 没有收起贮藏")
	}
	left()
	on("收着的贮藏上按 ←", RowStashes, "")
}

// TestWorktreeGoneAndUnread：目录没了的工作树排在最后、状态是 WtGone，点开只有一行说明（不去读它的文件）；列表读不出来时
// 组头下面写一句，这一段收着也写。"审查"没有文件可看时说为什么。
func TestWorktreeGoneAndUnread(t *testing.T) {
	r := testutil.NewRepo(t, "alpha")
	r.Write("a.txt", "1\n")
	r.Commit("初始")
	side := filepath.Dir(r.Root)
	r.Git("worktree", "add", "-q", "-b", "aaa", filepath.Join(side, "gone"))
	r.Git("worktree", "add", "-q", "-b", "zzz", filepath.Join(side, "same"))
	r.Git("worktree", "add", "-q", "-b", "feat", filepath.Join(side, "feat"))
	f := r.In(filepath.Join(side, "feat"))
	f.Write("b.txt", "2\n")
	f.Commit("多一个文件")
	if err := os.RemoveAll(filepath.Join(side, "gone")); err != nil {
		t.Fatal(err)
	}

	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	showGroups(a)
	pr := a.Ws.Repos[0]
	a.Repos().RefreshRepo(pr, WhyManual)
	wait("读完", idle(pr))
	a.Git().ToggleWorktrees(pr)
	wait("算状态", func() bool { return pr.Wt.Info != nil && !pr.Wt.Loading })

	var names []string
	for _, w := range a.Git().SortedWorktrees(pr) {
		names = append(names, w.Branch)
	}
	if want := []string{"feat", "zzz", "aaa"}; !slices.Equal(names, want) {
		t.Errorf("顺序 %v，要 %v", names, want)
	}
	gone := wtAt(t, pr, filepath.Join(side, "gone"))
	if s := a.Git().WtState(pr, gone); s != WtGone {
		t.Errorf("目录没了的状态是 %v", s)
	}
	if why := a.Wt().OpenWorktreeWhy(gone); why != "目录没了" {
		t.Errorf("打开它的原因：%q", why)
	}
	a.Git().ExpandWorktree(pr, gone)
	if x := a.Git().st().WtExp; x == nil || x.Loading || x.readable {
		t.Errorf("目录没了的不该去读：%+v", x)
	}
	if rows := a.Git().GitRows(); !hasRow(rows, pr, RowWtSummary) || hasRow(rows, pr, RowWtFile) {
		t.Error("点开应只有一行说明")
	}

	same, feat := wtAt(t, pr, filepath.Join(side, "same")), wtAt(t, pr, filepath.Join(side, "feat"))
	a.Git().ExpandWorktree(pr, same)
	wait("读没有改动的", func() bool { return !a.Git().st().WtExp.Loading })
	if why := a.Git().ReviewWorktreeWhy(pr, same); why != "没有比主分支多出的改动" {
		t.Errorf("没有文件时审查的原因：%q", why)
	}
	a.Git().ExpandWorktree(pr, feat)
	wait("读有改动的", func() bool { return !a.Git().st().WtExp.Loading })
	if why := a.Git().ReviewWorktreeWhy(pr, feat); why != "" {
		t.Errorf("有文件时审查还灰着：%q", why)
	}

	// 读不出来
	note := func() bool {
		return slices.ContainsFunc(a.Git().GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowNote && cr.Title == "工作树读不出来：坏了" })
	}
	if note() {
		t.Fatal("读得出来时不该有说明")
	}
	pr.Wt.Err = errors.New("坏了")
	if !note() {
		t.Error("读不出来时没写")
	}
	a.Git().ToggleWorktrees(pr)
	if !note() {
		t.Error("这一段收着时没写")
	}
}
