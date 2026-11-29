package ged

import (
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// 分词状态：每行开头的状态（块注释、多行字符串跨行）和括号层数，从头一行行往下算，算过的留着，改了哪行从那行截掉。
// 画的时候一帧最多同步算 tokBudget：跳到大文件末尾时这一帧先按没高亮画（排好的字不留），下一帧接着算，
// 算到了再按高亮重排——不卡住那一帧。打字时要的（自动缩进、括号）照旧同步算到那一行（stateAt）。

// tokBudget 是一帧里画的时候同步分词最多花多久。
const tokBudget = 4 * time.Millisecond

// tokStep 是分多少行看一次表。
const tokStep = 256

type tokState struct {
	states [2][]uint64 // 每行开头的分词状态
	depths [2][]int32  // 每行开头括号套了几层（和 states 一起算、一起截）
	toks   []editor.Token
	until  time.Time // 这一帧分词算到什么时候为止（paint 开头定）
	behind bool      // 这一帧有行没分到：画完再要一帧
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
	for n := 0; len(st) <= line; n++ {
		if !until.IsZero() && n%tokStep == 0 && time.Now().After(until) { // 一开头也看：这一帧用完了就一行都不算
			break
		}
		i := len(st) - 1
		var next uint64
		src := clean(d.lines[side][i])
		d.toks, next = d.lang.Tokenizer.Tokenize(src, st[i], d.toks[:0])
		st = append(st, next)
		dp = append(dp, int32(d.walkBrackets(src, d.toks, int(dp[i]), nil)))
	}
	d.states[side], d.depths[side] = st, dp
	return len(st) > line
}
