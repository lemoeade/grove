package ui

import (
	"fmt"
	"image/color"
	"math"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
)

// 这个文件是 Markdown 预览里的 Mermaid 图和公式：给 gmd.Options 挂上 Code["mermaid"]、Math、InlineMath，
// 从窗口的渲染器（app.Renderer，internal/render）取图画：图是位图，颜色跟着主题（mdPalette）；公式多半是矢量，
// 用画的时候的字色，换主题不用重画。没好的先显示代码块 / TeX，坏了的代码块上面一行红字。

// mdRend 是渲染器现在的样子：变了预览要再问它。
type mdRend struct {
	r    *render.Renderer // 没有（设置里关了、测试里没给）是 nil，$…$ 也不认（照旧是字）
	gen  uint64           // 行内公式的代数：有了新的结果
	zoom float32
	// scale 是一个 DIP 几个像素：显示器的（画的时候记下的 Painter.Scale，还没画过当 Retina）乘界面缩放（Painter.Scale 不含它）。
	scale float32
}

func (m *mdPane) readRend() mdRend {
	r := m.md.Renderer()
	if r == nil {
		return mdRend{}
	}
	zoom := m.prefs.ZoomFactor()
	return mdRend{r: r, gen: r.Gen(), zoom: zoom, scale: r.Scale(2) * zoom}
}

// mdInk 是渲染时要的主题颜色，预览建的时候算一次（换主题整个窗口重建）。
type mdInk struct {
	dark    bool
	size    float32
	color   string // 字色，给 MathJax 的 currentColor
	palette string // Mermaid 的配色
}

func newMDInk(t *wui.Theme) mdInk {
	ink := mdInk{dark: t.Dark, size: t.FontSize, color: hexColor(t.Text), palette: mdPalette(t)}
	if ink.size == 0 {
		ink.size = 14
	}
	return ink
}

// renderHooks 给 o 挂上图和公式的钩子；没有渲染器就不挂。渲染器有了、没了预览整个重做（mdPane.show）。
func (m *mdPane) renderHooks(o *gmd.Options) {
	if m.rend.Peek().r == nil {
		return
	}
	o.Extensions = parser.Default | parser.ExtDollarMath
	o.Code = map[string]func(*gmd.CodeBlockView){
		"mermaid": func(b *gmd.CodeBlockView) {
			b.Fit(func() { // 在字的那一栏里居中，图比它宽才往右多占
				m.rendered(func() render.Request {
					return render.Request{Kind: render.Mermaid, Src: b.Code(), Dark: m.ink.dark, Scale: m.rend.Get().scale, Palette: m.ink.palette}
				}, i18n.T("Mermaid 图"), b.TextColumn(), func() { gmd.DefaultCodeBlock(b) })
			})
		},
	}
	o.Math = func(tex string) {
		m.rendered(func() render.Request { return m.mathRequest(render.Math, tex, m.ink.size) }, tex, style.Attr{}, func() {
			wui.Row().Style(style.Overflow(style.ScrollX), style.AlignSelf(style.Stretch)).Children(func() {
				wui.Text(tex).Style(style.Font("monospace"), style.FontSize(m.ink.size*0.875), style.TextColor(style.Palette.TextMuted), style.NoWrap(true), style.Margin(0, style.AutoMargin))
			})
		})
	}
	o.InlineMath = func(tex string, size float32) (gmd.InlineObject, bool) {
		res, ok := m.rend.Peek().r.Get(m.mathRequest(render.Inline, tex, size))
		img := res.Image()
		if !ok || img == nil {
			return gmd.InlineObject{}, false // 先按 TeX 显示；好了 gen 变，段落重排
		}
		if res.Vector != nil {
			img = m.inkOf(res.Vector, res.W, res.H)
		}
		return gmd.InlineObject{Width: res.W, Height: res.H - res.Depth, Depth: res.Depth, Draw: func(p *wui.Painter, rc wui.Rect) {
			m.seenScale(p)
			p.Image(img, rc, wui.FillBox)
		}}, true
	}
}

// inkOf 是矢量的行内公式 w×h（DIP）按字色画出来的位图：Painter.Image 把 currentColor 画成黑的，Painter.Icon 又不认别的颜色。
func (m *mdPane) inkOf(svg *wui.SVG, w, h float32) *wui.Bitmap {
	px := func(v float32) int { return int(math.Ceil(float64(v * m.rend.Peek().scale))) }
	c := theme().Text
	return wui.NewBitmap(svg.Image(px(w), px(h), color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}))
}

func (m *mdPane) mathRequest(kind, tex string, size float32) render.Request {
	return render.Request{Kind: kind, Src: tex, Dark: m.ink.dark, Scale: m.rend.Get().scale, Size: size, Color: m.ink.color, Macros: m.v.macros.Get()}
}

// seenScale 记下画的时候的像素密度；和上次不一样（挪到了别的显示器）就跳一下，按新的再要一遍。
func (m *mdPane) seenScale(p *wui.Painter) {
	r := m.rend.Peek().r
	if r.Scale(0) == p.Scale() {
		return
	}
	first := r.Scale(0) == 0 && p.Scale() == 2 // 猜的就是对的
	r.SeenScale(p.Scale())
	if !first {
		m.h.changed()
	}
}

// mdRenderErr 是渲染不出来的原因（能比较的 error）。
type mdRenderErr string

func (e mdRenderErr) Error() string { return string(e) }

// rendered 是块级的一张：好了居中画图（比外面宽时按比例缩小）；在渲染时先显示 fallback（代码块 / TeX）和一行淡字；
// 坏了显示 fallback，上面一行红字（错误信息，column 限它多宽；公式整块已经在字的那一栏里，不用限）。req 在绑定里读，
// 变了（改了源码、换了像素密度）重新要。
func (m *mdPane) rendered(req func() render.Request, label string, column style.Attr, fallback func()) {
	pic := gmd.NewPicture(gmd.PictureSource{
		Get: func() (wui.ImageSource, float32, float32, error, bool) {
			r := m.rend.Get().r
			if r == nil { // 刚关掉，这一块马上就拆
				return nil, 0, 0, nil, false
			}
			res, ok := r.Get(req())
			if res.Err != "" {
				return nil, 0, 0, mdRenderErr(res.Err), ok
			}
			img := res.Image()
			return img, res.W, res.H, nil, ok && img != nil && res.W > 0 && res.H > 0
		},
		Key:  func() any { return req() },
		Tick: m.h.pulse.Follow,
	})
	later := gmd.Later()
	wui.Column().Style(style.AlignSelf(style.Stretch), style.Gap(6)).Children(func() {
		wui.DynamicOn(pic.Look, func(im gmd.PictureLook) {
			later(func() {
				switch {
				case im.Err != nil:
					msg := i18n.Tf("画不出来：%s", im.Err)
					if im.Err == mdRenderErr(render.OldWebKit) {
						msg = i18n.T("画 Mermaid 图要 Safari 17.4 或更新的版本：在“系统设置 → 通用 → 软件更新”里更新")
					}
					wui.Text(msg).Style(style.FontSize(noteFont), style.TextColor(style.Palette.Danger), column).Selectable()
					fallback()
				case im.OK:
					pic.Box(label).Style(style.AlignSelf(style.Center), style.Width(im.W), style.MaxWidth(style.Percent(100)), style.AspectRatio(im.W/im.H), style.NoShrink(true)).
						DrawOver(func(p *wui.Painter, _ wui.Rect) { m.seenScale(p) })
				default:
					fallback()
					wui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
						spinner(iconInline)
						wui.Text(i18n.T("渲染中…")).Style(style.FontSize(noteFont), style.TextColor(faintInk(theme())))
					})
				}
			})
		})
	})
}

// mdPalette 是 Mermaid 图的配色（JSON，给渲染页）：从主题来，图的底是透明的，节点比底深 / 亮一点点，线和次要的字用淡字色，
// 强调色是主题的。带透明的颜色压到预览的底（editorBg）上。
func mdPalette(t *wui.Theme) string {
	bg := editorBg(t)
	solid := func(c style.Color) string { return hexColor(c.Over(bg)) }
	return render.Palette{
		Bg: hexColor(bg), Fg: solid(t.Text), Line: solid(t.TextMuted), Muted: solid(t.TextMuted), Accent: solid(accentInk(t)),
		Surface: solid(gray(t, grayRow)), Surface2: solid(gray(t, grayOn)), Border: solid(t.Border),
	}.JSON()
}

// hexColor 是 c 的 #rrggbb。
func hexColor(c style.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
