package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/text"
)

// codeText、lineNumberColor 是编辑器的正文色和行号色（VS Code 2026）。
func codeText(t *wui.Theme) style.Color { return pick(t, style.Hex("#202020"), style.Hex("#bbbebf")) }
func lineNumberColor(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#606060"), style.Hex("#858889"))
}

// codeSelection 是编辑器里选中的底：强调色的 25%（深色 33%）。
func codeSelection(t *wui.Theme) style.Color {
	return accentTint(t).Alpha(pick[float32](t, 0x40, 0x55) / 255)
}

// fullCodeTheme 是代码的配色：编辑器、Diff 和自己按词上色的地方（吸顶的那几行、改动预览）都用它。词的颜色是 VS Code 的
// Light Modern / Dark Modern 用的经典 Light+ / Dark+（关键字和 true / nil 蓝、类型青、函数黄褐、变量和属性名深蓝（深色浅蓝）、
// 数字绿、字符串红褐、注释绿；运算符和正文一色），不用 2026 主题那套 GitHub 配色；其余照 2026：
// 底色是编辑器的底，行号 #606060（深色 #858889），光标所在行的行号、光标和正文一色；选中、查找的命中、同名高亮、配对括号
// 不写死它的蓝，跟着强调色（codeSelection：浅色照它的透明度 25% / 10% / 15%，深色淡底配浅字，透明度提一档；默认的黑就是灰的），
// 缩进参考线、空白符号是它的值。粗体、斜体照 mygo 的（Markdown 的标题、强调）。
func fullCodeTheme(t *wui.Theme) *ged.Theme {
	ct := ged.DefaultTheme(t)
	hex := func(light, dark string) style.Color { return pick(t, style.Hex(light), style.Hex(dark)) }
	a := accentTint(t)
	tint := func(light, dark float32) style.Color { return a.Alpha(pick(t, light, dark) / 255) }
	ct.Background = editorBg(t)
	ct.Text, ct.LineNumber = codeText(t), lineNumberColor(t)
	ct.ActiveLineNumber, ct.Cursor = ct.Text, ct.Text
	ct.Selection, ct.InactiveSelection = codeSelection(t), tint(0x1a, 0x2a)
	ct.MatchingBracket, ct.Occurrence = tint(0x40, 0x55), tint(0x26, 0x33)
	ct.Match, ct.CurrentMatch = tint(0x1a, 0x40), tint(0x40, 0x66)
	ct.ActiveLine = hex("#eaeaea", "#242526").Alpha(pick[float32](t, 0x40/255.0, 1))
	ct.IndentGuide, ct.ActiveIndentGuide = hex("#f7f7f7", "#838485").Alpha(pick[float32](t, 0x40, 0x4d)/255), hex("#eeeeee", "#838485")
	ct.WrapGuide = hex("#d3d3d3", "#848484")
	ct.Whitespace = hex("#606060", "#8c8c8c").Alpha(pick[float32](t, 0x40, 0x4d) / 255)
	ct.Error, ct.Warning, ct.Info = hex("#e51400", "#f14c4c"), hex("#bf8803", "#cca700"), hex("#1a85ff", "#3794ff")
	ct.Hint = hex("#6c6c6c", "#eeeeee").Alpha(pick[float32](t, 1, 0.7))
	ct.Added, ct.Deleted, ct.Modified = hex("#587c0c", "#72c892"), hex("#ad0707", "#f28772"), hex("#0069cc", "#3994bc")
	for _, p := range [...]struct {
		kind        text.TokenKind
		light, dark style.Color
	}{
		{text.TokenText, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenKeyword, style.Hex("#0000ff"), style.Hex("#569cd6")},
		{text.TokenOperator, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenPunctuation, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenType, style.Hex("#267f99"), style.Hex("#4ec9b0")},
		{text.TokenFunction, style.Hex("#795e26"), style.Hex("#dcdcaa")},
		{text.TokenMeta, style.Hex("#795e26"), style.Hex("#dcdcaa")},
		{text.TokenVariable, style.Hex("#001080"), style.Hex("#9cdcfe")},
		{text.TokenProperty, style.Hex("#001080"), style.Hex("#9cdcfe")},
		{text.TokenConstant, style.Hex("#0000ff"), style.Hex("#569cd6")},
		{text.TokenNumber, style.Hex("#098658"), style.Hex("#b5cea8")},
		{text.TokenAttribute, style.Hex("#e50000"), style.Hex("#9cdcfe")},
		{text.TokenString, style.Hex("#a31515"), style.Hex("#ce9178")},
		{text.TokenEscape, style.Hex("#ee0000"), style.Hex("#d7ba7d")},
		{text.TokenRegexp, style.Hex("#811f3f"), style.Hex("#d16969")},
		{text.TokenTag, style.Hex("#800000"), style.Hex("#569cd6")},
		{text.TokenComment, style.Hex("#008000"), style.Hex("#6a9955")},
		{text.TokenHeading, style.Hex("#800000"), style.Hex("#569cd6")},
		{text.TokenEmphasis, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenStrong, style.Hex("#000080"), style.Hex("#569cd6")},
		{text.TokenLink, style.Hex("#a31515"), style.Hex("#ce9178")},
		{text.TokenCode, style.Hex("#800000"), style.Hex("#ce9178")},
		{text.TokenInserted, style.Hex("#098658"), style.Hex("#b5cea8")},
		{text.TokenDeleted, style.Hex("#a31515"), style.Hex("#ce9178")},
		{text.TokenInvalid, style.Hex("#cd3131"), style.Hex("#f44747")},
	} {
		ct.Tokens[p.kind].Color = pick(t, p.light, p.dark)
	}
	return ct
}
