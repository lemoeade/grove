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
