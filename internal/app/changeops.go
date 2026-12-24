package app

import (
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// Diff 标签里暂存、取消暂存、丢弃各是一个命令（⌘K ⌥⌘S、⌘K ⌘N、⌘K ⌘R，照 VS Code）：选着行就是那几行，没选就是当前那处改动；
// 没有一处处可分的（未跟踪、新加、删掉的文件，图片，只改了权限的）是整个文件。键由 Diff 自己接（ged 的 Style.Fallback），
// 命令面板、快捷键表里是 diff.stageLines 那三条。

// changeScope 是 DoChange 作用在哪。
type changeScope uint8

const (
	onNothing changeScope = iota
	onLines
	onHunk
	onFile
)

// ChangeWhy 是 Diff 标签 d 上现在做不了 act（text.StageChange / UnstageChange / DiscardChange）的原因，空是能做。
func (om OpsMod) ChangeWhy(d *docs.Doc, act text.Command) string {
	_, _, why := om.changeTarget(d, act)
	return why
}

// DoChange 在 Diff 标签 d 上做 act；做不了的说为什么。
func (om OpsMod) DoChange(d *docs.Doc, act text.Command) {
	scope, h, why := om.changeTarget(d, act)
	switch scope {
	case onNothing:
		om.a.SayNot(why)
	case onLines:
		map[text.Command]func(*docs.Doc){text.StageChange: om.StageLines, text.UnstageChange: om.UnstageLines, text.DiscardChange: om.DiscardLines}[act](d)
	case onHunk:
		map[text.Command]func(*docs.Doc, text.DiffHunk){text.StageChange: om.StageHunk, text.UnstageChange: om.UnstageHunk, text.DiscardChange: om.DiscardHunk}[act](d, h)
	case onFile:
		om.doFile(d, act)
	}
}

// changeTarget 是 act 在 d 上作用在哪：选中的行、当前那处改动 h，或整个文件；做不了时是 onNothing 和原因。
func (om OpsMod) changeTarget(d *docs.Doc, act text.Command) (scope changeScope, h text.DiffHunk, why string) {
	if why = changeKindWhy(d, act); why != "" {
		return onNothing, h, why
	}
	if stage, unstage, discard := HunkOps(d); !stage && !unstage && !discard {
		return onFile, h, ""
	}
	if LinesPicked(d) {
		if SelectedLineCount(d) == 0 {
			return onNothing, h, i18n.T("选中的行里没有改动")
		}
		return onLines, h, ""
	}
	cur, n, inside := HunkPos(d)
	switch {
	case n == 0 && om.a.W.Lay.DiffTrim: // 只有空白不同、没显示出来的：别暂存看不见的
		return onNothing, h, i18n.T("这里没有改动")
	case n == 0: // 只改了权限的
		return onFile, h, ""
	case !inside:
		return onNothing, h, i18n.T("画面里没有改动，先跳到一处")
	}
	return onHunk, d.DiffModel.Hunks()[cur], ""
}

// changeKindWhy 是这种 Diff 做不了 act 的原因。
func changeKindWhy(d *docs.Doc, act text.Command) string {
	switch {
	case d == nil || !d.IsChangeDiff() || d.Change.Kind == git.InCommit:
		return i18n.T("只有没提交的改动能暂存、丢弃")
	case d.Loading:
		return i18n.T("这个 Diff 还没读出来")
	case d.Info == GoneNote:
		return i18n.T("这项改动已经不在了")
	case d.Change.Kind == git.Conflict:
		return i18n.T("有冲突的文件，先解决")
	}
	staged := d.Change.Kind == git.Staged
	switch {
	case staged && act == text.StageChange:
		return i18n.T("这些改动已经暂存了")
	case staged && act == text.DiscardChange:
		return i18n.T("先取消暂存，再丢弃")
	case !staged && act == text.UnstageChange:
		return i18n.T("这些改动还没暂存")
	}
	return ""
}

// CanDoFile 是 Diff 标签 d 只能整个文件地暂存、丢弃（没有一处处可分的）：右键菜单里是整个文件的那几项。
func (om OpsMod) CanDoFile(d *docs.Doc, act text.Command) bool {
	scope, _, _ := om.changeTarget(d, act)
	return scope == onFile
}

// doFile 对 d 的整个文件做 act：主区留在这个标签上（写着做了什么、下一个文件是哪个），不像在 Git 栏里做的那样接着看下一行。
func (om OpsMod) doFile(d *docs.Doc, act text.Command) {
	r := om.a.RepoFor(d.Root)
	if r == nil {
		return
	}
	switch act {
	case text.StageChange:
		om.stage(r, true, d.Change.Path)
	case text.UnstageChange:
		om.unstage(r, true, d.Change.Path)
	case text.DiscardChange:
		om.discard(r, d.Change, true)
	}
}

// quietDone 是在 Diff 里做的 git 命令的 Op.End：做成了不说（Diff 自己变了，看得见），没做成照说。
func quietDone(_ string, err error) Ending { return Ending{Quiet: err == nil} }
