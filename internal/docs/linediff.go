package docs

import (
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// LineEdits 是把 old 改成 new 要动的地方（按行的 Myers：先去掉头尾相同的行，再比中间；几行换几行时一行一处，
// 每处再收窄到头尾不同的那几个字，narrow），偏移按 old 算，给 Buf.Edit 一步套上（一步撤销）。没动的行、改了的行里
// 没动的字原样留着，光标、折叠、滚动就跟着留着（外部格式化用）。
func LineEdits(old, new string) []text.Edit {
	a, b := splitLines(old), splitLines(new)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	off := make([]int, len(a)+1) // off[i] 是 old 里第 i 行开头的偏移
	for i, l := range a {
		off[i+1] = off[i] + len(l)
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(ma) == 0 && len(mb) == 0 {
		return nil
	}
	pairs, ok := linediff.Myers(ma, mb)
	if !ok {
		return []text.Edit{narrow(old, text.Edit{Start: off[pre], End: off[len(a)-suf], Text: strings.Join(mb, "")})}
	}
	var edits []text.Edit
	i, j := 0, 0
	flush := func(ti, tj int) {
		switch {
		case ti-i == tj-j: // 几行换几行（重新缩进、对齐）：一行一处，光标留在自己那一行
			for k := range ti - i {
				if ma[i+k] != mb[j+k] {
					edits = append(edits, narrow(old, text.Edit{Start: off[pre+i+k], End: off[pre+i+k+1], Text: mb[j+k]}))
				}
			}
		case i < ti || j < tj:
			edits = append(edits, narrow(old, text.Edit{Start: off[pre+i], End: off[pre+ti], Text: strings.Join(mb[j:tj], "")}))
		}
	}
	for _, p := range pairs {
		flush(p[0], p[1])
		i, j = p[0]+1, p[1]+1
	}
	flush(len(ma), len(mb))
	return edits
}

// narrow 把整行的改动 e（old 上的偏移）收窄：去掉换下的和换上的头尾相同的字节，退到 UTF-8 字符的开头。
// 光标在改了的行里、不在改了的那几个字上时，就不会被挤到下一行开头。
func narrow(old string, e text.Edit) text.Edit {
	o, n := old[e.Start:e.End], e.Text
	p := 0
	for p < len(o) && p < len(n) && o[p] == n[p] {
		p++
	}
	for p > 0 && (p < len(o) && !utf8.RuneStart(o[p]) || p < len(n) && !utf8.RuneStart(n[p])) {
		p--
	}
	s := 0
	for s < len(o)-p && s < len(n)-p && o[len(o)-1-s] == n[len(n)-1-s] {
		s++
	}
	for s > 0 && (!utf8.RuneStart(o[len(o)-s]) || !utf8.RuneStart(n[len(n)-s])) {
		s--
	}
	return text.Edit{Start: e.Start + p, End: e.End - s, Text: n[p : len(n)-s]}
}

// splitLines 按 \n 切行，每行带着自己的 \n（最后一行没有就没有）。
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	out := make([]string, 0, strings.Count(s, "\n")+1)
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}
