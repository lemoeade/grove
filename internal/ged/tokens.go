package ged

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// 分词状态：每行开头的状态（块注释、多行字符串跨行）和括号层数，从头一行行往下算，算过的留着；
// 编辑时按同步收敛（syncEditTokens）只重分改动的行并向下传播最多 maxTokProp 行，状态合流即停止，
// 后面的状态与括号层数整段保留。画的时候一帧最多同步算 tokBudget：跳到大文件末尾时这一帧先按没高亮画
// （排好的字不留），下一帧接着算，算到了再按高亮重排——不卡住那一帧。

// tokBudget 是一帧里画的时候同步分词最多花多久。
const tokBudget = 4 * time.Millisecond

// tokStep 是分多少行看一次表。
const tokStep = 256

// maxTokProp 是增量分词在编辑边界之后最多向下传播多少行等待状态收敛。
const maxTokProp = 64

type tokState struct {
	states    [2][]uint64 // 每行开头的分词状态
	depths    [2][]int32  // 每行开头括号套了几层（和 states 一起算、一起更新）
	toks      []editor.Token
	until     time.Time // 这一帧分词算到什么时候为止（paint 开头定）
	behind    bool      // 这一帧有行没分到：画完再要一帧
	linesVer  uint64    // 内容每次变更自增（校验 guides / fold.canCache / brkMemo 等缓存）
	unitVer   uint64    // 整篇换内容、换语言或修改前 2001 行时自增（校验 guides.unitMemo）
	refoldVer uint64    // 每次 refold 自增（校验 rulerRuns 缓存）
}

// bracketTable 预计算当前语言的单字节 ASCII 开闭括号查表，避免在分词循环里逐行重建。
type bracketTable struct {
	open, close [128]bool
	any         bool
}

// bracketTbl 为当前语言构建单字节 ASCII 括号查表。
func (d *diffLayer) bracketTbl() bracketTable {
	var bt bracketTable
	for _, b := range d.brackets() {
		if len(b.Open) == 1 && len(b.Close) == 1 && b.Open[0] < 128 && b.Close[0] < 128 {
			bt.open[b.Open[0]], bt.close[b.Close[0]], bt.any = true, true, true
		}
	}
	return bt
}

// walkBracketsWith 用预建好的括号表从 depth 层起扫一遍 src 里算数的括号，每个调 fn(在哪、第几层)，返回走完是几层。
// 左括号的层是进去之前的，右括号是出来之后的（一对一样）；多出来的右括号不让层数变负。
func walkBracketsWith(bt *bracketTable, src string, toks []editor.Token, depth int, fn func(off, level int)) int {
	if !bt.any {
		return depth
	}
	at, ti := 0, 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c >= 128 || !bt.open[c] && !bt.close[c] {
			continue
		}
		for ti < len(toks) && toks[ti].End <= i {
			at = toks[ti].End
			ti++
		}
		if ti < len(toks) && i >= at && !codeToken(toks[ti].Kind) {
			continue
		}
		if bt.open[c] {
			if fn != nil {
				fn(i, depth)
			}
			depth++
		} else {
			depth = max(0, depth-1)
			if fn != nil {
				fn(i, depth)
			}
		}
	}
	return depth
}

// walkBrackets 从 depth 层起走一遍 src 里算数的括号（单个字节的那几种），每个调 fn(在哪、第几层)，返回走完是几层。
func (d *diffLayer) walkBrackets(src string, toks []editor.Token, depth int, fn func(off, level int)) int {
	bt := d.bracketTbl()
	return walkBracketsWith(&bt, src, toks, depth, fn)
}

// stateAt 是第 line 行开头的分词状态：没算到就同步算到。
func (d *diffLayer) stateAt(side, line int) uint64 {
	if d.lang == nil || d.lang.Tokenizer == nil {
		return 0
	}
	d.tokenize(side, line, time.Time{})
	return d.states[side][line]
}

// depthAt 是第 line 行开头括号套了几层。
func (d *diffLayer) depthAt(side, line int) int {
	if d.lang == nil || d.lang.Tokenizer == nil {
		return 0
	}
	d.tokenize(side, line, time.Time{})
	return int(d.depths[side][line])
}

// stateNow 同 stateAt，但只花这一帧剩下的预算：没算到 ok 为 false（先不高亮画，别留排好的字），记下这一帧要再来一帧。
func (d *diffLayer) stateNow(side, line int) (st uint64, depth int, ok bool) {
	if d.lang == nil || d.lang.Tokenizer == nil {
		return 0, 0, true
	}
	if line >= len(d.states[side]) && !d.tokenize(side, line, d.until) {
		d.behind = true
		return 0, 0, false
	}
	return d.states[side][line], int(d.depths[side][line]), true
}

// tokenize 往下算到第 line 行；until 不为零时过了那个时候就停，返回算到了没有。
func (d *diffLayer) tokenize(side, line int, until time.Time) bool {
	st, dp := d.states[side], d.depths[side]
	if len(st) == 0 {
		st, dp = append(st, 0), append(dp[:0], 0)
	}
	line = min(line, len(d.lines[side]))
	if len(st) > line {
		d.states[side], d.depths[side] = st, dp
		return true
	}
	bt := d.bracketTbl()
	for n := 0; len(st) <= line; n++ {
		if !until.IsZero() && n%tokStep == 0 && time.Now().After(until) { // 一开头也看：这一帧用完了就一行都不算
			break
		}
		i := len(st) - 1
		var next uint64
		src := clean(d.lines[side][i])
		d.toks, next = d.lang.Tokenizer.Tokenize(src, st[i], d.toks[:0])
		st = append(st, next)
		dp = append(dp, int32(walkBracketsWith(&bt, src, d.toks, int(dp[i]), nil)))
	}
	d.states[side], d.depths[side] = st, dp
	return len(st) > line
}

// syncEditTokens 在 side 那边 [at, at+del) 换成 [at, at+add) 后增量同步分词状态与括号层数：
// 从 (states[at], depths[at]) 重分改动的行，若状态与括号层数与编辑边界之后原有值收敛（或最多向下传播
// maxTokProp 行后收敛），保留下方所有已算状态并返回 (true, dirtyEnd)，其中 [at, dirtyEnd) 为新坐标下
// 实际需要作废缓存的行区间；未收敛时回退截断并返回 (false, at)。
func (d *diffLayer) syncEditTokens(side, at, del, add int) (converged bool, dirtyEnd int) {
	lines := d.lines[side]
	if d.lang == nil || d.lang.Tokenizer == nil {
		return true, at + add
	}
	oldSt, oldDp := d.states[side], d.depths[side]
	oldLen := len(oldSt)
	if oldLen <= at {
		// 编辑点本身都还没分到：下方也不存在已高亮的缓存
		return false, at
	}
	if oldLen <= at+del {
		// 之前只分到编辑区间内部（常见于编辑文件末尾最后一行）：截到 at+1，若编辑后已到文件尾则视为收敛
		if oldLen > at+1 {
			d.states[side] = oldSt[:at+1]
			d.depths[side] = oldDp[:at+1]
		}
		if at+add >= len(lines) {
			return true, len(lines)
		}
		return false, at
	}
	bt := d.bracketTbl()
	// 单行就地编辑快路（约 99% 键入命中）：零切片分配、直接比对下一行状态是否不变
	if del == 1 && add == 1 {
		src := clean(lines[at])
		var nextSt uint64
		d.toks, nextSt = d.lang.Tokenizer.Tokenize(src, oldSt[at], d.toks[:0])
		nextDp := int32(walkBracketsWith(&bt, src, d.toks, int(oldDp[at]), nil))
		if nextSt == oldSt[at+1] && nextDp == oldDp[at+1] {
			return true, at + 1
		}
		oldSt[at+1], oldDp[at+1] = nextSt, nextDp
		limit := min(oldLen-1, len(lines))
		j := at + 1
		for steps := 0; j < limit && steps < maxTokProp; j, steps = j+1, steps+1 {
			src := clean(lines[j])
			d.toks, nextSt = d.lang.Tokenizer.Tokenize(src, oldSt[j], d.toks[:0])
			nextDp = int32(walkBracketsWith(&bt, src, d.toks, int(oldDp[j]), nil))
			if nextSt == oldSt[j+1] && nextDp == oldDp[j+1] {
				return true, j + 1
			}
			oldSt[j+1], oldDp[j+1] = nextSt, nextDp
		}
		if j == len(lines) {
			return true, len(lines)
		}
		// 未收敛（含刚好触及 oldLen-1 但该行尚未验证完）：保留已重算的前缀，返回未收敛让调用方作废 [at, ∞)
		d.states[side] = oldSt[:j+1]
		d.depths[side] = oldDp[:j+1]
		return false, at
	}

	// 通用路径（多行增删或换行）：用栈上小缓冲存新状态，收敛后再按 delta 原地拼接 states/depths
	var stStack [16]uint64
	var dpStack [16]int32
	newSt := stStack[:0]
	newDp := dpStack[:0]
	st, dp := oldSt[at], oldDp[at]
	for k := 0; k < add; k++ {
		src := clean(lines[at+k])
		var nextSt uint64
		d.toks, nextSt = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
		nextDp := int32(walkBracketsWith(&bt, src, d.toks, int(dp), nil))
		newSt = append(newSt, nextSt)
		newDp = append(newDp, nextDp)
		st, dp = nextSt, nextDp
	}
	if st == oldSt[at+del] && dp == oldDp[at+del] {
		d.states[side] = spliceUint64(oldSt, at+1, at+del+1, newSt)
		d.depths[side] = spliceInt32(oldDp, at+1, at+del+1, newDp)
		return true, at + add
	}
	// 编辑边界未立即收敛：再向下传播最多 maxTokProp 行尝试合流
	for k := 0; k < maxTokProp; k++ {
		nl := at + add + k
		ol := at + del + k
		if ol+1 >= oldLen || nl >= len(lines) {
			break
		}
		src := clean(lines[nl])
		var nextSt uint64
		d.toks, nextSt = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
		nextDp := int32(walkBracketsWith(&bt, src, d.toks, int(dp), nil))
		newSt = append(newSt, nextSt)
		newDp = append(newDp, nextDp)
		st, dp = nextSt, nextDp
		if st == oldSt[ol+1] && dp == oldDp[ol+1] {
			d.states[side] = spliceUint64(oldSt, at+1, ol+2, newSt)
			d.depths[side] = spliceInt32(oldDp, at+1, ol+2, newDp)
			return true, nl + 1
		}
	}
	// 到达文件尾：所有行均已重新算完，直接收敛
	if at+add+max(0, len(newSt)-add) >= len(lines) && at+add <= len(lines) {
		// 仅保留到 len(lines)+1 长度
		keep := min(len(newSt), len(lines)-at)
		d.states[side] = append(oldSt[:at+1], newSt[:keep]...)
		d.depths[side] = append(oldDp[:at+1], newDp[:keep]...)
		return true, len(lines)
	}
	d.states[side] = append(oldSt[:at+1], newSt...)
	d.depths[side] = append(oldDp[:at+1], newDp...)
	return false, at
}

// spliceUint64 原地把 s[lo:hi] 替换成 ins（容量足够时零分配）。
func spliceUint64(s []uint64, lo, hi int, ins []uint64) []uint64 {
	oldLen := len(s)
	del := hi - lo
	add := len(ins)
	newLen := oldLen - del + add
	if add > del {
		s = slices.Grow(s, add-del)[:newLen]
		copy(s[lo+add:], s[hi:oldLen])
		copy(s[lo:], ins)
		return s
	}
	copy(s[lo:], ins)
	if add < del {
		copy(s[lo+add:], s[hi:oldLen])
	}
	return s[:newLen]
}

// spliceInt32 原地把 s[lo:hi] 替换成 ins（容量足够时零分配）。
func spliceInt32(s []int32, lo, hi int, ins []int32) []int32 {
	oldLen := len(s)
	del := hi - lo
	add := len(ins)
	newLen := oldLen - del + add
	if add > del {
		s = slices.Grow(s, add-del)[:newLen]
		copy(s[lo+add:], s[hi:oldLen])
		copy(s[lo:], ins)
		return s
	}
	copy(s[lo:], ins)
	if add < del {
		copy(s[lo+add:], s[hi:oldLen])
	}
	return s[:newLen]
}
