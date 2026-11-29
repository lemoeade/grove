// Package ged 是 Grove 自己的编辑器部件，只用 mygo 公开的接口（ui.ShapeRichText / Painter / HandleInput），
// 不走 mygo 的 ui/editor：那个编辑器的底色、行间的块、装订线都改不了（见 docs/mygo-pitfalls.md）。
//
// 它画 Diff（View：并排、统一、就地编辑）和文件标签的单栏编辑器（NewEditor：一边的 Diff，编辑、查找、小地图、
// 粘性滚动都在这个包里）；Grove 主题的样子由调用方（internal/ui）传进来。
// 按行比的模型（对齐、改了的字、折叠、统一的一栏、一处处改动）在 internal/linediff，不碰界面；这里给它的类型起别名。
package ged

import "github.com/lemoeade/grove/internal/linediff"

type (
	RowKind = linediff.RowKind
	Row     = linediff.Row
	Span    = linediff.Span
	Reveal  = linediff.Reveal
	Hunk    = linediff.Hunk
)

const (
	Same    = linediff.Same
	Changed = linediff.Changed
	Deleted = linediff.Deleted
	Added   = linediff.Added
	Fold    = linediff.Fold
)

type foldInfo = linediff.FoldInfo
