package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 这个文件是 Git 日常操作：分支下拉的"合并到当前分支 / 把当前分支变基到"，历史右键的拣选 / 还原 / 重置，
// 撤销上次提交、强制推送、同步。都排进仓库的队列；合并、变基、拣选、还原停在冲突上的交给 Git 栏的横幅
// （ongoing.go 的继续 / 跳过 / 中止），不另做界面。

// CurrentBranch 是检出着的本地分支；HEAD 分离、还没有提交时 ok 为假。
func CurrentBranch(r *Repo) (b git.Branch, ok bool) {
	for _, b := range r.Branches {
		if b.Current && !b.Remote {
			return b, true
		}
	}
	return git.Branch{}, false
}

// branchRev 是合并、变基时交给 git 的分支 b：有同名的标签（远程分支还有同名的本地分支）时，短名字 git 先认成那个，
// 会合并、变基到别的提交上，得写成 heads/b、remotes/b。平时用短名字：它会写进合并提交的信息和冲突标记。
func branchRev(r *Repo, b git.Branch) string {
	taken := slices.ContainsFunc(r.Branches, func(x git.Branch) bool { return x.Name == b.Name && (x.Tagged || b.Remote && !x.Remote) })
	switch {
	case !taken:
		return b.Name
	case b.Remote:
		return "remotes/" + b.Name
	}
	return "heads/" + b.Name
}

// Merge 把分支 b 合并进当前分支（git merge b），不问：停在冲突上有横幅，合并的方式照用户的 git 配置。
func (om OpsMod) Merge(r *Repo, b git.Branch) {
	if om.Blocked(MergeWhy(r, b)) {
		return
	}
	rev := branchRev(r, b)
	om.stopOp(r, i18n.Tf("合并 %s", b.Name), keepsIgnored("HEAD..."+rev), "merge", "--end-of-options", rev)
}

// RebaseOnto 把当前分支变基到 b 上（git rebase --autostash b）。先在后台数当前分支上有几个提交会重写、
// 其中几个推送过，再问；没有未提交的改动也带着 --autostash（有的话 git 先贮藏、做完放回）。
func (om OpsMod) RebaseOnto(r *Repo, b git.Branch) {
	cur, ok := CurrentBranch(r)
	if om.Blocked(RebaseOntoWhy(r, b)) || !ok {
		return
	}
	root, onto := r.Root, branchRev(r, b)
	core.Go(repoScope(om.a, r), func(ctx context.Context) (revCounts, error) {
		n, pushed, err := git.RangeCount(ctx, root, onto)
		behind := 0
		if err == nil {
			behind, err = git.Count(ctx, root, "HEAD.."+onto)
		}
		return revCounts{n: n, pushed: pushed, behind: behind}, err
	}, func(c revCounts, err error) {
		n, pushed, behind := c.n, c.pushed, c.behind
		if r.Gone() {
			return
		}
		if err != nil {
			om.a.Fail(i18n.T("数提交失败"), err)
			return
		}
		if behind == 0 { // 目标已经在当前分支里了：git 什么也不会做，不问
			om.a.SayNot(i18n.Tf("%s 已经在 %s 上面了，不用变基", cur.Name, b.Name))
			return
		}
		var msg string
		ask := om.a.Ask
		if n == 0 {
			msg = i18n.Tf("当前分支没有 %s 上没有的提交，会直接快进过去。", b.Name)
		} else {
			msg = i18n.Tn("当前分支的 %d 个提交会重写。", n)
			if pushed > 0 { // 改写推送过的提交：红的确认
				msg += i18n.Tn("其中 %d 个已经推送过，做完要强制推送（Git 菜单 → 强制推送）。", pushed)
				ask = om.a.AskDanger
			}
		}
		msg += i18n.T("有未提交的改动会先自动贮藏、做完再放回（--autostash）。")
		label := i18n.Tf("变基到 %s", b.Name)
		ask(om.a.inRepo(r, i18n.Tf("把 %s 变基到 %s？", cur.Name, b.Name)), msg, i18n.T("开始变基"), func() {
			om.stopOp(r, label, keepsIgnored("HEAD..."+onto), "rebase", "--autostash", "--end-of-options", onto)
		})
	})
}

// CherryPick 把这个提交的改动拣到当前分支上（git cherry-pick），不问。
func (om OpsMod) CherryPick(r *Repo, cm git.Commit) {
	if om.Blocked(PickWhy(r, cm)) {
		return
	}
	om.stopOp(r, i18n.Tf("拣选 %s", cm.Short), keepsIgnored(cm.Hash+"^.."+cm.Hash), "cherry-pick", "--end-of-options", cm.Hash)
}

// Revert 生成一个把这个提交的改动反过来的新提交（git revert --no-edit），先问。
func (om OpsMod) Revert(r *Repo, cm git.Commit) {
	if om.Blocked(RevertWhy(r, cm)) {
		return
	}
	om.a.Ask(om.a.inRepo(r, i18n.Tf("还原 %s？", cm.Short)), i18n.Tf("会生成一个新的提交把 %s 的改动反过来（“%s”）。", cm.Short, cm.Subject),
		i18n.T("还原提交"), func() {
			om.stopOp(r, i18n.Tf("还原 %s", cm.Short), keepsIgnored(cm.Hash+".."+cm.Hash+"^"), "revert", "--no-edit", "--end-of-options", cm.Hash)
		})
}

// ResetMode 是重置的三档。
type ResetMode int

const (
	ResetSoft  ResetMode = iota // 保留暂存：退掉的提交的改动都在暂存区里
	ResetMixed                  // 保留改动：在工作区里，没暂存
	ResetHard                   // 丢掉改动：工作区和暂存区都回到那个提交
)

// Flag 是 git reset 的参数。
func (m ResetMode) Flag() string { return [...]string{"--soft", "--mixed", "--hard"}[m] }

// Label 是菜单里的名字。
func (m ResetMode) Label() string {
	return i18n.T([...]string{"软（保留暂存）", "混合（保留改动）", "硬（丢掉改动）…"}[m])
}

// ask 是问话的标题：菜单名带括号，套进标题会括号套括号，所以三档各一句。
func (m ResetMode) ask(short string) string {
	return i18n.Tf([...]string{"软重置到 %s？", "混合重置到 %s？", "硬重置到 %s？"}[m], short)
}

// ResetTo 把 HEAD（和当前分支）重置到这个提交，三档都先问：先在后台数 HEAD 上会离开的提交和其中推送过的，
// 硬重置再加上工作区里会丢的改动（已跟踪的文件；未跟踪的 git reset --hard 不动，除非那个提交里有同名的：会盖掉）。
func (om OpsMod) ResetTo(r *Repo, cm git.Commit, mode ResetMode) {
	if om.Blocked(ResetWhy(r, cm)) {
		return
	}
	root, head := r.Root, r.Extra.Head
	core.Go(repoScope(om.a, r), func(ctx context.Context) (revCounts, error) {
		n, pushed, err := git.RangeCount(ctx, root, cm.Hash)
		c := revCounts{n: n, pushed: pushed}
		if err == nil && mode == ResetHard {
			c.over, err = git.ResetOverwrites(ctx, root, cm.Hash)
		}
		return c, err
	}, func(c revCounts, err error) {
		if r.Gone() {
			return
		}
		if err != nil {
			om.a.Fail(i18n.T("数提交失败"), err)
			return
		}
		label := i18n.Tf("重置到 %s", cm.Short)
		ask, button := om.a.Ask, i18n.T("重置")
		if mode == ResetHard {
			ask, button = om.a.AskDanger, i18n.T("重置并丢弃改动")
		}
		asked := r.Status
		check := func(ctx context.Context, root string) error { // 问的时候说了会离开几个提交、丢几处改动：后来又多了的不能跟着没
			if err := verifyHead(ctx, root, head, headMoved()); err != nil || mode != ResetHard {
				return err
			}
			return noNewChanges(ctx, root, asked)
		}
		ask(om.a.inRepo(r, mode.ask(cm.Short)), resetLoses(r, cm, mode, c), button, func() {
			om.runChecked(r, label, check, nil, "reset", "-q", mode.Flag(), "--end-of-options", cm.Hash)
		})
	})
}

// resetLoses 是重置的问话里写的：HEAD 挪到哪，哪些提交、改动、文件会没。
func resetLoses(r *Repo, cm git.Commit, mode ResetMode, c revCounts) string {
	var msg string
	b, onBranch := CurrentBranch(r)
	switch {
	case c.n == 0:
		msg = i18n.Tf("HEAD 会移到 %s，不会有提交离开。", cm.Short)
	case onBranch:
		msg = i18n.Tn("HEAD 和分支 %s 会退到 %s，中间的 %d 个提交只能从 reflog 找回。", b.Name, cm.Short, c.n)
	default:
		msg = i18n.Tn("HEAD 会退到 %s，中间的 %d 个提交只能从 reflog 找回。", cm.Short, c.n)
	}
	if c.pushed > 0 {
		msg += i18n.Tn("其中 %d 个已经推送过，做完要强制推送（Git 菜单 → 强制推送）。", c.pushed)
	}
	if mode != ResetHard {
		return msg
	}
	if k := r.Status.Count - r.Status.Untracked; k > 0 {
		msg += i18n.Tn("工作区里 %d 处未提交的改动也会丢，不能撤销。", k)
	}
	if k := len(c.over); k > 0 {
		msg += i18n.Tn("还会盖掉 %d 个没跟踪的文件（%s），不能撤销。", k, firstFew(c.over))
	}
	return msg
}

// revCounts 是先数再问的那几处（变基、重置、删分支）在后台数出来的提交数。
type revCounts struct {
	n, pushed, behind, local int
	over                     []string // 硬重置会盖掉的没跟踪的文件
}

// firstFew 是提示里列的文件名：前 5 个，还有就加省略号。
func firstFew(names []string) string {
	if len(names) > 5 {
		names = append(names[:5:5], "…")
	}
	return i18n.List(names)
}

// keepsIgnored 是把 revs（git.AddOverwrites）的改动并进来之前的核对：会盖掉没跟踪的文件（多半是被忽略的 .env）就不做，
// 说是哪几个。数不出来的（没有共同的祖先）交给 git。
func keepsIgnored(revs string) func(ctx context.Context, root string) error {
	return func(ctx context.Context, root string) error {
		if over, _ := git.AddOverwrites(ctx, root, revs); len(over) > 0 {
			return wouldOverwrite(over)
		}
		return nil
	}
}

// wouldOverwrite 是会盖掉没跟踪的文件 over、所以没做的说明。
func wouldOverwrite(over []string) error {
	return humanErr(i18n.Tf("会盖掉没跟踪的文件（%s），这次没做；先把它们挪开", firstFew(over)))
}

// headMoved 是 verifyHead 对不上时的说明：要改写的不是点的时候看到的那个提交了。
func headMoved() string { return i18n.T("仓库的 HEAD 变了，这次没做；看一眼再试") }

// verifyHead 在后台核对 root 当前的 HEAD 是否仍是 want；取消时返回 git.ErrCanceled，读不到或对不上时返回 staleMsg。
func verifyHead(ctx context.Context, root, want, staleMsg string) error {
	return verifyRef(ctx, root, "HEAD", want, staleMsg)
}

// verifyRef 同 verifyHead，核对的是引用 ref；want 可以是短哈希。
func verifyRef(ctx context.Context, root, ref, want, staleMsg string) error {
	out, err := git.RunCtx(ctx, root, "rev-parse", "-q", "--verify", "--end-of-options", ref)
	switch {
	case errors.Is(err, git.ErrCanceled) || ctx.Err() != nil:
		return git.ErrCanceled
	case err != nil || want == "" || !strings.HasPrefix(string(out), want):
		return humanErr(staleMsg)
	}
	return nil
}

// noNewChanges 在后台核对 root 里已跟踪的文件没有 asked（问的时候的状态）里没有的改动。
func noNewChanges(ctx context.Context, root string, asked git.Status) error {
	now, err := git.ReadStatus(ctx, root)
	if err != nil {
		return err
	}
	before := asked.ByPath()
	for _, ch := range now.Changes {
		if was, ok := before[ch.Path]; ch.Kind != git.Untracked && (!ok || was.Kind == git.Untracked) {
			return humanErr(i18n.Tf("%s 又有了新的改动，这次没做；看一眼再试", ch.Path))
		}
	}
	return nil
}

// UndoCommit 撤销上一次提交（git reset --soft HEAD~1）：改动留在暂存区，提交信息回到提交框——框里已经有字的
// 不覆盖，放进提交信息历史（空框里按 ↑ 取）。只在这个提交已经推送过时先问。
// 撤销的是点的时候看到的那个提交：排到它、跑之前（后台）核对 HEAD 还是它，排在前面的命令（拉取、合并、拣选……）
// 或终端挪了 HEAD 就不跑——不然撤销的是那条命令的提交，框里填的又是原来那个的信息。
func (om OpsMod) UndoCommit(r *Repo) {
	if om.Blocked(UndoWhy(r)) {
		return
	}
	head := r.Extra.Head // 问之前记：问着的时候又提交了，撤销的不能换成那个
	run := func() {
		var msg string // check 在后台写、Then 在主线程读：Then 在 check 跑完之后才排上主线程
		check := func(ctx context.Context, root string) error {
			if err := verifyHead(ctx, root, head, headMoved()); err != nil {
				return err
			}
			out, err := git.RunCtx(ctx, root, "log", "-1", "--format=%B", "HEAD", "--")
			if err != nil && (errors.Is(err, git.ErrCanceled) || ctx.Err() != nil) {
				return git.ErrCanceled
			}
			if err == nil {
				msg = strings.TrimSpace(string(out))
			}
			return nil
		}
		om.runChecked(r, i18n.T("撤销上次提交"), check, func(string) { om.a.Git().refillCommit(r, msg) }, "reset", "-q", "--soft", "HEAD~1")
	}
	if r.Extra.HeadPushed() {
		om.a.AskDanger(om.a.inRepo(r, i18n.T("撤销已经推送过的提交？")), i18n.T("这个提交已经推送过，撤销后要强制推送。改动留在暂存区，提交信息回到提交框。"),
			i18n.T("撤销提交"), run)
		return
	}
	run()
}

// PushForce 强制推送当前分支（git push --force-with-lease），先问：远程分支自从上次抓取后被别人推过就会被拒绝。
// 写明推哪个分支到哪：只写 git push 的话，push.default=matching、remote.*.push 会连别的改写过的分支一起盖掉。
// lease 照跑的时候抓到的算：问着的时候（或排在前面的）又抓取了，新抓到的别人的提交它拦不住，所以跑之前核对远程分支还是问的时候那个。
func (om OpsMod) PushForce(r *Repo) {
	if om.Blocked(PushForceWhy(r)) {
		return
	}
	upstream := Upstream(r)
	b, _ := CurrentBranch(r)
	args, to := []string{"push", "--force-with-lease"}, upstream
	if b.Push != "" { // 空是 git 自己会拒绝的（上游不同名）：让它说为什么
		to = b.Push
		remote, branch := splitRemote(r, to)
		args = append(args, "--end-of-options", remote, "refs/heads/"+b.Name+":refs/heads/"+branch)
	}
	var check func(context.Context, string) error
	if i := slices.IndexFunc(r.Branches, func(x git.Branch) bool { return x.Remote && x.Name == to }); i >= 0 {
		asked := r.Branches[i].Hash
		check = func(ctx context.Context, root string) error {
			return verifyRef(ctx, root, "refs/remotes/"+to, asked, i18n.Tf("%s 刚更新过，这次没推；看一眼再试", to))
		}
	}
	msg := i18n.T("用 --force-with-lease：远程分支自从上次抓取后被别人改过就会被拒绝。")
	if to == upstream { // 领先落后是和上游比的
		msg += i18n.Tf("本地领先 %d、落后 %d。", r.Status.Ahead, r.Status.Behind)
	}
	om.a.AskDanger(om.a.inRepo(r, i18n.Tf("强制推送 %s → %s？", b.Name, to)), msg, i18n.T("强制推送"),
		func() { om.runChecked(r, i18n.T("强制推送"), check, nil, args...) })
}

// Sync 拉取再推送：按设置的拉取方式拉，成功了再推；拉取失败（冲突、不能快进）就停在那。
// 没有上游时和推送一样（推到 origin 并设置上游），上游还不在远端时没有可拉的，也只推；领先落后都是 0（按上次抓取）时只提示。
func (om OpsMod) Sync(r *Repo) {
	switch {
	case om.Blocked(SyncWhy(r)):
	case Upstream(r) == "" || UpstreamMissing(r):
		om.pushNow(r, "")
	default:
		o := om.pullOp(r)
		o.Then = func(string) { om.pushNow(r, "") }
		om.enqueue(r, o)
	}
}

// Optimize 给仓库写 git 自己的缓存（git.Optimize），大仓库的历史和刷新快几倍。写的是 .git，只在点了确认后做。
func (om OpsMod) Optimize(r *Repo) {
	if om.Blocked(OptimizeWhy(r)) {
		return
	}
	label := i18n.T("优化仓库")
	om.a.Ask(om.a.inRepo(r, i18n.T("优化仓库？")),
		i18n.T("在 .git 里写两样 git 自己的缓存：提交图（翻历史、看一个文件的历史更快）和未跟踪文件的缓存（刷新更快）。不改文件、提交和 git 设置。有几万个文件或提交的仓库才明显，可能要几分钟，随时可以取消。"),
		i18n.T("优化"), func() {
			core.Go(repoScope(om.a, r), func(ctx context.Context) ([2][]string, error) {
				graph, cache, err := git.Optimize(ctx, r.Root)
				return [2][]string{graph, cache}, err
			}, func(cmds [2][]string, err error) {
				if err != nil {
					om.a.Fail(i18n.Tf("%s失败", label), err)
					return
				}
				om.enqueue(r, &Op{Kind: repo.OptimizeOp, Label: label, Cmd: opCmdLine(cmds[0]), Args: cmds[0], Slow: true,
					Rest: func(context.Context, string) ([]string, error) { return cmds[1], nil },
					End: func(string, error) Ending {
						return Ending{Log: i18n.Tf("%s完成", label)} // 命令的输出里只有 status 列的改动
					}})
			})
		})
}

// stopOp 排一条可能停在冲突上的命令（合并、变基到、拣选、还原），停下了不算失败（stopEnd）。check 同 Op.Check。
func (om OpsMod) stopOp(r *Repo, label string, check func(ctx context.Context, root string) error, args ...string) {
	om.enqueue(r, &Op{Label: label, Cmd: opCmdLine(args), Args: args, Check: check, End: stopEnd(r, label)})
}

// stopEnd 是可能停在冲突上的命令的 Op.End：停下了（输出里有 CONFLICT，或 git 目录里有了进行中的记号）不算失败，
// 输出栏照记，提示到横幅里接着做；真失败照常弹。排队之前就停在半路的不看记号：那不是这条命令停下的。
func stopEnd(r *Repo, label string) func(out string, err error) Ending {
	gitDir, idle := r.Extra.GitDir, r.Extra.Ongoing == git.NoOp
	return func(out string, err error) (e Ending) {
		switch {
		case err == nil:
		case strings.Contains(out, "CONFLICT ("):
			e.Stopped = i18n.Tf("%s停在了冲突上：在 Git 栏的横幅里解决后继续，或中止", i18n.Gap(label))
		case idle && gitDir != "" && git.ReadOngoing(gitDir) != git.NoOp:
			e.Stopped = i18n.Tf("%s停下了：输出栏里有原因，在 Git 栏的横幅里继续、跳过或中止", i18n.Gap(label))
		}
		return e
	}
}
