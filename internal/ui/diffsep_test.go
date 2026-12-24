package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 新文件只有一边有内容：选着并排也画成一栏（统一），并排 / 统一、只看改动附近的按钮灰着；有两边的照旧并排。
// 状态栏写"新文件" / "删掉的文件"（在哪、比的是哪两边在悬停提示里）。
func TestOneSidedDiff(t *testing.T) {
	repo := testutil.NewRepo(t, "onesided")
	repo.Write("a.txt", "一\n")
	repo.Write("gone.txt", "没了\n")
	repo.Commit("初始")
	if err := os.Remove(filepath.Join(repo.Root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	repo.Write("a.txt", "二\n")
	repo.Write("new.txt", "新\n")
	repo.Git("add", "-N", "new.txt")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))

	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'A', Path: "new.txt"}, true)
	wait("new.txt 的 diff", func() bool {
		d := diffDoc(a, "")
		return d != nil && uitest.DiffModel(d) != nil && uitest.Rel(d) == "new.txt"
	})
	tt.Frame()
	if !uitest.DiffUnified(diffDoc(a, "")) {
		t.Errorf("新文件应只画一栏（统一）")
	}
	mustText(t, tt, "只有一边有内容，只显示一栏")
	mustText(t, tt, "整个文件都是改动，没有可折的行")
	if a.CanRun(app.Find("diff.full")) || a.CanRun(app.Find("diff.unified")) {
		t.Error("新文件上“只看改动附近”“统一 diff”应灰着")
	}
	mustText(t, tt, "新文件") // 状态栏右端

	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'D', Path: "gone.txt"}, true)
	wait("gone.txt 的 diff", func() bool {
		d := diffDoc(a, "")
		return d != nil && uitest.DiffModel(d) != nil && uitest.Rel(d) == "gone.txt"
	})
	tt.Frame()
	mustText(t, tt, "删掉的文件")

	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "a.txt"}, true)
	wait("a.txt 的 diff", func() bool {
		d := diffDoc(a, "")
		return d != nil && uitest.DiffModel(d) != nil && uitest.Rel(d) == "a.txt"
	})
	tt.Frame()
	if uitest.DiffUnified(diffDoc(a, "")) {
		t.Errorf("两边都有内容的照旧并排")
	}
	if tt.HasText("只有一边有内容，只显示一栏") || tt.HasText("整个文件都是改动，没有可折的行") || !a.CanRun(app.Find("diff.full")) {
		t.Error("两边都有内容时并排 / 统一、只看改动附近的按钮应能点")
	}
}
