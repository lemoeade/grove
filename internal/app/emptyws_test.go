package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// looseFile 在一个不是仓库的临时目录里写一个文件，返回它的路径。
func looseFile(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(name+"\n二\n三\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func docPaths(a *App) (ps []string) {
	for _, d := range a.Ed().AllDocs() {
		ps = append(ps, d.Abs)
	}
	return ps
}

// 空窗口里开着的文件：退出后再开还在那个窗口里，和有工作区的窗口混着开也对得上；没开着文件的空窗口不占一份。
func TestLooseFilesRestored(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲")
	dir := t.TempDir()
	h := newWinHarness(t, dir)
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	one, two := looseFile(t, "one.txt"), looseFile(t, "two.txt")
	h.w.Open("", a) // 第一个空窗口：什么都没开
	e := h.w.Open("", a)
	for _, p := range []string{one, two} {
		d := e.Ed().OpenPath(p)
		h.wait(p+" 读进来", func() bool { return d.Buf != nil })
	}
	e.Ed().SelectDoc(0)
	h.idle()
	h.quit()

	st := loadWinState(t, dir)
	if !slices.Equal(st.Windows, []string{ws[0], "", ""}) || len(st.Loose) != 2 || len(st.Loose[0].Tabs) != 0 || len(st.Loose[1].Tabs) != 2 {
		t.Fatalf("windows=%q loose=%+v", st.Windows, st.Loose)
	}
	if st.Sessions[""] != nil {
		t.Error("空工作区的文件记进了按工作区的会话")
	}

	h = newWinHarness(t, dir)
	h.w.Restore("")
	if len(h.w.Apps) != 3 {
		t.Fatalf("还原：%q", winPaths(h.w))
	}
	if ps := docPaths(h.w.Apps[1]); len(ps) != 0 {
		t.Errorf("第一个空窗口里有 %q", ps)
	}
	e = h.w.Apps[2]
	if ps := docPaths(e); !slices.Equal(ps, []string{one, two}) || e.Ed().CurrentDoc().Abs != one {
		t.Errorf("第二个空窗口：%q，当前 %v", ps, e.Ed().CurrentDoc())
	}
	h.idle()
	h.quit()
	if st := loadWinState(t, dir); len(st.Loose) != 2 || len(st.Loose[1].Tabs) != 2 {
		t.Errorf("再退一次就没了：%+v", st.Loose)
	}
}

// 只有一个空窗口：开着文件时下次照样开回来，什么都没开时和以前一样开最近的工作区。
func TestLooseFilesOnlyWindow(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲")
	dir := t.TempDir()
	st := workspace.Default()
	st.RecentWs, st.Windows = []string{ws[0]}, []string{""}
	st.Loose = []*workspace.Session{{Active: 0, Tabs: []workspace.Tab{{Path: looseFile(t, "one.txt")}}}}
	if err := workspace.SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	h := newWinHarness(t, dir)
	h.w.Restore("")
	a := h.w.Apps[0]
	if len(h.w.Apps) != 1 || a.Ws.WsPath != "" || len(a.Ed().AllDocs()) != 1 {
		t.Fatalf("该开回空窗口里的文件：%q %q", winPaths(h.w), docPaths(a))
	}
	h.idle()
	a.Ed().CloseDoc(a.Ed().CurrentDoc())
	h.quit()
	if st := loadWinState(t, dir); len(st.Windows) != 0 || len(st.Loose) != 0 {
		t.Errorf("文件关掉了：windows=%q loose=%+v", st.Windows, st.Loose)
	}
	h = newWinHarness(t, dir)
	h.w.Restore("")
	if ps := openPaths(h.w); !slices.Equal(ps, ws) {
		t.Errorf("没开着文件时开最近的：%q", ps)
	}
	h.idle()
}

// 空工作区里开着一个文件：侧栏知道它在哪个仓库里，打开那个仓库以后它还开着、光标还在原处；仓库外的文件不带过去。
func TestOpenAroundKeepsFile(t *testing.T) {
	r := testutil.NewRepo(t, "solo")
	r.Write("src/main.go", "package main\n\nfunc main() {}\n")
	r.Write("other.txt", "x\n")
	r.Commit("一")
	a, wait := newTestAppIn(t, "", t.TempDir())
	a.Start()
	beat := func(cond func() bool) func() bool {
		return func() bool { a.BeginFrame(); a.EndFrame(); return cond() }
	}

	out := a.Ed().OpenPath(looseFile(t, "note.txt"))
	wait("note 读进来", beat(func() bool { return out.Buf != nil }))
	if f, root := a.Space().AroundRepo(); f != "" || root != "" {
		t.Errorf("不在仓库里：%q %q", f, root)
	}
	d := a.Ed().OpenPath(filepath.Join(r.Root, "src", "main.go"))
	root := testutil.RealPath(t, r.Root)
	wait("找到它的仓库", beat(func() bool { _, got := a.Space().AroundRepo(); return d.Buf != nil && got == root }))
	if f, _ := a.Space().AroundRepo(); f != "main.go" {
		t.Errorf("文件名：%q", f)
	}
	a.Ed().SelectDoc(0)
	wait("换到仓库外的文件就不说了", beat(func() bool { _, got := a.Space().AroundRepo(); return got == "" }))
	a.Ed().SelectDoc(1)
	wait("又换回来", beat(func() bool { _, got := a.Space().AroundRepo(); return got == root }))

	a.Space().OpenAround()
	if a.Ws.WsPath != root || len(a.Ws.Repos) != 1 {
		t.Fatalf("没打开仓库：%q", a.Ws.WsPath)
	}
	cur := a.Ed().CurrentDoc()
	if cur == nil || len(a.Ed().AllDocs()) != 1 || cur.Root != a.Ws.Repos[0].Root || cur.Rel != "src/main.go" {
		t.Fatalf("文件该接着开着，只有它：%q 当前 %+v", docPaths(a), cur)
	}
	wait("读进来", beat(func() bool { return cur.Buf != nil && idle(a.Ws.Repos[0])() }))
	if _, got := a.Space().AroundRepo(); got != "" {
		t.Errorf("有工作区了还在说：%q", got)
	}
}

// 最近的工作区：磁盘上找不到的还在表里，标着 Gone；接回来了隔一会儿就又能点。
func TestRecentWorkspacesGone(t *testing.T) {
	a, wait := newTestAppIn(t, "", t.TempDir())
	now := time.Now()
	a.W.Host.clock = func() time.Time { return now }
	disk := filepath.Join(t.TempDir(), "disk")
	here := t.TempDir()
	a.W.Shared.RecentWs = []string{disk, here}
	want := func(gone bool) []RecentWorkspace { return []RecentWorkspace{{disk, gone}, {here, false}} }
	if got := a.Space().RecentWorkspaces(); !slices.Equal(got, want(true)) {
		t.Fatalf("最近的：%+v", got)
	}
	if err := os.Mkdir(disk, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := a.Space().RecentWorkspaces(); !slices.Equal(got, want(true)) {
		t.Errorf("刚看过，不该又看：%+v", got)
	}
	now = now.Add(recentLook + time.Second)
	wait("接回来了", func() bool { return slices.Equal(a.Space().RecentWorkspaces(), want(false)) })
}

// 快速打开里的最近工作区：空工作区里一打开就是它们，敲字就筛；有工作区时敲了字才有，排在文件后面、不预选。
// 回车在这个窗口打开，⌘回车在新窗口打开。
func TestPaletteWorkspaces(t *testing.T) {
	ws, _ := winWorkspaces(t, "alpha", "beta", "gamma")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore("")
	a := h.w.Apps[0]
	a.W.Shared.RecentWs = append(slices.Clone(ws), filepath.Join(t.TempDir(), "没有了"))
	names := func() (ns []string) {
		for _, it := range a.Palette().st().Items {
			if it.Kind == ItemWorkspace {
				ns = append(ns, it.Text)
			}
		}
		return ns
	}
	a.Palette().OpenPalette("")
	a.Palette().UpdatePalette()
	if got := names(); !slices.Equal(got, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("空工作区里一打开：%q", got)
	}
	a.Palette().st().Text = "bet"
	a.Palette().UpdatePalette()
	if got := names(); !slices.Equal(got, []string{"beta"}) || a.Palette().st().Sel != 0 {
		t.Fatalf("敲 bet：%q sel=%d", got, a.Palette().st().Sel)
	}
	a.Palette().AcceptPaletteSide(0) // ⌘回车
	if len(h.w.Apps) != 2 || h.w.Apps[1].Ws.WsPath != ws[1] || a.Ws.WsPath != "" {
		t.Fatalf("⌘回车该开新窗口：%q", openPaths(h.w))
	}
	h.idle()

	a.Palette().OpenPalette("")
	a.Palette().st().Text = "alph"
	a.Palette().UpdatePalette()
	a.Palette().AcceptPalette(0)
	if a.Ws.WsPath != ws[0] || len(h.w.Apps) != 2 {
		t.Fatalf("回车该在这个窗口打开：%q", openPaths(h.w))
	}
	h.idle()

	a.Palette().OpenPalette("")
	a.Palette().UpdatePalette()
	if got := names(); len(got) != 0 {
		t.Errorf("有工作区时一打开不列：%q", got)
	}
	a.Palette().st().Text = "gamm"
	h.wait("敲 gamm", func() bool { a.Palette().UpdatePalette(); return len(names()) == 1 })
	if st := a.Palette().st(); st.Sel >= 0 {
		t.Errorf("会换掉工作区的不预选：sel=%d note=%q", st.Sel, st.Note)
	}
}
