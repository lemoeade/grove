package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 两边字节一样时读出两边的权限（DiffContent.OldMode、NewMode）：没暂存、已暂存、改了名、提交里的；内容也变了、新文件、
// 没变权限的不读。临时仓库。
func TestDiffModes(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "modes")
	for _, name := range []string{"work.sh", "staged.sh", "old.sh", "both.sh", "[a].sh"} {
		r.Write(name, "echo "+name+"\n")
	}
	r.Commit("base")
	exec := func(name string) {
		t.Helper()
		if err := os.Chmod(filepath.Join(r.Root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(ch Change, old, nw string) {
		t.Helper()
		d, err := LoadDiffContent(context.Background(), r.Root, ch, MaxDiffBytes)
		if err != nil || d.OldMode != old || d.NewMode != nw {
			t.Errorf("%s %c（%v）：权限 %q → %q，应为 %q → %q（%v）", ch.Path, ch.Code, ch.Kind, d.OldMode, d.NewMode, old, nw, err)
		}
	}
	exec("work.sh")
	exec("[a].sh")
	exec("both.sh")
	r.Write("both.sh", "echo more\n")
	check(Change{Kind: Unstaged, Code: 'M', Path: "work.sh"}, "644", "755")
	check(Change{Kind: Unstaged, Code: 'M', Path: "[a].sh"}, "644", "755")
	check(Change{Kind: Unstaged, Code: 'M', Path: "both.sh"}, "", "")

	exec("staged.sh")
	r.Git("mv", "old.sh", "new.sh")
	exec("new.sh")
	r.Git("add", "staged.sh", "new.sh")
	r.Write("fresh.sh", "echo fresh\n")
	r.Git("add", "fresh.sh")
	check(Change{Kind: Staged, Code: 'M', Path: "staged.sh"}, "644", "755")
	check(Change{Kind: Staged, Code: 'R', Path: "new.sh", Orig: "old.sh"}, "644", "755")
	check(Change{Kind: Staged, Code: 'A', Path: "fresh.sh"}, "", "")

	r.Git("commit", "-q", "-m", "modes")
	head, base := r.Git("rev-parse", "HEAD"), r.Git("rev-parse", "HEAD~1")
	check(Change{Kind: InCommit, Code: 'M', Path: "staged.sh", Commit: head, Parent: base}, "644", "755")
	check(Change{Kind: InCommit, Code: 'R', Path: "new.sh", Orig: "old.sh", Commit: head, Parent: base}, "644", "755")
	check(Change{Kind: InCommit, Code: 'M', Path: "staged.sh", Commit: base, Parent: head, Range: true}, "755", "644")
}

// 合并合进来的是哪：git 写的那句里的名字，别的说明是短哈希。
func TestMergedName(t *testing.T) {
	t.Parallel()
	const head = "0123456789abcdef0123456789abcdef01234567"
	for msg, want := range map[string]string{
		"Merge branch 'feature'":                           "feature",
		"Merge branch 'feature/a' into release":            "feature/a",
		"Merge branch 'main' of https://example.com/x.git": "main",
		"Merge remote-tracking branch 'origin/main'":       "origin/main",
		"Merge tag 'v1.2' into main":                       "v1.2",
		"Merge commit '0123456' into main":                 Short(head),
		"合进来":                                              Short(head),
		"":                                                 Short(head),
	} {
		if got := mergedName(msg, head); got != want {
			t.Errorf("%q：%q，应为 %q", msg, got, want)
		}
	}
}
