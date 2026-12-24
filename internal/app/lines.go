package app

import (
	"context"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 行级暂存：Diff 标签里点行号选几行（⇧ 点扩大到那一行），只暂存 / 取消暂存 / 丢弃选中的那几行。能做的和每一块上的
// 一样（HunkOps）。一块改动里旧的第 i 行和新的第 i 行配成一对（i 小于两边行数少的那个），改完的全文由 git.ReplaceLines 算、
// 补丁由 git.Patch 算：
//
//   - 暂存（改旧的一边，git apply --cached）：选中新的一行，配了对的换掉对面那行，没配对的插在这一块旧的末尾；
//     选中旧的一行，删掉它。
//   - 取消暂存（改新的一边，git apply --cached）和丢弃（同样改新的一边，git apply，先问）：选中新的一行，配了对的
//     换回对面那行，没配对的删掉；选中旧的一行，配了对的插回它对面那行前面，没配对的插在这一块新的末尾。
//
// 取消暂存和丢弃不像每一块那样反着打（-R），而是在新的一边上正着打：补丁一样能对上，也不用再算一份"去掉选中的行"的全文。

// LinesOps 是 d 这个 Diff 标签里选中的行上能做什么：选着行时和每一块上的一样。
func LinesOps(d *docs.Doc) (stage, unstage, discard bool) {
	if !LinesPicked(d) {
		return false, false, false
	}
	return HunkOps(d)
}

// LinesPicked 是 d 里选着行（改没改的都算）。
func LinesPicked(d *docs.Doc) bool {
	if d == nil || d.DiffModel == nil {
		return false
	}
	_, ok := d.DiffModel.SelectedLines()
	return ok
}

// SelectedLineCount 是选中的行里有几行是改动，没选为 0：没改的行选上了也不会去动，不算。
func SelectedLineCount(d *docs.Doc) (n int) {
	if !LinesPicked(d) {
		return 0
	}
	sel, _ := d.DiffModel.SelectedLines()
	for _, h := range d.DiffModel.Hunks() {
		lo, hi := h.OldStart, h.OldEnd
		if sel.Side == text.DiffNew {
			lo, hi = h.NewStart, h.NewEnd
		}
		n += max(0, min(hi, sel.End+1)-max(lo, sel.Start))
	}
	return n
}

// ClearSelectedLines 取消选中的行（Esc、行级操作做完以后）。
func ClearSelectedLines(d *docs.Doc) {
	if d != nil && d.DiffModel != nil {
		d.DiffModel.SetSelectedLines(text.DiffLineRange{}, false)
	}
}

// linesEdits 是选中的行 sel 要套的改动：toOld 为真时改旧的一边（暂存），否则改新的一边（取消暂存、丢弃），换上去的行都来自另一边。
// hunks 是 Diff 视图里的每一块。选中的行里不在任何一块里的（没改的上下文）什么也不做。
func linesEdits(hunks []text.DiffHunk, sel text.DiffLineRange, toOld bool) []git.LineEdit {
	var es []git.LineEdit
	for _, h := range hunks {
		pairs := min(h.OldEnd-h.OldStart, h.NewEnd-h.NewStart)
		lo, hi := h.OldStart, h.OldEnd
		if sel.Side == text.DiffNew {
			lo, hi = h.NewStart, h.NewEnd
		}
		for l := max(lo, sel.Start); l < min(hi, sel.End+1); l++ {
			i := l - lo
			o, n := h.OldStart+i, h.NewStart+i
			var e git.LineEdit
			switch {
			case toOld && sel.Side == text.DiffNew && i < pairs:
				e = git.LineEdit{Start: o, End: o + 1, From: l, To: l + 1}
			case toOld && sel.Side == text.DiffNew:
				e = git.LineEdit{Start: h.OldEnd, End: h.OldEnd, From: l, To: l + 1}
			case sel.Side == text.DiffNew && i < pairs:
				e = git.LineEdit{Start: l, End: l + 1, From: o, To: o + 1}
			case toOld, sel.Side == text.DiffNew: // 自己这一边的一行，删掉
				e = git.LineEdit{Start: l, End: l + 1}
			case i < pairs:
				e = git.LineEdit{Start: n, End: n, From: l, To: l + 1}
			default:
				e = git.LineEdit{Start: h.NewEnd, End: h.NewEnd, From: l, To: l + 1}
			}
			es = append(es, e)
		}
	}
	return es
}

// linesPatch 是 d 里选中的行的补丁和其中几行是改动；补丁空了（选中的都是没改的行）时 toast 说一声。
func (om OpsMod) linesPatch(d *docs.Doc, toOld bool) (patch string, n int) {
	sel, ok := d.DiffModel.SelectedLines()
	if !ok {
		return "", 0
	}
	base, other := newSide(d), d.Raw[0]
	if toOld {
		base, other = other, likeIndex(other, base)
	}
	to, ok := git.ReplaceLines(base, other, linesEdits(d.DiffModel.Hunks(), sel, toOld)...)
	if !ok {
		om.a.SayNot(errHunkStale().Error())
		return "", 0
	}
	if patch = git.Patch(d.Change.Path, base, to); patch == "" {
		om.a.SayNot(i18n.T("选中的行里没有改动"))
	}
	return patch, SelectedLineCount(d)
}

// linesNote 是输出栏里那条 git apply 后面的说明。
func linesNote(d *docs.Doc, n int) string {
	sel, _ := d.DiffModel.SelectedLines()
	return i18n.Tn("（%s 第 %d 行起选中的 %d 行改动）", d.Change.Path, sel.Start+1, n)
}

// applyLines 把选中的行的补丁交给 git apply（check 见 Op.Check），做完取消选择。
func (om OpsMod) applyLines(d *docs.Doc, label, patch, note string, check func(ctx context.Context, root string) error, args ...string) {
	if r := om.a.RepoFor(d.Root); r != nil {
		om.applyPatch(d, r, label, patch, note, check, args...)
	}
}

// StageLines 只暂存选中的行（git apply --cached）。
func (om OpsMod) StageLines(d *docs.Doc) {
	if stage, _, _ := LinesOps(d); !stage {
		return
	}
	if patch, n := om.linesPatch(d, true); patch != "" {
		om.applyLines(d, i18n.T("暂存选中的行"), patch, linesNote(d, n), stagesAsIs(d.Change.Path, d.Raw[0], newSide(d)), "apply", "--cached", "--whitespace=nowarn")
	}
}

// UnstageLines 把选中的行移出暂存区，工作区不动（在索引那一边上正着打，git apply --cached）。
func (om OpsMod) UnstageLines(d *docs.Doc) {
	if _, unstage, _ := LinesOps(d); !unstage {
		return
	}
	if patch, n := om.linesPatch(d, false); patch != "" {
		om.applyLines(d, i18n.T("取消暂存选中的行"), patch, linesNote(d, n), nil, "apply", "--cached", "--whitespace=nowarn")
	}
}

// DiscardLines 把工作区里选中的行恢复成暂存区的样子：能改的改缓冲区（能撤销，不问）；不能改的 git apply，先问。
func (om OpsMod) DiscardLines(d *docs.Doc) {
	if _, _, discard := LinesOps(d); !discard {
		return
	}
	patch, n := om.linesPatch(d, false)
	if patch == "" {
		return
	}
	if f := diffFile(d); f != nil {
		sel, _ := d.DiffModel.SelectedLines()
		now := f.Buf.String()
		to, ok := git.ReplaceLines([]byte(now), []byte(d.DiffModel.Old.String()), linesEdits(d.DiffModel.Hunks(), sel, false)...)
		ClearSelectedLines(d)
		if !ok {
			om.a.SayNot(errHunkStale().Error())
			return
		}
		om.discardIn(d, i18n.T("丢弃选中的行"), docs.LineEdits(now, string(to))...)
		return
	}
	note := linesNote(d, n)
	om.a.AskDanger(i18n.Tn("丢弃 %s 里选中的 %d 行？", d.Change.Path, n),
		i18n.T("工作区里这几行会恢复成暂存区的样子，不能撤销。"), i18n.T("丢弃"), func() {
			om.applyLines(d, i18n.T("丢弃选中的行"), patch, note, nil, "apply", "--whitespace=nowarn")
		})
}
