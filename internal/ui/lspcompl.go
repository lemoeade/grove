package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是 ged 补全列表里语言服务器那部分的样子（第 2 期）：
//   - 列表里有服务器给的项时（edComplInfos 的 rich），每项前面是按服务器的种类上色的记号（ƒ 函数、m 方法、f 字段、
//     v 变量、T 类型、I 接口、pk 包……），片段和按名字的词照旧是淡色的 {} / ab，一眼分得出哪些是服务器的；
//     detail（类型、签名）靠右、放不下截断。
//   - 选中的是服务器的项时，列表旁边一块文档：等宽的 detail，下面是文档（纯文字，同悬停提示）。右边放不下放左边，
//     两边都放不下贴在列表外侧（下面 / 上面），那也放不下不画；它的位置只看列表，文档到了不挪、不改列表。
// 列表里一项服务器的都没有（语言服务器关着、没就绪、没回来）时什么都不变，和以前一样。

// edComplW 是补全列表的宽；edComplDocW 是旁边文档那块的宽，edComplGap 是两块之间的空。
const (
	edComplW    = 380
	edComplDocW = 320
	edComplGap  = 4
)

// edComplDocMinH 是文档贴在列表上下时至少要多高（不够不画）。
const edComplDocMinH = 60

// edComplLabelMax 是 rich 列表里名字最宽多少（再长截断，给靠右的 detail 留地方）。
const edComplLabelMax = 220

// edComplInfosRange 只查当前可见区 [from, to) 和选中项 sel 的服务器补全信息（避免每帧全量扫描上千条补全项）。
func edComplInfosRange(completionInfo func(d *docs.Doc, it text.Completion) (app.CompletionInfo, bool), lspCompletions func(d *docs.Doc) (items []text.Completion, incomplete bool), d *docs.Doc, list []text.Completion, from, to, sel int) (infos map[int]app.CompletionInfo, rich bool) {
	if items, _ := lspCompletions(d); items == nil {
		return nil, false
	}
	check := func(i int) {
		if i < 0 || i >= len(list) {
			return
		}
		if in, ok := completionInfo(d, list[i]); ok {
			if infos == nil {
				infos = map[int]app.CompletionInfo{}
			}
			infos[i] = in
		}
	}
	for i := from; i < to; i++ {
		check(i)
	}
	if sel < from || sel >= to {
		check(sel)
	}
	return infos, infos != nil
}

// lspComplMark 是服务器给的补全项前面的记号和上色用的语法种类（JetBrains 那样的字母，函数是大纲里的 ƒ）。
func lspComplMark(k lsp.CompletionItemKind) (string, text.TokenKind) {
	switch k {
	case lsp.CompletionFunction, lsp.CompletionConstructor:
		return "ƒ", text.TokenFunction
	case lsp.CompletionMethod:
		return "m", text.TokenFunction
	case lsp.CompletionField, lsp.CompletionProperty:
		return "f", text.TokenProperty
	case lsp.CompletionVariable, lsp.CompletionReference:
		return "v", text.TokenVariable
	case lsp.CompletionClass:
		return "C", text.TokenType
	case lsp.CompletionStruct, lsp.CompletionTypeParameter:
		return "T", text.TokenType
	case lsp.CompletionInterface:
		return "I", text.TokenType
	case lsp.CompletionEnum:
		return "E", text.TokenType
	case lsp.CompletionModule, lsp.CompletionFile, lsp.CompletionFolder:
		return "pk", text.TokenType
	case lsp.CompletionConstant, lsp.CompletionEnumMember, lsp.CompletionValue, lsp.CompletionUnit, lsp.CompletionColor:
		return "π", text.TokenConstant
	case lsp.CompletionKeyword, lsp.CompletionOperator:
		return "k", text.TokenKeyword
	case lsp.CompletionSnippet:
		return "{}", text.TokenKeyword
	case lsp.CompletionEvent:
		return "e", text.TokenFunction
	}
	return "ab", text.TokenText
}

// edComplRichRow 画 rich 列表的一行：记号、名字（弃用的划掉）、紧跟的 labelDetails、靠右的 detail。
func edComplRichRow(font wui.Font, r complRow) {
	t, in := theme(), r.info
	mark, col, weight, detail := completionMark(r.kind), s.Palette.TextMuted, 400, r.detail
	if r.srv {
		ct := fullCodeTheme(t)
		m, tok := lspComplMark(in.Kind)
		mark, col, weight = m, ct.TokenColor(tok), 600
		if in.Detail != "" {
			detail = in.Detail // resolve 回来的可能更全
		} else if detail == "" {
			detail = in.LabelDescription
		}
	}
	name := s.Of(s.TextColor(s.Palette.Text))
	if in.Deprecated {
		name = s.Of(s.TextColor(s.Palette.TextMuted), s.Strikethrough(true))
	}
	wui.Text(mark).Style(s.Font(font.Family), s.FontSize(t.FontSize-2), s.FontWeight(weight), s.TextColor(col), s.SingleLine(true), s.Width(16), s.NoShrink(true))
	wui.Text(r.label).Style(s.Font(font.Family), s.FontSize(font.Size), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(edComplLabelMax), name)
	if in.LabelDetail != "" {
		wui.Text(in.LabelDetail).Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
	}
	wui.Spacer().Style(s.Grow(1))
	if detail != "" {
		wui.Text(detail).Style(s.FontSize(t.FontSize-1), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
	}
}

// buildDoc 画选中的服务器项旁边的文档：等宽的 detail，下面是文档。没有要写的不画。
func (p *edPopups) buildDoc(in app.CompletionInfo) {
	if in.Detail == "" && in.Doc == "" && !in.Deprecated {
		return
	}
	t, font := theme(), p.w.md.EditorFont()
	panel := frostFill(wui.Column().Style(s.Padding(6, 8), s.Gap(6), s.Radius(ctlRadius), s.Overflow(s.Clip)), widgetBg(t)).
		Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border), shadowFloat()).Label(i18n.Tf("%s 的文档", in.Server))
	p.doc.show(panel)
	panel.Children(func() {
		if in.Detail != "" {
			wui.Text(in.Detail).Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.Text), s.NoShrink(true), s.MinWidth(0))
		}
		if in.Deprecated {
			wui.Text(i18n.T("已弃用")).Style(s.FontSize(t.FontSize-1), s.TextColor(s.Palette.Warning), s.SingleLine(true), s.NoShrink(true))
		}
		if in.Doc != "" {
			wui.Text(in.Doc).Style(s.FontSize(t.FontSize-1), s.TextColor(s.Palette.TextMuted), s.NoShrink(true), s.MinWidth(0))
		}
	})
}

// complDocRect 是文档那块 panel 放在哪，list 是补全列表，area 是编辑器的大小。先放列表右边，放不下放左边；两边都放不下时
// 贴着列表放在它外侧（列表在下面放列表下面，在上面放列表上面），和列表一样宽；那边也不够 edComplDocMinH 高就不放。
func complDocRect(panel wui.Element, list complBox, area wui.Rect) wui.Rect {
	if area.W <= 0 {
		return wui.Rect{}
	}
	r := wui.Rect{X: list.X + list.W + edComplGap, Y: list.Y, W: edComplDocW}
	stacked := false
	switch {
	case r.X+r.W <= area.W:
	case list.X-edComplGap-r.W >= 0:
		r.X = list.X - edComplGap - r.W
	default:
		r.X, r.W, stacked = list.X, list.W, true
	}
	maxH := edCompletionRows*list.rowH + 6
	switch {
	case stacked && list.above:
		maxH = min(maxH, list.Y-edComplGap-2)
	case stacked:
		maxH = min(maxH, area.H-(list.Y+list.H+edComplGap)-2)
	case list.above:
		maxH = max(min(maxH, list.Y+list.H-2), list.H)
	default:
		maxH = max(min(maxH, area.H-list.Y-2), list.H)
	}
	if stacked && maxH < edComplDocMinH {
		return wui.Rect{}
	}
	_, h := panel.MeasureWithin(r.W, unbounded)
	r.H = min(h, maxH)
	switch {
	case stacked && list.above:
		r.Y = list.Y - edComplGap - r.H
	case stacked:
		r.Y = list.Y + list.H + edComplGap
	case list.above:
		r.Y = list.Y + list.H - r.H
	}
	return r
}
