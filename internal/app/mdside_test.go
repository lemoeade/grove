package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// 关掉源文件时跟着它的并排预览一起关。源文件那组关空了收起来以后只剩一组，AllDocs 就是 Editor.Docs 本身：
// 边走边关会走到 slices.Delete 清掉的那一格（nil）上。预览后面还有别的标签时原来会崩。
func TestCloseSourceWithSidePreview(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	t.Cleanup(func() {
		wait("都读完", func() bool {
			return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
		})
	})

	readme := a.Ed().OpenFile(r, "README.md", true)
	wait("README 读完", func() bool { return !readme.Loading })
	left := a.Ws.Editor.Grp
	a.Ed().ToggleSidePreview()
	pv := a.Ed().SidePreviewOf(readme)
	if pv == nil || !a.Ed().Split() || a.Ws.Editor.Grp != left {
		t.Fatalf("旁边该开出预览、键盘留在源文件：%q", groupTitles(a))
	}
	// 预览那一组再开一个文件：[预览, b.txt]
	a.Ed().FocusGroup(a.Ed().GroupOf(pv))
	b := a.Ed().OpenFile(r, "b.txt", true)
	if got := groupTitles(a); len(got) != 2 || len(got[1]) != 2 || got[1][1] != "b.txt" {
		t.Fatalf("预览那组：%q", got)
	}
	a.Ed().FocusGroup(left)

	a.Ed().RemoveDoc(readme)
	if got := a.Ed().AllDocs(); len(got) != 1 || got[0] != b || a.Ed().Split() || a.Ed().CurrentDoc() != b {
		t.Fatalf("源文件关了：预览跟着关，只剩 b.txt：%q", groupTitles(a))
	}
}

// 并排预览跟着换到别的 Markdown 标签以后还是同一个标签：‹ 退得回它，⌃Tab 的顺序里它也在原来的位置。
func TestSidePreviewFollowKeepsPlace(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, name := range []string{"guide.md", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("# x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	open := func(name string) *docs.Doc {
		d := a.Ed().OpenFile(r, name, true)
		wait(name+" 读完", func() bool { return !d.Loading })
		return d
	}
	readme := open("README.md")
	left := a.Ws.Editor.Grp
	a.Ed().ToggleSidePreview()
	pv := a.Ed().SidePreviewOf(readme)
	a.Ed().FocusGroup(a.Ed().GroupOf(pv))
	open("b.txt")
	open("c.txt")
	a.Ed().SelectDoc(slices.Index(a.Ws.Editor.Docs, pv)) // 预览是右边那组最近用的
	a.Ed().FocusGroup(left)
	guide := open("guide.md")
	if !a.Ed().FollowSidePreview(pv) || pv.Side.Source != guide {
		t.Fatal("预览没跟过去")
	}
	a.Ed().Back() // 换到左边那组时站着的 README
	a.Ed().Back()
	if cur := a.Ed().CurrentDoc(); cur != pv {
		t.Errorf("退回去该是预览，是 %q", cur.Title)
	}
	a.Ed().FocusGroup(a.Ed().GroupOf(pv))
	a.Ed().SelectDoc(slices.IndexFunc(a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Title == "b.txt" }))
	if o := a.Ed().TabsByUse(); a.Ws.Editor.Docs[o[1]] != pv {
		t.Errorf("上一个用过的该是预览，是 %q", a.Ws.Editor.Docs[o[1]].Title)
	}
}
