package linediff

import (
	"slices"
	"unicode"
)

// 一处改动里两边的行怎么对着放：像的两行对在一起（插了一行时后面的不错开一行比），剩下的按先后凑对，省得一大片空着。
// 暂存选中的行（app/lines.go）照同样的对法，所以只看这一处的两边是哪几行，和文件的别处、怎么比（trim）都没关系。

const (
	// pairMax 是一处改动两边行数的乘积最多多大才细比；再大（整段重写）就按先后凑对。
	pairMax = 64 * 64
	// pairLen 是比两行像不像时最多看多少个字：再长的行开头这些已经够了。
	pairLen = 200
	// pairGain 是不像的两行凑成一对值几个字：挤紧一点好看，可是比不过后面有一对真像的。
	pairGain = 4
)

// PairRows 把一处改动的两边 old、new 排成并排的行，行号从 0 起：两边都有的是 Changed，一边空着的是 Deleted、Added。
func PairRows(old, new []string) []Row { return appendPairs(nil, 0, 0, old, new) }

// appendPairs 和 PairRows 一样，接在 rows 后面，两边的行号从 i、j 起。
func appendPairs(rows []Row, i, j int, old, new []string) []Row {
	d, a := len(old), len(new)
	var best []int32 // best[x*(a+1)+y] 是 old[x:]、new[y:] 最多值多少
	var value []int32
	if d > 0 && a > 0 && d*a > 1 && d*a <= pairMax {
		best, value = pairing(old, new)
	}
	x, y := 0, 0
	for x < d || y < a {
		both, gone := x < d && y < a, x < d
		if both && best != nil {
			at := x*(a+1) + y
			both = best[at] == best[at+a+2]+value[x*a+y] // 一样值就凑：空着的排在后面
			gone = best[at] == best[at+a+1]
		}
		switch {
		case both:
			rows = append(rows, Row{Kind: Changed, Old: i + x, New: j + y})
			x, y = x+1, y+1
		case gone:
			rows = append(rows, Row{Kind: Deleted, Old: i + x, New: -1})
			x++
		default:
			rows = append(rows, Row{Kind: Added, Old: -1, New: j + y})
			y++
		}
	}
	return rows
}

// pairing 算 appendPairs 要的两张表：value[x*a+y] 是 old[x] 和 new[y] 凑成一对值多少，best 见上。
func pairing(old, new []string) (best, value []int32) {
	d, a := len(old), len(new)
	go0, gn0 := grams(old), grams(new)
	value = make([]int32, d*a)
	best = make([]int32, (d+1)*(a+1))
	for x := d - 1; x >= 0; x-- {
		for y := a - 1; y >= 0; y-- {
			v := int32(pairGain + alike(go0[x], gn0[y]))
			value[x*a+y] = v
			at := x*(a+1) + y
			best[at] = max(best[at+a+2]+v, best[at+a+1], best[at+1])
		}
	}
	return best, value
}

// grams 是每行里挨着的两个字（空白不算，开头、结尾也算一个字），排好序：改了名字、加了参数的行大部分还是一样的。
func grams(lines []string) [][]uint32 {
	out := make([][]uint32, len(lines))
	for i, s := range lines {
		g := make([]uint32, 0, min(len(s), pairLen)+1)
		last, n := uint32(0), 0
		for _, r := range s {
			if unicode.IsSpace(r) {
				continue
			}
			if n++; n > pairLen {
				break
			}
			g = append(g, last<<16^uint32(r))
			last = uint32(r)
		}
		if n > 0 {
			g = append(g, last<<16)
		}
		slices.Sort(g)
		out[i] = g
	}
	return out
}

// alike 是两行有多少个一样的字：一样的不到一半是碰巧，算 0。
func alike(a, b []uint32) int {
	if 3*min(len(a), len(b)) < max(len(a), len(b)) { // 短的全都一样也不到一半
		return 0
	}
	n, i, j := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			n, i, j = n+1, i+1, j+1
		case a[i] < b[j]:
			i++
		default:
			j++
		}
	}
	if 4*n < len(a)+len(b) {
		return 0
	}
	return n
}
