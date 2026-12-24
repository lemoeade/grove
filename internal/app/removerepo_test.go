package app

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 移除一个仓库：提示上说移除了哪个，能撤销——回到原来的地方，展开着的还展开着，当前仓库也换回去。加进来的、工作区自己的都一样。
func TestUndoRemoveRepo(t *testing.T) {
	ra, rb := dirRepo(t, "a"), dirRepo(t, "b")
	rx, ry := dirRepo(t, "x"), dirRepo(t, "y")
	rx.Root, ry.Root = testutil.RealPath(t, rx.Root), testutil.RealPath(t, ry.Root) // 加进来的是 git 报的根
	a, wait := newTestApp(t, testutil.Workspace(t, ra.Root, rb.Root))
	t.Cleanup(a.Close)
	a.Start()
	for _, r := range []string{rx.Root, ry.Root} {
		if err := a.Repos().AddRepoDir(r); err != nil {
			t.Fatal(err)
		}
	}
	opened := func(root string) bool {
		return slices.Contains(slices.Collect(maps.Keys(FilesOf(a.RepoFor(root)).Open)), "docs/api")
	}
	all := repoRoots(a)
	for _, root := range []string{rb.Root, rx.Root} {
		r := a.RepoFor(root)
		wait("状态", idle(r))
		a.UseRepo(r)
		a.Tree().Reveal(r, "docs/api/a.md")
		wait("展开", func() bool { return opened(root) })
		added := slices.Clone(a.Ws.Added)
		a.Repos().RemoveRepo(r)
		if a.RepoFor(root) != nil || a.Ws.saying.Text != "已移除 "+r.Name || a.Ws.saying.Action != "撤销" {
			t.Fatalf("移除 %s：%v 提示 %q %q", r.Name, repoRoots(a), a.Ws.saying.Text, a.Ws.saying.Action)
		}
		a.Ws.saying.Run()
		if got := repoRoots(a); !slices.Equal(got, all) || a.Ws.Current() == nil || a.Ws.Current().Root != root {
			t.Fatalf("撤销移除 %s：%v，当前 %v", r.Name, got, a.Ws.Current())
		}
		if !slices.Equal(a.Ws.Added, added) || len(a.Ws.Hidden) != 0 {
			t.Errorf("撤销移除 %s：added=%v hidden=%v", r.Name, a.Ws.Added, a.Ws.Hidden)
		}
		if !opened(root) {
			t.Errorf("撤销移除 %s 以后目录折起来了", r.Name)
		}
	}

	// 撤销之前已经加回来了：什么都不做
	wait("状态", idle(a.RepoFor(rx.Root)))
	a.Repos().RemoveRepo(a.RepoFor(rx.Root))
	undo := a.Ws.saying
	if err := a.Repos().AddRepoDir(rx.Root); err != nil {
		t.Fatal(err)
	}
	was := repoRoots(a)
	undo.Run()
	if got := repoRoots(a); !slices.Equal(got, was) {
		t.Errorf("加回来以后再撤销：%v，应是 %v", got, was)
	}
}

// 找回移除的工作区仓库：一个一个来，或者全部；菜单里写名字，有重名的带上在哪个目录。工作区里已经没有的不列。
func TestHiddenRepos(t *testing.T) {
	ra, rb, rc := dirRepo(t, "a"), dirRepo(t, "b"), dirRepo(t, "c")
	b2 := dirRepo(t, "b")
	a, _ := newTestApp(t, testutil.Workspace(t, ra.Root, rb.Root, rc.Root, b2.Root))
	t.Cleanup(a.Close)
	labels := func() (out []string) {
		for _, h := range a.Repos().HiddenRepos() {
			out = append(out, h.Label)
		}
		return out
	}
	sub := func() (out []string) {
		m := a.hiddenMenu()
		if m == nil {
			return nil
		}
		for _, it := range m.Submenu {
			out = append(out, it.Label)
		}
		return out
	}
	if labels() != nil || sub() != nil || Find("repo.showHidden").Enabled(a) {
		t.Fatalf("没有移除过：%v %v", labels(), sub())
	}
	sig := a.menuSignature()
	a.Repos().RemoveRepo(a.RepoFor(rc.Root))
	a.Repos().RemoveRepo(a.RepoFor(rb.Root))
	if got := labels(); !slices.Equal(got, []string{"b", "c"}) || a.menuSignature() == sig {
		t.Errorf("移除了 c 和 b：%v", got)
	}
	if got := sub(); !slices.Equal(got, []string{"b", "c", "", "全部"}) {
		t.Errorf("菜单栏：%q", got)
	}
	a.Repos().RemoveRepo(a.RepoFor(b2.Root))
	if got := labels(); !slices.Equal(got, []string{WsLabel(rb.Root), "c", WsLabel(b2.Root)}) {
		t.Errorf("重名的：%v", got)
	}
	a.Repos().ShowRepo(rc.Root)
	if got := repoRoots(a); !slices.Equal(got, []string{ra.Root, rc.Root}) || a.Ws.Current().Root != rc.Root {
		t.Errorf("放回 c：%v，当前 %s", got, a.Ws.Current().Root)
	}
	a.Ws.Hidden = append(a.Ws.Hidden, "/已经不在工作区里")
	a.Exec("repo.showHidden")
	if got := repoRoots(a); !slices.Equal(got, []string{ra.Root, rb.Root, rc.Root, b2.Root}) || a.Ws.Current().Root != rc.Root {
		t.Errorf("全部放回：%v，当前 %s", got, a.Ws.Current().Root)
	}
	if labels() != nil {
		t.Errorf("都放回来了还列着 %v", labels())
	}
}

// 工作区另存为…：文件里是现在的仓库和顺序，加进来的也在；存完不换工作区，提示上能打开。存回开着的这个文件，加进来的就归了工作区。
func TestSaveWsAs(t *testing.T) {
	ra, rb, rx := dirRepo(t, "a"), dirRepo(t, "b"), dirRepo(t, "x")
	rx.Root = testutil.RealPath(t, rx.Root)
	ws := testutil.NamedWorkspace(t, "甲", ra.Root, rb.Root)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	if err := a.Repos().AddRepoDir(rx.Root); err != nil {
		t.Fatal(err)
	}
	a.Repos().MoveRepo(a.RepoFor(rb.Root), 0)
	a.Repos().RemoveRepo(a.RepoFor(ra.Root))
	want := []string{rb.Root, rx.Root}

	var opts mygo.SaveDialogOptions
	saveTo := func(path string) {
		t.Helper()
		asked := make(chan mygo.SaveDialogOptions, 1) // 面板在后台协程里开
		a.Ws.saying = Saying{}
		a.W.Host.SaveDialog = func(o mygo.SaveDialogOptions) (string, error) {
			asked <- o
			return path, nil
		}
		a.Exec("file.saveWsAs")
		opts = <-asked
		wait("存好了", func() bool { return path == "" || a.Ws.saying.Text != "" || a.Win().Alerting() != nil })
	}
	check := func(path string, roots []string) {
		t.Helper()
		if got, err := workspace.Load(path); err != nil || !slices.Equal(got, roots) {
			t.Errorf("%s 里是 %v %v，应是 %v", path, got, err, roots)
		}
	}
	saveTo("") // 取消了
	if opts.DefaultPath != ws || a.Ws.saying.Text != "" {
		t.Errorf("面板先写着 %q，提示 %q", opts.DefaultPath, a.Ws.saying.Text)
	}

	other := filepath.Join(t.TempDir(), "乙")
	saveTo(other) // 没写扩展名：补上
	other += workspace.Ext
	check(other, want)
	if !strings.HasPrefix(a.Ws.saying.Text, "已存成工作区文件 ") || a.Ws.saying.Action != "打开" || a.Ws.WsPath != ws || len(a.Ws.Added) != 1 {
		t.Errorf("存到别处：%q %q %s %v", a.Ws.saying.Text, a.Ws.saying.Action, a.Ws.WsPath, a.Ws.Added)
	}
	saveTo(strings.TrimSuffix(other, workspace.Ext)) // 补上以后撞了已有的：不换掉
	if !strings.Contains(a.Ws.saying.Text, "已经有了") {
		t.Errorf("补上扩展名撞了已有的：%q", a.Ws.saying.Text)
	}

	saveTo(ws)
	check(ws, want)
	if a.Ws.saying.Action != "" || !slices.Equal(a.Ws.WsRoots, want) || len(a.Ws.Added)+len(a.Ws.Hidden) != 0 || !slices.Equal(repoRoots(a), want) {
		t.Errorf("存回自己：%q roots=%v added=%v hidden=%v", a.Ws.saying.Action, a.Ws.WsRoots, a.Ws.Added, a.Ws.Hidden)
	}

	saveTo(filepath.Join(t.TempDir(), "没有这个目录", "x"+workspace.Ext))
	if a.Win().AlertShown().Title != "写工作区文件失败" {
		t.Errorf("写不了：%q %q", a.Win().AlertShown().Title, a.Ws.saying.Text)
	}
	a.Win().Dismiss(a.Win().Alerting())

	saveTo(other)
	_ = os.Remove(ws)
	a.Ws.saying.Run()
	if a.Ws.WsPath != other || !slices.Equal(repoRoots(a), want) {
		t.Errorf("提示上的打开：%s %v", a.Ws.WsPath, repoRoots(a))
	}
}

// 打开的是文件夹时先放在那个文件夹里；打开的就是仓库自己时放在它旁边，不放进仓库。
func TestSaveWsAsDir(t *testing.T) {
	r := dirRepo(t, "web")
	parent := t.TempDir()
	testutil.GitOut(t, parent, "init", "-q", "one")
	for ws, dir := range map[string]string{r.Root: filepath.Dir(r.Root), parent: parent} {
		a, _ := newTestApp(t, ws)
		asked := make(chan string, 1) // 面板在后台协程里开
		a.W.Host.SaveDialog = func(o mygo.SaveDialogOptions) (string, error) {
			asked <- o.DefaultPath
			return "", nil
		}
		a.Exec("file.saveWsAs")
		if got, want := <-asked, filepath.Join(dir, filepath.Base(ws)+workspace.Ext); got != want {
			t.Errorf("%s：先写着 %s，应是 %s", ws, got, want)
		}
		a.Close()
	}
}
