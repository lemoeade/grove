package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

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
	none  emptySide

	lk    *listLook
	press gitPress
	one   *wui.Memo[bool] // 工作区只有一个仓库：没有段头，各行往左一层
}

// from 是一行离 Git 栏的左线 x 远。几个仓库时一段的内容在段头下面，往里一层；只有一个时没有段头，从最外面开始。
func (p *gitPanel) from(x float32) s.Attr {
	return s.Dynamic(func() s.Attr {
		if p.one.Get() {
			return s.PaddingLeft(treeIndent(0) + x)
		}
		return s.PaddingLeft(treeIndent(1) + x)
	})
}

// 分组标题的三角在 0；下面一行的图标（变更、贮藏的三角、工作树的状态）对着标题的字，再往里一层的文件对着这一行的字。
const (
	gitRowX  = sideCell
	gitNestX = 2 * sideCell
)

// view 是侧栏的 Git 模式：工作区里所有仓库同时列出，一个仓库一段。段头是仓库名、分支、
// 收起时的改动数，滚动时贴在顶上；段头下面是横幅、工作树组头（设置里开了"在 Git 栏显示工作树"才有，
// 默认收着），接着是这个仓库的提交框，再按冲突 / 已暂存 / 改动（含未跟踪）分组，最后是贮藏组头（设置里开了
// "在 Git 栏显示贮藏"才有，默认收着）；每组点标题收起。点一项在主区的预览 Diff 标签里看（当前仓库切到它），双击 / 回车固定。
func (p *gitPanel) view() {
	p.one = read(func() bool { return p.wsp.OneRepo() != nil })
	when(func() bool { return len(p.wsp.Repos) == 0 }, p.none.view, func() {
		wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			oneRepoBad(p.wsp)
			onBeat(p.git.SyncWtAuto)
			onBeat(p.git.SyncStashPeek)
			p.gitList()
		})
	})
}

// oneRepoBad 是只有一个仓库时它的状态读不出来的那一条，文件页、Git 页都在列表上面：几个仓库时写在它自己那一行、段头上。
func oneRepoBad(wsp *app.Workspace) {
	remake(func() string {
		if r := wsp.OneRepo(); r != nil && r.Err != nil && !showReading(r) {
			return r.Err.Error()
		}
		return ""
	}, func(why string) {
		if why != "" {
			noticeBar(barBad, iconAlert, why, nil)
		}
	})
}

// pageTools 是 Git 页的按钮：几个仓库时有收起 / 展开所有仓库、全部拉取（有东西可拉才有）、全部抓取；刷新一直有。
// 只有一个仓库时拉取和推送标题栏上有。
func (p *gitPanel) pageTools() []pageTool {
	has := func() bool { return len(p.wsp.Repos) > 0 }
	many := func() bool { return has() && p.wsp.OneRepo() == nil }
	return []pageTool{
		{icon: iconCollapseAll, name: i18n.T("收起所有仓库"), show: func() bool { return many() && p.git.AllGitOpen() }, run: func() { p.git.SetAllGitOpen(false) }},
		{icon: iconExpandAll, name: i18n.T("展开所有仓库"), show: func() bool { return many() && !p.git.AllGitOpen() }, run: func() { p.git.SetAllGitOpen(true) }},
		{icon: iconPull, name: i18n.T("全部拉取"), id: "git.pullAll", show: func() bool { return many() && p.wsp.TotalBehind() > 0 }, tip: func() string {
			return i18n.Tf("全部拉取：每个有上游的仓库 git %s，一个跑完再下一个", strings.Join(app.PullArgs(p.win.Settings().PullMode), " "))
		}, run: func() { p.app.Exec("git.pullAll") }},
		{icon: iconFetch, name: i18n.T("全部抓取"), id: "git.fetchAll", show: many, tip: func() string {
			return i18n.T("全部抓取：每个仓库 git fetch --prune，一个跑完再下一个")
		}, run: func() { p.app.Exec("git.fetchAll") }},
		{icon: iconRefresh, name: app.MenuLabel("git.refresh"), id: "git.refresh", show: has, spin: func() bool { return anyReading(p.wsp) },
			run: func() { p.app.Exec("git.refresh") }},
	}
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
	lk, list := sideList(p.win.Settings(), wsOf(p.win, p.wsp).scroll(app.ListChanges), items, app.ChangeRow.Key, func(lk *listLook, cr app.ChangeRow, row wui.ListRow) {
		p.lk = lk
		p.gitRow(row, cr)
	})
	chosen := p.git.ChangeSelection() // ⌘点、⇧点、⌘A、拖着选多行
	sel := wui.NewSignal(p.git.GitSel())
	list.Header(func(cr app.ChangeRow) bool { return cr.Kind == app.RowRepo }).RowLabel(gitRowLabel).Label(i18n.T("改动列表"))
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
	followCursor(list.Element, sel, p.git.GitSel, act1(func(k app.ChangeKey) { // 用户换了选中；列表按下去就换，行的点击要到松开才报
		p.press.chose = true
		how := app.PickClick
		if p.press.keys {
			how = app.PickKeys
		}
		p.git.PickGitRow(k, how)
		if i := p.git.GitSelRow(); i >= 0 && p.git.GitSel() != k { // 键盘走到分组标题上：应用挪到了能停的下一行
			list.ScrollTo(i, 0)
		}
	}))
	list.OnActivate(func(cr app.ChangeRow) {
		if p.press.keys {
			p.git.PickGitRow(cr.Key(), app.PickEnter)
			return
		}
		p.press.chose = true
		switch {
		case cr.Kind == app.RowWorktree:
			p.wt.OpenWorktree(cr.Wt)
		case cr.Kind == app.RowChange && !cr.Change.Dir, cr.Kind == app.RowStashFile, cr.Kind == app.RowWtFile:
			p.git.PickGitRow(cr.Key(), app.PickPin)
		}
	})
	clearGrab(lk)
	list.Style(s.Dynamic(func() s.Attr {
		if p.one.Get() { // 提交框离页签那一行 8，和文件树的筛选框一样
			return s.Of(s.PaddingTop(6), s.PaddingBottom(blankTail))
		}
		return s.Of(s.PaddingTop(0), s.PaddingBottom(2), s.MarginTop(-hairline)) // 段头顶上有线：贴在最上面的那个和页签那一行的线重在一起
	}))
	ctxMenu(list.Element, func(m menu) { // 只有一个仓库时没有段头，它的菜单在列表空着的地方
		if r := p.wsp.OneRepo(); r != nil {
			p.menus.repoMenu(m, r, false, nil)
		}
	})
	listReqs(p.focus.TakeListReq, app.ListChanges, list)
	takeFocus(list.Element, func() bool { return p.focus.TakeFocus(app.FocusGit) })
	p.keepInList(list.Element, items)
	p.gitKeys(list.Element, func() int { return chosen.PeekLen() })
}

// rowsGone 是行变了以后多久之内，键盘从列表里没了算是跟着没了的行走的：列表到下一帧才拆掉它们。
const rowsGone = 200 * time.Millisecond

// keepInList 把跟着一行没了的键盘留在列表 list 上：提交完一处改动都没有了，提交框那一行带着键盘没了。提交框只是收起来时
// 它自己给收着的那一行（commitRow），点了别处的不动。
func (p *gitPanel) keepInList(list wui.Element, items *wui.Memo[[]app.ChangeRow]) {
	h := hook()
	var changed time.Time
	wui.WatchFunc(items.Get, func(_, _ []app.ChangeRow) { changed = h.c.Now() }, nil)
	wui.Watch(list.FocusWithin, func(in, was bool) {
		if was && !in && h.c.Now().Sub(changed) < rowsGone {
			h.ifLost(p.focus, func() { p.focus.RequestFocus(app.FocusGit) })
		}
	})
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
	listKey(list, 0, wui.KeyLeft, nil, func() { p.git.FoldGitRow(false) })                     // ← → 收起 / 展开这一行
	listKey(list, 0, wui.KeyRight, nil, func() { p.git.FoldGitRow(true) })
	// ⏎ 是列表自己的（OnActivate）；换成别的键时那个键也一样
	if mods, key, ok := app.KeyOf("changes.open"); ok && (mods != 0 || key != wui.KeyEnter) {
		listKey(list, mods, key, nil, func() { p.git.PickGitRow(p.git.GitSel(), app.PickEnter) })
	}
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
		name, _ := app.StashName(cr.Repo, cr.Stash)
		return i18n.Tf("贮藏 %s", name)
	case app.RowWorktree:
		return i18n.Tf("工作树 %s", app.WtTitle(cr.Wt))
	case app.RowWtSummary:
		return i18n.Tf("%s 的摘要", app.WtTitle(cr.Wt))
	case app.RowWtTerm:
		return i18n.Tf("%s 的终端", app.WtTitle(cr.Wt))
	case app.RowOngoing:
		return app.OngoingTitle(cr.Repo)
	}
	return cr.Title
}

// rowHot 是这一行出不出行内按钮：指针在上面，或列表有键盘、它是选中的（键盘用户也看得到能做什么）。
// 右键这一行、指针挪进菜单时 mygo 不报指针离开（菜单关了才报），按钮留着，看得出菜单是哪一行的（TestGroupActionsOnHover）。
func rowHot(row wui.ListRow) func() bool {
	in := wui.NewSignal(false)
	row.Element().OnHover(in.Set)
	return func() bool { return in.Get() || row.Focused() }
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
			p.noteRow(cr, p.lk.on(row))
		case app.RowCommit:
			p.commitRow(r)
		case app.RowStashes:
			p.stashesHeader(row, cr)
		case app.RowStash:
			p.stashRow(row, r, cr.Stash)
		case app.RowStashFile:
			p.stashFileRow(row, cr)
		case app.RowWorktrees:
			p.worktreesHeader(row, r)
		case app.RowWorktree:
			p.worktreeRow(row, r, cr.Wt)
		case app.RowWtSummary:
			p.wtSummaryRow(row, r, cr.Wt)
		case app.RowWtFile:
			p.wtFileRow(row, cr)
		case app.RowWtTerm:
			p.wtTermRow(row, r, cr.Wt)
		case app.RowOngoing:
			p.ongoingRow(r)
		}
	})
}

// groupRow 是段里的分组标题：箭头、组名、条数，点标题收起 / 展开这一组。
// 暂存、取消暂存、丢弃是这一组的动作：指针在这一行上才出来，右键也有。冲突那一组没有：怎么办都在横幅上。
func (p *gitPanel) groupRow(row wui.ListRow, cr app.ChangeRow) {
	r, kind := cr.Repo, cr.Change.Kind
	el := row.Element()
	switch kind {
	case git.Conflict:
		p.groupHeader(el, cr, func() int { return r.Status.Conflicts }, nil)
	case git.Staged:
		hot := rowHot(row)
		p.groupHeader(el, cr, func() int { return r.Status.Staged }, func() {
			hotActions(p.lk, hot, func() {
				rowButton(iconMinus, app.MenuLabel("git.unstageAll"), i18n.T("取消全部暂存（git reset）"), func() { p.ops.UnstageAll(r) })
			}, nil)
		})
	default: // 这一组含未跟踪的文件
		hot := rowHot(row)
		p.groupHeader(el, cr, func() int { return r.Status.Unstaged + r.Status.Untracked }, func() {
			hotActions(p.lk, hot, func() {
				when(func() bool { return r.Status.Unstaged > 0 }, func() { // 全是未跟踪的时没有可丢弃的（git restore . 不动未跟踪的）
					rowButton(iconUndo, app.MenuLabel("git.discardAll"), i18n.T("丢弃所有未暂存改动…（git restore .，未跟踪的文件不动，会先问）"), func() { p.ops.DiscardAll(r) })
				})
				rowButton(iconPlus, i18n.T("暂存所有未暂存的改动"), i18n.T("暂存所有未暂存的改动，含未跟踪的文件（git add -A；有冲突时只暂存这些文件，冲突的不动）"), func() { p.ops.StageUnstaged(r) })
			}, nil)
		})
	}
	ctxMenu(el, func(m menu) { p.groupMenu(m, r, kind) })
}

// groupMenu 是已暂存、改动两组标题的右键菜单：和悬停出来的按钮一样的动作。
func (p *gitPanel) groupMenu(m menu, r *app.Repo, kind git.Kind) {
	if kind == git.Staged {
		cmdItem(m, "git.unstageAll", app.UnstageAllWhy(r)).Do(func() { p.ops.UnstageAll(r) })
		return
	}
	m.Item(i18n.T("暂存所有未暂存的改动")).Do(func() { p.ops.StageUnstaged(r) })
	cmdItem(m, "git.discardAll", app.DiscardAllWhy(r)).Do(func() { p.ops.DiscardAll(r) })
}

// groupHeader 是分组标题的一行（foldHeader），展开与否按 cr.Group 记。
func (p *gitPanel) groupHeader(el wui.Element, cr app.ChangeRow, count func() int, actions func()) {
	r := cr.Repo
	p.foldHeader(el, cr.Title, count, func() bool { return app.PanelOf(r).GroupOpen(cr.Group) }, func() { p.git.ToggleGitGroup(r, cr.Group) }, actions)
}

// foldHeader 是能收起的标题行（分组标题、工作树组头，高 sideHeadH）：箭头、标题、条数，actions 画在右边（可以没有）。
// 点整行（列表的行 el）收起 / 展开。
func (p *gitPanel) foldHeader(el wui.Element, title string, count func() int, open func() bool, toggle, actions func()) {
	t := theme()
	el.OnClick(toggle)
	wui.Row().Style(s.Height(sideHeadH), s.Padding(0, sidePadR, 0, 0), p.from(0), s.Gap(treeGap), s.Align(s.Center), s.Cursor(s.CursorPointer)).Children(func() {
		chevron(iconRow, open, title, s.TextColor(faintIcon(t)), toggle)
		groupTitle(title).Style(s.NoShrink(true))
		wui.Text(read(func() string { return strconv.Itoa(count()) })).Style(s.FontSize(noteFont), s.TextColor(faintInk(t)), oneLine(), s.Shrink(1))
		wui.Spacer()
		if actions != nil {
			actions()
		}
	})
}

// hotActions 是列表 lk 的行尾：hot 时是一排按钮 actions，平时是 idle（可以没有）。行高是定的（treeRowH），按钮出来行不跳。
func hotActions(lk *listLook, hot func() bool, actions, idle func()) {
	if idle == nil {
		idle = func() {}
	}
	wui.Show(hot, func() { rowTools(lk, actions) }, idle)
}

// changeRow 画一项变更：状态字母、文件名、目录；右键是暂存 / 取消暂存 / 丢弃之类。展开的未跟踪目录里的文件多缩进一级，
// 目录写相对那个目录的（harness/sub/b.md 写成 b.md 和灰的 sub）。指针在上面（或列表有键盘时选中它）右边出行内按钮
// （changeActions），名字先省略号截断、按钮贴在最右边。
func (p *gitPanel) changeRow(row wui.ListRow, cr app.ChangeRow) {
	ch, on := cr.Change, p.lk.on(row)
	left, shown := float32(gitRowX), ch
	if cr.InDir != "" {
		left, shown.Path = gitNestX, strings.TrimPrefix(ch.Path, cr.InDir)
	}
	hot := rowHot(row)
	ctxMenu(row.Element(), func(m menu) {
		if rows := p.git.MenuChanges(cr); len(rows) > 1 {
			p.menus.chosenChangeMenu(m, rows)
			return
		}
		p.menus.changeMenu(m, cr.Repo, ch)
	})
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(left), s.Gap(treeGap), s.Align(s.Center)).Children(func() {
		changeLabel(p.win.Settings(), shown, on, bodyFont, changeName(p.win.Settings, ch.Code, on))
		hotActions(p.lk, hot, func() { p.changeActions(cr) }, func() { codeLetter(ch.Code, on) })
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
	if ch.Code != 'D' && !ch.Dir && ch.Sub == "" { // 子模块是个目录，开不成文件（右键能把它添加为仓库）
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
			case cr.Change.SubMoved():
				return i18n.T("更新到父仓库记录的提交…"), i18n.T("更新到父仓库记录的提交…（git submodule update，会先问）")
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

// dirRow 是一个整个未跟踪的目录（git status 折叠成的一项）：箭头（占着图标那一格）、“harness/”和上级目录，右边灰字是
// 里面几个文件（还没列到是“…”，超了上限是“2000+ 个文件”）。点它展开 / 收起（不开 Diff）；右键是未跟踪的那套
// （暂存、删除都是整个目录）再加展开 / 收起；指针在上面（或列表有键盘时选中它）右边的个数换成删除 · 暂存两个按钮。
func (p *gitPanel) dirRow(row wui.ListRow, cr app.ChangeRow) {
	r, ch, on := cr.Repo, cr.Change, p.lk.on(row)
	open := func() bool { return app.PanelOf(r).DirOpen[ch.Path] }
	toggle := func() { p.git.ToggleUntrackedDir(r, ch.Path) }
	hot := rowHot(row)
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
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitRowX), s.Gap(treeGap), s.Align(s.Center)).Children(func() {
		chevron(iconRow, open, ch.Path, mutedText(on), toggle)
		pathLabel(ch, on, bodyFont, changeName(p.win.Settings, ch.Code, on))
		hotActions(p.lk, hot, func() { p.stageActions(cr) }, func() { // 删除 · 暂存，都是整个目录
			wui.Text(read(func() string { return dirCount(r, ch.Path) })).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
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

// noteRow 是段里的一行说明：读取失败时、展开的贮藏在读或是空的。
func (p *gitPanel) noteRow(cr app.ChangeRow, on func() bool) {
	color := s.Palette.TextMuted
	if cr.Repo.Err != nil {
		color = s.Palette.Danger
	}
	left := float32(gitRowX)
	if cr.Stash.Hash != "" || cr.InDir != "" { // 展开的贮藏、未跟踪目录下面：和里面的文件一样缩进
		left = gitNestX
	}
	wui.Row().Style(s.Padding(4, sidePadR, 6, 0), p.from(left)).Children(func() {
		wui.Text(cr.Title).Style(s.FontSize(noteFont), onAccentText(on, color), s.MinWidth(0))
	})
}
