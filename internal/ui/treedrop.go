package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 文件树的拖放：选中的行拖得走（没选中的行按住拖是拖着选），仓库行拖着调顺序，文件 / 目录行拖到目录行、仓库行上
// 移过去或复制过去；从访达拖进来的也接。筛选时不拖不放。

// dragSource 让 el（now 那一行）按下之前就选中着时拖得走，返回拖着它时原来那行的样子：淡一半。
func (t *fileTree) dragSource(el wui.Element, now func() app.TreeRow) style.Attr {
	moving := wui.NewSignal(false)
	dragFrom(el, func() any {
		switch tr := now(); {
		case !t.press.chosen || t.tree.Filtering():
			return nil
		case tr.Root:
			return app.RepoDrag{Repo: tr.Repo}
		default:
			return t.tree.TreeDragOf(tr)
		}
	}, act1(func(on bool) {
		moving.Set(on)
		t.dragging.Set(on)
		t.tree.NoteTreeDrag(on)
	}))
	return style.Dynamic(func() style.Attr {
		if moving.Get() {
			return style.Opacity(0.5)
		}
		return style.Attr{}
	})
}

// dropTarget 让 el（目录行或仓库行，仓库行是仓库根目录）接住拖过来的：文件树里拖的移过来、别的仓库来的或按着 ⌥ 的
// 复制过来（DropTree），访达拖进来的复制 / 移过来（DropFiles）。返回拖在上面时的样子：淡淡的强调色，
// 松手会复制时是复制的光标。停在收起的行上半秒展开它。
func (t *fileTree) dropTarget(el wui.Element, now func() app.TreeRow) style.Attr {
	if tr := now(); !tr.Root && !tr.Dir {
		return style.Attr{}
	}
	return t.dropInto(el, dropPlace{
		takes: func(wui.Point) bool { // 不往链接指的地方放
			tr := now()
			return !t.tree.Filtering() && (tr.Root || tr.Dir && !tr.Linked && !tr.DirLink())
		},
		dir: func() (*app.Repo, string) {
			if tr := now(); !tr.Root {
				return tr.Repo, tr.Path
			}
			return now().Repo, ""
		},
		dwell: func() { t.tree.OpenDropRow(now()) },
	})
}

// dropOnRepo 让列表空着的地方（box）也接：只有一个仓库时没有仓库行，放在这里是放到仓库根目录。指针在里面几层的行上时不接
// （看不出放到哪），访达拖来的照窗口的规矩开（OpenArgs）；几个仓库时一直这样。返回拖在上面时的样子。
func (t *fileTree) dropOnRepo(box wui.Element) style.Attr {
	return t.dropInto(box, dropPlace{
		takes: func(at wui.Point) bool { return t.wsp.OneRepo() != nil && !t.tree.Filtering() && t.atRoot(at) },
		dir:   func() (*app.Repo, string) { return t.wsp.OneRepo(), "" },
		other: func(paths []string) { t.menus.space.OpenArgs(paths, "") },
	})
}

// atRoot 是窗口里的 at 在最外一层的行上，或者在所有的行下面。
func (t *fileTree) atRoot(at wui.Point) bool {
	first, end := t.list.Visible()
	for i := max(first, 0); i < min(end, len(t.rows)); i++ {
		if r, ok := t.mounted[t.rows[i].Key()]; ok {
			if b := r.Element().Bounds(); at.Y >= b.Y && at.Y < b.Y+b.H {
				return t.rows[i].Parent < 0
			}
		}
	}
	return true
}

// dropPlace 是一处放下的地方。
type dropPlace struct {
	takes func(at wui.Point) bool    // 指针在 at 时接不接
	dir   func() (*app.Repo, string) // 放到哪个仓库的哪个目录
	dwell func()                     // 停在上面半秒做什么，可以没有
	other func(paths []string)       // 不接时访达拖来的怎么办，可以没有
}

// dropInto 让 el 接拖过来的，放到 p 说的地方。
func (t *fileTree) dropInto(el wui.Element, p dropPlace) style.Attr {
	c, dir := wui.Current(), p.dir
	alt := func() bool { return c.Modifiers()&wui.Alt != 0 }

	type state struct{ over, copies bool }
	drag := wui.NewSignal[*app.TreeDrag](nil)
	outside := wui.NewSignal(false) // 访达拖着的在上面
	st := wui.NewMemo(func() state {
		d := drag.Get()
		if d == nil {
			return state{over: outside.Get()}
		}
		r, to := dir()
		copies := app.DropCopies(*d, r, alt())
		// 不是拖进它自己里面、本来就在这里；链接目录里面的只能复制出来
		if r == nil || app.DropInside(*d, r, to) || !copies && (d.Linked() || app.DropStays(*d, to)) {
			return state{}
		}
		return state{over: true, copies: copies}
	})
	el.OnDragMove(scoped2(func(d app.TreeDrag, at wui.Point) {
		switch {
		case d.Repo == nil || !p.takes(at):
			drag.Set(nil)
		case drag.Peek() == nil:
			drag.Set(&d)
		}
	}))
	el.OnDragOver(scoped2(func(_ app.TreeDrag, over bool) {
		if !over {
			drag.Set(nil)
		}
	}))
	var last wui.Point // 访达拖着的最后在哪：放下时只说有哪些文件
	el.OnFileDragMove(scoped1(func(at wui.Point) {
		last = at
		outside.Set(p.takes(at))
	}))
	el.OnFileDragOver(scoped1(func(over bool) {
		if !over {
			outside.Set(false)
		}
	}))
	el.OnDrop(scoped2(act2(func(d app.TreeDrag, at wui.Point) {
		if p.takes(at) {
			r, to := dir()
			t.tree.DropTree(d, r, to, alt())
		}
	})))
	el.OnFileDrop(scoped1(act1(func(paths []string) {
		if p.takes(last) {
			r, to := dir()
			t.tree.DropFiles(paths, r, to)
		} else if p.other != nil {
			p.other(paths)
		}
	})))

	open := act(func() {
		if p.dwell != nil {
			p.dwell()
		}
	})
	stop := func() {}
	wui.Watch(st.Get, func(v, was state) {
		if v.over == was.over {
			return
		}
		stop()
		stop = func() {}
		if v.over {
			stop = c.After(app.TreeDwell, open)
		}
	})
	wui.OnCleanup(func() { stop() })
	here := dropLook(theme())
	return style.Dynamic(func() style.Attr {
		switch v := st.Get(); {
		case v.copies:
			return style.Of(here, style.Cursor(style.CursorCopy))
		case v.over:
			return here
		}
		return style.Attr{}
	})
}

// repoDropTarget 让仓库行 el 接拖着的别的仓库行：停在上半 / 下半画一条插入线（画在 slot 上，插到它前面 / 后面），松手才挪
// （AfterFrame，列表画完再挪）。挪不了的（同一个位置、跨了工作区文件和"添加仓库"两组）不画线，松手不动；跨组的给个提示。
func (t *fileTree) repoDropTarget(el, slot wui.Element, r *app.Repo) {
	const (
		none = iota
		above
		below
	)
	line := wui.NewSignal(none)
	after := func(at wui.Point) bool { b := el.Bounds(); return at.Y > b.Y+b.H/2 }
	el.OnDragMove(scoped2(func(d app.RepoDrag, at wui.Point) {
		to := none
		if low := after(at); !t.tree.Filtering() && t.repos.CanMoveRepoNear(d.Repo, r, low) {
			to = above
			if low {
				to = below
			}
		}
		line.Set(to)
	}))
	el.OnDragOver(func(_ app.RepoDrag, over bool) {
		if !over {
			line.Set(none)
		}
	})
	el.OnDrop(scoped2(act2(func(d app.RepoDrag, at wui.Point) {
		line.Set(none)
		if d.Repo == r || t.tree.Filtering() {
			return
		}
		if low := after(at); t.repos.CanMoveRepoNear(d.Repo, r, low) {
			to := t.repos.RepoNear(d.Repo, r, low)
			t.app.AfterFrame(func() { t.repos.MoveRepo(d.Repo, to) })
		} else if t.repos.InWsFile(d.Repo) != t.repos.InWsFile(r) {
			t.app.SayNot(i18n.T("工作区文件里的仓库和后来添加的各排各的"))
		}
	})))
	col := accentLine(theme())
	slot.DrawOver(func(p *wui.Painter, b wui.Rect) {
		switch line.Peek() {
		case above:
			p.Fill(wui.Rect{X: b.X + 4, Y: b.Y - 1, W: b.W - 8, H: dropLineW}, col, 1)
		case below:
			p.Fill(wui.Rect{X: b.X + 4, Y: b.Y + b.H - 1, W: b.W - 8, H: dropLineW}, col, 1)
		}
	})
	wui.Watch(line.Get, func(_, _ int) { slot.Repaint() })
}
