package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 骨架立得起来：应用改了界面跟上，绑定都登记了（Untracked 为空），没事时不再要帧。
func TestLive(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	a.Repos().RefreshAll(app.WhyManual)
	wait("仓库读完", uitest.AllLoaded(a))
	mustText(t, tt, i18n.Tn("%d 个仓库", 3))
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("没登记的读：%q", u)
	}
	if u := tt.StaticEffects(); len(u) > 0 {
		t.Errorf("什么都没读的绑定：%q", u)
	}
	tt.Frame()
	if tt.FrameRequested() {
		t.Error("停下来了还在要帧")
	}
	a.Exec("view.zoomIn")
	tt.Tester.Frame() // 不经 uitest 的 Frame：命令自己要通知界面
	mustText(t, tt, "110%")
	a.Fail("坏了", errors.New("不行"))
	tt.Frame()
	mustText(t, tt, "坏了")
	mustClick(t, tt, i18n.T("好"))
	if tt.HasText("坏了") {
		t.Errorf("点了好对话框还在：%q", tt.Texts())
	}
}

// 换主题、语言时整个窗口重建（系统到点自己切深浅色也是）：键盘留在原来那一处，不管是编辑器、Diff、终端还是侧栏的列表、搜索框
// （mygo 把焦点给新界面里同一位置的元素，要求两次建出来的树一样）。
func TestRebuildKeepsFocus(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("仓库读完", uitest.AllLoaded(a))
	r := uitest.Repos(a)[0]
	a.UseRepo(r)
	p := readyPane(t, a, tt)
	ch := uitest.Status(r).Changes[0]
	dd := a.Ed().OpenDiff(r, ch, true)
	wait("diff", func() bool { tt.Frame(); return uitest.DiffModel(dd) != nil })
	fd := a.Ed().OpenFile(r, ch.Path, true)
	wait("文件", func() bool { tt.Frame(); return uitest.Ready(fd) })

	dark := false
	rebuilt := func(what string, focused func() bool) {
		t.Helper()
		tt.Frame()
		if !focused() {
			t.Fatalf("%s：换主题之前就没有键盘", what)
		}
		dark = !dark
		tt.SetDark(dark)
		tt.Frame()
		tt.Frame()
		if winOf(a.W).hook.c.Theme().Dark != dark {
			t.Fatal("深浅色没换，窗口也就没重建：这里什么也没测到")
		}
		if !focused() {
			t.Errorf("%s：换了主题键盘丢了", what)
		}
	}

	a.Win().RequestFocus(app.FocusEditor)
	rebuilt("编辑器", func() bool { return edViewOf(fd).ed.Focused() })

	a.Ed().SelectDoc(0)
	tt.Frame()
	focusNewSide(t, tt, dd)
	rebuilt("Diff", func() bool { return edViewOf(dd).diff.Focused() })

	a.Win().RequestFocus(app.FocusTerminal)
	n := 0
	rebuilt("终端", func() bool {
		n++
		typeLine(t, tt, p, fmt.Sprintf("echo ma''rk%d", n), fmt.Sprintf("mark%d", n))
		return true
	})

	mustClickRow(t, tt, i18n.Tf("%s（仓库）", "beta"))
	rebuilt("文件树", func() bool {
		was := uitest.TreeSel(a)
		tt.Key(0, wui.KeyUp)
		moved := uitest.TreeSel(a) != was
		tt.Key(0, wui.KeyDown)
		return moved && uitest.TreeSel(a) == was
	})

	a.Exec("view.search")
	rebuilt("搜索框", func() bool { return tt.Focused(i18n.T("搜索文字")) })
}

// 有没提交的改动时关了提交图：第一行照样画（它的图格不去取 HEAD 的泳道）；搜历史时没有这一行。
func TestDirtyRowWithoutGraph(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	a.Repos().RefreshAll(app.WhyManual)
	wait("仓库读完", uitest.AllLoaded(a))
	r := uitest.Repos(a)[0]
	a.UseRepo(r)
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	ready := func() bool { tt.Frame(); return uitest.HistReady(app.HistOf(r)) }
	wait("历史", ready)
	mustText(t, tt, "未提交的改动")
	pickHistShow(t, tt, "提交图")
	tt.Frame()
	mustText(t, tt, "未提交的改动")
	pickHistShow(t, tt, "提交图")
	uitest.SetHistQuery(a, "after:2000-01-01")
	a.Hist().HistQueryChanged()
	wait("搜历史", func() bool { return ready() && !app.HistOf(r).HasGraph() })
	if tt.HasText("未提交的改动") {
		t.Error("搜历史时还有未提交的改动")
	}
	tt.Advance(2 * histSettle) // 图格的宽跟着看得见的行（followLanes）：搜到了 HEAD，但没有提交图可看
	tt.Frame()
	mustText(t, tt, "alpha 3")
}

// 写着"刚刚""3 分钟前"的字到点自己换，不等别的事来跳。
func TestAgoFollowsClock(t *testing.T) {
	at := time.Now().Add(-59 * time.Second)
	tt := newTester(t, func() {
		live(nil, nil, func(*winHook) { wui.Text(read(func() string { return agoNow(at) })) })
	}, 200, 100)
	tt.Frame()
	mustText(t, tt, "刚刚")
	time.Sleep(1200 * time.Millisecond) // git.Ago 看真的钟
	tt.Advance(2 * time.Second)         // 不 Beat：到点自己跳
	if !tt.HasText("1 分钟前") {
		t.Errorf("过了一分钟没跟上：%q", tt.Texts())
	}
}

// 标签的提示：在哪、多大、什么时候改的（状态栏上没有这两样）。
func TestTabTip(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	if err := os.Chtimes(filepath.Join(root, "a.txt"), time.Time{}, time.Now().Add(-3*time.Minute-time.Second)); err != nil {
		t.Fatal(err)
	}
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "a.txt", true)
	wait("a.txt", func() bool { tt.Frame(); return uitest.Buf(d) != nil })
	tab, ok := tt.Find("标签 a.txt")
	if !ok {
		t.Fatalf("没有标签：%q", tt.Texts())
	}
	tt.Move(tab.X+tab.W/2, tab.Y+tab.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool {
		return strings.HasPrefix(s, "a.txt\n") && strings.Contains(s, " B · 修改于 ") && strings.HasSuffix(s, "（3 分钟前）")
	}) {
		t.Errorf("提示里没有大小和修改时间：%q", tt.Texts())
	}
}

// 设置里换编辑器字体：开着的 Markdown 预览里的代码跟着换。
func TestPreviewCodeFont(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writeDoc(t, root, "a.md", "```\niiiiiiiiii WWWWWWWWWW\n```\n")
	a, tt, wait := newUI(t, ws, "")
	a.Repos().RefreshAll(app.WhyManual)
	wait("仓库读完", uitest.AllLoaded(a)) // 转圈停了才好比图
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "a.md", true)
	wait("a.md", func() bool { return uitest.Ready(d) })
	a.Exec("view.markdownPreview")
	wait("预览", func() bool { tt.Frame(); return tt.HasText("iiiiiiiiii WWWWWWWWWW") })
	shot := func() []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, tt.Image()); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	uitest.SetBottomBar(a, false) // 终端也用这个字体
	tt.Frame()
	was := shot()
	uitest.Settings(a).EditorFont = "Helvetica"
	a.Prefs().SettingsChanged()
	tt.Frame()
	tt.Frame()
	if bytes.Equal(was, shot()) {
		t.Error("换了编辑器字体，预览里的代码没变")
	}
}
