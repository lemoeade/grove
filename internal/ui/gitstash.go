package ui

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏里贮藏的行：一条贮藏，和展开后它改的文件。

// stashRow 是一条贮藏：左边的箭头、名字、说明、多久以前；指针在上面时右边是应用 / 弹出 / 丢弃，右键也有。
// 点这一行（或箭头）展开 / 收起它改了的文件；选中由列表管，键盘走上来只是停在上面。
func (p *gitPanel) stashRow(row wui.ListRow, r *app.Repo, st git.Stash) {
	el, on := row.Element(), p.lk.on(row)
	toggle := func() { p.git.ToggleStash(r, st) }
	el.OnClick(toggle)
	ctxMenu(el, func(m menu) { p.menus.stashMenu(m, r, st) })
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitRowX), s.Gap(treeGap), s.Align(s.Center)).
		Tooltip(st.Ref + "  " + st.Message + "\n" + st.Date.Local().Format("2006-01-02 15:04")).Children(func() {
		chevron(iconRow, func() bool { return app.PanelOf(r).StashOpen[st.Hash] }, st.Ref, mutedText(on), toggle)
		wui.Text(strings.TrimPrefix(st.Ref, "stash")).Style(s.Font(mono()), s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		wui.Text(stashTitle(st.Message)).Style(s.FontSize(bodyFont), oneLine(), s.Grow(1))
		hotActions(p.lk, rowHot(p.lk, row), func() {
			rowButton(iconStashApply, i18n.T("应用改动"), i18n.Tf("应用改动（git stash apply %s，贮藏留着）", st.Ref), func() { p.git.StashApply(r, st) })
			rowButton(iconStashPop, i18n.T("弹出"), i18n.Tf("弹出（git stash pop %s，放回后删掉这条贮藏）", st.Ref), func() { p.git.StashPopRef(r, st) })
			rowButton(iconTrash, i18n.T("丢弃这条贮藏…"), i18n.T("丢弃这条贮藏…"), func() { p.git.StashDrop(r, st) })
		}, func() {
			wui.Text(read(func() string { return agoNow(st.Date) })).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		})
	})
}

// stashFileRow 是展开的贮藏下面的一个文件：比贮藏行多缩进一级，右边是行数；单击在预览 Diff 里看（和贮藏时的 HEAD 比），
// 双击 / 回车固定。右键先是“只应用这个文件”（选了这条贮藏里的好几个文件时是“应用选中的 N 个文件”），下面和历史里提交的文件一样。
func (p *gitPanel) stashFileRow(el wui.Element, cr app.ChangeRow, on func() bool) {
	ctxMenu(el, func(m menu) {
		files := p.git.StashFileRows(cr)
		label := i18n.T("只应用这个文件")
		if len(files) > 1 {
			label = i18n.Tn("应用选中的 %d 个文件", len(files))
		}
		m.Item(label).Disabled(!slices.ContainsFunc(files, func(f git.Change) bool { return f.Code != 'D' })).Do(func() {
			p.git.ApplyStashFiles(cr.Repo, files)
		})
		m.Separator()
		p.menus.changeMenu(m, cr.Repo, cr.Change)
	})
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitNestX), s.Gap(treeGap), s.Align(s.Center)).Children(func() {
		commitFileLabel(p.win.Settings(), cr.Change, on)
	})
}

// stashTitle 是贮藏一行里显示的说明：去掉 git 加的"WIP on main: 1a2b3c4 " / "On main: "，只留用户写的或那个提交的标题。
func stashTitle(msg string) string {
	for _, p := range []string{"WIP on ", "On "} {
		if rest, ok := strings.CutPrefix(msg, p); ok {
			if _, after, ok := strings.Cut(rest, ": "); ok {
				return after
			}
		}
	}
	return msg
}
