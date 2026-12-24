package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 行级暂存走一遍：选着行时底下出一栏"选中 N 行"；只暂存选中的那行（同一块里另一行留在未暂存里），
// 选的都是没改的行时只说没有改动，Esc 取消选择，丢弃选中的行先问，已暂存的 diff 里取消暂存选中的行。
func TestLineStaging(t *testing.T) {
	repo := testutil.NewRepo(t, "lines")
	join := func(l ...string) string { return strings.Join(l, "\n") + "\n" }
	repo.Write("h.txt", join("1", "2", "3", "4", "5", "6", "7", "8", "9", "10"))
	repo.Commit("初始提交")
	repo.Write("h.txt", join("1", "2", "3x", "3y", "4", "5", "6", "7", "9", "10"))
	ws := testutil.Workspace(t, repo.Root)

	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	h := git.Change{Kind: git.Unstaged, Code: 'M', Path: "h.txt"}
	a.Ed().OpenDiff(r, h, true)
	wait("h.txt 的 diff", func() bool { return diffDoc(a, "") != nil })
	d := diffDoc(a, "")
	wait("diff 能改", func() bool { tt.Frame(); return uitest.DiffEditable(d) })
	if !uitest.DiffLineSelection(d) {
		t.Fatal("未暂存的 diff 应能点行号选行")
	}
	if shows(tt, "暂存选中的行") {
		t.Fatal("没选行时不该有那一栏")
	}
	pick := func(side text.DiffSide, from, to int) {
		t.Helper()
		d := diffDoc(a, "")
		if d == nil {
			t.Fatal("没有 diff 标签")
		}
		uitest.DiffModel(d).SetSelectedLines(text.DiffLineRange{Side: side, Start: from, End: to}, true)
		tt.Frame()
	}

	// 只暂存 3x（配了对的那行）：3y 和删掉的 8 留在未暂存里
	pick(text.DiffNew, 2, 2)
	mustText(t, tt, "选中 1 行改动")
	if !shows(tt, "丢弃选中的行") || !shows(tt, "取消选择") || shows(tt, "取消暂存选中的行") {
		t.Errorf("未暂存的 diff 那一栏的按钮不对：%q", tt.Texts())
	}
	if c := app.Find("diff.stageLines"); !a.CanRun(c) {
		t.Error("选着行时命令面板里的暂存选中的行应能用")
	}
	mustClick(t, tt, "暂存选中的行")
	wait("暂存 3x", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 1 })
	if got := string(git.Blob(uitest.RepoRoot(r), "", "h.txt")); got != join("1", "2", "3x", "4", "5", "6", "7", "8", "9", "10") {
		t.Fatalf("索引里是 %q", got)
	}
	if !strings.Contains(uitest.EntryTitle(uitest.LastOutput(a)), "git apply --cached -（h.txt 第 3 行起选中的 1 行改动）") {
		t.Errorf("输出栏没记这条命令: %q", uitest.EntryTitle(uitest.LastOutput(a)))
	}
	wait("diff 重读、选择没了", func() bool { // 处数前后都是 2，选择又比重读先清掉：看第一处是不是只剩 3y 了
		d := diffDoc(a, "")
		if d == nil || app.SelectedLineCount(d) != 0 {
			return false
		}
		hs := uitest.DiffModel(d).Hunks()
		return len(hs) == 2 && hs[0].NewEnd-hs[0].NewStart == 1
	})
	tt.Frame()
	if shows(tt, "暂存选中的行") {
		t.Error("做完了那一栏还在")
	}

	// 选的都是没改的行：说一声，什么也不跑
	pick(text.DiffNew, 0, 1)
	if !tt.HasText("选中的行里没有改动") || shows(tt, "暂存选中的行") || !shows(tt, "取消选择") {
		t.Errorf("只选了没改的行：该说没有改动、只剩取消选择：%q", tt.Texts())
	}
	// 连着没改的行一起选：只数改动的那行
	pick(text.DiffNew, 1, 4)
	mustText(t, tt, "选中 1 行改动")

	// Esc 取消选择
	focusNewSide(t, tt, diffDoc(a, ""))
	pick(text.DiffNew, 3, 3)
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if n := app.SelectedLineCount(diffDoc(a, "")); n != 0 || shows(tt, "取消选择") {
		t.Errorf("Esc 后还选着 %d 行", n)
	}

	// 丢弃 3y：能撤销，不问；工作区里没了，3x 和删掉的 8 还在
	pick(text.DiffNew, 3, 3)
	mustClick(t, tt, "丢弃选中的行")
	if a.Win().Confirming() != nil {
		t.Fatalf("能撤销的丢弃不该问: %q", tt.Texts())
	}
	want := join("1", "2", "3x", "4", "5", "6", "7", "9", "10")
	wait("丢弃 3y", func() bool {
		data, _ := os.ReadFile(filepath.Join(repo.Root, "h.txt"))
		return uitest.Idle(r)() && string(data) == want
	})

	// 已暂存的 diff：取消暂存 3x，索引回到 HEAD，工作区不动
	a.Ed().OpenDiff(r, git.Change{Kind: git.Staged, Code: 'M', Path: "h.txt"}, true)
	wait("已暂存的 diff", func() bool {
		d := diffDoc(a, "")
		return d != nil && uitest.Change(d).Kind == git.Staged && len(uitest.DiffModel(d).Hunks()) == 1
	})
	pick(text.DiffNew, 2, 2)
	if !shows(tt, "取消暂存选中的行") || shows(tt, "暂存选中的行") || shows(tt, "丢弃选中的行") {
		t.Errorf("已暂存的 diff 那一栏的按钮不对：%q", tt.Texts())
	}
	mustClick(t, tt, "取消暂存选中的行")
	wait("取消暂存 3x", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 })
	if out := repo.Git("diff", "--cached"); out != "" {
		t.Fatalf("取消暂存后暂存区应是空的:\n%s", out)
	}
	if data, _ := os.ReadFile(filepath.Join(repo.Root, "h.txt")); string(data) != want {
		t.Errorf("取消暂存动了工作区: %q", data)
	}
}
