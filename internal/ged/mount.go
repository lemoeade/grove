package ged

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 这个文件把 Diff 挂进窗口。mygo 1.0 的视图函数只跑一次，元素留着；所以 View 只在挂上时建一次元素、接好回调，
// 以后 Diff 变了（输入、定时器、外面改了它）都走 Refresh：重新要一份 Style、走定时的东西、重摆、重画。
//
// 一次刷新的顺序：Refresh 记一笔（dirty）→ 这一批改动完了 mygo 跑 refresh（同一个回调里叫几次只跑一次）→
// 布局时 Place 夹滚动位置、摆查找条和改动上那排按钮 → Draw 画。

// mount 是挂在窗口里的一个 Diff：它的元素、信号和定时器。
type mount struct {
	d     *Diff
	c     *wui.Context
	root  wui.Element
	style func() Style // 外面给的：现在的样子
	next  Style        // 刚要来的那一份（refresh 用掉）

	dirty *wui.Signal[int]         // Refresh 加一
	bg    *wui.Signal[style.Color] // 底色
	find  *wui.Signal[bool]        // 查找条开着
	hunk  *wui.Signal[hunkKey]     // 改动上那排按钮对着哪处

	findBar, hunkBar wui.Element // 正挂着的两条（hasFind / hasHunk 时）
	hasFind, hasHunk bool
	hovered          bool                           // 指针在视图（连同上面两条）上
	dropText         bool                           // 刚接了一个会打出字的键：跟着来的字不要
	stopWake         func()                         // 取消排着的那次唤醒
	shape            *wui.Signal[style.CursorShape] // 拖着选中的字时指针的形状，平常是 0
	moving           *wui.FrameLoop                 // 滚轮滑着、拖选按在外面时每帧刷新
}

// hunkKey 是改动上那排按钮对着第几处、什么样的改动：变了才重建那排按钮。i 为 -1 时没有。
type hunkKey struct {
	i int
	h Hunk
}

// View 建 d 的视图（并排，或 SetUnified 后统一的一栏；NewEditor 的是单栏编辑器）：自己管滚动（竖着、横着都是两边一起走），
// 只排、只画看得见的行。挂上时调一次；style 在挂上时、它读的信号变了时、Refresh 时都会再调，每次给出现在的样子。
// 改了 d（不是经视图的输入改的）以后要调 d.Refresh，不然不重画。一个 Diff 同时只能挂在一处，后挂的算数。
func View(d *Diff, style func() Style) wui.Element {
	m := &mount{d: d, c: wui.Current(), style: style,
		dirty: wui.NewSignal(0), bg: newColor(), find: wui.NewSignal(false), hunk: wui.NewSignal(hunkKey{i: -1}), shape: newShape()}
	m.root = wui.Box().Style(rootStyle(m.bg), shapeStyle(m.shape)).Label(wui.Untrack(style).Label).
		Focusable().FocusRing(false).TextClient(m).Placer(m).Draw(m.draw).
		OnKey(m.onKey).OnKeyUp(m.onKeyUp).OnPointer(m.onPointer).OnScroll(m.onScroll).OnHover(m.onHover).ObserveInput(m.observe).
		OnFocus(func(bool) {
			m.dropText = false // 松开的那下给了别处
			d.Refresh()
		})
	d.unhook() // 不放在 gone 里：原地重建时新的先建、旧的后收，那时 d.m 已经不是旧的了
	d.m = m
	wui.OnCleanup(m.gone)
	m.moving = wui.OnFrame(func(f wui.Frame) bool {
		if d.m != m {
			return false
		}
		pulled := d.pullOn(f.Delta)
		if pulled {
			m.changed()
		}
		if !pulled && !d.vp.glide.on {
			return false
		}
		d.Refresh()
		return true
	})
	m.root.Children(m.bars)
	n := 0
	wui.Watch(func() int { // Style 比不了（里面有函数），每次都当变了
		m.dirty.Get()
		m.next = style()
		n++
		return n
	}, func(int, int) { m.refresh() })
	return m.root
}

func newColor() *wui.Signal[style.Color] { return wui.NewSignal(style.Color{}) }

func newShape() *wui.Signal[style.CursorShape] { return wui.NewSignal(style.CursorShape(0)) }

func shapeStyle(c *wui.Signal[style.CursorShape]) style.Attr { return style.Cursor(c) }

func rootStyle(bg *wui.Signal[style.Color]) style.Attr {
	return style.Of(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip), style.Background(bg))
}

// Refresh 让视图按 d 现在的样子重来一遍（主线程上叫）：改了 d、Style 里不是信号的东西变了以后叫它。没挂着时什么都不做。
func (d *Diff) Refresh() {
	if d.m != nil {
		d.m.dirty.Update(func(n int) int { return n + 1 })
	}
}

func (m *mount) gone() {
	if m.stopWake != nil {
		m.stopWake()
		m.stopWake = nil
	}
	if m.d.m == m {
		m.d.m = nil
	}
}

// unhook 收掉跟着上一个元素走的东西，View 换一个元素挂上时叫（Diff 留着，卸下再挂上、原地重建都接着用）。
// 正按着的那一下（拖着选字、选行，拖着滚动条、小地图、中间那道线）：按着的元素没了，mygo 不再给它松开，也不给取消；
// 留着的话再挂上以后没按着键，指针一动选择、滚到哪、两边的宽度还跟着走。
// 输入法正拼着的字：有焦点的元素没了，mygo 不叫它的 EndComposition（系统那边已经把拼着的字丢了）；
// 留着的话它还画在光标那里，不带修饰键的键都当成输入法的（见 onKey），→ 不动、⌫ 不删。
func (d *Diff) unhook() {
	d.drop()
	d.putDown()
	d.vp.drag, d.vp.hdrag, d.split.drag, d.mm.drag = false, 0, false, false
	d.compose = ""
}

// bars 是压在视图上面的两条：查找条、改动上那排按钮。开关、换一处由信号定，位置由 Place 摆。
func (m *mount) bars() {
	d := m.d
	wui.Show(m.find, func() {
		m.findBar, m.hasFind = wui.Row().Style(style.Cursor(style.CursorDefault)), true
		wui.OnCleanup(func() { m.hasFind = false })
		d.style.FindBar(m.findBar)
	})
	wui.DynamicOn(m.hunk.Get, func(k hunkKey) {
		if k.i < 0 || d.style.HunkBar == nil {
			return
		}
		bar := wui.Row().Style(style.Justify(style.Center), style.Cursor(style.CursorDefault)).KeepFocus()
		m.hunkBar, m.hasHunk = bar, true
		wui.OnCleanup(func() { // 换一处时先建新的再收旧的：别把新的那排也算没了
			if m.hunkBar == bar {
				m.hasHunk = false
			}
		})
		d.style.HunkBar(m.hunkBar, k.i, k.h)
	})
}

// refresh 把 d 调到 m.next 那个样子：夹住越界的下标、滚动、焦点、停稳的计时，再让元素重摆、重画。
func (m *mount) refresh() {
	d := m.d
	if d.m != m {
		return
	}
	if d.hover >= d.nrows() {
		d.hover = -1
	}
	if d.nav.cur >= len(d.nav.list) {
		d.nav.cur = -1
	}
	d.style = m.next
	st := &d.style
	d.fitLayout()
	d.wrap.set(st.Wrap)
	d.editable, d.buf = st.Buf != nil && !st.ReadOnly, st.Buf
	if d.bare = d.plain && st.NoGutter; d.bare {
		d.fold.unfoldAll()
	}
	if !d.editable {
		d.compose = ""
	}
	d.vp.still = m.c.Preferences().ReduceMotion
	d.vp.step(m.c.Now())
	if d.vp.glide.on || d.out {
		m.moving.Start()
	}
	if d.w > 0 && d.lh > 0 { // 跳到哪处这里就滚过去：改动上那排按钮按滚好的位置定（还没画过的等画的时候）
		d.settle(d.geomNow(st), st)
	}
	if d.focus {
		d.focus = false
		m.root.Focus(wui.FocusOptions{PreventScroll: true})
	}
	if d.focused = m.root.Focused(); !d.focused {
		d.keys.Cancel() // 按了和弦的第一个键以后焦点走了：回来时不再等第二个键
	}
	if !m.hovered && !d.vp.drag && d.vp.hdrag == 0 && !d.split.drag && !d.mm.drag { // 指针走了
		d.hover, d.onBar, d.vp.hover, d.split.hover, d.mm.on = -1, false, 0, false, false
		d.sticky.hover, d.fold.hover = stickyHit{}, false
	}
	m.ticks()
	if st.Code != nil {
		m.bg.Set(st.Code.Background)
	}
	m.find.Set(d.Find.Open && st.FindBar != nil)
	m.hunk.Set(m.wantHunk())
	m.root.Relayout()
	m.root.Repaint()
	m.placed()
}

// placed 告诉外面视图摆好了（Style.Placed）。
func (m *mount) placed() {
	if d := m.d; d.m == m && d.style.Placed != nil {
		d.style.Placed()
	}
}

// changed 告诉外面视图变了（Style.Changed）。
func (m *mount) changed() {
	if d := m.d; d.m == m && d.style.Changed != nil {
		d.style.Changed()
	}
}

// wantHunk 是改动上那排按钮现在该对着哪处。
func (m *mount) wantHunk() hunkKey {
	if i := m.d.nav.bar(); i >= 0 && m.d.style.HunkBar != nil {
		return hunkKey{i: i, h: m.d.nav.list[i]}
	}
	return hunkKey{i: -1}
}

// settle 把要滚到的地方（跳到哪处、光标、找到的字）按 g 算成 ScrollY，再夹住。
func (d *Diff) settle(g geom, s *Style) {
	d.vp.apply(g)
	d.revealCaret(g, s)
	d.nav.scroll(g, s)
	d.search.scroll(g, s)
	d.vp.showPeek(g, s)
	d.vp.clamp(g)
}

// ticks 走停稳的计时（悬停、光标下的词），还没到点的排一次唤醒。
func (m *mount) ticks() {
	d, st, now := m.d, &m.d.style, m.c.Now()
	wait := d.dwell.tick(now, m.hovered, st)
	cur := ""
	if d.plain && d.sel.b.line < len(d.lines[1]) {
		cur = clean(d.lines[1][d.sel.b.line])
	}
	chord := d.keys.On
	for _, w := range []time.Duration{d.occ.tick(now, st, cur), d.keys.Tick(now)} {
		if w > 0 && (wait == 0 || w < wait) {
			wait = w
		}
	}
	if chord && !d.keys.On { // 等第二个键等过了头：没有输入，外面写着"等第二个键"的不知道
		m.c.Post(m.changed)
	}
	if m.stopWake != nil {
		m.stopWake()
		m.stopWake = nil
	}
	if wait > 0 {
		m.stopWake = m.c.After(wait, func() {
			m.stopWake = nil
			d.Refresh()
		})
	}
}

// ContentSize 见 wui.Placer：视图的大小由外面定，自己没有想要的大小。
func (m *mount) ContentSize() (w, h float32) { return 0, 0 }

// Place 见 wui.Placer：记下大小、夹住滚动，摆查找条（右上角）和改动上那排按钮（专门让出来的那一条里）。
func (m *mount) Place(w, h float32) {
	d := m.d
	st := &d.style
	if d.w != w || d.h != h {
		d.w, d.h = w, h
		d.fitLayout()
		m.c.Post(m.placed) // 正在布局，这里不能改别的东西
	}
	g := d.geomNow(st)
	if d.lh > 0 {
		d.settle(g, st)
	}
	had := d.search.box.W > 0
	d.barBox, d.search.box = wui.Rect{}, wui.Rect{}
	if m.hasFind {
		bw, bh := m.findBar.MeasureWithin(max(0, w-rulerW-2*findSide), h)
		x := w - rulerW - findSide - bw
		d.search.box = wui.Rect{X: x, Y: d.search.barY(x, bh, g, st), W: bw, H: bh}
		place(m.findBar, d.search.box)
		if !had && d.search.cur >= 0 { // 刚开：滚到当前那处时还不知道查找条盖着哪
			d.search.want = true
			m.c.Post(d.Refresh)
		}
	}
	if k := m.hunk.Peek(); m.hasHunk && k.i < len(d.nav.list) {
		_, bh := m.hunkBar.MeasureWithin(g.act, h)
		d.barBox = wui.Rect{X: g.paneX[1] - g.act, Y: m.hunkBarY(k.i, g, bh), W: g.act, H: bh}
		place(m.hunkBar, d.barBox)
	}
}

// hunkBarY 是第 i 处改动的按钮（高 bh）放在多高；窄得查找条盖过来了就放到它下面。
func (m *mount) hunkBarY(i int, g geom, bh float32) float32 {
	d := m.d
	y := d.nav.top(i) + (g.lh-bh)/2
	if m.hasFind && g.paneX[1] > d.search.box.X {
		y = max(y, d.search.box.Y+d.search.box.H+barGap)
	}
	return y
}

func place(el wui.Element, r wui.Rect) { el.Place(r.X, r.Y, r.W, r.H) }

// draw 画一帧。行高要按屏幕的倍数取整，只有画的时候知道倍数：和摆的时候按的不一样、或者这一帧排出来的行
// 让按钮该换地方时，再来一次。
func (m *mount) draw(p *wui.Painter, r wui.Rect) {
	d := m.d
	st := &d.style
	g := d.geom(st, r.W, r.H, p.Scale())
	again := d.lh != g.lh
	if again && d.lh > 0 { // 字号、行高换了：顶上那行还在顶上
		d.ScrollY *= g.lh / d.lh
	}
	d.w, d.h, d.lh, d.box = r.W, r.H, g.lh, r
	d.textLeft = [2]float32{r.X + g.paneX[0] + g.textX, r.X + g.paneX[1] + g.textX}
	d.settle(g, st)
	p.Clip(r, 0, func() { d.paint(p, r, g, st) }) // 最后一行露一半时别画到下面那栏上
	if !d.behind && d.cache.narrow() {
		again = true
	}
	k := m.hunk.Peek()
	if !again && k != m.wantHunk() {
		again = true
	}
	if !again && m.hasHunk && k.i >= 0 && m.hunkBarY(k.i, d.geomNow(st), d.barBox.H) != d.barBox.Y {
		again = true
	}
	if again {
		m.c.Post(d.Refresh)
	}
}

// send 把一个输入交给外面（Intercept）和视图自己，接了返回 true。
func (m *mount) send(ev InputEvent) bool {
	d := m.d
	st := &d.style
	if d.m != m {
		return false
	}
	took := st.Intercept != nil && st.Intercept(ev)
	if !took {
		if took = d.input(ev, st); took && st.Changed != nil {
			st.Changed()
		}
	}
	if took || ev.Kind != InputPointerMove {
		d.Refresh()
	} else {
		m.ticks() // 指针挪了但没什么要重画的：停稳的计时照走
	}
	return took
}

func (m *mount) onKey(k wui.KeyEvent) bool {
	if m.d.compose != "" && k.Mods&^wui.Shift == 0 {
		return false // 正拼着字：键是输入法的（↩ 选候选）
	}
	took := m.send(InputEvent{Kind: InputKeyDown, Key: k.Key, Physical: k.Physical, Code: k.Code, Mods: k.Mods, Repeat: k.Repeat})
	// 接了的键 mygo 照样交给输入法，它打出来的字还会来（InsertText）：丢掉那一次。字总在松开以前来，松开就不算了。
	m.dropText = took && k.Mods&(wui.Super|wui.Ctrl) == 0
	return took
}

func (m *mount) onKeyUp(wui.KeyEvent) bool {
	m.dropText = false
	return false
}

// secondary 是右键，或 ⌃点（macOS 上就是右键）。
func secondary(button int, mods wui.Modifiers) bool {
	return button == 1 || button == 0 && mods&wui.Ctrl != 0
}

// observe 只为右键：元素上挂着 ContextMenu 时 mygo 直接开菜单，OnPointer 收不到这次按下；
// ObserveInput 在那以前，菜单项对着的位置（ContextMenu.Spot）和挪光标都在这里做。
func (m *mount) observe(ev wui.InputEvent) {
	if ev.Kind == wui.InputPointerDown && secondary(ev.Button, ev.Mods) {
		m.send(InputEvent{Kind: InputPointerDown, X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks, Mods: ev.Mods})
	}
}

func (m *mount) onPointer(pe wui.PointerEvent) {
	ev := InputEvent{X: pe.X, Y: pe.Y, Button: pe.Button, Clicks: pe.Clicks, Mods: pe.Mods}
	switch pe.Kind {
	case wui.PointerPress:
		if secondary(pe.Button, pe.Mods) {
			return // observe 已经接了
		}
		ev.Kind = InputPointerDown
	case wui.PointerMove:
		ev.Kind = InputPointerMove
	case wui.PointerRelease:
		ev.Kind = InputPointerUp
	case wui.PointerCancel:
		ev.Kind, ev.Canceled = InputPointerUp, true
	default:
		return
	}
	m.send(ev)
}

func (m *mount) onScroll(se wui.ScrollEvent) bool {
	return m.send(InputEvent{Kind: InputScroll, X: se.X, Y: se.Y, DX: se.DX, DY: se.DY, Precise: se.Precise, Mods: se.Mods})
}

func (m *mount) onHover(in bool) {
	m.hovered = in
	m.d.Refresh()
}

// PointerCursor 见 wui.Element.TextClient：没按着的指针在视图上挪（OnPointer 只管按着的），返回那里的光标形状。
func (m *mount) PointerCursor(x, y float32) style.CursorShape {
	if m.d.m != m {
		return 0
	}
	m.hovered = true
	m.send(InputEvent{Kind: InputPointerMove, X: x, Y: y, Mods: m.c.Modifiers()})
	at := wui.Point{X: x, Y: y}
	if d := m.d; d.barBox.Contains(at) || d.search.box.Contains(at) {
		return 0 // 在那两条上：照它们自己的
	}
	return m.d.cursor()
}

// cursor 是指针现在该是什么形状。
func (d *Diff) cursor() style.CursorShape {
	switch {
	case d.mm.on || d.mm.drag:
		return style.CursorDefault
	case d.split.hover || d.split.drag:
		return style.CursorResizeEW
	case d.vp.hover > 0 && !d.selecting && !d.picking || d.vp.hdrag > 0:
		return style.CursorDefault
	case d.hover >= 0 && d.hover < d.nrows() && d.row(d.hover).Kind == Fold && !d.onBar:
		return style.CursorPointer
	case d.gutter && !d.selecting || d.picking:
		return style.CursorDefault
	case d.hover >= 0 && !d.onBar || d.selecting:
		return style.CursorText
	}
	return style.CursorDefault
}

// 下面是 wui.TextClient：打字、输入法、编辑菜单。给输入法看的是光标那一行（不含正拼着的字）。

// InsertText 打字；replace 时先选中那一行的第 from 到第 to 个字（长按字母选重音、听写改字）。
func (m *mount) InsertText(s string, replace bool, from, to int) {
	if m.dropText {
		m.dropText = false
		return
	}
	m.replaceRunes(replace, from, to)
	m.send(InputEvent{Kind: InputText, Text: s})
}

// Compose 换正拼着的字，空的是不拼了。
func (m *mount) Compose(s string, caret int, replace bool, from, to int) {
	m.replaceRunes(replace, from, to)
	m.send(InputEvent{Kind: InputCompose, Text: s, Caret: caret})
}

// EndComposition 丢掉正拼着的字（焦点走了）。
func (m *mount) EndComposition() {
	if m.d.compose != "" {
		m.d.compose = ""
		m.d.Refresh()
	}
}

// RefusesComposition 在不能改字时不让输入法拼字。
func (m *mount) RefusesComposition() bool { return !m.canType() }

func (m *mount) canType() bool {
	_, ok := m.d.caret(&m.d.style)
	return ok && m.d.editable
}

// replaceRunes 选中光标那一行的第 from 到第 to 个字，接着打的字换掉它们。
func (m *mount) replaceRunes(replace bool, from, to int) {
	d := m.d
	if !replace || !m.canType() || len(d.extra) > 0 {
		return
	}
	line := d.sel.b.line
	t := clean(d.lines[1][line])
	d.sel = selection{side: 1, a: pos{line, byteOfRune(t, from)}, b: pos{line, byteOfRune(t, to)}}
}

// TextInputState 告诉输入法光标在窗口里的哪、那一行是什么字、选中了哪段。
func (m *mount) TextInputState() wui.TextInputState {
	d := m.d
	b, at := m.root.Bounds(), d.caretBox
	st := wui.TextInputState{Caret: wui.Rect{X: b.X + at.X, Y: b.Y + at.Y, W: at.W, H: at.H}, Multiline: true}
	if !m.canType() || d.sel.b.line >= len(d.lines[1]) {
		return st
	}
	st.Text = clean(d.lines[1][d.sel.b.line])
	from, to := d.sel.span()
	if from.line != to.line {
		from, to = d.sel.b, d.sel.b
	}
	st.Start = utf8.RuneCountInString(st.Text[:min(from.off, len(st.Text))])
	st.End = utf8.RuneCountInString(st.Text[:min(to.off, len(st.Text))])
	return st
}

// Command 接编辑菜单的命令；run 为假时只问现在接不接（菜单项要不要变灰）。
func (m *mount) Command(name string, run bool) bool {
	if run {
		return m.send(InputEvent{Kind: InputCommand, Text: name})
	}
	d := m.d
	s := &d.style
	switch name {
	case "copy":
		return s.Copy != nil && d.CanCopy()
	case "cut":
		return m.canType()
	case "delete":
		return d.picked() && m.canType()
	case "paste", "pasteAndMatchStyle":
		return s.Paste != nil && m.canType()
	case "undo":
		return d.editable && s.Buf.CanUndo()
	case "redo":
		return d.editable && s.Buf.CanRedo()
	case "selectAll":
		return len(d.lines[0])+len(d.lines[1]) > 0
	}
	return false
}

// byteOfRune 是 s 里第 n 个字开头在第几个字节（越界夹到末尾）。
func byteOfRune(s string, n int) int {
	for i := range s {
		if n <= 0 {
			return i
		}
		n--
	}
	return len(s)
}
