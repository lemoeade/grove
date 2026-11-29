package ui

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/tasks"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 任务：⇧⌘B（task.run）开面板 "!"，回车在仓库里新开一个叫任务名的终端标签跑（在最后、键盘给它）；
// 再跑同一个任务用回那个标签；那个标签前台有命令在跑就再开一个。任务是直接放进 Repo.Tasks 的（不靠机器上装没装 make / npm）。
func TestRunTask(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := a.Ws.Repos[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)
	r.Tasks = []tasks.Task{
		{Name: "hello", Cmd: "echo task-$((6*7))", Source: "Makefile"},
		{Name: "nap", Cmd: "sleep 30", Source: "Makefile"},
	}
	ran := func(p *app.TermPane, want string, n int) func() bool {
		return func() bool {
			tt.Frame()
			return p.Term != nil && strings.Count(p.Term.Text(), want) >= n
		}
	}
	labels := func() []string {
		var out []string
		for _, tb := range a.Term().TermTabs(r) {
			out = append(out, r.TermLabel(tb))
		}
		return out
	}

	a.Exec("task.run")
	a.Palette().UpdatePalette()
	if !a.Ws.Palette.Open || a.Ws.Palette.Text != "!" || len(a.Ws.Palette.Items) != 2 || a.Ws.Palette.Items[0].Text != "demo · echo task-$((6*7))" {
		t.Fatalf("⇧⌘B：%v %q %+v", a.Ws.Palette.Open, a.Ws.Palette.Text, a.Ws.Palette.Items)
	}
	tt.Frame()
	mustText(t, tt, "Makefile")
	a.Palette().AcceptPalette(0)
	tt.Frame()
	_, tab, p := a.Term().ActivePane()
	if a.Ws.Palette.Open || tab.Name != "hello" || uitest.TermSel(r) != 1 || len(a.Term().TermTabs(r)) != 2 {
		t.Fatalf("回车后：面板 %v，标签 %q，选中 %d", a.Ws.Palette.Open, labels(), uitest.TermSel(r))
	}
	wait("任务跑了", ran(p, "\ntask-42", 1))
	if len(a.W.Shared.TaskHistory) != 1 || a.W.Shared.TaskHistory[0].Cmd != "echo task-$((6*7))" {
		t.Fatalf("任务历史：%+v", a.W.Shared.TaskHistory)
	}

	// 切回第一个标签再跑：用回 hello 那个标签
	a.Term().SelectTermTab(r, 0)
	tt.Frame()
	a.Term().RunTask(r, r.Tasks[0])
	tt.Frame()
	if _, _, q := a.Term().ActivePane(); q != p || len(a.Term().TermTabs(r)) != 2 {
		t.Fatalf("同一个任务应用回那个标签：%q，选中 %d", labels(), uitest.TermSel(r))
	}
	wait("又跑了一遍", ran(p, "\ntask-42", 2))

	// nap 在跑（前台有命令）时再跑 nap：再开一个
	a.Term().RunTask(r, r.Tasks[1])
	tt.Frame()
	_, _, n1 := a.Term().ActivePane()
	wait("sleep 在跑", func() bool { tt.Frame(); return n1.Job() == "sleep" })
	a.Term().RunTask(r, r.Tasks[1])
	tt.Frame()
	if _, _, n2 := a.Term().ActivePane(); n2 == n1 || len(a.Term().TermTabs(r)) != 4 {
		t.Fatalf("前台有命令时应再开一个：%q", labels())
	}
	if got := labels(); got[1] != "hello" || got[2] != "nap" || got[3] != "nap" {
		t.Fatalf("标签名：%q", got)
	}
}
