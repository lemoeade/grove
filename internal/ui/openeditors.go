package ui

import (
	"strconv"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// openEditors 是侧栏文件页在文件树上面的“打开的编辑器”（设置 → 文件树、视图菜单开关，默认关）：
// 头一行左边三角收起（按工作区记），后面是有几个标签（收着又有没保存的再加一个点），指针在它上面时右边有全部保存、关闭全部
// （所有组，app.CloseAllEditors），右键也有；下面所有组的标签按标签条的顺序各一行，拆分了每组前面一个“第 N 组”。
// 最多露 app.OpenEditorsMax 行，再多在这一段里滚，换了标签就滚到它那一行。底下一条线和文件树分开。不拿键盘、不拖。
func (t *fileTree) openEditors() {
	rows := readList(t.ed.OpenEditorRows)
	open := read(func() bool { return !t.win.Lay.OpenEditorsFolded })
	none := func() bool { return len(rows.Get()) == 0 }
	wui.Column().Style(style.NoShrink(true), style.MinWidth(0)).Draw(drawBottomLine).Children(func() {
		t.openEditorsHead(open.Get, none)
		wui.Show(func() bool { return open.Get() && none() }, func() {
			wui.Row().Style(style.Height(treeRowH), style.Padding(0, sidePadR, 0, sideRowX), style.Margin(0, 0, 4, 0), style.Align(style.Center)).Children(func() {
				wui.Text(i18n.T("没有打开的文件")).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine())
			})
		})
		t.openEditorRows(rows, open.Get)
	})
}

// openEditorRows 是头下面的行。
func (t *fileTree) openEditorRows(rows *wui.Memo[[]app.OpenEditorRow], open func() bool) {
	wui.Show(func() bool { return open() && len(rows.Get()) > 0 }, func() {
		rowH := treeRowH // 和文件树的行一样高
		split := func() bool { l := rows.Get(); return len(l) > 0 && l[0].Head() }
		key := func(r app.OpenEditorRow) any {
			if r.Head() {
				return r.N
			}
			return [2]any{r.G, r.Doc}
		}
		wui.ScrollView().Style(style.NoShrink(true), style.MaxHeight(treeRowH*app.OpenEditorsMax)).Children(func() { // 露了半行的那一行直接到底下的线
			wui.For(rows, key, func(r app.OpenEditorRow) {
				if r.Head() {
					wui.Row().Style(style.Height(rowH), style.Padding(0, sidePadR, 0, sideRowX), style.Align(style.Center)).Children(func() {
						wui.Text(i18n.Tf("第 %d 组", r.N)).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					return
				}
				t.openEditorRow(r, split)
			})
			wui.Box().Style(style.Height(4), style.NoShrink(true))
		})
	})
}

// openEditorsHead 是"打开的编辑器"那一行。
func (t *fileTree) openEditorsHead(open, none func() bool) {
	name := i18n.T("打开的编辑器")
	hover := wui.NewSignal(false)
	count := read(func() int { return len(t.ed.AllDocs()) })
	dirty := read(func() bool { return t.ed.UnsavedEditors() > 0 })
	head := wui.Row().Style(style.Height(sideHeadH), style.Padding(0, sidePadR, 0, sideArrowX), style.Gap(treeGap), style.Align(style.Center), style.NoShrink(true))
	head.OnHover(hover.Set)
	ctxMenu(head, t.menus.openEditorsMenu)
	head.Children(func() {
		// 三角 + 名字一起是收起的开关
		wui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(treeGap), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(foldName(name, open)).OnClick(t.ed.ToggleOpenEditorsFolded).Children(func() {
			arrowBox(iconRow, open, style.TextColor(faintIcon(theme())))
			groupTitle(name)
			wui.Show(func() bool { return count.Get() > 0 }, func() {
				wui.Text(func() string { return strconv.Itoa(count.Get()) }).Style(style.FontSize(noteFont), style.TextColor(faintInk(theme())), oneLine(), style.NoShrink(true))
			})
			wui.Show(func() bool { return dirty.Get() && !open() }, func() {
				tooltip(wui.Box().Style(style.NoShrink(true), style.PaddingLeft(2)), i18n.T("有没保存的改动")).Children(unsavedDot)
			})
		})
		wui.Show(func() bool { return hover.Get() || head.FocusWithin() }, func() {
			rowTools(nil, func() {
				save, all := i18n.T("全部保存"), i18n.T("关闭全部标签（所有组）")
				squareButton(iconSave, save, app.Tip(save, "file.saveAll"), rowToolSize, iconRow, func() bool { return t.ed.DirtyDocs() == 0 }, func() { t.app.Exec("file.saveAll") })
				squareButton(iconCloseAll, all, all, rowToolSize, iconRow, none, t.ed.CloseAllEditors)
			})
		})
	})
}

// closePad 是右边是 × 的行右边的留白：× 的格子（closeSize）比图标大，多出来的算在 sidePadR 里。
const closePad = sidePadR - 2

// openEditorRow 是打开的编辑器里的一个标签：标签同款图标和标题（没固定的斜体），右边灰的仓库 / 目录，
// 再右边和标签一样的一格（悬停 ×，不然有改动是一个点）。有键盘那组的当前标签是选中行（和侧栏列表一样的淡底 + 竖条或实心）。
// 拆分了（split）标签比“第 N 组”再缩一级。
func (t *fileTree) openEditorRow(r app.OpenEditorRow, split func() bool) {
	th, d, set := theme(), r.Doc, t.win.Settings()
	cur := read(func() bool { return t.ed.OpenEditorCurrent(r) })
	var on func() bool // 画在实心的强调色上
	if set.SolidSelection {
		on = cur.Get
	}
	hover := wui.NewSignal(false)
	el := wui.Row().Style(plainRow(cur.Get, set.SolidSelection), style.Height(treeRowH), style.Gap(treeGap), style.Dynamic(func() style.Attr {
		if split() {
			return style.Padding(0, closePad, 0, sideRowX+treeStep)
		}
		return style.Padding(0, closePad, 0, sideRowX)
	})).Label(read(func() string { return i18n.Tf("打开的编辑器 %s", d.FullTitle()) }))
	wui.Effect(func() { // 换到了这个标签（或者这一段刚展开）：滚到它；自己滚开了、关了别的标签不拉回来
		if cur.Get() {
			el.ScrollIntoView(wui.ScrollIntoViewOptions{NearestContainer: true})
		}
	})
	ctxMenu(el, func(m menu) { t.menus.tabMenu(m, d) })
	tooltip(el, read(d.Where))
	el.OnHover(hover.Set)
	el.OnClick(func() { t.ed.PickOpenEditor(r) })
	el.OnPointer(act1(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
			t.ed.PinTab(d) // 和标签条一样：双击固定
		}
	}))
	el.Children(func() {
		remake(func() string { return d.Title }, func(string) { docGlyph(set, t.term, d, on, iconTool) })
		pinned := read(func() bool { return d.Pinned })
		wui.Text(read(func() string { return d.Title })).Style(style.FontSize(bodyFont), oneLine(), style.Shrink(1), onAccentText(on, th.Text),
			style.Italic(func() bool { return !pinned.Get() }))
		tabNote(d.Note, on)
		detail := read(func() string { return t.ed.OpenEditorDetail(d) })
		dirLabel(func(w float32) string { return midDir(detail.Get(), w) }, on)
		tabClose(t.ed.CloseDoc, d, func() bool { return false }, hover.Get)
	})
}
