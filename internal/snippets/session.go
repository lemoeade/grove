package snippets

import (
	"slices"

	"github.com/lemoeade/grove/internal/text"
)

// Offer 是给编辑器的一批补全里的片段（mygo 的补全不告诉选了哪一项，事后认）：Start 是被换掉的那个词从哪开始，
// Ver 是给的时候缓冲区的版本，Items 和补全一一对应。
type Offer struct {
	Start int
	Ver   uint64
	Items []Expansion
}

// Session 是插进去的片段在跳位之间走（Tab / ⇧Tab）：Start、End 是它在缓冲区里的范围，Stops 的范围是缓冲区里的
// 偏移（最后一个是 $0），都按 at 那一版文字算；Idx 是现在在第几个。
type Session struct {
	Start, End int
	Stops      []Stop
	Idx        int
	at         text.Snapshot
}

// NewSession 是在 at 插进了 e.Text 之后的会话（now 是插完的那一版）；除了 $0 没有跳位的为 nil。
func NewSession(at int, e Expansion, now text.Snapshot) *Session {
	if len(e.Stops) < 2 {
		return nil
	}
	s := &Session{Start: at, End: at + len(e.Text), at: now}
	for _, st := range e.Stops {
		rs := make([][2]int, len(st.Ranges))
		for i, r := range st.Ranges {
			rs[i] = [2]int{r[0] + at, r[1] + at}
		}
		s.Stops = append(s.Stops, Stop{N: st.N, Ranges: rs})
	}
	return s
}

// Count 是跳位有几个（不算 $0），Current 是现在在第几个（从 1 数）：状态栏的“片段 2/3”。
func (s *Session) Count() int   { return len(s.Stops) - 1 }
func (s *Session) Current() int { return s.Idx + 1 }

// Ranges 是现在这个跳位的几处（选中它们）。
func (s *Session) Ranges() [][2]int { return s.Stops[s.Idx].Ranges }

// Move 走到下一个（dir 1）/ 上一个（-1）跳位（跳过改没了的），第一个往前不动；返回走到的是不是 $0（会话该结束了）。
func (s *Session) Move(dir int) (last bool) {
	for i := s.Idx + dir; i >= 0; i += dir {
		if i >= len(s.Stops)-1 {
			s.Idx = len(s.Stops) - 1
			return true
		}
		if len(s.Stops[i].Ranges) > 0 {
			s.Idx = i
			return false
		}
	}
	return false
}

// Sync 跟上缓冲区到 now 这一版。片段外面改的（接补全晚到的 import）跟着挪；片段里面只认改在现在这个跳位里的、
// 几处改成一样的：后面的跳位和 End 跟着挪，套在这个跳位里的跳位丢掉。片段里别处改了、几处不一样了返回 false，会话该结束了。
func (s *Session) Sync(now text.Snapshot) bool {
	es := now.Since(s.at)
	if len(es) > 0 && !s.follow(es) {
		return false
	}
	s.at = now
	cur := s.Ranges()
	for _, r := range cur {
		if now.Slice(r[0], r[1]) != now.Slice(cur[0][0], cur[0][1]) {
			return false
		}
	}
	return true
}

// follow 跟着改动 es 挪；有改在片段里、又不在现在这个跳位里的返回 false。
func (s *Session) follow(es text.Edits) bool {
	cur := s.Ranges()
	type group struct{ from, to, grow int } // 挨着的几处 cur[from:to] 一共长了多少：改在交界上的分不清是哪一处的
	var groups []group
	for i, r := range cur {
		switch {
		case r[0] > r[1] || i > 0 && r[0] < cur[i-1][1]:
			return false // 几处得从左到右互不重叠
		case i > 0 && r[0] == cur[i-1][1]:
			groups[len(groups)-1].to++
		default:
			groups = append(groups, group{from: i, to: i + 1})
		}
	}
	shift := 0 // 片段前面的改动让它挪了多少
	for _, c := range es {
		d := c.NewEnd - c.NewStart - (c.OldEnd - c.OldStart)
		i := slices.IndexFunc(groups, func(g group) bool { return cur[g.from][0] <= c.OldStart && c.OldEnd <= cur[g.to-1][1] })
		switch {
		case i >= 0:
			groups[i].grow += d
		case c.OldEnd < s.Start:
			shift += d
		case c.OldStart <= s.End:
			return false
		}
	}
	grow := make([]int, len(cur)) // 几处各长了多少
	for _, g := range groups {
		n := g.to - g.from
		if g.grow%n != 0 {
			return false
		}
		for i := g.from; i < g.to; i++ {
			if grow[i] = g.grow / n; cur[i][1]-cur[i][0]+grow[i] < 0 {
				return false
			}
		}
	}
	// 一个不属于现在这个跳位的位置挪到哪：它前面（含碰着的）的几处长了多少，起点碰着空的一处时算在后面
	move := func(p int, isEnd bool) int {
		to := p + shift
		for i, r := range cur {
			if r[1] < p || r[1] == p && (!isEnd || r[0] < r[1]) {
				to += grow[i]
			}
		}
		return to
	}
	next := make([][2]int, len(cur))
	all := shift
	for i, r := range cur {
		next[i] = [2]int{r[0] + all, r[1] + all + grow[i]}
		all += grow[i]
	}
	for j := range s.Stops {
		if j == s.Idx {
			continue
		}
		rs := s.Stops[j].Ranges[:0:0]
		for _, r := range s.Stops[j].Ranges {
			if slices.ContainsFunc(cur, func(c [2]int) bool { return c[0] <= r[0] && r[1] <= c[1] && c != r }) {
				continue // 套在改了的那处里面：没了
			}
			if r[0] == r[1] { // 空的一处两头一起挪：碰着现在这一处的，打的字在它前面
				p := move(r[0], false)
				rs = append(rs, [2]int{p, p})
				continue
			}
			rs = append(rs, [2]int{move(r[0], false), move(r[1], true)})
		}
		s.Stops[j].Ranges = rs
	}
	s.Stops[s.Idx].Ranges = next
	s.Start, s.End = s.Start+shift, s.End+all
	return true
}
