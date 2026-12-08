package ui

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 文件标签的编辑器用 Grove 自己画的单栏编辑器（ged.NewEditor）：排字、画、光标、编辑、查找、折叠、换行、粘性滚动
// 都是 ged 的；App 那边的光标和选中的字在 Doc 的编辑模型里（docs/editing.go：Selections、GoTo、Select），代码片段、
// 词补全、格式化、拖进来的字都只碰模型。两边对齐的规矩：
//   - 每帧画之前：模型的选择和上次对齐时（Doc.EdSel）不一样，就是 App 那边挪过光标，几个光标都给 ged（滚进视图）；
//   - ged 接了事件以后（Style.Changed）：ged 的选择变了就推给模型。
//
// 多光标是 ged 的（打字、按键、⌥点击加光标都在 ged 里做），几个光标都和模型对齐。
// 补全列表、悬停提示是这里画的（ged 不认 App），跳到定义走 App。

// stickyOn：d 的编辑器要不要粘性滚动——设置开着、是文件标签、读好了、不是大文件和十六进制（Outline 再看语言和大小）。
func stickyOn(set *workspace.Settings, d *docs.Doc) bool {
	return !set.NoStickyScroll && d.IsFile() && d.Buf != nil && !d.Big && !d.Hex
}

// edWritable 是这个标签能改：编辑器没设只读（历史版本、锁着的、大文件），内容也写得回（编码、本地历史那一份）。
func edWritable(d *docs.Doc) bool { return !d.ReadOnly() && d.Editable() }

type gedFileKey struct{ d *docs.Doc }
type gedFileRow struct{ d *docs.Doc }

// edRange / edSel 在模型的选择（字节偏移）和 ged 的选择（行、行里的字节）之间换。
func edRange(b *text.Buffer, s text.Selection) ged.Range {
	a, h := b.Pos(s.Anchor), b.Pos(s.Head)
	return ged.Range{AL: a.Line, AO: a.Col, BL: h.Line, BO: h.Col}
}

func edSel(b *text.Buffer, r ged.Range) text.Selection {
	return text.Selection{Anchor: b.Offset(text.Pos{Line: r.AL, Col: r.AO}), Head: b.Offset(text.Pos{Line: r.BL, Col: r.BO})}
}

// edPull 把模型的选择给 ged（App 那边挪过光标时）：几个光标都给，主光标最后。
func edPull(d *docs.Doc) {
	sels := d.Selections()
	if slices.Equal(sels, viewOf(d).edSel) {
		return
	}
	prim := d.Selection()
	rs := make([]ged.Range, 0, len(sels))
	for _, s := range sels {
		if s != prim {
			rs = append(rs, edRange(d.Buf, s))
		}
	}
	viewOf(d).ed.SetSelections(append(rs, edRange(d.Buf, prim)), true)
	viewOf(d).edSel = sels
	viewOf(d).edRange = viewOf(d).ed.Selections()
}

// edPush 把 ged 的选择推给模型（ged 的变了才推）。
func edPush(d *docs.Doc) {
	rs := viewOf(d).ed.Selections()
	if slices.Equal(rs, viewOf(d).edRange) {
		return
	}
	viewOf(d).edRange = rs
	sels := make([]text.Selection, len(rs))
	for i, r := range rs {
		sels[i] = edSel(d.Buf, r)
	}
	d.SetSelections(sels...)
	viewOf(d).edSel = d.Selections()
}

// gedFile 建文件标签的 ged 编辑器（返回编辑器本身，好交键盘）：外面套一层 Row，补全列表、悬停提示叠在上面。
func gedFile(win *app.Window, wsp *app.Workspace, actApp execActs, actEd app.EdMod, actHist app.HistMod, actLSP app.LSPMod, actMD app.MDMod, actOps app.OpsMod, actPalette app.PaletteMod, actRepos app.ReposMod, actSearch app.SearchMod, c *wui.Context, d *docs.Doc, keys func(wui.InputEvent) bool) wui.Element {
	pop := app.PopupsOf(d)
	v := viewOf(d)
	v.touch(winOf(win).frameSeq)
	if v.ed == nil {
		v.ed = ged.NewEditor()
	}
	g := v.ed
	d.SetEditorView(gedEdView{g})
	g.SetBuffer(d.Buf, d.Buf.Language())
	edPull(d)
	t := c.Theme()
	s := cachedGedEditorStyle(winOf(win), actMD.EditorFont, t)
	s.Label = d.EditLabel() // “编辑 a.go”，和 mygo 的编辑器一样
	s.Buf = d.Buf
	s.ReadOnly = !edWritable(d)
	if v.cbWin != win || v.cbEd != g {
		v.cbWin, v.cbEd = win, g
		v.cbPaste = func() string { return win.Proc.ReadClipboard() }
		v.cbCopy = func(txt string) { win.Proc.CopyText(txt) }
		v.cbFindBar = func(c *wui.Context, bar wui.Element) { gedFindBar(c, bar, g, i18n.T("在文件里查找")) }
		v.cbFallback = func(cmd text.Command) bool {
			return edFallback(win.Settings(), actLSP, actPalette, actEd.RevertHunkAt, d, cmd)
		}
		v.cbHover = func(line, off int) {
			if line < 0 {
				viewOf(d).edOut = true
				return
			}
			viewOf(d).edOut = false
			edHover(win.Settings(), actLSP.HoverAt, actLSP.LSPHover, d, d.Buf.Offset(text.Pos{Line: line, Col: off}))
		}
		v.cbNote = func(line int) { // 停在行内 blame 上：那次提交的卡片
			pop := app.PopupsOf(d)
			cm := app.LineBlame(d)
			if cm == nil || cm.Uncommitted() || line != d.CaretPos().Line || pop.Tip != nil && pop.Tip.Keyboard {
				return
			}
			viewOf(d).edOut = false
			end := d.Buf.Snapshot().LineEnd(line)
			pop.ShowTip(&docs.Tip{Start: end, End: end, Body: cm})
		}
		v.cbGutter = func(line int) bool { return actEd.TogglePeek(d, line) }
		v.cbDef = func(line, off int) { actLSP.GoToDefinition(d, d.Buf.Offset(text.Pos{Line: line, Col: off})) }
		v.cbSticky = func(_ int, now time.Time) (*outline.Tree, time.Duration) { return d.StickyOutline(now) }
		v.cbCancelCompl = func() { actLSP.CancelCompletion(d) }
		v.cbAccept = func(it text.Completion) {
			p := v.cbPop
			if actLSP.AcceptCompletion(d, p.Compl.Start, it) { // 语言服务器给的：按它的改动接（加 import 一起，一步撤销）
				p.CloseCompl()
				return
			}
			txt := it.Insert
			if txt == "" {
				txt = it.Label
			}
			d.Select(p.Compl.Start, d.Caret())
			d.Insert(txt)
			p.CloseCompl()
		}
		v.cbKeys = func(ev wui.InputEvent) bool {
			p := v.cbPop
			if ev.Kind == wui.InputKeyDown && ev.Key == wui.KeyEscape && ev.Mods == 0 {
				switch {
				case p.Compl != nil:
					p.CloseCompl()
					actLSP.CancelCompletion(d)
					return true
				case p.Tip != nil:
					p.CloseTip()
					actLSP.CloseSignature(d)
					return true
				case g.Find.Open:
					g.Search().Close()
					return true
				}
			}
			return v.cbKeysIn(ev)
		}
		v.cbIntercept = func(ev wui.InputEvent) bool {
			edPull(d) // App 在两帧之间挪了光标（Select 后紧接着打字）：先对齐再接这个事件
			p := v.cbPop
			if edComplKey(p, v.cbComplList, ev, v.cbAccept, v.cbCancelCompl) {
				return true
			}
			if ev.Kind == wui.InputText {
				v.cbTyped = isWordText(ev.Text)
				v.cbTrig = !v.cbTyped && actLSP.CompletionTrigger(d, ev.Text)
				if !v.cbTyped {
					p.CloseCompl()
				}
			}
			return false
		}
		v.cbChanged = func() {
			edPush(d)
			if v.cbTyped {
				v.cbTyped = false
				if v.cbPop.Compl == nil {
					edComplete(actLSP.Complete, d, false)
				}
			}
			if v.cbTrig {
				v.cbTrig = false
				edComplete(actLSP.Complete, d, false)
			}
		}
		v.cbMenuBuild = func(m *wui.Menu) { gedFileMenu(actApp, actEd, actLSP, actOps, &wuiMenu{m: m}, d) }
	}
	s.Paste = v.cbPaste
	s.Copy = v.cbCopy
	s.Bindings = win.Proc.Keys().EditorBindings()
	s.Indent = actRepos.DocIndent(d)
	s.Tab, _ = actMD.IndentOf(d) // 制表符画几格跟状态栏里的缩进宽度（“Tab 8”）
	s.Whitespace = win.Shared.Settings.Whitespace
	s.Guides = true
	s.Wrap = actMD.WrapOf(d)
	if d.Hex { // 一行 16 字节对齐着看：偏移就是行号，不要行号列、折叠、小地图和缩进线（折行 WrapOf 已经关了）
		s.NoGutter, s.Minimap, s.Guides = true, false, false
	}
	s.NoWordOccur = d.Hex || app.IsSearchDoc(d) // 搜索编辑器的底色是搜到的那几处；十六进制没有词
	if stickyOn(win.Settings(), d) {
		wireGedSticky(&s, c, v.cbSticky)
	}
	s.FindBar = v.cbFindBar

	list := edCompletions(d)
	v.cbPop = pop
	v.cbKeysIn = keys
	v.cbComplList = list
	v.cbTyped = false // 这次事件打的是标识符里的字：ged 插好以后要补全
	v.cbTrig = false  // 这次事件打的是语言服务器的补全触发字符（gopls 的 "."）：插好以后要补全
	accept := v.cbAccept
	s.Keys = v.cbKeys
	s.Intercept = v.cbIntercept
	s.Changed = v.cbChanged
	s.Fallback = v.cbFallback
	s.Hover = v.cbHover
	s.Changes = edChanges(actEd.DocHunks(d), d)
	if len(s.Changes) > 0 {
		s.GutterClick = v.cbGutter
	}
	s.Squiggles = edSquiggles(d, s.Code)
	if in := app.BlameOf(d).Inlay; in.Text != "" && in.Offset <= d.Buf.Len() { // 行内 blame（a.SyncInlineBlame 算好的）
		s.Notes = []ged.Note{{Line: d.Buf.Pos(in.Offset).Line, Text: in.Text}}
		s.NoteColor = t.TextMuted
		s.NoteHover = v.cbNote
	}
	if app.CanGoToDefinition(d) {
		s.Definition = v.cbDef
	}
	// 冲突块染底色（mergeBar 在上面，⌃⌥1 / 2 / 3 这些键在 keys 里）
	s.LineFill = conflictFill(t, d.ConflictBlocks())
	if app.IsSearchDoc(d) { // 搜索编辑器：每一处涂上和结果列表一样的底，⌘点一行打开那个文件（双击、回车在 searchDocKeys）
		s.LineMarks = searchLineMarks(d, t.Warning.Alpha(0.3))
		s.Definition = func(line, off int) { actSearch.OpenSearchHit(d, d.Offset(line, off)) }
	}

	blame := app.BlameOf(d).Show && actHist.CanBlame(d) // 开着 blame：编辑器左边留出装订线的宽，再在左边叠一列（blameColumn，按 LineTop 对齐）
	if blame {
		blameStaleBar(c, d)
	}
	row := wui.Row(c.Key(gedFileRow{d})).Grow(1).MinHeight(0).AlignItems(wui.Stretch)
	left := float32(0)
	if blame {
		left = blameWidth(row)
	}
	var el wui.Element
	row.Children(func() {
		el = ged.View(c, gedFileKey{d}, g, s).Grow(1).MinWidth(0).Margin(0, 0, 0, left)
		el.ContextMenu(v.cbMenuBuild)
		if blame {
			blameColumn(actHist, actEd, c, d, left, edBlameGeom(d))
		}
		var compl wui.Rect
		if len(list) > 0 {
			compl = edCompletionList(actLSP, actMD, c, d, list, row, s.Code, accept)
		}
		if pop.Tip != nil {
			edTipCard(winOf(win), actEd, actHist, actMD, actLSP, c, d, row, compl)
		}
		edPeekCard(actEd, actMD, c, d, row, left)
	})
	return el
}

// cachedGedEditorStyle 缓存 gedEditorStyle 的结果（含 fullCodeTheme 与 bracketColors），
// 窗口主题、字体与风格未变时每帧零分配复用。
func cachedGedEditorStyle(st *winState, editorFont func() wui.Font, t *wui.Theme) ged.Style {
	font := editorFont()
	key := gedStyleCacheKey{theme: *t, font: font, vs: vscode()}
	if st.gedStyleValid && st.gedStyleKey == key {
		return st.gedStyleVal
	}
	ct := fullCodeTheme(t)
	s := gedStyleBase(t, ct, font)
	s.PlainNumbers = key.vs
	s.Brackets = bracketColors(t)
	s.Minimap = key.vs // 小地图：VS Code 默认开着
	st.gedStyleValid = true
	st.gedStyleKey = key
	st.gedStyleVal = s
	return s
}

// gedEditorStyle 是文件编辑器的样子：编辑器的颜色和字（不是 Diff 的小半号）。
func gedEditorStyle(editorFont func() wui.Font, t *wui.Theme) ged.Style {
	ct := fullCodeTheme(t)
	s := gedStyleBase(t, ct, editorFont())
	s.PlainNumbers = vscode()
	s.Brackets = bracketColors(t)
	s.Minimap = vscode() // 小地图：VS Code 默认开着
	return s
}

// bracketColors 是 VS Code 风格里括号按层轮着用的三种颜色（editorBracketHighlight.foreground1–3，Light+ / Dark+ 的），
// Grove 风格不上色（nil）。
func bracketColors(t *wui.Theme) []wui.Color {
	if !vscode() {
		return nil
	}
	if t.Dark {
		return []wui.Color{wui.Hex("#FFD700"), wui.Hex("#DA70D6"), wui.Hex("#179FFF")}
	}
	return []wui.Color{wui.Hex("#0431FA"), wui.Hex("#319331"), wui.Hex("#7B3814")}
}

// edFallback 是 ged 自己不做的命令：跳行开命令面板的 ":"，补全、跳到定义、悬停、丢弃这一块走 App。
func edFallback(set *workspace.Settings, actLSP app.LSPMod, actPalette app.PaletteMod, revertHunkAt func(d *docs.Doc, line int) bool, d *docs.Doc, cmd text.Command) bool {
	edPush(d) // ged 刚挪过的光标先推给模型：下面问的是模型的光标
	switch cmd {
	case text.GoToLine:
		actPalette.OpenPalette(":")
		return true
	case text.ShowCompletions:
		edComplete(actLSP.Complete, d, true)
		return true
	case text.GoToDefinition:
		if app.CanGoToDefinition(d) {
			actLSP.GoToDefinition(d, d.Caret())
		}
		return true
	case text.ShowHover:
		if app.CanGoToDefinition(d) {
			viewOf(d).edOut = false
			edHover(set, actLSP.HoverAt, actLSP.LSPHover, d, d.Caret())
		}
		return true
	case text.RevertHunk:
		return revertHunkAt(d, d.CaretPos().Line)
	}
	return false
}

// edHover 给 off 处的名字开悬停提示（没有声明的关掉）。
// 语言服务器开着时先给按名字找的，它的回复到了（还是这个词、内容没变、指针还在编辑器里、提示没被换掉）再原地换成它的。
func edHover(set *workspace.Settings, hoverAt func(d *docs.Doc, off int) *app.Hover, lspHover func(d *docs.Doc, off int, then func(*app.Hover)) *app.Hover, d *docs.Doc, off int) {
	pop := app.PopupsOf(d)
	if pop.Tip != nil && pop.Tip.Keyboard {
		return // 签名帮助开着：悬停不换掉它
	}
	var h *app.Hover
	if !set.NoHoverDef && app.CanGoToDefinition(d) {
		h = hoverAt(d, off)
		var tip *docs.Tip
		if lh := lspHover(d, off, func(lh *app.Hover) {
			if !viewOf(d).edOut && pop.Tip == tip {
				edShowHover(d, off, lh)
			}
		}); lh != nil {
			h = lh
		}
		defer func() { tip = pop.Tip }()
	}
	edShowHover(d, off, h)
}

// edShowHover 显示 off 处的悬停提示：盖住它的诊断，再是 h（名字的声明和注释）；两样都没有就收起。
func edShowHover(d *docs.Doc, off int, h *app.Hover) {
	pop := app.PopupsOf(d)
	if pop.Tip != nil && pop.Tip.Keyboard {
		return
	}
	ds := edDiagnosticsAt(d, off)
	if h == nil && len(ds) == 0 {
		pop.CloseTip()
		return
	}
	start, end, code := off, off, ""
	if h != nil {
		start, end, code = h.Start, h.End, h.Code
	} else {
		start, end = ds[0].Start, ds[0].End
	}
	pop.ShowTip(&docs.Tip{Start: start, End: end, Code: code, Body: app.HoverTip{Diags: ds, Hover: h}})
}

// edDiagnosticsAt 是盖住 off 的诊断（一个点的诊断算到那个词的末尾）。
func edDiagnosticsAt(d *docs.Doc, off int) []text.Diagnostic {
	var out []text.Diagnostic
	for _, g := range d.Diagnostics() {
		end := g.End
		if end <= g.Start {
			end = g.Start + 1
		}
		if g.Start <= off && off <= end {
			out = append(out, g)
		}
	}
	return out
}

// diagnosticRows 是悬停提示里诊断的那几行：按严重程度上色的一个点，消息，后面淡字写来源。
func diagnosticRows(c *wui.Context, ds []text.Diagnostic) {
	t := c.Theme()
	ct := fullCodeTheme(t)
	for _, g := range ds {
		wui.Row(c).Gap(6).AlignItems(wui.Start).Children(func() {
			wui.Text(c, "●").FontSize(t.FontSize-3).TextColor(severityColor(ct, g.Severity)).Shrink(0).Padding(2, 0, 0, 0)
			wui.Text(c, g.Message).FontSize(t.FontSize - 1).TextColor(t.Text).Shrink(1)
			if g.Source != "" {
				wui.Text(c, g.Source).FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(0)
			}
		})
	}
}

func severityColor(ct *ged.Theme, s text.Severity) wui.Color {
	switch s {
	case text.SeverityError:
		return ct.Error
	case text.SeverityWarning:
		return ct.Warning
	case text.SeverityInfo:
		return ct.Info
	}
	return ct.Hint
}

// edChanges 是跟 HEAD 比改了的行（hs 是 app.EdMod.DocHunks），给 ged 画行号右边的竖条；按缓冲区、基准和切片头缓存在 tabView 上。
func edChanges(hs []text.DiffHunk, d *docs.Doc) []ged.Change {
	var v *tabView
	var key edChgKey
	if d != nil {
		v = viewOf(d)
		key.buf, key.base = d.Buf, d.Base
		if d.Buf != nil {
			key.bufVer = d.Buf.Version()
		}
		if d.Base != nil {
			key.baseVer = d.Base.Version()
		}
	}
	if len(hs) == 0 {
		if v != nil {
			v.chgKey, v.chgList = edChgKey{}, nil
		}
		return nil
	}
	key.ptr, key.n = unsafe.SliceData(hs), len(hs)
	if v != nil && v.chgKey == key && v.chgList != nil {
		return v.chgList
	}
	out := make([]ged.Change, 0, len(hs))
	for _, h := range hs {
		k := ged.ChangeModified
		switch {
		case h.NewEnd <= h.NewStart:
			k = ged.ChangeDeleted
		case h.OldEnd <= h.OldStart:
			k = ged.ChangeAdded
		}
		out = append(out, ged.Change{Start: h.NewStart, End: max(h.NewEnd, h.NewStart), Kind: k})
	}
	if v != nil {
		v.chgKey, v.chgList = key, out
	}
	return out
}

// edSquiggles 是诊断的波浪线（颜色按严重程度）；按缓冲区版本、主题色和诊断列表缓存在 tabView 上。
func edSquiggles(d *docs.Doc, ct *ged.Theme) []ged.Squiggle {
	v := viewOf(d)
	ds := d.Diagnostics()
	if len(ds) == 0 {
		v.sqKey, v.sqDiags, v.sqList = edSqKey{}, nil, nil
		return nil
	}
	key := edSqKey{buf: d.Buf, ver: d.Buf.Version(), cols: [4]wui.Color{ct.Error, ct.Warning, ct.Info, ct.Hint}}
	if v.sqKey == key && slices.Equal(v.sqDiags, ds) && v.sqList != nil {
		return v.sqList
	}
	n := d.Buf.Len()
	out := make([]ged.Squiggle, 0, len(ds))
	for _, g := range ds {
		a, b := d.Buf.Pos(min(max(g.Start, 0), n)), d.Buf.Pos(min(max(g.End, g.Start, 0), n))
		out = append(out, ged.Squiggle{Range: ged.Range{AL: a.Line, AO: a.Col, BL: b.Line, BO: b.Col}, Color: severityColor(ct, g.Severity)})
	}
	v.sqKey, v.sqDiags, v.sqList = key, ds, out
	return out
}

// edPeekCard 是 ged 编辑器上改动的就地卡（点了改动竖条开的，和 mygo 编辑器的 peekCard 同一张卡）：卡顶在这一块下面；left 是编辑器左边让出的宽（blame 装订线）。
func edPeekCard(actEd app.EdMod, actMD app.MDMod, c *wui.Context, d *docs.Doc, row wui.Element, left float32) {
	h, i, n, ok := actEd.PeekHunk(d)
	if !ok {
		return
	}
	g := viewOf(d).ed
	lh := g.RowHeight()
	lines := d.Buf.LineCount()
	var top float32
	if h.NewEnd < lines {
		box, ok := g.CharBox(h.NewEnd, 0)
		if !ok {
			return
		}
		top = box.Y
	} else {
		box, ok := g.CharBox(lines-1, 0)
		if !ok {
			return
		}
		top = box.Y + lh
	}
	y0 := g.ScrollY
	svc := c.Services()
	check := func(*wui.Painter, wui.Rect) {
		if g.ScrollY != y0 {
			svc.Invalidate()
		}
	}
	maxH := float32(240)
	if rb := row.Bounds(); rb.H > 0 {
		maxH = max(rb.H/3, 90)
	}
	peekCardAt(actEd, actMD, c, d, left+g.LineX(1)-g.Bounds().X-4, top, maxH, lh, check, h, i, n)
}

// edComplete 在光标处要补全（敲字时 explicit 是 false，⌃Space 是 true）：词、片段由 App 给（a.Complete → d.ShowCompletions）。
func edComplete(complete func(d *docs.Doc, req text.CompletionRequest), d *docs.Doc, explicit bool) {
	if !d.IsFile() || !edWritable(d) || len(d.Selections()) > 1 {
		return
	}
	cur := d.Caret()
	p := d.Buf.Pos(cur)
	line := d.Buf.Line(p.Line)
	start := p.Col
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:start])
		if !isWordRune(r) {
			break
		}
		start -= n
	}
	complete(d, text.CompletionRequest{Offset: cur, Prefix: line[start:p.Col], Version: d.Buf.Version(), Explicit: explicit})
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func isWordText(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isWordRune(r) {
			return false
		}
	}
	return true
}

// edComplKey 是补全列表开着时编辑器先接的键：↑ ↓ 选、回车 / Tab 接受（accept）、Esc 关（cancel 告诉语言服务器）。
// list 是建这一帧时筛好的；同一帧里前一个事件（Esc、接受、打了不是词的字）可能已经把列表关了，关了的键归编辑器
// （之前照旧拿关掉的列表 Step、取 Sel，解引用 nil）。
func edComplKey(pop *app.Popups, list []text.Completion, ev wui.InputEvent, accept func(text.Completion), cancel func()) bool {
	cl := pop.Compl
	if cl == nil || len(list) == 0 || ev.Kind != wui.InputKeyDown || ev.Mods&(wui.Super|wui.Ctrl|wui.Alt) != 0 {
		return false
	}
	switch ev.Key {
	case wui.KeyDown:
		cl.Step(1, len(list))
		return true
	case wui.KeyUp:
		cl.Step(-1, len(list))
		return true
	case wui.KeyEnter, wui.KeyTab:
		if ev.Mods == 0 {
			accept(list[min(cl.Sel, len(list)-1)])
			return true
		}
	case wui.KeyEscape:
		pop.CloseCompl()
		cancel()
		return true
	}
	return false
}

// edCompletions 是补全列表这一帧给的项：按光标前打的字筛（字按顺序出现、不分大小写，开头对得上的在前）。
// 光标出了那个词、换了行、多光标、筛完没了，列表关掉。
func edCompletions(d *docs.Doc) []text.Completion {
	pop := app.PopupsOf(d)
	cl := pop.Compl
	if cl == nil {
		return nil
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < cl.Start || cl.Start > n || len(d.Selections()) > 1 || d.Buf.Pos(cur).Line != d.Buf.Pos(cl.Start).Line {
		pop.CloseCompl()
		return nil
	}
	tv := viewOf(d)
	ver := d.Buf.Version()
	if tv.complOf == cl && tv.complVer == ver && tv.complCur == cur && tv.complItems == len(cl.Items) {
		cl.Clamp(len(tv.complList))
		return tv.complList
	}
	// 空前缀快路径：直接缓存并返回 cl.Items（零分配）
	if cur == cl.Start {
		if len(cl.Items) == 0 {
			tv.complOf, tv.complList = nil, nil
			pop.CloseCompl()
			return nil
		}
		tv.complOf, tv.complVer, tv.complCur, tv.complItems, tv.complList = cl, ver, cur, len(cl.Items), cl.Items
		cl.Clamp(len(cl.Items))
		return cl.Items
	}
	rawTyped := d.Buf.Slice(cl.Start, cur)
	asciiTyped := complIsASCII(rawTyped)
	lowTyped := rawTyped
	if !asciiTyped {
		lowTyped = strings.ToLower(rawTyped)
	}
	var out []text.Completion
	if len(cl.Items) <= 2048 {
		// 栈上双向索引缓冲：前段放前缀命中，后段逆向放子序列命中，一次分配精确长度的 out
		var idxBuf [2048]int32
		fi, ri := 0, len(cl.Items)
		for i := range cl.Items {
			key := cl.Items[i].FilterText
			if key == "" {
				key = cl.Items[i].Label
			}
			switch {
			case complHasPrefixFold(key, lowTyped, asciiTyped):
				idxBuf[fi] = int32(i)
				fi++
			case complSubseqFold(key, lowTyped, asciiTyped):
				ri--
				idxBuf[ri] = int32(i)
			}
		}
		total := fi + (len(cl.Items) - ri)
		if total > 0 {
			out = make([]text.Completion, total)
			for k := range fi {
				out[k] = cl.Items[idxBuf[k]]
			}
			pos := fi
			for k := len(cl.Items) - 1; k >= ri; k-- {
				out[pos] = cl.Items[idxBuf[k]]
				pos++
			}
		}
	} else {
		var first, rest []text.Completion
		for _, it := range cl.Items {
			key := it.FilterText
			if key == "" {
				key = it.Label
			}
			switch {
			case complHasPrefixFold(key, lowTyped, asciiTyped):
				first = append(first, it)
			case complSubseqFold(key, lowTyped, asciiTyped):
				rest = append(rest, it)
			}
		}
		out = append(first, rest...)
	}
	if len(out) == 0 {
		tv.complOf, tv.complList = nil, nil
		pop.CloseCompl()
		return nil
	}
	tv.complOf, tv.complVer, tv.complCur, tv.complItems, tv.complList = cl, ver, cur, len(cl.Items), out
	cl.Clamp(len(out))
	return out
}

func complIsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func complASCIILower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// complHasPrefixFold 忽略大小写判断 key 是否以 q 开头（ASCII 快路径零分配，含非 ASCII 时退回 strings.ToLower）。
func complHasPrefixFold(key, q string, asciiQ bool) bool {
	if !asciiQ {
		return strings.HasPrefix(strings.ToLower(key), q)
	}
	if len(key) < len(q) {
		return false
	}
	for i := 0; i < len(q); i++ {
		c := key[i]
		if c >= utf8.RuneSelf {
			return strings.HasPrefix(strings.ToLower(key), strings.ToLower(q))
		}
		if c != q[i] && complASCIILower(c) != complASCIILower(q[i]) {
			return false
		}
	}
	return true
}

// complSubseqFold 忽略大小写判断 q 的字符是否按顺序出现在 key 里（ASCII 快路径零分配）。
func complSubseqFold(key, q string, asciiQ bool) bool {
	if !asciiQ {
		return subsequence(strings.ToLower(key), q)
	}
	if len(q) == 0 {
		return true
	}
	qi := 0
	want := complASCIILower(q[0])
	var mask byte
	if want >= 'a' && want <= 'z' {
		mask = 0x20
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c >= utf8.RuneSelf {
			return subsequence(strings.ToLower(key[i:]), strings.ToLower(q[qi:]))
		}
		if (c | mask) == want {
			qi++
			if qi == len(q) {
				return true
			}
			want = complASCIILower(q[qi])
			if want >= 'a' && want <= 'z' {
				mask = 0x20
			} else {
				mask = 0
			}
		}
	}
	return false
}

// subsequence 是 q 的字按顺序出现在 w 里（两个都已经是小写）。
func subsequence(w, q string) bool {
	for _, c := range q {
		i := strings.IndexRune(w, c)
		if i < 0 {
			return false
		}
		w = w[i+utf8.RuneLen(c):]
	}
	return true
}

// edCompletionRows 是补全列表最多露几行（多的跟着选中的那项滚）。
const edCompletionRows = 10

// edCompletionList 画补全列表：贴在正在打的词下面（底下放不下放上面），选中的那行垫强调色，点一项接它。
// 有语言服务器给的项时每项带种类记号、detail 靠右，选中的服务器项旁边有文档（lspcompl.go）。
// 返回列表和文档盖住的那块（相对编辑器那一行；签名帮助躲开它），没画为空。
func edCompletionList(actLSP app.LSPMod, actMD app.MDMod, c *wui.Context, d *docs.Doc, list []text.Completion, row wui.Element, ct *ged.Theme, accept func(text.Completion)) wui.Rect {
	pop := app.PopupsOf(d)
	t := c.Theme()
	cl := pop.Compl
	if cl.Sel >= 0 && cl.Sel < len(list) {
		actLSP.ResolveCompletion(d, list[cl.Sel]) // 语言服务器给的、还没文档的问它要（不支持 resolve 的什么都不做）
	}
	p := d.Buf.Pos(cl.Start)
	box, ok := viewOf(d).ed.CharBox(p.Line, p.Col)
	if !ok {
		return wui.Rect{}
	}
	font := actMD.EditorFont()
	rowH := box.H + 2
	n := min(len(list), edCompletionRows)
	h := float32(n)*rowH + 6
	y := box.Y + box.H
	area := row.Bounds()
	above := false
	if area.H > 0 && y+h > area.H {
		if box.Y-h > 0 {
			y, above = box.Y-h, true
		} else { // 上下都放不下：放空多的那边，少画几行（不然底下的被编辑器裁掉）
			room := area.H - y
			if box.Y > room {
				room, above = box.Y, true
			}
			n = max(1, min(n, int((room-6)/rowH)))
			h = float32(n)*rowH + 6
			if above {
				y = box.Y - h
			}
		}
	}
	left, w := max(0, box.X-8), float32(edComplW)
	if area.W > 0 { // 窄的时候往左挪，再窄变窄，不压出编辑器
		w = min(w, area.W)
		left = max(0, min(left, area.W-w))
	}
	first := min(max(0, cl.Sel-n+1), len(list)-n)
	infos, rich := edComplInfosRange(actLSP.CompletionInfo, actLSP.LSPCompletions, d, list, first, first+n, cl.Sel)
	frostFill(c, wui.Column(c.Key("edcompl")).Absolute().Left(left).Top(y).Width(w).Padding(3).Radius(ctlRadius), widgetBg(t)).
		Border(1, t.Border).Shadow(shadowFloat()).Children(func() {
		for i := first; i < first+n; i++ {
			it := list[i]
			r := wui.Row(c.Key(i)).Height(rowH).Padding(0, 6).Gap(8).AlignItems(wui.Center).Radius(ctlRadius).
				Cursor(wui.CursorPointer).Label(it.Label)
			if i == cl.Sel {
				r.Background(accentTint(t).Alpha(softAlpha(t)))
			} else if r.Hovered() {
				r.Background(toolFill(t, 0.06))
			}
			r.Children(func() {
				if rich {
					in, srv := infos[i]
					edComplRichRow(actMD.EditorFont, c, it, in, srv, ct)
					return
				}
				wui.Text(c, completionMark(it.Kind)).Font(font.Family).FontSize(t.FontSize - 2).TextColor(t.TextMuted).
					SingleLine().Width(16).Shrink(0)
				wui.Text(c, it.Label).Font(font.Family).FontSize(font.Size).TextColor(t.Text).SingleLine().Shrink(0)
				wui.Text(c, it.Detail).FontSize(t.FontSize - 1).TextColor(t.TextMuted).SingleLine().Ellipsis("…").
					Grow(1).MinWidth(0)
			})
			if r.Clicked() {
				accept(it)
				viewOf(d).ed.Focus()
			}
		}
	})
	lr := wui.Rect{X: left, Y: y, W: w, H: h}
	out := lr
	if in, ok := infos[cl.Sel]; ok && rich {
		if dr := edComplDoc(actMD.EditorFont, c, in, lr, above, float32(edCompletionRows)*rowH+6, area); dr.W > 0 {
			out = unionRect(lr, dr)
		}
	}
	return out
}

// unionRect 是盖住 x、y 两块的最小的那块。
func unionRect(x, y wui.Rect) wui.Rect {
	l, tp := min(x.X, y.X), min(x.Y, y.Y)
	r, b := max(x.X+x.W, y.X+y.W), max(x.Y+x.H, y.Y+y.H)
	return wui.Rect{X: l, Y: tp, W: r - l, H: b - tp}
}

// completionMark 是补全项前面的小记号：片段是 {}，别的（词、符号）是 ab。
func completionMark(k text.CompletionKind) string {
	if k == text.CompletionSnippet {
		return "{}"
	}
	return "ab"
}

// edTipCard 画悬停提示：贴在那个名字上面（上面放不下放下面），等宽字的声明，下面是注释和位置。指针离开名字后
// 指着提示的话留着（好点里面的链接），不指着了关。签名帮助的提示画成 edSigCard（躲开光标那行和 compl：补全列表盖住的那块）。
func edTipCard(win *winState, actEd app.EdMod, actHist app.HistMod, actMD app.MDMod, actLSP app.LSPMod, c *wui.Context, d *docs.Doc, row wui.Element, compl wui.Rect) {
	pop := app.PopupsOf(d)
	tip := pop.Tip
	t := c.Theme()
	if tip.Start > d.Buf.Len() {
		pop.CloseTip()
		return
	}
	p := d.Buf.Pos(tip.Start)
	box, ok := viewOf(d).ed.CharBox(p.Line, p.Col)
	if !ok {
		pop.CloseTip()
		return
	}
	if tip.Keyboard {
		if in, ok := actLSP.SignatureInfo(d); ok {
			edSigCard(win, actMD.EditorFont, c, d, in, box, row.Bounds(), compl)
			return
		}
	}
	rb := row.Bounds()
	maxW := float32(520)
	if rb.W > 0 {
		maxW = max(120, min(maxW, rb.W-16))
	}
	left := max(0, box.X-8)
	if rb.W > 0 {
		left = min(left, max(0, rb.W-maxW-8))
	}
	card := frostFill(c, wui.Column(c.Key("edtip")).Absolute().Left(left).MaxWidth(maxW).Padding(6, 8).Gap(4).Radius(ctlRadius), widgetBg(t)).
		Border(1, t.Border).Shadow(shadowFloat())
	if rb.H > 0 && box.Y > rb.H/3 {
		card.Bottom(max(0, rb.H-box.Y+2))
	} else {
		card.Top(box.Y + box.H + 2)
	}
	card.Children(func() {
		if tip.Code != "" {
			wui.Text(c, tip.Code).Font(actMD.EditorFont().Family).FontSize(actMD.EditorFont().Size).TextColor(t.Text).Shrink(1)
		}
		if cm, ok := tip.Body.(*git.BlameCommit); ok {
			blameCard(actHist, actEd, c, d, cm)
			return
		}
		tipBody(actLSP.GoToDefinition, actLSP.OpenHoverSite, c, d, tip.Body)
	})
	if viewOf(d).edOut && !card.Hovered() && !tip.Keyboard { // 签名帮助跟着光标，不跟着指针
		pop.CloseTip()
		c.Invalidate()
	}
}

// edBindingOf 是编辑器命令 cmd 的键：先看改过的（edited：app.Keymap.EditorBindings），再看 mygo 默认的；只要一下的、不要和弦。
// 一个命令有几个键时，挑 VS Code 菜单里写的那个（edMenuKeys），没有就要第一个。
func edBindingOf(edited []text.Binding, cmd text.Command) (text.Binding, bool) {
	for _, bs := range [][]text.Binding{edited, text.DefaultBindings()} {
		var first text.Binding
		for _, b := range bs {
			if b.Command != cmd || b.ThenKey != 0 || b.Key == 0 {
				continue
			}
			if want, ok := edMenuKeys[cmd]; !ok || b.Key == want {
				return b, true
			}
			if first.Key == 0 {
				first = b
			}
		}
		if first.Key != 0 {
			return first, true
		}
	}
	return text.Binding{}, false
}

// edMenuKeys 是有几个键的命令在菜单上写哪个：更改所有匹配项 VS Code 写 ⌘F2（⇧⌘L 是“选择所有匹配项”的）。
var edMenuKeys = map[text.Command]wui.Key{text.SelectAllMatches: wui.KeyF2}

// gedFileMenu 是 ged 的文件编辑器的右键菜单，照 VS Code 编辑器的右键菜单排：跳到定义、查找引用（开着语言服务器时还有重命名符号、
// 代码操作）；更改所有匹配项、
// 格式化文档；剪切、复制、粘贴；命令面板，到这为止。Grove 自己的（拆分、本地历史、Finder、复制路径）和 VS Code 一样在标签的右键菜单里，
// 保存、检查、blame 在菜单栏和命令面板里；撤销、重做、全选 VS Code 的右键菜单里也没有（菜单栏“编辑”里有）。
func gedFileMenu(actApp execActs, actEd app.EdMod, actLSP app.LSPMod, actOps app.OpsMod, m menu, d *docs.Doc) {
	g := viewOf(d).ed
	if g == nil {
		return
	}
	cur := actEd.CurrentDoc() == d
	key := func(it menuItem, id string) menuItem {
		if cur {
			shortcut(it, id)
		}
		return it
	}
	edKey := func(it menuItem, cmd text.Command) menuItem { // 编辑器自己的键（改过的照改后的，不归菜单栏）
		if cur {
			if b, ok := edBindingOf(actEd.EditorBindings(), cmd); ok {
				it.Shortcut(b.Mods, b.Key)
			}
		}
		return it
	}
	mergeMenu(actOps.ConflictAtCursor, actOps.GoToConflict, actOps.ResolveConflict, m, d)
	if app.CanGoToDefinition(d) {
		if edKey(m.Item(i18n.T("跳到定义")), text.GoToDefinition).Chosen() {
			actLSP.GoToDefinition(d, d.Caret())
		}
		if key(m.Item(i18n.T("查找引用")), "editor.findReferences").Chosen() {
			actLSP.FindReferences(d, d.Caret())
		}
		lspWriteItems(actLSP, actEd, m, d)
		m.Separator()
	}
	if edWritable(d) {
		all := m.Item(i18n.T("更改所有匹配项")).Disabled(d.Buf.Len() > app.MaxWholeTextBytes)
		if edKey(all, text.SelectAllMatches).Chosen() {
			d.Run(text.SelectAllMatches)
		}
		formatItem(actEd.CurrentDoc, actLSP.Format, m, d)
		m.Separator()
	}
	if m.Item(i18n.T("剪切")).Shortcut(wui.Super, wui.KeyX).Disabled(!g.HasSelection() || !edWritable(d)).Chosen() {
		g.Run("cut")
	}
	if m.Item(i18n.T("复制")).Shortcut(wui.Super, wui.KeyC).Disabled(!g.HasSelection()).Chosen() {
		g.Run("copy")
	}
	if m.Item(i18n.T("粘贴")).Shortcut(wui.Super, wui.KeyV).Disabled(!edWritable(d)).Chosen() {
		g.Run("paste")
	}
	m.Separator()
	if key(m.Item(i18n.T("命令面板…")), "palette.commands").Chosen() {
		actApp.Exec("palette.commands")
	}
}

// searchLineMarks 是搜索编辑器每一行上搜到的那几处（d.Hits 按行号排，Marks 是缓冲区里的字节位置），给 ged 的 LineMarks：
// 只算画出来的行，切片每次调用复用。
func searchLineMarks(d *docs.Doc, col wui.Color) func(line int) []ged.Mark {
	var spans [][2]int
	var out []ged.Mark
	return func(line int) []ged.Mark {
		spans, out = d.HitSpans(line, spans[:0]), out[:0]
		for _, s := range spans {
			out = append(out, ged.Mark{Start: s[0], End: s[1], Color: col})
		}
		return out
	}
}
