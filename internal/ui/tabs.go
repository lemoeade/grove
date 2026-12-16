package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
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
	app     editorAreaAppActs
	ed      app.EdMod
	git     app.GitMod
	hist    app.HistMod
	lsp     app.LSPMod
	md      app.MDMod
	ops     app.OpsMod
	palette app.PaletteMod
	prefs   app.PrefsMod
	repos   app.ReposMod
	search  app.SearchMod
	term    app.TermMod
	tree    app.TreeMod
	focus   app.WinMod
	wt      app.WtMod
	held    *app.Group // 最近有过键盘的那组（groupCard）
}

// mainArea 是主区：一组编辑器，或分屏的几组（左右 / 上下、可以嵌套），组之间一条 4 pt 能拖的缝。
func mainArea(win *app.Window, wsp *app.Workspace, actApp editorAreaAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actPrefs app.PrefsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod) {
	m := &area{win, wsp, actApp, actEd, actGit, actHist, actLSP, actMD, actOps, actPalette, actPrefs, actRepos, actSearch, actTerm, actTree, actWin, actWt, nil}
	remake(actEd.Editors, func(n *app.EdNode) { drawSplitNode(n, m.groupCard) }) // 换了会话时是另一棵树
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
			m.content(g, focused)
			dropPreview(body, func() app.Side {
				if rows.Get() && !tabs.Get() { // 没有标签条：整个内容区当落点
					return app.SideCenter
				}
				return zone.Get()
			})
		})
		when(func() bool { return m.ed.Split() && focused() }, focusBar)
	}, style.Grow(1), style.MinHeight(0), style.MinWidth(0)).TabStop(false)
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
	// 分屏时程序换了组（搬标签、收组、‹ ›）：内容里的编辑器先拿键盘；Diff、预览、图片不要就给这张卡片，键盘至少离开了
	// 原来那组，回去点它才算进去
	onBeat(func() {
		d := m.current(g)
		if !m.ed.Split() || !focused() || d == nil || d.Loading || !m.focus.WantsFocus(app.FocusEditor) {
			return
		}
		h.c.Post(func() {
			if focused() && m.focus.TakeFocus(app.FocusEditor) && !wui.Untrack(box.FocusWithin) {
				box.Focus()
			}
		})
	})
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
		wui.Box().Style(style.Position(style.Absolute), style.Radius(cardRadius), style.Background(theme().Accent.Alpha(0.14)), style.Dynamic(func() style.Attr {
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
	case d.Buf != nil && d.Preview && docs.IsSVG(d.Name()):
		return viewSVG
	case d.Buf != nil && d.Preview:
		return viewMarkdown
	case d.Buf != nil:
		return viewText
	}
	return viewNone
}

// content 是一组的当前标签的内容：编辑器、图片、预览、终端、Diff…；没有标签时是空状态。focused 是这组有键盘
// （给编辑器的焦点请求只归那组）。
func (m *area) content(g *app.Group, focused func() bool) {
	muted := theme().TextMuted
	wui.DynamicOn(read(func() contentKey { return m.contentOf(m.current(g)) }).Get, func(k contentKey) {
		d := k.d
		switch k.view {
		case viewNoWorkspace:
			message(iconLayers, i18n.T("没有打开的工作区"), app.KeyHint("file.openFolder", "%s 打开一个文件夹，或用侧栏的按钮打开工作区文件", "从文件菜单打开一个文件夹，或用侧栏的按钮打开工作区文件"), muted)
		case viewNoRepos:
			message(iconLayers, i18n.T("没有仓库"), app.KeyHint("repo.add", "用侧栏的 + 或 %s 添加一个 Git 仓库", "用侧栏的 + 添加一个 Git 仓库"), muted)
		case viewStart:
			startPage(m.win, m.wsp, m.app, m.ed, m.palette, m.wt)
		case viewRebase:
			rebaseContent(m.win.Settings(), m.ed, m.ops, m.focus, d, focused)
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
			dropFocus(m.focus, focused)
			markdownPreview(m.win, m.app, m.ed, m.md, m.prefs, d)
		default:
			if d.IsChangeDiff() {
				m.diffContent(k)
				return
			}
			m.fileContent(k, focused)
		}
	})
}

// dropFocus 撤掉给编辑器的焦点请求：这里的东西不拿键盘，别一直等着。
func dropFocus(actWin app.WinMod, focused func() bool) {
	onBeat(func() {
		if focused() {
			actWin.DropFocus(app.FocusEditor)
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
		dropFocus(m.focus, focused) // 打不开就不等它了
		message(iconAlert, k.info, d.Where(), theme().TextMuted)
	case viewImage:
		m.imageContent(d, focused)
	case viewSVG:
		m.saveBars(d)
		svgPreview(m.md, m.focus, d, focused)
	case viewMarkdown:
		m.saveBars(d)
		dropFocus(m.focus, focused)
		markdownPreview(m.win, m.app, m.ed, m.md, m.prefs, d)
	case viewText:
		m.textContent(d, k.readOnly, focused)
	default:
		dropFocus(m.focus, focused)
	}
}

// imageContent 是图片标签；解不出来的写为什么。
func (m *area) imageContent(d *docs.Doc, focused func() bool) {
	h := hook()
	of := func() *bitmap { return bitmapOf(d, 0, d.Image, roomOf(h.c)) }
	bad := read(func() string { return of().err })
	wui.DynamicOn(bad.Get, func(bad string) {
		if bad != "" {
			dropFocus(m.focus, focused)
			message(iconAlert, i18n.Tf("图片解码失败：%s", bad), d.Where(), theme().TextMuted)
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
	mergeBar(m.ops, m.ed, d)
	keys := docKeys(m.lsp, m.ops, d)
	if d.IsSearch() {
		keys = searchDocKeys(m.search.OpenSearchHit, d, keys)
	}
	ed := gedFile(edActs{m.win, m.app, m.ed, m.hist, m.lsp, m.md, m.ops, m.palette, m.repos, m.search}, d, keys)
	takeFocus(ed, func() bool { return focused() && m.focus.TakeFocus(app.FocusEditor) })
	if !readOnly { // 别的应用拖来的文字插在光标处、访达拖来的文件照旧打开（DropOnDoc）；只读的不接，照旧是窗口打开文件
		ed.OnDataDrop(app.DataDrop, act1(func(drop transfer.Drop) { m.app.DropOnDoc(d, drop) }))
	}
}

// loadingSlow 是标签读着时的内容：读了 app 的 loadingDelay 还没读完（d.SlowLoad）才画"读取中…"，
// 在那之前只占满、露出编辑区的底（预览标签换文件时不先闪转圈）。
func loadingSlow(d *docs.Doc) {
	when(func() bool { return d.SlowLoad }, loading)
	wui.Spacer().Style(style.Grow(1))
}

// termContent 是编辑器区的终端标签：和底栏同一套分屏树（termNode），切到这个标签时键盘给它有键盘的那一格。
func (m *area) termContent(d *docs.Doc, focused func() bool) {
	h := hook()
	wui.DynamicOn(read(func() *app.TermTab { _, tab := m.term.TermTabOf(d); return tab }).Get, func(tab *app.TermTab) {
		if tab == nil { // 终端已经没了（不该有：关终端时连标签一起关）
			message(iconTerminal, i18n.T("终端已经关了"), "", theme().TextMuted)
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
			termNode(m.wsp, m.app, m.term, m.tree, m.focus, r, tab)
		})
	})
}
