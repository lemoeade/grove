package app

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
)

// histRepo 是一个状态和历史都读好了的仓库，提交的时间是 dates（新的在前）。
func histRepo(name string, done bool, dates ...time.Time) *Repo {
	r := repo.New("/tmp/histrows/" + name)
	r.Name, r.Loaded = name, true
	h := HistOf(r)
	h.Loaded, h.Done = true, done
	for i, d := range dates {
		h.Commits = append(h.Commits, git.Commit{Hash: fmt.Sprintf("%s%d", name, i), Date: d})
	}
	return r
}

// commitKey 是 r 读到的第 i 个提交那一行。
func commitKey(r *Repo, i int) HistKey {
	return HistKey{Kind: HistCommit, Repo: r, Hash: HistOf(r).Commits[i].Hash}
}

// subjectOf 是提交行 k 的标题。
func subjectOf(k HistKey) string {
	h := HistOf(k.Repo)
	return h.Commits[h.IndexOf(k.Hash)].Subject
}

// TestAllHistRows 是"所有仓库"视图的合并：按时间，同一时刻（时区不同也算）按仓库的顺序；普通文件夹和读不了的仓库
// 跳过；有仓库读到的用完了、后面还有就停在那里。
func TestAllHistRows(t *testing.T) {
	now := time.Now()
	noon := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	old := func(h int) time.Time { return noon.AddDate(0, -3, 0).Add(-time.Duration(h) * time.Hour) }

	a := histRepo("a", true, old(1), old(3))
	a.Status.Count = 2
	b := histRepo("b", true, old(1).UTC(), old(2))
	HistOf(b).Exp.Open = map[string]bool{"b0": true}
	HistOf(b).Exp.files = map[string][]git.Change{"b0": {{Path: "x"}, {Path: "y"}}}
	plain := histRepo("p", true, old(0))
	plain.Plain = true
	broken := histRepo("e", true, old(0))
	broken.Err = errors.New("boom")
	logErr := histRepo("l", false, old(0))
	HistOf(logErr).Err = errors.New("log")
	many := []*Repo{a}
	for i := range 9 {
		many = append(many, histRepo(string(rune('c'+i)), i != 4, old(1), old(3)))
	}

	for _, tc := range []struct {
		name  string
		repos []*Repo
		want  []string
	}{
		{"合并", []*Repo{a, b, plain, broken, logErr}, []string{"改动 a", "a0", "b0", "b0 的文件 x", "b0 的文件 y", "b1", "a1"}},
		{"没读完的停住", []*Repo{a, histRepo("g", false, old(2))}, []string{"改动 a", "a0", "g0"}},
		{"一条都没读到", []*Repo{a, histRepo("g", false)}, []string{"改动 a"}},
		{"很多仓库", many, []string{"改动 a", "a0", "c0", "d0", "e0", "f0", "g0", "h0", "i0", "j0", "k0", "a1", "c1", "d1", "e1", "f1", "g1"}},
	} {
		app := Blank()
		app.Ws.Repos = tc.repos
		rows := app.Hist().AllHistRows()
		var got []string
		for _, row := range rows {
			switch row.Kind {
			case HistDirty:
				got = append(got, "改动 "+row.Repo.Name)
			case HistCommit:
				got = append(got, row.Hash)
			case HistFile:
				got = append(got, fmt.Sprintf("%s 的文件 %s", row.Hash, row.Path))
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s：\n got %q\nwant %q", tc.name, got, tc.want)
		}
		if again := app.Hist().AllHistRows(); &again[0] != &rows[0] {
			t.Errorf("%s：什么都没变，应给同一片", tc.name)
		}
		HistOf(a).Exp.rev++
		if again := app.Hist().AllHistRows(); &again[0] == &rows[0] {
			t.Errorf("%s：展开变了，应重来", tc.name)
		}
	}
}

// TestHistRowsFollowChanges 验证 HistRows 与 AllHistRows 的缓存命中与各项变更时的失效一致性。
func TestHistRowsFollowChanges(t *testing.T) {
	r1 := testutil.NewRepo(t, "alpha")
	r1.Write("a.txt", "1\n")
	r1.Commit("alpha 1")
	r1.Write("a.txt", "2\n")
	r1.Commit("alpha 2")

	r2 := testutil.NewRepo(t, "beta")
	r2.Write("b.txt", "1\n")
	r2.Commit("beta 1")

	a, wait := newTestApp(t, testutil.Workspace(t, r1.Root, r2.Root))
	t.Cleanup(a.Close)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return alpha.Loaded && beta.Loaded })
	a.Hist().EnsureAllHistory()
	wait("历史读完", func() bool { return HistOf(alpha).Loaded && HistOf(beta).Loaded })

	// 1. HistRows 命中缓存（返回同一底层切片）
	hr1 := HistRows(alpha)
	hr2 := HistRows(alpha)
	if len(hr1) == 0 || &hr1[0] != &hr2[0] {
		t.Fatalf("HistRows 连续两次调用未命中缓存：len=%d", len(hr1))
	}

	// 2. 展开提交后缓存失效并出现文件行
	a.Hist().ExpandCommit(alpha, commitKey(alpha, 0).Hash)
	wait("读提交文件", func() bool { return len(HistOf(alpha).Exp.files) > 0 })
	hr3 := HistRows(alpha)
	if len(hr3) <= len(hr1) {
		t.Fatalf("展开提交后 HistRows 未更新：%d → %d", len(hr1), len(hr3))
	}

	// 3. 未提交改动变化时缓存失效
	alpha.Status.Count = 1
	hr4 := HistRows(alpha)
	if len(hr4) != len(hr3)+1 || hr4[0] != (HistKey{Kind: HistDirty, Repo: alpha}) {
		t.Fatalf("未提交改动出现后 HistRows 未更新：%v", hr4)
	}
	alpha.Status.Count = 0

	// 4. AllHistRows 命中缓存，脏状态变更后立即失效
	ar1 := a.Hist().AllHistRows()
	ar2 := a.Hist().AllHistRows()
	if len(ar1) == 0 || &ar1[0] != &ar2[0] {
		t.Fatalf("AllHistRows 连续两次调用未命中缓存：len=%d", len(ar1))
	}

	alpha.Status.Count = 2
	ar3 := a.Hist().AllHistRows()
	if len(ar3) != len(ar1)+1 || ar3[0].Kind != HistDirty || ar3[0].Repo != alpha {
		t.Fatalf("仓库变脏后 AllHistRows 未更新：%+v", ar3[:min(3, len(ar3))])
	}
}

// "未提交的改动"只在看整段历史时有：搜索、只看 agent、一个文件的历史没有。它来去的时候选中还落在原来的提交上。
func TestUncommittedRow(t *testing.T) {
	repo := testutil.NewRepo(t, "dirty")
	repo.Write("a.txt", "1\n")
	repo.Commit("一")
	repo.Write("a.txt", "2\n")
	repo.Commit("二")
	repo.Write("a.txt", "3\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Current()
	h := HistOf(r)
	a.Repos().RefreshRepo(r, WhyManual)
	wait("状态", idle(r))
	a.Hist().LoadHistory(r, true)
	read := func() bool { return h.Loaded && !h.Loading }
	wait("历史", read)
	first := func() bool { return slices.Contains(HistRows(r), HistKey{Kind: HistDirty, Repo: r}) }
	if !first() {
		t.Fatal("有改动时第一行不是未提交的改动")
	}
	old := commitKey(r, 1)
	h.Sel = old
	here := func() bool { return h.Sel == old && slices.Contains(HistRows(r), old) }

	a.Ws.Hist.Query = "一"
	a.Hist().ReloadHistories()
	wait("搜索", read)
	if first() || len(h.Commits) != 1 {
		t.Errorf("搜索时还有未提交的改动：%v", HistRows(r))
	}
	if !here() {
		t.Errorf("那一行走了之后选中的是 %v", h.Sel)
	}
	a.Hist().ClearHistQuery()
	wait("清空搜索", read)
	if !first() || !here() {
		t.Errorf("那一行回来之后选中的是 %v", h.Sel)
	}

	a.Hist().ShowFileHistory(r, "a.txt", false)
	wait("文件历史", read)
	if first() {
		t.Error("一个文件的历史里还有未提交的改动")
	}
	a.Hist().ToggleHistAgent()
	wait("只看 agent", read)
	if first() || len(h.Commits) != 0 {
		t.Error("只看 agent 写的时还有未提交的改动")
	}
	a.Hist().ClearHistFilters(r)
	wait("清除筛选", read)
	if !first() || h.Path != "" || a.Ws.Hist.Agent || len(h.Commits) != 2 {
		t.Errorf("清除筛选后：路径 %q，只看 agent %v，%d 个", h.Path, a.Ws.Hist.Agent, len(h.Commits))
	}
}

// "所有仓库"接着读时只读快排到头的仓库：提交密的排完了一页，提交稀的一页还剩得多，不跟着读。
func TestLoadMoreAllHistory(t *testing.T) {
	busy, quiet := testutil.NewRepo(t, "busy"), testutil.NewRepo(t, "quiet")
	for _, repo := range []*testutil.Repo{busy, quiet} {
		repo.Write("a.txt", "1\n")
		repo.Commit("base")
		repo.ManyCommits(git.LogPage + 50)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, busy.Root, quiet.Root))
	t.Cleanup(a.Close)
	b, q := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return b.Loaded && q.Loaded })
	if a.Hist().AllHistMore() {
		t.Error("一页都没读就说还有")
	}
	a.Hist().EnsureAllHistory()
	wait("第一页", func() bool { return !a.Hist().AllHistLoading() && HistOf(b).Loaded && HistOf(q).Loaded })
	for i := range HistOf(q).Commits { // quiet 的都比 busy 的早
		HistOf(q).Commits[i].Date = HistOf(q).Commits[i].Date.AddDate(-1, 0, 0)
	}
	if !a.Hist().AllHistMore() || a.Hist().AllHistDone() {
		t.Fatal("两个仓库都没读到头，却说没有了")
	}
	a.Hist().LoadMoreAllHistory()
	wait("第二页", func() bool { return !a.Hist().AllHistLoading() })
	if n := len(HistOf(b).Commits); n != git.LogPage+51 || !HistOf(b).Done {
		t.Errorf("busy 读到 %d 个，读完 %v", n, HistOf(b).Done)
	}
	if n := len(HistOf(q).Commits); n != git.LogPage {
		t.Errorf("quiet 一个都没排出来，却又读了一页：%d 个", n)
	}
}

// 重读历史时选着的行按身份认：两种视图里选着的提交都不因为上面多了提交、收起了别的而换成别的行；重读还没回来时选的，
// 回来之后还是它（曾经跳回重读开始时选的那行）。
func TestHistSelKeepsRow(t *testing.T) {
	r1, r2 := testutil.NewRepo(t, "alpha"), testutil.NewRepo(t, "beta")
	for i := range 3 {
		r1.Write("a.txt", fmt.Sprint(i))
		r1.Commit(fmt.Sprint("alpha ", i))
	}
	r2.Write("b.txt", "1\n")
	r2.Commit("beta 1")
	a, wait := newTestApp(t, testutil.Workspace(t, r1.Root, r2.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	h := HistOf(r)
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return r.Loaded && a.Ws.Repos[1].Loaded })
	a.Hist().EnsureAllHistory()
	wait("历史读完", func() bool { return !a.Hist().AllHistLoading() && a.Hist().AllHistDone() })

	one, all := commitKey(r, 2), commitKey(r, 1)
	a.Hist().Pick(ListHistory, r, one)
	a.Hist().Pick(ListAllHist, nil, all)
	r1.Write("a.txt", "新的\n")
	r1.Commit("alpha 新的")
	a.Hist().LoadHistory(r, true)
	a.Hist().Pick(ListHistory, r, commitKey(r, 0)) // 还没读回来
	picked := h.Sel
	wait("重读", func() bool { return !h.Loading })
	if len(h.Commits) != 4 || h.Sel != picked || h.IndexOf(picked.Hash) != 1 {
		t.Errorf("重读时选的变成了 %v，应是 %v", h.Sel, picked)
	}
	if got := a.Hist().Picked(ListAllHist, nil); got != all || !slices.Contains(a.Hist().AllHistRows(), all) {
		t.Errorf("所有仓库里选着的变成了 %v，应是 %v", got, all)
	}

	// 收起一个提交：两种视图里选着它的文件的都退到它的标题上，选着别的不动
	a.Hist().ToggleCommit(r, all.Hash)
	wait("文件", func() bool { return len(h.Exp.files) > 0 })
	file := HistKey{Kind: HistFile, Repo: r, Hash: all.Hash, Path: "a.txt"}
	if !slices.Contains(HistRows(r), file) {
		t.Fatalf("展开后没有文件行：%v", HistRows(r))
	}
	a.Hist().Pick(ListAllHist, nil, file)
	a.Hist().ToggleCommit(r, all.Hash)
	if h.Sel != picked || a.Hist().Picked(ListAllHist, nil) != all {
		t.Errorf("收起后选着 %v、%v", h.Sel, a.Hist().Picked(ListAllHist, nil))
	}
}
