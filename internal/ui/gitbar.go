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
)

// gitPanel 是侧栏的 Git 栏：这几个文件（gitbar、githeader、gitstash、commitbox、worktrees、wtrows）画它的各种行。
type gitPanel struct {
	win   *app.Window
	wsp   *app.Workspace
	app   gitPanelActs
	ed    app.EdMod
	git   app.GitMod
	ops   app.OpsMod
	repos app.ReposMod
	term  app.TermMod
	focus app.WinMod
	wt    app.WtMod
	menus *ctxMenus

	lk    *listLook
	press gitPress
}

// view 是侧栏的 Git 模式：工作区里所有仓库同时列出，一个仓库一段。段头是仓库名、分支、
// 收起时的改动数，滚动时贴在顶上；段头下面是横幅、工作树组头（设置里开了"在 Git 栏显示工作树"才有，
// 默认收着），接着是这个仓库的提交框，再按冲突 / 已暂存 / 改动（含未跟踪）分组，最后是贮藏组头（设置里开了
// "在 Git 栏显示贮藏"才有，默认收着）；每组点标题收起。点一项在主区的预览 Diff 标签里看（当前仓库切到它），双击 / 回车固定。
func (p *gitPanel) view() {
	when(func() bool { return len(p.wsp.Repos) == 0 }, func() {
		noRepos(p.wsp.WsPath, p.wsp.Hidden, p.repos, p.app, p.ops)
	}, func() {
		wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			p.gitHead()
			onBeat(p.git.SyncWtAuto)
			p.gitList()
		})
	})
}

// gitHead 是 Git 栏顶上的一行。几个仓库时是"变更"和总数，收起 / 展开所有仓库、全部拉取（有东西可拉才有）、全部抓取、刷新；
// 只有一个仓库时整栏就是它（headOne）。
func (p *gitPanel) gitHead() {
	remake(p.wsp.OneRepo, func(r *app.Repo) {
		if r != nil {
			p.headOne(r)
		} else {
			p.headAll()
		}
	})
}

// headLook 是 Git 栏顶上那一行的样子。
func headLook() s.Attr {
	return s.Of(s.Padding(0, 8, 2, 14), s.Gap(2), s.Align(s.Center), s.NoShrink(true))
}

// headTitle 是它左边的"变更"。
func headTitle() {
	wui.Text(i18n.T("变更")).Style(s.FontSize(capFont), s.FontWeight(600), s.TextColor(s.Palette.TextMuted))
}

// headOne 是只有一个仓库时栏顶的一行，替它的段头：仓库名、分支、拉取和推送标题栏上有，几个改动各组标题上有，跑着、排着的 git 命令也在
// 标题栏上，这里只剩读不出来时的说明和刷新。右键是仓库菜单。
func (p *gitPanel) headOne(r *app.Repo) {
	row := wui.Row().Style(headLook()).Children(func() {
		headTitle()
		wui.Spacer()
		headStatus(r, func() bool { return true })
		p.refreshButton()
	})
	ctxMenu(row, func(m menu) { p.menus.repoMenu(m, r, false) })
}

// refreshButton 是重新读所有仓库的状态，在读时转圈。
func (p *gitPanel) refreshButton() {
	when(func() bool { return anyReading(p.wsp) }, func() { spinnerIn(toolSize, iconTool) }, func() {
		iconButton(iconRefresh, app.Tip(i18n.T("重新读取所有仓库的 git 状态"), "git.refresh"), func() { p.app.Exec("git.refresh") })
	})
}

func (p *gitPanel) headAll() {
	muted := s.Palette.TextMuted
	wui.Row().Style(headLook()).Children(func() {
		headTitle()
		total := read(p.wsp.TotalChanges)
		wui.Show(func() bool { return total.Get() > 0 }, func() {
			wui.Text(func() string { return strconv.Itoa(total.Get()) }).Style(s.FontSize(capFont), s.TextColor(muted.Alpha(0.7)), s.Margin(0, 0, 0, 4))
		})
		wui.Spacer()
		when(p.git.AllGitOpen, func() {
			iconButton(iconCollapseAll, i18n.T("收起所有仓库"), func() { p.git.SetAllGitOpen(false) })
		}, func() {
			iconButton(iconExpandAll, i18n.T("展开所有仓库"), func() { p.git.SetAllGitOpen(true) })
		})
		behind := read(p.wsp.TotalBehind)
		wui.Show(func() bool { return behind.Get() > 0 }, func() {
			syncButton(iconPull, toolSize, func() string { return i18n.T("全部拉取") }, read(func() string {
				return app.Tip(i18n.Tf("全部拉取：每个有上游的仓库 git %s，一个跑完再下一个", strings.Join(app.PullArgs(p.win.Settings().PullMode), " ")), "git.pullAll")
			}).Get, behind.Get, func() bool { return false }, func() bool { return false }, func() { p.app.Exec("git.pullAll") })
		})
		squareButton(iconFetch, i18n.T("全部抓取"), app.Tip(i18n.T("全部抓取：每个仓库 git fetch --prune，一个跑完再下一个"), "git.fetchAll"),
			toolSize, iconTool, nil, func() { p.app.Exec("git.fetchAll") })
		p.refreshButton()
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
func (p *gitPanel) gitList() {
	items := gitItems(p.git.GitRows)
	_, list := sideList(p.win.Settings(), wsOf(p.win, p.wsp).scroll(app.ListChanges), items, app.ChangeRow.Key, func(lk *listLook, cr app.ChangeRow, row wui.ListRow) {
		p.lk = lk
		p.gitRow(row, cr)
	})
	chosen := p.git.ChangeSelection()     // ⌘点、⇧点、⌘A、拖着选多行
	sel := wui.NewSignal(app.ChangeKey{}) // 应用记的是行号（wsp.Git.Sel），列表按键选
	at := p.app.ListSel(app.ListChanges, nil)
	chosenKey := func() app.ChangeKey {
		if rows := p.git.GitRows(); *at >= 0 && *at < len(rows) {
			return rows[*at].Key()
		}
		return app.ChangeKey{}
	}
	list.Header(func(cr app.ChangeRow) bool { return cr.Kind == app.RowRepo }).RowLabel(gitRowLabel)
	// 右键不改选中：没选中的那行的菜单只对它（MenuChanges）
	list.Select(sel).SelectMany(chosen).DragSelect().MenuKeepsSelection()
	list.ObserveInput(func(ev wui.InputEvent) {
		switch ev.Kind {
		case wui.InputKeyDown:
			p.press.keys = true
		case wui.InputPointerDown:
			p.press = gitPress{}
		}
	})
	list.OnChange(act(func() { // 用户换了选中；列表按下去就换，行的点击要到松开才报
		p.press.chose = true
		k := sel.Peek()
		i := slices.IndexFunc(p.git.GitRows(), func(cr app.ChangeRow) bool { return cr.Key() == k })
		*at = i
		hover := i
		if p.press.keys {
			hover = -1
		}
		p.git.HoverGitRow(hover)
		p.git.OnChangeSelected(false)
		if chosenKey() != k && *at >= 0 { // 键盘走到分组标题上：应用挪到了能停的下一行
			list.ScrollTo(*at, 0)
		}
	}))
	list.OnActivate(func(cr app.ChangeRow) {
		if p.press.keys {
			p.git.EnterGitRow()
			return
		}
		p.press.chose = true
		switch {
		case cr.Kind == app.RowWorktree:
			p.wt.OpenWorktree(cr.Wt)
		case cr.Kind == app.RowChange && !cr.Change.Dir, cr.Kind == app.RowStashFile, cr.Kind == app.RowWtFile:
			p.git.OnChangeSelected(true)
		}
	})
	onBeat(func() {
		if k := chosenKey(); k != sel.Peek() {
			sel.Set(k)
		}
	})
	listReqs(p.focus.TakeListReq, app.ListChanges, list)
	p.gitKeys(list.Element, func() int { return chosen.PeekLen() })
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
func (p *gitPanel) gitKeys(list wui.Element, chosen func() int) {
	listKey(list, 0, wui.KeyEscape, func() bool { return chosen() > 1 }, p.git.ClearGitChosen) // 选了好几行时收回多选
	listKey(list, 0, wui.KeyLeft, nil, func() { p.git.FoldGitDir(false) })                     // ← → 收起 / 展开未跟踪目录
	listKey(list, 0, wui.KeyRight, nil, func() { p.git.FoldGitDir(true) })
	// 空格暂存 / 取消暂存、⌘⌫ 丢弃：作用于选中的变更（多选是全部），和行内按钮一样
	for _, id := range []string{"changes.toggleStage", "changes.discard"} {
		if mods, key, ok := app.KeyOf(id); ok {
			listKey(list, mods, key, nil, func() { p.app.Exec(id) })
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
// 右键这一行、指针挪进菜单时 mygo 不报指针离开（菜单关了才报），按钮留着，看得出菜单是哪一行的（TestGroupActionsOnHover）。
func rowHot(lk *listLook, row wui.ListRow) func() bool {
	in := wui.NewSignal(false)
	row.Element().OnHover(in.Set)
	return func() bool { return in.Get() || row.Selected() && lk.el.Focused() }
}

// gitRow 画 Git 栏的一行。
func (p *gitPanel) gitRow(row wui.ListRow, cr app.ChangeRow) {
	r := cr.Repo
	if cr.Kind == app.RowRepo { // 段头选不中，底色自己铺
		p.repoHeader(row.Element(), r)
		return
	}
	p.lk.row(row, func() {
		switch cr.Kind {
		case app.RowGroup:
			p.groupRow(row, cr)
		case app.RowChange:
			if cr.Change.Dir {
				p.dirRow(row, cr)
			} else {
				p.changeRow(row, cr)
			}
		case app.RowNote:
			noteRow(cr, p.lk.on(row))
		case app.RowCommit:
			p.commitRow(r)
		case app.RowStashes:
			p.groupHeader(row.Element(), cr, func() int { return len(r.Extra.Stashes) }, nil) // 贮藏的组头没有自己的动作
		case app.RowStash:
			p.stashRow(row, r, cr.Stash)
		case app.RowStashFile:
			p.stashFileRow(row.Element(), cr, p.lk.on(row))
		case app.RowWorktrees:
			p.worktreesHeader(row.Element(), r)
		case app.RowWorktree:
			p.worktreeRow(row, r, cr.Wt)
		case app.RowWtSummary:
			p.wtSummaryRow(r, cr.Wt)
		case app.RowWtFile:
			p.wtFileRow(cr.Change, p.lk.on(row))
		case app.RowWtTerm:
			p.wtTermRow(r, cr.Wt)
		case app.RowOngoing:
			p.ongoingRow(r)
		}
	})
}

// groupRow 是段里的分组标题：箭头、组名、条数，点标题收起 / 展开这一组。
// 暂存、取消暂存、丢弃是这一组的动作：指针在这一行上才出来，右键也有；中止合并一直在。
func (p *gitPanel) groupRow(row wui.ListRow, cr app.ChangeRow) {
	r, kind := cr.Repo, cr.Change.Kind
	el := row.Element()
	switch kind {
	case git.Conflict:
		p.groupHeader(el, cr, func() int { return r.Status.Conflicts }, func() {
			remake(func() git.Ongoing { return r.Extra.Ongoing }, func(op git.Ongoing) {
				if op != git.NoOp {
					rowButton(iconCircleX, op.AbortLabel(), i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")),
						func() { p.ops.AbortOngoing(r) })
				}
			})
		})
		return
	case git.Staged:
		hot := rowHot(p.lk, row)
		p.groupHeader(el, cr, func() int { return r.Status.Staged }, func() {
			wui.Show(hot, func() {
				rowButton(iconMinus, i18n.T("全部取消暂存"), i18n.T("全部取消暂存（git reset）"), func() { p.ops.UnstageAll(r) })
			})
		})
	default: // 这一组含未跟踪的文件
		hot := rowHot(p.lk, row)
		p.groupHeader(el, cr, func() int { return r.Status.Unstaged + r.Status.Untracked }, func() {
			wui.Show(hot, func() {
				when(func() bool { return r.Status.Unstaged > 0 }, func() { // 全是未跟踪的时没有可丢弃的（git restore . 不动未跟踪的）
					rowButton(iconUndo, i18n.T("丢弃所有未暂存的改动…"), i18n.T("丢弃所有未暂存的改动…（git restore .，未跟踪的文件不动，会先问）"), func() { p.ops.DiscardAll(r) })
				})
				rowButton(iconPlus, i18n.T("暂存所有未暂存的改动"), i18n.T("暂存所有未暂存的改动，含未跟踪的文件（git add -A；有冲突时只暂存这些文件，冲突的不动）"), func() { p.ops.StageUnstaged(r) })
			})
		})
	}
	ctxMenu(el, func(m menu) { p.groupMenu(m, r, kind) })
}

// groupMenu 是已暂存、改动两组标题的右键菜单：和悬停出来的按钮一样的动作。
func (p *gitPanel) groupMenu(m menu, r *app.Repo, kind git.Kind) {
	if kind == git.Staged {
		whyItem(m, i18n.T("全部取消暂存"), app.UnstageAllWhy(r)).Do(func() { p.ops.UnstageAll(r) })
		return
	}
	m.Item(i18n.T("暂存所有未暂存的改动")).Do(func() { p.ops.StageUnstaged(r) })
	whyItem(m, i18n.T("丢弃所有未暂存的改动…"), app.DiscardAllWhy(r)).Danger().Do(func() { p.ops.DiscardAll(r) })
}

// groupHeader 是分组标题的一行：箭头、mark（颜色点，没有就是空的）、组名、条数，actions 画在右边。点整行收起 / 展开。
func (p *gitPanel) groupHeader(el wui.Element, cr app.ChangeRow, count func() int, actions func()) {
	r := cr.Repo
	foldHeader(el, cr.Title, count, func() bool { return app.PanelOf(r).GroupOpen(cr.Group) }, func() { p.git.ToggleGitGroup(r, cr.Group) }, actions)
}

// foldHeader 是能收起的标题行（分组标题、工作树块头，高 sideHeadH）：箭头、标题、条数，actions 画在右边（可以没有）。
// 点整行（列表的行 el）收起 / 展开。
func foldHeader(el wui.Element, title string, count func() int, open func() bool, toggle, actions func()) {
	muted := s.Palette.TextMuted
	el.OnClick(toggle)
	wui.Row().Style(s.Height(sideHeadH), s.Padding(0, 4, 0, 14), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer)).Children(func() {
		chevron(iconRow, open, title, s.TextColor(muted.Alpha(0.8)), toggle)
		wui.Text(title).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(muted), s.SingleLine(true), s.NoShrink(true))
		wui.Text(read(func() string { return strconv.Itoa(count()) })).Style(s.FontSize(noteFont), s.TextColor(muted.Alpha(0.7)), oneLine(), s.Shrink(1))
		wui.Spacer()
		if actions != nil {
			actions()
		}
	})
}

// hotActions 是行尾：hot 时是按钮 actions，平时是 idle。行高是定的（treeRowH），按钮出来行不跳。
func hotActions(hot func() bool, actions, idle func()) { wui.Show(hot, actions, idle) }

// changeRow 画一项变更：状态字母、文件名、目录；右键是暂存 / 取消暂存 / 丢弃之类。展开的未跟踪目录里的文件多缩进一级，
// 目录写相对那个目录的（harness/sub/b.md 写成 b.md 和灰的 sub）。指针在上面（或列表有键盘时选中它）右边出行内按钮
// （changeActions），名字先省略号截断、按钮贴在最右边。
func (p *gitPanel) changeRow(row wui.ListRow, cr app.ChangeRow) {
	ch, on := cr.Change, p.lk.on(row)
	left, shown := float32(30), ch
	if cr.InDir != "" {
		left, shown.Path = 44, strings.TrimPrefix(ch.Path, cr.InDir)
	}
	hot := rowHot(p.lk, row)
	ctxMenu(row.Element(), func(m menu) {
		if rows := p.git.MenuChanges(cr); len(rows) > 1 {
			p.menus.chosenChangeMenu(m, rows)
			return
		}
		p.menus.changeMenu(m, cr.Repo, ch)
	})
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, 8, 0, left), s.Gap(8), s.Align(s.Center)).Children(func() {
		changeLabel(p.win.Settings(), shown, on, bodyFont)
		hotActions(hot, func() { p.changeActions(cr) }, func() { codeLetter(ch.Code, on) })
	})
}

// changeActions 是变更行右边的行内按钮，从左到右和 VS Code 一样：未暂存的是打开文件（删掉的不出）· 丢弃改动 · 暂存，
// 未跟踪的是打开文件 · 删除文件 · 暂存，已暂存的是打开文件 · 取消暂存，冲突是标记为已解决。指针所在的行在多选里时
// 暂存 / 取消暂存 / 丢弃作用于选中的全部（MenuChanges，同右键菜单），提示里写数量；打开文件只开这一行。丢弃、删除照旧先问。
func (p *gitPanel) changeActions(cr app.ChangeRow) {
	r, ch := cr.Repo, cr.Change
	if ch.Kind == git.Conflict {
		rowButton(iconCheck, i18n.T("标记为已解决"), i18n.T("标记为已解决（git add）"), func() { p.ops.MarkResolvedPath(r, ch.Path) })
		return
	}
	if ch.Code != 'D' && !ch.Dir && ch.Sub == "" { // 子模块是个目录，开不成文件（它在文件树里那一行能添加为仓库）
		rowButton(iconFile, i18n.T("在编辑器中打开"), i18n.T("在编辑器中打开"), func() { p.ed.OpenFile(r, ch.Path, true) })
	}
	p.stageActions(cr)
}

// stageActions 是行内的丢弃 / 删除、暂存、取消暂存按钮（变更行和未跟踪目录行共用），文案同右键菜单，提示带 git 命令和快捷键。
func (p *gitPanel) stageActions(cr app.ChangeRow) {
	// text 给出作用于 n 项时的名字和说明，n 是 0 时只有这一行、不写数
	button := func(ic *wui.SVG, can func(git.Change) bool, text func(n int) (label, tip string), id string, fn func(rows []app.ChangeRow)) {
		n := read(func() int {
			if rows := p.git.MenuChanges(cr); len(rows) > 1 {
				return app.CountChanges(rows, can)
			}
			return 0
		})
		rowButton(ic, func() string { label, _ := text(n.Get()); return label }, func() string { _, tip := text(n.Get()); return app.Tip(tip, id) },
			func() { fn(p.git.MenuChanges(cr)) })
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
		}, "changes.discard", p.git.DiscardRows)
		button(iconPlus, app.CanStage, func(n int) (string, string) {
			if n > 0 {
				return i18n.Tn("暂存 %d 项", n), i18n.Tn("暂存 %d 项（git add）", n)
			}
			return i18n.T("暂存"), i18n.T("暂存（git add）")
		}, "changes.toggleStage", p.git.StageChanges)
	case git.Staged:
		button(iconMinus, app.CanUnstage, func(n int) (string, string) {
			if n > 0 {
				return i18n.Tn("取消暂存 %d 项", n), i18n.Tn("取消暂存 %d 项（git restore --staged）", n)
			}
			return i18n.T("取消暂存"), i18n.T("取消暂存（git restore --staged）")
		}, "changes.toggleStage", p.git.UnstageChanges)
	}
}

// dirRow 是一个整个未跟踪的目录（git status 折叠成的一项）：箭头、文件夹、“harness/”和上级目录，右边灰字是
// 里面几个文件（还没列到是“…”，超了上限是“2000+ 个文件”）。点它展开 / 收起（不开 Diff）；右键是未跟踪的那套
// （暂存、删除都是整个目录）再加展开 / 收起；指针在上面（或列表有键盘时选中它）右边的个数换成删除 · 暂存两个按钮。
func (p *gitPanel) dirRow(row wui.ListRow, cr app.ChangeRow) {
	r, ch, on := cr.Repo, cr.Change, p.lk.on(row)
	open := func() bool { return app.PanelOf(r).DirOpen[ch.Path] }
	toggle := func() { p.git.ToggleUntrackedDir(r, ch.Path) }
	hot := rowHot(p.lk, row)
	row.Element().OnClick(toggle)
	ctxMenu(row.Element(), func(m menu) {
		if rows := p.git.MenuChanges(cr); len(rows) > 1 {
			p.menus.chosenChangeMenu(m, rows)
			return
		}
		m.Item(foldLabel(open())).Do(toggle)
		m.Separator()
		p.menus.changeMenu(m, r, ch)
	})
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, 8, 0, 12), s.Align(s.Center)).Children(func() {
		chevron(iconRow, open, ch.Path, mutedText(on), toggle)
		wui.Row().Style(s.Padding(0, 0, 0, 2), s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			col := codeColor(theme(), ch.Code)
			wui.Box().Style(s.Width(18), s.Height(18), s.Radius(tinyRadius), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), chipBack(on, col.Alpha(0.15))).Children(func() {
				wui.Icon(iconFolder).Style(s.FontSize(iconInline), onAccentText(on, col))
			})
			pathLabel(ch, on, bodyFont)
			hotActions(hot, func() { p.stageActions(cr) }, func() { // 删除 · 暂存，都是整个目录
				wui.Text(read(func() string { return dirCount(r, ch.Path) })).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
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
		wui.Text(cr.Title).Style(s.FontSize(noteFont), onAccentText(on, color), s.MinWidth(0))
	})
}
