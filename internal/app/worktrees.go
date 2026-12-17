package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 工作树（git worktree）：工作树归主仓库管，Git 栏里主仓库段下一个可折叠的"工作树"块列出它链接的
// 工作树（链接的工作树段里列出主的和别的链接的），默认收着。列表跟着状态一起读（没有 .git/worktrees 的仓库一条命令都不跑）；
// 每条的改动数和领先 / 落后只在块展开时懒算、并发 WtConcurrency 路；展开着时盯着各工作树的目录、变了只重算那一条（wtwatch.go）。
// 要在哪个工作树里干活就"在工作区中打开"，它成为普通的一段。新建、移除、清理、锁定只在用户点了之后经 RunOp 跑，丢数据的先问。

// WtConcurrency 是懒算工作树状态时同时跑的 git 命令数。
const WtConcurrency = 4

// Worktree、WtInfo 在 repo 包（app.go 里有别名）。

// wtList 是后台读到的工作树列表（RefreshRepo 里和状态一起读）。
type wtList struct {
	real   string     // 仓库根解开符号链接
	wts    []Worktree // 不含自己：主的在最前，别的按提交时间倒序
	nested []string   // 套在仓库根下面的别的工作树（仓库内路径，斜杠分隔），文件树不显示
	err    error
}

// buildWtList 把 git.Worktrees 与 git.CommitTimes 的结果整理成 wtList（排除自己、算嵌套路径、按主工作树和时间排）。
func buildWtList(root string, all []git.Worktree, times map[string]time.Time, err error) wtList {
	l := wtList{real: git.RealPath(root), err: err}
	if err != nil || len(all) == 0 {
		return l
	}
	for _, w := range all {
		rp := git.RealPath(w.Path)
		if rp == l.real || strings.EqualFold(rp, l.real) {
			continue
		}
		l.wts = append(l.wts, Worktree{Worktree: w, Real: rp, Time: times[w.Head]})
		if rel := git.Under(l.real, rp); rel != "" {
			l.nested = append(l.nested, rel)
		}
	}
	slices.SortStableFunc(l.wts, func(a, b Worktree) int {
		switch {
		case a.Main != b.Main:
			if a.Main {
				return -1
			}
			return 1
		case a.Time.After(b.Time):
			return -1
		case b.Time.After(a.Time):
			return 1
		}
		return 0
	})
	return l
}

// setWorktrees 放进读到的工作树列表（主线程，RefreshRepo 读完状态时）：套在里面的目录变了就重读文件树；
// 块展开着就重新懒算（算完之前还显示上一次的数）、收着就把算过的扔掉（下次展开再算）；右栏在看的那个工作树没了就不看了。
func (wm WtMod) setWorktrees(r *Repo, x git.Extra, l wtList) {
	if l.err != nil && r.Ctx().Err() == nil {
		r.Wt.Err = l.err
		return // 读失败了：留着上一次的列表
	}
	r.Wt.Err = nil
	r.SetReal(l.real)
	r.Wt.Linked, r.Wt.MainRoot = x.Linked, ""
	if x.Linked {
		if i := slices.IndexFunc(l.wts, func(w Worktree) bool { return w.Main }); i >= 0 && !l.wts[i].Bare {
			r.Wt.MainRoot = l.wts[i].Path
		}
	}
	r.Wt.List = l.wts
	if r.Wt.SetNested(l.nested) {
		wm.tree().rowsChanged()
		if FilesOf(r).Loaded || FilesOf(r).Loading {
			wm.tree().LoadFiles(r)
		}
	}
	wm.hist().syncRefHistory(r) // 右栏在看的工作树删了就回到自己的历史，换了分支、HEAD 动了就跟着重读
	wm.git().syncWtExpand(r)    // Git 栏展开着的工作树 HEAD 动了：摘要和文件跟着重读
	if wtTracked(r, &wm.a.W.Shared.Settings) && len(r.Wt.List) > 0 {
		wm.loadWtInfo(r)
	} else {
		r.Wt.Info, r.Wt.Loading = nil, false // 在算的那轮作废了，不会再来清 Loading
		r.Wt.Gen().Cancel()
	}
	wm.repos().syncWtWatch(r)
}

// clearWorktrees 是仓库成了普通文件夹或读状态失败：没有工作树了。
func (wm WtMod) clearWorktrees(r *Repo) {
	r.Wt.List, r.Wt.Info, r.Wt.Linked, r.Wt.MainRoot, r.Wt.Err, r.Wt.Loading = nil, nil, false, "", nil, false
	r.Wt.Gen().Cancel()
	if r.Wt.SetNested(nil) {
		wm.tree().rowsChanged()
		if FilesOf(r).Loaded || FilesOf(r).Loading {
			wm.tree().LoadFiles(r)
		}
	}
	if wm.hist().viewsWorktree(r) {
		wm.hist().ClearRefHistory(r)
	}
	wm.repos().syncWtWatch(r)
}

// loadWtInfo 在后台算每个工作树的改动数和领先 / 落后（并发 WtConcurrency 路），全算完一起放进 WtInfo。
// 新一轮或收起工作树时会经 Latest.NextCtx 立即取消上一轮还在跑的 git 命令。
// 设置里没开"在 Git 栏显示工作树"时不算（WtTracked 是假的时候调用方本来也不调，这里再挡一道）。
func (wm WtMod) loadWtInfo(r *Repo) {
	if !wm.a.W.Shared.Settings.ShowWorktrees {
		return
	}
	wts := slices.Clone(r.Wt.List)
	root, base := r.Root, wtBase(r)
	r.Wt.Loading = true
	core.GoLatest(r.Wt.Gen(), repoScope(wm.a, r), func(ctx context.Context) (map[string]*WtInfo, error) {
		res := make(map[string]*WtInfo, len(wts))
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, WtConcurrency)
	loop:
		for _, w := range wts {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break loop
			}
			wg.Add(1)
			core.Spawn(func() { // 干活的，结果交给上面汇总，不回主线程
				defer func() { <-sem; wg.Done() }()
				info := wtInfo(ctx, root, base, w.Worktree)
				mu.Lock()
				res[w.Path] = info
				mu.Unlock()
			})
		}
		wg.Wait()
		return res, ctx.Err()
	}, func(res map[string]*WtInfo, err error) {
		if err != nil || r.Gone() {
			return
		}
		r.Wt.Info, r.Wt.Loading = res, false
		wm.git().wtInfoRead(r, "")
	})
}

// wtBase 是算领先 / 落后时比的基准：主工作树的 HEAD；自己是链接的就用列表里主的那条。
func wtBase(r *Repo) string {
	if !r.Wt.Linked {
		return r.Extra.Head
	}
	if i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Main }); i >= 0 {
		return r.Wt.List[i].Head
	}
	return ""
}

// wtInfo 算一个工作树的状态。可清理的（目录没了）和 bare 的没有状态；主的那条不算领先落后（它就是比较的基准）。
func wtInfo(ctx context.Context, root, base string, w git.Worktree) *WtInfo {
	info := &WtInfo{}
	info.Dirty, info.Ahead, info.Behind, info.Err = git.ReadWorktreeInfo(ctx, root, base, w, true)
	return info
}

// RefreshWorktrees 重读仓库的工作树列表和（块展开着时）每条的状态："刷新工作树"。
func (wm WtMod) RefreshWorktrees(r *Repo) {
	if r.Plain {
		return
	}
	wm.repos().RefreshRepo(r, WhyManual)
}

// WtRepo 是工作区里就是这个工作树的那一段（"已打开"），没有为 nil。路径解开符号链接比。
func (wm WtMod) WtRepo(w Worktree) *Repo {
	for _, r := range wm.a.Ws.Repos {
		if r.IsWorktree(w) {
			return r
		}
	}
	return nil
}

// OpenWorktree 是"在工作区中打开"：已经是工作区里的一段就跳过去，否则加进来（和添加仓库一样记进 added）。
func (wm WtMod) OpenWorktree(w Worktree) {
	if r := wm.WtRepo(w); r != nil {
		wm.a.JumpRepo(slices.Index(wm.a.Ws.Repos, r))
		return
	}
	if w.Prunable {
		wm.a.Ws.Toast = i18n.Tf("%s 的目录已经不在了", w.Name())
		return
	}
	wm.repos().AddRepoDirs([]string{w.Path}, func(errs []string) {
		if len(errs) > 0 {
			wm.a.Fail(i18n.T("打开工作树失败"), errors.New(errs[0]))
			return
		}
		if r := wm.a.Ws.Current(); r != nil {
			wm.a.JumpRepo(wm.a.Ws.Selected)
		}
	})
}

// OpenMainRepo 是链接工作树的"打开主仓库"。
func (wm WtMod) OpenMainRepo(r *Repo) {
	if r.Wt.MainRoot == "" {
		return
	}
	if i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Main }); i >= 0 {
		wm.OpenWorktree(r.Wt.List[i])
	}
}

// wtRev 是右栏看一个工作树的历史时从哪读：有分支就是那个分支（工作树里提交了也跟着），分离 HEAD 是它的哈希。
func wtRev(w git.Worktree) string {
	if w.Branch != "" {
		return "refs/heads/" + w.Branch
	}
	return w.Head
}

// wtName 是工作树在右栏标题里的名字：分支，分离 HEAD 写"分离 HEAD · 短哈希"。
func wtName(w git.Worktree) string {
	if w.Branch != "" {
		return w.Branch
	}
	return WtDetachedName(w.Head)
}

// WtDetachedName 是分离 HEAD 的工作树显示的名字。
func WtDetachedName(head string) string {
	return i18n.Tf("分离 HEAD · %s", git.Short(head))
}

// ---- 写操作 ----

// 工作树对话框的种类。
const (
	WtNew    = iota // 新建工作树
	WtLock          // 锁定（填原因）
	WtRemove        // 移除（勾"同时删除分支"）
)

// WorktreeDialog 是新建 / 锁定 / 移除工作树的对话框。
type WorktreeDialog struct {
	Kind int
	Repo *Repo
	Wt   Worktree // 锁定、移除的那个

	NewBranch bool   // 新建：建一个新分支（否则检出一个已有的本地分支）
	Name      string // 新分支的名字
	Existing  string // 已有的本地分支
	Base      string // 新分支的起点：空为当前 HEAD，或一个分支名
	Dir       string // 工作树的目录
	DirEdited bool   // 用户改过目录：分支名再变就不跟着改
	OpenAfter bool   // 建好后在工作区中打开

	Reason       string // 锁定的原因（可空）
	DeleteBranch bool   // 移除后同时删除它的分支

	dirAsked   string // 最后一次叫后台看的目录（WtDirExists）
	dirSeen    string // dirExists 是后台对哪个目录看的
	dirExists  bool
	dirProbing core.Latest // 只认最后一次
}

// NewWorktree 打开"新建工作树"对话框：默认建新分支、从当前 HEAD、目录是仓库旁边的 <仓库名>-<分支最后一段>。
func (wm WtMod) NewWorktree(r *Repo) {
	if r == nil || r.Plain || !r.Loaded || r.Err != nil {
		return
	}
	wm.win().ShowDialog(&WorktreeDialog{Kind: WtNew, Repo: r, NewBranch: true, OpenAfter: true})
	wm.WtDirFollow()
}

// WtDlg 是开着的工作树对话框，没开为 nil。
func (wm WtMod) WtDlg() *WorktreeDialog { return Top[*WorktreeDialog](wm.a) }

// WtGone 是锁定 / 移除对话框里的那个工作树已经不在仓库的工作树列表里了（终端里或另一个窗口移除了）：
// 对话框该关掉，确认了也不跑注定失败的 git（不然还会接着问"强制移除"）。
func (wm WtMod) WtGone(d *WorktreeDialog) bool {
	return d.Kind != WtNew && !slices.ContainsFunc(d.Repo.Wt.List, func(w Worktree) bool { return w.Path == d.Wt.Path })
}

// WtBranch 是对话框里要检出的分支：新建的名字或选的已有分支。
func (d *WorktreeDialog) WtBranch() string {
	if d.NewBranch {
		return strings.TrimSpace(d.Name)
	}
	return d.Existing
}

// WtDirFollow 在分支变了之后（用户没改过目录时）把目录换成默认的。
func (wm WtMod) WtDirFollow() {
	d := wm.WtDlg()
	if d == nil || d.DirEdited || d.Repo == nil {
		return
	}
	d.Dir = WtDefaultDir(d.Repo, d.WtBranch())
}

// WtDefaultDir 是新工作树的默认目录：主仓库旁边的 <主仓库名>-<分支最后一段>（照 atlas / atlas-fix-io 的习惯）。
func WtDefaultDir(r *Repo, branch string) string {
	main := r.Root
	if r.Wt.Linked && r.Wt.MainRoot != "" {
		main = r.Wt.MainRoot
	}
	seg := branch[strings.LastIndexByte(branch, '/')+1:]
	if seg == "" {
		seg = "worktree"
	}
	return filepath.Join(filepath.Dir(main), filepath.Base(main)+"-"+seg)
}

// WtDirExists 是对话框里的目录已经有东西了（不让建）。画对话框时调，不碰磁盘：目录变了叫后台看一次（挂死的网络卷
// 不卡打字），看完刷一帧；还没看完的先当没有（git worktree add 自己也不往不空的目录里建）。
func (wm WtMod) WtDirExists() bool {
	d := wm.WtDlg()
	if d == nil {
		return false
	}
	dir := strings.TrimSpace(d.Dir)
	if dir != d.dirAsked {
		d.dirAsked = dir
		if dir != "" {
			core.GoLatest(&d.dirProbing, wsScope(wm.a), func(context.Context) (bool, error) {
				_, err := os.Lstat(dir)
				return err == nil, nil
			}, func(ok bool, _ error) { d.dirSeen, d.dirExists = dir, ok })
		}
	}
	return dir != "" && d.dirSeen == dir && d.dirExists
}

// WtCanCreate 是新建对话框里填的能建：有分支（不以 - 开头）、目录是绝对路径且还不存在。
func (wm WtMod) WtCanCreate() bool {
	d := wm.WtDlg()
	if d == nil {
		return false
	}
	dir := strings.TrimSpace(d.Dir)
	branch := d.WtBranch()
	return branch != "" && !strings.HasPrefix(branch, "-") && filepath.IsAbs(dir) && !wm.WtDirExists()
}

// CreateWorktree 按对话框建工作树（git worktree add），建好后（勾着的话）在工作区中打开。
func (wm WtMod) CreateWorktree() {
	d := wm.WtDlg()
	if d == nil || d.Repo == nil || !wm.WtCanCreate() {
		return
	}
	r := d.Repo
	wm.win().Dismiss(d)
	dir := filepath.Clean(strings.TrimSpace(d.Dir))
	branch := d.WtBranch()
	args := []string{"worktree", "add"}
	if d.NewBranch {
		args = append(args, "-b", branch, "--end-of-options", dir)
		if d.Base != "" {
			args = append(args, "refs/heads/"+d.Base) // 有同名的标签时短名字 git 不肯：ambiguous object name
		}
	} else {
		args = append(args, "--end-of-options", dir, branch)
	}
	wm.ops().RunOpThen(r, i18n.Tf("新建工作树 %s", branch), func(string) {
		if !d.OpenAfter {
			return
		}
		wm.repos().AddRepoDirs([]string{dir}, func(errs []string) { // 认仓库根（rev-parse）在后台：目录可能在慢的卷上
			if len(errs) > 0 {
				wm.a.Fail(i18n.T("打开工作树失败"), errors.New(errs[0]))
				return
			}
			wm.a.JumpRepo(wm.a.Ws.Selected)
		})
	}, args...)
}

// LockWorktree 打开"锁定工作树"对话框（填原因，可空）。
func (wm WtMod) LockWorktree(r *Repo, w Worktree) {
	wm.win().ShowDialog(&WorktreeDialog{Kind: WtLock, Repo: r, Wt: w})
}

// DoLockWorktree 按对话框锁定（git worktree lock）：锁着的工作树 prune 不清、remove 要强制两次。
func (wm WtMod) DoLockWorktree() {
	d := wm.WtDlg()
	if d == nil {
		return
	}
	wm.win().Dismiss(d)
	if wm.WtGone(d) {
		return
	}
	args := []string{"worktree", "lock"}
	if reason := strings.TrimSpace(d.Reason); reason != "" {
		args = append(args, "--reason="+reason)
	}
	wm.ops().RunOp(d.Repo, i18n.Tf("锁定工作树 %s", d.Wt.Name()), append(args, "--end-of-options", d.Wt.Path)...)
}

// UnlockWorktree 解锁（git worktree unlock）。
func (wm WtMod) UnlockWorktree(r *Repo, w Worktree) {
	wm.ops().RunOp(r, i18n.Tf("解锁工作树 %s", w.Name()), "worktree", "unlock", "--end-of-options", w.Path)
}

// RemoveWorktree 打开"移除工作树"对话框：写着路径、分支、有几处未提交的改动，一个"同时删除分支"的勾（默认不勾）。
func (wm WtMod) RemoveWorktree(r *Repo, w Worktree) {
	if wm.ops().Blocked(RemoveWorktreeWhy(r, w)) {
		return
	}
	wm.win().ShowDialog(&WorktreeDialog{Kind: WtRemove, Repo: r, Wt: w})
}

// DoRemoveWorktree 按对话框移除。它的 HEAD 不在分支上时先数有几个提交别处都没有：移除后它的 reflog 也没了，有就再问一次。
func (wm WtMod) DoRemoveWorktree() {
	d := wm.WtDlg()
	if d == nil {
		return
	}
	wm.win().Dismiss(d)
	if wm.WtGone(d) {
		return
	}
	r, w := d.Repo, d.Wt
	if w.Branch != "" {
		wm.removeWorktree(r, w, d.DeleteBranch, false, nil)
		return
	}
	head := func(ctx context.Context) string { return cmp.Or(git.RevHash(ctx, w.Path, "HEAD"), w.Head) }
	var counted string // 数的是哪个提交：后台写，数完了主线程才读
	core.Go(repoScope(wm.a, r), func(ctx context.Context) (int, error) {
		counted = head(ctx)
		return git.CountLoose(ctx, r.Root, counted)
	}, func(n int, err error) {
		remove := func() { wm.removeWorktree(r, w, d.DeleteBranch, false, wtSame(w, counted, head)) }
		switch {
		case err != nil:
			wm.a.Fail(i18n.T("数提交失败"), err)
		case n == 0:
			remove()
		default:
			wm.a.AskDanger(i18n.Tf("移除工作树 %s？", w.Name()),
				i18n.Tn("它不在分支上，有 %d 个提交哪个分支、标签里都没有，移除后就找不回来了。要留着就先在上面建个分支。", n),
				i18n.T("移除"), remove)
		}
	})
}

// wtSame 是移除工作树之前在后台的核对：look 看到的还是问的时候的 asked。里面可能有 agent 还在干活，问着的时候多出来的
// 提交、改动用户没看到，不能跟着丢。
func wtSame(w Worktree, asked string, look func(ctx context.Context) string) func(ctx context.Context, root string) error {
	return func(ctx context.Context, _ string) error {
		now := look(ctx)
		if ctx.Err() != nil {
			return git.ErrCanceled
		}
		if now != asked {
			return humanErr(i18n.Tf("工作树 %s 里又有了新的提交或改动，这次没做；看一眼再试", w.Name()))
		}
		return nil
	}
}

// wtLook 是工作树 w 现在的样子（强制移除会丢的）：在哪个提交上、哪些文件有改动（未跟踪的逐个列）。读不了的是空的。
func wtLook(ctx context.Context, w Worktree) string {
	out, _ := git.RunCtx(ctx, w.Path, "status", "--porcelain", "--untracked-files=all", "-z")
	return fmt.Sprintf("%s %x", git.RevHash(ctx, w.Path, "HEAD"), sha256.Sum256(out))
}

// removeWorktree 是 git worktree remove，跑之前先在后台核对 check（见 wtSame）。git 因为有改动或锁着不肯时再问一次，点了才 --force；
// 移除了的工作树是工作区里的一段就把那段拿掉、关掉它没改过的文件标签；勾了"同时删除分支"再删分支。
func (wm WtMod) removeWorktree(r *Repo, w Worktree, deleteBranch, force bool, check func(ctx context.Context, root string) error) {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
		if w.Locked {
			args = append(args, "--force") // 锁着的要两个
		}
	}
	args = append(args, "--end-of-options", w.Path)
	label := i18n.Tf("移除工作树 %s", w.Name())
	cmd := opCmdLine(args)
	wm.ops().enqueue(r, &Op{Label: label, Cmd: cmd, Args: args, Check: check, Done: func(out string, err error) {
		switch {
		case errors.Is(err, git.ErrCanceled):
			wm.a.Log(r, cmd, canceledText(out, label, nil), true)
		case err != nil && !force && wtRefused(err):
			wm.a.Log(r, cmd, logText(out, err), true)
			look := func(ctx context.Context) string { return wtLook(ctx, w) }
			core.Go(repoScope(wm.a, r), func(ctx context.Context) (string, error) { return look(ctx), nil }, func(asked string, _ error) {
				wm.a.AskDanger(i18n.Tf("强制移除工作树 %s？", w.Name()),
					i18n.Tf("git 不肯移除：%s\n\n强制移除会丢掉它里面未提交的改动和未跟踪的文件，不能撤销。", err.Error()),
					i18n.T("强制移除"), func() { wm.removeWorktree(r, w, deleteBranch, true, wtSame(w, asked, look)) })
			})
		case err != nil:
			wm.a.Log(r, cmd, logText(out, err), true)
			if !r.Gone() {
				wm.a.Fail(i18n.Tf("%s失败", label), err)
			}
		default:
			wm.a.Log(r, cmd, logText(out, nil), false)
			if r.Gone() {
				return
			}
			wm.a.Ws.Toast = i18n.Tf("%s完成", label)
			wm.dropWorktreeRepo(w)
			if deleteBranch && w.Branch != "" {
				wm.deleteBranch(r, w.Branch, false)
			}
		}
	}})
}

// wtRefused 是 git worktree remove 因为有改动、未跟踪的文件或锁着而不肯（加 --force 就行）。
func wtRefused(err error) bool {
	var ours humanErr // wtSame 说的，里面带着工作树的名字
	msg := err.Error()
	return !errors.As(err, &ours) && (strings.Contains(msg, "--force") || strings.Contains(msg, "-f -f") || strings.Contains(msg, "locked") ||
		strings.Contains(msg, "modified or untracked"))
}

// dropWorktreeRepo 是移除了的工作树在工作区里的那一段：拿掉，关掉它没改过的文件标签（改过的留着，保存会报错）。
func (wm WtMod) dropWorktreeRepo(w Worktree) {
	wr := wm.WtRepo(w)
	if wr == nil {
		return
	}
	for _, d := range slices.Clone(wm.ed().AllDocs()) {
		if d.IsFile() && d.Root == wr.Root && !d.Modified() {
			wm.ed().RemoveDoc(d)
		}
	}
	wm.repos().removeRepo(wr) // 移除前它的写命令已经排不进去了：目录没了
}

// deleteBranch 删掉分支（git branch -d）；没合并的再问一次，点了才 -D。
func (wm WtMod) deleteBranch(r *Repo, branch string, force bool) {
	flag := "-d"
	if force {
		flag = "-D"
	}
	args := []string{"branch", flag, "--end-of-options", branch}
	label := i18n.Tf("删除分支 %s", branch)
	cmd := opCmdLine(args)
	wm.ops().enqueue(r, &Op{Label: label, Cmd: cmd, Args: args, Done: func(out string, err error) {
		wm.a.Log(r, cmd, logText(out, err), err != nil)
		switch {
		case r.Gone() || errors.Is(err, git.ErrCanceled):
		case err != nil && !force && strings.Contains(err.Error(), "not fully merged"):
			wm.a.AskDanger(i18n.Tf("强制删除分支 %s？", branch), i18n.Tf("%s 还没合并进当前分支或它的上游，删掉后它独有的提交只能从 reflog 找回。", branch),
				i18n.T("强制删除"), func() { wm.deleteBranch(r, branch, true) })
		case err != nil:
			wm.a.Fail(i18n.Tf("%s失败", label), err)
		default:
			wm.a.Ws.Toast = i18n.Tf("%s完成", label)
		}
	}})
}

// PruneWorktrees 清理失效的工作树（目录已经没了的那些的记录）：先 git worktree prune --dry-run 列出会清掉哪些，问过再清。
func (wm WtMod) PruneWorktrees(r *Repo) {
	if r == nil || r.Plain {
		return
	}
	root := r.Root
	core.Go(repoScope(wm.a, r), func(ctx context.Context) ([]string, error) {
		return git.PruneList(ctx, root)
	}, func(list []string, err error) {
		if r.Gone() {
			return
		}
		if err != nil {
			wm.a.Fail(i18n.T("清理工作树失败"), err)
			return
		}
		if len(list) == 0 {
			wm.a.Ws.Toast = i18n.T("没有失效的工作树")
			return
		}
		wm.a.Ask(i18n.Tn("清理 %d 个失效的工作树？", len(list)), i18n.Tf("它们的目录已经不在了，清掉的只是 .git/worktrees 里的记录：\n\n%s", strings.Join(list, "\n")),
			i18n.T("清理"), func() { wm.ops().RunOp(r, i18n.T("清理工作树"), "worktree", "prune", "-v") })
	})
}

// WtSetNewBranch 换"新分支 / 已有分支"：换到已有分支还没选时选第一个空着的，目录跟着分支变。
func (wm WtMod) WtSetNewBranch(on bool) {
	d := wm.WtDlg()
	if d == nil {
		return
	}
	d.NewBranch = on
	if free := d.Repo.WtFreeBranches(); !on && d.Existing == "" && len(free) > 0 {
		d.Existing = free[0]
	}
	wm.WtDirFollow()
}

// WtSetBase 选新分支的起点：空为当前 HEAD，或一个分支名。
func (wm WtMod) WtSetBase(base string) {
	if d := wm.WtDlg(); d != nil {
		d.Base = base
	}
}

// WtDirEdited 是用户改了目录：之后分支名再变也不跟着改。
func (wm WtMod) WtDirEdited() {
	if d := wm.WtDlg(); d != nil {
		d.DirEdited = true
	}
}

// WtMod 是工作树模块：添加、移除、切换工作树（25 个方法，原来挂在 App 上）。零值不能用：从 App.Wt() 拿。
type WtMod struct{ a *App }

// Wt 是工作树模块：添加、移除、切换工作树。
func (a *App) Wt() WtMod { return WtMod{a} }

// 工作树模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// wtEdDeps 是工作树模块用的编辑器模块方法。
type wtEdDeps interface {
	AllDocs() []*docs.Doc
	RemoveDoc(d *docs.Doc)
}

func (wm WtMod) ed() wtEdDeps { return wm.a.Ed() }

// wtGitDeps 是工作树模块用的Git 栏模块方法。
type wtGitDeps interface {
	syncWtExpand(r *Repo)
	wtInfoRead(r *Repo, path string)
}

func (wm WtMod) git() wtGitDeps { return wm.a.Git() }

// wtHistDeps 是工作树模块用的历史模块方法。
type wtHistDeps interface {
	ClearRefHistory(r *Repo)
	syncRefHistory(r *Repo)
	viewsWorktree(r *Repo) bool
}

func (wm WtMod) hist() wtHistDeps { return wm.a.Hist() }

// wtOpsDeps 是工作树模块用的Git 操作模块方法。
type wtOpsDeps interface {
	Blocked(why string) bool
	RunOp(r *Repo, label string, args ...string)
	RunOpThen(r *Repo, label string, then func(out string), args ...string)
	enqueue(r *Repo, o *Op)
}

func (wm WtMod) ops() wtOpsDeps { return wm.a.Ops() }

// wtReposDeps 是工作树模块用的仓库模块方法。
type wtReposDeps interface {
	AddRepoDirs(dirs []string, done func(errs []string))
	RefreshRepo(r *Repo, why string)
	removeRepo(r *Repo)
	syncWtWatch(r *Repo)
}

func (wm WtMod) repos() wtReposDeps { return wm.a.Repos() }

// wtTreeDeps 是工作树模块用的文件树模块方法。
type wtTreeDeps interface {
	LoadFiles(r *Repo)
	rowsChanged()
}

func (wm WtMod) tree() wtTreeDeps { return wm.a.Tree() }

// wtWinDeps 是工作树模块用的窗口模块方法。
type wtWinDeps interface {
	Dismiss(d Dialog)
	ShowDialog(d Dialog)
}

func (wm WtMod) win() wtWinDeps { return wm.a.Win() }
