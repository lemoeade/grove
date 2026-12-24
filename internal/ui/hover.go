package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件画编辑器的悬停提示：找声明、取注释在 app/langclient/hover.go（不碰界面）。从上到下是这里的问题（和“快速修复…”）、
// 声明、说明、定义在哪；没有的那段不画，段和段之间一条线。
//
// 卡片最高半个编辑器（edpopup.go 的 hoverRect）：放不下时说明先让，在自己那块里滚；声明、位置那一行一直看得见。

// tipCodeLines 是声明下面还有说明时最多露几行，再多的在自己那块里滚（gopls 给类型的声明带着所有字段和方法）；
// tipDiagLines 是问题最多露几行。
const (
	tipCodeLines = 10
	tipDiagLines = 10
)

// tipGives 是放不下时说明让地方的份量：声明的份量是 1，说明让光了才轮到它。
const tipGives = 1000

// hoverTip 画悬停提示。
func (p *edPopups) hoverTip(font wui.Font, b langclient.HoverTip) {
	rows, h := 0, b.Hover
	// part 是一段：不是第一段的，前面一条线
	part := func(fn func()) {
		if rows++; rows > 1 {
			wui.Divider().Style(style.NoShrink(true))
		}
		fn()
	}
	if len(b.Diags) > 0 {
		part(func() { diagnosticRows(p.w.lsp, p.w.d, b.Diags) })
	}
	if h == nil {
		return
	}
	if h.Code != "" {
		part(func() {
			el := tipScroll(1, func() { declText(font, p.codeLang(h.Lang), h.Code, 0, 0) })
			if h.Doc.Text != "" {
				el.Style(style.MaxHeight(tipCodeLines*font.Size*1.5 + 2*cardPadY))
			}
		})
	}
	if h.Doc.Text != "" {
		part(func() { tipScroll(tipGives, func() { p.docText(h.Doc) }) })
	}
	if h.Loc != "" {
		part(func() { hoverPlace(p.w.lsp, p.w.d, h) })
	}
}

// hoverPlace 是定义在哪那一行：位置（点了打开）和“还有几处”（点了列出来挑）。
func hoverPlace(lsp langclient.Mod, d *docs.Doc, h *langclient.Hover) {
	wui.Row().Style(style.Padding(4, cardPadX), style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		linkButton(h.Loc, i18n.T("打开定义")).Style(startText()).OnClick(func() { lsp.OpenHoverSite(h) })
		if h.More > 0 {
			linkButton(i18n.Tn("还有 %d 处", h.More), i18n.T("列出所有的定义")).OnClick(func() { lsp.GoToDefinition(d, h.Start) })
		}
	})
}

// diagnosticRows 是悬停提示里诊断的那几行：按严重程度上色的一个点，消息，后面淡字写来源。语言服务器能给代码操作时下面有
// “快速修复…”和它的键：问的是这几个诊断都盖住的那一段，光标不用先挪过来。
func diagnosticRows(lsp langclient.Mod, d *docs.Doc, ds []text.Diagnostic) {
	ct := fullCodeTheme(theme())
	tipScroll(1, func() {
		for _, g := range ds {
			wui.Row().Style(style.Gap(6), style.Align(style.Start), style.NoShrink(true)).Children(func() {
				wui.Text("●").Style(style.FontSize(capFont), style.TextColor(severityColor(ct, g.Severity)), style.NoShrink(true), style.Padding(2, 0, 0, 0))
				cardText(g.Message).Style(style.Shrink(1))
				if g.Source != "" {
					cardNote(g.Source).Style(style.NoShrink(true))
				}
			})
		}
	}).Style(style.MaxHeight(tipDiagLines*noteFont*cardLine + 2*cardPadY))
	if lsp.CodeActionWhy(d) != "" {
		return
	}
	from, to := ds[0].Start, ds[0].End
	for _, g := range ds[1:] {
		from, to = max(from, g.Start), min(to, g.End)
	}
	wui.Row().Style(style.Padding(0, cardPadX, 4, cardPadX), style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		linkButton(i18n.T("快速修复…"), app.Tip(i18n.T("列出这里的代码操作"), "editor.codeAction")).Style(startText()).OnClick(func() {
			langclient.PopupsOf(d).CloseTip()
			lsp.CodeActionAt(d, from, max(from, to))
		})
		if key := app.KeyText("editor.codeAction"); key != "" {
			cardNote(key)
		}
	})
}
