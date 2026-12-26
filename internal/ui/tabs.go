package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是主区（编辑器区）：编辑器组的拆分树、每组的卡片和拖进来分屏的落点，按标签种类决定画什么内容（contentOf）。
// 标签条在 tabstrip.go，Diff 标签在 difftab.go，内容上面的几种提示条在 docbars.go，拆分树本身在 split.go；
// 状态栏里关于当前标签的几项和它们的菜单在 statusdoc.go。
//
// 每组只有当前标签的内容是建着的，切标签就换掉：滚到哪、选中的字、折叠、缩放都挂在标签上（docs.Ext），再切回来照着接上。
// 隐藏的标签不占元素和排好的字，开几十个标签也不吃内存；最近几个的重缓存（排好的字、位图）另外留着（trimBackgroundTabs），
// 所以切回去不用重来。

// area 是画主区要用的：窗口、工作区和各个模块。
type area struct {
	win     *app.Window
	wsp     *app.Workspace
	app     areaActs
	ed      app.EdMod
	git     app.GitMod
	hist    app.HistMod
	lsp     langclient.Mod
	md      app.MDMod
	ops     app.OpsMod
	palette app.PaletteMod
	prefs   app.PrefsMod
	repos   app.ReposMod
	search  app.SearchMod
	space   app.SpaceMod
	term    app.TermMod
	tree    app.TreeMod
	focus   app.WinMod
	menus   *ctxMenus
	held    *app.Group // 最近有过键盘的那组（groupCard）
}

// view 是主区：一组编辑器，或分屏的几组（左右 / 上下、可以嵌套），组之间一道 1 pt 的线，拖得动。
func (m *area) view() {
	remake(m.ed.Editors, func(n *app.EdNode) { drawSplitNode(n, splitCards, m.groupCard) }) // 换了会话时是另一棵树
	m.trim()
}

// trim 收后台标签的缓存：隐藏得最久的那些标签的。Markdown 用过的图片、渲染器由预览自己收（mdShown）。
func (m *area) trim() {
	onBeat(func() {
		var shown []*docs.Doc
		for _, g := range m.ed.Groups() {
			if d := m.current(g); d != nil {
				shown = append(shown, d)
			}
		}
		trimBackgroundTabs(m.ed.AllDocs(), shown)
	})
}

// current 是组 g 的当前标签，没有为 nil。
func (m *area) current(g *app.Group) *docs.Doc {
	if ds, sel := m.ed.GroupDocs(g); sel >= 0 && sel < len(ds) {
		return ds[sel]
	}
	return nil
}

// groupCard 是一组编辑器：自己一张卡片，一条标签条，下面是当前标签的内容。
// 分屏时键盘进到哪组哪组就是有键盘的组（顶上一条强调色细线，和终端分屏同一个记号）；拖着标签进到内容区
// 按五块画落点预览，松开才搬 / 分（dropTabs）。
func (m *area) groupCard(g *app.Group) {
	h := hook()
	focused := func() bool { return g == m.ed.FocusedGroup() }
	tabs := read(func() bool { ds, _ := m.ed.GroupDocs(g); return len(ds) > 0 })
	rows := wui.NewSignal(false) // 文件树的行拖着停在上面、松手会开
	var box wui.Element
	box = card(func() {
		wui.Show(tabs, func() { m.tabBar(g, rows.Get) })
		body := wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch))
		zone := m.dropTabs(g, body)
		body.Children(func() {
			m.content(g, focused, func() {
				if box.FocusWithin() {
					h.c.Post(func() { m.keepKeyboard(box, focused) })
				}
			})
			dropPreview(body, func() app.Side {
				if rows.Get() && !tabs.Get() { // 没有标签条：整个内容区当落点
					return app.SideCenter
				}
				return zone.Get()
			})
		})
	}, style.Grow(1), style.MinHeight(0), style.MinWidth(0)).TabStop(false).Label(i18n.T("编辑器"))
	box.OnKey(func(k wui.KeyEvent) bool { // 图片、子模块这些没有文字可看的 Diff：键盘在卡片上，J / K 一样走去别的文件，暂存的键也一样
		d := m.current(g)
		if d == nil || !d.IsChangeDiff() || !box.Focused() {
			return false
		}
		if first := d.Chord(); first.Key != 0 && m.ed.RunChord(first, text.Binding{Mods: k.Mods & keyMods, Key: k.Key}) { // ⌘K Z 这些窗口的组合键
			d.CancelChord()
			h.changed()
			return true
		}
		ok := d.CardKey(text.Binding{Mods: k.Mods & keyMods, Key: k.Key}, m.win.Proc.Keys().DiffBindings(), func(cmd text.Command) bool { return diffCommand(m.ops, d, cmd) })
		if ok {
			h.changed()
		}
		if wait := d.CardTick(h.c.Now()); wait > 0 {
			h.c.After(wait, func() { d.CardTick(h.c.Now()); h.changed() })
		}
		return ok
	})
	m.dropRows(g, box, rows)
	wui.Watch(box.Size().Get, func(v, _ wui.Size) {
		if v.Width > 0 {
			g.NoteSize(v.Width, v.Height)
		}
	})
	wui.Watch(box.FocusWithin, func(in, _ bool) {
		if !in {
			return
		}
		back := m.held == g // 键盘离开过（菜单开着）又回到这组，中间没去别的组
		m.held = g
		// 菜单关了先把键盘还回来，再跑选的那一项；那一项换了组、请求了焦点（拆分、搬到别的组）就不拉回来
		if !focused() && !(back && m.focus.WantsFocus(app.FocusEditor)) {
			m.ed.FocusGroup(g)
			h.changed()
		}
	})
	// 要把键盘给这组的当前标签：内容里的编辑器、终端、图片先拿；Diff 里先拿的是有文字的；预览、打不开的不要，就给这张卡片。这样分屏时键盘离开了
	// 原来那组，回去点它才算进去；⌃Tab 从这里再切回文件时键盘还在这组里，编辑器接得上（keepKeyboard）
	onBeat(func() {
		d := m.current(g)
		if !focused() || d == nil || d.Loading || !m.focus.WantsFocus(app.FocusEditor) {
			return
		}
		h.c.Post(func() {
			if focused() && m.focus.TakeFocus(app.FocusEditor) && !box.FocusWithin() {
				box.Focus(wui.FocusOptions{NoRing: true})
			}
		})
	})
}

// keepKeyboard 在一组换了内容（切标签、关标签、切预览）、键盘原来在它里面时跑。换上来的是同一种内容时 mygo 把键盘给了同一个
// 位置上的元素；不是同一种的（文件换成终端、图片、Diff，或换回来）键盘跟着旧内容没了，打的字哪也不去：请求给新的内容。
// 停在卡片 box 自己上的（原来是 Diff、预览）也是。已经在别处的（换标签的那一下开了面板、菜单，或另要了焦点）不动。
func (m *area) keepKeyboard(box wui.Element, focused func() bool) {
	h := hook()
	idle := box.Focused() || !h.c.Root().FocusWithin() && !h.c.FocusInOverlay()
	if idle && focused() && m.focus.Focusing().To == app.FocusNone {
		m.focus.RequestFocus(app.FocusEditor)
		h.changed()
	}
}

// dropTabs 让组 g 的内容区 body 接拖来的标签，返回拖着停在上面时的落点：按指针离四边多近分五块（app.DropSide），
// 放了不动的为 SideNone；松开就搬（中间）或分屏（四边）。
func (m *area) dropTabs(g *app.Group, body wui.Element) *wui.Signal[app.Side] {
	zone := wui.NewSignal(app.SideNone)
	side := func(at wui.Point) app.Side {
		x, y, _ := body.WindowToLocal(at.X, at.Y)
		b := body.LayoutBounds()
		return app.DropSide(x, y, b.W, b.H)
	}
	body.OnDragMove(func(v *docs.Doc, at wui.Point) {
		s := side(at)
		if !m.ed.CanDrop(v, g, s) {
			s = app.SideNone
		}
		zone.Set(s)
	}).OnDragOver(func(_ *docs.Doc, in bool) {
		if !in {
			zone.Set(app.SideNone)
		}
	}).OnDrop(act2(func(v *docs.Doc, at wui.Point) { m.ed.DropDoc(v, g, side(at)) }))
	return zone
}

// dropPreview 是落点预览：盖住松开后会占的那一块。
func dropPreview(body wui.Element, side func() app.Side) {
	wui.Show(func() bool { return side() != app.SideNone }, func() {
		size := body.Size()
		wui.Box().Style(style.Position(style.Absolute), style.Radius(cardRadius), dropLook(theme()), style.Dynamic(func() style.Attr {
			b := size.Get()
			x, y, w, h := app.DropRect(side(), b.Width, b.Height)
			return style.Of(style.Left(x+4), style.Top(y+4), style.Width(max(w-8, 0)), style.Height(max(h-8, 0)))
		}))
	})
}

// dropRows 让一组编辑器（标签条 + 内容区）接文件树拖来的行：松手把里面的文件在这组打开成固定标签（app.OpenDropped）。
// over 为真时松手会开（里面有文件）——标签条淡淡一层强调色；只有目录时不开，
// 盖一层画不可放的光标：拖着时光标归指针底下最里面的元素，不盖的话是编辑器的 I 形。
// 内容区自己接的是拖着的标签（dropTabs），各接各的类型，互不挡。
func (m *area) dropRows(g *app.Group, box wui.Element, over *wui.Signal[bool]) {
	refuse := wui.NewSignal(false)
	box.OnDragOver(act2(func(v app.TreeDrag, in bool) {
		over.Set(in && v.HasFiles())
		refuse.Set(in && !v.HasFiles())
	})).OnDrop(act2(func(v app.TreeDrag, _ wui.Point) { m.tree.OpenDropped(v, g) }))
	box.Children(func() {
		wui.Show(refuse, func() {
			wui.Box().Style(style.Position(style.Absolute), style.Insets(0), style.Cursor(style.CursorNotAllowed))
		})
	})
}

// docView 是一组的内容区画什么。
type docView uint8

const (
	viewNone docView = iota
	viewNoWorkspace
	viewNoRepos
	viewStart
	viewLoading
	viewInfo      // 打不开、太大之类：一句话
	viewGone      // Diff 的改动没有了
	viewSubmodule // 子模块的 Diff：两个提交
	viewEmpty     // Diff 的两边都是空的
	viewDiff
	viewImageDiff
	viewReplace // 替换预览
	viewRefactor
	viewCompare
	viewRebase
	viewTerm
	viewSource // Markdown 预览标签（旁边的预览）
	viewMarkdown
	viewSVG
	viewImage
	viewText
)

// contentKey 变了就重建内容区：换了标签，或者同一个标签换了样子（读好了、切到预览、打不开）。别的变化内容自己跟着。
type contentKey struct {
	d        *docs.Doc
	view     docView
	info     string
	readOnly bool // 只读的不接拖来的文字
}

// fileViewOf 是文件 / 历史版本标签画什么。
func fileViewOf(d *docs.Doc) docView {
	switch {
	case d.Loading:
		return viewLoading
	case d.Info != "":
		return viewInfo
	case d.Image != nil:
		return viewImage
	case svgShown(d):
		return viewSVG
	case d.Previewing():
		return viewMarkdown
	case d.Buf != nil:
		return viewText
	}
	return viewNone
}

// noRepos 是列表里一个仓库都没有时主区写的：怎么加一个；有移除过的（hidden）还能放回来。
func (m *area) noRepos(hidden bool) {
	emptyNote(iconLayers, i18n.T("没有仓库"), "", faintIcon(theme()), func() {
		pushButton(i18n.T("添加仓库…"), btnPrimary).Tooltip(app.Tip(i18n.T("添加仓库"), "repo.add")).OnClick(func() { m.app.Exec("repo.add") })
		pushButton(i18n.T("克隆仓库…"), btnPlain).Tooltip(i18n.T("从地址克隆一个 Git 仓库，克隆完加进列表")).OnClick(func() { m.app.Exec("repo.clone") })
		if hidden {
			pushButton(i18n.T("显示移除的工作区仓库"), btnPlain).OnClick(m.repos.ShowAllRepos)
		}
	})
}

// content 是一组的当前标签的内容：编辑器、图片、预览、终端、Diff…；没有标签时是空状态。focused 是这组有键盘
// （给编辑器的焦点请求只归那组）；swapping 在换内容之前跑，旧的那些元素还在。
func (m *area) content(g *app.Group, focused func() bool, swapping func()) {
	key := read(func() contentKey { return m.contentOf(m.current(g)) })
	wui.Watch(key.Get, func(_, _ contentKey) { swapping() })
	wui.DynamicOn(key.Get, func(k contentKey) {
		d := k.d
		switch k.view {
		case viewNoWorkspace:
			emptyPage(m.wsp.NetView(), m.app, m.space, m.ops)
		case viewNoRepos:
			remake(func() bool { return len(m.repos.HiddenRepos()) > 0 }, m.noRepos)
		case viewStart:
			startPage(m.win, m.wsp, m.app, m.ed, m.palette)
		case viewRebase:
			rebaseContent(m.win.Settings(), m.ed, m.ops, m.git, m.focus, d, focused)
		case viewTerm:
			m.termContent(d, focused)
		case viewReplace:
			replaceBar(m.wsp.SearchView(), m.search, d)
			m.diffDocView(d)
		case viewRefactor:
			m.refactorContent(d, focused)
		case viewCompare:
			m.diffDocView(d)
		case viewSource:
			markdownPreview(m.win, m.app, m.ed, m.md, m.prefs, m.focus, d, focused)
		default:
			if d.IsChangeDiff() {
				m.diffContent(k, focused)
				return
			}
			m.fileContent(k, focused)
		}
	})
}

// fileContent 是文件 / 历史版本标签的内容。
func (m *area) fileContent(k contentKey, focused func() bool) {
	d := k.d
	switch k.view {
	case viewLoading:
		loadingSlow(d)
	case viewInfo:
		m.wholeBar(d)
		message(iconAlert, k.info, d.Where())
	case viewImage:
		m.wholeBar(d)
		m.imageContent(d, focused)
	case viewSVG:
		m.saveBars(d)
		m.wholeBar(d)
		svgPreview(m.md, m.focus, d, focused)
	case viewMarkdown:
		m.saveBars(d)
		m.wholeBar(d)
		markdownPreview(m.win, m.app, m.ed, m.md, m.prefs, m.focus, d, focused)
	case viewText:
		m.textContent(d, k.readOnly, focused)
	}
}

// wholeBar 是不画成编辑器的标签（图片、预览、打不开的、工作区里没有了的 Diff）上的冲突条：没有标记要一处处去的时候才有。
func (m *area) wholeBar(d *docs.Doc) {
	when(func() bool { blocks, _ := m.ops.Conflicted(d); return len(blocks) == 0 }, func() { mergeBar(m.git, m.ops, m.ed, d) })
}

// imageContent 是图片标签；解不出来的写为什么。
func (m *area) imageContent(d *docs.Doc, focused func() bool) {
	h := hook()
	of := func() *bitmap { return bitmapOf(d, 0, d.Image, roomOf(h.c)) }
	bad := read(func() string { return of().err })
	wui.DynamicOn(bad.Get, func(bad string) {
		if bad != "" {
			message(iconAlert, i18n.Tf("图片解码失败：%s", bad), d.Where())
			return
		}
		src := read(func() picture { return of().picture() })
		imageView(m.md, m.focus, d, src.Get, func(to detail) { h.sharpen(m.md, d, 0, to) }, focused)
	})
}

// textContent 是编辑器和它上面的几条。
func (m *area) textContent(d *docs.Doc, readOnly bool, focused func() bool) {
	m.saveBars(d)
	m.textBars(d)
	mergeBar(m.git, m.ops, m.ed, d)
	keys := docKeys(m.lsp, m.ops, d)
	if d.IsSearch() {
		keys = searchDocKeys(m.search.OpenSearchHit, d, keys)
	}
	ed := gedFile(edActs{m.win, m.app, m.ed, m.hist, m.lsp, m.md, m.ops, m.palette, m.repos, m.search}, d, keys)
	takeFocus(ed, func() bool { return focused() && m.focus.TakeFocus(app.FocusEditor) })
	if !readOnly { // 别的应用拖来的文字插在松手的地方、访达拖来的文件照旧打开（DropOnDoc）；只读的不接，照旧是窗口打开文件
		takeDrops(ed, edViewOf(d).editor(), m.win.PointerAt, func(drop transfer.Drop, put func(string) bool) { m.app.DropOnDoc(d, drop, put) })
	}
}

// loadingSlow 是标签读着时的内容：读了 app 的 loadingDelay 还没读完（d.SlowLoad）才画"读取中…"，
// 在那之前只占满、露出编辑区的底（预览标签换文件时不先闪转圈）。
func loadingSlow(d *docs.Doc) {
	when(func() bool { return d.SlowLoad }, func() { loading(i18n.T("读取中…")) })
	wui.Spacer()
}

// termContent 是编辑器区的终端标签：和底栏同一套分屏树（termView），切到这个标签时键盘给它有键盘的那一格。
func (m *area) termContent(d *docs.Doc, focused func() bool) {
	h := hook()
	wui.DynamicOn(read(func() *app.TermTab { _, tab := m.term.TermTabOf(d); return tab }).Get, func(tab *app.TermTab) {
		if tab == nil { // 终端已经没了（不该有：关终端时连标签一起关）
			message(iconTerminal, i18n.T("终端已经关了"), "")
			return
		}
		r, _ := m.term.TermTabOf(d)
		onBeat(func() {
			if focused() && m.focus.TakeFocus(app.FocusEditor) {
				m.term.FocusTermTab(tab)
				h.changed()
			}
		})
		wui.Box().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			(&termView{proc: m.win.Proc, wsp: m.wsp, app: m.app, term: m.term, tree: m.tree, focus: m.focus, r: r, tab: tab}).view()
		})
	})
}
