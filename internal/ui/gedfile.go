package ui

import (
	"cmp"
	"slices"
	"time"
	"unsafe"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 文件标签的编辑器用 Grove 自己画的单栏编辑器（ged.NewEditor）：排字、画、光标、编辑、查找、折叠、换行、粘性滚动
// 都是 ged 的；App 那边的光标和选中的字在 Doc 的编辑模型里（docs/editing.go：Selections、GoTo、Select），代码片段、
// 词补全、格式化、拖进来的字都只碰模型。两边对齐的规矩：
//   - ged 每次重来（Style）、接输入之前，和每次跳（onBeat）：模型的选择换过了（Doc.Placed 和上次对齐时不一样），就是 App
//     那边挪了光标，几个光标都给 ged，滚进视图（重新读了内容、光标放回原来那行的不滚：Doc.Jumped）。只是文字在别处改了的不算：两边按同一条规则（text.Edits.Caret）各自
//     跟上，视图不为它滚；
//   - ged 接了输入以后（Style.Changed）：ged 的选择或者文字变了就推给模型。
//
// 多光标是 ged 的（打字、按键、⌥点击加光标都在 ged 里做），几个光标都和模型对齐。
// 补全列表、悬停提示、就地卡叠在上面（edpopup.go；ged 不认 App），跳到定义走 App。

// stickyOn：d 的编辑器要不要粘性滚动——设置开着、是文件标签、读好了、不是大文件和十六进制（Outline 再看语言和大小）。
func stickyOn(set *workspace.Settings, d *docs.Doc) bool {
	return !set.NoStickyScroll && d.IsFile() && d.Buf != nil && !d.Big && !d.Hex
}

// edWritable 是这个标签能改：编辑器没设只读（历史版本、锁着的、大文件），内容也写得回（编码、本地历史那一份）。
func edWritable(d *docs.Doc) bool { return !d.ReadOnly() && d.Editable() }

// edRange / edSel 在模型的选择（字节偏移）和 ged 的选择（行、行里的字节）之间换。
func edRange(b *text.Buffer, s text.Selection) ged.Range {
	a, h := b.Pos(s.Anchor), b.Pos(s.Head)
	return ged.Range{AL: a.Line, AO: a.Col, BL: h.Line, BO: h.Col}
}

func edSel(b *text.Buffer, r ged.Range) text.Selection {
	return text.Selection{Anchor: b.Offset(text.Pos{Line: r.AL, Col: r.AO}), Head: b.Offset(text.Pos{Line: r.BL, Col: r.BO})}
}

// edPull 把模型的选择给 ged（App 那边挪过光标时，返回 true）：几个光标都给，主光标最后。
func edPull(d *docs.Doc) bool {
	v := edViewOf(d)
	if v.placed == d.Placed() && v.at.buf == d.Buf {
		return false
	}
	sels, prim := d.Selections(), d.Selection()
	rs := make([]ged.Range, 0, len(sels))
	for _, s := range sels {
		if s != prim {
			rs = append(rs, edRange(d.Buf, s))
		}
	}
	v.ed.SetSelections(append(rs, edRange(d.Buf, prim)), v.jumped != d.Jumped())
	v.aligned(d)
	return true
}

// push 把 ged 的选择推给模型（ged 的变了，或者它改了字：还在第几行第几列，偏移也不一样了）。先 sync：ged 没跟上的文字
// 上，它的第几行第几列说的是别的地方；App 刚放的光标比 ged 的新。
func (w *edWire) push() {
	w.sync()
	d, v := w.d, edViewOf(w.d)
	rs := v.ed.Selections()
	if slices.Equal(rs, v.ranges) && v.at == (bufVer{d.Buf, d.Buf.Version()}) {
		return
	}
	sels := make([]text.Selection, len(rs))
	for i, r := range rs {
		sels[i] = edSel(d.Buf, r)
	}
	d.SetSelections(sels...)
	v.aligned(d)
}

// aligned 记下两边刚对齐时的样子。
func (v *edView) aligned(d *docs.Doc) {
	v.placed, v.jumped = d.Placed(), d.Jumped()
	v.at, v.ranges = bufVer{d.Buf, d.Buf.Version()}, v.ed.Selections()
}

// edActs 是编辑器要用的 App 的各个模块。
type edActs struct {
	win     *app.Window
	app     execActs
	ed      app.EdMod
	hist    app.HistMod
	lsp     langclient.Mod
	md      app.MDMod
	ops     app.OpsMod
	palette app.PaletteMod
	repos   app.ReposMod
	search  app.SearchMod
}

// edWire 是一个文件标签的 ged 编辑器和 App 之间的接线，编辑器挂着的时候在。
type edWire struct {
	edActs
	h    *winHook
	d    *docs.Doc
	v    *edView
	g    *ged.Diff
	keys func(ged.InputEvent) bool // 标签那边先接的键（docKeys）
	pops *edPopups

	seen  bufVer // ged 上次重来时缓冲区是哪一版：别处改了字要它再来一遍
	stale bool   // sync 挪了 ged 的光标、换了缓冲区，还没让它重来

	typed   bool // 这次输入打的是标识符里的字：ged 插好以后要补全
	trigger bool // 这次输入打的是语言服务器的补全触发字符（gopls 的 "."）：插好以后要补全
}

type bufVer struct {
	buf *text.Buffer
	ver uint64
}

// gedFile 建文件标签的 ged 编辑器，返回编辑器本身（好交键盘、接拖放）：左边是 blame（开着时），上面叠着补全列表、
// 悬停提示和改动的就地卡。d.Buf 要已经有了。
func gedFile(acts edActs, d *docs.Doc, keys func(ged.InputEvent) bool) wui.Element {
	v := edViewOf(d)
	w := &edWire{edActs: acts, h: hook(), d: d, v: v, g: v.editor(), keys: keys}
	d.SetEditorView(gedEdView{gedFindView{w.g, w.h}})
	w.sync()
	w.pops = &edPopups{w: w}
	onBeat(w.beat)

	var el wui.Element
	blame := func() bool { return app.BlameOf(d).Show && acts.hist.CanBlame(d) }
	when(blame, func() { blameStaleBar(d) })
	row := wui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch))
	size := row.Size()
	row.Children(func() {
		when(blame, func() {
			wide := func() float32 { return blameWidth(size.Get().Width) }
			wui.Box().Style(style.Width(wide), style.NoShrink(true)).Children(func() { // blame 那一列绝对定位，这里给它让出地方
				blameColumn(acts.hist, acts.ed, d, wide, func(line int) float32 {
					v.geom.Get() // 滚了、折叠了、行高变了
					return w.g.Viewport().LineTop(line)
				})
			})
		})
		wui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			el = ged.View(w.g, w.style())
			ctxMenu(el, func(m menu) {
				if !w.g.ContextMenu().None() {
					w.menu(m)
				}
			})
			w.pops.build()
		})
	})
	return el
}

// sync 把 App 那边的缓冲区和选择给 ged；变了记在 stale 里，由 beat 让 ged 重来。
func (w *edWire) sync() {
	d := w.d
	if d.Buf == nil { // 重新读着：标签那边马上换掉这个视图
		return
	}
	w.g.SetBuffer(d.Buf, d.Buf.Language())
	if edPull(d) {
		w.stale = true
	}
}

// beat 在每次跳之后：App 改了字、挪了光标，ged 跟上；补全列表选中的那项去要文档；指针离开了的悬停提示收掉。
func (w *edWire) beat() {
	d := w.d
	if d.Buf == nil {
		return
	}
	w.md.EditorOptions(d)
	w.sync()
	if w.stale || w.seen != (bufVer{d.Buf, d.Buf.Version()}) {
		w.g.Refresh()
	}
	d.RestoreTop() // 恢复的标签、预览切回来的：先滚过去，排过版再滚一次（placed：光标不在视野里时第一次会被挪走）
	w.pops.beat()
}

// placed 在 ged 摆好、滚了以后：叠在上面的跟着摆，blame 那一列跟着走。
func (w *edWire) placed() {
	g, b := w.g, w.g.Bounds()
	geom := edGeom{scroll: g.ScrollY, lh: g.RowHeight(), w: b.W, h: b.H}
	if w.d.Buf != nil {
		geom.rows = g.Viewport().RowOf(float64(w.d.Buf.LineCount()))
	}
	if geom != w.v.geom.Peek() {
		w.v.geom.Set(geom)
		if w.pops.open() {
			w.h.changed() // 露几行补全、放不放得下跟着编辑器的大小
		}
	}
	if geom.lh > 0 && geom.h > 0 {
		w.d.SettleTop()
	}
	w.pops.relayout()
}

// edState 是编辑器画成什么样要看的应用状态（文字和选择另外对，见 sync）：变了就让 ged 重来一遍。
type edState struct {
	buf                       *text.Buffer
	lang                      *text.Language // 状态栏上换了语言：文字没变，颜色变了
	font                      wui.Font
	label, indent, whitespace string
	tab                       int
	readOnly, wrap            bool
	hex, sticky, def, search  bool
	snippet                   bool           // 正在填代码片段
	mineBelow                 bool           // 冲突块里我的在下半（变基）：底色对调
	change                    *text.DiffHunk // 改动块那个切片（HunkTracker 没重算就还是它）
	changes                   int
	diag                      *text.Diagnostic // 诊断那个切片（挪过、换过就是新的）
	diags                     int
	note                      string // 行内 blame
	noteAt                    int
	problems                  string          // 哪些行的行尾写问题（Settings.ProblemText）
	caretLine                 int             // 只在光标所在的行写时，是哪一行
	found                     *app.FoundRange // 侧栏的搜索在这个文件里找到的（重算过就是新的）
	founds                    int
	lineHeight                float32 // Settings.LineHeight
	minimap                   bool
}

func (w *edWire) state() edState {
	d := w.d
	if d.Buf == nil {
		return edState{}
	}
	set := w.win.Settings()
	hs, ds, fs, in := w.ed.DocHunks(d), d.Diagnostics(), w.search.Found(d), app.BlameOf(d).Inlay
	st := edState{buf: d.Buf, lang: d.Buf.Language(), font: w.md.EditorFont(), label: d.EditLabel(), indent: w.repos.DocIndent(d), whitespace: set.Whitespace,
		readOnly: !edWritable(d), wrap: w.md.WrapOf(d), hex: d.Hex, sticky: stickyOn(set, d), def: langclient.CanGoToDefinition(d), search: app.IsSearchDoc(d),
		snippet:   langclient.SnippetsOf(d).Active != nil,
		mineBelow: w.ops.MineBelow(d),
		change:    unsafe.SliceData(hs), changes: len(hs), diag: unsafe.SliceData(ds), diags: len(ds), found: unsafe.SliceData(fs), founds: len(fs), note: in.Text, noteAt: in.Offset,
		problems: set.ProblemText, lineHeight: set.LineHeight, minimap: set.Minimap}
	if st.diags > 0 && st.problems == "" {
		st.caretLine = d.CaretPos().Line
	}
	st.tab, _ = w.md.IndentOf(d) // 制表符画几格跟状态栏里的缩进宽度（“Tab 8”）
	return st
}

// style 是给 ged.View 的：每次要来的是编辑器现在的样子。
func (w *edWire) style() func() ged.Style {
	d := w.d
	state := read(w.state)
	font := read(w.md.EditorFont)
	base := wui.NewMemoFunc(func() ged.Style { return w.baseStyle(font.Get()) }, func(_, _ ged.Style) bool { return false })
	marks := searchLineMarks(d, gray(theme(), grayPress))
	t := theme()
	var changes memo1[*text.DiffHunk, []ged.Change]
	type diagKey struct {
		at  *text.Diagnostic
		ver bufVer
	}
	var squiggles memo1[diagKey, []ged.Squiggle]
	var problems memo1[diagKey, []ged.Note]
	var found memo1[*app.FoundRange, []ged.Range]
	return func() ged.Style {
		st, s := state.Get(), base.Get()
		if st.buf == nil || d.Buf == nil {
			return s
		}
		w.sync()
		w.stale, w.seen = false, bufVer{d.Buf, d.Buf.Version()}
		s.Buf, s.Label, s.ReadOnly, s.Indent, s.Tab, s.Whitespace, s.Wrap = d.Buf, st.label, st.readOnly, st.indent, st.tab, st.whitespace, st.wrap
		s.LineHeight, s.Minimap = st.lineHeight, st.minimap
		if st.hex { // 一行 16 字节对齐着看：偏移就是行号，不要行号列、折叠、小地图和缩进线（折行 WrapOf 已经关了）
			s.NoGutter, s.Minimap, s.Guides = true, false, false
		}
		s.NoWordOccur = st.hex || st.search // 搜索编辑器的底色是搜到的那几处；十六进制没有词
		s.NoNumbers = st.search             // 每行开头写着文件里的行号
		s.NoOccur = st.snippet
		if !st.sticky {
			s.Sticky = nil
		}
		if st.changes > 0 {
			s.Changes = changes.get(st.change, func() []ged.Change { return edChanges(w.ed.DocHunks(d)) })
		} else {
			s.GutterClick = nil
		}
		if st.founds > 0 {
			s.Found = found.get(st.found, func() []ged.Range { return edFound(w.search.Found(d)) })
		}
		if st.diags > 0 {
			key := diagKey{unsafe.SliceData(d.Diagnostics()), w.seen}
			s.Squiggles = squiggles.get(key, func() []ged.Squiggle { return edSquiggles(d, s.Code) })
			if st.problems != "off" {
				s.Notes = problems.get(key, func() []ged.Note { return problemNotes(d, s.Code) })
			}
			if st.problems == "" {
				i, ok := noteOn(s.Notes, st.caretLine)
				s.Notes = s.Notes[i:]
				if s.Notes = s.Notes[:min(1, len(s.Notes))]; !ok {
					s.Notes = nil
				}
			}
		}
		if st.note != "" && st.noteAt <= d.Buf.Len() { // 行内 blame（a.SyncInlineBlame 算好的）；这一行写着问题就让给它
			line := d.Buf.Pos(st.noteAt).Line
			if i, ok := noteOn(s.Notes, line); !ok {
				s.Notes = slices.Insert(slices.Clip(s.Notes), i, ged.Note{Line: line, Text: st.note})
			}
		}
		// 冲突块染底色（mergeBar 在上面，⌃⌥1 / 2 / 3 这些键在 keys 里）
		s.LineFill = conflictFill(t, d.ConflictBlocks(), st.mineBelow)
		switch {
		case st.search: // 搜索编辑器：每一处涂上和结果列表一样的底，⌘点一行打开那个文件（双击、回车在 searchDocKeys）
			s.LineMarks = marks
			s.Definition = func(line, off int) { w.search.OpenSearchHit(d, d.Offset(line, off)) }
		case !st.def:
			s.Definition = nil
		}
		return s
	}
}

// memo1 记着上一次算的：key 没变就还是它。
type memo1[K comparable, V any] struct {
	key K
	val V
	ok  bool
}

func (m *memo1[K, V]) get(key K, make func() V) V {
	if !m.ok || m.key != key {
		m.key, m.val, m.ok = key, make(), true
	}
	return m.val
}

// baseStyle 是编辑器的样子里不跟着标签的状态变的：颜色、字、回调（用不上的由 style 去掉）。
func (w *edWire) baseStyle(font wui.Font) ged.Style {
	d, g := w.d, w.g
	s := gedEditorStyle(font, theme())
	s.Copy, s.Paste = w.win.Proc.CopyText, w.win.Proc.ReadClipboard
	s.Bindings = w.win.Proc.Keys().EditorBindings()
	s.Guides = true
	gedSticky(&s, g, func(_ int, now time.Time) (*outline.Tree, time.Duration) { return d.StickyOutline(now) })
	s.FindBar = func(bar wui.Element) { gedFindBar(bar, g, i18n.T("在文件里查找"), w.search) }
	s.Intercept, s.Keys, s.Changed, s.Placed = w.intercept, w.onKeys, w.changed, w.placed
	s.Fallback = func(cmd text.Command) bool {
		return w.fallback(cmd)
	}
	s.Hover, s.NoteHover = act2(w.hover), act1(w.noteHover)
	s.GutterClick = func(line int) bool { return w.ed.TogglePeek(d, line) }
	s.NoteColor = faintInk(theme())
	s.Definition = func(line, off int) { w.lsp.GoToDefinition(d, d.Offset(line, off)) }
	return s
}

// hover 是指针在第 line 行第 off 个字节上停稳了，或者走了（line 是 -1）。
func (w *edWire) hover(line, off int) {
	if w.v.out = line < 0; !w.v.out {
		edHover(w.win.Settings(), w.lsp, w.d, w.d.Offset(line, off))
	}
}

// noteHover 是指针停在行尾的淡字上：问题的全文，或者行内 blame 那次提交的卡片。
func (w *edWire) noteHover(line int) {
	d, pop := w.d, langclient.PopupsOf(w.d)
	if ds := problemsOn(d, line); len(ds) > 0 && w.showsProblem(line) {
		if pop.Tip == nil || !pop.Tip.Keyboard {
			w.v.out = false
			end := d.Buf.Snapshot().LineEnd(line)
			pop.ShowTip(&docs.Tip{Start: end, End: end, Body: langclient.HoverTip{Diags: ds}})
		}
		return
	}
	cm := app.LineBlame(d)
	if cm == nil || cm.Uncommitted() || line != d.CaretPos().Line || pop.Tip != nil && pop.Tip.Keyboard {
		return
	}
	w.v.out = false
	end := d.Buf.Snapshot().LineEnd(line)
	pop.ShowTip(&docs.Tip{Start: end, End: end, Body: cm})
}

// accept 接补全列表里的一项：语言服务器给的按它的改动接（加 import 一起，一步撤销），别的换掉正打着的词。
func (w *edWire) accept(it text.Completion) {
	d, pop := w.d, langclient.PopupsOf(w.d)
	if pop.Compl == nil {
		return
	}
	if start := pop.Compl.Start; !w.lsp.AcceptCompletion(d, start, it) {
		txt := it.Insert
		if txt == "" {
			txt = it.Label
		}
		d.Select(start, d.Caret())
		d.Insert(txt)
	}
	pop.CloseCompl()
}

// intercept 先拿到 ged 的每个输入：补全列表开着时的键归它，打的字记下来要不要补全。
func (w *edWire) intercept(ev ged.InputEvent) bool {
	if w.d.Buf == nil {
		return false
	}
	w.typed, w.trigger = false, false
	w.sync() // App 刚挪了光标（Select 后紧接着打字）：先对齐再接这个输入
	pop := langclient.PopupsOf(w.d)
	if edComplKey(pop, edCompletions(w.d), w.pops.complPage(), ev, w.accept, func() { w.lsp.CancelCompletion(w.d) }) {
		return true
	}
	if ev.Kind == ged.InputText {
		w.typed = isWordText(ev.Text)
		w.trigger = !w.typed && w.lsp.CompletionTrigger(w.d, ev.Text)
		if !w.typed {
			pop.CloseCompl()
		}
	}
	return false
}

// onKeys 是 ged 交给外面先接的键：Esc 一样一样地关，别的归标签（docKeys）。
func (w *edWire) onKeys(ev ged.InputEvent) bool {
	if pop := langclient.PopupsOf(w.d); ev.Kind == ged.InputKeyDown && ev.Key == wui.KeyEscape && ev.Mods == 0 {
		switch {
		case pop.Compl != nil:
			pop.CloseCompl()
			w.lsp.CancelCompletion(w.d)
			return true
		case pop.Tip != nil:
			pop.CloseTip()
			w.lsp.CloseSignature(w.d)
			return true
		case w.g.Find.Open:
			w.g.Search().Close()
			return true
		}
	}
	return w.keys(ev)
}

// changed 在 ged 接了一个输入以后：选择推给模型，打了字的看要不要补全。
func (w *edWire) changed() {
	d := w.d
	if d.Buf == nil {
		return
	}
	w.push()
	if w.trigger || w.typed && langclient.PopupsOf(d).Compl == nil {
		edComplete(w.lsp.Complete, d, false)
	}
	w.typed, w.trigger = false, false
	w.h.changed() // 拖着选字、菜单栏来的命令不经过 observe
}

// run 是跑一条编辑菜单的命令（右键菜单用）。
func (w *edWire) run(cmd string) func() {
	return func() {
		w.sync()
		w.g.Run(cmd)
		w.push()
		w.g.Refresh()
	}
}

// edChanges 是跟 HEAD 比改了的行（hs 是 app.EdMod.DocHunks），给 ged 画行号右边的竖条。
func edChanges(hs []text.DiffHunk) []ged.Change {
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

// edFound 是搜索结果在这个文件里的几处。
func edFound(fs []app.FoundRange) []ged.Range {
	out := make([]ged.Range, len(fs))
	for i, f := range fs {
		out[i] = ged.Range{AL: f.A.Line, AO: f.A.Col, BL: f.B.Line, BO: f.B.Col}
	}
	return out
}

// edSquiggles 是诊断的波浪线，颜色按严重程度。
func edSquiggles(d *docs.Doc, ct *ged.Theme) []ged.Squiggle {
	n, ds := d.Buf.Len(), slices.Clone(d.Diagnostics())
	slices.SortStableFunc(ds, func(x, y text.Diagnostic) int { return cmp.Compare(y.Severity, x.Severity) }) // 轻的先画
	out := make([]ged.Squiggle, 0, len(ds))
	for _, g := range ds {
		a, b := d.Buf.Pos(min(max(g.Start, 0), n)), d.Buf.Pos(min(max(g.End, g.Start, 0), n))
		out = append(out, ged.Squiggle{Range: ged.Range{AL: a.Line, AO: a.Col, BL: b.Line, BO: b.Col}, Color: severityColor(ct, g.Severity)})
	}
	return out
}

// problemNotes 是写在行尾的问题，按行排：一行一条，挑最重的；只有错误和警告。
func problemNotes(d *docs.Doc, ct *ged.Theme) (out []ged.Note) {
	sev := text.SeverityHint
	for _, g := range d.Diagnostics() { // 按位置排好的
		line := d.Buf.Pos(min(max(g.Start, 0), d.Buf.Len())).Line
		n := len(out)
		switch again := n > 0 && out[n-1].Line == line; {
		case g.Severity > text.SeverityWarning || again && g.Severity >= sev:
			continue
		case again:
			out = out[:n-1]
		}
		sev = g.Severity
		out = append(out, ged.Note{Line: line, Text: "    " + firstLine(g.Message), Color: severityColor(ct, sev)})
	}
	return out
}

// noteOn 是 notes（按行排的）里第 line 行那条的下标；没有时是该插在哪。
func noteOn(notes []ged.Note, line int) (int, bool) {
	return slices.BinarySearchFunc(notes, line, func(n ged.Note, line int) int { return cmp.Compare(n.Line, line) })
}

// problemsOn 是开头在第 line 行的错误和警告。
func problemsOn(d *docs.Doc, line int) (out []text.Diagnostic) {
	for _, g := range d.Diagnostics() {
		if g.Severity <= text.SeverityWarning && d.Buf.Pos(min(max(g.Start, 0), d.Buf.Len())).Line == line {
			out = append(out, g)
		}
	}
	return out
}

// showsProblem 是第 line 行的行尾要写问题（设置“行尾显示问题”）。
func (w *edWire) showsProblem(line int) bool {
	switch w.win.Settings().ProblemText {
	case "off":
		return false
	case "all":
		return true
	}
	return line == w.d.CaretPos().Line
}

// gedEditorStyle 是文件编辑器的样子：编辑器的颜色和字（不是 Diff 的小半号）。
func gedEditorStyle(font wui.Font, t *wui.Theme) ged.Style {
	return gedStyleBase(t, fullCodeTheme(t), font)
}

// fallback 是 ged 自己不做的命令：跳行开命令面板的 ":"，补全、跳到定义、悬停、软换行、丢弃这一块走 App。
func (w *edWire) fallback(cmd text.Command) bool {
	d := w.d
	w.push() // ged 刚挪过的光标先推给模型：下面问的是模型的光标
	switch cmd {
	case text.GoToLine:
		w.palette.OpenPalette(":")
		return true
	case text.ShowCompletions:
		edComplete(w.lsp.Complete, d, true)
		return true
	case text.GoToDefinition:
		if langclient.CanGoToDefinition(d) {
			w.lsp.GoToDefinition(d, d.Caret())
		}
		return true
	case text.ShowHover:
		if langclient.CanGoToDefinition(d) {
			edViewOf(d).out = false
			edHover(w.win.Settings(), w.lsp, d, d.Caret())
		}
		return true
	case text.ToggleSoftWrap:
		w.md.ToggleWrapOf(d)
		return true
	case text.RevertHunk:
		return w.ed.RevertHunkAt(d, d.CaretPos().Line)
	}
	return false
}

// edHover 给 off 处的名字开悬停提示（没有声明的关掉）。
// 语言服务器开着时先给按名字找的，它的回复到了（还是这个词、内容没变、指针还在编辑器里、提示没被换掉）再原地换成它的。
func edHover(set *workspace.Settings, lsp langclient.Mod, d *docs.Doc, off int) {
	pop := langclient.PopupsOf(d)
	if pop.Tip != nil && pop.Tip.Keyboard {
		return // 签名帮助开着：悬停不换掉它
	}
	var h *langclient.Hover
	if !set.NoHoverDef && langclient.CanGoToDefinition(d) {
		h = lsp.HoverAt(d, off)
		var tip *docs.Tip
		if lh := lsp.LSPHover(d, off, func(lh *langclient.Hover) {
			if !edViewOf(d).out && pop.Tip == tip {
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
func edShowHover(d *docs.Doc, off int, h *langclient.Hover) {
	pop := langclient.PopupsOf(d)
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
	pop.ShowTip(&docs.Tip{Start: start, End: end, Code: code, Body: langclient.HoverTip{Diags: ds, Hover: h}})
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

// diagnosticRows 是悬停提示里诊断的那几行：按严重程度上色的一个点，消息，后面淡字写来源。语言服务器能给代码操作时下面有
// “快速修复…”：问的是这几个诊断都盖住的那一段，光标不用先挪过来。
func diagnosticRows(lsp langclient.Mod, d *docs.Doc, ds []text.Diagnostic) {
	t := theme()
	ct, size := fullCodeTheme(t), style.FontSize(noteFont)
	for _, g := range ds {
		wui.Row().Style(style.Gap(6), style.Align(style.Start)).Children(func() {
			wui.Text("●").Style(style.FontSize(capFont), style.TextColor(severityColor(ct, g.Severity)), style.NoShrink(true), style.Padding(2, 0, 0, 0))
			wui.Text(g.Message).Style(size, style.TextColor(style.Palette.Text), style.Shrink(1))
			if g.Source != "" {
				wui.Text(g.Source).Style(size, style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			}
		})
	}
	if lsp.CodeActionWhy(d) != "" {
		return
	}
	from, to := ds[0].Start, ds[0].End
	for _, g := range ds[1:] {
		from, to = max(from, g.Start), min(to, g.End)
	}
	linkButton(i18n.T("快速修复…"), app.Tip(i18n.T("列出这里的代码操作"), "editor.codeAction")).OnClick(func() {
		langclient.PopupsOf(d).CloseTip()
		lsp.CodeActionAt(d, from, max(from, to))
	})
}

func severityColor(ct *ged.Theme, s text.Severity) style.Color {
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

// menu 是文件编辑器的右键菜单，照 VS Code 编辑器的右键菜单排：跳到定义、查找引用（开着语言服务器时还有重命名符号、
// 代码操作）；更改所有匹配项、
// 格式化文档；剪切、复制、粘贴；命令面板，到这为止。Grove 自己的（拆分、本地历史、Finder、复制路径）和 VS Code 一样在标签的右键菜单里，
// 保存、检查、blame 在菜单栏和命令面板里；撤销、重做、全选 VS Code 的右键菜单里也没有（菜单栏“编辑”里有）。
func (w *edWire) menu(m menu) {
	d, g := w.d, w.g
	if d.Buf == nil {
		return
	}
	cur := w.ed.CurrentDoc() == d
	key := func(it menuItem, id string) menuItem {
		if cur {
			shortcut(it, id)
		}
		return it
	}
	edKey := func(it menuItem, cmd text.Command) menuItem { // 编辑器自己的键（改过的照改后的，不归菜单栏）
		if cur {
			if b, ok := edBindingOf(w.ed.EditorBindings(), cmd); ok {
				it.Shortcut(b.Mods, b.Key)
			}
		}
		return it
	}
	mergeMenu(w.ops, m, d)
	if langclient.CanGoToDefinition(d) {
		edKey(m.Item(i18n.T("跳到定义")), text.GoToDefinition).Do(func() { w.lsp.GoToDefinition(d, d.Caret()) })
		if w.lsp.HasLSP(d) {
			key(whyItem(m, i18n.T("跳到实现"), w.lsp.ImplementationWhy(d)), "editor.implementation").Do(func() { w.lsp.GoToImplementation(d) })
			key(whyItem(m, i18n.T("跳到类型定义"), w.lsp.TypeDefinitionWhy(d)), "editor.typeDefinition").Do(func() { w.lsp.GoToTypeDefinition(d) })
		}
		key(m.Item(i18n.T("查找引用")), "editor.findReferences").Do(func() { w.lsp.FindReferences(d, d.Caret()) })
		lspWriteItems(w.lsp, w.ed, m, d)
		m.Separator()
	}
	write, picked := edWritable(d), g.HasSelection()
	if write {
		all := m.Item(i18n.T("更改所有匹配项")).Disabled(d.Buf.Len() > app.MaxWholeTextBytes)
		edKey(all, text.SelectAllMatches).Do(func() { d.Run(text.SelectAllMatches) })
		formatItem(w.ed.CurrentDoc, w.lsp.Format, m, d)
		m.Separator()
	}
	m.Item(i18n.T("剪切")).Shortcut(wui.Super, wui.KeyX).Disabled(!picked || !write).Do(w.run("cut"))
	m.Item(i18n.T("复制")).Shortcut(wui.Super, wui.KeyC).Disabled(!picked).Do(w.run("copy"))
	m.Item(i18n.T("粘贴")).Shortcut(wui.Super, wui.KeyV).Disabled(!write).Do(w.run("paste"))
	m.Separator()
	key(m.Item(i18n.T("命令面板…")), "palette.commands").Do(func() { w.app.Exec("palette.commands") })
}

// searchLineMarks 是搜索编辑器每一行上搜到的那几处（d.Hits 按行号排，Marks 是缓冲区里的字节位置），给 ged 的 LineMarks：
// 只算画出来的行，切片每次调用复用。
func searchLineMarks(d *docs.Doc, col style.Color) func(line int) []ged.Mark {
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
