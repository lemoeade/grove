package search

import "strings"

// LinePart 是一行里的一处：命中的字，和它后面到下一处（最后一处是到行尾）的字。
type LinePart struct{ Hit, After string }

// LineParts 拼到多少字节、多少处为止：压缩过的 JS 一行能有几千处，列表里也只看得见开头。
const (
	linePartsMax  = previewBefore + 2*previewAfter
	linePartsHits = 50
)

// LineParts 把同一行的几处 ms（按列排好，至少一处）的预览拼成一行：第一处前面的字，和每一处。预览各自只有命中附近的一段，
// 隔得太远的两处之间写"…"；拼到 linePartsMax 或 linePartsHits 就停，后面的几处不给。
func LineParts(ms []Match) (before string, parts []LinePart) {
	before, hit, after := ms[0].Parts()
	size := len(before)
	for i, m := range ms {
		if size += len(hit) + len(after); i+1 == len(ms) || i+1 == linePartsHits || size > linePartsMax {
			return before, append(parts, LinePart{hit, after})
		}
		pre, nextHit, nextAfter := ms[i+1].Parts()
		between := between(strings.TrimSuffix(after, "…"), strings.TrimPrefix(pre, "…"), max(0, ms[i+1].Col-m.Col-m.Span))
		size += len(between) - len(after)
		parts = append(parts, LinePart{hit, between})
		hit, after = nextHit, nextAfter
	}
	return before, parts
}

// between 是隔着 gap 字节的两处之间的字：after 是前一处后面的字，pre 是后一处前面的字，各自可能只有一截。
func between(after, pre string, gap int) string {
	switch {
	case len(after) >= gap:
		return after[:gap]
	case len(pre) >= gap:
		return pre[len(pre)-gap:]
	case gap <= previewBefore: // 预览不要行首、截断处的空白：缺的是它
		return strings.Repeat(" ", gap-len(pre)) + pre
	}
	return after + "…" + pre
}

// LineMatch 把第 line 行 text（不带换行）的 [s, e) 写成一处结果：不是搜出来的位置（语言服务器给的引用）也列成结果的样子。
// 仓库和路径由调用的填。
func LineMatch(text []byte, line, s, e int) Match {
	p, pc := preview(text, s, e)
	return Match{Line: line, Col: s, Len: e - s, Span: e - s, Preview: p, PreviewCol: pc}
}

// Parts 把一处的预览切成命中前、命中的字、命中后三段。
func (m Match) Parts() (before, hit, after string) {
	p := m.Preview
	lo := min(m.PreviewCol, len(p))
	hi := min(lo+m.Len, len(p))
	return p[:lo], p[lo:hi], p[hi:]
}
