package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/watch"
)

// TestHasDir 验证目录归属判断：正常子目录、符号链接路径（如 /var ↔ /private/var）、
// 嵌套工作树排除，以及 macOS 大小写不敏感路径回退。
func TestHasDir(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "MyRepo")
	sub := filepath.Join(realRoot, "src", "pkg")
	nested := filepath.Join(realRoot, ".claude", "worktrees", "wt1")
	sibling := filepath.Join(base, "MyRepo-other")
	for _, d := range []string{sub, nested, sibling} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkRoot := filepath.Join(base, "link-repo")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatal(err)
	}

	r := New(linkRoot)
	r.Wt.SetNested([]string{".claude/worktrees/wt1"})

	if !r.HasDir("") {
		t.Error("空目录应属于仓库根")
	}
	if !r.HasDir(linkRoot) || !r.HasDir(filepath.Join(linkRoot, "src")) {
		t.Error("经原路径本身或子目录应返回 true")
	}
	// 通过真实路径（解开符号链接）访问也必须认出在仓库里
	if !r.HasDir(realRoot) || !r.HasDir(sub) {
		t.Errorf("经符号链接目标路径访问应返回 true：real=%s sub=%s", realRoot, sub)
	}
	// 嵌套工作树无论是通过 linkRoot 还是 realRoot 都必须排除
	if r.HasDir(nested) || r.HasDir(filepath.Join(linkRoot, ".claude", "worktrees", "wt1", "deep")) {
		t.Error("嵌套工作树目录应排除")
	}
	// 兄弟目录与上级目录不能误判
	if r.HasDir(sibling) || r.HasDir(base) {
		t.Error("仓库外目录不应返回 true")
	}

	if runtime.GOOS == "darwin" {
		// macOS 大小写不同时也能认出仓库内子目录并正确排除嵌套工作树
		lowerSub := filepath.Join(base, "myrepo", "src", "pkg")
		lowerNested := filepath.Join(base, "myrepo", ".CLAUDE", "worktrees", "WT1")
		if !r.HasDir(lowerSub) {
			t.Errorf("macOS 大小写不同子目录应返回 true：%s", lowerSub)
		}
		if r.HasDir(lowerNested) {
			t.Errorf("macOS 大小写不同嵌套工作树应排除：%s", lowerNested)
		}
	}
}

// TestRepoChangeLookupsEquivalence 核对优化后的 ChangeOf、HasChange、UntrackedDirOf 与线性参考实现
// 在双态文件（已暂存+未暂存）、冲突、仅暂存、仅未暂存、未跟踪文件/目录、干净文件以及手造 Status 上完全等价。
func TestRepoChangeLookupsEquivalence(t *testing.T) {
	refUntrackedDirOf := func(st git.Status, path string) string {
		for _, ch := range st.Changes {
			if ch.Dir && len(path) > len(ch.Path) && strings.HasPrefix(path, ch.Path) {
				return ch.Path
			}
		}
		return ""
	}
	refHasChange := func(st git.Status, k git.Kind, path string) bool {
		if slices.ContainsFunc(st.Changes, func(ch git.Change) bool { return ch.Kind == k && ch.Path == path }) {
			return true
		}
		dir := ""
		if k == git.Untracked {
			dir = refUntrackedDirOf(st, path)
		}
		if dir == "" {
			return false
		}
		fs, ok := st.DirFiles[dir]
		_, listed := slices.BinarySearch(fs, path)
		return !ok || listed || st.DirMore[dir]
	}
	refChangeOf := func(st git.Status, rel string) (ch git.Change, ok bool) {
		for _, c := range st.Changes {
			if c.Path == rel && (!ok || c.Kind == git.Unstaged) {
				ch, ok = c, true
			}
		}
		if !ok && refHasChange(st, git.Untracked, rel) {
			ch, ok = git.Change{Kind: git.Untracked, Path: rel, Code: '?'}, true
		}
		return ch, ok
	}

	checkAll := func(t *testing.T, name string, st git.Status, paths []string) {
		t.Helper()
		r := &Repo{Status: st}
		kinds := []git.Kind{git.Conflict, git.Staged, git.Unstaged, git.Untracked, git.InCommit}
		for _, p := range paths {
			if got, want := r.UntrackedDirOf(p), refUntrackedDirOf(st, p); got != want {
				t.Errorf("%s UntrackedDirOf(%q) = %q, want %q", name, p, got, want)
			}
			gotCh, gotOK := r.ChangeOf(p)
			wantCh, wantOK := refChangeOf(st, p)
			if gotOK != wantOK || gotCh != wantCh {
				t.Errorf("%s ChangeOf(%q) = (%+v, %v), want (%+v, %v)", name, p, gotCh, gotOK, wantCh, wantOK)
			}
			for _, k := range kinds {
				if got, want := r.HasChange(k, p), refHasChange(st, k, p); got != want {
					t.Errorf("%s HasChange(%v, %q) = %v, want %v", name, k, p, got, want)
				}
			}
		}
	}

	// 1. 真实 git 仓库：同时包含冲突、双态（MM）、仅暂存、仅未暂存、未跟踪文件与未跟踪目录
	tr := testutil.NewRepo(t, "equiv")
	tr.Write("conflict.txt", "base\n")
	tr.Write("dual.txt", "v1\n")
	tr.Write("unstaged.txt", "v1\n")
	tr.Write("clean.txt", "v1\n")
	tr.Commit("base")

	tr.Git("checkout", "-q", "-b", "side")
	tr.Write("conflict.txt", "side\n")
	tr.Commit("side")

	tr.Git("checkout", "-q", "main")
	tr.Write("conflict.txt", "main\n")
	tr.Commit("main")
	// 制造冲突（merge 会返回非零退出码，忽略错误）
	_, _ = git.Run(tr.Root, "merge", "side")

	tr.Write("dual.txt", "v2\n")
	tr.Write("staged.txt", "s1\n")
	tr.Git("add", "dual.txt", "staged.txt")
	tr.Write("dual.txt", "v3\n")
	tr.Write("unstaged.txt", "v2\n")
	tr.Write("untracked.txt", "u1\n")
	tr.Write("udir/sub/a.txt", "a\n")
	tr.Write("udir/sub/b.txt", "b\n")

	ctx := context.Background()
	st, err := git.ReadStatus(ctx, tr.Root)
	if err != nil {
		t.Fatal(err)
	}
	if st.Conflicts == 0 || st.Staged == 0 || st.Unstaged == 0 || st.Untracked == 0 {
		t.Fatalf("测试仓库缺少预期状态组：%+v", st)
	}
	paths := []string{
		"conflict.txt",
		"dual.txt",
		"staged.txt",
		"unstaged.txt",
		"untracked.txt",
		"clean.txt",
		"udir/",
		"udir/sub/a.txt",
		"udir/sub/b.txt",
		"udir/not_listed.txt",
		"udir2/sub/a.txt",
		"missing.txt",
	}

	// 未列目录前（DirFiles == nil）
	checkAll(t, "real-before-list", st, paths)
	// 明确断言关键语义：双态优先未暂存，且同时属于 Staged 与 Unstaged
	r := &Repo{Status: st}
	if ch, ok := r.ChangeOf("dual.txt"); !ok || ch.Kind != git.Unstaged {
		t.Fatalf("双态文件 ChangeOf 应优先未暂存：(%+v, %v)", ch, ok)
	}
	if !r.HasChange(git.Staged, "dual.txt") || !r.HasChange(git.Unstaged, "dual.txt") {
		t.Fatal("双态文件在 Staged 与 Unstaged 下都应返回 true")
	}
	if ch, ok := r.ChangeOf("conflict.txt"); !ok || ch.Kind != git.Conflict {
		t.Fatalf("冲突文件 ChangeOf 应返回 Conflict：(%+v, %v)", ch, ok)
	}

	// 列完未跟踪目录后（DirFiles 已填，DirMore 为假）
	df, dm, err := git.ListUntrackedDirs(ctx, tr.Root, st)
	if err != nil {
		t.Fatal(err)
	}
	stListed := st
	stListed.DirFiles, stListed.DirMore = df, dm
	checkAll(t, "real-listed", stListed, paths)
	rListed := &Repo{Status: stListed}
	if rListed.HasChange(git.Untracked, "udir/not_listed.txt") {
		t.Error("未列入 DirFiles 且 DirMore 为假的文件不应返回 true")
	}
	if _, ok := rListed.ChangeOf("udir/sub/a.txt"); !ok {
		t.Error("已列入 DirFiles 的文件 ChangeOf 应命中")
	}

	// DirMore 为真时，目录内未列出的文件也算命中
	stMore := stListed
	stMore.DirMore = map[string]bool{"udir/": true}
	checkAll(t, "real-more", stMore, paths)

	// 2. 手造 Status（无 byPath 且未填分组计数，模拟单测直接拼字面量）
	hand := git.Status{
		Changes: []git.Change{
			{Kind: git.Conflict, Path: "conflict.txt", Code: 'U'},
			{Kind: git.Staged, Path: "dual.txt", Code: 'M'},
			{Kind: git.Staged, Path: "staged.txt", Code: 'A'},
			{Kind: git.Unstaged, Path: "dual.txt", Code: 'M'},
			{Kind: git.Untracked, Path: "udir/", Code: '?', Dir: true},
		},
		DirFiles: map[string][]string{"udir/": {"udir/sub/a.txt"}},
	}
	checkAll(t, "hand-no-counts", hand, paths)
}

// TestFileHintsNoteAndNoteFile 核对 FileHints.Note 与 NoteFile 的去重合并、上限早停及 Full/Git 短路行为。
func TestFileHintsNoteAndNoteFile(t *testing.T) {
	// 1. 祖先覆盖子孙且保持插入顺序
	var h FileHints
	h.Note(watch.Change{Files: true, Dirs: []string{"a/b", "x", "a/b/c", "a", "x", "ab"}})
	if want := []string{"x", "a", "ab"}; h.Full || !slices.Equal(h.Dirs, want) {
		t.Fatalf("去重合并结果不对：full=%v dirs=%v want=%v", h.Full, h.Dirs, want)
	}

	// 2. 刚好到 watch.MaxDirs 不 Full；再加一个目录立刻 Full 并清空 Dirs/Files
	var capH FileHints
	capH.NoteFile("keep.txt")
	capH.NoteFile("keep.txt") // 重复忽略
	capH.NoteFile("")         // 空路径忽略
	if !slices.Equal(capH.Files, []string{"keep.txt"}) {
		t.Fatalf("NoteFile 去重失败：%v", capH.Files)
	}
	dirs := make([]string, watch.MaxDirs-1)
	for i := range dirs {
		dirs[i] = fmt.Sprintf("d%03d", i)
	}
	capH.Note(watch.Change{Files: true, Dirs: dirs})
	if capH.Full || len(capH.Dirs) != watch.MaxDirs-1 || len(capH.Files) != 1 {
		t.Fatalf("刚好 MaxDirs 不应 Full：full=%v dirs=%d files=%d", capH.Full, len(capH.Dirs), len(capH.Files))
	}
	// 子目录被已有祖先覆盖，不应触发 Full
	capH.Note(watch.Change{Files: true, Dirs: []string{"d000/child"}})
	if capH.Full || len(capH.Dirs) != watch.MaxDirs-1 {
		t.Fatalf("已有祖先的子目录不应触发 Full：full=%v dirs=%d", capH.Full, len(capH.Dirs))
	}
	// 新目录越过 MaxDirs：立刻 Full 且清空 Dirs 与 Files
	capH.Note(watch.Change{Files: true, Dirs: []string{"overflow", "overflow2"}})
	if !capH.Full || capH.Dirs != nil || capH.Files != nil {
		t.Fatalf("超上限应清空并置 Full：%+v", capH)
	}

	// 3. 已 Full 时 Note 与 NoteFile 均直接短路
	capH.Note(watch.Change{Files: true, Dirs: []string{"after"}})
	capH.NoteFile("after.txt")
	if !capH.Full || capH.Dirs != nil || capH.Files != nil {
		t.Fatalf("已 Full 短路失败：%+v", capH)
	}

	// 4. c.Git 或 c.Full 立即清空已有提示并置 Full
	for _, tc := range []struct {
		name string
		c    watch.Change
	}{
		{"git", watch.Change{Git: true, Dirs: []string{"a"}}},
		{"full", watch.Change{Full: true, Dirs: []string{"a"}}},
	} {
		var x FileHints
		x.Note(watch.Change{Files: true, Dirs: []string{"old"}})
		x.NoteFile("old.txt")
		x.Note(tc.c)
		if !x.Full || x.Dirs != nil || x.Files != nil {
			t.Errorf("%s 应立即清空并置 Full：%+v", tc.name, x)
		}
	}

	// 5. 手动置 Full 且残留 Dirs/Files 时 NoteFile 也应清掉残留
	manual := FileHints{Full: true, Dirs: []string{"stale"}, Files: []string{"stale.txt"}}
	manual.NoteFile("x.txt")
	if !manual.Full || manual.Dirs != nil || manual.Files != nil {
		t.Fatalf("手动 Full 后 NoteFile 应清掉残留：%+v", manual)
	}
}
