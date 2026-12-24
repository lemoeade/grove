package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// subTree 在 SubmoduleRepo 旁边建一个工作树，初始化里面的 vendor/lib。
func subTree(t *testing.T, args ...string) (m, lib, in, sub *testutil.Repo, w Worktree) {
	t.Helper()
	m, lib = testutil.SubmoduleRepo(t, "main")
	dir := filepath.Join(filepath.Dir(m.Root), "main-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	in = m.In(dir)
	in.Git(slices.Concat([]string{"-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init"}, args, []string{"--", "vendor/lib"})...)
	return m, lib, in, m.In(filepath.Join(dir, "vendor", "lib")), Worktree{Path: dir, Branch: "feat"}
}

// 子模块里只在这个工作树里的东西都数得到：改动（子模块自己把它们藏起来也是）、没推送的提交（记进了外面的提交，外面的
// git status 是干净的）、贮藏；每多一样，Mark 就变。在远程上的、主仓库那份里有的不算。
func TestWorktreeSubLoss(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _, in, sub, w := subTree(t)
	var marks []string
	read := func(what string, dirty int, want ...SubLoss) {
		t.Helper()
		l, err, looseErr := ReadWorktreeLoss(ctx, m.Root, w)
		if err != nil || looseErr != nil || !l.Force || l.Dirty != dirty || !slices.Equal(l.Subs, want) {
			t.Fatalf("%s：%+v（%v，%v），要 %d 处改动、%+v", what, l, err, looseErr, dirty, want)
		}
		if mark, err := WorktreeMark(ctx, w); err != nil || mark != l.Mark {
			t.Errorf("%s：没动过，样子却变了（%v）", what, err)
		}
		if slices.Contains(marks, l.Mark) {
			t.Errorf("%s：变了，样子没变", what)
		}
		marks = append(marks, l.Mark)
	}
	const lib = "vendor/lib"
	read("刚初始化", 0)

	m.Git("config", "submodule."+lib+".ignore", "all")
	sub.Git("config", "status.showUntrackedFiles", "no")
	sub.Write("new/1.txt", "1\n")
	sub.Write("new/2.txt", "2\n")
	if out := in.Git("status", "--porcelain"); out != "" {
		t.Fatalf("要的是外面看不出来：%s", out)
	}
	read("没提交的", 0, SubLoss{Path: lib, Dirty: 1})

	sub.Git("switch", "-q", "-c", "topic")
	sub.Commit("没推送")
	in.Git("add", "--force", lib)
	in.Git("commit", "-q", "-m", "记下新的提交")
	if out := in.Git("status", "--porcelain", "--ignore-submodules=none"); out != "" {
		t.Fatalf("要的是外面干净：%s", out)
	}
	read("没推送的", 0, SubLoss{Path: lib, Commits: 1})

	sub.Write("a.txt", "改\n")
	sub.Git("stash", "-q")
	sub.Write("a.txt", "又改\n")
	sub.Git("stash", "-q")
	read("贮藏", 0, SubLoss{Path: lib, Commits: 1, Stashes: 2})

	// 目录清空了（deinit），仓库还在；主仓库的那份里也有的提交不算
	in.Git("submodule", "deinit", "-q", "--", lib)
	left := func(what string, want SubLoss) {
		t.Helper()
		l, err, _ := ReadWorktreeLoss(ctx, m.Root, w)
		if err != nil || !l.Force || !slices.Equal(l.Subs, []SubLoss{want}) {
			t.Errorf("%s：%+v（%v），要 %+v", what, l, err, want)
		}
	}
	left("deinit 了", SubLoss{Path: lib, Commits: 1, Stashes: 2})
	twin := m.In(filepath.Join(m.Root, "vendor", "lib"))
	twin.Git("fetch", "-q", filepath.Join(m.Root, ".git", "worktrees", "main-feat", "modules", "vendor", "lib"), "topic:kept")
	left("主仓库那份里也有", SubLoss{Path: lib, Stashes: 2})
}

// 没有东西会丢的不误报：没初始化的不要 --force；浅克隆检出的提交不在远程分支上，可是刚从远程取回来的。从自己取的不算取回来的。
func TestWorktreeSubKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, lib := testutil.SubmoduleRepo(t, "main")
	dir := filepath.Join(filepath.Dir(m.Root), "main-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	w := Worktree{Path: dir, Branch: "feat"}
	read := func(what string, force bool, want ...SubLoss) {
		t.Helper()
		l, err, _ := ReadWorktreeLoss(ctx, m.Root, w)
		if err != nil || l.Force != force || l.Dirty != 0 || !slices.Equal(l.Subs, want) {
			t.Fatalf("%s：%+v（%v），要 %+v、强制 %v", what, l, err, want, force)
		}
	}
	read("没初始化", false)
	m.In(dir).Write("vendor/lib/.DS_Store", "")
	read("没初始化，访达放了 .DS_Store", false)
	m.In(dir).Write("vendor/lib/keep.txt", "放错地方的\n") // git status 不说，git worktree remove 直接删
	read("没初始化，里面有文件", false, SubLoss{Path: "vendor/lib", Dirty: 1})
	os.Remove(filepath.Join(dir, "vendor", "lib", "keep.txt"))
	os.Remove(filepath.Join(dir, "vendor", "lib", ".DS_Store"))

	lib.Write("c.txt", "c\n")
	lib.Commit("记录的不再是最新的")
	os.RemoveAll(filepath.Join(m.Root, ".git", "modules")) // 主仓库里没有那一份可以对
	m.Git("config", "submodule.vendor/lib.url", "file://"+lib.Root)
	in := m.In(dir)
	in.Git("-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init", "--depth", "1", "--", "vendor/lib")
	sub := m.In(filepath.Join(dir, "vendor", "lib"))
	if n := sub.Git("rev-list", "--count", "HEAD", "--not", "--remotes"); n == "0" {
		t.Fatal("要的是检出的提交不在远程分支上")
	}
	read("浅克隆", true)
	sub.Write("c.txt", "只在这里\n")
	sub.Commit("只在这里")
	for _, from := range []string{"HEAD", "mine"} {
		sub.Git("fetch", "-q", ".", from+":refs/heads/mine")
		l, err, _ := ReadWorktreeLoss(ctx, m.Root, w)
		if err != nil || len(l.Subs) != 1 || l.Subs[0].Commits == 0 {
			t.Errorf("从自己取的 %s 当成了远程上有的：%+v（%v）", from, l.Subs, err)
		}
	}
}

// 仓库就在子模块目录里的（老式的，或者 git add 进来的另一个仓库）、嵌套的子模块也看得到；.git 坏了的说读不了、照样要强制，
// 不会往上找到外面的仓库去。
func TestWorktreeSubEmbedded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, lib, in, sub, w := subTree(t)
	sub.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", lib.Root, "deep")
	sub.Commit("套一层")
	sub.Git("push", "-q", "origin", "HEAD:refs/heads/nested")
	sub.Git("fetch", "-q")
	deep := m.In(filepath.Join(sub.Root, "deep"))
	deep.Write("d.txt", "d\n")
	deep.Commit("最里面的")
	in.Git("clone", "-q", lib.Root, "emb")
	emb := m.In(filepath.Join(in.Root, "emb"))
	emb.Write("e.txt", "e\n")
	emb.Commit("只在这里")
	in.Git("-c", "advice.addEmbeddedRepo=false", "add", "-A")
	in.Git("commit", "-q", "-m", "都记下")
	l, err, _ := ReadWorktreeLoss(ctx, m.Root, w)
	want := []SubLoss{{Path: "emb", Commits: 1}, {Path: "vendor/lib", Dirty: 1}, {Path: "vendor/lib/deep", Commits: 1}}
	if err != nil || !l.Force || l.Dirty != 0 || !slices.Equal(l.Subs, want) {
		t.Fatalf("%+v（%v），要 %+v", l, err, want)
	}

	if err := os.Remove(filepath.Join(emb.Root, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if l, err, _ := ReadWorktreeLoss(ctx, m.Root, w); err == nil || !strings.Contains(err.Error(), "emb") || !l.Force || l.Mark != "" {
		t.Errorf(".git 坏了：%+v（%v）", l, err)
	}
}
