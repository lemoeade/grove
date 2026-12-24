package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是进行到一半的合并 / 变基 / 拣选 / 还原：Git 栏仓库段头下面的横幅（ui 的 ongoingRow）、
// Git 菜单和仓库右键上的继续 / 跳过 / 中止。停在哪一步是 git.ReadProgress 读的（Extra.Progress）。

// OngoingTitle 是横幅的第一行："变基中（1 / 2）：topic one"、"合并中：Merge branch 'feature'"；没有进行中为空。
func OngoingTitle(r *Repo) string {
	p := r.Extra.Progress
	what := p.Subject
	if what == "" {
		what = git.Short(p.Head)
	}
	switch r.Extra.Ongoing {
	case git.Merging:
		return i18n.Tf("合并中：%s", what)
	case git.Rebasing:
		if p.Total > 0 {
			return i18n.Tf("变基中（%d / %d）：%s", p.Step, p.Total, what)
		}
		return i18n.Tf("变基中：%s", what)
	case git.CherryPicking:
		return i18n.Tf("拣选中：%s", what)
	case git.Reverting:
		return i18n.Tf("还原中：%s", what)
	}
	return ""
}

// OngoingNote 是横幅第一行下面的小字：还有几个文件有冲突，或者可以继续了；拣选 / 还原好几个时后面还排着几个。
func OngoingNote(r *Repo) string {
	var s string
	if n := r.Status.Conflicts; n > 0 {
		s = i18n.Tn("还有 %d 个文件有冲突", n)
	} else {
		s = i18n.T("冲突都解决了，可以继续")
	}
	if n := r.Extra.Progress.Left; n > 0 {
		s += i18n.Tn("；后面还排着 %d 个提交", n)
	}
	return s
}

// OngoingStep 是停下来的操作现在该做的一步，横幅上唯一的主按钮就是它（ui 的 stepButton）：一路点下去就做完。
type OngoingStep struct {
	Kind StepKind
	Path string // 要打开、要标记的文件；别的两种为空
}

// StepKind 是 OngoingStep 的几种。
type StepKind int

const (
	StepContinue StepKind = iota // 没有冲突了：接着做（ContinueOngoing）
	StepOpen                     // 当前标签不是冲突文件：打开第一个
	StepNext                     // 当前标签里还有冲突标记：去下一处
	StepResolve                  // 当前标签里没有标记了（处理完了，或者本来就没有），仓库还把它当冲突：标记为已解决，见 askResolved
)

// OngoingStep 是仓库 r 现在该做的一步。
func (om OpsMod) OngoingStep(r *Repo) OngoingStep {
	d, first := om.a.Ed().CurrentDoc(), ""
	for _, ch := range r.Status.Changes {
		if ch.Kind != git.Conflict { // 冲突排在最前面
			break
		}
		switch at := onConflict(d, r, ch); {
		case at && len(d.ConflictBlocks()) > 0:
			return OngoingStep{Kind: StepNext}
		case at && !d.Loading:
			return OngoingStep{Kind: StepResolve, Path: ch.Path}
		case at:
			return OngoingStep{Kind: StepOpen, Path: ch.Path}
		case first == "":
			first = ch.Path
		}
	}
	if first == "" {
		return OngoingStep{}
	}
	return OngoingStep{Kind: StepOpen, Path: first}
}

// onConflict 是当前标签 d 就是 OpenConflict 给仓库 r 的冲突 ch 打开的那个。
func onConflict(d *docs.Doc, r *Repo, ch git.Change) bool {
	return d != nil && d.Root == r.Root && d.OnConflict(ch)
}

// DoOngoingStep 做 st 这一步。打开、去下一处以后键盘在编辑器里：接着就是改它。
func (om OpsMod) DoOngoingStep(r *Repo, st OngoingStep) {
	switch st.Kind {
	case StepContinue:
		om.ContinueOngoing(r)
	case StepOpen:
		i := slices.IndexFunc(r.Status.Changes, func(ch git.Change) bool { return ch.Kind == git.Conflict && ch.Path == st.Path })
		if i < 0 {
			return
		}
		if d := om.OpenConflict(r, r.Status.Changes[i], false); d.IsFile() {
			om.a.Ed().hidePreview(d)
			d.JumpTo(docs.Jump{Conflict: true})
		}
		om.a.Win().RequestFocus(FocusEditor)
	case StepNext:
		if d := om.a.Ed().CurrentDoc(); d != nil {
			om.GoToConflict(d, 1)
			om.a.Win().RequestFocus(FocusEditor)
		}
	case StepResolve:
		om.MarkResolvedPath(r, st.Path)
	}
}

// ContinueOngoing 接着做停下来的操作（git rebase --continue 之类，用原来的提交信息，不开编辑器）。
// 还有冲突时不跑，只提示一声。
func (om OpsMod) ContinueOngoing(r *Repo) {
	op := r.Extra.Ongoing
	if op == git.NoOp {
		return
	}
	if n := r.Status.Conflicts; n > 0 {
		om.a.SayNot(i18n.Tn("还有 %d 个文件有冲突", n))
		return
	}
	om.runStep(r, op.ContinueLabel(), nil, op.ContinueArgs())
}

// SkipOngoing 跳过停在的这个提交（git rebase --skip 之类），先用红的确认问：它的改动不会进结果。合并没有跳过。
func (om OpsMod) SkipOngoing(r *Repo) {
	op := r.Extra.Ongoing
	args := op.SkipArgs()
	if args == nil {
		return
	}
	what := r.Extra.Progress.Subject
	if what == "" {
		what = git.Short(r.Extra.Progress.Head)
	}
	label, check := op.SkipLabel(), stillStopped(r)
	om.a.AskDanger(om.a.inRepo(r, i18n.T("跳过停在的这个提交？")), i18n.Tf("它（%s）的改动不会进结果；想找回要翻 reflog。", what),
		label, func() { om.runStep(r, label, check, args) })
}

// stillStopped 是跳过、中止之前在后台的核对：停的还是问的那个提交。问着的时候在终端里接着做了、前面还排着继续，
// 停到了后面的提交上，或者做完又开始了另一次，就不跑。
func stillStopped(r *Repo) func(ctx context.Context, root string) error {
	op, gitDir, head := r.Extra.Ongoing, r.Extra.GitDir, r.Extra.Progress.Head
	return func(ctx context.Context, root string) error {
		if git.ReadProgress(ctx, root, gitDir, op).Head != head {
			return humanErr(headMoved())
		}
		return nil
	}
}

// AbortOngoing 中止进行到一半的合并 / 变基 / 拣选 / 还原（git merge --abort 之类），先问一声：
// 解决到一半的冲突会丢掉。
func (om OpsMod) AbortOngoing(r *Repo) {
	op := r.Extra.Ongoing
	if op == git.NoOp {
		return
	}
	label, check := op.AbortLabel(), stillStopped(r)
	om.a.AskDanger(om.a.inRepo(r, i18n.Tf("中止进行到一半的%s？", op.String())),
		i18n.Tf("仓库会回到开始%s之前的样子，已经解决的冲突和这中间改的文件都会丢掉，不能撤销。", op.String()),
		i18n.T("中止"), func() { om.runChecked(r, label, check, nil, op.AbortArgs()...) })
}

// runStep 排继续 / 跳过：变基、拣选好几个时 git 做完这一步又停在下一个冲突上会返回非零，
// 那不算失败，输出栏照记、提示"又停在下一处"；真失败了照常弹，git 说这个提交没有改动了就补一句用"跳过"。
func (om OpsMod) runStep(r *Repo, label string, check func(ctx context.Context, root string) error, args []string) {
	o := &Op{Label: label, Cmd: opCmdLine(args), Args: args, Check: check}
	gitDir := r.Extra.GitDir
	o.End = func(out string, err error) (e Ending) {
		switch {
		case err != nil && strings.Contains(out, "CONFLICT ("):
			e.Stopped = i18n.T("继续了，又停在下一处冲突")
		case err != nil:
			e.Err = skipHint(args, err)
		case gitDir != "" && git.ReadOngoing(gitDir) != git.NoOp: // 停在了不是冲突的地方（edit、exec）；只看几个文件在不在
			e.Stopped = i18n.T("继续了，又停在下一处")
		}
		return e
	}
	om.enqueue(r, o)
}

// skipHint 给"继续"失败的提示补一句：git 说这个提交解决完没有改动了（和那边一样），该点的是"跳过"。合并没有跳过，不补。
func skipHint(args []string, err error) error {
	if len(args) < 2 || args[1] != "--continue" || args[0] == "merge" {
		return err
	}
	s := err.Error()
	if strings.Contains(s, "No changes") || strings.Contains(s, "nothing to commit") || strings.Contains(s, "is now empty") {
		return errors.New(s + "\n\n" + i18n.T("这个提交的改动已经都在了的话，用“跳过”。"))
	}
	return err
}
