package ui

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// gitViewAppActs 是 gitView（连同它传下去的函数）用到的 App 方法。
type gitViewAppActs interface {
	AfterFrame(fn func())
	Exec(id string)
	Fail(title string, err error)
	ListSel(l app.ListID, r *app.Repo) *int
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// gitView 是侧栏的 Git 模式：工作区里所有仓库同时列出，一个仓库一段。段头是仓库名、分支、
// 收起时的改动数，滚动时贴在顶上；段头下面是横幅、工作树组头（设置里开了"在 Git 栏显示工作树"才有，
// 默认收着），接着是这个仓库的提交框，再按冲突 / 已暂存 / 改动（含未跟踪）分组，最后是贮藏组头（设置里开了
// "在 Git 栏显示贮藏"才有，默认收着）；每组点标题收起。点一项在主区的预览 Diff 标签里看（当前仓库切到它），双击 / 回车固定。
func gitView(win *app.Window, wsp *app.Workspace, actApp gitViewAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, c *wui.Context) {
	t := c.Theme()
	if len(wsp.Repos) == 0 {
		noRepos(wsp.WsPath, wsp.Hidden, actRepos, actApp, actOps, c)
		return
	}
	wui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		wui.Row(c).Padding(0, 8, 2, 14).Gap(2).AlignItems(wui.Center).Shrink(0).Children(func() {
			wui.Text(c, i18n.T("变更")).FontSize(sideTitle()).FontWeight(600).TextColor(t.TextMuted)
			if n := wsp.TotalChanges(); n > 0 {
				wui.Text(c, strconv.Itoa(n)).FontSize(sideTitle()).TextColor(t.TextMuted.Alpha(0.7)).Margin(0, 0, 0, 4)
			}
			wui.Spacer(c).Grow(1)
			if actGit.AllGitOpen() {
				iconButton(c, iconCollapseAll, i18n.T("收起所有仓库"), func() { actGit.SetAllGitOpen(false) })
			} else {
				iconButton(c, iconExpandAll, i18n.T("展开所有仓库"), func() { actGit.SetAllGitOpen(true) })
			}
			pull := strings.Join(app.PullArgs(win.Shared.Settings.PullMode), " ")
			squareButton(c, iconFetch, i18n.T("全部抓取"), app.Tip(i18n.T("全部抓取：每个仓库 git fetch --prune，一个跑完再下一个"), "git.fetchAll"),
				toolSize, iconTool, false, func() { actApp.Exec("git.fetchAll") })
			squareButton(c, iconPull, i18n.T("全部拉取"), app.Tip(i18n.Tf("全部拉取：每个有上游的仓库 git %s，一个跑完再下一个", pull), "git.pullAll"),
				toolSize, iconTool, false, func() { actApp.Exec("git.pullAll") })
			if anyReading(c, wsp) {
				wui.Spinner(c)
			} else {
				iconButton(c, iconRefresh, app.Tip(i18n.T("重新读取所有仓库的 git 状态"), "git.refresh"), func() { actApp.Exec("git.refresh") })
			}
		})
		actGit.SyncWtAuto()
		needYouBar(actGit.NeedsYou, actGit.StepNeedsYou, c)
		rows := actGit.GitRows()
		wsOf(win, wsp).changeList.Key = func(i int) any { return rows[i].Key() }
		wsOf(win, wsp).changeList.Header = func(i int) bool { return rows[i].Kind == app.RowRepo }
		wsOf(win, wsp).changeList.Label = func(i int) string {
			cr := rows[i]
			switch cr.Kind {
			case app.RowRepo:
				return i18n.Tf("%s（仓库）", cr.Repo.Name)
			case app.RowChange:
				return cr.Change.Path
			case app.RowCommit:
				return i18n.Tf("%s 的提交框", cr.Repo.Name)
			case app.RowStash:
				return cr.Stash.Ref + " " + cr.Stash.Message
			case app.RowStashFile:
				return cr.Change.Path
			case app.RowWorktree:
				return i18n.Tf("工作树 %s", wtTitle(cr.Wt))
			case app.RowWtSummary:
				return i18n.Tf("%s 的摘要", wtTitle(cr.Wt))
			case app.RowWtFile:
				return cr.Change.Path
			case app.RowWtTerm:
				return i18n.Tf("%s 的终端", wtTitle(cr.Wt))
			}
			return cr.Title
		}
		wsOf(win, wsp).changeList.Selected = actApp.ListSel(app.ListChanges, nil)
		wsOf(win, wsp).changeList.Selection = actGit.ChangeSelection() // ⌘点、⇧点、⌘A、拖着选多行
		wsOf(win, wsp).changeList.DragSelect = true
		// 右键不改选中：列表替我们选中时和点击分不开，会把那一项预览出来。没选中的那行的菜单只对它（MenuChanges）
		wsOf(win, wsp).changeList.MenuKeepsSelection = true
		actGit.HoverGitRow(-1)
		// 行内按钮的动作等列表建完再做（开文件会换当前标签、挪选中）
		var later func()
		g := gitFrame{do: func(fn func()) { later = fn }}
		listReq(actWin.TakeListReq, c, app.ListChanges, &wsOf(win, wsp).changeList, false)
		list := sideList(win.Settings(), wsOf(win, wsp), c, &wsOf(win, wsp).changeList, len(rows), func(row wui.ListRow) {
			gitRow(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWin, actWt, row, rows[row.Index], &g)
		})
		if later != nil {
			later()
		}
		ws := wsOf(win, wsp)
		if list.Changed() {
			actGit.OnChangeSelected(false)
			ws.gitChose = g.pressed
			c.Invalidate() // 点在分组标题上时选中又退回去了，再画一帧
		} else {
			if g.again != nil && !ws.gitChose {
				g.again()
			}
			if !g.pressed { // 松开了（点完了，或拖到别处才松）
				ws.gitChose = false
			}
		}
		// 回车。列表的 Submitted 双击也报：双击由各行自己管（工作树的行是"在工作区中打开"），不能再当一次回车把它展开 / 收起
		if list.Submitted() && !g.dbl {
			actGit.EnterGitRow()
		}
		// Esc 只在列表自己有焦点、选了好几行时收回多选：焦点在行里的提交框上时 Esc 归提交框（收起空的提交框）
		if wsp.Git.Chosen.Len() > 1 && wsOf(win, wsp).changeList.Focused(c) {
			wsOf(win, wsp).changeList.OnShortcut(c, 0, wui.KeyEscape, actGit.ClearGitChosen)
		}
		if wsOf(win, wsp).changeList.Focused(c) { // ← → 收起 / 展开未跟踪目录；焦点在提交框上时归提交框
			wsOf(win, wsp).changeList.OnShortcut(c, 0, wui.KeyLeft, func() { actGit.FoldGitDir(false) })
			wsOf(win, wsp).changeList.OnShortcut(c, 0, wui.KeyRight, func() { actGit.FoldGitDir(true) })
			// 空格暂存 / 取消暂存、⌘⌫ 丢弃：作用于选中的变更（多选是全部），和行内按钮一样
			onKey(c, &wsOf(win, wsp).changeList.Handle, "changes.toggleStage", func() { actApp.Exec("changes.toggleStage") })
			onKey(c, &wsOf(win, wsp).changeList.Handle, "changes.discard", func() { actApp.Exec("changes.discard") })
		}
	})
}

// gitFrame 是画一帧 Git 栏时各行共用的：do 把行内按钮的动作留到列表建完再做。
type gitFrame struct {
	do func(func())
	// again 是这一帧点了已经选着的那行时要做的（工作树：展开 / 收起）：列表建完、选中没变（不是点了别的行）才做。
	// 列表按下去就换选中（DragSelect），行的 RowClicked 要到松开那一帧才报：那一帧选中已经不变了，
	// 所以"这一下是不是按在没选着的行上"记在 wsView.gitChose 里，是的话松开时不做 again（不然单击一个工作树是展开了又收起）。
	again func()
	// pressed 是这一帧有哪一行正按着；dbl 是这一帧双击了自己管双击的行（工作树）。
	pressed, dbl bool
}

// showActions 是这一行出不出行内按钮：指针在上面，或列表有键盘、它是选中的（键盘用户也看得到能做什么）。
// 列表的焦点要在建行时读（列表建完之前读不到这一帧的）。
func showActions(ws *wsView, row wui.ListRow, hover bool) bool {
	return hover || row.Selected() && ws.changeList.Focused(row.Context)
}

// gitRowAppActs 是 gitRow（连同它传下去的函数）用到的 App 方法。
type gitRowAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// gitRow 画 Git 栏的一行。
func gitRow(win *app.Window, wsp *app.Workspace, actApp gitRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, row wui.ListRow, cr app.ChangeRow, g *gitFrame) {
	if row.Pressed() {
		g.pressed = true
	}
	switch cr.Kind {
	case app.RowRepo:
		repoHeader(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, row.Context, cr.Repo)
	case app.RowGroup:
		groupRow(wsOf(win, wsp), actOps, actGit, row, cr)
	case app.RowChange:
		if cr.Change.Dir {
			dirRow(win, wsp, actApp, actEd, actGit, actHist, actOps, row, cr, g)
		} else {
			changeRow(win, wsp, actApp, actEd, actGit, actHist, actOps, row, cr, g)
		}
	case app.RowNote:
		noteRow(win.Settings(), actGit.HoverGitRow, row, cr)
	case app.RowCommit:
		commitRow(win, wsp, actApp, actGit, actOps, actWin, row, cr.Repo)
	case app.RowStashes:
		stashGroupRow(wsOf(win, wsp), actOps, actGit, row, cr)
	case app.RowStash:
		stashRow(win.Settings(), win.Proc, wsOf(win, wsp), actGit, row, cr.Repo, cr.Stash)
	case app.RowStashFile:
		stashFileRow(win, wsp, actApp, actEd, actGit, actHist, actOps, row, cr)
	case app.RowWorktrees:
		worktreesHeader(wsOf(win, wsp), actGit, actWt, row, cr)
	case app.RowWorktree:
		worktreeRow(win, wsp, actGit, actHist, actTerm, actWt, row, cr.Repo, cr.Wt, g)
	case app.RowWtSummary:
		wtSummaryRow(wsp.GitView(), actGit, row, cr, g)
	case app.RowWtFile:
		wtFileRow(win.Settings(), actGit.HoverGitRow, actGit.OnChangeSelected, row, cr)
	case app.RowWtTerm:
		wtTermRow(actTerm, actGit, row, cr, g)
	case app.RowOngoing:
		ongoingRow(actOps, actGit, row, cr)
	}
}

// kindColor 是一组变更的颜色：段头的计数、分组标题前的点用同一个。
func kindColor(t *wui.Theme, k git.Kind) wui.Color {
	switch k {
	case git.Conflict:
		return t.Danger
	case git.Staged:
		return t.Success
	case git.Unstaged:
		return t.Warning
	}
	return t.TextMuted
}

// repoHeaderAppActs 是 repoHeader（连同它传下去的函数）用到的 App 方法。
type repoHeaderAppActs interface {
	AfterFrame(fn func())
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// repoHeader 是一个仓库段的段头：箭头、仓库名、分支和领先 / 落后、（收起时）贮藏条数，右边是收起时的改动数
// （展开时下面的分组标题上就有，不写两遍；干净的是一个勾）、拉取和推送，在读状态或跑 git 操作时转圈。
// 暂存的按钮在分组标题上。点它展开 / 收起并切成当前仓库，右键是仓库菜单。它会贴在列表顶上，要有底色。
func repoHeader(win *app.Window, wsp *app.Workspace, actApp repoHeaderAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, c *wui.Context, r *app.Repo) {
	t := c.Theme()
	current := r == wsp.Current()
	open := actGit.GitOpen(r)
	// 段头贴在顶上，要不透明的底挡住滚上来的行：不通透时和窗口同色（柔和底再画上同一片色斑），开着材质时是一条浅色带
	bg := t.Surface
	if !c.Vibrancy() {
		bg = windowBg(t)
	}
	el := wui.Row(c).Height(34).Padding(0, 4, 0, 2).Gap(6).AlignItems(wui.Center).Background(bg).Cursor(wui.CursorPointer).
		BorderWidth(1, 0, 0, 0).BorderColor(t.Border.Alpha(0.6))
	ctxMenu(wsOf(win, wsp), c, el, menuOwner{"repoHeader", r.Root}, func(m menu) {
		repoMenu(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, m, r, false)
	})
	underBackdrop(win.Settings(), c, el)
	if el.Clicked() {
		actGit.ToggleGitRepo(r)
		actApp.UseRepo(r)
	}
	el.Children(func() {
		if r.Plain { // 普通文件夹只有段头，灰的、不能展开
			wui.Box(c).Width(16).Shrink(0)
		} else {
			chevron(c, iconRow, open, r.Name, t.TextMuted, func() { actGit.ToggleGitRepo(r) })
		}
		if !r.Plain {
			repoDot(wsp.Repos, c, r, false)
		}
		name := wui.Text(c, r.Name).FontSize(repoFont()).FontWeight(600).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		switch {
		case r.Plain:
			name.TextColor(t.TextMuted)
		case !current:
			name.TextColor(t.Text.Alpha(0.85))
		}
		if r.Loaded && r.Err == nil && !r.Plain {
			// 分支名点开这个仓库的分支菜单（别的仓库就地切，不用先切当前仓库）；点它不折叠段落。
			// 段头挤的时候分支先缩到只剩图标（只剩图标也能点），再轮到仓库名
			tip := i18n.Tf("切换 %s 的分支", r.Name)
			br := wui.ButtonBase(c).Gap(3).AlignItems(wui.Center).MinWidth(iconInline).Shrink(1000).Padding(1, 3).Margin(0, -3).
				Radius(4).Cursor(wui.CursorPointer).Label(tip).Tooltip(tip)
			if br.Hovered() {
				br.Background(toolFill(t, 0.08))
			}
			if br.Clicked() {
				openMenuBelow(wsOf(win, wsp), c, br.Bounds(), menuOwner{"branch", r.Root}, func(m menu) { branchMenu(actApp, actHist, actOps, m, r) })
			}
			br.Children(func() {
				wui.Icon(c, iconBranch).FontSize(iconInline).TextColor(t.TextMuted).Shrink(0)
				wui.Text(c, r.Status.Branch).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
			})
		}
		if r.Wt.Linked {
			linkedTag(c, r, false)
		}
		if op := r.Extra.Ongoing; op != git.NoOp {
			pill(c, op.Badge(), t.Warning, false).
				Tooltip(i18n.Tf("正在%s：看下面的横幅", op.String()))
		}
		if n := len(r.Extra.Stashes); n > 0 && !open && win.Settings().ShowStashes {
			tip := i18n.Tf("%s 条贮藏", strconv.Itoa(n))
			wui.Row(c).Gap(2).AlignItems(wui.Center).Shrink(0).Tooltip(tip).Label(tip).Children(func() {
				wui.Icon(c, iconArchive).FontSize(iconInline).TextColor(t.TextMuted)
				wui.Text(c, strconv.Itoa(n)).FontSize(sideSub).TextColor(t.TextMuted).SingleLine()
			})
		}
		if n := len(r.Wt.List); n > 0 && !open && win.Settings().ShowWorktrees {
			tip := i18n.Tf("%s 个工作树", strconv.Itoa(n))
			wui.Row(c).Gap(2).AlignItems(wui.Center).Shrink(0).Tooltip(tip).Label(tip).Children(func() {
				wui.Icon(c, iconWorktree).FontSize(iconInline).TextColor(t.TextMuted)
				wui.Text(c, strconv.Itoa(n)).FontSize(sideSub).TextColor(t.TextMuted).SingleLine()
			})
		}
		wui.Spacer(c).Grow(1)
		st := r.Status
		switch {
		case r.Running() != nil || len(r.Ops.Queue) > 0:
			queueButton(wsOf(win, wsp), wsp.NetView(), actOps, c, r)
		case showReading(c, r):
			wui.Spinner(c)
		case r.Err != nil:
			pill(c, "!", t.Danger, false).Tooltip(r.Err.Error())
		case !r.Loaded:
		case r.Plain:
			wui.Text(c, i18n.T("不是 Git 仓库")).FontSize(sideSub).TextColor(t.TextMuted).SingleLine()
		case st.Count == 0: // 干净：一个绿色圈中勾，不写字
			wui.Icon(c, iconCheck).FontSize(iconTool).TextColor(t.Success).Shrink(0).
				Label(i18n.T("工作区干净")).Tooltip(i18n.T("工作区干净"))
		case !open:
			counts(c, st)
		}
		if r.Loaded && r.Err == nil && !r.Plain {
			s := syncOf(win.Settings(), r)
			if s.behind > 0 || s.ahead > 0 {
				ud := ""
				if s.behind > 0 {
					ud = "↓" + strconv.Itoa(s.behind)
				}
				if s.ahead > 0 {
					ud = strings.TrimSpace(ud + " ↑" + strconv.Itoa(s.ahead))
				}
				wui.Text(c, ud).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Shrink(0).FontFeatures("tnum").
					Tooltip(i18n.T("和上游比：↓ 落后、↑ 领先"))
			}
		}
		if r.Loaded && r.Err == nil && !r.Plain {
			s := syncOf(win.Settings(), r)
			syncButton(c, "pull", iconPull, i18n.Tf("拉取 %s", r.Name), s.pullTip, "↓", 0, s.pullOff, s.pulling, func() {
				actApp.UseRepo(r)
				actOps.Pull(r)
			})
			push := syncButton(c, "push", iconPush, i18n.Tf("推送 %s", r.Name), s.pushTip, "↑", 0, s.pushOff, s.pushing, func() {
				actApp.UseRepo(r)
				actOps.Push(r)
			})
			ctxMenu(wsOf(win, wsp), c, push, menuOwner{"push", r.Root}, func(m menu) { pushMenu(actOps.PushForce, actOps.Sync, m, r) })
		}
	})
}

// readWait：仓库重读状态要读这么久还没读完，界面才把段头的改动数 / 勾、刷新按钮、状态栏的"刷新"换成"在读"。
// git 操作跑完、监听报 .git 变了都会重读，一般几十毫秒就读完；马上换的话段头右边在数字和转圈之间来回跳，
// 宽度一变后面的拉取 / 推送按钮也跟着左右挪，看着就是在闪。
const readWait = 400 * time.Millisecond

// showReading 是 r 现在要不要显示"在读"：还没读过的、手动刷新的马上显示，别的读满 readWait 才显示；
// 没到点时要一帧，到点再看一次。
func showReading(c *wui.Context, r *app.Repo) bool {
	if !r.Loading {
		return false
	}
	if !r.Loaded || r.LastWhy() == app.WhyManual || time.Since(r.LoadStart()) >= readWait {
		return true
	}
	c.AnimationFrame()
	return false
}

// anyReading 是有没有仓库要显示"在读"（showReading）。
func anyReading(c *wui.Context, wsp *app.Workspace) bool {
	shown := false
	for _, r := range wsp.Repos {
		if showReading(c, r) { // 每个都看一遍：没到点的都要帧
			shown = true
		}
	}
	return shown
}

// syncButton 是段头右边的拉取 / 推送按钮（rowToolSize 高）：图标，n 不为 0 时后面跟着"↓n" / "↑n"；
// busy（这个仓库的这条在跑或在排队）时图标换成转圈、点不了。label 带仓库名（每个仓库一组，读屏和测试按它找），
// tip 和标题栏的同一个按钮一样（syncOf）。带 key：刷新时前面的改动数、勾会出来 / 没了，不带 key 的话
// 按下和松开之间换了位置就不是同一个元素，点不着。
func syncButton(c *wui.Context, key string, ic *wui.SVG, label, tip, arrow string, n int, off, busy bool, fn func()) wui.Element {
	b := wui.Row(c.Key(key)).Height(midToolSize).MinWidth(midToolSize).Gap(2).Label(label)
	tooltip(c, b, tip)
	fg := toolStyle(c, b, false, off)
	if n > 0 {
		b.Padding(0, 4)
	}
	b.Children(func() {
		if busy {
			wui.Spinner(c).Size(iconInline, iconInline)
		} else {
			wui.Icon(c, ic).FontSize(iconRow).TextColor(fg)
		}
		if n > 0 {
			wui.Text(c, arrow+strconv.Itoa(n)).FontSize(sideSub).FontWeight(600).TextColor(fg).SingleLine().Margin(0, 0, textNudge, 0)
		}
	})
	if b.Clicked() && !off { // 灰着也要接住这一下，不然落到段头上，把这一段收起来了
		fn()
	}
	return b
}

// counts 是段头右边的改动数徽标：一个数（所有改动），橙色；有冲突时是红的。各组几条写在悬停提示里。
func counts(c *wui.Context, st git.Status) {
	t := c.Theme()
	sum := changeSummary(st)
	color := kindColor(t, git.Unstaged)
	if st.Conflicts > 0 {
		color = kindColor(t, git.Conflict)
	}
	pill(c, strconv.Itoa(st.Count), color, false).Tooltip(sum).Label(sum)
}

// groupRowOpsActs 是 groupRow 要Git 操作模块做的事（app.OpsMod 满足它）。
type groupRowOpsActs interface {
	AbortOngoing(r *app.Repo)
	DiscardAll(r *app.Repo)
	StageUnstaged(r *app.Repo)
	UnstageAll(r *app.Repo)
}

// groupRowGitActs 是 groupRow 要Git 面板模块做的事（app.GitMod 满足它）。
type groupRowGitActs interface {
	HoverGitRow(i int)
	ToggleGitGroup(r *app.Repo, key string)
}

// groupRow 是段里的分组标题：箭头、组名、条数（冲突组前面有个红点），点标题收起 / 展开这一组。
// 暂存、取消暂存、丢弃是这一组的动作：指针在这一行上才出来，右键也有；中止合并一直在。
func groupRow(ws *wsView, actOps groupRowOpsActs, actGit groupRowGitActs, row wui.ListRow, cr app.ChangeRow) {
	c := row.Context
	t := c.Theme()
	r := cr.Repo
	kind := cr.Change.Kind
	groupHeader(ws, actOps, actGit, row, cr, func() {
		if kind != git.Staged && kind != git.Unstaged {
			wui.Box(c).Size(6, 6).Radius(3).Background(kindColor(t, kind)).Shrink(0)
		}
	}, func(hover bool) {
		if kind == git.Conflict {
			if op := r.Extra.Ongoing; op != git.NoOp {
				rowButton(c, iconCircleX, op.AbortLabel(), i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")),
					func() { actOps.AbortOngoing(r) })
			}
			return
		}
		if !showActions(ws, row, hover) {
			return
		}
		switch kind {
		case git.Staged:
			rowButton(c, iconMinus, i18n.T("全部取消暂存"), i18n.T("全部取消暂存（git reset）"), func() { actOps.UnstageAll(r) })
		case git.Unstaged: // 这一组含未跟踪的文件
			if r.Status.Unstaged > 0 { // 全是未跟踪的时没有可丢弃的（git restore . 不动未跟踪的）
				rowButton(c, iconUndo, i18n.T("丢弃所有未暂存的改动…"), i18n.T("丢弃所有未暂存的改动…（git restore .，未跟踪的文件不动，会先问）"), func() { actOps.DiscardAll(r) })
			}
			rowButton(c, iconPlus, i18n.T("暂存所有未暂存的改动"), i18n.T("暂存所有未暂存的改动，含未跟踪的文件（git add -A；有冲突时只暂存这些文件，冲突的不动）"), func() { actOps.StageUnstaged(r) })
		}
	})
}

// groupMenu 是分组标题的右键菜单：和悬停出来的按钮一样的动作。
func groupMenu(discardAll func(r *app.Repo), stageUnstaged func(r *app.Repo), unstageAll func(r *app.Repo), m menu, cr app.ChangeRow) {
	r := cr.Repo
	switch cr.Change.Kind {
	case git.Staged:
		if whyItem(m, i18n.T("全部取消暂存"), app.UnstageAllWhy(r)).Chosen() {
			unstageAll(r)
		}
	case git.Unstaged:
		if m.Item(i18n.T("暂存所有未暂存的改动")).Chosen() {
			stageUnstaged(r)
		}
		if whyItem(m, i18n.T("丢弃所有未暂存的改动…"), app.DiscardAllWhy(r)).Danger().Chosen() {
			discardAll(r)
		}
	}
}

// stashGroupRowOpsActs 是 stashGroupRow 要Git 操作模块做的事（app.OpsMod 满足它）。
type stashGroupRowOpsActs interface {
	DiscardAll(r *app.Repo)
	StageUnstaged(r *app.Repo)
	UnstageAll(r *app.Repo)
}

// stashGroupRowGitActs 是 stashGroupRow 要Git 面板模块做的事（app.GitMod 满足它）。
type stashGroupRowGitActs interface {
	HoverGitRow(i int)
	ToggleGitGroup(r *app.Repo, key string)
}

// stashGroupRow 是仓库段里贮藏的分组标题（默认收着），也能收起：箭头、"贮藏"、条数，和已暂存 / 改动两组一样。
func stashGroupRow(ws *wsView, actOps stashGroupRowOpsActs, actGit stashGroupRowGitActs, row wui.ListRow, cr app.ChangeRow) {
	groupHeader(ws, actOps, actGit, row, cr, func() {}, nil)
}

// groupHeaderOpsActs 是 groupHeader 要Git 操作模块做的事（app.OpsMod 满足它）。
type groupHeaderOpsActs interface {
	DiscardAll(r *app.Repo)
	StageUnstaged(r *app.Repo)
	UnstageAll(r *app.Repo)
}

// groupHeaderGitActs 是 groupHeader 要Git 面板模块做的事（app.GitMod 满足它）。
type groupHeaderGitActs interface {
	HoverGitRow(i int)
	ToggleGitGroup(r *app.Repo, key string)
}

// groupHeader 是分组标题的一行：箭头、mark（颜色点，没有就是空的）、组名、条数，actions 画在右边。点整行收起 / 展开，
// 改动、已暂存两组右键是 groupMenu。
func groupHeader(ws *wsView, actOps groupHeaderOpsActs, actGit groupHeaderGitActs, row wui.ListRow, cr app.ChangeRow, mark func(), actions func(hover bool)) {
	r := cr.Repo
	var build func(menu)
	if cr.Kind == app.RowGroup && (cr.Change.Kind == git.Staged || cr.Change.Kind == git.Unstaged) {
		build = func(m menu) { groupMenu(actOps.DiscardAll, actOps.StageUnstaged, actOps.UnstageAll, m, cr) }
	}
	foldHeader(ws, actGit.HoverGitRow, row, 26, cr.Title, false, strconv.Itoa(cr.Count), app.PanelOf(r).GroupOpen(cr.Group), func() { actGit.ToggleGitGroup(r, cr.Group) }, mark, actions, cr.Key(), build)
}

// foldHeader 是能收起的标题行（分组标题、工作树块头）：h 高，箭头、mark、标题、count（条数，可以带说明），
// actions 画在右边（hover 是指针在这一行上）。点整行收起 / 展开，build 不空时右键开这个菜单（owner 是它的身份）。
// iconOnly 时不写标题（mark 是图标），标题只给读屏和悬停提示。
func foldHeader(ws *wsView, hoverGitRow func(i int), row wui.ListRow, h float32, title string, iconOnly bool, count string, open bool, toggle, mark func(), actions func(hover bool), owner any, build func(menu)) {
	c := row.Context
	t := c.Theme()
	el := wui.Row(c).Height(h).Padding(0, 4, 0, 14).Gap(5).AlignItems(wui.Center).Cursor(wui.CursorPointer)
	if build != nil {
		ctxMenuRow(ws, c, row, el, owner, build)
	}
	hover := el.Hovered()
	if hover {
		hoverGitRow(row.Index)
	}
	if el.Clicked() {
		toggle()
	}
	if iconOnly {
		el.Tooltip(title)
	}
	el.Children(func() {
		chevron(c, iconRow, open, title, t.TextMuted.Alpha(0.8), toggle)
		mark()
		if !iconOnly {
			wui.Text(c, title).FontSize(sideSub).FontWeight(600).TextColor(t.TextMuted).SingleLine().Shrink(0)
		}
		wui.Text(c, count).FontSize(sideSub).TextColor(t.TextMuted.Alpha(0.7)).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		wui.Spacer(c).Grow(1)
		if actions != nil {
			actions(hover)
		}
	})
}

// stashRowActs 是 stashRow 要Git 面板模块做的事（app.GitMod 满足它）。
type stashRowActs interface {
	HoverGitRow(i int)
	StashApply(r *app.Repo, s git.Stash)
	StashDrop(r *app.Repo, s git.Stash)
	StashPopRef(r *app.Repo, s git.Stash)
	ToggleStash(r *app.Repo, s git.Stash)
}

// stashRow 是一条贮藏：左边的箭头、名字、说明、多久以前；指针在上面时右边是应用 / 弹出 / 丢弃，右键也有。
// 点这一行（或箭头）展开 / 收起它改了的文件；选中由列表管，键盘走上来只是停在上面。
func stashRow(set *workspace.Settings, proc *app.Process, ws *wsView, act stashRowActs, row wui.ListRow, r *app.Repo, s git.Stash) {
	c := row.Context
	t := c.Theme()
	muted := t.TextMuted
	if onAccent(set, row.Selected()) {
		muted = t.AccentText.Alpha(0.75)
	}
	open := app.PanelOf(r).StashOpen[s.Hash]
	toggle := func() { act.ToggleStash(r, s) }
	el := wui.Row(c).Height(26).Padding(0, 4, 0, 16).Gap(6).AlignItems(wui.Center).
		Tooltip(s.Ref + "  " + s.Message + "\n" + s.Date.Local().Format("2006-01-02 15:04"))
	ctxMenuRow(ws, c, row, el, menuOwner{"stash", r.Root + "\x00" + s.Hash}, func(m menu) { stashMenu(proc, act, m, r, s) })
	hover := el.Hovered()
	if hover {
		act.HoverGitRow(row.Index)
	}
	if el.Clicked() {
		toggle()
	}
	el.Children(func() {
		chevron(c, iconRow, open, s.Ref, muted, toggle)
		wui.Text(c, strings.TrimPrefix(s.Ref, "stash")).Font(mono()).FontSize(sideSub).TextColor(muted).SingleLine().Shrink(0)
		wui.Text(c, stashTitle(s.Message)).FontSize(sideFont()).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if !hover {
			wui.Text(c, git.Ago(s.Date)).FontSize(sideSub).TextColor(muted).SingleLine().Shrink(0)
			return
		}
		rowButton(c, iconStashApply, i18n.T("应用改动"), i18n.Tf("应用改动（git stash apply %s，贮藏留着）", s.Ref), func() { act.StashApply(r, s) })
		rowButton(c, iconStashPop, i18n.T("弹出"), i18n.Tf("弹出（git stash pop %s，放回后删掉这条贮藏）", s.Ref), func() { act.StashPopRef(r, s) })
		rowButton(c, iconTrash, i18n.T("丢弃这条贮藏…"), i18n.T("丢弃这条贮藏…"), func() { act.StashDrop(r, s) })
	})
}

// stashFileRowAppActs 是 stashFileRow（连同它传下去的函数）用到的 App 方法。
type stashFileRowAppActs interface {
	Fail(title string, err error)
}

// stashFileRow 是展开的贮藏下面的一个文件：比贮藏行多缩进一级，右边是行数；单击在预览 Diff 里看（和贮藏时的 HEAD 比），
// 双击 / 回车固定。右键先是“只应用这个文件”（选了这条贮藏里的好几个文件时是“应用选中的 N 个文件”），下面和历史里提交的文件一样。
func stashFileRow(win *app.Window, wsp *app.Workspace, actApp stashFileRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, row wui.ListRow, cr app.ChangeRow) {
	r, ch := cr.Repo, cr.Change
	c := row.Context
	t := c.Theme()
	sel := onAccent(win.Settings(), row.Selected())
	muted := t.TextMuted
	if sel {
		muted = t.AccentText.Alpha(0.75)
	}
	el := wui.Row(c).Padding(3, 8, 3, 44).Gap(8).AlignItems(wui.Center)
	ctxMenuRow(wsOf(win, wsp), c, row, el, cr.Key(), func(m menu) {
		files := actGit.StashFileRows(cr)
		label := i18n.T("只应用这个文件")
		if len(files) > 1 {
			label = i18n.Tn("应用选中的 %d 个文件", len(files))
		}
		if m.Item(label).Disabled(!slices.ContainsFunc(files, func(f git.Change) bool { return f.Code != 'D' })).Chosen() {
			actGit.ApplyStashFiles(r, files)
		}
		m.Separator()
		changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, r, ch)
	})
	if el.Hovered() {
		actGit.HoverGitRow(row.Index)
	}
	if el.RowDoubleClicked() {
		actGit.OnChangeSelected(true)
	}
	el.Children(func() {
		commitFileLabel(win.Settings(), c, ch, sel, muted)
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

// changeRowAppActs 是 changeRow（连同它传下去的函数）用到的 App 方法。
type changeRowAppActs interface {
	Fail(title string, err error)
}

// changeRow 画一项变更：状态字母、文件名、目录；右键是暂存 / 取消暂存 / 丢弃之类。展开的未跟踪目录里的文件多缩进一级，
// 目录写相对那个目录的（harness/sub/b.md 写成 b.md 和灰的 sub）。指针在上面（或列表有键盘时选中它）右边出行内按钮
// （changeActions），名字先省略号截断、按钮贴在最右边；不出按钮时放一个同高的占位，行不跳。
func changeRow(win *app.Window, wsp *app.Workspace, actApp changeRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, row wui.ListRow, cr app.ChangeRow, g *gitFrame) {
	r, ch := cr.Repo, cr.Change
	c := row.Context
	t := c.Theme()
	sel := onAccent(win.Settings(), row.Selected())
	muted := t.TextMuted
	if sel {
		muted = t.AccentText.Alpha(0.75)
	}
	left, shown := float32(30), ch
	if cr.InDir != "" {
		left, shown.Path = 44, strings.TrimPrefix(ch.Path, cr.InDir)
	}
	el := wui.Row(c).Padding(rowPadY, 8, rowPadY, left).Gap(8).AlignItems(wui.Center)
	// 菜单每帧重建：选中的几行（MenuChanges）按当时的多选算，和打开时一样（菜单开着时点不到列表）
	ctxMenuRow(wsOf(win, wsp), c, row, el, cr.Key(), func(m menu) {
		if rows := actGit.MenuChanges(cr); len(rows) > 1 {
			chosenChangeMenu(win.Proc, actGit, m, rows)
			return
		}
		changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, r, ch)
	})
	hover := el.Hovered()
	if hover {
		actGit.HoverGitRow(row.Index)
	}
	if el.RowDoubleClicked() {
		actGit.OnChangeSelected(true)
	}
	el.Children(func() {
		changeLabel(win.Settings(), c, shown, sel, muted, sideFont())
		if !showActions(wsOf(win, wsp), row, hover) {
			wui.Box(c).Size(0, rowToolSize).Shrink(0) // 和出按钮时一样高，行不跳
			codeLetter(c, t, ch.Code, sel)
			return
		}
		changeActions(actGit, actOps, actEd, c, cr, g.do)
	})
}

// rowPadY 是 Git 栏变更行、未跟踪目录行上下的留白：加上 rowToolSize 高的按钮（或同高的占位）是一行的高度。
const rowPadY = 3

// changeActionsGitActs 是 changeActions 要Git 面板模块做的事（app.GitMod 满足它）。
type changeActionsGitActs interface {
	DiscardRows(rows []app.ChangeRow)
	MenuChanges(cr app.ChangeRow) []app.ChangeRow
	StageChanges(rows []app.ChangeRow)
	UnstageChanges(rows []app.ChangeRow)
}

// changeActionsOpsActs 是 changeActions 要Git 操作模块做的事（app.OpsMod 满足它）。
type changeActionsOpsActs interface {
	MarkResolvedPath(r *app.Repo, rel string)
}

// changeActionsEdActs 是 changeActions 要编辑器模块做的事（app.EdMod 满足它）。
type changeActionsEdActs interface {
	OpenFile(r *app.Repo, rel string, pin bool) *docs.Doc
}

// changeActions 是变更行右边的行内按钮，从左到右和 VS Code 一样：未暂存的是打开文件（删掉的不出）· 丢弃改动 · 暂存，
// 未跟踪的是打开文件 · 删除文件 · 暂存，已暂存的是打开文件 · 取消暂存，冲突是标记为已解决。指针所在的行在多选里时
// 暂存 / 取消暂存 / 丢弃作用于选中的全部（MenuChanges，同右键菜单），提示里写数量；打开文件只开这一行。丢弃、删除照旧先问。
func changeActions(actGit changeActionsGitActs, actOps changeActionsOpsActs, actEd changeActionsEdActs, c *wui.Context, cr app.ChangeRow, do func(func())) {
	r, ch := cr.Repo, cr.Change
	if ch.Kind == git.Conflict {
		rowButton(c, iconCheck, i18n.T("标记为已解决"), i18n.T("标记为已解决（git add）"), func() { do(func() { actOps.MarkResolvedPath(r, ch.Path) }) })
		return
	}
	if ch.Code != 'D' && !ch.Dir && ch.Sub == "" { // 子模块是个目录，开不成文件（它在文件树里那一行能添加为仓库）
		rowButton(c, iconFile, i18n.T("在编辑器中打开"), i18n.T("在编辑器中打开"), func() { do(func() { actEd.OpenFile(r, ch.Path, true) }) })
	}
	stageActions(actGit, c, cr, do)
}

// stageActionsActs 是 stageActions 要Git 面板模块做的事（app.GitMod 满足它）。
type stageActionsActs interface {
	DiscardRows(rows []app.ChangeRow)
	MenuChanges(cr app.ChangeRow) []app.ChangeRow
	StageChanges(rows []app.ChangeRow)
	UnstageChanges(rows []app.ChangeRow)
}

// stageActions 是行内的丢弃 / 删除、暂存、取消暂存按钮（变更行和未跟踪目录行共用），文案同右键菜单，提示带 git 命令和快捷键。
func stageActions(act stageActionsActs, c *wui.Context, cr app.ChangeRow, do func(func())) {
	rows := act.MenuChanges(cr)
	multi := len(rows) > 1
	switch cr.Change.Kind {
	case git.Unstaged, git.Untracked:
		label, tip := i18n.T("丢弃改动…"), i18n.T("丢弃改动…（git restore，会先问）")
		if cr.Change.Kind == git.Untracked {
			label, tip = i18n.T("删除文件…"), i18n.T("删除文件…（git clean，会先问）")
		}
		if multi {
			n := app.CountChanges(rows, app.CanStage)
			label = i18n.Tn("丢弃 %d 项改动…", n)
			tip = i18n.Tn("丢弃 %d 项改动…（未暂存的 git restore，未跟踪的 git clean，会先问）", n)
		}
		rowButton(c, iconUndo, label, app.Tip(tip, "changes.discard"), func() { do(func() { act.DiscardRows(rows) }) })
		label, tip = i18n.T("暂存"), i18n.T("暂存（git add）")
		if multi {
			n := app.CountChanges(rows, app.CanStage)
			label, tip = i18n.Tn("暂存 %d 项", n), i18n.Tn("暂存 %d 项（git add）", n)
		}
		rowButton(c, iconPlus, label, app.Tip(tip, "changes.toggleStage"), func() { do(func() { act.StageChanges(rows) }) })
	case git.Staged:
		label, tip := i18n.T("取消暂存"), i18n.T("取消暂存（git restore --staged）")
		if multi {
			n := app.CountChanges(rows, app.CanUnstage)
			label, tip = i18n.Tn("取消暂存 %d 项", n), i18n.Tn("取消暂存 %d 项（git restore --staged）", n)
		}
		rowButton(c, iconMinus, label, app.Tip(tip, "changes.toggleStage"), func() { do(func() { act.UnstageChanges(rows) }) })
	}
}

// dirRowAppActs 是 dirRow（连同它传下去的函数）用到的 App 方法。
type dirRowAppActs interface {
	Fail(title string, err error)
}

// dirRow 是一个整个未跟踪的目录（git status 折叠成的一项）：箭头、文件夹、“harness/”和上级目录，右边灰字是
// 里面几个文件（还没列到是“…”，超了上限是“2000+ 个文件”）。点它展开 / 收起（不开 Diff）；右键是未跟踪的那套
// （暂存、删除都是整个目录）再加展开 / 收起；指针在上面（或列表有键盘时选中它）右边的个数换成删除 · 暂存两个按钮。
func dirRow(win *app.Window, wsp *app.Workspace, actApp dirRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, row wui.ListRow, cr app.ChangeRow, g *gitFrame) {
	r, ch := cr.Repo, cr.Change
	c := row.Context
	t := c.Theme()
	sel := onAccent(win.Settings(), row.Selected())
	muted := t.TextMuted
	if sel {
		muted = t.AccentText.Alpha(0.75)
	}
	open := app.PanelOf(r).DirOpen[ch.Path]
	toggle := func() { actGit.ToggleUntrackedDir(r, ch.Path) }
	el := wui.Row(c).Padding(rowPadY, 8, rowPadY, 12).AlignItems(wui.Center)
	ctxMenuRow(wsOf(win, wsp), c, row, el, cr.Key(), func(m menu) {
		if rows := actGit.MenuChanges(cr); len(rows) > 1 {
			chosenChangeMenu(win.Proc, actGit, m, rows)
			return
		}
		label := i18n.T("展开")
		if app.PanelOf(r).DirOpen[ch.Path] { // 每帧重建：按现在的，不按建行时的
			label = i18n.T("收起")
		}
		if m.Item(label).Chosen() {
			toggle()
		}
		m.Separator()
		changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, r, ch)
	})
	hover := el.Hovered()
	if hover {
		actGit.HoverGitRow(row.Index)
	}
	if el.Clicked() {
		toggle()
	}
	el.Children(func() {
		chevron(c, iconRow, open, ch.Path, muted, toggle)
		wui.Row(c).Padding(0, 0, 0, 2).Gap(8).AlignItems(wui.Center).Grow(1).MinWidth(0).Children(func() {
			col := codeColor(t, ch.Code)
			bg, fg := col.Alpha(0.15), col
			if sel {
				bg, fg = t.AccentText.Alpha(0.22), t.AccentText
			}
			wui.Box(c).Size(18, 18).Radius(4).Background(bg).AlignItems(wui.Center).Justify(wui.Center).Shrink(0).Children(func() {
				wui.Icon(c, iconFolder).FontSize(iconInline).TextColor(fg)
			})
			pathLabel(c, ch, sel, muted, sideFont())
			if !showActions(wsOf(win, wsp), row, hover) {
				wui.Box(c).Size(0, rowToolSize).Shrink(0) // 和出按钮时一样高，行不跳
				wui.Text(c, dirCount(r, ch.Path)).FontSize(sideSub).TextColor(muted).SingleLine().Shrink(0)
				return
			}
			stageActions(actGit, c, cr, g.do) // 删除 · 暂存，都是整个目录
		})
	})
}

// dirCount 是未跟踪目录那行右边的“12 个文件”：还没列到是“…”，超了上限是“2000+ 个文件”。
func dirCount(r *app.Repo, dir string) string {
	fs, ok := r.Status.DirFiles[dir]
	switch {
	case !ok:
		return "…"
	case r.Status.DirMore[dir]:
		return i18n.Tf("%d+ 个文件", len(fs))
	}
	return i18n.Tn("%d 个文件", len(fs))
}

// noteRow 是段里的一行说明：干净的仓库被展开时、git status 失败时、展开的贮藏在读或是空的。
func noteRow(set *workspace.Settings, hoverGitRow func(i int), row wui.ListRow, cr app.ChangeRow) {
	c := row.Context
	t := c.Theme()
	color := t.TextMuted
	if cr.Repo.Err != nil {
		color = t.Danger
	}
	if onAccent(set, row.Selected()) {
		color = t.AccentText
	}
	left := float32(30)
	if cr.Stash.Hash != "" || cr.InDir != "" { // 展开的贮藏、未跟踪目录下面：和里面的文件一样缩进
		left = 44
	}
	el := wui.Row(c).Padding(4, 8, 6, left)
	if el.Hovered() {
		hoverGitRow(row.Index)
	}
	el.Children(func() {
		wui.Text(c, cr.Title).FontSize(sideSub).TextColor(color).MinWidth(0)
	})
}

// ongoingRowOpsActs 是 ongoingRow 要Git 操作模块做的事（app.OpsMod 满足它）。
type ongoingRowOpsActs interface {
	AbortOngoing(r *app.Repo)
	ContinueOngoing(r *app.Repo)
	SkipOngoing(r *app.Repo)
}

// ongoingRowGitActs 是 ongoingRow 要Git 面板模块做的事（app.GitMod 满足它）。
type ongoingRowGitActs interface {
	HoverGitRow(i int)
}

// ongoingRow 是段头下面的进行中横幅：停在哪一步、还有没有冲突，继续 / 跳过 / 放弃（都在 app/ongoing.go）。
// 这一行不能选中；按钮的点击归按钮。
func ongoingRow(actOps ongoingRowOpsActs, actGit ongoingRowGitActs, row wui.ListRow, cr app.ChangeRow) {
	c := row.Context
	t := c.Theme()
	r := cr.Repo
	op, p := r.Extra.Ongoing, r.Extra.Progress
	indent := float32(iconRow + 6)
	el := wui.Column(c).Padding(6, 10).Gap(4).Background(t.Warning.Alpha(0.12)).BorderWidth(1, 0, 1, 0).BorderColor(t.Border)
	if el.Hovered() {
		actGit.HoverGitRow(row.Index)
	}
	el.Children(func() {
		wui.Row(c).Gap(6).AlignItems(wui.Center).Children(func() {
			wui.Icon(c, iconAlert).FontSize(iconRow).TextColor(t.Warning)
			wui.Text(c, cr.Title).FontSize(sideFont()).FontWeight(600).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		})
		wui.Row(c).Gap(6).Wrap().Padding(0, 0, 0, indent).Children(func() {
			if op == git.Rebasing && p.Branch != "" && p.Onto != "" {
				wui.Text(c, p.Branch+" → "+p.Onto).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Shrink(0)
			}
			wui.Text(c, app.OngoingNote(r)).FontSize(sideSub).TextColor(t.TextMuted).MinWidth(0)
		})
		wui.Row(c).Gap(6).Padding(2, 0, 0, indent).AlignItems(wui.Center).Children(func() {
			n := r.Status.Conflicts
			// 继续：强调色底的小按钮，有冲突时灰、提示里写还剩几个文件
			tip := i18n.Tf("git %s，用原来的提交信息", strings.Join(op.ContinueArgs(), " "))
			why := ""
			if n > 0 {
				tip, why = "", i18n.Tn("还有 %d 个文件有冲突：先解决、标记为已解决，才能继续", n)
			}
			if bannerButton(c.Key("continue"), op.ContinueLabel(), tip, why, true) {
				actOps.ContinueOngoing(r)
			}
			if args := op.SkipArgs(); args != nil {
				if bannerButton(c.Key("skip"), i18n.T("跳过"),
					i18n.Tf("跳过停在的这个提交（git %s，会先问）", strings.Join(args, " ")), "", false) {
					actOps.SkipOngoing(r)
				}
			}
			if bannerButton(c.Key("abort"), i18n.T("放弃"),
				i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")), "", false) {
				actOps.AbortOngoing(r)
			}
		})
	})
}

// bannerButton 是合并 / 变基横幅里的小文字按钮（高 22）：primary 是强调色底（继续），其余是一层淡底；
// why 不空时灰着、点了没用，提示里写原因。返回点了。
func bannerButton(c *wui.Context, label, tip, why string, primary bool) bool {
	t := c.Theme()
	b := wui.ButtonBase(c).Height(22).Padding(0, 10).Radius(6).AlignItems(wui.Center).Justify(wui.Center).Shrink(0).Label(label)
	full := withWhy(label, why)
	if tip != "" {
		full += "\n" + tip
	}
	tooltip(c, b, full)
	fg, bg := t.Text, toolFill(t, 0.07)
	switch {
	case why != "":
		fg, bg = t.TextMuted.Alpha(0.7), toolFill(t, 0.05)
	case primary && b.Hovered():
		fg, bg = t.AccentText, t.Accent.Alpha(0.88)
	case primary:
		fg, bg = t.AccentText, t.Accent
	case b.Hovered():
		bg = toolFill(t, 0.12)
	}
	if why == "" {
		b.Cursor(wui.CursorPointer)
	}
	b.Background(bg).Children(func() {
		wui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
	})
	return b.Clicked() && why == ""
}

// changeLabel 是一项变更的文件图标（和文件树同一个）、文件名和目录（或重命名前的路径）。它撑满这一行：
// 接着画的东西靠右。状态字母 codeLetter 在行尾，由调用的人画，变更行悬停时让给按钮。
func changeLabel(set *workspace.Settings, c *wui.Context, ch git.Change, sel bool, muted wui.Color, size float32) {
	fileGlyph(set, c, ch.Path, sel).Shrink(0)
	pathLabel(c, ch, sel, muted, size)
}

// pathLabel 是 changeLabel 去掉图标：文件名、子模块标记、目录（或重命名前的路径）。整个未跟踪的目录
// （git status 给的是 "scripts/"）名字写成 "scripts/"，后面是它的上级目录。
// 文件名优先：路径的基准宽是 0，只分文件名剩下的地方，放不下先缩路径；文件名比整行还长时才自己截断。
func pathLabel(c *wui.Context, ch git.Change, sel bool, muted wui.Color, size float32) {
	dir, base := path.Split(strings.TrimSuffix(ch.Path, "/"))
	if strings.HasSuffix(ch.Path, "/") {
		base += "/"
	}
	wui.Text(c, base).FontSize(size).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	if ch.Sub != "" {
		tip := i18n.T("子模块：父仓库里记的是它的一次提交")
		if s := git.SubText(ch.Sub); s != "" {
			tip = i18n.Tf("子模块：%s", s)
		}
		pill(c, i18n.T("子模块"), c.Theme().TextMuted, sel).Tooltip(tip)
	}
	rest := strings.TrimSuffix(dir, "/")
	if ch.Orig != "" {
		rest = "← " + ch.Orig
	}
	if rest == "" {
		wui.Spacer(c).Grow(1)
		return
	}
	// 裁在一个盒子里：一点地方都不剩时 Text 还会画出一个“…”，跟在截断的文件名后面成了两个
	box := wui.Box(c).Basis(0).Grow(1).MinWidth(0).Clip()
	if ch.Orig == "" { // Basis(0) Grow(1)：宽度是文件名剩下的地方，和写了什么无关，拿上一帧的
		rest = midDir(c, rest, box.LayoutBounds())
	}
	box.Children(func() {
		wui.Text(c, rest).FontSize(sideSub).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	})
}

// midDir 是放不下的目录省掉中间、留下最后一级（离文件最近、最能分出同名文件的那段）：
// ".agents/skills/app-foo" → ".agents/…/app-foo"，再窄 "…/app-foo"（还放不下就照常从尾巴截）。
// 前面能多留几级就多留几级。b 是盒子上一帧的位置：新出来的（还没排过）先不写、再要一帧，
// 不然切提交时新的文件行先露一帧全路径再缩；排过但一点宽都没有（文件名占满了）原样返回，别一直要帧。
func midDir(c *wui.Context, dir string, b wui.Rect) string {
	if b.H == 0 {
		c.AnimationFrame()
		return ""
	}
	w := b.W
	if w <= 0 {
		return dir
	}
	fits := func(s string) bool {
		x, _ := c.MeasureText(0, wui.Span{Text: s, Size: sideSub})
		return x <= w
	}
	segs := strings.Split(dir, "/")
	if len(segs) < 2 || fits(dir) {
		return dir
	}
	return midCut(segs, fits)
}

// midCut 是 midDir 不量字的那一半：segs 是目录的一级级，fits 说一个写法放不放得下。
func midCut(segs []string, fits func(string) bool) string {
	last := segs[len(segs)-1]
	best := "…/" + last
	if !fits(best) {
		return best
	}
	for k := 1; k < len(segs)-1; k++ {
		s := strings.Join(segs[:k], "/") + "/…/" + last
		if !fits(s) {
			break
		}
		best = s
	}
	return best
}

// lineCounts 是提交里的文件行右边的 +12 −3（diff-tree --numstat），二进制是灰的"二进制"，是 0 的一边不画。
func lineCounts(c *wui.Context, ch git.Change, onAccent bool, muted wui.Color, weight int) {
	t := c.Theme()
	if ch.Binary {
		wui.Text(c, i18n.T("二进制")).FontSize(sideSub).TextColor(muted).SingleLine().Shrink(0)
		return
	}
	add, del := t.Success, t.Danger
	if onAccent {
		add, del = t.AccentText, t.AccentText
	}
	if ch.Add > 0 {
		wui.Textf(c, "+%d", ch.Add).Font(mono()).FontSize(sideSub).FontWeight(weight).TextColor(add).SingleLine().Shrink(0)
	}
	if ch.Del > 0 {
		wui.Textf(c, "−%d", ch.Del).Font(mono()).FontSize(sideSub).FontWeight(weight).TextColor(del).SingleLine().Shrink(0)
	}
}

// commitFileLabel 是提交里的一个文件：changeLabel，右边是行数和状态字母。
func commitFileLabel(set *workspace.Settings, c *wui.Context, ch git.Change, sel bool, muted wui.Color) {
	changeLabel(set, c, ch, sel, muted, sideFont())
	lineCounts(c, ch, sel, muted, 600)
	codeLetter(c, c.Theme(), ch.Code, sel)
}

// lineTotals 把几个文件的行数加起来。
func lineTotals(files []git.Change) (add, del int) {
	for _, f := range files {
		add += f.Add
		del += f.Del
	}
	return add, del
}

// 提交框的尺寸：框的圆角、框里的字到边的留白，框里分裂按钮的高、圆角和到框边的距离。
// 按钮的圆角比框小，差不多是框的圆角减去到框边的距离，内外两道弧才贴得顺。
const (
	commitRadius = 10
	commitPadY   = 6
	commitPadX   = 10
	commitBtnH   = 22
	commitBtnR   = 6
	commitInset  = 5
	vsCommitBtnH = 26 // VS Code 源代码管理里“✓ 提交”按钮的高
)

// commitRowAppActs 是 commitRow（连同它传下去的函数）用到的 App 方法。
type commitRowAppActs interface {
	UseRepo(r *app.Repo)
}

// commitRow 是仓库段里的提交框（工作树组头下面、改动分组上面）：一个框管到底。平时只有一行，看着就是输入框；
// 写了信息框长高（到四行），右下角长出分裂按钮，按钮上写着点了会怎样（commitLabel），▾ 里是提交并推送、修改上一次提交、
// 撤销上次提交（commitBoxMenu）。没写信息时指针移上来，框右边出一个小 ▾，同一个菜单。
// ⌘↩ 和按钮一样；信息空着按 Esc 收起来，空着按 ↑ 翻以前写过的。
func commitRow(win *app.Window, wsp *app.Workspace, actApp commitRowAppActs, actGit app.GitMod, actOps app.OpsMod, actWin app.WinMod, row wui.ListRow, r *app.Repo) {
	if vscode() {
		vsCommitRow(win, wsp, actApp, actGit, actOps, actWin, row, r)
		return
	}
	c := row.Context
	t := c.Theme()
	shown := app.CommitShown(r)
	foot := app.PanelOf(r).CommitMsg != "" || app.PanelOf(r).Amend // 改上一次提交时没有信息也留着按钮：▾ 里才能退出来
	wrap := wui.Column(c).Padding(2, 8, 6, 22)                     // 左边对着下面分组标题的箭头
	if wrap.Hovered() {
		actGit.HoverGitRow(row.Index)
	}
	wrap.Children(func() {
		// 平时贴着背景，半透明的底、淡边。指针在这一行时列表铺了悬停底色，半透明会透出来发灰，换实底；有键盘时也是实底
		box := wui.Column(c.Key("box")).Radius(commitRadius).Background(t.Surface.Alpha(0.6)).Border(1, t.Border.Alpha(0.45))
		if wrap.Hovered() || box.FocusWithin() {
			box.Background(t.Surface)
		}
		if box.FocusWithin() {
			box.BorderColor(t.Accent.Alpha(0.6))
		}
		hover := box.Hovered()
		box.Children(func() {
			wui.Row(c).AlignItems(wui.Center).Children(func() {
				if shown {
					commitInput(win.Update, actGit, actWin, actApp, c, r)
				} else {
					commitIdle(wsOf(win, wsp), actGit, actOps, actApp, c, r)
				}
				if !foot && hover {
					more := i18n.T("更多提交操作")
					b := wui.ButtonBase(c.Key("more")).Size(rowToolSize, rowToolSize).Margin(0, commitInset, 0, 0).Shrink(0).Label(more)
					tooltip(c, b, more)
					fg := toolStyle(c, b, false, false)
					b.Children(func() {
						wui.Icon(c, iconChevron).FontSize(iconInline).TextColor(fg)
					})
					menuButton(wsOf(win, wsp), c, b, menuOwner{"commit", r.Root}, func(m menu) { commitBoxMenu(actGit, actOps, actApp, m, r) })
				}
			})
			if foot {
				commitFoot(wsOf(win, wsp), actGit, actOps, actApp, c, r)
			}
		})
	})
}

// vsCommitRowAppActs 是 vsCommitRow（连同它传下去的函数）用到的 App 方法。
type vsCommitRowAppActs interface {
	UseRepo(r *app.Repo)
}

// vsCommitRow 是 VS Code 风格的提交框，照源代码管理视图：上面一个白底细边的输入框（input.background / input.border，
// 和标题栏的快速打开一样的框），下面一个满宽的“✓ 提交”主按钮（button.background 是强调色），右边分出 ▾。
// 按钮一直在：不能提交时画灰，没写信息时点它把键盘给输入框（VS Code 是弹框要信息）。按钮上的字同 commitLabel，
// 和平常不一样的地方（修改提交、合并、在跑）写在按钮下面一行。
func vsCommitRow(win *app.Window, wsp *app.Workspace, actApp vsCommitRowAppActs, actGit app.GitMod, actOps app.OpsMod, actWin app.WinMod, row wui.ListRow, r *app.Repo) {
	c := row.Context
	t := c.Theme()
	wrap := wui.Column(c).Padding(2, 8, 6, 22).Gap(6)
	if wrap.Hovered() {
		actGit.HoverGitRow(row.Index)
	}
	wrap.Children(func() {
		box := wui.Column(c.Key("box")).Radius(ctlRadius).Background(pick(t, wui.Hex("#ffffff"), wui.Hex("#191a1b"))).
			Border(1, pick(t, wui.Hex("#d8d8d8").Alpha(0xaa/255.0), wui.Hex("#333536")))
		if box.FocusWithin() {
			box.BorderColor(t.Accent)
		}
		box.Children(func() {
			if app.CommitShown(r) {
				commitInput(win.Update, actGit, actWin, actApp, c, r)
			} else {
				commitIdle(wsOf(win, wsp), actGit, actOps, actApp, c, r)
			}
		})
		vsCommitButton(wsOf(win, wsp), actGit, actOps, actApp, c, r)
		if hint, why := commitHint(r), app.CommitWhy(r); hint != why && hint != "" {
			wui.Text(c, hint).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		}
	})
}

// vsCommitButtonGitActs 是 vsCommitButton 要Git 面板模块做的事（app.GitMod 满足它）。
type vsCommitButtonGitActs interface {
	Commit(r *app.Repo)
	CommitPush(r *app.Repo)
	OpenCommit(r *app.Repo)
	SetAmend(r *app.Repo, on bool)
	ShowCommit(r *app.Repo)
}

// vsCommitButtonOpsActs 是 vsCommitButton 要Git 操作模块做的事（app.OpsMod 满足它）。
type vsCommitButtonOpsActs interface {
	UndoCommit(r *app.Repo)
}

// vsCommitButtonAppActs 是 vsCommitButton 要应用做的事（*app.App 满足它）。
type vsCommitButtonAppActs interface {
	UseRepo(r *app.Repo)
}

// vsCommitButton 是 VS Code 风格提交框下面满宽的分裂按钮：左边“✓ 提交 …”，右边 ▾（commitBoxMenu）。
func vsCommitButton(ws *wsView, actGit vsCommitButtonGitActs, actOps vsCommitButtonOpsActs, actApp vsCommitButtonAppActs, c *wui.Context, r *app.Repo) {
	why := app.CommitWhy(r)
	label := commitLabel(r)
	tip := "git commit"
	switch {
	case app.PanelOf(r).Amend:
		tip = "git commit --amend"
	case app.CommitsAll(r):
		tip = "git add -A && git commit"
	}
	full := withWhy(label, why) + "\n" + app.Tip(tip, "commit")
	wui.Row(c.Key("split")).Height(vsCommitBtnH).Gap(1).Children(func() {
		b := wui.ButtonBase(c.Key("commit")).Height(vsCommitBtnH).Grow(1).MinWidth(0).Gap(6).Padding(0, 10).AlignItems(wui.Center).Justify(wui.Center).
			Radius(ctlRadius, 0, 0, ctlRadius).Label(label).Cursor(wui.CursorPointer)
		tooltip(c, b, full)
		fg := splitStyle(c, b, why != "")
		b.Children(func() {
			wui.Icon(c, iconTick).FontSize(iconRow).TextColor(fg)
			wui.Text(c, label).FontSize(bodyFont).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).Margin(0, 0, textNudge, 0)
		})
		if b.Clicked() {
			switch {
			case why == "":
				actApp.UseRepo(r)
				actGit.Commit(r)
			case strings.TrimSpace(app.PanelOf(r).CommitMsg) == "" && !app.Committing(r):
				actGit.OpenCommit(r)
			}
		}
		more := i18n.T("更多提交操作")
		m := wui.ButtonBase(c.Key("more")).Height(vsCommitBtnH).Width(vsCommitBtnH).Shrink(0).AlignItems(wui.Center).Justify(wui.Center).
			Radius(0, ctlRadius, ctlRadius, 0).Label(more).Cursor(wui.CursorPointer)
		tooltip(c, m, more)
		mfg := splitStyle(c, m, why != "")
		m.Children(func() {
			wui.Icon(c, iconChevron).FontSize(iconInline).TextColor(mfg)
		})
		menuButton(ws, c, m, menuOwner{"commit", r.Root}, func(m menu) { commitBoxMenu(actGit, actOps, actApp, m, r) })
	})
}

// commitIdleGitActs 是 commitIdle 要Git 面板模块做的事（app.GitMod 满足它）。
type commitIdleGitActs interface {
	CommitPush(r *app.Repo)
	OpenCommit(r *app.Repo)
	SetAmend(r *app.Repo, on bool)
	ShowCommit(r *app.Repo)
}

// commitIdleOpsActs 是 commitIdle 要Git 操作模块做的事（app.OpsMod 满足它）。
type commitIdleOpsActs interface {
	UndoCommit(r *app.Repo)
}

// commitIdleAppActs 是 commitIdle 要应用做的事（*app.App 满足它）。
type commitIdleAppActs interface {
	UseRepo(r *app.Repo)
}

// commitIdle 是收着的提交框：只是看着像输入框（和 commitInput 一样的字号、留白），点了才换成真的。
func commitIdle(ws *wsView, actGit commitIdleGitActs, actOps commitIdleOpsActs, actApp commitIdleAppActs, c *wui.Context, r *app.Repo) {
	t := c.Theme()
	b := wui.Row(c).Grow(1).MinWidth(0).Padding(commitPadY, commitPadX).Cursor(wui.CursorText).
		Label(i18n.Tf("提交 %s 的改动…", r.Name)).Tooltip(i18n.T("写提交信息；没有已暂存的文件时提交全部改动"))
	ctxMenu(ws, c, b, menuOwner{"commitBox", r.Root}, func(m menu) { commitBoxMenu(actGit, actOps, actApp, m, r) })
	if b.Clicked() {
		actGit.OpenCommit(r)
	}
	b.Children(func() {
		wui.Text(c, commitPlaceholder()).FontSize(sideFont()).TextColor(t.TextMuted.Alpha(0.7)).SingleLine().Ellipsis("…").MinWidth(0)
	})
}

// commitPlaceholder 是提交框没写字时的灰字。
func commitPlaceholder() string {
	if k := app.Find("commit").Keys(); k != "" {
		return i18n.Tf("提交信息（%s）", k)
	}
	return i18n.T("提交信息")
}

// commitInputGitActs 是 commitInput 要Git 面板模块做的事（app.GitMod 满足它）。
type commitInputGitActs interface {
	CloseCommitBox(r *app.Repo)
	Commit(r *app.Repo)
	CommitMsgInput(r *app.Repo) *string
	SetCommitMsg(r *app.Repo, msg string)
	StepCommitMsg(r *app.Repo, text string, dir int) (msg string, ok bool)
}

// commitInputWinActs 是 commitInput 要窗口模块做的事（app.WinMod 满足它）。
type commitInputWinActs interface {
	TakeFocusOn(r app.FocusReq) bool
}

// commitInputAppActs 是 commitInput 要应用做的事（*app.App 满足它）。
type commitInputAppActs interface {
	UseRepo(r *app.Repo)
}

// commitInput 是展开的提交框里的输入：没有自己的边，边是外面的框。
func commitInput(update func(func()), actGit commitInputGitActs, actWin commitInputWinActs, actApp commitInputAppActs, c *wui.Context, r *app.Repo) {
	t := c.Theme()
	// TextArea 默认至少 80 高，Base 没有这一条，从一行起、随内容长到四行。
	ta := wui.TextAreaBase(c.Key("msg"), actGit.CommitMsgInput(r)).Lines(1, 4).Grow(1).MinWidth(0).Padding(commitPadY, commitPadX).Placeholder(commitPlaceholder()).
		Label(i18n.T("提交信息")).FontSize(sideFont()).TextColor(t.Text).OnTextKey(func(k wui.TextKey) bool {
		switch {
		case (k.Key == wui.KeyUp || k.Key == wui.KeyDown) && k.Mods == 0:
			dir := 1
			if k.Key == wui.KeyDown {
				dir = -1
			}
			if msg, ok := actGit.StepCommitMsg(r, k.Text(), dir); ok {
				k.SetText(msg)
				return true
			}
			return false
		case keyIs(wui.InputEvent{Mods: k.Mods, Key: k.Key}, app.Find("commit")):
			msg := k.Text()
			update(func() {
				actGit.SetCommitMsg(r, msg)
				actGit.Commit(r)
			})
			return true
		case k.Key == wui.KeyEscape && k.Mods == 0 && k.Text() == "":
			update(func() { actGit.CloseCommitBox(r) })
			return true
		}
		return false
	})
	if actWin.TakeFocusOn(app.FocusReq{To: app.FocusCommit, Repo: r}) {
		ta.Focus()
	}
	if ta.Focused() {
		actApp.UseRepo(r)
	}
}

// commitLabel 是提交按钮上的字：写清楚点了会提交什么。
func commitLabel(r *app.Repo) string {
	st := r.Status
	switch {
	case app.PanelOf(r).Amend:
		return i18n.T("修改提交")
	case st.Staged > 0:
		return i18n.Tn("提交 %d 个文件", st.Staged)
	case app.MergeReady(r) || !app.CommitsAll(r):
		return i18n.T("提交")
	case st.Count == 1:
		return i18n.Tn("提交 %d 个文件", 1)
	}
	return i18n.Tf("提交全部 %s 个文件", strconv.Itoa(st.Count))
}

// commitHint 是按钮左边的一句话：这次提交和平常不一样的地方，或者为什么现在点不了。
func commitHint(r *app.Repo) string {
	switch {
	case r.Ops.Busy != "":
		return r.Ops.Busy + "…"
	case app.PanelOf(r).Amend && r.Status.Staged == 0:
		return i18n.T("只改上一次提交的信息")
	case app.PanelOf(r).Amend:
		return i18n.Tf("已暂存的 %s 个文件并进上一次提交", strconv.Itoa(r.Status.Staged))
	case app.MergeReady(r) && r.Status.Staged == 0:
		return i18n.T("冲突都解决了：提交这次合并")
	}
	return app.CommitWhy(r)
}

// commitFootGitActs 是 commitFoot 要Git 面板模块做的事（app.GitMod 满足它）。
type commitFootGitActs interface {
	Commit(r *app.Repo)
	CommitPush(r *app.Repo)
	SetAmend(r *app.Repo, on bool)
	ShowCommit(r *app.Repo)
}

// commitFootOpsActs 是 commitFoot 要Git 操作模块做的事（app.OpsMod 满足它）。
type commitFootOpsActs interface {
	UndoCommit(r *app.Repo)
}

// commitFootAppActs 是 commitFoot 要应用做的事（*app.App 满足它）。
type commitFootAppActs interface {
	UseRepo(r *app.Repo)
}

// commitFoot 是框底下那一条：左边 commitHint，右边的分裂按钮左半提交、右半开 ▾。不能提交时左半画灰，
// 点了不提交（不调 Disabled，mygo 的 Disabled 不出悬停提示），▾ 一直能开。
func commitFoot(ws *wsView, actGit commitFootGitActs, actOps commitFootOpsActs, actApp commitFootAppActs, c *wui.Context, r *app.Repo) {
	t := c.Theme()
	wui.Row(c.Key("foot")).Padding(0, commitInset, commitInset, commitPadX).Gap(6).AlignItems(wui.Center).Children(func() {
		wui.Text(c, commitHint(r)).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		wui.Spacer(c).Grow(1)
		why := app.CommitWhy(r)
		label := commitLabel(r)
		tip := "git commit"
		switch {
		case app.PanelOf(r).Amend:
			tip = "git commit --amend"
		case app.CommitsAll(r):
			tip = "git add -A && git commit"
		}
		// 按钮上只有纸飞机，所以提示的第一行总是按钮的字（提交 / 提交全部 / 修改上次提交……）
		full := withWhy(label, why) + "\n" + app.Tip(tip, "commit")
		wui.Row(c.Key("split")).Height(commitBtnH).Gap(1).Shrink(0).Children(func() {
			b := wui.ButtonBase(c.Key("commit")).Height(commitBtnH).Padding(0, 10).Radius(commitBtnR, 0, 0, commitBtnR).Label(label).Cursor(wui.CursorPointer)
			tooltip(c, b, full)
			fg := splitStyle(c, b, why != "")
			b.Children(func() {
				wui.Icon(c, iconSend).FontSize(iconRow).TextColor(fg)
			})
			if b.Clicked() && why == "" {
				actApp.UseRepo(r)
				actGit.Commit(r)
			}
			more := i18n.T("更多提交操作")
			m := wui.ButtonBase(c.Key("more")).Size(commitBtnH-2, commitBtnH).Radius(0, commitBtnR, commitBtnR, 0).Label(more).Cursor(wui.CursorPointer)
			tooltip(c, m, more)
			mfg := splitStyle(c, m, why != "")
			m.Children(func() {
				wui.Icon(c, iconChevron).FontSize(iconInline).TextColor(mfg)
			})
			menuButton(ws, c, m, menuOwner{"commit", r.Root}, func(m menu) { commitBoxMenu(actGit, actOps, actApp, m, r) })
		})
	})
}

// splitStyle 给分裂按钮的一半上底色（同 dlgButton 的主按钮），返回字色。off 时是灰的。
func splitStyle(c *wui.Context, b wui.Element, off bool) wui.Color {
	t := c.Theme()
	if off {
		b.Background(toolFill(t, 0.08))
		return t.TextMuted
	}
	switch {
	case b.Pressed():
		b.Background(t.AccentPressed)
	case b.Hovered():
		b.Background(t.AccentHover)
	default:
		b.Background(t.Accent)
	}
	return t.AccentText
}

// commitBoxMenuGitActs 是 commitBoxMenu 要Git 面板模块做的事（app.GitMod 满足它）。
type commitBoxMenuGitActs interface {
	CommitPush(r *app.Repo)
	SetAmend(r *app.Repo, on bool)
	ShowCommit(r *app.Repo)
}

// commitBoxMenuOpsActs 是 commitBoxMenu 要Git 操作模块做的事（app.OpsMod 满足它）。
type commitBoxMenuOpsActs interface {
	UndoCommit(r *app.Repo)
}

// commitBoxMenuAppActs 是 commitBoxMenu 要应用做的事（*app.App 满足它）。
type commitBoxMenuAppActs interface {
	UseRepo(r *app.Repo)
}

// commitBoxMenu 是提交框 ▾ 的菜单，框的右键也是它。
func commitBoxMenu(actGit commitBoxMenuGitActs, actOps commitBoxMenuOpsActs, actApp commitBoxMenuAppActs, m menu, r *app.Repo) {
	if whyItem(m, i18n.T("提交并推送"), app.CommitPushWhy(r)).Chosen() {
		actApp.UseRepo(r)
		actGit.CommitPush(r)
	}
	if r.Extra.Head != "" {
		m.Separator()
		lastCommitItems(actGit.SetAmend, actGit.ShowCommit, actOps.UndoCommit, m, r)
	}
}

// lastCommitItems 是对上一次提交的两项（有提交才有）：修改、撤销。提交框 ▾ 和仓库右键都有。
func lastCommitItems(setAmend func(r *app.Repo, on bool), showCommit func(r *app.Repo), undoCommit func(r *app.Repo), m menu, r *app.Repo) {
	why := ""
	if app.Committing(r) {
		why = i18n.T("提交在队列里")
	}
	if whyItem(m, i18n.T("修改上一次提交…"), why).Checked(app.PanelOf(r).Amend).Chosen() {
		setAmend(r, !app.PanelOf(r).Amend)
		showCommit(r)
	}
	if whyItem(m, i18n.T("撤销上次提交"), app.UndoWhy(r)).Chosen() {
		undoCommit(r)
	}
}
