package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 调仓库顺序：工作区文件里的那组写回 folders（只换先后，注释、name、别的设置原样），挪完 Repos 的顺序和
// 写出的 folders 一样；"添加仓库"加的那组记进会话；两组之间挪不了，到头了上移 / 下移不能；移除过的工作区仓库加回来
// 回到它那组；文件写不了就退回去报错；打开的是文件夹时只改内存。
func TestMoveRepo(t *testing.T) {
	root := func(name string) string { return testutil.RealPath(t, testutil.NewRepo(t, name).Root) } // git 报的根（解开符号链接）
	ra, rb, rc, rx, ry := root("a"), root("b"), root("c"), root("x"), root("y")
	ws := filepath.Join(t.TempDir(), "甲.code-workspace")
	body := "{\n\t// 我的工作区\n\t\"folders\": [\n\t\t{\"path\": \"" + ra + "\"},\n\t\t{\"path\": \"" + rb + "\", \"name\": \"乙\"},\n\t\t{\"path\": \"" + rc + "\"}\n\t],\n\t\"settings\": {\"editor.tabSize\": 2}\n}\n"
	if err := os.WriteFile(ws, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	repo := func(root string) *Repo { return a.RepoFor(root) }
	near := func(r, target *Repo, after bool) { a.Repos().MoveRepo(r, a.Repos().RepoNear(r, target, after)) } // 拖到 target 的上半 / 下半松手
	by := func(r *Repo, n int) { a.Repos().MoveRepo(r, slices.Index(a.Ws.Repos, r)+n) }                       // 菜单的上移 / 下移
	order := func(what string, want ...string) {
		t.Helper()
		if got := repoRoots(a); !slices.Equal(got, want) {
			t.Fatalf("%s：Repos %v，想要 %v", what, got, want)
		}
	}
	file := func(what string, want ...string) {
		t.Helper()
		got, err := workspace.Load(ws)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s：folders %v（%v），想要 %v", what, got, err, want)
		}
		data, _ := os.ReadFile(ws)
		for _, keep := range []string{"// 我的工作区", `"name": "乙"`, `"settings": {"editor.tabSize": 2}`} {
			if !strings.Contains(string(data), keep) {
				t.Fatalf("%s：工作区文件丢了 %s：\n%s", what, keep, data)
			}
		}
	}

	if a.Repos().CanMoveRepo(repo(ra), -1) || a.Repos().CanMoveRepo(repo(rc), 3) {
		t.Fatal("到顶还能上移 / 到底还能下移")
	}
	near(repo(rc), repo(ra), false) // 拖 c 到 a 的上半
	order("c 拖到 a 上面", rc, ra, rb)
	file("c 拖到 a 上面", rc, ra, rb)
	by(repo(rc), 1) // 下移
	order("c 下移", ra, rc, rb)
	file("c 下移", ra, rc, rb)
	if a.Ws.Current() != repo(ra) {
		t.Errorf("挪了别的仓库，当前仓库变成了 %s", a.Ws.Current().Name)
	}
	if a.Repos().CanMoveRepoNear(repo(rc), repo(ra), true) || a.Repos().CanMoveRepoNear(repo(rc), repo(rb), false) {
		t.Error("放在自己原来的位置上也算挪")
	}

	// "添加仓库"的那组：排在后面、各排各的，顺序进会话，不写工作区文件
	for _, r := range []string{rx, ry} {
		if err := a.Repos().AddRepoDir(r); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := os.ReadFile(ws)
	if a.Repos().CanMoveRepo(repo(rx), 2) || a.Repos().CanMoveRepoNear(repo(rx), repo(rb), false) || a.Repos().CanMoveRepo(repo(rb), 3) {
		t.Fatal("挪过了工作区文件和添加的两组的边界")
	}
	if !a.Repos().CanMoveRepoNear(repo(ry), repo(rb), true) {
		t.Fatal("y 拖到 b 的下半（添加那组的最前面）该能挪")
	}
	near(repo(ry), repo(rb), true)
	order("y 拖到 b 下面", ra, rc, rb, ry, rx)
	if after, _ := os.ReadFile(ws); string(after) != string(before) {
		t.Error("挪添加的仓库改了工作区文件")
	}
	if st, _ := loadState(stateDir); st.Sessions[ws] == nil || !slices.Equal(st.Sessions[ws].Added, []string{ry, rx}) {
		t.Errorf("添加的仓库的顺序没进会话：%+v", st.Sessions[ws])
	}
	if a.Repos().CanMoveRepo(repo(rx), 5) || a.Repos().CanMoveRepo(repo(ry), 2) {
		t.Error("添加的那组到头了还能挪")
	}

	// 移除过的工作区仓库：排序时文件里它的那项不动，加回来回到工作区那组里它的位置
	wait("状态", func() bool { return idle(repo(rx))() && idle(repo(ry))() })
	a.Repos().RemoveRepo(repo(rc))
	by(repo(rb), -1)
	order("移除 c 后 b 上移", rb, ra, ry, rx)
	file("移除 c 后 b 上移", rb, rc, ra) // c 那项原地不动，b 和 a 换了先后
	if err := a.Repos().AddRepoDir(rc); err != nil {
		t.Fatal(err)
	}
	order("c 加回来", rb, rc, ra, ry, rx)

	// 写不了：退回去、报错
	if err := os.Chmod(filepath.Dir(ws), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Dir(ws), 0o755) })
	by(repo(ra), -1)
	order("写不了", rb, rc, ra, ry, rx)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "写工作区文件失败" {
		t.Errorf("写不了没报错：%q %v", a.Win().AlertShown().Title, a.Win().Alerting() != nil)
	}
	os.Chmod(filepath.Dir(ws), 0o755)
	wait("状态", func() bool { return idle(repo(rc))() })

	// 打开的是文件夹：记在会话里，不往文件夹里写东西；再打开还是这个顺序，后来才有的在后面，排回按名字的就不记了
	dir := t.TempDir()
	for _, n := range []string{"p", "q"} {
		testutil.GitOut(t, dir, "init", "-q", n)
	}
	entries := func() []string {
		es, _ := os.ReadDir(dir)
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		return names
	}
	was := entries()
	state := t.TempDir()
	b, _ := newTestAppIn(t, dir, state)
	p, q := b.Ws.Repos[0], b.Ws.Repos[1]
	b.Repos().MoveRepo(p, 1)
	if !slices.Equal(b.Ws.Repos, []*Repo{q, p}) || (b.Win().Alerting() != nil) || !slices.Equal(entries(), was) {
		t.Errorf("文件夹工作区：%v alert=%q 目录 %v", repoRoots(b), b.Win().AlertShown().Msg, entries())
	}
	testutil.GitOut(t, dir, "init", "-q", "o")
	b, wait = newTestAppIn(t, dir, state)
	o := filepath.Join(dir, "o")
	if got := repoRoots(b); !slices.Equal(got, []string{q.Root, p.Root, o}) {
		t.Fatalf("再打开的顺序：%v", got)
	}
	b.Repos().RemoveRepo(b.Ws.Repos[0]) // 移除了的留在原来的位置
	b.Repos().MoveRepo(b.RepoFor(o), 0)
	if !slices.Equal(b.Ws.WsRoots, []string{q.Root, o, p.Root}) {
		t.Errorf("移除 q 以后把 o 挪到前面：%v", b.Ws.WsRoots)
	}
	b.Repos().ShowAllRepos()
	b.Repos().MoveRepo(b.RepoFor(q.Root), 2)
	if st, _ := loadState(state); st.Sessions[dir] == nil || len(st.Sessions[dir].Order) != 0 || !slices.Equal(repoRoots(b), []string{o, p.Root, q.Root}) {
		t.Errorf("排回按名字的：%v，会话 %+v", repoRoots(b), st.Sessions[dir])
	}
	wait("状态", idle(b.RepoFor(q.Root)))
}

// 用户挑的目录（⌥⇧⌘O 多选、打开工作树、添加子模块）：rev-parse 在后台跑，调用当下列表不变（主线程不等 git），
// 认完一起加：仓库的子目录加仓库根，不在仓库里的当普通文件夹，不在的报错。
func TestAddRepoDirsAsync(t *testing.T) {
	r1 := testutil.NewRepo(t, "one")
	os.MkdirAll(filepath.Join(r1.Root, "sub"), 0o755)
	plain := t.TempDir()
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	n := len(a.Ws.Repos)
	var errs []string
	called := false
	a.Repos().AddRepoDirs([]string{filepath.Join(r1.Root, "sub"), plain, filepath.Join(plain, "没有")}, func(e []string) {
		errs, called = e, true
	})
	if len(a.Ws.Repos) != n || called {
		t.Fatalf("在主线程上就认完加了：%d 个仓库", len(a.Ws.Repos))
	}
	wait("加完", func() bool { return called })
	if len(a.Ws.Repos) != n+2 || a.RepoFor(testutil.RealPath(t, r1.Root)) == nil || a.RepoFor(plain) == nil || !strings.Contains(a.Ws.saying.Text, "不是 Git 仓库") {
		t.Fatalf("加完：%v，toast %q", repoRoots(a), a.Ws.saying.Text)
	}
	if len(errs) != 1 || !strings.Contains(errs[0], "没有") {
		t.Errorf("不在的目录：%q", errs)
	}
}

// 工作区里的仓库是经过符号链接写的：按真实路径再加一次（git 报的根是解开的）还是它；移除以后再加回来也还是它，不另记一个。
func TestAddRepoThroughLink(t *testing.T) {
	r := testutil.NewRepo(t, "linked")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(r.Root, alias); err != nil {
		t.Fatal(err)
	}
	a, _ := newTestApp(t, testutil.Workspace(t, alias))
	t.Cleanup(a.Close)
	check := func(when string) {
		t.Helper()
		if len(a.Ws.Repos) != 1 || a.Ws.Repos[0].Root != alias || len(a.Ws.Added)+len(a.Ws.Hidden) != 0 {
			t.Errorf("%s：仓库 %d 个，加的 %v，移除的 %v", when, len(a.Ws.Repos), a.Ws.Added, a.Ws.Hidden)
		}
	}
	if err := a.Repos().AddRepoDir(r.Root); err != nil {
		t.Fatal(err)
	}
	check("再加一次")
	a.Repos().RemoveRepo(a.Ws.Repos[0])
	if len(a.Ws.Repos) != 0 {
		t.Fatal("没移除掉")
	}
	if err := a.Repos().AddRepoDir(r.Root); err != nil {
		t.Fatal(err)
	}
	check("移除以后加回来")
}
