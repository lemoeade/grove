package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是编辑器标签和侧栏"打开的编辑器"那一行共用的零件：前面的图标、后面的圆点 / ×。

// docTile 是标签前面的图标：文件按名字，带底块（fileTile），Diff、历史版本、终端、搜索、设置、替换预览、比较、变基各有一个。
// 终端的图标后面写它的 agent 在跑。
func docTile(set *workspace.Settings, actTerm app.TermMod, d *docs.Doc) {
	docMark(actTerm, d, nil, iconRow, func(name string) { fileTile(set, name) })
}

// docGlyph 是列表里一行的 docTile：没有底块，size（iconRow 或 iconTool）见方，on 为画在实心的强调色底上。
func docGlyph(set *workspace.Settings, actTerm app.TermMod, d *docs.Doc, on func() bool, size float32) {
	docMark(actTerm, d, on, size, func(name string) { fileGlyphSize(set, name, on, false, size) })
}

func docMark(actTerm app.TermMod, d *docs.Doc, on func() bool, size float32, file func(name string)) {
	type glyph struct {
		ic   *wui.SVG
		name string
	}
	remake(func() glyph { return glyph{docKindIcon(d), d.Title} }, func(g glyph) {
		if g.ic == nil {
			file(g.name)
			return
		}
		wui.Icon(g.ic).Style(style.FontSize(size), mutedText(on), style.NoShrink(true))
		if d.IsTerm() {
			agentMark(func() (k app.AgentKind) {
				if _, tab := actTerm.TermTabOf(d); tab != nil {
					k = actTerm.TabAgent(tab)
				}
				return k
			}, on)
		}
	})
}

// tabNote 是标签的名字后面那一小段淡字（docs.Doc.Note）：未暂存、哪次提交、预览……没有的不占地方。on 为画在实心的强调色底上。
func tabNote(note func() string, on func() bool) {
	n := read(note)
	wui.Show(func() bool { return n.Get() != "" }, func() {
		wui.Text(n).Style(style.FontSize(capFont), mutedText(on), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
	})
}

// unsavedDot 是"有没保存的改动"的圆点。
func unsavedDot() {
	wui.Box().Style(style.Width(8), style.Height(8), style.Radius(pillRadius), style.Background(theme().TextMuted), style.NoShrink(true)).Label(i18n.T("有没保存的改动"))
}

// tabClose 是标签右边 18×18 的一格（位置总占着，免得标签宽度跟着鼠标跳）：
//   - 有没保存的改动、没悬停：一个点（当前标签也是点，正在改的那个最要看出没存）；
//   - 悬停（hover，鼠标在整个标签上），或没改动的当前标签（active）：×，点了关掉（有改动会问要不要保存）；
//   - 别的：空着。
//
// 和 VS Code 一样：有改动是 ●，鼠标移上去才变 ×。over 记指针在不在 × 上（双击 × 不算双击标签）。
func tabClose(closeDoc func(d *docs.Doc), d *docs.Doc, active, hover func() bool) {
	type state uint8
	const (
		empty state = iota
		dot
		cross
	)
	t := theme()
	cell := style.Of(style.Width(closeSize), style.Height(closeSize), style.Align(style.Center), style.Justify(style.Center), style.Radius(ctlRadius), style.NoShrink(true))
	remake(func() state {
		switch {
		case hover():
			return cross
		case d.Modified() || app.DiffDirty(d):
			return dot
		case active():
			return cross
		}
		return empty
	}, func(st state) {
		x := wui.Box().Style(cell)
		switch st {
		case dot:
			tooltip(x, i18n.T("有没保存的改动")).Children(unsavedDot)
		case cross:
			label := read(func() string { return i18n.Tf("关闭 %s", d.FullTitle()) })
			tooltip(x.Label(label), label).Style(style.Cursor(style.CursorPointer), style.TextColor(t.TextMuted),
				style.Hover(style.Background(gray(t, grayHover)), style.TextColor(t.Text))).
				KeepFocus().OnClick(func() { closeDoc(d) }). // 关的是别的标签时键盘留在正在写的地方
				Children(func() { wui.Icon(iconClose).Style(style.FontSize(iconRow)) })
		}
	})
}
