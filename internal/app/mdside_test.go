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
