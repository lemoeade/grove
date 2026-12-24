package git

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 字符串夹具：主、分支、分离、bare、带原因的 locked、prunable、带空格的路径。
func TestWorktreesParse(t *testing.T) {
	t.Parallel()
	text := `worktree /code/atlas
HEAD 1111111111111111111111111111111111111111
branch refs/heads/main

worktree /code/atlas fix io
HEAD 2222222222222222222222222222222222222222
branch refs/heads/wt/fix-io
locked 在 U 盘上

worktree /code/atlas-demo
HEAD 3333333333333333333333333333333333333333
detached
locked

worktree /code/atlas-gone
HEAD 4444444444444444444444444444444444444444
branch refs/heads/wt/gone
prunable gitdir file points to non-existent location
something-new 以后的版本加的键

worktree /code/bare.git
bare
`
	want := []Worktree{
		{Path: "/code/atlas", Head: strings.Repeat("1", 40), Branch: "main", Main: true},
		{Path: "/code/atlas fix io", Head: strings.Repeat("2", 40), Branch: "wt/fix-io", Locked: true, LockReason: "在 U 盘上"},
		{Path: "/code/atlas-demo", Head: strings.Repeat("3", 40), Detached: true, Locked: true},
		{Path: "/code/atlas-gone", Head: strings.Repeat("4", 40), Branch: "wt/gone", Prunable: true, PruneReason: "gitdir file points to non-existent location"},
		{Path: "/code/bare.git", Bare: true},
	}
	z := strings.ReplaceAll(text, "\n", "\x00")
	if got := ParseWorktrees([]byte(z)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := ParseWorktrees(nil); len(got) != 0 {
		t.Errorf("空输出：%+v", got)
	}
	if want[1].Name() != "wt/fix-io" || want[2].Name() != "atlas-demo" {
		t.Errorf("Name：%q %q", want[1].Name(), want[2].Name())
	}
}

// wtRepo 是一个有一次提交的临时仓库，和它旁边放工作树的目录。
func wtRepo(t *testing.T) (*testutil.Repo, string) {
	t.Helper()
	r := testutil.NewRepo(t, "main")
	r.Write("a.txt", "一\n")
	r.Commit("初始")
	return r, t.TempDir()
}

// 真的 git worktree add 三个（分支、--detach、锁定带原因），再删掉一个的目录 → 它可清理。路径经过符号链接
// （临时目录 /var → /private/var）也认得出是同一个。
func TestWorktreesLive(t *testing.T) {
	t.Parallel()
	r, dir := wtRepo(t)
	feat, det, locked, gone := filepath.Join(dir, "main-feat"), filepath.Join(dir, "main detached"), filepath.Join(dir, "main-locked"), filepath.Join(dir, "main-gone")
	r.Git("worktree", "add", "-q", "-b", "feat", feat)
	r.Git("worktree", "add", "-q", "--detach", det)
	r.Git("worktree", "add", "-q", "-b", "lk", locked)
	r.Git("worktree", "lock", "--reason", "在 U 盘上", locked)
	r.Git("worktree", "add", "-q", "-b", "gone", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{r.Root, feat} { // 从主仓库和从链接的工作树列出来一样
		wts, err := Worktrees(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		if len(wts) != 5 {
			t.Fatalf("从 %s 列出 %d 个：%+v", root, len(wts), wts)
		}
		head := r.Git("rev-parse", "HEAD")
		find := func(path, branch string) Worktree { // 链接的那些 git 按路径排，不按建的先后
			t.Helper()
			for _, w := range wts {
				if SamePath(w.Path, path) {
					if w.Branch != branch || w.Head != head || w.Main != (path == r.Root) {
						t.Errorf("%s：%+v，分支要 %q", path, w, branch)
					}
					return w
				}
			}
			t.Errorf("列表里没有 %s：%+v", path, wts)
			return Worktree{}
		}
		if !SamePath(wts[0].Path, r.Root) {
			t.Errorf("第一个不是主的：%+v", wts[0])
		}
		find(r.Root, "main")
		f, d, l, g := find(feat, "feat"), find(det, ""), find(locked, "lk"), find(gone, "gone")
		if !d.Detached || f.Detached {
			t.Errorf("分离 HEAD：%v %v", d.Detached, f.Detached)
		}
		if !l.Locked || l.LockReason != "在 U 盘上" || f.Locked {
			t.Errorf("锁定：%+v", l)
		}
		if !g.Prunable || g.PruneReason == "" || f.Prunable {
			t.Errorf("可清理：%+v", g)
		}
	}
	if list, err := PruneList(context.Background(), r.Root); err != nil || len(list) != 1 || !strings.Contains(list[0], "main-gone") {
		t.Errorf("会清理的：%q %v（锁着的不算）", list, err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, ".git", "worktrees", "main-gone")); err != nil {
		t.Errorf("--dry-run 不该清：%v", err)
	}
	times := CommitTimes(context.Background(), r.Root, []string{r.Git("rev-parse", "HEAD"), "0000000000000000000000000000000000000000"})
	if len(times) != 0 { // 有一个读不出来，整条失败：一个都不给（调用方按没有时间排）
		t.Logf("带一个不存在的哈希：%v", times)
	}
	if times := CommitTimes(context.Background(), r.Root, []string{r.Git("rev-parse", "HEAD")}); len(times) != 1 {
		t.Errorf("提交时间：%v", times)
	}
}

// %(worktreepath)：检出在别的工作树里的分支知道在哪，CheckedOutElsewhere 只对它们为真。
func TestBranchesWorktreePath(t *testing.T) {
	t.Parallel()
	r, dir := wtRepo(t)
	feat := filepath.Join(dir, "main-feat")
	r.Git("worktree", "add", "-q", "-b", "feat", feat)
	r.Git("branch", "free")
	refs, err := ReadRefs(context.Background(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Branch{}
	for _, b := range refs.Branches {
		got[b.Name] = b
	}
	if b := got["main"]; !SamePath(b.Worktree, r.Root) || b.CheckedOutElsewhere(r.Root) {
		t.Errorf("main：%+v", b)
	}
	if b := got["feat"]; !SamePath(b.Worktree, feat) || !b.CheckedOutElsewhere(r.Root) || b.CheckedOutElsewhere(feat) {
		t.Errorf("feat：%+v", b)
	}
	if b := got["free"]; b.Worktree != "" || b.CheckedOutElsewhere(r.Root) {
		t.Errorf("free：%+v", b)
	}
}

// 工作树里的改动数和 git status --porcelain 的行数一样（改名算一条，未跟踪的目录算一条）。
func TestWorktreeDirty(t *testing.T) {
	t.Parallel()
	r, dir := wtRepo(t)
	wt := filepath.Join(dir, "main-feat")
	r.Git("worktree", "add", "-q", "-b", "feat", wt)
	if n, err := WorktreeDirty(context.Background(), wt); err != nil || n != 0 {
		t.Fatalf("干净的：%d %v", n, err)
	}
	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("改\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"new.txt", "dir/x.txt", "dir/y.txt"} {
		p := filepath.Join(wt, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.Git("-C", wt, "mv", "a.txt", "b.txt")
	n, err := WorktreeDirty(context.Background(), wt)
	want := len(strings.Split(testutil.GitOut(t, wt, "status", "--porcelain"), "\n"))
	if err != nil || n != want || n != 3 {
		t.Errorf("改动数 %d（%v），git status --porcelain %d 行", n, err, want)
	}
	if _, err := WorktreeDirty(context.Background(), filepath.Join(dir, "nope")); err == nil {
		t.Error("不在的目录应报错")
	}
}

// 移除工作树会丢掉什么：改了几处（用户关了未跟踪的文件也数）、不在分支上时只在这里的提交；样子变了 Mark 就不一样，
// 新目录里多一个文件也算。
func TestReadWorktreeLoss(t *testing.T) {
	t.Parallel()
	r, dir := wtRepo(t)
	ctx := context.Background()
	wt := filepath.Join(dir, "main-loose")
	r.Git("worktree", "add", "-q", "--detach", wt)
	r.Git("config", "status.showUntrackedFiles", "no")
	w := Worktree{Path: wt, Head: RevHash(ctx, r.Root, "HEAD")}
	read := func(dirty, loose int) WorktreeLoss {
		t.Helper()
		l, err, looseErr := ReadWorktreeLoss(ctx, r.Root, w)
		if err != nil || looseErr != nil || l.Dirty != dirty || l.Loose != loose {
			t.Fatalf("会丢的 %+v（%v，%v），要 %d 处改动、%d 个提交", l, err, looseErr, dirty, loose)
		}
		if mark, err := WorktreeMark(ctx, w); err != nil || mark != l.Mark {
			t.Errorf("没动过，样子却变了：%q → %q（%v）", l.Mark, mark, err)
		}
		return l
	}
	marks := []string{read(0, 0).Mark}
	in := r.In(wt)
	in.Write("a.txt", "改\n")
	in.Commit("只在这里") // w.Head 还是原来读到的那个：数的是现在的 HEAD
	marks = append(marks, read(0, 1).Mark)
	in.Write("dir/x.txt", "x\n")
	marks = append(marks, read(1, 1).Mark)
	in.Write("dir/y.txt", "y\n")
	marks = append(marks, read(1, 1).Mark)
	slices.Sort(marks)
	if len(slices.Compact(marks)) != 4 {
		t.Errorf("里面变了，样子没变：%q", marks)
	}
	os.RemoveAll(wt)
	if l, err, _ := ReadWorktreeLoss(ctx, r.Root, w); err == nil || l.Mark != "" {
		t.Errorf("目录没了：%+v，%v", l, err)
	}
}

// SamePath / Under 解开符号链接比；Under 不含自己、不含旁边同前缀的目录。
func TestSamePathUnder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.MkdirAll(filepath.Join(real, ".claude", "worktrees", "x"), 0o755)
	os.MkdirAll(filepath.Join(dir, "real-sibling"), 0o755)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if !SamePath(real, link) || !SamePath(real+"/", real) || SamePath(real, filepath.Join(dir, "real-sibling")) {
		t.Error("SamePath")
	}
	if !SamePath(filepath.Join(link, "gone", "x"), filepath.Join(real, "gone", "x")) { // 不在了的（可清理的工作树）解开上级比
		t.Error("SamePath 对不在的路径")
	}
	if got := Under(link, filepath.Join(real, ".claude", "worktrees", "x")); got != ".claude/worktrees/x" {
		t.Errorf("Under 经过链接：%q", got)
	}
	for _, p := range []string{real, filepath.Join(dir, "real-sibling"), dir} {
		if got := Under(real, p); got != "" {
			t.Errorf("Under(%s) = %q，应为空", p, got)
		}
	}
}

// 还没有提交的工作树（worktree add --orphan）git 报的 HEAD 是全 0（SHA-256 的仓库 64 个）：当作没有 HEAD，问提交时间、
// 领先 / 落后、改了哪些文件都不出错。
func TestWorktreeOrphan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, format := range []string{"sha1", "sha256"} {
		r := testutil.NewRepo(t, "orphan-"+format)
		os.RemoveAll(filepath.Join(r.Root, ".git"))
		r.Git("init", "-q", "-b", "main", "--object-format="+format)
		r.Write("a.txt", "1\n")
		r.Git("add", "-A")
		r.Git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init")
		head := r.Git("rev-parse", "HEAD")
		r.Git("worktree", "add", "-q", "--orphan", "-b", "empty", filepath.Join(filepath.Dir(r.Root), "empty"))
		wts, err := Worktrees(ctx, r.Root)
		if err != nil || len(wts) != 2 || wts[0].Head != head || wts[1].Head != "" || wts[1].Branch != "empty" {
			t.Fatalf("%s 工作树 %+v %v", format, wts, err)
		}
		if times := CommitTimes(ctx, r.Root, []string{head, wts[1].Head}); len(times) != 1 || times[head].IsZero() {
			t.Errorf("%s 提交时间 %v", format, times)
		}
		if n, a, b, err := ReadWorktreeInfo(ctx, r.Root, head, wts[1], true); err != nil || n+a+b != 0 {
			t.Errorf("%s 状态 %d %d %d %v", format, n, a, b, err)
		}
		if mb, fs, n, err := BranchFiles(ctx, r.Root, head, wts[1].Head); err != nil || mb != "" || len(fs) != 0 || n != 0 {
			t.Errorf("%s BranchFiles %q %v %d %v", format, mb, fs, n, err)
		}

		// 同一个仓库：没提交的行认得出，历史里按整个哈希找得到
		r.Write("a.txt", "1\n2\n")
		if b, err := ReadBlame(ctx, r.Root, "", "a.txt"); err != nil || b.Segments()[0].Commit.Uncommitted() || !b.Segments()[1].Commit.Uncommitted() {
			t.Errorf("%s blame %+v %v", format, b, err)
		}
		if cs, err := Log(ctx, r.Root, 0, 10, LogQuery{Search: head}); err != nil || len(cs) != 1 {
			t.Errorf("%s 按哈希找 %+v %v", format, cs, err)
		}
	}
}

// 没暂存的改名（mv + add -N）只算一条。
func TestWorktreeRename(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := testutil.NewRepo(t, "wtfix")
	r.Write("old.txt", "1\n2\n3\n4\n5\n6\n7\n8\n")
	r.Commit("init")
	if err := os.Rename(filepath.Join(r.Root, "old.txt"), filepath.Join(r.Root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	r.Git("add", "-N", "new.txt")
	n, err := WorktreeDirty(ctx, r.Root)
	if err != nil || n != 1 {
		t.Errorf("未暂存重命名 WorktreeDirty = %d (%v)，应为 1", n, err)
	}
}

// Under 在 macOS 上不分大小写，给出的路径还是原来的大小写；路径不存在也一样。
func TestUnderFoldsCase(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("只有 macOS 这样")
	}
	base := RealPath(t.TempDir())
	if got := Under(filepath.Join(base, "MyRepo"), filepath.Join(base, "myrepo", "SubDir", "WorkTree")); got != "SubDir/WorkTree" {
		t.Errorf("Under = %q，要 SubDir/WorkTree", got)
	}
}

// 目录没了的说一句就够；记录坏了（gitdir 文件不对）才附上 git 的原话。
func TestPruneText(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		"": "目录没了，只剩 Git 里的记录",
		"gitdir file points to non-existent location": "目录没了，只剩 Git 里的记录",
		"invalid gitdir file":                         "Git 里的记录坏了：invalid gitdir file",
	} {
		if got := (Worktree{Prunable: true, PruneReason: reason}).PruneText(); got != want {
			t.Errorf("%q：%q，要 %q", reason, got, want)
		}
	}
}
