package ui

import (
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uikit"
)

// 文件标签的编辑器用 Grove 自己画的单栏编辑器（ged.NewEditor）：排字、画、光标、编辑、查找、折叠、换行、粘性滚动
// 都是 ged 的；mygo 的 editor.State（d.St）还在，缓冲区、光标和选中的字和它对齐着，所以 App 那边照旧问 St 的光标、
// 调 St.GoTo / St.Select，代码片段、词补全、格式化、拖进来的字都不用改。对齐的规矩：
//   - 每帧画之前：St 的选择和上次对齐时（Doc.EdSel）不一样，就是 App 那边挪过光标，把最新的那个给 ged（滚进视图），
//     别的光标（多光标）当 Style.Extra 画；
//   - ged 接了事件以后（Style.Changed）：ged 的选择变了就推给 St（只剩一个光标）。
//
// 多光标由 St 做（ged 只有一个光标）：St 有不止一个选择时，打字、按键在 Style.Intercept 里交给 St；⌥点击加光标。
// 补全列表、悬停提示是这里画的（ged 不认 App），跳到定义走 App。

// gedEditorOn：文件标签用 ged 的单栏编辑器（默认）；WORKBENCH_GED_EDITOR=off 退回 mygo 的。
var gedEditorOn = os.Getenv("WORKBENCH_GED_EDITOR") != "off"

// gedEditorMaxLines 是用 ged 编辑器的最多行数：再长的照旧用 mygo 的（它按需排版，ged 每次改都整份重读行）。
const gedEditorMaxLines = 50000

// useGedEditor 是这个标签这一帧用不用 ged 的编辑器：开了、有文字（文件、历史版本、设置的 JSON、搜索编辑器、终端快照；
// 只读的照样，Style.ReadOnly），不是大文件（blame 装订线、冲突块的底色、十六进制没有行号列在 gedFile 里）。
func useGedEditor(d *docs.Doc) bool {
	return gedEditorOn && d.Buf != nil && !d.Big && d.Buf.LineCount() <= gedEditorMaxLines
}

// edWritable 是这个标签能改：编辑器没设只读（历史版本、锁着的、大文件），内容也写得回（编码、本地历史那一份）。
func edWritable(d *docs.Doc) bool { return !d.ReadOnly() && d.Editable() }

type gedFileKey struct{ d *docs.Doc }
type gedFileRow struct{ d *docs.Doc }

// edRange / edSel 在 St 的选择（字节偏移）和 ged 的选择（行、行里的字节）之间换。
func edRange(b *text.Buffer, s text.Selection) ged.Range {
	a, h := b.Pos(s.Anchor), b.Pos(s.Head)
	return ged.Range{AL: a.Line, AO: a.Col, BL: h.Line, BO: h.Col}
}

func edSel(b *text.Buffer, r ged.Range) text.Selection {
	return text.Selection{Anchor: b.Offset(text.Pos{Line: r.AL, Col: r.AO}), Head: b.Offset(text.Pos{Line: r.BL, Col: r.BO})}
}

// edPull 把 St 的选择给 ged（App 那边挪过光标时），返回别的光标（多光标时 ged 当 Extra 画）。
func edPull(d *docs.Doc) []ged.Range {
	sels := d.Selections()
	prim := d.Selection()
	if !slices.Equal(sels, d.EdSel) {
		d.Ed.SetSelection(edRange(d.Buf, prim), true)
		d.EdSel = sels
		d.EdRange = d.Ed.Selection()
	}
	if len(sels) < 2 {
		return nil
	}
	extra := make([]ged.Range, 0, len(sels)-1)
	for _, s := range sels {
		if s != prim {
			extra = append(extra, edRange(d.Buf, s))
		}
	}
	return extra
}

// edPush 把 ged 的选择推给 St（ged 的变了才推）。
func edPush(d *docs.Doc) {
	r := d.Ed.Selection()
	if r == d.EdRange {
		return
	}
	d.EdRange = r
	d.SetSelections(edSel(d.Buf, r))
	d.EdSel = d.Selections()
}

// gedFile 建文件标签的 ged 编辑器（返回编辑器本身，好交键盘）：外面套一层 Row，补全列表、悬停提示叠在上面。
func gedFile(a *app.App, c *wui.Context, d *docs.Doc, keys func(wui.InputEvent) bool) wui.Element {
	if d.Ed == nil {
		d.Ed = ged.NewEditor()
	}
	g := d.Ed
	d.EdOn = true
	g.SetBuffer(d.Buf, d.Buf.Language())
	extra := edPull(d)
	t := c.Theme()
	s := gedEditorStyle(a, t)
	s.Label = d.EditLabel() // “编辑 a.go”，和 mygo 的编辑器一样
	s.Buf = d.Buf
	s.ReadOnly = !edWritable(d)
	s.Extra = extra
	s.Paste = func() string { return a.W.Proc.ReadClipboard() }
	s.Copy = func(txt string) { a.W.Proc.CopyText(txt) }
	s.Bindings = app.EditorBindings()
	s.Indent = a.DocIndent(d)
	s.Whitespace = a.W.Shared.Settings.Whitespace
	s.Guides = true
	s.Wrap = a.WrapOf(d)
	if d.Hex { // 一行 16 字节对齐着看：偏移就是行号，不要行号列、折叠、小地图和缩进线（折行 WrapOf 已经关了）
		s.NoGutter, s.Minimap, s.Guides = true, false, false
	}
	if stickyOn(a, d) {
		s.Sticky = func(_ int, rowLine func(k int) int, n int) []int {
			tree, wait := d.StickyOutline(c.Now())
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
		s.StickyShadow = pick(t, wui.RGBA(0, 0, 0, 0.12), wui.RGBA(0, 0, 0, 0.5))
	}
	s.FindBar = func(c *wui.Context, bar wui.Element) { gedFindBar(c, bar, g) }

	list := edCompletions(d)
	typed := false // 这次事件打的是标识符里的字：ged 插好以后要补全
	trig := false  // 这次事件打的是语言服务器的补全触发字符（gopls 的 "."）：插好以后要补全
	accept := func(it text.Completion) {
		if a.AcceptCompletion(d, d.EdCompl.Start, it) { // 语言服务器给的：按它的改动接（加 import 一起，一步撤销）
			d.EdCompl = nil
			return
		}
		txt := it.Insert
		if txt == "" {
			txt = it.Label
		}
		d.Select(d.EdCompl.Start, d.Caret())
		d.Insert(txt)
		d.EdCompl = nil
	}
	s.Keys = func(ev wui.InputEvent) bool {
		if ev.Kind == wui.InputKeyDown && ev.Key == wui.KeyEscape && ev.Mods == 0 {
			switch {
			case d.EdCompl != nil:
				d.EdCompl = nil
				a.CancelCompletion(d)
				return true
			case d.EdTip != nil:
				d.EdTip = nil
				a.CloseSignature(d)
				return true
			case g.Find.Open:
				g.CloseFind()
				return true
			}
		}
		return keys(ev)
	}
	s.Intercept = func(ev wui.InputEvent) bool {
		edPull(d) // App 在两帧之间挪了 St 的光标（St.Select 后紧接着打字）：先对齐再接这个事件
		if len(list) > 0 && ev.Kind == wui.InputKeyDown && ev.Mods&(wui.Super|wui.Ctrl|wui.Alt) == 0 {
			cl := d.EdCompl
			switch ev.Key {
			case wui.KeyDown:
				cl.Sel = (cl.Sel + 1) % len(list)
				return true
			case wui.KeyUp:
				cl.Sel = (cl.Sel + len(list) - 1) % len(list)
				return true
			case wui.KeyEnter, wui.KeyTab:
				if ev.Mods == 0 {
					accept(list[min(cl.Sel, len(list)-1)])
					return true
				}
			case wui.KeyEscape:
				d.EdCompl = nil
				a.CancelCompletion(d)
				return true
			}
		}
		if ev.Kind == wui.InputPointerDown && ev.Button == 0 && ev.Mods&wui.Alt != 0 && ev.Mods&(wui.Super|wui.Ctrl|wui.Shift) == 0 {
			if line, off, ok := g.PointAt(ev.X, ev.Y); ok { // ⌥点击：多加一个光标
				o := d.Buf.Offset(text.Pos{Line: line, Col: off})
				d.SetSelections(append(d.Selections(), text.Selection{Anchor: o, Head: o})...)
				g.Focus()
				return true
			}
		}
		if ev.Kind == wui.InputText {
			typed = isWordText(ev.Text)
			trig = !typed && a.CompletionTrigger(d, ev.Text)
			if !typed {
				d.EdCompl = nil
			}
		}
		if len(d.Selections()) < 2 {
			return false
		}
		return edMulti(a, d, ev, s.Keys)
	}
	s.Changed = func() {
		edPush(d)
		if typed {
			typed = false
			if d.EdCompl == nil {
				edComplete(a, d, false)
			}
		}
		if trig {
			trig = false
			edComplete(a, d, false)
		}
	}
	s.Fallback = func(cmd text.Command) bool { return edFallback(a, d, cmd) }
	s.Hover = func(line, off int) {
		if line < 0 {
			d.EdOut = true
			return
		}
		d.EdOut = false
		edHover(a, d, d.Buf.Offset(text.Pos{Line: line, Col: off}))
	}
	s.Changes = edChanges(d)
	if len(s.Changes) > 0 {
		s.GutterClick = func(line int) bool { return a.TogglePeek(d, line) }
	}
	s.Squiggles = edSquiggles(d, fullCodeTheme(t))
	if in := d.BlameInlay; in.Text != "" && in.Offset <= d.Buf.Len() { // 行内 blame（a.SyncInlineBlame 算好的）
		s.Notes = []ged.Note{{Line: d.Buf.Pos(in.Offset).Line, Text: in.Text}}
		s.NoteColor = t.TextMuted
	}
	if app.CanGoToDefinition(d) {
		s.Definition = func(line, off int) { a.GoToDefinition(d, d.Buf.Offset(text.Pos{Line: line, Col: off})) }
	}
	// 冲突块染底色（mergeBar 在上面，⌃⌥1 / 2 / 3 这些键在 keys 里）
	s.LineFill = conflictFill(t, d.ConflictBlocks())
	if d.Kind == docs.SearchDoc { // 搜索编辑器：每一处涂上和结果列表一样的底，⌘点一行打开那个文件（双击、回车在 searchDocKeys）
		s.LineMarks = searchLineMarks(d, t.Warning.Alpha(0.3))
		s.Definition = func(line, off int) { a.OpenSearchHit(d, d.Offset(line, off)) }
	}
	owner := menuOwner{"gedfile", d.Where()}
	s.Menu = menuPointer(a, c, g.Bounds(), owner, func(m menu) { gedFileMenu(a, m, d) })

	blame := d.ShowBlame && a.CanBlame(d) // 开着 blame：编辑器左边留出装订线的宽，再在左边叠一列（blameColumn，按 LineTop 对齐）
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
		if blame {
			blameColumn(a, c, d, left, edBlameGeom(d))
		}
		var compl wui.Rect
		if len(list) > 0 {
			compl = edCompletionList(a, c, d, list, row, accept)
		}
		if d.EdTip != nil {
			edTipCard(a, c, d, row, compl)
		}
		edPeekCard(a, c, d, row, left)
	})
	if el.FocusWithin() {
		sp, x, y := g.KeySpot()
		b := g.Bounds()
		wsOf(a).menuKeyAt = &uikit.MenuKeyTarget{Owner: owner, X: b.X + x, Y: b.Y + y,
			Build: func(m uikit.MenuSink) { g.SetSpot(sp); gedFileMenu(a, m, d) }}
	}
	return el
}

// gedEditorStyle 是文件编辑器的样子：编辑器的颜色和字（不是 Diff 的小半号）。
func gedEditorStyle(a *app.App, t *wui.Theme) ged.Style {
	ct := fullCodeTheme(t)
	s := gedStyleBase(t, ct, a.EditorFont())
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

// edMulti 是多光标时的事件：交给 St 做（ged 只画结果）。键按键位表查成命令，St 执行；打字、粘贴插到每个光标处；
// Esc 只留最新的光标。查找、跳行、补全、跳到定义这些照单个光标的路走（edFallback）。
func edMulti(a *app.App, d *docs.Doc, ev wui.InputEvent, keys func(wui.InputEvent) bool) bool {
	switch ev.Kind {
	case wui.InputText:
		d.Insert(ev.Text)
		return true
	case wui.InputCommand:
		switch ev.Text {
		case "copy", "cut", "paste", "undo", "redo", "selectAll":
			return edRunMulti(a, d, map[string]text.Command{"copy": text.Copy, "cut": text.Cut, "paste": text.Paste,
				"undo": text.Undo, "redo": text.Redo, "selectAll": text.SelectAll}[ev.Text])
		}
	case wui.InputKeyDown:
		if keys(ev) {
			return true
		}
		if ev.Key == wui.KeyEscape && ev.Mods == 0 {
			d.SetSelections(d.Selection())
			return true
		}
		cmd, eaten := d.Ed.Lookup(ev)
		if eaten {
			return true
		}
		if cmd == text.NoCommand {
			return false
		}
		return edRunMulti(a, d, cmd)
	}
	return false
}

// edRunMulti 在 St 上执行一个命令（多光标时）：剪贴板走 Grove 的（St 没有画就碰不到窗口的剪贴板），
// 要界面的（查找、跳行、补全……）走 edFallback。
func edRunMulti(a *app.App, d *docs.Doc, cmd text.Command) bool {
	switch cmd {
	case text.Copy, text.Cut:
		if txt := d.SelectedText(); txt != "" {
			a.W.Proc.CopyText(txt)
			if cmd == text.Cut {
				d.Insert("")
			}
		}
		return true
	case text.Paste:
		d.Insert(a.W.Proc.ReadClipboard())
		return true
	case text.Find, text.FindReplace, text.FindNext, text.FindPrevious, text.GoToLine, text.ShowCompletions,
		text.GoToDefinition, text.ShowHover:
		d.SetSelections(d.Selection())
		return d.Ed.Command(cmd)
	}
	d.Exec(cmd)
	return true
}

// edFallback 是 ged 自己不做的命令：跳行开命令面板的 ":"，补全、跳到定义、悬停走 App，别的交给 St（多加光标、
// 选下一处一样的……），做完把 St 的选择拉回 ged。
func edFallback(a *app.App, d *docs.Doc, cmd text.Command) bool {
	switch cmd {
	case text.GoToLine:
		a.OpenPalette(":")
		return true
	case text.ShowCompletions:
		edComplete(a, d, true)
		return true
	case text.GoToDefinition:
		if app.CanGoToDefinition(d) {
			a.GoToDefinition(d, d.Caret())
		}
		return true
	case text.ShowHover:
		if app.CanGoToDefinition(d) {
			d.EdOut = false
			edHover(a, d, d.Caret())
		}
		return true
	}
	ok := d.Exec(cmd)
	edPull(d)
	return ok
}

// edHover 给 off 处的名字开悬停提示（没有声明的关掉）。
// 语言服务器开着时先给按名字找的，它的回复到了（还是这个词、内容没变、指针还在编辑器里、提示没被换掉）再原地换成它的。
func edHover(a *app.App, d *docs.Doc, off int) {
	if d.EdTip != nil && d.EdTip.Keyboard {
		return // 签名帮助开着：悬停不换掉它
	}
	var h *app.Hover
	if !a.W.Shared.Settings.NoHoverDef && app.CanGoToDefinition(d) {
		h = a.HoverAt(d, off)
		var tip *docs.Tip
		if lh := a.LSPHover(d, off, func(lh *app.Hover) {
			if !d.EdOut && d.EdTip == tip {
				edShowHover(a, d, off, lh)
			}
		}); lh != nil {
			h = lh
		}
		defer func() { tip = d.EdTip }()
	}
	edShowHover(a, d, off, h)
}

// edShowHover 显示 off 处的悬停提示：盖住它的诊断，再是 h（名字的声明和注释）；两样都没有就收起。
func edShowHover(a *app.App, d *docs.Doc, off int, h *app.Hover) {
	if d.EdTip != nil && d.EdTip.Keyboard {
		return
	}
	ds := edDiagnosticsAt(d, off)
	if h == nil && len(ds) == 0 {
		d.EdTip = nil
		return
	}
	start, end, code := off, off, ""
	if h != nil {
		start, end, code = h.Start, h.End, h.Code
	} else {
		start, end = ds[0].Start, ds[0].End
	}
	d.ShowTip(&docs.Tip{Start: start, End: end, Code: code, Body: app.HoverTip{Diags: ds, Hover: h}})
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

func severityColor(ct *editor.Theme, s text.Severity) wui.Color {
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

// edChanges 是跟 HEAD 比改了的行（app.DocHunks），给 ged 画行号右边的竖条。
func edChanges(d *docs.Doc) []ged.Change {
	hs := app.DocHunks(d)
	if len(hs) == 0 {
		return nil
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
	return out
}

// edSquiggles 是诊断的波浪线（颜色按严重程度）。
func edSquiggles(d *docs.Doc, ct *editor.Theme) []ged.Squiggle {
	ds := d.Diagnostics()
	if len(ds) == 0 {
		return nil
	}
	n := d.Buf.Len()
	out := make([]ged.Squiggle, 0, len(ds))
	for _, g := range ds {
		a, b := d.Buf.Pos(min(max(g.Start, 0), n)), d.Buf.Pos(min(max(g.End, g.Start, 0), n))
		out = append(out, ged.Squiggle{Range: ged.Range{AL: a.Line, AO: a.Col, BL: b.Line, BO: b.Col}, Color: severityColor(ct, g.Severity)})
	}
	return out
}

// edPeekCard 是 ged 编辑器上改动的就地卡（点了改动竖条开的，和 mygo 编辑器的 peekCard 同一张卡）：卡顶在这一块下面；left 是编辑器左边让出的宽（blame 装订线）。
func edPeekCard(a *app.App, c *wui.Context, d *docs.Doc, row wui.Element, left float32) {
	h, i, n, ok := a.PeekHunk(d)
	if !ok {
		return
	}
	g := d.Ed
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
	peekCardAt(a, c, d, left+g.LineX(1)-g.Bounds().X-4, top, maxH, lh, check, h, i, n)
}

// edComplete 在光标处要补全（敲字时 explicit 是 false，⌃Space 是 true）：词、片段由 App 给（a.Complete → d.ShowCompletions）。
func edComplete(a *app.App, d *docs.Doc, explicit bool) {
	if d.Kind != docs.File || !edWritable(d) || len(d.Selections()) > 1 {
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
	a.Complete(d, text.CompletionRequest{Offset: cur, Prefix: line[start:p.Col], Version: d.Buf.Version(), Explicit: explicit})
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

// edCompletions 是补全列表这一帧给的项：按光标前打的字筛（字按顺序出现、不分大小写，开头对得上的在前）。
// 光标出了那个词、换了行、多光标、筛完没了，列表关掉。
func edCompletions(d *docs.Doc) []text.Completion {
	cl := d.EdCompl
	if cl == nil {
		return nil
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < cl.Start || cl.Start > n || len(d.Selections()) > 1 || d.Buf.Pos(cur).Line != d.Buf.Pos(cl.Start).Line {
		d.EdCompl = nil
		return nil
	}
	typed := strings.ToLower(d.Buf.Slice(cl.Start, cur))
	var first, rest []text.Completion
	for _, it := range cl.Items {
		key := it.FilterText
		if key == "" {
			key = it.Label
		}
		low := strings.ToLower(key)
		switch {
		case strings.HasPrefix(low, typed):
			first = append(first, it)
		case subsequence(low, typed):
			rest = append(rest, it)
		}
	}
	out := append(first, rest...)
	if len(out) == 0 {
		d.EdCompl = nil
		return nil
	}
	cl.Sel = min(cl.Sel, len(out)-1)
	return out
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
func edCompletionList(a *app.App, c *wui.Context, d *docs.Doc, list []text.Completion, row wui.Element, accept func(text.Completion)) wui.Rect {
	t := c.Theme()
	cl := d.EdCompl
	if cl.Sel >= 0 && cl.Sel < len(list) {
		a.ResolveCompletion(d, list[cl.Sel]) // 语言服务器给的、还没文档的问它要（不支持 resolve 的什么都不做）
	}
	p := d.Buf.Pos(cl.Start)
	box, ok := d.Ed.CharBox(p.Line, p.Col)
	if !ok {
		return wui.Rect{}
	}
	font := a.EditorFont()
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
	infos, rich := edComplInfos(a, d, list)
	first := min(max(0, cl.Sel-n+1), len(list)-n)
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
					edComplRichRow(a, c, it, in, srv)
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
				d.Ed.Focus()
			}
		}
	})
	lr := wui.Rect{X: left, Y: y, W: w, H: h}
	out := lr
	if in, ok := infos[cl.Sel]; ok && rich {
		if dr := edComplDoc(a, c, in, lr, above, float32(edCompletionRows)*rowH+6, area); dr.W > 0 {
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
func edTipCard(a *app.App, c *wui.Context, d *docs.Doc, row wui.Element, compl wui.Rect) {
	tip := d.EdTip
	t := c.Theme()
	if tip.Start > d.Buf.Len() {
		d.EdTip = nil
		return
	}
	p := d.Buf.Pos(tip.Start)
	box, ok := d.Ed.CharBox(p.Line, p.Col)
	if !ok {
		d.EdTip = nil
		return
	}
	if tip.Keyboard {
		if in, ok := a.SignatureInfo(d); ok {
			edSigCard(a, c, d, in, box, row.Bounds(), compl)
			return
		}
	}
	card := frostFill(c, wui.Column(c.Key("edtip")).Absolute().Left(max(0, box.X-8)).MaxWidth(520).Padding(6, 8).Gap(4).Radius(ctlRadius), widgetBg(t)).
		Border(1, t.Border).Shadow(shadowFloat())
	if box.Y > row.Bounds().H/3 {
		card.Bottom(row.Bounds().H - box.Y + 2)
	} else {
		card.Top(box.Y + box.H + 2)
	}
	card.Children(func() {
		if tip.Code != "" {
			wui.Text(c, tip.Code).Font(a.EditorFont().Family).FontSize(a.EditorFont().Size).TextColor(t.Text).Shrink(1)
		}
		tipBody(a, c, d, tip.Body)
	})
	if d.EdOut && !card.Hovered() && !tip.Keyboard { // 签名帮助跟着光标，不跟着指针
		d.EdTip = nil
		c.Invalidate()
	}
}

// edBindingOf 是编辑器命令 cmd 的键：先看改过的（app.EditorBindings），再看 mygo 默认的；只要一下的、不要和弦。
// 一个命令有几个键时，挑 VS Code 菜单里写的那个（edMenuKeys），没有就要第一个。
func edBindingOf(cmd text.Command) (text.Binding, bool) {
	for _, bs := range [][]text.Binding{app.EditorBindings(), text.DefaultBindings()} {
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
func gedFileMenu(a *app.App, m menu, d *docs.Doc) {
	g := d.Ed
	if g == nil {
		return
	}
	cur := a.CurrentDoc() == d
	key := func(it menuItem, id string) menuItem {
		if cur {
			shortcut(it, id)
		}
		return it
	}
	edKey := func(it menuItem, cmd text.Command) menuItem { // 编辑器自己的键（改过的照改后的，不归菜单栏）
		if cur {
			if b, ok := edBindingOf(cmd); ok {
				it.Shortcut(b.Mods, b.Key)
			}
		}
		return it
	}
	mergeMenu(a, m, d)
	if app.CanGoToDefinition(d) {
		if edKey(m.Item(i18n.T("跳到定义")), text.GoToDefinition).Chosen() {
			a.GoToDefinition(d, d.Caret())
		}
		if key(m.Item(i18n.T("查找引用")), "editor.findReferences").Chosen() {
			a.FindReferences(d, d.Caret())
		}
		lspWriteItems(a, m, d)
		m.Separator()
	}
	if edWritable(d) {
		all := m.Item(i18n.T("更改所有匹配项")).Disabled(d.Buf.Len() > app.MaxWholeTextBytes)
		if edKey(all, text.SelectAllMatches).Chosen() {
			d.Run(text.SelectAllMatches)
		}
		formatItem(a, m, d)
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
		a.Exec("palette.commands")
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
