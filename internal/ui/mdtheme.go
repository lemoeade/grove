package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Markdown 预览的排版：比界面的字大一号、行距宽一些，一级、二级标题下面一条线（GitHub 的样子），
// 代码用编辑器的字体，表格隔行一点底色。

// mdTheme 是预览的排版主题，code 是代码的字体。窗口主题、风格变了整个窗口重建，所以预览排的时候算一次。
func mdTheme(code string) *markdown.Theme {
	t := theme()
	th := markdown.DefaultTheme(t)
	base := t.FontSize
	if base == 0 {
		base = 13
	}
	th.FontSize = base * 15 / 13
	th.LineHeight = 1.65
	if vscode() { // VS Code 的预览：14px 的字、1.6 倍行高（界面 13 的时候）
		th.FontSize = base * 14 / 13
		th.LineHeight = 1.6
	}
	th.CodeLineHeight = 1.45
	th.BlockSpacing = 1
	th.ItemSpacing = 0.3
	th.CodeFont = code
	th.CodeSize = 0.86
	th.CodeBlockPadding = 0.9
	th.QuoteBarWidth = 3.5
	th.TableStripe = s.Palette.Text.Alpha(0.025)
	th.TableCellPadding = [2]float32{0.75, 0.45}
	sizes := [6]float32{2, 1.5, 1.25, 1.05, 0.95, 0.88}
	tops := [6]float32{1.6, 1.5, 1.35, 1.2, 1.2, 1.2}
	for i := range th.Headings {
		h := &th.Headings[i]
		h.Size, h.Top, h.Bottom = sizes[i], tops[i], 0.6
		h.Rule = i < 2
	}
	th.Headings[0].Weight = 700
	return th
}

// mdEm 是 th 里 v 个 em 的 DIP。
func mdEm(th *markdown.Theme, v float32) float32 { return v * th.FontSize }

// mdStrings 是 gmd 视图里的几句文案。
func mdStrings() gmd.Strings {
	return gmd.Strings{
		Copy:           i18n.T("复制"),
		Copied:         i18n.T("已复制"),
		CopyCode:       i18n.T("复制代码"),
		CopyAsMarkdown: i18n.T("复制为 Markdown"),
		Image:          i18n.T("图片"),
		Code:           i18n.T("代码"),
		Details:        i18n.T("详情"),
	}
}
