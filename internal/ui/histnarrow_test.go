package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 窄右栏（300）：别的分支的胶囊只写名字最后一段；头部写"历史"和仓库名，不写分支名；
// 展开的提交里两个同名文件的目录省掉中间、留下能分开它们的最后一级。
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
	// 头部是"历史"加仓库名，不写分支名（标题栏的分支胶囊写着）；再窄仓库名也在
	head := func() (texts []string) {
		for _, n := range accessTree(t, tt) {
			if n.X > float64(winW-uitest.Layout(a).RightW) && n.Y > 40 && n.Y < 40+headerHeight && n.Label != "" {
				texts = append(texts, n.Label)
			}
		}
		return texts
	}
	for _, w := range []float64{600, histNarrow} {
		uitest.Layout(a).RightW = float32(w)
		frames()
		if got := head(); !slices.Contains(got, "历史") || !slices.Contains(got, uitest.RepoName(r)) || slices.Contains(got, "main") {
			t.Errorf("右栏宽 %v 时头部写的是 %q，应为历史和仓库名", w, got)
		}
	}
	if tt.HasText("codex/achievement-badges") || !tt.HasText("achievement-badges") {
		t.Errorf("窄右栏的分支胶囊该只写最后一段；texts=%q", tt.Texts())
	}
	uitest.Layout(a).RightW = 260
	frames()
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
// 栏再窄，画出来的那个胶囊里也看得见名字；没推送的（多一个箭头）、所有仓库那一页也是。
// 标题至少占右栏的一半。时间只在指针移上来时写：不出右边，胶囊不跟着动。
func TestHistChipsKeepNames(t *testing.T) {
	repo := testutil.NewRepo(t, "api-server")
	repo.Git("remote", "add", "origin", "https://example.invalid/x.git") // 有远程，提交算没推送的
	repo.Write("a.txt", "0\n")
	repo.Commit("Document api-server deployment")
	repo.Git("branch", "feature/session-expiry-handling")
	a, tt, _, r := histUI(t, repo, 1)
	tt.SetSize(1440, 600)
	const subject = "Document api-server deployment"
	when := rowWhen(uitest.Commits(app.HistOf(r))[0].Date, time.Now())
	row := func(w float32) map[string]wui.Rect { // 右栏里提交那一行上写的 → 画在哪
		out := map[string]wui.Rect{}
		for _, n := range accessTree(t, tt) {
			if n.X < float64(1440-w) || n.Y < 40+headerHeight {
				continue
			}
			switch n.Label {
			case subject, when, "+1", "main", "session-expiry-handling", "feature/session-expiry-handling":
				out[n.Label] = wui.Rect{X: float32(n.X), Y: float32(n.Y), W: float32(n.W), H: float32(n.H)}
			}
		}
		return out
	}
	for i, w := range []float32{histNarrow, 320, histRoomy, 460, 700, histNarrow, 320, histRoomy, 460, 700} {
		if i == 5 {
			a.Hist().SetHistAll(true)
		}
		uitest.Layout(a).RightW = w
		tt.Move(0, 0)
		for range 3 {
			tt.Frame()
		}
		at := row(w)
		n := 0
		for name, r := range at {
			if name == subject || name == when || name == "+1" {
				continue
			}
			n++
			if want := min(histChipName, chipText(name)); r.W < want-1 {
				t.Errorf("右栏 %v：%s 的名字只画了 %.0f 宽，至少要 %.0f", w, name, r.W, want)
			}
		}
		if n == 0 {
			t.Fatalf("右栏 %v：没找到分支胶囊；texts=%q", w, tt.Texts())
		}
		if _, more := at["+1"]; (n == 1) != more {
			t.Errorf("右栏 %v：画了 %d 个胶囊，+1 %v", w, n, more)
		}
		title := at[subject]
		if want := min(w*histSubjectMin, wui.ShapeText(subject, style.FontSize(bodyFont), 0).Width); title.W < want-1 {
			t.Errorf("右栏 %v：标题只有 %.0f 宽，至少要 %.0f", w, title.W, want)
		}
		if _, ok := at[when]; ok {
			t.Errorf("右栏 %v：指针不在行上也写着时间", w)
		}

		tt.Move(title.X+10, title.Y+title.H/2)
		tt.Frame()
		over := row(w)
		if tm, ok := over[when]; !ok || tm.X+tm.W > 1440-sidePadR+1 {
			t.Errorf("右栏 %v：指针移上来，时间画在 %v（%v）", w, tm, ok)
		}
		for name, was := range at {
			if now := over[name]; name != subject && now != was {
				t.Errorf("右栏 %v：指针移上来，%s 从 %v 挪到 %v", w, name, was, now)
			}
		}
	}
}
