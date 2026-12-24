package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// Diff 上面那一条只在两边的行里看不出来时有：换行符、权限、末尾的换行、改名；忽略着空白、只有空白不同时给“显示空白改动”，
// 点了就显示出来，那一条没了。空文件是一页说明，标签条上没有上 / 下一处。
func TestDiffSays(t *testing.T) {
	repo := testutil.NewRepo(t, "says")
	repo.Write("eol.txt", "one\r\ntwo\r\n")
	repo.Write("run.sh", "echo run\n")
	repo.Write("end.txt", "one\ntwo\n")
	repo.Write("spaces.txt", "one\ntwo\n")
	repo.Write("plain.txt", "one\ntwo\n")
	repo.Write("old.txt", strings.Repeat("same\n", 9))
	repo.Commit("base")
	repo.Git("mv", "old.txt", "new.txt")
	repo.Write("eol.txt", "one\ntwo\n")
	repo.Write("end.txt", "one\ntwo")
	repo.Write("spaces.txt", "one\n  two\n")
	repo.Write("plain.txt", "one\n2\n")
	repo.Write("empty.txt", "")
	if err := os.Chmod(filepath.Join(repo.Root, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count > 0 })
	uitest.Layout(a).DiffTrim = true
	open := func(ch git.Change) *docs.Doc {
		t.Helper()
		d := a.Ed().OpenDiff(r, ch, true)
		wait(ch.Path, func() bool { return uitest.DiffModel(d) != nil })
		tt.Frame()
		return d
	}
	for _, c := range []struct {
		ch   git.Change
		says string
	}{
		{git.Change{Kind: git.Unstaged, Code: 'M', Path: "eol.txt"}, "换行符从 CRLF 改成了 LF · 文字没有变"},
		{git.Change{Kind: git.Unstaged, Code: 'M', Path: "run.sh"}, "权限从 644 改成了 755 · 内容没有变"},
		{git.Change{Kind: git.Unstaged, Code: 'M', Path: "end.txt"}, "末尾的换行去掉了"},
		{git.Change{Kind: git.Staged, Code: 'R', Path: "new.txt", Orig: "old.txt"}, "从 old.txt 改名 · 内容没有变"},
	} {
		open(c.ch)
		mustText(t, tt, c.says)
		if shows(tt, "显示空白改动") {
			t.Errorf("%s 不是只有空白不同", c.ch.Path)
		}
	}
	open(git.Change{Kind: git.Unstaged, Code: 'M', Path: "plain.txt"})
	for _, s := range tt.Texts() {
		if strings.Contains(s, "没有变") || strings.Contains(s, "改成了") {
			t.Errorf("看得出来的改动也写了一条：%q", s)
		}
	}

	d := open(git.Change{Kind: git.Unstaged, Code: 'M', Path: "spaces.txt"})
	mustText(t, tt, "只有行首行尾的空白不同，现在没有显示")
	accessCheck(t, tt, "Diff 上面的说明")
	if n := len(uitest.DiffModel(d).Hunks()); n != 0 {
		t.Fatalf("忽略着空白还有 %d 处改动", n)
	}
	mustClick(t, tt, "显示空白改动")
	tt.Frame()
	if n := len(uitest.DiffModel(d).Hunks()); n != 1 || uitest.Layout(a).DiffTrim {
		t.Errorf("点了显示空白改动：%d 处，忽略空白 %v", n, uitest.Layout(a).DiffTrim)
	}
	if shows(tt, "显示空白改动") || tt.HasText("只有行首行尾的空白不同，现在没有显示") {
		t.Error("空白显示出来了，那一条还在")
	}

	open(git.Change{Kind: git.Untracked, Code: '?', Path: "empty.txt"})
	mustText(t, tt, "这个文件是空的")
	for _, tip := range []string{app.Tip("上一处改动", "diff.prevHunk"), app.Tip("只看改动附近", "diff.full")} {
		if _, ok := tt.Find(tip); ok {
			t.Errorf("空文件的标签条上还有 %q", tip)
		}
	}
}

// 两样不同的东西比较时名字写在各自那栏上面（右边的从中间那道线往右），统一的一栏时挨着写，状态栏上不再写一遍；
// 看一次提交时状态栏写它的标题。
func TestDiffNames(t *testing.T) {
	repo := testutil.NewRepo(t, "names")
	repo.Write("dir/a.txt", "one\ntwo\n")
	repo.Write("b.txt", "one\nthree\n")
	repo.Commit("第一次提交")
	repo.Write("dir/a.txt", "one\n2\n")
	repo.Commit("第二次提交")
	base, head := repo.Git("rev-parse", "HEAD~1"), repo.Git("rev-parse", "HEAD")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && uitest.Extra(r).Head == head })

	a.Exec("view.right") // 让出宽度，放得下两栏
	tt.Frame()
	old := git.Short(base) + " · 第一次提交"

	// 名字在哪：左边的在 diff 的左边起，右边的在中间那道线的右边
	above := func(d *docs.Doc, left, right string) {
		t.Helper()
		wait(left+" 和 "+right, func() bool { return uitest.DiffModel(d) != nil && tt.HasText(left) && tt.HasText(right) })
		tt.Frame()
		l, _ := tt.Find(left)
		ri, _ := tt.Find(right)
		if w := edViewOf(d).differ().LeftWidth(); w <= 0 || l.Y != ri.Y || ri.X-l.X != w+1 {
			t.Errorf("左边 %q 在 %v，右边 %q 在 %v，左栏宽 %v", left, l, right, ri, w)
		}
	}
	d := a.Tree().CompareFiles(filepath.Join(repo.Root, "dir/a.txt"), filepath.Join(repo.Root, "b.txt"))
	above(d, "dir/a.txt", "b.txt")
	if tt.HasText("文件 ↔ 文件") {
		t.Error("两栏上面写着名字，状态栏还写文件 ↔ 文件")
	}
	accessCheck(t, tt, "两栏上面的名字")
	a.Exec("diff.unified")
	tt.Frame()
	mustText(t, tt, "dir/a.txt")
	if w := edViewOf(d).differ().LeftWidth(); w != 0 {
		t.Errorf("统一的一栏还有左栏，宽 %v", w)
	}
	a.Exec("diff.unified")

	ch := git.Change{Kind: git.InCommit, Code: 'M', Path: "dir/a.txt", Commit: head, Parent: base, Range: true}
	above(a.Ed().OpenDiff(r, ch, true), old, "HEAD · 第二次提交")
	a.Exec("file.closeAll") // 和比较它与父提交是同一个标签
	ch.Range = false
	a.Ed().OpenDiff(r, ch, true)
	wait("提交的标题", func() bool { return tt.HasText(git.Short(head) + " · 第二次提交") })
	if tt.HasText(old) {
		t.Error("看一次提交时两栏上面不写名字")
	}
}

// 冲突两边的名字：合并是检出的分支和合进来的分支；变基时 HEAD 那边是上游，另一边是正在重放的提交。
func TestConflictNames(t *testing.T) {
	merge := testutil.ConflictRepo(t, "merge", "c.txt", "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	rebase := testutil.RebaseRepo(t, "rebase")
	a, _, wait := newUI(t, testutil.Workspace(t, merge.Root, rebase.Root), "")
	a.Repos().RefreshAll(app.WhyManual)
	for i, want := range [][2]string{{"main", "feature"}, {"main", git.Short(rebase.Git("rev-parse", "topic~1")) + " · topic one"}} {
		r := uitest.Repos(a)[i]
		wait(uitest.RepoName(r), func() bool { return uitest.Idle(r)() && uitest.Extra(r).Ongoing != git.NoOp })
		if head, in := conflictNames(r); head != want[0] || in != want[1] {
			t.Errorf("%s：%q ↔ %q，应为 %q ↔ %q", uitest.RepoName(r), head, in, want[0], want[1])
		}
	}
}
