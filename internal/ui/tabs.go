package ui

import (
	"cmp"
	"fmt"
	"github.com/egoist/mygo/transfer"
	"slices"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是主区（编辑器区）：编辑器组的拆分树和组之间的缝、每组的卡片和拖进来分屏的落点、标签条（标签、
// 拖动、关闭）、按标签种类画内容（文件和 Markdown 预览、Diff、比较、替换预览、搜索结果、设置的 JSON、编辑器区的终端），
// 内容上面的几种提示条（冲突、编码、大文件、终端输出、设置、搜索结果、替换）和 Diff 的底栏、块 / 行级操作。
// 状态栏里关于当前标签的几项和它们的菜单在 statusdoc.go。

// mainAreaAppActs 是 mainArea（连同它传下去的函数）用到的 App 方法。
type mainAreaAppActs interface {
	AfterFrame(fn func())
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// mainArea 是主区：一组编辑器，或分屏的几组（左右 / 上下、可以嵌套），组之间一条 4 pt 能拖的缝。
func mainArea(win *app.Window, wsp *app.Workspace, actApp mainAreaAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actPrefs app.PrefsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, c *wui.Context) {
	edNode(win, wsp, actApp, actEd, actGit, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actTree, actWin, actWt, c, actEd.Editors(), "")
}

type groupKey struct{ g *app.Group }

// edNodeAppActs 是 edNode（连同它传下去的函数）用到的 App 方法。
type edNodeAppActs interface {
	AfterFrame(fn func())
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// edNode 画编辑器组的拆分树：叶子是一组（自己一张卡片），别的是左右（Row）/ 上下排开的两半，中间一条能拖的缝
// （和终端分屏同一个 splitDivider）。
func edNode(win *app.Window, wsp *app.Workspace, actApp edNodeAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actPrefs app.PrefsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, c *wui.Context, n *app.EdNode, path string) {
	if n.G != nil {
		groupCard(win, wsp, actApp, actEd, actGit, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actTree, actWin, actWt, c.Key(groupKey{n.G}), n.G)
		return
	}
	share := n.Share()
	// 松开拖着的标签是在画某一组时发生的，那时树可能就地收起 / 分开了：这一帧照拖之前的两半画完，下一帧才是新的
	na, nb := n.A, n.B
	// Row 和 Column 各建一个元素，只建用到的那个（见 termNode）
	key := "edsplit-" + path
	var box wui.Element
	if n.Row {
		box = wui.Row(c.Key(key))
	} else {
		box = wui.Column(c.Key(key))
	}
	box.Grow(1).Basis(0).MinWidth(0).MinHeight(0).AlignItems(wui.Stretch)
	box.Children(func() {
		wui.Column(c.Key("a")).Grow(n.Ratio).Basis(0).MinWidth(0).MinHeight(0).AlignItems(wui.Stretch).Children(func() {
			edNode(win, wsp, actApp, actEd, actGit, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actTree, actWin, actWt, c, na, path+"a")
		})
		splitDivider(c, n.Row, share, box)
		wui.Column(c.Key("b")).Grow(1 - n.Ratio).Basis(0).MinWidth(0).MinHeight(0).AlignItems(wui.Stretch).Children(func() {
			edNode(win, wsp, actApp, actEd, actGit, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actTree, actWin, actWt, c, nb, path+"b")
		})
	})
}

// groupCardAppActs 是 groupCard（连同它传下去的函数）用到的 App 方法。
type groupCardAppActs interface {
	AfterFrame(fn func())
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// groupCard 是一组编辑器：自己一张卡片，一条标签条，下面是当前标签的内容——编辑器、图片、只读的历史版本，
// 或 Diff（底部一行说明比较的两侧、+/− 统计和 局部 | 全文、并排 | 统一 两组切换）。
// 分屏时键盘进到哪组哪组就是有键盘的组（顶上一条强调色细线，和终端分屏同一个记号）；拖着标签进到内容区
// 按五块画落点预览，松开才搬 / 分（dropZone）。
func groupCard(win *app.Window, wsp *app.Workspace, actApp groupCardAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actPrefs app.PrefsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, c *wui.Context, g *app.Group) {
	box := wui.Column(c).Grow(1).MinHeight(0).MinWidth(0)
	gv := wsOf(win, wsp).group(g)
	if fw := box.FocusWithin(); fw != gv.hadFocus {
		gv.hadFocus = fw
		if fw {
			actEd.FocusGroup(g)
		}
	}
	if b := box.Bounds(); b.W > 0 {
		g.NoteSize(b.W, b.H)
	}
	ds, sel := actEd.GroupDocs(g)
	var d *docs.Doc
	if sel >= 0 && sel < len(ds) {
		d = ds[sel]
	}
	if d == nil {
		gv.tabShown = nil // 标签都关了：别留着最后那个（连同它的缓冲区）
	}
	split, focused := actEd.Split(), g == actEd.FocusedGroup()
	// 分屏时程序换了组（搬标签、收组、‹ ›）：先把键盘给这张卡片，内容里的编辑器再拿过去；Diff、预览、图片
	// 拿不了也行，键盘至少离开了原来那组，回去点它才算进去
	want := split && focused && actWin.WantsFocus(app.FocusEditor) && d != nil && !d.Loading
	if want {
		box.Focus()
	}
	rows := treeDropOn(wsOf(win, wsp), actTree.OpenDropped, box, g)
	card(c, box, func() {
		t := c.Theme()
		if len(ds) > 0 {
			tabBar(win, wsp, actApp, actEd, actGit, actHist, actMD, actOps, actTerm, actTree, c.Key("tabs"), g, d, rows)
		}
		body := wui.Column(c.Key("body")).Grow(1).MinHeight(0).AlignItems(wui.Stretch)
		side := dropSide(actEd.CanDrop, actEd.DropDoc, g, body)
		if rows && len(ds) == 0 { // 没有标签条：整个内容区当落点
			side = app.SideCenter
		}
		body.Children(func() {
			groupContent(win, wsp, actApp, actEd, actGit, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actTree, actWin, actWt, c, d, focused)
			if side != app.SideNone {
				b := body.Bounds()
				x, y, w, h := app.DropRect(side, b.W, b.H)
				wui.Box(c.Key("dropZone")).Absolute().Left(x + 4).Top(y + 4).Width(max(w-8, 0)).Height(max(h-8, 0)).
					Radius(cardRadius).Background(t.Accent.Alpha(0.14))
			}
		})
		if split && focused {
			focusBar(c)
		}
	})
	if want {
		actWin.DropFocus(app.FocusEditor)
	}
}

// dropSide 是拖着的标签在这组内容区上的落点：按指针离四边多近分五块（app.DropSide），放了不动的为 SideNone；
// 松开就搬（中间）或分屏（四边）。
func dropSide(canDrop func(d *docs.Doc, g *app.Group, s app.Side) bool, dropDoc func(d *docs.Doc, g *app.Group, s app.Side), g *app.Group, body wui.Element) app.Side {
	b := body.Bounds()
	if v, ok := wui.Drop[*docs.Doc](body); ok {
		x, y, _ := body.PointerPosition()
		dropDoc(v, g, app.DropSide(x, y, b.W, b.H))
		return app.SideNone
	}
	v, _ := wui.DragOver[*docs.Doc](body)
	if v == nil {
		return app.SideNone
	}
	x, y, _ := body.PointerPosition()
	if s := app.DropSide(x, y, b.W, b.H); canDrop(v, g, s) {
		return s
	}
	return app.SideNone
}

// treeDropOn 让一组编辑器（标签条 + 内容区）接文件树拖来的行：松手把里面的文件在这组打开成固定标签（app.OpenDropped）。
// 返回拖着停在上面、松手会开（里面有文件）——标签条淡淡一层强调色；只有目录时不开，拖着的行画不可放的光标。
// 内容区自己接的是拖着的标签（dropSide），各接各的类型，互不挡。
func treeDropOn(ws *wsView, openDropped func(d app.TreeDrag, g *app.Group), box wui.Element, g *app.Group) bool {
	if v, ok := wui.Drop[app.TreeDrag](box); ok {
		openDropped(v, g)
		return false
	}
	v, ok := wui.DragOver[app.TreeDrag](box)
	if ok && !v.HasFiles() {
		ws.treeDropNone = true
	}
	return ok && v.HasFiles()
}

// groupContentAppActs 是 groupContent（连同它传下去的函数）用到的 App 方法。
type groupContentAppActs interface {
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// groupContent 是一组的当前标签的内容；没有标签时是空状态。
func groupContent(win *app.Window, wsp *app.Workspace, actApp groupContentAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actPrefs app.PrefsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, c *wui.Context, d *docs.Doc, focused bool) {
	t := c.Theme()
	switch {
	case d == nil && wsp.WsPath == "":
		message(c, iconLayers, i18n.T("没有打开的工作区"), app.KeyHint("file.openFolder", "%s 打开一个文件夹，或用侧栏的按钮打开工作区文件", "从文件菜单打开一个文件夹，或用侧栏的按钮打开工作区文件"), t.TextMuted)
	case d == nil && len(wsp.Repos) == 0:
		message(c, iconLayers, i18n.T("没有仓库"), app.KeyHint("repo.add", "用侧栏的 + 或 %s 添加一个 Git 仓库", "用侧栏的 + 添加一个 Git 仓库"), t.TextMuted)
	case d == nil:
		startPage(win, wsp, actApp, actEd, actPalette, actWt, c)
	case d.IsChangeDiff():
		diffContent(win, wsp, actEd, actGit, actMD, actOps, actRepos, c, d)
	case d.Kind == docs.ReplacePreview:
		replaceContent(win, wsp, actEd, actGit, actMD, actOps, actRepos, actSearch, c, d)
	case d.Kind == docs.RefactorPreview:
		refactorContent(win, wsp, actEd, actGit, actLSP, actMD, actOps, actRepos, actWin, c, d, focused)
	case d.Kind == docs.Compare:
		compareContent(win, wsp, actEd, actGit, actMD, actOps, actRepos, c, d)
	case d.Kind == docs.Rebase:
		rebaseContent(win.Settings(), wsOf(win, wsp), actEd, actOps, actWin, c, d, focused)
	case d.Kind == docs.Term:
		termDoc(wsp, actApp, actTerm, actTree, actWin, c, d, focused)
	case d.Kind == docs.MDPreview:
		if focused {
			actWin.DropFocus(app.FocusEditor)
		}
		markdownPreview(win, actApp, actEd, actMD, actPrefs, c, d)
	default:
		docContent(win, wsp, actApp, actEd, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actWin, c, d, focused)
	}
}

// termDocAppActs 是 termDoc（连同它传下去的函数）用到的 App 方法。
type termDocAppActs interface {
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
}

// termDoc 是编辑器区的终端标签：和底栏同一套分屏树（termNode），切到这个标签时键盘给它有键盘的那一格。
func termDoc(wsp *app.Workspace, actApp termDocAppActs, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, c *wui.Context, d *docs.Doc, focused bool) {
	r, tab := actTerm.TermTabOf(d)
	if tab == nil { // 终端已经没了（不该有：关终端时连标签一起关）
		message(c, iconTerminal, i18n.T("终端已经关了"), "", c.Theme().TextMuted)
		return
	}
	if focused && actWin.TakeFocus(app.FocusEditor) {
		actTerm.FocusTermTab(tab)
	}
	wui.Box(c).Grow(1).MinHeight(0).Children(func() {
		termNode(wsp, actApp, actTerm, actTree, actWin, c.Key(termTabKey{r.Root, tab.Num}), r, tab, tab.Root, "")
	})
}

// termDocToolsActs 是 termDocTools 要终端模块做的事（app.TermMod 满足它）。
type termDocToolsActs interface {
	ClosePane(r *app.Repo, tab *app.TermTab, p *app.TermPane)
	FindInPane(p *app.TermPane)
	MoveTermToBottom(d *docs.Doc)
	RestartPane(r *app.Repo, p *app.TermPane)
	SplitPane(r *app.Repo, tab *app.TermTab, p *app.TermPane, row bool)
	TermTabOf(d *docs.Doc) (*app.Repo, *app.TermTab)
}

// termDocTools 是编辑器区终端标签卡片头的右端：同底栏标题行的那几个（查找、分屏、关一格、重新启动），加挪回底栏。
func termDocTools(act termDocToolsActs, c *wui.Context, d *docs.Doc) {
	r, tab := act.TermTabOf(d)
	if tab == nil {
		return
	}
	t := c.Theme()
	p := tab.Current()
	switch {
	case p.Err != nil:
		chip(c, iconAlert, i18n.T("启动失败"), t.Danger, t.Danger.Alpha(0.12))
	case p.Exited:
		chip(c, nil, i18n.Tf("已退出 %d", p.ExitCode), t.TextMuted, t.Text.Alpha(0.06))
	}
	if p.Term != nil {
		iconButton(c, iconSearch, app.Tip(i18n.T("在终端里查找…"), "term.find"), func() { act.FindInPane(p) })
	}
	iconButton(c, iconColumns, app.Tip(i18n.T("左右分屏"), "term.splitRight"), func() { act.SplitPane(r, tab, p, true) })
	iconButton(c, iconRows, app.Tip(i18n.T("上下分屏"), "term.splitDown"), func() { act.SplitPane(r, tab, p, false) })
	if tab.Root.Pane == nil {
		iconButton(c, iconPaneClose, app.Tip(i18n.T("关闭有键盘的那一格分屏"), "term.closePane"), func() { act.ClosePane(r, tab, p) })
	}
	iconButton(c, iconRefresh, i18n.T("重新启动终端"), func() { act.RestartPane(r, p) })
	iconButton(c, iconBottombar, i18n.T("挪回底栏"), func() { act.MoveTermToBottom(d) })
}

// tabBarAppActs 是 tabBar（连同它传下去的函数）用到的 App 方法。
type tabBarAppActs interface {
	AfterFrame(fn func())
	RevealDoc(d *docs.Doc)
}

// tabBar 是一组的卡片头：横向滚动的标签，右端是当前标签的动作（保存、看 diff、在编辑器打开；Diff 标签还有 diffTools）。
// 点别的组的这些按钮先把键盘换到那组，打开的东西也落在那组。rows：文件树的行拖着停在这组上、松手会开。
func tabBar(win *app.Window, wsp *app.Workspace, actApp tabBarAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actMD app.MDMod, actOps app.OpsMod, actTerm app.TermMod, actTree app.TreeMod, c *wui.Context, g *app.Group, d *docs.Doc, rows bool) {
	in := func(fn func()) func() { return func() { actEd.FocusGroup(g); fn() } }
	bar := cardHeader(c).Padding(0, 6, 0, 0).Gap(4) // 左边 0：第一个标签贴着卡片左边
	if rows {                                       // 文件树的行拖着停在这组上：同文件树里能放的目录行
		bar.Background(c.Theme().Accent.Alpha(0.12))
	}
	bar.Children(func() {
		tabStrip(win, wsp, actApp, actEd, actGit, actHist, actTerm, c, g)
		if d == nil {
			return
		}
		r := actEd.RepoOf(d)
		if d.IsFile() && !d.Preview && d.CanPreview() && docs.IsMarkdown(d.Name()) { // VS Code 标题栏的“在旁边打开预览”
			tip := i18n.T("在旁边打开预览（左右并排，跟着编辑器滚）")
			if actEd.SidePreviewOf(d) != nil {
				tip = i18n.T("关掉旁边的预览")
			}
			iconButton(c, iconColumns, app.Tip(tip, "view.markdownSidePreview"), in(actEd.ToggleSidePreview))
		}
		// 照 VS Code 的编辑器标题栏：Markdown 只放“在旁边打开预览”，就地预览（⇧⌘V）走快捷键和菜单；已经在就地预览里时留一个回源码的按钮。SVG 照旧
		if d.CanPreview() && (d.Preview || !docs.IsMarkdown(d.Name())) {
			ic, tip := iconEye, i18n.T("Markdown 预览")
			if docs.IsSVG(d.Name()) {
				tip = i18n.T("SVG 预览")
			}
			if d.Preview {
				ic, tip = iconCode, i18n.T("显示源码")
			}
			iconButton(c, ic, app.Tip(tip, "view.markdownPreview"), in(actMD.TogglePreview))
		}
		if d.Kind == docs.MDPreview {
			iconButton(c, iconCode, app.Tip(i18n.T("关掉旁边的预览，回到源文件"), "view.markdownSidePreview"), in(actEd.ToggleSidePreview))
		}
		if d.Modified() || app.DiffDirty(d) {
			iconButton(c, iconSave, app.Tip(i18n.T("保存（写回磁盘）"), "file.save"), func() { actEd.Save(d) })
		}
		switch d.Kind {
		case docs.Term:
			termDocTools(actTerm, c, d)
		case docs.Diff:
			diffTools(win.Layout(), actOps, actEd, c, d, in, r != nil && d.Change.Code != 'D')
		case docs.ReplacePreview:
			diffTools(win.Layout(), actOps, actEd, c, d, in, r != nil)
		case docs.RefactorPreview:
			diffTools(win.Layout(), actOps, actEd, c, d, in, false)
		case docs.Compare:
			diffTools(win.Layout(), actOps, actEd, c, d, in, true)
		}
		switch {
		case d.IsFile() && r != nil && app.ChangedIn(r, d.Rel) != 0:
			iconButton(c, iconDiff, i18n.T("查看它的 diff"), in(func() { actEd.ShowDiffFor(r, d.Rel) }))
		case d.IsChangeDiff() && r != nil && d.Change.Kind == git.InCommit && d.Change.Code != 'D':
			iconButton(c, iconFile, i18n.T("在编辑器里查看此版本"), in(func() { actEd.OpenVersion(r, d.Change) }))
		case d.IsChangeDiff() && r != nil && d.Change.Code != 'D', d.Kind == docs.ReplacePreview && r != nil:
			iconButton(c, iconFile, i18n.T("在编辑器中打开"), in(func() { actEd.OpenFile(r, d.Rel, true) }))
		case d.Kind == docs.Compare && d.Snapshot != 0: // 本地历史 ↔ 工作区
			iconButton(c, iconUndo, i18n.T("恢复到这一份"), in(func() { actHist.RestoreSnapshot(d) }))
			iconButton(c, iconFile, i18n.T("在编辑器中打开"), in(func() { actEd.OpenPath(app.CompareRight(d)) }))
		case d.Kind == docs.Compare:
			iconButton(c, iconFile, i18n.T("在编辑器中打开左边的文件"), in(func() { actTree.CompareLeft(d) }))
		}
	})
}

// stripHidden 是标签条的滚动区比标签条高出、裁掉的那一截：mygo 横向滚动条的轨道（条宽 6，上下各 3）。
const stripHidden = 12

// tabStripAppActs 是 tabStrip（连同它传下去的函数）用到的 App 方法。
type tabStripAppActs interface {
	AfterFrame(fn func())
	RevealDoc(d *docs.Doc)
}

// tabStrip 是一组横向滚动的编辑器标签，占满标签条除了右端按钮以外的地方。
func tabStrip(win *app.Window, wsp *app.Workspace, actApp tabStripAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actTerm app.TermMod, c *wui.Context, g *app.Group) {
	ds, sel := actEd.GroupDocs(g)
	scrollStrip(c, &wsOf(win, wsp).group(g).strip, true, func() {
		// 画的是一份拷贝：右键菜单里关标签、拖标签放下都在这一圈里改组里的标签
		for i, x := range slices.Clone(ds) {
			tab(win, wsp, actApp, actEd, actGit, actHist, actTerm, c.Key(x), g, i, x, i == sel)
		}
	})
}

// scrollStrip 是卡片头里横向滚动的一排标签（编辑器、底栏的终端）。mygo 的横向滚动条 6 pt 宽、盖在标签的字上，宽度是整个窗口
// 一份的主题设置、单改不了这一个：所以滚动区比标签条高出 stripHidden、连同里面的滚动条裁掉，自己在底边画一条 2 pt 的细条，
// 指针在标签条上才有（VS Code 那样）。grow：占满剩下的地方；不然只有标签那么宽（标签少时后面的东西紧跟着最后一个标签），
// 挤不下了再缩、滚。
func scrollStrip(c *wui.Context, s *wui.ScrollState, grow bool, fn func()) {
	t := c.Theme()
	box := wui.Box(c.Key("stripBox")).MinWidth(0).Shrink(1).Height(headerHeight).Clip()
	if grow {
		box.Grow(1)
	}
	hover := box.Hovered()
	box.Children(func() {
		// 左上的圆角同卡片：Metal 只有最里层的裁剪是圆的，外层的（卡片）只按矩形裁，贴着卡片左边的标签（滚动后
		// 哪一个都可能）的方底色会在卡片的角上露出一个尖。无头截图的软件光栅没这个差别，看不出来。
		wui.ScrollHorizontal(c.Key("strip")).TrackScroll(s).Height(headerHeight+stripHidden).Shrink(0).Padding(0, 0, stripHidden, 0).Radius(cardRadius-1, 0, 0, 0).
			AlignItems(wui.Center).Children(fn)
		if w := s.Bounds(c).W; hover && s.MaxX > 0 && w > 0 {
			thumb := max(w*w/(w+s.MaxX), 24)
			wui.Box(c.Key("thumb")).Absolute().Bottom(0).Left((w - thumb) * min(s.X/s.MaxX, 1)).Width(thumb).Height(2).Radius(1).
				Background(t.TextMuted.Alpha(0.45))
		}
	})
}

// tabAppActs 是 tab（连同它传下去的函数）用到的 App 方法。
type tabAppActs interface {
	AfterFrame(fn func())
	RevealDoc(d *docs.Doc)
}

func tab(win *app.Window, wsp *app.Workspace, actApp tabAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actTerm app.TermMod, c *wui.Context, g *app.Group, i int, d *docs.Doc, active bool) {
	t := c.Theme()
	tr, tt := actTerm.TermTabOf(d) // 编辑器区的终端：双击改名（同底栏的终端标签）
	if tt != nil && actTerm.TermRenaming(tt) != nil {
		renameTab(wsOf(win, wsp), actTerm, c, tr, tt)
		return
	}
	// 当前标签和卡身同色、盖住卡片头底下那条线；别的标签是头上的一个圆角块，悬停才有底色
	el := tooltip(c, panelTab(c, active).Label(i18n.Tf("标签 %s", d.Title)), d.Where())
	ctxMenu(wsOf(win, wsp), c, el, menuOwner{"tab", fmt.Sprintf("%p", d)}, func(m menu) { tabMenu(win, actApp, actEd, actGit, actHist, actTerm, m, d) })
	hover := el.Hovered()
	if gv := wsOf(win, wsp).group(g); active && gv.tabShown != d { // 换了当前标签（点、新开的、关掉别的、后退 / 前进）：滚到看得见
		gv.tabShown = d
		el.ScrollIntoView()
	}
	if el.Clicked() {
		actEd.SelectIn(g, i)
	}
	if el.DoubleClicked() {
		actEd.PinTab(d)
		if tt != nil {
			actTerm.StartRenameTerm(tr, tt)
		}
	}
	// 拖标签换位置：拖到哪个标签上就放到它的位置，那一边画一条强调色的竖线；别的组的标签拖过来插在它左边
	el.Drag(d)
	if el.Dragging() {
		el.Opacity(0.5)
	}
	over, _ := wui.DragOver[*docs.Doc](el)
	if v, ok := wui.Drop[*docs.Doc](el); ok && v != d {
		actEd.DropOnTab(v, d)
	}
	el.Children(func() {
		if over != nil && over != d {
			ds, _ := actEd.GroupDocs(g)
			dropMark(c, !slices.Contains(ds, over) || slices.Index(ds, over) > i)
		}
		docGlyph(win.Settings(), actTerm.TabAgent, actTerm.TermTabOf, c, d, false)
		if r := actEd.RepoOf(d); r != nil && r != wsp.Current() {
			wui.Text(c, r.Name+" /").FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(0).Margin(0, 0, textNudge, 0)
		}
		fg := panelTabColor(c, el, active)
		if active && g != actEd.FocusedGroup() && !hover { // 别的组的当前标签也是灰的：键盘不在那儿
			fg = t.TextMuted
		}
		title := panelTabText(c, d.Title, fg)
		if !d.Pinned {
			title.Italic()
		}
		if d.Copy > 0 { // 镜像：和正本共用改动
			tip := i18n.Tf("同一个文件的第 %d 份，改动是同一份", d.Copy+1)
			tooltip(c, wui.Icon(c.Key("copy"), iconCopy).FontSize(iconInline).TextColor(t.TextMuted).Shrink(0).Margin(0, 0, textNudge, 0).Label(tip), tip)
		}
		tabClose(actEd.CloseDoc, c, d, active, hover)
	})
}

// docGlyph 是标签前面的图标：文件按名字（fileGlyph），Diff、历史版本、终端、搜索、设置、替换预览、比较、变基各有一个；
// 打开的编辑器那一行用同一个。on 为画在实心的强调色底上。
func docGlyph(set *workspace.Settings, tabAgent func(tab *app.TermTab) app.AgentKind, termTabOf func(d *docs.Doc) (*app.Repo, *app.TermTab), c *wui.Context, d *docs.Doc, on bool) {
	ic := docKindIcon(d)
	if ic == nil {
		fileGlyph(set, c, d.Title, on)
		return
	}
	col := c.Theme().TextMuted
	if on {
		col = c.Theme().AccentText.Alpha(0.75)
	}
	wui.Icon(c, ic).FontSize(iconRow).TextColor(col).Shrink(0)
	if d.Kind == docs.Term {
		if _, tab := termTabOf(d); tab != nil {
			agentMark(c, tabAgent(tab))
		}
	}
}

// docKindIcon 是标签种类的图标：Diff、比较、历史版本、终端、搜索、设置、替换 / 重构预览、变基、Markdown 预览各有一个；
// 文件为 nil（按名字上色，fileGlyph）。标签、打开的编辑器那一行和标题栏的面包屑用同一个。
func docKindIcon(d *docs.Doc) *wui.SVG {
	switch d.Kind {
	case docs.Diff, docs.Compare:
		return iconDiff
	case docs.Version:
		return iconHistory
	case docs.TermText, docs.Term:
		return iconTerminal
	case docs.SearchDoc:
		return iconSearchDoc
	case docs.SettingsDoc:
		return iconSettings
	case docs.ReplacePreview, docs.RefactorPreview:
		return iconReplace
	case docs.Rebase:
		return iconRebase
	case docs.MDPreview:
		return iconEye
	}
	return nil
}

// kindStatus 是状态栏右边按标签种类写的那一条状态（只读 · 终端输出、跟着源文件、和现在的设置一样…）；
// 文件和 Diff 没有专门的一条（照改没改、就地编辑写），返回 false。
func kindStatus(termTabOf func(d *docs.Doc) (*app.Repo, *app.TermTab), item func(s string) wui.Element, t *wui.Theme, d *docs.Doc) bool {
	switch d.Kind {
	case docs.Version:
		item(i18n.Tf("只读 · 提交 %s", git.Short(d.Commit)))
	case docs.TermText:
		item(i18n.T("只读 · 终端输出"))
	case docs.SearchDoc:
		item(i18n.T("只读 · 搜索结果"))
	case docs.ReplacePreview:
		item(i18n.T("只读 · 替换预览，没有写盘"))
	case docs.RefactorPreview:
		item(i18n.T("只读 · 重构预览，按“应用改动”之前什么都没改"))
	case docs.Compare:
		if d.Snapshot != 0 {
			item(i18n.T("只读 · 本地历史"))
		} else {
			item(i18n.T("只读 · 比较"))
		}
	case docs.MDPreview:
		item(app.KeyHint("view.markdownSidePreview", "跟着源文件 · %s 关掉", "跟着源文件"))
	case docs.Term:
		if _, tab := termTabOf(d); tab != nil {
			if p := tab.Current(); p.Exited {
				item(i18n.Tf("已退出 %d", p.ExitCode))
			} else if p.Title != "" {
				item(p.Title)
			}
		}
		item(i18n.T("终端"))
	case docs.Rebase:
		item(i18n.Tf("交互式变基 · %s", app.RebaseSummary(d)))
	case docs.SettingsDoc:
		if d.Modified() {
			item(app.KeyHint("file.save", "没应用 · %s", "没应用")).FontWeight(600).TextColor(t.Warning)
		} else {
			item(i18n.T("和现在的设置一样"))
		}
	default:
		return false
	}
	return true
}

// dropMark 是拖着的标签放下去的位置：标签左边（left）或右边一条 2 pt 的强调色竖线。
func dropMark(c *wui.Context, left bool) {
	m := wui.Box(c.Key("drop")).Absolute().Top(4).Bottom(4).Width(2).Radius(1).Background(c.Theme().Accent)
	if left {
		m.Left(0)
	} else {
		m.Right(0)
	}
}

// tabClose 是标签右边 18×18 的一格（位置总占着，免得标签宽度跟着鼠标跳）：
//   - 有没保存的改动、没悬停：一个点（当前标签也是点，正在改的那个最要看出没存）；
//   - 悬停（hover，鼠标在整个标签上），或没改动的当前标签（active）：×，点了关掉（有改动会问要不要保存）；
//   - 别的：空着。
//
// 和 VS Code 一样：有改动是 ●，鼠标移上去才变 ×。
func tabClose(closeDoc func(d *docs.Doc), c *wui.Context, d *docs.Doc, active, hover bool) {
	t := c.Theme()
	x := wui.Box(c.Key("x")).Size(closeSize, closeSize).AlignItems(wui.Center).Justify(wui.Center).Radius(ctlRadius).Shrink(0)
	switch {
	case (d.Modified() || app.DiffDirty(d)) && !hover:
		tip := i18n.T("有没保存的改动")
		tooltip(c, x, tip).Children(func() { wui.Box(c).Size(8, 8).Radius(4).Background(t.TextMuted).Label(tip) })
	case active || hover:
		label := i18n.Tf("关闭 %s", d.Title)
		tooltip(c, x.Label(label).Cursor(wui.CursorPointer), label)
		fg := t.TextMuted
		if x.Hovered() {
			x.Background(toolFill(t, 0.06))
			fg = t.Text
		}
		x.Children(func() { wui.Icon(c, iconClose).FontSize(iconRow).TextColor(fg) })
		if x.Clicked() {
			closeDoc(d)
		}
	}
}

// docContentAppActs 是 docContent（连同它传下去的函数）用到的 App 方法。
type docContentAppActs interface {
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	ShowToast(msg string)
}

// docContent 是文件 / 历史版本标签的内容；focused 是它在有键盘的那组（给编辑器的焦点请求只归那组）。
func docContent(win *app.Window, wsp *app.Workspace, actApp docContentAppActs, actEd app.EdMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actPrefs app.PrefsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actWin app.WinMod, c *wui.Context, d *docs.Doc, focused bool) {
	t := c.Theme()
	switch {
	case d.Loading:
		loadingSlow(c, d)
	case d.Info != "":
		message(c, iconAlert, d.Info, d.Where(), t.TextMuted)
	case d.Image != nil:
		if bm, bad := bitmapOf(d, 0, d.Image); bm != nil {
			imageView(actMD.CanHex, actMD.SetHex, actWin.TakeFocus, c, d, bm, focused)
		} else {
			message(c, iconAlert, i18n.Tf("图片解码失败：%s", bad), d.Where(), t.TextMuted)
		}
	case d.Buf != nil && d.Preview:
		if d.Conflict {
			conflictBar(actEd.KeepMine, actEd.Reload, c, d)
		}
		if encodingReadOnly(d) {
			encodingBar(wsOf(win, wsp), actEd.ReopenWithEncoding, actEd.ConvertUTF8, c, d)
		}
		if docs.IsSVG(d.Name()) {
			svgPreview(actMD, actWin, c, d, focused)
			break
		}
		if focused {
			actWin.DropFocus(app.FocusEditor)
		}
		markdownPreview(win, actApp, actEd, actMD, actPrefs, c, d)
	case d.Buf != nil:
		mdHidden(d)
		if d.Conflict {
			conflictBar(actEd.KeepMine, actEd.Reload, c, d)
		}
		switch {
		case d.Hex:
			hexBar(actMD.CanHex, actMD.OpenDefault, actMD.SetHex, c, d)
		case d.Big:
			bigBar(c, d)
		case d.NoBase:
			noBaseLine(c)
		}
		if encodingReadOnly(d) {
			encodingBar(wsOf(win, wsp), actEd.ReopenWithEncoding, actEd.ConvertUTF8, c, d)
		}
		if d.Kind == docs.TermText {
			termTextBar(actTerm.CanRefreshTermText, actTerm.CopyTermText, actTerm.RefreshTermText, c, d)
		}
		if d.Kind == docs.SearchDoc {
			searchDocBar(wsOf(win, wsp), actSearch.ResearchSearchDoc, actSearch.SetSearchLines, c, d)
		}
		if d.Kind == docs.SettingsDoc {
			settingsDocBar(actPrefs.RegenSettingsDoc, c, d)
		}
		blocks, flagged := actOps.Conflicted(d)
		if len(blocks) > 0 || flagged {
			mergeBar(actOps, actEd, c, d, blocks, flagged)
		}
		actMD.EditorOptions(d)
		if d.RestoreTop() { // 恢复的标签：第一帧就滚（光标在视野里就不再动），光标不在视野里第一帧会被挪走，排过版再滚一次
			c.Invalidate()
		}
		keys := docKeys(actLSP, actOps, d, blocks)
		if d.Kind == docs.SearchDoc {
			keys = searchDocKeys(win.Update, actSearch.OpenSearchHit, c, d, keys)
		}
		ed := gedFile(win, wsp, actApp, actEd, actHist, actLSP, actMD, actOps, actPalette, actRepos, actSearch, c, d, keys)
		if focused && actWin.TakeFocus(app.FocusEditor) {
			ed.Focus()
		}
		if !d.ReadOnly() { // 别的应用拖来的文字插在光标处、访达拖来的文件照旧打开（DropOnDoc）；只读的不接，照旧是窗口打开文件
			if drop, ok := wui.DropData(ed, app.DataDrop); ok {
				actApp.DropOnDoc(d, drop)
			}
		}
	}
	if focused && !d.Loading && d.Buf == nil {
		actWin.DropFocus(app.FocusEditor) // 打不开就不等它了
	}
}

// conflictBar 在文件被别处改过、这里也改了时显示：重读丢掉这里的，或留着这里的。
func conflictBar(keepMine func(d *docs.Doc), reload func(d *docs.Doc), c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	wui.Row(c).Padding(5, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(t.Warning.Alpha(0.14)).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, iconAlert).FontSize(iconRow).TextColor(t.Warning)
		wui.Text(c, i18n.T("这个文件在磁盘上被改过了，这里的改动还没保存")).FontSize(11.5).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if linkButton(c, i18n.T("重新读取"), i18n.T("丢掉这里的改动，读磁盘上的")).Clicked() {
			reload(d)
		}
		if linkButton(c, i18n.T("保留我的"), i18n.T("下次保存直接覆盖磁盘上的")).Clicked() {
			keepMine(d)
		}
	})
}

// encodingReadOnly 是文件标签因为编码只读（要在上面放 encodingBar）：编码不能写回，或老编码编不回原样、选的编码解不通。
func encodingReadOnly(d *docs.Doc) bool {
	return d.IsFile() && !d.Hex && (!d.Enc.Writable() || d.Lossy || d.Broken)
}

// encodingBar 在编码只读的文件标签上面：说清楚为什么只读，"换编码…"按别的编码重新打开，解得通的可以转成 UTF-8（先问）。
func encodingBar(ws *wsView, reopenWithEncoding func(d *docs.Doc, enc textenc.Encoding), convertUTF8 func(d *docs.Doc), c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	msg := i18n.T("编码不明（不是 UTF-8），按原样显示、只读")
	switch {
	case d.Broken:
		msg = i18n.Tf("按 %s 解码有解不出来的字节，只读", d.Enc.Label())
	case d.Lossy:
		msg = i18n.Tf("按 %s 解码显示，有编回去和原来不一样的字节，只读", d.Enc.Label())
	case d.Enc != textenc.Unknown:
		msg = i18n.Tf("按 %s 解码显示，只读", d.Enc.Label())
	}
	wui.Row(c).Padding(5, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(t.Warning.Alpha(0.14)).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, iconAlert).FontSize(iconRow).TextColor(t.Warning)
		wui.Text(c, msg).FontSize(11.5).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		menuButton(ws, c, linkButton(c, i18n.T("换编码…"), i18n.T("用别的编码重新打开")), menuOwner{"reopenEnc", d.Where()}, func(m menu) { encodingChoices(reopenWithEncoding, m, d) })
		if d.Convertible() && linkButton(c, i18n.T("转成 UTF-8…"), i18n.T("按 UTF-8 重写这个文件，之后可以编辑")).Clicked() {
			convertUTF8(d)
		}
	})
}

// bigBar 是大文件（超过 8 MB，只读打开）标签上面淡淡的一条：说清楚关掉了哪些。
func bigBar(c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	wui.Row(c).Padding(5, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(t.TextMuted.Alpha(0.08)).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, iconLock).FontSize(iconRow).TextColor(t.TextMuted)
		wui.Text(c, i18n.Tf("大文件（%s），只读：不和 HEAD 对比，没有大纲、冲突检查和 blame", docs.HumanSize(d.Size))).FontSize(11.5).
			TextColor(t.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
	})
}

// noBaseLine 是超过 docs.MaxDiffBaseBytes、没和 HEAD 对比的文件标签上面淡淡的一句（没有底色和边框）。
func noBaseLine(c *wui.Context) {
	wui.Text(c, i18n.T("文件较大，不和 HEAD 对比")).FontSize(11).TextColor(c.Theme().TextMuted).
		SingleLine().Ellipsis("…").Padding(3, 10).Shrink(0)
}

// termTextBar 是终端输出标签上面的一条：几行、什么时候取的、只读，右边刷新（重新取那一格的内容）和复制全部。
func termTextBar(canRefreshTermText func(d *docs.Doc) bool, copyTermText func(d *docs.Doc), refreshTermText func(d *docs.Doc), c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	wui.Row(c).Padding(5, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(bannerFill(t)).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, iconTerminal).FontSize(iconRow).TextColor(t.TextMuted)
		wui.Text(c, i18n.Tn("终端输出的快照（%d 行，%s），只读", d.Lines, app.TermTextTaken(d).Format("15:04:05"))).FontSize(11.5).TextColor(t.TextMuted).
			SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		live := canRefreshTermText(d)
		tip := i18n.T("重新取这一格终端现在的内容")
		if !live {
			tip = i18n.T("这个终端已经关了")
		}
		squareButton(c, iconRefresh, i18n.T("刷新"), tip, toolSize, iconTool, !live, func() { refreshTermText(d) })
		squareButton(c, iconCopy, i18n.T("复制全部"), i18n.T("把这个标签里的全部内容复制到剪贴板"), toolSize, iconTool, false, func() { copyTermText(d) })
	})
}

// settingsDocBar 是设置文档（settings.json，app.OpenSettingsDoc）顶上的一行：⌘S 是套用设置，右边“恢复成现在的设置”。
func settingsDocBar(regenSettingsDoc func(d *docs.Doc), c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	wui.Row(c).Padding(3, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(bannerFill(t)).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, iconSettings).FontSize(iconRow).TextColor(t.TextMuted)
		wui.Text(c, app.KeyHint("file.save", "这是 state.json 里的 settings；%s 保存即生效，不认识的键或值不对会报错不保存",
			"这是 state.json 里的 settings；保存即生效，不认识的键或值不对会报错不保存")).FontSize(11.5).TextColor(t.TextMuted).
			SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if linkButton(c, i18n.T("恢复成现在的设置"), i18n.T("内容换回现在的设置（这里没保存的改动先问）")).Clicked() {
			regenSettingsDoc(d)
		}
	})
}

// searchDocBar 是搜索编辑器（app.OpenSearchEditor）顶上的一行：怎么打开一处，"上下文 N 行"菜单，重新搜索。
func searchDocBar(ws *wsView, researchSearchDoc func(d *docs.Doc), setSearchLines func(d *docs.Doc, n int), c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	running := app.SearchDocRunning(d)
	wui.Row(c).Padding(3, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(bannerFill(t)).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, iconSearchDoc).FontSize(iconRow).TextColor(t.TextMuted)
		wui.Text(c, i18n.T("双击、回车或 ⌘点一行，打开那个文件到那一行")).FontSize(11.5).TextColor(t.TextMuted).
			SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		lines := linkButton(c, i18n.Tn("上下文 %d 行", app.SearchDocLines(d)), i18n.T("每处前后显示几行（之后开的搜索编辑器也用它）"))
		menuButton(ws, c, lines, menuOwner{"searchLines", fmt.Sprintf("%p", d)}, func(m menu) {
			for _, n := range app.SearchContexts {
				if m.Item(i18n.Tn("%d 行", n)).Checked(n == app.SearchDocLines(d)).Chosen() {
					setSearchLines(d, n)
				}
			}
		})
		if running {
			wui.Spinner(c)
		}
		squareButton(c, iconRefresh, i18n.T("重新搜索"), i18n.T("按这个标签的条件和范围再搜一遍，重写内容"), toolSize, iconTool, running,
			func() { researchSearchDoc(d) })
	})
}

// searchDocKeys 给搜索编辑器加上 ⏎ 和双击：打开光标那一行指向的文件（双击等编辑器先把光标放到点的地方）。
func searchDocKeys(update func(func()), openSearchHit func(d *docs.Doc, offset int), c *wui.Context, d *docs.Doc, next func(wui.InputEvent) bool) func(wui.InputEvent) bool {
	return func(ev wui.InputEvent) bool {
		switch {
		case ev.Kind == wui.InputKeyDown && ev.Key == wui.KeyEnter && ev.Mods == 0:
			openSearchHit(d, d.Caret())
			c.Invalidate()
			return true
		case ev.Kind == wui.InputPointerDown && ev.Button == 0 && ev.Clicks == 2 && ev.Mods == 0:
			update(func() { openSearchHit(d, d.Caret()) })
		}
		return next(ev)
	}
}

// loadingSlow 是标签读着时的内容：读了 app 的 loadingDelay 还没读完（d.SlowLoad）才画"读取中…"，
// 在那之前只占满、露出编辑区的底（预览标签换文件时不先闪转圈）。
func loadingSlow(c *wui.Context, d *docs.Doc) {
	if d.SlowLoad {
		loading(c)
	}
	wui.Spacer(c).Grow(1)
}

// diffContent 是 Diff 标签的内容和它底部的一行。
func diffContent(win *app.Window, wsp *app.Workspace, actEd app.EdMod, actGit app.GitMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	switch {
	case d.Loading:
		loadingSlow(c, d)
	case d.Info == app.GoneNote:
		message(c, iconCheck, i18n.T(d.Info), d.Where(), t.TextMuted)
	case d.Info != "" && d.Submodule:
		subDiff(actOps.AddSubmoduleRepo, actEd.RepoOf, actOps.SubmoduleWindow, c, d)
	case d.Info != "":
		message(c, iconAlert, d.Info, d.Where(), t.TextMuted)
	case d.ImgDiff != nil:
		imageDiff(actMD.CanHex, actMD.SetHex, c, d)
	case d.DiffModel != nil:
		stage, unstage, discard := app.HunkOps(d)
		diffLook(win.Layout(), d, (stage || unstage || discard) && d.EditDoc == nil) // 就地编辑时不放块级暂存、丢弃（磁盘上的和缓冲区里的会对不上）
		if !d.DiffModel.LineSelection {
			app.ClearSelectedLines(d)
		}
		gedDiff(win, wsp, actEd, actGit, actMD, actOps, actRepos, c, d)
		if n := app.SelectedLineCount(d); n > 0 { // Esc 登记在外面一层
			c.OnShortcut(0, wui.KeyEscape, func() { app.ClearSelectedLines(d) })
			linesBar(actOps.DiscardLines, actOps.StageLines, actOps.UnstageLines, c, d, n, stage, unstage, discard)
		}
	default:
		wui.Spacer(c).Grow(1)
	}
	diffFooter(actEd.RepoOf, c, d)
}

// diffLook 定 Diff 标签、替换预览、比较的 diff 这一帧是并排还是统一（一边是空的 —— 新文件、删掉的文件 —— 总是统一，
// 不然一半宽度是斜纹）；刚读出来、切了局部 / 全文时让 ged 把光标所在（还没动过就是第一处；替换预览从一处进来的是那一处的）
// 那块改动滚进视图。actions 是每块上放暂存 / 取消暂存 / 丢弃、能点行号选行（只有 Diff 标签按改动的种类有）。
// 字体、软换行、折叠条由 gedDiff 给 ged。
func diffLook(lay *workspace.Panels, d *docs.Doc, actions bool) {
	d.DiffModel.Present(lay.Unified || oneSided(d.DiffModel), actions)
	if line, ok := d.TakeHunkFocus(); ok { // 刚读出来、切了局部 / 全文：ged 下一帧把这处改动滚进视图（GedFocus，-1 是光标所在那处，还没有就第一处）
		viewOf(d).gedFocus = line
	}
}

// replaceContent 是替换预览标签：顶上 replaceBar，下面是只读的 diff（现在 ↔ 替换后），底栏和 Diff 标签一样。
func replaceContent(win *app.Window, wsp *app.Workspace, actEd app.EdMod, actGit app.GitMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, c *wui.Context, d *docs.Doc) {
	replaceBar(wsp.SearchView(), actSearch, c, d)
	switch {
	case d.Info != "":
		message(c, iconAlert, d.Info, d.Where(), c.Theme().TextMuted)
	case d.DiffModel != nil:
		diffLook(win.Layout(), d, false)
		gedDiff(win, wsp, actEd, actGit, actMD, actOps, actRepos, c, d)
	default:
		wui.Spacer(c).Grow(1)
	}
	diffFooter(actEd.RepoOf, c, d)
}

// compareContent 是比较标签（docs.Compare）：只读的 diff，没有暂存 / 丢弃的按钮、不能选行。
func compareContent(win *app.Window, wsp *app.Workspace, actEd app.EdMod, actGit app.GitMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, c *wui.Context, d *docs.Doc) {
	switch {
	case d.Info != "":
		message(c, iconAlert, d.Info, d.Where(), c.Theme().TextMuted)
	case d.DiffModel != nil:
		diffLook(win.Layout(), d, false)
		gedDiff(win, wsp, actEd, actGit, actMD, actOps, actRepos, c, d)
	default:
		wui.Spacer(c).Grow(1)
	}
	diffFooter(actEd.RepoOf, c, d)
}

// replaceBarActs 是 replaceBar 要搜索模块做的事（app.SearchMod 满足它）。
type replaceBarActs interface {
	PreviewCount(d *docs.Doc) int
	PreviewStale(d *docs.Doc) bool
	RegenPreview(d *docs.Doc)
	ReplaceFromPreview(d *docs.Doc)
}

// replaceBar 是替换预览上面的一条：按当前搜索与替换生成、没有写盘，右边“替换这个文件（N 处）”（和结果右键一样不问，换完关掉预览）。
// 结果变了（重搜、排除了几处、改了替换词）就说预览旧了、替换灰掉，旁边“重新生成”。
func replaceBar(search *app.SearchState, act replaceBarActs, c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	stale := act.PreviewStale(d)
	bg, ic, fg, msg := bannerFill(t), iconReplace, t.TextMuted, i18n.T("按当前搜索与替换生成，没有写盘")
	if stale {
		bg, ic, fg, msg = t.Warning.Alpha(0.14), iconAlert, t.Warning, i18n.T("搜索结果变了，这个预览是旧的")
	}
	wui.Row(c).Padding(5, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(bg).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Icon(c, ic).FontSize(iconRow).TextColor(fg)
		wui.Text(c, msg).FontSize(11.5).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if stale && search.CanReplace() && iconAction(c.Key("regen"), iconRefresh, i18n.T("重新生成"), i18n.T("按现在的搜索结果和替换词再生成这个预览"), "", wui.Transparent) {
			act.RegenPreview(d)
		}
		n := act.PreviewCount(d)
		why := ""
		switch {
		case stale:
			why = i18n.T("搜索结果变了，这个预览是旧的")
		case n == 0:
			why = i18n.T("没有要替换的")
		}
		if iconAction(c.Key("replace"), iconReplace, i18n.Tf("替换这个文件（%d 处）", n),
			i18n.T("换掉这个文件里没排除的几处（开着的改编辑器里的，没开的直接写盘），换完关掉预览"), why, t.Accent) {
			act.ReplaceFromPreview(d)
		}
	})
}

// hunkActions 是 Diff 里指针下（或光标所在）那一块改动右上角的按钮：未暂存的能暂存、丢弃这一块，
// 已暂存的能取消暂存这一块。写操作走 git apply，丢弃先问。
func hunkActions(discardHunk func(d *docs.Doc, h text.DiffHunk), stageHunk func(d *docs.Doc, h text.DiffHunk), unstageHunk func(d *docs.Doc, h text.DiffHunk), c *wui.Context, bar wui.Element, d *docs.Doc, h text.DiffHunk, stage, unstage, discard bool) {
	t := c.Theme()
	// 浮在 diff 上：外层一块 Surface 底和描边，里面是图标（iconAction），不再各自是按钮的样子
	bar.Row().Gap(0).Padding(1).Radius(6).Background(t.Surface).Border(1, t.Border)
	bar.Children(func() {
		button := func(key string, ic *wui.SVG, label, tip string, fg wui.Color) bool {
			return iconAction(c.Key(key), ic, label, tip, "", fg)
		}
		if stage && button("stage", iconPlus, i18n.T("暂存这一块"), i18n.T("只把这一块改动加进暂存区（git apply --cached）"), wui.Transparent) {
			stageHunk(d, h)
		}
		if unstage && button("unstage", iconMinus, i18n.T("取消暂存这一块"), i18n.T("把这一块改动移出暂存区，工作区不动（git apply --cached -R）"), wui.Transparent) {
			unstageHunk(d, h)
		}
		if discard && button("discard", iconUndo, i18n.T("丢弃这一块"), i18n.T("把工作区里这一块恢复成暂存区的样子（会先问）"), t.Danger) {
			discardHunk(d, h)
		}
	})
}

// linesBar 是 Diff 里点行号选着几行时底下那一栏（行级暂存）：选了几行，暂存 / 丢弃或取消暂存选中的行，取消选择（Esc）。
// 放在底下，选行时上面的行不会往下挪。
func linesBar(discardLines func(d *docs.Doc), stageLines func(d *docs.Doc), unstageLines func(d *docs.Doc), c *wui.Context, d *docs.Doc, n int, stage, unstage, discard bool) {
	t := c.Theme()
	button := func(ic *wui.SVG, label, tip string) bool {
		return iconAction(c.Key(label), ic, label, tip, "", wui.Transparent)
	}
	wui.Row(c).Padding(4, 10).Gap(4).AlignItems(wui.Center).Shrink(0).Background(bannerFill(t)).
		BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
		wui.Text(c, i18n.Tn("选中 %d 行", n)).FontSize(11.5).FontWeight(600).SingleLine().Shrink(0)
		wui.Text(c, i18n.T("⇧ 点行号扩大选择")).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		wui.Spacer(c).Grow(1)
		if stage && button(iconPlus, i18n.T("暂存选中的行"), i18n.T("只把选中的这几行改动加进暂存区（git apply --cached）")) {
			stageLines(d)
		}
		if unstage && button(iconMinus, i18n.T("取消暂存选中的行"), i18n.T("把选中的这几行改动移出暂存区，工作区不动（git apply --cached）")) {
			unstageLines(d)
		}
		if discard && button(iconUndo, i18n.T("丢弃选中的行…"), i18n.T("把工作区里选中的这几行恢复成暂存区的样子（会先问）")) {
			discardLines(d)
		}
		if button(iconClose, i18n.T("取消选择"), i18n.T("取消选中的行（Esc）")) {
			app.ClearSelectedLines(d)
		}
	})
}

// oneSided 是 diff 的一边是空的：新文件（旧的一边空）或删掉的文件（新的一边空）。两边都空不算。
func oneSided(st *docs.DiffModel) bool {
	if st == nil {
		return false
	}
	empty := func(b *text.Buffer) bool { return b == nil || b.Len() == 0 }
	return empty(st.Old) != empty(st.New)
}

// diffFooter 是 Diff 标签底部的状态行：左边是 +/− 统计和比较的两侧，右边是两组切换。
func diffFooter(repoOf func(d *docs.Doc) *app.Repo, c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	wui.Row(c).Height(26).Padding(0, 8, 0, 10).Gap(8).AlignItems(wui.Center).Shrink(0).
		BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
		if d.DiffModel != nil {
			added, deleted := d.DiffModel.Stats()
			wui.Textf(c, "+%d", added).Font(mono()).FontSize(11).FontWeight(600).TextColor(t.Success).Shrink(0)
			wui.Textf(c, "−%d", deleted).Font(mono()).FontSize(11).FontWeight(600).TextColor(t.Danger).Shrink(0)
		}
		cl, tip := compareLabel(d.Change)
		switch d.Kind {
		case docs.ReplacePreview:
			cl = i18n.T("现在 ↔ 替换后")
		case docs.RefactorPreview:
			cl = i18n.T("现在 ↔ 重构后")
		case docs.Compare:
			cl, tip = i18n.T("文件 ↔ 文件"), d.Abs+"\n↔ "+app.CompareRight(d)
			if d.Snapshot != 0 {
				cl = i18n.T("本地历史 ↔ 工作区")
			}
			if app.CompareRight(d) == "" {
				cl, tip = i18n.T("文件 ↔ 剪贴板"), d.Abs+"\n↔ "+i18n.T("剪贴板")
			}
		}
		tip = cmp.Or(tip, cl)
		if d.Change.Kind == git.Conflict && d.Change.Code == 'S' {
			tip += "\n" + stagesTip(repoOf(d))
		}
		wui.Text(c, cl).FontSize(10.5).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Tooltip(tip)
		wui.Spacer(c).Grow(1)
		if cur, n, _ := app.HunkPos(d); n > 0 { // 局部 | 全文、并排 | 统一在标签条上（diffTools）
			s := i18n.Tn("%d 处改动", n)
			if cur >= 0 {
				s = i18n.Tf("第 %d / %d 处改动", cur+1, n)
			}
			wui.Text(c, s).FontSize(10.5).TextColor(t.TextMuted).SingleLine().Shrink(0)
		}
	})
}

// diffToolsOpsActs 是 diffTools 要Git 操作模块做的事（app.OpsMod 满足它）。
type diffToolsOpsActs interface {
	CanEditDiff(d *docs.Doc) bool
	GoToHunk(d *docs.Doc, dir int)
	ToggleDiffEdit(d *docs.Doc)
}

// diffToolsEdActs 是 diffTools 要编辑器模块做的事（app.EdMod 满足它）。
type diffToolsEdActs interface {
	ToggleLayout()
	ToggleScope()
}

// diffTools 是 Diff 标签在标签条右端的控件：上一处 / 下一处改动（到头灰掉），
// 竖线，只看改动附近（开着 = 不是全文），并排 / 统一（图标画现在的样子，点了换），后面有"在编辑器打开"时再一道竖线。
func diffTools(lay *workspace.Panels, actOps diffToolsOpsActs, actEd diffToolsEdActs, c *wui.Context, d *docs.Doc, in func(func()) func(), pencil bool) {
	sep := func() { wui.Box(c).Size(1, 14).Background(c.Theme().Border).Shrink(0).Margin(0, 3) }
	toolButton(c, iconChevronUp, app.Tip(i18n.T("上一处改动"), "diff.prevHunk"), !app.CanGoToHunk(d, -1), in(func() { actOps.GoToHunk(d, -1) }))
	toolButton(c, iconChevron, app.Tip(i18n.T("下一处改动"), "diff.nextHunk"), !app.CanGoToHunk(d, 1), in(func() { actOps.GoToHunk(d, 1) }))
	sep()
	toggleButton(c, iconFold, app.Tip(i18n.T("只看改动附近"), "diff.full"), !lay.FullDiff, in(actEd.ToggleScope))
	ic, tip := iconColumns, i18n.T("并排，点了换成统一")
	if lay.Unified {
		ic, tip = iconRows, i18n.T("统一，点了换成并排")
	}
	if oneSided(d.DiffModel) { // 新文件 / 删掉的文件总是一栏，换不了
		toolButton(c, iconRows, i18n.T("只有一边有内容，只显示一栏"), true, func() {})
	} else {
		iconButton(c, ic, app.Tip(tip, "diff.unified"), in(actEd.ToggleLayout))
	}
	if actOps.CanEditDiff(d) || app.DiffEditing(d) {
		sep()
		tip := i18n.T("就地编辑：直接改工作区那一边，保存写回文件")
		if app.DiffEditing(d) {
			tip = i18n.T("退出编辑，只看")
		}
		toggleButton(c, iconPencil, app.Tip(tip, "diff.editInPlace"), app.DiffEditing(d), in(func() { actOps.ToggleDiffEdit(d) }))
	}
	if pencil {
		sep()
	}
}

// compareLabel 说明 diff 比较的是哪两边：底栏写的字和悬停提示（空就是和字一样）。已暂存 / 未暂存写成大白话，
// git 的叫法（HEAD ↔ 索引）放进提示。
func compareLabel(ch git.Change) (string, string) {
	switch ch.Kind {
	case git.Staged:
		return i18n.T("已暂存的改动"), i18n.T("HEAD ↔ 索引")
	case git.Unstaged:
		return i18n.T("未暂存的改动"), i18n.T("索引 ↔ 工作区")
	case git.InCommit:
		if ch.Range { // 比较两个提交：Parent 是起点
			return git.Short(ch.Parent) + " ↔ " + git.Short(ch.Commit), ""
		}
		return i18n.Tf("父提交 ↔ %s", git.Short(ch.Commit)), ""
	case git.Conflict:
		if ch.Code == 'S' {
			return i18n.T("我们的（:2）↔ 他们的（:3）"), ""
		}
		return i18n.T("HEAD ↔ 工作区（有冲突）"), ""
	default:
		return i18n.T("新文件"), ""
	}
}
