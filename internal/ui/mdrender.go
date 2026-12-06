package ui

import (
	"time"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
)

// 这个文件是 Markdown 预览里的 Mermaid 图和公式：给 markdown.Options 挂上 Code["mermaid"]、Math、InlineMath，
// 从窗口的渲染器（app.Renderer，internal/render）取图画：图是位图，颜色跟着主题（mdPalette）；公式多半是矢量，
// 用画的时候的字色，换主题不用重画。没好的先显示代码块 / TeX，坏了的代码块上面一行红字。

const mdRenderTouchEvery = 500 * time.Millisecond // 稳态块级 Mermaid/Math 缓存每 500ms 轻触一次以维持 render 的 inUse 窗口

type mdRenderBlockKey struct{}

type mdRenderBlockCache struct {
	r     *render.Renderer
	q     render.Request
	res   render.Result
	ok    bool
	exact bool
	at    time.Time
}

// mdRender 给 o 挂上（或摘掉）钩子，返回行内公式的代数（预览拿它当 key：有了新的行内结果，段落重排）。
// 渲染器没有（设置里关了、测试里没给）时摘掉，$…$ 也不认（照旧是字）。
// 钩子与 Code map 绑定在稳态 mdEnv 上只建一次，每帧仅原地刷新主题/缩放快照，零 map 与闭包分配。
func mdRender(e *mdEnv, c *wui.Context, o *gmd.Options) uint64 {
	r := e.md.Renderer()
	if r == nil {
		e.rend = nil
		o.Code, o.Math, o.InlineMath, o.Extensions = nil, nil, nil, 0
		return 0
	}
	win := winOf(e.win)
	t := c.Theme()
	// 一个 DIP 几个像素：显示器的（画的时候记下的 Painter.Scale，还没画过当 Retina）乘界面缩放（Painter.Scale 不含它）
	zoom := e.prefs.ZoomFactor()
	size := t.FontSize
	if size == 0 {
		size = 14
	}
	e.rend = r
	e.rendWin = win
	e.rendDark = t.Dark
	e.rendColor = hexColorFor(win, t.Text)
	e.rendPal = mdPaletteFor(win, t)
	e.rendZoom = zoom
	e.rendScale = r.Scale(2) * zoom
	e.rendSize = size
	if e.renderCode == nil {
		e.renderCode = map[string]func(*wui.Context, *gmd.CodeBlockView){
			"mermaid": func(c *wui.Context, b *gmd.CodeBlockView) {
				q := render.Request{Kind: render.Mermaid, Src: b.Code(), Dark: e.rendDark, Scale: e.rendScale, Palette: e.rendPal}
				renderedBlock(e.rendWin, c, e.rend, q, e.rendZoom, i18n.T("Mermaid 图"), func() { gmd.DefaultCodeBlock(c, b) })
			},
		}
		e.renderMath = func(c *wui.Context, tex string) {
			sz := e.rendSize
			q := render.Request{Kind: render.Math, Src: tex, Dark: e.rendDark, Scale: e.rendScale, Size: sz, Color: e.rendColor}
			renderedBlock(e.rendWin, c, e.rend, q, e.rendZoom, tex, func() {
				th := c.Theme()
				wui.ScrollHorizontal(c).AlignSelf(wui.Stretch).Children(func() {
					wui.Text(c, tex).Font("monospace").FontSize(sz*0.875).TextColor(th.TextMuted).NoWrap().Margin(0, wui.Auto)
				})
			})
		}
		e.renderInl = func(tex string, size float32) (gmd.InlineObject, bool) {
			win, r, zoom := e.rendWin, e.rend, e.rendZoom
			q := render.Request{Kind: render.Inline, Src: tex, Dark: e.rendDark, Scale: e.rendScale, Size: size, Color: e.rendColor}
			res, ok := r.Get(q)
			if !ok || res.Image() == nil {
				return gmd.InlineObject{}, false // 先按 TeX 显示；好了 Gen 变，段落重排
			}
			return gmd.InlineObject{Width: res.W, Height: res.H - res.Depth, Depth: res.Depth, Draw: func(p *wui.Painter, rc wui.Rect) {
				drawRendered(win, p, r, q, res, rc, zoom)
			}}, true
		}
	}
	o.Extensions = parser.Default | parser.ExtDollarMath
	o.Code = e.renderCode
	o.Math = e.renderMath
	o.InlineMath = e.renderInl
	return r.Gen()
}

// renderedBlock 是块级的一张：好了居中画图（超宽时按比例缩到预览宽）；在渲染时先显示 fallback（代码块 / TeX）和一行淡字；
// 坏了显示 fallback，上面一行红字（错误信息）。结果缓存在 wui.Local 上，稳态 500ms 内跳过 r.Get / sha256。
func renderedBlock(win *winState, c *wui.Context, r *render.Renderer, q render.Request, zoom float32, label string, fallback func()) {
	wrap := wui.Column(c).AlignSelf(wui.Stretch)
	st := *wui.Local(wrap, mdRenderBlockKey{}, func() *mdRenderBlockCache { return &mdRenderBlockCache{} })
	now := c.Now()
	var res render.Result
	var ok bool
	if st.exact && st.r == r && st.q == q && !now.Before(st.at) && now.Sub(st.at) < mdRenderTouchEvery {
		res, ok = st.res, st.ok
	} else {
		res, ok = r.Get(q)
		// 队列空闲且连续两帧拿到同一结果（确认不是换主题 / 缩放时的 near 旧图）后进入稳态缓存，每 500ms 轻触一次维持 inUse。
		same := ok && st.ok && st.r == r && st.q == q && st.res.Err == res.Err && st.res.Image() == res.Image()
		st.r, st.q, st.res, st.ok = r, q, res, ok
		if same && !r.Busy() {
			st.exact, st.at = true, now
		} else {
			st.exact = false
		}
	}
	t := c.Theme()
	wrap.Children(func() {
		switch {
		case ok && res.Image() != nil && res.W > 0 && res.H > 0:
			wui.Box(c).AlignSelf(wui.Center).FillWidth().MaxWidth(res.W).AspectRatio(res.W / res.H).Shrink(0).
				Role(wui.RoleImage).Label(label).Draw(func(p *wui.Painter, rc wui.Rect) { drawRendered(win, p, r, q, res, rc, zoom) })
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
	})
}

// drawRendered 画一张：位图在像素密度或深浅变了时才再查渲染器（换了主题、挪到别的显示器时换成对的那张）；
// 矢量公式或像素密度、深浅未变时直接画手里的，跳过每帧 r.Get / sha256。
func drawRendered(win *winState, p *wui.Painter, r *render.Renderer, q render.Request, res render.Result, rc wui.Rect, zoom float32) {
	r.SeenScale(p.Scale())
	if res.Vector == nil {
		th := p.Theme()
		scale := p.Scale() * zoom
		if scale != q.Scale || th.Dark != q.Dark {
			q.Scale, q.Dark = scale, th.Dark
			if q.Kind == render.Mermaid {
				q.Palette = mdPaletteFor(win, th)
			} else {
				q.Color = hexColorFor(win, th.Text)
			}
			if cur, ok := r.Get(q); ok && cur.Image() != nil {
				res = cur
			}
		}
	}
	if img := res.Image(); img != nil {
		p.Image(img, rc, wui.FillBox)
	}
}

// mdPaletteFor 按窗口缓存 mdPalette(t)，避免同一主题下每帧重新格式化 JSON。
func mdPaletteFor(win *winState, t *wui.Theme) string {
	k := mdPalKey{t.Dark, t.Text, t.TextMuted, t.Accent, t.Border}
	if win != nil && win.mdPal != "" && win.mdPalKey == k {
		return win.mdPal
	}
	pal := mdPalette(t)
	if win != nil {
		win.mdPalKey, win.mdPal = k, pal
	}
	return pal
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

// hexColorFor 按窗口缓存 #rrggbb 字符串，避免每帧重复格式化。
func hexColorFor(win *winState, c wui.Color) string {
	if win != nil && win.mdHexStr != "" && win.mdHexCol == c {
		return win.mdHexStr
	}
	s := hexColor(c)
	if win != nil {
		win.mdHexCol, win.mdHexStr = c, s
	}
	return s
}

// hexColor 是 c 的 #rrggbb（给 MathJax 的 currentColor）。
func hexColor(c wui.Color) string {
	const digits = "0123456789abcdef"
	buf := [7]byte{'#', digits[c.R>>4], digits[c.R&15], digits[c.G>>4], digits[c.G&15], digits[c.B>>4], digits[c.B&15]}
	return string(buf[:])
}
