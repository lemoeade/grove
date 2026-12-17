package git

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// serialRefresh 一样一样地问 git，凑出 ReadRefresh 该读到的：不看状态和引用里带着的，也不跳过什么。
func serialRefresh(t *testing.T, root string) RefreshResult {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var res RefreshResult
	var err error
	res.Status, err = ReadStatus(ctx, root)
	must(err)
	refs, err := ReadRefs(ctx, root)
	must(err)
	res.Branches = refs.Branches
	res.Tags, err = ReadTags(ctx, root)
	must(err)
	x := &res.Extra
	dirs := strings.Split(testutil.GitOut(t, root, "rev-parse", "--absolute-git-dir", "--path-format=absolute", "--git-common-dir"), "\n")
	x.GitDir, x.CommonDir = dirs[0], dirs[1]
	x.Linked = !SamePath(x.GitDir, x.CommonDir)
	if x.Ongoing = ReadOngoing(x.GitDir); x.Ongoing != NoOp {
		x.Progress = ReadProgress(ctx, root, x.GitDir, x.Ongoing)
	}
	x.Head, x.HeadRoot = ReadHead(ctx, root)
	x.HasRemote = testutil.GitOut(t, root, "for-each-ref", "refs/remotes") != ""
	if x.Head != "" && x.HasRemote {
		x.Unpushed, x.UnpushedCut, err = UnpushedN(ctx, root, MaxUnpushed)
		must(err)
	}
	x.Stashes = readStashes(ctx, root)
	x.Remotes = ReadRemotes(ctx, root)
	x.Web = WebFromRemotes(x.Remotes)
	x.Subs, _ = ReadSubmodules(ctx, root)
	return res
}

// assertRefreshMatches 把 ReadRefresh 读到的和 serialRefresh 逐项核对。
func assertRefreshMatches(t *testing.T, root string) RefreshResult {
	t.Helper()
	ctx := context.Background()

	var statusSeen bool
	var statusFromCB Status
	got, err := ReadRefresh(ctx, root, true, func(st Status) {
		statusSeen = true
		statusFromCB = st
	})
	if err != nil {
		t.Fatalf("ReadRefresh(%s) 失败: %v", root, err)
	}
	if !statusSeen {
		t.Fatalf("ReadRefresh(%s) 未回调 onStatus", root)
	}
	if statusFromCB.Branch != got.Status.Branch || statusFromCB.HeadOID != got.Status.HeadOID || statusFromCB.Count != got.Status.Count {
		t.Fatalf("onStatus 回调状态与返回值不符: cb=%+v got=%+v", statusFromCB, got.Status)
	}

	want := serialRefresh(t, root)
	wantSt, wantBs, wantTags, wantX := want.Status, want.Branches, want.Tags, want.Extra

	// Status 逐字段核对
	if got.Status.Branch != wantSt.Branch ||
		got.Status.HeadOID != wantSt.HeadOID ||
		got.Status.Ahead != wantSt.Ahead ||
		got.Status.Behind != wantSt.Behind ||
		got.Status.HasAB != wantSt.HasAB ||
		got.Status.Count != wantSt.Count ||
		got.Status.Conflicts != wantSt.Conflicts ||
		got.Status.Staged != wantSt.Staged ||
		got.Status.Unstaged != wantSt.Unstaged ||
		got.Status.Untracked != wantSt.Untracked ||
		!slices.Equal(got.Status.Changes, wantSt.Changes) {
		t.Errorf("Status 不一致:\n got=%+v\nwant=%+v", got.Status, wantSt)
	}

	// Branches & Tags 逐字段核对
	if !slices.Equal(got.Branches, wantBs) {
		t.Errorf("Branches 不一致:\n got=%+v\nwant=%+v", got.Branches, wantBs)
	}
	if !slices.Equal(got.Tags, wantTags) {
		t.Errorf("Tags 不一致:\n got=%+v\nwant=%+v", got.Tags, wantTags)
	}

	// Extra 逐字段核对
	gx, wx := got.Extra, wantX
	if gx.Ongoing != wx.Ongoing || gx.Progress != wx.Progress {
		t.Errorf("Ongoing/Progress 不一致: got=(%v,%+v) want=(%v,%+v)", gx.Ongoing, gx.Progress, wx.Ongoing, wx.Progress)
	}
	if gx.Head != wx.Head || gx.HeadRoot != wx.HeadRoot {
		t.Errorf("Head/HeadRoot 不一致: got=(%q,%v) want=(%q,%v)", gx.Head, gx.HeadRoot, wx.Head, wx.HeadRoot)
	}
	if gx.HasRemote != wx.HasRemote {
		t.Errorf("HasRemote 不一致: got=%v want=%v", gx.HasRemote, wx.HasRemote)
	}
	if gx.UnpushedCut != wx.UnpushedCut || !maps.Equal(gx.Unpushed, wx.Unpushed) {
		t.Errorf("Unpushed 不一致: got=(%v,cut=%v) want=(%v,cut=%v)", gx.Unpushed, gx.UnpushedCut, wx.Unpushed, wx.UnpushedCut)
	}
	if !slices.Equal(gx.Stashes, wx.Stashes) {
		t.Errorf("Stashes 不一致:\n got=%+v\nwant=%+v", gx.Stashes, wx.Stashes)
	}
	if !slices.Equal(gx.Remotes, wx.Remotes) || gx.Web != wx.Web {
		t.Errorf("Remotes/Web 不一致: got=(%+v,%+v) want=(%+v,%+v)", gx.Remotes, gx.Web, wx.Remotes, wx.Web)
	}
	if !SamePath(gx.GitDir, wx.GitDir) || !SamePath(gx.CommonDir, wx.CommonDir) || gx.Linked != wx.Linked {
		t.Errorf("GitDir/CommonDir/Linked 不一致: got=(%q,%q,%v) want=(%q,%q,%v)", gx.GitDir, gx.CommonDir, gx.Linked, wx.GitDir, wx.CommonDir, wx.Linked)
	}
	if !slices.Equal(gx.Subs, wx.Subs) {
		t.Errorf("Subs 不一致: got=%+v want=%+v", gx.Subs, wx.Subs)
	}
	return got
}

func setupBareOrigin(t *testing.T, r *testutil.Repo) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	r.Git("init", "--bare", "-b", "main", "-q", bare)
	r.Git("remote", "add", "origin", bare)
	r.Git("push", "-q", "-u", "origin", "main")
	return bare
}

// 各种样子的仓库里，ReadRefresh 读到的和一样一样问 git 的一致。
func TestReadRefresh(t *testing.T) {
	t.Run("unborn_initial", func(t *testing.T) {
		r := testutil.NewRepo(t, "unborn")
		got := assertRefreshMatches(t, r.Root)
		if got.Extra.Head != "" || got.Extra.HeadRoot || got.Status.HeadOID != "(initial)" {
			t.Fatalf("空仓库 Head 应为空: extra=%+v st=%+v", got.Extra, got.Status)
		}
	})

	t.Run("no_remote_root_and_second", func(t *testing.T) {
		r := testutil.NewRepo(t, "noremote")
		r.Write("a.txt", "1\n")
		r.Commit("root")
		r.Git("tag", "v0.1")
		got := assertRefreshMatches(t, r.Root)
		if !got.Extra.HeadRoot || got.Extra.HasRemote || len(got.Tags) != 1 {
			t.Fatalf("根提交无远程状态异常: extra=%+v tags=%+v", got.Extra, got.Tags)
		}

		r.Write("a.txt", "2\n")
		r.Commit("second")
		r.Git("tag", "-a", "v0.2", "-m", "annotated")
		got2 := assertRefreshMatches(t, r.Root)
		if got2.Extra.HeadRoot || len(got2.Tags) != 2 {
			t.Fatalf("非根提交状态异常: extra=%+v tags=%+v", got2.Extra, got2.Tags)
		}
	})

	t.Run("synced_and_ahead_and_behind_and_local_upstream", func(t *testing.T) {
		r := testutil.NewRepo(t, "synced")
		r.Write("a.txt", "1\n")
		r.Commit("init")
		bare := setupBareOrigin(t, r)

		// 1. 与远程上游完全同步（不跑 UnpushedN）
		got := assertRefreshMatches(t, r.Root)
		if !got.Extra.HasRemote || !got.Status.HasAB || got.Status.Ahead != 0 || len(got.Extra.Unpushed) != 0 {
			t.Fatalf("同步态异常: st=%+v extra=%+v", got.Status, got.Extra)
		}

		// 2. 领先 2 个提交
		r.Write("a.txt", "2\n")
		r.Commit("ahead1")
		r.Write("a.txt", "3\n")
		r.Commit("ahead2")
		gotAhead := assertRefreshMatches(t, r.Root)
		if gotAhead.Status.Ahead != 2 || len(gotAhead.Extra.Unpushed) != 2 {
			t.Fatalf("领先态异常: st=%+v unpushed=%v", gotAhead.Status, gotAhead.Extra.Unpushed)
		}
		// 根目录里有个叫 HEAD 的文件（不分大小写的盘上 head 也算）：HEAD 还是当版本，不然没推送的全成了推送过的
		r.Write("HEAD", "")
		if x, err := ReadRefresh(context.Background(), r.Root, true, nil); err != nil || len(x.Extra.Unpushed) != 2 {
			t.Errorf("有文件叫 HEAD 时 Unpushed 应为 2: %v %v", x.Extra.Unpushed, err)
		}
		os.Remove(filepath.Join(r.Root, "HEAD"))

		// 3. 本地分支跟踪本地分支（非 refs/remotes/* 上游）：Ahead==0 也不得跳过 UnpushedN！
		r.Git("switch", "-q", "-c", "local-track", "--track", "main")
		gotLocalUp := assertRefreshMatches(t, r.Root)
		if len(gotLocalUp.Extra.Unpushed) != 2 {
			t.Fatalf("跟踪本地未推送分支时 Unpushed 应为 2: %v", gotLocalUp.Extra.Unpushed)
		}
		r.Git("switch", "-q", "main")
		r.Git("push", "-q")

		// 4. 落后于远程（Ahead==0, Behind==1）
		other := r.In(filepath.Join(t.TempDir(), "other"))
		r.Git("clone", "-q", bare, other.Root)
		other.Git("config", "user.name", "测试")
		other.Git("config", "user.email", "t@example.com")
		other.Write("b.txt", "from other\n")
		other.Git("add", "b.txt")
		other.Git("commit", "-q", "-m", "remote commit")
		other.Git("push", "-q")
		r.Git("fetch", "-q")
		gotBehind := assertRefreshMatches(t, r.Root)
		if gotBehind.Status.Ahead != 0 || gotBehind.Status.Behind != 1 || len(gotBehind.Extra.Unpushed) != 0 {
			t.Fatalf("落后态异常: st=%+v unpushed=%v", gotBehind.Status, gotBehind.Extra.Unpushed)
		}
	})

	t.Run("stashes_and_drop", func(t *testing.T) {
		r := testutil.NewRepo(t, "stash")
		r.Write("a.txt", "1\n")
		r.Commit("init")
		r.Write("a.txt", "wip\n")
		r.Git("stash", "push", "-q", "-m", "my stash")
		got := assertRefreshMatches(t, r.Root)
		if len(got.Extra.Stashes) != 1 {
			t.Fatalf("应读到 1 条贮藏: %+v", got.Extra.Stashes)
		}
		r.Git("stash", "drop", "-q")
		got2 := assertRefreshMatches(t, r.Root)
		if len(got2.Extra.Stashes) != 0 {
			t.Fatalf("丢弃后应无贮藏: %+v", got2.Extra.Stashes)
		}
	})

	t.Run("detached_head_root_and_nonroot", func(t *testing.T) {
		r := testutil.NewRepo(t, "detached")
		r.Write("a.txt", "1\n")
		r.Commit("root")
		r.Git("switch", "-q", "--detach", "HEAD")
		gotRoot := assertRefreshMatches(t, r.Root)
		if !gotRoot.Extra.HeadRoot || gotRoot.Extra.Head == "" {
			t.Fatalf("分离 HEAD 在根提交时 HeadRoot 应为真: %+v", gotRoot.Extra)
		}

		r.Git("switch", "-q", "main")
		r.Write("a.txt", "2\n")
		r.Commit("second")
		setupBareOrigin(t, r)
		r.Write("a.txt", "3\n")
		r.Commit("unpushed")
		r.Git("switch", "-q", "--detach", "HEAD")
		gotNonRoot := assertRefreshMatches(t, r.Root)
		if gotNonRoot.Extra.HeadRoot || len(gotNonRoot.Extra.Unpushed) != 1 {
			t.Fatalf("分离 HEAD 在未推送提交时状态异常: %+v", gotNonRoot.Extra)
		}
	})

	t.Run("linked_worktree", func(t *testing.T) {
		r := testutil.NewRepo(t, "wtmain")
		r.Write("a.txt", "1\n")
		r.Commit("init")
		wtDir := filepath.Join(filepath.Dir(r.Root), "wt-linked")
		r.Git("worktree", "add", "-q", "-b", "wt/feat", wtDir)

		gotMain := assertRefreshMatches(t, r.Root)
		if gotMain.Extra.Linked || len(gotMain.Worktrees) != 2 || len(gotMain.CommitTimes) == 0 {
			t.Fatalf("主仓库 worktrees 异常: linked=%v wts=%+v times=%v", gotMain.Extra.Linked, gotMain.Worktrees, gotMain.CommitTimes)
		}

		gotWt := assertRefreshMatches(t, wtDir)
		if !gotWt.Extra.Linked || len(gotWt.Worktrees) != 2 || gotWt.Status.Branch != "wt/feat" {
			t.Fatalf("链接工作树异常: linked=%v branch=%q wts=%+v", gotWt.Extra.Linked, gotWt.Status.Branch, gotWt.Worktrees)
		}
	})

	t.Run("ongoing_merge_conflict", func(t *testing.T) {
		r := testutil.NewRepo(t, "merge")
		r.Write("f.txt", "base\n")
		r.Commit("base")
		r.Git("switch", "-q", "-c", "side")
		r.Write("f.txt", "side\n")
		r.Commit("side")
		r.Git("switch", "-q", "main")
		r.Write("f.txt", "main\n")
		r.Commit("main")
		r.GitFails("merge", "side")
		got := assertRefreshMatches(t, r.Root)
		if got.Extra.Ongoing != Merging || got.Extra.Progress.Head == "" {
			t.Fatalf("进行中的合并未识别: %+v", got.Extra)
		}
	})

	t.Run("wantExtra_false_and_plain_dir", func(t *testing.T) {
		r := testutil.NewRepo(t, "fast")
		r.Write("a.txt", "1\n")
		r.Commit("init")
		r.Write("a.txt", "2\n")
		got, err := ReadRefresh(context.Background(), r.Root, false, nil)
		if err != nil || got.Status.Unstaged != 1 || got.Extra.Head != "" || len(got.Branches) != 0 {
			t.Fatalf("wantExtra=false 结果异常: %+v err=%v", got, err)
		}

		plain := t.TempDir()
		if _, err := ReadRefresh(context.Background(), plain, true, nil); err == nil {
			t.Fatalf("非 git 目录 ReadRefresh 应返回错误")
		}
	})
}

// TestReadWorktreeInfo 核对并发 ReadWorktreeInfo 与串行 WorktreeDirty + AheadBehind 一致。
func TestReadWorktreeInfo(t *testing.T) {
	r := testutil.NewRepo(t, "wtinfo")
	r.Write("a.txt", "1\n")
	r.Commit("init")
	wtDir := filepath.Join(filepath.Dir(r.Root), "wt-info-feat")
	r.Git("worktree", "add", "-q", "-b", "feat", wtDir)
	r.In(wtDir).Write("b.txt", "2\n")
	r.In(wtDir).Commit("feat1")
	r.In(wtDir).Write("dirty.txt", "d\n")
	r.Write("m.txt", "m\n")
	r.Commit("main1")

	ctx := context.Background()
	wts, err := Worktrees(ctx, r.Root)
	if err != nil || len(wts) != 2 {
		t.Fatalf("Worktrees: %v %+v", err, wts)
	}
	base := wts[0].Head
	wt := wts[1]

	dirty, ahead, behind, err := ReadWorktreeInfo(ctx, r.Root, base, wt, true)
	if err != nil {
		t.Fatal(err)
	}
	wantDirty, err := WorktreeDirty(ctx, wt.Path)
	if err != nil {
		t.Fatal(err)
	}
	wantAhead, wantBehind, err := AheadBehind(ctx, r.Root, base, wt.Head)
	if err != nil {
		t.Fatal(err)
	}
	if dirty != wantDirty || ahead != wantAhead || behind != wantBehind || dirty != 1 || ahead != 1 || behind != 1 {
		t.Fatalf("ReadWorktreeInfo = (%d,%d,%d), want (%d,%d,%d)", dirty, ahead, behind, wantDirty, wantAhead, wantBehind)
	}

	// needAB=false 只查改动数
	dOnly, aOnly, bOnly, err := ReadWorktreeInfo(ctx, r.Root, base, wt, false)
	if err != nil || dOnly != 1 || aOnly != 0 || bOnly != 0 {
		t.Fatalf("needAB=false = (%d,%d,%d,%v)", dOnly, aOnly, bOnly, err)
	}
	// 无效路径（不在仓库）报错透传
	if _, _, _, err := ReadWorktreeInfo(ctx, r.Root, base, Worktree{Path: filepath.Join(t.TempDir(), "missing")}, true); err == nil {
		t.Fatalf("不存在的目录应返回错误")
	}
	// 可清理目录直接返回零值且无错
	if d, a, b, err := ReadWorktreeInfo(ctx, r.Root, base, Worktree{Path: os.DevNull, Prunable: true}, true); err != nil || d != 0 || a != 0 || b != 0 {
		t.Fatalf("Prunable 应返回零值: (%d,%d,%d,%v)", d, a, b, err)
	}
}
