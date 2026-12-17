package gmd

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// mathDefs 是 TeX 里定义宏的命令。
var mathDefs = regexp.MustCompile(`\\(?:(?:re)?new(?:command|environment)|providecommand|[egx]?def|let|DeclareMathOperator|DeclarePairedDelimiters?)\b`)

// DocMacros 是一篇 Markdown 里定义宏的公式，从上到下，\x00 隔开：笔记多半在开头写一段 \newcommand，后面的公式都用它。
func DocMacros(src string) string {
	if !mathDefs.MatchString(src) {
		return ""
	}
	var out []string
	add := func(tex string) {
		if mathDefs.MatchString(tex) {
			out = append(out, tex)
		}
	}
	doc := parser.New(parser.Default | parser.ExtDollarMath)
	doc.Set(src)
	for i := 1; i < doc.Len(); i++ {
		if doc.Block(i).Kind == parser.MathBlock {
			add(strings.TrimRight(doc.Lines(i), "\n"))
			continue
		}
		for _, in := range doc.Inlines(i) {
			if in.Kind == parser.Math {
				add(in.Text)
			}
		}
	}
	return strings.Join(out, "\x00")
}
