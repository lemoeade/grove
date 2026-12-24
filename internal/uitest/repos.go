package uitest

import (
	"time"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/tasks"
)

// --- 仓库（app.Repo）：工作区里有哪些、各自读到的状态 ---

// Repos 是工作区里的全部仓库，按侧栏里的顺序。
func Repos(a *app.App) []*app.Repo { return a.Ws.Repos }

// SelectedRepo 是当前仓库在 Repos 里的下标。
func SelectedRepo(a *app.App) int { return a.Ws.Selected }

// AddedRepos 是用"添加仓库"加进这个工作区的仓库根。
func AddedRepos(a *app.App) []string { return a.Ws.Added }

// HiddenRepos 是从列表里移除了的工作区仓库。
func HiddenRepos(a *app.App) []string { return a.Ws.Hidden }

// WsPath 是打开的工作区（.code-workspace 文件或目录）。
func WsPath(a *app.App) string { return a.Ws.WsPath }

// RepoRoot 是仓库的根目录。
func RepoRoot(r *app.Repo) string { return r.Root }

// RepoName 是仓库在侧栏上显示的名字。
func RepoName(r *app.Repo) string { return r.Name }

// RepoLoaded 是仓库读过一次状态了。
func RepoLoaded(r *app.Repo) bool { return r.Loaded }

// RepoLoading 是仓库正在读状态。
func RepoLoading(r *app.Repo) bool { return r.Loading }

// FakeLoading 让仓库看起来正以 why 为原因读状态、已经读了 since（不真的读）；done 收回。测界面怎么显示"在读"。
func FakeLoading(r *app.Repo, why string, since time.Duration) (done func()) {
	r.SetLastWhy(why)
	r.BeginLoad(time.Now().Add(-since))
	return func() { r.Loading = false }
}

// RepoErr 是仓库上一次读状态的错。
func RepoErr(r *app.Repo) error { return r.Err }

// SetRepoErr 当仓库上一次读状态出了错 err。
func SetRepoErr(r *app.Repo, err error) { r.Err = err }

// Plain 是仓库其实是不在 Git 里的普通文件夹。
func Plain(r *app.Repo) bool { return r.Plain }

// Status 是仓库最近一次读到的 git 状态（一份拷贝）。
func Status(r *app.Repo) git.Status { return r.Status }

// Extra 是状态以外的几样（进行到一半的合并、HEAD、没推送的提交）。
func Extra(r *app.Repo) git.Extra { return r.Extra }

// Branches 是仓库的分支；Tags 是标签。
func Branches(r *app.Repo) []git.Branch { return r.Branches }

// Tags 见 Branches。
func Tags(r *app.Repo) []git.Tag { return r.Tags }

// Tasks 是仓库根上认出来的任务。
func Tasks(r *app.Repo) []tasks.Task { return r.Tasks }

// Files 是仓库的文件树（读进来的目录）。
func Files(r *app.Repo) *files.Tree { return app.FilesOf(r) }

// RepoExpanded 是侧栏文件树里这个仓库展开着。
func RepoExpanded(r *app.Repo) bool { return app.TreeOf(r).Expanded }

// SetRepoExpanded 展开 / 收起侧栏文件树里的这个仓库（直接改状态，不走命令）。
func SetRepoExpanded(r *app.Repo, on bool) { app.TreeOf(r).Expanded = on }

// Worktrees 是仓库的别的工作树（不含自己）。
func Worktrees(r *app.Repo) []app.Worktree { return r.Wt.List }

// WorktreeInfo 是懒算的工作树信息（路径 → 改动数、领先 / 落后），nil 为还没算。
func WorktreeInfo(r *app.Repo) map[string]*app.WtInfo { return r.Wt.Info }

// WorktreesLoading 是正在算工作树信息。
func WorktreesLoading(r *app.Repo) bool { return r.Wt.Loading }

// FailWorktrees 让工作树列表看着像没读出来（真的读不出来要弄坏仓库，别的也跟着坏）。
func FailWorktrees(r *app.Repo, err error) { r.Wt.Err = err }

// LinkedWorktree 是仓库自己是链接的工作树；MainWorktree 是那时主工作树的目录。
func LinkedWorktree(r *app.Repo) bool { return r.Wt.Linked }

// MainWorktree 见 LinkedWorktree。
func MainWorktree(r *app.Repo) string { return r.Wt.MainRoot }

// Queued 是仓库排着、还没跑的 git 写命令的名字。
func Queued(r *app.Repo) (labels []string) {
	for _, o := range r.Ops.Queue {
		labels = append(labels, o.Label)
	}
	return labels
}

// Busy 是仓库正在跑的 git 写命令的名字，空为没有。
func Busy(r *app.Repo) string { return r.Ops.Busy }

// FakeQueued 往仓库的写命令队列里排一条不会跑的命令（看"排着"时界面的样子）；ClearQueue 清掉。
func FakeQueued(r *app.Repo, kind repo.OpKind) {
	r.Ops.Queue = append(r.Ops.Queue, &app.Op{Kind: kind})
}

// LastKind 把刚排上的那条 git 写命令标成 kind（测试拿慢命令顶替推送、拉取）。
func LastKind(r *app.Repo, kind repo.OpKind) { r.Ops.Queue[len(r.Ops.Queue)-1].Kind = kind }

// ClearQueue 见 FakeQueued。
func ClearQueue(r *app.Repo) { r.Ops.Queue = nil }

// --- 测试摆场面：直接改仓库读到的状态（不跑 git，也不走命令） ---

// SetSelectedRepo 把当前仓库的下标直接改成 i（不像 a.UseRepo 那样连带别的）。
func SetSelectedRepo(a *app.App, i int) { a.Ws.Selected = i }

// SetStatus 把仓库读到的 git 状态换成 st（看某种状态下界面的样子）。
func SetStatus(r *app.Repo, st git.Status) { r.Status = st }

// SetTasks 把仓库认出来的任务换成 ts。
func SetTasks(r *app.Repo, ts []tasks.Task) { r.Tasks = ts }

// SetExtra 把仓库读到的状态以外的几样（远端、进行到一半的合并……）换成 x。
func SetExtra(r *app.Repo, x git.Extra) { r.Extra = x }

// Excluded 是仓库的文件树按 files.exclude 藏掉的文件和目录数。
func Excluded(r *app.Repo) int { return app.TreeOf(r).Excluded }

// WtExpLoading 是 Git 栏里展开着的工作树还在读它改了的文件。
func WtExpLoading(a *app.App) bool { e := GitWtExp(a); return e != nil && e.Loading }
