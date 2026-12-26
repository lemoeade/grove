package docs

import (
	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
	"iter"
)

// Diff 模型：Diff 标签（改动、比较、替换预览、重构预览）的两边缓冲区、几样开关和点行号选中的行，Grove 自己记
// （不靠 mygo 的 editor.DiffState）。画的是 ui 的 ged（ui/gedview.go）：画过以后一处处改动、当前那处、跳到哪处都问它
// （View，按它的对齐，和看到的一样）；还没画过的（刚打开、不起界面的测试）按这里用 linediff 自己对齐算的，
// 和 ged 同样设置（Trim）时一样。

// DiffView 是画着这个 Diff 的部件（ui 给 ged 包一层）。
type DiffView interface {
	Finder
	Peeker
	Hunks() []text.DiffHunk
	Current() (cur int, inside bool)
	NextHunk(dir int) int // 往下（dir > 0）/ 往上的那处，到头了是 -1
	GoToHunk(i int)
	GoToLine(line int)               // 把新的一边第 line 行（从 0 起）滚进视图、放上光标
	LineCount() int                  // 新的一边有几行
	Caret() (line, off int, ok bool) // 新的一边的光标在第几行（从 0 起）第几个字节前；没有光标、选着字时 ok 为 false
	Unified() bool                   // 现在排成统一的一栏
	Narrow() bool                    // 现在这么宽放不下两栏
	Chord() text.Binding
	ChordKey(stroke text.Binding) bool // 同 EditorView 的
	CancelChord() bool
}

// DiffModel 是一个 Diff 标签的模型。
type DiffModel struct {
	Old, New *text.Buffer
	// Trim 是忽略行首行尾空白（ui 每帧按设置填，和 ged 的一样）；没画过时是 false。
	Trim bool
	// Editable 是新的一边能改：New 就是那个文件的缓冲区（app.BindDiffEdit 每帧接上）。
	Editable bool
	// HunkActions 是每一块上放暂存 / 取消暂存 / 丢弃；LineSelection 是能点行号选行（行级暂存）。ui 每帧定。
	HunkActions, LineSelection bool
	// View 是画着它的部件，没画过为 nil。换了内容（重读）时留着上一份的。
	View DiffView

	sel    text.DiffLineRange
	hasSel bool
	cur    int // 没画过时 GoToHunk 去过的那处，还没去过是第一处
	key    diffKey
	hunks  []text.DiffHunk
}

// diffKey 是 hunks 按哪两版文字、忽不忽略空白算的。
type diffKey struct {
	old, new       *text.Buffer
	oldVer, newVer uint64
	trim           bool
}

// newDiffModel 是比 old、nw 的模型；prev 是这个标签上一份的（重读），空白、画它的部件留着。
func newDiffModel(old, nw *text.Buffer, prev *DiffModel) *DiffModel {
	m := &DiffModel{Old: old, New: nw}
	if prev != nil {
		m.Trim, m.View = prev.Trim, prev.View
	}
	return m
}

// Attach 是 ui 每帧画之前：画它的部件、忽不忽略行首行尾空白（和部件的设置一样）。
func (m *DiffModel) Attach(v DiffView, trim bool) { m.View, m.Trim = v, trim }

// Present 是 ui 每帧定这一帧怎么画：actions 每块上放暂存 / 取消暂存 / 丢弃、能点行号选行。
func (m *DiffModel) Present(actions bool) { m.HunkActions, m.LineSelection = actions, actions }

// OneSided 是一边是空的：新文件（旧的一边空）或删掉的文件（新的一边空），总是排成一栏，换不了。两边都空不算；
// 能改的只看旧的一边，不然打头一个字、全删光时布局跳来跳去。
func (m *DiffModel) OneSided() bool {
	if m == nil {
		return false
	}
	empty := func(b *text.Buffer) bool { return b == nil || b.Len() == 0 }
	if m.Editable {
		return empty(m.Old)
	}
	return empty(m.Old) != empty(m.New)
}

// Hunks 是一处处改动（行号从 0 起，和 textenc.SplitLines 分的一样：以换行结尾的文件后面还有一行空的）。
func (m *DiffModel) Hunks() []text.DiffHunk {
	if m.View != nil {
		return m.View.Hunks()
	}
	return m.own()
}

// Rows 是一处处改动和它里面两边的行怎么对着放，和视图画的一样（linediff.PairRows）；行号是两边全文里的。
func (m *DiffModel) Rows() iter.Seq2[text.DiffHunk, []linediff.Row] {
	cut := func(lines []string, from, to int) []string {
		if to > len(lines) { // 视图里的改动是刚改字以前的：行号照旧给，套的时候认得出过时了
			return make([]string, to-from)
		}
		return lines[from:to]
	}
	return func(yield func(text.DiffHunk, []linediff.Row) bool) {
		old, now := text.Lines(m.Old), text.Lines(m.New)
		for _, h := range m.Hunks() {
			rows := linediff.PairRows(cut(old, h.OldStart, h.OldEnd), cut(now, h.NewStart, h.NewEnd))
			for i := range rows {
				if rows[i].Old >= 0 {
					rows[i].Old += h.OldStart
				}
				if rows[i].New >= 0 {
					rows[i].New += h.NewStart
				}
			}
			if !yield(h, rows) {
				return
			}
		}
	}
}

// own 是自己对齐算的改动，按两边的版本缓存。
func (m *DiffModel) own() []text.DiffHunk {
	if m.Old == nil || m.New == nil {
		return nil
	}
	k := diffKey{m.Old, m.New, m.Old.Version(), m.New.Version(), m.Trim}
	if m.key == k && m.hunks != nil {
		return m.hunks
	}
	hs := linediff.DiffHunks(text.Lines(m.Old), text.Lines(m.New), m.Trim)
	m.hunks = make([]text.DiffHunk, len(hs))
	for i, h := range hs {
		m.hunks[i] = text.DiffHunk{OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd}
	}
	m.key = k
	return m.hunks
}

// Stats 是改动加了几行、删了几行，和 git 数的一样：末尾的换行后面那一行空的不是一行；没有换行的最后一行对上一行有换行的，
// git 算删一行、加一行（只去掉末尾的换行是 +1 −1，列表上写的也是）。
func (m *DiffModel) Stats() (added, deleted int) {
	hs := m.Hunks()
	if len(hs) == 0 {
		return 0, 0
	}
	for _, h := range hs {
		added += h.NewEnd - h.NewStart
		deleted += h.OldEnd - h.OldStart
	}
	ended := func(b *text.Buffer) bool { s := b.Snapshot(); return s.LineStart(s.LineCount()-1) == s.Len() } // 最后一行是空的
	h, olds, nws, oldEnded, newEnded := hs[len(hs)-1], m.Old.LineCount(), m.New.LineCount(), ended(m.Old), ended(m.New)
	one := func(ok bool) int {
		if ok {
			return 1
		}
		return 0
	}
	if h.OldEnd < olds || h.NewEnd < nws { // 最后一处改动不到末尾：两边的最后一行对着
		return added, deleted
	}
	added, deleted = added-one(h.NewStart < nws && newEnded), deleted-one(h.OldStart < olds && oldEnded)
	switch { // 一边到头了：它的最后一行对着的那行后面还有
	case h.OldStart == olds:
		added, deleted = added+1, deleted+one(!oldEnded)
	case h.NewStart == nws:
		added, deleted = added+one(!newEnded), deleted+1
	}
	return added, deleted
}

// CurrentHunk 是当前的那处改动（刚打开是第一处）；inside 是它在视图里，不在时是视图顶上之前的那处。没有改动是 -1。没画过时
// 是 GoToHunk 去过的那处。
func (m *DiffModel) CurrentHunk() (cur int, inside bool) {
	if m.View != nil {
		return m.View.Current()
	}
	n := len(m.own())
	if n == 0 {
		return -1, false
	}
	return min(m.cur, n-1), true
}

// NextHunk 是从当前的那处往下（dir > 0）/ 往上的那处改动，到头了、没有改动是 -1。
func (m *DiffModel) NextHunk(dir int) int {
	if m.View != nil {
		return m.View.NextHunk(dir)
	}
	cur, _ := m.CurrentHunk()
	switch {
	case cur < 0:
		return -1
	case dir < 0:
		return cur - 1
	case cur+1 < len(m.own()):
		return cur + 1
	}
	return -1
}

// GoToHunk 把光标挪到第 i 处改动的开头（画着时滚到视图中间）。
func (m *DiffModel) GoToHunk(i int) {
	if m.View != nil {
		m.View.GoToHunk(i)
		return
	}
	if i >= 0 && i < len(m.own()) {
		m.cur = i
	}
}

// SelectedLines 是点行号选中的行，ok 说选了没有。
func (m *DiffModel) SelectedLines() (r text.DiffLineRange, ok bool) { return m.sel, m.hasSel }

// SetSelectedLines 选中几行（点行号那样）；ok 为 false 时取消。
func (m *DiffModel) SetSelectedLines(r text.DiffLineRange, ok bool) {
	if r.End < r.Start {
		r.Start, r.End = r.End, r.Start
	}
	m.sel, m.hasSel = r, ok
}
