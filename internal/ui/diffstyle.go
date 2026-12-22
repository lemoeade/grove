package ui

import (
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
)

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
