package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// Diff 里一块改动、选中的几行上的按钮：暂存、取消暂存、丢弃。

// hunkOps 是 d 的改动能做什么（未暂存的暂存、丢弃，已暂存的取消暂存），editable 是丢弃改的是文件（能撤销、不问）。
type hunkOps struct{ stage, unstage, discard, editable bool }

func hunkOpsOf(d *docs.Doc) hunkOps {
	stage, unstage, discard := app.HunkOps(d)
	return hunkOps{stage: stage, unstage: unstage, discard: discard, editable: app.DiffEditable(d)}
}

// any 是有没有能做的。
func (o hunkOps) any() bool { return o.stage || o.unstage || o.discard }

// hunkBarW 是 Diff 给改动按钮让出多宽的一条（照 VS Code，在两栏中间；按钮不盖着正在改的字）。
func hunkBarW(o hunkOps) float32 {
	w := float32(4)
	for _, on := range [...]bool{o.stage, o.unstage, o.discard} {
		if on {
			w += rowToolSize
		}
	}
	return w
}

// hunkActions 是 Diff 里指针下（或光标所在）那一块改动 h 头一行、两栏中间的按钮：未暂存的能暂存、丢弃这一块，
// 已暂存的能取消暂存这一块。暂存走 git apply；丢弃在能改的 Diff 里是改文件（能撤销），不然 git apply、先问。
func hunkActions(actOps app.OpsMod, d *docs.Doc, bar wui.Element, h text.DiffHunk) {
	bar.Children(func() {
		remake(func() hunkOps { return hunkOpsOf(d) }, func(o hunkOps) {
			if o.stage {
				iconAction(iconPlus, i18n.T("暂存这一块"), i18n.T("只把这一块改动加进暂存区（git apply --cached）"), nil, style.Color{}, func() { actOps.StageHunk(d, h) })
			}
			if o.unstage {
				iconAction(iconMinus, i18n.T("取消暂存这一块"), i18n.T("把这一块改动移出暂存区，工作区不动（git apply --cached -R）"), nil, style.Color{}, func() { actOps.UnstageHunk(d, h) })
			}
			if o.discard {
				tip := i18n.T("把工作区里这一块恢复成暂存区的样子（会先问）")
				if o.editable {
					tip = i18n.T("把这一块恢复成暂存区的样子（⌘Z 撤销）")
				}
				iconAction(iconUndo, i18n.T("丢弃这一块"), tip, nil, style.Palette.Danger, func() { discardHunk(actOps, d, h) })
			}
		})
	})
}

// linesBar 是 Diff 里点行号选着几行时底下那一栏（行级暂存）：选了几行，暂存 / 丢弃或取消暂存选中的行，取消选择（Esc）。
// 放在底下，选行时上面的行不会往下挪。没选行时什么都不画（自己跟着选择出现、消失）。
func linesBar(actOps app.OpsMod, d *docs.Doc) {
	n := read(func() int { return app.SelectedLineCount(d) })
	clearSel := func() { app.ClearSelectedLines(d); edViewOf(d).differ().Refresh() }
	wui.Show(func() bool { return n.Get() > 0 }, func() {
		wui.Shortcut(0, wui.KeyEscape, clearSel) // 视图自己先接 Esc，键盘不在它上面时才到这里
		wui.Row().Style(style.Padding(4, 10), style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.Background(bannerFill(theme())),
			style.BorderColor(style.Palette.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			wui.Text(func() string { return i18n.Tn("选中 %d 行", n.Get()) }).Style(style.FontSize(11.5), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			wui.Text(i18n.T("⇧ 点行号扩大选择")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			wui.Spacer().Style(style.Grow(1))
			remake(func() hunkOps { return hunkOpsOf(d) }, func(o hunkOps) { linesButtons(actOps, d, o) })
			iconAction(iconClose, i18n.T("取消选择"), i18n.T("取消选中的行（Esc）"), nil, style.Color{}, clearSel)
		})
	})
}

func linesButtons(actOps app.OpsMod, d *docs.Doc, o hunkOps) {
	if o.stage {
		iconAction(iconPlus, i18n.T("暂存选中的行"), i18n.T("只把选中的这几行改动加进暂存区（git apply --cached）"), nil, style.Color{}, func() { actOps.StageLines(d) })
	}
	if o.unstage {
		iconAction(iconMinus, i18n.T("取消暂存选中的行"), i18n.T("把选中的这几行改动移出暂存区，工作区不动（git apply --cached）"), nil, style.Color{}, func() { actOps.UnstageLines(d) })
	}
	if o.discard {
		tip := i18n.T("把工作区里选中的这几行恢复成暂存区的样子（会先问）")
		if o.editable {
			tip = i18n.T("把选中的这几行恢复成暂存区的样子（⌘Z 撤销）")
		}
		iconAction(iconUndo, discardLabel(d, i18n.T("丢弃选中的行")), tip, nil, style.Color{}, func() { discardLines(actOps, d) })
	}
}

// oneSided 是 diff 的一边是空的：新文件（旧的一边空）或删掉的文件（新的一边空）。两边都空不算；能改的只看旧的一边，
// 不然打头一个字、全删光时布局跳来跳去。
func oneSided(st *docs.DiffModel) bool {
	if st == nil {
		return false
	}
	empty := func(b *text.Buffer) bool { return b == nil || b.Len() == 0 }
	if st.Editable {
		return empty(st.Old)
	}
	return empty(st.Old) != empty(st.New)
}
