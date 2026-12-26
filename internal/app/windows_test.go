package app

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// winHarness 是测试里的多窗口：没有真窗口（Win 为 nil），所有窗口的回调排进一个队列；
// 关窗口、退出照 mygo 的顺序走（OnClose 能拦、拦不住才 OnClosed；Quit 先发 OnBeforeQuit，放行了再一个个关窗口，有一个拦住就停）。
type winHarness struct {
	t     *testing.T
	w     *Windows
	q     testutil.Queue
	from  map[*App]*App // 新窗口错开的是哪个窗口（nil 为按记着的位置）
	quits int           // Windows.Quit 调了几次
	later []func()      // stagger 之后 Windows.Later 约的（tick 时跑）
	gaps  []time.Duration
}

// stagger 让还原错开开窗口：Windows.Later 只记下来，tick 时才跑（当作计时器到点了）。
func (h *winHarness) stagger() {
	h.w.Later = func(d time.Duration, fn func()) {
		h.gaps = append(h.gaps, d)
		h.later = append(h.later, fn)
	}
}

// tick 是约好的计时器都到点了。
func (h *winHarness) tick() {
	fns := h.later
	h.later = nil
	for _, fn := range fns {
		fn()
	}
	h.q.Drain()
}

func newWinHarness(t *testing.T, stateDir string) *winHarness {
	t.Helper()
	h := &winHarness{t: t, w: NewWindows(stateDir), q: testutil.NewQueue(), from: map[*App]*App{}}
	h.w.NewWindow = func(a, from *App) {
		a.W.Update = h.q.Post
		h.from[a] = from
		track(t, a)
	}
	h.w.Quit = func() {
		h.quits++
		h.quit()
	}
	t.Cleanup(func() {
		for _, a := range h.w.Apps {
			a.Close()
		}
	})
	return h
}

// wait 跑掉排着的回调，直到 cond 成立。
func (h *winHarness) wait(what string, cond func() bool) {
	h.t.Helper()
	h.q.Wait(h.t, what, 15*time.Second, cond)
}

// idle 等所有窗口的仓库都读完状态。
func (h *winHarness) idle() {
	h.t.Helper()
	h.wait("所有窗口的状态", func() bool {
		for _, a := range h.w.Apps {
			for _, r := range a.Ws.Repos {
				if !idle(r)() {
					return false
				}
			}
		}
		return true
	})
}

// close 是点了窗口 a 的关闭按钮（或 ⌘W 关到没有标签）。
func (h *winHarness) close(a *App) {
	if h.w.CanClose(a) {
		h.w.Closed(a)
	}
	h.q.Drain()
}

// answer 是在窗口 a 的退出对话框里选第 i 个按钮；问完了窗口自己关掉（leaveNext 的 a.Win.Close）。
func (h *winHarness) answer(a *App, i int) {
	a.Space().LeaveAnswer(i)
	if a.Ws.Quit.Force && slices.Contains(h.w.Apps, a) {
		h.close(a)
	}
	h.q.Drain()
}

// quit 是 ⌘Q（mygo.App.Quit）。
func (h *winHarness) quit() {
	if !h.w.RequestQuit() {
		h.q.Drain()
		return
	}
	for _, a := range slices.Clone(h.w.Apps) {
		if !slices.Contains(h.w.Apps, a) {
			continue
		}
		if !h.w.CanClose(a) {
			h.q.Drain()
			return
		}
		h.w.Closed(a)
	}
}

// open 打开 a 第一个仓库里的 README.md，等它读进来。
func (h *winHarness) open(a *App) *docs.Doc {
	h.t.Helper()
	d := a.Ed().OpenFile(a.Ws.Repos[0], "README.md", true)
	h.wait("README 打开", func() bool { return d.Buf != nil })
	return d
}

// winWorkspaces 给每个名字建一个有一个提交的仓库和只有它的工作区文件，返回工作区文件和仓库根。
func winWorkspaces(t *testing.T, names ...string) (ws, roots []string) {
	t.Helper()
	for _, n := range names {
		r := testutil.NewRepo(t, n)
		r.Write("README.md", n+"\n")
		r.Commit("一")
		ws, roots = append(ws, testutil.NamedWorkspace(t, n, r.Root)), append(roots, r.Root)
	}
	return ws, roots
}

func winPaths(w *Windows) (ps []string) {
	for _, o := range w.windows() {
		ps = append(ps, o.ws)
	}
	return ps
}

// openPaths 是真开着的窗口（winPaths 在还原中还带着没开的）。
func openPaths(w *Windows) []string {
	var l []string
	for _, a := range w.Apps {
		l = append(l, a.Ws.WsPath)
	}
	return l
}

// saveWindows 把 state.json 的 windows 设成 ws（下次启动要开回的窗口）。
func saveWindows(t *testing.T, dir string, ws ...string) {
	t.Helper()
	st, err := loadState(dir)
	if err != nil {
		st = workspace.Default()
	}
	st.Windows = ws
	if err := workspace.SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
}

func loadWinState(t *testing.T, dir string) workspace.State {
	t.Helper()
	st, err := loadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// 新窗口占最小的空槽位（main、main-2……）、错开前台窗口放；同一个工作区只开一次，从哪里再开都是叫到前面、在那里说一声；
// 空工作区的窗口可以开好几个，里面打开工作区就在这个窗口里换；打不开的报在发起的窗口上。
func TestWindowsOpenFocus(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙", "丙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	if len(h.w.Apps) != 1 || a.Ws.WsPath != ws[0] || a.W.Slot != 1 || a.Space().StateKey() != "main" || a.Space().Title() != "甲 — Grove" || h.from[a] != nil {
		t.Fatalf("第一个窗口：%v slot=%d key=%s title=%q from=%v", winPaths(h.w), a.W.Slot, a.Space().StateKey(), a.Space().Title(), h.from[a])
	}

	b := h.w.Open(ws[1], nil)
	if b == nil || !slices.Equal(winPaths(h.w), ws[:2]) || b.W.Slot != 2 || b.Space().StateKey() != "main-2" || h.from[b] != a || h.w.Focused() != b {
		t.Fatalf("新窗口里打开乙：%v slot=%d from=%v", winPaths(h.w), b.W.Slot, h.from[b])
	}
	if b.Space().Title() != "乙 — Grove" || a.Ws.WsPath != ws[0] {
		t.Errorf("标题 %q，甲成了 %s", b.Space().Title(), a.Ws.WsPath)
	}
	h.idle()

	// 已经开着的：叫到前面、在那个窗口里说一声
	if o := h.w.Open(ws[0], b); o != a || len(h.w.Apps) != 2 || h.w.Focused() != a || a.Ws.saying.Text != "已经开着工作区 甲" {
		t.Fatalf("再开甲：%v focused=%v toast=%q", winPaths(h.w), h.w.Focused().Ws.WsPath, a.Ws.saying.Text)
	}
	a.Ws.saying = Saying{}
	b.Space().openNewWindow(ws[0]) // 在新窗口中打开文件夹…
	if len(h.w.Apps) != 2 || h.w.Focused() != a || a.Ws.saying.Text != "已经开着工作区 甲" {
		t.Errorf("新窗口里再开甲：%v toast=%q", winPaths(h.w), a.Ws.saying.Text)
	}
	a.Space().OpenWorkspace(ws[1]) // 换工作区、最近的工作区：换到别的窗口开着的也是叫过去，这个窗口不换
	if a.Ws.WsPath != ws[0] || a.Ws.Quit.Leave != nil || h.w.Focused() != b || b.Ws.saying.Text != "已经开着工作区 乙" || len(h.w.Apps) != 2 {
		t.Errorf("在甲里换到乙：甲=%s leave=%+v toast=%q", a.Ws.WsPath, a.Ws.Quit.Leave, b.Ws.saying.Text)
	}

	// 新建窗口：空工作区，可以开好几个
	a.Space().NewWindow()
	e := h.w.Focused()
	if len(h.w.Apps) != 3 || e.Ws.WsPath != "" || e.W.Slot != 3 || e.Space().Title() != "Grove" || h.from[e] != a {
		t.Fatalf("新建窗口：%v slot=%d title=%q", winPaths(h.w), e.W.Slot, e.Space().Title())
	}
	e.Space().NewWindow()
	e2 := h.w.Focused()
	if len(h.w.Apps) != 4 || e2 == e || e2.W.Slot != 4 || h.from[e2] != e {
		t.Fatalf("第二个空窗口：%v", winPaths(h.w))
	}
	h.close(e2)

	// 关掉乙：槽位让出来，下一个新窗口先用它；窗口按槽位排
	h.close(b)
	if !slices.Equal(winPaths(h.w), []string{ws[0], ""}) || h.quits != 0 {
		t.Fatalf("关掉乙：%v quits=%d", winPaths(h.w), h.quits)
	}
	c := h.w.Open(ws[1], e)
	if c.W.Slot != 2 || !slices.Equal(winPaths(h.w), []string{ws[0], ws[1], ""}) || h.from[c] != e {
		t.Fatalf("再开乙：slot=%d %v", c.W.Slot, winPaths(h.w))
	}

	// 空窗口里打开工作区：就在这个窗口里换
	e.Space().OpenWorkspace(ws[2])
	if e.Ws.WsPath != ws[2] || h.w.Find(ws[2]) != e || len(h.w.Apps) != 3 || e.Space().Title() != "丙 — Grove" {
		t.Errorf("空窗口里打开丙：%s %v", e.Ws.WsPath, winPaths(h.w))
	}
	h.idle()

	// 打不开的：报在发起的窗口上，不开窗口；还留在最近的工作区里
	gone := filepath.Join(t.TempDir(), "没有了.code-workspace")
	a.W.Shared.RecentWs = append(a.W.Shared.RecentWs, gone)
	if o := h.w.Open(gone, a); o != nil || a.Win().Alerting() == nil || !slices.Contains(a.W.Shared.RecentWs, gone) || len(h.w.Apps) != 3 {
		t.Errorf("打不开的：%v alert=%v recent=%v", winPaths(h.w), a.Win().Alerting() != nil, a.W.Shared.RecentWs)
	}
}

// 同一个工作区换一种写法打开（经符号链接的目录、大小写不同）：还是那个窗口，不开第二个——两个窗口各存各的会话、
// 同一个文件两份缓冲区互相盖。
func TestWindowsFindOtherSpelling(t *testing.T) {
	ws, _ := winWorkspaces(t, "proj", "other")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], nil)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Dir(ws[0]), alias); err != nil {
		t.Fatal(err)
	}
	spellings := []string{filepath.Join(alias, filepath.Base(ws[0]))}
	if p := filepath.Join(filepath.Dir(ws[0]), "PROJ.code-workspace"); testutil.Exists(p) { // 不分大小写的盘
		spellings = append(spellings, p)
	}
	for _, p := range spellings {
		h.w.Show(b)
		if o := h.w.Open(p, b); o != a || len(h.w.Apps) != 2 || h.w.Focused() != a {
			t.Errorf("%s 又开了一个窗口：%v", p, winPaths(h.w))
		}
		a.Space().OpenWorkspace(p)
		if a.Ws.WsPath != ws[0] || a.Ws.Quit.Leave != nil {
			t.Errorf("在自己的窗口里打开 %s 不该换：%s", p, a.Ws.WsPath)
		}
	}
	h.idle()

	// 工作区文件自己是链接：相对路径从链接所在的目录算，不是同一个工作区
	link := filepath.Join(t.TempDir(), "link.code-workspace")
	if err := os.Symlink(ws[0], link); err != nil {
		t.Fatal(err)
	}
	if o := h.w.Find(link); o != nil {
		t.Errorf("指着工作区文件的链接当成了 %s", o.Ws.WsPath)
	}
	// 目录当工作区：经符号链接也是同一个
	dir := t.TempDir()
	c := h.w.Open(dir, nil)
	dirLink := filepath.Join(t.TempDir(), "dir")
	if err := os.Symlink(dir, dirLink); err != nil {
		t.Fatal(err)
	}
	if o := h.w.Open(dirLink, nil); o != c {
		t.Errorf("同一个目录又开了一个窗口：%v", winPaths(h.w))
	}
	h.idle()
}

// 启动：上次开着的窗口按槽位一个个开回来，标签跟着各自的窗口；打不开的跳过、重复的只开一次；命令行给的工作区开着就叫到前面，
// 没开就再开一个；一个都没开成就开最近的（都打不开是空工作区，提示一声）。
func TestWindowsRestore(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙", "丙")
	dir := t.TempDir()
	h := newWinHarness(t, dir)
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.w.Open("", b)
	h.idle()
	h.open(a)
	h.open(b)
	h.quit()
	if len(h.w.Apps) != 0 {
		t.Fatalf("退出后还开着：%v", winPaths(h.w))
	}
	st := loadWinState(t, dir)
	if !slices.Equal(st.Windows, []string{ws[0], ws[1], ""}) {
		t.Fatalf("windows = %q", st.Windows)
	}
	for i := range 2 {
		if s := st.Sessions[ws[i]]; s == nil || len(s.Tabs) != 1 || s.Tabs[0].Path != filepath.Join(roots[i], "README.md") {
			t.Errorf("%s 的会话：%+v", ws[i], s)
		}
	}

	h = newWinHarness(t, dir)
	h.w.Restore("")
	if !slices.Equal(winPaths(h.w), []string{ws[0], ws[1], ""}) {
		t.Fatalf("开回来的：%v", winPaths(h.w))
	}
	h.wait("标签放回去", func() bool {
		for _, a := range h.w.Apps[:2] {
			if d := a.Ed().CurrentDoc(); d == nil || d.Buf == nil {
				return false
			}
		}
		return true
	})
	for i, a := range h.w.Apps {
		if a.W.Slot != i+1 || h.from[a] != nil {
			t.Errorf("第 %d 个窗口：slot=%d from=%v", i, a.W.Slot, h.from[a])
		}
		var tabs []string
		for _, d := range a.Ed().AllDocs() {
			tabs = append(tabs, d.Abs)
		}
		if i < 2 && !slices.Equal(tabs, []string{filepath.Join(roots[i], "README.md")}) || i == 2 && len(tabs) != 0 {
			t.Errorf("%q 的标签：%q", a.Ws.WsPath, tabs)
		}
	}
	h.idle()
	h.quit()

	// 命令行给的：没开的再开一个（错开前台窗口），开着的叫到前面
	h = newWinHarness(t, dir)
	h.w.Restore(ws[2])
	if c := h.w.Focused(); !slices.Equal(winPaths(h.w), []string{ws[0], ws[1], "", ws[2]}) || c.Ws.WsPath != ws[2] || h.from[c] != h.w.Apps[2] {
		t.Errorf("命令行给丙：%v", winPaths(h.w))
	}
	h.idle()
	h.quit()
	h = newWinHarness(t, dir)
	h.w.Restore(ws[0])
	if len(h.w.Apps) != 4 || h.w.Focused() != h.w.Apps[0] {
		t.Errorf("命令行给甲：%v focused=%q", winPaths(h.w), h.w.Focused().Ws.WsPath)
	}
	h.idle()
	h.quit()

	// 打不开的跳过，重复的只开一次
	gone := filepath.Join(t.TempDir(), "没有了")
	st = loadWinState(t, dir)
	st.Windows = []string{ws[1], gone, ws[1], ""}
	workspace.SaveState(dir, st)
	h = newWinHarness(t, dir)
	h.w.Restore("")
	if got := h.w.Focused().Ws.saying.Text; got != "找不到 没有了，硬盘可能没有接上" {
		t.Errorf("没开成的要说一声：%q", got)
	}
	if l := h.w.shared.RecentWs; !slices.Contains(l, gone) {
		t.Errorf("没开成的应还在最近的工作区里：%q", l)
	}
	if !slices.Equal(winPaths(h.w), []string{ws[1], ""}) {
		t.Errorf("跳过打不开的、重复的：%v", winPaths(h.w))
	}
	h.idle()
	h.quit()

	// 命令行给的打不开：报在前台窗口上（有别的窗口时开着别的，没有就开最近的工作区，都打不开是空工作区）
	h = newWinHarness(t, dir)
	h.w.Restore(gone)
	if f := h.w.Focused(); len(h.w.Apps) != 2 || (f.Win().Alerting() == nil) || f.Ws.saying.Text != "" {
		t.Errorf("命令行给的打不开：%v alert=%v", winPaths(h.w), (f.Win().Alerting() != nil))
	}
	h.quit()
	st = loadWinState(t, dir)
	st.Windows, st.RecentWs = []string{gone}, []string{gone}
	workspace.SaveState(dir, st)
	h = newWinHarness(t, dir)
	h.w.Restore(gone)
	if f := h.w.Focused(); len(h.w.Apps) != 1 || h.w.Apps[0].Ws.WsPath != "" || f == nil || f.Win().Alerting() == nil {
		t.Errorf("命令行给的打不开、又没有窗口可开：%v alert=%v", winPaths(h.w), f != nil && f.Win().Alerting() != nil)
	}
	h.quit()
	h = newWinHarness(t, dir)
	h.w.Restore("")
	if len(h.w.Apps) != 1 || h.w.Apps[0].Ws.WsPath != "" || h.w.Apps[0].Ws.saying.Text != "最近的工作区都打不开了" {
		t.Errorf("都打不开：%v toast=%q", winPaths(h.w), h.w.Apps[0].Ws.saying.Text)
	}
}

// ⌘Q：有没保存的窗口一个个问（问完的关掉再问下一个），中途取消就停在那里、已经关掉的不再开回来；
// 都问完了退出，没要问的窗口一起关掉；退出放行之后才发现有没保存的（关到它时），接着问它。
func TestWindowsQuitSequence(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙", "丙")
	dir := t.TempDir()
	h := newWinHarness(t, dir)
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	a.W.Shared.Settings.NoKeepUnsaved = true // 没保存的要问
	b := h.w.Open(ws[1], a)
	c := h.w.Open(ws[2], b)
	h.idle()
	h.open(a).Buf.Set("甲改了\n")
	h.open(b).Buf.Set("乙改了\n")

	h.quit()
	if len(h.w.Apps) != 3 || !a.Win().Shown(a.Ws.Quit.Leave) || b.Ws.Quit.Leave != nil || h.w.Focused() != a {
		t.Fatalf("先问甲：%v leave=%+v/%+v focused=%q", winPaths(h.w), a.Ws.Quit.Leave, b.Ws.Quit.Leave, h.w.Focused().Ws.WsPath)
	}
	if title, _, _ := a.Space().LeaveQuestion(); title != "退出前保存 README.md？" {
		t.Errorf("问的：%q", title)
	}
	h.w.Focus(c)
	h.quit() // 问的时候再按 ⌘Q：还是问甲，叫回前面
	if b.Ws.Quit.Leave != nil || h.w.Focused() != a {
		t.Errorf("再按 ⌘Q：leave 乙=%+v focused=%q", b.Ws.Quit.Leave, h.w.Focused().Ws.WsPath)
	}

	h.answer(a, 1) // 甲不保存退出：关掉，接着问乙
	if !slices.Equal(winPaths(h.w), ws[1:]) || !b.Win().Shown(b.Ws.Quit.Leave) || h.w.Focused() != b {
		t.Fatalf("问完甲：%v leave=%+v", winPaths(h.w), b.Ws.Quit.Leave)
	}
	if got, _ := os.ReadFile(filepath.Join(roots[0], "README.md")); string(got) != "甲\n" {
		t.Errorf("不保存的存上了：%q", got)
	}
	h.answer(b, 0) // 乙取消：停在这里，甲不开回来，丙照旧开着
	if !slices.Equal(winPaths(h.w), ws[1:]) || b.Ws.Quit.Leave != nil || h.quits != 0 {
		t.Fatalf("取消：%v leave=%+v quits=%d", winPaths(h.w), b.Ws.Quit.Leave, h.quits)
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws[1:]) {
		t.Errorf("取消后 windows = %q", st.Windows)
	}

	h.quit() // 再退：问乙，全部保存并退出；没有要问的了，丙一起关掉
	if !b.Win().Shown(b.Ws.Quit.Leave) {
		t.Fatalf("再退：leave=%+v", b.Ws.Quit.Leave)
	}
	h.answer(b, 2)
	if len(h.w.Apps) != 0 || h.quits != 1 {
		t.Fatalf("问完了：%v quits=%d", winPaths(h.w), h.quits)
	}
	if got, _ := os.ReadFile(filepath.Join(roots[1], "README.md")); string(got) != "乙改了\n" {
		t.Errorf("全部保存没存上：%q", got)
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws[1:]) || st.Sessions[ws[1]] == nil || st.Sessions[ws[2]] == nil {
		t.Errorf("退出后 windows = %q，会话 %v", st.Windows, st.Sessions)
	}

	// 放行之后关到丙才发现有没保存的：拦下来问丙，问完再退一次
	h = newWinHarness(t, dir)
	h.w.Restore("")
	b, c = h.w.Apps[0], h.w.Apps[1]
	h.idle()
	if !h.w.RequestQuit() {
		t.Fatal("没有要问的也拦了")
	}
	h.open(c).Buf.Set("丙改了\n")
	if !h.w.CanClose(b) {
		t.Fatal("乙没有要问的也拦了")
	}
	h.w.Closed(b)
	if h.w.CanClose(c) {
		t.Fatal("丙有没保存的没拦")
	}
	h.q.Drain()
	if !c.Win().Shown(c.Ws.Quit.Leave) || h.quits != 0 {
		t.Fatalf("应问丙：leave=%+v quits=%d", c.Ws.Quit.Leave, h.quits)
	}
	h.answer(c, 1)
	if len(h.w.Apps) != 0 || h.quits != 1 {
		t.Errorf("问完丙：%v quits=%d", winPaths(h.w), h.quits)
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws[1:]) {
		t.Errorf("windows = %q", st.Windows)
	}
}

// 换工作区问到一半（等 git 命令中断、或退出的问话被换工作区的盖掉）按过 ⌘Q：照样换过去，退出就不算了，
// 之后的 ⌘Q 从头来，不是只把窗口叫到前面。
func TestWindowsQuitWhileSwitching(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	a.W.Shared.Settings.NoKeepUnsaved = true // 没保存的要问
	h.idle()

	slowOp(a, a.Ws.Repos[0])
	a.Space().OpenWorkspace(ws[1])
	a.Space().LeaveAnswer(1) // 中断并切换：等命令结束
	h.quit()
	if len(h.w.Apps) != 1 || h.w.quitting != a {
		t.Fatalf("还在等时按 ⌘Q：%v", winPaths(h.w))
	}
	h.wait("换到乙", func() bool { return a.Ws.WsPath == ws[1] })
	h.idle()
	if h.w.quitting != nil || h.w.keep != nil {
		t.Errorf("换过去以后还算在退出：%v", h.w.keep)
	}

	h.open(a).Buf.Set("改了\n")
	h.quit()
	if !a.Win().Shown(a.Ws.Quit.Leave) {
		t.Fatalf("⌘Q 没问：%+v", a.Ws.Quit.Leave)
	}
	a.Space().OpenWorkspace(ws[0]) // 菜单栏里点了最近的工作区
	a.Space().LeaveAnswer(1)
	if a.Ws.WsPath != ws[0] {
		t.Fatalf("没换到甲：%s", a.Ws.WsPath)
	}
	h.idle()
	h.quit()
	if len(h.w.Apps) != 0 {
		t.Errorf("没有要问的了，⌘Q 还退不掉：%v", winPaths(h.w))
	}
}

// 关一个窗口应用照旧开着；关最后一个就退出（有没保存的先问，取消就不关），下次启动开回它；
// 只剩一个空窗口、或开的是最近的工作区时不记 windows（和单窗口时的文件一样）。
func TestWindowsLastClosed(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	dir := t.TempDir()
	h := newWinHarness(t, dir)
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	a.W.Shared.Settings.NoKeepUnsaved = true // 没保存的要问
	b := h.w.Open(ws[1], a)
	h.idle()
	h.close(b)
	if !slices.Equal(winPaths(h.w), ws[:1]) || h.quits != 0 {
		t.Fatalf("关乙：%v quits=%d", winPaths(h.w), h.quits)
	}
	st := loadWinState(t, dir)
	if !slices.Equal(st.RecentWs, []string{ws[1], ws[0]}) || !slices.Equal(st.Windows, ws[:1]) {
		t.Errorf("关乙后：recent=%q windows=%q", st.RecentWs, st.Windows)
	}

	h.open(a).Buf.Set("改了\n")
	h.close(a)
	if len(h.w.Apps) != 1 || !a.Win().Shown(a.Ws.Quit.Leave) {
		t.Fatalf("关最后一个、有没保存的：%v leave=%+v", winPaths(h.w), a.Ws.Quit.Leave)
	}
	h.answer(a, 0)
	if len(h.w.Apps) != 1 || h.quits != 0 {
		t.Fatalf("取消了还关：%v quits=%d", winPaths(h.w), h.quits)
	}
	h.close(a)
	h.answer(a, 1)
	if len(h.w.Apps) != 0 || h.quits != 1 {
		t.Fatalf("关最后一个：%v quits=%d", winPaths(h.w), h.quits)
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws[:1]) {
		t.Errorf("windows = %q", st.Windows)
	}
	h = newWinHarness(t, dir)
	h.w.Restore("")
	if !slices.Equal(winPaths(h.w), ws[:1]) {
		t.Errorf("下次启动开的：%v（应是最后关的甲，不是最近的乙）", winPaths(h.w))
	}
	h.idle()
	st = loadWinState(t, dir)
	if st.Windows != nil || st.RecentWs[0] != ws[0] {
		t.Errorf("一个窗口、开的是最近的：windows = %q", st.Windows)
	}

	// 只剩一个空窗口：不记 windows，下次开最近的
	h.w.Open("", nil)
	h.close(h.w.Apps[0])
	h.close(h.w.Apps[0])
	if len(h.w.Apps) != 0 || h.quits != 1 {
		t.Fatalf("关空窗口：%v quits=%d", winPaths(h.w), h.quits)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, workspace.StateFile)); bytes.Contains(b, []byte(`"windows"`)) {
		t.Errorf("只有一个空窗口也记了 windows：\n%s", b)
	}
}

// 菜单项交给 Click 带来的窗口（不是建菜单栏的前台窗口）；带来的不是工作台窗口就给前台的；
// 外面交进来的工作区文件开新窗口、别的给前台窗口；设置改了每个窗口都换；共用的表一个窗口改了别的跟着。
func TestWindowsRouting(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙", "丙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.idle()

	a.W.Win, b.W.Win = new(mygo.Window), new(mygo.Window) // 只拿来比指针
	var item *mygo.MenuItem
	for _, top := range b.BuildMenu().Items() {
		for _, it := range top.Submenu {
			if it.ID == "view.sidebar" {
				item = it
			}
		}
	}
	if item == nil {
		t.Fatal("菜单里没有 view.sidebar")
	}
	sa, sb := a.W.Lay.Sidebar, b.W.Lay.Sidebar
	item.Click(item, a.W.Win)
	h.q.Drain()
	if a.W.Lay.Sidebar == sa || b.W.Lay.Sidebar != sb {
		t.Errorf("乙建的菜单在甲的窗口点：甲 %v→%v，乙 %v→%v", sa, a.W.Lay.Sidebar, sb, b.W.Lay.Sidebar)
	}
	h.w.Focus(b)
	item.Click(item, nil)              // 设置、关于在前面时 mygo 给的是它们（或 nil）
	item.Click(item, new(mygo.Window)) // 再点一次，换回来
	h.q.Drain()
	if b.W.Lay.Sidebar != sb || a.W.Lay.Sidebar == sa {
		t.Errorf("不是工作台窗口：应交给前台的乙")
	}
	// 菜单栏是甲建的：乙到前台要换成自己的；乙建过、样子没变，再到前台（从别的应用切回来）不重建
	a.menuBuilt(a.menuSignature())
	b.menuBuilt(b.menuSignature())
	h.w.Focus(a)
	if h.w.Focused() != a || !a.menuStale(a.menuSignature()) {
		t.Errorf("到前台的窗口要重建别的窗口建的菜单栏：focused=%q", h.w.Focused().Ws.WsPath)
	}
	a.menuBuilt(a.menuSignature())
	h.w.Focus(a)
	if a.menuStale(a.menuSignature()) {
		t.Errorf("自己建的菜单栏、样子没变：回到前台不该重建")
	}
	if !b.menuStale(b.menuSignature()) {
		t.Errorf("甲建过了：乙记着的菜单栏是旧的")
	}
	a.W.Lay.Sidebar = !a.W.Lay.Sidebar
	if !a.menuStale(a.menuSignature()) {
		t.Errorf("勾选项变了要重建")
	}
	a.W.Lay.Sidebar = !a.W.Lay.Sidebar
	a.W.Win, b.W.Win = nil, nil

	// 外面交进来的
	h.w.Route([]string{ws[2]})
	c := h.w.Focused()
	if !slices.Equal(winPaths(h.w), ws) || c.Ws.WsPath != ws[2] {
		t.Fatalf("交进来丙：%v", winPaths(h.w))
	}
	h.w.Route([]string{ws[0]})
	if len(h.w.Apps) != 3 || h.w.Focused() != a || a.Ws.saying.Text != "已经开着工作区 甲" {
		t.Errorf("交进来开着的甲：%v toast=%q", winPaths(h.w), a.Ws.saying.Text)
	}
	h.idle()
	h.w.Focus(a)
	h.w.Route([]string{filepath.Join(roots[2], "README.md")}) // 前台是甲，文件是丙的：进丙
	if h.w.Focused() != c {
		t.Errorf("应把丙叫到前面：%q", h.w.Focused().Ws.WsPath)
	}
	h.wait("丙里打开 README", func() bool { d := c.Ed().CurrentDoc(); return d != nil && d.Buf != nil })
	if len(a.Ed().AllDocs())+len(b.Ed().AllDocs()) != 0 {
		t.Errorf("文件开到别的窗口里了")
	}
	x := testutil.NewRepo(t, "丁")
	e := h.w.Open("", nil)
	h.w.Route([]string{x.Root}) // 空工作区的窗口：目录当工作区打开
	h.q.Drain()
	if e.Ws.WsPath != x.Root || len(h.w.Apps) != 4 {
		t.Errorf("空窗口里交进来目录：%q %v", e.Ws.WsPath, winPaths(h.w))
	}
	h.idle()

	// 设置：改了每个窗口都换（外观、语言在 main 的 OnSettings 里套到每个窗口上）
	a.W.Shared.Settings.Wrap = "all"
	a.Prefs().SettingsChanged()
	for _, o := range h.w.Apps {
		if !reflect.DeepEqual(o.W.Shared.Settings, a.W.Shared.Settings) {
			t.Errorf("%q 的设置没跟着换", o.Ws.WsPath)
		}
	}

	// 共用的表：甲清掉最近的工作区，别的窗口也清掉，谁再存都带不回来
	a.Space().ClearRecentWs()
	b.Flush()
	for _, o := range h.w.Apps {
		if len(o.W.Shared.RecentWs) != 0 {
			t.Errorf("%q 的最近的工作区：%q", o.Ws.WsPath, o.W.Shared.RecentWs)
		}
	}
	if st := loadWinState(t, h.w.store.Dir()); len(st.RecentWs) != 0 {
		t.Errorf("state.json 里还有：%q", st.RecentWs)
	}
}

// 两个窗口共用一个 state.json：谁先存都一样——两个工作区的会话都在、最近的工作区 / 文件和提交信息历史两边加的都在、windows 按槽位；
// 只有一个窗口时写出来的和没有注册表的 App 一字不差。
func TestStoreTwoWindows(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	for _, order := range []string{"甲乙", "乙甲"} {
		dir := t.TempDir()
		h := newWinHarness(t, dir)
		h.w.Restore(ws[0])
		a := h.w.Apps[0]
		b := h.w.Open(ws[1], a)
		h.idle()
		h.open(a)
		h.open(b)
		a.Git().noteCommitMsg("甲的提交")
		b.Git().noteCommitMsg("乙的提交")
		a.Search().noteSearch(search.Query{Text: "甲搜"})
		b.Search().noteSearch(search.Query{Text: "乙搜"})
		a.W.Lay.Sidebar, b.W.Lay.Sidebar = true, true
		first, second := a, b
		if order == "乙甲" {
			first, second = b, a
		}
		first.Flush()
		second.Flush()
		st := loadWinState(t, dir)
		for i := range 2 {
			if s := st.Sessions[ws[i]]; s == nil || len(s.Tabs) != 1 || s.Tabs[0].Path != filepath.Join(roots[i], "README.md") {
				t.Errorf("%s：%s 的会话 %+v", order, ws[i], s)
			}
		}
		recent := []string{filepath.Join(roots[1], "README.md"), filepath.Join(roots[0], "README.md")}
		if !slices.Equal(st.RecentWs, []string{ws[1], ws[0]}) || !slices.Equal(st.Recent, recent) ||
			!slices.Equal(st.CommitMsgs, []string{"乙的提交", "甲的提交"}) || !slices.Equal(st.Windows, ws) {
			t.Errorf("%s：recentWs=%q recent=%q msgs=%q windows=%q", order, st.RecentWs, st.Recent, st.CommitMsgs, st.Windows)
		}
		if want := []workspace.SearchEntry{{Text: "乙搜"}, {Text: "甲搜"}}; !slices.Equal(st.SearchHistory, want) || !slices.Equal(a.W.Shared.SearchHistory, b.W.Shared.SearchHistory) {
			t.Errorf("%s：最近搜索 %+v，两个窗口 %+v / %+v", order, st.SearchHistory, a.W.Shared.SearchHistory, b.W.Shared.SearchHistory)
		}
		if !slices.Equal(a.W.Shared.CommitMsgs, b.W.Shared.CommitMsgs) || !slices.Equal(a.W.Shared.Recent, b.W.Shared.Recent) {
			t.Errorf("%s：两个窗口手里的不一样：%q / %q", order, a.W.Shared.CommitMsgs, b.W.Shared.CommitMsgs)
		}
	}

	// 一个窗口：和没有注册表的 App 写出来的一样
	old, dir := t.TempDir(), t.TempDir()
	o, wait := newTestAppIn(t, ws[0], old)
	o.Start()
	wait("状态", func() bool { return idle(o.Ws.Repos[0])() })
	o.Flush()
	o.Close()
	h := newWinHarness(t, dir)
	h.w.Restore(ws[0])
	h.idle()
	h.w.Apps[0].Flush()
	want, _ := os.ReadFile(filepath.Join(old, workspace.StateFile))
	got, _ := os.ReadFile(filepath.Join(dir, workspace.StateFile))
	if len(want) == 0 || !bytes.Equal(got, want) {
		t.Errorf("一个窗口的 state.json 和以前不一样：\n%s\n以前：\n%s", got, want)
	}
}

// 启动时开回几个窗口：第一个当场开，别的等前一个画完第一帧（Ready）再隔 RestoreGap 开；命令行给的排在最后、
// 错开前台窗口放，开完它在前面；本来就在 windows 里的，开完叫到前面，不然前面是最后一个；打不开的、重复的跳过，不占一次计时；
// 还原中从别处开了的不再开；都开完才调 Restored（main 在这之前攒着外面交进来的路径）。
func TestWindowsRestoreStaggered(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙", "丙")
	dir := t.TempDir()
	saveWindows(t, dir, ws[0], ws[1])
	h := newWinHarness(t, dir)
	h.stagger()
	restored := 0
	h.w.Restored = func() { restored++ }
	h.w.Restore(ws[2])
	a := h.w.Apps[0]
	if !slices.Equal(openPaths(h.w), ws[:1]) || len(h.later) != 0 || !h.w.Restoring() || restored != 0 || h.w.Focused() != a {
		t.Fatalf("Restore 之后只开甲：%v later=%d restored=%d", openPaths(h.w), len(h.later), restored)
	}
	if !slices.Equal(winPaths(h.w), ws) {
		t.Errorf("还原中要记的 windows（开着的 + 没开的）：%v", winPaths(h.w))
	}
	h.tick()
	h.w.Ready(nil)
	if len(h.w.Apps) != 1 || len(h.later) != 0 {
		t.Fatalf("没画完第一帧就开了下一个：%v", openPaths(h.w))
	}
	h.w.Ready(a)
	h.w.Ready(a)
	if len(h.later) != 1 || h.gaps[0] != a.W.Proc.RestoreGap || len(h.w.Apps) != 1 {
		t.Fatalf("甲画完第一帧：later=%d gaps=%v %v", len(h.later), h.gaps, openPaths(h.w))
	}
	h.tick()
	b := h.w.Focused()
	if !slices.Equal(openPaths(h.w), ws[:2]) || b.Ws.WsPath != ws[1] || b.W.Slot != 2 || h.from[b] != nil || restored != 0 {
		t.Fatalf("隔一会儿开乙：%v from=%v restored=%d", openPaths(h.w), h.from[b], restored)
	}
	h.w.Ready(a) // 早就画过的：不再约
	if len(h.later) != 0 {
		t.Fatal("甲的 Ready 又约了一次")
	}
	h.w.Ready(b)
	h.tick()
	c := h.w.Focused()
	if !slices.Equal(openPaths(h.w), ws) || c.Ws.WsPath != ws[2] || h.from[c] != b || h.w.Restoring() || restored != 1 {
		t.Fatalf("命令行给的丙最后开、错开乙：%v from=%v restored=%d", openPaths(h.w), h.from[c], restored)
	}
	h.w.Ready(c)
	if len(h.later) != 0 || restored != 1 {
		t.Errorf("开完了还约：later=%d restored=%d", len(h.later), restored)
	}
	h.idle()
	h.quit()

	// 命令行给的本来就在 windows 里：开完叫到前面；没给：前面是最后一个
	for _, arg := range []string{ws[0], ""} {
		h = newWinHarness(t, dir)
		h.stagger()
		h.w.Restore(arg)
		for len(h.w.Apps) < 3 {
			h.w.Ready(h.w.Focused())
			if len(h.later) != 1 {
				t.Fatalf("命令行给 %q：开了 %v 就停了", arg, openPaths(h.w))
			}
			h.tick()
		}
		want := h.w.Apps[2]
		if arg != "" {
			want = h.w.Apps[0]
		}
		if !slices.Equal(openPaths(h.w), ws) || h.w.Focused() != want || h.w.Restoring() {
			t.Errorf("命令行给 %q：%v focused=%q", arg, openPaths(h.w), h.w.Focused().Ws.WsPath)
		}
		h.idle()
		h.quit()
	}

	// 打不开的、重复的跳过，不占一次计时；还原中从别处开了的不再开
	gone := filepath.Join(t.TempDir(), "没有了")
	saveWindows(t, dir, ws[0], gone, ws[0], ws[1], ws[2])
	h = newWinHarness(t, dir)
	h.stagger()
	h.w.Restore("")
	h.w.Open(ws[2], nil)
	if !slices.Equal(openPaths(h.w), []string{ws[0], ws[2]}) || !slices.Equal(winPaths(h.w), []string{ws[0], ws[2], ws[1]}) {
		t.Fatalf("还原中开丙：%v / %v", openPaths(h.w), winPaths(h.w))
	}
	h.w.Ready(h.w.Apps[0])
	h.tick()
	h.w.Ready(h.w.Find(ws[1]))
	h.tick()
	if !slices.Equal(openPaths(h.w), []string{ws[0], ws[2], ws[1]}) || h.w.Restoring() || len(h.gaps) != 2 {
		t.Errorf("跳过打不开的、重复的、开过的：%v gaps=%v", openPaths(h.w), h.gaps)
	}
	h.idle()
}

// 还原中 ⌘Q：没开的也记进 windows（顺序不变），约好的计时器到点也不再开；有要问的、在问的时候不开，
// 取消退出就当没按过：接着开完，存下的 windows 一直是三个（验收 142：下次启动照样都回来）。
func TestWindowsQuitDuringRestore(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙", "丙")
	dir := t.TempDir()
	saveWindows(t, dir, ws...)
	h := newWinHarness(t, dir)
	h.stagger()
	h.w.Restore("")
	h.idle()
	h.w.Ready(h.w.Apps[0])
	h.quit()
	if len(h.w.Apps) != 0 {
		t.Fatalf("退出后还开着：%v", openPaths(h.w))
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws) {
		t.Fatalf("还原中退出：windows = %q", st.Windows)
	}
	h.tick()
	if len(h.w.Apps) != 0 {
		t.Fatalf("退出了计时器到点还开：%v", openPaths(h.w))
	}

	// 有没保存的：问的时候不开，取消就接着开
	h = newWinHarness(t, dir)
	h.stagger()
	h.w.Restore("")
	a := h.w.Apps[0]
	a.W.Shared.Settings.NoKeepUnsaved = true // 没保存的要问
	h.idle()
	h.open(a).Buf.Set("甲改了\n")
	h.w.Ready(a)
	h.quit()
	if !a.Win().Shown(a.Ws.Quit.Leave) {
		t.Fatalf("应问甲：leave=%+v", a.Ws.Quit.Leave)
	}
	h.tick()
	if len(h.w.Apps) != 1 || len(h.later) != 0 {
		t.Fatalf("问着的时候开了：%v later=%d", openPaths(h.w), len(h.later))
	}
	h.answer(a, 0)
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws) || len(h.later) != 1 || h.quits != 0 {
		t.Fatalf("取消退出：windows = %q later=%d quits=%d", st.Windows, len(h.later), h.quits)
	}
	h.tick()
	h.w.Ready(h.w.Focused())
	h.tick()
	if !slices.Equal(openPaths(h.w), ws) || h.w.Restoring() {
		t.Fatalf("取消后接着开：%v", openPaths(h.w))
	}
	h.idle()
	h.quit()
	h.answer(a, 1)
	if len(h.w.Apps) != 0 || h.quits != 1 {
		t.Fatalf("再退：%v quits=%d", openPaths(h.w), h.quits)
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws) {
		t.Errorf("再退之后 windows = %q", st.Windows)
	}
}

// 还原中关掉唯一开着的窗口：不退出、不开最近的工作区，队列照走（没画完第一帧就关的不用等它）；关掉的下次不开回来；
// 开完了再关最后一个才退出。
func TestWindowsCloseDuringRestore(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙", "丙")
	dir := t.TempDir()
	saveWindows(t, dir, ws...)
	h := newWinHarness(t, dir)
	h.stagger()
	h.w.Restore("")
	h.idle()
	h.close(h.w.Apps[0]) // 还没画完第一帧
	if len(h.w.Apps) != 0 || h.quits != 0 || !h.w.Restoring() || len(h.later) != 1 {
		t.Fatalf("关掉甲：%v quits=%d restoring=%v later=%d", openPaths(h.w), h.quits, h.w.Restoring(), len(h.later))
	}
	if st := loadWinState(t, dir); !slices.Equal(st.Windows, ws[1:]) {
		t.Errorf("关掉甲之后 windows = %q", st.Windows)
	}
	h.tick()
	b := h.w.Focused()
	if !slices.Equal(openPaths(h.w), ws[1:2]) || b.W.Slot != 1 {
		t.Fatalf("接着开乙：%v slot=%d", openPaths(h.w), b.W.Slot)
	}
	h.idle()
	h.w.Ready(b)
	h.close(b) // 画完了才关，计时器已经约了
	if len(h.w.Apps) != 0 || h.quits != 0 || len(h.later) != 1 {
		t.Fatalf("关掉乙：%v quits=%d later=%d", openPaths(h.w), h.quits, len(h.later))
	}
	h.tick()
	if !slices.Equal(openPaths(h.w), ws[2:]) || h.w.Restoring() || h.quits != 0 {
		t.Fatalf("开完丙：%v quits=%d", openPaths(h.w), h.quits)
	}
	h.idle()
	h.close(h.w.Apps[0])
	if len(h.w.Apps) != 0 || h.quits != 1 {
		t.Errorf("开完了关最后一个：%v quits=%d", openPaths(h.w), h.quits)
	}
}

// 只开一个窗口（最常见的）：当场开完、调 Restored，不约计时器、不等第一帧；没记 windows 开最近的也一样。
func TestWindowsRestoreSingle(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	dir := t.TempDir()
	for i, arg := range []string{ws[0], "", ws[1]} {
		if i == 2 {
			saveWindows(t, dir, ws[1])
		}
		h := newWinHarness(t, dir)
		h.stagger()
		restored := 0
		h.w.Restored = func() { restored++ }
		h.w.Restore(arg)
		h.w.Ready(h.w.Apps[0])
		if len(h.w.Apps) != 1 || h.w.Restoring() || restored != 1 || len(h.gaps) != 0 {
			t.Errorf("命令行给 %q：%v restoring=%v restored=%d gaps=%v", arg, openPaths(h.w), h.w.Restoring(), restored, h.gaps)
		}
		h.idle()
		h.quit()
	}
}

// 还原间隔的默认值是按实测定的：前一个窗口启动时多拿的 drawable 第一帧后 ~2.5 s 才还，
// 间隔 2 s 两个窗口的启动峰值还是 322，2.5 s 才降到 259。要改先重新量两个窗口的启动峰值（AGENTS 有量法），再改这里。
func TestRestoreGapDefault(t *testing.T) {
	if System.RestoreGap != 2500*time.Millisecond {
		t.Errorf("System.RestoreGap = %v，实测定的是 2.5s", System.RestoreGap)
	}
}

// 窗口位置存在状态目录的 window-state.json 里（格式同 mygo 默认的那份）：来回一趟不变，没有文件是 nil、不报错，
// 坏了报错（mygo 当没有），目录不在就建。
func TestWindowStateStore(t *testing.T) {
	dir := t.TempDir()
	s := WindowStates(dir)
	if st, err := s.LoadWindowStates(); st != nil || err != nil {
		t.Fatalf("空目录：%v %v", st, err)
	}
	want := map[string]mygo.WindowState{
		"main":     {X: 10, Y: 30, Width: 1440, Height: 880},
		"main-2":   {X: 34, Y: 54, Width: 1440, Height: 880, Maximized: true},
		"settings": {X: 200, Y: 100, Width: 600, Height: 480, FullScreen: true},
	}
	if err := s.SaveWindowStates(want); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "window-state.json"))
	if err != nil || !bytes.Contains(b, []byte(`"maximized": true`)) || !bytes.Contains(b, []byte(`"fullScreen": true`)) ||
		bytes.Count(b, []byte(`"maximized"`)) != 1 || !bytes.HasPrefix(b, []byte("{\n  \"main\": {\n    \"x\": 10,")) {
		t.Fatalf("window-state.json：%v\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(dir, "window-state.json.tmp")); err == nil {
		t.Error("留下了 .tmp")
	}
	if got, err := s.LoadWindowStates(); err != nil || !maps.Equal(got, want) {
		t.Errorf("读回来：%v %v", got, err)
	}
	os.WriteFile(filepath.Join(dir, "window-state.json"), []byte("{"), 0o644)
	if st, err := s.LoadWindowStates(); st != nil || err == nil {
		t.Errorf("坏了的文件：%v %v", st, err)
	}
	sub := WindowStates(filepath.Join(dir, "新目录"))
	if err := sub.SaveWindowStates(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := sub.LoadWindowStates(); !maps.Equal(got, want) {
		t.Errorf("新目录里：%v", got)
	}
}

// 拖到 Dock 图标上的（open -a、第二个实例一样）目录：开着的工作区叫到前面；开着的仓库（或仓库里的目录）叫到前面、跳到那个仓库，
// 是里面的目录时在文件树里选中它；
// 前台是空工作区就在它里面开；别的一个目录开一个新窗口。拖进窗口里的（OpenArgs）照旧问要不要加进当前工作区。
func TestWindowsRouteDirs(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	sub := filepath.Join(roots[1], "子目录")
	if err := os.MkdirAll(sub, 0o755); err != nil { // 开窗口之前就在：文件树读到了才选得中
		t.Fatal(err)
	}
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.idle()

	// 4. 别的：拖进来几个就开几个新窗口
	x, y := testutil.NewRepo(t, "丙"), testutil.NewRepo(t, "丁")
	h.w.Route([]string{x.Root, y.Root})
	h.q.Drain()
	if len(h.w.Apps) != 4 || h.w.Find(absPath(x.Root)) == nil || h.w.Find(absPath(y.Root)) == nil {
		t.Fatalf("两个目录应开两个新窗口：%v", openPaths(h.w))
	}
	if a.Win().Confirming() != nil || (b.Win().Confirming() != nil) {
		t.Errorf("Dock 拖进来的目录不该问加进当前工作区")
	}
	h.idle()

	// 1. 已经是某个窗口的工作区：叫到前面，不再开
	h.w.Focus(a)
	h.w.Route([]string{x.Root})
	if len(h.w.Apps) != 4 || h.w.Focused() != h.w.Find(absPath(x.Root)) {
		t.Errorf("开着的工作区应叫到前面：%v", openPaths(h.w))
	}

	// 2. 是某个窗口里的仓库（或仓库里的目录）：叫到前面、跳到那个仓库
	h.w.Focus(a)
	h.w.Route([]string{sub})
	h.q.Drain()
	if len(h.w.Apps) != 4 || h.w.Focused() != b || b.Ws.Current() == nil || b.Ws.Current().Root != b.Ws.Repos[0].Root {
		t.Errorf("开着的仓库应叫到前面并跳到它：%v focused=%q", openPaths(h.w), h.w.Focused().Ws.WsPath)
	}
	h.wait("文件树里选中交进来的那个目录", func() bool { return selDir(b) == "子目录" })
	h.w.Route([]string{roots[0]})
	h.q.Drain()
	if len(h.w.Apps) != 4 || h.w.Focused() != a {
		t.Errorf("甲的仓库应叫甲到前面：%v", openPaths(h.w))
	}

	// 3. 前台是空工作区：就在它里面开
	e := h.w.Open("", nil)
	z := testutil.NewRepo(t, "戊")
	h.w.Route([]string{z.Root})
	h.q.Drain()
	if e.Ws.WsPath != absPath(z.Root) || len(h.w.Apps) != 5 {
		t.Errorf("空窗口里交进来目录：%q %v", e.Ws.WsPath, openPaths(h.w))
	}
	h.idle()

	// 拖进窗口里的：不开新窗口，问要不要加进当前工作区
	w := testutil.NewRepo(t, "己")
	a.Space().OpenArgs([]string{w.Root}, "")
	if len(h.w.Apps) != 5 || a.Win().Confirming() == nil || a.Win().Confirming().Title != "添加仓库" {
		t.Errorf("窗口内拖放应问加进当前工作区：%v confirm=%+v", openPaths(h.w), a.Win().Confirming())
	}
}

// 前台是空工作区，一次交进来两个目录（第一次用时 `Grove 甲 乙`、一起拖到 Dock 上）：第一个在它里面开，第二个开新窗口。
// 以前两个都排着在它里面开，后一个把前一个换掉。前一个还在问没保存的文件时也一样，不把那一问顶掉。
func TestWindowsRouteDirsIntoEmpty(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		h := newWinHarness(t, t.TempDir())
		h.w.Restore("")
		e := h.w.Apps[0]
		h.idle()
		if dirty {
			f := filepath.Join(t.TempDir(), "草稿.txt")
			if err := os.WriteFile(f, []byte("1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			h.w.Route([]string{f}) // 访达里双击来的文件，不属于哪个仓库
			h.wait("草稿读好", func() bool { d := e.Ed().CurrentDoc(); return d != nil && d.Buf != nil && !d.Loading })
			e.Ed().CurrentDoc().Insert("改")
		}
		x, y := testutil.NewRepo(t, "丙"), testutil.NewRepo(t, "丁")
		h.w.Route([]string{x.Root}) // 分两次交进来
		h.w.Route([]string{y.Root})
		if !dirty { // 丙的仓库里的目录：丙开好了就跳过去，不再开一个窗口
			sub := filepath.Join(x.Root, "子目录")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			h.w.Route([]string{sub})
		}
		h.q.Drain()
		if dirty {
			if l := e.Ws.Quit.Leave; l == nil || l.To != absPath(x.Root) {
				t.Errorf("在问要不要离开去丙：%+v", l)
			}
		} else if e.Ws.WsPath != absPath(x.Root) {
			t.Errorf("空窗口里开的是 %q，应是丙", e.Ws.WsPath)
		}
		if len(h.w.Apps) != 2 || h.w.Find(absPath(y.Root)) == nil {
			t.Errorf("没保存的=%v：丁应开在新窗口里：%q", dirty, openPaths(h.w))
		}
		h.idle()
	}
}

// 只有空工作区开着时交进来一个目录（第一次用时 `open -a Grove 目录`）：没有哪个窗口开着仓库，它所在仓库的根和谁都对不上，
// 不为这个跑 git——那一次 git 在主线程上、窗口显示出来之前。有窗口开着仓库时照旧问（仓库里的子目录要跳到那个仓库）。
func TestWindowsRouteDirNoGitWhenNoRepos(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("没有 git")
	}
	if runtime.GOOS == "windows" {
		t.Skip("假的 git 是 sh 脚本")
	}
	r := dirRepo(t, "web")
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	script := "#!/bin/sh\nfor a; do if [ \"$a\" = --show-toplevel ]; then echo x >> '" + seen + "'; fi; done\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	asked := func() int { // 跑过几次 git rev-parse --show-toplevel
		b, _ := os.ReadFile(seen)
		return len(b) / 2
	}

	h := newWinHarness(t, t.TempDir())
	h.w.Restore("")
	e := h.w.Apps[0]
	h.idle()
	h.w.Route([]string{filepath.Join(r.Root, "docs", "api")}) // 仓库里的子目录：整个仓库开在空窗口里
	if n := asked(); n != 0 {
		t.Errorf("没有窗口开着仓库，交进来目录时跑了 %d 次 git rev-parse --show-toplevel", n)
	}
	h.q.Drain()
	if e.Ws.WsPath != absPath(r.Root) || len(h.w.Apps) != 1 {
		t.Fatalf("空窗口里应开着 web：%q %v", e.Ws.WsPath, openPaths(h.w))
	}
	h.wait("选中 docs/api", func() bool { return selDir(e) == "docs/api" })
	h.idle()

	before := asked()
	h.w.Route([]string{filepath.Join(r.Root, "src")}) // 现在 web 开着：要问 git 它的根，才知道是 web 里的目录
	if asked() == before {
		t.Errorf("有窗口开着仓库时应照旧问 git 目录所在仓库的根")
	}
	h.wait("选中 src", func() bool { return selDir(e) == "src" })
	if len(h.w.Apps) != 1 || h.w.Focused() != e {
		t.Errorf("web 里的目录应叫 web 到前面，不开新窗口：%v", openPaths(h.w))
	}
}

// 这次挑出来的等宽字体记进 state.json（monoFont），下次启动读得回来（fonts.Remember 先用它，不用列系统的字体家族）；
// 没记过的是空的。
func TestWindowsMonoFont(t *testing.T) {
	dir := t.TempDir()
	h := newWinHarness(t, dir)
	if got := h.w.MonoFont(); got != "" {
		t.Fatalf("没记过应是空的，得到 %q", got)
	}
	h.w.Restore("")
	h.w.SetMonoFont("MesloLGS Nerd Font Mono")
	h.q.Drain()
	if again := NewWindows(dir); again.MonoFont() != "MesloLGS Nerd Font Mono" {
		t.Errorf("重新启动读到 %q", again.MonoFont())
	}
	st, err := workspace.LoadState(dir)
	if err != nil || st.MonoFont != "MesloLGS Nerd Font Mono" {
		t.Errorf("state.json 里：%q %v", st.MonoFont, err)
	}
}

// 程序坞菜单：最近的工作区里没开着的（开着的系统自己列窗口），点了开新窗口；清除最近工作区后只剩"新建窗口"。
func TestDockMenu(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙", "丙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	c := h.w.Open(ws[2], a)
	h.w.Open(ws[1], a)
	h.idle()
	h.close(c) // 丙关掉了，还在最近的工作区里
	if !slices.Equal(winPaths(h.w), ws[:2]) {
		t.Fatalf("开着的：%v", winPaths(h.w))
	}

	labels := func(m *mygo.Menu) (out []string) {
		for _, it := range m.Items() {
			out = append(out, it.Label)
		}
		return out
	}
	m := a.DockMenu()
	if want := []string{"最近的工作区", WsLabel(ws[2]), "", "新建窗口"}; !slices.Equal(labels(m), want) {
		t.Fatalf("程序坞菜单 %q，应是 %q", labels(m), want)
	}
	if !m.Items()[0].Disabled {
		t.Errorf("\"最近的工作区\"是标题，应不可点")
	}
	os.Rename(ws[2], ws[2]+".拿走") // 硬盘没接上：还列着，灰的，悬停说为什么
	h.q.Drain()
	a.Ws.Space.looked = time.Time{}
	gone := func() bool {
		return slices.Contains(a.Space().RecentWorkspaces(), RecentWorkspace{Path: ws[2], Gone: true})
	}
	h.wait("看出丙不在了", gone)
	if it := a.DockMenu().Items()[1]; it.Label != WsLabel(ws[2]) || !it.Disabled || it.ToolTip != ws[2]+"\n找不到，硬盘可能没有接上" {
		t.Errorf("丙不在了：%+v", it)
	}
	for _, it := range a.recentMenu().Submenu {
		if it.Label == WsLabel(ws[2]) != it.Disabled {
			t.Errorf("文件菜单里只有丙是灰的：%+v", it)
		}
	}
	sig := a.menuSignature()
	os.Rename(ws[2]+".拿走", ws[2])
	a.Ws.Space.looked = time.Time{}
	h.wait("丙回来了", func() bool { return !gone() })
	if a.menuSignature() == sig {
		t.Error("丙回来了，菜单没重建")
	}
	item := a.DockMenu().Items()[1]
	item.Click(item, nil) // 程序坞菜单点的时候可能没有前台窗口
	h.q.Drain()
	h.idle()
	if len(h.w.Apps) != 3 || h.w.Find(ws[2]) == nil {
		t.Errorf("点了丙：开着的 %v", winPaths(h.w))
	}
	if got := labels(a.DockMenu()); !slices.Equal(got, []string{"新建窗口"}) {
		t.Errorf("都开着时程序坞菜单 %q", got)
	}

	h.close(h.w.Find(ws[2]))
	a.Space().ClearRecentWs()
	if got := labels(a.DockMenu()); !slices.Equal(got, []string{"新建窗口"}) {
		t.Errorf("清除最近工作区后程序坞菜单 %q", got)
	}
}

// 在一个窗口的文件树里 ⌘C，到另一个窗口里 ⌘V：复制的文件几个窗口共用一份，后复制的算数；
// 换了工作区、关了复制的那个窗口之后还能粘贴。
func TestWindowsCopyPaste(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙", "丙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], nil)
	a.W.Proc.SetCopiedFiles(nil)
	t.Cleanup(func() { a.W.Proc.SetCopiedFiles(nil) })
	h.idle()

	if a.Tree().CanPaste() || b.Tree().CanPaste() {
		t.Fatal("还没复制过，不该能粘贴")
	}
	has := func(root, name, want string) func() bool {
		return func() bool {
			got, err := os.ReadFile(filepath.Join(root, name))
			return err == nil && string(got) == want
		}
	}
	copyReadme := func(a *App) {
		a.Tree().CopyRows([]TreeRow{{Repo: a.Ws.Repos[0], Path: "README.md"}})
	}

	copyReadme(a)
	if !b.Tree().CanPaste() {
		t.Fatal("甲里复制了，乙里粘贴还灰着")
	}
	b.Tree().PasteChosen() // 没有光标：粘贴到当前仓库的根，重名的加"副本"
	h.wait("粘贴到乙", has(roots[1], "README 副本.md", "甲\n"))
	h.wait("乙里能撤销", func() bool { return len(b.Ws.Tree.Undo) == 1 })
	if len(a.Ws.Tree.Undo) != 0 {
		t.Errorf("粘贴在乙里做的，甲里不该有能撤销的：%v", a.Ws.Tree.Undo)
	}

	// 反过来：乙里后复制的换掉甲里先复制的
	copyReadme(b)
	a.Tree().PasteChosen()
	h.wait("粘贴到甲", has(roots[0], "README 副本.md", "乙\n"))
	h.idle()

	// 甲换到丙、乙关了：还是能粘贴
	a.Space().OpenWorkspace(ws[2])
	h.close(b)
	h.idle()
	if a.Ws.WsPath != ws[2] || len(h.w.Apps) != 1 {
		t.Fatalf("换到丙、关掉乙：%v", winPaths(h.w))
	}
	a.Tree().PasteChosen()
	h.wait("粘贴到丙", has(roots[2], "README 副本.md", "乙\n"))
	h.idle()
}

// 两个窗口的工作区里有同一个仓库：在一个窗口里改名、移动，另一个窗口里开着的标签也跟过去，没保存的改动留着，
// 存盘写到新路径，不把旧文件又建出来。
func TestWindowsRenameFollowed(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	both := testutil.NamedWorkspace(t, "两个", roots[1], roots[0])
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(both, nil)
	h.idle()
	r := b.RepoFor(roots[0])
	d := b.Ed().OpenFile(r, "README.md", true)
	other := b.Ed().OpenFile(b.Ws.Repos[0], "README.md", true)
	h.wait("乙窗口读好", func() bool { return d.Buf != nil && !d.Loading && other.Buf != nil })
	d.Buf.Set("没保存的\n")

	if err := a.Tree().rename(a.Ws.Repos[0], "README.md", "GUIDE.md"); err != nil {
		t.Fatal(err)
	}
	h.idle()
	if d.Rel != "GUIDE.md" || d.Abs != filepath.Join(roots[0], "GUIDE.md") || d.Buf.String() != "没保存的\n" || other.Rel != "README.md" {
		t.Fatalf("另一个窗口的标签：%s %q；别的仓库的 %s", d.Abs, d.Buf, other.Rel)
	}
	if err := b.Ed().WriteDoc(d, true); err != nil {
		t.Fatal(err)
	}
	h.idle()
	if testutil.Exists(filepath.Join(roots[0], "README.md")) || testutil.ReadFile(t, filepath.Join(roots[0], "GUIDE.md")) != "没保存的\n" {
		t.Errorf("存盘没写到新路径")
	}
}

// 没保存的留得住：⌘Q 一个也不问，下次启动每个窗口里都还在。
func TestWindowsQuitKeepsUnsaved(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	dir := t.TempDir()
	h := newWinHarness(t, dir)
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.idle()
	names := []string{h.open(a).Rel, h.open(b).Rel}
	h.open(a).Buf.Set("甲改了\n")
	h.open(b).Buf.Set("乙改了\n")
	h.quit()
	if len(h.w.Apps) != 0 {
		t.Fatalf("⌘Q 没走成：%v", openPaths(h.w))
	}
	for i, r := range roots {
		if got := readFile(t, r, names[i]); strings.Contains(got, "改了") {
			t.Fatalf("动了用户的文件：%q", got)
		}
	}

	h = newWinHarness(t, dir)
	h.w.Restore("")
	h.idle()
	n := 0
	for _, a := range h.w.Apps {
		for _, d := range a.Ed().LiveDocs() {
			h.wait("读好", func() bool { return !d.Loading })
			if d.Modified() && strings.HasSuffix(d.Buf.String(), "改了\n") {
				n++
			}
		}
	}
	if n != 2 {
		t.Fatalf("放回来 %d 个，要 2 个（%d 个窗口）", n, len(h.w.Apps))
	}
}
