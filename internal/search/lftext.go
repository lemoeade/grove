package search

import (
	"bytes"
	"slices"
	"sort"
)

// wantsCR 是表达式自己要配 \r（找 \r\n 的文件）：照原文配，不管编辑器里怎么看。
func (m *Matcher) wantsCR() bool {
	return slices.ContainsFunc(m.must, func(n needle) bool { return bytes.IndexByte(n.text, '\r') >= 0 })
}

// breaks 是 data 把单独的 \r 写成 \n（一样长，位置不变；没有就是 data 自己）：编辑器把它也当换行，
// 行号、^、$ 要和那边对得上。
func (m *Matcher) breaks(data []byte) []byte {
	if m.wantsCR() {
		return data
	}
	out, cloned := data, false
	for i := 0; ; i++ {
		j := bytes.IndexByte(data[i:], '\r')
		if j < 0 {
			return out
		}
		if i += j; i+1 < len(data) && data[i+1] == '\n' {
			continue
		}
		if !cloned {
			out, cloned = bytes.Clone(data), true
		}
		out[i] = '\n'
	}
}

// lfText 是一段文字把 \r\n 写成 \n 的样子，正则在它上面配，和编辑器里一样（缓冲区只有 \n）。直接配原文的话，
// . 和 [^x] 会把行尾的 \r 吃进匹配（换掉时那一行的 \r\n 就成了 \n），$ 又配不上 \r 前面。
type lfText struct {
	text []byte
	cr   []int // 去掉的每个 \r 后面那个 \n 在 text 里的位置
}

// lf 是 data（breaks 过的）的 lfText；没有 \r\n、或者 wantsCR 的照原文。
func (m *Matcher) lf(data []byte) lfText {
	if !bytes.Contains(data, []byte("\r\n")) || m.wantsCR() {
		return lfText{text: data}
	}
	t := lfText{text: make([]byte, 0, len(data))}
	for {
		line, rest, ok := bytes.Cut(data, []byte("\r\n"))
		t.text = append(t.text, line...)
		if !ok {
			return t
		}
		t.cr = append(t.cr, len(t.text))
		t.text = append(t.text, '\n')
		data = rest
	}
}

// raw 是 text 里的位置 i 在原文里的位置；i 是一个 \n 时是它前面的 \r。
func (t lfText) raw(i int) int { return i + sort.SearchInts(t.cr, i) }

// of 是原文里的位置 i 在 text 里的位置。
func (t lfText) of(i int) int {
	return i - sort.Search(len(t.cr), func(k int) bool { return t.cr[k]+k >= i }) // 第 k 个 \r 在原文的 cr[k]+k
}

// rawLoc 把一次匹配各组的起止（text 里的，没参与的是负的）换成原文里的，再加上 from。
func (t lfText) rawLoc(loc []int, from int) {
	for i, p := range loc {
		if p >= 0 {
			loc[i] = from + t.raw(p)
		}
	}
}
