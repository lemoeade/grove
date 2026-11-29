package ui

import (
	"path"
	"strconv"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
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
func refactorContent(win *app.Window, wsp *app.Workspace, actEd app.EdMod, actGit app.GitMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, actWin app.WinMod, c *wui.Context, d *docs.Doc, focused bool) {
	refactorBar(actLSP, c, d)
	row := wui.Row(c).Grow(1).MinHeight(0).AlignItems(wui.Stretch)
	w := float32(refactorListW)
	if bw := row.Bounds().W; bw > 0 {
		w = min(w, max(refactorListMin, bw*0.4))
	}
	row.Children(func() {
		toDiff := refactorFiles(win.Settings(), wsp.Repos, wsOf(win, wsp), actLSP, actWin, c, d, w, focused)
		wui.Column(c).Grow(1).Basis(0).MinWidth(0).MinHeight(0).Children(func() {
			switch {
			case d.Info != "":
				message(c, iconAlert, d.Info, "", c.Theme().TextMuted)
			case d.DiffModel != nil:
				diffLook(win.Layout(), d)
				d.DiffModel.HunkActions, d.DiffModel.LineSelection = false, false
				if toDiff && viewOf(d).diff != nil {
					viewOf(d).diff.Focus()
				}
				gedDiff(win, wsp, actEd, actGit, actMD, actOps, actRepos, c, d)
			default:
				wui.Spacer(c).Grow(1)
			}
		})
	})
	diffFooter(actEd.RepoOf, c, d)
}

// refactorBarActs 是 refactorBar 要语言服务器模块做的事（app.LSPMod 满足它）。
type refactorBarActs interface {
	ApplyRefactor(d *docs.Doc)
	CancelRefactor(d *docs.Doc)
	RefactorEffect(d *docs.Doc) string
	RefactorSummary(d *docs.Doc) string
	RefactorTitle(d *docs.Doc) string
	RefactorWhy(d *docs.Doc) string
}

// refactorBar 是重构预览上面的一条：第一行是这次编辑的名字和计数（几处改动 · 几个文件 · 几个仓库），第二行说按“应用”会怎样
// （开着的几个改在编辑器里、不保存，没开着的几个写盘）。不能应用时（核对没过、开着的文件之后又改了、用过了）换成警告色，
// 写“不能应用”和原因，“应用”灰掉。右边“取消”（关掉预览，什么都不写）和主按钮“应用”。
func refactorBar(act refactorBarActs, c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	why := act.RefactorWhy(d)
	bg, ic, icFg := bannerFill(t), iconReplace, t.TextMuted
	head, headFg, sub := act.RefactorTitle(d), t.Text, act.RefactorSummary(d)
	line := act.RefactorEffect(d)
	if why != "" {
		bg, ic, icFg = t.Warning.Alpha(0.14), iconAlert, t.Warning
		head, headFg, sub, line = i18n.T("不能应用"), t.Warning, act.RefactorTitle(d), why
	}
	bar := wui.Column(c).Padding(6, 10).Gap(6).Shrink(0).Background(bg).BorderWidth(0, 0, 1, 0).BorderColor(t.Border)
	bw := bar.Bounds().W
	narrow := bw > 0 && bw < refactorBarNarrow // 窄：按钮放到字下面一行，字有整行宽
	headMax := float32(420)
	if bw > 0 {
		headMax = min(headMax, bw*0.6)
	}
	text := func() {
		wui.Icon(c, ic).FontSize(iconTool).TextColor(icFg).Shrink(0)
		wui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			if narrow { // 窄：名字、计数各占一行
				wui.Text(c, head).FontSize(noteFont).FontWeight(600).TextColor(headFg).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(head)
				if sub != "" {
					wui.Text(c, sub).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(sub)
				}
			} else {
				wui.Row(c).Gap(8).AlignItems(wui.Baseline).MinWidth(0).Children(func() {
					wui.Text(c, head).FontSize(noteFont).FontWeight(600).TextColor(headFg).SingleLine().Ellipsis("…").MinWidth(0).Shrink(0).MaxWidth(headMax).Tooltip(head)
					if sub != "" {
						wui.Text(c, sub).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Tooltip(sub)
					}
				})
			}
			if line != "" {
				fg := t.TextMuted
				if why != "" {
					fg = t.Text
				}
				lines := 2
				if narrow {
					lines = 3
				}
				wui.Text(c, line).FontSize(11.5).TextColor(fg).MaxLines(lines).Ellipsis("…").MinWidth(0).Tooltip(line)
			}
		})
	}
	buttons := func() {
		if bannerButton(c.Key("cancel"), i18n.T("取消"), i18n.T("关掉预览，什么都不改"), "", false) {
			act.CancelRefactor(d)
		}
		if bannerButton(c.Key("apply"), i18n.T("应用改动"),
			i18n.T("按预览改：开着的文件改编辑器里的（不保存，⌘Z 撤销），没开的写盘（记本地历史，能“撤销上次替换或重构”）"), why, true) {
			act.ApplyRefactor(d)
		}
	}
	bar.Children(func() {
		if narrow {
			wui.Row(c).Gap(10).AlignItems(wui.Center).MinWidth(0).Children(text)
			wui.Row(c).Gap(10).AlignItems(wui.Center).Justify(wui.End).Children(buttons)
			return
		}
		wui.Row(c).Gap(10).AlignItems(wui.Center).MinWidth(0).Children(func() {
			text()
			buttons()
		})
	})
}

// refactorFilesLSPActs 是 refactorFiles 要语言服务器模块做的事（app.LSPMod 满足它）。
type refactorFilesLSPActs interface {
	FoldRefactorRepo(d *docs.Doc, g int)
	RefactorGroups(d *docs.Doc) []app.RefactorGroup
	RefactorRows(d *docs.Doc) ([]app.RefactorGroup, []app.RefactorRow)
	RefactorSel(d *docs.Doc) *int
	SelectRefactorRow(d *docs.Doc, row int)
}

// refactorFilesWinActs 是 refactorFiles 要窗口模块做的事（app.WinMod 满足它）。
type refactorFilesWinActs interface {
	TakeFocus(to app.FocusTarget) bool
}

// refactorFiles 是重构预览左边的文件列表（宽 w）：一个仓库一行标题（名字、几处改动，点了收起 / 展开，滚动时贴在顶上），
// 下面是它的文件（文件图标、名字、目录、几处，标出改在哪：编辑器里不保存 / 写盘）。选中的行是右边在看的那个文件；
// ↑ ↓ 换文件，回车返回 true（把键盘给 diff）。
func refactorFiles(set *workspace.Settings, repos []*app.Repo, ws *wsView, actLSP refactorFilesLSPActs, actWin refactorFilesWinActs, c *wui.Context, d *docs.Doc, w float32, focused bool) bool {
	t := c.Theme()
	sel := actLSP.RefactorSel(d)
	gs, rows := actLSP.RefactorRows(d)
	if sel == nil {
		wui.Box(c).Width(w).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(t.Border)
		return false
	}
	v := ws
	if v.refactorDoc != d {
		v.refactorDoc, v.refactorList = d, wui.ListState{}
	}
	st := &v.refactorList
	st.Selected = sel
	st.Key = func(i int) any {
		r := rows[i]
		if r.Head {
			return "repo\x00" + gs[r.G].Repo
		}
		return gs[r.G].Files[r.F].I
	}
	st.Header = func(i int) bool { return rows[i].Head }
	st.Label = func(i int) string {
		r := rows[i]
		g := gs[r.G]
		if r.Head {
			return i18n.Tf("%s（仓库）", g.Repo) + i18n.Comma() + i18n.Tn("%d 处改动", g.N)
		}
		f := g.Files[r.F]
		return g.Repo + "/" + f.Rel + i18n.Comma() + i18n.Tn("%d 处改动", f.N) + i18n.Comma() + refactorWhere(f)
	}
	l := newListLook(set, c, rowRadius)
	var list wui.Element
	fold := -1
	wui.Column(c).Width(w).Shrink(0).MinHeight(0).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Children(func() {
		l.build(c, func() {
			list = wui.List(c.Key("files"), st, len(rows)).Grow(1).MinHeight(0).PaddingX(4).PaddingY(4).
				Label(i18n.T("要改的文件")).Rows(l.rows(func(row wui.ListRow) {
				r := rows[row.Index]
				if r.Head {
					if refactorHead(repos, row.Context, gs[r.G], w < refactorRowNarrow) {
						fold = r.G
					}
					return
				}
				refactorFileRow(set, row, gs[r.G].Files[r.F], w < refactorRowNarrow, w < refactorRowTiny)
			}))
		})
	})
	if fold >= 0 { // 列表建完再改行
		actLSP.FoldRefactorRepo(d, fold)
		c.Invalidate()
	}
	if list.Changed() {
		actLSP.SelectRefactorRow(d, *st.Selected)
	}
	if focused && actWin.TakeFocus(app.FocusEditor) {
		st.Focus(c)
	}
	if st.Focused(c) {
		st.OnShortcut(c, 0, wui.KeyLeft, func() { refactorFoldSel(actLSP.FoldRefactorRepo, actLSP.RefactorGroups, d, rows, true) })
		st.OnShortcut(c, 0, wui.KeyRight, func() { refactorFoldSel(actLSP.FoldRefactorRepo, actLSP.RefactorGroups, d, rows, false) })
	}
	return list.Submitted()
}

// refactorFoldSel 是列表有键盘时的 ← →：收起 / 展开选中的文件所在的仓库。
func refactorFoldSel(foldRefactorRepo func(d *docs.Doc, g int), refactorGroups func(d *docs.Doc) []app.RefactorGroup, d *docs.Doc, rows []app.RefactorRow, fold bool) {
	gs := refactorGroups(d)
	for _, r := range rows {
		if !r.Head && gs[r.G].Files[r.F].Sel && gs[r.G].Folded != fold {
			foldRefactorRepo(d, r.G)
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

// refactorHead 是文件列表里一个仓库的标题行，返回它是不是被点了（收起 / 展开）。贴在顶上时要不透明的底；narrow 时右边只写数。
func refactorHead(repos []*app.Repo, c *wui.Context, g app.RefactorGroup, narrow bool) bool {
	t := c.Theme()
	el := wui.Row(c).Height(refactorHeadH).Padding(0, 6, 0, 2).Gap(6).AlignItems(wui.Center).Background(cardBg(t)).
		Cursor(wui.CursorPointer)
	tooltip(c, el, g.Repo+"\n"+i18n.Tn("%d 个文件", len(g.Files))+" · "+i18n.Tn("%d 处改动", g.N))
	clicked := el.Clicked()
	el.Children(func() {
		chevron(c, iconRow, !g.Folded, g.Repo, t.TextMuted, func() { clicked = true })
		if g.R != nil {
			repoDot(repos, c, g.R, false)
		}
		wui.Text(c, g.Repo).FontSize(noteFont).FontWeight(600).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		wui.Spacer(c).Grow(1)
		n := i18n.Tn("%d 处改动", g.N)
		if narrow {
			n = strconv.Itoa(g.N)
		}
		pill(c, n, t.TextMuted, false).Shrink(0)
	})
	return clicked
}

// refactorFileRow 是文件列表的一行：文件图标、名字、灰的目录，右边几处和改在哪（编辑器 / 磁盘；narrow 时只画图标）。
// 地方不够时先缩目录、再缩名字，右边的数和标签不缩。
func refactorFileRow(set *workspace.Settings, row wui.ListRow, f app.RefactorFile, narrow, tiny bool) {
	c := row.Context
	t := c.Theme()
	sel := onAccent(set, row.Selected())
	fg, muted := t.Text, t.TextMuted
	if sel {
		fg, muted = t.AccentText, t.AccentText.Alpha(0.75)
	}
	dir, base := path.Split(f.Rel)
	el := wui.Row(c).Height(refactorRowH).Padding(0, 6, 0, 22).Gap(6).AlignItems(wui.Center).Cursor(wui.CursorPointer)
	tooltip(c, el, f.Rel+"\n"+i18n.Tn("%d 处改动", f.N)+" · "+refactorWhere(f))
	el.Children(func() {
		fileGlyph(set, c, base, sel).Shrink(0)
		wui.Text(c, base).FontSize(bodyFont).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).MaxWidth(160)
		if dir != "" && !narrow {
			wui.Text(c, trimSlash(dir)).FontSize(11).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1000)
		}
		wui.Spacer(c).Grow(1)
		if !tiny {
			wui.Text(c, strconv.Itoa(f.N)).FontSize(11).TextColor(muted).SingleLine().Shrink(0)
		}
		refactorTag(c, f, sel, narrow)
	})
}

// refactorTag 是文件行右边的小标签：开着的文件改在编辑器里（强调色的底、铅笔，不保存），没开着的写盘（灰、软盘）；iconOnly 只画图标。
func refactorTag(c *wui.Context, f app.RefactorFile, onAccent, iconOnly bool) {
	t := c.Theme()
	ic, text, fg, bg := iconSave, i18n.T("磁盘"), t.TextMuted, quietFill(t)
	if f.Open {
		ic, text, fg, bg = iconPencil, i18n.T("编辑器"), t.Text, t.Accent.Alpha(0.2) // 强调色可能是灰的：字用正文色，对比够
	}
	if onAccent {
		fg, bg = t.AccentText, t.AccentText.Alpha(0.22)
	}
	wui.Row(c).Gap(3).AlignItems(wui.Center).Padding(1, 6).Radius(999).Background(bg).Shrink(0).Children(func() {
		wui.Icon(c, ic).FontSize(iconInline).TextColor(fg)
		if !iconOnly {
			wui.Text(c, text).FontSize(10.5).FontWeight(500).TextColor(fg).SingleLine()
		}
	})
}

// trimSlash 去掉目录末尾的 "/"。
func trimSlash(dir string) string {
	if len(dir) > 0 && dir[len(dir)-1] == '/' {
		return dir[:len(dir)-1]
	}
	return dir
}
