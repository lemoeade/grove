package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// "打开文件…"、终端里点路径（OpenPath）：仓库里名字以 .. 开头的文件（...md、..notes/x.txt）还是这个仓库的文件，
// 和从文件树打开的是同一个标签（以前按 ".." 前缀当成仓库外的，另开一份、没有改动条、保存了 Git 面板不刷新）；
// 真在仓库外面的（上一级目录里的）不挂仓库。
func TestOpenPathDotDotNames(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	if err := os.MkdirAll(filepath.Join(root, "..notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"...md", "..notes/x.txt"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d := a.Ed().OpenPath(filepath.Join(root, filepath.FromSlash(rel)))
		if d.Root != r.Root || d.Rel != rel {
			t.Errorf("%s：Root %q Rel %q，该是仓库里的文件", rel, d.Root, d.Rel)
		}
		if again := a.Ed().OpenFile(r, rel, true); again != d {
			t.Errorf("%s：从文件树再打开是另一个标签", rel)
		}
	}
	outside := filepath.Join(filepath.Dir(root), "..out.txt")
	if err := os.WriteFile(outside, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(outside) })
	if d := a.Ed().OpenPath(outside); d.Root != "" {
		t.Errorf("仓库外的文件挂上了仓库 %q", d.Root)
	}
	wait("读完", func() bool {
		for _, d := range a.Ed().AllDocs() {
			if d.Loading {
				return false
			}
		}
		return true
	})
}

// TestOpenDialog 验证共享 openDialog 的取消、错误和选中回调（覆盖 ChooseFiles / chooseWorkspace）。
func TestOpenDialog(t *testing.T) {
	r := testutil.NewRepo(t, "dlg")
	r.Write("hello.txt", "hi\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)

	// Host.OpenDialog 为 nil 时安全无操作
	a.W.Host.OpenDialog = nil
	a.Ed().ChooseFiles()

	// mygo.ErrCanceled 静默返回，不弹错
	done := make(chan struct{}, 1)
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		done <- struct{}{}
		return nil, mygo.ErrCanceled
	}
	a.Ed().ChooseFiles()
	<-done
	wait("等待队列排空", func() bool { return true })
	if a.Win().Alerting() != nil {
		t.Fatalf("ErrCanceled 不应弹错：%+v", a.Win().Alerting())
	}

	// 其他错误经 a.Fail 报告
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		return nil, errors.New("打开面板失败")
	}
	a.Ed().ChooseFiles()
	wait("弹错", func() bool { return a.Win().Alerting() != nil })
	a.Win().Dismiss(a.Win().Alerting())

	// 选中文件后正常打开
	p := filepath.Join(r.Root, "hello.txt")
	a.W.Host.OpenDialog = func(o mygo.OpenDialogOptions) ([]string, error) {
		if !o.Multiple {
			return nil, errors.New("ChooseFiles 应允许多选")
		}
		return []string{p}, nil
	}
	a.Ed().ChooseFiles()
	wait("打开 hello.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && d.Rel == "hello.txt" })

	// 面板开着时换了工作区：静默放弃，不弹 "context canceled"（提示框换工作区也留着）
	opened, release := make(chan struct{}), make(chan struct{})
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		close(opened)
		<-release
		return []string{p}, nil
	}
	a.Ed().ChooseFiles()
	<-opened
	r2 := testutil.NewRepo(t, "dlg2")
	r2.Write("x.txt", "x\n")
	r2.Commit("init")
	a.Space().OpenWorkspace(testutil.Workspace(t, r2.Root))
	close(release)
	wait("换好工作区", func() bool { return len(a.Ws.Repos) == 1 && a.Ws.Repos[0].Root == r2.Root && a.Ws.Repos[0].Loaded })
	wait("等待队列排空", func() bool { return true })
	if al := a.Win().Alerting(); al != nil {
		t.Fatalf("换了工作区不该弹错：%+v", al)
	}
}

// 不分大小写的卷上换了大小写写的路径（终端里点的、命令行参数、Markdown 里的链接）：打开的是磁盘上那个名字的标签，
// 不另开一份（两个缓冲区各改各的、名字 git 不认得、没有改动条）。
func TestOpenOtherCase(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.MkdirAll(filepath.Join(root, "Docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Docs", "Guide.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "guide.MD")); err != nil {
		t.Skip("这个卷分大小写")
	}
	a, wait := newTestApp(t, ws)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "Docs/Guide.md", true)
	wait("读完", func() bool { return !d.Loading })
	if got := a.Ed().OpenPath(filepath.Join(root, "docs", "guide.MD")); got != d {
		t.Errorf("OpenPath 另开了 %q", got.Rel)
	}
	if !a.MD().OpenLink(root, "DOCS/guide.md:1") || a.Ed().CurrentDoc() != d {
		t.Errorf("OpenLink 另开了 %q", a.Ed().CurrentDoc().Rel)
	}
	// 仓库自己的路径换了大小写、经过符号链接的（/var → /private/var）也认得出
	other := filepath.Join(filepath.Dir(root), strings.ToUpper(filepath.Base(root)), "Docs", "Guide.md")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{other, filepath.Join(link, "Docs", "Guide.md")} {
		if got := a.Ed().OpenPath(p); got != d {
			t.Errorf("OpenPath(%s) 另开了 Root %q Rel %q", p, got.Root, got.Rel)
		}
		if !a.MD().OpenLink(root, p) || a.Ed().CurrentDoc() != d {
			t.Errorf("OpenLink(%s) 另开了 %q", p, a.Ed().CurrentDoc().Abs)
		}
	}
	// 仓库外的文件也是
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "Out.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outLink := filepath.Join(filepath.Dir(link), "out")
	if err := os.Symlink(out, outLink); err != nil {
		t.Fatal(err)
	}
	od := a.Ed().OpenPath(filepath.Join(out, "Out.txt"))
	for _, p := range []string{filepath.Join(out, "out.TXT"), filepath.Join(outLink, "Out.txt")} {
		if got := a.Ed().OpenPath(p); got != od {
			t.Errorf("仓库外的 %s 另开了 %s", p, got.Abs)
		}
	}
	wait("读完", func() bool {
		return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
	})
}
