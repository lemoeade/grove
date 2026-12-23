package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 列表能滚时滚动条盖在行的右边，按下先归它：行尾的按钮要整个排在它左边，从左到右哪里都点得着。
// 不能滚时按钮还在老地方（图标离右边 sidePadR）。
func TestRowButtonsClearOfBar(t *testing.T) {
	for _, n := range []int{3, 150} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			long := n > 100
			repo, other := testutil.NewRepo(t, "many"), testutil.NewRepo(t, "other")
			other.Write("a.txt", "a\n")
			other.Commit("base")
			for i := range n {
				repo.Write(fmt.Sprintf("f%03d.txt", i), "a\n")
			}
			repo.Commit("base")
			origin := t.TempDir()
			repo.Git("init", "--bare", "-q", origin)
			repo.Git("remote", "add", "origin", origin)
			repo.Git("push", "-q", "-u", "origin", "HEAD")
			repo.Write("ahead.txt", "x\n")
			repo.Commit("ahead") // 段头上有推送按钮
			for i := range n {
				repo.Write(fmt.Sprintf("f%03d.txt", i), strings.Repeat("needle\n", 2))
			}
			a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root, other.Root), "")
			r := uitest.Repos(a)[0]
			a.Exec("view.git")
			for _, r := range uitest.Repos(a) {
				a.Repos().RefreshRepo(r, app.WhyManual)
				wait("读状态", uitest.Idle(r))
			}
			if got := uitest.Status(r).Unstaged; got != n {
				t.Fatalf("有 %d 项改动，应是 %d", got, n)
			}
			edge := uitest.Layout(a).SidebarW + grabW
			bar := float32(grabW) + 10

			// at 是按钮 name 在哪；long 时它的右边要在滚动条左边，不然离右边 short
			at := func(name string, short float32) (x0, x1, y float32) {
				t.Helper()
				b, ok := tt.Find(name)
				if !ok {
					t.Fatalf("没有 %q：%q", name, tt.Texts())
				}
				want := short
				if long {
					want = bar
				}
				if got := edge - b.X - b.W; got < want-0.1 || got > want+0.1 {
					t.Errorf("%q 离侧栏的右边 %.1f，应是 %.1f", name, got, want)
				}
				return b.X, b.X + b.W, b.Y + b.H/2
			}

			const out = sidePadR - (rowToolSize-iconRow+1)/2 // 小按钮伸到图标外面的那点
			for _, c := range []struct{ row, button string }{
				{"收起 改动", i18n.T("暂存所有未暂存的改动")},
				{"f001.txt", i18n.T("暂存")},
			} {
				hoverOn(t, tt, c.row)
				x0, x1, y := at(c.button, out)
				for _, x := range []float32{x0 + 1, (x0 + x1) / 2, x1 - 3} { // 短的时候最右边 2 点在拖条底下
					hoverOn(t, tt, c.row)
					tt.ClickAt(x, y)
					wait(fmt.Sprintf("点 %q 的 %.0f–%.0f 里的 %.0f：暂存", c.button, x0, x1, x), func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged > 0 })
					a.Exec("git.unstageAll")
					wait("取消暂存", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 })
					tt.Frame()
				}
			}
			at(i18n.Tf("推送 %s", "many"), sidePadR-syncPad)
			a.Ed().ShowSidebar(workspace.ModeFiles) // 切走再回来：列表重建，滚到哪是记着的
			tt.Frame()
			a.Exec("view.git")
			tt.Frame()
			hoverOn(t, tt, "f001.txt")
			at(i18n.T("暂存"), out)

			a.Ed().ShowSidebar(workspace.ModeSearch)
			uitest.SetSearchText(a, "needle")
			a.Search().SearchNow()
			wait("搜完", func() bool { tt.Frame(); return uitest.SearchDone(a) && len(uitest.SearchRows(a)) == 3*n })
			hoverOn(t, tt, i18n.Tf("结果 %s:%s:%s", "many/f000.txt", "1", "1"))
			at(i18n.T("排除"), out)
			before := len(uitest.SearchRows(a))
			if err := tt.Click(i18n.T("排除")); err != nil {
				t.Fatal(err)
			}
			wait("排除一处", func() bool { return len(uitest.SearchRows(a)) == before-1 })
		})
	}
}
