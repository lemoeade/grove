package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件画编辑器的悬停提示：找声明、取注释在 app/hover.go（不碰界面），这里画提示里的声明、注释和“在哪里”那一行。

// tipBody 画悬停提示里声明下面的：body 是提示的 Body（app.HoverTip；别的、nil 什么都不画：签名帮助的卡片是 edSigCard 画的）。
func tipBody(goToDefinition func(d *docs.Doc, off int), openHoverSite func(h *app.Hover), c *wui.Context, d *docs.Doc, body any) {
	switch b := body.(type) {
	case app.HoverTip:
		if len(b.Diags) > 0 {
			diagnosticRows(c, b.Diags)
		}
		if b.Hover != nil {
			hoverBody(goToDefinition, openHoverSite, c, d, b.Hover)
		}
	}
}

// hoverBody 是悬停提示里声明下面的：注释，再一行位置（点了打开）和"还有几处"（点了列出来挑）。
func hoverBody(goToDefinition func(d *docs.Doc, off int), openHoverSite func(h *app.Hover), c *wui.Context, d *docs.Doc, h *app.Hover) {
	t := c.Theme()
	if h.Doc != "" {
		wui.Text(c, h.Doc).FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(1)
	}
	if h.Loc == "" && h.More == 0 { // 语言服务器给的：没有位置那一行
		return
	}
	wui.Row(c).Gap(t.Space(1)).AlignItems(wui.Center).Children(func() {
		if linkButton(c, h.Loc, i18n.T("打开定义")).Clicked() {
			openHoverSite(h)
		}
		if h.More > 0 && linkButton(c, i18n.Tn("还有 %d 处", h.More), i18n.T("列出同名的定义")).Clicked() {
			goToDefinition(d, h.Start)
		}
	})
}
