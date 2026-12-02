package app

import (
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
	set := h.reach.set
	inHead(r, "c2")
	if len(set) == 0 || !sameSet(set, h.reach.set) {
		t.Error("HEAD 和历史都没变，不该重算")
	}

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

// sameSet 是 x 和 y 是同一个 map（不是内容一样的两个）。
func sameSet(x, y map[string]bool) bool {
	x["\x00probe"] = true
	defer delete(x, "\x00probe")
	return y["\x00probe"]
}

// 仓库变了（暂存、提交、抓取……）重读历史：读过几页就重读几页，"再读"读出来的还在，选在后面几页的提交还选着；
// 换了筛选只读第一页。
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
	a.Hist().LoadHistory(r, false)
	wait("第二页", loaded)
	if len(h.Commits) != git.LogPage+51 || !h.Done {
		t.Fatalf("读了 %d 个，读完 %v", len(h.Commits), h.Done)
	}
	setHistSel(r, git.LogPage+20, -1)
	want := h.Commits[git.LogPage+20].Hash

	repo.Write("a.txt", "2\n")
	repo.Commit("新的")
	a.Hist().LoadHistory(r, true) // 仓库变了的刷新（watch.go）
	wait("重读", loaded)
	if len(h.Commits) != git.LogPage+52 || !h.Done {
		t.Fatalf("重读后 %d 个，读完 %v", len(h.Commits), h.Done)
	}
	if ci, _ := histKey(r); ci < 0 || h.Commits[ci].Hash != want {
		t.Fatalf("选中的没跟上：%d", ci)
	}

	a.Ws.Hist.Query = "m"
	a.Hist().LoadHistory(r, true)
	wait("换了筛选", loaded)
	if len(h.Commits) != git.LogPage || h.Done {
		t.Errorf("换了筛选读了 %d 个，读完 %v", len(h.Commits), h.Done)
	}
}
