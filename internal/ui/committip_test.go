package ui

import (
	"os"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 历史里的一行停半秒弹提交的卡片：完整的标题、作者、时间、agent、全部分支和标签、短哈希，画在行的下方；
// 换一行重新等；展开的提交不弹（下面都写着）。"所有仓库"里多一行仓库名。
func TestCommitTip(t *testing.T) {
	long := "feat(orders): a subject far too long for one line of the history panel at its default width"
	var roots []string
	for _, name := range []string{"api", "web", "docs"} {
		x := testutil.NewRepo(t, name)
		x.Write("a.txt", "1\n")
		x.Commit("init " + name)
		x.Write("a.txt", "2\n")
		x.Commit(long + " " + name + "\n\nCo-Authored-By: Claude <noreply@anthropic.com>")
		x.Git("tag", "v1.0.0")
		x.Git("branch", "release/one")
		x.Git("branch", "release/two")
		roots = append(roots, x.Root)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, roots...), "")
	uitest.SetRightBar(a, true)
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("git status", uitest.Idle(r))
	}
	r := uitest.Repos(a)[0]
	wait("历史", func() bool { tt.Frame(); return uitest.HistReady(app.HistOf(r)) })
	tt.Frame()
	rest := func(subject string, d time.Duration) wui.Rect {
		t.Helper()
		x, y, err := rowCenter(tt, subject)
		if err != nil {
			t.Fatal(err)
		}
		tt.Move(x, y)
		tt.Frame()
		tt.Advance(d)
		tt.Frame()
		return wui.Rect{X: x, Y: y - histRowH/2, H: histRowH}
	}
	cm := uitest.Commits(app.HistOf(r))[0]
	line := rest(long+" api", 300*time.Millisecond)
	if tt.HasText(cm.Short) {
		t.Fatal("停了 0.3 s 就弹了")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	at, ok := tt.Find(cm.Short)
	if !ok {
		t.Fatalf("停了 0.6 s 没弹卡片：%q", tt.Texts())
	}
	if at.Y < line.Y+line.H {
		t.Errorf("卡片 %v 盖住了行 %v", at, line)
	}
	for _, want := range []string{cm.Author, " · 今天 " + cm.Date.Local().Format("15:04") + " · Claude", "release/one", "release/two", "v1.0.0"} {
		if !tt.HasText(want) {
			t.Errorf("卡片上没有 %q：%q", want, tt.Texts())
		}
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		writeShot(t, tt, dir, "commit-tip.png")
	}
	first := uitest.Commits(app.HistOf(r))[1]
	rest(first.Subject, 300*time.Millisecond)
	if tt.HasText(cm.Short) || tt.HasText(first.Short) {
		t.Error("换到下一行还留着，或者没等就弹了")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(first.Short) {
		t.Error("下一行停够了没弹")
	}

	// 点开：卡片收掉，停着也不再弹
	x, y, err := rowCenter(tt, first.Subject) // 卡片上也写着标题，要点的是行
	if err != nil {
		t.Fatal(err)
	}
	tt.ClickAt(x, y)
	tt.Frame()
	wait("读文件", func() bool { tt.Frame(); return uitest.CommitsRead(app.HistOf(r)) })
	tt.Move(5, 5)
	tt.Frame()
	tt.Advance(time.Second)
	rest(first.Subject, time.Second)
	count := func(s string) (n int) {
		for _, x := range tt.Texts() {
			if x == s {
				n++
			}
		}
		return
	}
	if n := count(first.Short); n != 1 { // 展开的详情里那一个
		t.Errorf("展开着又弹了卡片：%d 处短哈希", n)
	}

	a.Hist().SetHistAll(true)
	wait("所有仓库", func() bool { tt.Frame(); return tt.HasText("init docs") })
	before := count("docs")
	rest("init docs", time.Second)
	if n := count("docs"); n != before+1 {
		t.Errorf("所有仓库的卡片上没有仓库名：%d 处，本来 %d 处", n, before)
	}
}
