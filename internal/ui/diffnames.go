package ui

import (
	"cmp"
	"path/filepath"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 两边各是什么：两样不同的东西比（两个文件、冲突的两边、两个提交）时名字写在各自那栏上面，一个文件的旧和新只在状态栏上写一项（comparedOf）。

const sidesMax = 360 // 状态栏那一项最宽多少，提交标题太长的截断

// sideNames 是 Diff 两栏上面各写什么，和指着时的整句；零值是上面不写。
type sideNames struct{ name, tip [2]string }

// namesShown 是标签 d 的两栏上面写着名字：比较两个文件（本地历史除外）、冲突的两边、两个提交（或一个提交和工作树），
// 而且现在画的是一行行的 diff（图片、二进制、空文件的说明页上面没有两栏）。
func namesShown(d *docs.Doc) bool {
	if d.DiffModel == nil || d.DiffEmpty() || d.ImgDiff != nil {
		return false
	}
	return d.TwoSides() || d.Change.Kind == git.InCommit && d.Change.Range
}

// sideNamesOf 是标签 d 两栏上面的名字；r 是它的仓库（可能没有）。
func sideNamesOf(actTree app.TreeMod, d *docs.Doc, r *app.Repo) (n sideNames) {
	ch := d.Change
	switch {
	case !namesShown(d):
	case app.IsCompare(d):
		n.name = actTree.CompareNames(d)
		n.tip = [2]string{d.Abs, cmp.Or(app.CompareRight(d), n.name[1])}
	case r == nil:
	case ch.Kind == git.Conflict:
		n.name[0], n.name[1] = conflictNames(r)
		n.tip = [2]string{stagesTip(r), stagesTip(r)}
	default:
		n.name[0], n.tip[0] = commitName(r, ch.Parent)
		if n.name[1], n.tip[1] = commitName(r, ch.Commit); ch.Work != "" {
			n.name[1], n.tip[1] = filepath.Base(ch.Work), i18n.T("工作树里磁盘上的文件（包括没提交的改动）")
		}
	}
	return n
}

// commitName 是比较的一头：HEAD、标签、分支的名字或短哈希，后面接它的标题；tip 写短哈希和整个标题。
func commitName(r *app.Repo, hash string) (name, tip string) {
	name, tip = endName(r, hash, git.Short(hash)), git.Short(hash)
	if title := app.CommitTitle(r, hash); title != "" {
		return name + " · " + title, tip + "  " + title
	}
	return name, tip
}

// conflictNames 是仓库 r 的冲突两边叫什么：HEAD 那边、合进来的那边。变基时 HEAD 那边是上游，合进来的是正在重放的那个提交；
// 不是这几种操作停下来的（应用贮藏）右边说不出是哪。
func conflictNames(r *app.Repo) (head, in string) {
	p := r.Extra.Progress
	stopped := git.Short(p.Head)
	if p.Subject != "" {
		stopped += " · " + p.Subject
	}
	head = r.HeadName()
	switch r.Extra.Ongoing {
	case git.Merging:
		in = p.From
	case git.Rebasing:
		head, in = p.Onto, stopped
	case git.CherryPicking:
		in = stopped
	case git.Reverting:
		in = i18n.Tf("还原 %s", stopped)
	}
	return cmp.Or(head, "HEAD"), cmp.Or(in, i18n.T("合进来的"))
}

// conflictSides 是编辑器里冲突块的上半、下半各是谁的：“我的 · paging”“他们的 · main”，说不出是哪个分支的只写谁的。
type conflictSides struct {
	below        bool // 我的在下半（app.MineBelow）
	upper, lower string
}

// tip 是“用我的”（mine）/“用他们的”的提示：第一行是哪个分支的，下面是 about。
func (c conflictSides) tip(about string, mine bool) string {
	if mine == c.below {
		return c.lower + "\n" + about
	}
	return c.upper + "\n" + about
}

// conflictSidesOf 是标签 d 里的冲突两边是谁的（r 是它的仓库，nil 是不在仓库里）。变基时 HEAD 那边是上游，我的是正在变基的分支。
func conflictSidesOf(ops app.OpsMod, r *app.Repo, d *docs.Doc) conflictSides {
	out := conflictSides{below: ops.MineBelow(d)}
	var head, in string
	if r != nil {
		p := r.Extra.Progress
		switch r.Extra.Ongoing {
		case git.Merging:
			head, in = r.HeadName(), p.From
		case git.Rebasing:
			head, in = p.Onto, cmp.Or(p.Branch, git.Short(p.Head))
		case git.CherryPicking:
			head, in = r.HeadName(), git.Short(p.Head)
		case git.Reverting:
			head, in = r.HeadName(), i18n.Tf("还原 %s", git.Short(p.Head))
		default:
			if out.below { // 放回贮藏
				head, in = r.HeadName(), i18n.T("贮藏")
			}
		}
	}
	named := func(who, name string) string {
		if name == "" {
			return who
		}
		return who + " · " + name
	}
	mine, theirs := i18n.T("我的"), i18n.T("他们的")
	if out.below {
		mine, theirs = theirs, mine
	}
	out.upper, out.lower = named(mine, head), named(theirs, in)
	return out
}

// namesBar 是两栏上面的那一条：各写各那栏的名字，中间的线跟着 diff 里那道（拖它时一起动）；统一的一栏时两个名字挨着写。
func (m *area) namesBar(d *docs.Doc) {
	names := read(func() sideNames {
		return sideNamesOf(m.tree, d, m.ed.RepoOf(d))
	})
	left := read(func() float32 { return edViewOf(d).differ().LeftWidth() })
	when(func() bool { return names.Get() != sideNames{} }, func() {
		t := theme()
		name := func(i int) wui.Element {
			return wui.Text(func() string { return names.Get().name[i] }).
				Style(style.FontSize(noteFont), style.TextColor(t.TextMuted), oneLine()).Tooltip(func() string { return names.Get().tip[i] })
		}
		row := wui.Row().Style(style.Height(noticeH), style.NoShrink(true), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0), style.BorderColor(t.Border))
		row.Children(func() {
			wui.Show(func() bool { return left.Get() > 0 }, func() {
				wui.Row().Style(style.Width(left), style.NoShrink(true), style.PaddingX(barPadX)).Children(func() { name(0) })
				wui.Box().Style(style.Width(1), style.AlignSelf(style.Stretch), style.NoShrink(true), style.Background(t.Border))
				wui.Row().Style(style.Grow(1), style.MinWidth(0), style.PaddingX(barPadX)).Children(func() { name(1) })
			}, func() {
				wui.Row().Style(style.Grow(1), style.MinWidth(0), style.PaddingX(barPadX), style.Gap(6)).Children(func() {
					name(0)
					wui.Text("↔").Style(style.FontSize(noteFont), style.TextColor(faintInk(t)), style.NoShrink(true))
					name(1)
				})
			})
		})
	})
}
