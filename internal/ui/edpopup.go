package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uikit"
)

// 叠在文件编辑器上的几张卡：补全列表、选中那项的文档（lspcompl.go）、悬停提示或签名帮助（lspsig.go）、改动的就地卡
// （peek.go）。它们在一层盖满编辑器的 Placer 里，按 ged.Diff.CharBox 摆：ged 摆好了（Style.Placed）、跳了一下之后重摆。
// 坐标都相对编辑器的左上角；互相躲着，所以按补全列表 → 文档 → 提示的次序放。

// edPopups 是一个编辑器上的这一层。
type edPopups struct {
	w                    *edWire
	layer                wui.Element
	list, doc, tip, peek popup
	box                  popup               // 光标旁边的改名框、代码操作的菜单（edbox.go）
	asked                *langclient.EditBox // 上次跳时光标旁边开着的那一样
	overTip              bool                // 指针在悬停提示上：留着，好点里面的链接
	had                  bool                // 上次跳时编辑器有键盘
	docH                 float32             // 补全的说明卡刚才多高
	docWaits             bool                // 说明还在问：卡至少还是那么高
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
		remake(p.complCard, p.buildDoc)
		remake(p.tipKey, p.buildTip)
		p.boxFocus()
		remake(p.boxKey, p.buildBox)
	})
}

// open 是有没有哪张卡开着。
func (p *edPopups) open() bool { return p.list.on || p.doc.on || p.tip.on || p.peek.on || p.box.on }

func (p *edPopups) relayout() {
	if p.open() {
		p.layer.Relayout()
	}
}

// beat 在每次跳之后：键盘走了收掉补全列表，选中的补全项去要文档，该收的提示收掉，卡重摆。
func (p *edPopups) beat() {
	d, pop := p.w.d, langclient.PopupsOf(p.w.d)
	if b := p.w.lsp.EditBoxOf(d); b != p.asked {
		if p.asked = b; b != nil && b.Rename == nil && !p.w.g.Focused() { // 点悬停卡上的“快速修复…”来的：键盘在那个按钮上，先还给编辑器
			p.w.g.Focus()
			p.had = false // 下一跳才到
		}
	}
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
		if b := p.w.lsp.EditBoxOf(d); b != nil && b.Rename == nil { // 改名框有自己的键盘，见 renameBox
			p.w.lsp.CloseEditBox()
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
			least := float32(0)
			if p.docWaits {
				least = p.docH
			}
			r = complDocRect(p.doc.el, box, area, least)
			p.docH = r.H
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
	if p.box.on {
		p.box.put(p.boxRect(area))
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

// edCompletionRows 是补全列表最多露几行（多的滚着看）。
const edCompletionRows = 10

// complEdge 是补全列表那张卡上下一共比行多出来的：边距，和两道 1 pt 的边。
const complEdge = 2*popPad + 2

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
	height := func() float32 { return float32(b.rows)*b.rowH + complEdge }
	below := area.H - (at.Y + at.H)
	if area.H > 0 && height() > below {
		if b.above = at.Y > height() || at.Y > below; height() >= max(at.Y, below) { // 上下都放不下：放空多的那边，少画几行
			b.rows = max(1, min(b.rows, int((max(at.Y, below)-complEdge)/b.rowH)))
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

// complRow 是补全列表里的一行：i 是筛过的第几项，typed 是光标前已经打的，名字里对得上的字加粗。
type complRow struct {
	i     int
	it    text.Completion
	typed string
}

// complPart 是一行里语言服务器说的：srv 是这一项是它给的，rich 是列表里有它给的项。
type complPart struct {
	info      langclient.CompletionInfo
	srv, rich bool
}

// complRows 是补全列表的每一行，没开是 nil。候选、打的字没变就还是那一片。
func (p *edPopups) complRows() []complRow {
	if len(edCompletions(p.w.d)) == 0 {
		return nil
	}
	return p.w.v.compl.rows
}

// complRowH 是补全列表的行高；没开、没地方放是 0。
func (p *edPopups) complRowH() float32 {
	box, ok := p.complBox(p.area())
	if !ok {
		return 0
	}
	return box.rowH
}

// complPage 是 PageUp / PageDown 走几项：露着几行就几项。
func (p *edPopups) complPage() int {
	if box, ok := p.complBox(p.area()); ok {
		return box.rows
	}
	return edCompletionRows
}

// buildList 画补全列表：选中的那行垫列表选中的灰，点一项接它。↑ ↓ 先在露着的里面走，到头了列表才滚；滚轮只滚列表，选中不动。
// 有语言服务器给的项时每项带种类记号、detail 靠右（lspcompl.go）。
func (p *edPopups) buildList() {
	w := p.w
	remake(p.complRowH, func(rowH float32) {
		if rowH == 0 {
			return
		}
		rows := readSame(p.complRows)
		rich := read(func() bool { return p.richList() })
		card := edCard().Label(i18n.T("补全列表")).Style(s.Padding(popPad)).KeepFocus() // 按在上面键盘不走：走了列表就收了，那一下点不着
		p.list.show(card)
		lk, scroll := &listLook{inset: true}, wui.NewScrollState()
		lk.scrolls(scroll)
		var list *wui.ListElement[complRow, int]
		sel := boundTo(func() int {
			if cl := langclient.PopupsOf(w.d).Compl; cl != nil {
				return cl.Sel
			}
			return -1
		}, func(i int) {
			if cl := langclient.PopupsOf(w.d).Compl; cl != nil {
				cl.Pick(i)
			}
		})
		card.Children(func() {
			list = wui.List(rows, func(r complRow) int { return r.i }, func(r complRow, row wui.ListRow) {
				row.Element().Style(s.Cursor(s.CursorPointer)).OnClick(func() {
					if l := edCompletions(w.d); r.i < len(l) {
						w.accept(l[r.i])
					}
					w.g.Focus()
					w.g.Refresh()
				})
				lk.row(row, func() {
					remake(func() complPart {
						in, srv := w.lsp.CompletionInfo(w.d, r.it)
						return complPart{in.Row(), srv, rich.Get()}
					}, func(in complPart) {
						right := func() float32 { return max(complPadX, lk.room()) } // 有滚动条时字让开它
						wui.Row().Style(s.Height(rowH), s.PaddingLeft(complPadX), s.PaddingRight(right), s.Gap(8), s.Align(s.Center)).
							Children(func() { complRowView(w.md.EditorFont(), r, in) })
					})
				})
			}).Select(sel).KeepFocus().RowHeight(rowH).RowLabel(func(r complRow) string { return r.it.Label })
			lookList(lk, list, true).Style(s.Grow(1), s.MinHeight(0))
		})
		wheel := &uikit.SideScroll{S: scroll}
		wheel.Attach(card, list.Element, func() float32 { return rowH })
		show := func() { list.ScrollTo(sel.Peek(), 0) }
		wui.Watch(sel.Get, func(_, _ int) { show() })
		wui.Watch(func() listID { return idOf(rows.Get()) }, func(_, _ listID) { show() })
	})
}

// complPadX 是补全列表一行两头的空白。
const complPadX = 6

// richList 是列表里有没有语言服务器给的项（按没筛过的算：打着字样子不来回变）。
func (p *edPopups) richList() bool {
	cl := langclient.PopupsOf(p.w.d).Compl
	return cl != nil && len(cl.Items) > 0 && p.w.lsp.CompletionServed(p.w.d, cl.Items)
}

// complRowView 是补全列表一行里的字：放不下时先截类型，再截名字。
func complRowView(font wui.Font, r complRow, in complPart) {
	if in.rich {
		edComplRichRow(font, r, in)
		return
	}
	wui.Text(completionMark(r.it.Kind)).Style(s.Font(font.Family), s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(16), s.NoShrink(true))
	complName(font, r).Style(s.TextColor(s.Palette.Text))
	wui.Text(r.it.Detail).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), oneLine(), s.Grow(1), s.Shrink(complGives))
}

// complName 是一项的名字，打了的字加粗。
func complName(font wui.Font, r complRow) wui.Element {
	return hitText(r.it.Label, complHits(r.it.Label, r.typed), 0).Style(s.Font(font.Family), s.FontSize(font.Size), s.MinWidth(0), s.Shrink(1))
}

// complGives 是类型让地方的份量：名字的份量是 1，类型让光了才轮到名字。
const complGives = 1000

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
	if k := p.boxKey(); k.rename != nil || k.actions != nil { // 指针停在那儿出来的，别叠在改名框、菜单上
		pop.CloseTip()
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

// buildTip 画悬停提示（hover.go），或者行内 blame 的那次提交、签名帮助。
func (p *edPopups) buildTip(k tipKey) {
	p.overTip = false
	if k.tip == nil {
		return
	}
	w, font := p.w, p.w.md.EditorFont()
	card := edCard().Label(i18n.T("悬停提示"))
	p.tip.show(card)
	if k.signed {
		p.sigCard(card, font, k.sig)
		return
	}
	card.OnHover(act1(func(in bool) { p.overTip = in }))
	card.Children(func() {
		switch b := k.tip.Body.(type) {
		case *git.BlameCommit:
			card.Style(commitTipPad())
			blameCard(w.hist, w.ed, w.d, b)
		case langclient.HoverTip:
			p.hoverTip(font, b)
		}
	})
}

// tipRect 是提示放在哪：悬停提示按 hoverRect，签名帮助按 sigRect。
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
	w, h := p.tip.el.MeasureWithin(max(120, min(520, area.W-16)), unbounded)
	return hoverRect(w, h, at, area)
}

// hoverRect 是悬停提示那张 w×h 的卡放在哪：贴着名字 at，上下哪边空得多放哪边，最高半个编辑器（多的在卡里滚），
// 右边放不下往左挪。
func hoverRect(w, h float32, at, area wui.Rect) wui.Rect {
	above, below := min(at.Y, area.H)-2, area.H-(at.Y+at.H)-2
	r := wui.Rect{X: max(0, min(at.X-cardEdge, area.W-w-8)), Y: at.Y + at.H + 2, W: w}
	r.H = min(h, area.H/2, max(above, below))
	if above > below {
		r.Y = above - r.H
	}
	return r
}

// unbounded 是给 MeasureWithin 的“不限”。
const unbounded = 1e30
