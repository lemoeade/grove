package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/text"
)

// 叠在文件编辑器上的几张卡：补全列表、选中那项的文档（lspcompl.go）、悬停提示或签名帮助（lspsig.go）、改动的就地卡
// （peek.go）。它们在一层盖满编辑器的 Placer 里，按 ged.Diff.CharBox 摆：ged 摆好了（Style.Placed）、跳了一下之后重摆。
// 坐标都相对编辑器的左上角；互相躲着，所以按补全列表 → 文档 → 提示的次序放。

// edPopups 是一个编辑器上的这一层。
type edPopups struct {
	w                    *edWire
	layer                wui.Element
	list, doc, tip, peek popup
	overTip              bool // 指针在悬停提示上：留着，好点里面的链接
	had                  bool // 上次跳时编辑器有键盘
}

// popup 是层里的一张卡，on 是开着；off 是开着但没地方放，藏起来（读屏、找字都看不到它）。
type popup struct {
	el  wui.Element
	on  bool
	off *wui.Signal[bool]
}

// show 说这张卡是 el，跟着正在建的这一块一起没（换内容时先建新的再收旧的，别把新的也算没了）。
func (p *popup) show(el wui.Element) {
	p.el, p.on, p.off = el, true, wui.NewSignal(false)
	el.Hidden(p.off)
	wui.OnCleanup(func() {
		if p.el == el {
			p.on = false
		}
	})
}

// put 把卡放到 r；w 或 h 不大于 0 是放不下：这一帧先挪到外面，布局完了再藏。
func (p *popup) put(r wui.Rect) {
	off := r.W <= 0 || r.H <= 0
	if off {
		r = wui.Rect{X: -10000, Y: -10000, W: 1, H: 1}
	}
	p.el.Place(r.X, r.Y, r.W, r.H)
	if s := p.off; off != s.Peek() { // 布局里不能写信号
		wui.Current().Post(func() { s.Set(off) })
	}
}

// edCard 是浮在编辑器上的一张空卡（补全列表、它的文档、提示），内容和边距调用方加。
func edCard() wui.Element {
	return floatLook(wui.Column().Style(s.Overflow(s.Clip)), floatPanel)
}

func (p *edPopups) build() {
	p.layer = observe(wui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Overflow(s.Clip)).PassThrough(true).Placer(p))
	p.layer.Children(func() {
		p.buildPeek()
		p.buildList()
		remake(p.docInfo, p.buildDoc)
		remake(p.tipKey, p.buildTip)
	})
}

// open 是有没有哪张卡开着。
func (p *edPopups) open() bool { return p.list.on || p.doc.on || p.tip.on || p.peek.on }

func (p *edPopups) relayout() {
	if p.open() {
		p.layer.Relayout()
	}
}

// beat 在每次跳之后：键盘走了收掉补全列表，选中的补全项去要文档，该收的提示收掉，卡重摆。
func (p *edPopups) beat() {
	d, pop := p.w.d, langclient.PopupsOf(p.w.d)
	switch on := p.w.g.Focused(); {
	case on:
		p.had = true
	case p.had && (p.w.h.c.Root().FocusWithin() || p.w.h.c.FocusInOverlay()): // 键盘哪也不在时不算走了：换主题重建界面，它空一下就回来
		p.had = false
		if pop.Compl != nil { // 去打查找框、终端了：上下键、回车已经不归它，别还挡着字
			pop.CloseCompl()
			p.w.lsp.CancelCompletion(d)
			p.w.h.changed()
		}
	}
	if l := edCompletions(d); len(l) > 0 && pop.Compl.Sel >= 0 {
		p.w.lsp.ResolveCompletion(d, l[pop.Compl.Sel]) // 语言服务器给的、还没文档的问它要（不支持 resolve 的什么都不做）
	}
	if t := pop.Tip; t != nil && p.w.v.out && !p.overTip && !t.Keyboard { // 签名帮助跟着光标，不跟着指针
		pop.CloseTip()
		p.w.h.changed()
	}
	p.relayout()
}

// ContentSize 见 wui.Placer：这一层盖满编辑器，自己没有大小。
func (p *edPopups) ContentSize() (w, h float32) { return 0, 0 }

// Place 见 wui.Placer。
func (p *edPopups) Place(w, h float32) {
	area := wui.Rect{W: w, H: h}
	var avoid wui.Rect // 补全列表和它的文档盖住的，签名帮助躲开它
	box, ok := p.complBox(area)
	if p.list.on {
		p.list.put(box.Rect)
		if ok {
			avoid = box.Rect
		}
	}
	if p.doc.on {
		r := wui.Rect{}
		if ok {
			r = complDocRect(p.doc.el, box, area)
		}
		p.doc.put(r)
		if r.W > 0 {
			avoid = unionRect(avoid, r)
		}
	}
	if p.tip.on {
		p.tip.put(p.tipRect(area, avoid))
	}
	if p.peek.on {
		p.peek.put(p.peekRect(area))
	}
}

// unionRect 是盖住 x、y 两块的最小的那块。
func unionRect(x, y wui.Rect) wui.Rect {
	l, t := min(x.X, y.X), min(x.Y, y.Y)
	r, b := max(x.X+x.W, y.X+y.W), max(x.Y+x.H, y.Y+y.H)
	return wui.Rect{X: l, Y: t, W: r - l, H: b - t}
}

// charBox 是缓冲区第 off 个字节那个字的框；那一行折着、还没画过时 ok 是 false。
func (p *edPopups) charBox(off int) (wui.Rect, bool) {
	b := p.w.d.Buf
	if b == nil || off < 0 || off > b.Len() {
		return wui.Rect{}, false
	}
	at := b.Pos(off)
	return p.w.g.CharBox(at.Line, at.Col)
}

// area 是编辑器现在多大。
func (p *edPopups) area() wui.Rect {
	b := p.w.g.Bounds()
	return wui.Rect{W: b.W, H: b.H}
}

// edCompletionRows 是补全列表最多露几行（多的跟着选中的那项滚）。
const edCompletionRows = 10

// complBox 是补全列表摆在哪：rows 是露几行，above 是在光标那行上面。
type complBox struct {
	wui.Rect
	rowH  float32
	rows  int
	above bool
}

// complBox 算补全列表的位置：贴在正在打的词下面，底下放不下放上面。
func (p *edPopups) complBox(area wui.Rect) (complBox, bool) {
	list, cl := edCompletions(p.w.d), langclient.PopupsOf(p.w.d).Compl
	if len(list) == 0 {
		return complBox{}, false
	}
	at, ok := p.charBox(cl.Start)
	if !ok {
		return complBox{}, false
	}
	b := complBox{rowH: at.H + 2, rows: min(len(list), edCompletionRows)}
	height := func() float32 { return float32(b.rows)*b.rowH + 2*popPad }
	below := area.H - (at.Y + at.H)
	if area.H > 0 && height() > below {
		if b.above = at.Y > height() || at.Y > below; height() >= max(at.Y, below) { // 上下都放不下：放空多的那边，少画几行
			b.rows = max(1, min(b.rows, int((max(at.Y, below)-2*popPad)/b.rowH)))
		}
	}
	b.H, b.W, b.X, b.Y = height(), edComplW, max(0, at.X-8), at.Y+at.H
	if b.above {
		b.Y = at.Y - b.H
	}
	if area.W > 0 { // 窄的时候往左挪，再窄变窄，不压出编辑器
		b.W = min(b.W, area.W)
		b.X = max(0, min(b.X, area.W-b.W))
	}
	return b, true
}

// complRow 是补全列表里露着的一行：i 是第几项，rowH 是行高；rich 是露着的里有语言服务器给的项，srv 是这一项就是，info 是它的说明。
type complRow struct {
	i             int
	label, detail string
	typed         string // 光标前已经打的，名字里对得上的字加粗
	kind          text.CompletionKind
	rich, srv     bool
	info          langclient.CompletionInfo
	rowH          float32
}

// name 是名字，打了的字加粗。
func (r complRow) name() wui.Element { return hitText(r.label, complHits(r.label, r.typed), 0) }

// complRows 是现在露着的几行：选中的那项总在里面。
func (p *edPopups) complRows() []complRow {
	d := p.w.d
	box, ok := p.complBox(p.area())
	if !ok {
		return nil
	}
	list, sel := edCompletions(d), langclient.PopupsOf(d).Compl.Sel
	first := min(max(0, sel-box.rows+1), len(list)-box.rows)
	typed := edTyped(d)
	rows, rich := make([]complRow, box.rows), false
	for k := range rows {
		it := list[first+k]
		in, srv := p.w.lsp.CompletionInfo(d, it)
		rows[k] = complRow{i: first + k, label: it.Label, detail: it.Detail, typed: typed, kind: it.Kind, srv: srv, info: in.Row(), rowH: box.rowH}
		rich = rich || srv
	}
	for k := range rows {
		rows[k].rich = rich
	}
	return rows
}

// buildList 画补全列表：选中的那行垫列表选中的灰，点一项接它。有语言服务器给的项时每项带种类记号、detail 靠右（lspcompl.go）。
func (p *edPopups) buildList() {
	w := p.w
	rows := readList(p.complRows)
	wui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		t := theme()
		card := edCard().Style(s.Padding(popPad)).KeepFocus() // 按在上面键盘不走：走了列表就收了，那一下点不着
		p.list.show(card)
		card.Children(func() {
			wui.For(rows, func(r complRow) int { return r.i }, func(r complRow) {
				row := wui.Row().Label(r.label).Style(s.Height(r.rowH), s.NoShrink(true), s.Padding(0, 6), s.Gap(8), s.Align(s.Center), s.Radius(ctlRadius), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(gray(t, grayHover))),
					look(func() s.Attr {
						if cl := langclient.PopupsOf(w.d).Compl; cl != nil && cl.Sel == r.i {
							on := s.Background(rowFills(t).selected)
							return s.Of(on, s.Hover(on))
						}
						return s.Of()
					}))
				row.Children(func() { complRowView(w.md.EditorFont(), r) })
				row.OnClick(func() {
					if l := edCompletions(w.d); r.i < len(l) {
						w.accept(l[r.i])
					}
					w.g.Focus()
					w.g.Refresh()
				})
			})
		})
	})
}

// complRowView 是补全列表一行里的字。
func complRowView(font wui.Font, r complRow) {
	if r.rich {
		edComplRichRow(font, r)
		return
	}
	wui.Text(completionMark(r.kind)).Style(s.Font(font.Family), s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(16), s.NoShrink(true))
	r.name().Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.Text), s.NoShrink(true))
	wui.Text(r.detail).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), oneLine(), s.Grow(1))
}

// docInfo 是选中的那项的说明（语言服务器给的才有）。
func (p *edPopups) docInfo() langclient.CompletionInfo {
	d := p.w.d
	list := edCompletions(d)
	if len(list) == 0 {
		return langclient.CompletionInfo{}
	}
	in, _ := p.w.lsp.CompletionInfo(d, list[max(0, langclient.PopupsOf(d).Compl.Sel)])
	return in.Card()
}

// tipKey 是提示那张卡画什么：签名帮助时 sig 是它的内容。
type tipKey struct {
	tip    *docs.Tip
	signed bool
	sig    langclient.SignatureInfo
}

func (p *edPopups) tipKey() tipKey {
	d, pop := p.w.d, langclient.PopupsOf(p.w.d)
	if pop.Tip == nil {
		return tipKey{}
	}
	if _, ok := p.charBox(pop.Tip.Start); !ok { // 那一行删了、折起来了
		pop.CloseTip()
		return tipKey{}
	}
	k := tipKey{tip: pop.Tip}
	if pop.Tip.Keyboard {
		k.sig, k.signed = p.w.lsp.SignatureInfo(d)
	}
	return k
}

// buildTip 画悬停提示：等宽字的声明，下面是诊断、注释和位置，或者行内 blame 的那次提交。
func (p *edPopups) buildTip(k tipKey) {
	p.overTip = false
	if k.tip == nil {
		return
	}
	w, font := p.w, p.w.md.EditorFont()
	card := edCard().Style(s.Padding(6, 8), s.Gap(4))
	p.tip.show(card)
	if k.signed {
		edSigCard(card, font, k.sig)
		return
	}
	card.OnHover(act1(func(in bool) { p.overTip = in }))
	card.Children(func() {
		if k.tip.Code != "" {
			wui.Text(k.tip.Code).Style(s.Font(font.Family), s.FontSize(font.Size), s.TextColor(s.Palette.Text), s.Shrink(1))
		}
		if cm, ok := k.tip.Body.(*git.BlameCommit); ok {
			card.Style(commitTipPad())
			blameCard(w.hist, w.ed, w.d, cm)
			return
		}
		tipBody(w.lsp, w.d, k.tip.Body)
	})
}

// tipRect 是提示放在哪：贴在那个名字上面，上面放不下放下面。签名帮助按 sigRect。
func (p *edPopups) tipRect(area, avoid wui.Rect) wui.Rect {
	d, tip := p.w.d, langclient.PopupsOf(p.w.d).Tip
	if tip == nil {
		return wui.Rect{}
	}
	at, ok := p.charBox(tip.Start)
	if !ok {
		return wui.Rect{}
	}
	if tip.Keyboard {
		if _, ok := p.w.lsp.SignatureInfo(d); ok {
			line, ok := p.charBox(d.Caret())
			if !ok {
				line = at
			}
			return sigRect(p.tip.el, at, line, area, avoid)
		}
	}
	maxW := max(120, min(520, area.W-16))
	w, h := p.tip.el.MeasureWithin(maxW, unbounded)
	r := wui.Rect{X: min(max(0, at.X-8), max(0, area.W-maxW-8)), Y: at.Y + at.H + 2, W: w, H: h}
	if at.Y > area.H/3 {
		r.Y = min(at.Y-2, area.H) - h
	}
	return r
}

// unbounded 是给 MeasureWithin 的“不限”。
const unbounded = 1e30
