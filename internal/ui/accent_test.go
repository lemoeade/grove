package ui

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 强调色：跟随系统时只有外观的底、字、线（applyLook），默认（存成 ""）是黑；选了的那个浅色、深色主题各换一套，悬停 / 按下往黑（深色往白）调，
// 石墨在深色主题里的字是深的，高对比度时焦点环还是不透明。
func TestApplyAccent(t *testing.T) {
	a := app.Blank()
	set := uitest.Settings(a)
	base := func(dark bool) wui.Theme {
		th := wui.Theme{Dark: dark, Accent: style.Hex("#0a84ff"), AccentText: style.Hex("#ffffff"), Focus: style.Hex("#0a84ff").Alpha(0.55)}
		applyLook(&th) // 底、字、线、绿和红不管哪个强调色都换
		return th
	}
	for _, v := range []string{"system", "nope"} {
		set.Accent = v
		th := base(false)
		applyAccent(uitest.Settings(a), &th)
		if th != base(false) {
			t.Errorf("强调色 %q 不该改主题：%+v", v, th)
		}
	}
	set.Accent = ""
	def := base(false)
	applyAccent(uitest.Settings(a), &def)
	set.Accent = workspace.DefaultAccent
	th := base(false)
	applyAccent(uitest.Settings(a), &th)
	if def.Accent != style.Hex("#333333") || def.AccentText != style.Hex("#ffffff") || th != def {
		t.Errorf("默认的强调色该是黑：%v，选了黑 %v", def.Accent, th.Accent)
	}
	set.Accent = "blue"
	th = base(false)
	applyAccent(uitest.Settings(a), &th)
	if th.Accent != style.Hex("#0069CC") {
		t.Errorf("蓝：%v", th.Accent)
	}
	set.Accent = "blue"
	th = base(true)
	applyAccent(uitest.Settings(a), &th)
	if th.Accent != style.Hex("#297AA0") || th.AccentText != style.Hex("#ffffff") {
		t.Errorf("深色蓝：%v，字 %v", th.Accent, th.AccentText)
	}
	set.Accent = ""
	def = base(true)
	applyAccent(uitest.Settings(a), &def)
	if def.Accent != style.Hex("#5C5C61") || def.AccentText != style.Hex("#ffffff") {
		t.Errorf("深色黑：%v，字 %v", def.Accent, def.AccentText)
	}
	set.Accent = "forest"
	def = base(true)
	applyAccent(uitest.Settings(a), &def)
	if def.Accent != style.Hex("#5DBB8C") || def.AccentText != style.Hex("#0E1A14") {
		t.Errorf("深色森绿：%v，字 %v", def.Accent, def.AccentText)
	}

	set.Accent = "teal"
	th = base(false)
	applyAccent(uitest.Settings(a), &th)
	teal := style.Hex("#2E8B78")
	if th.Accent != teal || th.AccentText != style.Hex("#ffffff") {
		t.Errorf("浅色青绿：%v / %v", th.Accent, th.AccentText)
	}
	if want := teal.Mix(style.Hex("#000000"), 0.08); th.AccentHover != want {
		t.Errorf("浅色悬停 %v，应是 %v", th.AccentHover, want)
	}
	if want := teal.Mix(style.Hex("#000000"), 0.16); th.AccentPressed != want {
		t.Errorf("浅色按下 %v，应是 %v", th.AccentPressed, want)
	}
	if th.Selection != teal.Alpha(0.25) || th.Focus != teal.Alpha(0.55) {
		t.Errorf("浅色选中的字 %v、焦点环 %v", th.Selection, th.Focus)
	}

	th = base(true)
	applyAccent(uitest.Settings(a), &th)
	if th.Accent != style.Hex("#4FB8A2") || th.AccentHover != style.Hex("#4FB8A2").Mix(style.Hex("#ffffff"), 0.08) || th.Selection != style.Hex("#4FB8A2").Alpha(0.4) {
		t.Errorf("深色青绿：%v / %v / %v", th.Accent, th.AccentHover, th.Selection)
	}

	set.Accent = "graphite"
	th = base(true)
	applyAccent(uitest.Settings(a), &th)
	if th.Accent != style.Hex("#9A9CA3") || th.AccentText != style.Hex("#18181B") {
		t.Errorf("深色石墨：%v，字 %v", th.Accent, th.AccentText)
	}

	th = base(false)
	th.Focus.A = 255
	applyAccent(uitest.Settings(a), &th)
	if th.Focus.A != 255 {
		t.Errorf("高对比度时焦点环该不透明：%v", th.Focus)
	}
}

// 关掉“选中行用淡底”时文件树里选中的行是实心块：跟随系统是系统的强调色、默认是黑、选了青绿是青绿，字是白的。
// 淡底（默认）见 TestListSelection。
func TestSolidSelection(t *testing.T) {
	r0 := testutil.NewRepo(t, "look")
	for _, name := range []string{"go.mod", "main.go", "zz.txt"} {
		r0.Write(name, "x\n")
	}
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	const scale = 2
	tt.SetScale(scale)
	uitest.SetBottomBar(a, false)
	uitest.SetRightBar(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Idle(r)() && uitest.Files(r).Loaded && tt.HasText("zz.txt") })
	a.Tree().Reveal(r, "main.go")
	wait("选中 main.go", func() bool { row, ok := a.Tree().TreeRowAt(uitest.TreeSel(a)); return ok && row.Path == "main.go" })

	type shot struct {
		img  *image.RGBA
		name wui.Rect // 选中的 main.go 那一行
	}
	frame := func() shot {
		t.Helper()
		tt.Frame()
		tt.Frame()
		return shot{tt.Image(), pathBox(t, a, "main.go")}
	}
	rowBg := func(s shot) color.RGBA { // 行右边往里 20 pt 的地方
		return s.img.RGBAAt(int((s.name.X+s.name.W-20)*scale), int((s.name.Y+s.name.H/2)*scale))
	}
	near := func(c color.RGBA, w style.Color, tol int) bool {
		d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return d(c.R, w.R) <= tol && d(c.G, w.G) <= tol && d(c.B, w.B) <= tol
	}
	// 文件名的字在行里 70–130 pt（缩进一层、图标后面）
	darkest := func(s shot, row wui.Rect) int {
		r := wui.Rect{X: row.X + 70, Y: row.Y + 2, W: 60, H: row.H - 4}
		m := 3 * 255
		for y := int(r.Y * scale); y < int((r.Y+r.H)*scale); y++ {
			for x := int(r.X * scale); x < int((r.X+r.W)*scale); x++ {
				c := s.img.RGBAAt(x, y)
				m = min(m, int(c.R)+int(c.G)+int(c.B))
			}
		}
		return m
	}

	// 实心、跟随系统：系统的强调色；默认（存成 ""）是黑，不管系统
	uitest.Settings(a).SolidSelection = true
	pink := style.Hex("#D9366B")
	tt.SetPreferences(wui.Preferences{Accent: pink})
	uitest.Settings(a).Accent = "system"
	if sel := rowBg(frame()); !near(sel, pink, 3) {
		t.Errorf("跟随系统时选中行是 %v，系统的强调色 %v", sel, pink)
	}
	uitest.Settings(a).Accent = ""
	if sel := rowBg(frame()); !near(sel, style.Hex("#333333"), 3) {
		t.Errorf("默认的选中行是 %v，应是黑", sel)
	}

	// 青绿实心：字是白的（最深的像素也就是青绿本身）
	teal := style.Hex("#2E8B78")
	uitest.Settings(a).Accent = "teal"
	s := frame()
	if sel := rowBg(s); !near(sel, teal, 3) {
		t.Errorf("青绿实心的选中行是 %v", sel)
	}
	if m := darkest(s, s.name); m < 250 {
		t.Errorf("实心时选中行的字该是白的，最深的像素 %d", m)
	}
}
