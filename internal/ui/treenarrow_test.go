package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 侧栏多窄，指针进来时头上那一行的名字都还看得见，按钮都在侧栏里面；摆不开的收进"更多"，一个不少。
func TestTreeHeadNarrow(t *testing.T) {
	i18n.Set("en") // 英文的字长
	defer i18n.Set("")
	const name = "workbench-project"
	repo := testutil.NewRepo(t, name)
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	wt := filepath.Join(t.TempDir(), "workbench-side-tree")
	repo.Git("worktree", "add", "-q", "-b", "side", wt)
	broken := testutil.NewRepo(t, "workbench-broken")
	broken.Write("a.txt", "a\n")
	broken.Commit("base")
	if err := os.WriteFile(filepath.Join(broken.Root, ".git", "index"), []byte(strings.Repeat("garbage ", 5)), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		what, ws, name string
		full           float32 // 从多宽起按钮全摆出来
		least          float32 // 名字最少留多宽
	}{
		{"一个仓库", testutil.Workspace(t, repo.Root), name, 280, 60},
		{"链接的工作树", testutil.Workspace(t, wt), "workbench-side-tree", 360, 60},
		{"读不出来", testutil.Workspace(t, broken.Root), "workbench-broken", 360, 45},
		{"几个仓库", testutil.Workspace(t, repo.Root, wt), i18n.T("仓库列表"), 280, 60},
	} {
		t.Run(c.what, func(t *testing.T) {
			a, tt, wait := newUI(t, c.ws, "")
			a.Ed().ShowSidebar(workspace.ModeFiles)
			for _, r := range uitest.Repos(a) {
				a.Repos().RefreshRepo(r, app.WhyManual)
				wait("状态", uitest.Idle(r))
			}
			newFile, more := app.Tip(i18n.T("新建文件…"), "file.new"), i18n.T("更多")
			rest := []string{app.Tip(i18n.T("新建文件夹…"), "file.newFolder"), app.Tip(i18n.T("添加仓库…"), "repo.add"),
				app.Tip(i18n.T("定位当前文件"), "file.revealCurrent"), i18n.T("收起所有目录"),
				app.Tip(i18n.T("重新读取所有仓库的 git 状态"), "git.refresh")}
			for _, w := range []float32{160, 180, 200, 230, 240, 260, 268, 280, 360, 500} {
				uitest.Layout(a).SidebarW = w
				tt.Move(700, 400)
				for range 3 {
					tt.Frame()
				}
				tt.Move(100, 300)
				for range 3 {
					tt.Frame()
				}
				got, ok := tt.Find(c.name)
				if !ok || got.W < c.least {
					t.Errorf("%.0f 宽：名字只剩 %.1f，至少要 %.0f", w, got.W, c.least)
				}
				shown := []string{newFile, more}
				if w >= c.full {
					shown = append([]string{newFile}, rest...)
				}
				if row, ok := tt.Find("workbench-side-tree"); ok && row.W < 60 { // 几个仓库时工作树那一行
					t.Errorf("%.0f 宽：工作树的名字只剩 %.1f", w, row.W)
				}
				for _, label := range append([]string{newFile, more}, rest...) {
					b, ok := tt.Find(label)
					want := slices.Contains(shown, label)
					if !want && !ok {
						continue
					}
					if ok != want {
						if w >= c.full || w < treeToolsW { // 两头之间哪种都行，下面照样要摆得开
							t.Errorf("%.0f 宽：%q 画了没有：%v", w, label, ok)
						}
						continue
					}
					if b.X < got.X+got.W-0.5 || b.X+b.W > w-4 {
						t.Errorf("%.0f 宽：%q 在 %.1f–%.1f，名字到 %.1f 为止", w, label, b.X, b.X+b.W, got.X+got.W)
					}
				}
				if t.Failed() {
					return
				}
			}

			uitest.Layout(a).SidebarW = 160
			for range 3 {
				tt.Frame()
			}
			if err := tt.Click(more); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			menu := shownMenu(t, tt)
			for _, id := range []string{"新建文件夹…", "添加仓库…", "定位当前文件", "收起所有目录", "重新读取所有仓库的 git 状态"} {
				if !slices.Contains(menu, i18n.T(id)) {
					t.Errorf("更多里没有 %q：%q", i18n.T(id), menu)
				}
			}
		})
	}
}
