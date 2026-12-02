package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// "打开文件…"、终端里点路径（OpenPath）：仓库里名字以 .. 开头的文件（...md、..notes/x.txt）还是这个仓库的文件，
// 和从文件树打开的是同一个标签（以前按 ".." 前缀当成仓库外的，另开一份、没有改动条、保存了 Git 面板不刷新）；
// 真在仓库外面的（上一级目录里的）不挂仓库。
func TestOpenPathDotDotNames(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	if err := os.MkdirAll(filepath.Join(root, "..notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"...md", "..notes/x.txt"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d := a.Ed().OpenPath(filepath.Join(root, filepath.FromSlash(rel)))
		if d.Root != r.Root || d.Rel != rel {
			t.Errorf("%s：Root %q Rel %q，该是仓库里的文件", rel, d.Root, d.Rel)
		}
		if again := a.Ed().OpenFile(r, rel, true); again != d {
			t.Errorf("%s：从文件树再打开是另一个标签", rel)
		}
	}
	outside := filepath.Join(filepath.Dir(root), "..out.txt")
	if err := os.WriteFile(outside, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(outside) })
	if d := a.Ed().OpenPath(outside); d.Root != "" {
		t.Errorf("仓库外的文件挂上了仓库 %q", d.Root)
	}
	wait("读完", func() bool {
		for _, d := range a.Ed().AllDocs() {
			if d.Loading {
				return false
			}
		}
		return true
	})
}
