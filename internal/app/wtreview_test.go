package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// reviewRepos 建审查用的两个临时仓库：proj 有两个从同一个提交分出去的工作树 feat、fix（都有提交、都有没提交的改动），
// other 自己有没提交的改动（下一个文件不该走到它那里去）。
func reviewRepos(t *testing.T) (m *testutil.Repo, feat, fix, ws string) {
	t.Helper()
	m = testutil.NewRepo(t, "proj")
	m.Write("f1.txt", "1\n")
	m.Write("f2.txt", "2\n")
	m.Commit("base")
	side := filepath.Dir(m.Root)
	feat, fix = filepath.Join(side, "proj-feat"), filepath.Join(side, "proj-fix")
	for dir, b := range map[string]string{feat: "feat", fix: "fix"} {
		m.Git("worktree", "add", "-q", "-b", b, dir)
		w := m.In(dir)
		w.Write("f1.txt", "1\n"+b+"\n")
		w.Write("f2.txt", "2\n"+b+"\n")
		w.Commit(b)
		w.Write("f1.txt", "1\n"+b+"\n没提交\n")
		w.Write("new-"+b+".txt", "新的\n")
	}
	other := testutil.NewRepo(t, "other")
	other.Write("o.txt", "o\n")
	other.Commit("o")
	other.Write("o.txt", "改了\n")
	return m, feat, fix, testutil.Workspace(t, m.Root, other.Root)
}

// diffText 是当前 Diff 标签新的一边。
func diffText(t *testing.T, a *App) string {
	t.Helper()
	d := a.Ed().CurrentDoc()
	if d == nil || !d.IsChangeDiff() {
		t.Fatalf("当前标签不是 Diff：%+v", d)
	}
	return string(d.Raw[1])
}

// 审查工作树：没提交的也列出来、右边是磁盘上的；下一个文件在这个工作树的文件里走，到头有提示；
// 收起了、展开了别的工作树也照样走；agent 又改了，列表和开着的 Diff 跟着变；它提交了，接着走新的列表。
func TestReviewWorktreeUncommitted(t *testing.T) {
	m, feat, _, ws := reviewRepos(t)
	a, wait := newTestApp(t, ws)
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshAll(WhyOpen)
	for _, x := range a.Ws.Repos {
		wait(x.Name, idle(x))
	}
	a.Git().ToggleWorktrees(r)
	wait("算工作树状态", func() bool { return r.Wt.Info != nil && !r.Wt.Loading })
	tree := func(b string) Worktree {
		i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Branch == b })
		if i < 0 {
			t.Fatalf("没有工作树 %s", b)
		}
		return r.Wt.List[i]
	}
	cur := func() string {
		if d := a.Ed().CurrentDoc(); d != nil && d.IsChangeDiff() {
			return d.Change.Path
		}
		return ""
	}
	read := func() bool { d := a.Ed().CurrentDoc(); return d != nil && !d.Loading && d.DiffModel != nil }
	settled := func() bool { x := a.Ws.Git.WtExp; return x != nil && !x.Loading && !x.reading && !x.again }

	a.Git().ReviewWorktree(r, tree("feat"))
	wait("开第一个文件", func() bool { return cur() == "f1.txt" && read() })
	x := a.Ws.Git.WtExp
	if len(x.Files) != 3 || x.Commits != 1 || x.Uncommitted != 2 {
		t.Fatalf("feat 的文件：%+v", x)
	}
	if got := diffText(t, a); got != "1\nfeat\n没提交\n" {
		t.Errorf("右边不是磁盘上的：%q", got)
	}
	if w := a.Ed().CurrentDoc().Where(); !strings.HasSuffix(w, "→ proj-feat") {
		t.Errorf("状态栏写的是 %q", w)
	}
	if stage, unstage, discard := HunkOps(a.Ed().CurrentDoc()); stage || unstage || discard {
		t.Error("审查的 Diff 上不该有暂存、丢弃")
	}
	a.Exec("diff.nextFile")
	if cur() != "f2.txt" || a.Ed().CurrentDoc().Change.Work != "" {
		t.Fatalf("下一个是 %q（%+v）", cur(), a.Ed().CurrentDoc().Change)
	}
	if i := a.Ws.Git.Sel; i < 0 || a.Git().GitRows()[i].Kind != RowWtFile || a.Git().GitRows()[i].Change.Path != "f2.txt" {
		t.Errorf("Git 栏的选中没跟过来：%d", i)
	}

	// 展开别的工作树（同一个提交分出去的）：下一个还是 feat 的文件
	a.Git().ExpandWorktree(r, tree("fix"))
	wait("读 fix", settled)
	a.Exec("diff.nextFile")
	if cur() != "new-feat.txt" {
		t.Fatalf("展开了 fix 之后下一个是 %q", cur())
	}
	a.Ws.saying = Saying{}
	a.Exec("diff.nextFile")
	if cur() != "new-feat.txt" || a.Ws.saying.Text != "已经是最后一个文件" {
		t.Errorf("到头了：%q toast=%q", cur(), a.Ws.saying.Text)
	}
	// 全收起来，往回也能走
	a.Git().ToggleWorktree(r, tree("fix"))
	a.Exec("diff.prevFile")
	a.Exec("diff.prevFile")
	if cur() != "f1.txt" {
		t.Fatalf("往回走到 %q", cur())
	}

	// agent 又改了：开着的 Diff 和列表都跟着变
	a.Git().ExpandWorktree(r, tree("feat"))
	wait("读 feat", settled)
	w := m.In(feat)
	w.Write("f1.txt", "1\nfeat\n又改了\n")
	w.Write("f2.txt", "2\nfeat\n也改了\n")
	a.Repos().reloadWtInfo(r, r.Wt.List[slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Branch == "feat" })].Path)
	wait("Diff 跟着变", func() bool { return read() && string(a.Ed().CurrentDoc().Raw[1]) == "1\nfeat\n又改了\n" })
	wait("列表跟着变", func() bool { return settled() && a.Ws.Git.WtExp.Uncommitted == 3 })

	// agent 提交了：HEAD 动了，开着的 Diff 还认得是这个工作树的，接着走
	w.Git("add", "-A")
	w.Commit("feat 2")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", func() bool { return idle(r)() && !r.Wt.Loading && settled() && a.Ws.Git.WtExp.Commits == 2 })
	if n := a.Ws.Git.WtExp.Uncommitted; n != 0 {
		t.Errorf("都提交了还有 %d 个没提交", n)
	}
	a.Exec("diff.nextFile")
	wait("读 f2", read)
	if cur() != "f2.txt" || diffText(t, a) != "2\nfeat\n也改了\n" {
		t.Errorf("提交之后下一个是 %q %q", cur(), diffText(t, a))
	}
	if s := m.Git("status", "--porcelain"); s != "" {
		t.Errorf("主仓库变了：%s", s)
	}
}

// 下一个文件在两个提交的比较里走；哪个列表里都没有的（会话恢复的、从 blame 开的）先在后台读那次提交的文件再走。
func TestStepFileRangeAndUnread(t *testing.T) {
	m, _, _, ws := reviewRepos(t)
	m.Write("a.txt", "a\n")
	m.Write("b.txt", "b\n")
	m.Commit("两个文件")
	m.Write("c.txt", "c\n")
	m.Commit("再一个")
	a, wait := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	a.Repos().RefreshAll(WhyOpen)
	wait("读状态", idle(r))
	base, two, top := m.Git("rev-parse", "HEAD~2"), m.Git("rev-parse", "HEAD~1"), m.Git("rev-parse", "HEAD")
	cur := func() string { return a.Ed().CurrentDoc().Change.Path }

	a.Hist().CompareCommits(r, git.Commit{Hash: base, Date: time.Unix(1, 0)}, git.Commit{Hash: top, Date: time.Unix(2, 0)})
	wait("比较", func() bool { c := HistOf(r).Compare; return c != nil && !c.Loading })
	a.Ed().OpenDiff(r, HistOf(r).Compare.Files[0], false)
	a.Exec("diff.nextFile")
	a.Exec("diff.nextFile")
	if cur() != "c.txt" {
		t.Errorf("比较里走两个到了 %q", cur())
	}

	a.Ed().OpenDiff(r, git.Change{Kind: git.InCommit, Commit: two, Parent: base, Path: "a.txt", Code: 'A'}, false)
	a.Exec("diff.nextFile")
	wait("读完再走", func() bool { return cur() == "b.txt" })
	a.Ws.saying = Saying{}
	a.Exec("diff.nextFile")
	if cur() != "b.txt" || a.Ws.saying.Text != "已经是最后一个文件" {
		t.Errorf("这次提交只有两个文件：%q %q", cur(), a.Ws.saying.Text)
	}
}

// 工作树里没提交的改动的 Diff 不记进会话：下次打开时工作树多半已经变了、没了。
func TestReviewDiffNotInSession(t *testing.T) {
	ch := git.Change{Kind: git.InCommit, Commit: "c", Parent: "p", Path: "a.txt", Code: 'M', Range: true}
	if _, ok := sessionTab(docs.NewDiff("/r", ch)); !ok {
		t.Error("提交里的该记")
	}
	ch.Work = "/wt"
	if _, ok := sessionTab(docs.NewDiff("/r", ch)); ok {
		t.Error("工作树磁盘上的不该记")
	}
}

// agent 在工作树里停下了、留着没提交的改动：进"需要你"条（排在可合并的前面），组收着也认得出来；
// 又跑起来、提交干净了就不算；没有 agent 的工作树光有改动不算。
func TestNeedsYouReview(t *testing.T) {
	m, feat, fix, ws := reviewRepos(t)
	m.In(fix).Git("stash", "-q", "-u") // fix 干净了：可合并
	a, wait := newTestApp(t, ws)
	showGroups(a)
	a.Ws.Term.agents = &agentPoller{quit: true}
	clock := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	a.W.Host.clock = func() time.Time { return clock }
	r := a.Ws.Repos[0]
	a.Repos().RefreshAll(WhyOpen)
	for _, x := range a.Ws.Repos {
		wait(x.Name, idle(x))
	}
	frame := func() { a.BeginFrame(); a.Git().SyncWtAuto(); a.EndFrame() }
	frame()
	if r.Wt.Loading || len(a.Git().NeedsYou()) != 0 {
		t.Fatalf("没有 agent、组收着时不该算状态：%+v", a.Git().NeedsYou())
	}

	_, _, p := a.Term().ActivePane()
	fakeTerm(t, a, r, p, 900001)
	p.Term.Feed([]byte("\x1b]7;file://localhost" + feat + "\x07"))
	wait("回调跑完", func() bool { return true })
	p.paneOutput(clock)
	a.Term().noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: true}})
	clock = clock.Add(time.Minute) // 一分钟没输出：停下了
	frame()
	wait("算工作树状态", func() bool { return r.Wt.Info != nil && !r.Wt.Loading })
	ns := a.Git().NeedsYou()
	if len(ns) != 2 || ns[0].State != WtReview || ns[0].Wt.Branch != "feat" || ns[1].State != WtMergeable || ns[1].Wt.Branch != "fix" {
		t.Fatalf("feat 待审查、fix 可合并：%+v", ns)
	}
	if a.Git().WtShown(r) {
		t.Error("不该自己展开组")
	}
	if top, ok := a.Git().WtGroupTop(r); !ok || top != WtReview {
		t.Errorf("收着的组头：%v %v", top, ok)
	}
	a.Git().StepNeedsYou(1)
	if !a.Git().WtExpanded(r, ns[0].Wt) {
		t.Error("下一个需要你的该跳到 feat")
	}

	p.paneOutput(clock) // 又有输出：在跑，不打扰
	if ns := a.Git().NeedsYou(); slices.ContainsFunc(ns, func(n NeedYou) bool { return n.Wt.Branch == "feat" }) {
		t.Errorf("在跑的不该在条上：%+v", ns)
	}
}

// 两个工作树停在同一个提交上（agent 都还没提交）、改了同一个文件：开着的是哪个工作树的 Diff，只有展开那个时才选中它的行。
func TestReviewRowSameHead(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("f.txt", "1\n")
	m.Commit("base")
	side := filepath.Dir(m.Root)
	for _, b := range []string{"feat", "fix"} {
		m.Git("worktree", "add", "-q", "-b", b, filepath.Join(side, "proj-"+b))
		m.In(filepath.Join(side, "proj-"+b)).Write("f.txt", b+"\n")
	}
	other := testutil.NewRepo(t, "other")
	other.Write("o.txt", "o\n")
	other.Commit("o")
	a, wait := newTestApp(t, testutil.Workspace(t, m.Root, other.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	a.Git().ToggleWorktrees(r)
	tree := func(b string) Worktree {
		return r.Wt.List[slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Branch == b })]
	}
	loaded := func() bool { x := a.Ws.Git.WtExp; return x != nil && !x.Loading && len(x.Files) == 1 }
	a.Git().ReviewWorktree(r, tree("feat"))
	wait("开 feat 的 f.txt", func() bool { d := a.Ed().CurrentDoc(); return loaded() && d != nil && !d.Loading })
	if got := diffText(t, a); got != "feat\n" {
		t.Fatalf("右边 %q", got)
	}
	d, rows := a.Ed().CurrentDoc(), a.Git().GitRows()
	if i := a.Git().docChangeRow(rows); i < 0 || rows[i].Wt.Branch != "feat" {
		t.Errorf("feat 展开着时它的行是 %d", i)
	}
	a.Git().ExpandWorktree(r, tree("fix"))
	wait("读 fix", loaded)
	if i := a.Git().docChangeRow(a.Git().GitRows()); i >= 0 {
		t.Errorf("展开的是 fix，却选中了它的行 %d", i)
	}
	a.Git().ReviewWorktree(r, tree("fix"))
	wait("开 fix 的 f.txt", func() bool { c := a.Ed().CurrentDoc(); return c != nil && c != d && !c.Loading })
	if got := diffText(t, a); got != "fix\n" {
		t.Errorf("审查 fix 看到的是 %q", got)
	}
}
