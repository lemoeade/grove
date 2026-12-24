package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件画编辑器的悬停提示：找声明、取注释在 app/langclient/hover.go（不碰界面），这里画提示里的声明、注释和“在哪里”那一行。

// 卡片最高半个编辑器（edpopup.go 的 hoverRect）：放不下时说明先让，在自己那块里滚；声明、位置那一行一直看得见。

// tipCodeLines 是声明下面还有说明时最多露几行，再多的在自己那块里滚（gopls 给类型的声明带着所有字段和方法）。
const tipCodeLines = 10

// tipGives 是放不下时说明让地方的份量：声明的份量是 1，说明让光了才轮到它。
const tipGives = 1000

// tipScroll 是卡片里自己滚的一块，gives 是放不下时让地方的份量。
func tipScroll(gives float32, fn func()) wui.Element {
	return wui.ScrollView().Style(s.Shrink(gives), s.MinHeight(0)).Children(fn)
}

// tipCode 画悬停提示里的声明，等宽字；没有就不画。
func tipCode(font wui.Font, tip *docs.Tip) {
	if tip.Code == "" {
		return
	}
	el := tipScroll(1, func() {
		wui.Text(tip.Code).Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.Text))
	})
	if b, ok := tip.Body.(langclient.HoverTip); ok && b.Hover != nil && b.Hover.Doc != "" {
		el.Style(s.MaxHeight(tipCodeLines * font.Size * 1.5))
	}
}

// tipBody 画悬停提示里声明下面的：body 是提示的 Body（langclient.HoverTip；别的、nil 什么都不画：签名帮助的卡片是 edSigCard 画的）。
func tipBody(lsp langclient.Mod, d *docs.Doc, body any) {
	b, _ := body.(langclient.HoverTip)
	if len(b.Diags) > 0 {
		diagnosticRows(lsp, d, b.Diags)
	}
	if b.Hover != nil {
		hoverBody(lsp, d, b.Hover)
	}
}

// hoverBody 是悬停提示里声明下面的：注释，再一行位置（点了打开）和"还有几处"（点了列出来挑）。
func hoverBody(lsp langclient.Mod, d *docs.Doc, h *langclient.Hover) {
	t := theme()
	if h.Doc != "" {
		tipScroll(tipGives, func() { wui.Text(h.Doc).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted)) })
	}
	if h.Loc == "" && h.More == 0 { // 语言服务器给的：没有位置那一行
		return
	}
	wui.Row().Style(s.Gap(t.Space(1)), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		linkButton(h.Loc, i18n.T("打开定义")).OnClick(func() { lsp.OpenHoverSite(h) })
		if h.More > 0 {
			linkButton(i18n.Tn("还有 %d 处", h.More), i18n.T("列出同名的定义")).OnClick(func() { lsp.GoToDefinition(d, h.Start) })
		}
	})
}
