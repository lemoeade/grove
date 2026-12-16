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

// 八种状态怎么算：agent 的压过改动，有改动压过可合并，领先 0、落后 ≥ 1 的是已合并，目录没了的也算已合并；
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
		{"等你压过改动", AgentWaiting, wt("a", false), dirty, WtWaiting},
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
		{"可清理并进已合并", AgentNone, gone, nil, WtMerged},
		{"分离 HEAD 不算已合并", AgentNone, detached, merged, WtPlain},
		{"主工作树不会可合并", AgentNone, wt("main", true), ahead, WtPlain},
		{"主工作树有改动", AgentNone, wt("main", true), dirty, WtDirty},
	} {
		if got := WtStateOf(c.ag, c.w, c.info); got != c.want {
			t.Errorf("%s：%v，要 %v", c.name, got, c.want)
		}
	}
}

// 组里按 等你 → 运行中 → 可合并 → 有改动 → 空闲 → 没有 agent → 已合并 排，主工作树仍在最前，同一档保持原来的顺序。
func TestSortWts(t *testing.T) {
	st := map[string]WtState{"m": WtPlain, "a": WtMerged, "b": WtDirty, "c": WtWaiting, "d": WtMergeable, "e": WtDirty, "f": WtRunning, "g": WtIdle}
	var in []Worktree
	for _, n := range []string{"a", "b", "m", "c", "d", "e", "f", "g"} {
		in = append(in, wt(n, n == "m"))
	}
	out := SortWts(in, func(w Worktree) WtState { return st[w.Branch] })
	var got []string
	for _, w := range out {
		got = append(got, w.Branch)
	}
	if want := []string{"m", "c", "f", "d", "b", "e", "g", "a"}; !slices.Equal(got, want) {
		t.Errorf("排序 %v，要 %v", got, want)
	}
	if in[0].Branch != "a" {
		t.Error("SortWts 改了传进来的切片")
	}
}

// 收起的组头只放要你管的那几档里最靠前的；有改动、空闲、已合并的不放（有 agent 的见 TestWtReview、TestNeedsYou 那几个）。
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

// 展开的工作树列的是 main...分支：主分支后来多出的改动不算；"需要你"条在有可合并的工作树时出现，
// 上一个 / 下一个在它们之间跳、展开并选中；合并完（领先 0）就从条上消失。
func TestWtExpandAndNeedsYou(t *testing.T) {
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

	a, wait := newTestApp(t, wsFile(t, "需要你", m.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	if len(a.Git().NeedsYou()) != 0 {
		t.Fatalf("没算过状态时不该认出可合并：%+v", a.Git().NeedsYou())
	}
	a.Git().ToggleWorktrees(r)
	wait("算工作树状态", func() bool { return r.Wt.Info != nil && !r.Wt.Loading })
	ns := a.Git().NeedsYou()
	if len(ns) != 2 || ns[0].State != WtMergeable || ns[1].State != WtMergeable {
		t.Fatalf("两个都该可合并：%+v", ns)
	}

	// 收起组：有可合并的也不再自动展开，只剩组头；但状态照样算（"需要你"条、组头的符号还在），重读后 WtInfo 也还在
	a.Git().ToggleWorktrees(r)
	a.Git().SyncWtAuto()
	if a.Git().WtShown(r) || !wtTracked(r, &a.W.Shared.Settings) {
		t.Fatalf("收起后应不列行、照样算状态：shown=%v tracked=%v", a.Git().WtShown(r), wtTracked(r, &a.W.Shared.Settings))
	}
	if slices.ContainsFunc(a.Git().GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowWorktree }) {
		t.Fatal("收起的组不该列工作树")
	}
	if top, ok := a.Git().WtGroupTop(r); !ok || top != WtMergeable || len(a.Git().NeedsYou()) != 2 {
		t.Fatalf("收着时组头符号 %v %v、需要你 %d 条", top, ok, len(a.Git().NeedsYou()))
	}
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", func() bool { return idle(r)() && !r.Wt.Loading })
	a.Git().SyncWtAuto()
	if r.Wt.Info == nil || len(a.Git().NeedsYou()) != 2 || a.Git().WtShown(r) {
		t.Fatalf("收着重读后应照样算出可合并：%+v", a.Git().NeedsYou())
	}

	// 下一个：跳到第一个，展开、选中
	a.Git().StepNeedsYou(1)
	first := ns[0].Wt
	if !a.Git().WtExpanded(r, first) {
		t.Fatalf("下一个后应展开 %s", first.Branch)
	}
	rows := a.Git().GitRows()
	if a.Ws.Git.Sel < 0 || rows[a.Ws.Git.Sel].Kind != RowWorktree || rows[a.Ws.Git.Sel].Wt.Path != first.Path {
		t.Fatalf("下一个后应选中 %s：%d", first.Branch, a.Ws.Git.Sel)
	}
	wait("读 main...分支", func() bool { return !a.Ws.Git.WtExp.Loading })
	want := map[string]string{"feat": "feat.txt", "fix": "fix.txt"}[first.Branch]
	if x := a.Ws.Git.WtExp; x.Err != nil || x.Commits != 1 || len(x.Files) != 1 || x.Files[0].Path != want {
		t.Fatalf("main...%s 应只有 %s：%+v", first.Branch, want, x)
	}
	rows = a.Git().GitRows()
	i := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowWtFile })
	if i < 0 || rows[i-1].Kind != RowWtSummary || rows[i].Change.Path != want || !rows[i].Change.Range {
		t.Fatalf("展开的工作树下面应是摘要和 %s：%+v", want, rows)
	}
	if slices.ContainsFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowWtFile && cr.Change.Path == "main.txt" }) {
		t.Error("主分支后来的改动不该算进 main...分支")
	}

	// 下一个、再下一个：在两个之间转圈；上一个往回
	a.Git().StepNeedsYou(1)
	if !a.Git().WtExpanded(r, ns[1].Wt) {
		t.Errorf("再下一个应展开 %s", ns[1].Wt.Branch)
	}
	a.Git().StepNeedsYou(1)
	if !a.Git().WtExpanded(r, first) {
		t.Errorf("转回第一个")
	}
	a.Git().StepNeedsYou(-1)
	if !a.Git().WtExpanded(r, ns[1].Wt) {
		t.Errorf("上一个应回到 %s", ns[1].Wt.Branch)
	}

	// 合并 feat：确认框点了才合，合完 feat 领先 0，从条上消失、变成已合并
	feat := ns[slices.IndexFunc(ns, func(n NeedYou) bool { return n.Wt.Branch == "feat" })].Wt
	if why := MergeWorktreeWhy(r, feat); why != "" {
		t.Fatalf("feat 应能合并：%s", why)
	}
	a.Git().MergeWorktree(r, feat)
	if a.Win().Confirming() == nil || a.Win().Confirming() == nil {
		t.Fatal("合并前应先问")
	}
	a.Win().Accept()
	wait("合并完", func() bool {
		info := r.Wt.Info[feat.Path]
		return idle(r)() && r.Running() == nil && info != nil && info.Ahead == 0 && !r.Wt.Loading
	})
	ns = a.Git().NeedsYou()
	if len(ns) != 1 || ns[0].Wt.Branch != "fix" {
		t.Errorf("合并后条上只剩 fix：%+v", ns)
	}
	if s := a.Git().WtState(r, feat); s != WtMerged {
		t.Errorf("合并后 feat 应是已合并：%v", s)
	}
}

// Git 栏画一帧（SyncWtAuto、"需要你"条、GitRows 排序、组头、每个工作树行、终端行）要问好多遍各工作树上的 agent，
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
	a, wait := newTestApp(t, wsFile(t, "一帧", m.Root))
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
	if len(a.Git().NeedsYou()) != 3 {
		t.Fatalf("三个都该可合并：%+v", a.Git().NeedsYou())
	}

	// 照 gitView 的顺序画一帧
	frame := func() {
		a.BeginFrame()
		a.Git().SyncWtAuto()
		a.Git().NeedsYou()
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

	a, wait := newTestApp(t, wsFile(t, "跟着 HEAD", m.Root))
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
