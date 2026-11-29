package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 签名帮助（app/lspsig.go）的样子。
//   - ged（默认的编辑器）：edSigCard 自己画整张卡片：等宽字的签名，正在填的参数加粗、换强调色（不加括号之类的记号），
//     有重载时右边写“第几个 / 共几个”；下面是参数的文档、签名的文档（淡色）。最宽 edSigW、长了换行；放在光标那行上面，
//     不盖住那一行，补全列表开着、在上面时放在列表上面；上面放不下放下面（列表在下面时放列表下面）。
//   - mygo 的编辑器：它的悬停提示画上面一行签名（提示的 Code，样子归 mygo 管），下半截是 signatureBody。
func init() {
	app.SignatureView = func(a *app.App, d *docs.Doc) func(c *wui.Context) {
		return func(c *wui.Context) { signatureBody(a, c, d) }
	}
}

// edSigW 是签名卡片最宽多宽（再长换行）；edSigDocLines 是签名的文档最多几行。
const (
	edSigW        = 560
	edSigDocLines = 8
)

// edSigLastH 是上次量到的签名卡片高度：卡片上一帧没画（刚开、或被补全列表挤掉）时拿它估放不放得下，
// 免得按太小的估计画出来、下一帧又放不下收掉，来回闪。只在主线程用。
var edSigLastH float32

// sigCount 是“第几个 / 共几个”（只有一个签名时为空）。
func sigCount(in app.SignatureInfo) string {
	if in.Count <= 1 {
		return ""
	}
	return i18n.Tf("第 %d 个，共 %d 个", in.Active+1, in.Count)
}

// sigParamColor 是正在填的参数的颜色：强调色；强调色是灰的（石墨）时用代码配色里函数的颜色，免得和正文分不开。
func sigParamColor(t *wui.Theme) wui.Color {
	if c := accentTint(t); !neutral(c) {
		return c
	}
	return tokenColor(fullCodeTheme(t), text.TokenFunction)
}

// signatureBody 画 mygo 编辑器上签名帮助的下半截（每帧按最新的结果画）：正在填的参数（加粗、强调色）和第几个签名，
// 参数的文档，签名的文档。
func signatureBody(a *app.App, c *wui.Context, d *docs.Doc) {
	in, ok := a.SignatureInfo(d)
	if !ok {
		return
	}
	t := c.Theme()
	n := sigCount(in)
	if in.Param != "" {
		wui.Row(c).Gap(t.Space(1)).AlignItems(wui.Center).Children(func() {
			wui.Text(c, in.Param).Font(a.EditorFont().Family).FontSize(a.EditorFont().Size).FontWeight(700).
				TextColor(sigParamColor(t)).Shrink(1)
			if n != "" {
				wui.Text(c, n).FontSize(t.FontSize - 1).TextColor(t.TextMuted).SingleLine().Shrink(0)
			}
		})
	} else if n != "" {
		wui.Text(c, n).FontSize(t.FontSize - 1).TextColor(t.TextMuted).SingleLine()
	}
	sigDocs(c, in)
}

// sigDocs 是签名卡片下面的文档：参数的、签名的，都是淡色的小一号字。
func sigDocs(c *wui.Context, in app.SignatureInfo) {
	t := c.Theme()
	if in.ParamDoc != "" {
		wui.Text(c, in.ParamDoc).FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(1).MinWidth(0)
	}
	if in.Doc != "" {
		wui.Text(c, in.Doc).FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(1).MinWidth(0).
			MaxLines(edSigDocLines).Ellipsis("…")
	}
}

// sigSpans 把签名拆成三段：参数前、正在填的参数、参数后（没有正在填的参数时整段一样）。
func sigSpans(a *app.App, t *wui.Theme, in app.SignatureInfo) []wui.Span {
	font := a.EditorFont()
	plain := func(s string) wui.Span { return wui.Span{Text: s, Font: font.Family, Size: font.Size, Color: t.Text} }
	if in.ParamStart < 0 || in.ParamEnd > len(in.Label) || in.ParamStart >= in.ParamEnd {
		return []wui.Span{plain(in.Label)}
	}
	hl := wui.Span{Text: in.Label[in.ParamStart:in.ParamEnd], Font: font.Family, Size: font.Size, Weight: 700, Color: sigParamColor(t)}
	var out []wui.Span
	if in.ParamStart > 0 {
		out = append(out, plain(in.Label[:in.ParamStart]))
	}
	out = append(out, hl)
	if in.ParamEnd < len(in.Label) {
		out = append(out, plain(in.Label[in.ParamEnd:]))
	}
	return out
}

// edSigCard 画 ged 上的签名帮助。open 是 "(" 那个字的框（卡片的左边对着它），area 是编辑器那一行的大小，
// avoid 是补全列表（和它的文档）盖住的那块（没开为空），都相对编辑器那一行。
func edSigCard(a *app.App, c *wui.Context, d *docs.Doc, in app.SignatureInfo, open wui.Rect, area wui.Rect, avoid wui.Rect) {
	t := c.Theme()
	cp := d.Buf.Pos(d.St.Cursor())
	line, ok := d.Ed.CharBox(cp.Line, cp.Col)
	if !ok {
		line = open
	}
	top, bottom := line.Y, line.Y+line.H // 不能盖住的：光标那行，和补全列表
	if avoid.H > 0 {
		if avoid.Y < line.Y { // 列表在上面：卡片放到列表上面
			top = min(top, avoid.Y)
		} else {
			bottom = max(bottom, avoid.Y+avoid.H)
		}
	}
	maxW := float32(edSigW)
	if area.W > 0 {
		maxW = max(0, min(maxW, area.W-8))
	}
	card := frostFill(c, wui.Column(c.Key("edsig")).Absolute().MaxWidth(maxW).Padding(6, 8).Gap(4).Radius(ctlRadius), widgetBg(t)).
		Border(1, t.Border).Shadow(shadowFloat()).Label(i18n.T("签名帮助"))
	prev := card.Bounds() // 上一帧的大小：决定放哪边、往左挪多少
	h := prev.H
	if h > 0 {
		edSigLastH = h
	} else if h = edSigLastH; h <= 0 {
		h = 3 * line.H
	}
	fitAbove, fitBelow := top-h-2 >= 0, bottom+2+h <= area.H
	// 编辑器太矮，上下都放不下又不能盖住补全列表：先藏起来，列表关了再出来
	card.Hidden(area.H > 0 && !fitAbove && !fitBelow && avoid.H > 0)
	left := max(0, open.X-8)
	if area.W > 0 && prev.W > 0 {
		left = max(0, min(left, area.W-prev.W-4))
	}
	card.Left(left)
	if fitAbove || area.H <= 0 || !fitBelow && top > area.H-bottom {
		card.Bottom(area.H - top + 2)
	} else {
		card.Top(bottom + 2)
	}
	n := sigCount(in)
	card.Children(func() {
		wui.Row(c).Gap(8).AlignItems(wui.Start).Children(func() {
			wui.RichText(c, sigSpans(a, t, in)...).Shrink(1).MinWidth(0)
			if n != "" {
				wui.Text(c, n).FontSize(t.FontSize - 1).TextColor(t.TextMuted).SingleLine().Shrink(0)
			}
		})
		sigDocs(c, in)
	})
}
