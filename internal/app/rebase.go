package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 这个文件是交互式变基向导：右栏历史里右键一个提交"从这里开始交互式变基…"，从 HEAD 到它的提交开成一个标签，
// 排顺序、选每一条做什么（pick / reword / squash / fixup / drop / edit）、改信息，点"开始变基"先问一次再跑。
// 全程不开编辑器：todo 写进临时文件、GIT_SEQUENCE_EDITOR 换成 cp 它；改信息（reword、squash 合在一起的）
// 写成 pick / fixup 加一行 exec git commit --amend -F <信息文件>。停下来（冲突、edit、exec 失败）交给 Git 栏的横幅。

// RebaseLimit 是一次最多变基几个提交。
const RebaseLimit = 100

// RebaseTitle 是向导标签的名字。
func RebaseTitle(r *Repo, n int) string {
	return i18n.Tn("交互式变基 · %s · %d 个提交", r.Name, n)
}

// OpenRebase 开交互式变基向导：从 HEAD 到 cm 的提交排成计划（最老的在上面，全是 pick），开成一个标签、键盘给它。
// 什么都不跑，直到点"开始变基"。这个仓库已经开着向导的：没开始的换成新的范围，跑着 / 停着的只切过去。
func (om OpsMod) OpenRebase(r *Repo, cm git.Commit) {
	commits, why := om.a.Hist().RebaseRange(r, cm)
	if why != "" {
		om.a.SayNot(why)
		return
	}
	plan := &docs.RebasePlan{Head: r.Extra.Head}
	if len(cm.Parents) > 0 {
		plan.Base = cm.Parents[0]
	}
	for i := range commits {
		c := commits[len(commits)-1-i]
		// Extra 只列最新的 git.MaxUnpushed 个没推送的，这里准：范围是从 HEAD 起一条线、最多 RebaseLimit 个，
		// --date-order 下最先列的就是它们
		plan.Steps = append(plan.Steps, docs.RebaseStep{Commit: c, Pushed: r.Extra.Pushed(c.Hash), Orig: i})
	}
	d := docs.NewRebase(r.Root, RebaseTitle(r, len(commits)), plan)
	if old := om.a.Ed().reuse(d.Key(), true); old != nil {
		if p := old.Rebase; p.Running || p.Stopped {
			om.a.SayNot(i18n.T("这个仓库的变基还没结束"))
			om.a.Win().RequestFocus(FocusEditor)
			return
		}
		om.dropRebaseFiles(old.Rebase)
		old.Rebase, old.Title = plan, d.Title
		d = old
	} else {
		om.a.Ed().addDoc(d, true)
	}
	plan.Defaults()
	om.a.Win().RequestFocus(FocusEditor)
}

// canRebaseHere 是命令"交互式变基…"能不能用。
func canRebaseHere(a *App) bool {
	r, cm, ok := a.Hist().RebaseCommit()
	if !ok {
		return false
	}
	return a.Ops().RebaseWhy(r, cm) == ""
}

// RebaseHere 是命令"交互式变基…"：对右栏历史里选中的提交开向导。
func (om OpsMod) RebaseHere() {
	if r, cm, ok := om.a.Hist().RebaseCommit(); ok {
		om.OpenRebase(r, cm)
		return
	}
	om.a.SayNot(i18n.T("先在右栏的历史里选一个提交"))
}

// RebaseResult 是做完以后剩几个提交（drop、squash、fixup 都不算）。
func RebaseResult(p *docs.RebasePlan) int {
	n := 0
	for _, s := range p.Steps {
		if s.Action != docs.RebaseDrop && !s.Action.Melds() {
			n++
		}
	}
	return n
}

// RebasePushed 是计划里推送过的提交有几个（做完都得强制推送）。
func RebasePushed(p *docs.RebasePlan) int {
	n := 0
	for _, s := range p.Steps {
		if s.Pushed {
			n++
		}
	}
	return n
}

// RebaseCounts 是动作的摘要，如"pick 3、squash 1、drop 1"（输出栏那一行）。
func RebaseCounts(p *docs.RebasePlan) string {
	var parts []string
	for _, x := range docs.RebaseActions {
		n := 0
		for _, s := range p.Steps {
			if s.Action == x {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", x, n))
		}
	}
	return i18n.List(parts)
}

// CanMeld 是第 i 步能不能设成 squash / fixup：前面得有一条留下来的（不是 drop）。
func CanMeld(p *docs.RebasePlan, i int) bool {
	for j := i - 1; j >= 0; j-- {
		if p.Steps[j].Action != docs.RebaseDrop {
			return true
		}
	}
	return false
}

// RebaseProblem 是"开始变基"为什么灰着；能开始为空。
func RebaseProblem(p *docs.RebasePlan) string {
	if p.Running || p.Stopped {
		return i18n.T("这次变基已经开始了")
	}
	for i, s := range p.Steps {
		if s.Action.Melds() && !CanMeld(p, i) {
			return i18n.Tf("第 %d 行前面没有能并入的提交", i+1)
		}
		if s.Action.HasMsg() && strings.TrimSpace(s.Msg) == "" {
			return i18n.Tf("第 %d 行的提交信息是空的", i+1)
		}
	}
	if !p.Changed() {
		return i18n.T("还没改什么")
	}
	return ""
}

// SetRebaseAction 把第 i 步设成 x（第一条之类前面没有能并入的，不能 squash / fixup）。
func (om OpsMod) SetRebaseAction(p *docs.RebasePlan, i int, x docs.RebaseAction) {
	if p.Running || p.Stopped || i < 0 || i >= len(p.Steps) {
		return
	}
	if x.Melds() && !CanMeld(p, i) {
		om.a.SayNot(i18n.T("前面没有能并入的提交"))
		return
	}
	s := &p.Steps[i]
	if s.Action != x {
		s.Action, s.Msg, s.Def, s.Edited = x, "", "", false
	}
	p.Sel = i
	p.Defaults()
}

// MoveRebaseStep 把第 i 步挪 by 格（-1 往上一格）。
func (om OpsMod) MoveRebaseStep(p *docs.RebasePlan, i, by int) {
	if p.Running || p.Stopped {
		return
	}
	if p.Move(i, by) {
		p.Defaults()
	}
}

// ResetRebase 把计划换回开的时候（全是 pick、原来的顺序）。
func (om OpsMod) ResetRebase(p *docs.RebasePlan) {
	if p.Running || p.Stopped {
		return
	}
	p.Reset()
	p.Defaults()
}

// shellQuote 用单引号包起来给 sh（GIT_SEQUENCE_EDITOR、todo 里的 exec 行），里面的单引号写成：结束引号、反斜杠转义的单引号、再开引号。
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// RebaseTodo 把计划写成 git rebase -i 的 todo。msgFile(text) 把一段信息写进文件、返回路径：
// reword 写成 pick 加 exec commit --amend -F；squash 写成 fixup，这一组（留下的那条和并进来的）最后一条之后
// exec commit --amend -F 合在一起的信息；信息和原来一样的不加 exec。
func RebaseTodo(p *docs.RebasePlan, msgFile func(text string) (string, error)) (string, error) {
	p.Defaults()
	var b strings.Builder
	amend := func(msg string) error {
		path, err := msgFile(msg)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "exec git -c core.editor=true commit --amend -q -F %s\n", shellQuote(path))
		return nil
	}
	// 一组：一条留下来的（pick / reword / edit）和后面并进来的（squash / fixup，中间的 drop 不算）
	msg, changed := "", false
	flush := func() error {
		if changed {
			if err := amend(msg); err != nil {
				return err
			}
		}
		msg, changed = "", false
		return nil
	}
	for _, s := range p.Steps {
		h := s.Commit.Hash
		switch s.Action {
		case docs.RebaseDrop:
			fmt.Fprintf(&b, "drop %s\n", h)
			continue
		case docs.RebaseSquash, docs.RebaseFixup:
			fmt.Fprintf(&b, "fixup %s\n", h)
			if s.Action == docs.RebaseSquash {
				msg, changed = s.Msg, true
			}
			continue
		}
		if err := flush(); err != nil {
			return "", err
		}
		switch s.Action {
		case docs.RebaseEdit:
			fmt.Fprintf(&b, "edit %s\n", h)
		default:
			fmt.Fprintf(&b, "pick %s\n", h)
		}
		if s.Action == docs.RebaseReword && s.Msg != docs.Message(s.Commit) {
			msg, changed = s.Msg, true
		}
	}
	if err := flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

// writeRebaseFiles 把 todo 和信息写进临时文件（workbench-rebase-*），返回 todo 的路径和写了的全部文件。
func writeRebaseFiles(p *docs.RebasePlan) (todo string, files []string, err error) {
	write := func(pattern, text string) (string, error) {
		f, err := os.CreateTemp("", pattern)
		if err != nil {
			return "", err
		}
		files = append(files, f.Name())
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return f.Name(), err
	}
	text, err := RebaseTodo(p, func(msg string) (string, error) {
		return write("workbench-rebase-*.msg", strings.TrimRight(msg, "\n")+"\n")
	})
	if err == nil {
		todo, err = write("workbench-rebase-*.todo", text)
	}
	if err != nil {
		removeFiles(files)
		return "", nil, err
	}
	return todo, files, nil
}

func removeFiles(files []string) {
	for _, f := range files {
		_ = os.Remove(f)
	}
}

// rebaseClosed 是标签 d 关了：变基标签的变基没在跑、没停着的，删掉计划写过的临时文件；还停着的留到结束（后面的 exec 还要读）。
func (om OpsMod) rebaseClosed(d *docs.Doc) {
	if p := d.Rebase; p != nil && !p.Running && !p.Stopped {
		om.dropRebaseFiles(p)
	}
}

// RebaseSummary 是变基标签 d 的动作摘要（状态栏），见 RebaseCounts；不是变基标签为空。
func RebaseSummary(d *docs.Doc) string {
	if d.Rebase == nil {
		return ""
	}
	return RebaseCounts(d.Rebase)
}

// dropRebaseFiles 删掉计划写过的临时文件。
func (om OpsMod) dropRebaseFiles(p *docs.RebasePlan) {
	removeFiles(p.Files)
	p.Files = nil
}

// planLanding 是交互式变基做完了说的：几个提交变成了几个。
func planLanding(p *docs.RebasePlan) landing {
	return landing{said: i18n.Tn("变基完成：%d 个提交 → %d 个", len(p.Steps), RebaseResult(p))}
}

// StartWhy 是变基标签 d 现在不能开始的原因，能开始是空的：先看仓库（有冲突、有进行中的操作、还有命令没跑完、HEAD 挪了），
// 再看计划自己（RebaseProblem）。标签底下那一栏写着它，"开始变基"跟着灰。
func (om OpsMod) StartWhy(d *docs.Doc) string {
	r, p := om.a.RepoFor(d.Root), d.Rebase
	if r == nil || p == nil {
		return ""
	}
	switch {
	case p.Running || p.Stopped:
	case r.Status.Conflicts > 0: // 应用贮藏留下的冲突没有进行中的操作，git 一样不肯
		return i18n.T("有没解决的冲突，现在不能变基")
	case r.Extra.Ongoing != git.NoOp:
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	case r.Ops.Pending(): // 排着的命令（提交、拉取……）会挪 HEAD，计划就对不上了：等它们跑完
		return i18n.T("等仓库里的 git 命令跑完再变基")
	case r.Extra.Head != p.Head:
		return i18n.T("仓库的 HEAD 变了，从历史里重新开一次向导")
	}
	return RebaseProblem(p)
}

// PushedNote 是改写 n 个推送过的提交以后要做什么（变基标签的底栏和几个确认框）。
func PushedNote(n int) string { return i18n.Tn("其中 %d 个推送过，做完要强制推送", n) }

// StashNote 是变基（--autostash）会先拿没提交的改动怎么办；仓库里没有改动是空的。
func StashNote(r *Repo) string {
	if r.Status.Staged+r.Status.Unstaged == 0 {
		return ""
	}
	return i18n.T("没提交的改动先自动贮藏，做完再放回")
}

// StartRebase 是向导上的"开始变基"：先问一次（历史会重写、推送过的要强制推送、停下时能怎么办），确认后跑。
func (om OpsMod) StartRebase(d *docs.Doc) {
	r, p := om.a.RepoFor(d.Root), d.Rebase
	if r == nil || p == nil {
		return
	}
	p.Defaults()
	if why := om.StartWhy(d); why != "" {
		om.a.SayNot(why)
		return
	}
	n := len(p.Steps)
	msg := i18n.Tn("这 %d 个提交会换成新的 %d 个（新的哈希）。", n, RebaseResult(p))
	ask := om.a.Ask
	if k := RebasePushed(p); k > 0 { // 改写推送过的提交：红的确认（和修改、撤销推送过的提交一样）
		msg = i18n.Sentences(msg, PushedNote(k))
		ask = om.a.AskDanger
	}
	msg = i18n.Sentences(msg, StashNote(r), i18n.T("有冲突或停在 edit 时会停下来，可以继续、跳过或中止"))
	ask(om.a.inRepo(r, i18n.Tn("改写 %d 个提交？", n)), msg, i18n.T("开始变基"), func() { om.runRebase(r, d) })
}

// repoRebase 是交互式变基在仓库上记的（挂件，rebaseOf 取）。
type repoRebase struct {
	plan     *docs.RebasePlan // 正在跑或停着的那次变基的计划，nil 为没有
	finished bool             // 停下以后是这里的"继续"或"跳过"把它做完的
}

func rebaseExtKey() repo.ExtKey[repoRebase] { return repo.ExtKey[repoRebase]{Name: "app.rebase"} }

func rebaseOf(r *Repo) *repoRebase { return repo.Ext(r, rebaseExtKey()) }

// runRebase 写好 todo、排进仓库的队列：git rebase -i --autostash <Base>（根提交是 --root）。
func (om OpsMod) runRebase(r *Repo, d *docs.Doc) {
	p := d.Rebase
	todo, files, err := writeRebaseFiles(p)
	if err != nil {
		om.a.Fail(i18n.T("写变基的计划失败"), err)
		return
	}
	args, from := []string{"rebase", "-i", "--autostash"}, "--root"
	if p.Base != "" {
		args, from = append(args, p.Base), git.Short(p.Base)
	} else {
		args = append(args, "--root")
	}
	n, done := len(p.Steps), planLanding(p)
	label := i18n.T("交互式变基")
	o := &Op{Label: label, Cmd: i18n.Tn("$ git rebase -i %s（%d 个提交：%s）", from, n, RebaseCounts(p)), Args: args, Halts: true,
		Env: []string{"GIT_SEQUENCE_EDITOR=cp " + shellQuote(todo)}, Check: rebaseCheck(p.Head)}
	done.rewrote = watchPushed(o)
	p.Files, p.Running, p.Stopped = files, true, false
	*rebaseOf(r) = repoRebase{plan: p}
	o.End = func(out string, err error) Ending {
		p.Running = false
		if h := o.Halted; h != nil && h.Ongoing == git.Rebasing { // 冲突、edit、exec 失败：横幅和标签上的条接手，临时文件留到变基结束（后面的 exec 还要读）
			p.Stopped = true
			return om.halted(r, o, false)
		}
		rebaseOf(r).plan = nil
		om.dropRebaseFiles(p)
		if err != nil {
			return Ending{}
		}
		return om.landed(r, o, out, done)
	}
	o.Then = func(string) { om.closePlan(p) }
	om.enqueue(r, o)
}

// rebaseCheck 是排到变基、跑之前（后台）核对 HEAD 还是向导打开时的 head、也没有进行中的操作：问的时候到排到它之间
// 终端里提交、拉取、别处开始变基都会让计划对不上，GIT_SEQUENCE_EDITOR=cp 会把旧计划原样盖上去（新提交就丢了）。
func rebaseCheck(head string) func(ctx context.Context, root string) error {
	return func(ctx context.Context, root string) error {
		if err := verifyHead(ctx, root, head, i18n.T("仓库的 HEAD 变了，从历史里重新开一次向导")); err != nil {
			return err
		}
		dir, _, err := git.GitDirsCtx(ctx, root)
		if err == nil && git.ReadOngoing(dir) != git.NoOp {
			err = humanErr(i18n.T("有进行中的操作"))
		}
		return err
	}
}

// followRebase 在状态重读后跟上仓库：停下的变基不再进行了（在标签、横幅或终端里继续完了，或者中止了），删掉临时文件。
// 做完的把标签关掉；HEAD 回到了开始之前的是中止了，标签变回能改的计划，改一改再来。向导早关了也一样，计划记在 rebaseOf(r) 上。
func (om OpsMod) followRebase(r *Repo) {
	st := rebaseOf(r)
	p := st.plan
	if p == nil || p.Running || r.Extra.Ongoing == git.Rebasing {
		return
	}
	if dir := r.Extra.GitDir; dir == "" || git.ReadOngoing(dir) == git.Rebasing { // 读之前就开始的那次重读可能是旧的：再看一眼
		return
	}
	finished := st.finished
	*st = repoRebase{}
	om.dropRebaseFiles(p)
	if finished { // 停在 edit、什么都没改就继续完的，HEAD 也还是原来的
		om.closePlan(p)
		return
	}
	core.Go(repoScope(om.a, r), func(ctx context.Context) (bool, error) { // 刚才那次重读里的 HEAD 可能是停着时读的
		err := verifyHead(ctx, r.Root, p.Head, "")
		return err == nil || errors.Is(err, git.ErrCanceled), nil
	}, func(back bool, _ error) {
		if p.Stopped = false; !back {
			om.closePlan(p)
		}
	})
}

// rebaseFinished 记下停着的变基是这里的继续、跳过做完的，followRebase 要看。
func (om OpsMod) rebaseFinished(r *Repo) {
	if st := rebaseOf(r); st.plan != nil {
		st.finished = true
	}
}

// closePlan 关掉计划 p 的标签（还开着的话）：它做完了，HEAD 已经是新的，留着什么也做不了。
func (om OpsMod) closePlan(p *docs.RebasePlan) {
	p.Stopped = false
	for _, g := range om.a.Ed().Groups() {
		ds, _ := om.a.Ed().GroupDocs(g)
		if i := slices.IndexFunc(ds, func(d *docs.Doc) bool { return d.Rebase == p }); i >= 0 {
			om.a.Ed().RemoveDoc(ds[i])
			return
		}
	}
}

// RebaseAt 是停着的变基停在计划的第几步（从 0 起），没停着或对不上是 -1。
func RebaseAt(r *Repo, p *docs.RebasePlan) int {
	at := r.Extra.Progress
	if !p.Stopped || r.Extra.Ongoing != git.Rebasing {
		return -1
	}
	if at.Stop != "exec" { // 停在改信息的那一行时 git 记的不是哪个提交
		if i := slices.IndexFunc(p.Steps, func(s docs.RebaseStep) bool { return s.Commit.Hash == at.Head }); i >= 0 {
			return i
		}
	}
	if at.Step < 1 || at.Step > len(p.Steps) {
		return -1
	}
	return at.Step - 1 // 计划的一步在 todo 里正好是一个提交（RebaseTodo），改信息的 exec 不算
}

// planFront 是仓库 r 在跑或停着的那次变基的标签就在眼前。
func (om OpsMod) planFront(r *Repo) bool {
	d := om.a.Ed().CurrentDoc()
	return d != nil && d.Rebase != nil && d.Rebase == rebaseOf(r).plan
}
