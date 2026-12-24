package ui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/i18n"
)

// 签名帮助（app/langclient/lspsig.go）的样子：签名和编辑器里的代码一样的字体、颜色，正在填的参数加粗、画线；有重载时右边写
// “↑ ↓  第几个/共几个”，↑ ↓ 换着看（intercept）。下面是参数的说明、签名的说明，照悬停提示那样排，长了自己滚。最宽 edSigW、长了换行；
// 放在光标那行上面，不盖住那一行，补全列表开着、在上面时放在列表上面；上面放不下放下面（列表在下面时放列表下面）；
// 最高到放的那边编辑器的边。

// edSigW 是签名卡片最宽多宽（再长换行）；edSigDocLines 是说明最多露几行，再多的滚着看。
const (
	edSigW        = 560
	edSigDocLines = 8
)

// sigCount 是“第几个/共几个”和换它的键（只有一个签名时为空）。
func sigCount(in langclient.SignatureInfo) string {
	if in.Count <= 1 {
		return ""
	}
	return fmt.Sprintf("↑ ↓  %d/%d", in.Active+1, in.Count)
}

// sigCard 往 card 里画签名帮助。
func (p *edPopups) sigCard(card wui.Element, font wui.Font, in langclient.SignatureInfo) {
	docs := in.ParamDoc.Text != "" || in.Doc.Text != ""
	card.Label(i18n.T("签名帮助")).Children(func() {
		head := wui.Row().Style(cardPad(), style.Gap(12), style.Align(style.Start), style.NoShrink(true)).Children(func() { // 放不下时不压它，下面的说明先让
			declText(font, p.codeLang(""), in.Label, in.ParamStart, in.ParamEnd).Style(style.Shrink(1))
			if n := sigCount(in); n != "" {
				cardNote(n).Style(style.SingleLine(true), style.NoShrink(true)).Label(i18n.Tf("第 %d 个，共 %d 个", in.Active+1, in.Count))
			}
		})
		if !docs {
			return
		}
		head.Style(style.PaddingBottom(0))
		tipScroll(1, func() {
			p.docText(in.ParamDoc)
			p.docText(in.Doc)
		}).Style(style.MaxHeight(edSigDocLines*noteFont*cardLine + 2*cardPadY))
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
	room := area.H - bottom - 2 // 放的那边有多高：卡片最高这么高（说明滚着看，签名在最上面总看得见），不出编辑器
	if above {
		room = top - 2
	}
	// 编辑器太矮，上下都放不下又不能盖住补全列表，或放的那边连一行签名都放不下：先藏起来，列表关了、编辑器高了再出来
	if !fitAbove && !fitBelow && avoid.H > 0 || room < line.H+14 {
		return wui.Rect{}
	}
	r := wui.Rect{X: max(0, min(open.X-cardEdge, area.W-w-4)), Y: bottom + 2, W: w, H: min(h, room)}
	if above {
		r.Y = top - 2 - r.H
	}
	return r
}
