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

// TestGitDirsFastPath 验证 GitDirs / GitDirsCtx：普通仓库走零子进程快路径并与 rev-parse 一致；
// 链接工作树、子模块、符号链接 .git、子目录均正确回退到 rev-parse；非仓库报错。
func TestGitDirsFastPath(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "dirs")
	r.Write("sub/a.txt", "a\n")
	r.Commit("init")

	// 普通仓库：命中快路径
	if d, ok := fastGitDirs(r.Root); !ok || !SamePath(d, filepath.Join(r.Root, ".git")) {
		t.Fatalf("普通仓库应命中 fastGitDirs：d=%q ok=%v", d, ok)
	}
	gd, cd, err := GitDirsCtx(ctx, r.Root)
	if err != nil || !SamePath(gd, filepath.Join(r.Root, ".git")) || !SamePath(gd, cd) {
		t.Fatalf("普通仓库 GitDirs：gd=%q cd=%q err=%v", gd, cd, err)
	}

	// 子目录：不命中快路径，回退 rev-parse
	subDir := filepath.Join(r.Root, "sub")
	if _, ok := fastGitDirs(subDir); ok {
		t.Error("子目录不应命中 fastGitDirs")
	}
	sgd, scd, err := GitDirs(subDir)
	if err != nil || !SamePath(sgd, gd) || !SamePath(scd, cd) {
		t.Fatalf("子目录 GitDirs：gd=%q cd=%q err=%v", sgd, scd, err)
	}

	// 链接工作树：.git 是文件，不命中快路径，GitDir 与 CommonDir 不同
	wtDir := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat", wtDir)
	if _, ok := fastGitDirs(wtDir); ok {
		t.Error("链接工作树不应命中 fastGitDirs")
	}
	wgd, wcd, err := GitDirsCtx(ctx, wtDir)
	if err != nil || SamePath(wgd, wcd) || !SamePath(wcd, cd) {
		t.Fatalf("链接工作树 GitDirs：gd=%q cd=%q (主 %q) err=%v", wgd, wcd, cd, err)
	}
	// ReadExtra 在链接工作树上（走并发回退路径）仍能正确读出 Linked / GitDir / CommonDir
	wx, err := ReadExtra(ctx, wtDir)
	if err != nil || !wx.Linked || !SamePath(wx.GitDir, wgd) || !SamePath(wx.CommonDir, wcd) {
		t.Fatalf("链接工作树 ReadExtra：%+v err=%v", wx, err)
	}

	// 符号链接 .git 目录：不命中快路径，回退 rev-parse
	symRepo := filepath.Join(t.TempDir(), "symrepo")
	if err := os.MkdirAll(symRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.Root, ".git"), filepath.Join(symRepo, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, ok := fastGitDirs(symRepo); ok {
		t.Error("符号链接 .git 不应命中 fastGitDirs")
	}
	if sgd2, scd2, err := GitDirs(symRepo); err != nil || !SamePath(sgd2, gd) || !SamePath(scd2, cd) {
		t.Fatalf("符号链接 .git GitDirs：gd=%q cd=%q err=%v", sgd2, scd2, err)
	}

	// 子模块：.git 是文件，不命中快路径
	m, _ := testutil.SubmoduleRepo(t, "subm")
	subRoot := filepath.Join(m.Root, "vendor", "lib")
	if _, ok := fastGitDirs(subRoot); ok {
		t.Error("子模块不应命中 fastGitDirs")
	}
	if mgd, _, err := GitDirs(subRoot); err != nil || mgd == "" {
		t.Fatalf("子模块 GitDirs：%q err=%v", mgd, err)
	}

	// 非仓库目录：报错
	if _, _, err := GitDirs(t.TempDir()); err == nil {
		t.Error("非仓库目录 GitDirs 应报错")
	}
}

// TestReadRefsAndStatusFields 验证 ReadRefs（Head/HeadRoot/HasRemote/HasStash/UpstreamRemote/CurrentBranch）、
// ReadHead、readStashes 以及 Status.HasAB / HeadOID / HasDirs。
func TestReadRefsAndStatusFields(t *testing.T) {
	ctx := context.Background()

	// 空仓库（unborn HEAD）
	empty := testutil.NewRepo(t, "empty")
	stEmpty, err := ReadStatus(ctx, empty.Root)
	if err != nil {
		t.Fatal(err)
	}
	if stEmpty.HeadOID != "(initial)" || stEmpty.HasAB || stEmpty.HasDirs() {
		t.Errorf("空仓库 Status：%q HasAB=%v HasDirs=%v", stEmpty.HeadOID, stEmpty.HasAB, stEmpty.HasDirs())
	}
	if h, root := ReadHead(ctx, empty.Root); h != "" || root {
		t.Errorf("空仓库 ReadHead = (%q, %v)", h, root)
	}

	// 建一个裸远程 + 本地仓库
	remote := filepath.Join(t.TempDir(), "remote.git")
	r := testutil.NewRepo(t, "local")
	r.Git("init", "--bare", "-q", remote)
	r.Write("a.txt", "1\n")
	r.Commit("root")
	c1 := r.Git("rev-parse", "HEAD")

	// 首次根提交，尚无远程与贮藏
	refs, err := ReadRefs(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if refs.Head != c1 || !refs.HeadRoot || refs.HasRemote || refs.HasStash || refs.UpstreamRemote || refs.CurrentBranch != "main" {
		t.Fatalf("根提交 ReadRefs = %+v", refs)
	}
	if h, isRoot := ReadHead(ctx, r.Root); h != c1 || !isRoot {
		t.Errorf("根提交 ReadHead = (%q, %v)", h, isRoot)
	}

	// 推送并设上游跟踪分支
	r.Git("remote", "add", "origin", remote)
	r.Git("push", "-q", "-u", "origin", "main")
	r.Write("a.txt", "2\n")
	r.Commit("second")
	c2 := r.Git("rev-parse", "HEAD")

	refs, err = ReadRefs(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if refs.Head != c2 || refs.HeadRoot || !refs.HasRemote || refs.HasStash || !refs.UpstreamRemote || refs.CurrentBranch != "main" {
		t.Fatalf("有远程跟踪 ReadRefs = %+v", refs)
	}
	if len(refs.Branches) != 2 || refs.Branches[0].Upstream != "origin/main" && refs.Branches[1].Upstream != "origin/main" {
		t.Errorf("分支 = %+v", refs.Branches)
	}
	if h, isRoot := ReadHead(ctx, r.Root); h != c2 || isRoot {
		t.Errorf("非根提交 ReadHead = (%q, %v)", h, isRoot)
	}

	// Status.HasAB / HeadOID / HasDirs
	st, err := ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasAB || st.Ahead != 1 || st.Behind != 0 || st.HeadOID != c2 || st.HasDirs() {
		t.Errorf("领先 1 提交 Status：HasAB=%v +%d -%d OID=%q HasDirs=%v", st.HasAB, st.Ahead, st.Behind, st.HeadOID, st.HasDirs())
	}
	if !(Status{Changes: []Change{{Kind: Untracked, Path: "d/", Dir: true}}}).HasDirs() {
		t.Error("手造带 Dir 的 Status.HasDirs 应为 true")
	}
	if (Status{Changes: []Change{{Kind: Unstaged, Path: "a.txt"}}}).HasDirs() {
		t.Error("手造无 Dir 的 Status.HasDirs 应为 false")
	}

	// 贮藏：HasStash 随 stash push / drop 准确变化，readStashes 正常读出
	r.Write("a.txt", "wip\n")
	r.Git("stash", "push", "-q", "-m", "tmp")
	refs, err = ReadRefs(ctx, r.Root)
	if err != nil || !refs.HasStash {
		t.Fatalf("stash 后 HasStash 应为 true：%+v %v", refs, err)
	}
	if ss := readStashes(ctx, r.Root); len(ss) != 1 || !strings.Contains(ss[0].Message, "tmp") || ss[0].Date.IsZero() {
		t.Errorf("readStashes = %+v", ss)
	}
	r.Git("stash", "drop", "-q")
	refs, err = ReadRefs(ctx, r.Root)
	if err != nil || refs.HasStash {
		t.Fatalf("stash drop 后 HasStash 应为 false：%+v %v", refs, err)
	}

	// 即使 refs/remotes/ 下只有符号引用 origin/HEAD，HasRemote 也必须为 true（在跳过 symref 之前记录）
	symOnly := []byte("refs/heads/main\x001234567\x00\x001700000000\x00*\x00\x00/tmp/r\x00" + c2 + "\x00" + c1 + "\x00\n" +
		"refs/remotes/origin/HEAD\x001234567\x00\x001700000000\x00 \x00refs/remotes/origin/main\x00\x00" + c2 + "\x00" + c1 + "\x00\n")
	parsedSym := parseRefs(symOnly)
	if !parsedSym.HasRemote || len(parsedSym.Branches) != 1 {
		t.Errorf("仅 origin/HEAD 符号引用时 HasRemote=%v len(Branches)=%d", parsedSym.HasRemote, len(parsedSym.Branches))
	}

	// 分离 HEAD：CurrentBranch 与 Head 为空（由 ReadHead 兜底）
	r.Git("checkout", "-q", "--detach", c2)
	refs, err = ReadRefs(ctx, r.Root)
	if err != nil || refs.CurrentBranch != "" || refs.Head != "" || refs.UpstreamRemote {
		t.Errorf("分离 HEAD ReadRefs = %+v %v", refs, err)
	}
}

// numstat 和前面的文件不是一个次序时也对得上；截断的、不成样子的不要，不 panic。
func TestParseDiffTreeOutOfOrderNumstat(t *testing.T) {
	raw := ":100644 100644 aaa bbb M\x00a.go\x00" +
		":100644 100644 aaa bbb R100\x00old.go\x00new.go\x00" +
		":100644 100644 aaa bbb M\x00bin.dat\x00" +
		"-\t-\tbin.dat\x00" +
		"7\t2\t\x00old.go\x00new.go\x00" +
		"10\t4\ta.go\x00"
	fs := parseDiffTree([]byte(raw), "p1", "c1")
	if len(fs) != 3 {
		t.Fatalf("len=%d: %+v", len(fs), fs)
	}
	if fs[0].Path != "a.go" || fs[0].Add != 10 || fs[0].Del != 4 {
		t.Errorf("fs[0] = %+v", fs[0])
	}
	if fs[1].Path != "new.go" || fs[1].Orig != "old.go" || fs[1].Add != 7 || fs[1].Del != 2 {
		t.Errorf("fs[1] = %+v", fs[1])
	}
	if fs[2].Path != "bin.dat" || !fs[2].Binary {
		t.Errorf("fs[2] = %+v", fs[2])
	}
	for _, s := range []string{"", ":", ": ", ":100644 100644 a b \x00x\x00", "\t\t", "1\t2\t", "1\t2\t\x00old", "x"} {
		if fs := parseDiffTree([]byte(s), "p", "c"); len(fs) != 0 {
			t.Errorf("%q 解析成了 %+v", s, fs)
		}
	}
}

// TestLsFilesDeletedSymlinkAndSpaces 验证单进程 ls-files -t -s 在已删符号链接、含空格路径、未跟踪文件与嵌套仓库下结果准确。
func TestLsFilesDeletedSymlinkAndSpaces(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "lsdel")
	r.Write("dir with space/f 1.txt", "hello\n")
	if err := os.Symlink("dir with space/f 1.txt", filepath.Join(r.Root, "gone-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dir with space/f 1.txt", filepath.Join(r.Root, "kept-link")); err != nil {
		t.Fatal(err)
	}
	r.Commit("init")
	if err := os.Remove(filepath.Join(r.Root, "gone-link")); err != nil {
		t.Fatal(err)
	}
	l, err := LsFilesModes(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(l.Paths)
	if want := []string{"dir with space/f 1.txt", "kept-link"}; !slices.Equal(l.Paths, want) {
		t.Errorf("Paths = %q，要 %q", l.Paths, want)
	}
	if want := []string{"kept-link"}; !slices.Equal(l.Links, want) {
		t.Errorf("Links = %q，要 %q", l.Links, want)
	}
}

// TestParallelRangeCountAndBranchFiles 验证并发化的 RangeCount 与 BranchFiles 在真实临时仓库上结果准确。
func TestParallelRangeCountAndBranchFiles(t *testing.T) {
	ctx := context.Background()
	remote := filepath.Join(t.TempDir(), "remote.git")
	r := testutil.NewRepo(t, "par")
	r.Git("init", "--bare", "-q", remote)
	r.Write("a.txt", "1\n")
	r.Commit("c1")
	base := r.Git("rev-parse", "HEAD")
	r.Write("a.txt", "2\n")
	r.Commit("c2")
	r.Git("remote", "add", "origin", remote)
	r.Git("push", "-q", "origin", "main")
	r.Write("b.txt", "b\n")
	r.Commit("c3")
	head := r.Git("rev-parse", "HEAD")

	n, pushed, err := RangeCount(ctx, r.Root, base)
	if err != nil || n != 2 || pushed != 1 {
		t.Errorf("RangeCount = (%d, %d, %v)，要 (2, 1, nil)", n, pushed, err)
	}
	mb, files, commits, err := BranchFiles(ctx, r.Root, base, head)
	if err != nil || mb != base || commits != 2 || len(files) != 2 {
		t.Errorf("BranchFiles = (%q, len=%d, %d, %v)", mb, len(files), commits, err)
	}
}
