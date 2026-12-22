package git

import (
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 没取下目录树的克隆不算每个提交改了哪些路径：那要为每个提交去远程取目录树。
func TestOptimizePartialClone(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "opt")
	r.Write("a.txt", "a\n")
	r.Commit("c1")
	for _, tc := range []struct {
		filter string
		want   bool
	}{{"", true}, {"blob:none", true}, {"tree:0", false}} {
		if tc.filter != "" {
			r.Git("config", "remote.origin.partialclonefilter", tc.filter)
		}
		graph, cache, err := Optimize(t.Context(), r.Root)
		if err != nil || slices.Contains(graph, "--changed-paths") != tc.want || cache == nil {
			t.Errorf("%q：%q、%q，错误 %v", tc.filter, graph, cache, err)
		}
	}
}
