package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 图片（二）：位图和 SVG 预览共用的图片视图——上面一条工具栏（适应、100%、缩小、放大、倍数），
// 下面两个方向都能滚的画布：拖着看、⌥ 滚轮 / 双指捏合 / = - 0 缩放，透明的地方垫棋盘格；
// 图片 diff 左右两张一起缩放；SVG 预览上面解析失败的红字；十六进制视图顶上的一条。

// imgPad 是图片四周留的空（适应时也算上）。
const imgPad = 16

// imgCanvas 是开着的一个图片视图：一块画布，图片 diff 两块（src 没有图的那块不画），一起缩放。
type imgCanvas struct {
	v     *imgView
	panes []*imgPane
}

// imgPane 是一块画布。
type imgPane struct {
	src    *wui.Memo[picture]
	size   *wui.Signal[wui.Size] // 画布多大（能滚的那块）；还没排过是 0
	zoom   *wui.Memo[float32]    // 现在画的倍数
	scroll *wui.ScrollState
	want   *wui.Point  // 刚要滚去、还没排版到的地方：一帧里连着缩放几下从它算起
	box    wui.Element // 画布，拿键盘用
}

// newCanvas 备好画布，src 各是一块上画的图。
func newCanvas(v *imgView, src ...func() picture) *imgCanvas {
	cv := &imgCanvas{v: v}
	for i, get := range src {
		p := &imgPane{src: wui.NewMemo(get), size: wui.NewSignal(wui.Size{}), scroll: v.scroll[i]}
		p.zoom = wui.NewMemo(func() float32 {
			pic := p.src.Get()
			return paneZoom(v.zoom.Get(), p.size.Get(), pic.w, pic.h)
		})
		cv.panes = append(cv.panes, p)
	}
	wui.Watch(cv.shown, func(z, _ float32) { v.shown.Set(z) })
	wui.Watch(func() wui.Size {
		if p := cv.main(); p != nil {
			pic := p.src.Get()
			return wui.Size{Width: pic.w, Height: pic.h}
		}
		return wui.Size{}
	}, func(sz, _ wui.Size) { v.size.Set(sz) })
	return cv
}

// watchDetail 在第 i 块画布要的粗细变了时（缩放、窗口变大、换了显示器）调 sharpen，建好时也调一次。
func (cv *imgCanvas) watchDetail(i int, sharpen func(to detail)) {
	p, c := cv.panes[i], wui.Current()
	wui.Watch(func() detail {
		if p.size.Get().Width <= 0 { // 还不知道画布多大，倍数是假的
			return detail{}
		}
		return detailOf(p.src.Get(), p.zoom.Get(), density(c), cv.v.zoom.Get() == 0)
	}, func(to, _ detail) {
		if to.small > 0 {
			sharpen(to)
		}
	})
}

// main 是工具栏和状态栏说的那块画布：有图的里面最右边的；都没有图是 nil。
func (cv *imgCanvas) main() *imgPane {
	for i := len(cv.panes) - 1; i >= 0; i-- {
		if p := cv.panes[i]; p.src.Get().src != nil {
			return p
		}
	}
	return nil
}

// shown 是工具栏写的倍数：两块画布适应时可能不一样，写右边的。
func (cv *imgCanvas) shown() float32 {
	if p := cv.main(); p != nil {
		return p.zoom.Get()
	}
	return 0
}

// focus 把键盘给画布（点完工具栏接着按 = - 0）。
func (cv *imgCanvas) focus() {
	for _, p := range cv.panes {
		if p.src.Peek().src != nil {
			p.box.Focus()
			return
		}
	}
}

// paneZoom 是画布上画的倍数：适应（zoom 为 0）时大图缩到放得下、小图照原大小。
func paneZoom(zoom float32, view wui.Size, iw, ih float32) float32 {
	if zoom > 0 {
		return zoom
	}
	if view.Width <= 0 || view.Height <= 0 || iw <= 0 || ih <= 0 {
		return 1
	}
	return max(0.01, min(1, (view.Width-2*imgPad)/iw, (view.Height-2*imgPad)/ih))
}

// fit 回到适应（工具栏的“适应”、0 键）。
func (cv *imgCanvas) fit() {
	cv.v.zoom.Set(0)
	for _, p := range cv.panes {
		p.scrollTo(0, 0)
	}
}

// step 放大 / 缩小一档，画布中心不动。
func (cv *imgCanvas) step(up bool) { cv.zoomTo(docs.ZoomStep(cv.shown(), up), nil, 0, 0) }

// zoomTo 缩放到 z（夹在 ZoomSteps 两头之间）：画布 at 上 (ax, ay) 下面的那一点不动，别的画布按各自的中心；at 为 nil 都按中心。
func (cv *imgCanvas) zoomTo(z float32, at *imgPane, ax, ay float32) {
	z = min(max(z, docs.ZoomSteps[0]), docs.ZoomSteps[len(docs.ZoomSteps)-1])
	for _, p := range cv.panes {
		view := p.size.Peek()
		iw, ih := p.src.Peek().w, p.src.Peek().h
		if view.Width <= 0 || view.Height <= 0 || iw <= 0 || ih <= 0 {
			continue
		}
		x, y := ax, ay
		if p != at {
			x, y = view.Width/2, view.Height/2
		}
		z0, from := p.zoom.Peek(), p.at()
		p.scrollTo(keepPoint(from.X, x, view.Width, iw, z0, z), keepPoint(from.Y, y, view.Height, ih, z0, z))
	}
	cv.v.zoom.Set(z)
}

// at 是画布滚到哪（要滚去的还没排版到时是那里）。
func (p *imgPane) at() wui.Point {
	if p.want != nil {
		return *p.want
	}
	return wui.Point{X: p.scroll.X(), Y: p.scroll.Y()}
}

func (p *imgPane) scrollTo(x, y float32) {
	p.want = &wui.Point{X: x, Y: y}
	p.scroll.ScrollTo(x, y)
}

// keepPoint 是一个方向上缩放后的滚动位置：画布长 view、图长 n，从 z0 缩放到 z1，画布上 at 处的那一点不动。
func keepPoint(s, at, view, n, z0, z1 float32) float32 {
	content := func(z float32) float32 { return max(view, n*z+2*imgPad) }
	off := func(z float32) float32 { return (content(z) - n*z) / 2 } // 图在内容里的左边（上边）
	img := (s + at - off(z0)) / z0                                   // 那一点在图里的位置（图的像素）
	return max(0, min(img*z1+off(z1)-at, content(z1)-view))
}

// imageView 是一张图（位图，或 SVG 预览解析出来的）：工具栏和画布；画布要的粗细变了调 sharpen（矢量图没有，是 nil）；
// focused 同 docContent，刚打开时画布拿键盘（= - 0 能用）。
func imageView(actMD app.MDMod, actWin app.WinMod, d *docs.Doc, src func() picture, sharpen func(to detail), focused func() bool) {
	cv := newCanvas(&viewOf(d).img, src)
	if sharpen != nil {
		cv.watchDetail(0, sharpen)
	}
	imageBar(actMD, cv, d, d.Image != nil)
	box := cv.pane(0, i18n.Tf("图片 %s", d.Title))
	takeFocus(box, func() bool { return focused() && actWin.TakeFocus(app.FocusEditor) })
}

// imageBar 是图片视图上面的一条：适应、100%、缩小、放大、现在的倍数；位图（hex）右边“十六进制”。
func imageBar(actMD app.MDMod, cv *imgCanvas, d *docs.Doc, hex bool) {
	t := theme()
	then := func(f func()) func() { return func() { f(); cv.focus() } }
	at := func(z float32) func() bool { return func() bool { return cv.v.zoom.Get() == z } }
	wui.Row().Style(style.Height(stripHeight), style.Padding(0, 8), style.Gap(2), style.Align(style.Center), style.NoShrink(true), style.BorderColor(t.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		textButtonOn(i18n.T("适应"), i18n.T("大图缩到放得下，小图照原大小（0）"), nil, at(0), then(cv.fit))
		textButtonOn("100%", i18n.T("按原大小显示"), nil, at(1), then(func() { cv.zoomTo(1, nil, 0, 0) }))
		rowButton(iconMinus, i18n.T("缩小"), i18n.T("缩小（-，或按住 ⌥ 滚动、双指捏合）"), then(func() { cv.step(false) }))
		rowButton(iconPlus, i18n.T("放大"), i18n.T("放大（=，或按住 ⌥ 滚动、双指张开）"), then(func() { cv.step(true) }))
		wui.Text(func() string { return zoomLabel(cv.shown()) }).Style(style.FontSize(capFont), style.TextColor(t.TextMuted), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, 0, 6))
		wui.Spacer()
		if hex {
			when(func() bool { return actMD.CanHex(d) }, func() {
				textButton(i18n.T("十六进制"), app.Tip(i18n.T("以十六进制查看"), "view.hex"), func() { actMD.SetHex(d, true) })
			})
		}
	})
}

// zoomLabel 是倍数的写法：125%。
func zoomLabel(z float32) string { return fmt.Sprintf("%d%%", int(math.Round(float64(z)*100))) }

// pane 画第 i 块画布：比画布小的图居中，大的能滚、能拖；返回画布好交键盘。
func (cv *imgCanvas) pane(i int, label string) wui.Element {
	p := cv.panes[i]
	p.want = nil
	p.box = wui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Grow(1), style.MinWidth(0), style.MinHeight(0)).
		TrackScroll(p.scroll).Focusable().Label(label)
	wui.Watch(p.box.Size().Get, func(v, _ wui.Size) { p.size.Set(v) })
	// 图画多大；四周留着空，比画布小时内容和画布一样大、图在中间
	img := wui.NewMemo(func() wui.Size {
		pic, z := p.src.Get(), p.zoom.Get()
		return wui.Size{Width: pic.w * z, Height: pic.h * z}
	})
	content := func() wui.Size {
		view, m := p.size.Get(), img.Get()
		return wui.Size{Width: max(view.Width, m.Width+2*imgPad), Height: max(view.Height, m.Height+2*imgPad)}
	}
	big := func() bool { return content() != p.size.Get() }
	cv.input(p, big)
	p.box.Children(func() {
		wui.Column().Style(style.Width(func() float32 { return content().Width }), style.Height(func() float32 { return content().Height }),
			style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			p.picture(img, content)
		})
	})
	return p.box
}

// picture 是画布里的那张图，下面垫棋盘格。图放得很大时棋盘格只铺框里看得见的那一片（按贴图取整，滚出去了再铺）。
func (p *imgPane) picture(img *wui.Memo[wui.Size], content func() wui.Size) {
	seen := wui.NewMemo(func() wui.Rect {
		view, m, all := p.size.Get(), img.Get(), content()
		return tiled(wui.Rect{X: p.scroll.X() - (all.Width-m.Width)/2, Y: p.scroll.Y() - (all.Height-m.Height)/2, W: view.Width, H: view.Height}, m)
	})
	src := wui.NewMemo(func() wui.ImageSource {
		pic := p.src.Get()
		s := pic.src
		if bm, ok := s.(*wui.Bitmap); ok && p.zoom.Get() >= docs.PixelZoom && pic.whole() {
			// 放得很大时一个像素一个方块，看得清。Pixelated 是位图上的开关、没有关掉的办法：开在一份浅拷贝上
			// （共用解码好的像素和纹理），原来那份照旧平滑
			cp := *bm
			return cp.Pixelated()
		}
		return s
	})
	dark := theme().Dark
	box := wui.Box().Style(style.Width(func() float32 { return img.Get().Width }), style.Height(func() float32 { return img.Get().Height }), style.NoShrink(true))
	box.Draw(func(pt *wui.Painter, r wui.Rect) {
		if v := p.size.Peek(); v.Width <= 0 || src.Peek() == nil { // 还不知道画布多大：先不画，免得闪一下原大小
			return
		}
		checker(pt, r, seen.Peek(), dark)
		pt.Image(src.Peek(), r, wui.FillBox)
	})
	type shown struct {
		seen wui.Rect
		src  wui.ImageSource
	}
	wui.Watch(func() shown { return shown{seen.Get(), src.Get()} }, func(_, _ shown) { box.Repaint() })
}

// input 接画布的输入：= - 0（⇧= 也是放大）、⌥ 滚轮和双指捏合缩放，左键按下拖着看。别的照常（滚轮滚动、Tab）。
func (cv *imgCanvas) input(p *imgPane, big func() bool) {
	dragging := wui.NewSignal(false)
	p.box.Style(style.Dynamic(func() style.Attr {
		switch {
		case !big():
			return style.Of()
		case dragging.Get():
			return style.Cursor(style.CursorGrabbing)
		}
		return style.Cursor(style.CursorGrab)
	}))
	p.box.OnKey(func(ev wui.KeyEvent) bool {
		if ev.Mods&^wui.Shift != 0 {
			return false
		}
		switch ev.Key {
		case wui.KeyEqual:
			cv.step(true)
		case wui.KeyMinus:
			cv.step(false)
		case wui.Key0:
			cv.fit()
		default:
			return false
		}
		return true
	})
	p.box.OnScroll(func(ev wui.ScrollEvent) bool {
		if ev.Mods&wui.Alt == 0 || ev.DY == 0 {
			return false
		}
		z := docs.ZoomStep(cv.shown(), ev.DY < 0) // 鼠标滚轮一格一档
		if ev.Precise {                           // 触控板一点点地滚
			z = cv.shown() * float32(math.Exp(float64(-ev.DY)/200))
		}
		cv.zoomTo(z, p, ev.X, ev.Y)
		return true
	})
	p.box.OnPinch(func(ev wui.Pinch) {
		if ev.Scale > 0 {
			cv.zoomTo(cv.shown()*ev.Scale, p, ev.X, ev.Y)
		}
	})
	var down, from wui.Point
	p.box.OnPointer(func(ev wui.PointerEvent) {
		switch ev.Kind {
		case wui.PointerPress:
			if ev.Button == 0 {
				p.box.Focus()
				down, from = ev.Window, p.at()
				dragging.Set(true)
			}
		case wui.PointerMove:
			if dragging.Peek() {
				p.scrollTo(max(0, from.X-(ev.Window.X-down.X)), max(0, from.Y-(ev.Window.Y-down.Y)))
			}
		default:
			dragging.Set(false)
		}
	})
	wui.Watch(func() [4]float32 {
		return [4]float32{p.scroll.X(), p.scroll.Y(), p.scroll.MaxX(), p.scroll.MaxY()}
	}, func(_, _ [4]float32) { p.want = nil })
}

// checkerDIP 是棋盘格一块贴图画多大：128 像素见方、16 像素一格的贴图画成 64 DIP（一格 8 DIP）。
const checkerDIP = 64

// checkerTiles 是棋盘格的贴图，浅色、深色各一份，用到才做（各 64 KB）；做好就不变（sync.OnceValue，不是可写的包级状态）。
var checkerTiles = [2]func() *wui.Bitmap{
	sync.OnceValue(func() *wui.Bitmap {
		return newChecker(color.RGBA{0xff, 0xff, 0xff, 0xff}, color.RGBA{0xe4, 0xe4, 0xe7, 0xff})
	}),
	sync.OnceValue(func() *wui.Bitmap {
		return newChecker(color.RGBA{0x2a, 0x2a, 0x2d, 0xff}, color.RGBA{0x3a, 0x3a, 0x3e, 0xff})
	}),
}

func checkerTile(dark bool) *wui.Bitmap {
	if dark {
		return checkerTiles[1]()
	}
	return checkerTiles[0]()
}

// newChecker 画一块 128 像素见方、16 像素一格的棋盘格贴图（a、b 两色相间）。
func newChecker(a, b color.RGBA) *wui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			c := a
			if (x/16+y/16)%2 == 1 {
				c = b
			}
			img.SetRGBA(x, y, c)
		}
	}
	return wui.NewBitmap(img).Pixelated()
}

// checker 在图的框 r 里垫棋盘格（透明的地方看得出来），只铺 vis（看得见的那几块贴图，tiled；按框的左上角算）。
func checker(p *wui.Painter, r, vis wui.Rect, dark bool) {
	if vis.W <= 0 || vis.H <= 0 {
		return
	}
	tile := checkerTile(dark)
	// 数着块数铺：图有几十亿宽时 float32 的坐标加 64 还是原来那个数，按坐标走就停不下来
	count := func(n float32) int { return int(math.Ceil(float64(n / checkerDIP))) }
	p.Clip(r, 0, func() {
		for row := range count(vis.H) {
			for col := range count(vis.W) {
				x, y := vis.X+float32(col)*checkerDIP, vis.Y+float32(row)*checkerDIP
				p.ImageRegion(tile, wui.Rect{}, wui.Rect{X: r.X + x, Y: r.Y + y, W: checkerDIP, H: checkerDIP}, wui.ImageOptions{})
			}
		}
	})
}

// tiled 是 m 大的图里看得见的 vis 那一片，往外取整到棋盘格的贴图。
func tiled(vis wui.Rect, m wui.Size) wui.Rect {
	down := func(v float32) float32 { return float32(math.Floor(float64(max(0, v)/checkerDIP))) * checkerDIP }
	up := func(v, n float32) float32 { return min(n, float32(math.Ceil(float64(v/checkerDIP)))*checkerDIP) }
	x, y := down(vis.X), down(vis.Y)
	return wui.Rect{X: x, Y: y, W: max(0, up(vis.X+vis.W, m.Width)-x), H: max(0, up(vis.Y+vis.H, m.Height)-y)}
}

// svgPreview 是 SVG 的预览（⇧⌘V）：按缓冲区现在的文字画，改了跟着变；解析失败上面一条红字、画布上留着上一张；
// 里面有 mygo 画不出来的东西（内嵌 HTML、滤镜……）淡淡地说一句。
func svgPreview(actMD app.MDMod, actWin app.WinMod, d *docs.Doc, focused func() bool) {
	type parsed struct {
		img          *wui.SVG
		err, missing string
	}
	svg := read(func() parsed {
		img, errText, missing := svgParsed(d)
		return parsed{img, errText, missingNames(missing)}
	})
	wui.Show(func() bool { return svg.Get().err != "" }, func() {
		noticeBar(barBad, iconAlert, func() string { return i18n.Tf("SVG 解析失败：%s", svg.Get().err) }, nil)
	})
	wui.Show(func() bool { return svg.Get().missing != "" }, func() {
		noticeBar(barNote, iconInfo, func() string {
			return i18n.Tf("预览画不出里面的%s，和浏览器里看到的不一样", svg.Get().missing)
		}, nil)
	})
	drawn := func() bool { return svg.Get().img != nil }
	wui.Watch(drawn, func(ok, _ bool) {
		if !ok { // 画不出来了：状态栏不留上一张的大小
			viewOf(d).img.size.Set(wui.Size{})
		}
	})
	wui.Show(drawn, func() {
		imageView(actMD, actWin, d, func() picture { return vector(svg.Get().img) }, nil, focused)
	}, func() {
		message(iconImage, i18n.T("SVG 画不出来"), app.KeyHint("view.markdownPreview", "改好源码（%s 回去）后这里跟着变", "改好源码后这里跟着变"))
	})
}

// missingNames 把 SVG.Unsupported 的几项说成人话，连成一句；没有专门说法的照它的写法（属性名、<元素>）。
func missingNames(missing []string) string {
	var names []string
	for _, m := range missing {
		switch {
		case m == "textLength" || m == "lengthAdjust": // 只差一点字距，徽章都有，不值得说
			continue
		case m == "<foreignObject>":
			m = i18n.T("内嵌 HTML")
		case m == "<image>":
			m = i18n.T("内嵌图")
		case m == "filter":
			m = i18n.T("滤镜")
		case m == "<pattern>":
			m = i18n.T("图案填充")
		case m == "<set>" || strings.HasPrefix(m, "<animate"):
			m = i18n.T("动画")
		}
		if !slices.Contains(names, m) {
			names = append(names, m)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return i18n.List(names)
}

// diffSide 是图片 diff 的一边：画的图，或者为什么没有（why，空着是这边本来就没有），和下面那行说明。
type diffSide struct {
	pic                picture
	name, why, caption string
}

func diffSideOf(d *docs.Doc, i int, room wui.Size) diffSide {
	if d.ImgDiff == nil {
		return diffSide{}
	}
	s := d.ImgDiff[i]
	b := bitmapOf(d, i+1, s.Image, room)
	bad := b.err
	if bad != "" {
		bad = i18n.Tf("图片解码失败：%s", bad)
	}
	pic := b.picture()
	return diffSide{pic, s.Name, s.Err + bad, imgCaption(sideName(i), &s, pic, d.ImgDiff[0].Name != d.ImgDiff[1].Name)}
}

func sideName(i int) string {
	if i == 1 {
		return i18n.T("新")
	}
	return i18n.T("旧")
}

// imageDiff 是图片的 diff（工作区、暂存区、提交里的改动）：左边旧的、右边新的，一起缩放、各自滚动；
// 每张下面一行“旧 · 宽 × 高 · 大小”（改过名的加上名字；没改名的，标签上已经写着），没有的那边（新加、删掉的）写“没有”，解不出来的写为什么。
func imageDiff(actMD app.MDMod, d *docs.Doc) {
	t := theme()
	var sides [2]*wui.Memo[diffSide]
	var src [2]func() picture
	h := hook()
	for i := range sides {
		sides[i] = read(func() diffSide { return diffSideOf(d, i, roomOf(h.c)) })
		src[i] = func() picture { return sides[i].Get().pic }
	}
	cv := newCanvas(&viewOf(d).img, src[0], src[1])
	for i := range sides {
		cv.watchDetail(i, func(to detail) { h.sharpen(actMD, d, i+1, to) })
	}
	imageBar(actMD, cv, d, false)
	wui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		for i, side := range sides {
			if i == 1 {
				wui.Box().Style(style.Width(1), style.NoShrink(true), style.Background(t.Border))
			}
			wui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
				wui.Show(func() bool { return side.Get().pic.src != nil }, func() {
					cv.pane(i, sideName(i)+i18n.Colon()+side.Peek().name)
				}, func() {
					wui.DynamicOn(func() string { return side.Get().why }, func(why string) {
						if why != "" {
							message(iconAlert, why, "")
							return
						}
						message(iconImage, i18n.T("没有"), "")
					})
				})
				wui.Text(func() string { return side.Get().caption }).Style(style.FontSize(capFont), style.TextColor(t.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.Padding(4, 12), style.NoShrink(true),
					style.BorderColor(t.Border), style.BorderWidth(1, 0, 0, 0))
			})
		}
	})
}

// imgCaption 是图片 diff 一边下面的那行（pic 是这边画的图）；named 是写上这边的名字。
func imgCaption(which string, s *docs.ImgSide, pic picture, named bool) string {
	if s.Image == nil && s.Err == "" {
		return which + " · " + i18n.T("没有")
	}
	out := which
	if named {
		out += " · " + s.Name
	}
	if pic.src != nil {
		out += fmt.Sprintf(" · %.0f × %.0f", pic.w, pic.h)
	}
	return out + " · " + docs.HumanSize(int64(s.Size))
}

// hexBar 是十六进制视图上面的一条：多少字节（只显示了前 1 MB 的说一声），右边用默认应用打开、按文本 / 图片打开（切回去）。
func hexBar(actMD app.MDMod, d *docs.Doc) {
	note := read(func() string {
		if d.HexTotal > docs.HexMax {
			return i18n.Tf("十六进制 · 只显示前 1 MB，共 %s 字节", docs.Grouped(d.HexTotal))
		}
		return d.HexNote()
	})
	noticeBar(barNote, iconFile, note, func() {
		if d.IsFile() && d.Abs != "" {
			linkButton(i18n.T("用默认应用打开"), i18n.T("交给系统里打开这种文件的应用")).OnClick(func() { actMD.OpenDefault(d) })
		}
		when(func() bool { return actMD.CanHex(d) }, func() {
			label, tip := i18n.T("按文本打开"), i18n.T("切回文本")
			if docs.IsImage(d.Name()) {
				label, tip = i18n.T("按图片打开"), i18n.T("切回图片")
			}
			linkButton(label, app.Tip(tip, "view.hex")).OnClick(func() { actMD.SetHex(d, false) })
		})
	})
}
