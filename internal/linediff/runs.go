package linediff

import (
	"math"
	"strings"
	"unicode/utf8"
)

const (
	// runsMax 是两边的词数乘起来最多多大才按整段一样的配；再多（很长的一行）用 Myers，只求一样的词最多。
	runsMax = 200 * 200
	// runOpen 是一段一样的字起头要扣的（一个字算 10）：两个字以内的碎字不值得另起一段（joinChanges 也会并掉）。
	runOpen = 20
)

// wordMatches 是一行的两边 a、b（词的编号，ta 是 old 里的词）里配上的词：先去掉头尾一样的，中间挑整段一样的。
// 只求一样的词最多时，“length === 0”换成“every((i) => i.quantity === 0)”会拿“=>”去配“===”，后面没改的“=== 0”也算改了。
func wordMatches(old string, ta []Span, a, b []int32) [][2]int {
	pre, suf := sameEnds(a, b)
	a, b = a[pre:len(a)-suf], b[pre:len(b)-suf]
	var mid [][2]int
	if len(a)*len(b) <= runsMax {
		mid = runs(a, b, func(i int) int32 {
			t := ta[pre+i]
			if s := old[t.Start:t.End]; strings.TrimSpace(s) != "" {
				return int32(10 * utf8.RuneCountInString(s))
			}
			return 1
		})
	} else {
		mid, _ = myers(a, b, wordDiffMax)
	}
	return withEnds(mid, pre, suf, pre+len(a), pre+len(b))
}

// runs 是 a、b 里配上的位置（按顺序）：配上的词的分量（weight）加起来最多，每段连着的扣一次 runOpen。
func runs(a, b []int32, weight func(i int) int32) [][2]int {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return nil
	}
	// in[i*w+j] 是 a[:i]、b[:j] 以 a[i-1]、b[j-1] 配上收尾的最好的分，out 是不以配上收尾的
	w := m + 1
	in, out := make([]int32, (n+1)*w), make([]int32, (n+1)*w)
	for i := range in {
		in[i] = math.MinInt32 / 2
	}
	for i := 1; i <= n; i++ {
		wi := weight(i - 1)
		for j := 1; j <= m; j++ {
			at := i*w + j
			if a[i-1] == b[j-1] {
				in[at] = wi + max(in[at-w-1], out[at-w-1]-runOpen)
			}
			out[at] = max(in[at-w], out[at-w], in[at-1], out[at-1])
		}
	}
	var ps [][2]int
	for i, j, matched := n, m, in[n*w+m] > out[n*w+m]; i > 0 && j > 0; {
		at := i*w + j
		if matched {
			i, j = i-1, j-1
			ps = append(ps, [2]int{i, j})
			matched = in[at-w-1] >= out[at-w-1]-runOpen
			continue
		}
		switch out[at] {
		case out[at-w]:
			i--
		case out[at-1]:
			j--
		case in[at-w]:
			i, matched = i-1, true
		default:
			j, matched = j-1, true
		}
	}
	for x, y := 0, len(ps)-1; x < y; x, y = x+1, y-1 {
		ps[x], ps[y] = ps[y], ps[x]
	}
	return ps
}
