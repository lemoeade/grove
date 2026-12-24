package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

func wt(name string, main bool) Worktree {
	return Worktree{Worktree: git.Worktree{Path: "/w/" + name, Branch: name, Head: "h-" + name, Main: main}}
}

// 八种状态怎么算：agent 的压过改动，有改动压过可合并，领先 0、落后 ≥ 1 的是已合并，目录没了的是自己一种；
// 刚建、还没提交的（领先、落后都是 0）不算已合并。
func TestWtStateOf(t *testing.T) {
	clean := &WtInfo{}
	merged := &WtInfo{Behind: 1}
	ahead := &WtInfo{Ahead: 2}
	dirty := &WtInfo{Dirty: 3, Ahead: 2}
	gone := wt("gone", false)
	gone.Prunable = true
	detached := wt("det", false)
	detached.Branch = ""
	for _, c := range []struct {
		name string
		ag   AgentKind
		w    Worktree
		info *WtInfo
		want WtState
	}{
		{"运行中压过改动", AgentRunning, wt("a", false), dirty, WtRunning},
		{"运行中", AgentRunning, wt("a", false), ahead, WtRunning},
		{"可合并", AgentNone, wt("a", false), ahead, WtMergeable},
		{"空闲时干净领先也算可合并", AgentIdle, wt("a", false), ahead, WtMergeable},
		{"有改动", AgentNone, wt("a", false), dirty, WtDirty},
		{"agent 停下了、有改动", AgentIdle, wt("a", false), dirty, WtReview},
		{"主工作树上 agent 停下了、有改动", AgentIdle, wt("main", true), dirty, WtDirty},
		{"空闲", AgentIdle, wt("a", false), clean, WtIdle},
		{"还没算", AgentNone, wt("a", false), nil, WtPlain},
		{"已合并", AgentNone, wt("a", false), merged, WtMerged},
		{"刚建的不算已合并", AgentNone, wt("a", false), clean, WtPlain},
		{"目录没了", AgentNone, gone, nil, WtGone},
		{"目录没了的不看原来读到的", AgentNone, gone, merged, WtGone},
		{"分离 HEAD 不算已合并", AgentNone, detached, merged, WtPlain},
		{"主工作树不会可合并", AgentNone, wt("main", true), ahead, WtPlain},
		{"主工作树有改动", AgentNone, wt("main", true), dirty, WtDirty},
	} {
		if got := WtStateOf(c.ag, c.w, c.info); got != c.want {
			t.Errorf("%s：%v，要 %v", c.name, got, c.want)
		}
	}
}

// 组里按名字排，不分大小写，在跑、有改动不影响顺序；主工作树在最前，已合并的、目录没了的依次在最后。
func TestSortWts(t *testing.T) {
	st := map[string]WtState{"m": WtPlain, "a": WtMerged, "b": WtDirty, "C": WtReview, "d": WtMergeable, "e": WtDirty, "f": WtRunning, "g": WtIdle, "0": WtGone}
	var in []Worktree
	for _, n := range []string{"0", "g", "a", "b", "m", "f", "d", "e", "C"} {
		in = append(in, wt(n, n == "m"))
	}
	out := SortWts(in, func(w Worktree) WtState { return st[w.Branch] })
	var got []string
	for _, w := range out {
		got = append(got, w.Branch)
	}
	if want := []string{"m", "b", "C", "d", "e", "f", "g", "a", "0"}; !slices.Equal(got, want) {
		t.Errorf("排序 %v，要 %v", got, want)
	}
	if in[0].Branch != "0" {
		t.Error("SortWts 改了传进来的切片")
	}
}

// 收起的组头只放运行中、待审查、可合并里最靠前的；有改动、空闲、已合并的不放（有 agent 的见 TestWtReviewState）。
func TestWtGroupTop(t *testing.T) {
	a := Blank()
	dirty, ahead, merged := &WtInfo{Dirty: 3}, &WtInfo{Ahead: 2}, &WtInfo{Behind: 1}
	for _, c := range []struct {
		in []*WtInfo
		ok bool
	}{{nil, false}, {[]*WtInfo{dirty, merged, nil}, false}, {[]*WtInfo{merged, dirty, ahead, dirty}, true}} {
		r := &Repo{}
		r.Wt.Info = map[string]*WtInfo{}
		for i, info := range c.in {
			w := wt(string(rune('a'+i)), false)
			r.Wt.List = append(r.Wt.List, w)
			r.Wt.Info[w.Path] = info
		}
		if top, ok := a.Git().WtGroupTop(r); ok != c.ok || ok && top != WtMergeable {
			t.Errorf("%d 个：%v %v，要 %v", len(c.in), top, ok, c.ok)
		}
	}
}

// wtsIn 是仓库 r 里状态是 st 的工作树（照 r.Wt.List 的顺序）。
func wtsIn(a *App, r *Repo, st WtState) (ws []Worktree) {
	for _, w := range r.Wt.List {
		if a.Git().WtState(r, w) == st {
			ws = append(ws, w)
		}
	}
	return ws
}

// 展开的工作树列的是 main...分支：主分支后来多出的改动不算；同时只展开一个；合并完（领先 0）从可合并变成已合并。
func TestWtExpandAndMerge(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	side := filepath.Dir(m.Root)
	featDir, fixDir := filepath.Join(side, "proj-feat"), filepath.Join(side, "proj-fix")
	m.Git("worktree", "add", "-q", "-b", "feat", featDir)
	m.Git("worktree", "add", "-q", "-b", "fix", fixDir)
	m.In(featDir).Write("feat.txt", "分支\n")
	m.In(featDir).Commit("分支的提交")
	m.In(fixDir).Write("fix.txt", "修\n")
	m.In(fixDir).Commit("修的提交")
	m.Write("main.txt", "主分支后来的\n") // 主分支在分出去之后又多了一个提交
	m.Commit("主分支的提交")

	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "展开", m.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	if ws := wtsIn(a, r, WtMergeable); len(ws) != 0 {
		t.Fatalf("没算过状态时不该认出可合并：%+v", ws)
	}
	a.Git().ToggleWorktrees(r)
	wait("算工作树状态", func() bool { return r.Wt.Info != nil && !r.Wt.Loading })
	ns := wtsIn(a, r, WtMergeable)
	if len(ns) != 2 {
		t.Fatalf("两个都该可合并：%+v", ns)
	}

	// 收起组：有可合并的也不再自动展开，只剩组头；但状态照样算（组头的符号还在），重读后 WtInfo 也还在
	a.Git().ToggleWorktrees(r)
	a.Git().SyncWtAuto()
	if a.Git().WtShown(r) || !a.Git().wtTracked(r) {
		t.Fatalf("收起后应不列行、照样算状态：shown=%v tracked=%v", a.Git().WtShown(r), a.Git().wtTracked(r))
	}
	if slices.ContainsFunc(a.Git().GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowWorktree }) {
		t.Fatal("收起的组不该列工作树")
	}
	if top, ok := a.Git().WtGroupTop(r); !ok || top != WtMergeable || len(wtsIn(a, r, WtMergeable)) != 2 {
		t.Fatalf("收着时组头符号 %v %v、可合并 %d 个", top, ok, len(wtsIn(a, r, WtMergeable)))
	}
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", func() bool { return idle(r)() && !r.Wt.Loading })
	a.Git().SyncWtAuto()
	if r.Wt.Info == nil || len(wtsIn(a, r, WtMergeable)) != 2 || a.Git().WtShown(r) {
		t.Fatalf("收着重读后应照样算出可合并：%+v", wtsIn(a, r, WtMergeable))
	}

	// 打开组，展开第一个
	a.Git().ToggleWorktrees(r)
	first := ns[0]
	a.Git().ExpandWorktree(r, first)
	if !a.Git().WtExpanded(r, first) {
		t.Fatalf("应展开 %s", first.Branch)
	}
	wait("读 main...分支", func() bool { return !a.Ws.Git.WtExp.Loading })
	want := map[string]string{"feat": "feat.txt", "fix": "fix.txt"}[first.Branch]
	if x := a.Ws.Git.WtExp; x.Err != nil || x.Commits != 1 || len(x.Files) != 1 || x.Files[0].Path != want {
		t.Fatalf("main...%s 应只有 %s：%+v", first.Branch, want, x)
	}
	rows := a.Git().GitRows()
	i := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowWtFile })
	if i < 0 || rows[i-1].Kind != RowWtSummary || rows[i].Change.Path != want || !rows[i].Change.Range {
		t.Fatalf("展开的工作树下面应是摘要和 %s：%+v", want, rows)
	}
	if slices.ContainsFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowWtFile && cr.Change.Path == "main.txt" }) {
		t.Error("主分支后来的改动不该算进 main...分支")
	}

	// 展开另一个，先前的收起
	if a.Git().ExpandWorktree(r, ns[1]); !a.Git().WtExpanded(r, ns[1]) || a.Git().WtExpanded(r, first) {
		t.Errorf("应只展开 %s", ns[1].Branch)
	}

	// 合并 feat：确认框点了才合，合完 feat 领先 0，变成已合并
	feat := wtAt(t, r, featDir)
	if why := MergeWorktreeWhy(r, feat); why != "" {
		t.Fatalf("feat 应能合并：%s", why)
	}
	a.Git().MergeWorktree(r, feat)
	wait("合并前先问", func() bool { return a.Win().Confirming() != nil })
	if q := a.Win().Confirming(); q.Title != "把 feat 合并到 main？" || q.Message != "合进来 1 个提交，改了 1 个文件。有冲突时会停下来，可以中止。" {
		t.Errorf("问的是 %q %q", q.Title, q.Message)
	}
	a.Win().Accept()
	wait("合并完", func() bool {
		info := r.Wt.Info[feat.Path]
		return idle(r)() && r.Running() == nil && info != nil && info.Ahead == 0 && !r.Wt.Loading
	})
	if ns := wtsIn(a, r, WtMergeable); len(ns) != 1 || ns[0].Branch != "fix" {
		t.Errorf("合并后可合并的只剩 fix：%+v", ns)
	}
	if s := a.Git().WtState(r, feat); s != WtMerged {
		t.Errorf("合并后 feat 应是已合并：%v", s)
	}

	// 合并完的提示上能接着移除那个工作树，照旧先问
	got := a.Said()
	if got.Text != "feat 合并进了 main" || got.Action != "移除工作树…" {
		t.Fatalf("说的是 %+v", got)
	}
	got.Run()
	if d := a.Wt().WtDlg(); d == nil || d.Kind != WtRemove || d.Wt.Path != feat.Path {
		t.Fatalf("该打开移除工作树的对话框：%+v", d)
	}
	a.Win().Cancel()

	// 从分支菜单里合并的没有这个按钮
	a.Ops().Merge(r, branchNamed(t, r, "fix"))
	wait("合并 fix", func() bool { return idle(r)() && a.Said().Text == "fix 合并进了 main" })
	if got := a.Said(); got.Action != "" {
		t.Errorf("从分支菜单合并的：%+v", got)
	}
}

// 工作树的分支合并停在冲突上，解决完继续：提示照样带“移除工作树…”。里面的提交主分支都有了的不问，说一声。
func TestMergeWorktreeConflict(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	m.In(dir).Write("a.txt", "分支的\n")
	m.In(dir).Commit("分支的提交")
	m.Write("a.txt", "主分支的\n")
	m.Commit("主分支的提交")
	a, r, wait := dailyApp(t, m)
	w := wtAt(t, r, dir)
	a.Git().MergeWorktree(r, w)
	confirm(t, a, wait, "把 feat 合并到 main？")
	wait("停在冲突上", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
	m.Write("a.txt", "合起来的\n")
	m.Git("add", "-A")
	refresh(a, r, wait)
	a.Ops().ContinueOngoing(r)
	wait("继续合并", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if got := a.Said(); got.Text != "feat 合并进了 main" || got.Action != "移除工作树…" {
		t.Errorf("说的是 %+v", got)
	}

	a.Git().MergeWorktree(r, w)
	wait("没有要合的", func() bool { return a.Said().Kind == SayingNot })
	if got := a.Said(); got.Text != "feat 的提交 main 里都有了" || a.Win().Confirming() != nil {
		t.Errorf("说的是 %+v，问了 %v", got, a.Win().Confirming())
	}
}

// Git 栏画一帧（SyncWtAuto、GitRows 排序、组头、每个工作树行、终端行）要问好多遍各工作树上的 agent，
// 每一遍都扫所有终端格：一帧之内每个工作树只该真算一遍；帧外（输入回调、命令）照旧现算，看得到最新的终端状态。
func TestWtAgentOncePerFrame(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	side := filepath.Dir(m.Root)
	for _, b := range []string{"feat", "fix", "doc"} {
		dir := filepath.Join(side, "proj-"+b)
		m.Git("worktree", "add", "-q", "-b", b, dir)
		m.In(dir).Write(b+".txt", b+"\n")
		m.In(dir).Commit(b)
	}
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "一帧", m.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	a.Git().ToggleWorktrees(r)
	wait("算工作树状态", func() bool { return r.Wt.Info != nil && !r.Wt.Loading })
	n := len(r.Wt.List)
	if n < 3 {
		t.Fatalf("工作树只有 %d 个", n)
	}
	if ws := wtsIn(a, r, WtMergeable); len(ws) != 3 {
		t.Fatalf("三个都该可合并：%+v", ws)
	}

	// 照 gitView 的顺序画一帧
	frame := func() {
		a.BeginFrame()
		a.Git().SyncWtAuto()
		for _, cr := range a.Git().GitRows() {
			switch cr.Kind {
			case RowWorktrees:
				a.Git().WtGroupTop(cr.Repo)
			case RowWorktree, RowWtTerm:
				a.Git().WtAgent(cr.Repo, cr.Wt)
			}
		}
		a.EndFrame()
	}
	a.Ws.Git.wtAg.runs = 0
	frame()
	if got := a.Ws.Git.wtAg.runs; got != n {
		t.Fatalf("一帧里算了 %d 遍工作树上的 agent，该是每个工作树一遍（%d）", got, n)
	}
	frame()
	if got := a.Ws.Git.wtAg.runs; got != 2*n {
		t.Fatalf("下一帧该重算（终端状态会变）：%d 遍，该是 %d", got, 2*n)
	}
	a.Git().WtAgent(r, r.Wt.List[0])
	a.Git().WtAgent(r, r.Wt.List[0])
	if got := a.Ws.Git.wtAg.runs; got != 2*n+2 {
		t.Fatalf("帧外不该缓存：%d 遍，该是 %d", got, 2*n+2)
	}
}

// 展开着的工作树里又有了提交（agent 在里面干活）：读完仓库后摘要和比主分支多出的文件跟着新的 HEAD 重读，
// 不能还是展开那时的（文件行会开旧的 Diff）；读完之前还列着上一次的文件。
func TestWtExpandFollowsHead(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	featDir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", featDir)
	feat := m.In(featDir)
	feat.Write("one.txt", "1\n")
	feat.Commit("一")

	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "跟着 HEAD", m.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	a.Git().ToggleWorktrees(r)
	w := r.Wt.List[slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Branch == "feat" })]
	a.Git().ExpandWorktree(r, w)
	wait("读 main...feat", func() bool { return !a.Ws.Git.WtExp.Loading })
	if x := a.Ws.Git.WtExp; x.Commits != 1 || len(x.Files) != 1 {
		t.Fatalf("展开时应是 1 个提交 1 个文件：%+v", x)
	}

	feat.Write("two.txt", "2\n")
	feat.Commit("二")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", func() bool {
		i := slices.IndexFunc(r.Wt.List, func(o Worktree) bool { return o.Path == w.Path })
		return idle(r)() && i >= 0 && r.Wt.List[i].Head != w.Head
	})
	if x := a.Ws.Git.WtExp; x == nil || x.Path != w.Path || x.Loading && len(x.Files) != 1 {
		t.Fatalf("重读时应还展开着、列着上一次的文件：%+v", x)
	}
	wait("重读 main...feat", func() bool { return !a.Ws.Git.WtExp.Loading })
	x := a.Ws.Git.WtExp
	if x.Head == w.Head || x.Commits != 2 || len(x.Files) != 2 {
		t.Fatalf("HEAD 动了之后应是 2 个提交 2 个文件：%+v", x)
	}
	rows := a.Git().GitRows()
	if n := len(slices.DeleteFunc(slices.Clone(rows), func(cr ChangeRow) bool { return cr.Kind != RowWtFile })); n != 2 {
		t.Fatalf("展开的工作树下面应列 2 个文件，列了 %d 个", n)
	}
}
