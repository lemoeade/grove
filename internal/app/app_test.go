package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这里的测试都在 t.TempDir() 的临时仓库上跑，不开窗口：后台回调排进队列，由 wait 在测试 goroutine 上跑掉。

func newTestApp(t *testing.T, ws string) (*App, func(what string, cond func() bool)) {
	t.Helper()
	return newTestAppIn(t, ws, t.TempDir())
}

// liveApps 是测试建的、还没收掉的 App：重开同一个 stateDir、读 state.json 之前先把它们排着的存盘做掉
// （真窗口是关窗口 / 退出时 Flush）。
var liveApps struct {
	sync.Mutex
	l []*App
}

// flushDir 把 state.json 写在 dir 的测试 App 排着的存盘马上做掉。
func flushDir(dir string) {
	liveApps.Lock()
	l := slices.Clone(liveApps.l)
	liveApps.Unlock()
	for _, a := range l {
		if a.W.StateDir == dir {
			a.Flush()
		}
	}
}

// track 把 a 记进 liveApps，测试完了去掉。
func track(t *testing.T, a *App) {
	liveApps.Lock()
	liveApps.l = append(liveApps.l, a)
	liveApps.Unlock()
	t.Cleanup(func() {
		liveApps.Lock()
		liveApps.l = slices.DeleteFunc(liveApps.l, func(x *App) bool { return x == a })
		liveApps.Unlock()
		if s := a.Hist().LocalHist(); s != nil { // 改名、移动过的，本地历史在后台跟着挪：排在最后等它做完
			testutil.Settle(t, "本地历史挪完", func() { s.Mover("", "", false)() })
		}
	})
}

// loadState 先 flushDir 再读 dir 里的 state.json。
func loadState(dir string) (workspace.State, error) {
	flushDir(dir)
	return workspace.LoadState(dir)
}

// newTestAppIn 同 newTestApp，state.json 放在 stateDir。
func newTestAppIn(t *testing.T, ws, stateDir string) (*App, func(what string, cond func() bool)) {
	t.Helper()
	flushDir(stateDir)
	a, err := New(ws, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	track(t, a)
	q := testutil.NewQueue()
	a.W.Update = q.Post
	wait := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			q.Drain()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("等 %s 超时", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return a, wait
}

// waitReplace 等后台写盘的替换做完、结果回到主线程（没开着的文件在后台写，replace.go）。
func waitReplace(wait func(what string, cond func() bool), a *App) {
	wait("替换写完", func() bool { return a.Ws.Search.replaceRun == nil })
}

// idle 是仓库没有在跑的操作、也没有在读状态。
func idle(r *Repo) func() bool {
	return func() bool { return r.Ops.Busy == "" && len(r.Ops.Queue) == 0 && !r.Loading && r.Loaded }
}

func TestOpsOnTempRepo(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	if r.Status.Unstaged != 1 || r.Status.Untracked != 1 || r.Status.Staged != 0 {
		t.Fatalf("初始状态 %+v", r.Status)
	}

	// 没写提交信息、没暂存：提示而不跑
	a.Git().Commit(r)
	if s := a.TakeSaid(); a.Win().Alerting() != nil || s.Kind != SayingNot || s.Text != "先写一句提交信息" {
		t.Fatalf("没写信息的提交：%+v", s)
	}
	PanelOf(r).CommitMsg = "测试提交"

	a.Exec("git.stageAll")
	if r.Ops.Busy != "暂存全部" {
		t.Fatalf("Busy = %q", r.Ops.Busy)
	}
	a.Exec("git.stash") // 跑着的时候再点：排在后面
	if len(r.Ops.Queue) != 1 || r.Ops.Queue[0].Label != "贮藏" || !r.Queued("贮藏") || len(a.Ops().WritesRunning()) != 2 {
		t.Fatalf("应排队：%d %v", len(r.Ops.Queue), a.Ops().WritesRunning())
	}
	a.Ops().Dequeue(r, 0) // 移出队列：不跑，输出里记一笔
	wait("暂存全部", func() bool { return idle(r)() && r.Status.Staged == 2 })
	if a.Ws.saying.Text != "暂存全部完成" || len(a.W.Output) != 2 || a.W.Output[0].Text != "已移出队列：贮藏" || a.W.Output[1].Title != "$ git add -A" {
		t.Fatalf("toast %q 输出 %+v", a.Ws.saying.Text, a.W.Output)
	}

	a.Git().Commit(r)
	wait("提交", func() bool { return idle(r)() && r.Status.Count == 0 })
	if PanelOf(r).CommitMsg != "" {
		t.Errorf("提交后信息框没清空：%q", PanelOf(r).CommitMsg)
	}
	if got := testutil.GitOut(t, root, "log", "-1", "--format=%s"); got != "测试提交" {
		t.Errorf("最新提交 %q", got)
	}

	// 丢弃：先问，点了才跑
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("乱改\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", func() bool { return idle(r)() && r.Status.Unstaged == 1 })
	a.Ops().Discard(r, r.Status.Changes[0])
	if a.Win().Confirming() == nil || a.Win().Confirming().Button != "丢弃" {
		t.Fatalf("丢弃没先问：%+v", a.Win().Confirming())
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != "乱改\n" {
		t.Fatal("还没确认就丢了")
	}
	a.Win().Accept()
	wait("丢弃", func() bool { return idle(r)() && r.Status.Count == 0 })

	// 新建分支、切回去
	a.Ops().CreateBranch(r, " topic ", "")
	wait("新建分支", func() bool { return idle(r)() && r.Status.Branch == "topic" })
	a.Ops().SwitchBranch(r, git.Branch{Name: "main"})
	wait("切分支", func() bool { return idle(r)() && r.Status.Branch == "main" })

	// 失败的命令：弹提示、记进输出
	a.Ops().RunOp(r, "拉取", "pull", "--ff-only")
	wait("拉取", idle(r))
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "拉取失败" || !a.W.Output[len(a.W.Output)-1].Failed {
		t.Errorf("拉取失败没提示：%v %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title)
	}
}

func TestTabsPreviewSaveReopen(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()

	// 预览标签被下一个预览顶掉；固定的留着
	d1 := a.Ed().OpenFile(r, "README.md", false)
	wait("读 README", func() bool { return !d1.Loading })
	d2 := a.Ed().OpenFile(r, "a.txt", false)
	if len(a.Ws.Editor.Docs) != 1 || a.Ed().CurrentDoc() != d2 {
		t.Fatalf("预览没顶掉：%d 个标签", len(a.Ws.Editor.Docs))
	}
	wait("读 a.txt", func() bool { return !d2.Loading })
	a.Ed().OpenFile(r, "a.txt", true)
	if len(a.Ws.Editor.Docs) != 1 || !d2.Pinned {
		t.Fatal("再打开同一个文件应固定它")
	}
	d3 := a.Ed().OpenFile(r, "README.md", false)
	wait("读 README", func() bool { return !d3.Loading })
	if len(a.Ws.Editor.Docs) != 2 {
		t.Fatalf("固定的标签被顶掉了：%d", len(a.Ws.Editor.Docs))
	}

	// ‹ ›
	if !a.Ed().CanBack() {
		t.Fatal("应能后退")
	}
	a.Exec("nav.back")
	if a.Ed().CurrentDoc() != d2 {
		t.Fatal("后退没回到 a.txt")
	}
	a.Exec("nav.forward")
	if a.Ed().CurrentDoc() != d3 {
		t.Fatal("前进没到 README")
	}

	// 改了再保存
	d2.Buf.Set("新的一行\n" + d2.Buf.String())
	if !d2.Modified() || a.Ed().DirtyDocs() != 1 {
		t.Fatal("改了没算改过")
	}
	a.Ed().SelectDoc(0)
	a.Exec("file.save")
	wait("保存后刷新", idle(r))
	if d2.Modified() || a.Ws.saying.Text != "已保存 a.txt" {
		t.Fatalf("保存后 modified=%v toast=%q", d2.Modified(), a.Ws.saying.Text)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); !strings.HasPrefix(string(data), "新的一行\n") {
		t.Fatal("没写进磁盘")
	}

	// 改过的标签关的时候先问；关全部留下改过的
	d2.Buf.Set("x" + d2.Buf.String())
	a.Exec("file.closeAll")
	if len(a.Ws.Editor.Docs) != 1 || a.Ws.saying.Text != "1 个没保存的标签留着了" {
		t.Fatalf("关全部后 %d 个标签，toast %q", len(a.Ws.Editor.Docs), a.Ws.saying.Text)
	}
	a.Exec("file.close")
	if a.Win().CloseAsking() == nil || a.Win().CloseAsking().Doc != d2 {
		t.Fatal("关改过的标签没问")
	}
	a.Win().Dismiss(a.Win().CloseAsking())
	a.Ed().RemoveDoc(d2)
	if len(a.Ws.Editor.Docs) != 0 || a.Ws.Editor.Sel != -1 {
		t.Fatalf("关完还有 %d 个，DocSel=%d", len(a.Ws.Editor.Docs), a.Ws.Editor.Sel)
	}

	// ⇧⌘T 按关的顺序倒着重开
	a.Exec("file.reopen")
	if d := a.Ed().CurrentDoc(); d == nil || d.Rel != "a.txt" {
		t.Fatalf("重开的是 %+v", d)
	}
	a.Exec("file.reopen")
	if d := a.Ed().CurrentDoc(); d == nil || d.Rel != "README.md" || len(a.Ws.Editor.Docs) != 2 {
		t.Fatalf("第二次重开的是 %+v", d)
	}
	wait("重开的标签读完", func() bool { return !a.Ws.Editor.Docs[0].Loading && !a.Ws.Editor.Docs[1].Loading })
}

func TestDiffTabsFollowStatus(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	// Diff 上下文的命令只在当前标签是 Diff 时生效
	a.Exec("diff.full")
	if a.W.Lay.FullDiff {
		t.Fatal("没有 Diff 标签时 ⌥⌘F 不该生效")
	}
	a.Ed().ShowDiffFor(r, "README.md")
	if a.Ws.saying.Text != "README.md 没有未提交的改动" {
		t.Fatalf("toast %q", a.Ws.saying.Text)
	}
	a.Ed().ShowDiffFor(r, "a.txt")
	d := a.Ed().CurrentDoc()
	if d == nil || d.Kind != docs.Diff || d.Change.Kind != git.Unstaged {
		t.Fatalf("没打开 Diff 标签：%+v", d)
	}
	// 从文件树（"查看它的 diff"）开的 Diff 标签，Git 栏也选中它那一行：段头、提交框、未暂存标题、a.txt、u.txt（未跟踪，同一组）
	if a.Ws.Git.Sel != 3 {
		t.Errorf("Git 栏选中 %d，应是 a.txt 那行 3", a.Ws.Git.Sel)
	}
	wait("读 diff", func() bool { return !d.Loading })
	if d.DiffModel == nil {
		t.Fatalf("diff 没读出来：%q", d.Info)
	}
	if add, del := d.DiffModel.Stats(); add != 1 || del != 1 {
		t.Errorf("diff +%d −%d", add, del)
	}
	a.Exec("diff.full")
	if !a.W.Lay.FullDiff {
		t.Fatal("⌥⌘F 没切到全文")
	}
	a.Exec("diff.unified")
	if !a.W.Lay.Unified {
		t.Fatal("⌥⌘L 没切到统一")
	}

	// 暂存之后未暂存的那项没了：标签留着，显示说明
	a.Ops().Stage(r, "a.txt")
	wait("暂存", func() bool { return idle(r)() && r.Status.Staged == 1 })
	if d.Info != GoneNote || d.DiffModel != nil || len(a.Ws.Editor.Docs) != 1 {
		t.Fatalf("改动没了之后 Info=%q", d.Info)
	}
	// 选中的那行挪走了：停在它原来的下一行（u.txt），不丢选中
	if rows := a.Git().GitRows(); a.Ws.Git.Sel < 0 || a.Ws.Git.Sel >= len(rows) || rows[a.Ws.Git.Sel].Change.Path != "u.txt" {
		t.Errorf("改动没了之后 Git 栏选中 %d，应停在下一行 u.txt", a.Ws.Git.Sel)
	}
	staged := a.Ed().OpenDiff(r, r.Status.Changes[0], true)
	wait("读暂存的 diff", func() bool { return !staged.Loading })
	if staged.DiffModel == nil {
		t.Fatal("暂存的 diff 没读出来")
	}
	if a.Ws.Git.Sel != 3 { // 段头、提交框、已暂存标题、a.txt
		t.Errorf("已暂存的 a.txt 应选中第 3 行，是 %d", a.Ws.Git.Sel)
	}
	// 切到文件标签不选；‹ 回到 Diff 标签又选上
	a.Ed().OpenFile(r, "README.md", true)
	if a.Ws.Git.Sel != -1 {
		t.Errorf("文件标签时 Git 栏还选中 %d", a.Ws.Git.Sel)
	}
	a.Ed().Back()
	if a.Ed().CurrentDoc() != staged || a.Ws.Git.Sel != 3 {
		t.Errorf("后退后标签 %v、选中 %d", a.Ed().CurrentDoc().Title, a.Ws.Git.Sel)
	}
}

func TestTreeAndFilter(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	other := testutil.NewRepo(t, "other")
	other.Write("docs/guide.md", "# guide\n")
	other.Write("a.txt", "other a\n")
	other.Commit("init")
	ws := testutil.Workspace(t, root, other.Root)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return FilesOf(r).Loaded })

	rows := a.Tree().TreeRows()
	var names []string
	for _, row := range rows {
		names = append(names, row.Name)
	}
	// 第一个仓库展开着，第二个收着
	if got := strings.Join(names, ","); got != "demo,a.txt,README.md,u.txt,other" {
		t.Fatalf("文件树 %s", got)
	}

	// 筛选跨仓库：两个仓库的 a.txt 都在
	a.Tree().SetFilter("a.txt")
	o := a.Ws.Repos[1]
	wait("读第二个仓库的文件", func() bool { return FilesOf(o).Loaded })
	names = names[:0]
	for _, row := range a.Tree().TreeRows() {
		names = append(names, row.Name)
	}
	if got := strings.Join(names, ","); got != "demo,a.txt,other,a.txt" {
		t.Fatalf("筛选结果 %s", got)
	}
	a.Tree().OpenFirstMatch()
	if d := a.Ed().CurrentDoc(); d == nil || d.Root != root || d.Rel != "a.txt" || !d.Pinned {
		t.Fatalf("回车打开的是 %+v", d)
	}

	// 在文件树里显示：清掉筛选、展开、选中
	a.Tree().Reveal(o, "docs/guide.md")
	row, ok := a.Tree().TreeRowAt(a.Ws.Tree.Sel)
	if a.Ws.Tree.Filter != "" || !ok || row.Repo != o || row.Path != "docs/guide.md" {
		t.Fatalf("Reveal 后选中 %+v", row)
	}
	if a.W.Lay.SidebarMode != workspace.ModeFiles || !a.W.Lay.Sidebar {
		t.Error("Reveal 应打开文件侧栏")
	}

	// 键盘：← 走到父目录，再 ← 收起它
	a.Tree().TreeLeft()
	if row, _ := a.Tree().TreeRowAt(a.Ws.Tree.Sel); row.Path != "docs" {
		t.Fatalf("← 后选中 %q", row.Path)
	}
	a.Tree().TreeLeft()
	if row, _ := a.Tree().TreeRowAt(a.Ws.Tree.Sel); row.Open {
		t.Fatal("← 没收起目录")
	}

	// 目录也能显示（面包屑的目录段）：选中并展开；空路径是仓库那一行
	a.Tree().Reveal(o, "docs")
	if row, _ := a.Tree().TreeRowAt(a.Ws.Tree.Sel); !row.Dir || row.Path != "docs" || !row.Open {
		t.Fatalf("Reveal(docs) 后选中 %+v", row)
	}
	a.Tree().Reveal(o, "")
	if row, _ := a.Tree().TreeRowAt(a.Ws.Tree.Sel); !row.Root || row.Repo != o {
		t.Fatalf("Reveal(\"\") 后选中 %+v", row)
	}
}

func TestHistoryRows(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	a.Exec("view.right")
	a.Exec("view.right")
	if !a.W.Lay.RightBar {
		t.Fatal("⌥⌘B 两次后右栏应开着")
	}
	a.Hist().EnsureHistory(r)
	wait("读历史", func() bool { return HistOf(r).Loaded && idle(r)() })
	rows := HistRows(r)
	if len(rows) != 4 || rows[0].CI != -1 || rows[1] != (HistRow{DayRow, 0}) {
		t.Fatalf("历史行 %+v", rows)
	}

	// 第一行"未提交的改动"把侧栏切到 Git
	HistOf(r).Sel = 0
	a.Hist().OnHistSelected(r)
	if a.W.Lay.SidebarMode != workspace.ModeGit {
		t.Fatal("没切到 Git 栏")
	}
	// 选中提交只是选中（方向键走过不展开）；点标题（ToggleCommit）展开它，点它的文件开预览 Diff 标签
	HistOf(r).Sel = 2
	a.Hist().OnHistSelected(r)
	if len(HistOf(r).Exp.Open) != 0 || len(HistRows(r)) != 4 {
		t.Fatalf("只是选中就展开了：%v", HistOf(r).Exp.Open)
	}
	a.Hist().ToggleCommit(r, 0)
	wait("读提交的文件", func() bool { return !HistOf(r).Exp.FilesLoading && HistOf(r).Exp.FilesFor != "" })
	rows = HistRows(r)
	if len(rows) != 5 || rows[3].File != 0 {
		t.Fatalf("展开后 %+v", rows)
	}
	HistOf(r).Sel = 3
	a.Hist().OnHistSelected(r)
	d := a.Ed().CurrentDoc()
	if d == nil || d.Kind != docs.Diff || d.Change.Kind != git.InCommit || d.Pinned {
		t.Fatalf("历史里的文件开的是 %+v", d)
	}
	wait("读提交里的 diff", func() bool { return !d.Loading })
	if d.DiffModel == nil {
		t.Fatalf("提交的 diff：%q", d.Info)
	}
	v := a.Ed().OpenVersion(r, d.Change)
	wait("读历史版本", func() bool { return !v.Loading })
	if v.Buf == nil || !v.ReadOnly() || v.Editable() {
		t.Fatal("历史版本应只读")
	}
}

func TestAreasAndState(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	if !a.W.Lay.Sidebar || !a.W.Lay.BottomBar || !a.W.Lay.RightBar {
		t.Fatalf("第一次打开应三个区域都开着：%+v", a.W.Lay)
	}
	a.Exec("view.sidebar")
	a.Exec("view.bottom")
	if a.W.Lay.Sidebar || a.W.Lay.BottomBar {
		t.Fatal("⌘B / ⌘J 没切换")
	}
	a.Exec("view.git")
	if !a.W.Lay.Sidebar || a.W.Lay.SidebarMode != workspace.ModeGit {
		t.Fatalf("⇧⌘G 后侧栏 %v %q", a.W.Lay.Sidebar, a.W.Lay.SidebarMode)
	}
	a.Exec("view.git") // 再按一次关上
	if a.W.Lay.Sidebar {
		t.Fatal("再按 ⇧⌘G 应关侧栏")
	}
	a.Exec("view.files")
	if !a.W.Lay.Sidebar || a.W.Lay.SidebarMode != workspace.ModeFiles {
		t.Fatal("⇧⌘E 没打开文件侧栏")
	}
	got, err := loadState(a.W.StateDir)
	if err != nil || got.Sidebar != a.W.Lay.Sidebar || got.BottomBar != a.W.Lay.BottomBar || got.SidebarMode != workspace.ModeFiles {
		t.Fatalf("state.json 没跟上：%+v %v", got, err)
	}
}

// TestStateMigration：没发布过的老格式（顶层的 panels 表）不再换算，照样打开：三个区域用默认值（都开着、侧栏是文件树），
// 认得的键（unified、fullDiff、sidebarW）照读，再存就是新格式。
func TestStateMigration(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	dir := t.TempDir()
	old := `{"panels":{"changes":true,"diff":true,"editor":false,"files":false,"history":false,"terminal":false},
		"unified":true,"fullDiff":true,"sidebarW":230,"centerPct":60,"changesH":496.5}`
	if err := os.WriteFile(filepath.Join(dir, workspace.StateFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := New(ws, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !a.W.Lay.Sidebar || a.W.Lay.SidebarMode != workspace.ModeFiles || !a.W.Lay.RightBar || !a.W.Lay.BottomBar || !a.W.Lay.Unified || !a.W.Lay.FullDiff || a.W.Lay.SidebarW != 230 {
		t.Fatalf("读进来 %+v", a.W.Lay)
	}
	// 旧文件里没有语言服务器的设置：全关、空闲时间是默认，也不会起任何语言服务器
	if len(a.W.Shared.Settings.LangServers) != 0 || a.W.Shared.Settings.LSPIdle != 0 || len(a.LSP().LSPServers()) == 0 || a.LSP().LSPOn(langserver.Gopls) {
		t.Fatalf("旧文件的语言服务器设置 %+v %d", a.W.Shared.Settings.LangServers, a.W.Shared.Settings.LSPIdle)
	}
	a.Flush()
	data, _ := os.ReadFile(filepath.Join(dir, workspace.StateFile))
	// 会话里的 "panels" 是新布局（Session.Panels）；旧的是顶层那个按面板名记的 map，不该再有
	if strings.Contains(string(data), "languageServer") {
		t.Fatalf("没改过的语言服务器设置写进了 state.json：%s", data)
	}
	if strings.Contains(string(data), `"changes":`) || strings.Contains(string(data), `"centerPct"`) || !strings.Contains(string(data), fmt.Sprintf(`"version": %d`, workspace.Version)) {
		t.Fatalf("存回去的不是新格式：%s", data)
	}
}

// showGroups 打开设置里的"在 Git 栏显示工作树 / 贮藏"（默认都关）：测工作树、贮藏的行和监听的测试在 setup 里调。
func showGroups(a *App) {
	a.W.Shared.Settings.ShowWorktrees, a.W.Shared.Settings.ShowStashes = true, true
	a.Git().syncShownGroups()
}

// 工作区干净时历史没有"未提交的改动"那行；这行来了又走，选中还在原来的提交上。
func TestHistRowsClean(t *testing.T) {
	repo := testutil.NewRepo(t, "clean")
	repo.Write("a.txt", "1\n")
	repo.Commit("初始提交")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Hist().EnsureHistory(r)
	wait("读历史", func() bool { return HistOf(r).Loaded && idle(r)() })
	if rows := HistRows(r); len(rows) != 2 || rows[0] != (HistRow{DayRow, 0}) || HistOf(r).Sel != -1 {
		t.Fatalf("干净时 %+v 选中 %d", rows, HistOf(r).Sel)
	}
	setHistSel(r, 0, -1)
	repo.Write("a.txt", "2\n")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("有改动", func() bool { return idle(r)() && r.Status.Count > 0 })
	if rows := HistRows(r); rows[0].CI != -1 || rows[HistOf(r).Sel] != (HistRow{0, -1}) {
		t.Fatalf("有改动时 %+v 选中 %d", rows, HistOf(r).Sel)
	}
	repo.Write("a.txt", "1\n")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("干净了", func() bool { return idle(r)() && r.Status.Count == 0 })
	if rows := HistRows(r); rows[0].CI != DayRow || rows[HistOf(r).Sel] != (HistRow{0, -1}) {
		t.Fatalf("又干净了 %+v 选中 %d", rows, HistOf(r).Sel)
	}
}

// 输出栏每条最多留 maxLogText 字节：检查、格式化失败时的大段 stderr 不会让 500 条日志占满内存。
func TestLogCapsText(t *testing.T) {
	a, _ := newTestApp(t, testutil.Workspace(t, t.TempDir()))
	t.Cleanup(a.Close)
	a.Log(nil, "big", strings.Repeat("中", maxLogText), false) // 3 倍上限，截断点落在一个字中间
	e := a.W.Output[len(a.W.Output)-1]
	body, ok := strings.CutSuffix(e.Text, "\n…")
	if !ok || len(body) > maxLogText || !utf8.ValidString(body) || strings.Trim(body, "中") != "" {
		t.Errorf("留了 %d 字节，结尾 %q", len(e.Text), e.Text[max(0, len(e.Text)-8):])
	}
	a.Log(nil, "small", "ok", false)
	if a.W.Output[len(a.W.Output)-1].Text != "ok" {
		t.Error("小条目被改了")
	}
}

// 关窗口（Close）时标签还在后台读的那次作废：读回来不往关掉的窗口里放（换工作区一直是这样）。
func TestCloseCancelsTabLoads(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	d := a.Ed().OpenFile(a.Ws.Current(), "a.txt", true)
	n := d.Gen.Count()
	a.Close()
	if d.Gen.Count() == n {
		t.Error("关窗口没作废标签的后台读")
	}
}
