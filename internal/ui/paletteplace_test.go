package ui

import (
	"fmt"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

const paletteInput = "快速打开或命令"

// 面板从标题栏的快速打开那里展开，把它盖住；窗口窄到会碰着红绿灯时开在标题栏下面。⌃Tab 的列表一样高。
func TestPalettePlace(t *testing.T) {
	r0 := testutil.NewRepo(t, "demo")
	for i := range 3 {
		r0.Write(fmt.Sprintf("f%d.txt", i), "a\n")
	}
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	tt.SetTitleBar(shotBar)
	for i := range 3 {
		d := a.Ed().OpenFile(uitest.Repos(a)[0], fmt.Sprintf("f%d.txt", i), true)
		wait("编辑器", func() bool { tt.Frame(); return uitest.Ready(d) })
	}
	a.Palette().OpenPalette("f")
	wait("文件列表", func() bool { tt.Frame(); _, ok := tt.Find("打开 f0.txt"); return ok })
	a.Palette().ClosePalette()
	tt.Frame()
	for _, c := range []struct {
		w    int
		over bool
	}{{1600, true}, {1200, true}, {900, true}, {820, true}, {780, false}, {640, false}, {500, false}} {
		tt.SetSize(c.w, 700)
		tt.Frame()
		tt.Frame()
		box, boxed := tt.Find("快速打开")
		a.Palette().OpenPalette("f")
		tt.Frame()
		tt.Frame()
		in, ok := tt.Find(paletteInput)
		row, _ := tt.Find("打开 f0.txt")
		if !ok || row.Empty() {
			t.Fatalf("%d 宽：面板没画出来：%q", c.w, tt.Texts())
		}
		left, right := row.X-6, row.X+row.W+6 // 面板的左右边
		if left < 0 || right > float32(c.w) {
			t.Errorf("%d 宽：面板 %v–%v 出了窗口", c.w, left, right)
		}
		if c.over {
			if !boxed || box.X < left || box.X+box.W > right || in.Y > box.Y+box.H/2 || in.Y+in.H < box.Y+box.H {
				t.Errorf("%d 宽：输入框 %+v（面板 %v–%v）没盖住标题栏的快速打开 %+v", c.w, in, left, right, box)
			}
			if left < shotBar.Left {
				t.Errorf("%d 宽：面板从 %v 起，压着窗口按钮", c.w, left)
			}
		} else if in.Y < barHeight {
			t.Errorf("%d 宽：输入框在 %v，应在标题栏下面", c.w, in.Y)
		}
		a.Palette().ClosePalette()
		tt.Frame()

		tt.HoldModifiers(wui.Ctrl)
		tt.Key(wui.Ctrl, wui.KeyTab)
		tt.Advance(2 * tabPickDelay)
		tt.Frame()
		if tab, ok := tt.Find("最近用过的标签"); !ok || tab.Y != in.Y-2 { // 面板的内边距都是 6，输入框那行上下再各留 2
			t.Errorf("%d 宽：⌃Tab 的列表在 %+v，面板的输入框在 %+v", c.w, tab, in)
		}
		tt.HoldModifiers(0)
		tt.Frame()
		tt.Advance(time.Second)
	}
}

// 每种列表里的名字都和输入的字对齐；右边的快捷键在列表长短、有没有滚动条时都在一处；说明在列表下面，没有列表时在输入框下面。
func TestPaletteLines(t *testing.T) {
	a, tt, wait, web, _ := mixedPalette(t)
	const scale = 2
	tt.SetScale(scale)
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "README.md", true)
	wait("编辑器", func() bool { tt.Frame(); return uitest.Ready(d) })
	open := func(q string) {
		a.Palette().OpenPalette(q)
		tt.Move(1, 690)
		tt.Frame()
		tt.Frame()
	}
	ink := func(name string, cut float32) []inkRun { // name 那一行从左到右的墨迹，左右各裁掉 cut（选中那行的圆角）
		t.Helper()
		b, ok := tt.Find(name)
		if !ok {
			t.Fatalf("没有 %q：%q", name, tt.Texts())
		}
		img := tt.Image()
		row := wui.Rect{X: b.X + cut, Y: b.Y + 4, W: b.W - 2*cut, H: b.H - 8}
		return inkRunsOver(img, row, scale, img.RGBAAt(int((b.X+cut/2)*scale), int((b.Y+b.H/2)*scale)), 4, 60)
	}
	x0 := func(r inkRun) float32 { return float32(r.x0) / scale }
	open("H")
	in, _ := tt.Find(paletteInput)
	want := x0(ink(paletteInput, 0)[0]) // H 的左竖
	if want < in.X {
		t.Fatalf("输入的字在 %v，输入框从 %v 起", want, in.X)
	}
	for _, c := range []struct {
		q, row string
		at     int // 名字是第几段墨迹
	}{{"router", "打开 web/src/router.ts", 1}, {"api", "切到仓库 api", 1}, {"stash", "命令 贮藏改动（stash）", 1}, {">stash", "命令 贮藏改动（stash）", 0}} {
		open(c.q)
		if got := x0(ink(c.row, 6)[c.at]); got < want-2.5 || got > want+2.5 { // 字形左边各留一点
			t.Errorf("%q：%s 的名字从 %v 起，输入的字从 %v 起", c.q, c.row, got, want)
		}
	}

	end := func(name string) float32 { rs := ink(name, 6); return float32(rs[len(rs)-1].x1) / scale }
	open(">")
	long := end("命令 快速打开…")
	open(">快速打开")
	if short := end("命令 快速打开…"); short != long || len(uitest.PaletteItems(a)) > paletteRows {
		t.Errorf("快捷键在长列表里到 %v，短列表里到 %v", long, short)
	}

	web.Write("README.md", "改过\n") // 贮藏能用了才有那行说明
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	open("stash")
	note, _ := tt.Find("会改东西的命令不预选：按 ↓ 选中再回车")
	if last, _ := tt.Find("命令 贮藏改动（stash）"); note.Y < last.Y+last.H {
		t.Errorf("说明在 %+v，应在列表 %+v 下面", note, last)
	}
	open(":")
	in, _ = tt.Find(paletteInput)
	if note, ok := tt.Find("输入行号，1 到 2（后面可以接 :列号）"); !ok || note.Y < in.Y+in.H || note.Y > in.Y+in.H+12 {
		t.Errorf("说明在 %+v，应紧跟着输入框 %+v", note, in)
	}
}

// 文件那几行：“最近打开”只在空着时的第一行写一次，敲了字就没有；选中的一行（指针上去就选中）右边出“在侧边打开”，
// 点它开到侧边，字不因为它出来而挪。长目录的省略号在中间，开头结尾都看得见。
func TestPaletteFileRows(t *testing.T) {
	r0 := testutil.NewRepo(t, "demo")
	const deep = "packages/design-system/src/components/forms/controls/button/variants/primary/states/hover/tokens/themes"
	for _, f := range []string{"a.txt", "b.txt", "c.txt", deep + "/zebra.ts"} {
		r0.Write(f, "a\n")
	}
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		d := a.Ed().OpenFile(r, f, true)
		wait("编辑器", func() bool { tt.Frame(); return uitest.Ready(d) })
	}
	wait("文件列表", func() bool { return uitest.Files(r).Loaded })
	a.Palette().OpenPalette("")
	tt.Frame()
	tt.Frame()
	if n := countText(tt, "最近打开"); n != 1 {
		t.Errorf("空着时“最近打开”写了 %d 次：%q", n, tt.Texts())
	}
	first, _ := tt.Find("打开 b.txt")
	label, _ := tt.Find("最近打开")
	side, ok := tt.Find("在侧边打开")
	if !ok || side.Y < first.Y || side.Y > first.Y+first.H || label.X+label.W > side.X {
		t.Fatalf("“在侧边打开” %+v 应在选中的第一行 %+v 里、“最近打开” %+v 右边", side, first, label)
	}
	second, _ := tt.Find("打开 a.txt")
	tt.Move(second.X+20, second.Y+second.H/2) // 刚进面板只记位置，再动才算动
	tt.Move(second.X+40, second.Y+second.H/2)
	tt.Frame()
	if now, _ := tt.Find("最近打开"); now != label {
		t.Errorf("选中第二行后“最近打开”从 %+v 挪到 %+v", label, now)
	}
	side, ok = tt.Find("在侧边打开")
	if !ok || side.Y < second.Y {
		t.Fatalf("指针在第二行，按钮在 %+v", side)
	}
	tt.ClickAt(side.X+side.W/2, side.Y+side.H/2)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); uitest.PaletteOpen(a) || d == nil || uitest.Rel(d) != "a.txt" || len(a.Ed().Groups()) != 2 {
		t.Errorf("点“在侧边打开”后：open=%v doc=%v 组数=%d", uitest.PaletteOpen(a), d, len(a.Ed().Groups()))
	}

	a.Palette().OpenPalette("b.txt")
	tt.Frame()
	tt.Frame()
	if tt.HasText("最近打开") {
		t.Error("敲了字还写着“最近打开”")
	}
	a.Palette().ClosePalette()
	tt.Frame()
}
