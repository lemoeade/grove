package ui

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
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

// material 把通透背景开着的截图（材质那块是透明像素）铺到一块合成的"毛玻璃"上，和设计样稿的画法一样：
// 糊开的彩色壁纸（几团径向渐变）上盖 84% 的材质色。Tester 和 WORKBENCH_CAPTURE 都画不出系统的材质，
// 这只是近似，真窗口里透出来的是桌面，要手测。
func material(img *image.RGBA, dark bool) *image.RGBA {
	type blob struct {
		x, y, rx, ry float64 // 中心是窗口宽高的比例，半径按 1440 × 880 的窗口算
		c            color.RGBA
	}
	base, tint := color.RGBA{0xdf, 0xe3, 0xea, 255}, color.RGBA{242, 242, 245, 255}
	blobs := []blob{ // 底下的先画
		{0.30, 0.75, 500, 500, color.RGBA{0x9f, 0xe0, 0xc8, 255}},
		{0.55, 0.92, 640, 520, color.RGBA{0xf0, 0xa3, 0xc8, 255}},
		{0.88, 0.22, 600, 460, color.RGBA{0xff, 0xc4, 0x8a, 255}},
		{0.12, 0.18, 520, 420, color.RGBA{0x8f, 0xb6, 0xff, 255}},
	}
	if dark {
		base, tint = color.RGBA{0x24, 0x26, 0x2c, 255}, color.RGBA{30, 30, 34, 255}
		blobs = []blob{
			{0.55, 0.92, 640, 520, color.RGBA{0x7a, 0x3a, 0x62, 255}},
			{0.88, 0.22, 600, 460, color.RGBA{0x8a, 0x4e, 0x2a, 255}},
			{0.12, 0.18, 520, 420, color.RGBA{0x2d, 0x4f, 0x9a, 255}},
		}
	}
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	sx, sy := w/1440, h/880
	mix := func(dst *[3]float64, c color.RGBA, a float64) {
		dst[0] += (float64(c.R) - dst[0]) * a
		dst[1] += (float64(c.G) - dst[1]) * a
		dst[2] += (float64(c.B) - dst[2]) * a
	}
	out := image.NewRGBA(b)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			px := [3]float64{float64(base.R), float64(base.G), float64(base.B)}
			for _, bl := range blobs {
				dx, dy := (float64(x)-bl.x*w)/(bl.rx*sx), (float64(y)-bl.y*h)/(bl.ry*sy)
				if d := dx*dx + dy*dy; d < 0.49 { // 渐变到半径的 70% 透明
					mix(&px, bl.c, 1-math.Sqrt(d)/0.7)
				}
			}
			mix(&px, tint, 0.84)
			// 截图是预乘过的：结果 = 截图 + 材质 × (1 − 截图的不透明度)
			s := img.RGBAAt(b.Min.X+x, b.Min.Y+y)
			k := 1 - float64(s.A)/255
			out.SetRGBA(b.Min.X+x, b.Min.Y+y, color.RGBA{
				uint8(float64(s.R) + px[0]*k + 0.5), uint8(float64(s.G) + px[1]*k + 0.5), uint8(float64(s.B) + px[2]*k + 0.5), 255,
			})
		}
	}
	return out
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

// removeRepo 从列表移除 r；它的终端还没认领到 shell 的进程号（测试里常见）时移除会先问，点"移除"确认。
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
