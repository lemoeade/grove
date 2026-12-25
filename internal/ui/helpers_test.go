package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 几个测试文件都用的小东西：找字、悬停、截图。

// shotBar 是截图里红绿灯占的位置：和真的窗口一样（启动日志"标题栏：窗口按钮 {Height:38 Left:72}"），
// 截图里不画红绿灯，左边空着。
var shotBar = wui.TitleBar{Height: barHeight, Left: 72}

// shows 是界面上有一个元素正好显示 s（HasText 是子串，"暂存这一块" 会匹配到 "取消暂存这一块"）。
func shows(tt *uitest.Tester, s string) bool {
	_, ok := tt.Find(s)
	return ok
}

// hoverOn 把指针挪到 label 那一行上，画一帧。
func hoverOn(t *testing.T, tt *uitest.Tester, label string) {
	t.Helper()
	b, ok := tt.Find(label)
	if !ok {
		t.Fatalf("没有 %q；texts=%q", label, tt.Texts())
	}
	tt.Move(b.X+b.W/2, b.Y+b.H/2)
	tt.Frame()
	tt.Frame()
}

// diffDoc 是当前标签，当它是读完了的、指定提交（空 = 工作区）的 Diff 标签时。
func diffDoc(a *app.App, commit string) *docs.Doc {
	d := a.Ed().CurrentDoc()
	if d == nil || uitest.Kind(d) != docs.Diff || uitest.Loading(d) || uitest.DocCommit(d) != commit || uitest.DiffModel(d) == nil {
		return nil
	}
	return d
}

// shotDir 是截图写到哪（WORKBENCH_SHOT）；没设就跳过这个只为截图的测试。
func shotDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	return dir
}

func writeShot(t *testing.T, tt *uitest.Tester, dir, name string) {
	t.Helper()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(dir, name), tt.Image())
}

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("写了 %s", path)
}

// termState 是终端测试的状态目录：shell 用 /bin/sh，底栏开不开看 bar。写进 state.json，
// 窗口的第一帧（NewTester 里就画）就按它来，懒启动才量得准。
func termState(t *testing.T, bar bool) string {
	t.Helper()
	dir := t.TempDir()
	setBar(t, dir, bar)
	return dir
}

// setBar 改状态目录里的底栏开关（重开窗口前）。
func setBar(t *testing.T, dir string, bar bool) {
	t.Helper()
	st, err := uitest.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Settings.Shell, st.RightBar, st.BottomBar = "/bin/sh", true, bar
	for _, s := range st.Sessions { // 会话也记布局，打开时用会话的
		if s.Panels != nil {
			s.Panels.BottomBar = bar
		}
	}
	if err := workspace.SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
}

// removeRepo 从列表移除 r；它的终端还没知道 shell 是哪个进程（测试里常见）时移除会先问，点"移除"确认。
func removeRepo(t *testing.T, a *app.App, tt *uitest.Tester, r *app.Repo) {
	t.Helper()
	a.Repos().RemoveRepo(r)
	tt.Frame()
	if a.Win().Confirming() != nil {
		mustClick(t, tt, "移除")
	}
}

// descriptions 是 tt 现在元素上所有的悬停说明（Tooltip，读屏也念）。
func descriptions(tt *uitest.Tester) []string {
	var out []string
	for _, n := range tt.AccessAll() {
		if n.Description != "" {
			out = append(out, n.Description)
		}
	}
	return out
}

// termViews 是画着的终端视图。它的读屏名跟着界面的语言（"终端"），和底栏的标签、菜单同名，所以认能拿键盘的那种。
func termViews(tt *uitest.Tester) []wui.AccessInfo {
	return slices.DeleteFunc(tt.AccessAll(), func(n wui.AccessInfo) bool {
		return n.Name != "终端" || !n.Focusable
	})
}

// termRect 是第一个终端视图的位置。
func termRect(t *testing.T, tt *uitest.Tester) wui.Rect {
	t.Helper()
	views := termViews(tt)
	if len(views) == 0 {
		t.Fatalf("没有终端视图；texts=%q", tt.Texts())
	}
	return views[0].Bounds
}

// termFocused 是键盘在不在一个终端视图里。
func termFocused(tt *uitest.Tester) bool {
	return slices.ContainsFunc(termViews(tt), func(n wui.AccessInfo) bool { return n.Focused })
}
