package git_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 工作树比主分支多出来的：提交了的、提交了又改了没提交的、只改了没提交的、新建的、删掉的、改名的都在，一个文件一项；
// 有没提交改动的右边读磁盘，别的读提交；主分支后来的提交不算；没有没提交的改动时和 BranchFiles 一样。
func TestReadWorktreeFiles(t *testing.T) {
	t.Parallel()
	m := testutil.NewRepo(t, "proj")
	for _, f := range []string{"both", "dirty", "gone", "reverted", "split", "staged"} {
		m.Write(f+".txt", "一\n二\n三\n")
	}
	m.Write("old.txt", "只有它\n这样写\n") // 内容和别的不一样，改名只认得出它
	m.Write(".gitignore", "*.log\n")
	m.Commit("base")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-wt")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	w := m.In(dir)
	w.Write("done.txt", "提交了\n")
	w.Write("both.txt", "一\n二\n三\n提交的\n")
	w.Write("reverted.txt", "一\n二\n三\n提交的\n")
	w.Git("mv", "split.txt", "moved.txt")
	w.Commit("分支的提交")
	m.Write("main.txt", "主分支后来的\n")
	m.Commit("main")
	base, head := m.Git("rev-parse", "main"), w.Git("rev-parse", "HEAD")
	ctx := context.Background()

	clean, err := git.ReadWorktreeFiles(ctx, m.Root, base, head, dir)
	_, files, commits, err2 := git.BranchFiles(ctx, m.Root, base, head)
	if err != nil || err2 != nil || len(clean.Files) != len(files) || clean.Commits != commits || clean.Uncommitted != 0 {
		t.Fatalf("干净的：%+v（%v），BranchFiles %+v（%v）", clean, err, files, err2)
	}

	w.Write("both.txt", "一\n二\n三\n提交的\n没提交的\n")
	w.Write("reverted.txt", "一\n二\n三\n")
	w.Write("dirty.txt", "一\n改\n三\n")
	w.Write("moved.txt", "全换了\n") // 和 split.txt 不像了：提交里的改名拆成删一个、加一个
	w.Write("staged.txt", "一\n二\n三\n四\n")
	w.Git("add", "staged.txt")
	w.Write("new/新.txt", "甲\n乙") // 最后一行没有换行
	w.Write("x.log", "忽略的\n")
	w.Git("mv", "old.txt", "renamed.txt")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := git.ReadWorktreeFiles(ctx, m.Root, base, head, dir)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		code     byte
		work     bool
		add, del int
		new      string
	}
	want := map[string]row{
		"both.txt":     {'M', true, 2, 0, "一\n二\n三\n提交的\n没提交的\n"},
		"dirty.txt":    {'M', true, 1, 1, "一\n改\n三\n"},
		"done.txt":     {'A', false, 1, 0, "提交了\n"},
		"gone.txt":     {'D', true, 0, 3, ""},
		"moved.txt":    {'A', true, 1, 0, "全换了\n"},
		"new/新.txt":    {'A', true, 2, 0, "甲\n乙"},
		"renamed.txt":  {'R', true, 0, 0, "只有它\n这样写\n"},
		"reverted.txt": {'M', false, 1, 0, "一\n二\n三\n提交的\n"}, // 磁盘上改回去了，提交里还有：合并带过去的是它
		"split.txt":    {'D', true, 0, 3, ""},
		"staged.txt":   {'M', true, 1, 0, "一\n二\n三\n四\n"},
	}
	var paths []string
	for _, ch := range got.Files {
		paths = append(paths, ch.Path)
		r, ok := want[ch.Path]
		if !ok {
			t.Errorf("多了 %s", ch.Path)
			continue
		}
		if ch.Code != r.code || (ch.Work != "") != r.work || ch.Add != r.add || ch.Del != r.del || !ch.Range || ch.Commit != head {
			t.Errorf("%s：%+v，要 %+v", ch.Path, ch, r)
		}
		dc, err := git.LoadDiffContent(ctx, m.Root, ch, git.MaxDiffBytes)
		if err != nil || string(dc.New) != r.new || ch.Code != 'A' && ch.Code != 'R' && string(dc.Old) != "一\n二\n三\n" || ch.Code == 'R' && string(dc.Old) != r.new {
			t.Errorf("%s 的两边：%q ↔ %q（%v）", ch.Path, dc.Old, dc.New, err)
		}
	}
	if len(paths) != len(want) || !slicesSorted(paths) {
		t.Errorf("文件 %v", paths)
	}
	if got.Commits != 1 || got.Uncommitted != 8 {
		t.Errorf("提交 %d 个、没提交 %d 个", got.Commits, got.Uncommitted)
	}

	// 列出来之后文件又没了：当删掉，不报错
	gone := git.Change{Kind: git.InCommit, Code: 'M', Path: "没有.txt", Commit: head, Parent: base, Range: true, Work: dir}
	gone.Code = 'A'
	if dc, err := git.LoadDiffContent(ctx, m.Root, gone, git.MaxDiffBytes); err != nil || len(dc.New) != 0 {
		t.Errorf("没了的文件：%q %v", dc.New, err)
	}
	// 目录没了：报错，不是当干净的
	if _, err := git.ReadWorktreeFiles(ctx, m.Root, base, head, filepath.Join(dir, "没有")); err == nil {
		t.Error("目录不在应报错")
	}
	if s := w.Git("status", "--porcelain"); !strings.Contains(s, "both.txt") {
		t.Errorf("读完工作树变了：%s", s)
	}
}

func slicesSorted(s []string) bool {
	for i := 1; i < len(s); i++ {
		if s[i-1] >= s[i] {
			return false
		}
	}
	return true
}
