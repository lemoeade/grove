package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 没有标记可以一处处解决的冲突（app.WholeOf）在冲突条上的样子，和 Git 栏、文件树右键菜单里选一边的那几项。动作在 app/conflictwhole.go。

// takeWord 是“整个用一边的”一项：选哪边、写什么、前面的点是什么颜色（和编辑器里的冲突块一样，conflictFill）。
type takeWord struct {
	side  app.ConflictSide
	label string // “用我的 · main”
	short string // “用我的”：分支名太长时条上只写它
	name  string
	ink   s.Color
}

// takeWords 是仓库 r 的冲突整个用一边的两项，我的在前。变基时 HEAD 那边是上游，我的是合进来的。不是停下来的操作留下的
// （放回贮藏、终端里做的）说不出哪边是谁的：照位置说，HEAD 那边在前。
func takeWords(r *app.Repo) [2]takeWord {
	t := theme()
	head, in := app.ConflictNames(r)
	if r.Extra.Ongoing == git.NoOp {
		return [2]takeWord{
			{side: app.HeadSide, label: i18n.Tf("用 %s 的", head), short: i18n.T("用 HEAD 的"), name: head, ink: t.Success},
			{side: app.InSide, label: i18n.T("用合进来的"), short: i18n.T("用合进来的"), ink: modifiedColor(t)},
		}
	}
	named := func(short, name string) string {
		if name == "" {
			return short
		}
		return short + " · " + name
	}
	mine, theirs := i18n.T("用我的"), i18n.T("用他们的")
	if r.Extra.Ongoing == git.Rebasing {
		return [2]takeWord{
			{side: app.InSide, label: named(mine, in), short: mine, name: in, ink: t.Success},
			{side: app.HeadSide, label: named(theirs, head), short: theirs, name: head, ink: modifiedColor(t)},
		}
	}
	return [2]takeWord{
		{side: app.HeadSide, label: named(mine, head), short: mine, name: head, ink: t.Success},
		{side: app.InSide, label: named(theirs, in), short: theirs, name: in, ink: modifiedColor(t)},
	}
}

// takeMax 是条上“用我的 · 分支名”最多多宽，再长只写“用我的”，名字在提示里。
const takeMax = 200

func (w takeWord) onBar() string {
	if markedActionW(w.label) > takeMax {
		return w.short
	}
	return w.label
}

// wholeSays 是冲突条上说这个文件怎么了的一句。
func wholeSays(r *app.Repo, w app.Whole) string {
	lost, has := app.SideName(r, app.HeadSide), app.SideName(r, app.InSide)
	if w.Lost == app.InSide {
		lost, has = has, lost
	}
	said := ""
	switch w.Kind {
	case app.WholeOne:
		if w.Moved {
			return i18n.Tf("只有 %s 里有叫这个名字的文件", has)
		}
		return i18n.Tf("%s 里删掉了这个文件，%s 里改过", lost, has)
	case app.WholeNone:
		return i18n.T("两边都没有留下这个文件：删掉了，或者改了名")
	case app.WholeMissing:
		return i18n.T("两边都改了这个文件，工作区里却没有它了")
	case app.WholeImage:
		said = i18n.T("两边都换了这张图")
	case app.WholeBinary:
		said = i18n.T("两边都改了这个二进制文件")
	case app.WholePlain:
		if w.Marks > 0 {
			return i18n.Tn("两边都改了这个文件，里面有 %d 处冲突标记，在这里改不了", w.Marks)
		}
		said = i18n.T("两边都改了这个文件，里面没有冲突标记")
	default: // 还在看，马上就有
		return ""
	}
	if w.Now != app.NoSide {
		said = i18n.Tf("%s，现在是 %s 的", said, app.SideName(r, w.Now))
	}
	return said
}

// whole 是没有标记可以解决的冲突的条：只有一边有的给“保留”“删除…”，选哪个都算解决了，都不是主按钮：该选哪个只有用户知道；
// 两边都有的给用哪边的，来回换都行，再标记为已解决。w 是哪一种，现在是哪边的一直照 app 的来。
func (p mergeParts) whole(w app.Whole) {
	r, rel := p.repo(), p.d.Rel
	says := read(func() string {
		if r.Gone() {
			return ""
		}
		return wholeSays(r, p.ops.WholeOf(p.d))
	})
	wui.Text(says).Style(s.FontSize(noteFont), s.FontWeight(600), oneLine()).Tooltip(says)
	if w.Kind == app.WholeOne {
		wui.Spacer()
		bannerButton(i18n.T("保留"), i18n.T("留下这个文件（git add），算解决了"), nil, false, func() { p.ops.KeepFile(r, rel) })
		bannerButton(i18n.T("删除…"), i18n.T("按删除提交（git rm，会先问），算解决了"), nil, false, func() { p.ops.DropFile(r, rel) }).
			Style(s.Margin(0, 0, 0, mergeIconGap-mergeGap))
		p.stages()
		return
	}
	mark := i18n.T("标记为已解决")
	var items []barItem
	if w.Kind != app.WholeNone && w.Kind != app.WholeLook {
		for i, word := range takeWords(r) {
			label := word.onBar()
			take := func() { p.ops.TakeSide(r, rel, word.side) }
			why := func() string {
				if p.ops.WholeOf(p.d).Now == word.side {
					return i18n.T("现在就是这一份")
				}
				return ""
			}
			tip := i18n.T("把工作区里的换成这一边的，标记之前可以来回换")
			if label != word.label {
				tip = word.name + "\n" + tip
			}
			items = append(items, barItem{
				width: func() float32 { return markedActionW(label) }, fold: 1 + i,
				draw: func() { markedAction(word.ink, label, tip, why, take) },
				item: func(m menu) { m.Item(word.label).Disabled(why() != "").Do(take) },
			})
		}
	}
	wui.Box().Style(s.Width(mergeIconGap), s.NoShrink(true))
	barItems(func() float32 {
		room := p.room()
		if room <= 0 {
			return 0
		}
		return max(1, room-textWidth(says.Get(), s.FontSize(noteFont), s.FontWeight(600))-mergeIconGap-bannerButtonW(mark)-rowToolSize-5*mergeGap)
	}, mergeGap, items)
	wui.Spacer()
	p.resolve(mark)
	p.stages()
}

// takeItems 是冲突的文件 ch 在右键菜单里选一边的几项：只有一边有的是保留、删除，两边都有的整个换成一边的；子模块、哪边都没有的没有。
func (c *ctxMenus) takeItems(m menu, r *app.Repo, ch git.Change) {
	switch {
	case ch.Sub != "" || ch.NoHead() && ch.NoIn():
	case ch.OneSide():
		m.Item(i18n.T("保留文件")).Do(func() { c.ops.KeepFile(r, ch.Path) })
		m.Item(i18n.T("删除文件…")).Danger().Do(func() { c.ops.DropFile(r, ch.Path) })
	default:
		for _, w := range takeWords(r) {
			m.Item(w.label).Do(func() { c.ops.TakeSide(r, ch.Path, w.side) })
		}
	}
}
