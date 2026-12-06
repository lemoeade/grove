package ui

import (
	wui "github.com/egoist/mygo/ui"
	"github.com/lemoeade/grove/internal/ged"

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

// tokenColor 是代码配色里 k 那种字的颜色（没设的是正文色）。
func tokenColor(ct *ged.Theme, k text.TokenKind) wui.Color {
	if c := ct.Tokens[k].Color; c.A > 0 {
		return c
	}
	return ct.Text
}

// edComplRichRow 画 rich 列表的一行：记号、名字（弃用的划掉）、紧跟的 labelDetails、靠右的 detail。
func edComplRichRow(editorFont func() wui.Font, c *wui.Context, it text.Completion, in app.CompletionInfo, srv bool, ct *ged.Theme) {
	t := c.Theme()
	font := editorFont()
	mark, col := completionMark(it.Kind), t.TextMuted
	weight := 0
	detail := it.Detail
	if srv {
		var tok text.TokenKind
		mark, tok = lspComplMark(in.Kind)
		if ct == nil {
			ct = fullCodeTheme(t)
		}
		col, weight = tokenColor(ct, tok), 600
		if in.Detail != "" {
			detail = in.Detail // resolve 回来的可能更全
		} else if detail == "" {
			detail = in.LabelDescription
		}
	}
	m := wui.Text(c, mark).Font(font.Family).FontSize(t.FontSize - 2).TextColor(col).SingleLine().Width(16).Shrink(0)
	if weight > 0 {
		m.FontWeight(weight)
	}
	lbl := wui.Text(c, it.Label).Font(font.Family).FontSize(font.Size).TextColor(t.Text).SingleLine().Ellipsis("…").
		Shrink(0).MaxWidth(edComplLabelMax)
	if srv && in.Deprecated {
		lbl.TextColor(t.TextMuted).Strikethrough()
	}
	if srv && in.LabelDetail != "" {
		wui.Text(c, in.LabelDetail).Font(font.Family).FontSize(font.Size).TextColor(t.TextMuted).SingleLine().Ellipsis("…").
			MinWidth(0).Shrink(1)
	}
	wui.Spacer(c).Grow(1)
	if detail != "" {
		wui.Text(c, detail).FontSize(t.FontSize - 1).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	}
}

// edComplDoc 画选中的服务器项旁边的文档。list 是列表那块（相对编辑器那一行），above 是列表在光标那行上面，
// area 是编辑器那一行的大小。先放列表右边，放不下放左边；两边都放不下时贴着列表放在它外侧（列表在下面放列表下面，
// 在上面放列表上面），和列表一样宽；那边也不够 edComplDocMinH 高就不画。返回画了的那块（上一帧的高；没画为空）。
func edComplDoc(editorFont func() wui.Font, c *wui.Context, in app.CompletionInfo, list wui.Rect, above bool, maxH float32, area wui.Rect) wui.Rect {
	if in.Detail == "" && in.Doc == "" && !in.Deprecated {
		return wui.Rect{}
	}
	if area.W <= 0 {
		return wui.Rect{}
	}
	x, w := list.X+list.W+edComplGap, float32(edComplDocW)
	stacked := false
	switch {
	case x+w <= area.W:
	case list.X-edComplGap-w >= 0:
		x = list.X - edComplGap - w
	default:
		x, w, stacked = list.X, list.W, true
	}
	t := c.Theme()
	font := editorFont()
	switch {
	case stacked && above:
		maxH = min(maxH, list.Y-edComplGap-2)
	case stacked:
		maxH = min(maxH, area.H-(list.Y+list.H+edComplGap)-2)
	case above:
		maxH = max(min(maxH, list.Y+list.H-2), list.H)
	default:
		maxH = max(min(maxH, area.H-list.Y-2), list.H)
	}
	if stacked && maxH < edComplDocMinH {
		return wui.Rect{} // 哪边都放不下：不画，不压出编辑器
	}
	panel := frostFill(c, wui.Column(c.Key("edcompldoc")).Absolute().Left(x).Width(w).MaxHeight(maxH).
		Padding(6, 8).Gap(6).Radius(ctlRadius).Clip(), widgetBg(t)).Border(1, t.Border).Shadow(shadowFloat()).
		Label(i18n.Tf("%s 的文档", in.Server))
	switch {
	case stacked && above:
		panel.Bottom(area.H - list.Y + edComplGap)
	case stacked:
		panel.Top(list.Y + list.H + edComplGap)
	case above:
		panel.Bottom(area.H - (list.Y + list.H))
	default:
		panel.Top(list.Y)
	}
	panel.Children(func() {
		if in.Detail != "" {
			wui.Text(c, in.Detail).Font(font.Family).FontSize(font.Size).TextColor(t.Text).Shrink(1).MinWidth(0)
		}
		if in.Deprecated {
			wui.Text(c, i18n.T("已弃用")).FontSize(t.FontSize - 1).TextColor(t.Warning).SingleLine()
		}
		if in.Doc != "" {
			wui.Text(c, in.Doc).FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(1).MinWidth(0)
		}
	})
	h := min(panel.Bounds().H, maxH)
	r := wui.Rect{X: x, Y: list.Y, W: w, H: h}
	switch {
	case stacked && above:
		r.Y = list.Y - edComplGap - h
	case stacked:
		r.Y = list.Y + list.H + edComplGap
	case above:
		r.Y = list.Y + list.H - h
	}
	return r
}
