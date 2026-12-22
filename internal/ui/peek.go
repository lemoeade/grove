package ui

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 编辑器装订线上改动块的就地卡（app/peek.go）：点改动条或改动块里的行号，在这一块下面弹一张卡。
// 叠在编辑器上（edpopup.go 那一层），跟着文字滚；旧行多了在卡里滚。

// peekVM 是就地卡画的那一块：第 i 处（共 n 处）改动 h，base 是 HEAD 那份的哪一版。
type peekVM struct {
	h    text.DiffHunk
	i, n int
	base bufVer
}

// peekTop 是卡顶离编辑器顶多远：这一块的下面；那一行折着、还没画过时 ok 是 false。
func (p *edPopups) peekTop(h text.DiffHunk) (top float32, ok bool) {
	g, lines := p.w.g, p.w.d.Buf.LineCount()
	if h.NewEnd < lines {
		box, ok := g.CharBox(h.NewEnd, 0)
		return box.Y, ok
	}
	box, ok := g.CharBox(lines-1, 0)
	return box.Y + box.H, ok
}

// peeked 是开着卡的那一块，没开是零值（n 为 0）。
func (p *edPopups) peeked() peekVM {
	d := p.w.d
	h, i, n, ok := p.w.ed.PeekHunk(d)
	if !ok || d.Buf == nil || d.Base == nil {
		return peekVM{}
	}
	if _, ok := p.peekTop(h); !ok {
		return peekVM{}
	}
	return peekVM{h: h, i: i, n: n, base: bufVer{d.Base, d.Base.Version()}}
}

// peekRect 是卡放在哪：左边从装订线右缘起，右边留 8，最高编辑器的三分之一。
func (p *edPopups) peekRect(area wui.Rect) wui.Rect {
	h, _, _, ok := p.w.ed.PeekHunk(p.w.d)
	if !ok {
		return wui.Rect{}
	}
	top, ok := p.peekTop(h)
	if !ok {
		return wui.Rect{}
	}
	r := wui.Rect{X: p.w.g.LineX(1) - p.w.g.Bounds().X - 4, Y: top}
	r.W = max(0, area.W-8-r.X)
	_, want := p.peek.el.MeasureWithin(r.W, unbounded)
	r.H = min(want, max(area.H/3, 90))
	return r
}

// buildPeek 画就地卡。头和里面的旧行分开：换到上 / 下一处时头上的按钮不重做。
func (p *edPopups) buildPeek() {
	w, vm := p.w, read(p.peeked)
	// 键盘在卡上（Tab 走到了按钮）时卡没了，还给编辑器。要在 Show 之前登记：这时卡还在，问得出键盘在不在
	wui.Watch(func() bool { return vm.Get().n > 0 }, func(on, _ bool) {
		if !on && p.peek.on && p.peek.el.FocusWithin() {
			w.g.Focus()
			w.g.Refresh()
		}
	})
	wui.Show(func() bool { return vm.Get().n > 0 }, func() {
		ct := fullCodeTheme(theme())
		card := edCard().
			Label(i18n.T("这处改动")).KeepFocus().OverlayShortcut(0, wui.KeyEscape, w.ed.ClosePeek)
		p.peek.show(card)
		card.Children(func() {
			peekHead(w.ed, w.d, vm)
			wui.DynamicOn(vm.Get, func(m peekVM) {
				if m.n > 0 {
					peekBody(w.d, m.h, w.g.RowHeight(), ct, w.md.EditorFont())
				}
			})
		})
	})
}

// peekHead 是卡的头一行：第 k / n 处改动 +a −b，右边 ↑ ↓、丢弃、暂存、在 Diff 中打开、✕。点它们键盘留在编辑器里（卡是 KeepFocus）。
func peekHead(act app.EdMod, d *docs.Doc, vm *wui.Memo[peekVM]) {
	wui.Row().Style(s.Padding(4, 6, 4, 12), s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		wui.Text(func() string { m := vm.Get(); return i18n.Tf("第 %d / %d 处改动", m.i+1, m.n) }).
			Style(s.FontSize(noteFont), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true), s.Margin(0, 4, 0, 0))
		remake(func() [2]int { h := vm.Get().h; return [2]int{h.NewEnd - h.NewStart, h.OldEnd - h.OldStart} }, func(n [2]int) {
			plusMinus(n[0], n[1], nil, 600)
		})
		wui.Spacer()
		step := func(dir int, end string) (func() string, func()) {
			return func() string {
				if act.CanStepPeek(dir) {
					return ""
				}
				return end
			}, func() { act.PeekStep(dir) }
		}
		first, up := step(-1, i18n.T("已经是第一处"))
		last, down := step(1, i18n.T("已经是最后一处"))
		iconAction(iconChevronUp, i18n.T("上一处改动"), "", first, s.Color{}, up)
		iconAction(iconChevron, i18n.T("下一处改动"), "", last, s.Color{}, down)
		when(func() bool { return app.PeekEditable(d) }, func() {
			linkAction(i18n.T("丢弃"), i18n.T("换回 HEAD 里的样子（⌘Z 能撤）"), nil, act.PeekRevert)
		})
		when(func() bool { return act.RepoOf(d) != nil && d.IsFile() && d.Rel != "" }, func() {
			linkAction(i18n.T("暂存"), i18n.T("把这一块加进暂存区"), func() string {
				if d.Modified() {
					return i18n.T("先保存")
				}
				return ""
			}, act.PeekStage)
			linkAction(i18n.T("在 Diff 中打开"), i18n.T("打开这个文件的 Diff，停在这一块"), nil, act.PeekOpenDiff)
		})
		iconAction(iconClose, i18n.T("关闭"), "", nil, s.Color{}, act.ClosePeek)
	})
}

// peekMaxLines 是卡里最多列多少行旧行（卡最高是编辑器的三分之一，列多了也是滚着看）。
const peekMaxLines = 300

// peekBody 是这一块在 HEAD 里的旧行：删除底色、等宽、行号用旧行号；纯新增的块只写一句。
func peekBody(d *docs.Doc, h text.DiffHunk, lh float32, ct *ged.Theme, font wui.Font) {
	note := s.Of(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.Padding(6, 12), s.NoShrink(true))
	if h.OldEnd <= h.OldStart {
		wui.Text(i18n.Tn("新增 %d 行，HEAD 里没有", h.NewEnd-h.NewStart)).Style(note)
		return
	}
	bg := changeLine(theme(), theme().Danger)
	code := s.Of(s.Font(font.Family), s.FontSize(font.Size), s.SingleLine(true))
	numW := float32(len(strconv.Itoa(h.OldEnd)))*font.Size*0.62 + 12
	// 整篇重写的块（换行符、格式化、生成的文件）旧行能有几万：只建前 peekMaxLines 行，余下的叫人去 Diff 里看
	end := min(h.OldEnd, d.Base.LineCount())
	more := end - h.OldStart - peekMaxLines
	if more > 0 {
		end = h.OldStart + peekMaxLines
	}
	wui.ScrollView().Style(s.Shrink(1), s.MinHeight(0)).Children(func() {
		wui.Column().Style(s.Padding(4, 0)).Children(func() {
			for l := h.OldStart; l < end; l++ {
				wui.Row().Style(s.Height(lh), s.NoShrink(true), s.Background(bg), s.Align(s.Center)).Children(func() {
					wui.Text(strconv.Itoa(l+1)).Style(code, s.TextColor(ct.LineNumber), s.Width(numW), s.TextAlign(s.End), s.NoShrink(true))
					wui.Text(expandTabs(d.Base.Line(l), d.TabSize())).Style(code, s.TextColor(ct.Text), s.Ellipsis("…"), s.Padding(0, 12), s.MinWidth(0))
				})
			}
			if more > 0 {
				wui.Text(i18n.Tn("还有 %d 行没列出来，在 Diff 中打开看全部", more)).Style(note)
			}
		})
	})
}

// expandTabs 把行首和行里的 Tab 换成空格（按 size，0 当 4），卡里的旧行和编辑器对得上。
func expandTabs(line string, size int) string {
	if size <= 0 {
		size = 4
	}
	out := make([]rune, 0, len(line))
	col := 0
	for _, r := range line {
		if r == '\t' {
			for k := size - col%size; k > 0; k-- {
				out = append(out, ' ')
				col++
			}
			continue
		}
		out = append(out, r)
		col++
	}
	return string(out)
}
