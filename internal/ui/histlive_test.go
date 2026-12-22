package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	lhist "github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 刷新时列表不跳：滚到中间、展开着一个提交，上面多出几个新提交，看着的行还在原来的地方，悬停、选中、展开都不变；
// 滚在顶上的就看得到新提交。
func TestHistRefreshSteady(t *testing.T) {
	repo := testutil.NewRepo(t, "steady")
	base := time.Date(2025, 3, 1, 9, 0, 0, 0, time.Local)
	repo.CommitsAt("a.txt", 60, func(i int) (string, time.Time) {
		return fmt.Sprintf("提交 %02d", i), base.Add(time.Duration(i) * time.Minute)
	})
	a, tt, wait, r := histUI(t, repo, 60)
	tt.SetSize(1100, 500)
	h := app.HistOf(r)
	a.Win().ListDo(app.ListHistory, app.ScrollStart, 25)
	tt.Frame()
	tt.Frame()
	mustClickTitle(t, tt, "提交 30")
	wait("展开", func() bool { return uitest.FilesFor(h) != "" && !uitest.FilesLoading(h) && tt.HasText("a.txt") })
	hover, ok := tt.Find("提交 28")
	if !ok {
		t.Fatalf("没滚到中间：%q", tt.Texts())
	}
	tt.Move(hover.X+40, hover.Y+hover.H/2)
	when := rowWhen(uitest.Commits(h)[60-1-28].Date, time.Now())
	mustText(t, tt, when) // 悬停的那一行写着时间
	before := map[string]wui.Rect{}
	for _, s := range []string{"提交 32", "提交 30", "提交 28", "a.txt"} {
		before[s], _ = tt.Find(s)
	}

	for i := range 5 {
		repo.Write("a.txt", fmt.Sprintln("新", i))
		repo.CommitAt(fmt.Sprintf("新提交 %d", i), base.Add(time.Duration(100+i)*time.Minute))
	}
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("新历史", func() bool {
		for s, was := range before { // 读的每一步都不动
			if now, ok := tt.Find(s); !ok || now != was {
				t.Fatalf("刷新时 %q 从 %v 到 %v（%v）", s, was, now, ok)
			}
		}
		return uitest.Idle(r)() && uitest.HistReady(h) && len(uitest.Commits(h)) == 65
	})
	tt.Frame()
	for s, was := range before {
		if now, _ := tt.Find(s); now != was {
			t.Errorf("刷新后 %q 从 %v 到 %v", s, was, now)
		}
	}
	mustText(t, tt, when)
	if rows := app.HistRows(r); uitest.Commits(h)[uitest.HistRowCommit(rows[uitest.HistSel(h)])].Subject != "提交 30" {
		t.Errorf("刷新后选中的是第 %d 行", uitest.HistSel(h))
	}
	if n := tt.Untracked(); len(n) > 0 {
		t.Errorf("没跟上的读：%v", n)
	}
	if n := tt.StaticEffects(); len(n) > 0 {
		t.Errorf("什么都不读的绑定：%v", n)
	}
}

// 本地历史的路径模式：点一行开预览，点已经选着的那行再开一次，双击和回车固定；"刚刚"过了一分钟自己变成"1 分钟前"。
func TestLocalPathList(t *testing.T) {
	repo := testutil.NewRepo(t, "local")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	a, tt, wait, _ := histUI(t, repo, 1)
	abs := filepath.Join(t.TempDir(), "notes.txt")
	s := a.Hist().LocalHist()
	at := time.Now().Add(-5 * time.Minute)
	s.Now = func() time.Time { return at }
	for _, e := range []struct{ body, why string }{{"一\n", lhist.WhySave}, {"二\n", lhist.WhyDisk}} {
		if _, _, err := s.Record(abs, []byte(e.body), e.why); err != nil {
			t.Fatal(err)
		}
		at = time.Now().Add(-59 * time.Second)
	}
	s.Now = nil
	a.Hist().ShowLocalHistory(abs)
	wait("路径模式", func() bool { return tt.HasText("本地历史 · notes.txt") && tt.HasText("刚刚 · 4 B") })
	newest := app.LocalTitle(s.Load(abs).Entries[1])

	docs := func() int { return len(uitest.Docs(a)) }
	mustClick(t, tt, newest)
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if docs() != 1 || d == nil || uitest.Pinned(d) {
		t.Fatalf("点一行该开一个预览标签：%d 个", docs())
	}
	a.Ed().CloseDoc(d)
	tt.Frame()
	mustClick(t, tt, newest)
	tt.Frame()
	if docs() != 1 {
		t.Fatal("点已经选着的那行没再开")
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); docs() != 1 || d == nil || !uitest.Pinned(d) {
		t.Errorf("回车没固定：%d 个标签", docs())
	}

	time.Sleep(1200 * time.Millisecond) // git.Ago 看真的钟
	tt.Advance(2 * time.Second)         // 不 Beat：到点自己跳
	if tt.HasText("刚刚 · 4 B") || !tt.HasText("1 分钟前 · 4 B") {
		t.Errorf("过了一分钟没跟上：%q", tt.Texts())
	}
}

// blame 装订线照编辑器给的行顶摆各段：滚了跟着挪（留在视图里的段还是原来的元素），宽窄换着写，光标换行时当前那段的字变深。
func TestBlameColumn(t *testing.T) {
	r0, h := blameRepo(t)
	a, _, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return uitest.Ready(d) })
	a.Exec("view.blame")

	scroll, tab := wui.NewSignal[float32](0), wui.NewSignal[float32](900)
	col := newTester(t, func() {
		live(nil, nil, func(*winHook) {
			wui.Box().Style(style.Width(900), style.Height(100)).Children(func() {
				blameColumn(a.Hist(), a.Ed(), d, func() float32 { return blameWidth(tab.Get()) }, func(line int) float32 { return float32(line*20) - scroll.Get() })
			})
		})
	}, 900, 100)
	col.Beat = changedAll
	wait("blame", func() bool { col.Frame(); return uitest.Blame(d) != nil })
	col.Frame()
	seg := func(part string) wui.Rect {
		t.Helper()
		for _, n := range accessTree(t, col) {
			if strings.HasPrefix(n.Label, "blame："+h[1][:7]) && strings.Contains(n.Label, part) {
				return wui.Rect{X: float32(n.X), Y: float32(n.Y), W: float32(n.W), H: float32(n.H)}
			}
		}
		t.Fatalf("没有 %q 那一段：%q", part, col.Texts())
		return wui.Rect{}
	}
	if bob := seg("Bob · 10 天前 改大写"); bob.Y != 40 || bob.H != 40 || bob.W != blameWide {
		t.Errorf("Bob 那段在 %v", bob)
	}
	for _, s := range []string{h[1][:7], "Alice · 1 个月前", "未提交"} {
		mustText(t, col, s)
	}
	scroll.Set(30)
	col.Tester.Frame()
	if bob := seg("Bob"); bob.Y != 10 {
		t.Errorf("滚了 30，Bob 那段在 %v", bob)
	}
	tab.Set(500)
	col.Tester.Frame()
	_, short := col.Find(h[1][:7])
	if bob := seg("Bob"); bob.W != blameNarrow || short {
		t.Errorf("窄标签：%v，写着短哈希 %v", bob, short)
	}
	mustClick(t, col, "Bob · 10 天前")
	wait("历史里选中", func() bool { return uitest.ExpandedCommit(app.HistOf(r)) == h[1] })
}
