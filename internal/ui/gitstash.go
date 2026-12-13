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
func stashRow(proc *app.Process, actGit app.GitMod, lk *listLook, row wui.ListRow, r *app.Repo, st git.Stash) {
	el, on := row.Element(), lk.on(row)
	toggle := func() { actGit.ToggleStash(r, st) }
	el.OnClick(toggle)
	ctxMenu(el, func(m menu) { stashMenu(proc, actGit, m, r, st) })
	hover := wui.NewSignal(false)
	el.OnHover(hover.Set)
	wui.Row().Style(s.Height(26), s.Padding(0, 4, 0, 16), s.Gap(6), s.Align(s.Center)).
		Tooltip(st.Ref + "  " + st.Message + "\n" + st.Date.Local().Format("2006-01-02 15:04")).Children(func() {
		chevron(iconRow, func() bool { return app.PanelOf(r).StashOpen[st.Hash] }, st.Ref, mutedText(on), toggle)
		wui.Text(strings.TrimPrefix(st.Ref, "stash")).Style(s.Font(mono()), s.FontSize(sideSub), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		wui.Text(stashTitle(st.Message)).Style(s.FontSize(sideFont()), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		wui.Show(hover, func() {
			rowButton(iconStashApply, i18n.T("应用改动"), i18n.Tf("应用改动（git stash apply %s，贮藏留着）", st.Ref), func() { actGit.StashApply(r, st) })
			rowButton(iconStashPop, i18n.T("弹出"), i18n.Tf("弹出（git stash pop %s，放回后删掉这条贮藏）", st.Ref), func() { actGit.StashPopRef(r, st) })
			rowButton(iconTrash, i18n.T("丢弃这条贮藏…"), i18n.T("丢弃这条贮藏…"), func() { actGit.StashDrop(r, st) })
		}, func() {
			wui.Text(read(func() string { return agoNow(st.Date) })).Style(s.FontSize(sideSub), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		})
	})
}

// stashFileRow 是展开的贮藏下面的一个文件：比贮藏行多缩进一级，右边是行数；单击在预览 Diff 里看（和贮藏时的 HEAD 比），
// 双击 / 回车固定。右键先是“只应用这个文件”（选了这条贮藏里的好几个文件时是“应用选中的 N 个文件”），下面和历史里提交的文件一样。
func stashFileRow(win *app.Window, actApp failActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, el wui.Element, cr app.ChangeRow, on func() bool) {
	ctxMenu(el, func(m menu) {
		files := actGit.StashFileRows(cr)
		label := i18n.T("只应用这个文件")
		if len(files) > 1 {
			label = i18n.Tn("应用选中的 %d 个文件", len(files))
		}
		m.Item(label).Disabled(!slices.ContainsFunc(files, func(f git.Change) bool { return f.Code != 'D' })).Do(func() {
			actGit.ApplyStashFiles(cr.Repo, files)
		})
		m.Separator()
		changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, cr.Repo, cr.Change)
	})
	wui.Row().Style(s.Padding(3, 8, 3, 44), s.Gap(8), s.Align(s.Center)).Children(func() {
		commitFileLabel(win.Settings(), cr.Change, on)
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
