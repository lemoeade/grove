package ged

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// 行从哪来：文件标签、Diff 每一帧把缓冲区交给 ged（SetBuffer / SetBuffers），ged 记着自己的行是哪一版的（at），是现在的
// 就什么都不做，不是就问从那一版起改了哪几处（text.Snapshot.Since），只换那几行（catchUp）。谁改的都走这一条路：ged 自己
// 改字、撤销，别处改的（格式化、重命名、重新读了文件）。光标、折叠、排好的字、查找到的都按这几处跟着挪。
// 换了行以后，跟着行走的东西分两步跟上：分词状态每改一次就更新（touch，后面的改动要用），别的（对齐、折叠、排好的字、
// 显示的行、查找）等 flush：几个光标一起改字时都改完了才做一次。
//
// 每行常驻的开销（预算）：行本身（一份正文 + 每行 16 字节的头）、rows（每行一个 Row）、每边的分词状态和括号层数
// （各 8 字节，只算到画过的最后一行）。

// verifyLines 为真时每次换完行都和缓冲区整篇比一遍，对不上就 panic（测试里打开）。
var verifyLines bool

// 一次改了几处的一处处地换，行数变了的每处都要挪它后面的所有行；超过 lineEditsMax 处，或者处数乘行数超过 lineMovesMax，
// 就当成一大段一起换（两百万行里四百处各插一行：一处处换 430 ms，一起换 70 ms）。
const (
	lineEditsMax = 500
	lineMovesMax = 50_000_000
)

// SetBuffer 换上缓冲区 b 的内容（单栏编辑器用），返回内容变了没有。
func (d *Diff) SetBuffer(b *text.Buffer, lang *editor.Language) bool {
	return d.show([2]*text.Buffer{1: b}, lang)
}

// SetBuffers 换上两边缓冲区的内容（Diff 用），返回重新对齐了没有。
func (d *Diff) SetBuffers(old, new *text.Buffer, lang *editor.Language) bool {
	return d.show([2]*text.Buffer{old, new}, lang)
}

// show 让 ged 跟上两边的缓冲区（单栏没有旧的一边），内容变了返回 true。Diff 正看着的几行、展开过的折叠、当前那处改动都
// 留着（steady.go）；只有新的一边变了时（就地编辑、文件标签里改了）旧的一边排好的字、选中的字也留着，不然从头对齐
// （就地编辑的光标还留着）。
func (d *Diff) show(bufs [2]*text.Buffer, lang *editor.Language) bool {
	keep, old := d.aligned != nil && d.lang == lang, d.at[0] // 换了语言：排好的字、分词状态、小地图都得重来
	d.lang = lang
	if was := old; !d.plain && (!keep || !was.Is(bufs[0])) {
		d.at[0] = bufs[0].Snapshot()
		keep = keep && len(d.at[0].Since(was)) == 0
	}
	if keep {
		return len(d.catchUp(bufs[1], true, false)) > 0
	}
	held, lines := d.steady(false), d.lines
	was := d.at[1]
	d.at[1] = bufs[1].Snapshot()
	es := d.at[1].Since(was)
	if was.Len() > 0 {
		d.follow(mover(was, d.at[1], es))
	}
	d.lines[1] = text.LinesRange(d.at[1], 0, d.at[1].LineCount())
	if d.plain { // 单栏只有一份行
		d.lines[0] = d.lines[1]
	} else {
		d.lines[0] = text.LinesRange(d.at[0], 0, d.at[0].LineCount())
	}
	d.pending = nil
	d.align()
	if held != nil {
		held.moved = [2]lineMap{
			lineMoves(old, d.at[0], d.at[0].Since(old), lines[0], d.lines[0]),
			lineMoves(was, d.at[1], es, lines[1], d.lines[1]),
		}
	} else {
		d.coll.reset()
		d.nav.cur = -1
	}
	d.states, d.depths = [2][]uint64{}, [2][]int{}
	d.cache.reset()
	d.mm.lines, d.guide.last = nil, block{}
	if d.buf == nil || d.sel.side != 1 {
		d.sel, d.extra = selection{}, nil
		d.drop()
	} else { // 就地编辑着、旧的一边变了（暂存了一块、提交了）：光标留着
		d.clampCursors()
	}
	if d.plain {
		d.fold.shift(lineEdits(was, d.at[1], es))
	}
	if held != nil {
		held.back()
	} else {
		d.refold()
	}
	d.search.again()
	return true
}

// lineMoves 是从 was 到 now 改动 es 以后那边的行各去了哪；from、to 是那边改动前后的行。
func lineMoves(was, now text.Snapshot, es text.Edits, from, to []string) (m lineMap) {
	by := len(to) - len(from) // 这处上面的行一共多了几行
	for _, e := range lineEdits(was, now, es) {
		by -= e.add - e.del
		m = append(m, fineEdit(e, from[e.at:e.at+e.del], to[e.at+by:e.at+by+e.add])...)
	}
	return m
}

// catchUp 让新的一边跟上缓冲区 b，只换改了的那几行，返回改了哪几处。carets 是光标们也跟着字挪（别处改的、撤销）；
// ged 自己改字时光标由改的人放。mine 是在这个视图里改的（打字、撤销），不是别处改的。几个光标一起改字（inMulti）时别的跟着行走的东西等都改完了再跟。
func (d *Diff) catchUp(b *text.Buffer, carets, mine bool) text.Edits {
	was := d.at[1]
	if d.aligned == nil || was.Is(b) { // 还没给过内容：等 SetBuffer
		return nil
	}
	now := b.Snapshot()
	es := now.Since(was)
	d.at[1] = now
	if len(es) == 0 {
		return nil
	}
	if d.kept == nil { // 几个光标一起改字时是改第一处以前的样子
		d.kept = d.steady(mine)
	}
	switch move := mover(was, now, es); {
	case !carets:
		d.search.follow(move)
	case was.Len() > 0: // 原来是空的：光标留在开头
		d.follow(move)
	}
	for _, e := range lineEdits(was, now, es) { // 从下往上换：这处下面的行已经是新的了
		end := now.LineCount() - (len(d.lines[1]) - e.at - e.del)
		lines := text.LinesRange(now, end-e.add, end)
		if d.kept != nil {
			d.kept.moved[1] = append(d.kept.moved[1], fineEdit(e, d.lines[1][e.at:e.at+e.del], lines)...)
		}
		d.lines[1] = slices.Replace(d.lines[1], e.at, e.at+e.del, lines...)
		if d.plain {
			d.lines[0] = d.lines[1]
		}
		d.pending = append(d.pending, d.touch(e))
	}
	if !d.inMulti {
		d.verify()
		d.flush()
		if carets {
			d.fold.show(d.extra)
		}
	}
	return es
}

// mover 是新的一边 old 那一版里的位置到 now 里去了哪（text.Edits.Caret）。
func mover(old, now text.Snapshot, es text.Edits) func(pos) pos {
	return func(p pos) pos {
		if p.line >= old.LineCount() {
			return p
		}
		return posAt(now, es.Caret(old, now, min(old.LineStart(p.line)+p.off, old.LineEnd(p.line))))
	}
}

// posAt 是 s 里的偏移 off 在第几行第几个字节。
func posAt(s text.Snapshot, off int) pos {
	line := s.LineOf(off)
	return pos{line, off - s.LineStart(line)}
}

// lineEdits 是改动 es 换了哪几行，从下往上排：换上面的不影响下面的行号，at 用的就是 old 的行号。整行插进来的、删掉的
// 不算上挨着的那行：在折起来的那行前面加一行，折叠跟着挪。
func lineEdits(old, now text.Snapshot, es text.Edits) []lineEdit {
	if n := len(es); n > lineEditsMax || n*old.LineCount() > lineMovesMax {
		es = text.Edits{es.Hull()}
	}
	var out []lineEdit
	for _, c := range es {
		at, end := old.LineOf(c.OldStart), old.LineOf(c.OldEnd)+1
		from, to := now.LineOf(c.NewStart), now.LineOf(c.NewEnd)+1
		if c.OldStart == old.LineEnd(at) && c.NewStart == now.LineEnd(from) { // 从行尾换起：头一行没变
			at, from = at+1, from+1
		}
		if at < end && from < to && c.OldEnd == old.LineStart(end-1) && c.NewEnd == now.LineStart(to-1) { // 换到行首为止
			end, to = end-1, to-1
		}
		e := lineEdit{at: at, del: end - at, add: to - from}
		if k := len(out) - 1; k >= 0 && at < out[k].at+out[k].del { // 和上一处在同一行
			both := out[k].at + out[k].del - at
			out[k].del += e.del - both
			out[k].add += e.add - both
			continue
		}
		out = append(out, e)
	}
	slices.Reverse(out)
	return out
}

// verify 在测试里（verifyLines）看新的一边的行和它那一版的缓冲区一样不一样。
func (d *diffLayer) verify() {
	if !verifyLines {
		return
	}
	if want := text.LinesRange(d.at[1], 0, d.at[1].LineCount()); !slices.Equal(d.lines[1], want) {
		panic(fmt.Sprintf("ged: edited lines differ from the buffer: %q vs %q", d.lines[1], want))
	}
}

// lineEdit 是新的一边第 at 行起的 del 行换成了 add 行；换完以后从第 same 行起颜色没变（touch 填）。
type lineEdit struct{ at, del, add, same int }

// then 把 e 和它之后的 n（n 的行号是 e 以后的）合成一次，盖住两处和它们中间的行。
func (e lineEdit) then(n lineEdit) lineEdit {
	above, below := max(e.at-n.at, 0), max(n.at+n.del-e.at-e.add, 0)
	return lineEdit{at: e.at - above, del: e.del + above + below, add: e.add + above + below + n.add - n.del}
}

// touch 在新的一边的行（d.lines[1]）按 e 换好以后更新分词状态，返回填好 same 的 e；别的记在 pending 里等 flush。
func (d *diffLayer) touch(e lineEdit) lineEdit {
	e.same = d.resync(1, e.at, e.del, e.add)
	return e
}

// flush 让别的跟着行走的东西跟上 pending 里的改动；旧的一边不动，Diff 正看着的几行、展开过的折叠留着（steady.go）。
func (d *Diff) flush() {
	edits := d.pending
	if len(edits) == 0 {
		return
	}
	held := d.kept
	d.pending, d.kept = nil, nil
	e := edits[0] // 盖住每一处的一次改动
	for _, next := range edits[1:] {
		e = e.then(next)
	}
	if d.plain {
		d.fold.shift(edits)
	} else { // 接着上次的对齐重算改动
		if d.al == nil {
			d.al = linediff.NewAligner(d.lines[0], d.lines[1], d.trim)
		} else {
			d.al.Edit(d.lines[1], e.at, e.del, e.add)
		}
		d.setAligned(d.al.Rows(d.lines[0], d.lines[1]))
	}
	d.cache.edited(edits)
	d.guide.last = block{}
	d.clampCursors()
	flat := d.plain && d.rows == nil
	switch {
	case held != nil:
		held.back()
	default:
		d.layRows()
		if flat && d.rows == nil { // 前后都没折：每行占几个屏幕行只换改了的那几行
			d.wrap.edited(e)
		} else {
			d.wrap.redo()
		}
	}
	d.search.edited(e)
}
