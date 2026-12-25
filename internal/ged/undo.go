package ged

import (
	"time"

	"github.com/lemoeade/grove/internal/text"
)

// 撤销分组：一步撤销里有哪几次改动由缓冲区记（text.Buffer.Edit 另起一步，EditJoined 并进上一步），这里只决定这一次并不并：
// 连着打的字、连着删的字、几个光标上一起改的是一步。

// 隔了这么久再打的字不再和前面的合成一步。
const typeGroup = time.Second

type editKind uint8

const (
	editOther editKind = iota
	editTyping
	editDeleting
)

// undoLog 是上一次就地改字：是哪种、什么时候、改完缓冲区是哪一版（不一样就是别处改过，不再往那一步里并）。
type undoLog struct {
	kind editKind
	at   time.Time
	ver  uint64
	some bool // 这一轮 together 里已经改过一处：别的光标上的都并进来
}

// cut 让下一次改字另起一步（挪了光标、点了别处）。
func (u *undoLog) cut() { u.kind = editOther }

// edit 改一次字：和上一次同一种（连着打字、连着删）、隔得不久、中间没别处改过的并进上一步撤销，
// 同一轮里别的光标上改的（multi）也是。没改动字的不算一次。
func (u *undoLog) edit(b *text.Buffer, kind editKind, multi bool, e text.Edit) {
	now, pre := time.Now(), b.Version()
	do := b.Edit
	if pre == u.ver && (multi && u.some || kind != editOther && kind == u.kind && now.Sub(u.at) < typeGroup) {
		do = b.EditJoined
	}
	do(e)
	if v := b.Version(); v != pre {
		u.kind, u.at, u.ver, u.some = kind, now, v, true
	}
}

// undo 撤销（redo 为真时重做）缓冲区上一步，光标放到变了的地方；没有光标（只看着 Diff、丢弃了一处又撤销）时不放，
// 接着按的 J / K 还是跳改动，不会打进文件里，变了的那处成了当前的。
func (d *Diff) undo(s *Style, redo bool) {
	if s.ReadOnly {
		return
	}
	helped := !redo && len(d.helped) > 0 && s.Buf.Version() == d.helpedAt // 撤的是打字以后自己接着做的那一步
	step := s.Buf.Undo
	if redo {
		step = s.Buf.Redo
	}
	if !step() {
		return
	}
	d.hist.cut()
	_, had := d.caret(s)
	if es := d.catchUp(s.Buf, true, true); len(es) > 0 {
		c := changedEnd(d.at[1], es[len(es)-1])
		if !had {
			d.nav.pick(d.rowOfLine(1, c.line))
			d.nav.Show()
			return
		}
		d.sel = selection{side: 1, a: c, b: c}
		if helped {
			d.setCursors(d.helped, len(d.helped)-1)
		}
	}
	d.side, d.goalX, d.reveal = 1, -1, true
}

// changedEnd 是改动 c 换上的字的末尾（撤销、重做后光标放到末了那处的末尾）；整行加回来的放到最后那行的行尾。
func changedEnd(now text.Snapshot, c text.Change) pos {
	end := posAt(now, c.NewEnd)
	if c.OldStart == c.OldEnd && end.off == 0 && c.NewStart < c.NewEnd && posAt(now, c.NewStart).off == 0 {
		return posAt(now, c.NewEnd-1)
	}
	return end
}
