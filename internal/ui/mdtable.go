package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/gmd"
)

// 这个文件是 Markdown 预览里带图片的表格。mygo 的表格单元格只排字，图片显示成 [说明]；
// README 常拿表格并排放截图（GitHub 上显示得出来），所以这种表格自己搭：列等宽、铺满一栏，
// 每个单元格是一个小的 gmd 视图（只有图片的单元格就显示图片）。不带图片的表格照旧由 gmd 排。

// imageTable 画带图片的表格 i（tableHasImage）；全空的表头行（并排放图时常写 | | |）不画。
func (e *mdEnv) imageTable(doc *parser.Document, i int) {
	th := e.th
	cells := map[style.Alignment]*mdEnv{} // 单元格里的视图用的选项，一种对齐一份
	for _, a := range doc.Block(i).Align {
		if a := mdCellAlign(a); cells[a] == nil {
			cells[a] = e.env(e.prep, e.depth+1, a, e.textW)
		}
	}
	box := wui.Column().Style(style.AlignSelf(style.Stretch), style.BorderWidth(1), style.BorderColor(th.TableBorder), style.Radius(e.em(0.3)), style.Overflow(style.Clip))
	box.Role(wui.RoleTable).Children(func() {
		n := 0
		for r := i + 1; r < doc.Block(i).Next; r = doc.Block(r).Next {
			head := doc.Block(r).Header
			if head && rowEmpty(doc, r) {
				continue
			}
			row := wui.Row().Role(wui.RoleRow).Style(style.Align(style.Stretch))
			switch {
			case head:
				row.Style(style.Background(th.TableHeader))
			case n%2 == 1:
				row.Style(style.Background(th.TableStripe))
			}
			if n > 0 {
				row.Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(th.TableBorder))
			}
			row.Children(func() { e.imageRow(doc, i, r, cells) })
			n++
		}
	})
}

// mdCellAlign 是表格一列的对齐。
func mdCellAlign(a parser.Align) style.Alignment {
	switch a {
	case parser.AlignCenter:
		return style.Center
	case parser.AlignRight:
		return style.End
	}
	return 0
}

// imageRow 画表格 i 的第 r 行的单元格。
func (e *mdEnv) imageRow(doc *parser.Document, i, r int, cells map[style.Alignment]*mdEnv) {
	th, aligns := e.th, doc.Block(i).Align
	row := doc.Block(r)
	k := 0
	for cell := r + 1; cell < row.Next && k < len(aligns); cell = doc.Block(cell).Next {
		box := wui.Column().Role(wui.RoleCell).Style(style.Grow(1), style.Basis(0), style.MinWidth(0),
			style.Padding(e.em(th.TableCellPadding[1]), e.em(th.TableCellPadding[0])))
		if row.Header {
			box.Role(wui.RoleColumnHeader).Style(style.FontWeight(th.StrongWeight))
		}
		if k > 0 {
			box.Style(style.BorderWidth(0, 0, 0, 1), style.BorderColor(th.TableBorder))
		}
		align := mdCellAlign(aligns[k])
		if align != 0 {
			box.Style(style.TextAlign(align))
		}
		b := doc.Block(cell)
		text := e.prep().WithDefs(cellSource(doc.Source()[b.Start:b.End]))
		box.Children(func() { gmd.View(text, cells[align].o) })
		k++
	}
}

// tableHasImage 是表格 i 的某个单元格里有图片。
func tableHasImage(doc *parser.Document, i int) bool {
	for r := i + 1; r < doc.Block(i).Next; r = doc.Block(r).Next {
		for cell := r + 1; cell < doc.Block(r).Next; cell = doc.Block(cell).Next {
			for _, in := range doc.Inlines(cell) {
				if in.Kind == parser.Image {
					return true
				}
			}
		}
	}
	return false
}

// rowEmpty 是第 r 行的单元格全是空的。
func rowEmpty(doc *parser.Document, r int) bool {
	for cell := r + 1; cell < doc.Block(r).Next; cell = doc.Block(cell).Next {
		if len(doc.Inlines(cell)) > 0 {
			return false
		}
	}
	return true
}

// cellSource 把单元格的源码变成单独解析也还是一段字的 Markdown：开头像块的标记（# 标题、> 引用、- 列表、
// 1. 列表、--- 分隔线、``` 代码块）前面加反斜杠，表格里它们本来就只是字；\| 换成 |（行内代码里的也换，和解析器一样）。
func cellSource(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), `\|`, "|")
	if s == "" {
		return s
	}
	c0 := s[0]
	spaceAfter := func(j int) bool { return j >= len(s) || s[j] == ' ' || s[j] == '\t' }
	j := 0
	for j < len(s) && j < 9 && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	switch {
	case j > 0 && j < len(s) && (s[j] == '.' || s[j] == ')') && spaceAfter(j+1):
		return s[:j] + `\` + s[j:]
	case c0 == '#' || c0 == '>':
		return `\` + s
	case (c0 == '-' || c0 == '+' || c0 == '*') && spaceAfter(1):
		return `\` + s
	case strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~"):
		return `\` + s
	case strings.ContainsRune("-*_", rune(c0)) && strings.Count(s, s[:1]) >= 3 && strings.Trim(s, s[:1]+" \t") == "":
		return `\` + s
	}
	return s
}
