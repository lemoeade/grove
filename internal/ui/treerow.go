package ui

import (
	"strconv"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
)

// 文件树每级缩进、图标到名字的间距（照 VS Code 8 / 6，缩进取 10，参考线不挤）；
// 目录 / 文件行的高见 look.go 的 treeRowH。
const (
	treeStep       = 10
	treeGap        = 6
	treeFlatIndent = 22 // 筛选时没有层级，一律缩进这么多
)

// treeIndent 是第 depth 级（1 是仓库下面第一级）的行左边的缩进，箭头（16 宽）从这里开始。
func treeIndent(depth int) float32 { return float32(6 + (depth+1)*treeStep) }

// guideX 是第 k 级（0 是仓库行）的缩进参考线离行左边多远：那一级的箭头正中。
func guideX(k int) float32 {
	if k == 0 {
		return 6 + 8 // 仓库行左 padding 6
	}
	return treeIndent(k) + 8
}

// row 建文件树的一行：仓库根、目录、文件，说明或输入框。键定了就不换的（点击、拖放、菜单、提示）装在行上，
// 画的东西跟着 rowVM 重做。
func (t *fileTree) row(it treeItem, r wui.ListRow) {
	k := it.key
	t.mounted[k] = r
	wui.OnCleanup(func() {
		if t.mounted[k] == r {
			delete(t.mounted, k)
		}
	})
	vm := t.rowVM(k, r.Index)
	now := func() app.TreeRow { return vm.Peek().TreeRow }
	on := t.lk.on(r)
	switch tr := wui.Untrack(vm.Get); {
	case tr.Edit:
		t.lk.row(r, func() { t.editRow(tr.Depth, on) })
		return
	case tr.Note != "":
		t.lk.row(r, func() {
			wui.Row().Style(style.MinHeight(treeRowH), style.Padding(3, 8, 3, 30), style.Align(style.Center)).Children(func() {
				wui.Text(tr.Note).Style(style.FontSize(noteFont), mutedText(on), oneLine())
			})
		})
		return
	}

	el := r.Element()
	t.clicks(el, k, now)
	ctxMenu(el, func(m menu) { tr := now(); t.rowMenu(m, tr, tr.Row, false) })
	tint := t.dropTarget(el, now)
	el.Style(style.Dynamic(func() style.Attr { // 拖着的时候路过的行不亮悬停，只有接得住的变色
		if t.dragging.Get() {
			return style.Hover(style.Background(style.Transparent))
		}
		return style.Attr{}
	}))
	var name wui.Element // 名字，截断了的话提示里带全名；合并行的不带
	t.lk.row(r, func() {
		slot := wui.Column().Style(tint)
		if now().Root {
			t.repoDropTarget(el, slot, now().Repo)
		}
		slot.Children(func() {
			body := wui.Column() // 拖的是这一层：指针下面那份不带选中的底、也不跟着原来那行变淡
			slot.Style(t.dragSource(body, now))
			body.Children(func() {
				wui.DynamicOn(vm.Get, func(v *treeRowVM) {
					name = wui.Element{}
					if v.Root {
						t.repoLine(v.TreeRow, v.filtering, on)
						return
					}
					line := wui.Row().Style(style.MinHeight(treeRowH), style.Padding(3, 8, 3, rowIndent(v)), style.Gap(treeGap), style.Align(style.Center))
					t.drawGuides(line, v.TreeRow)
					line.Children(func() {
						if v.Dir {
							name = t.dirLine(v, on, func(m menu, seg files.Row) { t.rowMenu(m, now(), seg, false) })
						} else {
							name = t.fileLine(v, on)
						}
					})
				})
			})
		})
	})
	first := wui.Untrack(vm.Get)
	treeTip(el, rowIndent(first), func() treeTipText { return t.rowTip(vm.Get(), name) })
}

// rowIndent 是一行左边的缩进。
func rowIndent(v *treeRowVM) float32 {
	switch {
	case v.Root:
		return treeIndent(0)
	case v.filtering:
		return treeFlatIndent
	}
	return treeIndent(v.Depth)
}

// clicks 是点在行 el 上做什么（选中归列表管，按下就选）：松开时文件预览、目录 / 仓库展开收起，⌥ 在侧边打开；
// 双击的第二下 activate 已经打开过了。⌘点、⇧点只选，按下之前就选中着的更不打开。
func (t *fileTree) clicks(el wui.Element, k app.FileKey, now func() app.TreeRow) {
	chosen := t.tree.TreeSelection()
	el.OnPointer(func(ev wui.PointerEvent) { // 先于列表自己的
		switch ev.Kind {
		case wui.PointerPress:
			t.press = treePress{down: true, chosen: chosen.PeekHas(k)}
		case wui.PointerRelease, wui.PointerCancel:
			t.press.down, t.press.dragged = false, t.list.DragSelecting()
		}
	})
	mods := wui.Current().Modifiers
	el.OnClick(func() {
		m := mods()
		if t.press.dragged || t.press.twice && !now().Dir || t.press.chosen && m&(wui.Cmd|wui.Shift) != 0 {
			return
		}
		t.tree.ClickTreeRow(false, m&wui.Alt != 0)
	})
}

// drawGuides 在 el（tr 那一行）上画它上面各级的竖线，1 px，照 VS Code 的 tree.indentGuidesStroke（guideColor）：选中行的上一级那条是它，别的是它的 40%
// （tree.inactiveIndentGuidesStroke）。半透明的线压在选中、悬停的灰底上是深一点，不会像不透的浅色线那样把底切成一条一条的。
func (t *fileTree) drawGuides(el wui.Element, tr app.TreeRow) {
	type look struct {
		on  bool
		lit int
	}
	now := wui.NewMemo(func() look { g := t.guides.Get(); return look{g.on, g.lit(tr)} })
	el.Draw(func(p *wui.Painter, r wui.Rect) {
		v := now.Peek()
		if !v.on {
			return
		}
		lit := guideColor(p.Theme())
		line := lit.Alpha(0.4)
		for k := range tr.Depth {
			col := line
			if k == v.lit {
				col = lit
			}
			p.Fill(wui.Rect{X: r.X + guideX(k) - 0.5, Y: r.Y, W: 1, H: r.H}, col, 0)
		}
	})
	wui.Watch(now.Get, func(_, _ look) { el.Repaint() })
}

// dirLine 画一个目录行的内容（列表里的和钉在顶上的共用）：箭头、图标、名字、里面有改动的圆点、链接。
// 返回名字，合并行的是零值；segMenu 是合并行里每一段自己的右键菜单。
func (t *fileTree) dirLine(v *treeRowVM, on func() bool, segMenu func(menu, files.Row)) (name wui.Element) {
	chevron(iconTool, func() bool { return v.Open }, v.Label(), mutedText(on), func() { t.tree.ToggleDir(v.Repo, v.Path) })
	dirs := v.Chain
	if len(dirs) == 0 {
		dirs = []string{v.Path}
	}
	folderGlyph(t.win.Settings(), dirs, v.Open, v.Ignored, on)
	col := dirNameColor(v, on)
	if len(v.Chain) > 0 {
		chainName(v.Row, mutedText(on), col, segMenu)
	} else {
		name = wui.Text(v.Name).Style(style.FontSize(bodyFont), oneLine(), col)
	}
	if v.Mark {
		wui.Box().Style(style.Width(6), style.Height(6), style.Radius(pillRadius), style.Background(codeColor(theme(), 'M')), style.NoShrink(true)).Tooltip(i18n.T("里面有未提交的改动"))
	}
	if v.link != "" { // 指向目录的链接：展开看里面，git 状态照文件那样跟在后面
		linkMark(v.link, on)
		if v.Code != 0 {
			wui.Spacer()
			codeLetter(v.Code, on)
		}
	}
	return name
}

// fileLine 画一个文件（或子模块）行的内容，返回名字。
func (t *fileTree) fileLine(v *treeRowVM, on func() bool) (name wui.Element) {
	if !v.filtering {
		wui.Box().Style(style.Width(16), style.NoShrink(true))
	}
	dim := v.Ignored || v.Sub == '-' // 被 .gitignore 忽略的、没初始化的子模块灰显
	switch {
	case v.Sub == 0:
		fileGlyphSize(t.win.Settings(), v.Name, on, dim, iconTool)
	case dim:
		wui.Icon(iconSubmodule).Style(style.FontSize(iconTool), mutedText(on))
	default:
		wui.Icon(iconSubmodule).Style(style.FontSize(iconTool), onAccentText(on, theme().TextMuted))
	}
	// 筛选的行：名字和后面淡字的目录里命中的字加底色（和快速打开一样）
	if v.filtering && v.Hits != nil {
		name = hitText(v.Name, v.Hits, len(v.Path)-len(v.Name))
	} else {
		name = wui.Text(v.Name)
	}
	name.Style(style.FontSize(bodyFont), oneLine(), style.Shrink(1))
	if dim {
		name.Style(mutedText(on))
	} else if v.Code != 0 && !v.plain {
		name.Style(statusName(v.Code, on))
	}
	if v.link != "" { // 双击打开的还是链接本身
		linkMark(v.link, on)
	}
	if dir := files.DirOf(v.Path); v.filtering && dir != "" {
		hitText(dir, v.Hits, 0).Style(style.FontSize(noteFont), mutedText(on), oneLine(), style.Shrink(2))
	}
	if v.Sub != 0 || v.Code != 0 {
		wui.Spacer()
	}
	if v.Sub != 0 {
		label := i18n.T("子模块")
		if v.Sub == '-' {
			label = i18n.T("未初始化")
		}
		wui.Text(label).Style(style.FontSize(noteFont), mutedText(on), style.SingleLine(true), style.NoShrink(true))
	}
	if v.Code != 0 {
		codeLetter(v.Code, on)
	}
	return name
}

// linkMark 是符号链接名字后面的链接图标，悬停看指向哪。
func linkMark(tip string, on func() bool) {
	wui.Icon(iconLink).Style(style.FontSize(iconRow), mutedText(on), style.NoShrink(true)).Label(tip).Tooltip(tip)
}

// chainName 是合并行的名字 "internal / ui"：每一段自己挂右键菜单（菜单对那一段的目录），分隔的 "/" 是淡色、两边各空 3
// （用 Gap，不用 " / "：文字末尾的空格量宽时不算，画出来是 "internal /ui"）。col 只给最后一段
// （这一行代表的那个目录：Mark、Ignored 说的都是它）。
func chainName(row files.Row, muted, col style.Attr, segMenu func(menu, files.Row)) {
	wui.Row().Style(style.Align(style.Center), style.Gap(3), style.MinWidth(0), style.Shrink(1)).Children(func() {
		for i, p := range row.Chain {
			if i > 0 {
				wui.Text("/").Style(style.FontSize(bodyFont), muted, style.SingleLine(true), style.NoShrink(true))
			}
			seg := row
			seg.Path, seg.Name, seg.Chain = p, files.BaseName(p), nil
			name := wui.Text(seg.Name).Style(style.FontSize(bodyFont), oneLine(), style.Shrink(1))
			ctxMenu(name, func(m menu) { segMenu(m, seg) })
			if i == len(row.Chain)-1 {
				name.Style(col)
			}
		}
	})
}

// dirNameColor 是目录行名字的颜色：被忽略的淡色；按状态着色开着时里面有改动的蓝（和圆点一样），实心选中块上照旧白；
// 别的跟着行。
func dirNameColor(v *treeRowVM, on func() bool) style.Attr {
	switch {
	case v.Ignored:
		return mutedText(on)
	case v.Mark && !v.plain:
		return onAccentText(on, codeColor(theme(), 'M'))
	}
	return style.Attr{}
}

// statusName 是按 git 状态给文件名上的色（设置"按 Git 状态给文件名着色"）：删掉的灰色加删除线，别的和名字后面的字母同色；
// 实心选中块上字还是白的，只留删除线。
func statusName(code byte, on func() bool) style.Attr {
	if code == 'D' {
		return style.Of(style.Strikethrough(true), onAccentText(on, theme().TextMuted))
	}
	return onAccentText(on, codeColor(theme(), code))
}

// rowTip 是一行的悬停提示。name 是画着的名字。
func (t *fileTree) rowTip(v *treeRowVM, name wui.Element) treeTipText {
	tip := treeTipText{name: cutName(name, v.Name, bodyFont)}
	switch {
	case v.Root:
		tip.text = t.tree.RepoTip(v.Repo)
	case v.Sub == '-':
		tip.text = i18n.T("子模块还没初始化：双击初始化并更新")
	case v.Sub != 0:
		tip.text = subTip(v.Repo, v.Path)
	default:
		tip.text = t.tree.RowTip(v.TreeRow)
	}
	return tip
}

// repoLine 画仓库行（列表里的和钉在顶上的共用）：箭头、名字、分支、变更数（或 ! / 转圈，干净的什么都不画）。
// 只有一个仓库时不写分支（标题栏上有），指针进了侧栏时右边换成那排按钮（headTools）：上面没有"仓库"那一行。
//
// 行窄时先保名字：按钮收进"更多"（treeToolsW），"工作树"的标签和出错的字不画（treeNoteW；"!" 还在）。
func (t *fileTree) repoLine(tr app.TreeRow, filtering bool, on func() bool) wui.Element {
	r := tr.Repo
	type lineVM struct {
		name, branch, err          string
		cur, plain, linked, loaded bool
		busy, one                  bool
		count                      int
	}
	el := wui.Row().Style(style.Padding(5, 8, 5, 6), style.Gap(6), style.Align(style.Center), style.Dynamic(func() style.Attr {
		if t.wsp.OneRepo() == nil {
			return style.Attr{}
		}
		return style.Of(style.Height(rowToolSize+8), style.Padding(0, 8, 0, 6)) // 按钮出来、收回去时行高不变
	}))
	noted := read(func() bool { return r.Wt.Linked || r.Plain || r.Err != nil }) // 名字后面还有字
	narrow := narrower(el, func() float32 {
		if noted.Get() {
			return treeToolsW + treeNote
		}
		return treeToolsW
	})
	tight := narrower(el, func() float32 { return treeNoteW })
	el.Children(func() {
		if filtering {
			wui.Box().Style(style.Width(16), style.NoShrink(true))
		} else {
			chevron(iconTool, func() bool { return tr.Open }, r.Name, mutedText(on), func() { t.tree.ToggleRepo(r) })
		}
		remake(func() lineVM {
			v := lineVM{name: r.Name, cur: r == t.wsp.Current(), plain: r.Plain, linked: r.Wt.Linked,
				loaded: r.Loaded, busy: r.Ops.Busy != "" || r.Loading && !r.Loaded, count: r.Status.Count, one: t.wsp.OneRepo() != nil}
			if v.one { // 刷新按钮就在这一行上，读着也在这里转
				v.busy = v.busy || showReading(r)
			}
			if r.Err != nil {
				v.err = r.Err.Error()
			} else if r.Loaded {
				v.branch = r.Status.Branch
				if s := app.UpDown(r.Status); s != "" {
					v.branch += " " + s
				}
			}
			return v
		}, func(v lineVM) {
			th := theme()
			roomy := func() bool { return !tight.Get() }
			name := wui.Text(v.name).Style(style.FontSize(bodyFont), style.FontWeight(600), oneLine(), style.Shrink(1))
			if !v.cur {
				name.Style(onAccentText(on, th.Text.Alpha(0.85)))
			}
			sub := style.Of(style.FontSize(noteFont), mutedText(on), oneLine(), style.Shrink(8)) // 挤的时候先缩它
			switch {
			case v.err != "":
				wui.Show(roomy, func() { wui.Text(i18n.T("git status 失败")).Style(sub) })
			case v.plain:
				wui.Text(i18n.T("不是 Git 仓库")).Style(sub)
			case v.loaded && !v.one:
				wui.Row().Style(style.Gap(3), style.Align(style.Center), style.MinWidth(0), style.Shrink(2)).Children(func() {
					wui.Icon(iconBranch).Style(style.FontSize(iconInline), mutedText(on))
					wui.Text(v.branch).Style(sub)
				})
			}
			if v.linked {
				wui.Show(roomy, func() { linkedTag(r, on) })
			}
			wui.Spacer()
			if v.err != "" && !v.busy { // 挪到标记上才看得到为什么：按钮出来时也留着
				pill("!", th.Danger, on).Tooltip(v.err)
			}
			wui.Show(func() bool { return v.one && t.tools() }, func() {
				wui.Row().Style(style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() { t.headTools(true, narrow) })
			}, func() {
				switch {
				case v.busy:
					spinner(iconRow)
				case v.err == "" && v.count > 0:
					pill(strconv.Itoa(v.count), th.TextMuted, on).Tooltip(i18n.T("与 git status --porcelain 的行数一致"))
				}
			})
		})
	})
	return el
}

// editRow 是文件树里的输入框那一行：新建文件 / 文件夹的名字，或重命名。回车提交，Esc 取消
// （焦点回到文件树），焦点离开也取消；名字不行就在下面用红字说为什么。这一行可能是选中行（重命名），
// 输入框的字明确用正文色，不跟着选中行变白。图标跟着敲的名字换（彩色底块）；线形风格是线框。
func (t *fileTree) editRow(depth int, on func() bool) {
	e, set, th := t.wsp.Tree.Edit, t.win.Settings(), theme()
	if e == nil {
		return
	}
	failed := read(func() string { return e.Err })
	wui.Column().Style(style.Padding(2, 8, 2, treeIndent(depth)), style.Gap(2)).Children(func() {
		wui.Row().Style(style.Gap(treeGap), style.Align(style.Center)).Children(func() {
			wui.Box().Style(style.Width(16), style.NoShrink(true))
			remake(func() string { return e.Name }, func(name string) {
				switch {
				case e.IsDir:
					folderGlyph(set, []string{name}, false, false, on)
				case set.TreeIconsPlain:
					wui.Icon(iconFile).Style(style.FontSize(iconTool), onAccentText(on, th.TextMuted))
				default:
					fileGlyphSize(set, name, on, false, iconTool)
				}
			})
			in := rowField(bound(e.Input, t.tree.EditChanged)).Placeholder(e.Placeholder())
			in.Label(e.Label()).AutoFocus().Style(style.FontSize(bodyFont), style.TextColor(th.Text), style.Grow(1), style.MinWidth(0), style.Dynamic(func() style.Attr {
				if failed.Get() != "" {
					return style.BorderColor(th.Danger)
				}
				return style.Attr{}
			}))
			if e.Kind == app.EditRename {
				in.SetTextSelection(0, e.Stem())
			}
			in.OnSubmit(func() { t.tree.CommitEdit() })
			in.OnKey(func(ev wui.KeyEvent) bool {
				if ev.Key != wui.KeyEscape || ev.Mods != 0 {
					return false
				}
				t.tree.CancelEdit()
				t.focus.RequestFocus(app.FocusFiles)
				return true
			})
			in.OnFocus(act1(func(in bool) {
				if !in && t.wsp.Tree.Edit == e {
					t.tree.CancelEdit() // 点到别处去了
				}
			}))
		})
		wui.Show(func() bool { return failed.Get() != "" }, func() {
			wui.Text(failed).Style(style.FontSize(noteFont), style.TextColor(th.Danger), style.Padding(0, 0, 0, 16+treeGap)) // 和图标左边齐
		})
	})
}
