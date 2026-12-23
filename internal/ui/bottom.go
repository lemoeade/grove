package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/i18n"
)

// bottomBar 是底栏：当前仓库的终端标签（每个仓库自己一组，切仓库就切过去；没有仓库时是家目录的）、输出（git 操作、>git 命令的日志）
// 和问题（检查命令报的，所有仓库一起，problems.go）。
// 终端标签里可以左右 / 上下分屏；shell 在那一格第一次画出来时才启动（app/terminals.go），格子、回滚都是应用的，这里的元素
// 没了（收起底栏、换标签、换仓库）shell 照跑，再显示时接着画。
// 底栏的标题行直接画在窗口底上（panelCard），内容都铺在编辑器的底色上；两边各一道线，侧栏、右栏的线这样一直画到底。
func bottomBar(a *app.App) {
	repo := read(a.Term().TermRepo) // 没有仓库时是家目录
	// shown 是卡身上画着的：哪一页，终端页上是哪个标签（都关了是 nil）
	type page struct {
		which int
		tab   *app.TermTab
	}
	shown := read(func() page {
		p := page{which: a.W.BottomTab}
		if p.which == app.BottomTerminal {
			p.tab = a.Term().CurTermTab(a.Term().TermRepo())
		}
		return p
	})
	size := look(func() s.Attr {
		switch {
		case a.Win().BottomMaxed(): // 最大化：占掉编辑区那块（ui/view.go 的 center 不画主区和拖条）
			return s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
		case a.W.Shared.Settings.TermDock == "right": // 左边多出来的 grabW 上面盖着拖条；左边的线是编辑器组的
			return s.Of(s.Width(a.W.Lay.TermW+grabW), s.MarginLeft(-grabW), s.BorderWidth(0, 1, 0, 0))
		}
		return s.Height(a.W.Lay.BottomH + grabW) // 多出来的是拖条：一半盖在标题行上，一半盖在编辑器上
	})
	b := &bottomPanel{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), palette: a.Palette(), probs: a.Probs(), term: a.Term(), focus: a.Win()}
	panelCard(func() {
		b.bottomHead(repo)
		onEditor(func() {
			wui.DynamicOn(shown.Get, func(p page) {
				switch r := repo.Peek(); {
				case p.which == app.BottomProblems:
					b.problemsPanel(func() *int { return a.ListSel(app.ListProblems, nil) })
				case p.which == app.BottomOutput:
					b.output(winOf(a.W).out)
				case p.tab == nil:
					noTerminal(func() { a.Term().NewTerminal(a.Term().TermRepo(), "") })
				default:
					(&termView{proc: a.W.Proc, wsp: a.Ws, app: a, term: a.Term(), tree: a.Tree(), focus: a.Win(), r: r, tab: p.tab}).view()
				}
			})
		})
	}, s.NoShrink(true), s.BorderWidth(0, 1), s.BorderColor(lineColor(theme())), size)
}

// onEditor 让 fn 建的东西铺在编辑器的底色上：底栏的问题、输出和终端一个底。
func onEditor(fn func()) {
	bg := editorBg(theme())
	wui.Themed(themeWithBg(theme(), bg)).Style(s.Grow(1), s.MinHeight(0), s.Background(bg)).Children(fn)
}

// bottomPanel 是底栏的标题行要用的：窗口、工作区和各个模块。
type bottomPanel struct {
	win     *app.Window
	wsp     *app.Workspace
	app     bottomHeadActs
	ed      app.EdMod
	git     app.GitMod
	palette app.PaletteMod
	probs   problems.Mod
	term    app.TermMod
	focus   app.WinMod
}

type bottomHeadActs interface {
	execActs
	SetBottomTab(which int)
	Say(msg string)
}

// bottomHead 是底栏的标题行，分三段：左边钉着问题和输出；一道竖线，后面是当前仓库的终端标签（几个仓库时前面用灰字写一次仓库名），
// 多了横向滚动（同编辑器的标签条），新建紧跟着最后一个；右边是按钮。新加的操作先进“更多”（moreMenu），不往外摆。
// 哪一格怎么了（启动失败、已退出）写在那一格里，这里不写。
func (b *bottomPanel) bottomHead(repo *wui.Memo[*app.Repo]) {
	on := func(which int) func() bool { return func() bool { return b.win.BottomTab == which } }
	head := cardHeader().Style(s.Background(s.Transparent), s.Padding(0, headToolR, 0, 0), s.Gap(2)) // 左边 0：第一个标签贴着左边；没有底：最大化、放在右边时标题栏底下那道线从它上面画过去
	width := head.Size()
	under := func(w float32) *wui.Memo[bool] {
		return wui.NewMemo(func() bool { now := width.Get().Width; return now > 0 && now < w })
	}
	short, narrow := under(bottomShort), under(bottomNarrow)
	text := func() bool { return !short.Get() }
	head.Children(func() {
		bottomTab(iconAlert, i18n.T("问题"), text, on(app.BottomProblems), b.problemCount, func() { b.app.SetBottomTab(app.BottomProblems) })
		bottomTab(iconOutput, i18n.T("输出"), text, on(app.BottomOutput), nil, func() { b.app.SetBottomTab(app.BottomOutput) })
		divider()
		wui.DynamicOn(repo.Get, func(r *app.Repo) {
			wui.Show(func() bool { return text() && len(b.wsp.Repos) > 1 }, func() {
				wui.Text(r.Name).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), oneLine(), s.Shrink(1), s.MinWidth(bottomRepoMin), s.MaxWidth(panelTabMaxW), s.Margin(0, 0, textNudge, 8))
			})
			scrollStrip(wsOf(b.win, b.wsp).repo(r).strip, false, func(sc *tabScroller) {
				self := func(tt *app.TermTab) *app.TermTab { return tt }
				wui.For(readList(func() []*app.TermTab { return b.term.TermTabs(r) }), self, func(tt *app.TermTab) {
					when(func() bool { return b.term.TermRenaming(tt) != nil }, func() { renameTab(b.term, r, tt) }, func() { b.termTab(sc, r, tt, narrow.Get) })
				})
			})
			b.newTermButtons(r, narrow.Get)
		})

		maximize := func() { b.app.Exec("view.maximizeBottom") }
		// 双击标题行的空白处（标签和按钮以外）最大化 / 还原底栏
		wui.Row().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).OnPointer(func(ev wui.PointerEvent) {
			if ev.Kind == wui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
				maximize()
			}
		}).Role(wui.RoleNone)
		remake(func() int { return b.win.BottomTab }, func(which int) {
			switch which {
			case app.BottomProblems:
				wui.Show(func() bool { return !narrow.Get() }, func() { b.problemsHeader(text) })
			case app.BottomOutput:
				wui.Show(func() bool { return !narrow.Get() && len(b.win.Output) > 0 }, func() { iconButton(iconTrash, i18n.T("清空输出"), b.git.ClearOutput) })
			default:
				wui.Show(func() bool { return !narrow.Get() }, func() { splitButton(b.term, b.shownTab) })
			}
		})
		menuButton(iconButton(iconMore, i18n.T("更多底栏操作"), func() {}), func(m menu) { b.moreMenu(m, narrow.Peek()) })
		when(narrow.Get, func() {}, func() {
			when(b.focus.BottomMaxed, func() {
				iconButton(iconMinimize, app.Tip(i18n.T("还原底栏"), "view.maximizeBottom"), maximize)
			}, func() {
				iconButton(iconMaximize, app.Tip(i18n.T("最大化底栏"), "view.maximizeBottom"), maximize)
			})
		})
		iconButton(iconClose, app.Tip(i18n.T("关闭底栏"), "view.bottom"), func() { b.app.Exec("view.bottom") })
	})
}

// 底栏比 bottomShort 窄时问题、输出只留图标，仓库名不写，地方让给终端标签；比 bottomNarrow 还窄（终端放在右边，最窄 TermMinW 240）
// 时标签不画图标，右边只剩“更多”和关闭，左右分屏、最大化和问题、输出页的几个进“更多”，新建只留小箭头。
const (
	bottomShort   = 520
	bottomNarrow  = 360
	bottomRepoMin = 40 // 终端标签挤的时候仓库名最多省略到这么宽
)

// shownTab 是底栏上显示着的终端标签和它的仓库；底栏不在终端页、终端标签都关了时标签是 nil。
func (b *bottomPanel) shownTab() (*app.Repo, *app.TermTab) {
	r := b.term.TermRepo()
	if b.win.BottomTab != app.BottomTerminal {
		return r, nil
	}
	return r, b.term.CurTermTab(r)
}

// moreMenu 是底栏的“更多”：终端页上是对着有键盘的那一格的几个操作，最后是底栏自己的（换位置）。narrow 时标题行上放不下的也在这里：
// 问题、输出页的几个，最大化。
func (b *bottomPanel) moreMenu(m menu, narrow bool) {
	switch r, tab := b.shownTab(); {
	case tab != nil:
		paneItems(m, b.term, r, tab, narrow)
	case narrow && b.win.BottomTab == app.BottomProblems:
		b.problemItems(m)
	case narrow && b.win.BottomTab == app.BottomOutput:
		m.Item(i18n.T("清空输出")).Disabled(len(b.win.Output) == 0).Do(b.git.ClearOutput)
	}
	m.Separator()
	if narrow {
		max := i18n.T("最大化底栏")
		if b.focus.BottomMaxed() {
			max = i18n.T("还原底栏")
		}
		shortcut(m.Item(max), "view.maximizeBottom").Do(func() { b.app.Exec("view.maximizeBottom") })
	}
	dock := i18n.T("放到右边")
	if b.win.Settings().TermDock == "right" {
		dock = i18n.T("放回下面")
	}
	shortcut(m.Item(dock), "view.bottomRight").Do(func() { b.app.Exec("view.bottomRight") })
}

// shownTerm 说按钮对着哪个终端标签（和它的仓库）；没有时标签是 nil。
type shownTerm func() (*app.Repo, *app.TermTab)

// paneTools 是编辑器区终端标签卡片头上的按钮：左右分屏，别的在“更多”里。底栏的标题行也是这两样（“更多”里多了底栏自己的）。
func paneTools(term app.TermMod, shown shownTerm) {
	splitButton(term, shown)
	wui.Show(shown.has, func() {
		menuButton(iconButton(iconMore, i18n.T("更多终端操作"), func() {}), func(m menu) {
			if r, tab := shown(); tab != nil {
				paneItems(m, term, r, tab, false)
			}
		})
	})
}

func (shown shownTerm) has() bool { _, tab := shown(); return tab != nil }

// splitButton 把 shown 里有键盘的那一格分成左右两格。
func splitButton(term app.TermMod, shown shownTerm) {
	wui.Show(shown.has, func() {
		iconButton(iconColumns, app.Tip(i18n.T("左右分屏"), "term.splitRight"), func() {
			if r, tab := shown(); tab != nil {
				term.SplitPane(r, tab, tab.Current(), true)
			}
		})
	})
}

// paneItems 是“更多”菜单里对着终端标签 tab 有键盘的那一格的：查找、清屏，分屏、关掉这一格、重新启动。split 时“左右分屏”没有摆在外面，
// 也列上。名字和键照命令表。
func paneItems(m menu, term app.TermMod, r *app.Repo, tab *app.TermTab, split bool) {
	p := tab.Current()
	live := p.Term != nil
	shortcut(m.Item(i18n.T("在终端里查找…")).Disabled(!live), "term.find").Do(func() { term.FindInPane(p) })
	shortcut(m.Item(i18n.T("清屏")).Disabled(!live), "term.clear").Do(func() { term.ClearPane(p) })
	m.Separator()
	if split {
		shortcut(m.Item(i18n.T("左右分屏")), "term.splitRight").Do(func() { term.SplitPane(r, tab, p, true) })
	}
	shortcut(m.Item(i18n.T("上下分屏")), "term.splitDown").Do(func() { term.SplitPane(r, tab, p, false) })
	if tab.Root.Leaf == nil {
		shortcut(m.Item(i18n.T("关闭这一格")), "term.closePane").Do(func() { term.ClosePane(r, tab, p) })
	}
	shortcut(m.Item(i18n.T("重新启动终端")), "term.restart").Do(func() { term.RestartPane(r, p) })
}

// termTab 是标题行里的一个终端标签：点了切过去，双击改名，× 关掉（有命令在跑先问），右键菜单见 termTabMenu；提示里是名字、
// shell 报的标题、目录和格数。底栏在问题、输出页时，点回去是哪个标签底下留一道灰线。分了屏的标签图标是分屏的（格数写在提示里：
// 名字后面写个数分不清是编号还是格数）。narrow 时不画图标。
func (b *bottomPanel) termTab(sc *tabScroller, r *app.Repo, tt *app.TermTab, narrow func() bool) {
	cur := func() bool { return b.term.CurTermTab(r) == tt }
	t, active := theme(), read(func() bool { return b.win.BottomTab == app.BottomTerminal && cur() })
	hover := wui.NewSignal(false)
	at := func(tt *app.TermTab) int { return slices.Index(b.term.TermTabs(r), tt) }
	label := read(func() string { return b.term.Label(tt) })
	el := tooltip(panelTitle(active.Get, cur).Label(label), read(func() string { return b.term.TabTip(r, tt) })).OnHover(hover.Set)
	ctxMenu(el, func(m menu) { termTabMenu(b.term, m, r, tt) })
	drop := stripTab(sc, el, tt, active, at, func(twice bool) {
		if twice {
			b.term.StartRenameTerm(r, tt)
		} else if i := at(tt); i >= 0 {
			b.term.SelectTermTab(r, i)
		}
	}, func(v *app.TermTab) { b.term.MoveTermTab(r, at(v), at(tt)) })
	el.Children(func() {
		dropMark(drop)
		wui.Show(func() bool { return !narrow() }, func() { termIcon(tt) })
		panelTabText(label)
		agentMark(func() app.AgentKind { return b.term.TabAgent(tt) }, nil)
		// × 占着位置，只在当前和悬停的标签上画出来，免得标签宽度跟着鼠标跳。
		live := func() bool { return active.Get() || hover.Get() }
		wui.Box().Style(s.Width(closeSize), s.Height(closeSize), s.Align(s.Center), s.Justify(s.Center), s.Radius(ctlRadius), s.NoShrink(true), s.Dynamic(func() s.Attr {
			if live() {
				return s.Of(s.TextColor(t.TextMuted), s.Cursor(s.CursorPointer), s.Hover(s.Background(gray(t, grayHover))))
			}
			return s.TextColor(s.Transparent)
		})).Label(i18n.T("关闭终端标签")).Tooltip(i18n.T("关闭终端标签")).OnClick(func() { b.term.CloseTermTab(r, tt) }).Children(func() {
			wui.Icon(iconClose).Style(s.FontSize(iconRow))
		})
	})
}

// termIcon 是终端标签名字前面的图标：一格是终端，分了屏是分屏（照最外面那一刀，左右或上下）。
func termIcon(tt *app.TermTab) {
	remake(func() *wui.SVG {
		switch {
		case tt.PaneCount() < 2:
			return iconTerminal
		case tt.Root.Row:
			return iconColumns
		}
		return iconRows
	}, func(ic *wui.SVG) { wui.Icon(ic).Style(s.FontSize(iconRow)) })
}

// renameTab 是改名中的终端标签：字还在原来的位置，框占着 × 的地方，标签一样宽；接着打，框和标签跟着字变宽。
// 回车或点到别处算数，Esc 不改。
func renameTab(tm app.TermMod, r *app.Repo, tt *app.TermTab) {
	e := tm.TermRenaming(tt)
	done := func() { tm.RenameTerm(r, tt, e.Text) }
	text, def := bound(e.Input, nil), tm.DefaultName(tt)
	panelTitle(func() bool { return true }, nil).Children(func() {
		termIcon(tt)
		wui.Box().Style(s.Height(rowToolSize), s.MinWidth(renameMinW), s.MaxWidth(panelTabMaxW)).Children(func() {
			// 看不见的一份，只用来撑宽：右边空出 × 和它前面的空隙
			wui.Text(func() string { return cmp.Or(text.Get(), def) }).Role(wui.RoleNone).
				Style(s.FontSize(noteFont), s.FontWeight(500), oneLine(), s.Padding(0, 6+closeSize, 0, 0), s.TextColor(s.Transparent))
			in := rowField(text).Placeholder(def).
				OnSubmit(func() { done(); tm.FocusTermTab(tt) }).
				OnTextKey(func(k wui.TextKey) bool {
					if k.Key != wui.KeyEscape || k.Mods != 0 {
						return false
					}
					tm.CancelRenameTerm()
					return true
				})
			in.Label(i18n.T("终端标签的名字")).Style(s.FontSize(noteFont), s.FontWeight(500), s.Height(rowToolSize), s.MinHeight(0), s.MinWidth(0), s.Padding(0, renamePad),
				s.Position(s.Absolute), s.Left(-renamePad-1), s.Right(0), s.Top(0)).OnFocus(act1(func(in bool) {
				if !in && tm.TermRenaming(tt) == e { // 点到别处去了
					done()
				}
			})).AutoFocus()
			in.SetTextSelection(0, len([]rune(e.Text)))
		})
	})
}

// renameMinW 是改名的框最窄多少（字删光了也看得见光标、点得到），renamePad 是字离框边多远。
const renameMinW, renamePad = 48, 4

// termTabMenu 是终端标签的右键菜单，次序和格子里的右键菜单（app.TermMod.paneMenu）一样：新建，分屏，标签自己的，输出，最后是会停掉
// shell 的。分屏、开成标签、复制、重新启动都对这个标签里有键盘的那一格；对别的格的在那一格自己的右键菜单里。
func termTabMenu(act app.TermMod, m menu, r *app.Repo, tt *app.TermTab) {
	ts := act.TermTabs(r)
	i, p := slices.Index(ts, tt), tt.Current()
	live := p.Term != nil
	shortcut(m.Item(i18n.T("新建终端")), "term.new").Do(func() { act.NewTerminal(r, "") })
	m.Separator()
	shortcut(m.Item(i18n.T("左右分屏")), "term.splitRight").Do(func() { act.SplitPane(r, tt, p, true) })
	shortcut(m.Item(i18n.T("上下分屏")), "term.splitDown").Do(func() { act.SplitPane(r, tt, p, false) })
	m.Separator()
	m.Item(i18n.T("重命名…")).Do(func() { act.StartRenameTerm(r, tt) })
	m.Item(i18n.T("向左移")).Disabled(i <= 0).Do(func() { act.MoveTermTab(r, i, i-1) })
	m.Item(i18n.T("向右移")).Disabled(i < 0 || i >= len(ts)-1).Do(func() { act.MoveTermTab(r, i, i+1) })
	m.Item(i18n.T("挪到编辑器区")).Do(func() { act.MoveTermToEditor(r, tt) })
	m.Separator()
	shortcut(m.Item(i18n.T("把终端内容开成标签")).Disabled(!live), "term.openText").Do(func() { act.OpenPaneText(r, tt, p) })
	m.Item(i18n.T("复制全部输出")).Disabled(!live).Do(func() { act.CopyPaneOutput(p) })
	m.Separator()
	m.Item(i18n.T("重新启动")).Do(func() { act.RestartPane(r, p) })
	closing := m.Item(i18n.T("关闭终端标签"))
	if tt.PaneCount() == 1 { // ⌘W 关的是一格：分了屏就不是这一项了
		shortcut(closing, "term.closePane")
	}
	closing.Do(func() { act.CloseTermTab(r, tt) })
}

// noTerminal 是换到了一个终端都关掉了的仓库时底栏的样子（关掉最后一个时底栏自己收起，app 的 foldEmpty）。哪个仓库写在标题行上。
func noTerminal(newTerminal func()) {
	emptyNote(iconTerminal, i18n.T("没有打开的终端"), "", faintIcon(theme()), func() {
		pushButton(i18n.T("新建终端"), btnPlain).Tooltip(app.Tip(i18n.T("新建终端"), "term.new")).OnClick(newTerminal)
	})
}

// termView 是仓库 r 的终端标签 tab：底栏和编辑器区都能摆，每次画出来各建一个。
type termView struct {
	proc  *app.Process
	wsp   *app.Workspace
	app   termViewActs
	term  app.TermMod
	tree  app.TreeMod
	focus app.WinMod
	r     *app.Repo
	tab   *app.TermTab
}

type termViewActs interface {
	execActs
	dropTermActs
}

// paneCloseZone 是分屏时指针离一格上边多近才出现它的 ×：终端的留白加头两行字。× 盖着第一行的末尾，看下面的输出时不该出来。
const paneCloseZone = 44

// view 画终端标签 tab 里的一棵分屏树：叶子是一格终端，别的是左右（Row）/ 上下排开的两半，中间一道能拖的线。
// 底栏和编辑器区的终端标签都用它；一个终端同时只能画在一处。
func (v *termView) view() {
	drawSplitNode(v.tab.Root, splitLine, v.pane)
}

// pane 是一格终端：shell 第一次画出来时才启动。分屏时有键盘的那一格顶上一道线（activeLine，压在它上边的分隔线上），键盘不在
// 终端里时是灰的，和编辑器组的当前标签一样：分屏、关闭这些按钮对着的就是它。
//
// 输出不经过这里：终端视图自己攒着、重画变了的几行，整个窗口不跳。
func (v *termView) pane(p *app.TermPane) {
	t := theme()
	wui.Untrack(func() bool { v.term.EnsurePane(v.r, p); return true })
	multi := read(func() bool { return v.tab.Root.Leaf == nil })
	finding := read(func() bool { return p.Term != nil && p.Find.Open })
	live := read(func() bool { return p.Term != nil && !p.Exited })
	exited := read(func() bool { return p.Term != nil && p.Exited })
	current := read(func() bool { return v.tab.Active == p })

	box := wui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
	near, nearZone := nearTop(box, paneCloseZone) // 指针在 × 那一带
	v.paneFocus(box, p)
	over := v.paneDrops(box, p, live, exited)
	box.Children(func() {
		v.paneBody(p)
		wui.Show(exited, func() { v.exitedBar(p) })
		wui.Show(finding, func() { v.find(p) })
		wui.Show(func() bool { return multi.Get() && near.Get() && !finding.Get() }, func() { v.closeButton(p) })
		wui.Show(func() bool { return multi.Get() && current.Get() }, func() {
			wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(-1), s.Left(0), s.Right(0), s.Height(1), s.Dynamic(func() s.Attr {
				if box.FocusWithin() {
					return s.Background(activeLine(t))
				}
				return s.Background(offInk(t))
			}))
		})
		wui.Show(over, func() {
			wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), dropLook(t))
		})
		nearZone()
	})
}

// nearTop 说指针在不在 box 最上面 zone 高的那一带里；zone 是要画在 box 最上层的一层（最后一个孩子），不挡下面的点按。
// 终端自己收走了指针移动（OnPointerMove 只有最里面的那个听得到），外面只知道进没进来，所以借命中测试看位置：它每次都说不在，
// 改信号放到这一下之后。
func nearTop(box wui.Element, zone float32) (*wui.Signal[bool], func()) {
	c, near, last := wui.Current(), wui.NewSignal(false), false
	set := func(in bool) {
		if in != last {
			last = in
			c.Post(func() { near.Set(last) })
		}
	}
	box.OnHover(func(in bool) {
		if !in {
			set(false)
		}
	})
	return near, func() {
		wui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).HitTest(func(_, y float32, r wui.Rect) bool {
			set(y-r.Y < zone)
			return false
		})
	}
}

// paneFocus 告诉应用键盘在 p 这一格（box）里。应用每次跳都先清掉（BeginFrame），所以每次都要再说一遍。应用已经选了别的格、
// 别的标签（分屏、新建、跳到另一格）而这一格还没拆掉、键盘还没交出去时不说，不然又把选中的拉回来；关掉菜单时键盘先回到
// 这一格，菜单里选的新建、分屏要的焦点还排着，也不说。
func (v *termView) paneFocus(box wui.Element, p *app.TermPane) {
	h := hook()
	wui.Watch(box.FocusWithin, func(in, _ bool) {
		if in && v.focus.Focusing().To == app.FocusNone {
			v.term.FocusPane(v.r, p)
		}
		h.changed()
	})
	onBeat(func() {
		if box.FocusWithin() && v.tab.Active == p && (v.tab.InEditor || v.term.CurTermTab(v.r) == v.tab) {
			v.term.FocusPane(v.r, p)
		}
	})
	wui.OnCleanup(h.changed) // 键盘可能跟着这一格没了：再跳一次，应用那边清掉
}

// paneDrops 让 p 这一格（box）接拖来的东西。shell 活着（live）时接文件树的行（贴引号过的绝对路径，app.PastePaths）和别的应用的
// 文字、文件（app.DropOnTerm，访达的文件和文件树的一样单引号写法）；shell 退出了（exited）的只接访达的文件，照窗口的规矩打开
// （不然落到终端视图自己那儿，写进没有 shell 的终端）。返回拖着的停没停在上面，停着时整格一层淡强调色加一圈边。
func (v *termView) paneDrops(box wui.Element, p *app.TermPane, live, exited *wui.Memo[bool]) *wui.Signal[bool] {
	over := wui.NewSignal(false)
	box.OnDrop(scoped2(act2(func(d app.TreeDrag, _ wui.Point) {
		if over.Set(false); live.Peek() {
			v.tree.PastePaths(v.r, p, d)
		}
	})))
	box.OnDragOver(scoped2(func(_ app.TreeDrag, in bool) { over.Set(in && live.Peek()) }))

	drop := scoped1(act1(func(d transfer.Drop) { over.Set(false); v.app.DropOnTerm(v.r, p, d) }))
	wui.WatchFunc(func() transfer.DropOptions {
		switch {
		case live.Get():
			return app.DataDrop
		case exited.Get():
			return app.ExitedDrop
		}
		return transfer.DropOptions{}
	}, func(takes, _ transfer.DropOptions) { box.OnDataDrop(takes, drop) }, nil)
	box.OnDataDragOver(scoped2(func(_ transfer.Offer, in bool) { over.Set(in && live.Peek()) }))
	return over
}

// paneBody 是 p 这一格里的终端；还在连后台进程时转圈，起不来时写原因。
func (v *termView) paneBody(p *app.TermPane) {
	type face struct {
		term       *terminal.Terminal // 重新启动就换一个
		err        string
		connecting bool
	}
	remake(func() face {
		f := face{term: p.Term, connecting: p.Connecting()}
		if p.Err != nil {
			f.err = p.Err.Error()
		}
		return f
	}, func(f face) {
		switch {
		case f.err != "":
			emptyNote(iconAlert, i18n.T("终端启动失败"), f.err, theme().Danger, func() {
				wui.Row().Style(s.Gap(8)).Children(func() {
					pushButton(i18n.T("重新启动"), btnPlain).OnClick(func() { v.term.RestartPane(v.r, p) })
					pushButton(i18n.T("打开设置"), btnPlain).Tooltip(i18n.T("设置里的“终端”：shell 和终端配置")).OnClick(func() { openSettings(v.proc, v.app, termPageName) })
				})
			})
		case f.connecting: // 在连终端后台进程（第一次要先起它）
			loading(i18n.T("启动中…"))
		case f.term != nil:
			takeFocus(terminal.View(f.term).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)), func() bool {
				return v.tab.Active == p && v.wsp.Term.Rename == nil && v.focus.TakeTermFocus(v.tab, v.tab.InEditor)
			})
		}
	})
}

// closeButton 是分屏时指针所在那一格右上角的 ×：关掉这一格（前台有命令在跑先问），别的格占回它的地方。
func (v *termView) closeButton(p *app.TermPane) {
	wui.Box().Style(s.Position(s.Absolute), s.Top(6), s.Right(8), s.Radius(ctlRadius), s.Background(editorBg(theme()))).Children(func() {
		rowButton(iconClose, i18n.T("关闭这一格"), app.Tip(i18n.T("关闭这一格"), "term.closePane"), func() { v.term.ClosePane(v.r, v.tab, p) })
	})
}

// exitedBar 是 shell 出错退出后那一格底下的一条：退出码、重新启动、关闭。终端给它让出位置，最后的输出不会被盖住。
// 后台模式下和终端后台进程的连接断了（会话没了、被别的窗口接走了）时说的是断的原因。
func (v *termView) exitedBar(p *app.TermPane) {
	msg := read(func() string {
		if p.Lost() != "" {
			return p.Lost()
		}
		return i18n.Tf("shell 已退出，退出码 %d", p.ExitCode)
	})
	noticeUnder(barNote, iconTerminal, msg, func() {
		linkAction(i18n.T("重新启动"), i18n.T("重新启动终端"), nil, func() { v.term.RestartPane(v.r, p) })
		linkAction(i18n.T("关闭"), app.Tip(i18n.T("关闭终端"), "term.closePane"), nil, func() { v.term.ClosePane(v.r, v.tab, p) })
	})
}

// find 是一格终端右上角的查找条：敲字就找（屏幕和回看），↩ 往旧的输出找下一个，⇧↩ 上一个，Esc 关掉。
func (v *termView) find(p *app.TermPane) {
	row := floatLook(wui.Row().Style(s.Position(s.Absolute), s.Top(6), s.Right(12), s.Padding(4)), floatPanel)
	on := func(fn func(*terminal.Terminal)) func() {
		return func() {
			if p.Term != nil {
				fn(p.Term)
			}
		}
	}
	in := findBarRow(row, findBarSpec{
		text: bound(p.FindInput, func() { v.term.SearchTerm(p, *p.FindInput()) }), label: i18n.T("在终端里查找"), reverse: true,
		prev: on((*terminal.Terminal).SearchPrevious), next: on((*terminal.Terminal).SearchNext), end: func() { v.term.EndTermFind(p) },
		status: func() findStatus {
			if p.Term == nil {
				return findStatus{}
			}
			st := p.Term.SearchStatus()
			return findStatus{cur: st.Selected, total: st.Total, searching: st.Searching}
		},
		upTip:   app.Tip(i18n.T("查找下一个（更早的输出）"), "term.findNext"),
		downTip: app.Tip(i18n.T("查找上一个"), "term.findPrev"),
	})
	onBeat(func() {
		if v.focus.TakeFocusOn(app.FocusReq{To: app.FocusTermFind, Pane: p}) {
			in.Focus()
			in.SetTextSelection(0, len([]rune(p.Find.Text)))
		}
	})
}

// bottomTab 是底栏标题行里固定的两个标签（问题、输出）：图标、名字；底栏窄得摆不下（text 是假）时不写名字，提示总有。
// n 是名字后面的数（nil 是没有，0 不写），bad 时图标和数是红的。
func bottomTab(ic *wui.SVG, name string, text, on func() bool, n func() (count int, bad bool), choose func()) {
	t := theme()
	type num struct {
		n   int
		bad bool
	}
	count := read(func() num {
		if n == nil {
			return num{}
		}
		c, bad := n()
		return num{c, bad}
	})
	label := read(func() string {
		if c := count.Get().n; c > 0 {
			return name + " " + strconv.Itoa(c)
		}
		return name
	})
	red := look(func() s.Attr {
		if count.Get().bad {
			return s.TextColor(t.Danger)
		}
		return s.Of()
	})
	pad := look(func() s.Attr {
		if text() {
			return s.Padding(0, 12)
		}
		return s.Padding(0, 8)
	})
	tooltip(panelTitle(on, nil).Style(pad).Label(label), label).OnClick(choose).Children(func() {
		wui.Icon(ic).Style(s.FontSize(iconRow), red)
		wui.Show(text, func() { panelTabText(name) })
		wui.Show(func() bool { return count.Get().n > 0 }, func() {
			wui.Text(func() string { return strconv.Itoa(count.Get().n) }).Style(s.FontSize(noteFont), s.FontWeight(500), oneLine(), s.Margin(0, 0, textNudge, 0), red)
		})
	})
}

// problemCount 是“问题”标签上的数：错误 + 警告（提示不算）；有错误时是红的，和状态栏上的一样。
func (b *bottomPanel) problemCount() (int, bool) {
	_, errs, warns := b.probs.ProblemList()
	return errs + warns, errs > 0
}

// output 是输出栏：每条一个时间、仓库、命令（或操作）和它的输出，最新的在最下面。列表跟着末尾（FollowEnd）：
// 开着时新记的一条滚进来；往上翻了就停在那，翻回底下又接着跟。滚到哪记在 scroll 里。
func (b *bottomPanel) output(scroll *wui.ScrollState) {
	logs := func() []app.LogEntry { return b.win.Output }
	when(func() bool { return len(logs()) == 0 }, func() {
		message(iconOutput, i18n.T("还没有输出"), app.KeyHint("git.command", "git 操作和 %s 命令的输出会记在这里", "git 操作和 git 命令的输出会记在这里"))
	}, func() {
		self := func(e app.LogEntry) app.LogEntry { return e } // 带着时刻，没有两条一样的
		lk := newListLook(b.win.Settings())
		lk.scrolls(scroll)
		list := wui.List(readList(logs), self, func(e app.LogEntry, row wui.ListRow) { b.logEntry(lk, e, row.Element()) }).RowLabel(func(e app.LogEntry) string { return e.Title }).FollowEnd()
		list.RowStyle(s.Of(s.Radius(0), s.Hover(s.Background(rowFills(theme()).hover)))).Style(s.Grow(1), s.MinHeight(0), s.Padding(4, 0)).TrackScroll(scroll)
	})
}

// logEntry 是输出栏（列表 lk）的一条，画在行 row 里：时间、仓库（几个仓库时）、命令，下面是它的输出。没做成的只有命令那一行是红的，
// 输出照常读。字能选中复制；指针在上面时右边有个按钮，把命令和输出一起复制。
func (b *bottomPanel) logEntry(lk *listLook, e app.LogEntry, row wui.Element) {
	t := theme()
	title := t.Text
	if e.Failed {
		title = t.Danger
	}
	hot := wui.NewSignal(false)
	row.OnHover(hot.Set)
	wui.Column().Selectable().Style(s.Padding(4, sidePadR, 4, sideTextX)).Children(func() {
		wui.Row().Style(s.Height(rowToolSize), s.Gap(8), s.Align(s.Center)).Children(func() {
			wui.Text(e.Time.Format("15:04:05")).Style(s.Font(mono()), s.FontSize(noteFont), s.TextColor(t.TextMuted), s.NoShrink(true))
			if e.Repo != "" {
				wui.Show(func() bool { return len(b.wsp.Repos) > 1 }, func() {
					wui.Text(e.Repo).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true), s.NoShrink(true))
				})
			}
			wui.Text(e.Title).Style(s.Font(mono()), s.FontSize(noteFont), s.FontWeight(600), s.TextColor(title), oneLine(), s.Shrink(1), s.MinWidth(0))
			wui.Spacer()
			hotActions(lk, hot.Get, func() {
				rowButton(iconCopy, i18n.T("复制命令和输出"), i18n.T("复制命令和输出"), func() {
					b.win.Proc.CopyText(strings.TrimRight(e.Title+"\n"+e.Text, "\n"))
					b.app.Say(i18n.T("已复制命令和输出"))
				})
			}, nil)
		})
		if e.Text != "" {
			wui.Text(e.Text).Style(s.Font(mono()), s.FontSize(noteFont), s.TextColor(t.TextMuted))
		}
	})
}

// newTermButtons 是终端标签后面的「+」和小箭头：「+」用默认的 shell 开一个，⌥点开命令面板的 ">term "；箭头（和「+」的右键）是菜单
// （termMenu）。narrow 时只留箭头，菜单第一项就是新建。
func (b *bottomPanel) newTermButtons(r *app.Repo, narrow func() bool) {
	wui.Show(func() bool { return !narrow() }, func() {
		tip, c := app.Tip(i18n.T("新建终端"), "term.new"), wui.Current()
		ctxMenu(iconButton(iconPlus, tip, func() {
			if c.Modifiers()&wui.Alt != 0 && len(b.win.Settings().Profiles()) > 0 {
				b.palette.OpenPalette(">term ")
			} else {
				b.term.NewTerminal(r, "")
			}
		}), func(m menu) { b.termMenu(m, r) })
	})
	tip := i18n.T("新建和切换终端")
	menuButton(squareButton(iconChevron, tip, tip, rowToolSize, iconInline, nil, func() {}), func(m menu) { b.termMenu(m, r) })
}

// termMenu 是「+」旁边小箭头的菜单：新建（默认的 shell、设置里的每个终端配置）、运行任务，再是这个仓库的全部终端标签，当前的打勾——
// 标签多得滚出去了也能从这里挑。
func (b *bottomPanel) termMenu(m menu, r *app.Repo) {
	shortcut(m.Item(i18n.T("新建终端")), "term.new").Do(func() { b.term.NewTerminal(r, "") })
	for _, p := range b.win.Settings().Profiles() {
		m.Item(p.Name).Do(func() { b.term.NewTerminalProfile(r, "", p.Name) })
	}
	shortcut(m.Item(i18n.T("运行任务…")), "task.run").Do(func() { b.app.Exec("task.run") })
	m.Separator()
	cur := b.term.CurTermTab(r)
	for _, tt := range b.term.TermTabs(r) {
		m.Item(b.term.Label(tt)).Checked(tt == cur).Do(func() {
			if i := slices.Index(b.term.TermTabs(r), tt); i >= 0 {
				b.term.SelectTermTab(r, i)
			}
		})
	}
}
