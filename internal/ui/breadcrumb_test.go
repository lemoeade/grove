package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 面包屑挤不下时一步步让（crumbFit）：先缩目录段，再把目录全收进"…"，再缩文件名，最后才缩仓库名；
// 窗口多窄（主窗口最窄 960）都不压到居中的"快速打开"上。
func TestBreadcrumbKeepsRepoName(t *testing.T) {
	r0 := testutil.NewRepo(t, "corp-docs-workspace")
	r0.Write("projects/reporting-system/services/scheduler/python-components-inventory.csv", "a,b\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "projects/reporting-system/services/scheduler/python-components-inventory.csv", true)
	wait("读文件", func() bool { return a.Ed().CurrentDoc() != nil && !uitest.Loading(a.Ed().CurrentDoc()) })

	const (
		repoLabel = "位置 corp-docs-workspace"
		dirLabel  = "位置 corp-docs-workspace/projects"
		fileLabel = "位置 corp-docs-workspace/projects/reporting-system/services/scheduler/python-components-inventory.csv"
	)
	type boxes struct {
		repo, dir, file, quick wui.Rect
		folded                 bool // 目录全收进了"…"
	}
	at := func(w int) (b boxes) {
		tt.SetSize(w, 880)
		tt.Frame()
		for i, s := range []string{repoLabel, fileLabel, "快速打开"} {
			rc, ok := tt.Visible(s)
			if !ok {
				t.Fatalf("宽 %d 时标题栏里没有 %q", w, s)
			}
			*[]*wui.Rect{&b.repo, &b.file, &b.quick}[i] = rc
		}
		b.dir, b.folded = tt.Find(dirLabel)
		b.folded = !b.folded
		if _, ok := tt.Find("位置 省略的目录"); !ok {
			t.Fatalf("宽 %d 时没有收起来的目录", w)
		}
		t.Logf("宽 %d：仓库 %.0f 目录 %.0f（全收起来 %v）文件 %.0f（右边 %.0f），快速打开从 %.0f 起",
			w, b.repo.W, b.dir.W, b.folded, b.file.W, b.file.X+b.file.W, b.quick.X)
		return
	}
	wide := at(2400)
	if wide.folded {
		t.Fatal("2400 宽的窗口不该把目录全收起来")
	}
	for _, w := range []int{1600, 1440, 1280, 1200, 1100, 1000, 960} { // 主窗口最窄 960
		b := at(w)
		if right := b.file.X + b.file.W; right > b.quick.X {
			t.Errorf("宽 %d 时文件段压到快速打开上：右边 %.0f，快速打开从 %.0f 起", w, right, b.quick.X)
		}
		if b.file.W < wide.file.W-0.5 && !b.folded {
			t.Errorf("宽 %d 时目录还没全收起来就先缩了文件段：%.0f → %.0f", w, wide.file.W, b.file.W)
		}
		if b.repo.W < wide.repo.W-0.5 && b.file.W > crumbFileMin+0.5 {
			t.Errorf("宽 %d 时文件段还有 %.0f 就先缩了仓库段：%.0f → %.0f", w, b.file.W, wide.repo.W, b.repo.W)
		}
		if w >= 1200 && b.repo.W < wide.repo.W-0.5 {
			t.Errorf("宽 %d 时仓库段被挤窄了：%.0f → %.0f", w, wide.repo.W, b.repo.W)
		}
	}
}

// 标题栏挤得面包屑一点宽度都没有（最窄的窗口放到最大的缩放）：停着不动时不能每帧都要下一帧
// （面包屑按量出来的宽度收，收完宽度又变的话会来回变，窗口一直画）。
func TestBreadcrumbZeroWidthIdle(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	ws := filepath.Join(t.TempDir(), "a-really-long-workspace-name-that-fills-the-title-bar.code-workspace")
	if err := os.WriteFile(ws, []byte(`{"folders": [{"path": "`+root+`"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Ed().OpenFile(r, "README.md", true)
	wait("读文件", func() bool { return a.Ed().CurrentDoc() != nil && uitest.Buf(a.Ed().CurrentDoc()) != nil })
	tt.SetSize(960, 600)
	a.Prefs().SetZoom(300)
	for range 5 {
		tt.Frame()
	}
	if rc, ok := tt.Visible("位置 demo/README.md"); ok {
		t.Fatalf("测试要的是面包屑挤成 0 宽：%+v", rc)
	}
	tt.Advance(time.Second) // 缩放换了的动画走完
	tt.Frame()
	if tt.FramePending() {
		t.Error("面包屑 0 宽时停着不动还要下一帧，窗口会一直画")
	}
}

// 面包屑最后是光标所在的函数：光标走过去跟着变，在 } 那行还算在里面，出了函数就没有；目录、文件那几段不跟着动，
// 点一下是“跳到符号”。
func TestBreadcrumbSymbol(t *testing.T) {
	r0 := testutil.NewRepo(t, "shop")
	r0.Write("internal/cart/cart.go", "package cart\n\nvar n = 1\n\nfunc A() {\n\tn++\n}\n\nfunc AddEverythingToTheCart() {\n\tn--\n}\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "internal/cart/cart.go", true)
	wait("编辑器", func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() })
	goTo := func(line int) {
		d.GoTo(text.Pos{Line: line})
		tt.Frame()
		tt.Frame()
	}
	const file = "位置 shop/internal/cart/cart.go"
	goTo(5)
	mustText(t, tt, "位置 A")
	box, _ := tt.Find(file)
	goTo(6)
	mustText(t, tt, "位置 A")
	goTo(9)
	mustText(t, tt, "位置 AddEverythingToTheCart")
	if now, _ := tt.Find(file); now != box {
		t.Errorf("换了函数，文件那段从 %v 挪到了 %v", box, now)
	}
	mustClick(t, tt, "位置 AddEverythingToTheCart")
	tt.Frame()
	if !uitest.PaletteOpen(a) {
		t.Error("点了没开“跳到符号”")
	}
	tt.Key(0, wui.KeyEscape)
	goTo(3)
	if tt.HasText("位置 AddEverythingToTheCart") {
		t.Error("出了函数还写着")
	}
}

// 符号段拿别的段都不缩时剩下的；剩得太少，目录先全收进"…"给它让，不把目录名截断。没有大纲的文件照旧。
func TestCrumbFitSymbol(t *testing.T) {
	var got []string
	uitest.NewTester(t, func() {
		dirs := []string{"internal", "cart"}
		for _, w := range []float32{700, 390, 260, 150} {
			for _, sym := range []bool{true, false} {
				l := crumbFit(w, "shop", dirs, "cart.go", sym)
				got = append(got, fmt.Sprintf("%.0f %v：收起 %d 层，符号 %v", w, sym, l.hi-l.lo, l.sym >= crumbSymMin))
			}
		}
	}, 100, 100)
	want := []string{
		"700 true：收起 0 层，符号 true", "700 false：收起 0 层，符号 false",
		"390 true：收起 0 层，符号 true", "390 false：收起 0 层，符号 false",
		"260 true：收起 2 层，符号 true", "260 false：收起 0 层，符号 false",
		"150 true：收起 2 层，符号 false", "150 false：收起 2 层，符号 false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("得到\n%s", strings.Join(got, "\n"))
	}
}
