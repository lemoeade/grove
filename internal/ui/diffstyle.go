package ui

import (
	"strings"

	"github.com/lemoeade/grove/internal/ged"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
)

// Diff 的颜色照 VS Code 的默认主题。改了的行的底色：diffEditor.insertedLineBackground #9bb95533、
// removedLineBackground #ff000033，深浅色一样；ged 画在行底（Style.AddedLine / DeletedLine）。
var (
	diffAddedLine   = s.RGBA(155, 185, 85, 0.2)
	diffDeletedLine = s.RGBA(255, 0, 0, 0.2)
)

// diffBase 是 Diff 里没改的行的底色（编辑器的默认底色；VS Code 风格是编辑器的底）。
func diffBase(t *wui.Theme) s.Color {
	if vscode() {
		return vsEditor(t)
	}
	return ged.DefaultTheme(t).Background
}

// diffTint 是 Diff 改了的那几行的行号和行里改了的词的颜色。照 VS Code：改了的词是 insertedTextBackground #9ccc2c /
// removedTextBackground #ff0000 的两三成，叠在行底上。浅色里 #9ccc2c 的行号叠在浅绿的行底上看不清（对比度 1.6），
// 换成深一点的绿（约 3.3）。
func diffTint(ct *ged.Theme, t *wui.Theme) {
	add := s.Hex("#9ccc2c")
	if !t.Dark {
		add = s.Hex("#4f8a12")
	}
	ct.Added, ct.Deleted = add, s.Hex("#ff0000")
}

// scopeAt 是 Diff 旧的一边第 line 行所在的函数 / 类 / 标题（d.DiffOutline 里包着它的最里层符号）那一行的原文，
// 去掉缩进和行尾的 {，和那个符号的种类；没有大纲、不在任何符号里的为空。折叠条上写的就是它（ged 的 FoldScope）。
func scopeAt(d *docs.Doc, line int) (string, outline.Kind) {
	tree := d.DiffOutline()
	if tree == nil {
		return "", 0
	}
	i := tree.Scope(line)
	if i < 0 {
		return "", 0
	}
	f := &tree.Flat[i]
	text := strings.TrimSpace(d.DiffModel.Old.Line(f.Line))
	return strings.TrimSpace(strings.TrimSuffix(text, "{")), f.Kind
}
