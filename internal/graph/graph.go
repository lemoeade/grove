// Package graph 给右栏历史算提交图：每个提交的节点在哪条泳道、这一行到下一行之间有哪些线。
//
// 提交按显示顺序一个个喂进来（git log --date-order：父提交总排在它所有的子提交后面），只往前算，
// 状态全在 Lanes 里——分页读历史时下一页拿上一页的 Lanes 接着喂，和一次喂完结果一样。
//
// 画法的约定：一行的上半截（行顶到节点）全是竖线，所有的弯都在下半截（节点到行底）。
// 所以好几条泳道等同一个提交时（它有好几个子提交），汇入的弯得画在上一行：Next 发现时回头改上一行的 Edges。
//
// 开着"所有分支"时 HEAD 上面可能有别的分支更新的提交：Reserve 把泳道 0 留给 HEAD，当前分支的第一父链总在最左边。
package graph

import "math/bits"

// edgeSlabCap 是每块边竞技场的容量（32 KB），整页提交共用，避免每行反复扩容。
const edgeSlabCap = 2048

// Edge 是一行到下一行之间的一条线：从这一行的 From 泳道到下一行的 To 泳道；From == To 是直着穿过去的。
type Edge struct{ From, To int }

// Row 是一行的图。
type Row struct {
	Lane  int    // 节点在哪条泳道
	Edges []Edge // 这一行到下一行之间所有的线（含穿过去的），按 From、To 排
}

// Width 是这一行用到几条泳道（节点和线里最大的泳道号 + 1）。
func (r Row) Width() int {
	w := r.Lane + 1
	for _, e := range r.Edges {
		w = max(w, e.From+1, e.To+1)
	}
	return w
}

// laneSlot 记录非预留泳道里等待同一个哈希的最小泳道号和条数。
type laneSlot struct {
	first int
	count int
}

// Lanes 是算到一半的状态：每条泳道正在等哪个提交（"" 是空位），和上一行的线。零值就能用。
type Lanes struct {
	active   []string
	prev     []Edge              // 上一次 Next 返回的 Edges（同一块底层数组）：汇入时改它
	reserved string              // Reserve 给泳道 0 留着的提交，还没来；来了就清掉
	slab     []Edge              // 按块分配的边切片竞技场
	occ      uint64              // 泳道 0..63 的占用位图（active[i] != "" 则置 1）
	byHash   map[string]laneSlot // 泳道超过 8 条时按需建立的非预留哈希索引
}

// Reserve 把泳道 0 留给 hash（HEAD）：在它来之前，泳道 0 上没有节点、也没有穿过去的线，free 不把它给别的分支；
// 别的提交的父提交是它也不连进泳道 0，各自在自己的泳道上等，到它那一行再汇入（和平常好几条泳道等同一个提交一样）。
// 它来了就放在泳道 0，之后和没留过一样。要在喂第一个提交之前调；留着的状态在 Lanes 里，分页接着喂也算数。
// hash 一直没来（不在读到的范围里）泳道 0 就一直空着，别的分支从泳道 1 起。
func (l *Lanes) Reserve(hash string) {
	if hash == "" || len(l.active) > 0 {
		return
	}
	l.active, l.reserved, l.occ = []string{hash}, hash, 1
}

// Next 算下一个提交那一行。
//
//   - 节点放在第一条等着 hash 的泳道；没有泳道等它（分支的顶）就放第一个空位，没有空位就加一条。
//     别的也在等 hash 的泳道在上一行弯过来汇入——改的是上一次返回的 Row.Edges 的元素，调用方存的那份跟着变——然后空出来。
//   - 第一个父提交接着用节点这条泳道；左边已经有泳道在等它就弯过去、空出这条
//     （右边的泳道在等就不管，两条一起等到父提交那一行再汇入左边这条，主线不往右跳）。
//   - 别的父提交（合并进来的）有泳道在等就连过去，没有就占第一个空位（或加一条）。
//   - 别的泳道直着穿过去。末尾的空位裁掉，中间的留着给后面的分支用。
//
// 父提交一直没出现（还没读到，或不在读的范围里）的泳道就一直等着，线画到最后一行底下。
func (l *Lanes) Next(hash string, parents []string) Row {
	// 单线直连快路径：单泳道、无预留、恰好一个非空父提交。
	if len(l.active) == 1 && l.reserved == "" && l.byHash == nil && len(parents) == 1 && parents[0] != "" && l.active[0] == hash {
		l.active[0] = parents[0]
		if cap(l.slab)-len(l.slab) < 1 {
			l.slab = make([]Edge, 0, edgeSlabCap)
		}
		start := len(l.slab)
		l.slab = l.slab[:start+1]
		l.slab[start] = Edge{0, 0}
		edges := l.slab[start : start+1 : start+1]
		l.prev = edges
		return Row{Lane: 0, Edges: edges}
	}

	lane := l.takeLane(hash)

	// 单父/无父时最多一条 From == lane 的边（to1），避免清零栈数组和排序；多父合并才用栈缓冲。
	to1 := -1
	var tos []int
	var tosBuf [8]int
	opened1 := -1
	var openedExtra []int
	var openedBuf [8]int

	if len(parents) == 1 {
		p0 := parents[0]
		if k, ok := l.bindFirstParent(lane, p0); ok {
			to1 = k
		} else if p0 != "" {
			to1 = lane
		}
	} else if len(parents) > 1 {
		tos = tosBuf[:0]
		openedExtra = openedBuf[:0]
		if k, ok := l.bindFirstParent(lane, parents[0]); ok {
			tos = append(tos, k)
		}
		for _, p := range parents[1:] {
			k := l.find(p)
			if k < 0 {
				k = l.free()
				l.setNewSlot(k, p)
				if opened1 < 0 {
					opened1 = k
				} else {
					openedExtra = append(openedExtra, k)
				}
			}
			tos = append(tos, k)
		}
		// 节点自己这条泳道若有非新开、非预留的直穿线，并入 From == lane 一起排序去重。
		if l.active[lane] != "" && !inOpened(lane, opened1, openedExtra) && !l.held(lane) {
			tos = append(tos, lane)
		}
		tos = sortDedupInts(tos)
	}

	// 0..63 号泳道里除节点、预留 0 和本次新开泳道外的直穿位图。
	pass := l.occ
	if l.reserved != "" {
		pass &^= 1
	}
	if lane < 64 {
		pass &^= uint64(1) << uint(lane)
	}
	if opened1 >= 0 {
		if opened1 < 64 {
			pass &^= uint64(1) << uint(opened1)
		}
		for _, o := range openedExtra {
			if o < 64 {
				pass &^= uint64(1) << uint(o)
			}
		}
	}

	nodeEdges := len(tos)
	if to1 >= 0 {
		nodeEdges = 1
	}
	need := nodeEdges + bits.OnesCount64(pass)
	if len(l.active) > 64 {
		need += len(l.active) - 64
	}
	var edges []Edge
	if need > 0 {
		if cap(l.slab)-len(l.slab) < need {
			l.slab = make([]Edge, 0, max(edgeSlabCap, need))
		}
		start := len(l.slab)
		dst := l.slab[start : start+need]
		w := 0

		// 第一段：j < lane 的直穿线 {j, j}
		var lo uint64
		if lane < 64 {
			lo = pass & ((uint64(1) << uint(lane)) - 1)
		} else {
			lo = pass
		}
		for lo != 0 {
			j := bits.TrailingZeros64(lo)
			dst[w] = Edge{j, j}
			w++
			lo &= lo - 1
		}
		if len(l.active) > 64 && lane > 64 {
			for j := 64; j < lane; j++ {
				if l.active[j] != "" && (opened1 < 0 || !inOpened(j, opened1, openedExtra)) {
					dst[w] = Edge{j, j}
					w++
				}
			}
		}

		// 第二段：所有 From == lane 的线（已按 To 升序去重）
		if to1 >= 0 {
			dst[w] = Edge{lane, to1}
			w++
		} else {
			for _, to := range tos {
				dst[w] = Edge{lane, to}
				w++
			}
		}

		// 第三段：j > lane 的直穿线 {j, j}
		if lane < 63 {
			hi := pass &^ ((uint64(1) << uint(lane+1)) - 1)
			for hi != 0 {
				j := bits.TrailingZeros64(hi)
				dst[w] = Edge{j, j}
				w++
				hi &= hi - 1
			}
		}
		if len(l.active) > 64 {
			for j := max(64, lane+1); j < len(l.active); j++ {
				if l.active[j] != "" && (opened1 < 0 || !inOpened(j, opened1, openedExtra)) {
					dst[w] = Edge{j, j}
					w++
				}
			}
		}

		l.slab = l.slab[:start+w]
		if w > 0 {
			edges = dst[:w:w]
		}
	}

	// 裁掉末尾的空位，中间的空位留给后续分支复用。
	if len(l.active) <= 64 {
		if l.occ == 0 {
			l.active = l.active[:0]
		} else {
			l.active = l.active[:64-bits.LeadingZeros64(l.occ)]
		}
	} else {
		for len(l.active) > 0 && l.active[len(l.active)-1] == "" {
			l.active = l.active[:len(l.active)-1]
		}
	}
	if l.byHash == nil && len(l.active) > 8 {
		l.buildIndex()
	}
	l.prev = edges
	return Row{Lane: lane, Edges: edges}
}

func inOpened(j, opened1 int, openedExtra []int) bool {
	if j == opened1 {
		return true
	}
	for _, o := range openedExtra {
		if o == j {
			return true
		}
	}
	return false
}

// bindFirstParent 处理第一个父提交 p0：若左边已有非预留泳道 k < lane 在等 p0，返回 (k, true) 表示弯过去；
// 否则把 p0 放进 lane（利用一次 byHash 查找同时完成判断与写入）。
func (l *Lanes) bindFirstParent(lane int, p0 string) (int, bool) {
	if l.byHash != nil {
		if slot, ok := l.byHash[p0]; ok {
			if slot.first < lane {
				return slot.first, true
			}
			l.active[lane] = p0
			if lane < 64 {
				l.occ |= uint64(1) << uint(lane)
			}
			if lane < slot.first {
				slot.first = lane
			}
			slot.count++
			l.byHash[p0] = slot
			return -1, false
		}
		l.setNewSlot(lane, p0)
		return -1, false
	}
	for i := 0; i < lane; i++ {
		if l.active[i] == p0 && !l.held(i) {
			return i, true
		}
	}
	l.active[lane] = p0
	if p0 != "" && lane < 64 {
		l.occ |= uint64(1) << uint(lane)
	}
	return -1, false
}

// takeLane 找出 hash 落入的主泳道，将其他等待同一个 hash 的泳道在上一行汇入并清空，
// 若兑现了 Reserve 则同时清掉预留标记。
func (l *Lanes) takeLane(hash string) int {
	if l.reserved != "" && hash == l.reserved {
		// 留着的泳道 0 兑现了：其它也在等 hash 的泳道全部在上一行汇入泳道 0。
		if l.byHash != nil {
			if slot, ok := l.byHash[hash]; ok {
				l.convergePrev(0, hash)
				l.clearMatches(slot.first, hash, slot.count)
				delete(l.byHash, hash)
			}
		} else {
			firstDup := -1
			for i := 1; i < len(l.active); i++ {
				if l.active[i] == hash {
					firstDup = i
					break
				}
			}
			if firstDup >= 0 {
				l.convergePrev(0, hash)
				l.clearMatches(firstDup, hash, -1)
			}
		}
		l.active[0] = ""
		l.occ &^= 1
		l.reserved = ""
		return 0
	}

	if l.byHash != nil && hash != "" {
		slot, ok := l.byHash[hash]
		if !ok {
			return l.free()
		}
		lane := slot.first
		if slot.count > 1 {
			l.convergePrev(lane, hash)
			l.clearMatches(lane+1, hash, slot.count-1)
		}
		l.active[lane] = ""
		if lane < 64 {
			l.occ &^= uint64(1) << uint(lane)
		}
		delete(l.byHash, hash)
		return lane
	}

	lane := -1
	firstDup := -1
	for i, h := range l.active {
		if h != hash {
			continue
		}
		if lane < 0 {
			lane = i
			continue
		}
		firstDup = i
		break
	}
	if lane < 0 {
		return l.free()
	}
	if firstDup >= 0 {
		l.convergePrev(lane, hash)
		l.clearMatches(firstDup, hash, -1)
	}
	l.active[lane] = ""
	if lane < 64 {
		l.occ &^= uint64(1) << uint(lane)
	}
	return lane
}

// convergePrev 一趟把上一行所有连向汇入泳道（> lane 且在等 hash）的边改成连向 lane。
func (l *Lanes) convergePrev(lane int, hash string) {
	for k := range l.prev {
		if to := l.prev[k].To; to > lane && to < len(l.active) && l.active[to] == hash {
			l.prev[k].To = lane
		}
	}
}

// clearMatches 从 start 起清空等待 hash 的泳道；rem > 0 时清满 rem 个即提前停止。
func (l *Lanes) clearMatches(start int, hash string, rem int) {
	for i := start; i < len(l.active); i++ {
		if l.active[i] == hash {
			l.active[i] = ""
			if i < 64 {
				l.occ &^= uint64(1) << uint(i)
			}
			if rem > 0 {
				rem--
				if rem == 0 {
					return
				}
			}
		}
	}
}

// setNewSlot 把空位 i 设为等待此前不在 byHash 中的 hash，省去重复查找。
func (l *Lanes) setNewSlot(i int, hash string) {
	l.active[i] = hash
	if hash == "" {
		return
	}
	if i < 64 {
		l.occ |= uint64(1) << uint(i)
	}
	if l.byHash != nil {
		l.byHash[hash] = laneSlot{first: i, count: 1}
	}
}

// buildIndex 在泳道数较多时按需建立非预留泳道的哈希索引。
func (l *Lanes) buildIndex() {
	m := make(map[string]laneSlot, len(l.active)*2)
	for i, h := range l.active {
		if h == "" || l.held(i) {
			continue
		}
		if slot, ok := m[h]; ok {
			slot.count++
			m[h] = slot
		} else {
			m[h] = laneSlot{first: i, count: 1}
		}
	}
	l.byHash = m
}

// sortDedupInts 原地对极短的泳道列表排序并去重（常见长度为 0..2）。
func sortDedupInts(s []int) []int {
	n := len(s)
	if n <= 1 {
		return s
	}
	if n == 2 {
		if s[0] > s[1] {
			s[0], s[1] = s[1], s[0]
		} else if s[0] == s[1] {
			return s[:1]
		}
		return s
	}
	for i := 1; i < n; i++ {
		v := s[i]
		j := i - 1
		for j >= 0 && s[j] > v {
			s[j+1] = s[j]
			j--
		}
		s[j+1] = v
	}
	out := 1
	for i := 1; i < n; i++ {
		if s[i] != s[out-1] {
			s[out] = s[i]
			out++
		}
	}
	return s[:out]
}

// find 返回在等 hash 的第一条泳道，没有是 -1。留着还没兑现的泳道 0 不算（它不是真的线）。
func (l *Lanes) find(hash string) int {
	if l.byHash != nil {
		if slot, ok := l.byHash[hash]; ok {
			return slot.first
		}
		return -1
	}
	for i, h := range l.active {
		if h == hash && !l.held(i) {
			return i
		}
	}
	return -1
}

// held 是泳道 i 是 Reserve 留着、还没兑现的泳道 0。
func (l *Lanes) held(i int) bool { return i == 0 && l.reserved != "" }

// free 返回第一个空位，没有就加一条。
func (l *Lanes) free() int {
	if ^l.occ != 0 {
		i := bits.TrailingZeros64(^l.occ)
		if i < len(l.active) {
			return i
		}
		l.active = append(l.active, "")
		return i
	}
	for i := 64; i < len(l.active); i++ {
		if l.active[i] == "" {
			return i
		}
	}
	l.active = append(l.active, "")
	return len(l.active) - 1
}
