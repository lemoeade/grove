package app

import (
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是「回到上次改动的地方」（nav.lastEdit）：记着最近一次改在哪个标签的哪里，之后别处的改动会挪它，标签关了再打开那个文件。
//
// 改动从缓冲区看出来（每帧和上一帧比），不分是打字、粘贴还是撤销；光标不在改的那处的不算（保存时的格式化、全部替换），
// 重新读了文件的也不算。

// lastEdit 是最近一次改动。
type lastEdit struct {
	key            docs.Key // 在哪个标签里改的（Diff 里改的是那个 Diff）；空的是还没改过
	root, rel, abs string   // 改的是哪个文件：标签关了照它打开
	pos            text.Pos // 改在哪；at 不是空的时要先照它挪
	buf            *text.Buffer
	at             text.Snapshot // off 对着的那一版；标签关了放掉，pos 是那时的
	off            int
}

// where 是改动的地方现在在哪。
func (l *lastEdit) where() text.Pos {
	if l.at.Zero() {
		return l.pos
	}
	now := l.buf.Snapshot()
	return l.buf.Pos(now.Since(l.at).At(l.off))
}

// editSeen 是一个标签上一帧的文字。
type editSeen struct {
	buf  *text.Buffer
	at   text.Snapshot
	read int // 第几次读进来的（Doc.Gen）
}

func editSeenKey() docs.ExtKey[editSeen] { return docs.ExtKey[editSeen]{Name: "app.editSeen"} }

// noteEdit 看画着的标签 d 从上一帧到现在改了没有，用户在里面（focused）改了就记下来。
func (em EdMod) noteEdit(d *docs.Doc, focused bool) {
	f := d
	if d.IsDiffView() {
		f = diffFile(d)
	}
	if f == nil || !f.IsFile() || f.Buf == nil {
		return
	}
	seen, n := docs.Ext(d, editSeenKey()), f.Gen.Count()
	if seen.buf == f.Buf && seen.read == n && seen.at.Is(f.Buf) {
		return
	}
	was, now := *seen, f.Buf.Snapshot()
	*seen = editSeen{buf: f.Buf, at: now, read: n}
	if !focused || was.buf != f.Buf || was.read != n {
		return
	}
	at := f.Caret()
	if f != d {
		line, off, ok := d.DiffModel.View.Caret()
		if !ok {
			return
		}
		at = f.Buf.Offset(text.Pos{Line: line, Col: off})
	}
	for _, c := range now.Since(was.at) {
		if c.NewStart <= at && at <= c.NewEnd {
			em.st().last = lastEdit{key: d.Key(), root: f.Root, rel: f.Rel, abs: f.Abs, buf: f.Buf, at: now, off: at}
			return
		}
	}
}

// editClosed 是标签 d 关了：最近一次改动在它里面的话只留位置，不拉着它的文字。
func (em EdMod) editClosed(d *docs.Doc) {
	if l := &em.st().last; !l.at.Zero() && l.key == d.Key() {
		l.pos, l.buf, l.at = l.where(), nil, text.Snapshot{}
	}
}

// editMoved 是 root 的 from（文件或目录）换成了 to：最近一次改动跟着走。
func (l *lastEdit) editMoved(root, from, to string) {
	if l.rel != "" && l.root == root && files.Under(l.rel, from) {
		l.rel = to + l.rel[len(from):]
		l.abs = docs.NewFile(root, l.rel).Abs
	}
}

// CanGoToLastEdit 是有上次改动的地方可回：改过，标签还开着或者那个文件的仓库还在（仓库外的照路径打开）。
func (em EdMod) CanGoToLastEdit() bool {
	l := &em.st().last
	if l.key == (docs.Key{}) {
		return false
	}
	g, _ := em.locate(l.key)
	return g != nil || l.root == "" || em.a.RepoFor(l.root) != nil
}

// GoToLastEdit 回到上次改动的地方；‹ 退得回来。
func (em EdMod) GoToLastEdit() {
	if !em.CanGoToLastEdit() {
		return
	}
	l, prev := em.st().last, em.CurrentDoc()
	pos := l.where()
	em.markNav()
	d := em.reuse(l.key, false)
	switch {
	case d != nil:
	case l.root == "":
		d = em.openPath(l.abs, false)
	default:
		d = em.OpenFile(em.a.RepoFor(l.root), l.rel, false)
	}
	em.a.Win().showEditor()
	em.a.Win().RequestFocus(FocusEditor)
	if d.IsDiffView() {
		if d.UsingGed() {
			d.DiffModel.View.GoToLine(pos.Line)
		}
		return
	}
	em.jumpIn(d, docs.Jump{Line: pos.Line, Col: pos.Col}, d == prev)
}
