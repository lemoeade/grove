package git

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 抓取之后剩下的那半条：平常直接合并或变基到上游，git pull 会另外照顾的原样交回给它；会盖掉没跟踪的文件时列出来。
func TestAfterFetch(t *testing.T) {
	t.Parallel()
	up := testutil.NewRepo(t, "up")
	up.Write("a.txt", "a\n")
	up.Write(".gitignore", "*.env\n")
	up.Commit("c1")
	up.Git("branch", "gone")
	ff, merge, rebase := []string{"pull", "--ff-only"}, []string{"pull", "--no-rebase"}, []string{"pull", "--rebase", "--autostash"}
	for _, tc := range []struct {
		name  string
		setup func(r *testutil.Repo)
		pull  []string
		want  string // 接着要跑的命令
		over  []string
	}{
		{"只快进", nil, ff, "merge --ff-only @{upstream}", nil},
		{"合并", nil, merge, "merge @{upstream}", nil},
		{"变基", nil, rebase, "rebase --autostash", nil},
		{"会盖掉忽略的文件", func(r *testutil.Repo) { r.Write("new.env", "真的\n"); r.Write("same.env", "例子\n") }, ff, "", []string{"new.env"}},
		{"pull.ff = only 是默认的另一种写法", func(r *testutil.Repo) { r.Git("config", "pull.ff", "only") }, ff, "merge --ff-only @{upstream}", nil},
		{"pull.ff = false", func(r *testutil.Repo) { r.Git("config", "pull.ff", "false") }, merge, "pull --no-rebase", nil},
		{"submodule.recurse", func(r *testutil.Repo) { r.Git("config", "submodule.recurse", "true") }, ff, "pull --ff-only", nil},
		{"要交回给 git pull 的也先看一眼", func(r *testutil.Repo) { r.Git("config", "submodule.recurse", "true"); r.Write("new.env", "真的\n") }, ff, "", []string{"new.env"}},
		{"上游没有对应的远程分支", func(r *testutil.Repo) {
			r.Git("config", "remote.origin.fetch", "+refs/heads/x*:refs/remotes/origin/x*")
		}, ff, "pull --ff-only", nil},
		{"上游在远程已经删了", func(r *testutil.Repo) { r.Git("switch", "-q", "gone") }, ff, "pull --ff-only", nil},
		{"还没有提交", func(r *testutil.Repo) { r.Git("update-ref", "-d", "HEAD") }, ff, "pull --ff-only", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			theirs := testutil.NewRepo(t, "theirs")
			theirs.Git("pull", "-q", up.Root, "main")
			theirs.Git("branch", "gone")
			dir := filepath.Join(t.TempDir(), "mine")
			theirs.Git("clone", "-q", theirs.Root, dir)
			mine := theirs.In(dir)
			theirs.Git("branch", "-q", "-D", "gone")
			theirs.Write("new.env", "例子\n")
			theirs.Write("same.env", "例子\n")
			theirs.Git("add", "-f", "new.env", "same.env")
			theirs.Commit("c2")
			if tc.setup != nil {
				tc.setup(mine)
			}
			mine.Git("fetch", "-q")
			args, over, err := AfterFetch(t.Context(), dir, tc.pull)
			if err != nil || strings.Join(args, " ") != tc.want || !slices.Equal(over, tc.over) {
				t.Errorf("接着跑 %q，会盖掉 %q，错误 %v；要 %q、%q", args, over, err, tc.want, tc.over)
			}
			if b, err := os.ReadFile(filepath.Join(dir, "new.env")); err == nil && string(b) != "真的\n" {
				t.Errorf("new.env 被动过：%q", b)
			}
		})
	}
}
