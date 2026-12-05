package ui

import (
	"github.com/lemoeade/grove/internal/docs"
	"slices"
	"strconv"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

var sidebarModes = []string{workspace.ModeFiles, workspace.ModeSearch, workspace.ModeGit, workspace.ModeOutline}

// sidebar 是左侧栏：顶部 文件 | 搜索 | Git | 大纲 四段切换，下面是对应的内容。
func sidebar(a *app.App, c *wui.Context) {
	// 侧栏不是卡片：直接画在窗口的材质（或"通透背景"关了时的纯色底）上
	col := wui.Column(c).Width(a.W.Lay.SidebarW).Shrink(0).MinHeight(0)
	tools := col.Hovered() || col.FocusWithin() // 文件树头部的按钮只在指针在侧栏里、或侧栏里有键盘焦点时画
	col.Children(func() {
		mode := 0
		for i, m := range sidebarModes {
			if m == a.W.Lay.SidebarMode {
				mode = i
			}
		}
		wui.Row(c).Height(headerHeight+4).Padding(0, 8).Gap(4).AlignItems(wui.Center).Shrink(0).Children(func() {
			seg := segIconTabs(c, &mode, seg{iconFiles, i18n.T("文件"), app.Tip(i18n.T("文件"), "view.files")},
				seg{iconSearch, i18n.T("搜索"), app.Tip(i18n.T("搜索"), "view.search")}, seg{iconBranch, "Git", app.Tip("Git", "view.git")},
				seg{iconOutline, i18n.T("大纲"), i18n.T("当前文件的大纲")}) // 靠左一组，不铺满
			if seg.Changed() {
				a.Ed().ShowSidebar(sidebarModes[mode])
			}
		})
		switch a.W.Lay.SidebarMode {
		case workspace.ModeSearch:
			searchView(a.W, a.Ws, a, a.Ops(), a.Repos(), a.Search(), a.Win(), c.Key("search"))
		case workspace.ModeGit:
			gitView(a.W, a.Ws, a, a.Ed(), a.Git(), a.Hist(), a.Ops(), a.Repos(), a.Search(), a.Term(), a.Tree(), a.Win(), a.Wt(), c.Key("git"))
		case workspace.ModeOutline:
			outlineView(a.W.Settings(), a.Ed(), a.Win(), c.Key("outline"))
		default:
			filesView(a.W, a.Ws, a, a.Ed(), a.Git(), a.Hist(), a.Ops(), a.Repos(), a.Search(), a.Term(), a.Tree(), a.Win(), a.Wt(), c.Key("files"), tools)
		}
	})
}

// noReposReposActs 是 noRepos 要仓库模块做的事（app.ReposMod 满足它）。
type noReposReposActs interface {
	ChooseRepoDir()
	ShowAllRepos()
}

// noReposAppActs 是 noRepos 要应用做的事（*app.App 满足它）。
type noReposAppActs interface {
	Exec(id string)
}

// noReposOpsActs 是 noRepos 要Git 操作模块做的事（app.OpsMod 满足它）。
type noReposOpsActs interface {
	OpenClone()
}

// noRepos 是列表里一个仓库都没有时侧栏的样子；空工作区（第一次用）是打开文件夹 / 工作区文件两个按钮。两种都能克隆。
func noRepos(wsPath string, hidden []string, actRepos noReposReposActs, actApp noReposAppActs, actOps noReposOpsActs, c *wui.Context) {
	t := c.Theme()
	wui.Column(c).Grow(1).MinHeight(0).Justify(wui.Center).AlignItems(wui.Center).Gap(10).Padding(16).Children(func() {
		wui.Icon(c, iconFolder).FontSize(iconEmpty).TextColor(t.TextMuted.Alpha(0.6))
		if wsPath == "" { // 空工作区：第一次用，或最近的都打不开了
			wui.Text(c, i18n.T("没有打开的工作区")).FontSize(sideSub).TextColor(t.TextMuted)
			if wui.Button(c, i18n.T("打开文件夹…")).Tooltip(app.Tip(i18n.T("打开文件夹"), "file.openFolder")).Clicked() {
				actApp.Exec("file.openFolder")
			}
			if wui.Button(c, i18n.T("打开工作区文件…")).Tooltip(i18n.T("打开 VS Code 的 .code-workspace")).Clicked() {
				actApp.Exec("file.openWsFile")
			}
			if wui.Button(c, i18n.T("克隆仓库…")).Tooltip(i18n.T("从地址克隆一个 Git 仓库，克隆完当工作区打开")).Clicked() {
				actOps.OpenClone()
			}
			return
		}
		wui.Text(c, i18n.T("列表里没有仓库")).FontSize(sideSub).TextColor(t.TextMuted)
		if wui.Button(c, i18n.T("添加仓库…")).Tooltip(app.Tip(i18n.T("添加仓库"), "repo.add")).Clicked() {
			actRepos.ChooseRepoDir()
		}
		if wui.Button(c, i18n.T("克隆仓库…")).Tooltip(i18n.T("从地址克隆一个 Git 仓库，克隆完加进列表")).Clicked() {
			actOps.OpenClone()
		}
		if len(hidden) > 0 {
			if wui.Button(c, i18n.T("显示移除的工作区仓库")).Clicked() {
				actRepos.ShowAllRepos()
			}
		}
	})
}

// filesViewAppActs 是 filesView（连同它传下去的函数）用到的 App 方法。
type filesViewAppActs interface {
	AfterFrame(fn func())
	Exec(id string)
	Fail(title string, err error)
	ListSel(l app.ListID, r *app.Repo) *int
	OpenNewBranch(r *app.Repo, from string)
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
}

// filesView 是侧栏的文件模式：一棵树，每个仓库是根节点，下面是它的文件；底部筛选框筛所有仓库。
// 单击预览、双击 / 回车固定打开，改过的文件带状态字母，含改动的目录带个点。
// tools 是画不画头部那排按钮（VS Code 也是指针进了侧栏才出来）；不画时留一样高的空，行不跳；读着状态的转圈一直画。
func filesView(win *app.Window, wsp *app.Workspace, actApp filesViewAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, c *wui.Context, tools bool) {
	t := c.Theme()
	wui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		if win.Shared.Settings.ShowOpenEditors {
			openEditors(win, wsp, actApp, actEd, actGit, actHist, actTerm, c.Key("open"), tools)
		}
		wui.Row(c).Padding(0, 8, 2, 14).Gap(2).AlignItems(wui.Center).Shrink(0).Children(func() {
			wui.Text(c, i18n.T("仓库")).FontSize(sideTitle()).FontWeight(600).TextColor(t.TextMuted).Grow(1)
			if !tools {
				wui.Box(c).Size(0, toolSize).Shrink(0)
				if anyReading(c, wsp) {
					wui.Spinner(c)
				}
				return
			}
			if len(wsp.Repos) > 0 {
				iconButton(c, iconFilePlus, app.Tip(i18n.T("新建文件…"), "file.new"), func() { actApp.Exec("file.new") })
				iconButton(c, iconFolderPlus, app.Tip(i18n.T("新建文件夹…"), "file.newFolder"), func() { actApp.Exec("file.newFolder") })
			}
			if wsp.WsPath != "" { // 空工作区没有可以加进去的工作区文件
				iconButton(c, iconPlus, app.Tip(i18n.T("添加仓库…"), "repo.add"), actRepos.ChooseRepoDir)
			}
			toolButton(c, iconLocate, app.Tip(i18n.T("定位当前文件"), "file.revealCurrent"), !actTree.CanRevealCurrent(), actTree.RevealCurrent)
			iconButton(c, iconCollapseAll, i18n.T("收起所有目录"), actTree.CollapseAll)
			if anyReading(c, wsp) {
				wui.Spinner(c)
			} else {
				iconButton(c, iconRefresh, app.Tip(i18n.T("重新读取所有仓库的 git 状态"), "git.refresh"), func() { actApp.Exec("git.refresh") })
			}
		})
		cloneRows(wsOf(win, wsp), wsp.NetView(), actOps.CancelClone, c)
		if len(wsp.Repos) == 0 {
			noRepos(wsp.WsPath, wsp.Hidden, actRepos, actApp, actOps, c)
			return
		}
		rows := actTree.TreeRows()
		switch {
		case len(rows) == 0 && actTree.Filtering():
			message(c, iconSearch, i18n.T("没有匹配的文件"), "", t.TextMuted)
		default:
			wsOf(win, wsp).fileList.Key = func(i int) any { return rows[i].Key() }
			wsOf(win, wsp).fileList.Label = func(i int) string {
				row := rows[i]
				switch {
				case row.Edit && wsp.Tree.Edit != nil:
					return wsp.Tree.Edit.Label()
				case row.Root:
					return i18n.Tf("%s（仓库）", row.Repo.Name) // 名字在前：打字跳到仓库行
				case row.Note != "":
					return row.Note
				}
				return row.FindLabel() // 合并行念 "internal / ui"；去掉开头的点，打 git 跳到 .gitignore
			}
			wsOf(win, wsp).fileList.Selected = actApp.ListSel(app.ListFiles, nil)
			wsOf(win, wsp).fileList.Selection = actTree.TreeSelection() // ⌘点、⇧点、⌘A、拖着选多行
			wsOf(win, wsp).fileList.DragSelect = true
			// 右键不改选中：列表替我们选中时和点击分不开，会把那个文件预览出来。没选中的那行的菜单只对它（MenuRows）
			wsOf(win, wsp).fileList.MenuKeepsSelection = true
			actTree.HoverFileRow(-1)
			actTree.NoteTreeDrag(false) // 行在拖的话画的时候再设上（下一帧 FollowCurrent 看）
			if wsOf(win, wsp).treeSpans == nil {
				wsOf(win, wsp).treeSpans = map[int]wui.Rect{}
			}
			clear(wsOf(win, wsp).treeSpans)
			want, set := actTree.TakeTreeSel()
			var drag *app.TreeDrag // 选中的行拖起来带着的东西，这一帧算一次（每个选中的行都一样）
			dragOf := func(tr app.TreeRow) app.TreeDrag {
				if drag == nil {
					d := actTree.TreeDragOf(tr)
					drag = &d
				}
				return *drag
			}
			g := guidesFor(win.Settings(), wsp.TreeState(), actTree.Filtering, actTree.TreeRowAt)
			var list wui.Element
			listReq(actWin.TakeListReq, c, app.ListFiles, &wsOf(win, wsp).fileList, false)
			box := wui.Column(c).Grow(1).MinHeight(0).Clip() // 吸顶栈叠在列表上面
			box.Children(func() {
				list = sideList(win.Settings(), wsOf(win, wsp), c, &wsOf(win, wsp).fileList, len(rows), func(row wui.ListRow) {
					treeRow(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWin, actWt, row, rows[row.Index], dragOf, g)
				})
				listReq(actWin.TakeListReq, c, app.ListFiles, &wsOf(win, wsp).fileList, true)
				// 行记的是上一帧的位置：按列表这一帧滚了多少挪到这一帧，吸顶栈和行同帧（不然滚得快时顶上几层跳）
				if dy := sideShift(wsOf(win, wsp), &wsOf(win, wsp).fileList); dy != 0 && abs32(dy) < list.Bounds().H {
					for i, r := range wsOf(win, wsp).treeSpans {
						r.Y += dy
						wsOf(win, wsp).treeSpans[i] = r
					}
				}
				cmds, lb, rootBox := treeCommands(wsp.TreeState(), actTree), list.Bounds(), c.Root().Bounds()
				menuPress(wsOf(win, wsp), c, list, treeOwner{Blank: true}, func(m menu) { treeMenu(win.Settings(), wsp.Repos, actTree, m) }, func(ev wui.InputEvent) bool { // 行下面的空白处
					if sideWheel(wsOf(win, wsp), c, &wsOf(win, wsp).fileList, ev) { // menuPress 换掉了 sideList 装的 HandleInput
						return true
					}
					if isMenuKey(ev) && wsp.Tree.Edit == nil {
						openTreeMenuByKey(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, c, rows, lb, rootBox, ev.Time)
						return true
					}
					return cmds(ev)
				})
				stickyStack(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, c, rows, box.Bounds())
			})
			if actTree.FileHovered() < 0 {
				wsOf(win, wsp).treeTip.Leave() // 指针不在任何一行上：下回停在哪行都从头等
			}
			v := wsOf(win, wsp) // 松手会不会复制、是不是放不下：留给下一帧画拖着的行的光标
			v.treeCopying, v.treeDropCopy = v.treeDropCopy, false
			v.treeNoDrop, v.treeDropNone = v.treeDropNone, false
			if actTree.EndTreeDrop() {
				c.AnimationFrame() // 拖着停够了展开的目录：指针不动也画出来
			}
			if set {
				actTree.PinTreeSel(want) // 列表按键把选中挪回了旧的那项时，以应用选的为准
			}
			if list.Clicked() {
				actTree.ClearTreeSel() // 点在行下面的空白处（行自己接点击，列表只接到空白处的）
			}
			if list.Changed() {
				wsOf(win, wsp).treeTip.Dismiss()       // 点了一行：它的提示收掉，指针离开前不再出
				actTree.TreeListChanged(c.Modifiers()) // ⇧点时锚点可能是应用记的
				// ⌥点在侧边打开。⌥点已经单独选中的那行列表不报 Changed，那时用 ⌥回车或右键
				if c.Modifiers()&(wui.Cmd|wui.Shift) == 0 && actTree.FileHovered() == wsp.Tree.Sel {
					actTree.NoteTreeClick(wsp.Tree.Sel, c.Now())
				}
				actTree.ClickTreeRow(false, c.Modifiers()&wui.Alt != 0)
			}
			actTree.ApplyTreeClick() // 选中的行自己接的点击（它可拖，列表接不到）
			if list.Submitted() {
				actTree.ClickTreeRow(true, false)
			}
			// 键从注册表读（keybindings.json 改过的跟着变）；⏎ 是列表自己的（Submitted），tree.open 改成别的键时两个都能用
			fl := &wsOf(win, wsp).fileList.Handle
			onKey(c, fl, "tree.expand", actTree.TreeRight)
			onKey(c, fl, "tree.collapse", actTree.TreeLeft)
			if mods, key, ok := app.KeyOf("tree.open"); ok && (mods != 0 || key != wui.KeyEnter) {
				fl.OnShortcut(c, mods, key, func() { actTree.ClickTreeRow(true, false) })
			}
			onKey(c, fl, "tree.rename", actTree.RenameChosen)
			onKey(c, fl, "tree.trash", actTree.TrashChosen)
			onKey(c, fl, "tree.openSide", actTree.OpenSideChosen)
			if wsp.Tree.Edit == nil { // 输入名字时这几个键归输入框
				onKey(c, fl, "tree.quickLook", actTree.QuickLookChosen)
				// 窗口里 ⌘C ⌘V ⌘Z 先被菜单栏"编辑"接走（treeCommands），⌘D 是菜单栏的终端分屏（RunKey 分派到 tree.duplicate）；
				// 这里接的是没有菜单栏的时候（测试）
				onKey(c, fl, "tree.copy", actTree.CopyChosen)
				onKey(c, fl, "tree.paste", actTree.PasteChosen)
				onKey(c, fl, "tree.duplicate", actTree.DuplicateChosen)
				onKey(c, fl, "tree.undoKey", actTree.UndoFile)
				if wsp.Tree.Chosen.Len() > 1 {
					wsOf(win, wsp).fileList.OnShortcut(c, 0, wui.KeyEscape, actTree.ClearTreeChosen)
				}
			}
			actTree.NoteTreeFocus(wsOf(win, wsp).fileList.Focused(c))
			if actWin.WantsFocus(app.FocusFiles) && wsOf(win, wsp).fileList.Focus(c) {
				actWin.DropFocus(app.FocusFiles)
			}
			if actTree.TreeTruncated() {
				wui.Textf(c, i18n.T("匹配太多，只显示前 %d 个"), files.FilterCap).FontSize(sideSub).TextColor(t.TextMuted).
					Padding(4, 12).Shrink(0)
			}
		}
		// 底下不留 padding：筛选框的底边和右边卡片的底边一条线（卡片下面的缝算在状态栏里）
		wui.Box(c).Padding(6, 8, 0, 8).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
			field := wui.SearchField(c.Key("filter"), actTree.FilterInput()).Label(i18n.T("筛选文件")).
				Tooltip(app.Tip(i18n.T("按名字筛选所有仓库的文件；跨仓库模糊找文件用快速打开"), "file.quickOpen")).FontSize(sideSub).Fill()
			if field.Changed() {
				actTree.SetFilter(wsp.Tree.Filter)
			}
			if field.Submitted() {
				actTree.OpenFirstMatch()
			}
		})
	})
}

// treeCommandsActs 是 treeCommands 要文件树模块做的事（app.TreeMod 满足它）。
type treeCommandsActs interface {
	ChooseAllTree()
	CopyChosen()
	PasteChosen()
	UndoFile()
}

// treeCommands 接键盘在文件树上时菜单栏"编辑"的拷贝 / 粘贴 / 全选 / 撤销：窗口里 ⌘C ⌘V ⌘A ⌘Z 被这几项接走，
// 不当按键送来，只送给有焦点的元素的 HandleInput。输入名字时输入框有焦点，送不到这里。
func treeCommands(tree *app.TreeState, act treeCommandsActs) func(wui.InputEvent) bool {
	return func(ev wui.InputEvent) bool {
		if ev.Kind != wui.InputCommand || tree.Edit != nil {
			return false
		}
		// 菜单栏"编辑"的 ⌘C ⌘V ⌘Z：对应的命令还是这个键时才归文件树（keybindings.json 改走了就不接）
		std := func(id string, key wui.Key) bool {
			mods, k, ok := app.KeyOf(id)
			return ok && mods == wui.Cmd && k == key
		}
		switch {
		case ev.Text == "copy" && std("tree.copy", wui.KeyC):
			act.CopyChosen()
		case ev.Text == "paste" && std("tree.paste", wui.KeyV):
			act.PasteChosen()
		case ev.Text == "selectAll":
			act.ChooseAllTree()
		case ev.Text == "undo" && std("tree.undoKey", wui.KeyZ):
			act.UndoFile()
		default:
			return false
		}
		return true
	}
}

// 文件树里的右键菜单（空白处 treeMenu、行 rowMenu、仓库行、钉在顶上的行、压缩目录的每一段）是 Grove 自己画的
// （gmenu.go，issue #48），不用 ContextMenu（系统的 NSMenu）：mygo 弹系统菜单用的是
// popUpMenuPositioningItem:nil，左上角钉在点的地方，下面放不下时 AppKit 不往上翻，而是把菜单折起来、
// 底下出滚动箭头（issue #6）。也不用 PopoverMenu：按住右键拖到项上松开、子菜单延迟和安全三角、灰项的原因、
// 吞掉点外面那一下，它都没有。下面放不下就往上开，窗口本身都放不下才滚。见 docs/mygo-pitfalls.md。

// treeOwner 是文件树右键菜单对着的东西：一行（Key）、合并行的一段（Seg）、钉在顶上的那份（Pin），或者空白处。
type treeOwner struct {
	Key   app.FileKey
	Seg   string
	Pin   bool
	Blank bool
}

// menuOnRow 报菜单对着列表里 key 那一行（或它的一段）开着：那一行画描边。
func menuOnRow(ws *wsView, key app.FileKey) bool {
	o, ok := ws.menu.Owner.(treeOwner)
	return ws.menu.IsOpen() && ok && o.Key == key && !o.Pin && !o.Blank
}

// treeMenuActs 是 treeMenu 要文件树模块做的事（app.TreeMod 满足它）。
type treeMenuActs interface {
	CanUndoFile() bool
	CollapseAll()
	ExpandAllChanged()
	FileUndoLabel() string
	ToggleShowIgnored()
	UndoFile()
}

// treeMenu 是文件树空白处的右键菜单。
func treeMenu(set *workspace.Settings, repos []*app.Repo, act treeMenuActs, m menu) {
	if m.Item(i18n.T("显示被忽略的文件")).Checked(set.ShowIgnored).Chosen() {
		act.ToggleShowIgnored()
	}
	if m.Item(i18n.T("收起所有目录")).Chosen() {
		act.CollapseAll()
	}
	if m.Item(i18n.T("展开所有仓库有改动的目录")).Disabled(!slices.ContainsFunc(repos, app.HasChanges)).Chosen() {
		act.ExpandAllChanged()
	}
	m.Separator()
	undo := i18n.T("撤销上次文件操作")
	if l := act.FileUndoLabel(); l != "" {
		undo = i18n.Tf("撤销：%s", l)
	}
	if shortcut(m.Item(undo), "tree.undoKey").Disabled(!act.CanUndoFile()).Chosen() {
		act.UndoFile()
	}
}

// treeGuides 是这一帧画缩进参考线要的：画不画（设置开着、没在筛选），选中那行的上一级（那一级的线用淡字色）。
type treeGuides struct {
	on     bool
	repo   *app.Repo
	parent string // 选中行的上一级目录（仓库内路径，"" 是仓库根）
	level  int    // 上一级的深度（0 是仓库行），-1 为没有选中行
}

func guidesFor(set *workspace.Settings, tree *app.TreeState, filtering func() bool, treeRowAt func(i int) (app.TreeRow, bool)) treeGuides {
	g := treeGuides{on: !set.TreeNoGuides && !filtering(), level: -1}
	if sr, ok := treeRowAt(tree.Sel); ok && !sr.Root && sr.Note == "" && !sr.Edit {
		top := sr.Path
		if len(sr.Chain) > 0 {
			top = sr.Chain[0]
		}
		g.repo, g.parent, g.level = sr.Repo, files.DirOf(top), sr.Depth-1
	}
	return g
}

// 侧栏（文件树、Git、搜索、大纲、打开的编辑器）的字号：sideFont() 是正文（文件名、仓库名、变更、结果），
// sideSub 是次要的（分支、计数、目录、分组标题、说明，还有侧栏和右栏历史的筛选框、搜索框），sideMono 是搜索结果里的等宽代码行。
// 次要的只比正文小两号，层级还在、又不至于小得费眼（#5：原来是 13 / 10.5–11）。
const (
	sideSub  = 12
	sideMono = 12.5
)

// sideTitle 是侧栏视图标题（仓库、变更、大纲、打开的编辑器）的字号：VS Code 风格照 VS Code 的视图标题、分栏头 11、半粗，
// Grove 风格和次要的字一样大。
func sideTitle() float32 {
	if vscode() {
		return sideTitleVS
	}
	return sideSub
}

const sideTitleVS = 11

// 文件树每级缩进、图标到名字的间距（照 VS Code 8 / 6，缩进取 10，参考线不挤）；
// 目录 / 文件行的高见 look.go 的 treeRowH。
const (
	treeStep = 10
	treeGap  = 6
)

// treeIndent 是第 depth 级（1 是仓库下面第一级）的行左边的缩进，箭头（16 宽）从这里开始。
func treeIndent(depth int) float32 { return float32(6 + (depth+1)*treeStep) }

// guideX 是第 k 级（0 是仓库行）的缩进参考线离行左边多远：那一级的箭头正中。
func guideX(k int) float32 {
	if k == 0 {
		return 6 + 8 // 仓库行左 padding 6
	}
	return treeIndent(k) + 8
}

// drawGuides 在 el（第 tr.Depth 级的一行）上画它上面各级的竖线：1 px 描边色，选中行的上一级那条用淡字色。
// VS Code 风格照它的 tree.indentGuidesStroke（#A9A9A9，深色 #585858）：选中行的上一级那条是它，别的是它的 40%
// （tree.inactiveIndentGuidesStroke）。半透明的线压在选中、悬停的灰底上是深一点，不会像不透的浅色线那样把底切成一条一条的。
func drawGuides(el wui.Element, tr app.TreeRow, g treeGuides) {
	if !g.on || tr.Depth < 1 {
		return
	}
	depth, hl := tr.Depth, -1
	if g.repo == tr.Repo && (g.parent == "" || files.Under(tr.Path, g.parent) && tr.Path != g.parent) {
		hl = g.level
	}
	el.Draw(func(p *wui.Painter, r wui.Rect) {
		t := p.Theme()
		line, on := t.Border, t.TextMuted
		if vscode() {
			on = vsGuide(t)
			line = on.Alpha(0.4)
		}
		for k := 0; k < depth; k++ {
			col := line
			if k == hl {
				col = on
			}
			p.Fill(wui.Rect{X: r.X + guideX(k) - 0.5, Y: r.Y, W: 1, H: r.H}, col, 0)
		}
	})
}

// treeRowAppActs 是 treeRow（连同它传下去的函数）用到的 App 方法。
type treeRowAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
}

// treeRow 画文件树的一行：仓库根、目录、文件或说明。选中的文件 / 目录行可以拖（dragOf 是带着的东西），
// 拖到目录行或仓库行上移动；目录行和仓库行也接从访达拖进来的文件。筛选时不拖不放。g 是缩进参考线。
func treeRow(win *app.Window, wsp *app.Workspace, actApp treeRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, row wui.ListRow, tr app.TreeRow, dragOf func(app.TreeRow) app.TreeDrag, g treeGuides) {
	c := row.Context
	t := c.Theme()
	sel := onAccent(win.Settings(), row.Selected())
	muted, folder := t.TextMuted, t.TextMuted // 目录图标、改名框前的图标：不上强调色
	if sel {
		muted, folder = t.AccentText.Alpha(0.75), t.AccentText
	}
	filtering := actTree.Filtering()
	r := tr.Repo
	if tr.Edit {
		span(wsOf(win, wsp), row, editRow(win.Settings(), wsp.TreeState(), wsOf(win, wsp), actTree, actWin, c, tr, folder, sel))
		return
	}
	if tr.Note != "" {
		span(wsOf(win, wsp), row, wui.Row(c).MinHeight(treeRowH()).Padding(3, 8, 3, 30).AlignItems(wui.Center).Children(func() {
			wui.Text(c, tr.Note).FontSize(sideSub).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0)
		}))
		return
	}
	if tr.Root {
		repoRow(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, c, row, tr, filtering)
		return
	}
	indent := treeIndent(tr.Depth)
	if filtering {
		indent = 22
	}
	menuOn := menuOnRow(wsOf(win, wsp), tr.Key()) // 这一行（或合并行的一段）的右键菜单开着：画一圈描边
	el := wui.Row(c).MinHeight(treeRowH()).Padding(3, 8, 3, indent).Gap(treeGap).AlignItems(wui.Center)
	drawGuides(el, tr, g)
	menuRing(el, &menuOn)
	if b := span(wsOf(win, wsp), row, el); b.H > 0 {
		wsOf(win, wsp).treeRowH = b.H
	}
	hov := el.Hovered()
	if hov {
		actTree.HoverFileRow(row.Index)
	}
	k, pressing := actTree.TreePressed()
	pressing = pressing && k == tr.Key() // 按下时选中了这一行，还按着：松开之前接着收它的移动和松开
	var press func(wui.InputEvent) bool
	if pressing || !wsp.Tree.Chosen.Has(tr.Key()) {
		press = treePress(wsp.TreeState(), wsOf(win, wsp), actTree, row.Index, tr, indent)
	}
	menuPress(wsOf(win, wsp), c, el, treeOwner{Key: tr.Key()}, treeRowBuild(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, tr), press)
	if !filtering && wsp.Tree.Chosen.Has(tr.Key()) {
		// 按下归这一行了（列表接不到点击），点击记下来等列表建好再照列表的规矩做（ApplyTreeClick）
		el.Drag(dragOf(tr))
		if el.Clicked() || el.DoubleClicked() {
			actTree.TreeRowClicked(row.Index, el.ClickModifiers(), el.Clicked(), el.DoubleClicked(), c.Now())
			wsOf(win, wsp).treeTip.Dismiss()
		}
		if el.Dragging() {
			el.Opacity(0.5)
			actTree.NoteTreeDrag(true)
			switch {
			case wsOf(win, wsp).treeCopying:
				el.Cursor(wui.CursorCopy) // 拖着时光标归按下的这一行
			case wsOf(win, wsp).treeNoDrop:
				el.Cursor(wui.CursorNotAllowed)
			}
		}
	} else if tr.Sub != 0 && el.RowDoubleClicked() {
		actOps.OpenSubmodule(r, tr.Path)
		wsOf(win, wsp).treeTip.Dismiss()
	} else if !tr.Dir && el.RowDoubleClicked() {
		actEd.OpenFile(r, tr.Path, true)
		wsOf(win, wsp).treeTip.Dismiss()
	}
	if tr.Dir && !filtering && !tr.Linked && !tr.DirLink() { // 不往链接指的地方放
		treeDropTarget(wsOf(win, wsp), actTree, c, el, tr)
	}
	var nameEl wui.Element // 名字（截断了的话提示里带全名）；合并行没有（hasName 为假）
	hasName := false
	var inner []wui.Element // 行里自己带提示的小图标：指针在它们上面时不出行的提示
	defer func() {
		if !hov {
			return
		}
		var tip string
		switch {
		case tr.Sub == '-':
			tip = i18n.T("子模块还没初始化：双击初始化并更新")
		case tr.Sub != 0:
			tip = subTip(r, tr.Path)
		default: // 文件要 stat 一次：只在悬停时算（RowTip 记着）
			tip = actTree.RowTip(tr)
		}
		full := ""
		if hasName {
			full = cutName(c, nameEl, tr.Name, sideFont())
		}
		skip := actTree.TreeDragged() || slices.ContainsFunc(inner, wui.Element.Hovered)
		treeTip(wsOf(win, wsp), c, el, tr.Key(), full, tip, indent, skip)
	}()
	el.Children(func() {
		if tr.Dir {
			chevron(c, iconTool, tr.Open, tr.Label(), muted, func() { actTree.ToggleDir(r, tr.Path) })
			folderGlyph(win.Settings(), c, dirsOf(tr.Row), tr.Open, tr.Ignored, sel)
			nameCol := dirNameColor(win.Settings(), t, tr, muted, sel)
			if len(tr.Chain) > 0 {
				chainName(wsOf(win, wsp), c, tr, muted, nameCol, false, func(m menu, seg files.Row) {
					rowMenu(win, wsp, actApp, actEd, actGit, actHist, actOps, actSearch, actTerm, actTree, m, tr, seg)
				})
			} else {
				nameEl, hasName = wui.Text(c, tr.Name).FontSize(sideFont()).SingleLine().Ellipsis("…").MinWidth(0), true
				if nameCol != nil {
					nameEl.TextColor(*nameCol)
				}
			}
			if tr.Mark {
				inner = append(inner, wui.Box(c).Size(6, 6).Radius(3).Background(codeColor(t, 'M')).Shrink(0).Tooltip(i18n.T("里面有未提交的改动")))
			}
			if l, ok := app.FilesOf(r).Link(tr.Path); ok { // 指向目录的链接：展开看里面，git 状态照文件那样跟在后面
				inner = append(inner, wui.Icon(c, iconLink).FontSize(iconRow).TextColor(muted).Shrink(0).Tooltip(app.LinkTip(l)))
				if tr.Code != 0 {
					wui.Spacer(c).Grow(1)
					codeLetter(c, t, tr.Code, sel)
				}
			}
			return
		}
		if !filtering {
			wui.Box(c).Width(16).Shrink(0)
		}
		dim := tr.Ignored || tr.Sub == '-' // 被 .gitignore 忽略的、没初始化的子模块灰显
		// 子模块：仓库图标，强调色（两种图标风格一样）
		if tr.Sub != 0 {
			col := folder
			if dim {
				col = muted
			}
			wui.Icon(c, iconSubmodule).FontSize(iconTool).TextColor(col)
		} else {
			fileGlyphSize(win.Settings(), c, tr.Name, sel, dim, iconTool)
		}
		// 筛选的行：名字和后面淡字的目录里命中的字加底色（和快速打开一样）
		hl := t.Accent.Alpha(0.22)
		if sel {
			hl = t.AccentText.Alpha(0.28)
		}
		var name wui.Element
		if filtering && tr.Hits != nil {
			name = hitText(c, tr.Name, tr.Hits, len(tr.Path)-len(tr.Name), hl)
		} else {
			name = wui.Text(c, tr.Name)
		}
		name.FontSize(sideFont()).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		nameEl, hasName = name, true
		if dim {
			name.TextColor(muted)
		} else if tr.Code != 0 && !win.Shared.Settings.TreeNoStatusColors {
			statusName(t, name, tr.Code, sel)
		}
		if l, ok := app.FilesOf(r).Link(tr.Path); ok { // 符号链接：名字后面一个链接图标，悬停看指向哪（双击打开的还是链接本身）
			inner = append(inner, wui.Icon(c, iconLink).FontSize(iconRow).TextColor(muted).Shrink(0).Tooltip(app.LinkTip(l)))
		}
		if dir := files.DirOf(tr.Path); filtering && dir != "" {
			hitText(c, dir, tr.Hits, 0, hl).FontSize(sideSub).TextColor(muted).MinWidth(0).Shrink(2)
		}
		if tr.Sub != 0 || tr.Code != 0 {
			wui.Spacer(c).Grow(1)
		}
		if tr.Sub != 0 {
			label := i18n.T("子模块")
			if tr.Sub == '-' {
				label = i18n.T("未初始化")
			}
			wui.Text(c, label).FontSize(sideSub).TextColor(muted).SingleLine().Shrink(0)
		}
		if tr.Code != 0 {
			codeLetter(c, t, tr.Code, sel)
		}
	})
}

// codeLetter 是文件树和 Git 栏行末的 git 状态字母（M / A / ? …），实心选中块上（sel）是白的。
func codeLetter(c *wui.Context, t *wui.Theme, code byte, sel bool) {
	col := codeColor(t, code)
	if sel {
		col = t.AccentText
	}
	wui.Text(c, string(code)).Font(mono()).FontSize(sideSub).FontWeight(700).TextColor(col).Shrink(0)
}

// treeRowBuildAppActs 是 treeRowBuild（连同它传下去的函数）用到的 App 方法。
type treeRowBuildAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
}

// treeRowBuild 是列表里 tr 这一行（整行，不是合并行的一段）的右键菜单：仓库行是仓库菜单，文件 / 目录行是 rowMenu；
// 多选里的一行都对选中的全部。右键和 ⇧F10 / 菜单键（openTreeMenuByKey）共用。
func treeRowBuild(win *app.Window, wsp *app.Workspace, actApp treeRowBuildAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, tr app.TreeRow) func(menu) {
	if tr.Root {
		return func(m menu) {
			wsOf(win, wsp).treeTip.Dismiss()
			if rows := actTree.MenuRows(tr); len(rows) > 1 {
				chosenMenu(win, wsp, actTree, m, tr, rows)
			} else {
				repoMenu(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, m, tr.Repo, true)
			}
		}
	}
	return func(m menu) {
		rowMenu(win, wsp, actApp, actEd, actGit, actHist, actOps, actSearch, actTerm, actTree, m, tr, tr.Row)
	}
}

// rowMenuAppActs 是 rowMenu（连同它传下去的函数）用到的 App 方法。
type rowMenuAppActs interface {
	Fail(title string, err error)
	ShowToast(msg string)
}

// rowMenu 是文件树里文件 / 目录行的右键菜单：选了好几行、右键的是其中一行时对选中的全部（chosenMenu），
// 否则对 row（合并行里右键的那一段，或整行）。右键没选中的行不改选中（原来的多选留着，VS Code 也是），
// 菜单只对它，那一行画一圈描边（menuRing）表示菜单是对它开的。
func rowMenu(win *app.Window, wsp *app.Workspace, actApp rowMenuAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, m menu, tr app.TreeRow, row files.Row) {
	wsOf(win, wsp).treeTip.Dismiss()
	if rows := actTree.MenuRows(tr); len(rows) > 1 {
		chosenMenu(win, wsp, actTree, m, tr.At(row), rows)
	} else {
		fileMenu(win, wsp, actApp, actEd, actGit, actHist, actOps, actSearch, actTerm, actTree, m, tr.Repo, row)
	}
}

// chainName 是合并行的名字 "internal / ui"：每一段自己接右键（菜单对那一段的目录），分隔的 "/" 是淡色、两边各空 3
// （用 Gap，不用 " / "：文字末尾的空格量宽时不算，画出来是 "internal /ui"）。col 不空时只给最后一段
// （这一行代表的那个目录：Mark、Ignored 说的都是它）上这个颜色。menu 是一段的右键菜单。
func chainName(ws *wsView, c *wui.Context, tr app.TreeRow, muted wui.Color, col *wui.Color, pin bool, build func(menu, files.Row)) {
	wui.Row(c).AlignItems(wui.Center).Gap(3).MinWidth(0).Shrink(1).Children(func() {
		for i, p := range tr.Chain {
			if i > 0 {
				wui.Text(c, "/").FontSize(sideFont()).TextColor(muted).SingleLine().Shrink(0)
			}
			seg := tr.Row
			seg.Path, seg.Name, seg.Chain = p, files.BaseName(p), nil
			name := wui.Text(c.Key(i), seg.Name).FontSize(sideFont()).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			menuPress(ws, c, name, treeOwner{Key: tr.Key(), Seg: p, Pin: pin}, func(m menu) { build(m, seg) }, nil)
			if col != nil && i == len(tr.Chain)-1 {
				name.TextColor(*col)
			}
		}
	})
}

// dirsOf 是目录行 r 的每一段（合并行的 Chain，不合并就是它自己）：folderGlyph 按最深的、名字在表里的那段着色。
func dirsOf(r files.Row) []string {
	if len(r.Chain) > 0 {
		return r.Chain
	}
	return []string{r.Path}
}

// dirNameColor 是目录行名字的颜色，nil 为正文色：被忽略的淡色（muted，选中块上是淡白）；按状态着色开着时
// 里面有改动的黄（和圆点一样），实心选中块上（sel）照旧白。
func dirNameColor(set *workspace.Settings, t *wui.Theme, tr app.TreeRow, muted wui.Color, sel bool) *wui.Color {
	var col wui.Color
	switch {
	case tr.Ignored:
		col = muted
	case sel:
		return nil
	case tr.Mark && !set.TreeNoStatusColors:
		col = codeColor(t, 'M')
	default:
		return nil
	}
	return &col
}

// statusName 按 git 状态给文件名 name 上色（设置"按 Git 状态给文件名着色"）：删掉的灰色加删除线，别的和名字后面的字母同色；
// 实心选中块上（sel）字还是白的，只留删除线。
func statusName(t *wui.Theme, name wui.Element, code byte, sel bool) {
	col := codeColor(t, code)
	if code == 'D' {
		name.Strikethrough()
		col = t.TextMuted
	}
	if !sel {
		name.TextColor(col)
	}
}

// treeDropTargetActs 是 treeDropTarget 要文件树模块做的事（app.TreeMod 满足它）。
type treeDropTargetActs interface {
	DropFiles(paths []string, r *app.Repo, dir string)
	DropTree(d app.TreeDrag, r *app.Repo, dir string, alt bool)
	DwellTree(row app.TreeRow, now time.Time) time.Duration
}

// treeDropTarget 让 el（目录行或仓库行 tr，仓库行是仓库根目录）接住拖过来的：文件树里拖的移过来、
// 别的仓库来的或按着 ⌥ 的复制过来（DropTree），访达拖进来的复制 / 移过来（DropFiles）。拖在上面时整行淡淡的强调色，
// 停在收起的行上半秒展开它（DwellTree），松手会复制时拖着的行画复制光标（TreeDropCopy，见 treeRow）。
func treeDropTarget(ws *wsView, act treeDropTargetActs, c *wui.Context, el wui.Element, tr app.TreeRow) {
	r, dir := tr.Repo, tr.Path
	if tr.Root {
		dir = ""
	}
	over, ok := wui.DragOver[app.TreeDrag](el)
	if ok {
		alt := c.Modifiers()&wui.Alt != 0
		ok = over.Repo != nil && !app.DropInside(over, r, dir) && // 不是拖进它自己里面
			(!over.Linked() || app.DropCopies(over, r, alt)) // 链接目录里面的只能复制出来
		if ok && app.DropCopies(over, r, alt) {
			ws.treeDropCopy = true
		}
	}
	if ok || el.FileDragOver() {
		el.Background(c.Theme().Accent.Alpha(0.12))
		if wait := act.DwellTree(tr, c.Now()); wait > 0 {
			c.After(wait)
		}
	}
	if d, ok := wui.Drop[app.TreeDrag](el); ok {
		act.DropTree(d, r, dir, c.Modifiers()&wui.Alt != 0)
	}
	if paths := el.DroppedFiles(); len(paths) > 0 {
		act.DropFiles(paths, r, dir)
	}
}

// editRowTreeActs 是 editRow 要文件树模块做的事（app.TreeMod 满足它）。
type editRowTreeActs interface {
	CancelEdit()
	CommitEdit() bool
	EditChanged()
}

// editRowWinActs 是 editRow 要窗口模块做的事（app.WinMod 满足它）。
type editRowWinActs interface {
	RequestFocus(to app.FocusTarget)
}

// editRow 是文件树里的输入框那一行：新建文件 / 文件夹的名字，或重命名。回车提交，Esc 取消
// （焦点回到文件树），焦点离开也取消；名字不行就在下面用红字说为什么。这一行可能是选中行（重命名，sel 为画在实心选中块上），
// 输入框的字明确用正文色，不跟着选中行变白。图标跟着敲的名字换（彩色底块）；线形风格是 icon 色的线框。
func editRow(set *workspace.Settings, tree *app.TreeState, ws *wsView, actTree editRowTreeActs, actWin editRowWinActs, c *wui.Context, tr app.TreeRow, icon wui.Color, sel bool) wui.Element {
	e := tree.Edit
	if e == nil {
		return wui.Box(c)
	}
	t := c.Theme()
	return wui.Column(c).Padding(2, 8, 2, treeIndent(tr.Depth)).Gap(2).Children(func() {
		wui.Row(c).Gap(treeGap).AlignItems(wui.Center).Children(func() {
			wui.Box(c).Width(16).Shrink(0)
			switch {
			case e.IsDir:
				folderGlyph(set, c, []string{e.Name}, false, false, sel)
			case set.TreeIconsPlain:
				wui.Icon(c, iconFile).FontSize(iconTool).TextColor(icon)
			default:
				fileGlyphSize(set, c, e.Name, sel, false, iconTool)
			}
			in := wui.TextInput(c, e.Input()).Label(e.Label()).Placeholder(e.Placeholder()).FontSize(sideFont()).TextColor(t.Text).Grow(1).MinWidth(0).
				OnTextKey(func(k wui.TextKey) bool {
					if k.Key != wui.KeyEscape || k.Mods != 0 {
						return false
					}
					actTree.CancelEdit()
					actWin.RequestFocus(app.FocusFiles)
					return true
				})
			if e.Err != "" {
				in.BorderColor(t.Danger)
			}
			if life := ws.editLife.of(e); !life.started {
				life.started = true
				in.Focus()
				if e.Kind == app.EditRename {
					in.SetTextSelection(0, e.Stem())
				}
			}
			switch {
			case in.Submitted():
				actTree.CommitEdit()
			case in.Focused():
				ws.editLife.of(e).focused = true
			case ws.editLife.of(e).focused:
				actTree.CancelEdit() // 点到别处去了
				return
			}
			if in.Changed() {
				actTree.EditChanged()
			}
		})
		if e.Err != "" {
			wui.Text(c, e.Err).FontSize(sideSub).TextColor(t.Danger).Padding(0, 0, 0, 16+treeGap) // 和图标左边齐
		}
	})
}

// chevron 是目录 / 仓库行前面可以点的箭头，16 见方，图标 size（文件树 iconTool，别处 iconRow）；
// name 是目录或仓库的名字，读屏念"展开 name" / "收起 name"。
func chevron(c *wui.Context, size float32, open bool, name string, color wui.Color, toggle func()) {
	label := i18n.Tf("展开 %s", name)
	if open {
		label = i18n.Tf("收起 %s", name)
	}
	b := wui.Box(c).Size(16, 16).AlignItems(wui.Center).Justify(wui.Center).Shrink(0).Label(label) // 光标保持箭头（VS Code、访达都是）
	b.Children(func() {
		ic := wui.Icon(c, iconChevronRight).FontSize(size).TextColor(color)
		if open {
			ic.Rotate(90)
		}
	})
	if b.Clicked() {
		toggle()
	}
}

// repoRowAppActs 是 repoRow（连同它传下去的函数）用到的 App 方法。
type repoRowAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
}

// repoRow 是文件树里仓库的根节点：名字、分支、变更数（或 ✓ / ! / 转圈），右键是仓库菜单。
func repoRow(win *app.Window, wsp *app.Workspace, actApp repoRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, c *wui.Context, row wui.ListRow, tr app.TreeRow, filtering bool) {
	r := tr.Repo
	var el wui.Element
	// 外面这层接拖着的仓库行（调顺序）：一个元素只接一种拖的东西，里面那行接文件（TreeDrag）
	slot := wui.Column(c)
	slot.Children(func() {
		el = repoLine(wsp.Repos, wsOf(win, wsp), wsp.Current, actTree.ToggleRepo, c, tr, onAccent(win.Settings(), row.Selected()), filtering, false, treeRowBuild(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, tr))
	})
	if b := span(wsOf(win, wsp), row, el); b.H > 0 {
		wsOf(win, wsp).treeRootH = b.H
	}
	if el.Hovered() {
		actTree.HoverFileRow(row.Index)
		treeTip(wsOf(win, wsp), c, el, tr.Key(), "", actTree.RepoTip(r), treeIndent(0), actTree.TreeDragged())
	}
	if !filtering && wsp.Tree.Chosen.Has(tr.Key()) {
		el.Drag(app.RepoDrag{Repo: r}) // 和文件行一样：按下归这一行，点击转给 ApplyTreeClick
		if el.Clicked() || el.DoubleClicked() {
			actTree.TreeRowClicked(row.Index, el.ClickModifiers(), el.Clicked(), el.DoubleClicked(), c.Now())
			wsOf(win, wsp).treeTip.Dismiss()
		}
		if el.Dragging() {
			el.Opacity(0.5)
			actTree.NoteTreeDrag(true)
		}
	}
	if !filtering {
		treeDropTarget(wsOf(win, wsp), actTree, c, el, tr)
		repoDropTarget(actApp, actRepos, c, slot, r)
	}
}

// repoDropTargetAppActs 是 repoDropTarget 要应用做的事（*app.App 满足它）。
type repoDropTargetAppActs interface {
	AfterFrame(fn func())
	ShowToast(msg string)
}

// repoDropTargetReposActs 是 repoDropTarget 要仓库模块做的事（app.ReposMod 满足它）。
type repoDropTargetReposActs interface {
	CanMoveRepoNear(r *app.Repo, target *app.Repo, after bool) bool
	InWsFile(r *app.Repo) bool
	MoveRepo(r *app.Repo, to int)
	RepoNear(r *app.Repo, target *app.Repo, after bool) int
}

// repoDropTarget 让仓库行 el 接拖着的别的仓库行：停在上半 / 下半画一条插入线（插到它前面 / 后面），松手才挪（AfterFrame，列表画完再挪）。
// 挪不了的（同一个位置、跨了工作区文件和"添加仓库"两组）不画线，松手不动；跨组的给个提示。
func repoDropTarget(actApp repoDropTargetAppActs, actRepos repoDropTargetReposActs, c *wui.Context, el wui.Element, r *app.Repo) {
	after := func() bool {
		_, y, _ := el.PointerPosition()
		return y > el.Bounds().H/2
	}
	if d, ok := wui.DragOver[app.RepoDrag](el); ok && actRepos.CanMoveRepoNear(d.Repo, r, after()) {
		below, col := after(), c.Theme().Accent
		el.DrawOver(func(p *wui.Painter, b wui.Rect) {
			y := b.Y - 1
			if below {
				y = b.Y + b.H - 1
			}
			p.Fill(wui.Rect{X: b.X + 4, Y: y, W: b.W - 8, H: 2}, col, 1)
		})
	}
	if d, ok := wui.Drop[app.RepoDrag](el); ok && d.Repo != r {
		if below := after(); actRepos.CanMoveRepoNear(d.Repo, r, below) {
			to := actRepos.RepoNear(d.Repo, r, below)
			actApp.AfterFrame(func() { actRepos.MoveRepo(d.Repo, to) })
		} else if actRepos.InWsFile(d.Repo) != actRepos.InWsFile(r) {
			actApp.ShowToast(i18n.T("工作区文件里的仓库和后来添加的各排各的"))
		}
	}
}

// span 记下这一行上一帧画在哪（TreeSpans，吸顶栈看），返回它；上一帧没画的不记（H 为 0）。
func span(ws *wsView, row wui.ListRow, el wui.Element) wui.Rect {
	b := el.Bounds()
	if b.H > 0 {
		ws.treeSpans[row.Index] = b
	}
	return b
}

// stickyLayer 是吸顶栈的一层：第 i 行（仓库行或展开的目录行），画在列表顶往下 y 处，高 h。
type stickyLayer struct {
	i    int
	y, h float32
}

// maxSticky 是吸顶栈最多几层：仓库 + 两级目录，再深只留最近的两级。
const maxSticky = 3

// stickyStackAppActs 是 stickyStack（连同它传下去的函数）用到的 App 方法。
type stickyStackAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
}

// stickyStack 是列表顶上叠着的吸顶栈（box 是列表那一块）：最上面那行看得见的行的祖先（仓库行、展开的目录行，合并行算一层），
// 滚过去了的从上往下叠着，每层一行高；点一层滚到那一行，右键是它的菜单，箭头收起它。一个仓库 / 目录的最后一行上来时把它那层
// 顶出去。筛选时不钉；不在键盘的走法里（键盘走列表里真的行），光标刚走到的那行被哪层盖住时那层和下面的都不画（stickyYields）。
// 用的是上一帧的位置（Visible、TreeSpans），滚得快时晚一帧跟上。
func stickyStack(win *app.Window, wsp *app.Workspace, actApp stickyStackAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, c *wui.Context, rows []app.TreeRow, box wui.Rect) {
	first, last := wsOf(win, wsp).fileList.Visible()
	if actTree.Filtering() || first < 0 || last < first {
		return
	}
	if wsOf(win, wsp).treeRootH <= 0 {
		wsOf(win, wsp).treeRootH = treeRowH() // 一打开就滚在中间、仓库行还没画过：先按行高算，钉着的那层画出来就量到了
	}
	yields := stickyYields(wsp.TreeState(), wsOf(win, wsp), rows, box)
	layers := stickyLayers(wsOf(win, wsp), rows, box, first, min(last, len(rows)-1))
	if len(layers) == 0 {
		return
	}
	// 光标那行（↑ 走上去滚到顶的）在哪层底下：那层和下面的先不画，让光标那行看得见。整行都在列表上面的（列表多建的那两行）看不见，不用让
	if sel, ok := wsOf(win, wsp).treeSpans[wsp.Tree.Sel]; ok && yields && sel.Y+sel.H > box.Y+0.5 {
		for k, l := range layers {
			if wsp.Tree.Sel > l.i && sel.Y < box.Y+l.y+l.h-0.5 {
				layers = layers[:k]
				break
			}
		}
	}
	t := c.Theme()
	low := 0 // 底边最低的那层（一样低的取外面的，它画在上面）往下投阴影
	for k, l := range layers {
		if l.y+l.h > layers[low].y+layers[low].h {
			low = k
		}
	}
	for k := len(layers) - 1; k >= 0; k-- { // 深的先画：被顶出去的那层滑到上一层底下
		l := layers[k]
		tr := rows[l.i]
		bg := cardBg(t)
		if vscode() { // VS Code 的侧栏是平的 #F8F8F8，吸顶栈和它一色，只靠底下的阴影分开
			bg = vsSide(t)
		}
		pin := wui.Box(c.Key(tr.Key())).Absolute().Top(l.y).Left(0).Right(0).PaddingX(sidePadX()).Background(bg)
		if k == low {
			// 和编辑器的粘性滚动一样是柔和的阴影、不画硬边线：被顶住一半的那行读起来是从栈底下滚过去的。
			// 往上、往两边的那点被上面的层和列表的 Clip 盖住
			pin.Shadow(stickyShadow(t))
		}
		pin.Children(func() {
			var el wui.Element
			if tr.Root {
				el = repoLine(wsp.Repos, wsOf(win, wsp), wsp.Current, actTree.ToggleRepo, c, tr, false, false, true, func(m menu) {
					repoMenu(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, m, tr.Repo, true)
				}).
					Label(i18n.Tf("%s（仓库，钉在顶上）", tr.Repo.Name))
				if b := el.Bounds(); b.H > 0 {
					wsOf(win, wsp).treeRootH = b.H
				}
			} else {
				el = stickyDir(win, wsp, actApp, actEd, actGit, actHist, actOps, actSearch, actTerm, actTree, c, tr)
			}
			el.Cursor(wui.CursorPointer)
			if el.Clicked() {
				wsOf(win, wsp).fileList.ScrollTo(stickyTarget(wsOf(win, wsp), rows, l), wui.Start)
			}
		})
	}
}

// stickyYields 是吸顶栈这一帧还给不给光标那行让位。让位是为了光标刚走到的行（↑ 走到顶、跟随当前文件）：光标换了行就让，
// 那行落进列表之后列表再滚动（滚轮、触控板、拖滚动条、点吸顶层）就不让了，不然滚过选中的行时整个栈跟着没了。
// 落进列表之前的滚动是列表跟着光标滚的（比换行晚几帧），不算。
func stickyYields(tree *app.TreeState, ws *wsView, rows []app.TreeRow, box wui.Rect) bool {
	var sel app.FileKey
	if tree.Sel >= 0 && tree.Sel < len(rows) {
		sel = rows[tree.Sel].Key()
	}
	y, at := &ws.treeYield, sideScroll(ws, &ws.fileList).S.Y
	if sel != y.Sel {
		*y = treeYield{Sel: sel}
	}
	switch {
	case !y.Landed:
		r, ok := ws.treeSpans[tree.Sel]
		y.Landed, y.Y = ok && r.Y >= box.Y-0.5 && r.Y+r.H <= box.Y+box.H+0.5, at
	case abs32(at-y.Y) > 0.5:
		y.Scrolled = true
	}
	return !y.Scrolled
}

// stickyShadow 是吸顶栈底下的阴影（Shadow 的五个参数）：浅色同编辑器的粘性滚动（shadowLow）；
// 深色底本来就暗，黑 12% 看不出来，加深到 45%。
func stickyShadow(t *wui.Theme) (x, y, blur, spread float32, col wui.Color) {
	if t.Dark {
		return 0, 2, 6, 0, wui.RGBA(0, 0, 0, 0.45)
	}
	return shadowLow()
}

// stickyLayers 算吸顶栈。栈满（仓库 + 两级目录）时见 stickyFull；没满时和 VS Code 的一样：列表顶往下、栈底下那条线上的那行，
// 它的祖先里比栈的最后一层深一级的那个叠上去，再看新的栈底下那行，直到那行不在栈的最后一层里面；那一行本身是展开的目录、
// 顶已经滑到线上面了也叠上去（它停在那儿）。每层被它那棵子树后面的第一行往上顶；整层被顶进列表上面的留白、或滑到上一层底下了就到此为止。
func stickyLayers(ws *wsView, rows []app.TreeRow, box wui.Rect, first, last int) []stickyLayer {
	if full := stickyFull(ws, rows, box, first, last); full != nil {
		return full
	}
	const pad = 2 // 列表上下的 PaddingY
	rowH := ws.treeRowH
	if rowH <= 0 {
		rowH = treeRowH()
	}
	var layers []stickyLayer
	bottom := func() float32 {
		if len(layers) == 0 {
			return 0
		}
		l := layers[len(layers)-1]
		return l.y + l.h
	}
	// push 把第 i 行叠到栈底下，它的子树后面那行上来时顶着它；整层被顶进列表上面的留白、或滑到上一层底下了就不叠，报 false
	push := func(i int) bool {
		l, floor := stickyLayer{i: i, y: bottom(), h: rowH}, float32(pad)
		if rows[i].Root {
			l.h = ws.treeRootH
		}
		if len(layers) > 0 {
			floor = bottom()
		}
		if end := subtreeEnd(rows, i); end <= last {
			if b, ok := ws.treeSpans[end]; ok {
				l.y = min(l.y, b.Y-box.Y-l.h)
			}
		}
		if l.y+l.h <= floor+0.5 {
			return false
		}
		layers = append(layers, l)
		return true
	}
	for len(layers) < maxSticky { // 满了的 stickyFull 已经接走
		line := box.Y + bottom()
		j := firstBelow(ws, first, last, line)
		if j < 0 {
			break
		}
		chain := ancestors(rows, j)
		if tr := rows[j]; (tr.Root || tr.Dir) && tr.Open && ws.treeSpans[j].Y < line-0.5 {
			chain = append(chain, j)
		}
		at := 0
		if n := len(layers); n > 0 {
			if at = slices.Index(chain, layers[n-1].i) + 1; at == 0 {
				break // 那行不在栈的最后一层里面了（最后一层正被顶着往外走）
			}
		}
		if at >= len(chain) || !push(chain[at]) {
			break
		}
	}
	return layers
}

// firstBelow 是 first..last 里第一行下沿过了 line（窗口坐标）的。
func firstBelow(ws *wsView, first, last int, line float32) int {
	for i := first; i <= last; i++ {
		if b, ok := ws.treeSpans[i]; ok && b.Y+b.H > line+0.5 {
			return i
		}
	}
	return -1
}

// stickyFull 是栈满时的吸顶栈（不满、或仓库行还没滚上去报 nil）。栈满时底在 L（仓库那层 + 两行），看两条线：L 往上一行那条线上的行 p、
// L 那条线上的行 r。停稳的栈是 p 的上下文（它的祖先，p 是展开的目录就连它自己）截成仓库 + 最近的两级，再往外的目录接着往仓库那层后面排；
// r 从 L 往上滑一行的这段里，从 p 的上下文的样子按比例变成 r 的上下文的样子：两边都有的几层挪到新位置（往里走一级时整列往上，
// 退出来时整列往下、退回来的祖先从仓库那层后面滑出来）；退出去的几层收到"两边都有的最深那层"底下（还在最深那格的原地被盖住，
// 别的和 VS Code 一样被 r 顶上去）；r 是展开的目录时先不钉，真的那行看得见，滑到位了下一帧它就是 p、钉在那儿。
// 一行接一行都是这样接上的，所以哪一帧都不跳；过渡时被盖着的那层、从仓库那层后面露出来的一截加起来可能有四层，但整个栈不过三行高。
func stickyFull(ws *wsView, rows []app.TreeRow, box wui.Rect, first, last int) []stickyLayer {
	rowH, top := ws.treeRowH, ws.treeRootH
	if rowH <= 0 || top <= 0 {
		return nil
	}
	L := top + 2*rowH
	// ctx 是第 i 行的上下文：它的祖先；它自己是展开的、有子行的目录（仓库）而且顶过了 line 也算上
	ctx := func(i int, line float32) []int {
		c := ancestors(rows, i)
		if tr := rows[i]; (tr.Root || tr.Dir) && tr.Open && subtreeEnd(rows, i) > i+1 && ws.treeSpans[i].Y < box.Y+line+0.5 {
			c = append(c, i)
		}
		return c
	}
	p := firstBelow(ws, first, last, box.Y+L-rowH)
	if p < 0 {
		return nil
	}
	f := ctx(p, L-rowH)
	if len(f) < maxSticky || !rows[f[0]].Root {
		return nil
	}
	if b, ok := ws.treeSpans[f[0]]; ok && b.Y >= box.Y-0.5 {
		return nil // 仓库行还没滚上去：一层都不钉
	}
	// slots 是停稳的栈里每层的 y：仓库在 0，最近的两级目录在仓库底下两格，再往外的接着往上排（被仓库那层盖着）
	slots := func(c []int) map[int]float32 {
		ys := map[int]float32{c[0]: 0}
		n := len(c) - 1
		for k := 1; k <= n; k++ {
			ys[c[k]] = top + float32(k-max(1, n-1))*rowH
		}
		return ys
	}
	to, t := f, float32(0)
	if r := firstBelow(ws, first, last, box.Y+L); r >= 0 && r != p {
		to = ctx(r, L)
		t = min(max((box.Y+L-ws.treeSpans[r].Y)/(rowH-0.5), 0), 1)
	}
	common := 0
	for common < len(f) && common < len(to) && f[common] == to[common] {
		common++
	}
	if common < 2 { // 退到只剩仓库（或到了别的仓库）：接着的不满的栈里还留着最外那级目录，顶在仓库底下
		to, common = f[:2], 2
	}
	yf, yt := slots(f), slots(to)
	floor := max(yt[f[common-1]], top)
	out := []stickyLayer{{i: f[0], y: 0, h: top}}
	for k := 1; k < len(f); k++ {
		from, end := yf[f[k]], min(yf[f[k]], floor) // 退出去的收到两边都有的最深那层底下
		if k < common {
			end = yt[f[k]]
		}
		if y := from + (end-from)*t; y+rowH > top+0.5 { // 整个在仓库那层后面的不画
			out = append(out, stickyLayer{i: f[k], y: y, h: rowH})
		}
	}
	return out
}

// ancestors 是第 i 行的祖先（仓库行、目录行），从外到里；前面那行深一级的就是上一级（行是先序排的）。
// 中间碰上不是目录的（说明行之类，不该有）就当没有。
func ancestors(rows []app.TreeRow, i int) []int {
	var out []int
	for d := rows[i].Depth; !rows[i].Root && d > 0; {
		j := i - 1
		for j >= 0 && rows[j].Repo == rows[i].Repo && rows[j].Depth >= d {
			j--
		}
		if j < 0 || rows[j].Repo != rows[i].Repo || rows[j].Depth != d-1 || !rows[j].Root && !rows[j].Dir {
			return nil
		}
		out = append(out, j)
		i, d = j, d-1
	}
	slices.Reverse(out)
	return out
}

// subtreeEnd 是第 i 行（仓库或目录）那棵子树后面的第一行：深度不比它深的、或别的仓库的；一直到底是 len(rows)。
func subtreeEnd(rows []app.TreeRow, i int) int {
	j := i + 1
	for j < len(rows) && rows[j].Repo == rows[i].Repo && !rows[j].Root && rows[j].Depth > rows[i].Depth {
		j++
	}
	return j
}

// stickyTarget 是点吸顶栈的第 l 层时滚到顶上的那行：仓库行就是它自己（滚到顶上它就不钉了）；
// 目录行往前数上面几层那么高的行，让它落在上面几层底下、正好露出来（行高按上一帧的，落得低一点也不要紧）。
func stickyTarget(ws *wsView, rows []app.TreeRow, l stickyLayer) int {
	i, above := l.i, float32(0)
	for i > 0 && above < l.y-0.5 {
		i--
		if rows[i].Root {
			above += ws.treeRootH
		} else {
			above += max(ws.treeRowH, 1)
		}
	}
	return i
}

// stickyDirAppActs 是 stickyDir（连同它传下去的函数）用到的 App 方法。
type stickyDirAppActs interface {
	Fail(title string, err error)
	ShowToast(msg string)
}

// stickyDir 画吸顶栈里一个目录那层：和列表里的目录行一样的缩进、箭头（收起它）、图标、名字和圆点，不画参考线；右键是它的菜单。
func stickyDir(win *app.Window, wsp *app.Workspace, actApp stickyDirAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, c *wui.Context, tr app.TreeRow) wui.Element {
	t := c.Theme()
	muted := t.TextMuted
	el := wui.Row(c).MinHeight(treeRowH()).Padding(3, 8, 3, treeIndent(tr.Depth)).Gap(treeGap).AlignItems(wui.Center).
		Label(i18n.Tf("%s（钉在顶上）", tr.Label()))
	menuPress(wsOf(win, wsp), c, el, treeOwner{Key: tr.Key(), Pin: true}, func(m menu) {
		fileMenu(win, wsp, actApp, actEd, actGit, actHist, actOps, actSearch, actTerm, actTree, m, tr.Repo, tr.Row)
	}, nil)
	el.Children(func() {
		chevron(c, iconTool, true, tr.Label(), muted, func() { actTree.ToggleDir(tr.Repo, tr.Path) })
		folderGlyph(win.Settings(), c, dirsOf(tr.Row), true, tr.Ignored, false)
		col := dirNameColor(win.Settings(), t, tr, muted, false)
		if len(tr.Chain) > 0 {
			chainName(wsOf(win, wsp), c, tr, muted, col, true, func(m menu, seg files.Row) {
				fileMenu(win, wsp, actApp, actEd, actGit, actHist, actOps, actSearch, actTerm, actTree, m, tr.Repo, seg)
			})
		} else if name := wui.Text(c, tr.Name).FontSize(sideFont()).SingleLine().Ellipsis("…").MinWidth(0); col != nil {
			name.TextColor(*col)
		}
		if tr.Mark {
			wui.Box(c).Size(6, 6).Radius(3).Background(codeColor(t, 'M')).Shrink(0)
		}
	})
	return el
}

// repoLine 画仓库行的内容（列表里的和钉在顶上的共用）：箭头、名字、分支、变更数（或 ✓ / ! / 转圈）。sel 是画在实心选中块上。
func repoLine(repos []*app.Repo, ws *wsView, current func() *app.Repo, toggleRepo func(r *app.Repo), c *wui.Context, tr app.TreeRow, sel, filtering, pin bool, build func(menu)) wui.Element {
	t := c.Theme()
	r, open := tr.Repo, tr.Open
	isCur := r == current()
	muted, mark, ok := t.TextMuted, t.TextMuted, t.Success // mark：变更数的胶囊（灰）
	if sel {
		muted, mark, ok = t.AccentText.Alpha(0.75), t.AccentText, t.AccentText
	}
	owner := treeOwner{Key: tr.Key(), Pin: pin}
	menuOn := menuOwned(ws, owner)
	el := wui.Row(c).Padding(5, 8, 5, 6).Gap(6).AlignItems(wui.Center)
	menuPress(ws, c, el, owner, build, nil)
	menuRing(el, &menuOn)
	el.Children(func() {
		if filtering {
			wui.Box(c).Width(16).Shrink(0)
		} else {
			chevron(c, iconTool, open, r.Name, muted, func() { toggleRepo(r) })
		}
		if !r.Plain {
			repoDot(repos, c, r, sel)
		}
		name := wui.Text(c, r.Name).FontSize(sideFont()).FontWeight(600).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if !isCur && !sel {
			name.TextColor(t.Text.Alpha(0.85))
		}
		switch {
		case r.Err != nil:
			wui.Text(c, i18n.T("git status 失败")).FontSize(sideSub).TextColor(muted).SingleLine().MinWidth(0)
		case r.Plain:
			wui.Text(c, i18n.T("不是 Git 仓库")).FontSize(sideSub).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0)
		case r.Loaded:
			wui.Row(c).Gap(3).AlignItems(wui.Center).MinWidth(0).Shrink(2).Children(func() {
				wui.Icon(c, iconBranch).FontSize(iconInline).TextColor(muted)
				b := r.Status.Branch
				if s := app.UpDown(r.Status); s != "" {
					b += " " + s
				}
				wui.Text(c, b).FontSize(sideSub).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0)
			})
		}
		if r.Wt.Linked {
			linkedTag(c, r, sel)
		}
		wui.Spacer(c).Grow(1)
		switch {
		case r.Ops.Busy != "" || (r.Loading && !r.Loaded):
			wui.Spinner(c)
		case r.Err != nil:
			pill(c, "!", t.Danger, sel).Tooltip(r.Err.Error())
		case r.Status.Count > 0:
			pill(c, strconv.Itoa(r.Status.Count), mark, sel).Tooltip(i18n.T("与 git status --porcelain 的行数一致"))
		case r.Loaded && !r.Plain:
			wui.Icon(c, iconCheck).FontSize(iconRow).TextColor(ok.Alpha(0.7)).Tooltip(i18n.T("工作区干净"))
		}
	})
	return el
}

// menuRing 在文件树的一行 el 上画一圈 1 pt 强调色描边，*on 是这一帧它的右键菜单开着（Grove 画的菜单 gmenu.go 开着、
// 对着这一行，menuOnRow / menuOwned）：右键没选中的行时菜单对它，选中不挪，靠这圈描边看出菜单是对哪行开的；菜单关了就没有了。
func menuRing(el wui.Element, on *bool) {
	el.DrawOver(func(p *wui.Painter, r wui.Rect) {
		if !*on {
			return
		}
		t := p.Theme()
		p.Stroke(wui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, t.Accent, rowRadius, 1)
	})
}

// treePressActs 是 treePress 要文件树模块做的事（app.TreeMod 满足它）。
type treePressActs interface {
	DragTreePress(j int)
	Filtering() bool
	PressTreeRow(i int, alt bool, now time.Time)
	ReleaseTreePress()
}

// treePress 是没选中的文件 / 目录行（第 i 行）自己接的鼠标按下：没按 ⌘ ⇧ ⌃ 的单击，按下那一帧就选中它
// （PressTreeRow，这一帧就画成选中），按着拖到别的行是拖着选（DragTreePress），松开时才打开
// （ReleaseTreePress）。原来交给列表时，列表在按下时选中、Grove 在同一帧就打开了文件，按下和点击分不开。
// 按 ⌘ ⇧ 的、双击、右键、按在目录的箭头上的不接，照旧交给列表 / 箭头 / 菜单。
func treePress(tree *app.TreeState, ws *wsView, act treePressActs, i int, tr app.TreeRow, indent float32) func(ev wui.InputEvent) bool {
	return func(ev wui.InputEvent) bool {
		switch ev.Kind {
		case wui.InputPointerDown:
			if ev.Button != 0 || ev.Clicks > 1 || ev.Mods&(wui.Cmd|wui.Shift|wui.Ctrl) != 0 || tree.Chosen.Has(tr.Key()) {
				return false
			}
			if tr.Dir && !act.Filtering() && ev.X >= indent-2 && ev.X <= indent+18 {
				return false // 箭头：只展开收起，不挪选中
			}
			act.PressTreeRow(i, ev.Mods&wui.Alt != 0, ev.Time)
			ws.treeTip.Dismiss()
			return true
		case wui.InputPointerMove:
			if ev.Button == 0 {
				if b, ok := ws.treeSpans[i]; ok { // ev 是相对这一行的；元素本身在事件里不能用
					act.DragTreePress(treeRowAtY(ws, b.Y+ev.Y))
				}
			}
			return true
		case wui.InputPointerUp:
			act.ReleaseTreePress()
			return true
		}
		return false
	}
}

// treeRowAtY 是上一帧画在窗口纵坐标 y 处的那一行（TreeSpans 记的），没有时 -1。
func treeRowAtY(ws *wsView, y float32) int {
	for i, r := range ws.treeSpans {
		if y >= r.Y && y < r.Y+r.H {
			return i
		}
	}
	return -1
}
