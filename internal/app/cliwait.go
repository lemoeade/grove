package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/cli"
	"github.com/lemoeade/grove/internal/docs"
)

// 终端里的 grove 命令（internal/cli）交进来的文件：开标签、跳到写着的行列；带 --wait 的记下来，标签关了告诉它。

// tabWait 是一个等着 d 关掉的 grove --wait。
type tabWait struct {
	d *docs.Doc
	w *cli.Waiter
}

// openFrom 打开 f（绝对路径的文件），写了行号的跳过去；w 不为 nil 就等它关掉。
func (em EdMod) openFrom(f cli.File, w *cli.Waiter) {
	prev := em.CurrentDoc()
	d := em.OpenPath(f.Path)
	if f.Line > 0 && !d.IsDiffView() {
		same := d == prev
		if same {
			em.markNav()
		}
		em.jumpIn(d, docs.Jump{Line: f.Line - 1, Col: max(f.Col-1, 0)}, same)
	}
	em.waitFor(d, w)
}

// waitFor 等 d 关掉再告诉 w。
func (em EdMod) waitFor(d *docs.Doc, w *cli.Waiter) {
	if w != nil {
		em.st().waits = append(em.st().waits, tabWait{d, w})
	}
}

// waitTick 每拍看等着的标签还在不在：关标签的路很多（⌘W、关其他、文件删了……），一处一处去说会漏。
func (em EdMod) waitTick() {
	st := em.st()
	if len(st.waits) == 0 {
		return
	}
	open := em.LiveDocs()
	st.waits = slices.DeleteFunc(st.waits, func(t tabWait) bool {
		if slices.ContainsFunc(open, func(d *docs.Doc) bool { return d == t.d || d.Key() == t.d.Key() }) { // 镜像提成正本的是另一个 Doc
			return false
		}
		t.w.Closed()
		return true
	})
}

// endWaits 是换工作区、关窗口：存好了的当关掉，还有没保存的断开，等着的那边当没做成（Git 不拿半截的说明去提交）。
func (em EdMod) endWaits() {
	em.waitTick()
	for _, t := range em.st().waits {
		if unsaved(t.d) {
			t.w.Drop()
		} else {
			t.w.Closed()
		}
	}
	em.st().waits = nil
}
