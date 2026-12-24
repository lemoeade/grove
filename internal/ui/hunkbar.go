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
// 键管的是当前那一处：h 正是它（没选着行）时提示里才写键。
func hunkActions(actOps app.OpsMod, d *docs.Doc, bar wui.Element, h text.DiffHunk) {
	type key struct {
		hunkOps
		current bool
	}
	read := func() key {
		cur, _, inside := app.HunkPos(d)
		return key{hunkOpsOf(d), inside && !app.LinesPicked(d) && d.DiffModel.Hunks()[cur] == h}
	}
	bar.Children(func() {
		remake(read, func(k key) {
			tip := func(s, id string) string {
				if k.current {
					return app.Tip(s, id)
				}
				return s
			}
			if k.stage {
				iconAction(iconPlus, i18n.T("暂存这一块"), tip(i18n.T("只把这一块改动加进暂存区"), "diff.stageLines"), nil, style.Color{}, func() { actOps.StageHunk(d, h) })
			}
			if k.unstage {
				iconAction(iconMinus, i18n.T("取消暂存这一块"), tip(i18n.T("把这一块改动移出暂存区，工作区不动"), "diff.unstageLines"), nil, style.Color{}, func() { actOps.UnstageHunk(d, h) })
			}
			if k.discard {
				what := i18n.T("把工作区里这一块恢复成暂存区的样子，会先问")
				if k.editable {
					what = i18n.T("把这一块恢复成暂存区的样子，⌘Z 能撤销")
				}
				iconAction(iconUndo, i18n.T("丢弃这一块"), tip(what, "diff.discardLines"), nil, style.Palette.Danger, func() { discardHunk(actOps, d, h) })
			}
		})
	})
}

// linesBar 是 Diff 里点行号选着几行时底下那一栏（行级暂存）：选中的里面几行是改动，暂存 / 丢弃或取消暂存它们，取消选择（Esc）。
// 选的都是没改的行时只说一声。放在底下，选行时上面的行不会往下挪。没选行时什么都不画（自己跟着选择出现、消失）。
func linesBar(actOps app.OpsMod, d *docs.Doc) {
	n := read(func() int { return app.SelectedLineCount(d) })
	clearSel := func() { app.ClearSelectedLines(d); edViewOf(d).differ().Refresh() }
	when(func() bool { return app.LinesPicked(d) }, func() {
		wui.Shortcut(0, wui.KeyEscape, clearSel) // 视图自己先接 Esc，键盘不在它上面时才到这里
		wui.Row().Style(barLook(barNote, true), style.Gap(4)).Children(func() {
			wui.Text(func() string {
				if n.Get() == 0 {
					return i18n.T("选中的行里没有改动")
				}
				return i18n.Tn("选中 %d 行改动", n.Get())
			}).Style(style.FontSize(noteFont), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			wui.Text(i18n.T("⇧ 点行号扩大选择")).Style(style.FontSize(capFont), style.TextColor(style.Palette.TextMuted), oneLine())
			wui.Spacer()
			remake(func() hunkOps {
				if n.Get() == 0 {
					return hunkOps{}
				}
				return hunkOpsOf(d)
			}, func(o hunkOps) { linesButtons(actOps, d, o) })
			iconAction(iconClose, i18n.T("取消选择"), i18n.T("取消选中的行（Esc）"), nil, style.Color{}, clearSel)
		})
	})
}

func linesButtons(actOps app.OpsMod, d *docs.Doc, o hunkOps) {
	if o.stage {
		iconAction(iconPlus, i18n.T("暂存选中的行"), app.Tip(i18n.T("只把选中的这几行改动加进暂存区"), "diff.stageLines"), nil, style.Color{}, func() { actOps.StageLines(d) })
	}
	if o.unstage {
		iconAction(iconMinus, i18n.T("取消暂存选中的行"), app.Tip(i18n.T("把选中的这几行改动移出暂存区，工作区不动"), "diff.unstageLines"), nil, style.Color{}, func() { actOps.UnstageLines(d) })
	}
	if o.discard {
		tip := i18n.T("把工作区里选中的这几行恢复成暂存区的样子，会先问")
		if o.editable {
			tip = i18n.T("把选中的这几行恢复成暂存区的样子，⌘Z 能撤销")
		}
		iconAction(iconUndo, discardLabel(d, i18n.T("丢弃选中的行")), app.Tip(tip, "diff.discardLines"), nil, style.Palette.Danger, func() { discardLines(actOps, d) })
	}
}
