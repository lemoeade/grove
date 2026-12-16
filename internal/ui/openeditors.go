package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// openEditors 是侧栏文件模式“仓库”头上面的“打开的编辑器”（设置 → 文件树、视图菜单开关，默认关）：
// 头一行和“仓库”同款，左边三角收起（按工作区记），右边全部保存、关闭全部（所有组，app.CloseAllEditors）；下面所有组的标签按标签条的顺序各一行，
// 拆分了每组前面一个“第 N 组”。最多露 app.OpenEditorsMax 行，再多在这一段里滚。不拿键盘、不拖。
func (t *fileTree) openEditors() {
	rows := readList(t.ed.OpenEditorRows)
	open := read(func() bool { return !t.win.Lay.OpenEditorsFolded })
	t.openEditorsHead(open.Get, func() bool { return len(rows.Get()) == 0 })
	wui.Show(func() bool { return open.Get() && len(rows.Get()) > 0 }, func() {
		rowH := treeRowH() // 和文件树的行一样高
		split := func() bool { l := rows.Get(); return len(l) > 0 && l[0].Head() }
		key := func(r app.OpenEditorRow) any {
			if r.Head() {
				return r.N
			}
			return [2]any{r.G, r.Doc}
		}
		wui.ScrollView().Style(style.NoShrink(true), style.MaxHeight(rowH*app.OpenEditorsMax+4), style.Padding(2, sidePadX(), 2, sidePadX()), style.Margin(0, 0, 6, 0)).Children(func() {
			wui.For(rows, key, func(r app.OpenEditorRow) {
				if r.Head() {
					wui.Row().Style(style.Height(rowH), style.Padding(0, 8, 0, treeIndent(0)), style.Align(style.Center)).Children(func() {
						wui.Text(i18n.Tf("第 %d 组", r.N)).Style(style.FontSize(sideSub), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					return
				}
				t.openEditorRow(r, split)
			})
		})
	})
}

// openEditorsHead 是"打开的编辑器"那一行。
func (t *fileTree) openEditorsHead(open, none func() bool) {
	name := i18n.T("打开的编辑器")
	wui.Row().Style(style.Padding(0, 8, 2, 2), style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		// 三角 + 名字一起是收起的开关（三角窄一点，名字和下面“仓库”的左边齐）
		wui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(func() string {
			if open() {
				return i18n.Tf("收起 %s", name)
			}
			return i18n.Tf("展开 %s", name)
		}).OnClick(t.ed.ToggleOpenEditorsFolded).Children(func() {
			wui.Box().Style(style.Width(12), style.Height(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				wui.Icon(iconChevronRight).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted), style.Rotate(func() float32 {
					if open() {
						return 90
					}
					return 0
				}))
			})
			wui.Text(name).Style(style.FontSize(sideTitle()), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), oneLine())
		})
		wui.Show(t.tools, func() {
			toolButton(iconSave, app.Tip(i18n.T("全部保存"), "file.saveAll"), func() bool { return t.ed.DirtyDocs() == 0 }, func() { t.app.Exec("file.saveAll") })
			toolButton(iconCloseAll, i18n.T("关闭全部标签（所有组）"), none, t.ed.CloseAllEditors)
		}, func() {
			wui.Box().Style(style.Width(0), style.Height(toolSize), style.NoShrink(true))
		})
	})
}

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
	el := wui.Row().Style(style.Gap(treeGap), style.Radius(rowRadius), style.Align(style.Center), style.Cursor(style.CursorPointer), style.Dynamic(func() style.Attr {
		pad := style.Padding(3, 4, 3, treeIndent(0))
		if split() {
			pad = style.Padding(3, 4, 3, treeIndent(1))
		}
		switch {
		case !cur.Get():
			return style.Of(pad, style.Hover(style.Background(toolFill(th, 0.06))))
		case on != nil:
			return style.Of(pad, style.Background(th.Accent))
		}
		return style.Of(pad, style.Background(accentTint(th).Alpha(softAlpha(th))))
	})).Label(read(func() string { return i18n.Tf("打开的编辑器 %s", d.Title) }))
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
		if on == nil {
			wui.Show(cur.Get, func() {
				wui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(softBarInset), style.Bottom(softBarInset), style.Width(2), style.Radius(1), style.Background(th.Accent))
			})
		}
		remake(func() string { return d.Title }, func(string) { docGlyph(set, t.term, d, on) })
		pinned := read(func() bool { return d.Pinned })
		wui.Text(read(func() string { return d.Title })).Style(style.FontSize(sideFont()), oneLine(), style.Shrink(1), onAccentText(on, th.Text),
			style.Italic(func() bool { return !pinned.Get() }))
		detail := read(func() string { return t.ed.OpenEditorDetail(d) })
		wui.Show(func() bool { return detail.Get() != "" }, func() { // 地方不够先缩它
			wui.Text(detail).Style(style.FontSize(sideSub), mutedText(on), oneLine(), style.Shrink(100), style.Margin(0, 0, textNudge, 0))
		})
		wui.Spacer().Style(style.Grow(1))
		tabClose(t.ed.CloseDoc, d, func() bool { return false }, hover.Get)
	})
}
