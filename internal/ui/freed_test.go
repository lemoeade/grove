package ui

import (
	"fmt"
	"runtime"
	"slices"
	"testing"
	"weak"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 关掉的标签、换掉的工作区从内存里放掉：窗口里别的东西（拖动源的登记，见 dragFrom）不能拽着整份文档和整棵文件树。
func TestClosedFreed(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	other := testutil.NewRepo(t, "other")
	other.Write("a.go", "package a\n")
	other.Commit("a")
	const n = 6
	for i := range n {
		alpha.Write(fmt.Sprintf("f%d.go", i), "package a\n\nfunc F() {}\n")
	}
	alpha.Commit("files")
	alpha.Write("f0.go", "package a\n\nfunc G() {}\n")
	a, tt, wait := newUI(t, ws, "")
	uitest.SetBottomBar(a, false)
	a.Repos().RefreshAll(app.WhyManual)
	wait("读完", uitest.AllLoaded(a))
	r := uitest.Repos(a)[0]

	var closed []weak.Pointer[docs.Doc]
	open := func(fn func() *docs.Doc, ready func(d *docs.Doc) bool) { // d 只在这里，不留在测试的栈上
		d := fn()
		wait("读好", func() bool { return ready(d) })
		tt.Frame()
		closed = append(closed, weak.Make(d))
	}
	for i := range n {
		open(func() *docs.Doc { return a.Ed().OpenFile(r, fmt.Sprintf("f%d.go", i), true) }, uitest.Ready)
	}
	open(func() *docs.Doc { return a.Ed().OpenDiff(r, uitest.Status(r).Changes[0], true) }, func(d *docs.Doc) bool { return uitest.DiffNew(d) != nil })
	a.Ed().CloseOthers(nil)
	wait("关掉的标签放掉", func() bool {
		runtime.GC()
		for _, w := range closed {
			if w.Value() != nil {
				return false
			}
		}
		return true
	})

	wait("shell 闲下来", func() bool { // 收起底栏之前起的那个；刚起的算"可能有命令在跑"，换工作区会先问
		for _, r := range uitest.Repos(a) {
			for _, tab := range uitest.TermTabs(r) {
				if slices.ContainsFunc(tab.Panes(), func(p *app.TermPane) bool { return p.Job() != "" }) {
					return false
				}
			}
		}
		return true
	})
	old := weak.Make(a.Ws)
	a.Space().OpenWorkspace(testutil.Workspace(t, other.Root))
	wait("换工作区", uitest.AllLoaded(a))
	wait("换掉的工作区放掉", func() bool { runtime.GC(); return old.Value() == nil })
}
