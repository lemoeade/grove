package ged

import (
	"sync"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lemoeade/grove/internal/text"
)

// tokenKinds 是词的种类数（text.TokenKind 的个数，和 mygo 的一样）。
const tokenKinds = len(editor.Theme{}.Tokens)

// Theme 是编辑器和 Diff 的代码颜色：底色、字、行号、选中、查找、诊断、改动和每种词的颜色。
// 是 ged 自己的（ui 只填它），起点是 DefaultTheme。mygo 主题里 ged 不画的那几样不在这里（theme_test.go 的 unusedTheme）。
type Theme struct {
	Background style.Color
	Text       style.Color
	// LineNumber 是装订线上行号的颜色，ActiveLineNumber 是有光标那几行的。
	LineNumber       style.Color
	ActiveLineNumber style.Color
	// ActiveLine 垫在有光标的行下面。
	ActiveLine style.Color
	// Selection 是有焦点时选中的底色，InactiveSelection 是没焦点时的。
	Selection         style.Color
	InactiveSelection style.Color
	Cursor            style.Color
	// MatchingBracket 框住光标两边配对的括号。
	MatchingBracket style.Color
	// Match 是查找条的匹配，CurrentMatch 是当前那个；Occurrence 是选中的字在别处的出现。
	Match        style.Color
	CurrentMatch style.Color
	Occurrence   style.Color
	// IndentGuide 是缩进参考线，ActiveIndentGuide 是光标那一块的；WrapGuide 是标出的列；Whitespace 是画出来的空白符号。
	IndentGuide       style.Color
	ActiveIndentGuide style.Color
	WrapGuide         style.Color
	Whitespace        style.Color
	// Error、Warning、Info、Hint 是各级诊断的颜色。
	Error, Warning, Info, Hint style.Color
	// Added、Deleted、Modified 是改动的颜色（Diff 的行、装订线、行里改了的词）。
	Added, Deleted, Modified style.Color
	// Tokens 是每种词（按 text.TokenKind 下标）的样子；颜色为零的用 Text。
	Tokens [tokenKinds]TokenStyle
}

// TokenStyle 是一种词的样子。
type TokenStyle struct {
	Color  style.Color
	Italic bool
	Bold   bool
}

// TokenColor 是 k 这种词的颜色：它自己的，没有就用 Text。
func (ct *Theme) TokenColor(k text.TokenKind) style.Color {
	if c := ct.Tokens[k].Color; c.A > 0 {
		return c
	}
	return ct.Text
}

// DefaultTheme 是窗口主题 t 下的默认代码颜色：t 的底色和字，代码按 GitHub 的配色（和 mygo 编辑器的默认一样）。
// 每次给一份新的（调用方会改它）；换算好的那份按 t 记着，同一个 t 不再重算，一次调用只分配返回的这一份。
func DefaultTheme(t *wui.Theme) *Theme {
	defaults.mu.Lock()
	if !defaults.ok || defaults.key != *t {
		defaults.key, defaults.val, defaults.ok = *t, fromMygo(editor.DefaultTheme(t)), true
	}
	ct := defaults.val
	defaults.mu.Unlock()
	return &ct
}

// defaults 记着上一次的窗口主题和它的默认代码颜色（DefaultTheme 每帧都要好几次，深浅色很少换）。
var defaults struct {
	mu  sync.Mutex
	key wui.Theme
	val Theme
	ok  bool
}

// fromMygo 把 mygo 编辑器的默认颜色抄成 ged 的。
func fromMygo(m *editor.Theme) Theme {
	ct := Theme{
		Background: m.Background, Text: m.Text,
		LineNumber: m.LineNumber, ActiveLineNumber: m.ActiveLineNumber, ActiveLine: m.ActiveLine,
		Selection: m.Selection, InactiveSelection: m.InactiveSelection, Cursor: m.Cursor,
		MatchingBracket: m.MatchingBracket, Match: m.Match, CurrentMatch: m.CurrentMatch, Occurrence: m.Occurrence,
		IndentGuide: m.IndentGuide, ActiveIndentGuide: m.ActiveIndentGuide, WrapGuide: m.WrapGuide, Whitespace: m.Whitespace,
		Error: m.Error, Warning: m.Warning, Info: m.Info, Hint: m.Hint,
		Added: m.Added, Deleted: m.Deleted, Modified: m.Modified,
	}
	for i, s := range m.Tokens {
		ct.Tokens[i] = TokenStyle{Color: s.Color, Italic: s.Italic, Bold: s.Bold}
	}
	return ct
}
