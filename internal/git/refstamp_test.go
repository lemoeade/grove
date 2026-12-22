package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 引用的指纹：历史会变的操作它都变，暂存、改文件、git status 它不变。
func TestRefStamp(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "stamp")
	r.Write("a.txt", "1\n")
	r.Commit("一")
	r.Write("a.txt", "2\n")
	r.Commit("二")
	wt := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", "-b", "side", wt)

	for _, c := range []struct {
		name string
		at   *testutil.Repo
	}{{"普通仓库", r}, {"链接的工作树", r.In(wt)}} {
		stamp := func() string {
			t.Helper()
			s := RefStamp(context.Background(), c.at.Root)
			if s == "" {
				t.Fatalf("%s：没有指纹", c.name)
			}
			return s
		}
		last := stamp()
		for _, op := range []struct {
			name  string
			moved bool
			run   func()
		}{
			{"改文件", false, func() { c.at.Write("a.txt", "3\n") }},
			{"暂存", false, func() { c.at.Git("add", "a.txt") }},
			{"status", false, func() { c.at.Git("status") }},
			{"提交", true, func() { c.at.Git("commit", "-q", "-m", "三") }},
			{"新分支", true, func() { c.at.Git("branch", "x/y") }},
			{"标签", true, func() { c.at.Git("tag", "v1") }},
			{"远程分支", true, func() { c.at.Git("update-ref", "refs/remotes/origin/main", "HEAD") }},
			{"打包", true, func() { c.at.Git("pack-refs", "--all") }},
			{"删打过包的标签", true, func() { c.at.Git("tag", "-d", "v1") }},
			{"删分支", true, func() { c.at.Git("branch", "-D", "x/y") }},
			{"改远端", true, func() { c.at.Git("remote", "add", "up", "/nowhere"); c.at.Git("remote", "remove", "up") }},
			{"分离 HEAD", true, func() { c.at.Git("checkout", "-q", "--detach", "HEAD~1") }},
			{"分离时往前走", true, func() { c.at.Git("reset", "-q", "--hard", "HEAD~1") }},
		} {
			op.run()
			s := stamp()
			if (s != last) != op.moved {
				t.Errorf("%s：%s 之后变了 = %v，要 %v", c.name, op.name, s != last, op.moved)
			}
			last = s
		}
		c.at.Git("update-ref", "-d", "refs/remotes/origin/main")
	}

	if s := RefStamp(context.Background(), t.TempDir()); s != "" {
		t.Errorf("不是仓库：%q", s)
	}
	head := r.Git("rev-parse", "HEAD")
	dir := filepath.Join(r.Root, ".git", "refs", "heads", "many")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range maxStampRefs + 1 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), []byte(head+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if s := RefStamp(context.Background(), r.Root); s != "" {
		t.Error("松散引用太多时应该不给指纹")
	}
}
