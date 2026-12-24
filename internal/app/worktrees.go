package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// WtMod 是工作树模块：添加、移除、切换工作树。零值不能用：从 App.Wt() 拿。
type WtMod struct{ a *App }

// Wt 是工作树模块：添加、移除、切换工作树。
func (a *App) Wt() WtMod { return WtMod{a} }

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

// setWorktrees 放进读到的工作树列表（主线程，RefreshRepo 读完状态时）：读失败了留着上一次的列表，那一组里写一句
// （appendWorktrees）；套在里面的目录变了就重读文件树；块展开着就重新懒算（算好之前还显示上一次的数）、收着就把算过的
// 扔掉（下次展开再算）；右栏在看的那个工作树没了就不看了。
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
		wm.a.Tree().rowsChanged()
		if FilesOf(r).Loaded || FilesOf(r).Loading {
			wm.a.Tree().LoadFiles(r)
		}
	}
	wm.a.Hist().syncRefHistory(r) // 右栏在看的工作树删了就回到自己的历史，换了分支、HEAD 动了就跟着重读
	wm.a.Git().syncWtExpand(r)    // Git 栏展开着的工作树 HEAD 动了：摘要和文件跟着重读
	if wm.a.Git().wtTracked(r) && len(r.Wt.List) > 0 {
		wm.loadWtInfo(r)
	} else {
		r.Wt.Info, r.Wt.Loading = nil, false // 在算的那轮作废了，不会再来清 Loading
		r.Wt.Gen().Cancel()
	}
	wm.a.Repos().syncWtWatch(r)
}

// clearWorktrees 是仓库成了普通文件夹或读状态失败：没有工作树了。
func (wm WtMod) clearWorktrees(r *Repo) {
	r.Wt.List, r.Wt.Info, r.Wt.Linked, r.Wt.MainRoot, r.Wt.Err, r.Wt.Loading = nil, nil, false, "", nil, false
	r.Wt.Gen().Cancel()
	if r.Wt.SetNested(nil) {
		wm.a.Tree().rowsChanged()
		if FilesOf(r).Loaded || FilesOf(r).Loading {
			wm.a.Tree().LoadFiles(r)
		}
	}
	if wm.a.Hist().viewsWorktree(r) {
		wm.a.Hist().ClearRefHistory(r)
	}
	wm.a.Repos().syncWtWatch(r)
}

// loadWtInfo 在后台算每个工作树的改动数和领先 / 落后（并发 WtConcurrency 路），算好一个放进一个（WtInfo，之前的数留到新的
// 来为止），全算完了才不转圈。新一轮或收起工作树时会经 Latest.NextCtx 立即取消上一轮还在跑的 git 命令。
// 设置里没开"在 Git 栏显示工作树"时不算（WtTracked 是假的时候调用方本来也不调，这里再挡一道）。
func (wm WtMod) loadWtInfo(r *Repo) {
	if !wm.a.W.Shared.Settings.ShowWorktrees {
		return
	}
	root, base := r.Root, wtBase(r)
	sc := repoScope(wm.a, r)
	_, sc.Ctx = r.Wt.Gen().NextCtx(sc.Ctx)
	had := r.Wt.Info
	r.Wt.Info = make(map[string]*WtInfo, len(r.Wt.List))
	left := len(r.Wt.List)
	r.Wt.Loading = left > 0
	sem := make(chan struct{}, WtConcurrency)
	for _, w := range r.Wt.List {
		if old := had[w.Path]; old != nil {
			r.Wt.Info[w.Path] = old
		}
		var info *WtInfo
		core.Do(sc, func(ctx context.Context) {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			info = wtInfo(ctx, root, base, w.Worktree)
		}, func() { // 新的一轮开始了、仓库移除了就不来了
			r.Wt.Info[w.Path] = info
			if left--; left == 0 {
				r.Wt.Loading = false
				wm.a.Git().wtInfoRead(r, "")
			}
		})
	}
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
	wm.a.Repos().RefreshRepo(r, WhyManual)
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

// OpenWorktreeWhy 是"在工作区中打开"不能点的原因：没有目录可打开。已经打开着的总能跳过去。
func (wm WtMod) OpenWorktreeWhy(w Worktree) string {
	switch {
	case wm.WtRepo(w) != nil:
		return ""
	case w.Prunable:
		return i18n.T("目录没了")
	case w.Bare:
		return i18n.T("bare 仓库没有工作目录")
	}
	return ""
}

// OpenWorktree 是"在工作区中打开"：已经是工作区里的一段就跳过去，否则加进来（和添加仓库一样记进 added）。
func (wm WtMod) OpenWorktree(w Worktree) {
	if r := wm.WtRepo(w); r != nil {
		wm.a.JumpRepo(slices.Index(wm.a.Ws.Repos, r))
		return
	}
	if w.Prunable {
		wm.a.SayNot(i18n.Tf("%s 的目录已经不在了", w.Name()))
		return
	}
	wm.a.Repos().AddRepoDirs([]string{w.Path}, func(errs []string) {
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

// wtName 是工作树在右栏标题里的名字：分支，分离 HEAD 写"分离 HEAD · 短哈希"（列表里的是 WtTitle）。
func wtName(w git.Worktree) string {
	if w.Branch != "" {
		return w.Branch
	}
	return git.DetachedName(w.Head)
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
	Existing  string // 已有的分支：本地的，或远程的（origin/x，建一个跟着它的本地分支）
	Base      string // 新分支的起点：空为当前 HEAD，或一个分支名（本地的、远程的）
	Dir       string // 工作树的目录
	DirEdited bool   // 用户改过目录：分支名再变就不跟着改
	OpenAfter bool   // 建好后在工作区中打开

	Reason       string // 锁定的原因（可空）
	DeleteBranch bool   // 移除后同时删除它的分支
	Loss         WtLoss // 移除会丢掉什么：打开时在后台看一次

	dirAsked   string // 最后一次叫后台看的目录（WtDirExists）
	dirSeen    string // dirExists 是后台对哪个目录看的
	dirExists  bool
	dirProbing core.Latest // 只认最后一次
}

// WtLoss 是移除对话框里写的、会丢掉的东西。
type WtLoss struct {
	git.WorktreeLoss
	Read     bool  // 看完了
	Err      error // 没能看清有没有没提交的改动：不强制，有的话 git 自己会拒绝；锁着的、有子模块的非强制不可，不让移除
	LooseErr error // 没能数出提交：不让移除
}

// NewWorktree 打开"新建工作树"对话框：默认建新分支、从当前 HEAD、目录是仓库旁边的 <仓库名>-<分支最后一段>。
func (wm WtMod) NewWorktree(r *Repo) {
	if r == nil || r.Plain || !r.Loaded || r.Err != nil {
		return
	}
	wm.a.Win().ShowDialog(&WorktreeDialog{Kind: WtNew, Repo: r, NewBranch: true, OpenAfter: true})
	wm.WtDirFollow()
}

// WtDlg 是开着的工作树对话框，没开为 nil。
func (wm WtMod) WtDlg() *WorktreeDialog { return Top[*WorktreeDialog](wm.a) }

// WtGone 是锁定 / 移除对话框里的那个工作树已经不在仓库的工作树列表里了（终端里或另一个窗口移除了）：
// 对话框该关掉，确认了也不跑注定失败的 git。
func (wm WtMod) WtGone(d *WorktreeDialog) bool {
	return d.Kind != WtNew && !slices.ContainsFunc(d.Repo.Wt.List, func(w Worktree) bool { return w.Path == d.Wt.Path })
}

// WtBranch 是对话框里要检出的本地分支：新建的名字、选的已有分支；选的是远程分支时是要建的那个。
func (d *WorktreeDialog) WtBranch() string {
	switch {
	case d.NewBranch:
		return strings.TrimSpace(d.Name)
	case d.WtRemote():
		_, name := splitRemote(d.Repo, d.Existing)
		return name
	}
	return d.Existing
}

// WtRemote 是"已有分支"里选的是一个远程分支：本地没有，新建时建一个跟着它的。
func (d *WorktreeDialog) WtRemote() bool {
	b, ok := findBranch(d.Repo, d.Existing)
	return !d.NewBranch && ok && b.Remote
}

// WtBaseRemote 是新分支的起点选的是一个远程分支：新分支不跟着它。
func (d *WorktreeDialog) WtBaseRemote() bool {
	b, ok := findBranch(d.Repo, d.Base)
	return d.NewBranch && ok && b.Remote
}

// findBranch 是 r 里显示成 name 的分支：本地的和远程的写出来一样时认本地的。
func findBranch(r *Repo, name string) (git.Branch, bool) {
	var remote git.Branch
	for _, b := range r.Branches {
		if b.Name == name {
			if !b.Remote {
				return b, true
			}
			remote = b
		}
	}
	return remote, remote.Name != ""
}

// WtBases 是新分支能选的起点："" 是当前 HEAD，然后是本地分支、远程分支。
func WtBases(r *Repo) []string {
	return append([]string{""}, wtNames(r, func(git.Branch, map[string]bool) bool { return true })...)
}

// WtBranches 是"已有分支"能选的：没在别的工作树里检出的本地分支，再是本地还没有的远程分支。
func WtBranches(r *Repo) []string {
	return wtNames(r, func(b git.Branch, local map[string]bool) bool {
		if !b.Remote {
			return b.Worktree == ""
		}
		_, name := splitRemote(r, b.Name)
		return !local[name]
	})
}

// wtNames 是 r 的分支里 ok（拿到分支和全部本地分支的名字）的那些的名字：本地的在前；和本地分支写出来一样的远程分支不列
// （findBranch 认本地的）。
func wtNames(r *Repo, ok func(b git.Branch, local map[string]bool) bool) []string {
	local := map[string]bool{}
	for _, b := range r.Branches {
		if !b.Remote {
			local[b.Name] = true
		}
	}
	var names, remote []string
	for _, b := range r.Branches {
		switch {
		case !ok(b, local) || b.Remote && local[b.Name]:
		case b.Remote:
			remote = append(remote, b.Name)
		default:
			names = append(names, b.Name)
		}
	}
	return append(names, remote...)
}

// WtBaseErr 是起点下面的红字：对话框开着时选的那个分支没了。
func (d *WorktreeDialog) WtBaseErr() string {
	if _, ok := findBranch(d.Repo, d.Base); !d.NewBranch || d.Base == "" || ok {
		return ""
	}
	return i18n.T("这个分支刚刚被删掉了，换一个")
}

// WtBranchErr 是已有分支下面的红字：对话框开着时选的那个没了、在别处检出了，或远程的那个本地已经有了。
func (d *WorktreeDialog) WtBranchErr() string {
	if d.NewBranch || d.Existing == "" {
		return ""
	}
	switch b, ok := findBranch(d.Repo, d.Existing); {
	case !ok:
		return i18n.T("这个分支刚刚被删掉了，换一个")
	case b.Remote && HasBranch(d.Repo, d.WtBranch()):
		return i18n.Tf("本地已经有 %s 了，选本地的那个", d.WtBranch())
	case b.Remote:
		return BranchNameErr(d.Repo, d.WtBranch(), "")
	case b.Worktree != "":
		return i18n.T("这个分支刚刚在别的工作树里检出了，换一个")
	}
	return ""
}

// WtDirFollow 在分支变了之后（用户没改过目录时）把目录换成默认的。
func (wm WtMod) WtDirFollow() {
	d := wm.WtDlg()
	if d == nil || d.DirEdited || d.Repo == nil {
		return
	}
	d.Dir = files.Tilde(WtDefaultDir(d.Repo, d.WtBranch()))
}

// WtDir 是目录框里填的目录：~ 换成家目录，多余的 / 去掉；没填是空的，写的不是绝对路径照样返回（WtCanCreate 不让建）。
func (d *WorktreeDialog) WtDir() string {
	dir := untilde(strings.TrimSpace(d.Dir))
	if dir == "" {
		return ""
	}
	return filepath.Clean(dir)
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
	dir := d.WtDir()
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

// WtNameErr 是新分支的名字框下面的红字（BranchNameErr）；检出已有分支时没有这个框。
func (d *WorktreeDialog) WtNameErr() string {
	if !d.NewBranch {
		return ""
	}
	return BranchNameErr(d.Repo, strings.TrimSpace(d.Name), "")
}

// WtDirErr 是目录框下面的红字。
func (wm WtMod) WtDirErr() string {
	d := wm.WtDlg()
	if d == nil {
		return ""
	}
	switch dir := d.WtDir(); {
	case dir == "":
	case !filepath.IsAbs(dir):
		return i18n.T("要写绝对路径")
	case wm.WtDirExists():
		return i18n.T("这个目录已经有了")
	}
	return ""
}

// WtCreateWhy 是新建对话框的"新建"为什么点不了，"" 是能点：分支、起点、目录里第一样没填、填得不对的。
func (wm WtMod) WtCreateWhy() string {
	d := wm.WtDlg()
	if d == nil {
		return ""
	}
	switch {
	case d.NewBranch && d.WtBranch() == "":
		return i18n.T("还没填分支名")
	case d.WtBranch() == "":
		return i18n.T("还没选分支")
	}
	for _, msg := range []string{d.WtNameErr(), d.WtBaseErr(), d.WtBranchErr()} {
		if msg != "" {
			return msg
		}
	}
	if d.WtDir() == "" {
		return i18n.T("还没填目录")
	}
	return wm.WtDirErr()
}

// WtCanCreate 是新建对话框里填的能建。
func (wm WtMod) WtCanCreate() bool { return wm.WtDlg() != nil && wm.WtCreateWhy() == "" }

// CreateWorktree 按对话框建工作树（git worktree add），建好后（勾着的话）在工作区中打开。
func (wm WtMod) CreateWorktree() {
	d := wm.WtDlg()
	if d == nil || d.Repo == nil || !wm.WtCanCreate() {
		return
	}
	r := d.Repo
	wm.a.Win().Dismiss(d)
	dir := d.WtDir()
	branch := d.WtBranch()
	// 分支写全名：有同名的标签时短名字 git 不肯，ambiguous object name
	args := []string{"worktree", "add"}
	switch {
	case d.NewBranch && d.Base == "":
		args = append(args, "-b", branch, "--end-of-options", dir)
	case d.WtBaseRemote(): // 不跟着起点：名字不一样，推送时 git 会拒绝，要的是推成自己的名字
		args = append(args, "--no-track", "-b", branch, "--end-of-options", dir, "refs/remotes/"+d.Base)
	case d.NewBranch:
		args = append(args, "-b", branch, "--end-of-options", dir, "refs/heads/"+d.Base)
	case d.WtRemote():
		args = append(args, "--track", "-b", branch, "--end-of-options", dir, "refs/remotes/"+d.Existing)
	default:
		args = append(args, "--end-of-options", dir, branch)
	}
	wm.a.Ops().RunOpThen(r, i18n.Tf("新建工作树 %s", branch), func(string) {
		if !d.OpenAfter {
			return
		}
		wm.a.Repos().AddRepoDirs([]string{dir}, func(errs []string) { // 认仓库根（rev-parse）在后台：目录可能在慢的卷上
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
	wm.a.Win().ShowDialog(&WorktreeDialog{Kind: WtLock, Repo: r, Wt: w})
}

// DoLockWorktree 按对话框锁定（git worktree lock）：锁着的工作树 prune 不清、remove 要强制两次。
func (wm WtMod) DoLockWorktree() {
	d := wm.WtDlg()
	if d == nil {
		return
	}
	wm.a.Win().Dismiss(d)
	if wm.WtGone(d) {
		return
	}
	args := []string{"worktree", "lock"}
	if reason := strings.TrimSpace(d.Reason); reason != "" {
		args = append(args, "--reason="+reason)
	}
	wm.a.Ops().RunOp(d.Repo, i18n.Tf("锁定工作树 %s", d.Wt.Name()), append(args, "--end-of-options", d.Wt.Path)...)
}

// UnlockWorktree 解锁（git worktree unlock）。
func (wm WtMod) UnlockWorktree(r *Repo, w Worktree) {
	wm.a.Ops().RunOp(r, i18n.Tf("解锁工作树 %s", w.Name()), "worktree", "unlock", "--end-of-options", w.Path)
}

// RemoveWorktree 打开"移除工作树"对话框：写着会丢掉几处改动、几个提交（打开时在后台看，看完才能点），一个"同时删除分支"的勾
// （默认不勾）。
func (wm WtMod) RemoveWorktree(r *Repo, w Worktree) {
	if wm.a.Ops().Blocked(RemoveWorktreeWhy(r, w)) {
		return
	}
	d := &WorktreeDialog{Kind: WtRemove, Repo: r, Wt: w}
	wm.a.Win().ShowDialog(d)
	core.Go(repoScope(wm.a, r), func(ctx context.Context) (l WtLoss, _ error) {
		l.WorktreeLoss, l.Err, l.LooseErr = git.ReadWorktreeLoss(ctx, r.Root, w.Worktree)
		l.Read = true
		return l, nil
	}, func(l WtLoss, _ error) { d.Loss = l })
}

// removeAt 是合并完的提示上的"移除工作树…"：照旧打开对话框问。提示还在时那个工作树已经没了的不做。
func (wm WtMod) removeAt(r *Repo, path string) {
	if i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Path == path }); i >= 0 {
		wm.RemoveWorktree(r, r.Wt.List[i])
	}
}

// WtRemoveWhy 是移除对话框的"移除"为什么点不了，"" 是能点：还没看完里面有什么会丢，没能数出提交，锁着又没能看清改动。
func (wm WtMod) WtRemoveWhy() string {
	switch d := wm.WtDlg(); {
	case d == nil:
		return ""
	case !d.Loss.Read:
		return i18n.T("正在看里面有什么会丢…")
	case d.Loss.LooseErr != nil:
		return i18n.T("没能数出有几个提交只在这里")
	case d.Loss.Err != nil && d.Loss.Force: // 要强制的，git 就不拦了，改动跟着丢；下面锁着的也是
		return i18n.T("里面有子模块，没能看清有没有会丢的")
	case d.Loss.Err != nil && d.Wt.Locked:
		return i18n.T("没能看清里面有没有改动，锁着时不能强制移除；先解锁")
	}
	return ""
}

// WtForce 是移除时要给 git 几个 --force：有没提交的改动、有子模块的一个，锁着的两个。
func (d *WorktreeDialog) WtForce() int {
	switch {
	case d.Wt.Locked:
		return 2
	case d.Loss.Dirty > 0 || d.Loss.Force:
		return 1
	}
	return 0
}

// openIn 是工作区里目录在工作树 w 里的那几段：它自己、里面打开着的子模块。只比路径、不碰磁盘。
func (wm WtMod) openIn(w Worktree) (rs []*Repo) {
	for _, r := range wm.a.Ws.Repos {
		if r.InWorktree(w) {
			rs = append(rs, r)
		}
	}
	return rs
}

// WtCloses 是移除时跟着关掉的：它（和里面的子模块）在工作区里打开的那一段、里面在跑的命令。没有打开是空的。
func (wm WtMod) WtCloses(w Worktree) string {
	rs := wm.openIn(w)
	if len(rs) == 0 {
		return ""
	}
	var jobs []string
	for _, r := range rs {
		jobs = append(jobs, wm.a.Term().repoJobs(r)...)
	}
	line := i18n.T("它在工作区里打开的那一段和标签也会关掉。")
	if slices.ContainsFunc(rs, func(r *Repo) bool { return !r.IsWorktree(w) }) {
		line = i18n.T("它和里面的子模块在工作区里打开的段和标签也会关掉。")
	}
	if slices.ContainsFunc(wm.a.Ed().AllDocs(), func(d *docs.Doc) bool {
		return d.IsFile() && d.Modified() && slices.ContainsFunc(rs, func(r *Repo) bool { return r.Root == d.Root })
	}) {
		line = i18n.Sentences(line, i18n.T("没保存的标签留着。"))
	}
	if len(jobs) > 0 {
		line = i18n.Sentences(line, jobMessage(jobs))
	}
	return line
}

// DoRemoveWorktree 按对话框移除：会丢什么都写在那里了，不再问；锁着的再确认一次（锁定的对话框里这么说的）。
func (wm WtMod) DoRemoveWorktree() {
	d := wm.WtDlg()
	if d == nil {
		return
	}
	if wm.WtGone(d) {
		wm.a.Win().Dismiss(d)
		return
	}
	if wm.WtRemoveWhy() != "" {
		return
	}
	wm.a.Win().Dismiss(d)
	r, w := d.Repo, d.Wt
	if !w.Locked {
		wm.removeWorktree(d)
		return
	}
	why := i18n.T("它锁着，没写原因。")
	if w.LockReason != "" {
		why = i18n.Tf("它锁着，原因是“%s”。", w.LockReason)
	}
	wm.a.AskDanger(wm.a.inRepo(r, i18n.Tf("强制移除工作树 %s？", w.Name())), i18n.Sentences(why, i18n.T("锁着的工作树要强制才能移除。")),
		i18n.T("强制移除"), func() { wm.removeWorktree(d) })
}

// wtSame 是移除工作树之前在后台的核对：它还是对话框里看的时候的样子（mark，空的是没看清、不核对）。里面可能有 agent
// 还在干活，问着的时候多出来的提交、改动用户没看到，不能跟着丢。
func wtSame(w Worktree, mark string) func(ctx context.Context, root string) error {
	if mark == "" {
		return nil
	}
	return func(ctx context.Context, _ string) error {
		now, err := git.WorktreeMark(ctx, w.Worktree)
		switch {
		case ctx.Err() != nil:
			return git.ErrCanceled
		case err != nil:
			return err
		case now != mark:
			return humanErr(i18n.Tf("工作树 %s 里又有了新的提交或改动，这次没做；看一眼再试", w.Name()))
		}
		return nil
	}
}

// removeWorktree 是 git worktree remove，跑之前先在后台核对里面没有多出新的来（wtSame）。移除了的工作树是工作区里的一段
// 就把那段拿掉、关掉它没改过的文件标签；勾了"同时删除分支"再删分支。
func (wm WtMod) removeWorktree(d *WorktreeDialog) {
	r, w := d.Repo, d.Wt
	// 用户设了 status.showUntrackedFiles=no 的话，git 自己检查有没有改动时也看不到未跟踪的文件，不说一声就连它们一起删了
	args := []string{"-c", "status.showUntrackedFiles=normal", "worktree", "remove"}
	for range d.WtForce() {
		args = append(args, "--force")
	}
	args = append(args, "--end-of-options", w.Path)
	wm.a.Ops().enqueue(r, &Op{Label: i18n.Tf("移除工作树 %s", w.Name()), Cmd: opCmdLine(args), Args: args, Check: wtSame(w, d.Loss.Mark), Then: func(string) {
		wm.dropWorktreeRepo(w)
		if d.DeleteBranch && w.Branch != "" {
			wm.deleteBranch(r, w.Branch, false)
		}
	}})
}

// dropWorktreeRepo 是移除了的工作树在工作区里的那几段（openIn）：拿掉，关掉没改过的文件标签（改过的留着，保存会报错）。
func (wm WtMod) dropWorktreeRepo(w Worktree) {
	for _, wr := range wm.openIn(w) {
		for _, d := range slices.Clone(wm.a.Ed().AllDocs()) {
			if d.IsFile() && d.Root == wr.Root && !d.Modified() {
				wm.a.Ed().RemoveDoc(d)
			}
		}
		wm.a.Repos().removeRepo(wr) // 移除前它的写命令已经排不进去了：目录没了
	}
}

// deleteBranch 删掉分支（git branch -d）；没合并的再问一次，点了才 -D。
func (wm WtMod) deleteBranch(r *Repo, branch string, force bool) {
	flag := "-d"
	if force {
		flag = "-D"
	}
	args := []string{"branch", flag, "--end-of-options", branch}
	label := i18n.Tf("删除分支 %s", branch)
	wm.a.Ops().enqueue(r, &Op{Label: label, Cmd: opCmdLine(args), Args: args, End: func(_ string, err error) Ending {
		if err == nil || force || r.Gone() || !strings.Contains(err.Error(), "not fully merged") {
			return Ending{}
		}
		return Ending{Quiet: true, Next: func() {
			wm.a.AskDanger(wm.a.inRepo(r, i18n.Tf("强制删除分支 %s？", branch)), i18n.Tf("%s 还没合并进当前分支或它的上游，删掉后它独有的提交只能从 reflog 找回。", branch),
				i18n.T("强制删除"), func() { wm.deleteBranch(r, branch, true) })
		}}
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
			wm.a.SayNot(i18n.T("没有失效的工作树"))
			return
		}
		wm.a.Ask(wm.a.inRepo(r, i18n.Tn("清理 %d 个失效的工作树？", len(list))), i18n.Tf("它们的目录已经不在了，清掉的只是 .git/worktrees 里的记录：\n\n%s", strings.Join(list, "\n")),
			i18n.T("清理"), func() { wm.a.Ops().RunOp(r, i18n.T("清理工作树"), "worktree", "prune", "-v") })
	})
}

// WtSetNewBranch 换"新分支 / 已有分支"：换到已有分支还没选时选第一个空着的，目录跟着分支变。
func (wm WtMod) WtSetNewBranch(on bool) {
	d := wm.WtDlg()
	if d == nil {
		return
	}
	d.NewBranch = on
	if !on && d.Existing == "" {
		if names := WtBranches(d.Repo); len(names) > 0 {
			d.Existing = names[0]
		}
	}
	wm.WtDirFollow()
}

// WtDirEdited 是用户改了目录：之后分支名再变也不跟着改。
func (wm WtMod) WtDirEdited() {
	if d := wm.WtDlg(); d != nil {
		d.DirEdited = true
	}
}
