package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 窄右栏（300）：上周的行尾只写星期几；别的分支的胶囊只写名字最后一段；仓库名写不全时头部不写分支名
// （宽了才写）；展开的提交里两个同名文件的目录省掉中间、留下能分开它们的最后一级。
// 展开第二个不收第一个；收起再展开读过的提交时文件马上就在。HIST_NARROW_PNG=<目录> 时存一张截图看。
func TestHistNarrow(t *testing.T) {
	repo := testutil.NewRepo(t, "cppt-platform-workbench-proto")
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.Local)
	monday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	lastWeek := monday.AddDate(0, 0, -5) // 上周三
	repo.Write("a.txt", "0\n")
	repo.CommitAt("docs: 初始提交", lastWeek.Add(-time.Hour))
	repo.Write("a.txt", "1\n")
	repo.CommitAt("docs: 同步成就徽章的说明和截图", lastWeek)
	repo.Git("branch", "codex/achievement-badges")
	repo.Write(".agents/skills/app-portal/SKILL.md", "a\n")
	repo.Write(".agents/skills/cppt-reports/SKILL.md", "b\n")
	repo.CommitAt("docs: 1115", today)

	a, tt, wait, r := histUI(t, repo, 3, testutil.NewRepo(t, "other").Root) // 只有一个仓库时头部不写仓库名和分支
	const winW = 1100
	tt.SetSize(winW, 600)
	tt.SetScale(2)
	frames := func() {
		for range 3 {
			tt.Frame()
		}
	}
	// 头部的分支名：右栏里、列表上面那一条（标题栏的分支胶囊也写着 main，在右栏左边之外或更上面）
	headBranch := func() bool {
		for _, n := range accessTree(t, tt) {
			if n.Label == "main" && n.X > float64(winW-uitest.Layout(a).RightW) && n.Y > 40 && n.Y < 40+histHeadH {
				return true
			}
		}
		return false
	}
	uitest.Layout(a).RightW = 600
	frames()
	if !headBranch() {
		t.Fatalf("宽右栏头部没写分支名；texts=%q", tt.Texts())
	}

	uitest.Layout(a).RightW = histNarrow
	frames()
	if headBranch() {
		t.Error("窄右栏仓库名都写不全，头部还写着分支名")
	}
	if tt.HasText("codex/achievement-badges") || !tt.HasText("achievement-badges") {
		t.Errorf("窄右栏的分支胶囊该只写最后一段；texts=%q", tt.Texts())
	}
	ci := 1
	if uitest.Commits(app.HistOf(r))[ci].Subject != "docs: 同步成就徽章的说明和截图" {
		t.Fatalf("第二个提交是 %q", uitest.Commits(app.HistOf(r))[ci].Subject)
	}
	if when := rowWhen(uitest.Commits(app.HistOf(r))[ci].Date, true, time.Now()); !tt.HasText(when) || when != rowWhen(lastWeek, true, time.Now()) {
		t.Errorf("上周的行尾该是 %q；texts=%q", rowWhen(lastWeek, true, time.Now()), tt.Texts())
	}

	mustClickRow(t, tt, "docs: 1115")
	wait("展开", func() bool {
		return uitest.ExpandedCommit(app.HistOf(r)) != "" && uitest.FilesFor(app.HistOf(r)) == uitest.ExpandedCommit(app.HistOf(r)) && !uitest.FilesLoading(app.HistOf(r))
	})
	frames()
	for _, d := range []string{"app-portal", "cppt-reports"} {
		if !tt.HasText(".agents/…/"+d) && !tt.HasText("…/"+d) {
			t.Errorf("目录没省掉中间、留下 %s；texts=%q", d, tt.Texts())
		}
	}
	// 再展开一个：前一个照旧开着
	mustClickRow(t, tt, "docs: 同步成就徽章的说明和截图")
	wait("展开第二个", func() bool {
		return !uitest.FilesLoading(app.HistOf(r)) && uitest.FilesFor(app.HistOf(r)) == uitest.ExpandedCommit(app.HistOf(r))
	})
	if len(uitest.OpenCommits(app.HistOf(r))) != 2 {
		t.Errorf("展开第二个把第一个收起了：%v", uitest.OpenCommits(app.HistOf(r)))
	}
	// 收起再展开：读过的文件从缓存拿，点下去这一帧就排好，不再转圈、不再写"读取文件…"
	mustClickTitle(t, tt, "docs: 1115")
	if uitest.OpenCommits(app.HistOf(r))[uitest.Commits(app.HistOf(r))[0].Hash] {
		t.Fatal("点开着的提交的标题没收起")
	}
	mustClickTitle(t, tt, "docs: 1115")
	if uitest.FilesLoading(app.HistOf(r)) || uitest.FilesFor(app.HistOf(r)) != uitest.ExpandedCommit(app.HistOf(r)) || len(uitest.CommitFiles(app.HistOf(r))) != 2 {
		t.Errorf("切回读过的提交还要再读：loading=%v files=%d", uitest.FilesLoading(app.HistOf(r)), len(uitest.CommitFiles(app.HistOf(r))))
	}
	if dir := os.Getenv("HIST_NARROW_PNG"); dir != "" {
		savePNG(t, filepath.Join(dir, "hist-narrow.png"), tt.Image())
	}
}

// 默认宽的右栏里，一个提交上有两个分支：写不下两个名字时只画第一个，另一个算进 +1；不能是两个只有图标的空胶囊。
// 栏再窄，画出来的那个胶囊里也看得见名字，行尾的时间不挤到外面去；没推送的（多一个箭头）、所有仓库那一页也是。
func TestHistChipsKeepNames(t *testing.T) {
	repo := testutil.NewRepo(t, "api-server")
	repo.Git("remote", "add", "origin", "https://example.invalid/x.git") // 有远程，提交算没推送的
	repo.Write("a.txt", "0\n")
	repo.Commit("Document api-server deployment")
	repo.Git("branch", "feature/session-expiry-handling")
	a, tt, _, _ := histUI(t, repo, 1)
	tt.SetSize(1440, 600)
	now := rowWhen(time.Now(), true, time.Now())
	for i, w := range []float32{histNarrow, 320, histRoomy, 460, 700, histNarrow, 320, histRoomy, 460, 700} {
		if i == 5 {
			a.Hist().SetHistAll(true)
		}
		uitest.Layout(a).RightW = w
		for range 3 {
			tt.Frame()
		}
		chips := map[string]float64{} // 右栏里提交那一行上的名字 → 画了多宽
		var more, when bool
		for _, n := range accessTree(t, tt) {
			if n.X < float64(1440-w) || n.Y < 40+histHeadH {
				continue
			}
			switch n.Label {
			case "main", "session-expiry-handling", "feature/session-expiry-handling":
				chips[n.Label] = n.W
			case "+1":
				more = true
			default:
				if len(n.Label) == len(now) && n.Label[2] == ':' { // 几点几分
					when = true
					if right := n.X + n.W; right > 1440-histListPad-8+1 {
						t.Errorf("右栏 %v：时间画到了 %.0f，出了右边", w, right)
					}
				}
			}
		}
		if len(chips) == 0 {
			t.Fatalf("右栏 %v：没找到分支胶囊；texts=%q", w, tt.Texts())
		}
		for name, got := range chips {
			if want := min(histChipName, float64(chipText(name))); got < want-1 {
				t.Errorf("右栏 %v：%s 的名字只画了 %.0f 宽，至少要 %.0f", w, name, got, want)
			}
		}
		if (len(chips) == 1) != more {
			t.Errorf("右栏 %v：画了 %d 个胶囊，+1 %v", w, len(chips), more)
		}
		if !when {
			t.Errorf("右栏 %v：没找到时间", w)
		}
	}
}
