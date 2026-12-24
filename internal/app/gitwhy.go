package app

import (
	"path/filepath"
	"slices"
	"strconv"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 这个文件是 Git 操作"现在为什么不能做"的唯一出处：每种操作一个 XxxWhy，空串 = 能做，不然是一个短语。
// 按"最根本的先"的固定顺序查，只报第一条。界面上原生菜单把它括在标签后面（ui 的 withWhy），行内按钮、
// 标题栏按钮写进悬停提示，命令面板写在灰着的命令后面；点下去时动作自己再查一次（Blocked），
// 不为空就提示原因、不执行——菜单开着的时候状态可能已经变了（监听刷新、另一个 agent 刚推送）。

// Blocked 是"点时再查一次"：why 不空时提示原因、返回真（调用方别再往下做）。
func (om OpsMod) Blocked(why string) bool {
	if why == "" {
		return false
	}
	om.a.SayNot(why)
	return true
}

// busyWhy 是拉取 / 推送 / 同步共同的第一条：同一个仓库里拉取或推送在跑或在排队。
func busyWhy(r *Repo) string {
	switch {
	case Pulling(r):
		return i18n.T("正在拉取")
	case Pushing(r):
		return i18n.T("正在推送")
	}
	return ""
}

// upstreamRemote 是上游的远程名（origin/main 的 origin），没有上游为空。
func upstreamRemote(r *Repo) string {
	up := Upstream(r)
	if up == "" {
		return ""
	}
	rm, _ := splitRemote(r, up)
	return rm
}

// FetchWhy 是"抓取"不能做的原因：正在抓取 → 没有远程。
func FetchWhy(r *Repo) string {
	switch {
	case r.Queued(repo.FetchOp):
		return i18n.T("正在抓取")
	case len(r.Extra.Remotes) == 0:
		return i18n.T("没有远程")
	}
	return ""
}

// OptimizeWhy 是"优化仓库"不能做的原因：正在优化 → 还没有提交。
func OptimizeWhy(r *Repo) string {
	switch {
	case r.Queued(repo.OptimizeOp):
		return i18n.T("正在优化")
	case r.Extra.Head == "":
		return i18n.T("还没有提交")
	}
	return ""
}

// PullWhy 是"拉取"不能做的原因：正在拉取 / 推送 → 有进行中的操作 → 没有上游 → 和上游一致（按上次抓取）。
func PullWhy(r *Repo) string {
	if why := busyWhy(r); why != "" {
		return why
	}
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	case Upstream(r) == "":
		return i18n.T("没有上游")
	}
	return ""
}

// UpstreamMissing 是上游配好了、远端（按上次抓取）却没有那条分支：空仓库的克隆里第一次提交以后，或者远端那条被删了。
// 这时 git 不报领先落后，不是"一致"：提交都还没推过。
func UpstreamMissing(r *Repo) bool {
	return Upstream(r) != "" && r.Loaded && !r.Status.HasAB
}

// Rewrote 是 r 当前分支推送过的提交改写过了（变基、修改提交、重置），远端留着改写之前的，没有别人的新提交：按上次抓取算。
// 这时要的是强制推送，不是拉取。停在半路时不算：还没改写完。
func Rewrote(r *Repo) bool {
	return r.Extra.Rewrote && r.Status.Ahead > 0 && r.Status.Behind > 0 && r.Extra.Ongoing == git.NoOp
}

// PushWhy 是"推送"不能做的原因：正在拉取 / 推送 → 有进行中的操作 → HEAD 不在分支上 → 没有上游又没有 origin
// （有 origin 时不灰，变成"推送并设置上游"；上游还不在远端的也不灰）→ 和远端一致 → 落后 / 改写过（强制推送） / 分叉
// （先拉取，或强制推送）。领先落后按上次抓取算。
func PushWhy(r *Repo) string {
	if why := busyWhy(r); why != "" {
		return why
	}
	if r.Extra.Ongoing != git.NoOp {
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	}
	if _, ok := CurrentBranch(r); !ok {
		return i18n.T("HEAD 不在分支上")
	}
	if Upstream(r) == "" {
		if !HasRemote(r, "origin") {
			return i18n.T("没有上游，也没有 origin")
		}
		return ""
	}
	switch st := r.Status; {
	case UpstreamMissing(r):
		return ""
	case st.Ahead == 0 && st.Behind == 0:
		return i18n.Tf("和 %s 一致", upstreamRemote(r))
	case st.Ahead == 0:
		return i18n.Tf("落后 %s，没有要推的", strconv.Itoa(st.Behind))
	case Rewrote(r):
		return i18n.T("推送过的提交改写过了，要用强制推送")
	case st.Behind > 0:
		return i18n.Tf("和 %s 分叉，先拉取或强制推送", upstreamRemote(r))
	}
	return ""
}

// PushForceWhy 是"强制推送"不能做的原因：正在拉取 / 推送 → 有进行中的操作 → 没有上游 → 上游还不在远端 → 和远端一致。
func PushForceWhy(r *Repo) string {
	if why := busyWhy(r); why != "" {
		return why
	}
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	case Upstream(r) == "":
		return i18n.T("没有上游")
	case UpstreamMissing(r):
		return i18n.Tf("%s 上还没有这个分支，推送就行", upstreamRemote(r))
	case r.Status.Ahead == 0 && r.Status.Behind == 0:
		return i18n.Tf("和 %s 一致", upstreamRemote(r))
	}
	return ""
}

// SyncWhy 是"同步（拉取再推送）"不能做的原因：正在拉取 / 推送 → 有进行中的操作 → 没有上游、上游还不在远端时同推送
// → 和上游一致。
func SyncWhy(r *Repo) string {
	if why := busyWhy(r); why != "" {
		return why
	}
	if r.Extra.Ongoing != git.NoOp {
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	}
	if Upstream(r) == "" || UpstreamMissing(r) {
		return PushWhy(r)
	}
	if r.Status.Ahead == 0 && r.Status.Behind == 0 {
		return i18n.Tf("和 %s 一致", upstreamRemote(r))
	}
	return ""
}

// StageAllWhy 是"暂存全部"不能做的原因。
func StageAllWhy(r *Repo) string {
	if r.Status.Conflicts+r.Status.Unstaged+r.Status.Untracked == 0 {
		return i18n.T("没有要暂存的改动")
	}
	return ""
}

// UnstageAllWhy 是"取消全部暂存"不能做的原因。
func UnstageAllWhy(r *Repo) string {
	if r.Status.Staged == 0 {
		return i18n.T("没有已暂存的改动")
	}
	return ""
}

// DiscardAllWhy 是"丢弃所有未暂存改动"不能做的原因。
func DiscardAllWhy(r *Repo) string {
	if r.Status.Unstaged == 0 {
		return i18n.T("没有未暂存的改动")
	}
	return ""
}

// StashWhy 是"贮藏改动"不能做的原因：有进行中的操作 → 有冲突 → 还没有提交 → 没有改动（子模块的不算，git stash 不管它们）。
func StashWhy(r *Repo) string {
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	case r.Status.Conflicts > 0:
		return i18n.Tn("%d 个文件有冲突", r.Status.Conflicts)
	case r.Extra.Head == "":
		return i18n.T("还没有提交")
	case !slices.ContainsFunc(r.Status.Changes, stashable):
		return i18n.T("没有可贮藏的改动")
	}
	return ""
}

// StashPopWhy 是"弹出贮藏"不能做的原因：有进行中的操作 → 没有贮藏。
func StashPopWhy(r *Repo) string {
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	case len(r.Extra.Stashes) == 0:
		return i18n.T("没有贮藏")
	}
	return ""
}

// RefWhy 是"合并到当前分支 / 把当前分支变基到"整个子菜单不能做的原因：有进行中的操作 → 有冲突 → HEAD 不在分支上。
func RefWhy(r *Repo) string {
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.Tf("先处理进行中的%s", r.Extra.Ongoing.String())
	case r.Status.Conflicts > 0:
		return i18n.Tn("%d 个文件有冲突", r.Status.Conflicts)
	}
	if _, ok := CurrentBranch(r); !ok {
		return i18n.T("HEAD 不在分支上")
	}
	return ""
}

// MergeWhy 是把分支 b 合并到当前分支不能做的原因：就是当前分支 → 已经合并 → RefWhy。
// "已经合并"照右栏读进来的历史判断，读到的范围外的算没合并（git merge 会说 Already up to date）。
func MergeWhy(r *Repo, b git.Branch) string {
	switch {
	case b.Current:
		return i18n.T("就是当前分支")
	case inHead(r, b.Hash):
		return i18n.T("已经合并")
	}
	return RefWhy(r)
}

// RebaseOntoWhy 是把当前分支变基到 b 上不能做的原因：就是当前分支 → RefWhy。
func RebaseOntoWhy(r *Repo, b git.Branch) string {
	if b.Current {
		return i18n.T("就是当前分支")
	}
	return RefWhy(r)
}

// SwitchWhy 是切到分支 b 不能做的原因：就是当前分支 → 在别的工作树里检出着（git switch 会拒绝）。
func SwitchWhy(r *Repo, b git.Branch) string {
	switch {
	case b.Current && !b.Remote:
		return i18n.T("当前分支")
	case b.CheckedOutElsewhere(r.Root):
		return i18n.Tf("在 %s 检出", filepath.Base(b.Worktree))
	}
	return ""
}

// RenameBranchWhy 是"重命名当前分支"不能做的原因。
func RenameBranchWhy(r *Repo) string {
	if _, ok := CurrentBranch(r); !ok {
		return i18n.T("HEAD 不在分支上")
	}
	return ""
}

// DeleteBranchWhy 是"删除分支"子菜单里这个分支不能删的原因：当前分支 → 在别的工作树里检出着。
func DeleteBranchWhy(r *Repo, b git.Branch) string {
	switch {
	case b.Current:
		return i18n.T("当前分支")
	case b.CheckedOutElsewhere(r.Root):
		return i18n.Tf("在 %s 检出", filepath.Base(b.Worktree))
	}
	return ""
}

// PushTagWhy 是"推送标签"不能做的原因：没有远程 → 没有标签。
func PushTagWhy(r *Repo) string {
	switch {
	case TagRemote(r) == "":
		return i18n.T("没有远程")
	case len(r.Tags) == 0:
		return i18n.T("没有标签")
	}
	return ""
}

// RemoveWorktreeWhy 是"移除工作树"不能做的原因：主工作树 → 目录已经没了（用"清理"）→ 仓库里有 git 命令在跑。
// 有未提交的改动、锁着的不灰：对话框里写着会丢掉几处改动，锁着的再确认一次。
func RemoveWorktreeWhy(r *Repo, w Worktree) string {
	switch {
	case w.Main:
		return i18n.T("主工作树不能删")
	case w.Prunable:
		return i18n.T("目录已经没了，用“清理失效的工作树…”")
	case r.Running() != nil:
		return i18n.T("有 git 命令在跑")
	}
	return ""
}

// UndoWhy 是"撤销上次提交"不能做的原因。
func UndoWhy(r *Repo) string {
	switch {
	case r.Extra.Head == "":
		return i18n.T("还没有提交")
	case r.Extra.HeadRoot:
		return i18n.T("第一个提交，没有上一个")
	case r.Extra.Ongoing != git.NoOp:
		return i18n.T("有进行中的操作")
	case Committing(r):
		return i18n.T("提交在队列里")
	}
	return ""
}

// PickWhy 是历史右键"拣选这个提交"不能做的原因。
func PickWhy(r *Repo, cm git.Commit) string {
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.T("有进行中的操作")
	case cm.Hash == r.Extra.Head:
		return i18n.T("就是 HEAD")
	case len(cm.Parents) > 1:
		return i18n.T("合并提交")
	case inHead(r, cm.Hash):
		return i18n.T("HEAD 里已经有了")
	}
	return ""
}

// RevertWhy 是"还原这个提交…"不能做的原因。合并提交要选按哪一边还原（-m），留给终端。
func RevertWhy(r *Repo, cm git.Commit) string {
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.T("有进行中的操作")
	case len(cm.Parents) > 1:
		return i18n.T("合并提交，到终端里 revert -m")
	}
	return ""
}

// ResetWhy 是"重置到这个提交"整个子菜单不能做的原因。
func ResetWhy(r *Repo, cm git.Commit) string {
	switch {
	case r.Extra.Ongoing != git.NoOp:
		return i18n.T("有进行中的操作")
	case cm.Hash == r.Extra.Head:
		return i18n.T("就是 HEAD")
	}
	return ""
}

// RebaseWhy 是从 cm 开始交互式变基不能做的原因（RebaseRange 的 why）。
func (om OpsMod) RebaseWhy(r *Repo, cm git.Commit) string {
	_, why := om.a.Hist().RebaseRange(r, cm)
	return why
}

// FileHistoryWhy 是"查看文件历史 / 目录历史"不能看的原因：untracked 是这个文件还没跟踪（一次提交都没有）。
func FileHistoryWhy(r *Repo, untracked bool) string {
	switch {
	case r.Plain:
		return i18n.T("不是 Git 仓库")
	case untracked:
		return i18n.T("还没有提交过")
	}
	return ""
}

// ContinueWhy 是进行中的操作现在不能继续的原因：冲突还没解决完。
func ContinueWhy(r *Repo) string {
	if n := r.Status.Conflicts; n > 0 {
		return i18n.Tn("%d 个文件有冲突", n)
	}
	return ""
}

// NewWorktreeWhy 是"新建工作树…"不能做的原因。
func NewWorktreeWhy(r *Repo) string {
	if !r.Loaded || r.Err != nil {
		return i18n.T("仓库还没读好")
	}
	return ""
}

// NewTagWhy 是"新建标签…"不能做的原因：标签打在提交上。
func NewTagWhy(r *Repo) string {
	if r.Extra.Head == "" {
		return i18n.T("还没有提交")
	}
	return ""
}

// repoWhy 把 XxxWhy 包成命令的 Why：看 withRepo 会动的那个仓库（GitRepo；没有时空：Enabled 已经管了）。
func repoWhy(fn func(r *Repo) string) func(a *App) string {
	return func(a *App) string {
		if r := a.Ws.GitRepo(); r != nil {
			return fn(r)
		}
		return ""
	}
}
