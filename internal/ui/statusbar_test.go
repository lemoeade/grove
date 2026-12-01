package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 窄窗口（最小 960 宽再放大到 175% / 200%）：状态栏右边的几项不再挤出右缘，未保存和缩放还看得见，
// 先省掉的是大小、编码、换行、缩进这些次要的。
func TestStatusBarNarrow(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, ws, t.TempDir())
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "main.go", true)
	wait("main.go 读好", func() bool { return uitest.Ready(d) })
	tt.Frame()
	mustClick(t, tt, "编辑 main.go")
	uitest.Select(d, 2, 0)
	tt.Type("x")
	tt.Frame()
	for _, z := range []int{100, 150, 175, 200, 250, 300} {
		tt.SetSize(960, 600)
		a.Prefs().SetZoom(z)
		tt.Frame()
		tt.Frame()
		const w = 960 // Find 给的是窗口里的点（缩放后）
		// Texts 里有标签的项给的是标签：编码 / 语言那项在不在、光标位置写成 行:列 时标签还是全的
		if full := z < 150; tt.HasText("编码 UTF-8") != full {
			t.Errorf("%d%%：编码那项 %v（要 %v）", z, tt.HasText("编码 UTF-8"), full)
		}
		if tight := z >= 200; tt.HasText("语言 Go") == tight {
			t.Errorf("%d%%：语言那项 %v（要 %v）", z, tt.HasText("语言 Go"), !tight)
		}
		if _, ok := tt.Find("行 1，列 2"); !ok {
			t.Errorf("%d%%：光标位置没有标签；texts=%q", z, tt.Texts())
		}
		for _, s := range []string{"未保存 · ⌘S", "界面缩放 " + itoa(z) + "%"} {
			if s == "界面缩放 100%" {
				continue // 100% 时没有缩放那项
			}
			b, ok := tt.Find(s)
			if !ok {
				t.Errorf("%d%%：找不到 %q；texts=%q", z, s, tt.Texts())
				continue
			}
			if b.X+b.W > w+0.5 || b.W <= 0 {
				t.Errorf("%d%%：%q 在 %+v，挤出了右缘 %v", z, s, b, w)
			}
		}
	}
}
