package ui

import (
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 一组编辑器的标签条：横向滚动的标签（拖动、双击固定、关闭），右端是当前标签的动作。

// tabBar 是一组的卡片头：横向滚动的标签，右端是当前标签的动作。rows：文件树的行拖着停在这组上、松手会开。
func (m *area) tabBar(g *app.Group, rows func() bool) {
	t := theme()
	strip := wsOf(m.win, m.wsp).group(g).strip
	// 左边 0：第一个标签贴着卡片左边
	cardHeader().Style(style.Padding(0, 6, 0, 0), style.Gap(4), style.Dynamic(func() style.Attr {
		if rows() { // 同文件树里能放的目录行
			return dropLook(t)
		}
		return style.Of()
	})).Children(func() {
		m.tabStrip(g, strip)
		// 挤不下了才有：一个按钮，点开是这一组的全部标签
		wui.Show(func() bool { return strip.MaxX() > 0 }, func() {
			menuButton(iconButton(iconAllTabs, i18n.T("全部标签"), func() {}), func(mn menu) { m.allTabs(mn, g) })
		})
		remake(func() barKey { return m.barOf(m.current(g)) }, func(k barKey) {
			if k.d != nil {
				m.barTools(g, k)
			}
		})
	})
}

// allTabs 是“全部标签”的菜单：组 g 的每个标签一项，照标签条的次序，当前的打着勾，点了换过去。
func (m *area) allTabs(mn menu, g *app.Group) {
	ds, sel := m.ed.GroupDocs(g)
	for i, d := range ds {
		name := d.FullTitle()
		if dir := m.ed.OpenEditorDetail(d); dir != "" {
			name += "    " + dir
		}
		mn.Item(name).Checked(i == sel).Do(func() {
			if ds, _ := m.ed.GroupDocs(g); slices.Contains(ds, d) { // 菜单开着时关掉了的不管
				m.ed.SelectIn(g, slices.Index(ds, d))
			}
		})
	}
}

// tabStrip 是一组横向滚动的编辑器标签，占满标签条除了右端按钮以外的地方。
func (m *area) tabStrip(g *app.Group, strip *wui.ScrollState) {
	tabs := readList(func() []*docs.Doc { ds, _ := m.ed.GroupDocs(g); return ds })
	scrollStrip(strip, true, func(sc *tabScroller) {
		wui.For(tabs, func(d *docs.Doc) *docs.Doc { return d }, func(d *docs.Doc) {
			when(func() bool { _, tt := m.term.TermTabOf(d); return tt != nil && m.term.TermRenaming(tt) != nil }, func() {
				r, tt := m.term.TermTabOf(d)
				renameTab(m.term, r, tt)
			}, func() { m.tab(sc, g, d) })
		})
	})
}

// tab 是组 g 里标签 d 的那一格。
func (m *area) tab(sc *tabScroller, g *app.Group, d *docs.Doc) {
	t := theme()
	active := read(func() bool { return m.current(g) == d })
	// 当前标签和卡身同色、盖住卡片头底下那条线；别的标签是头上的一个圆角块，悬停才有底色
	el := tooltip(panelTab(active.Get, func() bool { return g == m.ed.FocusedGroup() }).Label(read(func() string { return i18n.Tf("标签 %s", d.FullTitle()) })), read(func() string { return tabTip(d) }))
	ctxMenu(el, func(mn menu) { m.menus.tabMenu(mn, d) })
	hover := wui.NewSignal(false)
	el.OnHover(hover.Set)
	index := func(x *docs.Doc) int { ds, _ := m.ed.GroupDocs(g); return slices.Index(ds, x) }
	drop := stripTab(sc, el, d, active, index, func(twice bool) {
		m.ed.SelectIn(g, index(d))
		if !twice {
			return
		}
		m.ed.PinTab(d)
		if r, tt := m.term.TermTabOf(d); tt != nil { // 编辑器区的终端：双击改名（同底栏的终端标签）
			m.term.StartRenameTerm(r, tt)
		}
	}, func(v *docs.Doc) { m.ed.DropOnTab(v, d) })
	el.Children(func() {
		dropMark(drop)
		docTile(m.win.Settings(), m.term, d)
		repo := read(func() string { // 不是当前仓库的，前面写仓库名
			if r := m.ed.RepoOf(d); r != nil && r != m.wsp.Current() {
				return r.Name + " /"
			}
			return ""
		})
		wui.Show(func() bool { return repo.Get() != "" }, func() {
			wui.Text(repo).Style(style.FontSize(capFont), style.TextColor(t.TextMuted), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
		})
		panelTabText(read(func() string { return d.Title })).Style(look(func() style.Attr {
			a := style.Italic(!d.Pinned)
			if active.Get() && g != m.ed.FocusedGroup() && !hover.Get() { // 别的组的当前标签也是灰的：键盘不在那儿
				a = style.Of(a, style.TextColor(t.TextMuted))
			}
			return a
		}))
		tabNote(d.Note, nil)
		remake(func() int { return d.Copy }, func(n int) {
			if n > 0 { // 镜像：和正本共用改动
				tip := i18n.Tf("同一个文件的第 %d 份，改动是同一份", n+1)
				tooltip(wui.Icon(iconCopy).Style(style.FontSize(iconInline), style.TextColor(t.TextMuted), style.NoShrink(true), style.Margin(0, 0, textNudge, 0)).Label(tip), tip)
			}
		})
		tabClose(m.ed.CloseDoc, d, active.Get, hover.Get)
	})
}

// tabTip 是标签的悬停提示：在哪，文件再加多大、什么时候改的（磁盘上那份）。
func tabTip(d *docs.Doc) string {
	tip := d.Where()
	if !d.IsFile() || d.Mtime.IsZero() {
		return tip
	}
	return tip + "\n" + docs.HumanSize(d.Size) + " · " + i18n.Tf("修改于 %s", git.AgoAt(d.Mtime))
}
