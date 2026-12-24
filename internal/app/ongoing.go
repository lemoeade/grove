package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是进行到一半的合并 / 变基 / 拣选 / 还原：Git 栏仓库段头下面的横幅（ui 的 ongoingRow）、
// Git 菜单和仓库右键上的继续 / 跳过 / 中止。停在哪一步是 git.ReadProgress 读的（Extra.Progress）。

// OngoingTitle 是横幅的第一行："合并 feature"、"变基中（1 / 2）：topic one"；没有进行中为空。合并认不出合进来的是哪个分支时
// 写提交信息的第一行。合到哪、变到哪是第二行的（OngoingWhere）。
func OngoingTitle(r *Repo) string {
	p := r.Extra.Progress
	what := p.Subject
	if what == "" {
		what = git.Short(p.Head)
	}
	switch r.Extra.Ongoing {
	case git.Merging:
		if p.From != "" && p.From != git.Short(p.Head) {
			return i18n.Tf("合并 %s", p.From)
		}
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

// OngoingWhere 是横幅第二行开头的："到 main"（合并）、"topic → main"（变基），在自己的历史上改的变基只有分支名；拣选、还原没有。
func OngoingWhere(r *Repo) string {
	p := r.Extra.Progress
	switch {
	case r.Extra.Ongoing == git.Merging && r.HeadName() != "":
		return i18n.Tf("到 %s", r.HeadName())
	case r.Extra.Ongoing != git.Rebasing || p.Branch == "":
		return ""
	case p.Onto == "":
		return p.Branch
	}
	return p.Branch + " → " + p.Onto
}

// OngoingNote 是停着的操作现在怎样，横幅第一行下面和变基标签的条里写的都是它：还有几个文件有冲突、停在 edit 等人改，
// 还是可以继续了；拣选 / 还原好几个时后面还排着几个。
func OngoingNote(r *Repo) string {
	p := r.Extra.Progress
	s := haltNote(r, p, r.Status.Conflicts, OngoingEmpty(r))
	if s == "" {
		s = i18n.T("冲突都解决了，可以继续")
	}
	if p.Left > 0 {
		s += i18n.Tn("；后面还排着 %d 个提交", p.Left)
	}
	return s
}

// haltNote 是为什么停在 p：conflicts 个文件有冲突，empty 是这个提交没剩下改动，或者停在 edit、exec 那一行；都不是为空。
func haltNote(r *Repo, p git.Progress, conflicts int, empty bool) string {
	switch {
	case conflicts > 0:
		return i18n.Tn("还有 %d 个文件有冲突", conflicts)
	case empty:
		return i18n.T("这个提交的改动都已经在了")
	case p.Stop == "exec" && rebaseOf(r).plan != nil: // 向导写的 exec 只有改提交信息这一种
		return i18n.T("改提交信息的那一步没成功")
	case p.Stop != "" && p.Stop != "exec":
		return i18n.Tf("停在 %s 这一步，改完再继续", p.Stop)
	case p.Stop != "":
		return i18n.Tf("%s 那一步没成功", p.Stop)
	}
	return ""
}

// OngoingEmpty 是停在的这个拣选 / 还原没剩下改动：都已经在了，或者解决冲突时全用了现在的。git 不肯继续，只能跳过。
// 变基自己会跳过这样的，合并照样有合并提交。
func OngoingEmpty(r *Repo) bool {
	op, st := r.Extra.Ongoing, r.Status
	return (op == git.CherryPicking || op == git.Reverting) && st.Conflicts == 0 && st.Staged == 0 && st.Unstaged == 0
}

// OngoingStep 是停下来的操作现在该做的一步，黑色的按钮就是它（ui 的 stopButtons）：一路点下去就做完。
type OngoingStep struct {
	Kind StepKind
	Path string // 要打开、要标记的文件；别的几种为空
}

// StepKind 是 OngoingStep 的几种。
type StepKind int

const (
	StepContinue StepKind = iota // 没有冲突了：接着做（ContinueOngoing）
	StepOpen                     // 当前标签不是冲突文件：打开第一个
	StepNext                     // 当前标签里还有冲突标记：去下一处
	StepResolve                  // 当前标签里没有标记了（处理完了，或者本来就没有），仓库还把它当冲突：标记为已解决，见 askResolved
	StepKeep                     // 当前标签里的文件只有一边有（另一边删了它）：留下它（KeepFile），或者在冲突条上删掉
	StepSkip                     // 这个提交没剩下改动，继续不了：跳过它（OngoingEmpty）
)

// OngoingStep 是仓库 r 现在该做的一步，照标签 d 看（nil 是眼前的标签）：编辑器分开时一条上的按钮说的是它自己那个标签。
func (om OpsMod) OngoingStep(r *Repo, d *docs.Doc) OngoingStep {
	if d == nil {
		d = om.a.Ed().CurrentDoc()
	}
	first := ""
	for _, ch := range r.Status.Changes {
		if ch.Kind != git.Conflict { // 冲突排在最前面
			break
		}
		switch at := onConflict(d, r, ch); {
		case at && len(d.ConflictBlocks()) > 0:
			return OngoingStep{Kind: StepNext}
		case at && ch.OneSide():
			return OngoingStep{Kind: StepKeep, Path: ch.Path}
		case at && !d.Loading:
			return OngoingStep{Kind: StepResolve, Path: ch.Path}
		case at:
			return OngoingStep{Kind: StepOpen, Path: ch.Path}
		case first == "":
			first = ch.Path
		}
	}
	switch {
	case first != "":
		return OngoingStep{Kind: StepOpen, Path: first}
	case OngoingEmpty(r):
		return OngoingStep{Kind: StepSkip}
	}
	return OngoingStep{}
}

// PrimaryStep 是 r 现在该做的那一步在标签 d（nil 是 Git 栏的横幅）上是不是主按钮：同一步只有一个黑的。眼前的标签上有就在标签上，
// 不然在横幅上。没有冲突了、提交框又开着时，框里的提交才是主按钮。
func (om OpsMod) PrimaryStep(r *Repo, d *docs.Doc) bool {
	cur := om.a.Ed().CurrentDoc()
	switch {
	case om.planFront(r):
	case cur == nil || cur.Root != r.Root:
		cur = nil
	case !om.ConflictDone(cur):
		if k := om.OngoingStep(r, cur).Kind; k != StepResolve && k != StepKeep {
			cur = nil
		}
	}
	return d == cur && (r.Status.Conflicts > 0 || !CommitShown(r))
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
		om.showConflict(r, st.Path)
	case StepNext:
		if d := om.a.Ed().CurrentDoc(); d != nil {
			om.GoToConflict(d, 1)
			om.a.Win().RequestFocus(FocusEditor)
		}
	case StepResolve:
		om.MarkResolvedPath(r, st.Path)
	case StepKeep:
		om.KeepFile(r, st.Path)
	case StepSkip:
		om.SkipOngoing(r)
	}
}

// showConflict 打开冲突的文件 rel，光标放到第一处冲突，键盘在编辑器里。状态还没重读到它的（提示上的按钮点得快）照样打开。
func (om OpsMod) showConflict(r *Repo, rel string) {
	ch := git.Change{Kind: git.Conflict, Path: rel}
	if i := slices.IndexFunc(r.Status.Changes, func(c git.Change) bool { return c.Kind == git.Conflict && c.Path == rel }); i >= 0 {
		ch = r.Status.Changes[i]
	}
	if d := om.OpenConflict(r, ch, false); d.IsFile() {
		om.a.Ed().hidePreview(d)
		d.JumpTo(docs.Jump{Conflict: true})
	}
	om.a.Win().RequestFocus(FocusEditor)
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
	if OngoingEmpty(r) { // git 一定不肯
		om.a.SayNot(i18n.T("这个提交的改动都已经在了"))
		om.a.Offer(i18n.T("跳过"), func() { om.SkipOngoing(r) })
		return
	}
	om.runStep(r, op.ContinueLabel(), nil, op.ContinueArgs())
}

// SkipOngoing 跳过停在的这个提交（git rebase --skip 之类），先用红的确认问：它的改动不会进结果。没剩下改动的（OngoingEmpty）
// 没什么可丢，不问。合并没有跳过。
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
	if OngoingEmpty(r) {
		om.runStep(r, label, func(ctx context.Context, root string) error {
			if err := check(ctx, root); err != nil {
				return err
			}
			return nothingLeft(ctx, root)
		}, args)
		return
	}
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
// 解决到一半的冲突会丢掉。它要改回去的文件里编辑器中有没保存的也丢掉，问的时候点名，中止以后照磁盘上的重读：留着的话
// 标签上还是冲突标记，存一次又写回去了。
func (om OpsMod) AbortOngoing(r *Repo) {
	op := r.Extra.Ongoing
	if op == git.NoOp {
		return
	}
	args := op.AbortArgs()
	o := &Op{Label: op.AbortLabel(), Cmd: opCmdLine(args), Args: args, Check: stillStopped(r)}
	msg := i18n.Tf("仓库会回到开始%s之前的样子，已经解决的冲突和这中间改的文件都会丢掉，不能撤销。", op.String())
	loose := om.looseEdits(r)
	if len(loose) > 0 {
		names := make([]string, len(loose))
		for i, d := range loose {
			names[i] = path.Base(d.Rel)
		}
		msg = i18n.Sentences(msg, i18n.Tf("编辑器里没保存的也会丢掉：%s。", i18n.List(names)))
	}
	branch := r.HeadName()
	if p := r.Extra.Progress; p.Branch != "" { // 变基停着时 HEAD 不在分支上
		branch = p.Branch
	}
	o.End = func(_ string, err error) Ending {
		if err != nil {
			return Ending{Err: err}
		}
		for _, d := range om.a.Ed().LiveDocs() {
			if slices.Contains(loose, d) {
				om.a.Ed().Reload(d)
			}
		}
		return Ending{Done: i18n.Tf("%s 回到了%s之前", branch, op.String())}
	}
	om.a.AskDanger(om.a.inRepo(r, i18n.Tf("中止进行到一半的%s？", op.String())), msg, i18n.T("中止"), func() { om.enqueue(r, o) })
}

// looseEdits 是中止会改回去的文件（有改动的：冲突、合进来的）里，标签上有没保存的字的。别的文件没保存的不动。
func (om OpsMod) looseEdits(r *Repo) []*docs.Doc {
	changed := r.Status.ByPath()
	var out []*docs.Doc
	for _, d := range om.a.Ed().LiveDocs() {
		if _, ok := changed[d.Rel]; ok && d.IsFile() && d.Root == r.Root && d.Copy == 0 && d.Modified() {
			out = append(out, d)
		}
	}
	return out
}

// nothingLeft 是不问就跳过之前在后台再看一眼：真的什么改动都没有。状态重读之前又改了、暂存了的，跳过会丢掉它们。
func nothingLeft(ctx context.Context, root string) error {
	out, err := git.RunCtx(ctx, root, "status", "--porcelain", "--untracked-files=no")
	if err == nil && len(out) > 0 {
		err = humanErr(i18n.T("仓库里又有改动了，没有跳过"))
	}
	return err
}

// runStep 排继续 / 跳过：变基、拣选好几个时 git 做完这一步又停在下一处，那不算失败（halted）。还停在原来那处的才是没成，
// 照常弹；git 说这个提交没有改动了就补一句用"跳过"。
func (om OpsMod) runStep(r *Repo, label string, check func(ctx context.Context, root string) error, args []string) {
	was, done := r.Extra.Progress, stepLanding(r, slices.Contains(args, "--skip"))
	o := &Op{Label: label, Cmd: opCmdLine(args), Args: args, Check: check, Halts: true}
	if r.Extra.Ongoing == git.Rebasing {
		done.rewrote = watchPushed(o)
	}
	o.End = func(out string, err error) Ending {
		h := o.Halted
		if h != nil && h.Ongoing != git.NoOp && (err == nil || strings.Contains(out, "CONFLICT (") || h.At.Head != was.Head || h.At.Step != was.Step) {
			return om.halted(r, o, true)
		}
		if err == nil {
			om.rebaseFinished(r)
			return om.landed(r, o, out, done)
		}
		return Ending{Err: skipHint(args, err)}
	}
	om.enqueue(r, o)
}

// haltOp 让 o 成为可能停在半路的命令（合并、变基到、拣选、还原、拉取）：停下了（输出里有 CONFLICT，或 git 目录里有了进行中的
// 记号）不算失败，见 halted；真失败照常弹。排队之前就停在半路的不看记号：那不是这条命令停下的。做成了说 done。
func (om OpsMod) haltOp(r *Repo, o *Op, done landing) *Op {
	idle := r.Extra.Ongoing == git.NoOp
	o.Halts, o.End = true, func(out string, err error) Ending {
		if h := o.Halted; err != nil && h != nil && (strings.Contains(out, "CONFLICT (") || idle && h.Ongoing != git.NoOp) {
			return om.halted(r, o, false)
		}
		if err != nil {
			return Ending{}
		}
		return om.landed(r, o, out, done)
	}
	return o
}

// halted 是命令 o 停在了 o.Halted 的说法：几个文件有冲突、停在第几步，带一个打开第一个冲突文件的按钮（没有冲突的是看输出）。
// again 是继续、跳过以后又停下的，不再说一遍是哪条命令。那次变基的标签就在眼前时不弹：它自己写着，按钮也在上面。
func (om OpsMod) halted(r *Repo, o *Op, again bool) Ending {
	h := o.Halted
	p, n := h.At, len(h.Conflicts)
	why := haltNote(r, p, 0, h.Empty)
	e := Ending{Quiet: om.planFront(r), Action: i18n.T("显示输出"), Do: om.a.Win().ShowOutput}
	switch {
	case n > 0 && again && p.Total > 0:
		e.Stopped = i18n.Tf("第 %d / %d 步又有冲突", p.Step, p.Total)
	case n > 0 && again:
		e.Stopped = i18n.T("下一个提交也有冲突")
	case n > 0:
		e.Stopped = i18n.Tn("%s停下了：%d 个文件有冲突", i18n.Gap(o.Label), n)
	case why != "" && again && p.Total > 0:
		e.Stopped = i18n.Tf("第 %d / %d 步：%s", p.Step, p.Total, why)
	case why != "":
		e.Stopped = i18n.Tf("%s停下了：%s", i18n.Gap(o.Label), why)
	default:
		e.Stopped = i18n.Tf("%s停下了，原因在输出里", i18n.Gap(o.Label))
	}
	switch {
	case n > 0:
		return om.openFirst(r, e, h.Conflicts)
	case h.Empty:
		e.Action, e.Do = i18n.T("跳过"), func() { om.SkipOngoing(r) }
	case p.Stop != "" && p.Stop != "exec": // edit、break：是计划里写的，没什么可看
		e.Action = ""
	}
	return e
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
