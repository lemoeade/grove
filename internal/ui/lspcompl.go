package ui

import (
	"cmp"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是 ged 补全列表里语言服务器那部分的样子：
//   - 列表里有服务器给的项时（complPart.rich），每项前面是按服务器的种类上色的记号（ƒ 函数、m 方法、f 字段、
//     v 变量、T 类型、I 接口、pk 包……），片段和按名字的词照旧是淡色的 {} / ab，一眼分得出哪些是服务器的；
//     detail（类型、签名）靠右、放不下截断。
//   - 选中的那项有说明、或者那一行写不全时，列表旁边一张说明卡（complCard）：写全的名字和类型，下面是说明，照悬停提示那样排。
//     右边放不下放左边，两边都放不下贴在列表外侧（下面 / 上面），那也放不下不画；它的位置只看列表，说明到了不挪、不改列表。
// 列表里一项服务器的都没有（语言服务器关着、没就绪、没回来）时什么都不变，和以前一样。

// edComplW 是补全列表的宽；edComplDocW 是旁边文档那块的宽，edComplGap 是两块之间的空。
const (
	edComplW    = 380
	edComplDocW = 320
	popPad      = 4 // 补全这样的卡片四周的空白
	edComplGap  = 4
)

// edComplDocMinH 是文档贴在列表上下时至少要多高（不够不画）。
const edComplDocMinH = 60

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
func edComplRichRow(font wui.Font, r complRow, part complPart) {
	t, in := theme(), part.info
	mark, col, weight, detail := completionMark(r.it.Kind), s.Palette.TextMuted, 400, r.it.Detail
	if part.srv {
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
	wui.Text(mark).Style(s.Font(font.Family), s.FontSize(capFont), s.FontWeight(weight), s.TextColor(col), s.SingleLine(true), s.Width(16), s.NoShrink(true))
	complName(font, r).Style(name)
	if in.LabelDetail != "" {
		wui.Text(in.LabelDetail).Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.TextMuted), oneLine(), s.Shrink(complGives))
	}
	wui.Spacer()
	if detail != "" {
		wui.Text(detail).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), oneLine(), s.Shrink(complGives))
	}
}

// complCard 是选中那项旁边的说明卡写什么；零值是不出这张卡。
type complCard struct {
	decl       string // 名字和类型，写全
	doc        langclient.DocText
	deprecated bool
	server     string
	waiting    bool // 说明还在问：卡先留着，高也不变
}

// complCard 是选中的那项要不要说明卡：有说明、弃用了，或者那一行没写全名字和类型时才有，只把行里看得见的再说一遍的不出。
// 说明还在问的，卡已经开着就先留着（一项一项往下走时不闪），没开着的等说明到了再出。
func (p *edPopups) complCard() complCard {
	d := p.w.d
	list := edCompletions(d)
	box, ok := p.complBox(p.area())
	if len(list) == 0 || !ok {
		return complCard{}
	}
	it := list[max(0, langclient.PopupsOf(d).Compl.Sel)]
	in, srv := p.w.lsp.CompletionInfo(d, it)
	c := complCard{decl: it.Label, server: in.Server}
	if srv {
		c.decl, c.doc, c.deprecated = in.Decl(it.Label, langName(p.codeLang(""))), in.Doc, in.Deprecated
	}
	size := p.w.md.EditorFont().Size
	room := box.W - 2*popPad - 2 - 2*complPadX - 16 - 2*8
	need := textRoom(it.Label+in.LabelDetail, size*monoWide)
	if srv {
		need += textRoom(cmp.Or(in.Detail, it.Detail, in.LabelDescription), noteFont*sansWide)
	}
	c.waiting = in.Resolving && p.doc.on
	if c.doc.Text != "" || c.deprecated || need > room || c.waiting {
		return c
	}
	return complCard{}
}

// monoWide、sansWide 是等宽字、界面的字一个字母大约占字号的多少，往宽里估：拿不准写没写全时出卡。
const (
	monoWide = 0.62
	sansWide = 0.56
)

// textRoom 估 str 一行有多宽，em 是一个字母的宽；汉字这样的算两个。
func textRoom(str string, em float32) float32 {
	n := 0
	for _, r := range str {
		if n++; r >= 0x2e80 {
			n++
		}
	}
	return float32(n) * em
}

// buildDoc 画选中的那项旁边的说明卡：写全的名字和类型，下面是说明，长了自己滚。
func (p *edPopups) buildDoc(c complCard) {
	p.docWaits = c.waiting
	if c.decl == "" {
		return
	}
	label := i18n.T("补全项的说明")
	if c.server != "" {
		label = i18n.Tf("%s 的文档", c.server)
	}
	panel := edCard().Label(label).KeepFocus() // 点链接、滚说明时键盘不走：走了补全列表就收了
	p.doc.show(panel)
	panel.Children(func() {
		tipScroll(1, func() {
			declText(p.w.md.EditorFont(), p.codeLang(""), c.decl, 0, 0)
			if c.deprecated {
				cardNote(i18n.T("已弃用"))
			}
		})
		if c.doc.Text != "" {
			wui.Divider().Style(s.NoShrink(true))
			tipScroll(tipGives, func() { p.docText(c.doc) })
		}
	})
}

// complDocRect 是文档那块 panel 放在哪，list 是补全列表，area 是编辑器的大小。先放列表右边，放不下放左边；两边都放不下时
// 贴着列表放在它外侧（列表在下面放列表下面，在上面放列表上面），和列表一样宽；那边也不够 edComplDocMinH 高就不放。
// 至少 least 高（说明还在问时照刚才那张的高，不先缩回去）。
func complDocRect(panel wui.Element, list complBox, area wui.Rect, least float32) wui.Rect {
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
	maxH := edCompletionRows*list.rowH + complEdge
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
	r.H = min(max(h, least), maxH)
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
