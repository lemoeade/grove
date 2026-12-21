package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是提交框的几样：修改上一次提交（amend）、↑ / ↓ 翻以前写过的提交信息，和中止进行到一半的
// 合并 / 变基。

// MaxCommitMsgs 是提交信息历史最多记几条（state.json 的 "commitMsgs"，所有仓库共用，最近的在前）。
const MaxCommitMsgs = 30

// SetAmend 勾上 / 取消提交框的"修改上一次提交"。勾上时在后台读上一次提交的信息（只读的 git log），
// 框里空着或还是勾上前那句时换成它；取消时框里还是那句就放回勾上前写的。
func (gm GitMod) SetAmend(r *Repo, on bool) {
	PanelOf(r).Amend = on
	if !on {
		if PanelOf(r).CommitMsg == PanelOf(r).amendMsg {
			PanelOf(r).CommitMsg = PanelOf(r).amendKeep
		}
		PanelOf(r).amendKeep, PanelOf(r).amendMsg, PanelOf(r).amendHead = "", "", ""
		return
	}
	PanelOf(r).amendKeep, PanelOf(r).CommitOpen = PanelOf(r).CommitMsg, true
	root := r.Root
	var head string // 后台写，跑完了回调才读
	core.Go(repoScope(gm.a, r), func(context.Context) (msg string, err error) {
		head, msg = git.LastMessage(root)
		return msg, nil
	}, func(msg string, err error) {
		if err != nil || !PanelOf(r).Amend { // err 只会是仓库移除了（scope 取消）
			return
		}
		PanelOf(r).amendHead = head
		if PanelOf(r).CommitMsg != PanelOf(r).amendKeep || msg == "" { // msg 空是还没有提交（或读不出来）：没东西可换，框里写好的留着
			return
		}
		PanelOf(r).amendMsg, PanelOf(r).CommitMsg = msg, msg
	})
}

// ShowCommit 打开侧栏的 Git、展开这个仓库段、滚到它的提交框，下一帧焦点给它（菜单里的"修改上一次提交"）。
// 提交框在段头下面（中间可能隔着横幅、工作树组头），所以把段头滚到顶上：贴顶的段头不会挡住提交框。
func (gm GitMod) ShowCommit(r *Repo) {
	gm.a.Ed().ShowSidebar(workspace.ModeGit)
	gm.a.UseRepo(r)
	if !gm.GitOpen(r) {
		PanelOf(r).Fold = FoldOpen
	}
	PanelOf(r).CommitOpen = true
	gm.a.Win().RequestFocusOn(FocusReq{To: FocusCommit, Repo: r})
	if row := slices.IndexFunc(gm.GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowRepo && cr.Repo == r }); row >= 0 {
		gm.a.Win().ListDo(ListChanges, ScrollStart, row)
	}
}

// Committing 是这个仓库有一条提交（或修改上一次提交）在跑或排队。
func Committing(r *Repo) bool {
	return r.Queued(i18n.T("提交")) || r.Queued(i18n.T("修改上一次提交"))
}

// MergeReady 是合并停在一半、冲突都标成已解决了：没有已暂存的改动也能提交（比如冲突都用了我的，
// git add 之后和 HEAD 一样）。拣选、变基没有这一说，git commit 会说没有可提交的。
func MergeReady(r *Repo) bool {
	return !PanelOf(r).Amend && r.Extra.Ongoing == git.Merging && r.Status.Conflicts == 0
}

// CommitsAll 是这次提交要先把所有改动暂存（git add -A，含未跟踪的文件）：什么都没暂存、工作区有改动、
// 没有冲突，也不是合并、变基停在一半（那时候暂存什么要用户自己定）。按钮上写着"提交全部 N 个文件"。
func CommitsAll(r *Repo) bool {
	return !PanelOf(r).Amend && r.Status.Staged == 0 && r.Status.Count > 0 && r.Status.Conflicts == 0 && r.Extra.Ongoing == git.NoOp
}

// Commit 提交这个仓库已暂存的改动（git commit -m），勾着"修改上一次提交"时加 --amend；什么都没暂存时
// 先暂存全部（CommitsAll）。上一次提交已经推送过的先问一声。成功后信息记进提交信息历史；开着自动推送时接着推送。
func (gm GitMod) Commit(r *Repo) { gm.commit(r, gm.a.W.Shared.Settings.AutoPush) }

// CommitPush 是提交框 ▾ 菜单里的"提交并推送"：不看自动推送的设置，提交成功后推送。
func (gm GitMod) CommitPush(r *Repo) {
	if gm.a.Ops().Blocked(CommitPushWhy(r)) {
		return
	}
	gm.commit(r, true)
}

// commit 提交 r 里已暂存的（什么都没暂存时先暂存全部），push 为成功后推送；修改推送过的提交先问。
func (gm GitMod) commit(r *Repo, push bool) {
	p := PanelOf(r)
	msg, amend, all := strings.TrimSpace(p.CommitMsg), p.Amend, CommitsAll(r)
	label := i18n.T("提交")
	if amend {
		label = i18n.T("修改上一次提交")
	}
	if gm.commitRefused(r, label, msg, all) {
		return
	}
	args := gm.a.Prefs().commitArgs(msg)
	var check func(context.Context, string) error
	if amend { // 排在前面的命令（拉取、合并）或终端挪了 HEAD 就不跑：改写的会是另一个提交
		head := r.Extra.Head
		args = append(args, "--amend")
		check = func(ctx context.Context, root string) error { return verifyHead(ctx, root, head, headMoved()) }
	}
	run := func() {
		late := &lateEdits{}
		o := &Op{Label: label, Cmd: opCmdLine(args), Args: args, Check: late.before(check), Rest: late.after}
		o.End = func(string, error) Ending { return Ending{Done: doneAlso(label, late.note())} }
		o.Then = func(string) {
			gm.committed(r, msg, amend)
			if push && !amend {
				gm.a.Ops().pushNow(r, late.note()) // 刚提交完状态还没刷新，领先数是旧的：不查 PushWhy
			}
		}
		gm.a.Ops().enqueue(r, o)
	}
	switch {
	case all: // 暂存失败就不提交（then 只在成功后跑）
		gm.a.Ops().runChecked(r, i18n.T("暂存全部"), noNewConflicts(r), func(string) { run() }, addAll(r)...)
	case amend && r.Extra.HeadPushed():
		gm.a.AskDanger(gm.a.inRepo(r, i18n.T("修改已经推送过的提交？")),
			i18n.Tf("上一次提交 %s 已经在远程分支里了。修改后它会变成新的提交，要强推才能推上去，已经拉过它的人那边会对不上。",
				git.Short(r.Extra.Head)), i18n.T("修改"), run)
	default:
		run()
	}
}

// lateEdits 找出提交跑着的时候又改了、没进这次提交的文件：提交前的钩子把文件重新排版却没有 git add，提交成功了，
// 里面是排版前的样子，只说"提交完成"谁也不知道。只比前后没暂存的文件，是不是钩子改的不猜。
// before、after 在后台先后跑，note 在这之后的主线程上读。
type lateEdits struct {
	had  []string
	read bool
	n    int
}

// before 是提交前的检查：先跑 check（可以没有），过了再记下已经有没暂存的改动的文件。
func (l *lateEdits) before(check func(context.Context, string) error) func(context.Context, string) error {
	return func(ctx context.Context, root string) error {
		if check != nil {
			if err := check(ctx, root); err != nil {
				return err
			}
		}
		had, err := git.UnstagedPaths(ctx, root)
		l.had, l.read = had, err == nil
		return nil
	}
}

// after 在提交成功之后数多出来的；没有接着要跑的命令。读不出来就不说，提交已经成功了。
func (l *lateEdits) after(ctx context.Context, root string) ([]string, error) {
	if now, err := git.UnstagedPaths(ctx, root); err == nil && l.read {
		had := make(map[string]bool, len(l.had))
		for _, p := range l.had {
			had[p] = true
		}
		for _, p := range now {
			if !had[p] {
				l.n++
			}
		}
	}
	return nil, nil
}

// note 是跟在"提交完成"后面说的，没有这样的文件是 ""。
func (l *lateEdits) note() string {
	if l.n == 0 {
		return ""
	}
	return i18n.Tn("%d 个文件在提交时又改了，没进这次提交", l.n)
}

// commitRefused 是现在不能提交（说了原因）。
func (gm GitMod) commitRefused(r *Repo, label, msg string, all bool) bool {
	p := PanelOf(r)
	switch {
	case Committing(r):
		gm.a.SayNot(i18n.Tf("%s已经在队列里", label))
	case msg == "":
		gm.a.SayNot(i18n.T("先写一句提交信息"))
	case p.Amend && r.Extra.Head == "":
		gm.a.SayNot(i18n.T("还没有提交，没有可以修改的"))
	case !p.Amend && r.Status.Staged == 0 && !MergeReady(r) && !all:
		gm.a.SayNot(i18n.T("没有已暂存的改动；先把要提交的文件暂存"))
	case p.Amend && p.amendHead != "" && p.amendHead != r.Extra.Head: // 勾上之后又有了新的提交：框里的信息不是它的
		gm.SetAmend(r, false)
		gm.a.SayNot(headMoved())
	// 前面排着的可能是暂存，刚跑完的暂存状态也还没读回来：等一下，不然把别的文件一起提交了
	case all && (r.Running() != nil || len(r.Ops.Queue) > 0):
		gm.a.SayNot(i18n.T("有 git 命令在跑"))
	case all && r.Loading:
		gm.a.SayNot(i18n.T("正在读状态，稍后再提交"))
	default:
		return false
	}
	return true
}

// committed 在提交成功后收拾提交框：信息记进历史、框清空、"修改上一次提交"取消。
func (gm GitMod) committed(r *Repo, msg string, amend bool) {
	gm.noteCommitMsg(msg)
	p := PanelOf(r)
	if strings.TrimSpace(p.CommitMsg) == msg { // 提交跑着（钩子慢）的时候在框里写了别的就留着
		p.CommitMsg, p.CommitOpen = "", false
	}
	p.msgPos = 0
	if amend {
		p.Amend, p.amendKeep, p.amendMsg, p.amendHead = false, "", "", ""
	}
}

// noteCommitMsg 把刚提交成功的信息记到提交信息历史最前面（去重，最多 MaxCommitMsgs 条）。
func (gm GitMod) noteCommitMsg(msg string) {
	msgs := slices.DeleteFunc(slices.Clone(gm.a.W.Shared.CommitMsgs), func(m string) bool { return m == msg })
	gm.a.W.Shared.CommitMsgs = append([]string{msg}, msgs[:min(len(msgs), MaxCommitMsgs-1)]...)
	gm.a.MarkDirty()
}

// StepCommitMsg 是提交框里按 ↑（dir 1，更早的）/ ↓（dir -1，更近的）翻到的信息：框里空着、或还是
// 上次翻到的那条时才翻（写了别的就不动，↑ ↓ 照常移光标）。翻过最近那条再按 ↓ 回到空。
// text 是框里现在的字；ok 为假时不翻。
func (gm GitMod) StepCommitMsg(r *Repo, text string, dir int) (msg string, ok bool) {
	hist := gm.a.W.Shared.CommitMsgs
	browsing := PanelOf(r).msgPos > 0 && PanelOf(r).msgPos <= len(hist) && text == hist[PanelOf(r).msgPos-1]
	if !browsing && (text != "" || dir < 0) {
		return "", false
	}
	if !browsing {
		PanelOf(r).msgPos = 0
	}
	next := PanelOf(r).msgPos + dir
	if next > len(hist) || next < 0 {
		return "", false
	}
	PanelOf(r).msgPos = next
	if next == 0 {
		return "", true
	}
	return hist[next-1], true
}

// CommitMsgInput 是仓库 r 的提交信息框里的字。
func (gm GitMod) CommitMsgInput(r *Repo) *string { return &PanelOf(r).CommitMsg }

// refillCommit 把撤销掉的提交的信息放回提交框；框里有字时不覆盖，放进提交信息历史。
func (gm GitMod) refillCommit(r *Repo, msg string) {
	if msg == "" {
		return
	}
	if PanelOf(r).Amend {
		gm.SetAmend(r, false)
	}
	PanelOf(r).CommitOpen = true
	if strings.TrimSpace(PanelOf(r).CommitMsg) == "" {
		PanelOf(r).CommitMsg = msg
		return
	}
	gm.noteCommitMsg(msg)
	gm.a.Say(i18n.T("信息已复制到提交信息历史（↑）"))
}

// CommitWhy 是提交框里的提交按钮不能点的原因，能点是 ""。灰着时写在按钮左边和悬停提示里。
// 什么都没暂存时按钮是"提交全部"（CommitsAll），能不能点看工作区。
func CommitWhy(r *Repo) string {
	st := r.Status
	switch {
	case Committing(r):
		return i18n.T("正在提交")
	case !PanelOf(r).hasMessage():
		return i18n.T("还没写提交信息")
	case st.Staged > 0 || PanelOf(r).amending() && r.Extra.Head != "" || MergeReady(r):
		return ""
	case st.Count == 0:
		return i18n.T("没有可提交的改动")
	case st.Conflicts > 0:
		return i18n.T("有冲突的文件，先解决")
	case !CommitsAll(r):
		return i18n.T("没有已暂存的改动")
	case r.Running() != nil || len(r.Ops.Queue) > 0:
		return i18n.T("有 git 命令在跑")
	}
	return ""
}

// CommitPushWhy 是"提交并推送"不能做的原因：先是不能提交的（CommitWhy），再是提交完推不上去的：
// 修改提交要强推、HEAD 不在分支上、没有地方推、已经落后（领先数要等提交完才算，不看）。
func CommitPushWhy(r *Repo) string {
	if why := CommitWhy(r); why != "" {
		return why
	}
	if why := busyWhy(r); why != "" {
		return why
	}
	if PanelOf(r).amending() {
		return i18n.T("修改后的提交要强推")
	}
	if _, ok := CurrentBranch(r); !ok {
		return i18n.T("HEAD 不在分支上")
	}
	if Upstream(r) == "" && !HasRemote(r, "origin") {
		return i18n.T("没有上游，也没有 origin")
	}
	if n := r.Status.Behind; n > 0 {
		return i18n.Tf("落后 %s，先拉取", strconv.Itoa(n))
	}
	return ""
}
