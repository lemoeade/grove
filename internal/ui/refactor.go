package ui

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 重构预览的尺寸：左边文件列表一般 260 宽，标签窄的时候缩到内容区的四成（不小于 120），diff 留得下地方；
// 文件行比 refactorRowNarrow 窄时“编辑器”的标签只画图标、不画目录，比 refactorRowTiny 窄时也不画几处（留给名字）；顶栏比 refactorBarNarrow 窄时按钮放到字下面。
const (
	refactorListW     = 260
	refactorListMin   = 120
	refactorRowNarrow = 210
	refactorRowTiny   = 160
	refactorBarNarrow = 560
	refactorHeadH     = 28
	refactorRowH      = 26
)

// refactorContent 是重构预览标签（语言服务器的改名、代码操作改到别的文件时，app/langclient/lspedit.go）：顶上 refactorBar
// （改什么、按“应用”会怎样，取消、应用），左边按仓库分组的文件列表（涉及的仓库都列，能收起；↑ ↓ 换文件、回车把键盘给 diff），
// 右边是选中的那个文件的只读 diff（现在 ↔ 重构后）。按“应用”之前什么都不写；关掉标签就是取消。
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
}

// refactorBar 是重构预览上面的一条，两行字：这次编辑的名字和计数（几处改动 · 几个文件 · 几个仓库）；还没改、按“应用”会怎样
// （开着的改在编辑器里、不保存，没开着的写盘），一行放不下时换成只有数的短句，整句在提示里。不能应用时（有文件在预览之后变了、
// 用过了）换成警告色，写“不能应用”和原因，“应用”灰掉，重命名的多一个“重新算一遍”。右边“取消”（关掉预览，什么都不写）和主按钮“应用”。
func refactorBar(act langclient.Mod, d *docs.Doc) {
	type text struct{ why, head, sub, full, short string }
	t := theme()
	now := read(func() text {
		why, title := act.RefactorWhy(d), act.RefactorTitle(d)
		if why != "" {
			return text{why, i18n.T("不能应用"), title, why, why}
		}
		full, short := act.RefactorEffect(d)
		return text{"", title, act.RefactorSummary(d), full, short}
	})
	bad := func() bool { return now.Get().why != "" }
	tone := func(ok, no style.Color) func() style.Color { // 能应用时 ok，不能时 no
		return func() style.Color {
			if bad() {
				return no
			}
			return ok
		}
	}
	bar := wui.Column().Style(barLook(barNote, false), style.PaddingY(6), style.Gap(6), style.Align(style.Stretch), style.Background(tone(barNote.fill(t), barBad.fill(t))))
	size := bar.Size()
	// line 画一行字，空的不占地方；提示是整句
	line := func(of, tip func(text) string, attrs ...style.Attr) {
		s := func() string { return of(now.Get()) }
		wui.Show(func() bool { return s() != "" }, func() {
			wui.Text(s).Style(style.Ellipsis("…"), style.MinWidth(0), style.FontSize(noteFont), style.Of(attrs...)).Tooltip(func() string { return tip(now.Get()) })
		})
	}
	texts := func() {
		wui.DynamicOn(bad, func(bad bool) {
			ic := iconReplace
			if bad {
				ic = iconAlert
			}
			wui.Icon(ic).Style(style.FontSize(iconTool), style.TextColor(tone(barNote.ink(t), barBad.ink(t))), style.NoShrink(true))
		})
		col := wui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)) // 多宽和里面的字无关，按它挑整句还是短句不会来回变
		room := col.Size()
		col.Children(func() {
			wui.Row().Style(style.Gap(8), style.Align(style.Baseline), style.MinWidth(0)).Children(func() {
				head, sub := func(v text) string { return v.head }, func(v text) string { return v.sub }
				line(head, head, style.FontWeight(600), style.TextColor(t.Text), style.SingleLine(true), style.NoShrink(true), style.MaxWidth(func() float32 {
					if w := room.Get().Width; w > 0 {
						return min(420, w*0.6)
					}
					return 420
				}))
				line(sub, sub, style.TextColor(t.TextMuted), style.SingleLine(true), style.Shrink(1))
			})
			full := func(v text) string { return v.full }
			fits := func(v text) string {
				if w := room.Get().Width; w > 0 && textWidth(v.full, style.FontSize(noteFont)) > w {
					return v.short
				}
				return v.full
			}
			line(fits, full, style.TextColor(tone(t.TextMuted, t.Text)), style.Dynamic(func() style.Attr { // 只有不能应用的原因会换行
				if bad() {
					return style.MaxLines(2)
				}
				return style.SingleLine(true)
			}))
		})
	}
	buttons := func() {
		bannerButton(i18n.T("取消"), i18n.T("关掉预览，什么都不改"), nil, false, func() { act.CancelRefactor(d) })
		when(func() bool { return act.CanRedoRefactor(d) }, func() {
			bannerButton(i18n.T("重新算一遍"), i18n.T("按现在的文件再问一次语言服务器，换掉这个预览"),
				func() string { return act.RedoWaiting(d) }, true, func() { act.RedoRefactor(d) })
		})
		bannerButton(i18n.T("应用改动"), i18n.T("按预览改：开着的文件改编辑器里的（不保存，⌘Z 撤销），没开的写盘（记本地历史，能“撤销上次替换或重构”）"),
			func() string { return act.RefactorWhy(d) }, true, func() { act.ApplyRefactor(d) })
	}
	bar.Children(func() {
		narrow := func() bool { w := size.Get().Width; return w > 0 && w < refactorBarNarrow }
		wui.DynamicOn(narrow, func(narrow bool) { // 窄：按钮放到字下面一行，字有整行宽
			row := style.Of(style.Gap(8), style.Align(style.Center))
			wui.Row().Style(row, style.MinWidth(0)).Children(func() {
				texts()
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
	stale    int // 这个仓库几个文件在预览之后变了
	f        langclient.RefactorFile
	in       bool // 上面有仓库标题，文件行往里缩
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

func refactorItems(act langclient.Mod, d *docs.Doc) (out []refactorItem, sel refactorKey) {
	gs, rows := act.RefactorRows(d)
	sel = refactorKey{false, -1}
	for _, r := range rows {
		g := gs[r.G]
		it := refactorItem{r: g.R, repo: g.Repo, g: r.G}
		if r.Head {
			it.head, it.files, it.n, it.folded, it.stale = true, len(g.Files), g.N, g.Folded, g.Stale
		} else {
			it.f, it.in = g.Files[r.F].Row(), g.Head // 选中的在 sel 里
			if g.Files[r.F].Sel {
				sel = it.key()
			}
		}
		out = append(out, it)
	}
	return out, sel
}

// refactorFiles 是重构预览左边的文件列表（宽 w）：一个仓库一行标题（名字、几处改动，点了收起 / 展开，滚动时贴在顶上），
// 下面是它的文件（文件图标、名字、目录、几处，开着的标“编辑器”，预览之后变了的标警告）。选中的行是右边在看的那个文件；
// ↑ ↓ 换文件，← → 收起 / 展开它所在的仓库，回车把键盘给 diff（toDiff）。
func (m *area) refactorFiles(d *docs.Doc, w func() float32, focused func() bool, toDiff func()) {
	set := m.win.Settings()
	narrow := wui.NewMemo(func() bool { return w() < refactorRowNarrow })
	tiny := wui.NewMemo(func() bool { return w() < refactorRowTiny })
	rows := readList(func() []refactorItem { its, _ := refactorItems(m.lsp, d); return its })
	now := read(func() refactorKey { _, sel := refactorItems(m.lsp, d); return sel })
	cur := wui.NewSignal(now.Peek())
	wui.Watch(now.Get, func(k, _ refactorKey) { cur.Set(k) })
	lk := newListLook(set)
	list := wui.List(rows, refactorItem.key, func(it refactorItem, r wui.ListRow) {
		if it.head {
			m.refactorHead(it, narrow.Get, func() { m.lsp.FoldRefactorRepo(d, it.g) })
			return
		}
		lk.row(r, func() { refactorFileRow(m, it, lk.on(r), narrow.Get, tiny.Get) })
	}).Select(cur).Header(func(it refactorItem) bool { return it.head }).RowLabel(func(it refactorItem) string {
		if it.head {
			label := i18n.Tf("%s（仓库）", it.repo) + i18n.Comma() + i18n.Tn("%d 处改动", it.n)
			if it.stale > 0 {
				label += i18n.Comma() + i18n.Tn("%d 个文件在预览之后变了", it.stale)
			}
			return label
		}
		label := repo.Path(m.wsp.Repos, it.repo, it.f.Rel) + i18n.Comma() + i18n.Tn("%d 处改动", it.f.N) + i18n.Comma() + refactorWhere(it.f)
		if it.f.Why != "" {
			label += i18n.Comma() + it.f.Why
		}
		return label
	}).OnActivate(func(it refactorItem) {
		if !it.head {
			toDiff()
		}
	})
	lookList(lk, list, true).Style(style.Grow(1), style.MinHeight(0), style.Padding(4)).Label(i18n.T("要改的文件"))
	v := viewOf(d)
	fresh := v.list == nil
	list.TrackScroll(v.files())
	if fresh { // 刚开的预览：先看的那个文件不一定在前面；切走再回来的停在原来滚到的地方
		if i := slices.IndexFunc(rows.Peek(), func(it refactorItem) bool { return it.key() == cur.Peek() }); i >= 0 {
			list.ScrollTo(i, 0)
		}
	}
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
		if g.Folded != fold && slices.ContainsFunc(g.Files, func(f langclient.RefactorFile) bool { return f.Sel }) {
			m.lsp.FoldRefactorRepo(d, i)
			return
		}
	}
}

// refactorWhere 是一个文件的改动落在哪：编辑器里（不保存）或磁盘。
func refactorWhere(f langclient.RefactorFile) string {
	if f.Open {
		return i18n.T("编辑器里，不保存")
	}
	return i18n.T("写盘")
}

// refactorHead 是文件列表里一个仓库的标题行，点了 fold（收起 / 展开）。贴在顶上时要不透明的底；narrow 时右边只写数。
func (m *area) refactorHead(it refactorItem, narrow func() bool, fold func()) {
	t := theme()
	el := wui.Row().Style(style.Height(refactorHeadH), style.Padding(0, 6, 0, 2), style.Gap(6), style.Align(style.Center), style.Background(editorBg(t)), style.Cursor(style.CursorPointer)).
		OnClick(fold)
	tooltip(el, it.repo+"\n"+i18n.Tn("%d 个文件", it.files)+" · "+i18n.Tn("%d 处改动", it.n))
	el.Children(func() {
		chevron(iconRow, func() bool { return !it.folded }, it.repo, style.TextColor(t.TextMuted), fold)
		wui.Text(it.repo).Style(style.FontSize(noteFont), style.FontWeight(600), oneLine(), style.Shrink(1))
		wui.Spacer()
		if it.folded && it.stale > 0 { // 收起了：里面有变了的也看得到
			refactorStale(func() bool { return false })
		}
		pill(func() string {
			if narrow() {
				return strconv.Itoa(it.n)
			}
			return i18n.Tn("%d 处改动", it.n)
		}, t.TextMuted, nil)
	})
}

// refactorFileRow 是文件列表的一行：文件图标、名字、灰的目录，右边几处；开着的文件前面多一个“编辑器”（改在编辑器里，不保存；
// narrow 时只画图标，有警告时不画），没开着的写盘，不标。预览之后变了的画警告，原因在提示里。地方不够时先缩目录、再缩名字，右边的不缩。
func refactorFileRow(m *area, it refactorItem, on, narrow, tiny func() bool) {
	f, left := it.f, float32(6)
	if it.in {
		left = 22
	}
	dir, base := path.Split(f.Rel)
	el := wui.Row().Style(style.Height(refactorRowH), style.Padding(0, 6, 0, left), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer))
	tip := f.Rel + "\n" + i18n.Tn("%d 处改动", f.N) + " · " + refactorWhere(f)
	if f.Why != "" {
		tip += "\n" + f.Why
	}
	tooltip(el, tip)
	small := style.Of(style.FontSize(capFont), mutedText(on), style.SingleLine(true))
	el.Children(func() {
		fileGlyph(m.win.Settings(), base, on).Style(style.NoShrink(true))
		wui.Text(base).Style(style.FontSize(bodyFont), onAccentText(on, theme().Text), oneLine(), style.Shrink(1), style.MaxWidth(160))
		if dir != "" {
			wui.Show(func() bool { return !narrow() }, func() {
				wui.Text(strings.TrimSuffix(dir, "/")).Style(small, style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1000))
			})
		}
		wui.Spacer()
		if f.Why != "" {
			refactorStale(on)
		}
		if f.Open {
			wui.Show(func() bool { return f.Why == "" || !narrow() }, func() { refactorTag(on, narrow) }) // 又窄又有警告：让给名字
		}
		wui.Show(func() bool { return !tiny() }, func() {
			wui.Text(strconv.Itoa(f.N)).Style(small, style.NoShrink(true))
		})
	})
}

// refactorStale 是预览之后变了的那一行的警告。
func refactorStale(on func() bool) {
	wui.Icon(iconAlert).Style(style.FontSize(iconRow), style.NoShrink(true), onAccentText(on, barBad.ink(theme())))
}

// refactorTag 是开着的文件那一行的小标签：改在编辑器里（强调色的底、铅笔），不保存；iconOnly 只画图标。
func refactorTag(on, iconOnly func() bool) {
	t := theme()
	wui.Row().Style(chipLook(), style.NoShrink(true), onAccentText(on, t.Text), chipBack(on, accentWash(t))).Children(func() { // 强调色可能是灰的：字用正文色，对比够
		wui.Icon(iconPencil).Style(style.FontSize(iconInline))
		wui.Show(func() bool { return !iconOnly() }, func() {
			wui.Text(i18n.T("编辑器")).Style(style.FontSize(capFont), style.FontWeight(500), style.SingleLine(true))
		})
	})
}
