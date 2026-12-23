package ui

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 窄窗口（最小 960 宽再放大到 175% / 200%）：状态栏右边的几项不再挤出右缘，未保存和缩放还看得见，
// 先省掉的是大小、编码、换行、缩进这些次要的。
func TestStatusBarNarrow(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, ws, t.TempDir())
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "main.go", true)
	wait("main.go 读好", func() bool { return uitest.Ready(d) })
	tt.Frame()
	uitest.Select(d, 2, 0)
	d.Insert("x")
	tt.Frame()
	for _, z := range []int{100, 150, 175, 200, 250, 300} {
		tt.SetSize(960, 600)
		a.Prefs().SetZoom(z)
		tt.Frame()
		tt.Frame()
		const w = 960 // Find 给的是窗口里的点（缩放后）
		// Texts 里有标签的项给的是标签：编码 / 语言那项在不在、光标位置写成 行:列 时标签还是全的
		if full := z < 150; tt.HasText("编码 UTF-8") != full {
			t.Errorf("%d%%：编码那项 %v（要 %v）", z, tt.HasText("编码 UTF-8"), full)
		}
		if tight := z >= 200; tt.HasText("语言 Go") == tight {
			t.Errorf("%d%%：语言那项 %v（要 %v）", z, tt.HasText("语言 Go"), !tight)
		}
		if _, ok := tt.Find("行 1，列 2"); !ok {
			t.Errorf("%d%%：光标位置没有标签；texts=%q", z, tt.Texts())
		}
		for _, s := range []string{"未保存 · ⌘S", "界面缩放 " + itoa(z) + "%"} {
			if s == "界面缩放 100%" {
				continue // 100% 时没有缩放那项
			}
			b, ok := tt.Find(s)
			if !ok {
				t.Errorf("%d%%：找不到 %q；texts=%q", z, s, tt.Texts())
				continue
			}
			if b.X+b.W > w+0.5 || b.W <= 0 {
				t.Errorf("%d%%：%q 在 %+v，挤出了右缘 %v", z, s, b, w)
			}
		}
	}
}

// 在状态栏换语言，字的颜色当场跟着换（以前要等再打字、滚动才换），旁边那组里同一个文件的 Diff 也是。
func TestLanguageRecolors(t *testing.T) {
	repo := testutil.NewRepo(t, "lang")
	repo.Write("main.go", "package main\n\nfunc main() {}\n")
	repo.Commit("初始提交")
	repo.Write("main.go", "package main\n\nfunc main() { return }\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	diff := a.Ed().OpenDiff(r, uitest.Status(r).Changes[0], true)
	wait("Diff 读好", func() bool { return uitest.DiffModel(diff) != nil })
	d := a.Ed().OpenFile(r, "main.go", true)
	wait("main.go 读好", func() bool { return uitest.Ready(d) })
	a.Exec("view.splitRight")
	wait("分屏", func() bool { return a.Ed().Split() })
	for range 6 { // 等行内 blame、大纲这些晚到的都画完：它们一来编辑器会重画，看不出是不是语言换的
		tt.Frame()
		tt.Advance(600 * time.Millisecond)
	}
	// ink 数 b 里画着的蓝点（关键字）：Java 里 func 不是关键字，换过去就少了（缩进、别的都不变，只有颜色变）
	ink := func(b wui.Rect) (n int) {
		img := tt.Image()
		for y := int(b.Y); y < int(b.Y+b.H); y++ {
			for x := int(b.X); x < int(b.X+b.W); x++ {
				if c := img.RGBAAt(x, y); int(c.B)-int(c.R) > 100 {
					n++
				}
			}
		}
		return n
	}
	file, side := edViewOf(d).ed.Bounds(), edViewOf(diff).diff.Bounds()
	was, wasDiff := ink(file), ink(side)
	if was == 0 || wasDiff == 0 {
		t.Fatalf("Go 文件里没有蓝的关键字：编辑器 %d，Diff %d", was, wasDiff)
	}
	mustClick(t, tt, "语言 Go")
	if err := chooseMenu(t, tt, "Java"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	now, nowDiff := ink(file), ink(side)
	tt.SetDark(true) // 整个窗口重建一遍，画出来的就是换了语言该有的样子
	tt.Frame()
	tt.SetDark(false)
	tt.Frame()
	if want := ink(file); now != want || want == was {
		t.Errorf("Go 换成 Java，编辑器里 %d 个蓝点，该是 %d（原来 %d）", now, want, was)
	}
	if want := ink(side); nowDiff != want || want == wasDiff {
		t.Errorf("Go 换成 Java，Diff 里 %d 个蓝点，该是 %d（原来 %d）", nowDiff, want, wasDiff)
	}
}

// 状态栏上点得动的每一项都是整条那么高、左右各多出 statusPad，悬停都垫同一块浅灰；点不动的停上去什么都不变。
// 打一个字冒出"未保存"、有了冲突，行列和它右边的几项一点不动；点行列是跳到行。
func TestStatusBarItems(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, ws, t.TempDir())
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "main.go", true)
	wait("main.go 读好", func() bool { return uitest.Ready(d) })
	settle := func() {
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
	}
	settle()
	find := func(s string) wui.Rect {
		t.Helper()
		rc, ok := tt.Find(s)
		if !ok {
			t.Fatalf("找不到 %q：%q", s, tt.Texts())
		}
		return rc
	}
	ground := func(rc wui.Rect) color.RGBA { return tt.Image().RGBAAt(int(rc.X+2), int(rc.Y+rc.H/2)) }
	facts := []string{"行 1，列 1", "语言 Go", "缩进 Tab 4", "换行 LF", "编码 UTF-8"}
	bar := ground(find(facts[0]))
	var hover color.RGBA
	for i, s := range append([]string{"所有仓库：改动 3"}, facts...) {
		rc := find(s)
		if rc.H != statusHeight || rc.Y != 880-statusHeight {
			t.Errorf("%s 点得到的是 %+v，应是整条状态栏那么高", s, rc)
		}
		tt.Move(rc.X+rc.W/2, rc.Y+rc.H/2)
		settle()
		g := ground(rc)
		if i == 0 {
			hover = g
		}
		if g != hover || g == bar {
			t.Errorf("停在 %s 上底是 %v，别的是 %v，状态栏是 %v", s, g, hover, bar)
		}
	}
	tt.Move(700, 300)
	settle()

	at := map[string]float32{}
	for _, s := range facts[1:] {
		at[s] = find(s).X
	}
	pos := find(facts[0]).X
	uitest.Select(d, 0, 0)
	d.Insert("x")
	settle()
	save := find("未保存 · ⌘S")
	if now := find("行 1，列 2"); now.X < pos-3 || now.X > pos || save.X+save.W > now.X { // 2 比 1 宽一点
		t.Errorf("打了一个字，行列从 %.1f 挪到 %.1f，未保存在 %.1f–%.1f", pos, now.X, save.X, save.X+save.W)
	}
	for s, x := range at {
		if now := find(s).X; now != x {
			t.Errorf("打了一个字，%s 从 %.1f 挪到 %.1f", s, x, now)
		}
	}
	tt.Move(save.X+save.W/2, save.Y+save.H/2)
	settle()
	if g := ground(wui.Rect{X: save.X - statusPad, Y: save.Y, H: save.H}); g != bar { // 没有标签的项，找到的是里面的字
		t.Errorf("未保存点不动，停上去底却是 %v", g)
	}

	mustClick(t, tt, "行 1，列 2")
	settle()
	tt.Type("3")
	tt.Key(0, wui.KeyEnter)
	settle()
	mustText(t, tt, "行 3，列 1")
}
