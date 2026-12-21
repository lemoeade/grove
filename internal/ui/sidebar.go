package ui

import (
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

var sidebarModes = []string{workspace.ModeFiles, workspace.ModeSearch, workspace.ModeGit, workspace.ModeOutline}

// sidebar 是左侧栏：顶部 文件 | 搜索 | Git | 大纲 四段切换，下面是对应的内容。
func sidebar(a *app.App, mn *ctxMenus) {
	// 侧栏不是卡片：直接画在窗口的材质（或"通透背景"关了时的纯色底）上
	col := wui.Column().Style(style.Width(panelSize(a, app.PanelSidebar, defaultSidebarW)), style.NoShrink(true), style.MinHeight(0))
	inside := wui.NewSignal(false)
	col.OnHover(inside.Set)
	tools := func() bool { return inside.Get() || col.FocusWithin() } // 列表头部的按钮只在指针在侧栏里、或侧栏里有键盘焦点时画
	mode := func() string { return a.W.Lay.SidebarMode }
	col.Children(func() {
		sel := wui.NewSignal(0)
		wui.Watch(read(mode).Get, func(m, _ string) { sel.Set(max(0, slices.Index(sidebarModes, m))) })
		wui.Row().Style(style.Height(headerHeight+4), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			segIconTabs(sel, seg{iconFiles, i18n.T("文件"), app.Tip(i18n.T("文件"), "view.files")},
				seg{iconSearch, i18n.T("搜索"), app.Tip(i18n.T("搜索"), "view.search")}, seg{iconBranch, "Git", app.Tip("Git", "view.git")},
				seg{iconOutline, i18n.T("大纲"), i18n.T("当前文件的大纲")}) // 靠左一组，不铺满
		})
		wui.Watch(sel.Get, act2(func(i, _ int) {
			if m := sidebarModes[i]; m != mode() {
				a.Ed().ShowSidebar(m)
			}
		}))
		remake(mode, func(m string) {
			switch m {
			case workspace.ModeSearch:
				searchView(a.W, a.Ws, a, a.Ops(), a.Repos(), a.Search(), a.Win())
			case workspace.ModeGit:
				p := &gitPanel{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), ops: a.Ops(),
					repos: a.Repos(), term: a.Term(), focus: a.Win(), wt: a.Wt(), menus: mn}
				p.view()
			case workspace.ModeOutline:
				outlineView(a.W.Settings(), a.Ed(), a.Win())
			default:
				t := &fileTree{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), ops: a.Ops(), repos: a.Repos(),
					term: a.Term(), tree: a.Tree(), focus: a.Win(), menus: mn, tools: tools}
				t.filesView()
			}
		})
	})
}

// noRepos 是列表里一个仓库都没有时侧栏的样子；空工作区（第一次用）是打开文件夹 / 工作区文件两个按钮。两种都能克隆。
func noRepos(wsPath string, hidden []string, actRepos app.ReposMod, actApp execActs, actOps app.OpsMod) {
	wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Justify(style.Center), style.Align(style.Center), style.Gap(10), style.Padding(16)).Children(func() {
		wui.Icon(iconFolder).Style(style.FontSize(iconEmpty), style.TextColor(style.Palette.TextMuted.Alpha(0.6)))
		if wsPath == "" { // 空工作区：第一次用，或最近的都打不开了
			wui.Text(i18n.T("没有打开的工作区")).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted))
			wui.Column().Style(style.Gap(8), style.Align(style.Stretch)).Children(func() { // 一样宽，上下摞着不参差
				pushButton(i18n.T("打开文件夹…"), btnPrimary).Tooltip(app.Tip(i18n.T("打开文件夹"), "file.openFolder")).OnClick(func() {
					actApp.Exec("file.openFolder")
				})
				pushButton(i18n.T("打开工作区文件…"), btnPlain).Tooltip(i18n.T("打开 VS Code 的 .code-workspace")).OnClick(func() {
					actApp.Exec("file.openWsFile")
				})
				pushButton(i18n.T("克隆仓库…"), btnPlain).Tooltip(i18n.T("从地址克隆一个 Git 仓库，克隆完当工作区打开")).OnClick(func() {
					actOps.OpenClone()
				})
			})
			return
		}
		wui.Text(i18n.T("列表里没有仓库")).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted))
		wui.Column().Style(style.Gap(8), style.Align(style.Stretch)).Children(func() {
			pushButton(i18n.T("添加仓库…"), btnPrimary).Tooltip(app.Tip(i18n.T("添加仓库"), "repo.add")).OnClick(func() {
				actRepos.ChooseRepoDir()
			})
			pushButton(i18n.T("克隆仓库…"), btnPlain).Tooltip(i18n.T("从地址克隆一个 Git 仓库，克隆完加进列表")).OnClick(func() {
				actOps.OpenClone()
			})
			if len(hidden) > 0 {
				pushButton(i18n.T("显示移除的工作区仓库"), btnPlain).OnClick(func() {
					actRepos.ShowAllRepos()
				})
			}
		})
	})
}

// sideTitle 是侧栏视图标题（仓库、变更、大纲、打开的编辑器）的字号：VS Code 风格照 VS Code 的视图标题、分栏头 11、半粗，
// Grove 风格和次要的字一样大。
func sideTitle() float32 { return lookSize(noteFont, capFont) }
