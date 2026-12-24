package ged

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/linediff"
)

// 编辑器里就地看一处改动（ui 的就地卡）时，那几行原来的字：和 Diff 里删掉的行一个样子，排成 mygo 的 Spans 给卡去画。

// OldLines 是从第 at 行（从 0 起）起的一处改动原来的字 old，前 most 行，一行一份：按语法上色，制表符照编辑器的宽展开，
// 和现在的 now 比改了的字垫 Style.DeletedWord（两边的行怎么对和 Diff 一样）。
// 颜色接着编辑器里第 at 行开头的分词状态往下分，不从头分一遍原来的整个文件：只有前面还有一处改动动了块注释、
// 多行字符串的头尾时两边才不一样。样子由 s 给，不用 d 自己的：换主题重建时卡比编辑器先画，那时 d 的还是旧的。
func (d *Diff) OldLines(s *Style, at int, old, now []string, most int) [][]wui.Span {
	words := map[int][]Span{}
	for _, r := range linediff.PairRows(old, now) {
		if r.Kind == Changed && r.Old < most {
			words[r.Old], _ = linediff.Words(clean(old[r.Old]), clean(now[r.New]))
		}
	}
	var st uint64
	var depth int
	if at = min(at, len(d.lines[1])); d.lang != nil && d.lang.Tokenizer != nil {
		d.tokenize(1, at, time.Time{})
		st, depth = d.states[1][at], d.depths[1][at]
	}
	out := make([][]wui.Span, min(len(old), most))
	for i := range out {
		var runs []colorRun
		src := clean(old[i])
		runs, st, depth = d.colorFrom(src, st, depth, s)
		out[i] = wordSpans(src, runs, words[i], s)
	}
	return out
}

// wordSpans 把一行 src 按颜色（runs）和改了的字（words）切开。一处改了的字切成几段颜色时底还是一块（Span.Box）。
func wordSpans(src string, runs []colorRun, words []Span, s *Style) []wui.Span {
	var out []wui.Span
	at, col, k := 0, 0, 0 // 到了第几个字节、排出来第几格、words 里第几处
	for _, r := range runs {
		for at < r.end {
			for k < len(words) && words[k].End <= at {
				k++
			}
			end, sp := r.end, wui.Span{Style: style.TextColor(r.col)}
			switch {
			case k == len(words):
			case at < words[k].Start:
				end = min(end, words[k].Start)
			default:
				end, sp.Box = min(end, words[k].End), uint32(k+1)
				sp.Style = style.Of(sp.Style, style.Background(s.DeletedWord), style.Radius(2))
			}
			if r.bold {
				sp.Style = style.Of(sp.Style, style.FontWeight(600))
			}
			if r.italic {
				sp.Style = style.Of(sp.Style, style.Italic(true))
			}
			sp.Text, col = spaced(src[at:end], col, s.tabSize())
			out, at = append(out, sp), end
		}
	}
	return out
}

// spaced 把 src 里的制表符展开成空格：src 从第 col 格排起，返回排到了第几格。
func spaced(src string, col, tab int) (string, int) {
	var b strings.Builder
	for _, r := range src {
		if r != '\t' {
			b.WriteRune(r)
			col++
			continue
		}
		n := tab - col%tab
		b.WriteString(strings.Repeat(" ", n))
		col += n
	}
	return b.String(), col
}
