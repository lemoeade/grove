package ui

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// bottomBar 是底栏：当前仓库的终端标签（每个仓库自己一组，切仓库就切过去；没有仓库时是家目录的）、输出（git 操作、>git 命令的日志）
// 和问题（检查命令报的，所有仓库一起，problems.go）。
// 终端标签里可以左右 / 上下分屏；shell 在那一格第一次画出来时才启动（app/terminals.go），格子、回滚都是应用的，这里的元素
// 没了（收起底栏、换标签、换仓库）shell 照跑，再显示时接着画。
// 底栏是一张卡片，标签条是它的头；分了屏的标签里卡身不铺底、每格自己铺，格与格之间露出 4 pt 的材质缝。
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
		case a.W.Shared.Settings.TermDock == "right":
			return s.Width(a.W.Lay.TermW)
		}
		return s.Height(a.W.Lay.BottomH)
	})
	split := look(func() s.Attr {
		if tab := shown.Get().tab; tab != nil && tab.Root.Leaf == nil {
			return s.Background(s.Transparent)
		}
		return s.Of()
	})
	b := &bottomPanel{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), palette: a.Palette(), probs: a.Probs(), term: a.Term(), focus: a.Win()}
	panelCard(func() {
		b.bottomHead(repo)
		wui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			wui.DynamicOn(shown.Get, func(p page) {
				switch r := repo.Peek(); {
				case p.which == app.BottomProblems:
					problemsPanel(a.W.Settings(), wsOf(a.W, a.Ws), func() *int { return a.ListSel(app.ListProblems, nil) }, a.Probs())
				case p.which == app.BottomOutput:
					output(winOf(a.W).out, func() []app.LogEntry { return a.W.Output })
				case p.tab == nil:
					noTerminal(a.Term().NewTerminal, a.Term().TermRepo)
				default:
					(&termView{wsp: a.Ws, app: a, term: a.Term(), tree: a.Tree(), focus: a.Win(), r: r, tab: p.tab}).view()
				}
			})
		})
	}, s.NoShrink(true), size, split)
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
}

// bottomHead 是底栏的标题行：终端标签多了横向滚动（同编辑器的标签条），标签少时「+」紧跟着最后一个；输出、问题固定在后面，
// 右边的按钮总在。
func (b *bottomPanel) bottomHead(repo *wui.Memo[*app.Repo]) {
	on := func(which int) func() bool { return func() bool { return b.win.BottomTab == which } }
	head := cardHeader().Style(s.Padding(0, 6, 0, 0), s.Gap(2)) // 左边 0：第一个标签贴着卡片左边
	width := head.Size()
	narrow := wui.NewMemo(func() bool { w := width.Get().Width; return w > 0 && w < bottomNarrow })
	head.Children(func() {
		wui.DynamicOn(repo.Get, func(r *app.Repo) {
			scrollStrip(wsOf(b.win, b.wsp).repo(r).strip, false, func() {
				self := func(tt *app.TermTab) *app.TermTab { return tt }
				wui.For(readList(func() []*app.TermTab { return b.term.TermTabs(r) }), self, func(tt *app.TermTab) {
					when(func() bool { return b.term.TermRenaming(tt) != nil }, func() { renameTab(b.term, r, tt) }, func() {
						b.termTab(r, tt, func() bool { return b.win.BottomTab == app.BottomTerminal && b.term.CurTermTab(r) == tt })
					})
				})
			})
			b.newTermButton(r)
		})
		logs := func() int { return len(b.win.Output) }
		bottomTab(iconOutput, on(app.BottomOutput), func() string {
			if n := logs(); n > 0 {
				return i18n.T("输出") + " " + strconv.Itoa(n)
			}
			return i18n.T("输出")
		}, logs, true, func() { b.app.SetBottomTab(app.BottomOutput) })
		bottomTab(iconAlert, on(app.BottomProblems), func() string { return problemsTabLabel(b.probs.ProblemList) }, func() int {
			_, errs, warns := b.probs.ProblemList()
			return errs + warns
		}, false, func() { b.app.SetBottomTab(app.BottomProblems) })

		maximize := func() { b.app.Exec("view.maximizeBottom") }
		// shell 的标题只拿标签和按钮剩下的地方（Basis 0）：长标题（user@host:很长的路径）先省略，标签不让
		// 双击标题行的空白处（标签和按钮以外）最大化 / 还原底栏
		title := read(func() string {
			r, p := b.shownPane()
			if p == nil || p.Title == r.Name {
				return ""
			}
			return p.Title
		})
		wui.Row().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center)).OnPointer(func(ev wui.PointerEvent) {
			if ev.Kind == wui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
				maximize()
			}
		}).Role(wui.RoleNone).Children(func() {
			wui.Show(func() bool { return title.Get() != "" }, func() {
				wui.Text(title).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Margin(0, 0, 0, 6))
			})
		})
		remake(func() int { return b.win.BottomTab }, func(which int) {
			switch which {
			case app.BottomProblems:
				b.problemsHeader()
			case app.BottomOutput:
				when(func() bool { return logs() > 0 }, func() { iconButton(iconTrash, i18n.T("清空输出"), b.git.ClearOutput) })
			default:
				b.paneHead(narrow)
			}
		})
		when(b.focus.BottomMaxed, func() {
			iconButton(iconMinimize, app.Tip(i18n.T("还原底栏"), "view.maximizeBottom"), maximize)
		}, func() {
			iconButton(iconMaximize, app.Tip(i18n.T("最大化底栏"), "view.maximizeBottom"), maximize)
		})
		iconButton(iconClose, app.Tip(i18n.T("关闭底栏"), "view.bottom"), func() { b.app.Exec("view.bottom") })
	})
}

// shownPane 是底栏上有键盘的那一格和它的仓库；底栏不在终端页、终端标签都关了时格是 nil。
func (b *bottomPanel) shownPane() (*app.Repo, *app.TermPane) {
	r := b.term.TermRepo()
	if b.win.BottomTab != app.BottomTerminal {
		return r, nil
	}
	tab := b.term.CurTermTab(r)
	if tab == nil {
		return r, nil
	}
	return r, tab.Active
}

// bottomNarrow 是底栏比这窄时终端那一排按钮收进"更多"（标题行全摆开要 290 左右，终端放在右边最窄 TermMinW 240）。
const bottomNarrow = 360

// paneHead 是标题行上对着有键盘的那一格的：启动失败 / 已退出，查找、分屏、关这一格、重新启动。窄了（终端放在右边、拉到最窄）
// 放不下这一排：收进"更多"，状态也不写（那一格里有退出 / 失败的条）。
func (b *bottomPanel) paneHead(narrow *wui.Memo[bool]) {
	type state struct {
		pane                        *app.TermPane
		failed, exited, live, split bool
		code                        int
	}
	st := read(func() state {
		r, p := b.shownPane()
		if p == nil {
			return state{}
		}
		return state{pane: p, failed: p.Err != nil, exited: p.Exited, code: p.ExitCode, live: p.Term != nil, split: b.term.CurTermTab(r).Root.Leaf == nil}
	})
	type face struct {
		state
		narrow bool
	}
	wui.DynamicOn(func() face { return face{st.Get(), narrow.Get()} }, func(f face) {
		p, t := f.pane, theme()
		switch {
		case p == nil:
			return
		case f.narrow:
		case f.failed:
			chip(iconAlert, i18n.T("启动失败"), t.Danger, t.Danger.Alpha(0.12))
		case f.exited:
			chip(nil, i18n.Tf("已退出 %d", f.code), t.TextMuted, t.Text.Alpha(0.06))
		}
		r := b.term.TermRepo()
		var acts []paneAct
		if f.live {
			acts = append(acts, paneAct{iconSearch, i18n.T("在终端里查找…"), "term.find", func() { b.term.FocusPane(r, p); b.term.FindInTerm() }})
		}
		acts = append(acts,
			paneAct{iconColumns, i18n.T("左右分屏"), "term.splitRight", func() { b.term.SplitTerm(r, true) }},
			paneAct{iconRows, i18n.T("上下分屏"), "term.splitDown", func() { b.term.SplitTerm(r, false) }})
		if f.split {
			acts = append(acts, paneAct{iconPaneClose, i18n.T("关闭有键盘的那一格分屏"), "term.closePane", func() { b.term.ClosePane(r, b.term.CurTermTab(r), p) }})
		}
		paneActs(append(acts, paneAct{iconRefresh, i18n.T("重新启动终端"), "", func() { b.term.RestartPane(r, p) }}), f.narrow)
	})
}

// paneAct 是底栏标题行上终端那一格的一个操作：图标、名字、命令 ID（提示和菜单里写快捷键；没有为空）。
type paneAct struct {
	icon  *wui.SVG
	label string
	cmd   string
	run   func()
}

// paneActs 把终端那一格的操作摆成一排按钮；narrow 时收进一个"更多"按钮的菜单。
func paneActs(acts []paneAct, narrow bool) {
	if !narrow {
		for _, x := range acts {
			tip := x.label
			if x.cmd != "" {
				tip = app.Tip(x.label, x.cmd)
			}
			iconButton(x.icon, tip, x.run)
		}
		return
	}
	menuButton(iconButton(iconMore, i18n.T("终端操作：查找、分屏、重新启动"), func() {}), func(m menu) {
		for _, x := range acts {
			shortcut(m.Item(x.label), x.cmd).Do(x.run)
		}
	})
}

// termTab 是标题行里的一个终端标签：点了切过去，双击改名，× 关掉（有命令在跑先问），右键有改名、挪位置、关闭。
// 分了屏的标签名字后面写格数。
func (b *bottomPanel) termTab(r *app.Repo, tt *app.TermTab, on func() bool) {
	t, active := theme(), read(on)
	hover, dragging := wui.NewSignal(false), wui.NewSignal(false)
	over := wui.NewSignal[*app.TermTab](nil) // 拖着停在这个标签上的
	at := func(tt *app.TermTab) int { return slices.Index(b.term.TermTabs(r), tt) }
	label := read(func() string { return app.TermLabel(r, tt) })
	el := panelTitle(active.Get).Label(label).Tooltip(i18n.T("双击改名")).OnHover(hover.Set)
	el.Style(s.Opacity(func() float32 {
		if dragging.Get() {
			return 0.5
		}
		return 1
	}))
	double := false
	el.OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			double = ev.Clicks == 2
		}
	})
	el.OnClick(func() {
		if double {
			b.term.StartRenameTerm(r, tt)
		} else if i := at(tt); i >= 0 {
			b.term.SelectTermTab(r, i)
		}
	})
	ctxMenu(el, func(m menu) { termTabMenu(b.term, m, r, tt) })
	wui.Watch(active.Get, func(on, _ bool) { // 换了当前终端标签：滚到看得见（同编辑器组的标签条）
		if on {
			el.ScrollIntoView(wui.ScrollIntoViewOptions{NearestContainer: true})
		}
	})
	if active.Peek() {
		el.ScrollIntoView(wui.ScrollIntoViewOptions{NearestContainer: true})
	}
	// 拖标签换位置（只在这个仓库的终端标签之间）
	dragFrom(el, func() any { return tt }, dragging.Set)
	el.OnDragOver(func(v *app.TermTab, in bool) {
		if !in {
			v = nil
		}
		over.Set(v)
	})
	el.OnDrop(scoped2(act2(func(v *app.TermTab, _ wui.Point) {
		if v != tt {
			b.term.MoveTermTab(r, at(v), at(tt))
		}
	})))
	el.Children(func() {
		wui.DynamicOn(over.Get, func(v *app.TermTab) {
			if j := at(v); v != tt && j >= 0 {
				dropMark(j > at(tt))
			}
		})
		wui.Icon(iconTerminal).Style(s.FontSize(iconRow))
		repoDot(b.wsp.Repos, r, nil)
		agentMark(func() app.AgentKind { return b.term.TabAgent(tt) })
		panelTabText(label)
		remake(tt.PaneCount, func(n int) {
			if n > 1 {
				wui.Text(strconv.Itoa(n)).Style(s.FontSize(10), s.TextColor(t.TextMuted), s.SingleLine(true), s.Padding(0, 4), s.Radius(999), s.Background(quietFill(t))).
					Tooltip(i18n.Tf("分成 %d 格", n))
			}
		})
		// × 占着位置，只在当前和悬停的标签上画出来，免得标签宽度跟着鼠标跳。
		live := func() bool { return active.Get() || hover.Get() }
		wui.Box().Style(s.Width(closeSize), s.Height(closeSize), s.Align(s.Center), s.Justify(s.Center), s.Radius(ctlRadius), s.NoShrink(true), s.Dynamic(func() s.Attr {
			if live() {
				return s.Of(s.TextColor(t.TextMuted), s.Cursor(s.CursorPointer), s.Hover(s.Background(toolFill(t, 0.06))))
			}
			return s.TextColor(s.Transparent)
		})).Label(i18n.T("关闭终端标签")).Tooltip(i18n.T("关闭终端标签")).OnClick(func() { b.term.CloseTermTab(r, tt) }).Children(func() {
			wui.Icon(iconClose).Style(s.FontSize(iconRow))
		})
	})
}

// renameTab 是改名中的终端标签：回车或点到别处算数，Esc 不改。
func renameTab(tm app.TermMod, r *app.Repo, tt *app.TermTab) {
	e := tm.TermRenaming(tt)
	done := func() { tm.RenameTerm(r, tt, e.Text) }
	panelTitle(func() bool { return true }).Style(s.Padding(0, 6)).Children(func() {
		wui.Icon(iconTerminal).Style(s.FontSize(iconRow), s.TextColor(theme().Text))
		in := wui.TextInput(bound(e.Input, nil)).Placeholder(app.TermLabel(r, &app.TermTab{Num: tt.Num})).
			OnSubmit(func() { done(); tm.FocusTermTab(tt) }).
			OnTextKey(func(k wui.TextKey) bool {
				if k.Key != wui.KeyEscape || k.Mods != 0 {
					return false
				}
				tm.CancelRenameTerm()
				return true
			})
		in.Label(i18n.T("终端标签的名字")).Style(s.FontSize(barFont), s.Width(140)).OnFocus(act1(func(in bool) {
			if !in && tm.TermRenaming(tt) == e { // 点到别处去了
				done()
			}
		})).AutoFocus()
		in.SetTextSelection(0, len([]rune(e.Text)))
	})
}

// termTabMenu 是终端标签的右键菜单。
func termTabMenu(act app.TermMod, m menu, r *app.Repo, tt *app.TermTab) {
	ts := act.TermTabs(r)
	i := slices.Index(ts, tt)
	m.Item(i18n.T("重命名…")).Do(func() { act.StartRenameTerm(r, tt) })
	m.Separator()
	m.Item(i18n.T("向左移")).Disabled(i <= 0).Do(func() { act.MoveTermTab(r, i, i-1) })
	m.Item(i18n.T("向右移")).Disabled(i < 0 || i >= len(ts)-1).Do(func() { act.MoveTermTab(r, i, i+1) })
	m.Separator()
	// 开成标签、复制全部都对这个标签里有键盘的那一格（格自己的右键菜单是终端插件的，加不进东西）
	p := tt.Current()
	m.Item(i18n.T("把终端内容开成标签")).Disabled(p.Term == nil).Do(func() { act.OpenPaneText(r, tt, p) })
	m.Item(i18n.T("复制全部输出")).Disabled(p.Term == nil).Do(func() { act.CopyPaneOutput(p) })
	m.Separator()
	m.Item(i18n.T("挪到编辑器区")).Do(func() { act.MoveTermToEditor(r, tt) })
	m.Item(i18n.T("关闭终端标签")).Do(func() { act.CloseTermTab(r, tt) })
}

// noTerminal 是仓库的终端标签都关了时底栏的样子。
func noTerminal(newTerminal func(r *app.Repo, dir string), repo func() *app.Repo) {
	t := theme()
	wui.Column().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
		wui.Icon(iconTerminal).Style(s.FontSize(iconEmpty), s.TextColor(t.TextMuted.Alpha(0.8)))
		wui.Text(read(func() string { return i18n.Tf("%s 没有打开的终端", repo().Name) })).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(t.Text))
		wui.Button(i18n.T("新建终端")).Tooltip(app.Tip(i18n.T("新建终端"), "term.new")).OnClick(func() { newTerminal(repo(), "") })
	})
}

// termView 是仓库 r 的终端标签 tab：底栏和编辑器区都能摆，每次画出来各建一个。
type termView struct {
	wsp   *app.Workspace
	app   dropTermActs
	term  app.TermMod
	tree  app.TreeMod
	focus app.WinMod
	r     *app.Repo
	tab   *app.TermTab
}

// view 画终端标签 tab 里的一棵分屏树：叶子是一格终端，别的是左右（Row）/ 上下排开的两半，中间一条能拖的缝。
// 底栏和编辑器区的终端标签都用它；一个终端同时只能画在一处。
func (v *termView) view() {
	drawSplitNode(v.tab.Root, func(p *app.TermPane) {
		v.pane(p)
	})
}

// pane 是一格终端：shell 第一次画出来时才启动。分屏时每格自己铺卡片的底，有键盘的一格顶上一条强调色。
// shell 活着时接文件树拖来的行（app.PastePaths）和别的应用拖来的文字、文件（app.DropOnTerm，访达的文件和文件树的一样
// 单引号写法），拖着停在上面整格一层淡强调色加一圈边；shell 退出了的格子只接访达拖来的文件，照窗口的规矩打开（不然落到
// 终端视图自己那儿，写进没有 shell 的终端）。
//
// 输出不经过这里：终端视图自己攒着、重画变了的几行，整个窗口不跳。
func (v *termView) pane(p *app.TermPane) {
	h, t := hook(), theme()
	wui.Untrack(func() bool { v.term.EnsurePane(v.r, p); return true })
	multi := read(func() bool { return v.tab.Root.Leaf == nil })
	active := read(func() bool { return v.tab.Active == p })
	finding := read(func() bool { return p.Term != nil && p.Find.Open })
	live := read(func() bool { return p.Term != nil && !p.Exited })
	exited := read(func() bool { return p.Term != nil && p.Exited })
	hover, over := wui.NewSignal(false), wui.NewSignal(false)

	box := wui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(0), s.Dynamic(func() s.Attr {
		if multi.Get() {
			return s.Background(t.Background)
		}
		return s.Of()
	})).OnHover(hover.Set)

	// 键盘在这一格里：应用每次跳都先清掉（BeginFrame），所以每次都要再说一遍。应用已经选了别的格、别的标签（分屏、新建、
	// 跳到另一格）而这一格还没拆掉、键盘还没交出去时不说，不然又把选中的拉回来；关掉菜单时键盘先回到这一格，
	// 菜单里选的新建、分屏要的焦点还排着，也不说
	wui.Watch(box.FocusWithin, func(in, _ bool) {
		if in && v.focus.Focusing().To == app.FocusNone {
			v.term.FocusPane(v.r, p)
		}
		h.changed()
	})
	onBeat(func() {
		if box.FocusWithin() && v.tab.Active == p && (v.tab.InEditor || v.term.CurTermTab(v.r) == v.tab) {
			kind := v.term.PaneAgent(p)
			if v.term.FocusPane(v.r, p); kind != v.term.PaneAgent(p) { // 看过了就不再"在等你"
				h.changed()
			}
		}
	})
	wui.OnCleanup(h.changed) // 键盘可能跟着这一格没了：再跳一次，应用那边清掉

	// 文件树的行拖到这一格：贴引号过的绝对路径；shell 没了不接
	box.OnDrop(scoped2(act2(func(d app.TreeDrag, _ wui.Point) {
		if over.Set(false); live.Peek() {
			v.tree.PastePaths(v.r, p, d)
		}
	})))
	box.OnDragOver(scoped2(func(_ app.TreeDrag, in bool) { over.Set(in && live.Peek()) }))
	takes := func(l, x bool) transfer.DropOptions {
		switch {
		case l:
			return app.DataDrop
		case x:
			return app.ExitedDrop
		}
		return transfer.DropOptions{}
	}
	drop := scoped1(act1(func(d transfer.Drop) { over.Set(false); v.app.DropOnTerm(v.r, p, d) }))
	box.OnDataDrop(takes(live.Peek(), exited.Peek()), drop)
	wui.Watch(func() [2]bool { return [2]bool{live.Get(), exited.Get()} }, func(on, _ [2]bool) { box.OnDataDrop(takes(on[0], on[1]), drop) })
	box.OnDataDragOver(scoped2(func(_ transfer.Offer, in bool) { over.Set(in && live.Peek()) }))

	type face struct {
		term       *terminal.Terminal // 重新启动就换一个
		err        string
		connecting bool
	}
	box.Children(func() {
		remake(func() face {
			f := face{term: p.Term, connecting: p.Connecting()}
			if p.Err != nil {
				f.err = p.Err.Error()
			}
			return f
		}, func(f face) {
			switch {
			case f.err != "":
				message(iconAlert, i18n.T("终端启动失败"), f.err, t.Danger)
			case f.connecting: // 在连终端后台进程（第一次要先起它）
				wui.Row().Style(s.Padding(12, 14), s.Gap(8), s.Align(s.Center)).Children(func() {
					wui.Spinner()
					wui.Text(i18n.T("启动中…")).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted))
				})
			case f.term != nil:
				takeFocus(terminal.View(f.term).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)), func() bool {
					return v.tab.Active == p && !p.Find.Open && v.wsp.Term.Rename == nil && v.focus.TakeTermFocus(v.tab, v.tab.InEditor)
				})
			}
		})
		wui.Show(exited, func() { exitedBar(v.term.ClosePane, v.term.RestartPane, v.r, v.tab, p) })
		wui.Show(finding, func() { termFind(v.term.EndTermFind, v.term.SearchTerm, v.focus.TakeFocusOn, p) })
		wui.Show(func() bool { return multi.Get() && active.Get() }, focusBar)
		wui.Show(func() bool { return multi.Get() && hover.Get() && !finding.Get() }, func() { paneClose(v.term.ClosePane, v.r, v.tab, p) })
		wui.Show(over, func() {
			wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Background(t.Accent.Alpha(0.08)), s.BorderWidth(2), s.BorderColor(t.Accent.Alpha(0.6)))
		})
	})
}

// paneClose 是分屏时指针所在那一格右上角的 ×：关掉这一格（前台有命令在跑先问），别的格占回它的地方。
func paneClose(closePane func(r *app.Repo, tab *app.TermTab, p *app.TermPane), r *app.Repo, tab *app.TermTab, p *app.TermPane) {
	wui.Box().Style(s.Position(s.Absolute), s.Top(5), s.Right(5), s.Padding(1), s.Radius(7), s.Background(s.Palette.Background),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), shadowLow()).Children(func() {
		rowButton(iconClose, i18n.T("关闭这一格分屏"), app.Tip(i18n.T("关闭这一格分屏"), "term.closePane"), func() { closePane(r, tab, p) })
	})
}

// exitedBar 是 shell 退出后压在那一格底部的一条：退出码、重新启动、关闭。回看里的输出还在上面。
// 后台模式下和终端后台进程的连接断了（会话没了、被别的窗口接走了）时说的是断的原因；
// shell 退出了而会话还在后台进程里时补一句，重新启动是关掉它开一个新的。
func exitedBar(closePane func(r *app.Repo, tab *app.TermTab, p *app.TermPane), restartPane func(r *app.Repo, p *app.TermPane), r *app.Repo, tab *app.TermTab, p *app.TermPane) {
	msg := read(func() string {
		switch {
		case p.Lost() != "":
			return p.Lost()
		case p.Daemon():
			return i18n.Tf("shell 已退出，退出码 %d；会话还在后台进程里，重新启动会换一个", p.ExitCode)
		}
		return i18n.Tf("shell 已退出，退出码 %d", p.ExitCode)
	})
	wui.Row().Style(s.Position(s.Absolute), s.Left(8), s.Right(8), s.Bottom(8), s.Padding(6, 6, 6, 10), s.Gap(4), s.Align(s.Center), s.Radius(8),
		s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), shadowFloat()).Children(func() {
		wui.Icon(iconTerminal).Style(s.FontSize(iconRow), s.TextColor(s.Palette.TextMuted))
		wui.Text(msg).Style(s.FontSize(noteFont), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0)).Tooltip(msg)
		gap()
		iconAction(iconRefresh, i18n.T("重新启动"), i18n.T("重新启动终端"), nil, s.Color{}, func() { restartPane(r, p) })
		iconAction(iconClose, i18n.T("关闭"), i18n.T("关闭终端"), nil, s.Color{}, func() { closePane(r, tab, p) })
	})
}

// termFind 是一格终端右上角的查找条：敲字就找（屏幕和回看），↩ 往旧的输出找下一个，⇧↩ 上一个，Esc 关掉。
func termFind(endTermFind func(p *app.TermPane), searchTerm func(p *app.TermPane, text string), takeFocusOn func(r app.FocusReq) bool, p *app.TermPane) {
	row := wui.Row().Style(s.Position(s.Absolute), s.Top(6), s.Right(10), s.Height(32), s.Padding(0, 4, 0, 10), s.Radius(8),
		s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), shadowFloat())
	on := func(fn func(*terminal.Terminal)) func() {
		return func() {
			if p.Term != nil {
				fn(p.Term)
			}
		}
	}
	in := findBarRow(row, findBarSpec{
		text: bound(p.FindInput, func() { searchTerm(p, *p.FindInput()) }), label: i18n.T("在终端里查找"), reverse: true,
		prev: on((*terminal.Terminal).SearchPrevious), next: on((*terminal.Terminal).SearchNext), end: func() { endTermFind(p) },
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
		if takeFocusOn(app.FocusReq{To: app.FocusTermFind, Pane: p}) {
			in.Focus()
			in.SetTextSelection(0, len([]rune(p.Find.Text)))
		}
	})
}

// bottomTab 是底栏标题行里的一个只有图标的紧凑标签（输出、问题）：有条数时图标后面跟着数字。读屏名和提示是
// "输出 3" / "问题 2" 这样的全名。left：前面是「+」，左边也画一条分隔线。
func bottomTab(ic *wui.SVG, on func() bool, label func() string, count func() int, left bool, choose func()) {
	name, n := read(label), read(count)
	b := panelTitle(read(on).Get).Style(s.Padding(0, 10), s.Gap(4)).Label(name)
	if left && !vscode() {
		b.Style(s.BorderWidth(0, 1, 0, 1))
	}
	tooltip(b, name).OnClick(choose).Children(func() {
		wui.Icon(ic).Style(s.FontSize(iconRow))
		wui.Show(func() bool { return n.Get() > 0 }, func() {
			wui.Text(func() string { return strconv.Itoa(n.Get()) }).Style(s.FontSize(barFont), s.FontWeight(500), s.SingleLine(true), s.FontFeatures("tnum"), s.Margin(0, 0, textNudge, 0))
		})
	})
}

// output 是输出栏：每条一个时间、仓库、命令（或操作）和它的输出，最新的在最下面。滚到哪记在 scroll 里。
func output(scroll *wui.ScrollState, logs func() []app.LogEntry) {
	when(func() bool { return len(logs()) == 0 }, func() {
		message(iconOutput, i18n.T("还没有输出"), app.KeyHint("git.command", "git 操作和 %s 命令的输出会记在这里", "git 操作和 git 命令的输出会记在这里"), s.Palette.TextMuted)
	}, func() {
		self := func(e app.LogEntry) app.LogEntry { return e } // 带着时刻，没有两条一样的
		list := wui.List(readList(logs), self, func(e app.LogEntry, _ wui.ListRow) { logEntry(e) }).RowLabel(func(e app.LogEntry) string { return e.Title })
		list.Style(s.Grow(1), s.MinHeight(0), s.Padding(4)).TrackScroll(scroll)
	})
}

// logEntry 是输出栏的一条，字能选中复制。
func logEntry(e app.LogEntry) {
	t := theme()
	title, body := t.Text, t.TextMuted
	if e.Failed {
		title, body = t.Danger, t.Danger.Alpha(0.85)
	}
	wui.Column().Selectable().Style(s.Padding(4, 8), s.Gap(2)).Children(func() {
		wui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			wui.Text(e.Time.Format("15:04:05")).Style(s.Font(mono()), s.FontSize(10.5), s.TextColor(t.TextMuted), s.NoShrink(true))
			if e.Repo != "" {
				wui.Text(e.Repo).Style(s.FontSize(10.5), s.TextColor(t.TextMuted), s.SingleLine(true), s.NoShrink(true))
			}
			wui.Text(e.Title).Style(s.Font(mono()), s.FontSize(11.5), s.FontWeight(600), s.TextColor(title), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		})
		if e.Text != "" {
			wui.Text(e.Text).Style(s.Font(mono()), s.FontSize(11), s.TextColor(body))
		}
	})
}

// newTermButton 是终端标签后面的「+」：点了用默认的 shell 开一个；右键是菜单（默认 + 每个终端配置），
// ⌥点开命令面板的 ">term "。
func (b *bottomPanel) newTermButton(r *app.Repo) {
	label := app.Tip(i18n.T("新建终端"), "term.new")
	tip := read(func() string {
		if len(b.win.Settings().Profiles()) > 0 {
			return label + "\n" + i18n.T("右键或 ⌥点：用配置新建")
		}
		return label
	})
	c := wui.Current()
	el := squareButton(iconPlus, label, tip, toolSize, iconTool, nil, func() {
		if c.Modifiers()&wui.Alt != 0 && len(b.win.Settings().Profiles()) > 0 {
			b.palette.OpenPalette(">term ")
		} else {
			b.term.NewTerminal(r, "")
		}
	})
	ctxMenu(el, func(m menu) { profileItems(b.win.Settings(), b.term.NewTerminal, b.term.NewTerminalProfile, m, r) })
}

// profileItems 是「+」右键菜单的几项：默认的 shell，再是设置里的每个终端配置；没有配置时最后一行灰着说去哪加。
func profileItems(set *workspace.Settings, newTerminal func(r *app.Repo, dir string), newTerminalProfile func(r *app.Repo, dir string, profile string), m menu, r *app.Repo) {
	m.Item(i18n.T("默认")).Do(func() { newTerminal(r, "") })
	profs := set.Profiles()
	m.Separator()
	for _, p := range profs {
		m.Item(p.Name).Do(func() { newTerminalProfile(r, "", p.Name) })
	}
	if len(profs) == 0 {
		m.Item(i18n.T("在设置 → 终端 → 其他配置里加")).Disabled(true)
	}
}
