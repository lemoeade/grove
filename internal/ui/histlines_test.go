package ui

import (
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 右栏历史和侧栏是一套线：没有图格的字从 sideTextX 起，一条泳道时圆点在 sideArrowX 那一格正中、字从 sideRowX 起，
// 看得见的东西离右边 sidePadR；标题栏底下的线一直画到窗口右边，和编辑区右边的竖线接上。量的是画出来的墨迹。
func TestHistLines(t *testing.T) {
	repo := testutil.NewRepo(t, "lines")
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 1, 0, 0, time.Local)
	repo.Write("a.txt", "0\n")
	repo.CommitAt("Base commit", day.AddDate(0, -2, 0))
	origin := t.TempDir()
	repo.Git("init", "--bare", "-q", origin)
	repo.Git("remote", "add", "origin", origin)
	repo.Git("push", "-q", "-u", "origin", "HEAD")
	repo.Write("a.txt", "1\n")
	repo.CommitAt("Early", day)
	repo.Write("a.txt", "2\n")
	repo.CommitAt("Fix it", day.Add(time.Second)) // 没推送：右边有 ↑

	const scale = 2
	near := func(got, want, tol float32) bool { return got >= want-tol && got <= want+tol }
	a, tt, _, _ := histUI(t, repo, 3)
	tt.SetScale(scale)
	uitest.Layout(a).RightW = 320
	tt.Frame()
	bar, ok := tt.Find("调整右栏宽度")
	if !ok {
		t.Fatal("没有右栏的拖条")
	}
	left := bar.X // 拖条盖在右栏的边上
	const right = 1440
	if !near(left, right-320-grabW, 0.1) {
		t.Fatalf("右栏从 %.1f 起", left)
	}
	runs := func(name string) []inkRun {
		t.Helper()
		tt.Move(600, 400)
		tt.Frame()
		tt.Frame()
		b, ok := showsIn(tt, name, left, right)
		if !ok {
			t.Fatalf("右栏里没有 %q：%q", name, tt.Texts())
		}
		row := wui.Rect{X: left + 1, Y: b.Y + 1, W: right - left - 2, H: b.H - 2}
		img := tt.Image()
		return inkRunsOver(img, row, scale, img.RGBAAt(int((left+3)*scale), int((row.Y+row.H/2)*scale)), 3, 60)
	}
	x0 := func(r inkRun) float32 { return float32(r.x0)/scale - left }
	x1 := func(r inkRun) float32 { return right - float32(r.x1+1)/scale }

	if rs := runs("历史"); !near(x0(rs[0]), sideTextX+0.5, 1) || !near(x1(rs[len(rs)-1]), sidePadR+3, 1) { // × 在它 16 见方的图标里两边各空 3
		t.Errorf("表头的字从 %.1f 起（应是 %v），× 离右边 %.1f（应是 %v）", x0(rs[0]), sideTextX, x1(rs[len(rs)-1]), sidePadR+3)
	}
	for _, name := range []string{"Fix it", "Early"} {
		rs := runs(name)
		if mid := (x0(rs[0]) + right - left - x1(rs[0])) / 2; !near(mid, sideArrowX+8, 0.5) {
			t.Errorf("%s 的圆点正中在 %.1f，应是 %v", name, mid, sideArrowX+8)
		}
		if !near(x0(rs[1]), sideRowX+1, 1) {
			t.Errorf("%s 的字从 %.1f 起，应是 %v", name, x0(rs[1]), sideRowX)
		}
		if got := x1(rs[len(rs)-1]); !near(got, sidePadR+1, 1.5) {
			t.Errorf("%s 右边的东西离边 %.1f，应是 %v", name, got, sidePadR)
		}
	}
	day0 := slices.DeleteFunc(runs("今天"), func(r inkRun) bool { return x0(r) < sideArrowX+sideCell-4 }) // 图格里的泳道不算
	if len(day0) == 0 || !near(x0(day0[0]), sideRowX+0.5, 1) {
		t.Errorf("日期的墨迹 %v，应从 %v 起", day0, sideRowX)
	}

	// 左上角：横线从编辑区上面一直画到窗口右边，竖线从它底下接着往下
	img := tt.Image()
	y := int(barHeight*scale) + 1
	line := img.RGBAAt(int((left-100)*scale), y)
	if bg := img.RGBAAt(int((left-100)*scale), y-6); bg == line {
		t.Fatalf("标题栏底下没找到横线")
	}
	for x := left - 20; x < right; x += 0.5 {
		if got := img.RGBAAt(int(x*scale), y); got != line {
			t.Fatalf("标题栏底下的横线到 %.1f（右栏里 %.1f）断了：%v，应是 %v", x, x-left, got, line)
		}
	}
	for dy := 1; dy < 60; dy++ {
		if got := img.RGBAAt(int(left*scale)-1, y+dy); got != line {
			t.Fatalf("竖线在横线底下 %d 像素处断了：%v，应是 %v", dy, got, line)
		}
	}
}
