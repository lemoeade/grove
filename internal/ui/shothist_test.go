package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"
	lhist "github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestScreenshotHistory 是右栏历史的截图（WORKBENCH_SHOT=目录 时才跑），两种风格、浅色深色各一套：
//
//	hist-graph    提交图，展开一个提交，指针停在一行上
//	hist-compare  一个提交和 HEAD 比较，展开着
//	hist-all      所有仓库
//	hist-local    一个文件的历史，混着两条本地的
//	hist-path     本地历史的路径模式
func TestScreenshotHistory(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	for _, look := range []string{"grove", ""} {
		repo := graphRepo(t)
		other := testutil.NewRepo(t, "other")
		other.Write("x.txt", "x\n")
		other.CommitAt("feat: 别的仓库\n\n说明第一段。\n\n- 一\n- 二\n- 三\n\nCo-Authored-By: Claude <noreply@anthropic.com>", time.Now().Add(-time.Hour))
		repo.Write("a.txt", "改\n")
		a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root, other.Root), "")
		uitest.Settings(a).Look = look
		if look == "" {
			look = "vscode"
		}
		tt.SetScale(2)
		tt.SetSize(1100, 620)
		uitest.Layout(a).RightW = 400
		if !uitest.RightBar(a) {
			a.Exec("view.right")
		}
		r := uitest.Repos(a)[0]
		for _, x := range uitest.Repos(a) {
			a.Repos().RefreshRepo(x, app.WhyManual)
			wait("git status", uitest.Idle(x))
		}
		h := app.HistOf(r)
		ready := func(what string) {
			t.Helper()
			wait(what, func() bool { return uitest.HistReady(h) && !uitest.FilesLoading(h) })
			tt.Frame()
		}
		shot := func(name string) {
			t.Helper()
			for _, dark := range []bool{false, true} {
				tt.SetDark(dark)
				tt.Frame()
				tt.Frame()
				mode := "-light.png"
				if dark {
					mode = "-dark.png"
				}
				writeShot(t, tt, dir, name+"-"+look+mode)
			}
		}
		a.Hist().ToggleHistBranches()
		ready("历史")
		mustClickTitle(t, tt, "登录校验")
		ready("展开")
		x, y, err := rowCenter(tt, "加 README")
		if err != nil {
			t.Fatal(err)
		}
		tt.Move(x, y)
		shot("hist-graph")

		cs := uitest.Commits(h)
		a.Hist().CompareCommits(r, cs[4], cs[1])
		wait("比较", func() bool { return !uitest.CompareLoading(h) && tt.HasText("login.txt") && tt.HasText("search.txt") })
		shot("hist-compare")
		a.Hist().ClearCompare(r)

		a.Hist().SetHistAll(true)
		wait("所有仓库", func() bool { return a.Hist().AllHistDone() && !a.Hist().AllHistLoading() })
		mustClickTitle(t, tt, "feat: 别的仓库")
		ready("展开")
		wait("文件", func() bool { return !uitest.FilesLoading(app.HistOf(uitest.Repos(a)[1])) })
		shot("hist-all")
		a.Hist().SetHistAll(false)

		abs := filepath.Join(repo.Root, "a.txt")
		s := a.Hist().LocalHist()
		for i, body := range []string{"一\n", "二\n"} {
			at := time.Now().Add(-time.Duration(40-i*30) * time.Minute)
			s.Now = func() time.Time { return at }
			if _, _, err := s.Record(abs, []byte(body), lhist.WhySave); err != nil {
				t.Fatal(err)
			}
		}
		s.Now = nil
		a.Hist().ShowLocalHistory(abs)
		wait("文件历史", func() bool { return uitest.HistReady(h) && len(uitest.LocalEntries(h)) == 2 })
		shot("hist-local")
		out := filepath.Join(t.TempDir(), "notes.txt")
		if _, _, err := s.Record(out, []byte("x\n"), lhist.WhySave); err != nil {
			t.Fatal(err)
		}
		a.Hist().ShowLocalHistory(out)
		wait("路径模式", func() bool { return tt.HasText("本地历史 · notes.txt") })
		shot("hist-path")
	}
}
