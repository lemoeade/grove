package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// writePNG 在 root 下写一张 w×h、一种颜色的 PNG。
func writePNG(t *testing.T, root, name string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src) // 整行拷，-race 下比一个个像素写快得多
	var b bytes.Buffer
	png.Encode(&b, img)
	if err := os.WriteFile(filepath.Join(root, name), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 图片视图：大图适应着放下、小图照原大小；画布拿着键盘，= - 0 缩放；“100%”居中；⌥ 滚轮一档、双指捏合按倍数；
// 放大后拖着看；状态栏是宽 × 高，倍数只在工具栏里。
func TestImageZoom(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "big.png", 2000, 1000, color.RGBA{0, 128, 255, 200})
	writePNG(t, root, "small.png", 20, 10, color.RGBA{255, 0, 0, 255})
	a, tt, wait := newUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "big.png", true)
	a.Win().RequestFocus(app.FocusEditor) // 像在文件树里点开的
	wait("读好", func() bool { return uitest.Image(d) != nil && !uitest.Loading(d) })
	tt.Frame()
	tt.Frame()
	v := &viewOf(d).img
	p, _ := tt.Find(i18n.T("图片 big.png"))
	fit := min(1, (p.W-2*imgPad)/2000, (p.H-2*imgPad)/1000)
	if p.W <= 0 || v.zoom.Peek() != 0 || v.shown.Peek() != fit || fit >= 1 {
		t.Fatalf("适应：画布 %+v、倍数 %v（应是 %v）", p, v.shown.Peek(), fit)
	}
	mustText(t, tt, "2000 × 1000")
	mustText(t, tt, zoomLabel(fit))
	if !tt.Focused(i18n.T("图片 big.png")) {
		t.Fatal("打开图片后画布没拿键盘")
	}
	tt.Key(0, wui.KeyEqual)
	tt.Frame()
	if want := docs.ZoomStep(fit, true); v.zoom.Peek() != want {
		t.Fatalf("= 后 %v，应是 %v", v.zoom.Peek(), want)
	}
	tt.Key(0, wui.KeyMinus)
	tt.Key(0, wui.KeyMinus)
	tt.Frame()
	if v.zoom.Peek() >= fit {
		t.Fatalf("两下 - 后 %v，应比适应（%v）小", v.zoom.Peek(), fit)
	}
	tt.Key(0, wui.Key0)
	tt.Frame()
	if v.zoom.Peek() != 0 || v.shown.Peek() != fit {
		t.Fatalf("0 后没回到适应：%v", v.zoom.Peek())
	}

	mustClick(t, tt, "100%")
	tt.Frame()
	if v.zoom.Peek() != 1 || v.scroll[0].MaxX() <= 0 {
		t.Fatalf("100%%：%v，能横着滚 %v", v.zoom.Peek(), v.scroll[0].MaxX())
	}
	if want := (2000 + 2*imgPad - p.W) / 2; v.scroll[0].X() < want-1 || v.scroll[0].X() > want+1 {
		t.Errorf("100%% 应停在中间：滚到 %v，应 %v", v.scroll[0].X(), want)
	}
	mustText(t, tt, "2000 × 1000")
	mustText(t, tt, "100%")
	if !tt.Focused(i18n.T("图片 big.png")) {
		t.Error("点了工具栏，键盘没回到画布")
	}

	box, _ := tt.Find(i18n.T("图片 big.png"))
	cx, cy := box.X+box.W/2, box.Y+box.H/2
	tt.Wheel(cx, cy, 0, 40) // 不按 ⌥ 是滚动
	tt.Frame()
	if v.zoom.Peek() != 1 {
		t.Fatalf("没按 ⌥ 的滚轮也缩放了：%v", v.zoom.Peek())
	}
	tt.Tester.Wheel(wui.Point{X: cx, Y: cy}, 0, -40, false, wui.Alt)
	tt.Frame()
	if v.zoom.Peek() != 1.5 {
		t.Fatalf("⌥ 滚轮一格后 %v，应是 150%%", v.zoom.Peek())
	}
	tt.Pinch(cx, cy, 2)
	tt.Frame()
	if v.zoom.Peek() != 3 {
		t.Fatalf("捏合 2 倍后 %v", v.zoom.Peek())
	}
	x0, y0 := v.scroll[0].X(), v.scroll[0].Y()
	tt.Press(cx, cy)
	tt.Move(cx-100, cy-50)
	tt.Frame()
	if tt.Cursor() != style.CursorGrabbing {
		t.Errorf("拖着时指针是 %v", tt.Cursor())
	}
	tt.Release(cx-100, cy-50)
	tt.Frame()
	if v.scroll[0].X() != x0+100 || v.scroll[0].Y() != y0+50 {
		t.Errorf("拖了 (-100, -50)：滚动从 (%v, %v) 到 (%v, %v)", x0, y0, v.scroll[0].X(), v.scroll[0].Y())
	}

	s := a.Ed().OpenFile(r, "small.png", true)
	wait("读好小图", func() bool { return uitest.Image(s) != nil && !uitest.Loading(s) })
	tt.Frame()
	tt.Frame()
	if viewOf(s).img.shown.Peek() != 1 {
		t.Errorf("小图适应时不该放大：%v", viewOf(s).img.shown.Peek())
	}
	mustText(t, tt, "20 × 10")
	if !tt.HasText(i18n.T("十六进制")) {
		t.Error("位图的工具栏右边应有“十六进制”")
	}
}

// SVG：按文本开，⇧⌘V 预览——画布拿键盘、能缩放；里面有画不出来的（滤镜）淡淡说一句，文字画得出来、不说；改坏了上面红字、画布留着上一张；
// 标签栏的按钮叫“SVG 预览”。
func TestSVGPreviewUI(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><rect width="200" height="100" fill="#3b82f6"/><circle cx="50" cy="50" r="30" fill="none" stroke="white" stroke-width="6"/><text x="100" y="60" filter="url(#f)">Hi</text></svg>`
	os.WriteFile(filepath.Join(root, "logo.svg"), []byte(src), 0o644)
	a, tt, wait := newUI(t, ws, termState(t, false))
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "logo.svg", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	tt.Frame()
	if _, ok := tt.Find(app.Tip(i18n.T("SVG 预览"), "view.markdownPreview")); !ok {
		t.Errorf("标签栏没有“SVG 预览”按钮：%q", tt.Texts())
	}
	a.Exec("view.markdownPreview")
	tt.Frame()
	tt.Frame()
	if !uitest.Previewing(d) || !tt.Focused(i18n.T("图片 logo.svg")) {
		t.Fatalf("预览 %v，画布拿键盘 %v", uitest.Previewing(d), tt.Focused(i18n.T("图片 logo.svg")))
	}
	mustText(t, tt, i18n.Tf("预览画不出里面的%s，和浏览器里看到的不一样", i18n.T("滤镜")))
	if viewOf(d).img.shown.Peek() != 1 {
		t.Errorf("200×100 的 SVG 适应时是 %v", viewOf(d).img.shown.Peek())
	}
	tt.Key(0, wui.KeyEqual)
	tt.Frame()
	if viewOf(d).img.zoom.Peek() != 1.5 {
		t.Errorf("= 后 %v", viewOf(d).img.zoom.Peek())
	}
	uitest.Buf(d).Set(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><rect`)
	tt.Frame()
	if !hasPrefixText(tt, i18n.Tf("SVG 解析失败：%s", "")) {
		t.Fatalf("改坏了没有红字：%q", tt.Texts())
	}
	if _, ok := tt.Find(i18n.T("图片 logo.svg")); !ok {
		t.Error("改坏了画布应留着上一张")
	}
}

// 图片 diff：左右两张、下面一行“旧 · 宽 × 高 · 大小”（名字标签上有）；新加的旧的那边写“没有”；
// 一起缩放；标签条上没有上 / 下一处改动、并排 / 统一这些一行行的 diff 才用得上的。
func TestImageDiffUI(t *testing.T) {
	r := testutil.NewRepo(t, "pics")
	writePNG(t, r.Root, "logo.png", 40, 40, color.RGBA{0, 0, 255, 255})
	r.Commit("加 logo")
	writePNG(t, r.Root, "logo.png", 80, 60, color.RGBA{0, 200, 0, 160})
	writePNG(t, r.Root, "new.png", 16, 16, color.RGBA{255, 200, 0, 255})
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), termState(t, false))
	repo := uitest.Repos(a)[0]
	a.Repos().RefreshAll(app.WhyOpen)
	wait("读状态", uitest.AllLoaded(a))
	a.Ed().ShowDiffFor(repo, "logo.png")
	d := a.Ed().CurrentDoc()
	wait("读 diff", func() bool { return d != nil && !uitest.Loading(d) && uitest.ImgDiff(d) != nil })
	tt.Frame()
	tt.Frame()
	if !hasPrefixText(tt, i18n.T("旧")+" · 40 × 40 · ") || !hasPrefixText(tt, i18n.T("新")+" · 80 × 60 · ") {
		t.Fatalf("两边的说明：%q", tt.Texts())
	}
	old, _ := tt.Find(i18n.T("旧") + i18n.Colon() + "logo.png")
	now, _ := tt.Find(i18n.T("新") + i18n.Colon() + "logo.png")
	if old.W <= 0 || now.W <= 0 || old.X+old.W > now.X {
		t.Fatalf("两块画布：%+v %+v", old, now)
	}
	for _, tip := range []string{app.Tip("下一处改动", "diff.nextHunk"), app.Tip("并排，点了换成统一", "diff.unified"), app.Tip("只看改动附近", "diff.full")} {
		if _, ok := tt.Find(tip); ok {
			t.Errorf("图片 diff 的标签条上不该有 %q", tip)
		}
	}
	if _, ok := tt.Find("在编辑器中打开"); !ok {
		t.Error("图片 diff 的标签条上该有“在编辑器中打开”")
	}
	mustClick(t, tt, "100%")
	if viewOf(d).img.zoom.Peek() != 1 {
		t.Errorf("100%% 后 %v", viewOf(d).img.zoom.Peek())
	}
	a.Ed().ShowDiffFor(repo, "new.png")
	n := a.Ed().CurrentDoc()
	wait("读新文件的 diff", func() bool { return n != d && !uitest.Loading(n) && uitest.ImgDiff(n) != nil })
	tt.Frame()
	mustText(t, tt, i18n.T("旧")+" · "+i18n.T("没有"))
	if !hasPrefixText(tt, i18n.T("新")+" · 16 × 16 · ") {
		t.Errorf("新加的：%q", tt.Texts())
	}
}

// 底栏最大化着、编辑区不画时当前标签成了一张没画过的图片（关了它前面的标签）：状态栏不写它的大小，也不为了状态栏在主线程上解码；
// 还原后照常是宽 × 高。
func TestImageStatusBottomMaxed(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "big.png", 2000, 1000, color.RGBA{0, 128, 255, 200})
	a, tt, wait := newUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	img := a.Ed().OpenFile(r, "big.png", true)
	readme := a.Ed().OpenFile(r, "README.md", true) // 图片标签还没画过一帧
	wait("读好", func() bool { return uitest.Image(img) != nil && !uitest.Loading(img) && uitest.Buf(readme) != nil })
	tt.Frame()
	if b := viewOf(img).bm[0].full; b != nil || viewOf(img).img.shown.Peek() != 0 {
		t.Fatalf("图片还没画过，不该解码：%v，倍数 %v", b != nil, viewOf(img).img.shown.Peek())
	}
	uitest.SetBottomBar(a, true)
	a.Exec("view.maximizeBottom")
	tt.Frame()
	a.Ed().CloseDoc(readme)
	tt.Frame()
	tt.Frame()
	if !a.Win().BottomMaxed() || a.Ed().CurrentDoc() != img {
		t.Fatalf("该是底栏最大化着、当前标签是图片：%v %v", a.Win().BottomMaxed(), a.Ed().CurrentDoc())
	}
	if tt.HasText("2000 × 1000") {
		t.Errorf("编辑区不画时状态栏不该写图片的大小：%q", tt.Texts())
	}
	if viewOf(img).bm[0].full != nil {
		t.Error("编辑区不画时不该为了状态栏解码图片")
	}
	a.Exec("view.maximizeBottom")
	tt.Frame()
	tt.Frame()
	if fit := viewOf(img).img.shown.Peek(); fit <= 0 || !tt.HasText("2000 × 1000") {
		t.Errorf("还原后状态栏该有宽 × 高（%v）：%q", fit, tt.Texts())
	}
}

// 十六进制视图：二进制文件直接是只读的 dump，上面一条字节数和“用默认应用打开”，状态栏是光标那个字节的偏移；
// 文本 view.hex 切过去，“按文本打开”切回来。
func TestHexViewUI(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	data := make([]byte, 40)
	for i := range data {
		data[i] = byte(i * 7)
	}
	os.WriteFile(filepath.Join(root, "blob.bin"), data, 0o644)
	a, tt, wait := newUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	b := a.Ed().OpenFile(r, "blob.bin", true)
	wait("读好", func() bool { return uitest.Ready(b) })
	tt.Frame()
	tt.Frame()
	mustText(t, tt, i18n.Tf("十六进制 · %s 字节", "40"))
	mustText(t, tt, i18n.Tf("偏移 0x%X（%s）", 0, "0"))
	if !b.UsingEd() {
		t.Error("十六进制没用 ged 的编辑器")
	}
	if tt.HasText(i18n.T("按文本打开")) || tt.HasText("UTF-8") {
		t.Errorf("二进制不该有“按文本打开”、编码：%q", tt.Texts())
	}
	b.GoTo(text.Pos{Line: 1, Col: 13})
	tt.Frame()
	mustText(t, tt, i18n.Tf("偏移 0x%X（%s）", 17, "17"))
	var shown []string
	uitest.OnShowPath(a, func(p string) error { shown = append(shown, p); return nil })
	mustClick(t, tt, i18n.T("用默认应用打开"))
	if len(shown) != 1 || filepath.Base(shown[0]) != "blob.bin" {
		t.Errorf("用默认应用打开：%q", shown)
	}

	d := a.Ed().OpenFile(r, "README.md", true)
	wait("读好文本", func() bool { return uitest.Ready(d) })
	a.Exec("view.hex")
	wait("十六进制", func() bool { return uitest.Hex(d) && uitest.Ready(d) })
	tt.Frame()
	mustText(t, tt, i18n.T("按文本打开"))
	mustClick(t, tt, i18n.T("按文本打开"))
	wait("切回文本", func() bool { return !uitest.Hex(d) && uitest.Ready(d) })
	if uitest.Text(d) != "# demo\n\n第一行\n" {
		t.Errorf("切回来 %q", uitest.Text(d))
	}
}

// 写着几十亿宽的 SVG：滚到头再按原大小看，棋盘格的贴图照样一块一块往前铺（float32 的坐标到那儿加 64 已经加不动了）。
func TestHugeSVG(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="3000000000" height="100"><rect width="200" height="100" fill="#3b82f6"/></svg>`
	os.WriteFile(filepath.Join(root, "huge.svg"), []byte(src), 0o644)
	a, tt, wait := newUI(t, ws, termState(t, false))
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "huge.svg", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	a.Exec("view.markdownPreview")
	tt.Frame()
	tt.Frame()
	v := &viewOf(d).img
	v.scroll[0].ScrollTo(v.scroll[0].MaxX(), 0)
	tt.Frame()
	done := make(chan bool)
	go func() {
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			panic("画不完")
		}
	}()
	mustClick(t, tt, "100%")
	tt.Frame()
	close(done)
	if v.zoom.Peek() != 1 || v.scroll[0].X() < 1<<30 {
		t.Errorf("没按原大小看那一头：%v %v", v.zoom.Peek(), v.scroll[0].X())
	}
}
