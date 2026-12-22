package ui

import (
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/egoist/mygo/style"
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

// gedFindView 是两种视图都有的查找条，在 ged 的 Search 上。
type gedFindView struct{ *ged.Diff }

// FindShown 是查找条开着、有要找的字。
func (v gedFindView) FindShown() bool       { return v.Find.Open && v.Find.Text != "" }
func (v gedFindView) OpenFind()             { v.Search().Open(); v.Refresh() }
func (v gedFindView) OpenReplace()          { v.Search().OpenReplace(); v.Refresh() }
func (v gedFindView) FindStep(dir int) bool { defer v.Refresh(); return v.Search().Step(dir) }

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
	})
	font := read(m.md.EditorFont)
	base := wui.NewMemoFunc(func() ged.Style { return diffBaseStyle(m.win, m.ops, d, font.Get()) }, func(_, _ ged.Style) bool { return false })
	at, one, narrow := -2, false, false // 上次摆好时的当前那处、是不是一栏、放不放得下两栏
	placed := func() {
		// 滚动会换当前那处、变窄会换成一栏：底栏、标签条上的按钮跟着
		if cur, _, _ := app.HunkPos(d); cur != at || g.Unified() != one || g.Narrow() != narrow {
			at, one, narrow = cur, g.Unified(), g.Narrow()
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
	}
	return st
}

// diffLayoutOf 是 m 该怎么排：一边是空的总是一栏（不然一半宽度是斜纹），别的听选的，没选过看放不放得下。
func diffLayoutOf(win *app.Window, m *docs.DiffModel) ged.Layout {
	switch lay := win.Lay.Diff; {
	case lay == workspace.DiffUnified || m.OneSided():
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
	v.focusHunk = 0
}

// diffBaseStyle 是 Diff 的样子里不跟着状态变的：颜色、字、回调（用不上的由 diffLiveStyle 去掉）。
func diffBaseStyle(win *app.Window, actOps app.OpsMod, d *docs.Doc, font wui.Font) ged.Style {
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
	s.LineSel, s.LineMark = style.Palette.Accent.Alpha(0.2), style.Palette.Accent
	s.FoldScope = func(old int) (mark, txt string) { // 折叠条上写下面那处改动所在的函数
		txt, kind := scopeAt(d, old)
		if txt != "" && kind != outline.Heading { // 标题那行自己带着 #
			mark = symbolGlyph(kind)
		}
		return mark, txt
	}
	s.Copy, s.Paste = win.Proc.CopyText, win.Proc.ReadClipboard
	s.Bindings = win.Proc.Keys().DiffEditBindings() // 和文件标签的编辑器一张键位表（改过的键一起变）
	s.Fallback = func(cmd text.Command) bool {      // ged 自己不做的：只有丢弃光标所在的那一块
		line, _, ok := g.Caret()
		return cmd == text.RevertHunk && ok && actOps.RevertDiffHunk(d, line)
	}
	s.Denied = func() { actOps.SayDiffLocked(d) }
	s.Guides = true                       // 和编辑器一样画缩进参考线
	s.Changed = hook().changed            // 拖着选字、选行不经过 observe，自己说一声
	gedSticky(&s, g, d.DiffStickyOutline) // 两边各按各的大纲吸（和编辑器的一样，outline.Tree.Sticky 定吸哪几个）
	s.FindBar = func(bar wui.Element) { gedFindBar(bar, g, i18n.T("在 Diff 里查找")) }
	s.Keys = func(ev ged.InputEvent) bool { return gedKeys(actOps.GoToHunk, d, ev) }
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
		s.Buf, s.Indent, s.Tab, s.Denied = st.model.New, st.indent, st.tab, nil
	} else {
		s.Paste, s.Bindings, s.Fallback = nil, nil, nil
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
	s.StickyShadow = pick(theme(), style.RGBA(0, 0, 0, 0.12), style.RGBA(0, 0, 0, 0.5)) // VS Code 的 scrollbar.shadow 那样
}

// gedMenu 是 ged 的 Diff 的右键菜单，照 VS Code 的 Diff 编辑器：剪切 / 复制 / 粘贴；指针下那处改动的暂存 / 取消暂存 / 丢弃，
// 选中的行的；复制这一行；查找、上 / 下一处；在编辑器中打开这一行；统一、全文、软换行；全选；路径。
// 对着的是右键按下的那一处（ged.Diff.ContextMenu().Spot），不一定是当前标签，所以动作都按 d 做。
func (c *ctxMenus) gedMenu(m menu, d *docs.Doc) {
	g, st := edViewOf(d).diff, d.DiffModel
	if g == nil || st == nil {
		return
	}
	sp := g.ContextMenu().Spot()
	cur := c.ed.CurrentDoc() == d
	key := func(it menuItem, id string) menuItem {
		if cur {
			shortcut(it, id)
		}
		return it
	}
	diffEditItems(m, g, sp)
	foldItems(m, g, sp.Fold)
	if hs := g.Hunks(); st.HunkActions && sp.Hunk >= 0 && sp.Hunk < len(hs) {
		c.hunkItems(m, d, diffHunk(hs[sp.Hunk]))
	}
	linesItems(c.ops, m, d, key)
	m.Separator()
	if t, ok := g.ContextMenu().SpotLine(); ok {
		label := i18n.T("复制这一行")
		if sp.Side == 0 {
			label = i18n.T("复制旧版本的这一行")
		}
		m.Item(label).Do(func() { c.win.Proc.CopyText(t) })
	}
	key(m.Item(i18n.T("查找…")), "edit.find").Do(func() {
		g.Search().Open()
		g.Refresh()
	})
	key(m.Item(i18n.T("下一处改动")), "diff.nextHunk").Disabled(!app.CanGoToHunk(d, 1)).Do(func() { c.ops.GoToHunk(d, 1) })
	key(m.Item(i18n.T("上一处改动")), "diff.prevHunk").Disabled(!app.CanGoToHunk(d, -1)).Do(func() { c.ops.GoToHunk(d, -1) })
	if r := c.ed.RepoOf(d); r != nil && d.OpensInWorkTree() {
		m.Item(i18n.T("在编辑器中打开这一行")).Do(func() { c.ed.OpenAt(r, d.Rel, docs.Jump{Line: sp.New}, true) })
	}
	m.Separator()
	key(m.Item(i18n.T("统一 diff")), "diff.unified").Checked(c.ed.DiffUnified(d)).Disabled(st.OneSided()).Do(c.ed.ToggleLayout)
	key(m.Item(i18n.T("全文 diff")), "diff.full").Checked(c.win.Lay.FullDiff).Do(c.ed.ToggleScope)
	key(m.Item(i18n.T("忽略行首行尾空白")), "diff.ignoreTrim").Checked(c.win.Lay.DiffTrim).Do(c.ed.ToggleDiffTrim)
	key(m.Item(i18n.T("软换行")), "view.softWrap").Checked(c.md.WrapOf(d)).Do(func() { c.md.ToggleWrapOf(d) })
	m.Separator()
	m.Item(i18n.T("全选")).Shortcut(wui.Super, wui.KeyA).Do(gedRun(g, "selectAll"))
	c.pathItems(m, d)
}

// gedRun 是在 g 上跑一条编辑菜单的命令（菜单项用）。
func gedRun(g *ged.Diff, cmd string) func() {
	return func() {
		g.Run(cmd)
		g.Refresh()
	}
}

// diffEditItems 是 Diff 右键菜单最上面的撤销、重做、剪切、复制、粘贴；只看的 Diff 只有复制。
func diffEditItems(m menu, g *ged.Diff, sp ged.Spot) {
	_, _, caret := g.Caret()
	edit, picked := g.CanEdit(), g.HasSelection()
	if edit { // 就地编辑：撤销、重做走编辑菜单那条路（ged 按连着打的一组撤）
		m.Item(i18n.T("撤销")).Shortcut(wui.Super, wui.KeyZ).Do(gedRun(g, "undo"))
		m.Item(i18n.T("重做")).Shortcut(wui.Super|wui.Shift, wui.KeyZ).Do(gedRun(g, "redo"))
		m.Separator()
		m.Item(i18n.T("剪切")).Shortcut(wui.Super, wui.KeyX).Disabled(!picked || sp.Side != 1).Do(gedRun(g, "cut"))
	}
	m.Item(i18n.T("复制")).Shortcut(wui.Super, wui.KeyC).Disabled(!picked).Do(gedRun(g, "copy"))
	if edit {
		m.Item(i18n.T("粘贴")).Shortcut(wui.Super, wui.KeyV).Disabled(!caret && !(picked && sp.Side == 1)).Do(gedRun(g, "paste"))
	}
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
	if n <= ged.FoldStep+1 {
		return
	}
	up, down := g.Collapse().Dirs(fold)
	if up {
		m.Item(i18n.Tf("往下展开 %d 行", ged.FoldStep)).Do(more(-1))
	}
	if down {
		m.Item(i18n.Tf("往上展开 %d 行", ged.FoldStep)).Do(more(1))
	}
}

// hunkItems 是指针下那处改动 h 的暂存 / 取消暂存 / 丢弃。菜单开着时 diff 可能重读过，同样的行号指着别的行：
// 点的时候那里不是开菜单时的那处改动了就不做，说一声。
func (c *ctxMenus) hunkItems(m menu, d *docs.Doc, h text.DiffHunk) {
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
		m.Item(i18n.T("暂存这一块")).Do(do(c.ops.StageHunk))
	}
	if unstage {
		m.Item(i18n.T("取消暂存这一块")).Do(do(c.ops.UnstageHunk))
	}
	if discard {
		m.Item(discardLabel(d, i18n.T("丢弃这一块"))).Danger().Do(do(func(d *docs.Doc, h text.DiffHunk) { discardHunk(c.ops, d, h) }))
	}
}

// hunkText 是 d 的改动 h 两边的文字。
func hunkText(d *docs.Doc, h text.DiffHunk) [2]string {
	lines := func(b *text.Buffer, from, to int) string {
		return strings.Join(text.LinesRange(b.Snapshot(), from, to), "\n")
	}
	return [2]string{lines(d.DiffModel.Old, h.OldStart, h.OldEnd), lines(d.DiffModel.New, h.NewStart, h.NewEnd)}
}

// linesItems 是选中的行的暂存 / 取消暂存 / 丢弃；没选行时没有。
func linesItems(actOps app.OpsMod, m menu, d *docs.Doc, key func(it menuItem, id string) menuItem) {
	stage, unstage, discard := app.LinesOps(d)
	if !stage && !unstage && !discard {
		return
	}
	m.Separator()
	if stage {
		key(m.Item(i18n.T("暂存选中的行")), "diff.stageLines").Do(func() { actOps.StageLines(d) })
	}
	if unstage {
		key(m.Item(i18n.T("取消暂存选中的行")), "diff.unstageLines").Do(func() { actOps.UnstageLines(d) })
	}
	if discard {
		key(m.Item(discardLabel(d, i18n.T("丢弃选中的行"))), "diff.discardLines").Danger().Do(func() { discardLines(actOps, d) })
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

// gedKeys 是 ged 的 Diff 有焦点时界面这边接的键：下一处 / 上一处改动（默认 J / K，按命令注册表里现在的键）；
// 查找条开着时 Esc 关掉它。⌘F / ⌘G 视图不接，走窗口上登记的 edit.find / edit.findNext。
func gedKeys(goToHunk func(d *docs.Doc, dir int), d *docs.Doc, ev ged.InputEvent) bool {
	mods := ev.Mods & (wui.Shift | wui.Ctrl | wui.Alt | wui.Super)
	if g := edViewOf(d).diff; ev.Key == wui.KeyEscape && mods == 0 && g.Find.Open {
		g.Search().Close()
		return true
	}
	for _, k := range []struct {
		id  string
		dir int
	}{{"diff.nextHunk", 1}, {"diff.prevHunk", -1}} {
		if m, key, ok := app.KeyOf(k.id); ok && key == ev.Key && m == mods {
			goToHunk(d, k.dir)
			return true
		}
	}
	return false
}

// gedStyle 是 ged 的 Diff 按 Grove 的主题的样子。
func gedStyle(font wui.Font, t *wui.Theme) ged.Style {
	ct := fullCodeTheme(t)
	diffTint(ct, t)
	font.Size -= 0.5
	return gedStyleBase(t, ct, font)
}

// gedStyleBase 是 ged 的样子里文件编辑器和 Diff 一样的那些。Diff 的颜色照 VS Code 2026：改了的词 #587C0C26 / #AD070726
// （深色 #57AB5A4D / #F470674D），深色改了的行是 #347D3926 / #C93C3726，浅色还是默认的 #9BB95533 / #FF000033；
// 对面空着的斜线 #22222233（深色 #cccccc33）。
func gedStyleBase(t *wui.Theme, ct *ged.Theme, font wui.Font) ged.Style {
	word := pick[float32](t, 0x26, 0x4d) / 255
	return ged.Style{
		Code:         ct,
		Font:         wui.Font{Family: font.Family, Size: font.Size},
		AddedLine:    pick(t, style.RGBA(155, 185, 85, 0.2), style.Hex("#347d39").Alpha(0x26/255.0)),
		DeletedLine:  pick(t, style.RGBA(255, 0, 0, 0.2), style.Hex("#c93c37").Alpha(0x26/255.0)),
		AddedWord:    pick(t, style.Hex("#587c0c"), style.Hex("#57ab5a")).Alpha(word),
		DeletedWord:  pick(t, style.Hex("#ad0707"), style.Hex("#f47067")).Alpha(word),
		AddedMark:    ct.Added,
		DeletedMark:  ct.Deleted,
		Filler:       pick(t, style.Hex("#222222"), style.Hex("#cccccc")).Alpha(0.2),
		FoldBack:     sideBg(t),
		PlainNumbers: true,
		Brackets:     bracketColors(t),
		FoldHover:    toolFill(t, 0.08),
		FoldText:     t.TextMuted,
		ScopeText:    ct.Text.Alpha(0.72),
		Divider:      t.Border,
		Ruler:        ct.Text.Alpha(0.02),
		UIFont:       wui.Font{Size: 11},
		FoldLabel:    func(n int) string { return i18n.Tn("%d 行未修改", n) },
	}
}
