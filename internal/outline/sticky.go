package outline

import "sort"

// StickyMax 是粘性滚动最多吸几行。
const StickyMax = 5

// Sticky 是粘性滚动吸在编辑器顶上的那几个符号（在 Flat 里的下标，从外到内）。rowLine(k) 是编辑器从上往下第 k 行
// 显示的是文件的第几行（0 是最上面那行，折叠藏着的行不算）；folded 是折叠着的符号头所在的行，折着的不吸。
//
// 一行一行往下定：第 k 行吸的是包着 rowLine(k)（头在它之前、End 在它之后）、又在第 k-1 行那个符号里面的符号中最外层的一个，
// 没有就停；最多 max 行，多的是更里层的，不要。包不包按行号算，不按 Parent：Go 的方法挂在类型下面，但不在类型的 {} 里。
func (t *Tree) Sticky(rowLine func(row int) int, maxCount int, folded map[int]bool) []int {
	if t == nil || maxCount <= 0 || len(t.Flat) == 0 {
		return nil
	}
	end := func(f *Flat) int {
		if folded[f.Line] {
			return f.Line + 1
		}
		return f.End
	}
	// Build 建好的树有按 (Line, Depth, idx) 排好序的索引和前缀最大 End：最多单趟扫过、跳过所有已结束的符号。
	if len(t.byLine) == len(t.Flat) {
		var chain []int
		start := 0
		for len(chain) < maxCount {
			l := rowLine(len(chain))
			// 二分跳过 prefixMaxEnd <= l 的前缀（那些符号都在 l 或之前结束了）
			lo := start + sort.Search(len(t.byLine)-start, func(k int) bool {
				return t.prefixMaxEnd[start+k] > l
			})
			var outer *Flat
			outerEnd := 0
			if n := len(chain); n > 0 {
				outer = &t.Flat[chain[n-1]]
				outerEnd = end(outer)
			}
			pickPos := -1
			for j := lo; j < len(t.byLine); j++ {
				idx := t.byLine[j]
				f := &t.Flat[idx]
				if f.Line >= l {
					break
				}
				fe := end(f)
				if fe <= l {
					continue
				}
				if outer != nil {
					if f.Line < outer.Line || f.Line == outer.Line && f.Depth <= outer.Depth || fe > outerEnd {
						continue
					}
				}
				pickPos = j
				break
			}
			if pickPos < 0 {
				break
			}
			chain = append(chain, t.byLine[pickPos])
			start = pickPos + 1
		}
		return chain
	}
	var chain []int
	for len(chain) < maxCount {
		l := rowLine(len(chain))
		pick := -1
		for i := range t.Flat {
			f := &t.Flat[i]
			if f.Line >= l || end(f) <= l {
				continue
			}
			if n := len(chain); n > 0 {
				o := &t.Flat[chain[n-1]]
				if i == chain[n-1] || f.Line < o.Line || f.Line == o.Line && f.Depth <= o.Depth || end(f) > end(o) {
					continue
				}
			}
			if pick < 0 || f.Line < t.Flat[pick].Line || f.Line == t.Flat[pick].Line && f.Depth < t.Flat[pick].Depth {
				pick = i
			}
		}
		if pick < 0 {
			break
		}
		chain = append(chain, pick)
	}
	return chain
}

// Scope 是包着第 line 行的最里层的符号在 Flat 里的下标（头在 line 之前、End 在它之后），没有为 -1。
// Diff 的折叠条用它写藏着的行之后那段在哪个函数里（像 GitHub 块头 @@ 后面的那段）；头就是 line 那行的不算（它自己看得见）。
func (t *Tree) Scope(line int) int {
	if t == nil || len(t.Flat) == 0 {
		return -1
	}
	if len(t.byLine) == len(t.Flat) {
		// byLine 按 (Line, Depth, idx) 升序：找到第一个 Line >= line 的位置往前找，同 (Line, Depth) 时取最先出现的 idx。
		hi := sort.Search(len(t.byLine), func(k int) bool {
			return t.Flat[t.byLine[k]].Line >= line
		})
		best := -1
		for j := hi - 1; j >= 0 && t.prefixMaxEnd[j] > line; j-- {
			idx := t.byLine[j]
			f := &t.Flat[idx]
			if best >= 0 && (f.Line < t.Flat[best].Line || f.Depth < t.Flat[best].Depth) {
				break
			}
			if f.End > line {
				best = idx
			}
		}
		return best
	}
	best := -1
	for i := range t.Flat {
		f := &t.Flat[i]
		if f.Line >= line || f.End <= line {
			continue
		}
		if b := &t.Flat[max(best, 0)]; best < 0 || f.Line > b.Line || f.Line == b.Line && f.Depth > b.Depth {
			best = i
		}
	}
	return best
}
