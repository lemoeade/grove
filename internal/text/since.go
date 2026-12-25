package text

import (
	"slices"
	"sort"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/linediff"
)

// 从一版文字到后面一版改了哪几处：缓冲区自己记着每次编辑（打字、格式化、撤销、重新读了文件……）换掉的几段，光标、
// 诊断、改动块、折叠要跟着字走就问它（Snapshot.Since），不各自拿前后两份字去猜。猜只猜得出头一处到末一处之间的一整段：
// 保存时去了开头和结尾各一行的行尾空白，中间没动的字也算改了，停在那里的光标就漂了。

// Change 是一处改动：旧的一版的 [OldStart, OldEnd) 换成了新的一版的 [NewStart, NewEnd)，都是字节。
type Change struct{ OldStart, OldEnd, NewStart, NewEnd int }

// Edits 是从一版到后面一版一共改了的几处，按位置排好、互不挨着，中间改过几次的合成一处。空的是没改。
type Edits []Change

const (
	keepSteps   = 256     // 一个缓冲区最多记着最近几步
	keepChanges = 1 << 14 // 和一共几处（全部替换一步就能有几万处）：再多先忘最早的，最近一步总留着
)

// journal 是一个缓冲区最近的几步改动。
type journal struct {
	mu    sync.Mutex
	from  uint64 // steps[0] 是从哪一版改的，后面的一步一版
	steps []Edits
	n     int // steps 里一共几处
}

// note 记下从 old 到 now 的一步（editor.Buffer.OnEdit）。
func (j *journal) note(old, now editor.Snapshot, cs []editor.Change) {
	step := make(Edits, 0, len(cs))
	for _, c := range cs {
		step = append(step, Change(c))
	}
	step = step.trim(old, now)
	j.mu.Lock()
	defer j.mu.Unlock()
	if now.Version() != old.Version()+1 || old.Version() != j.from+uint64(len(j.steps)) { // 中间漏了几版：前面的接不上了
		j.steps, j.n = nil, 0
	}
	if len(j.steps) == 0 {
		j.from = now.Version() - 1
	}
	j.steps, j.n = append(j.steps, step), j.n+len(step)
	drop := 0
	for ; drop < len(j.steps)-1 && (len(j.steps)-drop > keepSteps || j.n > keepChanges); drop++ {
		j.n -= len(j.steps[drop])
	}
	if drop > 0 {
		j.from += uint64(drop)
		j.steps = slices.Clone(j.steps[drop:]) // 不原地挪：since 交出去的是它的一段
	}
}

// since 是从 old 版到 now 版的几步；没记到那么早（或那么晚）时 ok 为 false。
func (j *journal) since(old, now uint64) (steps []Edits, ok bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if old < j.from || old > now || now > j.from+uint64(len(j.steps)) {
		return nil, false
	}
	a, b := old-j.from, now-j.from
	return j.steps[a:b:b], true
}

// trim 去掉每一处两头其实一样的字，全一样的不算：格式化多半整行整行地换，停在行里没变的那几个字上的光标不该动；
// 改了又改回去的也不算改了。
func (es Edits) trim(old, now editor.Snapshot) Edits {
	out := es[:0]
	for _, c := range es {
		if c.OldStart < c.OldEnd && c.NewStart < c.NewEnd {
			pre, suf := linediff.Ends(pieces(old, c.OldStart, c.OldEnd), pieces(now, c.NewStart, c.NewEnd))
			c = Change{c.OldStart + pre, c.OldEnd - suf, c.NewStart + pre, c.NewEnd - suf}
		}
		if c.OldStart < c.OldEnd || c.NewStart < c.NewEnd {
			out = append(out, c)
		}
	}
	return out
}

// then 把 es（旧的 → 中间）和它后面那步 next（中间 → 新的）合成一步：在中间那版里碰着的几处并成一处。
func (es Edits) then(next Edits) Edits {
	out := make(Edits, 0, len(es)+len(next))
	toOld, toNew := 0, 0 // 走到这里，中间那版的偏移要加多少是旧的、新的
	for len(es) > 0 || len(next) > 0 {
		var at int
		if len(next) == 0 || len(es) > 0 && es[0].NewStart <= next[0].OldStart {
			at = es[0].NewStart
		} else {
			at = next[0].OldStart
		}
		c, end := Change{OldStart: at + toOld, NewStart: at + toNew}, at
		for {
			if len(es) > 0 && es[0].NewStart <= end {
				end, toOld, es = max(end, es[0].NewEnd), es[0].OldEnd-es[0].NewEnd, es[1:]
			} else if len(next) > 0 && next[0].OldStart <= end {
				end, toNew, next = max(end, next[0].OldEnd), next[0].NewEnd-next[0].OldEnd, next[1:]
			} else {
				break
			}
		}
		c.OldEnd, c.NewEnd = end+toOld, end+toNew
		out = append(out, c)
	}
	return out
}

// pieces 是 s 的 [a, b) 顺着拼起来的几段，没有空段；是绳子的叶子，不拷贝。
func pieces(s editor.Snapshot, a, b int) (out []string) {
	s.Chunks(a, b, func(p string) bool {
		if p != "" {
			out = append(out, p)
		}
		return true
	})
	return out
}

// Since 是从 old 那一版到 s 这一版改了什么。old 是同一个缓冲区早先的快照时照着记的来；是别的缓冲区的（换了编码重新读的）、
// 太早没记着的，比出两份字前后一样的部分，中间算一处。
func (s Snapshot) Since(old Snapshot) Edits {
	if s.b != nil && s.b == old.b {
		switch steps, ok := s.b.log.since(old.Version(), s.Version()); {
		case !ok:
		case len(steps) == 0:
			return nil
		case len(steps) == 1:
			return steps[0]
		default:
			es := steps[0]
			for _, next := range steps[1:] {
				es = es.then(next)
			}
			return es.trim(old.s, s.s)
		}
	}
	return Edits{{0, old.Len(), 0, s.Len()}}.trim(old.s, s.s)
}

// near 是最后一处开头不在 off 后面的改动，没有时是空的一处。
func (es Edits) near(off int) Change {
	if i := sort.Search(len(es), func(i int) bool { return es[i].OldStart > off }); i > 0 {
		return es[i-1]
	}
	return Change{}
}

// At 是旧的一版里的偏移 off 现在在哪：在改动前面的不动，后面的跟着挪，在换掉的字里面的夹进换上的那段。
// 正好插在它这里的字把它往后推。
func (es Edits) At(off int) int {
	c := es.near(off)
	if off < c.OldEnd {
		return min(c.NewStart+off-c.OldStart, c.NewEnd)
	}
	return off - c.OldEnd + c.NewEnd
}

// Caret 是停在 old 那一版偏移 off 处的光标到 now 里去了哪。和 At 不一样的有两处：在换掉的字里面的留在那段的第几行第几列
// （一大段里可能只动了几个字，说不准它该去哪，别的行变长变短了不该带着它走），换上的没那么长就停在末尾；停在行尾的，
// 在这行后面加了整行时留在这行。
func (es Edits) Caret(old, now Snapshot, off int) int {
	c := es.near(off)
	if off == c.OldStart && c.OldStart == c.OldEnd && off == old.LineEnd(old.LineOf(off)) && c.NewStart == now.LineEnd(now.LineOf(c.NewStart)) {
		return c.NewStart
	}
	if off <= c.OldStart || off >= c.OldEnd {
		return es.At(off)
	}
	from, line, to := old.LineOf(c.OldStart), old.LineOf(off), now.LineOf(c.NewStart)
	col := off - old.LineStart(line)
	if line == from {
		col = c.NewStart - now.LineStart(to) + off - c.OldStart
	}
	if to += line - from; to >= now.LineCount() {
		return c.NewEnd
	}
	off = min(now.LineStart(to)+col, now.LineEnd(to), c.NewEnd)
	for off > c.NewStart && off < now.Len() && !utf8.RuneStart(now.Slice(off, off+1)[0]) {
		off--
	}
	return off
}

// Move 是旧的一版里的 [start, end) 现在在哪；整个落在换掉的字里面的（两头都不挨着）ok 为 false。
func (es Edits) Move(start, end int) (s, e int, ok bool) {
	if i := sort.Search(len(es), func(i int) bool { return es[i].OldEnd > end }); i < len(es) && es[i].OldStart < start {
		return 0, 0, false
	}
	return es.At(start), es.At(end), true
}

// Kept 是旧的一版里的 [start, end) 一个字没动过时它现在从哪起（紧挨着它插的字不算动它）。
func (es Edits) Kept(start, end int) (at int, ok bool) {
	if i := sort.Search(len(es), func(i int) bool { return es[i].OldEnd > start }); i < len(es) && es[i].OldStart < end {
		return 0, false
	}
	return es.At(start), true
}

// Hull 是盖住每一处的一段：它前面、后面的字两版一样。没改时是空的一处。
func (es Edits) Hull() Change {
	if len(es) == 0 {
		return Change{}
	}
	first, last := es[0], es[len(es)-1]
	return Change{first.OldStart, last.OldEnd, first.NewStart, last.NewEnd}
}
