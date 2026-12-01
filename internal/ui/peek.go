package ui

import (
	"github.com/lemoeade/grove/internal/ged"
	"strconv"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 编辑器装订线上改动块的就地卡（app/peek.go）：点改动条或改动块里的行号，在这一块下面弹一张卡。
// 叠在编辑器上：编辑器先建，卡是 Absolute，按 LineTop - ScrollY 跟着文字滚；
// 左边从装订线右缘起，右到编辑器右缘留 8，最高编辑器高的三分之一，旧行多了在卡里滚。

type (
	peekKey     struct{ d *docs.Doc }
	peekWrapKey struct{ d *docs.Doc }
	peekClipKey struct{ d *docs.Doc }
)

// peekCardAtEdActs 是 peekCardAt 要编辑器模块做的事（app.EdMod 满足它）。
type peekCardAtEdActs interface {
	CanStepPeek(dir int) bool
	ClosePeek()
	PeekOpenDiff()
	PeekRevert()
	PeekStage()
	PeekStep(dir int)
	RepoOf(d *docs.Doc) *app.Repo
}

// peekCardAtMDActs 是 peekCardAt 要Markdown 模块做的事（app.MDMod 满足它）。
type peekCardAtMDActs interface {
	EditorFont() wui.Font
}

// peekCardAt 是卡本身：clipLeft 是裁剪框左边（编辑器装订线右缘），top 是卡顶离编辑器顶多远，check 每帧看滚动变了没有。
func peekCardAt(actEd peekCardAtEdActs, actMD peekCardAtMDActs, c *wui.Context, d *docs.Doc, clipLeft, top, maxH, lh float32, check func(*wui.Painter, wui.Rect), h text.DiffHunk, i, n int) {
	t := c.Theme()
	ct := fullCodeTheme(t)
	clip := wui.Box(c.Key(peekClipKey{d})).Absolute().Top(0).Bottom(0).Left(clipLeft).Right(8).Clip().PassThrough().Draw(check)
	clip.Children(func() {
		card := wui.Column(c.Key(peekKey{d})).Absolute().Top(top).Left(0).Right(0).MaxHeight(maxH).Clip().
			Background(ct.Background).Border(1, t.Border).Radius(6).Shadow(shadowFloat()).
			Label(i18n.T("这处改动"))
		if card.OverlayShortcut(0, wui.KeyEscape) {
			actEd.ClosePeek()
		}
		card.Children(func() {
			peekHead(actEd, c, d, h, i, n)
			peekBody(c, d, h, lh, ct, actMD.EditorFont())
		})
	})
}

// peekHeadActs 是 peekHead 要编辑器模块做的事（app.EdMod 满足它）。
type peekHeadActs interface {
	CanStepPeek(dir int) bool
	ClosePeek()
	PeekOpenDiff()
	PeekRevert()
	PeekStage()
	PeekStep(dir int)
	RepoOf(d *docs.Doc) *app.Repo
}

// peekHead 是卡的头一行：第 k / n 处改动 · −a +b，右边 ↑ ↓、还原、暂存、在 Diff 中打开、✕。
func peekHead(act peekHeadActs, c *wui.Context, d *docs.Doc, h text.DiffHunk, i, n int) {
	t := c.Theme()
	ct := fullCodeTheme(t)
	wui.Row(c).Padding(4, 6, 4, 10).Gap(4).AlignItems(wui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		wui.Text(c, i18n.Tf("第 %d / %d 处改动", i+1, n)).FontSize(11.5).FontWeight(500).SingleLine().Shrink(0)
		wui.Text(c, "·").FontSize(11.5).TextColor(t.TextMuted).Shrink(0)
		wui.Text(c, "−"+strconv.Itoa(h.OldEnd-h.OldStart)).FontSize(11.5).TextColor(ct.Deleted).SingleLine().Shrink(0)
		wui.Text(c, "+"+strconv.Itoa(h.NewEnd-h.NewStart)).FontSize(11.5).TextColor(ct.Added).SingleLine().Shrink(0)
		wui.Spacer(c).Grow(1)
		toolButton(c, iconChevronUp, i18n.T("上一处改动"), !act.CanStepPeek(-1), func() { act.PeekStep(-1) })
		toolButton(c, iconChevron, i18n.T("下一处改动"), !act.CanStepPeek(1), func() { act.PeekStep(1) })
		if app.PeekEditable(d) {
			if peekButton(c, i18n.T("丢弃"), i18n.T("换回 HEAD 里的样子（⌘Z 能撤）"), false) {
				act.PeekRevert()
			}
		}
		if r := act.RepoOf(d); r != nil && d.IsFile() && d.Rel != "" {
			tip := i18n.T("把这一块加进暂存区")
			if d.Modified() {
				tip = i18n.T("先保存")
			}
			if peekButton(c, i18n.T("暂存"), tip, d.Modified()) {
				act.PeekStage()
			}
			if peekButton(c, i18n.T("在 Diff 中打开"), i18n.T("打开这个文件的 Diff，停在这一块"), false) {
				act.PeekOpenDiff()
			}
		}
		toolButton(c, iconClose, i18n.T("关闭"), false, act.ClosePeek)
	})
}

// peekMaxLines 是卡里最多列多少行旧行（卡最高是编辑器的三分之一，列多了也是滚着看）。
const peekMaxLines = 300

// peekBody 是这一块在 HEAD 里的旧行：删除底色、等宽、行号用旧行号；纯新增的块只写一句。
func peekBody(c *wui.Context, d *docs.Doc, h text.DiffHunk, lh float32, ct *ged.Theme, font wui.Font) {
	t := c.Theme()
	if h.OldEnd <= h.OldStart {
		wui.Text(c, i18n.Tn("新增 %d 行，HEAD 里没有", h.NewEnd-h.NewStart)).FontSize(11.5).TextColor(t.TextMuted).Padding(6, 10).Shrink(0)
		return
	}
	bg := ct.Deleted.Alpha(0.12)
	if t.Dark {
		bg = ct.Deleted.Alpha(0.2)
	}
	numW := float32(len(strconv.Itoa(h.OldEnd)))*font.Size*0.62 + 12
	// 整篇重写的块（换行符、格式化、生成的文件）旧行能有几万：每帧只建前 peekMaxLines 行，余下的叫人去 Diff 里看
	end := min(h.OldEnd, d.Base.LineCount())
	more := end - h.OldStart - peekMaxLines
	if more > 0 {
		end = h.OldStart + peekMaxLines
	}
	wui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
		wui.Column(c).Padding(4, 0).Children(func() {
			for l := h.OldStart; l < end; l++ {
				wui.Row(c).Height(lh).Background(bg).AlignItems(wui.Center).Children(func() {
					wui.Text(c, strconv.Itoa(l+1)).Font(font.Family).FontSize(font.Size).TextColor(ct.LineNumber).SingleLine().
						Width(numW).TextAlign(wui.End).Shrink(0)
					wui.Text(c, expandTabs(d.Base.Line(l), d.TabSize())).Font(font.Family).FontSize(font.Size).TextColor(ct.Text).
						SingleLine().Ellipsis("…").Padding(0, 10).MinWidth(0)
				})
			}
			if more > 0 {
				wui.Text(c, i18n.Tn("还有 %d 行没列出来，在 Diff 中打开看全部", more)).FontSize(11.5).TextColor(t.TextMuted).
					Padding(6, 10).Shrink(0)
			}
		})
	})
}

// peekButton 是卡头上的字按钮（还原、暂存、在 Diff 中打开）：禁用时灰掉、点了不算，提示照样有。
func peekButton(c *wui.Context, label, tip string, disabled bool) bool {
	t := c.Theme()
	b := wui.Box(c).Padding(2, 7).Radius(ctlRadius).Shrink(0)
	tooltip(c, b, tip)
	fg := t.TextMuted
	switch {
	case disabled:
		fg = t.TextMuted.Alpha(0.5)
	case b.Hovered():
		fg = t.Text
		b.Background(toolFill(t, 0.06)).Cursor(wui.CursorPointer)
	default:
		b.Cursor(wui.CursorPointer)
	}
	b.Children(func() { wui.Text(c, label).FontSize(11).FontWeight(500).TextColor(fg).SingleLine() })
	return !disabled && b.Clicked()
}

// expandTabs 把行首和行里的 Tab 换成空格（按 size，0 当 4），卡里的旧行和编辑器对得上。
func expandTabs(s string, size int) string {
	if size <= 0 {
		size = 4
	}
	out := make([]rune, 0, len(s))
	col := 0
	for _, r := range s {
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
