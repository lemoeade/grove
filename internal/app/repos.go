package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/repo"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/watch"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是仓库列表的增删和排序：添加仓库、从列表移除、把移除的放回来、拖仓库行 / 上移下移。
// 增删只改应用自己的 state.json；用户的 .code-workspace 只有排顺序（MoveRepo，松手或点了菜单之后）会写，
// 也只换 folders 里那几项的先后。仓库本身不碰。

// AddRepoDir 把一个目录加进列表：目录在哪个 Git 仓库里就加哪个仓库的根
// （只读的 rev-parse），不在仓库里就把它当普通文件夹加进来；已经在列表里的就只是选中它。
// rev-parse 在主线程上跑：只给刚在本机建好的目录（克隆完的）和已经认过一遍的仓库根（打开参数，见 askAdd）用，
// 用户挑的目录走 AddRepoDirs。
func (rm ReposMod) AddRepoDir(dir string) error {
	return rm.addRepoRoot(resolveRepoDir(dir))
}

// AddRepoDirs 是在后台认 dirs 各在哪个仓库（resolveRepoDir；网络卷、冷盘上的不卡界面），认完回主线程一个个加
// （同 AddRepoDir）；done（可为 nil）拿到加不进来的那些的错。换了工作区就不加了。
func (rm ReposMod) AddRepoDirs(dirs []string, done func(errs []string)) {
	core.Go(wsScope(rm.a), func(context.Context) ([]repoDir, error) {
		out := make([]repoDir, len(dirs))
		for i, d := range dirs {
			out[i] = resolveRepoDir(d)
		}
		return out, nil
	}, func(rds []repoDir, err error) {
		if err != nil {
			return
		}
		var errs []string
		for _, rd := range rds {
			if err := rm.addRepoRoot(rd); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if done != nil {
			done(errs)
		}
	})
}

// repoDir 是 resolveRepoDir 认出来的：目录所在仓库的根，或者不在仓库里的普通文件夹本身（plain）。
type repoDir struct {
	root  string
	plain bool
	err   error
}

// resolveRepoDir 用一次只读的 rev-parse 认 dir 在哪个仓库里；报"不是仓库"、dir 又是个还在的目录的，当普通文件夹。
// 目录不在了、git 报别的错（权限、所有者不对……）照常当错。只读磁盘，可以在后台调。
func resolveRepoDir(dir string) repoDir {
	root, err := git.Toplevel(dir)
	if err == nil {
		return repoDir{root: root}
	}
	if strings.Contains(err.Error(), "not a git repository") {
		if fi, serr := os.Stat(dir); serr == nil && fi.IsDir() {
			return repoDir{root: filepath.Clean(dir), plain: true}
		}
	}
	return repoDir{err: err}
}

// addRepoRoot 把认好的 rd 加进列表（主线程）。
func (rm ReposMod) addRepoRoot(rd repoDir) error {
	if rd.err != nil {
		return rd.err
	}
	root, plain := rm.knownRoot(rd.root), rd.plain
	if r := rm.a.RepoFor(root); r != nil {
		rm.a.SelectRepo(slices.Index(rm.a.Ws.Repos, r))
		return nil
	}
	r := repo.New(root)
	at := len(rm.a.Ws.Repos)
	if rm.a.Ws.WsPath != "" && slices.Contains(rm.a.Ws.WsRoots, root) {
		at = rm.wsSlot(root) // 移除过的工作区仓库放回它那组里（两组各排各的，CanMoveRepo）
	}
	rm.a.Ws.Repos = slices.Insert(rm.a.Ws.Repos, at, r)
	if i := slices.Index(rm.a.Ws.Hidden, root); i >= 0 {
		rm.a.Ws.Hidden = slices.Delete(rm.a.Ws.Hidden, i, i+1)
	} else if !slices.Contains(rm.a.Ws.WsRoots, root) && !slices.Contains(rm.a.Ws.Added, root) {
		rm.a.Ws.Added = append(rm.a.Ws.Added, root)
	}
	rm.a.MarkDirty()
	rm.RefreshRepo(r, WhyOpen)
	rm.watchRepo(r)
	rm.wtReposChanged()
	rm.tree().rowsChanged()
	rm.a.SelectRepo(at)
	if plain {
		rm.a.Ws.Toast = i18n.Tf("已添加 %s（不是 Git 仓库）", r.Name)
	}
	return nil
}

// knownRoot 是仓库根 root 在列表、工作区文件里的写法（移除过的也算），没有就是 root：git 报的根解开了符号链接，
// 和工作区里写的不一样时，只比字面会把同一个仓库加成两个、移除过的也换不回来。
func (rm ReposMod) knownRoot(root string) string {
	known := slices.Clone(rm.a.Ws.WsRoots)
	for _, r := range rm.a.Ws.Repos {
		known = append(known, r.Root)
	}
	fi, err := os.Stat(root)
	if err != nil || slices.Contains(known, root) {
		return root
	}
	for _, k := range known {
		if kfi, err := os.Stat(k); err == nil && os.SameFile(fi, kfi) {
			return k
		}
	}
	return root
}

// RemoveRepo 把仓库从列表拿掉并关掉它的终端：工作区里的记成隐藏，
// 自己加的从 added 里删掉。不动仓库本身，也不关它的标签。还有 git 写命令在跑或排队时先问（移除会中断它们）。
func (rm ReposMod) RemoveRepo(r *Repo) {
	if !slices.Contains(rm.a.Ws.Repos, r) {
		return
	}
	// git 操作在跑、终端前台有命令（移除连后台会话一起关）都先问，和关终端、换工作区一样
	var why []string
	ok := i18n.T("移除")
	if r.Ops.Pending() {
		n := len(r.Ops.Queue)
		if r.Running() != nil {
			n++
		}
		why = append(why, i18n.Tn("它还有 %d 条 git 操作在跑或排队，移除会中断它们。", n))
		ok = i18n.T("中断并移除")
	}
	if jobs := rm.term().repoJobs(r); len(jobs) > 0 {
		why = append(why, jobMessage(jobs))
	}
	if len(why) > 0 {
		rm.a.Ask(i18n.Tf("从列表移除 %s？", r.Name), strings.Join(why, "\n"), ok, func() { rm.removeRepo(r) })
		return
	}
	rm.removeRepo(r)
}

func (rm ReposMod) removeRepo(r *Repo) {
	i := slices.Index(rm.a.Ws.Repos, r)
	if i < 0 {
		return
	}
	for _, d := range slices.Clone(rm.ed().AllDocs()) { // 编辑器区的终端标签跟着关（别的标签留着）；RemoveDoc 改 Editor.Docs，拷一份再走
		if isEdTerm(d) && d.Root == r.Root {
			rm.ed().RemoveDoc(d)
		}
	}
	rm.term().killTerms(r) // 后台的会话也关掉（关窗口、换工作区时只断开）
	closeRepo(r, rm.a.W.Proc)
	unwatchAsync(r)
	rm.a.Ws.Repos = slices.Delete(rm.a.Ws.Repos, i, i+1)
	rm.tree().dropUndo(r)
	rm.probs().DropProblems(r.Root)
	rm.lsp().LSPDropRoot(r.Root)
	rm.tree().clearChosen()
	rm.git().clearChosen()
	if j := slices.Index(rm.a.Ws.Added, r.Root); j >= 0 {
		rm.a.Ws.Added = slices.Delete(rm.a.Ws.Added, j, j+1)
	} else if !slices.Contains(rm.a.Ws.Hidden, r.Root) {
		rm.a.Ws.Hidden = append(rm.a.Ws.Hidden, r.Root)
	}
	rm.a.MarkDirty()
	switch {
	case len(rm.a.Ws.Repos) == 0:
		rm.a.Ws.Selected = 0
	case rm.a.Ws.Selected > i:
		rm.a.Ws.Selected--
	case rm.a.Ws.Selected >= len(rm.a.Ws.Repos):
		rm.a.Ws.Selected = len(rm.a.Ws.Repos) - 1
	}
	rm.tree().rowsChanged()
	rm.wtReposChanged()
}

// ShowAllRepos 把移除过的工作区仓库放回来，按工作区文件里的顺序排在前面。
func (rm ReposMod) ShowAllRepos() {
	if len(rm.a.Ws.Hidden) == 0 {
		return
	}
	rm.a.Ws.Hidden = nil
	rm.a.MarkDirty()
	cur := rm.a.Ws.Current()
	ordered := make([]*Repo, 0, len(rm.a.Ws.WsRoots)+len(rm.a.Ws.Repos))
	for _, root := range rm.a.Ws.WsRoots {
		r := rm.a.RepoFor(root)
		if r == nil {
			r = repo.New(root)
			rm.RefreshRepo(r, WhyOpen)
			rm.watchRepo(r)
		}
		ordered = append(ordered, r)
	}
	for _, r := range rm.a.Ws.Repos {
		if !slices.Contains(ordered, r) {
			ordered = append(ordered, r)
		}
	}
	rm.a.Ws.Repos = ordered
	if i := slices.Index(rm.a.Ws.Repos, cur); i >= 0 {
		rm.a.Ws.Selected = i
	}
	rm.wtReposChanged()
	rm.tree().rowsChanged()
}

// InWsFile 是 r 属于工作区自己（.code-workspace 的 folders 里的、打开的文件夹下面找到的），不是"添加仓库"加进来的。
func (rm ReposMod) InWsFile(r *Repo) bool {
	return rm.a.Ws.WsPath != "" && slices.Contains(rm.a.Ws.WsRoots, r.Root)
}

// CanMoveRepo 是仓库 r 能不能挪到 a.Repos 的下标 to：只在同一组里挪（工作区文件里的在前、"添加仓库"加的在后，
// 打开工作区时就是这样排的，各排各的）。
func (rm ReposMod) CanMoveRepo(r *Repo, to int) bool {
	i := slices.Index(rm.a.Ws.Repos, r)
	return i >= 0 && to >= 0 && to < len(rm.a.Ws.Repos) && to != i && rm.InWsFile(rm.a.Ws.Repos[to]) == rm.InWsFile(r)
}

// RepoDrag 是文件树里拖着的仓库行（调顺序）：只有别的仓库行接它（和 TreeDrag 分开，目录行不接）。
type RepoDrag struct{ Repo *Repo }

// wsSlot 是工作区文件里的 root 放回列表时的下标：照文件里的先后插在工作区那组里。
func (rm ReposMod) wsSlot(root string) int {
	k, at := slices.Index(rm.a.Ws.WsRoots, root), 0
	for n, x := range rm.a.Ws.Repos {
		if j := slices.Index(rm.a.Ws.WsRoots, x.Root); j >= 0 && j < k {
			at = n + 1
		}
	}
	return at
}

// RepoNear 是把仓库 r 插到仓库 target 前面（after 为假）/ 后面时 r 的新下标；-1 是不认得。
func (rm ReposMod) RepoNear(r, target *Repo, after bool) int {
	i, j := slices.Index(rm.a.Ws.Repos, r), slices.Index(rm.a.Ws.Repos, target)
	if i < 0 || j < 0 || r == target {
		return -1
	}
	if after {
		j++
	}
	if i < j {
		j-- // 先拿出来再插
	}
	return j
}

// CanMoveRepoNear 是把 r 拖到 target 的上半（after 为假）/ 下半松手会不会挪：同一组里、挪了位置才算（画插入线）。
func (rm ReposMod) CanMoveRepoNear(r, target *Repo, after bool) bool {
	return rm.CanMoveRepo(r, rm.RepoNear(r, target, after))
}

// MoveRepo 把仓库 r 挪到 a.Repos 的下标 to（CanMoveRepo）：文件树、Git 栏、历史的仓库顺序都跟着。
// 工作区文件里的那组写回 .code-workspace 的 folders 顺序（workspace.Reorder：只换那几项，别的原样；写不了就退回去），
// "添加仓库"加的那组记进会话（added 的先后）；打开的是文件夹时它下面找到的那组只改内存。会话里按根路径记的（展开、标签……）不受影响。
func (rm ReposMod) MoveRepo(r *Repo, to int) {
	if !rm.CanMoveRepo(r, to) {
		return
	}
	cur, old := rm.a.Ws.Current(), slices.Clone(rm.a.Ws.Repos)
	i := slices.Index(rm.a.Ws.Repos, r)
	rm.a.Ws.Repos = slices.Insert(slices.Delete(rm.a.Ws.Repos, i, i+1), to, r)
	switch info, err := os.Stat(rm.a.Ws.WsPath); {
	case !rm.InWsFile(r):
		var added []string
		for _, x := range rm.a.Ws.Repos {
			if slices.Contains(rm.a.Ws.Added, x.Root) {
				added = append(added, x.Root)
			}
		}
		rm.a.Ws.Added = added
		rm.a.MarkDirty()
	case err == nil && info.IsDir():
		// 打开的是文件夹：下面找到的仓库没有文件可写，只改内存
	default:
		var roots []string
		for _, x := range rm.a.Ws.Repos {
			if rm.InWsFile(x) {
				roots = append(roots, x.Root)
			}
		}
		err = workspace.Reorder(rm.a.Ws.WsPath, roots)
		if err == nil {
			rm.a.Ws.WsRoots, err = workspace.Load(rm.a.Ws.WsPath)
		}
		if err != nil {
			rm.a.Ws.Repos = old
			rm.a.Fail(i18n.T("没能写工作区文件"), err)
			return
		}
	}
	rm.a.Ws.Selected = max(slices.Index(rm.a.Ws.Repos, cur), 0)
	rm.tree().rowsChanged()
	if !rm.tree().Filtering() {
		if k := rowOf(rm.tree().TreeRows(), r, "", false); k >= 0 {
			rm.tree().setTreeSel(k) // 光标跟着挪过去的仓库行
		}
	}
}

// ChooseRepoDir 弹系统的选目录对话框，把选中的目录加进列表
// （⇧⌘O、"仓库"菜单、侧栏的 + 按钮）。对话框会阻塞，所以在 goroutine 里开。
func (rm ReposMod) ChooseRepoDir() {
	openDialog(rm.a, rm.a.W.Win, mygo.OpenDialogOptions{
		Title:       i18n.T("添加仓库"),
		Message:     i18n.T("选 Git 仓库的根目录（选了子目录也会用它所在的仓库），或任意文件夹"),
		ButtonLabel: i18n.T("添加"),
		Directory:   true,
		Multiple:    true,
	}, func(paths []string) {
		rm.AddRepoDirs(paths, func(errs []string) {
			if len(errs) > 0 {
				rm.a.Fail(i18n.T("有目录没加进来"), humanErr(strings.Join(errs, "\n")))
			}
		})
	})
}

// Upstream 是当前分支的上游，没有就是空。
func Upstream(r *Repo) string {
	for _, b := range r.Branches {
		if b.Current {
			return b.Upstream
		}
	}
	return ""
}

// UpDown 是 "↑1 ↓2" 这样的领先 / 落后，都没有为空。
func UpDown(st git.Status) string {
	var parts []string
	if st.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("↑%d", st.Ahead))
	}
	if st.Behind > 0 {
		parts = append(parts, fmt.Sprintf("↓%d", st.Behind))
	}
	return strings.Join(parts, " ")
}

// ChangedIn 是文件在仓库的 git 状态里的字母，0 为没改。
func ChangedIn(r *Repo, rel string) byte {
	if ch, ok := r.Status.ChangeAt(rel); ok {
		return ch.Code
	}
	return 0
}

// ReposMod 是仓库模块：加载和刷新仓库、监听改动、就绪状态（38 个方法，原来挂在 App 上）。零值不能用：从 App.Repos() 拿。
type ReposMod struct{ a *App }

// Repos 是仓库模块：加载和刷新仓库、监听改动、就绪状态。
func (a *App) Repos() ReposMod { return ReposMod{a} }

// 仓库模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// reposEdDeps 是仓库模块用的编辑器模块方法。
type reposEdDeps interface {
	AllDocs() []*docs.Doc
	RemoveDoc(d *docs.Doc)
	syncDocs(r *Repo, checkBase bool)
	syncOutside()
}

func (rm ReposMod) ed() reposEdDeps { return rm.a.Ed() }

// reposGitDeps 是仓库模块用的Git 栏模块方法。
type reposGitDeps interface {
	clearChosen()
	dirsUpdated(r *Repo)
	syncChangeSel()
	wtInfoRead(r *Repo, path string)
}

func (rm ReposMod) git() reposGitDeps { return rm.a.Git() }

// reposHistDeps 是仓库模块用的历史模块方法。
type reposHistDeps interface {
	historyActive(r *Repo) bool
	reloadHistory(r *Repo, must bool)
	resetHistory(r *Repo)
	syncRefHistory(r *Repo)
}

func (rm ReposMod) hist() reposHistDeps { return rm.a.Hist() }

// reposLSPDeps 是仓库模块用的语言服务模块方法。
type reposLSPDeps interface {
	LSPDropRoot(root string)
	LSPFilesChanged(r *Repo, c watch.Change)
	LSPReloadRoot(root string)
	LSPSaved(d *docs.Doc)
	SymbolFilesChanged(r *Repo, dirs []string, full bool)
}

func (rm ReposMod) lsp() reposLSPDeps { return rm.a.LSP() }

// reposMDDeps 是仓库模块用的 Markdown 模块方法。
type reposMDDeps interface {
	IndentOf(d *docs.Doc) (size int, tabs bool)
}

func (rm ReposMod) md() reposMDDeps { return rm.a.MD() }

// reposOpsDeps 是仓库模块用的Git 操作模块方法。
type reposOpsDeps interface {
	followRebase(r *Repo)
}

func (rm ReposMod) ops() reposOpsDeps { return rm.a.Ops() }

// reposProbDeps 是仓库模块用的问题模块（子包 problems）方法。
type reposProbDeps interface {
	DropProblems(root string)
	FilesChanged(r *Repo, dirs []string, full bool)
	LintSaved(d *docs.Doc)
}

func (rm ReposMod) probs() reposProbDeps { return rm.a.Probs() }

// reposSearchDeps 是仓库模块用的搜索模块方法。
type reposSearchDeps interface {
	SearchFilesChanged(r *Repo, dirs []string, full bool)
}

func (rm ReposMod) search() reposSearchDeps { return rm.a.Search() }

// reposTermDeps 是仓库模块用的终端模块方法。
type reposTermDeps interface {
	killTerms(r *Repo)
	repoJobs(r *Repo) []string
}

func (rm ReposMod) term() reposTermDeps { return rm.a.Term() }

// reposTreeDeps 是仓库模块用的文件树模块方法。
type reposTreeDeps interface {
	Filtering() bool
	TreeRows() []TreeRow
	checkWsSettings()
	clearChosen()
	dropUndo(r *Repo)
	rowsChanged()
	setTreeSel(i int)
}

func (rm ReposMod) tree() reposTreeDeps { return rm.a.Tree() }

// reposTreeFilesDeps 是仓库模块读文件列表（整棵读、按监听到的变化增量对）用的文件树模块方法。
type reposTreeFilesDeps interface {
	LoadFiles(r *Repo)
	applyTreeDiff(r *Repo, d *treeDiff)
	fullTreeDiff(d *treeDiff) *treeDiff
	runTreeDiff(ctx context.Context, d *treeDiff, root string)
	startTreeDiff(r *Repo, h repo.FileHints) *treeDiff
}

func (rm ReposMod) treeFiles() reposTreeFilesDeps { return rm.a.Tree() }

// reposWtDeps 是仓库模块用的工作树模块方法。
type reposWtDeps interface {
	WtRepo(w Worktree) *Repo
	clearWorktrees(r *Repo)
	loadWtInfo(r *Repo)
	setWorktrees(r *Repo, x git.Extra, l wtList)
}

func (rm ReposMod) wt() reposWtDeps { return rm.a.Wt() }
