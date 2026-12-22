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

// sidebar 是左侧栏：顶上左边是 文件 | 搜索 | Git | 大纲 四个页签，右边是这一页的按钮（pageToolBar），下面是这一页。
func sidebar(a *app.App, mn *ctxMenus) {
	w := panelSize(a, app.PanelSidebar, defaultSidebarW)
	files := &fileTree{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), ops: a.Ops(), repos: a.Repos(),
		term: a.Term(), tree: a.Tree(), focus: a.Win(), menus: mn}
	git := &gitPanel{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), ops: a.Ops(),
		repos: a.Repos(), term: a.Term(), focus: a.Win(), wt: a.Wt(), menus: mn}
	search := &searchPage{win: a.W, wsp: a.Ws, app: a, ops: a.Ops(), repos: a.Repos(), act: a.Search(), focus: a.Win(), width: w}
	outline := newOutlinePage(a.W.Settings(), a.Ed(), a.Win())
	tools := map[string][]pageTool{workspace.ModeFiles: files.pageTools(), workspace.ModeSearch: search.pageTools(),
		workspace.ModeGit: git.pageTools(), workspace.ModeOutline: outline.pageTools()}
	mode := func() string { return a.W.Lay.SidebarMode }
	wide := func() float32 { return w.Get() + grabW } // 右边多出来的 grabW 上面盖着拖条（root）
	// 侧栏自己不铺底：直接画在窗口底上
	wui.Column().Style(style.Width(wide), style.NoShrink(true), style.MinHeight(0)).Children(func() {
		sel := wui.NewSignal(0)
		wui.Watch(read(mode).Get, func(m, _ string) { sel.Set(max(0, slices.Index(sidebarModes, m))) })
		wui.Row().Style(style.Height(headerHeight), style.Padding(0, pageRowPad), style.Align(style.Center), style.NoShrink(true)).Draw(drawBottomLine).Children(func() {
			segIconTabs(sel, seg{iconFiles, i18n.T("文件"), app.Tip(i18n.T("文件"), "view.files")},
				seg{iconSearch, i18n.T("搜索"), app.Tip(i18n.T("搜索"), "view.search")}, seg{iconBranch, "Git", app.Tip("Git", "view.git")},
				seg{iconOutline, i18n.T("大纲"), app.Tip(i18n.T("大纲"), "view.outline")}) // 靠左一组，不铺满
			wui.Spacer()
			pageToolBar(mode, wide, tools)
		})
		wui.Watch(sel.Get, act2(func(i, _ int) {
			if m := sidebarModes[i]; m != mode() {
				a.Ed().ShowSidebar(m)
			}
		}))
		remake(mode, func(m string) {
			switch m {
			case workspace.ModeSearch:
				search.view()
			case workspace.ModeGit:
				git.view()
			case workspace.ModeOutline:
				outline.view()
			default:
				files.filesView()
			}
		})
	})
}

// noRepos 是列表里一个仓库都没有时侧栏的样子。空工作区（wsPath 是空的）什么都不写：没有打开、怎么打开，主区中间写着（noWorkspace）。
func noRepos(wsPath string, hidden []string, actRepos app.ReposMod, actOps app.OpsMod) {
	if wsPath == "" {
		return
	}
	wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Justify(style.Center), style.Align(style.Center), style.Gap(8), style.Padding(16)).Children(func() {
		wui.Icon(iconFolder).Style(style.FontSize(iconEmpty), style.TextColor(faintIcon(theme())))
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

// noWorkspace 是空工作区（第一次用，或最近的都打不开了）的主区：整个窗口只有这里写"没有打开的工作区"，下面是打开的三个按钮。
func noWorkspace(actApp execActs, actOps app.OpsMod) {
	emptyNote(iconLayers, i18n.T("没有打开的工作区"), "", faintIcon(theme()), func() {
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
}
