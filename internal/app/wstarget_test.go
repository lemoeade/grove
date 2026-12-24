package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// dirRepo 是有 docs、docs/api 和 src 三个目录的仓库。
func dirRepo(t *testing.T, name string) *testutil.Repo {
	t.Helper()
	r := testutil.NewRepo(t, name)
	r.Write("README.md", "一\n")
	r.Write("docs/index.md", "二\n") // 不然 docs/api 是合并的一行
	r.Write("docs/api/a.md", "a\n")
	r.Write("src/b.go", "package b\n")
	r.Commit("一")
	return r
}

// selDir 是文件树里选中的那个目录，没选中目录时是空的。
func selDir(a *App) string {
	if row, ok := a.Tree().CurRow(); ok && row.Dir {
		return row.Path
	}
	return ""
}

// 打开仓库里的一个子目录：工作区是整个仓库（名字、最近的工作区里都是它），文件树展开到那个子目录、选中它。
func TestOpenSubdir(t *testing.T) {
	r := dirRepo(t, "web")
	a, wait := newTestAppIn(t, "", t.TempDir())
	t.Cleanup(a.Close)
	a.Start()
	a.Space().OpenWorkspace(filepath.Join(r.Root, "docs", "api"))
	if a.Ws.WsPath != r.Root || a.Ws.WsName() != "web" || len(a.Ws.Repos) != 1 || a.Ws.saying.Text != "已打开工作区 web" {
		t.Fatalf("打开子目录：%q %v %q", a.Ws.WsPath, repoRoots(a), a.Ws.saying.Text)
	}
	wait("选中 docs/api", func() bool { return selDir(a) == "docs/api" })
	if !slices.Equal(a.W.Shared.RecentWs, []string{r.Root}) {
		t.Errorf("最近的工作区：%v", a.W.Shared.RecentWs)
	}

	// 开着这个仓库时再打开它的另一个子目录：只是选中，不换、也不说“已经开着”
	wait("状态", idle(a.Ws.Repos[0]))
	ws := a.Ws
	a.Ws.saying = Saying{}
	a.Space().OpenWorkspace(filepath.Join(r.Root, "src"))
	if a.Ws != ws || a.Ws.saying.Text != "" || selDir(a) != "src" {
		t.Errorf("同一个仓库的另一个子目录：换了=%v 提示=%q 选中=%q", a.Ws != ws, a.Ws.saying.Text, selDir(a))
	}
}

// findWs：仓库的根、有自己的 .git 的子目录、普通文件夹都是它自己；子目录是上面的仓库，照给的写法。
func TestFindWs(t *testing.T) {
	r := dirRepo(t, "web")
	inner := testutil.NewRepo(t, "里面")
	in := filepath.Join(r.Root, "vendor", "里面")
	if err := os.MkdirAll(filepath.Dir(in), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(inner.Root, in); err != nil {
		t.Fatal(err)
	}
	away := t.TempDir()
	link := filepath.Join(away, "链接")
	docs := filepath.Join(away, "文档")
	for from, to := range map[string]string{link: r.Root, docs: filepath.Join(r.Root, "docs")} {
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ p, path, dir string }{
		{r.Root, r.Root, ""},
		{filepath.Join(r.Root, "docs"), r.Root, filepath.Join(r.Root, "docs")},
		{in, in, ""},
		{away, away, ""},
		{link, link, ""},
		{filepath.Join(link, "docs", "api"), link, filepath.Join(link, "docs", "api")},
		{docs, testutil.RealPath(t, r.Root), docs}, // 从别处链接进来的：只能用 git 报的写法
	} {
		got, err := findWs(c.p)
		if err != nil || got.path != c.path || got.dir != c.dir {
			t.Errorf("findWs(%q) = %q %q（%v），应是 %q %q", c.p, got.path, got.dir, err, c.path, c.dir)
		}
	}
	if _, err := findWs(filepath.Join(away, "没有")); err == nil {
		t.Error("没有的目录应报错")
	}
}

// 老版本里打开子目录，工作区就是那个子目录：开回窗口时归到仓库名下，标签还在，最近的工作区里只剩仓库。
func TestSubdirTakenOver(t *testing.T) {
	r := dirRepo(t, "web")
	sub, dir := filepath.Join(r.Root, "docs"), t.TempDir()
	h := newWinHarness(t, dir)
	h.w.Restore(r.Root)
	a := h.w.Apps[0]
	h.idle()
	h.open(a)
	h.quit()
	st := loadWinState(t, dir)
	st.Sessions[sub] = st.Sessions[r.Root]
	delete(st.Sessions, r.Root)
	st.Windows, st.RecentWs = []string{sub, ""}, []string{sub}
	if err := workspace.SaveState(dir, st); err != nil {
		t.Fatal(err)
	}

	h = newWinHarness(t, dir)
	h.w.Restore("")
	a = h.w.Apps[0]
	if a.Ws.WsPath != r.Root || !slices.Equal(a.W.Shared.RecentWs, []string{r.Root}) || len(a.Ed().LiveDocs()) != 1 {
		t.Errorf("归到仓库名下：%q 最近 %v，%d 个标签", a.Ws.WsPath, a.W.Shared.RecentWs, len(a.Ed().LiveDocs()))
	}
	h.wait("选中 docs", func() bool { return selDir(a) == "docs" })
	h.idle()

	// 开在别的窗口里的仓库的子目录：叫到前面、选中
	b := h.w.Apps[1]
	h.w.Focus(b)
	b.Space().OpenWorkspace(filepath.Join(r.Root, "src"))
	h.q.Drain()
	if len(h.w.Apps) != 2 || h.w.Focused() != a || b.Ws.WsPath != "" || selDir(a) != "src" {
		t.Errorf("开着的仓库的子目录：%v 选中 %q", openPaths(h.w), selDir(a))
	}
}

// 打开面板上的说明：开着工作区时才说会换掉它。
func TestOpenPanelMessage(t *testing.T) {
	r := dirRepo(t, "web")
	a, _ := newTestAppIn(t, "", t.TempDir())
	t.Cleanup(a.Close)
	a.Start()
	got := make(chan string, 1)
	a.W.Host.OpenDialog = func(o mygo.OpenDialogOptions) ([]string, error) { got <- o.Message; return nil, nil }
	const tail = "；会换掉现在的工作区"
	for _, choose := range []func(){a.Space().ChooseFolder, a.Space().ChooseWsFile} {
		choose()
		if msg := <-got; msg == "" || strings.Contains(msg, "换掉") {
			t.Errorf("空工作区里：%q", msg)
		}
	}
	a.Space().OpenWorkspace(r.Root)
	for _, choose := range []func(){a.Space().ChooseFolder, a.Space().ChooseWsFile} {
		choose()
		if msg := <-got; !strings.HasSuffix(msg, tail) {
			t.Errorf("开着工作区时：%q", msg)
		}
	}
}

// 外面交进来的文件进开着它仓库的窗口：几个文件各归各的，最后一个的在最前面；仓库套着仓库时是最里层的；两个窗口都开着这个
// 仓库时是前台的；不在哪个仓库里的进已经开着它的窗口，都没有就进前台的。
func TestRouteFileHome(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.idle()
	fa, fb := filepath.Join(roots[0], "README.md"), filepath.Join(roots[1], "README.md")
	loose := filepath.Join(t.TempDir(), "草稿.txt")
	if err := os.WriteFile(loose, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tabs := func(a *App) (l []string) {
		for _, d := range a.Ed().AllDocs() {
			l = append(l, filepath.Base(filepath.Dir(d.Abs))+"/"+filepath.Base(d.Abs))
		}
		return l
	}
	name := func(p string) string { return filepath.Base(filepath.Dir(p)) + "/" + filepath.Base(p) }
	h.w.Focus(b)
	h.w.Route([]string{fb, loose, fa})
	h.q.Drain()
	if h.w.Focused() != a || !slices.Equal(tabs(a), []string{name(fa)}) || !slices.Equal(tabs(b), []string{name(fb), name(loose)}) {
		t.Fatalf("甲 %q，乙 %q，前台 %q", tabs(a), tabs(b), h.w.Focused().Ws.WsPath)
	}
	h.w.Route([]string{loose}) // 前台是甲，乙里开着它
	h.q.Drain()
	if h.w.Focused() != b || len(tabs(a)) != 1 || len(tabs(b)) != 2 {
		t.Errorf("已经开着的文件：甲 %q，乙 %q，前台 %q", tabs(a), tabs(b), h.w.Focused().Ws.WsPath)
	}
	h.w.Focus(a)
	a.Ed().OpenPath(fb) // “打开文件…”照旧开在这个窗口
	if len(tabs(a)) != 2 || h.w.Focused() != a {
		t.Errorf("在甲里打开乙的文件：%q", tabs(a))
	}

	if err := a.Repos().AddRepoDir(roots[1]); err != nil { // 两个窗口都有乙的仓库
		t.Fatal(err)
	}
	for _, x := range []*App{b, a} {
		h.w.Focus(x)
		if got := h.w.homeOf(fb); got != x {
			t.Errorf("两个窗口都有：应是前台的 %q，是 %q", x.Ws.WsPath, got.Ws.WsPath)
		}
	}
	h.idle()

	outer := dirRepo(t, "outer")
	in := filepath.Join(outer.Root, "vendor", "inner")
	testutil.GitOut(t, outer.Root, "init", "-q", in)
	f := filepath.Join(in, "x.txt")
	if err := os.WriteFile(f, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := h.w.Open(outer.Root, a)
	i := h.w.Open(in, a)
	h.w.Focus(o)
	if got := h.w.homeOf(f); got != i || h.w.homeOf(filepath.Join(outer.Root, "README.md")) != o {
		t.Errorf("套着的仓库：应是里层的窗口，是 %q", got.Ws.WsPath)
	}
	h.idle()
}

// 外面交进来的工作区文件：前台是空窗口就开在它里面，不另开；一起来两个，第二个开新窗口；开着的叫到前面，空窗口留着。
func TestRouteWsFileIntoEmpty(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore("")
	e := h.w.Apps[0]
	h.w.Route(ws)
	h.q.Drain()
	if !slices.Equal(openPaths(h.w), ws) || e.Ws.WsPath != ws[0] {
		t.Fatalf("空窗口里交进来两个工作区文件：%q", openPaths(h.w))
	}
	h.idle()
	e = h.w.Open("", nil)
	h.w.Route(ws[:1])
	h.q.Drain()
	if len(h.w.Apps) != 3 || h.w.Focused() != h.w.Apps[0] || e.Ws.WsPath != "" {
		t.Errorf("开着的应叫到前面：%q，前台 %q", openPaths(h.w), h.w.Focused().Ws.WsPath)
	}
}

// 启动时该开的工作区找不到：开了别的就说换成了哪个，少开了窗口就说少的是哪几个；写坏了的说打不开。
func TestStartMissed(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙", "丙")
	away := filepath.Join(t.TempDir(), "丁.code-workspace")
	bad := filepath.Join(t.TempDir(), "坏.code-workspace")
	if err := os.WriteFile(bad, []byte("不是 JSON"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		windows, recent []string
		open            []string
		say             string
	}{
		{nil, []string{away, ws[1], ws[0]}, ws[1:2], "找不到 丁，打开了 乙"},
		{nil, []string{bad, ws[1]}, ws[1:2], "坏 打不开，打开了 乙"},
		{[]string{away}, []string{ws[2], away}, ws[2:], "找不到 丁，打开了 丙"}, // 关窗口时剩的那个不是最近的
		{[]string{away, bad}, []string{ws[0]}, ws[:1], "丁、坏 打不开，打开了 甲"},
		{[]string{ws[0], away, ws[1]}, ws, ws[:2], "找不到 丁，硬盘可能没有接上"},
		{[]string{ws[0], bad}, ws, ws[:1], "坏 打不开"},
		{[]string{away}, []string{away}, []string{""}, "最近的工作区都打不开了"},
		{ws[:2], ws, ws[:2], ""},
		{nil, nil, []string{""}, ""},
	} {
		dir := t.TempDir()
		if err := workspace.SaveState(dir, workspace.State{Shared: &workspace.Shared{RecentWs: c.recent}, Windows: c.windows}); err != nil {
			t.Fatal(err)
		}
		h := newWinHarness(t, dir)
		h.w.Restore("")
		if f := h.w.Focused(); !slices.Equal(openPaths(h.w), c.open) || f.Ws.saying.Text != c.say {
			t.Errorf("windows=%q recent=%q：开了 %q，说 %q；应是 %q，说 %q", c.windows, c.recent, openPaths(h.w), f.Ws.saying.Text, c.open, c.say)
		}
		for _, p := range c.windows {
			if !slices.Contains(h.w.shared.RecentWs, p) {
				t.Errorf("%q 应在最近的工作区里：%q", p, h.w.shared.RecentWs)
			}
		}
		h.idle()
		h.quit()
	}
}
