package ui

import (
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// whitespaceAlpha 是选中里画出来的空白符号（点、箭头）的不透明度，乘在 TextMuted 上；
// mygo 默认 0.45，一选一大片箭头比字还抢眼，降到和缩进参考线差不多淡。
const whitespaceAlpha = 0.22

// fullCodeTheme 是 mygo 的默认代码颜色套上 Grove 改的那几种（VS Code 风格时是 VS Code 的配色）：自己按词上色的地方（吸顶的那几行、改动预览）用，
// 和编辑器里一样。
func fullCodeTheme(t *wui.Theme) *editor.Theme {
	ct := editor.DefaultTheme(t)
	if vscode() {
		vsCodeTheme(ct, t)
		return ct
	}
	ct.Whitespace = t.TextMuted.Alpha(whitespaceAlpha)
	softTokens(ct, t)
	return ct
}

// softTokens 是 Grove 的“柔和”代码配色：色相照 mygo 的默认（GitHub），运算符和标点降成 TextMuted——
// GitHub 的运算符和关键字一样红，Python 的 : =、JavaScript 的 => 满屏都是，压过了真正的关键字。
func softTokens(ct *editor.Theme, t *wui.Theme) {
	ct.Tokens[text.TokenOperator].Color = t.TextMuted
	ct.Tokens[text.TokenPunctuation].Color = t.TextMuted
}
