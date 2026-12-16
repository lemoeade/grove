package ged

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// 分词状态：每行开头的状态（块注释、多行字符串跨行）和括号层数，从头一行行往下算，算过的留着；改了字从改的那一行
// 起重算，和原来的对上了就停（resync）。画的时候一帧最多同步算 tokBudget：跳到大文件末尾时这一帧先按没高亮画
// （排好的字不留），下一帧接着算，算到了再按高亮重排——不卡住那一帧。

// tokBudget 是一帧里画的时候同步分词最多花多久。
const tokBudget = 4 * time.Millisecond

// tokStep 是分多少行看一次表；改了字最多也往下重算这么多行，还对不上就等画到再算。
const tokStep = 256

type tokState struct {
	states [2][]uint64 // 每行开头的分词状态
	depths [2][]int    // 每行开头括号套了几层（和 states 一起算、一起更新）
	toks   []editor.Token
	until  time.Time // 这一帧分词算到什么时候为止（paint 开头定）
	behind bool      // 这一帧有行没分到：画完再要一帧
}

// walkBrackets 从 depth 层起走一遍 src 里算数的括号（单个字节的那几种），每个调 fn(在哪、第几层)，返回走完是几层。
// 左括号的层是进去之前的，右括号是出来之后的（一对一样）；多出来的右括号不让层数变负。
func (d *diffLayer) walkBrackets(src string, toks []editor.Token, depth int, fn func(off, level int)) int {
	var open, close [256]bool
	for _, b := range d.brackets() {
		if len(b.Open) == 1 && len(b.Close) == 1 {
			open[b.Open[0]], close[b.Close[0]] = true, true
		}
	}
	at, ti := 0, 0 // toks[ti] 从 at 开始
	for i := range len(src) {
		c := src[i]
		if !open[c] && !close[c] {
			continue
		}
		for ; ti < len(toks) && toks[ti].End <= i; ti++ {
			at = toks[ti].End
		}
		if ti < len(toks) && i >= at && !codeToken(toks[ti].Kind) {
			continue
		}
		if close[c] {
			depth = max(0, depth-1)
		}
		if fn != nil {
			fn(i, depth)
		}
		if open[c] {
			depth++
		}
	}
	return depth
}

// stateAt 是第 line 行开头的分词状态：没算到就同步算到。
func (d *diffLayer) stateAt(side, line int) uint64 {
	if d.lang == nil || d.lang.Tokenizer == nil {
		return 0
	}
	d.tokenize(side, line, time.Time{})
	return d.states[side][line]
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
	return d.states[side][line], d.depths[side][line], true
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
	for n := 0; len(st) <= line; n++ {
		if !until.IsZero() && n%tokStep == 0 && time.Now().After(until) { // 一开头也看：这一帧用完了就一行都不算
			break
		}
		i := len(st) - 1
		next, depth := d.nextState(side, i, st[i], dp[i])
		st, dp = append(st, next), append(dp, depth)
	}
	d.states[side], d.depths[side] = st, dp
	return len(st) > line
}

// nextState 是第 line 行开头的分词状态、括号层数是 st、depth 时，下一行开头的。
func (d *diffLayer) nextState(side, line int, st uint64, depth int) (uint64, int) {
	src := clean(d.lines[side][line])
	d.toks, st = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
	return st, d.walkBrackets(src, d.toks, depth, nil)
}

// resync 在 side 那边第 at 行起的 del 行换成了 add 行以后更新分词状态：从改的那一行往下重算，和原来的对上了就停
// （折叠要后面很远的行的状态，每敲一个字从改的地方重算到那里太慢）。返回从第几行（新的行号）起颜色没变；
// 没对上的后面都丢掉，等用到再算，返回总行数。
func (d *diffLayer) resync(side, at, del, add int) (same int) {
	if d.lang == nil || d.lang.Tokenizer == nil {
		return at + add
	}
	n := len(d.lines[side])
	st, dp := d.states[side], d.depths[side]
	if len(st) <= at {
		return n
	}
	if len(st) <= at+del || add > tokStep {
		d.states[side], d.depths[side] = st[:at+1], dp[:at+1]
		return n
	}
	now, depth := st[at], dp[at]
	st = slices.Replace(st, at, at+del, make([]uint64, add)...)
	dp = slices.Replace(dp, at, at+del, make([]int, add)...)
	same = n
	for i := at; i < len(st); i++ {
		if i >= at+add && st[i] == now && dp[i] == depth {
			same = i
			break
		}
		st[i], dp[i] = now, depth
		if i == n || i == at+add+tokStep {
			st, dp = st[:i+1], dp[:i+1]
			break
		}
		now, depth = d.nextState(side, i, now, depth)
	}
	d.states[side], d.depths[side] = st, dp
	return same
}
