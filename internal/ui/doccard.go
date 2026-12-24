package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是编辑器上几张说明卡（悬停、补全旁边的、签名帮助）共用的几段：声明用编辑器的字体和颜色，说明照 Markdown 预览的
// 画法排（字小一号、间距收紧），链接能点；太长的在自己那块里滚。卡片自己没有边距，每段自己留，段和段之间一条线。

// cardPadX、cardPadY 是一段左右、上下的空白；cardEdge 是卡片外缘到字的距离，卡片往左挪这么多，字就对着名字。
const (
	cardPadX = 12
	cardPadY = 8
	cardEdge = cardPadX + 1
	cardLine = 1.5 // 说明的行高是字号的几倍
)

// tipScroll 是卡片里自己滚的一段，gives 是放不下时让地方的份量。滚动条在卡片的边上，不压着字。
func tipScroll(gives float32, fn func()) wui.Element {
	return wui.ScrollView().Style(s.Shrink(gives), s.MinHeight(0)).Children(func() {
		wui.Column().Style(cardPad(), s.Gap(6)).Children(fn)
	})
}

// cardPad 是一段四周的空白。
func cardPad() s.Attr { return s.Padding(cardPadY, cardPadX) }

// cardText 是说明里的一段字。
func cardText(str string) wui.Element {
	return wui.Text(str).Style(s.FontSize(noteFont), s.LineHeight(cardLine), s.TextColor(s.Palette.Text), s.MinWidth(0))
}

// cardNote 是说明旁边淡一些的小字。
func cardNote(str string) wui.Element {
	return wui.Text(str).Style(s.FontSize(noteFont), s.LineHeight(cardLine), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
}

// docText 画一段说明：Markdown 的排好，别的照原样写。
func (p *edPopups) docText(doc langclient.DocText) {
	switch {
	case doc.Text == "":
	case doc.Markdown:
		gmd.View(doc.Text, &gmd.Options{
			Theme: cardMdTheme(p.w.md.EditorFont()), ShareSelection: true, Strings: mdStrings(), CodeBlock: cardCodeBlock,
			OnLink: func(u string) {
				if !strings.HasPrefix(u, "#") { // 说明里没有别的标题可去
					p.w.md.MarkdownLink(p.w.d, u)
				}
			},
		})
	default:
		cardText(doc.Text)
	}
}

// cardMdTheme 是说明卡里 Markdown 的样子：预览的那一套，字和卡片里别的一样大，标题只加粗，块和块之间收紧。
func cardMdTheme(font wui.Font) *markdown.Theme {
	th := mdTheme(font.Family)
	th.FontSize, th.LineHeight = noteFont, cardLine
	th.BlockSpacing, th.ItemSpacing = 0.6, 0.2
	th.CodeSize, th.InlineCodeSize, th.CodeBlockPadding = 0.96, 0.96, 0.6
	th.TableCellPadding = [2]float32{0.6, 0.3}
	for i := range th.Headings {
		h := &th.Headings[i]
		h.Size, h.Weight, h.Rule, h.Top, h.Bottom = 1, 600, false, 0.8, 0.3
	}
	return th
}

// cardCodeBlock 画说明里举例的代码：一层淡的底，不写是什么语言。
func cardCodeBlock(b *gmd.CodeBlockView) {
	wui.Column().Style(s.AlignSelf(s.Stretch), s.Background(gray(theme(), grayRow)), s.Radius(ctlRadius), s.Overflow(s.Clip)).
		Children(func() { b.Body() })
}

// declText 画一段声明，编辑器的字体、字号和颜色；[from, to) 是要标出来的一段（正在填的参数），没有时 from 不小于 to。
func declText(font wui.Font, lang *text.Language, code string, from, to int) wui.Element {
	return wui.Spans(declSpans(theme(), lang, code, from, to)).Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.Text), s.MinWidth(0))
}

// declSpans 把代码按词拆成一段段上了色的字；[from, to) 里的加粗、画线，颜色不变。
func declSpans(t *wui.Theme, lang *text.Language, code string, from, to int) []wui.Span {
	ct := fullCodeTheme(t)
	var out []wui.Span
	add := func(a, b int, look s.Attr) {
		if a < b {
			out = append(out, wui.Span{Text: code[a:b], Style: look})
		}
	}
	// put 是 [a, b) 的字，跨过标出来的那段的边时拆开
	put := func(a, b int, look s.Attr) {
		i, j := min(max(from, a), b), min(max(to, a), b)
		if i >= j {
			add(a, b, look)
			return
		}
		add(a, i, look)
		add(i, j, s.Of(look, s.FontWeight(600), s.Underline(true)))
		add(j, b, look)
	}
	var toks []text.Token
	var state uint64
	for at := 0; at < len(code); {
		line, _, more := strings.Cut(code[at:], "\n")
		if toks = toks[:0]; lang != nil && lang.Tokenizer != nil {
			toks, state = lang.Tokenizer.Tokenize(line, state, toks)
		}
		start := 0
		for _, tk := range toks {
			end := min(tk.End, len(line))
			look := s.TextColor(ct.TokenColor(tk.Kind))
			if st := ct.Tokens[tk.Kind]; st.Italic || st.Bold {
				look = s.Of(look, s.Italic(st.Italic), s.FontWeight(pickWeight(st.Bold)))
			}
			put(at+start, at+end, look)
			start = max(start, end)
		}
		put(at+start, at+len(line), s.TextColor(ct.Text))
		at += len(line)
		if more {
			add(at, at+1, s.TextColor(ct.Text))
			at++
		}
	}
	return out
}

func pickWeight(bold bool) int {
	if bold {
		return 600
	}
	return 400
}

// codeLang 是服务器在代码块上写的语言 name；没写、不认识的是这个文件的。
func (p *edPopups) codeLang(name string) *text.Language {
	if name != "" {
		if l := highlight.LanguageNamed(name); l != nil {
			return l
		}
	}
	return p.w.d.Buf.Language()
}

// langName 是语言 l 的名字，纯文本是空。
func langName(l *text.Language) string {
	if l == nil {
		return ""
	}
	return l.Name
}
