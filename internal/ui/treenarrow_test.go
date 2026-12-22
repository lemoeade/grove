package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 侧栏多窄，页签那一行的按钮都在侧栏里面、和页签隔开至少 8（挨着就像又一个页签）；摆不开的收进"更多"，一个不少。文件、Git 两页，一个和几个仓库都看。
func TestPageToolsNarrow(t *testing.T) {
	i18n.Set("en") // 英文的字长
	defer i18n.Set("")
	repo := testutil.NewRepo(t, "workbench-project")
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	other := testutil.NewRepo(t, "workbench-second")
	other.Write("b.txt", "b\n")
	other.Commit("base")
	files := []string{"新建文件…", "新建文件夹…", "定位当前文件", "收起所有目录"}
	rare := []string{"添加仓库…", "重新读取所有仓库的 git 状态", "显示被忽略的文件"}
	for _, c := range []struct {
		what, ws, mode string
		row, rare      []string // 从左到右；rare 一直在"更多"里
	}{
		{"文件，一个仓库", testutil.Workspace(t, repo.Root), workspace.ModeFiles, files, rare},
		{"文件，几个仓库", testutil.Workspace(t, repo.Root, other.Root), workspace.ModeFiles, files, rare},
		{"Git，一个仓库", testutil.Workspace(t, repo.Root), workspace.ModeGit, []string{"重新读取所有仓库的 git 状态"}, nil},
		{"Git，几个仓库", testutil.Workspace(t, repo.Root, other.Root), workspace.ModeGit, []string{"收起所有仓库", "全部抓取", "重新读取所有仓库的 git 状态"}, nil},
	} {
		t.Run(c.what, func(t *testing.T) {
			a, tt, wait := newUI(t, c.ws, "")
			a.Ed().ShowSidebar(c.mode)
			for _, r := range uitest.Repos(a) {
				a.Repos().RefreshRepo(r, app.WhyManual)
				wait("状态", uitest.Idle(r))
			}
			a.Git().SetAllGitOpen(true) // 没有改动的仓库本来收着，第一个按钮是"展开"
			tt.Move(700, 400)           // 不用指针进来
			for _, w := range []float32{160, 180, 200, 210, 220, 230, 240, 260, 280, 360, 500} {
				uitest.Layout(a).SidebarW = w
				for range 3 {
					tt.Frame()
				}
				slots := pageToolSlots(w + grabW)
				shown, menu := c.row, c.rare
				if len(shown) > slots || len(menu) > 0 && len(shown) == slots {
					shown, menu = c.row[:slots-1], append(slices.Clone(c.row[slots-1:]), c.rare...)
				}
				left := float32(pageRowPad + pageTabsW + 8)
				names := slices.Clone(shown)
				if len(menu) > 0 {
					names = append(names, "更多")
				}
				for _, name := range names {
					b, ok := tt.Find(i18n.T(name))
					if !ok {
						t.Fatalf("%.0f 宽：没有 %q", w, name)
					}
					if b.X < left-0.5 || b.X+b.W > w+grabW-pageRowPad+0.5 || b.W != midToolSize {
						t.Errorf("%.0f 宽：%q 在 %.1f–%.1f，左边的到 %.1f", w, name, b.X, b.X+b.W, left)
					}
					left = b.X + b.W
				}
				if left != w+grabW-pageRowPad {
					t.Errorf("%.0f 宽：最后一个按钮到 %.1f，应该到 %.1f", w, left, w+grabW-pageRowPad)
				}
				if len(menu) == 0 {
					continue
				}
				if err := tt.Click(i18n.T("更多")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				var want []string
				for _, name := range menu {
					want = append(want, i18n.T(name))
				}
				if got := shownMenu(t, tt); !slices.Equal(got, want) {
					t.Errorf("%.0f 宽：更多里是 %q，应该是 %q", w, got, want)
				}
				tt.Key(0, wui.KeyEscape)
				tt.Frame()
			}
		})
	}
}
