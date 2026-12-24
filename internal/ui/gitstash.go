package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏里贮藏的行：组头、一条贮藏，和展开后它改的文件。

// stashesHeader 是贮藏那一组的组头：指针在上面时右边是"贮藏改动…"，右键也有；数是全部的（只列最近的 git.MaxStashes 条）。
func (p *gitPanel) stashesHeader(row wui.ListRow, cr app.ChangeRow) {
	r, el := cr.Repo, row.Element()
	hot := rowHot(row)
	p.groupHeader(el, cr, func() int { return r.Extra.StashCount() }, func() {
		hotActions(p.lk, hot, func() {
			tip := func() string {
				if why := app.StashWhy(r); why != "" {
					return i18n.T("贮藏改动…") + i18n.Paren(why)
				}
				return i18n.T("贮藏改动…（git stash push）")
			}
			rowButton(iconPlus, i18n.T("贮藏改动…"), read(tip), func() { p.git.Stash(r) }).Disabled(read(func() bool { return app.StashWhy(r) != "" }))
		}, nil)
	})
	ctxMenu(el, func(m menu) { p.menus.stashesMenu(m, r) })
}

// stashRow 是一条贮藏：左边的箭头、名字（说明，没写的是里面的文件名）、多久以前；指针在上面时右边是应用 / 弹出 / 丢弃，右键也有。
// 点这一行（或箭头）展开 / 收起它改了的文件；选中由列表管，键盘走上来只是停在上面。stash@{n} 在提示里：排第几条看位置就知道。
func (p *gitPanel) stashRow(row wui.ListRow, r *app.Repo, st git.Stash) {
	el, on := row.Element(), p.lk.on(row)
	toggle := func() { p.git.ToggleStash(r, st) }
	el.OnClick(toggle)
	ctxMenu(el, func(m menu) { p.menus.stashMenu(m, r, st) })
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitRowX), s.Gap(treeGap), s.Align(s.Center)).
		Tooltip(stashTip(st)).Children(func() {
		chevron(iconRow, func() bool { return app.PanelOf(r).StashOpen[st.Hash] }, st.Ref, mutedText(on), toggle)
		stashLabel(r, st, on)
		hotActions(p.lk, rowHot(row), func() {
			rowButton(iconStashApply, i18n.T("应用贮藏"), i18n.Tf("应用贮藏（git stash apply %s，贮藏留着）", st.Ref), func() { p.git.StashApply(r, st) })
			rowButton(iconStashPop, i18n.T("弹出贮藏"), i18n.Tf("弹出贮藏（git stash pop %s，放回后删掉这条贮藏）", st.Ref), func() { p.git.StashPopRef(r, st) })
			rowButton(iconTrash, i18n.T("丢弃贮藏…"), i18n.T("丢弃贮藏…"), func() { p.git.StashDrop(r, st) })
		}, func() {
			wui.Text(read(func() string { return agoNow(st.Date) })).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		})
	})
}

// stashFileRow 是展开的贮藏下面的一个文件：比贮藏行多缩进一级，名字按状态着色（和变更行一样），右边是行数和字母，指针在上面时
// 让给"只应用这个文件"；单击在预览 Diff 里看（和贮藏时的 HEAD 比），双击 / 回车固定。右键先是“只应用这个文件”
// （选了这条贮藏里的好几个文件时是“应用选中的 N 个文件”，按钮也是），下面和历史里提交的文件一样。
func (p *gitPanel) stashFileRow(row wui.ListRow, cr app.ChangeRow) {
	el, on, ch := row.Element(), p.lk.on(row), cr.Change
	label := func(files []git.Change) string {
		if len(files) > 1 {
			return i18n.Tn("应用选中的 %d 个文件", len(files))
		}
		return i18n.T("只应用这个文件")
	}
	kept := func(f git.Change) bool { return f.Code != 'D' } // 贮藏里删掉的文件没有内容可放回来
	apply := func() { p.git.ApplyStashFiles(cr.Repo, p.git.StashFileRows(cr)) }
	ctxMenu(el, func(m menu) {
		files, why := p.git.StashFileRows(cr), ""
		if !slices.ContainsFunc(files, kept) {
			why = i18n.T("这条贮藏里删掉了它")
		}
		whyItem(m, label(files), why).Do(apply)
		m.Separator()
		p.menus.changeMenu(m, cr.Repo, ch)
	})
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitNestX), s.Gap(treeGap), s.Align(s.Center)).Children(func() {
		changeLabel(p.win.Settings(), ch, on, bodyFont, changeName(p.win.Settings, ch.Code, on))
		counts := func() {
			lineCounts(ch, on, 600)
			codeLetter(ch.Code, on)
		}
		if !kept(ch) {
			counts()
			return
		}
		hotActions(p.lk, rowHot(row), func() {
			tip := read(func() string { return label(p.git.StashFileRows(cr)) })
			rowButton(iconStashApply, tip, tip, apply)
		}, counts)
	})
}
