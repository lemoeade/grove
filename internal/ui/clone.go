package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// cloneWidth 是克隆对话框的宽：比新建分支那种表单宽一档，地址和路径放得下。
const cloneWidth = 460

// cloneDialog 是"克隆仓库"（a.CloneDlg，app/clone.go）：地址、放到（+ 选择…）、目录名（跟着地址推，改过就不跟）、
// 含子模块；说明行是会克隆到哪，下面是会跑的命令。⏎ = 克隆。
func cloneDialog(actOps app.OpsMod, actWin app.WinMod, d *app.CloneDialog) {
	d.Sync()
	cancel := func() { actWin.Dismiss(d) }
	submit := func() {
		if actOps.CloneReady() {
			actOps.StartClone()
		}
	}
	in := d.Inputs()
	input := func(label string, p *string) *wui.TextInputElement { // 改了哪一栏，目录名都可能要跟着地址推
		el := dlgInput(wui.TextInput(bound(func() *string { return p }, d.Sync)).OnSubmit(submit))
		el.Label(label)
		return el
	}
	o := dialogOpts{Title: i18n.T("克隆仓库"), Width: cloneWidth, Hint: i18n.T("克隆"), LiveNote: func() string {
		if dest := d.DestLabel(); dest != "" {
			return i18n.Tf("克隆到 %s", dest)
		}
		return i18n.T("克隆下来加进仓库列表；私有仓库会弹登录框。")
	}}
	dialogFrame(o, cancel, func() {
		dlgField(i18n.T("地址"), "", func() {
			input(i18n.T("仓库地址"), in.URL).Placeholder("https://github.com/owner/repo.git").AutoFocus()
		})
		dlgField(i18n.T("放到"), read(func() string { err, _ := actOps.CloneErrs(); return err }), func() {
			wui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				input(i18n.T("放到哪个目录"), in.Parent).Style(s.Grow(1), s.MinWidth(0))
				dlgButton(i18n.T("选择…"), btnPlain, nil, false, actOps.ChooseCloneParent)
			})
		})
		dlgField(i18n.T("目录名"), read(func() string { _, err := actOps.CloneErrs(); return err }), func() {
			input(i18n.T("目录名"), in.Name).Placeholder(i18n.T("从地址推"))
		})
		wui.Checkbox(bound(func() *bool { return in.Sub }, nil), i18n.T("含子模块")).Style(s.FontSize(noteFont)).Tooltip("--recurse-submodules")
		when(actOps.CloneReady, func() { dlgCommand(read(d.Command)) })
	}, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, cancel)
		dlgButton(i18n.T("克隆"), btnPrimary, func() bool { return !actOps.CloneReady() }, false, submit)
	})
}

// cloneRows 是侧栏文件页顶上正在跑的克隆，一个一行（长得像仓库行）：转圈、目录名、进度字、✕；底下一条 2 高的进度条（有百分比时）。
// 右键是"取消克隆"。不进文件树的虚拟列表（占位不是仓库，键盘、拖动、菜单都不该落到它上面）。
func cloneRows(net *app.NetJobs, cancelClone func(cl *app.Clone)) {
	when(func() bool { return len(net.Clones) > 0 }, func() {
		wui.Column().Style(s.NoShrink(true), s.Padding(0, 4, 2, 4)).Children(func() {
			wui.For(readList(func() []*app.Clone { return net.Clones }), func(cl *app.Clone) *app.Clone { return cl }, func(cl *app.Clone) {
				cloneRow(cl, func() { cancelClone(cl) })
			})
		})
	})
}

// cloneRow 是正在跑的一个克隆。
func cloneRow(cl *app.Clone, cancel func()) {
	t := theme()
	box := wui.Column().Style(s.Radius(ctlRadius), s.Overflow(s.Clip), s.Background(t.Text.Alpha(0.04))).Tooltip(app.RedactURL(cl.URL))
	ctxMenu(box, func(m menu) { m.Item(i18n.T("取消克隆")).Do(cancel) }) // 克隆完了这一行没了，菜单跟着关
	box.Children(func() {
		line := s.Of(s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		wui.Row().Style(s.Padding(5, 6, 5, 8), s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			wui.Spinner()
			wui.Text(cl.Name).Style(line, s.FontSize(sideFont()), s.FontWeight(600), s.Shrink(1))
			wui.Text(read(func() string { return cl.Text })).Style(line, s.FontSize(sideSub), s.TextColor(t.TextMuted), s.Shrink(2))
			wui.Spacer().Style(s.Grow(1))
			iconButton(iconClose, i18n.Tf("取消克隆 %s", cl.Name), cancel)
		})
		pct := read(func() int { return min(cl.Pct, 100) })
		wui.Show(func() bool { return pct.Get() >= 0 }, func() { // mygo 没有进度条：一条底色上一条百分比那么宽的
			wui.Box().Style(s.Height(2), s.NoShrink(true), s.Background(t.Accent.Alpha(0.15))).Children(func() {
				wui.Box().Style(s.Height(2), s.Background(t.Accent), s.Dynamic(func() s.Attr { return s.Width(s.Percent(float32(pct.Get()))) }))
			})
		})
	})
}
