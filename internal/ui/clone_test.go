package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 正在克隆的那一行悬停提示里的地址遮掉密码 / 令牌（和输出栏、日志里一样）：屏幕上的字会进截图、录屏、被辅助功能读出来。
func TestCloneRowHidesToken(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	uitest.SetClones(a, append(uitest.Clones(a), &app.Clone{URL: "https://octo:tok-123@h.test/a/b.git", Name: "cloning-b", Text: "接收对象 45%", Pct: 45}))
	tt.Frame()
	tt.Frame()
	if !shows(tt, "cloning-b") {
		t.Fatalf("侧栏里没有克隆那一行：%q", tt.Texts())
	}
	if err := tt.Hover("cloning-b"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * time.Second) // 等提示出来
	if got := strings.Join(append(tt.Texts(), descriptions(tt)...), "\n"); strings.Contains(got, "tok-123") || !strings.Contains(got, "https://octo:***@h.test/a/b.git") {
		t.Errorf("克隆行的悬停提示要遮掉令牌：%q", tt.Texts())
	}
}

// 状态栏上也写着克隆到哪了，几个时合成一句；空工作区的主区换成进度：克隆什么、到哪了、放到哪，取消了回到几种打开的办法。
func TestClonePage(t *testing.T) {
	a, tt, wait := newUI(t, "", termState(t, false))
	a.Start()
	tt.Frame()
	open := "打开文件夹…"
	if !shows(tt, open) {
		t.Fatalf("空工作区：%q", tt.Texts())
	}
	dest := t.TempDir()
	one := &app.Clone{URL: "https://octo:tok-123@h.test/a/hello.git", Name: "hello", Dest: dest, Text: "连接中…", Pct: -1}
	uitest.SetClones(a, []*app.Clone{one})
	tt.Frame()
	tt.Frame()
	for _, s := range []string{"正在克隆 hello", "放到 " + files.Tilde(dest) + "，好了就在这里打开", "克隆 hello · 连接中…", "取消克隆 hello"} {
		if !shows(tt, s) {
			t.Errorf("没有 %q：%q", s, tt.Texts())
		}
	}
	if tt.HasText(open) {
		t.Error("正在克隆，主区还列着几种打开的办法")
	}
	uitest.SetClones(a, []*app.Clone{uitest.CloneAt(one, "接收对象 45%", 45)})
	tt.Frame()
	tt.Frame()
	if !shows(tt, "克隆 hello · 接收对象 45%") {
		t.Errorf("状态栏没跟着进度：%q", tt.Texts())
	}
	if strings.Contains(strings.Join(append(tt.Texts(), descriptions(tt)...), "\n"), "tok-123") {
		t.Error("地址里的令牌露出来了")
	}
	uitest.SetClones(a, []*app.Clone{one, {URL: "https://h.test/a/world.git", Name: "world", Dest: dest, Text: "连接中…", Pct: -1}})
	tt.Frame()
	tt.Frame()
	if !shows(tt, "正在克隆 2 个仓库") || !shows(tt, "取消全部克隆") || !shows(tt, "正在克隆 world") {
		t.Errorf("两个一起克隆：%q", tt.Texts())
	}
	uitest.SetClones(a, nil)
	tt.Frame()
	tt.Frame()
	if !shows(tt, open) || shows(tt, "正在克隆 hello") {
		t.Errorf("克隆没了：%q", tt.Texts())
	}

	// 对话框：空工作区里说会在这里打开；目录还没有的说会新建，不是红字，点得了"克隆"
	a.W.Proc.ReadClipboard = func() string { return "git clone https://github.com/octo/hello.git" }
	a.Exec("repo.clone")
	uitest.SetCloneParent(a, dest+"/new")
	tt.Frame()
	if !shows(tt, "克隆好以后在这个窗口打开；私有仓库会弹登录框。") || !shows(tt, "git clone https://github.com/octo/hello.git "+files.Tilde(dest)+"/new/hello") {
		t.Errorf("对话框：%q", tt.Texts())
	}
	wait("说会新建", func() bool { return shows(tt, "没有这个目录，克隆时会新建") })
	if !a.Ops().CloneReady() {
		t.Error("目录还没有，点不了克隆")
	}
	a.Win().Dismiss(a.Ops().CloneDlg())
}

// 出错框上的"改一改再试"：⏎ 就是它，先收了这个框再做；别的出错框没有它。
func TestAlertAgain(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	did := 0
	al := &app.Alert{Err: true, Title: "克隆 hello 失败", Msg: "找不到主机", Again: func() {
		if a.Win().Alerting() != nil {
			t.Error("回去之前没收掉出错框")
		}
		did++
	}}
	a.Win().ShowDialog(al)
	tt.Frame()
	tt.Frame()
	if !shows(tt, "改一改再试") || !shows(tt, "关闭") {
		t.Fatalf("按钮：%q", tt.Texts())
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if did != 1 || a.Win().Alerting() != nil {
		t.Errorf("⏎：做了 %d 次，框还在 %v", did, a.Win().Alerting() != nil)
	}
	a.Fail("推送失败", errors.New("没有权限"))
	tt.Frame()
	tt.Frame()
	if slices.Contains(tt.Texts(), "改一改再试") || !shows(tt, "好") {
		t.Errorf("别的出错框：%q", tt.Texts())
	}
}
