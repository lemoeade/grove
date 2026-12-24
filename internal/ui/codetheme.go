package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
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
// 不写死它的蓝，跟着强调色（codeSelection 和下面的 tint：深色淡底配浅字，透明度提一档；默认的黑就是灰的），
// 缩进参考线、空白符号是它的值；行号旁、缩略图和滚动条上的改动标记是界面的三种变更色（tones.go）。粗体、斜体照 mygo 的（Markdown 的标题、强调）。
func fullCodeTheme(t *wui.Theme) *ged.Theme {
	ct := ged.DefaultTheme(t)
	hex := func(light, dark string) style.Color { return pick(t, style.Hex(light), style.Hex(dark)) }
	a := accentTint(t)
	tint := func(light, dark float32) style.Color { return a.Alpha(pick(t, light, dark) / 255) }
	ct.Background = editorBg(t)
	ct.Text, ct.LineNumber = codeText(t), lineNumberColor(t)
	ct.ActiveLineNumber, ct.Cursor = ct.Text, ct.Text
	ct.Selection, ct.InactiveSelection = codeSelection(t), tint(0x1a, 0x2a)
	ct.MatchingBracket = tint(0x40, 0x55)
	// 三档重音，一档比一档深：同名的别处 < 找到的 < 当前这处（再描一圈边，gedStyleBase）。
	ct.Occurrence, ct.Match, ct.CurrentMatch = tint(0x1a, 0x26), tint(0x26, 0x38), tint(0x40, 0x55)
	ct.ActiveLine = hex("#eaeaea", "#242526").Alpha(pick[float32](t, 0x40/255.0, 1))
	ct.IndentGuide, ct.ActiveIndentGuide = hex("#f7f7f7", "#838485").Alpha(pick[float32](t, 0x40, 0x4d)/255), hex("#eeeeee", "#838485")
	ct.WrapGuide = hex("#d3d3d3", "#848484")
	ct.Whitespace = hex("#606060", "#8c8c8c").Alpha(pick[float32](t, 0x40, 0x4d) / 255)
	ct.Error, ct.Warning, ct.Info = hex("#e51400", "#f14c4c"), hex("#bf8803", "#cca700"), hex("#1a85ff", "#3794ff")
	ct.Hint = hex("#6c6c6c", "#eeeeee").Alpha(pick[float32](t, 1, 0.7))
	ct.Added, ct.Deleted, ct.Modified = t.Success, t.Danger, modifiedColor(t)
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

// gedStyleBase 是 ged 的样子里文件编辑器和 Diff 一样的那些。改了的行和行里改了的词的底从变更色算（tones.go 的 changeLine、
// changeWord），+ / - 和行号用变更色本身；对面空着的斜线是两成的正文色。
func gedStyleBase(t *wui.Theme, ct *ged.Theme, font wui.Font) ged.Style {
	return ged.Style{
		Code:         ct,
		Font:         wui.Font{Family: font.Family, Size: font.Size},
		AddedLine:    changeLine(t, t.Success),
		DeletedLine:  changeLine(t, t.Danger),
		AddedWord:    changeWord(t, t.Success),
		DeletedWord:  changeWord(t, t.Danger),
		AddedMark:    ct.Added,
		DeletedMark:  ct.Deleted,
		Filler:       ct.Text.Alpha(0.2),
		FoldBack:     sideBg(t),
		PlainNumbers: true,
		Finder:       compileFind,
		Brackets:     bracketColors(t),
		MatchEdge:    accentTint(t).Alpha(pick[float32](t, 0xa0, 0xc0) / 255),
		FoldHover:    gray(t, grayOn),
		FoldText:     t.TextMuted,
		ScopeText:    t.TextMuted,
		Divider:      t.Border,
		Ruler:        ct.Text.Alpha(0.02),
		UIFont:       wui.Font{Size: capFont},
		FoldLabel:    func(n int) string { return i18n.Tn("%d 行未修改", n) },
		FoldHint: func(n, dir int) string {
			switch {
			case dir < 0:
				return i18n.Tf("往下展开 %d 行", n)
			case dir > 0:
				return i18n.Tf("往上展开 %d 行", n)
			}
			return i18n.Tn("展开 %d 行", n)
		},
	}
}

// bracketColors 是括号按层轮着用的三种颜色（editorBracketHighlight.foreground1–3，Light+ / Dark+ 的）。
func bracketColors(t *wui.Theme) []style.Color {
	return pick(t, []style.Color{style.Hex("#0431FA"), style.Hex("#319331"), style.Hex("#7B3814")},
		[]style.Color{style.Hex("#FFD700"), style.Hex("#DA70D6"), style.Hex("#179FFF")})
}

// symbolColor 是种类小字的颜色，照 VS Code 的符号图标（symbolIcon.*Foreground 的默认）：类橙、函数和方法紫、
// 变量蓝，标题、类型、常量、一组是灰的（VS Code 里这几样跟着前景色，这里用次级色 muted）。
func symbolColor(t *wui.Theme, k outline.Kind, muted style.Color) style.Color {
	switch k {
	case outline.Class:
		return pick(t, style.Hex("#d67e00"), style.Hex("#ee9d28"))
	case outline.Func, outline.Method:
		return pick(t, style.Hex("#652d90"), style.Hex("#b180d7"))
	case outline.Var:
		return pick(t, style.Hex("#007acc"), style.Hex("#75beff"))
	}
	return muted
}

// mdColors 给 Markdown 预览的排版主题 th 上色，和界面、编辑器同一套，不用 mygo 默认的 GitHub 配色：代码块的词是编辑器的
// 语法色；行内代码、代码块、表格的底是灰底的几档；提示框里“注意”是改过的蓝、“提示”绿、“危险”红（tones.go），
// “重要”是符号图标的紫，“警告”是编辑器里警告的黄、浅色压深到能当字（琥珀色留给停住要处理的）。
func mdColors(t *wui.Theme, th *markdown.Theme) {
	ct := fullCodeTheme(t)
	cc := &markdown.CodeColors{Text: ct.Text}
	for k, tok := range ct.Tokens {
		cc.Tokens[k] = markdown.TokenStyle{Color: tok.Color, Italic: tok.Italic, Bold: tok.Bold}
	}
	th.CodeColors = cc
	th.Link = accentInk(t)
	th.CodeBackground, th.CodeBlockBackground = gray(t, grayHover), gray(t, grayRow)
	th.TableHeader, th.TableStripe = gray(t, grayHover), gray(t, grayRow)
	th.Alerts = [5]style.Color{modifiedColor(t), t.Success, symbolColor(t, outline.Func, t.TextMuted),
		pick(t, style.Hex("#8a5d00"), style.Hex("#cca700")), t.Danger}
}
