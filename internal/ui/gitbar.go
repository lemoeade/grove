package ui

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// gitView 是侧栏的 Git 模式：工作区里所有仓库同时列出，一个仓库一段。段头是仓库名、分支、
// 收起时的改动数，滚动时贴在顶上；段头下面是横幅、工作树组头（设置里开了"在 Git 栏显示工作树"才有，
// 默认收着），接着是这个仓库的提交框，再按冲突 / 已暂存 / 改动（含未跟踪）分组，最后是贮藏组头（设置里开了
// "在 Git 栏显示贮藏"才有，默认收着）；每组点标题收起。点一项在主区的预览 Diff 标签里看（当前仓库切到它），双击 / 回车固定。
func gitView(win *app.Window, wsp *app.Workspace, actApp gitViewAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod) {
	when(func() bool { return len(wsp.Repos) == 0 }, func() {
		noRepos(wsp.WsPath, wsp.Hidden, actRepos, actApp, actOps)
	}, func() {
		wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			gitHead(win.Settings(), wsp, actApp, actGit)
			onBeat(actGit.SyncWtAuto)
			needYouBar(actGit.NeedsYou, actGit.StepNeedsYou)
			gitList(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWin, actWt)
		})
	})
}

// gitHead 是 Git 栏顶上的一行："变更"和总数，收起 / 展开所有仓库、全部抓取、全部拉取、刷新。
func gitHead(set *workspace.Settings, wsp *app.Workspace, actApp execActs, actGit app.GitMod) {
	muted := s.Palette.TextMuted
	wui.Row().Style(s.Padding(0, 8, 2, 14), s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		wui.Text(i18n.T("变更")).Style(s.FontSize(sideTitle()), s.FontWeight(600), s.TextColor(muted))
		total := read(wsp.TotalChanges)
		wui.Show(func() bool { return total.Get() > 0 }, func() {
			wui.Text(func() string { return strconv.Itoa(total.Get()) }).Style(s.FontSize(sideTitle()), s.TextColor(muted.Alpha(0.7)), s.Margin(0, 0, 0, 4))
		})
		wui.Spacer().Style(s.Grow(1))
		when(actGit.AllGitOpen, func() {
			iconButton(iconCollapseAll, i18n.T("收起所有仓库"), func() { actGit.SetAllGitOpen(false) })
		}, func() {
			iconButton(iconExpandAll, i18n.T("展开所有仓库"), func() { actGit.SetAllGitOpen(true) })
		})
		squareButton(iconFetch, i18n.T("全部抓取"), app.Tip(i18n.T("全部抓取：每个仓库 git fetch --prune，一个跑完再下一个"), "git.fetchAll"),
			toolSize, iconTool, nil, func() { actApp.Exec("git.fetchAll") })
		squareButton(iconPull, i18n.T("全部拉取"), read(func() string {
			return app.Tip(i18n.Tf("全部拉取：每个有上游的仓库 git %s，一个跑完再下一个", strings.Join(app.PullArgs(set.PullMode), " ")), "git.pullAll")
		}), toolSize, iconTool, nil, func() { actApp.Exec("git.pullAll") })
		when(func() bool { return anyReading(wsp) }, func() { wui.Spinner() }, func() {
			iconButton(iconRefresh, app.Tip(i18n.T("重新读取所有仓库的 git 状态"), "git.refresh"), func() { actApp.Exec("git.refresh") })
		})
	})
}

// anyReading 是有没有仓库要显示"在读"（showReading）。在绑定里调。
func anyReading(wsp *app.Workspace) bool {
	shown := false
	for _, r := range wsp.Repos {
		if showReading(r) { // 每个都看一遍：没到点的都要再看一次
			shown = true
		}
	}
	return shown
}

// gitPress 是 Git 栏列表最近一次输入，行和列表的回调靠它分清是谁点的、键盘挪的还是鼠标点的。
type gitPress struct {
	keys  bool // 最近的输入是按键
	chose bool // 这一下换了选中，或是双击的第二下：单击一个工作树是选中它（展开）、双击是打开它，松开时不能又收起来
}

// gitList 是 Git 栏的列表：所有仓库的段头、横幅、工作树、提交框、分组、变更和贮藏在一个虚拟列表里。
func gitList(win *app.Window, wsp *app.Workspace, actApp gitViewAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod) {
	items := gitItems(actGit.GitRows)
	press := &gitPress{}
	lk, list := sideList(win.Settings(), items, app.ChangeRow.Key, func(lk *listLook, cr app.ChangeRow, row wui.ListRow) {
		gitRow(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWin, actWt, lk, row, cr, press)
	})
	chosen := actGit.ChangeSelection() // ⌘点、⇧点、⌘A、拖着选多行
	lk.near = func(i int) bool {
		rows := items.Get()
		return i < len(rows) && chosen.Has(rows[i].Key())
	}
	sel := wui.NewSignal(app.ChangeKey{}) // 应用记的是行号（wsp.Git.Sel），列表按键选
	at := actApp.ListSel(app.ListChanges, nil)
	chosenKey := func() app.ChangeKey {
		if rows := actGit.GitRows(); *at >= 0 && *at < len(rows) {
			return rows[*at].Key()
		}
		return app.ChangeKey{}
	}
	list.Header(func(cr app.ChangeRow) bool { return cr.Kind == app.RowRepo }).RowLabel(gitRowLabel).TrackScroll(wsOf(win, wsp).scroll(app.ListChanges))
	// 右键不改选中：没选中的那行的菜单只对它（MenuChanges）
	list.Select(sel).SelectMany(chosen).DragSelect().MenuKeepsSelection()
	list.ObserveInput(func(ev wui.InputEvent) {
		switch ev.Kind {
		case wui.InputKeyDown:
			press.keys = true
		case wui.InputPointerDown:
			*press = gitPress{}
		}
	})
	list.OnChange(act(func() { // 用户换了选中；列表按下去就换，行的点击要到松开才报
		press.chose = true
		k := sel.Peek()
		i := slices.IndexFunc(actGit.GitRows(), func(cr app.ChangeRow) bool { return cr.Key() == k })
		*at = i
		hover := i
		if press.keys {
			hover = -1
		}
		actGit.HoverGitRow(hover)
		actGit.OnChangeSelected(false)
		if chosenKey() != k && *at >= 0 { // 键盘走到分组标题上：应用挪到了能停的下一行
			list.ScrollTo(*at, 0)
		}
	}))
	list.OnActivate(func(cr app.ChangeRow) {
		if press.keys {
			actGit.EnterGitRow()
			return
		}
		press.chose = true
		switch {
		case cr.Kind == app.RowWorktree:
			actWt.OpenWorktree(cr.Wt)
		case cr.Kind == app.RowChange && !cr.Change.Dir, cr.Kind == app.RowStashFile, cr.Kind == app.RowWtFile:
			actGit.OnChangeSelected(true)
		}
	})
	onBeat(func() {
		if k := chosenKey(); k != sel.Peek() {
			sel.Set(k)
		}
	})
	listReqs(actWin.TakeListReq, app.ListChanges, list)
	gitKeys(actApp.Exec, actGit, list.Element, func() int { return chosen.PeekLen() })
}

// gitItems 是列表的行。GitRows 没变时给的是同一片，只比它在不在原处，不一行行比（改动能有几万项）；跟着仓库的状态一直在变、
// 又由那一行自己读的（组里几条、横幅上的字）抹掉，这些行就不会重做：按钮还在原处，菜单开着也不会没掉。
func gitItems(rows func() []app.ChangeRow) *wui.Memo[[]app.ChangeRow] {
	type id struct {
		first *app.ChangeRow // 拿着它，旧的那片就不会被回收、新的不会正好落在同一个地址
		n     int
	}
	same := read(func() id {
		if rs := rows(); len(rs) > 0 {
			return id{&rs[0], len(rs)}
		}
		return id{}
	})
	return wui.NewMemoFunc(func() []app.ChangeRow {
		same.Get()
		out := slices.Clone(rows())
		for i := range out {
			out[i] = out[i].Shape()
		}
		return out
	}, func(_, _ []app.ChangeRow) bool { return false })
}

// gitKeys 是列表自己有键盘时的键；焦点在行里的提交框上时都归提交框。
func gitKeys(exec func(id string), actGit app.GitMod, list wui.Element, chosen func() int) {
	listKey(list, 0, wui.KeyEscape, func() bool { return chosen() > 1 }, actGit.ClearGitChosen) // 选了好几行时收回多选
	listKey(list, 0, wui.KeyLeft, nil, func() { actGit.FoldGitDir(false) })                     // ← → 收起 / 展开未跟踪目录
	listKey(list, 0, wui.KeyRight, nil, func() { actGit.FoldGitDir(true) })
	// 空格暂存 / 取消暂存、⌘⌫ 丢弃：作用于选中的变更（多选是全部），和行内按钮一样
	for _, id := range []string{"changes.toggleStage", "changes.discard"} {
		if mods, key, ok := app.KeyOf(id); ok {
			listKey(list, mods, key, nil, func() { exec(id) })
		}
	}
}

// listKey 登记列表 list 的一个键：只在列表自己有键盘时（行里的输入框有焦点时不算）、on（可以没有）为真时管用。
func listKey(list wui.Element, mods wui.Modifiers, key wui.Key, on func() bool, fn func()) {
	list.OnKey(func(ev wui.KeyEvent) bool {
		if ev.Mods != mods || ev.Key != key || !list.Focused() || on != nil && !on() {
			return false
		}
		fn()
		return true
	})
}

// gitRowLabel 是读屏念的一行。
func gitRowLabel(cr app.ChangeRow) string {
	switch cr.Kind {
	case app.RowRepo:
		return i18n.Tf("%s（仓库）", cr.Repo.Name)
	case app.RowChange, app.RowStashFile, app.RowWtFile:
		return cr.Change.Path
	case app.RowCommit:
		return i18n.Tf("%s 的提交框", cr.Repo.Name)
	case app.RowStash:
		return cr.Stash.Ref + " " + cr.Stash.Message
	case app.RowWorktree:
		return i18n.Tf("工作树 %s", wtTitle(cr.Wt))
	case app.RowWtSummary:
		return i18n.Tf("%s 的摘要", wtTitle(cr.Wt))
	case app.RowWtTerm:
		return i18n.Tf("%s 的终端", wtTitle(cr.Wt))
	case app.RowOngoing:
		return app.OngoingTitle(cr.Repo)
	}
	return cr.Title
}

// rowHot 是这一行出不出行内按钮：指针在上面，或列表有键盘、它是选中的（键盘用户也看得到能做什么）。
func rowHot(lk *listLook, row wui.ListRow) func() bool {
	in := wui.NewSignal(false)
	row.Element().OnHover(in.Set)
	return func() bool { return in.Get() || row.Selected() && lk.el.Focused() }
}

// gitRow 画 Git 栏的一行。
func gitRow(win *app.Window, wsp *app.Workspace, actApp gitRowSharedAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, lk *listLook, row wui.ListRow, cr app.ChangeRow, press *gitPress) {
	r := cr.Repo
	if cr.Kind == app.RowRepo { // 段头选不中，底色自己铺
		repoHeader(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, row.Element(), r)
		return
	}
	lk.row(row, func() {
		switch cr.Kind {
		case app.RowGroup:
			groupRow(actOps, actGit, lk, row, cr)
		case app.RowChange:
			if cr.Change.Dir {
				dirRow(win, actApp, actEd, actGit, actHist, actOps, lk, row, cr)
			} else {
				changeRow(win, actApp, actEd, actGit, actHist, actOps, lk, row, cr)
			}
		case app.RowNote:
			noteRow(cr, lk.on(row))
		case app.RowCommit:
			commitRow(win.Update, actApp, actGit, actOps, actWin, r)
		case app.RowStashes:
			groupHeader(actGit, row.Element(), cr, func() int { return len(r.Extra.Stashes) }, nil, nil) // 贮藏的组头没有自己的动作
		case app.RowStash:
			stashRow(win.Proc, actGit, lk, row, r, cr.Stash)
		case app.RowStashFile:
			stashFileRow(win, actApp, actEd, actGit, actHist, actOps, row.Element(), cr, lk.on(row))
		case app.RowWorktrees:
			worktreesHeader(actGit, actWt, row.Element(), r)
		case app.RowWorktree:
			worktreeRow(win, actGit, actHist, actTerm, actWt, lk, row, r, cr.Wt, press)
		case app.RowWtSummary:
			wtSummaryRow(wsp.GitView(), actGit, r, cr.Wt)
		case app.RowWtFile:
			wtFileRow(win.Settings(), cr.Change, lk.on(row))
		case app.RowWtTerm:
			wtTermRow(actTerm, actGit, r, cr.Wt)
		case app.RowOngoing:
			ongoingRow(actOps, r)
		}
	})
}

// kindColor 是一组变更的颜色：段头的计数、分组标题前的点用同一个。
func kindColor(t *wui.Theme, k git.Kind) s.Color {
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

// groupRow 是段里的分组标题：箭头、组名、条数（冲突组前面有个红点），点标题收起 / 展开这一组。
// 暂存、取消暂存、丢弃是这一组的动作：指针在这一行上才出来，右键也有；中止合并一直在。
func groupRow(actOps app.OpsMod, actGit app.GitMod, lk *listLook, row wui.ListRow, cr app.ChangeRow) {
	r, kind := cr.Repo, cr.Change.Kind
	el := row.Element()
	switch kind {
	case git.Conflict:
		groupHeader(actGit, el, cr, func() int { return r.Status.Conflicts }, func() {
			wui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(kindColor(theme(), kind)), s.NoShrink(true))
		}, func() {
			remake(func() git.Ongoing { return r.Extra.Ongoing }, func(op git.Ongoing) {
				if op != git.NoOp {
					rowButton(iconCircleX, op.AbortLabel(), i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")),
						func() { actOps.AbortOngoing(r) })
				}
			})
		})
		return
	case git.Staged:
		hot := rowHot(lk, row)
		groupHeader(actGit, el, cr, func() int { return r.Status.Staged }, nil, func() {
			wui.Show(hot, func() {
				rowButton(iconMinus, i18n.T("全部取消暂存"), i18n.T("全部取消暂存（git reset）"), func() { actOps.UnstageAll(r) })
			})
		})
	default: // 这一组含未跟踪的文件
		hot := rowHot(lk, row)
		groupHeader(actGit, el, cr, func() int { return r.Status.Unstaged + r.Status.Untracked }, nil, func() {
			wui.Show(hot, func() {
				when(func() bool { return r.Status.Unstaged > 0 }, func() { // 全是未跟踪的时没有可丢弃的（git restore . 不动未跟踪的）
					rowButton(iconUndo, i18n.T("丢弃所有未暂存的改动…"), i18n.T("丢弃所有未暂存的改动…（git restore .，未跟踪的文件不动，会先问）"), func() { actOps.DiscardAll(r) })
				})
				rowButton(iconPlus, i18n.T("暂存所有未暂存的改动"), i18n.T("暂存所有未暂存的改动，含未跟踪的文件（git add -A；有冲突时只暂存这些文件，冲突的不动）"), func() { actOps.StageUnstaged(r) })
			})
		})
	}
	ctxMenu(el, func(m menu) { groupMenu(actOps.DiscardAll, actOps.StageUnstaged, actOps.UnstageAll, m, r, kind) })
}

// groupMenu 是已暂存、改动两组标题的右键菜单：和悬停出来的按钮一样的动作。
func groupMenu(discardAll, stageUnstaged, unstageAll func(r *app.Repo), m menu, r *app.Repo, kind git.Kind) {
	if kind == git.Staged {
		whyItem(m, i18n.T("全部取消暂存"), app.UnstageAllWhy(r)).Do(func() { unstageAll(r) })
		return
	}
	m.Item(i18n.T("暂存所有未暂存的改动")).Do(func() { stageUnstaged(r) })
	whyItem(m, i18n.T("丢弃所有未暂存的改动…"), app.DiscardAllWhy(r)).Danger().Do(func() { discardAll(r) })
}

// groupHeader 是分组标题的一行：箭头、mark（颜色点，没有就是空的）、组名、条数，actions 画在右边。点整行收起 / 展开。
func groupHeader(actGit app.GitMod, el wui.Element, cr app.ChangeRow, count func() int, mark, actions func()) {
	r := cr.Repo
	foldHeader(el, cr.Title, count, func() bool { return app.PanelOf(r).GroupOpen(cr.Group) }, func() { actGit.ToggleGitGroup(r, cr.Group) }, mark, actions)
}

// foldHeader 是能收起的标题行（分组标题、工作树块头，高 26）：箭头、mark、标题、条数，actions 画在右边（mark、actions 可以没有）。
// 点整行（列表的行 el）收起 / 展开。
func foldHeader(el wui.Element, title string, count func() int, open func() bool, toggle, mark, actions func()) {
	muted := s.Palette.TextMuted
	el.OnClick(toggle)
	wui.Row().Style(s.Height(26), s.Padding(0, 4, 0, 14), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer)).Children(func() {
		chevron(iconRow, open, title, s.TextColor(muted.Alpha(0.8)), toggle)
		if mark != nil {
			mark()
		}
		wui.Text(title).Style(s.FontSize(sideSub), s.FontWeight(600), s.TextColor(muted), s.SingleLine(true), s.NoShrink(true))
		wui.Text(read(func() string { return strconv.Itoa(count()) })).Style(s.FontSize(sideSub), s.TextColor(muted.Alpha(0.7)), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		wui.Spacer().Style(s.Grow(1))
		if actions != nil {
			actions()
		}
	})
}

// rowPadY 是 Git 栏变更行、未跟踪目录行上下的留白：加上 rowToolSize 高的按钮（或同高的占位）是一行的高度。
const rowPadY = 3

// hotActions 是行尾：hot 时是按钮 actions，平时是 idle；平时另放一个和按钮同高的占位，行不跳。
func hotActions(hot func() bool, actions, idle func()) {
	wui.Show(hot, actions, func() {
		wui.Box().Style(s.Width(0), s.Height(rowToolSize), s.NoShrink(true))
		idle()
	})
}

// changeRow 画一项变更：状态字母、文件名、目录；右键是暂存 / 取消暂存 / 丢弃之类。展开的未跟踪目录里的文件多缩进一级，
// 目录写相对那个目录的（harness/sub/b.md 写成 b.md 和灰的 sub）。指针在上面（或列表有键盘时选中它）右边出行内按钮
// （changeActions），名字先省略号截断、按钮贴在最右边。
func changeRow(win *app.Window, actApp failActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, lk *listLook, row wui.ListRow, cr app.ChangeRow) {
	ch, on := cr.Change, lk.on(row)
	left, shown := float32(30), ch
	if cr.InDir != "" {
		left, shown.Path = 44, strings.TrimPrefix(ch.Path, cr.InDir)
	}
	hot := rowHot(lk, row)
	ctxMenu(row.Element(), func(m menu) {
		if rows := actGit.MenuChanges(cr); len(rows) > 1 {
			chosenChangeMenu(win.Proc, actGit, m, rows)
			return
		}
		changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, cr.Repo, ch)
	})
	wui.Row().Style(s.Padding(rowPadY, 8, rowPadY, left), s.Gap(8), s.Align(s.Center)).Children(func() {
		changeLabel(win.Settings(), shown, on, sideFont())
		hotActions(hot, func() { changeActions(actGit, actOps, actEd, cr) }, func() { codeLetter(ch.Code, on) })
	})
}

// changeActions 是变更行右边的行内按钮，从左到右和 VS Code 一样：未暂存的是打开文件（删掉的不出）· 丢弃改动 · 暂存，
// 未跟踪的是打开文件 · 删除文件 · 暂存，已暂存的是打开文件 · 取消暂存，冲突是标记为已解决。指针所在的行在多选里时
// 暂存 / 取消暂存 / 丢弃作用于选中的全部（MenuChanges，同右键菜单），提示里写数量；打开文件只开这一行。丢弃、删除照旧先问。
func changeActions(actGit app.GitMod, actOps app.OpsMod, actEd app.EdMod, cr app.ChangeRow) {
	r, ch := cr.Repo, cr.Change
	if ch.Kind == git.Conflict {
		rowButton(iconCheck, i18n.T("标记为已解决"), i18n.T("标记为已解决（git add）"), func() { actOps.MarkResolvedPath(r, ch.Path) })
		return
	}
	if ch.Code != 'D' && !ch.Dir && ch.Sub == "" { // 子模块是个目录，开不成文件（它在文件树里那一行能添加为仓库）
		rowButton(iconFile, i18n.T("在编辑器中打开"), i18n.T("在编辑器中打开"), func() { actEd.OpenFile(r, ch.Path, true) })
	}
	stageActions(actGit, cr)
}

// stageActions 是行内的丢弃 / 删除、暂存、取消暂存按钮（变更行和未跟踪目录行共用），文案同右键菜单，提示带 git 命令和快捷键。
func stageActions(actGit app.GitMod, cr app.ChangeRow) {
	// text 给出作用于 n 项时的名字和说明，n 是 0 时只有这一行、不写数
	button := func(ic *wui.SVG, can func(git.Change) bool, text func(n int) (label, tip string), id string, fn func(rows []app.ChangeRow)) {
		n := read(func() int {
			if rows := actGit.MenuChanges(cr); len(rows) > 1 {
				return app.CountChanges(rows, can)
			}
			return 0
		})
		rowButton(ic, func() string { label, _ := text(n.Get()); return label }, func() string { _, tip := text(n.Get()); return app.Tip(tip, id) },
			func() { fn(actGit.MenuChanges(cr)) })
	}
	switch kind := cr.Change.Kind; kind {
	case git.Unstaged, git.Untracked:
		button(iconUndo, app.CanStage, func(n int) (string, string) {
			switch {
			case n > 0:
				return i18n.Tn("丢弃 %d 项改动…", n), i18n.Tn("丢弃 %d 项改动…（未暂存的 git restore，未跟踪的 git clean，会先问）", n)
			case kind == git.Untracked:
				return i18n.T("删除文件…"), i18n.T("删除文件…（git clean，会先问）")
			}
			return i18n.T("丢弃改动…"), i18n.T("丢弃改动…（git restore，会先问）")
		}, "changes.discard", actGit.DiscardRows)
		button(iconPlus, app.CanStage, func(n int) (string, string) {
			if n > 0 {
				return i18n.Tn("暂存 %d 项", n), i18n.Tn("暂存 %d 项（git add）", n)
			}
			return i18n.T("暂存"), i18n.T("暂存（git add）")
		}, "changes.toggleStage", actGit.StageChanges)
	case git.Staged:
		button(iconMinus, app.CanUnstage, func(n int) (string, string) {
			if n > 0 {
				return i18n.Tn("取消暂存 %d 项", n), i18n.Tn("取消暂存 %d 项（git restore --staged）", n)
			}
			return i18n.T("取消暂存"), i18n.T("取消暂存（git restore --staged）")
		}, "changes.toggleStage", actGit.UnstageChanges)
	}
}

// dirRow 是一个整个未跟踪的目录（git status 折叠成的一项）：箭头、文件夹、“harness/”和上级目录，右边灰字是
// 里面几个文件（还没列到是“…”，超了上限是“2000+ 个文件”）。点它展开 / 收起（不开 Diff）；右键是未跟踪的那套
// （暂存、删除都是整个目录）再加展开 / 收起；指针在上面（或列表有键盘时选中它）右边的个数换成删除 · 暂存两个按钮。
func dirRow(win *app.Window, actApp failActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, lk *listLook, row wui.ListRow, cr app.ChangeRow) {
	r, ch, on := cr.Repo, cr.Change, lk.on(row)
	open := func() bool { return app.PanelOf(r).DirOpen[ch.Path] }
	toggle := func() { actGit.ToggleUntrackedDir(r, ch.Path) }
	hot := rowHot(lk, row)
	row.Element().OnClick(toggle)
	ctxMenu(row.Element(), func(m menu) {
		if rows := actGit.MenuChanges(cr); len(rows) > 1 {
			chosenChangeMenu(win.Proc, actGit, m, rows)
			return
		}
		label := i18n.T("展开")
		if open() {
			label = i18n.T("收起")
		}
		m.Item(label).Do(toggle)
		m.Separator()
		changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, r, ch)
	})
	wui.Row().Style(s.Padding(rowPadY, 8, rowPadY, 12), s.Align(s.Center)).Children(func() {
		chevron(iconRow, open, ch.Path, mutedText(on), toggle)
		wui.Row().Style(s.Padding(0, 0, 0, 2), s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			t := theme()
			col := codeColor(t, ch.Code)
			wui.Box().Style(s.Width(18), s.Height(18), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(func() s.Color {
				if on != nil && on() {
					return t.AccentText.Alpha(0.22)
				}
				return col.Alpha(0.15)
			})).Children(func() {
				wui.Icon(iconFolder).Style(s.FontSize(iconInline), onAccentText(on, col))
			})
			pathLabel(ch, on, sideFont())
			hotActions(hot, func() { stageActions(actGit, cr) }, func() { // 删除 · 暂存，都是整个目录
				wui.Text(read(func() string { return dirCount(r, ch.Path) })).Style(s.FontSize(sideSub), mutedText(on), s.SingleLine(true), s.NoShrink(true))
			})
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

// noteRow 是段里的一行说明：git status 失败时、展开的贮藏在读或是空的。
func noteRow(cr app.ChangeRow, on func() bool) {
	color := s.Palette.TextMuted
	if cr.Repo.Err != nil {
		color = s.Palette.Danger
	}
	left := float32(30)
	if cr.Stash.Hash != "" || cr.InDir != "" { // 展开的贮藏、未跟踪目录下面：和里面的文件一样缩进
		left = 44
	}
	wui.Row().Style(s.Padding(4, 8, 6, left)).Children(func() {
		wui.Text(cr.Title).Style(s.FontSize(sideSub), onAccentText(on, color), s.MinWidth(0))
	})
}
