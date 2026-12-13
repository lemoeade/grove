package ui

import (
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 一组编辑器的标签条：横向滚动的标签（拖动、双击固定、关闭），右端是当前标签的动作。

// tabBar 是一组的卡片头：横向滚动的标签，右端是当前标签的动作。rows：文件树的行拖着停在这组上、松手会开。
func (m *area) tabBar(g *app.Group, rows func() bool) {
	t := theme()
	// 左边 0：第一个标签贴着卡片左边
	cardHeader().Style(style.Padding(0, 6, 0, 0), style.Gap(4), style.Dynamic(func() style.Attr {
		if rows() { // 同文件树里能放的目录行
			return style.Background(t.Accent.Alpha(0.12))
		}
		return style.Of()
	})).Children(func() {
		m.tabStrip(g)
		remake(func() barKey { return m.barOf(m.current(g)) }, func(k barKey) {
			if k.d != nil {
				m.barTools(g, k)
			}
		})
	})
}

// tabStrip 是一组横向滚动的编辑器标签，占满标签条除了右端按钮以外的地方。
func (m *area) tabStrip(g *app.Group) {
	tabs := readList(func() []*docs.Doc { ds, _ := m.ed.GroupDocs(g); return ds })
	scrollStrip(wsOf(m.win, m.wsp).group(g).strip, true, func() {
		wui.For(tabs, func(d *docs.Doc) *docs.Doc { return d }, func(d *docs.Doc) {
			when(func() bool { _, tt := m.term.TermTabOf(d); return tt != nil && m.term.TermRenaming(tt) != nil }, func() {
				r, tt := m.term.TermTabOf(d)
				renameTab(m.term, r, tt)
			}, func() { m.tab(g, d) })
		})
	})
}

// tab 是组 g 里标签 d 的那一格。
func (m *area) tab(g *app.Group, d *docs.Doc) {
	t := theme()
	active := read(func() bool { return m.current(g) == d })
	// 当前标签和卡身同色、盖住卡片头底下那条线；别的标签是头上的一个圆角块，悬停才有底色
	el := tooltip(panelTab(active.Get).Label(read(func() string { return i18n.Tf("标签 %s", d.Title) })), read(d.Where))
	ctxMenu(el, func(mn menu) { tabMenu(m.win, m.app, m.ed, m.git, m.hist, m.term, mn, d) })
	hover := wui.NewSignal(false)
	el.OnHover(hover.Set)
	// 换了当前标签（点、新开的、关掉别的、后退 / 前进）：滚到看得见
	wui.Watch(active.Get, func(on, _ bool) {
		if on {
			el.ScrollIntoView(wui.ScrollIntoViewOptions{NearestContainer: true})
		}
	})
	index := func(x *docs.Doc) int { ds, _ := m.ed.GroupDocs(g); return slices.Index(ds, x) }
	twice := false // 按下的是双击的第二下
	el.OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			twice = ev.Button == 0 && ev.Clicks == 2
		}
	})
	el.OnClick(func() { // × 上的点不到这里；拖走了的也不算
		m.ed.SelectIn(g, index(d))
		if !twice {
			return
		}
		m.ed.PinTab(d)
		if r, tt := m.term.TermTabOf(d); tt != nil { // 编辑器区的终端：双击改名（同底栏的终端标签）
			m.term.StartRenameTerm(r, tt)
		}
	})
	drop := m.dragTab(el, d, index)
	el.Children(func() {
		wui.DynamicOn(drop.Get, func(at dropAt) {
			if at != dropNone {
				dropMark(at == dropLeft)
			}
		})
		docGlyph(m.win.Settings(), m.term, d, nil)
		repo := read(func() string { // 不是当前仓库的，前面写仓库名
			if r := m.ed.RepoOf(d); r != nil && r != m.wsp.Current() {
				return r.Name + " /"
			}
			return ""
		})
		wui.Show(func() bool { return repo.Get() != "" }, func() {
			wui.Text(repo).Style(style.FontSize(11), style.TextColor(t.TextMuted), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
		})
		panelTabText(read(func() string { return d.Title })).Style(look(func() style.Attr {
			a := style.Italic(!d.Pinned)
			if active.Get() && g != m.ed.FocusedGroup() && !hover.Get() { // 别的组的当前标签也是灰的：键盘不在那儿
				a = style.Of(a, style.TextColor(t.TextMuted))
			}
			return a
		}))
		remake(func() int { return d.Copy }, func(n int) {
			if n > 0 { // 镜像：和正本共用改动
				tip := i18n.Tf("同一个文件的第 %d 份，改动是同一份", n+1)
				tooltip(wui.Icon(iconCopy).Style(style.FontSize(iconInline), style.TextColor(t.TextMuted), style.NoShrink(true), style.Margin(0, 0, textNudge, 0)).Label(tip), tip)
			}
		})
		tabClose(m.ed.CloseDoc, d, active.Get, hover.Get)
	})
}

// dropAt 是拖着的标签放下去的位置在这个标签的哪一边。
type dropAt uint8

const (
	dropNone dropAt = iota
	dropLeft
	dropRight
)

// dragTab 让标签能拖、能接别的标签：拖到哪个标签上就放到它的位置，那一边画一条强调色的竖线；别的组的标签拖过来
// 插在它左边。返回竖线现在画在哪边。
func (m *area) dragTab(el wui.Element, d *docs.Doc, index func(x *docs.Doc) int) *wui.Signal[dropAt] {
	at, dragging := wui.NewSignal(dropNone), wui.NewSignal(false)
	el.Drag(d).OnDragging(dragging.Set).Style(style.Dynamic(func() style.Attr {
		if dragging.Get() {
			return style.Opacity(0.5)
		}
		return style.Of()
	}))
	el.OnDragOver(func(v *docs.Doc, in bool) {
		switch i := index(v); {
		case !in || v == d:
			at.Set(dropNone)
		case i < 0 || i > index(d):
			at.Set(dropLeft)
		default:
			at.Set(dropRight)
		}
	}).OnDrop(act2(func(v *docs.Doc, _ wui.Point) {
		if v != d {
			m.ed.DropOnTab(v, d)
		}
	}))
	return at
}

// termTools 是编辑器区终端标签卡片头的右端：同底栏标题行的那几个（查找、分屏、关一格、重新启动），加挪回底栏。
func (m *area) termTools(d *docs.Doc) {
	type key struct {
		p             *app.TermPane
		failed, ended bool
		code          int
		live, split   bool
	}
	t := theme()
	remake(func() key {
		_, tab := m.term.TermTabOf(d)
		if tab == nil {
			return key{}
		}
		p := tab.Current()
		return key{p, p.Err != nil, p.Exited, p.ExitCode, p.Term != nil, tab.Root.Leaf == nil}
	}, func(k key) {
		r, tab := m.term.TermTabOf(d)
		p := k.p
		if p == nil {
			return
		}
		switch {
		case k.failed:
			chip(iconAlert, i18n.T("启动失败"), t.Danger, t.Danger.Alpha(0.12))
		case k.ended:
			chip(nil, i18n.Tf("已退出 %d", k.code), t.TextMuted, t.Text.Alpha(0.06))
		}
		if k.live {
			iconButton(iconSearch, app.Tip(i18n.T("在终端里查找…"), "term.find"), func() { m.term.FindInPane(p) })
		}
		iconButton(iconColumns, app.Tip(i18n.T("左右分屏"), "term.splitRight"), func() { m.term.SplitPane(r, tab, p, true) })
		iconButton(iconRows, app.Tip(i18n.T("上下分屏"), "term.splitDown"), func() { m.term.SplitPane(r, tab, p, false) })
		if k.split {
			iconButton(iconPaneClose, app.Tip(i18n.T("关闭有键盘的那一格分屏"), "term.closePane"), func() { m.term.ClosePane(r, tab, p) })
		}
		iconButton(iconRefresh, i18n.T("重新启动终端"), func() { m.term.RestartPane(r, p) })
		iconButton(iconBottombar, i18n.T("挪回底栏"), func() { m.term.MoveTermToBottom(d) })
	})
}
