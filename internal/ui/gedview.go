package ui

import (
	"time"
	"unsafe"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

type gedKey struct{ d *docs.Doc }

// gedDiffView 把 ged 的 Diff 当 docs.DiffView 交给 Diff 模型（当前那处、跳到哪、查找条都照 ged 的）；
// 挂在 tabView 上复用，并按 ged.Diff.Hunks 底层切片头缓存转换结果，避免活跃 Diff 标签每帧多次全量拷贝。
type gedDiffView struct {
	*ged.Diff
	hunksPtr *ged.Hunk
	hunksLen int
	hunks    []text.DiffHunk
}

func (v *gedDiffView) Hunks() []text.DiffHunk {
	hs := v.Diff.Hunks()
	ptr := unsafe.SliceData(hs)
	if ptr == v.hunksPtr && len(hs) == v.hunksLen && (len(hs) == 0 || v.hunks != nil) {
		return v.hunks
	}
	v.hunksPtr, v.hunksLen = ptr, len(hs)
	if len(hs) == 0 {
		v.hunks = nil
		return nil
	}
	out := make([]text.DiffHunk, len(hs))
	for i, h := range hs {
		out[i] = text.DiffHunk{OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd}
	}
	v.hunks = out
	return out
}

func (v *gedDiffView) FindShown() bool { return gedFindShown(v.Diff) }

// 当前那处、跳到哪处在 ged 的 HunkNav 上。
func (v *gedDiffView) Current() (cur int, inside bool) { return v.HunkNav().Current() }
func (v *gedDiffView) GoToHunk(i int)                  { v.HunkNav().Jump(i) }

// 查找条在 ged 的 Search 上。
func (v *gedDiffView) OpenFind()             { v.Search().Open() }
func (v *gedDiffView) OpenReplace()          { v.Search().OpenReplace() }
func (v *gedDiffView) FindStep(dir int) bool { return v.Search().Step(dir) }

// gedEdView 把 ged 的单栏编辑器当 docs.EditorView 交给标签。
type gedEdView struct{ *ged.Diff }

func (v gedEdView) FindShown() bool { return gedFindShown(v.Diff) }

// 查找条在 ged 的 Search 上。
func (v gedEdView) OpenFind()             { v.Search().Open() }
func (v gedEdView) OpenReplace()          { v.Search().OpenReplace() }
func (v gedEdView) FindStep(dir int) bool { return v.Search().Step(dir) }

// 滚动、行和屏幕行的换算在 ged 的 Viewport 上。
func (v gedEdView) VisibleLines() (first, last int)  { return v.Viewport().VisibleLines() }
func (v gedEdView) TopLine() (line float64, ok bool) { return v.Viewport().TopLine() }
func (v gedEdView) RowOf(line float64) float64       { return v.Viewport().RowOf(line) }
func (v gedEdView) LineAtRow(r float64) float64      { return v.Viewport().LineAtRow(r) }
func (v gedEdView) ScrollToLineFrac(line float64)    { v.Viewport().ScrollToLineFrac(line) }
func (v gedEdView) ScrollToLine(line int)            { v.Viewport().ScrollToLine(line) }

// gedFindShown 是 g 的查找条开着、有要找的字。
func gedFindShown(g *ged.Diff) bool { return g.Find.Open && g.Find.Text != "" }

// gedDiff 建 ged 的 Diff（并排、统一、就地编辑）：内容取 DiffModel 的两个缓冲区，颜色见 diffstyle.go。
func gedDiff(win *app.Window, wsp *app.Workspace, actEd app.EdMod, actGit app.GitMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, c *wui.Context, d *docs.Doc) wui.Element {
	st := d.DiffModel
	v := viewOf(d)
	v.touch(winOf(win).frameSeq)
	if v.diff == nil {
		v.diff = ged.NewDiff()
	}
	lang := st.New.Language()
	if lang == nil {
		lang = st.Old.Language()
	}
	g := v.diff
	v.diffView.Diff = g
	g.SetBuffers(st.Old, st.New, lang)
	g.Collapse().SetFull(win.Lay.FullDiff)
	g.SetIgnoreTrim(win.Lay.DiffTrim)
	g.SetUnified(st.Unified)                 // diffLook 定的：设置里的统一，或者一边是空的（新文件、删掉的文件）
	st.Attach(&v.diffView, win.Lay.DiffTrim) // 画过以后改动、当前那处、跳到哪处都问 ged（按它的对齐）
	switch f := v.gedFocus; {
	case f > 0:
		g.HunkNav().GoTo(g.HunkNav().AtLine(1, f-1))
	case f < 0 && g.HunkNav().Refocus():
	case f < 0:
		g.HunkNav().GoTo(0)
	}
	v.gedFocus = 0
	s := gedStyle(actMD.EditorFont, c.Theme())
	s.Label = d.Where()
	if st.HunkActions { // diffContent 定的：未暂存 / 已暂存的改了的文件
		stage, unstage, discard := app.HunkOps(d)
		s.HunkBarW = hunkBarW(stage, unstage, discard)
		s.HunkBar = func(c *wui.Context, bar wui.Element, _ int, h ged.Hunk) {
			hunkActions(func(d *docs.Doc, h text.DiffHunk) { discardHunk(actOps, d, h) }, actOps.StageHunk, actOps.UnstageHunk, c, bar, d, text.DiffHunk{OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd},
				stage, unstage, discard)
		}
	}
	if st.LineSelection { // 点行号选行（行级暂存）：选中的行记在 DiffModel 里，底下那栏、暂存选中的行读它
		s.Lines = func() (side, start, end int, ok bool) {
			r, ok := st.SelectedLines()
			return int(r.Side), r.Start, r.End, ok
		}
		s.SetLines = func(side, start, end int, ok bool) {
			st.SetSelectedLines(text.DiffLineRange{Side: text.DiffSide(side), Start: start, End: end}, ok)
		}
		s.LineSel, s.LineMark = c.Theme().Accent.Alpha(0.2), c.Theme().Accent
	}
	s.FoldScope = func(old int) (mark, txt string) { // 折叠条上写下面那处改动所在的函数
		txt, kind := scopeAt(d, old)
		if txt != "" && kind != outline.Heading { // 标题那行自己带着 #
			mark = symbolGlyph(kind)
		}
		return mark, txt
	}
	s.Copy = func(txt string) { win.Proc.CopyText(txt) }
	if st.Editable { // 新的一边就是磁盘上那个文件的缓冲区（BindDiffEdit 接的），打字、撤销都在它上面
		s.Buf = st.New
		s.Paste = func() string { return win.Proc.ReadClipboard() }
		s.Bindings = win.Proc.Keys().DiffEditBindings() // 和文件标签的编辑器一张键位表（改过的键一起变）
		s.Indent = actRepos.DocIndent(d)
		s.Tab, _ = actMD.IndentOf(d)
		s.Fallback = func(cmd text.Command) bool { // ged 自己不做的：只有丢弃光标所在的那一块
			line, _, ok := g.Caret()
			return cmd == text.RevertHunk && ok && actOps.RevertDiffHunk(d, line)
		}
	} else {
		s.Denied = func() { actOps.SayDiffLocked(d) }
	}
	s.Whitespace = win.Shared.Settings.Whitespace
	s.Guides = true // 和编辑器一样画缩进参考线

	if !win.Shared.Settings.NoStickyScroll { // 粘性滚动：两边各按各的大纲吸（和编辑器的一样，outline.Tree.Sticky 定吸哪几个）
		wireGedSticky(&s, c, d.DiffStickyOutline)
	}
	s.Wrap = actMD.WrapOf(d) // ⌥Z：按设置，只切这一个标签
	s.FindBar = func(c *wui.Context, bar wui.Element) { gedFindBar(c, bar, g, i18n.T("在 Diff 里查找")) }
	s.Keys = func(ev wui.InputEvent) bool { return gedKeys(actOps.GoToHunk, d, ev) }
	el := ged.View(c, gedKey{d}, g, s)
	ctxMenu(el, func(m menu) { gedMenu(win, actEd, actGit, actMD, actOps, m, d) })
	return el
}

// wireGedSticky 给 ged 编辑器 / Diff 挂上粘性滚动和底部阴影，outlineOf 按侧返回大纲树与节流等待时长。
func wireGedSticky(s *ged.Style, c *wui.Context, outlineOf func(side int, now time.Time) (*outline.Tree, time.Duration)) {
	s.Sticky = func(side int, rowLine func(k int) int, n int) []int {
		tree, wait := outlineOf(side, c.Now())
		if wait > 0 {
			c.After(wait)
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
	s.StickyShadow = pick(c.Theme(), wui.RGBA(0, 0, 0, 0.12), wui.RGBA(0, 0, 0, 0.5)) // VS Code 的 scrollbar.shadow 那样
}

// gedMenu 是 ged 的 Diff 的右键菜单，照 VS Code 的 Diff 编辑器：剪切 / 复制 / 粘贴；指针下那处改动的暂存 / 取消暂存 / 丢弃，
// 选中的行的；复制这一行；查找、上 / 下一处；在编辑器中打开这一行；统一、全文、软换行；全选；路径。
// 对着的是右键按下的那一处（ged.Diff.ContextMenu().Spot），不一定是当前标签，所以动作都按 d 做。
func gedMenu(win *app.Window, actEd app.EdMod, actGit app.GitMod, actMD app.MDMod, actOps app.OpsMod, m menu, d *docs.Doc) {
	g, st := viewOf(d).diff, d.DiffModel
	if g == nil || st == nil {
		return
	}
	sp := g.ContextMenu().Spot()
	cur := actEd.CurrentDoc() == d
	key := func(it menuItem, id string) menuItem {
		if cur {
			shortcut(it, id)
		}
		return it
	}
	_, _, caret := g.Caret()
	if g.CanEdit() { // 就地编辑：撤销、重做走编辑菜单那条路（ged 按连着打的一组撤）
		if m.Item(i18n.T("撤销")).Shortcut(wui.Super, wui.KeyZ).Chosen() {
			g.Run("undo")
		}
		if m.Item(i18n.T("重做")).Shortcut(wui.Super|wui.Shift, wui.KeyZ).Chosen() {
			g.Run("redo")
		}
		m.Separator()
	}
	if g.CanEdit() && m.Item(i18n.T("剪切")).Shortcut(wui.Super, wui.KeyX).Disabled(!g.HasSelection() || sp.Side != 1).Chosen() {
		g.Run("cut")
	}
	if m.Item(i18n.T("复制")).Shortcut(wui.Super, wui.KeyC).Disabled(!g.HasSelection()).Chosen() {
		g.Run("copy")
	}
	if g.CanEdit() && m.Item(i18n.T("粘贴")).Shortcut(wui.Super, wui.KeyV).Disabled(!caret && !(g.HasSelection() && sp.Side == 1)).Chosen() {
		g.Run("paste")
	}
	if n := g.FoldSize(sp.Fold); n > 0 { // 按在折叠条上：VS Code 那样整段展开，或往下 / 往上再露 20 行
		up, down := g.Collapse().Dirs(sp.Fold)
		m.Separator()
		if m.Item(i18n.Tn("展开这 %d 行", n)).Chosen() {
			g.Collapse().ExpandMore(sp.Fold, 0)
		}
		if n > ged.FoldStep+1 {
			if up && m.Item(i18n.Tf("往下展开 %d 行", ged.FoldStep)).Chosen() {
				g.Collapse().ExpandMore(sp.Fold, -1)
			}
			if down && m.Item(i18n.Tf("往上展开 %d 行", ged.FoldStep)).Chosen() {
				g.Collapse().ExpandMore(sp.Fold, 1)
			}
		}
	}
	if hs := g.Hunks(); st.HunkActions && sp.Hunk >= 0 && sp.Hunk < len(hs) {
		h := hs[sp.Hunk]
		eh := text.DiffHunk{OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd}
		stage, unstage, discard := app.HunkOps(d)
		m.Separator()
		if stage && m.Item(i18n.T("暂存这一块")).Chosen() {
			actOps.StageHunk(d, eh)
		}
		if unstage && m.Item(i18n.T("取消暂存这一块")).Chosen() {
			actOps.UnstageHunk(d, eh)
		}
		if discard && m.Item(discardLabel(d, i18n.T("丢弃这一块"))).Danger().Chosen() {
			discardHunk(actOps, d, eh)
		}
	}
	if stage, unstage, discard := app.LinesOps(d); stage || unstage || discard {
		m.Separator()
		if stage && key(m.Item(i18n.T("暂存选中的行")), "diff.stageLines").Chosen() {
			actOps.StageLines(d)
		}
		if unstage && key(m.Item(i18n.T("取消暂存选中的行")), "diff.unstageLines").Chosen() {
			actOps.UnstageLines(d)
		}
		if discard && key(m.Item(discardLabel(d, i18n.T("丢弃选中的行"))), "diff.discardLines").Danger().Chosen() {
			discardLines(actOps, d)
		}
	}
	m.Separator()
	if t, ok := g.ContextMenu().SpotLine(); ok {
		label := i18n.T("复制这一行")
		if sp.Side == 0 {
			label = i18n.T("复制旧版本的这一行")
		}
		if m.Item(label).Chosen() {
			win.Proc.CopyText(t)
		}
	}
	if key(m.Item(i18n.T("查找…")), "edit.find").Chosen() {
		g.Search().Open()
	}
	if key(m.Item(i18n.T("下一处改动")), "diff.nextHunk").Disabled(!app.CanGoToHunk(d, 1)).Chosen() {
		actOps.GoToHunk(d, 1)
	}
	if key(m.Item(i18n.T("上一处改动")), "diff.prevHunk").Disabled(!app.CanGoToHunk(d, -1)).Chosen() {
		actOps.GoToHunk(d, -1)
	}
	if r := actEd.RepoOf(d); r != nil && d.OpensInWorkTree() {
		if m.Item(i18n.T("在编辑器中打开这一行")).Chosen() {
			actEd.OpenAt(r, d.Rel, docs.Jump{Line: sp.New}, true)
		}
	}
	m.Separator()
	if key(m.Item(i18n.T("统一 diff")), "diff.unified").Checked(win.Lay.Unified).Disabled(oneSided(st)).Chosen() {
		actEd.ToggleLayout()
	}
	if key(m.Item(i18n.T("全文 diff")), "diff.full").Checked(win.Lay.FullDiff).Chosen() {
		actEd.ToggleScope()
	}
	if key(m.Item(i18n.T("忽略行首行尾空白")), "diff.ignoreTrim").Checked(win.Lay.DiffTrim).Chosen() {
		actEd.ToggleDiffTrim()
	}
	if key(m.Item(i18n.T("软换行")), "view.softWrap").Checked(actMD.WrapOf(d)).Chosen() {
		actMD.ToggleWrapOf(d)
	}
	m.Separator()
	if m.Item(i18n.T("全选")).Shortcut(wui.Super, wui.KeyA).Chosen() {
		g.Run("selectAll")
	}
	pathItems(win.Proc, win.Hooks(), actGit, actEd, m, d)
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
	if g := viewOf(d).diff; g != nil && app.DiffEditable(d) {
		g.Focus()
	}
}

// gedKeys 是 ged 的 Diff 有焦点时界面这边接的键：下一处 / 上一处改动（默认 J / K，按命令注册表里现在的键）；
// 查找条开着时 Esc 关掉它。⌘F / ⌘G 视图不接，走窗口上登记的 edit.find / edit.findNext。
func gedKeys(goToHunk func(d *docs.Doc, dir int), d *docs.Doc, ev wui.InputEvent) bool {
	mods := ev.Mods & (wui.Shift | wui.Ctrl | wui.Alt | wui.Super)
	if ev.Key == wui.KeyEscape && mods == 0 && viewOf(d).diff.Find.Open {
		viewOf(d).diff.Search().Close()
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
func gedStyle(editorFont func() wui.Font, t *wui.Theme) ged.Style {
	ct := fullCodeTheme(t)
	ct.Background = diffBase(t)
	diffTint(ct, t)
	font := editorFont()
	font.Size -= 0.5
	if vscode() { // VS Code 2026 的 Diff 颜色：改了的词 #587C0C26 / #AD070726（深色 #57AB5A4D / #F470674D），
		// 深色改了的行也换成它的 #347D3926 / #C93C3726（浅色还是默认的 #9BB95533 / #FF000033）；对面空着的斜线 #22222233（深色 #cccccc33）
		s := gedStyleBase(t, ct, font)
		if t.Dark {
			s.AddedWord, s.DeletedWord = wui.Hex("#57ab5a").Alpha(0x4d/255.0), wui.Hex("#f47067").Alpha(0x4d/255.0)
			s.AddedLine, s.DeletedLine = wui.Hex("#347d39").Alpha(0x26/255.0), wui.Hex("#c93c37").Alpha(0x26/255.0)
		} else {
			s.AddedWord, s.DeletedWord = wui.Hex("#587c0c").Alpha(0x26/255.0), wui.Hex("#ad0707").Alpha(0x26/255.0)
		}
		s.Filler = pick(t, wui.Hex("#222222").Alpha(0.2), wui.Hex("#cccccc").Alpha(0.2))
		s.FoldBack = vsSide(t)
		s.PlainNumbers = true
		s.Brackets = bracketColors(t)
		return s
	}
	return gedStyleBase(t, ct, font)
}

// pickF 是 t 的深浅对应的那个数。
func pickF(t *wui.Theme, light, dark float32) float32 {
	if t.Dark {
		return dark
	}
	return light
}

// gedStyleBase 是 Grove 风格的 ged 样子（VS Code 风格在上面再改几种颜色）。
func gedStyleBase(t *wui.Theme, ct *ged.Theme, font wui.Font) ged.Style {
	return ged.Style{
		Code:        ct,
		Font:        wui.Font{Family: font.Family, Size: font.Size},
		LineHeight:  font.LineHeight,
		AddedLine:   diffAddedLine,
		DeletedLine: diffDeletedLine,
		AddedWord:   wui.Hex("#9ccc2c").Alpha(0.3),
		DeletedWord: wui.Hex("#ff0000").Alpha(0.25),
		AddedMark:   ct.Added,
		DeletedMark: ct.Deleted,
		Filler:      t.TextMuted.Alpha(0.16),
		FoldBack:    ct.Text.Alpha(0.035),
		FoldHover:   toolFill(t, 0.08),
		FoldText:    t.TextMuted,
		ScopeText:   ct.Text.Alpha(0.72),
		Divider:     t.Border,
		Ruler:       ct.Text.Alpha(0.02),
		UIFont:      wui.Font{Size: 11},
		FoldLabel:   func(n int) string { return i18n.Tn("%d 行未修改", n) },
	}
}

// findBarSpec 是查找条一行共用的参数（gedFindBar 与 termFind 共用）。
type findBarSpec struct {
	text            *string
	label           string
	focus, reverse  bool // reverse 为真时 ↩ / 上箭头找下一处、⇧↩ / 下箭头找上一处（终端往旧输出查）
	onSync          func(changed bool)
	prev, next, end func()
	status          func() (cur, total int, more, searching bool)
	upTip, downTip  string
}

// findBarRow 在 row 里画查找条共用的控件：放大镜、输入框、计数、上下按钮和关闭按钮。
func findBarRow(c *wui.Context, row wui.Element, o findBarSpec) {
	t := c.Theme()
	row.Gap(4).AlignItems(wui.Center).Children(func() {
		wui.Icon(c, iconSearch).FontSize(iconRow).TextColor(t.TextMuted).Shrink(0)
		in := wui.TextInputBase(c.Key("q"), o.text).Label(o.label).Placeholder(i18n.T("查找")).FontSize(bodyFont).Width(170).
			OnTextKey(func(k wui.TextKey) bool {
				switch {
				case k.Key == wui.KeyEscape && k.Mods == 0:
					o.end()
				case k.Key == wui.KeyEnter && k.Mods == wui.Shift, !o.reverse && k.Key == wui.KeyG && k.Mods == wui.Shift|wui.Super:
					o.prev()
				case !o.reverse && k.Key == wui.KeyG && k.Mods == wui.Super:
					o.next()
				default:
					return false
				}
				return true
			})
		if o.focus {
			in.Focus().SetTextSelection(0, len([]rune(*o.text)))
		}
		o.onSync(in.Changed())
		if in.Submitted() {
			o.next()
		}
		cur, total, more, searching := o.status()
		count, col := "", t.TextMuted
		switch {
		case *o.text == "":
		case total == 0 && !searching:
			count, col = i18n.T("没有结果"), t.Danger
		case total > 0 && more:
			count = i18n.Tf("%d / %d+", cur, total)
		case total > 0:
			count = i18n.Tf("%d / %d", cur, total)
		}
		wui.Text(c, count).FontSize(11).TextColor(col).SingleLine().MinWidth(52).TextAlign(wui.End).Margin(0, 4, 0, 0)
		onUp, onDown := o.prev, o.next
		if o.reverse {
			onUp, onDown = o.next, o.prev
		}
		iconButton(c, iconChevronUp, o.upTip, onUp)
		iconButton(c, iconChevron, o.downTip, onDown)
		iconButton(c, iconClose, i18n.T("关闭查找"), o.end)
	})
}

// gedFindBar 是 ged 的 Diff、文件编辑器右上角的查找条（label 是输入框的无障碍名字）（样子同终端的查找条）：敲字就找（不分大小写），↩ / ⌘G 下一处，
// ⇧↩ 上一处，Esc 关掉、键盘回到 Diff。
func gedFindBar(c *wui.Context, bar wui.Element, g *ged.Diff, label string) {
	t := c.Theme()
	f := &g.Find
	edit := g.CanEdit()
	if !edit {
		f.Replace = false
	}
	bar.Padding(2, 4, 2, 4).Gap(2).AlignItems(wui.Start).Radius(8).
		Background(t.Background).Border(1, t.Border).Shadow(shadowFloat()).Children(func() {
		if edit { // 就地编辑：左边的箭头展开 / 收起替换（VS Code 的查找条那样）
			ic, tip := iconChevronRight, i18n.T("展开替换")
			if f.Replace {
				ic, tip = iconChevron, i18n.T("收起替换")
			}
			iconButton(c, ic, app.Tip(tip, "edit.replace"), func() { f.Replace = !f.Replace; f.FocusWith = f.Replace })
		}
		wui.Column(c).Gap(2).Children(func() {
			focus := f.Focus
			f.Focus = false
			findBarRow(c, wui.Row(c).Height(28).Padding(0, 0, 0, 6), findBarSpec{
				text: &f.Text, label: label, focus: focus,
				onSync: func(bool) { g.Search().Set(f.Text) },
				prev:   func() { g.Search().Step(-1) }, next: func() { g.Search().Step(1) }, end: g.Search().Close,
				status: func() (int, int, bool, bool) { cur, n, more := g.Search().Status(); return cur, n, more, false },
				upTip:  i18n.T("查找上一个（⇧↩）"), downTip: app.Tip(i18n.T("查找下一个"), "edit.findNext"),
			})
			if !f.Replace {
				return
			}
			wui.Row(c).Height(28).Gap(4).AlignItems(wui.Center).Padding(0, 0, 0, 6).Children(func() {
				wui.Icon(c, iconReplace).FontSize(iconRow).TextColor(t.TextMuted).Shrink(0)
				in := wui.TextInputBase(c.Key("with"), &f.With).Label(i18n.T("替换为")).Placeholder(i18n.T("替换")).FontSize(bodyFont).Width(170).
					OnTextKey(func(k wui.TextKey) bool {
						switch {
						case k.Key == wui.KeyEscape && k.Mods == 0:
							g.Search().Close()
						case k.Key == wui.KeyEnter && k.Mods == wui.Super|wui.Alt:
							g.Search().ReplaceAll()
						default:
							return false
						}
						return true
					})
				if f.FocusWith {
					f.FocusWith = false
					in.Focus().SetTextSelection(0, len([]rune(f.With)))
				}
				if in.Submitted() { // ↩ 替换当前那处、跳到下一处
					g.Search().ReplaceOne()
				}
				iconButton(c, iconReplace, i18n.T("替换（↩）"), func() { g.Search().ReplaceOne() })
				iconButton(c, iconCheck, i18n.T("全部替换（⌥⌘↩）"), func() { g.Search().ReplaceAll() })
			})
		})
	})
}
