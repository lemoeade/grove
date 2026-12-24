package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 挑着标签时文件改了名：还是那个标签，松开照样切过去。
func TestTabPickSurvivesRename(t *testing.T) {
	_, a, r, wait, _ := undoApp(t)
	a.Tree().LoadFiles(r)
	wait("读文件列表", func() bool { return hasFile(r, "u.txt") })
	d := a.Ed().OpenFile(r, "u.txt", true)
	a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().StepTabByUse(1)
	a.Tree().StartRename(r, "u.txt", false)
	a.Ws.Tree.Edit.Name = "v.txt"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没改成：%q", a.Ws.Tree.Edit.Err)
	}
	wait("改好", func() bool { return idle(r)() && d.Rel == "v.txt" })
	if tabs, at := a.Ed().TabPick(); at >= len(tabs) || tabs[at] != d {
		t.Fatalf("列着 %d 个，停在第 %d 个", len(tabs), at)
	}
	if a.Ed().TakeTabPick(); a.Ed().CurrentDoc() != d {
		t.Errorf("切到了 %q", a.Ed().CurrentDoc().Title)
	}
}

// 挑着标签时换了工作区：新工作区里没有在挑的，松开什么都不切。
func TestTabPickGoneWithWorkspace(t *testing.T) {
	_, a, r, _, _ := undoApp(t)
	a.Ed().OpenFile(r, "u.txt", true)
	a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().StepTabByUse(1)
	other := testutil.NewRepo(t, "other")
	a.Space().switchTo(wsTarget{path: testutil.Workspace(t, other.Root), roots: []string{other.Root}})
	if a.Ed().TakeTabPick(); a.Ed().PickingTab() || a.Ed().CurrentDoc() != nil {
		t.Error("还记着旧工作区里挑的标签")
	}
}
