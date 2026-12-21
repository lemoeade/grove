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
	c := wui.Current()
	takes := func() bool { // 不往链接指的地方放
		tr := now()
		return !t.tree.Filtering() && (tr.Root || tr.Dir && !tr.Linked && !tr.DirLink())
	}
	if tr := now(); !tr.Root && !tr.Dir {
		return style.Attr{}
	}
	dir := func() (*app.Repo, string) {
		if tr := now(); !tr.Root {
			return tr.Repo, tr.Path
		}
		return now().Repo, ""
	}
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
		// 不是拖进它自己里面；链接目录里面的只能复制出来
		if app.DropInside(*d, r, to) || d.Linked() && !copies {
			return state{}
		}
		return state{over: true, copies: copies}
	})
	el.OnDragOver(scoped2(func(d app.TreeDrag, over bool) {
		if over && d.Repo != nil && takes() {
			drag.Set(&d)
		} else {
			drag.Set(nil)
		}
	}))
	el.OnFileDragOver(scoped1(func(over bool) { outside.Set(over && takes()) }))
	el.OnDrop(scoped2(act2(func(d app.TreeDrag, _ wui.Point) {
		if takes() {
			r, to := dir()
			t.tree.DropTree(d, r, to, alt())
		}
	})))
	el.OnFileDrop(scoped1(act1(func(paths []string) {
		if takes() {
			r, to := dir()
			t.tree.DropFiles(paths, r, to)
		}
	})))

	open := act(func() { t.tree.OpenDropRow(now()) })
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
	tint := theme().Accent.Alpha(0.12)
	return style.Dynamic(func() style.Attr {
		switch v := st.Get(); {
		case v.copies:
			return style.Of(style.Background(tint), style.Cursor(style.CursorCopy))
		case v.over:
			return style.Background(tint)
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
	col := accentInk(theme())
	slot.DrawOver(func(p *wui.Painter, b wui.Rect) {
		switch line.Peek() {
		case above:
			p.Fill(wui.Rect{X: b.X + 4, Y: b.Y - 1, W: b.W - 8, H: 2}, col, 1)
		case below:
			p.Fill(wui.Rect{X: b.X + 4, Y: b.Y + b.H - 1, W: b.W - 8, H: 2}, col, 1)
		}
	})
	wui.Watch(line.Get, func(_, _ int) { slot.Repaint() })
}
