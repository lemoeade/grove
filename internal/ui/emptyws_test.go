package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 第一次用（空 state、没给工作区）是空工作区：只在主区中间说一次"没有打开的工作区"，侧栏的三页和右栏各说一句还没有打开文件夹；
// 中间的几种打开办法走系统的打开面板（测试里换掉）；面板取消了什么都不变，选了文件夹就换过去、文件树里有它。
// 底栏的终端不画（画了会起 shell），家目录的终端见 app 的 TestStartEmpty。
func TestEmptyWorkspace(t *testing.T) {
	a, tt, wait := newUI(t, "", termState(t, false))
	r := testutil.NewRepo(t, "solo")
	r.Write("hello.txt", "hi\n")
	calls, replies := make(chan mygo.OpenDialogOptions, 1), make(chan []string, 1)
	uitest.OnOpenDialog(a, func(o mygo.OpenDialogOptions) ([]string, error) {
		calls <- o
		return <-replies, nil
	})
	dialog := func(button string, reply []string) mygo.OpenDialogOptions {
		t.Helper()
		replies <- reply
		if err := tt.Click(button); err != nil {
			t.Fatal(err)
		}
		select {
		case o := <-calls:
			return o
		case <-time.After(5 * time.Second):
			t.Fatalf("点 %s 没开打开面板", button)
		}
		return mygo.OpenDialogOptions{}
	}
	none := i18n.T("没有打开的工作区")
	count := func() int {
		n := 0
		for _, s := range tt.Texts() {
			if s == none {
				n++
			}
		}
		return n
	}

	a.Start()
	if uitest.WsPath(a) != "" || len(uitest.Repos(a)) != 0 {
		t.Fatalf("应是空工作区：ws=%q repos=%d", uitest.WsPath(a), len(uitest.Repos(a)))
	}
	uitest.SetRightBar(a, false)
	tt.Frame()
	for _, mode := range []string{workspace.ModeSearch, workspace.ModeGit, workspace.ModeFiles} {
		a.Ed().ShowSidebar(mode)
		tt.Frame()
		if count() != 1 {
			t.Errorf("侧栏 %s：%q 该只在主区中间写一次，有 %d 处", mode, none, count())
		}
		for _, s := range []string{"打开文件夹…", "打开工作区文件…", "打开文件…", "克隆仓库…", "也可以把文件夹拖进来", "还没有打开文件夹"} {
			mustText(t, tt, i18n.T(s))
		}
		if tt.HasText(i18n.T("最近的工作区")) {
			t.Error("没有最近的工作区，还有它的标题")
		}
		if tt.HasText(i18n.T("没有仓库")) {
			t.Error("状态栏又说了一遍没有仓库")
		}
	}
	uitest.SetRightBar(a, true)
	tt.Frame()
	if count() != 1 {
		t.Errorf("开着右栏时%q 也只写一次，有 %d 处", none, count())
	}
	uitest.SetRightBar(a, false)
	tt.Frame()
	if _, ok := tt.Find(app.Tip(i18n.T("添加仓库…"), "repo.add")); ok {
		t.Error("空工作区的侧栏不该有添加仓库的 +")
	}

	home, _ := os.UserHomeDir()
	o := dialog(i18n.T("打开工作区文件…"), nil) // 取消
	if o.Directory || len(o.Filters) == 0 || len(o.Filters[0].Extensions) == 0 || o.Filters[0].Extensions[0] != "code-workspace" || o.DefaultPath != home {
		t.Errorf("打开工作区文件的面板：%+v", o)
	}
	tt.Frame()
	if uitest.WsPath(a) != "" || len(uitest.Repos(a)) != 0 {
		t.Fatalf("取消了还换了工作区：%q", uitest.WsPath(a))
	}

	if o := dialog(i18n.T("打开文件夹…"), []string{r.Root}); !o.Directory || o.DefaultPath != home {
		t.Errorf("打开文件夹的面板：%+v", o)
	}
	wait("换到 solo", func() bool {
		return uitest.WsPath(a) == r.Root && len(uitest.Repos(a)) == 1 && uitest.RepoLoaded(uitest.Repos(a)[0])
	})
	wait("文件树里有 hello.txt", func() bool { return tt.HasText("hello.txt") })
	if count() != 0 {
		t.Errorf("换过去以后还写着%q", none)
	}
	if _, ok := tt.Find("solo（仓库）"); ok {
		t.Error("只有一个仓库，文件树里还有它的一行")
	}
}

// 空工作区中间列着最近的工作区：找不到的留着、灰的、点不开，盘接回来就能点；键盘和起始页一样上下选、回车打开。
func TestEmptyRecent(t *testing.T) {
	a, tt, wait := newUI(t, "", termState(t, false))
	r := testutil.NewRepo(t, "solo")
	r.Write("hello.txt", "hi\n")
	away := filepath.Join(t.TempDir(), "away")
	uitest.Shared(a).RecentWs = []string{away, r.Root}
	a.Start()
	gone := i18n.Tf("找不到 %s", away)
	wait("说找不到 away", func() bool { return tt.HasText(gone) })
	open := func(name string) string { return i18n.Tf("打开工作区 %s", name) }
	if err := tt.Click(open("away")); err == nil {
		tt.Frame()
	}
	if uitest.WsPath(a) != "" {
		t.Fatalf("找不到的也打开了：%q", uitest.WsPath(a))
	}
	if !slices.Contains(uitest.Shared(a).RecentWs, away) {
		t.Error("点了找不到的，它从最近里没了")
	}
	if err := os.MkdirAll(away, 0o755); err != nil {
		t.Fatal(err)
	}
	wait("盘接回来了", func() bool { return !tt.HasText(gone) })
	if err := tt.Click(open("solo")); err != nil {
		t.Fatal(err)
	}
	wait("换到 solo", func() bool { return uitest.WsPath(a) == r.Root && tt.HasText("hello.txt") })
}

// 空工作区里单独打开一个文件：侧栏说它在哪个仓库里，点了打开那个仓库，文件还开着。
func TestEmptyAround(t *testing.T) {
	a, tt, wait := newUI(t, "", termState(t, false))
	r := testutil.NewRepo(t, "solo")
	r.Write("src/main.go", "package main\n")
	a.Start()
	a.Space().OpenArgs([]string{filepath.Join(r.Root, "src", "main.go")}, "")
	button := i18n.Tf("打开 %s", "solo")
	wait("有打开 solo", func() bool { return tt.HasText(button) })
	mustText(t, tt, i18n.Tf("%s 在仓库 %s 里", "main.go", "solo"))
	if err := tt.Click(button); err != nil {
		t.Fatal(err)
	}
	root := testutil.RealPath(t, r.Root)
	wait("换到 solo", func() bool { return uitest.WsPath(a) == root && len(uitest.Repos(a)) == 1 })
	wait("main.go 还开着", func() bool { return tt.HasText(i18n.Tf("标签 %s", "main.go")) })
	if tt.HasText(button) {
		t.Error("换过去以后侧栏还说打开 solo")
	}
}
