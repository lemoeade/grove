package app

import (
	"path/filepath"
	"slices"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是搜索结果在打开的文件里：每一处现在在哪（结果是磁盘上的行、列，改了还没保存的文件里跟着字挪），搜索页开着时
// 编辑器把它们涂出来，F4 / ⇧F4 一处一处走过去。

// FoundRange 是一处结果在编辑器里现在的位置：从 A 到 B。
type FoundRange struct{ A, B text.Pos }

// docHits 是一个文件标签里搜到的几处。
type docHits struct {
	of   *SearchState   // 照哪一份结果的
	ver  int            // 哪一版（SearchState.ver）摆的
	ms   []search.Match // 这个文件的几处，排除了的也在
	lo   int            // ms[0] 是结果的第几处
	buf  *text.Buffer
	at   text.Snapshot // out 是缓冲区哪一版里的位置
	disk text.Snapshot // 缓冲区最近一次和磁盘上一样的那一版（打开、保存）；开着时就有没保存的改动是零值
	out  []docHit      // 每一处的位置，和 ms 一一对应；end 为 -1 是没有了
	now  []FoundRange  // 没排除、字还在的几处；变了就是新的切片
}

type docHit struct{ start, end int }

func docHitsKey() docs.ExtKey[docHits] { return docs.ExtKey[docHits]{Name: "app.docHits", Path: true} }

// fileOf 是标签 d 在结果里写成哪个根、哪个路径：仓库外的文件，根是它所在的目录（langclient 的 PlaceLine 也是）。
func fileOf(d *docs.Doc) (root, path string) {
	if d.Root == "" {
		return filepath.Dir(d.Abs), filepath.Base(d.Abs)
	}
	return d.Root, d.Rel
}

// inFile 是结果里 root/rel 这个文件的几处 [lo, hi)，没有时 lo == hi。
func (s *SearchState) inFile(root, rel string) (lo, hi int) {
	for ms := s.Res.Matches; lo < len(ms); lo = hi {
		if _, hi = s.fileRange(lo); ms[lo].Root == root && ms[lo].Path == rel {
			return lo, hi
		}
	}
	return 0, 0
}

// syncHits 让 d 里的几处跟上结果和缓冲区，返回它们；d 不是读好了的文件、结果里没有它时为 nil。每帧对画着的标签跑一次
// （docFrame）：没有结果时也记着哪一版和磁盘上一样。
func (sm SearchMod) syncHits(d *docs.Doc) *docHits {
	if d == nil || !d.IsFile() || d.Buf == nil || d.Hex || d.Loading {
		return nil
	}
	s, h, snap := sm.st(), docs.Ext(d, docHitsKey()), d.Buf.Snapshot()
	fresh := h.buf != d.Buf
	same := h.of == s && h.ver == s.ver
	if !fresh && same && h.at.Version() == snap.Version() {
		return h.some()
	}
	if fresh {
		*h = docHits{buf: d.Buf}
	}
	if !d.Modified() {
		h.disk = snap
	}
	if fresh || !same {
		lo, hi := s.inFile(fileOf(d))
		ms := s.Res.Matches[lo:hi]
		fresh = fresh || !slices.Equal(h.ms, ms)
		h.ms, h.lo, h.of, h.ver = ms, lo, s, s.ver
	}
	if fresh {
		h.place(snap)
	} else {
		moveHits(h.out, snap.Since(h.at))
	}
	h.at, h.now = snap, nil
	for i, x := range h.out {
		if h.live(s, i) {
			h.now = append(h.now, FoundRange{d.Buf.Pos(x.start), d.Buf.Pos(x.end)})
		}
	}
	return h.some()
}

// place 把结果的行、列摆到缓冲区现在的这一版 now 上。它们一般是磁盘上那一版里的，没保存的改动挪过去；刚在没保存的缓冲区里
// 替换过的已经是缓冲区里的（replaceIn）：两种摆法里取对得上字的多的。
func (h *docHits) place(now text.Snapshot) {
	on := func(sn text.Snapshot) []docHit {
		out := make([]docHit, len(h.ms))
		for i, m := range h.ms {
			out[i].end = -1
			if m.Line < sn.LineCount() && m.Col <= len(sn.Line(m.Line)) {
				o := sn.LineStart(m.Line) + m.Col
				out[i] = docHit{o, o + m.BufLen()}
			}
		}
		return out
	}
	h.out = on(now)
	if h.disk.Zero() || h.disk.Version() == now.Version() {
		return
	}
	fits := func(out []docHit) (n int) {
		for i, x := range out {
			if h.reads(h.ms[i], x) {
				n++
			}
		}
		return n
	}
	if was := on(h.disk); len(was) > 0 {
		if moveHits(was, now.Since(h.disk)); fits(was) >= fits(h.out) {
			h.out = was
		}
	}
}

// moveHits 让几处沿改动 es 挪过去，整个被换掉的 end 为 -1。
func moveHits(hits []docHit, es text.Edits) {
	for i, x := range hits {
		if x.end < 0 {
			continue
		}
		if a, b, ok := es.Move(x.start, x.end); ok {
			hits[i] = docHit{a, b}
		} else {
			hits[i].end = -1
		}
	}
}

func (h *docHits) some() *docHits {
	if len(h.ms) == 0 {
		return nil
	}
	return h
}

// live 是第 i 处没排除、位置上还是搜到的字（在里面打过字的不算，撤销了又算）。
func (h *docHits) live(s *SearchState, i int) bool {
	return s.dismissed[keyOf(h.ms[i])] == 0 && h.reads(h.ms[i], h.out[i])
}

// reads 是缓冲区里 x 那一段就是 m 搜到的字。
func (h *docHits) reads(m search.Match, x docHit) bool {
	if x.end-x.start != m.BufLen() || x.end > h.buf.Len() {
		return false
	}
	_, hit, _ := m.Parts()
	return len(hit) != m.Span || h.buf.Slice(x.start, x.end) == hit // 跨行的、太长的，预览里不是原样的字：只看长短
}

// Found 是 d 里要涂出来的几处结果，按位置排：侧栏开着搜索页才有。没变时返回的是同一个切片。
func (sm SearchMod) Found(d *docs.Doc) []FoundRange {
	if lay := &sm.a.W.Lay; !lay.Sidebar || lay.SidebarMode != workspace.ModeSearch {
		return nil
	}
	if h := sm.syncHits(d); h != nil {
		return h.now
	}
	return nil
}

// hitNow 是第 i 处结果现在在哪：它的文件开着、那几个字挪过了就是挪到的地方，否则是结果里的行、列。
func (sm SearchMod) hitNow(i int) docs.Jump {
	m := sm.st().Res.Matches[i]
	j := docs.Jump{Line: m.Line, Col: m.Col, Len: m.BufLen()}
	d := sm.openDocAt(m.Root, m.Path)
	if h := sm.syncHits(d); h != nil && h.live(sm.st(), i-h.lo) {
		p := d.Buf.Pos(h.out[i-h.lo].start)
		j.Line, j.Col = p.Line, p.Col
	}
	return j
}

// StepResult 到下一处（dir 为 1）或上一处（-1）搜索结果：从光标往后数，这个文件里没有了就到下一个文件，走到头绕回来；
// 当前的标签不在结果里时从列表选中的那一行数。列表跟着选中它。
func (sm SearchMod) StepResult(dir int) {
	s := sm.st()
	keep := s.kept(0, len(s.Res.Matches))
	if len(keep) == 0 {
		sm.a.SayNot(i18n.T("没有搜索结果"))
		return
	}
	i := sm.nextHit(dir, keep)
	if !sm.openMatch(i, false) {
		return
	}
	s.aux.stepped = keyOf(s.Res.Matches[i])
	s.pickRow(s.rowOf(i))
	sm.a.Win().RequestFocus(FocusEditor)
}

// nextHit 是 StepResult 要去的那一处；keep 是没排除的几处，不空。
func (sm SearchMod) nextHit(dir int, keep []int) int {
	s := sm.st()
	lo, hi := -1, -1 // 从结果的哪几处往外数
	if d := sm.a.Ed().CurrentDoc(); d != nil && d.IsFile() {
		if a, b := s.inFile(fileOf(d)); a < b {
			if i, ok := sm.hitFrom(d, dir); ok {
				return i
			}
			lo, hi = a, b-1
			if d.Buf == nil { // 刚跳过去、还没读好：接着上一步数
				if k := slices.IndexFunc(s.Res.Matches[a:b], func(m search.Match) bool { return keyOf(m) == s.aux.stepped }); k >= 0 {
					lo, hi = a+k, a+k
				}
			}
		}
	}
	if row, ok := s.CurRow(); ok && lo < 0 {
		switch hits := s.LineHits(row.Match); {
		case row.File: // 停在文件上：往后是它的第一处
			lo, hi = row.Match, row.Match-1
		case len(hits) > 0:
			lo, hi = hits[0], hits[len(hits)-1]
		}
	}
	if dir > 0 {
		if k := slices.IndexFunc(keep, func(i int) bool { return i > hi }); k >= 0 {
			return keep[k]
		}
		return keep[0]
	}
	if lo >= 0 {
		if k, _ := slices.BinarySearch(keep, lo); k > 0 {
			return keep[k-1]
		}
	}
	return keep[len(keep)-1]
}

// hitFrom 是 d 里从光标往 dir 那头的第一处：选着的正好是一处就从它往外数，否则光标正停在开头的那处也算往后的。
func (sm SearchMod) hitFrom(d *docs.Doc, dir int) (i int, ok bool) {
	h := sm.syncHits(d)
	if h == nil {
		return 0, false
	}
	s, sel, best := sm.st(), d.Selection(), -1
	for k, x := range h.out {
		if !h.live(s, k) {
			continue
		}
		on := x.start == sel.Start() && x.end == sel.End()
		if dir < 0 && x.start < sel.Start() {
			best = k // 越往后的越近
		}
		if dir > 0 && x.start >= sel.Start() && !on {
			best = k
			break
		}
	}
	return h.lo + best, best >= 0
}
