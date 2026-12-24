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
