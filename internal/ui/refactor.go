package ui

import (
	"path"
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 重构预览的尺寸：左边文件列表一般 260 宽，标签窄的时候缩到内容区的四成（不小于 120），diff 留得下地方；
// 文件行比 refactorRowNarrow 窄时“编辑器 / 磁盘”的标签只画图标、不画目录，比 refactorRowTiny 窄时也不画几处（留给名字）；顶栏比 refactorBarNarrow 窄时按钮放到字下面。
const (
	refactorListW     = 260
	refactorListMin   = 120
	refactorRowNarrow = 210
	refactorRowTiny   = 160
	refactorBarNarrow = 560
	refactorHeadH     = 28
	refactorRowH      = 26
)

// refactorContent 是重构预览标签（语言服务器的改名、代码操作改到别的文件时，app/lspedit.go）：顶上 refactorBar
// （改什么、按“应用”会怎样，取消、应用），左边按仓库分组的文件列表（涉及的仓库都列，能收起；↑ ↓ 换文件、回车把键盘给 diff），
// 右边是选中的那个文件的只读 diff（现在 ↔ 重构后），底栏和 Diff 标签一样。按“应用”之前什么都不写；关掉标签就是取消。
func (m *area) refactorContent(d *docs.Doc, focused func() bool) {
	refactorBar(m.lsp, d)
	row := wui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch))
	size := row.Size()
	w := wui.NewMemo(func() float32 {
		if bw := size.Get().Width; bw > 0 {
			return min(refactorListW, max(refactorListMin, bw*0.4))
		}
		return refactorListW
	})
	row.Children(func() {
		var toDiff func()
		side := wui.Column().Style(style.Width(w), style.NoShrink(true), style.MinHeight(0), style.BorderWidth(0, 1, 0, 0), style.BorderColor(theme().Border))
		side.Children(func() {
			when(func() bool { return m.lsp.RefactorSel(d) != nil }, func() {
				m.refactorFiles(d, w.Get, focused, func() { toDiff() })
			})
		})
		wui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			toDiff = m.plainDiff(d, func() string { return "" })
		})
	})
	diffFooter(m.ed.RepoOf, d)
}

// refactorBar 是重构预览上面的一条：第一行是这次编辑的名字和计数（几处改动 · 几个文件 · 几个仓库），第二行说按“应用”会怎样
// （开着的几个改在编辑器里、不保存，没开着的几个写盘）。不能应用时（核对没过、开着的文件之后又改了、用过了）换成警告色，
// 写“不能应用”和原因，“应用”灰掉。右边“取消”（关掉预览，什么都不写）和主按钮“应用”。
func refactorBar(act app.LSPMod, d *docs.Doc) {
	type text struct{ why, head, sub, line string }
	t := theme()
	now := read(func() text {
		why, title := act.RefactorWhy(d), act.RefactorTitle(d)
		if why != "" {
			return text{why, i18n.T("不能应用"), title, why}
		}
		return text{"", title, act.RefactorSummary(d), act.RefactorEffect(d)}
	})
	bad := func() bool { return now.Get().why != "" }
	pick := func(ok, no style.Color) func() style.Color {
		return func() style.Color {
			if bad() {
				return no
			}
			return ok
		}
	}
	bar := wui.Column().Style(style.Padding(6, 10), style.Gap(6), style.NoShrink(true), style.Background(pick(bannerFill(t), t.Warning.Alpha(0.14))),
		style.BorderWidth(0, 0, 1, 0), style.BorderColor(t.Border))
	size := bar.Size()
	// line 画一行字，空的不占地方；提示是整句
	line := func(of func(text) string, attrs ...style.Attr) {
		s := func() string { return of(now.Get()) }
		wui.Show(func() bool { return s() != "" }, func() {
			wui.Text(s).Style(style.Ellipsis("…"), style.MinWidth(0), style.Of(attrs...)).Tooltip(s)
		})
	}
	head := func(attrs ...style.Attr) {
		line(func(v text) string { return v.head }, append(attrs, style.FontSize(noteFont), style.FontWeight(600), style.TextColor(pick(t.Text, t.Warning)), style.SingleLine(true))...)
	}
	sub := func(attrs ...style.Attr) {
		line(func(v text) string { return v.sub }, append(attrs, style.FontSize(11.5), style.TextColor(t.TextMuted), style.SingleLine(true))...)
	}
	texts := func(narrow bool) {
		wui.DynamicOn(bad, func(bad bool) {
			ic := iconReplace
			if bad {
				ic = iconAlert
			}
			wui.Icon(ic).Style(style.FontSize(iconTool), style.TextColor(pick(t.TextMuted, t.Warning)), style.NoShrink(true))
		})
		wui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(1)).Children(func() {
			lines := 2
			if narrow { // 窄：名字、计数各占一行
				lines = 3
				head()
				sub()
			} else {
				wui.Row().Style(style.Gap(8), style.Align(style.Baseline), style.MinWidth(0)).Children(func() {
					head(style.NoShrink(true), style.MaxWidth(func() float32 {
						if w := size.Get().Width; w > 0 {
							return min(420, w*0.6)
						}
						return 420
					}))
					sub(style.Shrink(1))
				})
			}
			line(func(v text) string { return v.line }, style.FontSize(11.5), style.TextColor(pick(t.TextMuted, t.Text)), style.MaxLines(lines))
		})
	}
	buttons := func() {
		bannerButton(i18n.T("取消"), i18n.T("关掉预览，什么都不改"), nil, false, func() { act.CancelRefactor(d) })
		bannerButton(i18n.T("应用改动"), i18n.T("按预览改：开着的文件改编辑器里的（不保存，⌘Z 撤销），没开的写盘（记本地历史，能“撤销上次替换或重构”）"),
			func() string { return act.RefactorWhy(d) }, true, func() { act.ApplyRefactor(d) })
	}
	bar.Children(func() {
		narrow := func() bool { w := size.Get().Width; return w > 0 && w < refactorBarNarrow }
		wui.DynamicOn(narrow, func(narrow bool) { // 窄：按钮放到字下面一行，字有整行宽
			row := style.Of(style.Gap(10), style.Align(style.Center))
			wui.Row().Style(row, style.MinWidth(0)).Children(func() {
				texts(narrow)
				if !narrow {
					buttons()
				}
			})
			if narrow {
				wui.Row().Style(row, style.Justify(style.End)).Children(buttons)
			}
		})
	})
}

// refactorItem 是重构预览文件列表的一行：一个仓库的标题（head），或者它的一个文件。
type refactorItem struct {
	head     bool
	r        *app.Repo
	repo     string
	g        int // 第几个仓库
	files, n int // 这个仓库几个文件、几处改动
	folded   bool
	f        app.RefactorFile
}

type refactorKey struct {
	head bool
	i    int // 第几个仓库 / 第几个文件
}

func (it refactorItem) key() refactorKey {
	if it.head {
		return refactorKey{true, it.g}
	}
	return refactorKey{false, it.f.I}
}

func refactorItems(act app.LSPMod, d *docs.Doc) (out []refactorItem, sel refactorKey) {
	gs, rows := act.RefactorRows(d)
	sel = refactorKey{false, -1}
	for _, r := range rows {
		g := gs[r.G]
		it := refactorItem{r: g.R, repo: g.Repo, g: r.G}
		if r.Head {
			it.head, it.files, it.n, it.folded = true, len(g.Files), g.N, g.Folded
		} else {
			it.f = g.Files[r.F].Row() // 选中的在 sel 里
			if g.Files[r.F].Sel {
				sel = it.key()
			}
		}
		out = append(out, it)
	}
	return out, sel
}

// refactorFiles 是重构预览左边的文件列表（宽 w）：一个仓库一行标题（名字、几处改动，点了收起 / 展开，滚动时贴在顶上），
// 下面是它的文件（文件图标、名字、目录、几处，标出改在哪：编辑器里不保存 / 写盘）。选中的行是右边在看的那个文件；
// ↑ ↓ 换文件，← → 收起 / 展开它所在的仓库，回车把键盘给 diff（toDiff）。
func (m *area) refactorFiles(d *docs.Doc, w func() float32, focused func() bool, toDiff func()) {
	set := m.win.Settings()
	narrow := wui.NewMemo(func() bool { return w() < refactorRowNarrow })
	tiny := wui.NewMemo(func() bool { return w() < refactorRowTiny })
	rows := readList(func() []refactorItem { its, _ := refactorItems(m.lsp, d); return its })
	now := read(func() refactorKey { _, sel := refactorItems(m.lsp, d); return sel })
	cur := wui.NewSignal(now.Peek())
	wui.Watch(now.Get, func(k, _ refactorKey) { cur.Set(k) })
	lk := newListLook(set, rowRadius)
	list := wui.List(rows, refactorItem.key, func(it refactorItem, r wui.ListRow) {
		if it.head {
			m.refactorHead(it, narrow.Get, func() { m.lsp.FoldRefactorRepo(d, it.g) })
			return
		}
		lk.row(r, func() { refactorFileRow(m, it.f, lk.on(r), narrow.Get, tiny.Get) })
	}).Select(cur).Header(func(it refactorItem) bool { return it.head }).RowLabel(func(it refactorItem) string {
		if it.head {
			return i18n.Tf("%s（仓库）", it.repo) + i18n.Comma() + i18n.Tn("%d 处改动", it.n)
		}
		return it.repo + "/" + it.f.Rel + i18n.Comma() + i18n.Tn("%d 处改动", it.f.N) + i18n.Comma() + refactorWhere(it.f)
	}).OnActivate(func(it refactorItem) {
		if !it.head {
			toDiff()
		}
	})
	lookList(lk, list, true).Style(style.Grow(1), style.MinHeight(0), style.Padding(4)).Label(i18n.T("要改的文件"))
	list.TrackScroll(viewOf(d).files())
	list.OnChange(func() {
		if i := slices.IndexFunc(rows.Peek(), func(it refactorItem) bool { return it.key() == cur.Peek() }); i >= 0 {
			m.lsp.SelectRefactorRow(d, i)
		}
	})
	list.OnShortcut(0, wui.KeyLeft, func() { m.foldRefactorSel(d, true) })
	list.OnShortcut(0, wui.KeyRight, func() { m.foldRefactorSel(d, false) })
	takeFocus(list.Element, func() bool { return focused() && m.focus.TakeFocus(app.FocusEditor) })
}

// foldRefactorSel 是列表有键盘时的 ← →：收起 / 展开选中的文件所在的仓库。
func (m *area) foldRefactorSel(d *docs.Doc, fold bool) {
	for i, g := range m.lsp.RefactorGroups(d) {
		if g.Folded != fold && slices.ContainsFunc(g.Files, func(f app.RefactorFile) bool { return f.Sel }) {
			m.lsp.FoldRefactorRepo(d, i)
			return
		}
	}
}

// refactorWhere 是一个文件的改动落在哪：编辑器里（不保存）或磁盘。
func refactorWhere(f app.RefactorFile) string {
	if f.Open {
		return i18n.T("编辑器里，不保存")
	}
	return i18n.T("写盘")
}

// refactorHead 是文件列表里一个仓库的标题行，点了 fold（收起 / 展开）。贴在顶上时要不透明的底；narrow 时右边只写数。
func (m *area) refactorHead(it refactorItem, narrow func() bool, fold func()) {
	t := theme()
	el := wui.Row().Style(style.Height(refactorHeadH), style.Padding(0, 6, 0, 2), style.Gap(6), style.Align(style.Center), style.Background(cardBg(t)), style.Cursor(style.CursorPointer)).
		OnClick(fold)
	tooltip(el, it.repo+"\n"+i18n.Tn("%d 个文件", it.files)+" · "+i18n.Tn("%d 处改动", it.n))
	el.Children(func() {
		chevron(iconRow, func() bool { return !it.folded }, it.repo, style.TextColor(t.TextMuted), fold)
		if it.r != nil {
			repoDot(m.wsp.Repos, it.r, nil)
		}
		wui.Text(it.repo).Style(style.FontSize(noteFont), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		wui.Spacer().Style(style.Grow(1))
		pill(func() string {
			if narrow() {
				return strconv.Itoa(it.n)
			}
			return i18n.Tn("%d 处改动", it.n)
		}, t.TextMuted, nil)
	})
}

// refactorFileRow 是文件列表的一行：文件图标、名字、灰的目录，右边几处和改在哪（编辑器 / 磁盘；narrow 时只画图标）。
// 地方不够时先缩目录、再缩名字，右边的数和标签不缩。
func refactorFileRow(m *area, f app.RefactorFile, on, narrow, tiny func() bool) {
	dir, base := path.Split(f.Rel)
	el := wui.Row().Style(style.Height(refactorRowH), style.Padding(0, 6, 0, 22), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer))
	tooltip(el, f.Rel+"\n"+i18n.Tn("%d 处改动", f.N)+" · "+refactorWhere(f))
	small := style.Of(style.FontSize(11), mutedText(on), style.SingleLine(true))
	el.Children(func() {
		fileGlyph(m.win.Settings(), base, on).Style(style.NoShrink(true))
		wui.Text(base).Style(style.FontSize(bodyFont), onAccentText(on, theme().Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1), style.MaxWidth(160))
		if dir != "" {
			wui.Show(func() bool { return !narrow() }, func() {
				wui.Text(trimSlash(dir)).Style(small, style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1000))
			})
		}
		wui.Spacer().Style(style.Grow(1))
		wui.Show(func() bool { return !tiny() }, func() {
			wui.Text(strconv.Itoa(f.N)).Style(small, style.NoShrink(true))
		})
		refactorTag(f, on, narrow)
	})
}

// refactorTag 是文件行右边的小标签：开着的文件改在编辑器里（强调色的底、铅笔，不保存），没开着的写盘（灰、软盘）；iconOnly 只画图标。
func refactorTag(f app.RefactorFile, on, iconOnly func() bool) {
	t := theme()
	ic, text, fg, bg := iconSave, i18n.T("磁盘"), t.TextMuted, quietFill(t)
	if f.Open {
		ic, text, fg, bg = iconPencil, i18n.T("编辑器"), t.Text, t.Accent.Alpha(0.2) // 强调色可能是灰的：字用正文色，对比够
	}
	wui.Row().Style(style.Gap(3), style.Align(style.Center), style.Padding(1, 6), style.Radius(999), style.NoShrink(true), onAccentText(on, fg), style.Background(func() style.Color {
		if on != nil && on() {
			return t.AccentText.Alpha(0.22)
		}
		return bg
	})).Children(func() {
		wui.Icon(ic).Style(style.FontSize(iconInline))
		wui.Show(func() bool { return !iconOnly() }, func() {
			wui.Text(text).Style(style.FontSize(10.5), style.FontWeight(500), style.SingleLine(true))
		})
	})
}

// trimSlash 去掉目录末尾的 "/"。
func trimSlash(dir string) string {
	if len(dir) > 0 && dir[len(dir)-1] == '/' {
		return dir[:len(dir)-1]
	}
	return dir
}
