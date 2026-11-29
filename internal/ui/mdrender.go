package ui

import (
	"fmt"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
)

// 这个文件是 Markdown 预览里的 Mermaid 图和公式：给 markdown.Options 挂上 Code["mermaid"]、Math、InlineMath，
// 从窗口的渲染器（app.Renderer，internal/render）取图画：图是位图，颜色跟着主题（mdPalette）；公式多半是矢量，
// 用画的时候的字色，换主题不用重画。没好的先显示代码块 / TeX，坏了的代码块上面一行红字。

// mdRender 给 o 挂上（或摘掉）钩子，返回行内公式的代数（预览拿它当 key：有了新的行内结果，段落重排）。
// 渲染器没有（设置里关了、测试里没给）时摘掉，$…$ 也不认（照旧是字）。
func mdRender(renderer func() *render.Renderer, zoomFactor func() float32, c *wui.Context, o *gmd.Options) uint64 {
	r := renderer()
	if r == nil {
		o.Code, o.Math, o.InlineMath, o.Extensions = nil, nil, nil, 0
		return 0
	}
	t := c.Theme()
	dark, color, pal := t.Dark, hexColor(t.Text), mdPalette(t)
	// 一个 DIP 几个像素：显示器的（画的时候记下的 Painter.Scale，还没画过当 Retina）乘界面缩放（Painter.Scale 不含它）
	zoom := zoomFactor()
	scale := r.Scale(2) * zoom
	size := t.FontSize
	if size == 0 {
		size = 14
	}
	o.Extensions = parser.Default | parser.ExtDollarMath
	o.Code = map[string]func(*wui.Context, *gmd.CodeBlockView){
		"mermaid": func(c *wui.Context, b *gmd.CodeBlockView) {
			q := render.Request{Kind: render.Mermaid, Src: b.Code(), Dark: dark, Scale: scale, Palette: pal}
			renderedBlock(c, r, q, zoom, i18n.T("Mermaid 图"), func() { gmd.DefaultCodeBlock(c, b) })
		},
	}
	o.Math = func(c *wui.Context, tex string) {
		q := render.Request{Kind: render.Math, Src: tex, Dark: dark, Scale: scale, Size: size, Color: color}
		renderedBlock(c, r, q, zoom, tex, func() {
			th := c.Theme()
			wui.ScrollHorizontal(c).AlignSelf(wui.Stretch).Children(func() {
				wui.Text(c, tex).Font("monospace").FontSize(size*0.875).TextColor(th.TextMuted).NoWrap().Margin(0, wui.Auto)
			})
		})
	}
	o.InlineMath = func(tex string, size float32) (gmd.InlineObject, bool) {
		q := render.Request{Kind: render.Inline, Src: tex, Dark: dark, Scale: scale, Size: size, Color: color}
		res, ok := r.Get(q)
		if !ok || res.Image() == nil {
			return gmd.InlineObject{}, false // 先按 TeX 显示；好了 Gen 变，段落重排
		}
		return gmd.InlineObject{Width: res.W, Height: res.H - res.Depth, Depth: res.Depth, Draw: func(p *wui.Painter, rc wui.Rect) {
			drawRendered(p, r, q, res, rc, zoom)
		}}, true
	}
	return r.Gen()
}

// renderedBlock 是块级的一张：好了居中画图（超宽时按比例缩到预览宽）；在渲染时先显示 fallback（代码块 / TeX）和一行淡字；
// 坏了显示 fallback，上面一行红字（错误信息）。
func renderedBlock(c *wui.Context, r *render.Renderer, q render.Request, zoom float32, label string, fallback func()) {
	t := c.Theme()
	res, ok := r.Get(q)
	switch {
	case ok && res.Image() != nil && res.W > 0 && res.H > 0:
		wui.Box(c).AlignSelf(wui.Center).FillWidth().MaxWidth(res.W).AspectRatio(res.W / res.H).Shrink(0).
			Role(wui.RoleImage).Label(label).Draw(func(p *wui.Painter, rc wui.Rect) { drawRendered(p, r, q, res, rc, zoom) })
	case ok && res.Err != "":
		msg := i18n.Tf("画不出来：%s", res.Err)
		if res.Err == render.OldWebKit {
			msg = i18n.T("画 Mermaid 图要 Safari 17.4 或更新的版本：在“系统设置 → 通用 → 软件更新”里更新")
		}
		wui.Column(c).AlignSelf(wui.Stretch).Gap(6).Children(func() {
			wui.Text(c, msg).FontSize(noteFont).TextColor(t.Danger).Selectable()
			fallback()
		})
	default:
		wui.Column(c).AlignSelf(wui.Stretch).Gap(6).Children(func() {
			fallback()
			wui.Text(c, i18n.T("渲染中…")).FontSize(11.5).TextColor(t.TextMuted.Alpha(0.8))
		})
	}
}

// drawRendered 画一张：按这一帧的主题和像素密度再取一次（换了主题、挪到别的显示器时换成对的那张，没好之前画手里的）。
// 矢量的公式 mygo 按这一帧的字色和像素画，不用再取。
func drawRendered(p *wui.Painter, r *render.Renderer, q render.Request, res render.Result, rc wui.Rect, zoom float32) {
	th := p.Theme()
	q.Scale, q.Dark = p.Scale()*zoom, th.Dark
	if q.Kind == render.Mermaid {
		q.Palette = mdPalette(th)
	} else {
		q.Color = hexColor(th.Text)
	}
	r.SeenScale(p.Scale())
	if cur, ok := r.Get(q); ok && cur.Image() != nil {
		res = cur
	}
	if img := res.Image(); img != nil {
		p.Image(img, rc, wui.FillBox)
	}
}

// mdPalette 是 Mermaid 图的配色（JSON，给渲染页）：从主题来，图的底是透明的，节点比底深 / 亮一点点，线和次要的字用淡字色，
// 强调色是主题的。底色取 mygo 浅色 / 深色主题的窗口底，不取这里的 Background：排版时（Context）和画的时候（Painter）
// 的 Background 不一定一样（卡片、毛玻璃），两边算出两套配色就要画两遍。带透明的颜色压到底色上。
func mdPalette(t *wui.Theme) string {
	bg := wui.LightTheme().Background
	if t.Dark {
		bg = wui.DarkTheme().Background
	}
	bg = bg.Over(wui.RGB(0, 0, 0)) // 万一带透明
	solid := func(c wui.Color) string { return hexColor(c.Over(bg)) }
	return render.Palette{
		Bg: hexColor(bg), Fg: solid(t.Text), Line: solid(t.TextMuted), Muted: solid(t.TextMuted), Accent: solid(t.Accent),
		Surface: solid(t.Text.Alpha(0.04)), Surface2: solid(t.Text.Alpha(0.08)), Border: solid(t.Border),
	}.JSON()
}

// hexColor 是 c 的 #rrggbb（给 MathJax 的 currentColor）。
func hexColor(c wui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
