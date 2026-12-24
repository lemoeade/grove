package ged

import (
	"slices"

	"github.com/lemoeade/grove/internal/linediff"
)

// Diff 的内容变了（暂存了一块、文件在别处改了、右边打了字、换了忽略空白）以后，正看着的几行留在原处、展开过的折叠还展开着、
// 当前那处还是原来那处：换之前记下（steady），重新对齐、折叠以后按行号各去了哪放回去（steadied.back）。像素的滚动位置不算数：
// 上面多几行少几行、旁边折起来的露出几行，同一个 ScrollY 看见的就是别的行了。单栏编辑器不用（别处改了它的行时照旧）。

// lineMap 是一边的行换过以后，原来的行号现在是几：照着一处处改动挨个挪（每处的行号是前面几处改完以后的）。
type lineMap []lineEdit

// fate 是原来的一行后来怎么样了。
type fate int

const (
	lineGone    fate = iota // 没了
	lineChanged             // 换成了别的字
	lineSame                // 没动过
)

// to 是原来的第 l 行现在是第几行、怎么样了；没了的给它原来在的地方。
func (m lineMap) to(l int) (now int, how fate) {
	how = lineSame
	for _, e := range m {
		switch {
		case l < e.at:
		case l < e.at+e.del:
			if how = min(how, lineChanged); l-e.at >= e.add {
				how = lineGone
			}
			l = e.at + min(l-e.at, e.add)
		default:
			l += e.add - e.del
		}
	}
	return l, how
}

// fineEdit 把一大段换成一大段的改动 e 细分成真正换了的几处（was、now 是那段旧的、新的行），从下往上：重新读了文件、暂存了几块
// 时，头一处到末一处之间没动过的行也在 e 里，按它挪的话中间的行都错位了。
func fineEdit(e lineEdit, was, now []string) lineMap {
	if e.del < 2 || e.add < 2 {
		return lineMap{e}
	}
	var out lineMap
	for _, h := range slices.Backward(linediff.DiffHunks(was, now, false)) {
		out = append(out, lineEdit{at: e.at + h.OldStart, del: h.OldEnd - h.OldStart, add: h.NewEnd - h.NewStart})
	}
	return out
}

// steadied 是换内容以前正看着的样子。
type steadied struct {
	d     *Diff
	moved [2]lineMap       // 两边的行各去了哪，换内容的时候填
	rows  []heldRow        // 拿来对齐的行，先试前面的
	at    int              // 当前那处改动从新的一边第几行起，-1 没有
	typed int              // 正在这一行打字、撤销（新的一边），它总要露着；-1 不是
	put   func([2]lineMap) // 本来就要滚到别处（Viewport.hold），nil 没有
	opened
}

// heldRow 是看得见的一行和它的顶离视图顶多高。
type heldRow struct {
	Row
	y float32
}

// steady 记下现在正看着的样子。对齐时先试光标那行（正在改的）、不然当前那处改动、不然最上面那行，再往上、往下一行行试：
// 暂存掉的那块折起来了，就按它上面还露着的行。typing 是在这个视图里打字、撤销。单栏编辑器、还没有内容时是 nil。
func (d *Diff) steady(typing bool) *steadied {
	if d.plain || d.aligned == nil {
		return nil
	}
	st := &steadied{d: d, at: -1, typed: -1, opened: d.coll.opened()}
	if d.nav.cur >= 0 && d.nav.cur < len(d.nav.list) {
		st.at = d.nav.list[d.nav.cur].NewStart
	}
	if d.vp.pending() {
		st.put = d.vp.hold()
		return st
	}
	if d.lh <= 0 || d.h <= 0 || d.nrows() == 0 {
		return st
	}
	first := min(d.wrap.rowIndex(int(d.ScrollY/d.lh)), d.nrows()-1)
	last := min(d.wrap.rowIndex(int((d.ScrollY+d.h-1)/d.lh)), d.nrows()-1)
	mid := first
	seen := func(i int) bool { return i >= first && i <= last }
	if i := d.rowShown(1, d.sel.b.line); d.buf != nil && d.sel.side == 1 && seen(i) {
		mid = i
		if typing {
			st.typed = d.sel.b.line
		}
	} else if i := d.nav.curRow(); seen(i) {
		mid = i
	}
	for i := mid; i >= first; i-- {
		st.hold(i)
	}
	for i := mid + 1; i <= last; i++ {
		st.hold(i)
	}
	return st
}

func (st *steadied) hold(i int) {
	d := st.d
	if r := d.row(i); r.Kind != Fold {
		st.rows = append(st.rows, heldRow{r, float32(d.wrap.top(i))*d.lh - d.ScrollY})
	}
}

// back 在两边的行都换好、重新对齐（setAligned）以后叫：接着展开、重新折叠，再把画面和当前那处放回去。
func (st *steadied) back() {
	d := st.d
	d.coll.open = st.reopen(d.aligned, st.moved, len(d.lines[1]))
	d.refold()
	if st.at >= 0 {
		at, _ := st.moved[1].to(st.at)
		d.nav.cur, d.nav.away = d.nav.AtLine(1, at), false
	}
	if st.put != nil {
		st.put(st.moved)
		return
	}
	if st.typed >= 0 { // 撤销到和旧的一样了：它不再挨着改动，别折起来
		l, _ := st.moved[1].to(st.typed)
		d.typed = min(l, len(d.lines[1])-1)
		d.rowOfLine(1, d.typed)
	}
	for _, least := range []fate{lineSame, lineChanged} { // 没动过的行先试：换了字的那块长短也变了，别的行会跟着挪
		for k, r := range st.rows {
			ok := least
			if k == 0 && st.typed >= 0 {
				ok = lineChanged // 正在打字的那行
			}
			if i := st.row(r.Row, ok); i >= 0 {
				d.ScrollY = max(0, float32(d.wrap.top(i))*d.lh-r.y)
				return
			}
		}
	}
	if len(st.rows) > 0 && d.nrows() > 0 { // 看得见的都折起来了（暂存了占满一屏的一块）：折起来的那行放在原来的高度
		d.ScrollY = max(0, float32(d.wrap.top(d.sameRow(st.rows[0].Row, 1, st.moved)))*d.lh-st.rows[0].y)
	}
}

// row 是原来的一行现在是显示的第几行：没了、折起来了、动过的比 least 多是 -1。
func (st *steadied) row(r Row, least fate) int {
	for _, side := range []int{1, 0} {
		if lineOf(r, side) < 0 {
			continue
		}
		if l, how := st.moved[side].to(lineOf(r, side)); how >= least && l < len(st.d.lines[side]) {
			if i := st.d.diffRow(side, l); i >= 0 {
				return i
			}
		}
	}
	return -1
}

// opened 是换内容以前展开过的折叠：新的一边哪些行露着，哪些是展开了才露出来的那几段里的。没展开过时是空的。
type opened struct{ shown, byHand []span }

// span 是新的一边的行 [from, to)。
type span struct{ from, to int }

// opened 记下现在展开了的。显示全文时按收起来的样子算。
func (cl *Collapse) opened() (o opened) {
	if len(cl.open) == 0 {
		return o
	}
	rows, _ := linediff.FoldRows(cl.d.aligned, Context, cl.open)
	hand := false // 这一段没改的展开过
	for i, r := range rows {
		same := r.Kind == Same || r.Kind == Fold
		if same && (i == 0 || rows[i-1].Kind != Same && rows[i-1].Kind != Fold) {
			_, hand = cl.open[r.Old]
		}
		if r.New < 0 || r.Kind == Fold {
			continue
		}
		o.shown = addLine(o.shown, r.New)
		if same && hand {
			o.byHand = addLine(o.byHand, r.New)
		}
	}
	return o
}

// addLine 把第 l 行接在 ss 后面，挨着的并成一段。
func addLine(ss []span, l int) []span {
	if k := len(ss) - 1; k >= 0 && ss[k].to == l {
		ss[k].to++
		return ss
	}
	return append(ss, span{l, l + 1})
}

// reopen 是重新对齐以后该展开哪几段：一段没改的行里有展开过的，两头原来连着露的还露着，整段都露着的整段展开。没改的段
// 会合起来（中间那块暂存了）、会分开（在展开的段里改了一行），所以按行算，不按段。n 是新的一边现在有几行。
func (o opened) reopen(aligned []Row, moved [2]lineMap, n int) map[int]Reveal {
	open := map[int]Reveal{}
	if len(o.byHand) == 0 {
		return open
	}
	mark := func(ss []span) []bool {
		out := make([]bool, n)
		for _, s := range ss {
			for l := s.from; l < s.to; l++ {
				if now, how := moved[1].to(l); how != lineGone && now < n {
					out[now] = true
				}
			}
		}
		return out
	}
	shown, byHand := mark(o.shown), mark(o.byHand)
	for i := 0; i < len(aligned); {
		if aligned[i].Kind != Same {
			i++
			continue
		}
		e, hand := i, false
		for ; e < len(aligned) && aligned[e].Kind == Same; e++ {
			hand = hand || byHand[aligned[e].New]
		}
		if hand {
			top, bottom := 0, 0
			for i+top < e && shown[aligned[i+top].New] {
				top++
			}
			for e-bottom > i && shown[aligned[e-bottom-1].New] {
				bottom++
			}
			rv := Reveal{Top: top, Bottom: bottom, All: top == e-i}
			if i > 0 { // 挨着改动的那几行本来就露着
				rv.Top = max(top-Context, 0)
			}
			if e < len(aligned) {
				rv.Bottom = max(bottom-Context, 0)
			}
			if rv != (Reveal{}) {
				open[aligned[i].Old] = rv
			}
		}
		i = e
	}
	return open
}
