package ged

import (
	"time"

	"github.com/lemoeade/grove/internal/text"
)

// 撤销分组：mygo 的 Buffer.Edit 每次都是一步（打字合并它没导出），连着打的字、连着删的字、一个 Transact 里的
// 几次 Edit 我们自己记成一步，撤销时按记的步数连着撤。

// 隔了这么久再打的字不再和前面的合成一步。
const typeGroup = time.Second

type editKind uint8

const (
	editOther editKind = iota
	editTyping
	editDeleting
)

// undoLog 是就地编辑的撤销分组：我们最近的几步撤销 / 重做各合了几次 Buffer.Edit，和上一次改字的种类、时候。
// 缓冲区在别处（文件标签）改过时记的就不算了。
type undoLog struct {
	d     *Diff
	kind  editKind  // 上一次改字是哪种（连着打字、连着删合成一步撤销）
	at    time.Time // 上一次改字的时候
	ver   uint64    // 我们上次改完 / 撤销完缓冲区的版本：不一样就是别处改过
	undos []int     // 我们最近的几步撤销各是几次 Buffer.Edit（连着打的字合成一步）
	redos []int
}

// cut 让下一次改字另起一步（挪了光标、点了别处）。
func (u *undoLog) cut() { u.kind = editOther }

// sync 在缓冲区别处改过时丢掉记的几步：它们已经不是缓冲区最近的了。
func (u *undoLog) sync(b *text.Buffer) {
	if b.Version() != u.ver {
		u.undos, u.redos = nil, nil
	}
}

// edit 做一次 Buffer.Edit（do），记进撤销分组：和上一次同一种（连着打字、连着删）、隔得不久、中间没别处改过的
// 合进上一步。没改动字的不记。
func (u *undoLog) edit(b *text.Buffer, kind editKind, do func()) {
	now := time.Now()
	merge := kind != editOther && kind == u.kind && now.Sub(u.at) < typeGroup && b.Version() == u.ver
	u.sync(b)
	pre := b.Version()
	do()
	if b.Version() == pre {
		return // 字没变（换成一样的字）：mygo 没记撤销步，我们也不记，不然撤销会白按一下、之后各步错开
	}
	if merge && len(u.undos) > 0 {
		u.undos[len(u.undos)-1]++
	} else {
		u.undos = append(u.undos, 1)
	}
	u.redos = nil
	u.kind, u.at, u.ver = kind, now, b.Version()
}

// undoMark 是撤销分组在一串 Edit 之前的样子（squash 按它把这串合成一步）。
type undoMark struct{ n, last int }

// mark 记下现在的撤销分组（b 不是 nil 时先 sync）。
func (u *undoLog) mark(b *text.Buffer) undoMark {
	if b != nil {
		u.sync(b)
	}
	m := undoMark{n: len(u.undos)}
	if m.n > 0 {
		m.last = u.undos[m.n-1]
	}
	return m
}

// squash 把 m 以后记的几步合成一步（几次 Edit 在一个 Transact 里：撤销时是一步）；第一次 Edit 合进了 m 那时的
// 最后一步的，合起来还算那一步。
func (u *undoLog) squash(m undoMark) {
	if len(u.undos) < m.n {
		return
	}
	merged := m.n > 0 && u.undos[m.n-1] != m.last
	if len(u.undos) == m.n && !merged {
		return // 这串里一次也没改动字
	}
	u.undos = u.undos[:m.n]
	if merged {
		u.undos[m.n-1] = m.last + 1
	} else {
		u.undos = append(u.undos, 1)
	}
}

// group 让 f 里的几次 Edit（一个 Transact）在撤销分组里算一步。
func (u *undoLog) group(b *text.Buffer, f func()) {
	u.sync(b)
	n0 := len(u.undos)
	f()
	if len(u.undos) > n0+1 {
		u.undos = append(u.undos[:n0], 1)
	}
}

// undo 撤销（redo 为真时重做）缓冲区上一步：连着打的字一起撤（undos 记着我们这几步各合了几次 Edit），
// 光标放到变了的地方。
func (u *undoLog) undo(s *Style, redo bool) {
	d := u.d
	if s.ReadOnly {
		return
	}
	u.sync(s.Buf) // 别处改过：只撤一步
	from, to := &u.undos, &u.redos
	step := s.Buf.Undo
	if redo {
		from, to, step = to, from, s.Buf.Redo
	}
	n := 1
	if k := len(*from); k > 0 {
		n = (*from)[k-1]
		*from = (*from)[:k-1]
	}
	before := d.lines[1]
	done := 0
	for range n {
		if !step() {
			break
		}
		done++
	}
	if done == 0 {
		return
	}
	*to = append(*to, done)
	u.ver, u.kind = s.Buf.Version(), editOther
	now := linesOf(s.Buf)
	c := changedEnd(before, now)
	d.update(d.lines[0], now)
	d.keyTo(s.Buf)
	d.sel = selection{side: 1, a: c, b: c}
	d.side, d.goalX, d.reveal = 1, -1, true
}
