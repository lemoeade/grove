package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// inkSlack 是墨迹中心离中线最多差几 pt：0.5 再留不到一个 4 倍像素的量，"改动"两个字的墨本身低 0.51。
const inkSlack = 0.55

// rowRuns 是横条 strip（DIP）里的墨迹，每块的中心离 mid 多远；ok 为都不过 0.5 pt。
func rowRuns(img *image.RGBA, strip wui.Rect, scale float32, bg color.RGBA, mid, gap float32) (desc string, ok bool) {
	ok = true
	for _, run := range inkRuns(img, strip, scale, bg, gap) {
		if run.x1-run.x0 < int(2*scale) { // 点号之类：墨迹本来就不在字的中间
			continue
		}
		d := run.centre(scale) - mid
		desc += fmt.Sprintf(" [%.1f–%.1f %+.2f]", float32(run.x0)/scale, float32(run.x1+1)/scale, d)
		if d > inkSlack || d < -inkSlack {
			ok = false
		}
	}
	return desc, ok
}

// 标题栏上的图标和文字竖向对齐：4 倍渲染，逐列扫出每个按钮里一块块的墨迹（图标、一段字），
// 每块的中心和标题栏的中线（= 红绿灯的中心）差不过 0.5 pt；面包屑里类型图标离文件名 3–4 pt。
// 标签条、Git 栏的仓库段头和分组标题、状态栏也一样（它们没有红绿灯，按自己那一行的中线）。
func TestTitleBarAlign(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	testutil.GitOut(t, root, "remote", "add", "origin", filepath.Join(t.TempDir(), "o.git")) // 没推过：有抓取和推送按钮
	a, tt, wait := newUI(t, testutil.Workspace(t, root, testutil.NewRepo(t, "other").Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	a.Exec("view.git")
	const scale = 4
	tt.SetScale(scale)
	tt.SetTitleBar(shotBar)
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	bg := img.RGBAAt(40*scale, 4*scale) // 红绿灯那块空着的地方
	mid := float32(TrafficLights.Y) + trafficLightH/2.0
	if mid != barHeight/2.0 {
		t.Errorf("红绿灯的中心 %.1f 不在标题栏的中线 %.1f 上", mid, barHeight/2.0)
	}
	for _, label := range []string{"侧栏（⌘B）", "工作区 demo", "后退（⌃-）", "前进（⌃⇧-）", "位置 demo/a.txt", "快速打开",
		"分支 main", "推送并设置上游（git push -u origin）", "抓取（git fetch --prune）", "Git 操作", "右栏（历史）（⌥⌘B）", "底栏（终端 / 输出）（⌘J）"} {
		rect, ok := tt.Find(label)
		if !ok {
			t.Errorf("找不到 %q", label)
			continue
		}
		in := wui.Rect{X: rect.X + 1.5, Y: 1.5, W: rect.W - 3, H: barHeight - 3} // 不扫边框
		gap := float32(2.5)
		if label == "Git 操作" {
			gap = 3 // 三个点隔着 2.5 pt，一个点又比 rowRuns 跳过的宽度窄：连成一块才量得到
		}
		if desc, ok := rowRuns(img, in, scale, bg, mid, gap); !ok || desc == "" {
			t.Errorf("%s 没对齐中线 %.1f：%s", label, mid, desc)
		}
	}

	// 类型图标挨着文件名：彩色的（默认）带底块，量块的边，线形量图标的墨迹，都离文件名 3–4 pt
	file, _ := tt.Find("位置 demo/a.txt")
	crumbGap := func(img *image.RGBA, thr int) {
		t.Helper()
		bg := img.RGBAAt(int((file.X-8)*scale), 3*scale) // 图标正上方
		var icon, name *inkRun
		for _, run := range inkRunsOver(img, wui.Rect{X: 76, Y: 1.5, W: file.X + file.W - 76, H: barHeight - 3}, scale, bg, 1.5, thr) {
			if float32(run.x0)/scale < file.X {
				icon = &run
			} else if name == nil {
				name = &run
			}
		}
		if icon == nil || name == nil {
			t.Fatalf("面包屑里找不到类型图标和文件名（线形 %v）", uitest.Settings(a).TreeIconsPlain)
		}
		if gap := float32(name.x0-icon.x1-1) / scale; gap < 3 || gap > 4 {
			t.Errorf("类型图标离文件名 %.2f pt（线形 %v）", gap, uitest.Settings(a).TreeIconsPlain)
		}
	}
	crumbGap(img, 20)

	// 别的横条：没有红绿灯，按自己的中线
	tab, _ := tt.Find("标签 a.txt")
	grp, _ := tt.Find("收起 改动")
	hdr, _ := tt.Find("收起 demo")
	h := float32(880) // newUI 的 Tester 是 1440×880
	for _, row := range []struct {
		name  string
		strip wui.Rect
		mid   float32
	}{
		{"标签条", wui.Rect{X: tab.X + 1, Y: tab.Y + 3, W: tab.W - 2, H: tab.H - 4}, tab.Y + tab.H/2}, // 不扫上面的强调色条
		{"Git 栏仓库段头", wui.Rect{X: 1, Y: hdr.Y + hdr.H/2 - 13, W: grp.X + 200, H: 26}, hdr.Y + hdr.H/2},
		{"Git 栏分组标题", wui.Rect{X: 1, Y: grp.Y + grp.H/2 - 10, W: grp.X + 120, H: 20}, grp.Y + grp.H/2},
		{"状态栏", wui.Rect{X: 1, Y: h - statusHeight + 2, W: 600, H: statusHeight - 3}, h - statusHeight/2.0},
	} {
		bg := img.RGBAAt(int(row.strip.X*scale)+1, int((row.strip.Y+1)*scale))
		if desc, ok := rowRuns(img, row.strip, scale, bg, row.mid, 2.5); !ok || desc == "" {
			t.Errorf("%s 没对齐中线 %.1f：%s", row.name, row.mid, desc)
		}
	}

	uitest.Settings(a).TreeIconsPlain = true // 线形图标
	a.Prefs().SettingsChanged()
	tt.Frame()
	tt.Frame()
	crumbGap(tt.Image(), 90)
}

// 状态栏两头和上面那一列的内容齐：左边第一个字和 Git 栏头部的"变更"一条竖线，右边最后一个字的右缘和右栏里
// 关闭按钮的图标的右缘一条竖线；侧栏、右栏关掉也不跳；字在状态栏正中。
func TestStatusBarEdges(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	uitest.SetSidebar(a, true)
	uitest.SetRightBar(a, true)
	tt.Frame()
	find := func(s string) wui.Rect {
		t.Helper()
		rc, ok := tt.Find(s)
		if !ok {
			t.Fatalf("找不到 %q：%q", s, tt.Texts())
		}
		return rc
	}
	const w, h = 1440, 880 // newUI 的 Tester 是 1440×880
	left, right := find("所有仓库：未暂存 2"), find("UTF-8")
	bottom := float32(h - statusHeight)
	if mid := left.Y + left.H/2; mid > (bottom+h)/2+0.5 || mid < (bottom+h)/2-0.5 {
		t.Errorf("状态栏的字中线在 %.1f，状态栏的中线是 %.1f", mid, (bottom+h)/2)
	}
	a.Ed().ShowSidebar(workspace.ModeGit)
	tt.Frame()
	if head := find("变更"); left.X != head.X {
		t.Errorf("状态栏左边从 %.1f 起，侧栏头部的字从 %.1f 起", left.X, head.X)
	}
	shut := find(app.Tip("关闭右栏", "view.right"))
	if icon := shut.X + shut.W - (toolSize-iconTool)/2; math.Abs(float64(right.X+right.W-icon)) > 0.1 || icon != w-statusPadR {
		t.Errorf("状态栏右边到 %.1f，右栏里关闭的图标到 %.1f", right.X+right.W, icon)
	}
	uitest.SetSidebar(a, false)
	uitest.SetRightBar(a, false)
	tt.Frame()
	if l, r := find("所有仓库：未暂存 2"), find("UTF-8"); l.X != left.X || r.X+r.W != right.X+right.W {
		t.Errorf("侧栏、右栏关掉以后状态栏两头跳了：%.1f–%.1f，原来 %.1f–%.1f", l.X, r.X+r.W, left.X, right.X+right.W)
	}
}

// 文件页的筛选框和搜索页的搜索框都在侧栏的视图切换底下，换页时框不上下跳。
func TestSideBoxesOneTop(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	uitest.SetSidebar(a, true)
	top := func(mode, label string) float32 {
		t.Helper()
		a.Ed().ShowSidebar(mode)
		tt.Frame()
		rc, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q：%q", label, tt.Texts())
		}
		return rc.Y
	}
	files, search := top(workspace.ModeFiles, "筛选文件"), top(workspace.ModeSearch, "搜索文字")
	if files != search || files > barHeight+headerHeight+16 {
		t.Errorf("筛选框的顶在 %.1f，搜索框的顶在 %.1f", files, search)
	}
}
