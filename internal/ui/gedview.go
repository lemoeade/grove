package ui

import (
	"slices"
	"strings"
	"time"
	"unsafe"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 下面三个把 ged 的视图当 docs 的 DiffView、EditorView 用。改视图的方法都接着 Refresh：应用从菜单、命令、跳转里调它们，
// 不经过 ged 的输入。

// gedFindView 是两种视图都有的查找条（在 ged 的 Search 上）和预看（在 Viewport 上）。
type gedFindView struct {
	*ged.Diff
	h *winHook // 画在哪个窗口里
}

// FindShown 是查找条开着、有要找的字。
func (v gedFindView) FindShown() bool       { return v.Find.Open && v.Find.Text != "" }
func (v gedFindView) OpenFind()             { v.Search().Open(); v.Refresh() }
func (v gedFindView) OpenReplace()          { v.Search().OpenReplace(); v.Refresh() }
func (v gedFindView) FindStep(dir int) bool { defer v.Refresh(); return v.Search().Step(dir) }

// Peek 预看第 line 行，露在命令面板下面。
func (v gedFindView) Peek(line int)     { v.Viewport().Peek(line, v.covered()); v.Refresh() }
func (v gedFindView) PeekEnd(back bool) { v.Viewport().PeekEnd(back); v.Refresh() }

// covered 是视图顶上多高被开着的命令面板盖着，左右错开的不算。多算两行：面板的列表这一拍可能刚长出来，还没摆过。
func (v gedFindView) covered() float32 {
	return paletteOver(v.h, v.Bounds())
}

// paletteOver 是开着的命令面板盖着 b 顶上多高（连着下面留的两行）。
func paletteOver(h *winHook, b wui.Rect) float32 {
	if h == nil || !h.palette.Valid() {
		return 0
	}
	p := h.palette.Bounds()
	if p.X >= b.X+b.W || p.X+p.W <= b.X {
		return 0
	}
	return max(0, p.Y+p.H+2*paletteRowH-b.Y)
}

// gedDiffView 把 ged 的 Diff 当 docs.DiffView 交给 Diff 模型（当前那处、跳到哪、查找条都照 ged 的）。
// ged.Diff.Hunks 的转换结果留着，改动没重算就不再拷一遍。
type gedDiffView struct {
	gedFindView
	of    []ged.Hunk // hunks 是照它换的
	hunks []text.DiffHunk
}

func (v *gedDiffView) Hunks() []text.DiffHunk {
	hs := v.Diff.Hunks()
	if len(hs) == 0 {
		v.of, v.hunks = nil, nil
		return nil
	}
	if !sameSlice(hs, v.of) {
		v.of, v.hunks = hs, make([]text.DiffHunk, len(hs))
		for i, h := range hs {
			v.hunks[i] = diffHunk(h)
		}
	}
	return v.hunks
}

// diffHunk 把 ged 的一处改动换成 text 的。
func diffHunk(h ged.Hunk) text.DiffHunk {
	return text.DiffHunk{OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd}
}

// sameSlice 是 a、b 是同一个切片（同一块内存、一样长），不比里面的。
func sameSlice[T any](a, b []T) bool {
	return len(a) == len(b) && unsafe.SliceData(a) == unsafe.SliceData(b)
}

// 当前那处、跳到哪处在 ged 的 HunkNav 上。
func (v *gedDiffView) Current() (cur int, inside bool) { return v.HunkNav().Current() }
func (v *gedDiffView) NextHunk(dir int) int            { return v.HunkNav().Next(dir) }
func (v *gedDiffView) GoToHunk(i int)                  { v.HunkNav().Jump(i); v.Refresh() }
func (v *gedDiffView) GoToLine(line int)               { v.Diff.GoToLine(line); v.Refresh() }

// gedEdView 把 ged 的单栏编辑器当 docs.EditorView 交给标签。
type gedEdView struct{ gedFindView }

// 滚动、行和屏幕行的换算在 ged 的 Viewport 上。
func (v gedEdView) VisibleLines() (first, last int)  { return v.Viewport().VisibleLines() }
func (v gedEdView) TopLine() (line float64, ok bool) { return v.Viewport().TopLine() }
func (v gedEdView) RowOf(line float64) float64       { return v.Viewport().RowOf(line) }
func (v gedEdView) LineAtRow(r float64) float64      { return v.Viewport().LineAtRow(r) }
func (v gedEdView) ScrollToLineFrac(line float64) {
	v.Viewport().ScrollToLineFrac(line)
	v.Refresh()
}
func (v gedEdView) ScrollToLine(line int) { v.Viewport().ScrollToLine(line); v.Refresh() }

func (v gedEdView) Command(cmd text.Command) bool { defer v.Refresh(); return v.Diff.Command(cmd) }
func (v gedEdView) FoldImports() bool             { defer v.Refresh(); return v.Diff.FoldImports() }

// diffState 是 Diff 画成什么样要看的应用状态：变了就让 ged 重来一遍。
type diffState struct {
	model                                 *docs.DiffModel
	oldBuf, newBuf                        *text.Buffer
	lang                                  *text.Language // 新的一边的语言：能改的 Diff 和文件标签是同一个缓冲区，那边状态栏上能换
	old, new                              uint64         // 两边缓冲区的版本
	layout                                ged.Layout
	actions, unified, full, trim, editing bool // unified 是现在排成了一栏（layout 可能是看宽度定的）
	sel                                   text.DiffLineRange
	picked                                bool
	label, whitespace, indent             string
	tab                                   int
	typing                                ged.Typing
	sticky, wrap                          bool
	lineHeight                            float32
	ops                                   hunkOps
}

// gedDiff 建 ged 的 Diff（并排、统一、就地编辑），返回视图本身（好交键盘）：内容取 DiffModel 的两个缓冲区，颜色见
// diffstyle.go。actions（nil 是没有）是每块上放暂存 /
// 取消暂存 / 丢弃、能点行号选行：只有 Diff 标签按改动的种类有，替换预览、重构预览、比较没有。
func (m *area) gedDiff(d *docs.Doc, actions func() bool) wui.Element {
	h, v := hook(), edViewOf(d)
	g := v.differ()
	v.diffView.h = h
	if actions == nil {
		actions = func() bool { return false }
	}
	state := read(func() diffState { return diffStateOf(m.win, m.md, m.repos, d, actions()) })
	onBeat(func() { // 刚读出来、切了局部 / 全文：把光标所在（还没动过就是第一处；替换预览从一处进来的是那一处的）那处滚进视图
		if d.DiffModel == nil {
			return
		}
		if !actions() {
			app.ClearSelectedLines(d)
		}
		if line, ok := d.TakeHunkFocus(); ok {
			v.focusHunk = line
			g.Refresh()
		}
		if d.TakeHunkShow() {
			v.showHunk = true
			g.Refresh()
		}
	})
	font := read(m.md.EditorFont)
	base := wui.NewMemoFunc(func() ged.Style { return diffBaseStyle(m.win, m.ed, m.ops, m.search, d, font.Get()) }, func(_, _ ged.Style) bool { return false })
	type place struct {
		cur    int
		narrow bool
		left   float32
	}
	at := place{cur: -2}
	placed := func() {
		// 滚动会换当前那处、变窄会换成一栏、中间那道线拖得动：底栏、标签条上的按钮、两栏上面的名字跟着
		cur, _, _ := app.HunkPos(d)
		if now := (place{cur, g.Narrow(), g.LeftWidth()}); now != at {
			at = now
			h.changed()
		}
	}
	el := ged.View(g, func() ged.Style {
		st := state.Get()
		s := base.Get()
		s.Placed = placed
		if st.model != nil {
			diffSync(v, st)
			diffLiveStyle(&s, st)
		}
		return s
	})
	ctxMenu(el, func(mn menu) {
		if !g.ContextMenu().None() {
			m.menus.gedMenu(mn, d)
		}
	})
	return el
}

func diffStateOf(win *app.Window, actMD app.MDMod, actRepos app.ReposMod, d *docs.Doc, actions bool) diffState {
	m := d.DiffModel
	if m == nil {
		return diffState{}
	}
	set := win.Settings()
	st := diffState{model: m, oldBuf: m.Old, newBuf: m.New, lang: m.New.Language(), old: m.Old.Version(), new: m.New.Version(), actions: actions, layout: diffLayoutOf(win, m), unified: edViewOf(d).differ().Unified(),
		full: win.Lay.FullDiff, trim: win.Lay.DiffTrim, editing: m.Editable, label: d.Where(), whitespace: set.Whitespace,
		sticky: !set.NoStickyScroll, wrap: actMD.WrapOf(d), lineHeight: set.LineHeight, ops: hunkOpsOf(d)}
	st.sel, st.picked = m.SelectedLines()
	if m.Editable {
		st.indent = actRepos.DocIndent(d)
		st.tab, _ = actMD.IndentOf(d)
		st.typing = typingOf(set, d, st.lang)
	}
	return st
}

// diffLayoutOf 是 m 该怎么排：一边是空的只列另一边（不然一半宽度是斜纹），别的听选的，没选过看放不放得下。
func diffLayoutOf(win *app.Window, m *docs.DiffModel) ged.Layout {
	switch lay := win.Lay.Diff; {
	case m.OneSided():
		return ged.LayoutOne
	case lay == workspace.DiffUnified:
		return ged.LayoutUnified
	case lay == workspace.DiffSplit:
		return ged.LayoutSplit
	default:
		return ged.LayoutAuto
	}
}

// diffSync 把模型现在的样子给 ged：两边的内容、怎么折、怎么排，和要滚到的那处改动。
func diffSync(v *edView, st diffState) {
	m, g := st.model, v.diff
	m.Present(st.actions)
	lang := m.New.Language()
	if lang == nil {
		lang = m.Old.Language()
	}
	g.SetBuffers(m.Old, m.New, lang)
	g.Collapse().SetFull(st.full)
	g.SetIgnoreTrim(st.trim)
	g.SetLayout(st.layout)
	m.Attach(v.diffView, st.trim) // 从这以后改动、当前那处、跳到哪处都问 ged（按它的对齐）
	switch f := v.focusHunk; {
	case f > 0:
		g.HunkNav().GoTo(g.HunkNav().AtLine(1, f-1))
	case f < 0 && !g.HunkNav().Refocus():
		g.HunkNav().GoTo(0)
	}
	if v.showHunk {
		g.HunkNav().Show()
	}
	v.focusHunk, v.showHunk = 0, false
}

// diffBaseStyle 是 Diff 的样子里不跟着状态变的：颜色、字、回调（用不上的由 diffLiveStyle 去掉）。
func diffBaseStyle(win *app.Window, actEd app.EdMod, actOps app.OpsMod, actSearch app.SearchMod, d *docs.Doc, font wui.Font) ged.Style {
	g := edViewOf(d).diff
	s := gedStyle(font, theme())
	s.HunkBar = func(bar wui.Element, _ int, h ged.Hunk) { hunkActions(actOps, d, bar, diffHunk(h)) }
	// 点行号选行（行级暂存）：选中的行记在 DiffModel 里，底下那栏、暂存选中的行读它
	s.Lines = func() (side, start, end int, ok bool) {
		r, ok := d.DiffModel.SelectedLines()
		return int(r.Side), r.Start, r.End, ok
	}
	s.SetLines = func(side, start, end int, ok bool) {
		d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffSide(side), Start: start, End: end}, ok)
	}
	s.LineSel, s.LineMark = accentRows(theme()), accentInk(theme())
	s.FoldScope = func(old int) (mark, txt string) { // 折叠条上写下面那处改动所在的函数
		txt, kind := scopeAt(d, old)
		if txt != "" && kind != outline.Heading { // 标题那行自己带着 #
			mark = symbolGlyph(kind)
		}
		return mark, txt
	}
	s.Copy, s.Paste, s.Others = win.Proc.CopyCode, win.Proc.ReadCode, shownEds(actEd)
	s.Bindings = win.Proc.Keys().DiffEditBindings() // 和文件标签的编辑器一张键位表（改过的键一起变）
	s.Fallback = func(cmd text.Command) bool {      // ged 自己不做的：跳改动（要会换文件）、暂存和丢弃，丢弃光标所在的那一块
		if diffCommand(actOps, d, cmd) {
			return true
		}
		line, _, ok := g.Caret()
		return cmd == text.RevertHunk && ok && actOps.RevertDiffHunk(d, line)
	}
	s.Chord = actEd.RunChord
	s.Denied = func() { actOps.SayDiffLocked(d) }
	s.Guides = true                       // 和编辑器一样画缩进参考线
	s.Changed = hook().changed            // 拖着选字、选行不经过 observe，自己说一声
	gedSticky(&s, g, d.DiffStickyOutline) // 两边各按各的大纲吸（和编辑器的一样，outline.Tree.Sticky 定吸哪几个）
	s.FindBar = func(bar wui.Element) { gedFindBar(bar, g, i18n.T("在 Diff 里查找"), actSearch) }
	s.Keys = func(ev ged.InputEvent) bool { return gedKeys(actOps, win.Proc.Keys().DiffBindings(), d, ev) }
	return s
}

// diffLiveStyle 加上跟着状态变的，去掉现在用不上的。
func diffLiveStyle(s *ged.Style, st diffState) {
	s.Label, s.Whitespace, s.Wrap, s.LineHeight = st.label, st.whitespace, st.wrap, st.lineHeight
	if st.actions {
		s.HunkBarW = hunkBarW(st.ops)
	} else {
		s.HunkBar, s.Lines, s.SetLines = nil, nil, nil
	}
	if st.editing { // 新的一边就是磁盘上那个文件的缓冲区（BindDiffEdit 接的），打字、撤销都在它上面
		s.Buf, s.Indent, s.Tab, s.Typing, s.Denied = st.model.New, st.indent, st.tab, st.typing, nil
	} else {
		s.Paste = nil // Bindings、Fallback 留着：没有光标也能用 ⌘F8 跳改动
	}
	if !st.sticky {
		s.Sticky = nil
	}
}

// gedSticky 给 g 的样子挂上粘性滚动和底下的阴影。outlineOf 按侧给大纲；大文件刚打过字时先给旧的和还要等多久，
// 到时候再来一遍。
func gedSticky(s *ged.Style, g *ged.Diff, outlineOf func(side int, now time.Time) (*outline.Tree, time.Duration)) {
	c := wui.Current()
	waiting := false
	s.Sticky = func(side int, rowLine func(k int) int, n int) []int {
		tree, wait := outlineOf(side, c.Now())
		if wait > 0 && !waiting {
			waiting = true
			c.After(wait, func() { waiting = false; g.Refresh() })
		}
		if tree == nil {
			return nil
		}
		idx := tree.Sticky(rowLine, n, nil)
		out := make([]int, len(idx))
		for i, k := range idx {
			out[i] = tree.Flat[k].Line
		}
		return out
	}
	s.StickyShadow = lowShade(theme())
}

// gedMenu 是 ged 的 Diff 的右键菜单，照 VS Code 的 Diff 编辑器：剪切 / 复制 / 粘贴 / 全选；指针下那处改动的暂存 / 取消暂存 / 丢弃，
// 选中的行的；复制这一行；查找、上 / 下一处；在编辑器中打开这一行；统一、全文、软换行；路径。
// 对着的是右键按下的那一处（ged.Diff.ContextMenu().Spot），不一定是当前标签，所以动作都按 d 做。
func (c *ctxMenus) gedMenu(m menu, d *docs.Doc) {
	g, st := edViewOf(d).diff, d.DiffModel
	if g == nil || st == nil {
		return
	}
	sp := g.ContextMenu().Spot()
	cur := c.ed.CurrentDoc() == d
	item := func(id, why string) menuItem { return cmdItemHere(m, id, app.MenuLabel(id), why, cur) }
	diffEditItems(m, g, sp)
	foldItems(m, g, sp.Fold)
	if hs := g.Hunks(); st.HunkActions && sp.Hunk >= 0 && sp.Hunk < len(hs) {
		c.hunkItems(m, d, diffHunk(hs[sp.Hunk]), cur)
	}
	linesItems(c.ops, m, d, cur)
	c.wholeItems(m, d, cur)
	m.Separator()
	if t, ok := g.ContextMenu().SpotLine(); ok {
		label := i18n.T("复制这一行")
		if sp.Side == 0 {
			label = i18n.T("复制旧版本的这一行")
		}
		m.Item(label).Do(func() { c.win.Proc.CopyText(t) })
	}
	item("edit.find", "").Do(func() {
		g.Search().Open()
		g.Refresh()
	})
	item("diff.nextHunk", c.ops.GoToHunkWhy(d, 1)).Do(func() { c.ops.GoToHunk(d, 1) })
	item("diff.prevHunk", c.ops.GoToHunkWhy(d, -1)).Do(func() { c.ops.GoToHunk(d, -1) })
	if r := c.ed.RepoOf(d); r != nil && d.OpensInWorkTree() {
		m.Item(i18n.T("在编辑器中打开这一行")).Do(func() { c.ed.OpenAt(r, d.Rel, docs.Jump{Line: sp.New}, true) })
	}
	m.Separator()
	one := emptyWhy(st.OneSided(), "只有一边有内容，只显示一栏")
	item("diff.unified", one).Checked(c.ed.DiffUnified(d)).Do(c.ed.ToggleLayout)
	item("diff.full", one).Checked(!c.win.Lay.FullDiff).Do(c.ed.ToggleScope)
	item("diff.ignoreTrim", "").Checked(c.win.Lay.DiffTrim).Do(c.ed.ToggleDiffTrim)
	item("view.softWrap", "").Checked(c.md.WrapOf(d)).Do(func() { c.md.ToggleWrapOf(d) })
	c.pathItems(m, d)
}

// gedRun 是在 g 上跑一条编辑菜单的命令（菜单项用）。
func gedRun(g *ged.Diff, cmd string) func() {
	return func() {
		g.Run(cmd)
		g.Refresh()
	}
}

// diffEditItems 是 Diff 右键菜单最上面的撤销、重做、剪切、复制、粘贴、全选；只看的 Diff 只有复制、全选。
func diffEditItems(m menu, g *ged.Diff, sp ged.Spot) {
	_, _, caret := g.Caret()
	edit, picked := g.CanEdit(), g.HasSelection()
	if edit { // 就地编辑：撤销、重做走编辑菜单那条路（ged 按连着打的一组撤）
		m.Item(i18n.T("撤销")).Shortcut(wui.Super, wui.KeyZ).Do(gedRun(g, "undo"))
		m.Item(i18n.T("重做")).Shortcut(wui.Super|wui.Shift, wui.KeyZ).Do(gedRun(g, "redo"))
		m.Separator()
		m.Item(i18n.T("剪切")).Shortcut(wui.Super, wui.KeyX).Disabled(!caret || sp.Side != 1).Do(gedRun(g, "cut"))
	}
	m.Item(i18n.T("复制")).Shortcut(wui.Super, wui.KeyC).Disabled(!picked && !(caret && sp.Side == 1)).Do(gedRun(g, "copy"))
	if edit {
		m.Item(i18n.T("粘贴")).Shortcut(wui.Super, wui.KeyV).Disabled(!caret && !(picked && sp.Side == 1)).Do(gedRun(g, "paste"))
	}
	m.Item(i18n.T("全选")).Shortcut(wui.Super, wui.KeyA).Do(gedRun(g, "selectAll"))
}

// foldItems 是按在折叠条（第 fold 行）上时的：VS Code 那样整段展开，或往下 / 往上再露 20 行。
func foldItems(m menu, g *ged.Diff, fold int) {
	n := g.FoldSize(fold)
	if n <= 0 {
		return
	}
	more := func(dir int) func() {
		return func() {
			g.Collapse().ExpandMore(fold, dir)
			g.Refresh()
		}
	}
	m.Separator()
	m.Item(i18n.Tn("展开这 %d 行", n)).Do(more(0))
	up, down := g.Collapse().Dirs(fold)
	if up {
		m.Item(i18n.Tf("往下展开 %d 行", ged.FoldStep)).Do(more(-1))
	}
	if down {
		m.Item(i18n.Tf("往上展开 %d 行", ged.FoldStep)).Do(more(1))
	}
}

// hunkItems 是指针下那处改动 h 的暂存 / 取消暂存 / 丢弃。菜单开着时 diff 可能重读过，同样的行号指着别的行：
// 点的时候那里不是开菜单时的那处改动了就不做，说一声。键（here）选了行时管的是那几行，写在 linesItems 的几项上。
func (c *ctxMenus) hunkItems(m menu, d *docs.Doc, h text.DiffHunk, here bool) {
	here = here && !app.LinesPicked(d)
	was := hunkText(d, h)
	do := func(op func(*docs.Doc, text.DiffHunk)) func() {
		return func() {
			if d.DiffModel == nil || !slices.Contains(d.DiffModel.Hunks(), h) || hunkText(d, h) != was {
				c.app.SayNot(i18n.T("这一块已经和磁盘上的对不上了，等 diff 重读后再试"))
				return
			}
			op(d, h)
		}
	}
	stage, unstage, discard := app.HunkOps(d)
	m.Separator()
	if stage {
		cmdItemHere(m, "diff.stageLines", i18n.T("暂存这一块"), "", here).Do(do(c.ops.StageHunk))
	}
	if unstage {
		cmdItemHere(m, "diff.unstageLines", i18n.T("取消暂存这一块"), "", here).Do(do(c.ops.UnstageHunk))
	}
	if discard {
		cmdItemHere(m, "diff.discardLines", discardLabel(d, i18n.T("丢弃这一块")), "", here).Do(do(func(d *docs.Doc, h text.DiffHunk) { discardHunk(c.ops, d, h) }))
	}
}

// hunkText 是 d 的改动 h 两边的文字。
func hunkText(d *docs.Doc, h text.DiffHunk) [2]string {
	lines := func(b *text.Buffer, from, to int) string {
		return strings.Join(text.LinesRange(b.Snapshot(), from, to), "\n")
	}
	return [2]string{lines(d.DiffModel.Old, h.OldStart, h.OldEnd), lines(d.DiffModel.New, h.NewStart, h.NewEnd)}
}

// wholeItems 是没有一处处可分的 Diff（未跟踪、新加、删掉的文件）整个文件的暂存 / 取消暂存 / 丢弃，做完还停在这个标签上。
func (c *ctxMenus) wholeItems(m menu, d *docs.Doc, here bool) {
	if !d.IsChangeDiff() {
		return
	}
	acts := slices.DeleteFunc(fileActs(d.Change.Kind, false), func(f fileAct) bool { return !c.ops.CanDoFile(d, f.act) })
	for i, f := range acts {
		if i == 0 {
			m.Separator()
		}
		cmdItemHere(m, f.id, f.label, "", here).Do(func() { c.ops.DoChange(d, f.act) })
	}
}

// linesItems 是选中的行的暂存 / 取消暂存 / 丢弃；没选行时没有。
func linesItems(actOps app.OpsMod, m menu, d *docs.Doc, here bool) {
	stage, unstage, discard := app.LinesOps(d)
	if !stage && !unstage && !discard {
		return
	}
	m.Separator()
	if stage {
		cmdItemHere(m, "diff.stageLines", i18n.T("暂存选中的行"), "", here).Do(func() { actOps.StageLines(d) })
	}
	if unstage {
		cmdItemHere(m, "diff.unstageLines", i18n.T("取消暂存选中的行"), "", here).Do(func() { actOps.UnstageLines(d) })
	}
	if discard {
		cmdItemHere(m, "diff.discardLines", discardLabel(d, i18n.T("丢弃选中的行")), "", here).Do(func() { discardLines(actOps, d) })
	}
}

// discardLabel 是丢弃的菜单项：能改的 Diff 里丢弃能撤销、不问，没有省略号。
func discardLabel(d *docs.Doc, s string) string {
	if app.DiffEditable(d) {
		return s
	}
	return s + "…"
}

// discardHunk / discardLines 丢弃一块、选中的行；能改的 Diff 把键盘要回来，接着 ⌘Z 就能撤销。
func discardHunk(actOps app.OpsMod, d *docs.Doc, h text.DiffHunk) {
	actOps.DiscardHunk(d, h)
	focusEditable(d)
}

func discardLines(actOps app.OpsMod, d *docs.Doc) {
	actOps.DiscardLines(d)
	focusEditable(d)
}

func focusEditable(d *docs.Doc) {
	if g := edViewOf(d).diff; g != nil && app.DiffEditable(d) {
		g.Focus()
		g.Refresh()
	}
}

// gedKeys 是只看的 Diff 有焦点时界面这边接的键：Diff 自己的命令现在的键（默认 J / K 跳改动，bindings 里的）；
// 查找条开着时 Esc 关掉它。⌘F / ⌘G 视图不接，走窗口上登记的 edit.find / edit.findNext。
func gedKeys(actOps app.OpsMod, bindings []text.Binding, d *docs.Doc, ev ged.InputEvent) bool {
	mods := ev.Mods & keyMods
	if g := edViewOf(d).diff; ev.Key == wui.KeyEscape && mods == 0 && g.Find.Open {
		g.Search().Close()
		return true
	}
	for _, b := range bindings {
		if b.ThenKey == 0 && b.Key == ev.Key && b.Mods == mods {
			return diffCommand(actOps, d, b.Command)
		}
	}
	return false
}

const keyMods = wui.Shift | wui.Ctrl | wui.Alt | wui.Super

// diffCommand 做 Diff 自己的命令：跳改动，暂存、取消暂存、丢弃当前改动或选中的行；不是这几个返回假。
func diffCommand(actOps app.OpsMod, d *docs.Doc, cmd text.Command) bool {
	switch {
	case cmd == text.NextHunk:
		actOps.GoToHunk(d, 1)
	case cmd == text.PreviousHunk:
		actOps.GoToHunk(d, -1)
	case text.ForDiff(cmd):
		actOps.DoChange(d, cmd)
	default:
		return false
	}
	return true
}

// gedStyle 是 ged 的 Diff 按 Grove 的主题的样子。
func gedStyle(font wui.Font, t *wui.Theme) ged.Style {
	ct := fullCodeTheme(t)
	return gedStyleBase(t, ct, font)
}
