package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 签名帮助（app/langclient/lspsig.go）的样子：edSigCard 自己画整张卡片，等宽字的签名，正在填的参数加粗、换强调色（不加括号之类的记号），
// 有重载时右边写“第几个 / 共几个”；下面是参数的文档、签名的文档（淡色）。最宽 edSigW、长了换行；放在光标那行上面，
// 不盖住那一行，补全列表开着、在上面时放在列表上面；上面放不下放下面（列表在下面时放列表下面）；最高到放的那边
// 编辑器的边，多的裁掉。

// edSigW 是签名卡片最宽多宽（再长换行）；edSigDocLines 是参数的、签名的文档各最多几行。
const (
	edSigW        = 560
	edSigDocLines = 8
)

// sigCount 是“第几个 / 共几个”（只有一个签名时为空）。
func sigCount(in langclient.SignatureInfo) string {
	if in.Count <= 1 {
		return ""
	}
	return i18n.Tf("第 %d 个，共 %d 个", in.Active+1, in.Count)
}

// sigParamColor 是正在填的参数的颜色：强调色；强调色是灰的（石墨）时用代码配色里函数的颜色，免得和正文分不开。
func sigParamColor(t *wui.Theme) style.Color {
	if c := accentTint(t); !neutral(c) {
		return c
	}
	return fullCodeTheme(t).TokenColor(text.TokenFunction)
}

// sigDocs 是签名卡片下面的文档：参数的、签名的，都是淡色的小一号字。
func sigDocs(in langclient.SignatureInfo) {
	for _, doc := range [...]string{in.ParamDoc, in.Doc} {
		if doc != "" {
			wui.Text(doc).Style(style.FontSize(theme().FontSize-1), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.MinWidth(0), style.MaxLines(edSigDocLines), style.Ellipsis("…"))
		}
	}
}

// sigSpans 把签名拆成三段：参数前、正在填的参数、参数后（没有正在填的参数时整段一样）。
func sigSpans(font wui.Font, t *wui.Theme, in langclient.SignatureInfo) []wui.Span {
	plain := func(s string) wui.Span {
		return wui.Span{Text: s, Style: style.Of(style.Font(font.Family), style.FontSize(font.Size), style.TextColor(t.Text))}
	}
	if in.ParamStart < 0 || in.ParamEnd > len(in.Label) || in.ParamStart >= in.ParamEnd {
		return []wui.Span{plain(in.Label)}
	}
	hl := wui.Span{Text: in.Label[in.ParamStart:in.ParamEnd], Style: style.Of(style.Font(font.Family), style.FontSize(font.Size), style.FontWeight(700), style.TextColor(sigParamColor(t)))}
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

// edSigCard 往 card 里画签名帮助。
func edSigCard(card wui.Element, font wui.Font, in langclient.SignatureInfo) {
	t := theme()
	card.Label(i18n.T("签名帮助")).Children(func() {
		wui.Row().Style(style.Gap(8), style.Align(style.Start), style.NoShrink(true)).Children(func() { // 卡片到了最高时不压它，裁下面的文档
			wui.Spans(sigSpans(font, t, in)).Style(style.Shrink(1), style.MinWidth(0))
			if n := sigCount(in); n != "" {
				wui.Text(n).Style(style.FontSize(t.FontSize-1), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			}
		})
		sigDocs(in)
	})
}

// sigRect 是签名帮助放在哪。open 是 "(" 那个字的框（卡片的左边对着它），line 是光标那一行的，area 是编辑器的大小，
// avoid 是补全列表（和它的文档）盖住的那块（没开为空）。
func sigRect(card wui.Element, open, line, area, avoid wui.Rect) wui.Rect {
	top, bottom := line.Y, line.Y+line.H // 不能盖住的：光标那行，和补全列表
	if avoid.H > 0 {
		if avoid.Y < line.Y { // 列表在上面：卡片放到列表上面
			top = min(top, avoid.Y)
		} else {
			bottom = max(bottom, avoid.Y+avoid.H)
		}
	}
	w, h := card.MeasureWithin(max(0, min(edSigW, area.W-8)), unbounded)
	fitAbove, fitBelow := top-h-2 >= 0, bottom+2+h <= area.H
	above := fitAbove || !fitBelow && top > area.H-bottom
	room := area.H - bottom - 2 // 放的那边有多高：卡片最高这么高（多的文档裁掉，签名在最上面总看得见），不出编辑器
	if above {
		room = top - 2
	}
	// 编辑器太矮，上下都放不下又不能盖住补全列表，或放的那边连一行签名都放不下：先藏起来，列表关了、编辑器高了再出来
	if !fitAbove && !fitBelow && avoid.H > 0 || room < line.H+14 {
		return wui.Rect{}
	}
	r := wui.Rect{X: max(0, min(open.X-8, area.W-w-4)), Y: bottom + 2, W: w, H: min(h, room)}
	if above {
		r.Y = top - 2 - r.H
	}
	return r
}
