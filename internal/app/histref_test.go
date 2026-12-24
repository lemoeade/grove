package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// inHead 照读进来的历史从 HEAD 往前走；走到的集合记着，HEAD 或历史（重读、往下读）变了才重算。
func TestInHeadCache(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	r := a.Ws.Current()
	h := HistOf(r)
	// c3 → c2 → c1 → c0（c0 没读进来）；s1 是旁边分支上的，只连到 c1
	h.Commits = []git.Commit{
		{Hash: "c3", Parents: []string{"c2"}},
		{Hash: "s1", Parents: []string{"c1"}},
		{Hash: "c2", Parents: []string{"c1"}},
		{Hash: "c1", Parents: []string{"c0"}},
	}
	r.Extra.Head = "c3"
	for hash, want := range map[string]bool{"c3": true, "c2": true, "c1": true, "c0": true, "s1": false, "zz": false} {
		if got := inHead(r, hash); got != want {
			t.Errorf("inHead(%s) = %v，应为 %v", hash, got, want)
		}
	}
	old, first := h.Commits, &h.reach.hashes[0]
	inHead(r, "c2")
	if first != &h.reach.hashes[0] {
		t.Error("HEAD 和历史都没变，不该重算")
	}

	// 短哈希：前缀一样的几个里有走得到的就算
	h.Commits = []git.Commit{{Hash: "abc2"}, {Hash: "abc1", Parents: []string{"def0"}}}
	r.Extra.Head = "abc1"
	for short, want := range map[string]bool{"abc": true, "abc1": true, "abc2": false, "de": true, "": false} {
		if got := inHead(r, short); got != want {
			t.Errorf("inHead(%q) = %v，应为 %v", short, got, want)
		}
	}

	h.Commits = old
	r.Extra.Head = "s1" // 换到旁边分支
	if !inHead(r, "s1") || inHead(r, "c3") {
		t.Error("HEAD 换了没重算")
	}
	h.Commits = append([]git.Commit{{Hash: "s2", Parents: []string{"s1"}}}, h.Commits...) // 重读：多了一个新提交
	r.Extra.Head = "s2"
	if !inHead(r, "s2") || !inHead(r, "c1") || inHead(r, "c2") {
		t.Error("历史重读了没重算")
	}
}

// 仓库变了（暂存、提交、抓取……）重读历史：读过几页就重读几页，往下翻出来的还在，选在后面几页的提交还选着；
// 换了筛选只读第一页。刷新还没到就接着读下一页时，和上一页也接得上：不重复、不漏。
func TestHistoryRefreshKeepsPages(t *testing.T) {
	repo := testutil.NewRepo(t, "pages")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.ManyCommits(git.LogPage + 50)
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	h := HistOf(r)
	loaded := func() bool { return h.Loaded && !h.Loading }
	a.Hist().LoadHistory(r, true)
	wait("第一页", loaded)
	repo.Write("a.txt", "2\n")
	repo.Commit("第一页之后的")
	a.Hist().LoadHistory(r, false)
	wait("第二页", loaded)
	if want := strings.Fields(repo.Git("rev-list", "--date-order", "HEAD")); !slices.EqualFunc(h.Commits, want, func(c git.Commit, hash string) bool { return c.Hash == hash }) || !h.Done || !h.HasGraph() {
		t.Fatalf("读了 %d 个，该有 %d 个，读完 %v", len(h.Commits), len(want), h.Done)
	}
	want := commitKey(r, git.LogPage+20)
	h.Sel = want

	repo.Write("a.txt", "3\n")
	repo.Commit("新的")
	a.Hist().LoadHistory(r, true) // 仓库变了的刷新（watch.go）
	wait("重读", loaded)
	if len(h.Commits) != git.LogPage+53 || !h.Done {
		t.Fatalf("重读后 %d 个，读完 %v", len(h.Commits), h.Done)
	}
	if h.Sel != want || !slices.Contains(HistRows(r), want) {
		t.Fatalf("选中的没跟上：%v", h.Sel)
	}

	a.Ws.Hist.Query = "m"
	a.Hist().LoadHistory(r, true)
	wait("换了筛选", loaded)
	if len(h.Commits) != git.LogPage || h.Done {
		t.Errorf("换了筛选读了 %d 个，读完 %v", len(h.Commits), h.Done)
	}
}

// 没推送的提交不止 git.MaxUnpushed 个：仓库的 Extra 只列最新的那些，读到的更老的一页也要认得出没推送
// （以前当成推送过：没有"未推送"标记，"在网页上打开"能点、打开是 404）。
func TestHistoryUnpushedPastCap(t *testing.T) {
	repo := testutil.NewRepo(t, "unpushed")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.Git("update-ref", "refs/remotes/origin/main", "HEAD") // 推送过的只有 base
	base := repo.Git("rev-parse", "HEAD")
	repo.ManyCommits(git.MaxUnpushed + 50)
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读好仓库", func() bool { return idle(r)() && r.Extra.Head != "" })
	if !r.Extra.UnpushedCut || len(r.Extra.Unpushed) != git.MaxUnpushed {
		t.Fatalf("Extra 应只列 %d 个、标着不止：%d 个，cut=%v", git.MaxUnpushed, len(r.Extra.Unpushed), r.Extra.UnpushedCut)
	}
	h := HistOf(r)
	loaded := func() bool { return h.Loaded && !h.Loading }
	a.Hist().LoadHistory(r, true)
	wait("第一页", loaded)
	a.Hist().LoadHistory(r, false)
	wait("第二页", loaded)
	if len(h.Commits) != git.MaxUnpushed+51 || !h.Done {
		t.Fatalf("读了 %d 个，读完 %v", len(h.Commits), h.Done)
	}
	for i, c := range h.Commits {
		if c.Hash == base {
			if !a.Hist().Pushed(r, c.Hash) || a.Hist().Unpushed(r, c.Hash) {
				t.Errorf("base 推送过，却当成没推送")
			}
			continue
		}
		if !a.Hist().Unpushed(r, c.Hash) || a.Hist().Pushed(r, c.Hash) {
			t.Fatalf("第 %d 个（%s）没推送，却当成推送过", i, c.Subject)
		}
	}

	// 重读（仓库变了）照样核对到读过的几页
	repo.Write("a.txt", "2\n")
	repo.Commit("新的")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读好仓库", func() bool { return idle(r)() })
	a.Hist().LoadHistory(r, true)
	wait("重读", loaded)
	last := h.Commits[len(h.Commits)-2] // 最后一个是 base
	if !a.Hist().Unpushed(r, last.Hash) {
		t.Errorf("重读后最老的没推送的（%s）当成推送过", last.Subject)
	}
}

// 刷新时引用没动（暂存、改文件）就留着读好的历史，不再跑 git log；提交、⌘R、换了范围照样重读。
func TestHistoryReloadOnlyWhenRefsMove(t *testing.T) {
	repo := testutil.NewRepo(t, "same")
	repo.Write("a.txt", "1\n")
	repo.Commit("base")
	repo.ManyCommits(git.LogPage + 50)
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	h := HistOf(r)
	loaded := func() bool { return h.Loaded && !h.Loading && idle(r)() }
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读好仓库", idle(r))
	a.Hist().LoadHistory(r, true)
	wait("第一页", loaded)
	a.Hist().LoadHistory(r, false)
	wait("第二页", loaded)
	pages := git.LogPage + 51
	want := commitKey(r, git.LogPage+20)
	h.Sel = want

	// 重读了没有：看 Commits 是不是换了一份
	refresh := func(what, why string, reread bool) {
		t.Helper()
		old := &h.Commits[0]
		a.Repos().RefreshRepo(r, why)
		wait(what, loaded)
		if got := old != &h.Commits[0]; got != reread {
			t.Errorf("%s：重读了 = %v，要 %v", what, got, reread)
		}
		if len(h.Commits) != pages || !h.Done || h.Err != nil {
			t.Fatalf("%s：%d 个，读完 %v，%v", what, len(h.Commits), h.Done, h.Err)
		}
		if h.Sel != want || !slices.Contains(HistRows(r), want) {
			t.Fatalf("%s：选中的没跟上：%v", what, h.Sel)
		}
	}
	repo.Write("a.txt", "2\n")
	repo.Git("add", "a.txt")
	refresh("暂存", WhyWatchGit, false)
	if r.Status.Count != 1 {
		t.Errorf("状态照样要重读：%d 处改动", r.Status.Count)
	}
	refresh("⌘R", WhyManual, true)
	repo.Git("commit", "-q", "-m", "新的")
	pages++
	refresh("提交", WhyWatchGit, true)
	if h.Commits[0].Subject != "新的" {
		t.Errorf("没读到新提交：%s", h.Commits[0].Subject)
	}
	refresh("没有变化", WhyOp, false)
	repo.Git("tag", "v1")
	refresh("打标签", WhyWatchGit, true)

	// 第一次有远程分支：跟着重读时 Extra 还是旧的，没列没推送的；引用没再动，下次刷新也要补上
	repo.Git("update-ref", "refs/remotes/origin/main", "HEAD~"+strconv.Itoa(pages-1))
	a.Repos().RefreshRepo(r, WhyWatchGit)
	wait("有了远程分支", loaded)
	a.Repos().RefreshRepo(r, WhyWatchGit)
	wait("再刷新", loaded)
	if !r.Extra.HasRemote || len(h.Commits) > git.MaxUnpushed && h.unpushed == nil {
		t.Errorf("没补上没推送的：远端 %v，%d 个", r.Extra.HasRemote, len(h.unpushed))
	}
}

// 选着展开的提交里的一个文件，筛选把那个提交筛掉、再清掉筛选：提交回来时是收起的，没有行选着，
// "交互式变基…" 也就没有对着的提交。
func TestHistFileSelGoesWithCommit(t *testing.T) {
	repo := testutil.NewRepo(t, "h")
	for _, n := range []string{"alpha", "beta", "gamma"} {
		repo.Write(n+".go", "1\n")
		repo.Commit(n)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	h := HistOf(r)
	load := func(query string) {
		a.Ws.Hist.Query = query
		a.Hist().LoadHistory(r, true)
		wait("历史 "+query, func() bool { return !h.Loading && h.Loaded })
	}
	load("")
	c := h.Commits[1]
	a.Hist().ExpandCommit(r, c.Hash)
	wait("提交的文件", func() bool { _, ok := a.Hist().CommitFiles(r, c.Hash); return ok })
	i := slices.IndexFunc(HistRows(r), func(k HistKey) bool { return k.Kind == HistFile })
	if i < 0 {
		t.Fatal("没有文件行")
	}
	a.Hist().Pick(ListHistory, r, HistRows(r)[i])
	if _, got, ok := a.Hist().RebaseCommit(); !ok || got.Hash != c.Hash {
		t.Fatalf("选着 %s 的文件，变基对着 %q", c.Subject, got.Subject)
	}
	load("gamma")
	load("")
	if _, got, ok := a.Hist().RebaseCommit(); ok || slices.Contains(HistRows(r), a.Hist().Picked(ListHistory, r)) {
		t.Errorf("没有行选着，变基还对着 %q（%v）", got.Subject, ok)
	}
}
