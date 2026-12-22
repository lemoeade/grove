package ui

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"

	wui "github.com/egoist/mygo/ui"
)

// 侧栏四页（文件、搜索、Git、大纲）是一套线（widgets.go 的 sideArrowX、sideRowX、sidePadR）：最外一层的三角画在 6 起的那一格正中，它的字从 28 起，
// 右边看得见的东西离侧栏的右边 8。量的是画出来的墨迹，不是布局写的数：按钮、个数里面还有自己的一圈，写对了也可能看着不齐。
func TestSideLines(t *testing.T) {
	repo := testutil.NewRepo(t, "lines")
	repo.Write("dir/a.go", "package dir\n")
	repo.Write("z.md", "# 光标在这一节（标题栏的位置里有它）\n\n# Top\n\n## Beta\n\ntext\n")
	repo.Commit("base")
	origin := t.TempDir()
	repo.Git("init", "--bare", "-q", origin)
	repo.Git("remote", "add", "origin", origin)
	repo.Git("push", "-q", "-u", "origin", "HEAD")
	repo.Write("ahead.txt", "x\n")
	repo.Commit("ahead") // 段头上有推送按钮和 1
	repo.Write("dir/a.go", "package dir // 改过\n")
	other := testutil.NewRepo(t, "second")
	other.Write("b.txt", "b\n")
	other.Commit("base")
	other.Write("b.txt", "bb\n")

	const scale = 2
	// near 是 got 和 want 差不过 tol（字形、图标自己左右各留一点）。
	near := func(got, want, tol float32) bool { return got >= want-tol && got <= want+tol }

	for _, c := range []struct{ what, ws string }{
		{"一个仓库", testutil.Workspace(t, repo.Root)},
		{"两个仓库", testutil.Workspace(t, repo.Root, other.Root)},
	} {
		t.Run(c.what, func(t *testing.T) {
			a, tt, wait := newUI(t, c.ws, "")
			tt.SetScale(scale)
			r := uitest.Repos(a)[0]
			for _, r := range uitest.Repos(a) {
				a.Repos().RefreshRepo(r, app.WhyManual)
				wait("状态", uitest.Idle(r))
			}
			many := len(uitest.Repos(a)) > 1
			edge := uitest.Layout(a).SidebarW + grabW
			// runs 是名字为 name 那一行（整行宽）从左到右的墨迹
			runs := func(name string) (out []inkRun, row wui.Rect) {
				t.Helper()
				tt.Move(900, 400)
				tt.Frame()
				tt.Frame()
				b, ok := tt.Find(name)
				if !ok {
					t.Fatalf("没有 %q：%q", name, tt.Texts())
				}
				row = wui.Rect{X: 1, Y: b.Y + 1, W: edge - 2, H: b.H - 2}
				img := tt.Image()
				bg := img.RGBAAt(int(2*scale), int((row.Y+row.H/2)*scale))
				return dropGuides(inkRunsOver(img, row, scale, bg, 3, 60), scale), b
			}
			x0 := func(r inkRun) float32 { return float32(r.x0) / scale }
			x1 := func(r inkRun) float32 { return float32(r.x1+1) / scale }
			// head 查最外一层有三角的一行：三角在那一格正中，字从 sideRowX 起，是图标的（icon）在那里起的一格正中；right 是右边那个
			// 东西的字离它自己的边多远（胶囊里左右各空一截），0 是右边没有东西。
			head := func(name string, icon bool, right float32) {
				t.Helper()
				rs, _ := runs(name)
				if len(rs) < 2 {
					t.Fatalf("%s 那行的墨迹只有 %v", name, rs)
				}
				if mid := (x0(rs[0]) + x1(rs[0])) / 2; !near(mid, sideArrowX+8, 1) {
					t.Errorf("%s 的三角在 %.1f–%.1f，正中应是 %v", name, x0(rs[0]), x1(rs[0]), sideArrowX+8)
				}
				if l, mid := x0(rs[1]), (x0(rs[1])+x1(rs[1]))/2; icon && !near(mid, sideRowX+8, 1) {
					t.Errorf("%s 的图标在 %.1f–%.1f，正中应是 %v", name, l, x1(rs[1]), sideRowX+8)
				} else if !icon && !near(l, sideRowX+1, 2) {
					t.Errorf("%s 的字从 %.1f 起，应是 %v", name, l, sideRowX)
				}
				if last := x1(rs[len(rs)-1]); right > 0 && !near(last, edge-sidePadR-right, 1.5) {
					t.Errorf("%s 右边的东西到 %.1f，应到 %.1f", name, last, edge-sidePadR-right)
				}
			}
			// tools 查页签那一行：第一个页签的图标和最后一个按钮的图标离两边一样远
			tools := func(page, last string) {
				t.Helper()
				b, ok := tt.Find(last)
				if !ok {
					t.Fatalf("%s 页没有 %q：%q", page, last, tt.Texts())
				}
				img := tt.Image()
				rs := inkRunsOver(img, b, scale, img.RGBAAt(int((b.X+1)*scale), int((b.Y+1)*scale)), 6, 60)
				if len(rs) != 1 || !near(x1(rs[0]), edge-sidePadR-1, 2) {
					t.Errorf("%s 页最后一个按钮的图标是 %v，应到 %.1f", page, rs, edge-sidePadR)
				}
			}

			a.Ed().ShowSidebar(workspace.ModeFiles)
			for _, r := range uitest.Repos(a) {
				a.Tree().EnsureFiles(r)
			}
			wait("文件树", func() bool { return uitest.Files(r).Loaded })
			if many {
				head("lines（仓库）", false, 7)
			} else {
				head("dir", true, 0)
				rs, _ := runs("z.md") // 没有三角：让出那一格，图标在下一格（16 见方）正中
				if mid := (x0(rs[0]) + x1(rs[0])) / 2; !near(mid, sideRowX+8, 1) {
					t.Errorf("z.md 的图标在 %.1f–%.1f，正中应是 %v", x0(rs[0]), x1(rs[0]), sideRowX+8)
				}
			}
			tools("文件", "更多")

			a.Ed().ShowSidebar(workspace.ModeGit)
			tt.Frame()
			if many {
				a.Git().SetAllGitOpen(true)
				tt.Frame()
				head("lines", false, 0.5) // 推送按钮上的 1
			} else {
				head("改动", false, 0)
			}
			tools("Git", "重新读取所有仓库的 git 状态")

			d := a.Ed().OpenFile(r, "z.md", true)
			wait("读好 z.md", func() bool { tt.Frame(); return uitest.Ready(d) })
			a.Ed().ShowSidebar(workspace.ModeOutline)
			wait("大纲", func() bool { tt.Frame(); return shows(tt, "收起所有符号") })
			head("Top", true, 0)
			tools("大纲", "收起所有符号")

			a.Ed().ShowSidebar(workspace.ModeSearch)
			uitest.SetSearchText(a, "package")
			a.Search().SearchNow()
			wait("搜完", func() bool { tt.Frame(); return uitest.SearchDone(a) && len(uitest.SearchRows(a)) == 2 })
			file := "结果文件 dir/a.go"
			if many {
				file = "结果文件 lines/dir/a.go"
			}
			head(file, true, 7) // 右边是处数的胶囊
			if rs, _ := runs(strings.Replace(file, "文件", "", 1) + ":1:1"); !near(x1(rs[0]), sideRowX+21, 2) {
				t.Errorf("一处的行号到 %.1f，应右对齐到 %v（三位数字宽）", x1(rs[0]), sideRowX+21)
			}
			tools("搜索", "重新搜索")
		})
	}
}
