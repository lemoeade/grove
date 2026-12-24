package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
)

// cloneDialog 是"克隆仓库"（a.CloneDlg，app/clone.go）：地址、放到（+ 选择…）、目录名（跟着地址推，改过就不跟）、
// 含子模块；下面是会跑的命令，写着克隆到的整个目录。⏎ = 克隆。
func cloneDialog(actOps app.OpsMod, actWin app.WinMod, d *app.CloneDialog) {
	d.Sync()
	cancel := func() { actWin.Dismiss(d) }
	submit := func() {
		if actOps.CloneReady() {
			actOps.StartClone()
		}
	}
	in := d.Inputs()
	part := func(p *string) *wui.Signal[string] { return bound(func() *string { return p }, d.Sync) } // 改了哪一栏，目录名都可能要跟着地址推
	input := func(label string, p *string) *wui.TextInputElement {
		el := textField(part(p)).OnSubmit(submit)
		el.Label(label)
		return el
	}
	note := i18n.T("克隆下来加进仓库列表；私有仓库会弹登录框。")
	if actOps.CloneOpens() {
		note = i18n.T("克隆好以后在这个窗口打开；私有仓库会弹登录框。")
	}
	o := dialogOpts{Title: i18n.T("克隆仓库"), Note: note, Width: dlgWide}
	dialogFrame(o, cancel, func() {
		dlgField(i18n.T("地址"), "", func() {
			input(i18n.T("仓库地址"), in.URL).Keyboard(wui.KeyboardURL).Placeholder("https://github.com/owner/repo.git").AutoFocus()
		})
		dlgField(i18n.T("放到"), read(func() string { err, _ := actOps.CloneErrs(); return err }), func() {
			wui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				pathField(part(in.Parent), i18n.T("放到哪个目录"), submit).Style(s.Grow(1), s.MinWidth(0))
				dlgButton(i18n.T("选择…"), btnPlain, nil, false, actOps.ChooseCloneParent)
			})
		}).Description(read(func() string {
			if actOps.CloneMakes() {
				return i18n.T("没有这个目录，克隆时会新建")
			}
			return ""
		}))
		dlgField(i18n.T("目录名"), read(func() string { _, err := actOps.CloneErrs(); return err }), func() {
			input(i18n.T("目录名"), in.Name).Placeholder(i18n.T("从地址推"))
		})
		checkBox(bound(func() *bool { return in.Sub }, nil), i18n.T("含子模块")).Style(s.FontSize(noteFont)).Tooltip("--recurse-submodules")
		dlgCommand(read(d.Command))
	}, func() {
		dlgCancel(cancel)
		dlgButton(i18n.T("克隆"), btnPrimary, func() bool { return !actOps.CloneReady() }, false, submit)
	})
}

// cloneRows 是有工作区时侧栏文件页顶上正在跑的克隆，一个一行（长得像仓库行）：转圈、目录名、进度字、✕；底下一条 2 高的进度条（有百分比时）。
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

// clonePage 是空工作区里正在克隆时的主区，代替几种打开的办法：在克隆什么、到哪一步了、放到哪，能取消。
func clonePage(net *app.NetJobs, cancelClone func(cl *app.Clone)) {
	t := theme()
	page := wui.Column().Style(s.Grow(1), s.MinHeight(0), s.Justify(s.Center), s.Align(s.Center), s.Gap(24), s.Padding(24))
	page.Children(func() {
		wui.For(readList(func() []*app.Clone { return net.Clones }), func(cl *app.Clone) *app.Clone { return cl }, func(cl *app.Clone) {
			small := s.Of(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.TextAlign(s.Center))
			wui.Column().Style(s.Width(360), s.MaxWidth(s.Fill), s.Gap(8), s.Align(s.Center)).Tooltip(app.RedactURL(cl.URL)).Children(func() {
				wui.Text(i18n.Tf("正在克隆 %s", cl.Name)).Style(s.FontSize(headFont), s.FontWeight(600), s.TextAlign(s.Center))
				wui.Text(read(func() string { return cl.Text })).Style(small)
				cloneBar(cl).Style(s.Width(s.Fill), s.Height(4), s.Radius(pillRadius))
				wui.Text(i18n.Tf("放到 %s，好了就在这里打开", files.Tilde(cl.Dest))).Style(small)
				pushButton(i18n.T("取消"), btnPlain).Label(i18n.Tf("取消克隆 %s", cl.Name)).Style(s.Margin(8, 0, 0)).OnClick(func() { cancelClone(cl) })
			})
		})
	})
}

// cloneBar 是克隆这一段的进度条；还不知道百分比时空着。
func cloneBar(cl *app.Clone) wui.Element {
	pct := read(func() int { return max(cl.Pct, 0) })
	return wui.ProgressBar(func() float64 { return float64(pct.Get()) / 100 }).
		Style(s.NoShrink(true), s.Background(accentWash(theme()))).Label(i18n.Tf("克隆 %s", cl.Name))
}

// cloneLine 是状态栏上正在跑的克隆："克隆 hello · 接收对象 45%"，有几个时只写几个，悬停写着各自到哪了。
func cloneLine(cls []*app.Clone) runLine {
	if len(cls) == 0 {
		return runLine{}
	}
	var tip []string
	for _, cl := range cls {
		tip = append(tip, i18n.Tf("克隆 %s", cl.Name)+" · "+cl.Text)
	}
	l := runLine{text: tip[0], tip: strings.Join(tip, "\n"), stop: i18n.Tf("取消克隆 %s", cls[0].Name)}
	if len(cls) > 1 {
		l.text, l.stop = i18n.Tn("正在克隆 %d 个仓库", len(cls)), i18n.T("取消全部克隆")
	}
	l.stopTip = l.stop
	return l
}

// cloneRow 是正在跑的一个克隆。
func cloneRow(cl *app.Clone, cancel func()) {
	t := theme()
	box := wui.Column().Style(s.Radius(ctlRadius), s.Overflow(s.Clip), s.Background(gray(t, grayRow))).Tooltip(app.RedactURL(cl.URL))
	ctxMenu(box, func(m menu) { m.Item(i18n.T("取消克隆")).Do(cancel) }) // 克隆完了这一行没了，菜单跟着关
	box.Children(func() {
		line := s.Of(oneLine())
		wui.Row().Style(s.Padding(4, 8, 4, sideTextX), s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			spinner(iconRow)
			wui.Text(cl.Name).Style(line, s.FontSize(bodyFont), s.FontWeight(600), s.Shrink(1))
			wui.Text(read(func() string { return cl.Text })).Style(line, s.FontSize(noteFont), s.TextColor(t.TextMuted), s.Shrink(2))
			wui.Spacer()
			iconButton(iconClose, i18n.Tf("取消克隆 %s", cl.Name), cancel)
		})
		when(func() bool { return cl.Pct >= 0 }, func() { // 还不知道百分比时只有上面转着的圈
			cloneBar(cl).Style(s.Height(2), s.Radius(0))
		})
	})
}
