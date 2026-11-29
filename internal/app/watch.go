package app

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/tasks"
	"github.com/lemoeade/grove/internal/watch"
)

// 这个文件是文件监听和重读仓库状态的唯一入口 RefreshRepo：监听到的变化（合并 300 ms）、⌘R、
// 切回窗口（只管监听停了的仓库）、应用里跑完的 git 写命令、保存文件都走它。

// 重读仓库状态的原因（RefreshRepo 的 why，记在 Repo.LastWhy）。
const (
	WhyManual     = "手动刷新"   // ⌘R、Git 栏的刷新按钮、仓库菜单
	WhyFocus      = "切回窗口"   // 监听停了的仓库的兜底
	WhyOpen       = "打开仓库"   // 启动、添加仓库、切到一个没在监听又好久没读的仓库
	WhyOp         = "git 操作" // 应用里跑完的 git 写命令
	WhySave       = "保存"
	WhyFileOp     = "文件操作"    // 应用里新建、重命名、移到废纸篓
	WhyWatchGit   = ".git 变了" // 监听：提交、暂存、切分支、拉取……
	WhyWatchFiles = "文件变了"    // 监听：只是工作区里的文件
)

// filesOnly 是只有工作区文件变了的原因：不用重读历史。
func filesOnly(why string) bool { return why == WhyWatchFiles || why == WhySave || why == WhyFileOp }

// RefreshAll 在后台重新读所有仓库的状态（⌘R、启动）。
func (rm ReposMod) RefreshAll(why string) {
	rm.a.Ws.life.lastRefresh = time.Now()
	rm.a.Tree().checkWsSettings()
	for _, r := range rm.a.Ws.Repos {
		rm.RefreshRepo(r, why)
	}
}

// RefreshOnFocus 是切回窗口：监听停了（或没开）的仓库重读一次，在监听的不用。
func (rm ReposMod) RefreshOnFocus() {
	if time.Since(rm.a.Ws.life.lastRefresh) < 3*time.Second {
		return
	}
	rm.a.Ws.life.lastRefresh = time.Now()
	rm.a.Tree().checkWsSettings()
	for _, r := range rm.a.Ws.Repos {
		if r.bg.watcher == nil {
			rm.RefreshRepo(r, WhyFocus)
		}
	}
}

// repoRead 是 RefreshRepo 在后台读到的一次（状态读失败的错误另外交回去）。
type repoRead struct {
	plain bool
	st    git.Status
	bs    []git.Branch
	tags  []git.Tag
	x     git.Extra
	wts   wtList
	stamp string
	tks   []tasks.Task
	dl    dirLists
	late  chan dirLists // 未跟踪目录还没列完，贴上去之后接着等（lateDirs）
}

// RefreshRepo 在后台重读仓库的状态和分支；文件树和（不是只有文件变了时）历史已经读过的也重读；
// 跟着更新这个仓库的文件标签和 Diff 标签。正在读的时候又来一次，就等这次读完再读一遍，变化不会丢。
// 文件树：只有监听报的工作区变化和保存时按 r.hints 只看变了的地方（treediff.go），别的原因整棵读。
func (rm ReposMod) RefreshRepo(r *Repo, why string) {
	r.bg.LastWhy = why
	if why != WhyWatchFiles && why != WhySave {
		r.bg.hints.full = true
	}
	if r.Loading {
		if r.bg.again == "" || filesOnly(r.bg.again) {
			r.bg.again = why
		}
		return
	}
	r.Loading = true
	extra := !filesOnly(why) || !r.Loaded // 只有工作区的文件变了时 HEAD、合并没变
	wasPlain := r.Plain
	var inc *treeDiff
	if r.Files.Loaded || r.Files.Loading {
		inc = rm.a.Tree().startTreeDiff(r, r.bg.hints)
	}
	r.bg.hints = fileHints{}
	oldStamp := r.bg.taskStamp
	t0 := time.Now()
	core.Go(repoScope(rm.a, r), func(context.Context) (repoRead, error) {
		done := make(chan struct{})
		if inc != nil { // 和下面读状态一起跑，读完由 done 交回来，不单独回主线程
			core.Spawn(func() { inc.run(r.bg.ctx, r.Root); close(done) })
		} else {
			close(done)
		}
		// 普通文件夹每次先看一眼是不是 git init 了；仓库读状态失败再看是不是 .git 没了（或本来就不是仓库）
		plain := wasPlain && git.NotRepo(r.Root)
		var st git.Status
		var err error
		if !plain {
			st, err = git.ReadStatus(r.bg.ctx, r.Root)
			if err != nil && r.bg.ctx.Err() == nil && git.NotRepo(r.Root) {
				plain, err = true, nil
			}
		}
		var dirs chan dirLists // 有未跟踪目录时另外列里面的文件，和下面几样一起跑
		if err == nil && !plain && st.HasDirs() {
			dirs = make(chan dirLists, 1)
			st := st
			core.Spawn(func() { dirs <- listDirs(r, st) }) // 结果从 dirs 交回来（waitDirs / lateDirs）
		}
		var bs []git.Branch
		var tags []git.Tag
		var x git.Extra
		var wts wtList
		if err == nil && !plain {
			bs, _ = git.Branches(r.bg.ctx, r.Root)
			tags, _ = git.ReadTags(r.bg.ctx, r.Root)
			if extra {
				x, _ = git.ReadExtra(r.bg.ctx, r.Root)
				wts = readWorktrees(r.bg.ctx, r.Root, x) // 没有 .git/worktrees 的仓库不跑命令
			}
		}
		stamp := tasks.Stamp(r.Root) // 任务：那几个文件变了才重扫
		var tks []tasks.Task
		if stamp != oldStamp {
			var terr error
			if tks, terr = tasks.Scan(r.Root); terr != nil {
				log.Printf("认 %s 的任务: %v", r.Root, terr)
			}
		}
		<-done
		dl, late := waitDirs(dirs)
		return repoRead{plain, st, bs, tags, x, wts, stamp, tks, dl, late}, err
	}, func(rr repoRead, err error) {
		if r.gone() { // 读的时候移除了仓库、切了工作区（scope 取消也在这里返回）
			r.Loading = false
			return
		}
		plain, st, bs, tags, x, wts := rr.plain, rr.st, rr.bs, rr.tags, rr.x, rr.wts
		stamp, tks, dl, late := rr.stamp, rr.tks, rr.dl, rr.late
		if stamp != oldStamp {
			r.Tasks, r.bg.taskStamp = tks, stamp
			rm.a.Ws.taskVer++
		}
		if err != nil && (r.Err == nil || r.Err.Error() != err.Error()) {
			log.Printf("读 %s 的状态: %v", r.Root, err) // 同一个错只记一次
		}
		first, dirtyRow := !r.Loaded, uncommittedRow(r)
		took := time.Since(t0)
		r.Loading, r.Loaded, r.LoadedAt = false, true, time.Now()
		if late != nil {
			st.DirFiles, st.DirMore = keepDirs(r.Status, st)
			rm.a.Git().lateDirs(r, late)
		} else {
			st.DirFiles, st.DirMore = dl.files, dl.more
		}
		moved := !first && err == nil && r.Err == nil && !plain && r.Status.Branch != st.Branch // 切了分支：语言服务器整个重读
		r.Status, r.Err, r.Branches, r.Tags = st, err, bs, tags
		if err != nil {
			r.Status = git.Status{}
		}
		if extra || err != nil || plain {
			r.Extra = x
		}
		rm.afterRefresh(r, refreshDelta{first: first, moved: moved, extra: extra, failed: err != nil, plain: plain,
			wts: wts, inc: inc, dirtyRow: dirtyRow})
		if again := r.bg.again; again != "" {
			r.bg.again = ""
			rm.RefreshRepo(r, again)
		}
		if first {
			rm.readyStatus(r, took)
		}
	})
	if !filesOnly(why) && r.Hist.active() {
		rm.a.Hist().LoadHistory(r, true)
	}
	if inc == nil && (r.Files.Loaded || r.Files.Loading) {
		rm.a.Tree().LoadFiles(r)
	}
}

// refreshDelta 是读完一个仓库带来的变化，afterRefresh 按它让各模块跟上。
type refreshDelta struct {
	first    bool      // 第一次读完
	moved    bool      // 切了分支
	extra    bool      // 这次读了 HEAD、合并、stash、子模块、worktree（不是只有工作区的文件变了）
	failed   bool      // 读状态出错（r.Status 已清空）
	plain    bool      // 读到的是普通文件夹
	wts      wtList    // extra 时读到的 worktree
	inc      *treeDiff // 文件树只看变了的地方；nil 是没在读文件树或整棵重读
	dirtyRow bool      // 读之前历史的第一行是不是"未提交的改动"
}

// afterRefresh 是读完一个仓库（新状态已经放进 r）之后各模块跟上的流水线，顺序是有意的，别打乱：
// 语言服务器换分支 → Git 面板丢掉没了的 stash、文件树换子模块状态 → 跟上进行中的 rebase → 历史的选中留在原来那行 →
// 普通文件夹 / 仓库互换 → worktree → 引用历史 → 文件树的增量 → 改动标记 → 这个仓库的标签 → Git 面板的选中。
func (rm ReposMod) afterRefresh(r *Repo, d refreshDelta) {
	if d.moved {
		rm.a.LSP().lspReloadRoot(r.Root) // lspclient
	}
	if d.extra || d.failed || d.plain {
		r.syncStashOpen()                        // gitpanel
		r.Files.SetSubs(subStates(r.Extra.Subs)) // filetree
	}
	if d.extra && !d.failed {
		rm.a.Ops().followRebase(r) // rebase
	}
	keepRowSel(r, d.dirtyRow) // history
	if d.plain != r.Plain {
		rm.setPlain(r, d.plain, d.first)
	}
	switch {
	case d.failed || d.plain:
		rm.a.Wt().clearWorktrees(r)
	case d.extra:
		rm.a.Wt().setWorktrees(r, r.Extra, d.wts)
	}
	rm.a.Hist().syncRefHistory(r) // history
	if d.inc != nil {
		rm.a.Tree().applyTreeDiff(r, d.inc) // filetree
	}
	r.Files.Version++          // 文件树上的改动标记跟着状态变
	rm.a.Ed().syncDocs(r)      // editors
	rm.a.Git().syncChangeSel() // gitpanel
}

// refreshSaved 是保存了 d（写回了磁盘）：重读它仓库的状态，文件树只看这一个文件。
func (rm ReposMod) refreshSaved(d *docs.Doc) {
	if r := rm.a.Ed().RepoOf(d); r != nil {
		r.bg.hints.noteFile(d.Rel)
		rm.RefreshRepo(r, WhySave)
		rm.a.Search().SearchFilesChanged(r, []string{d.Rel}, false)
		rm.a.LSP().symFilesChanged(r, []string{d.Rel}, false)
	}
	rm.a.Probs().lintSaved(d) // 保存时检查：开着才跑
	rm.a.LSP().lspSaved(d)    // 交给语言服务器的：发 didSave
}

// setPlain 是读状态时发现仓库成了普通文件夹（本来就不是仓库，或 .git 被删了），或普通文件夹 git init 了。
// 第一次读状态就发现的只记下来（文件树、监听自己会按普通文件夹读和开）；读过之后变的，文件树换种方式重读、
// 历史清掉（重新要的时候再读）、监听按新的样子重开。
func (rm ReposMod) setPlain(r *Repo, plain, first bool) {
	r.Plain = plain
	rm.a.Ws.Tree.rowsChanged()
	if first {
		return
	}
	if r.Files.Loaded || r.Files.Loading {
		rm.a.Tree().LoadFiles(r)
	}
	r.Hist.reset()
	if r.bg.watching {
		r.unwatch()
		rm.watchRepo(r)
	}
}

// StartWatching 给每个仓库开文件监听，之后加进来的仓库也开（Start 里调；测试按需调）。
func (rm ReposMod) StartWatching() {
	rm.a.Ws.life.watching = true
	for _, r := range rm.a.Ws.Repos {
		rm.watchRepo(r)
		rm.syncWtWatch(r)
	}
}

// Watching 是仓库的监听在跑。
func (r *Repo) Watching() bool { return r.bg.watcher != nil }

// watchRepo 在后台给仓库开监听（rev-parse、读忽略的目录要几十毫秒，不卡界面）。
func (rm ReposMod) watchRepo(r *Repo) {
	if !rm.a.Ws.life.watching || r.bg.watching {
		return
	}
	r.bg.watching, r.bg.WatchErr = true, nil
	up := rm.a.W.Update // 监听的回调也用它
	// 不挂仓库的 scope：开好了却过期的监听要在主线程上关掉
	core.Go(keepScope(rm.a), func(context.Context) (*watch.Watcher, error) {
		onChange := func(c watch.Change) {
			up(func() {
				if r.bg.watcher != nil {
					rm.watchChanged(r, c)
				}
			})
		}
		onStop := func(err error) {
			up(func() { rm.watchStopped(r, err) })
		}
		w, err := watch.Start(r.Root, onChange, onStop)
		if err != nil && git.NotRepo(r.Root) {
			w, err = watch.StartPlain(r.Root, onChange, onStop)
		}
		return w, err
	}, func(w *watch.Watcher, err error) {
		switch {
		case err != nil:
			rm.watchStopped(r, err)
		case !rm.a.Ws.life.watching || !r.bg.watching || !slices.Contains(rm.a.Ws.Repos, r): // 等的时候关了窗口或移除了仓库
			w.Close()
		default:
			r.bg.watcher = w
		}
	})
}

// watchChanged 是监听报来一批合并过的变化：记下文件树要看的地方，重读。
func (rm ReposMod) watchChanged(r *Repo, c watch.Change) {
	why := WhyWatchFiles
	if c.Git {
		why = WhyWatchGit
	}
	if c.Files {
		rm.a.LSP().lspFilesChanged(r, c) // 先记下文件树原来的路径（RefreshRepo 会换掉）
	}
	r.bg.hints.note(c)
	rm.RefreshRepo(r, why)
	if c.Files {
		rm.a.Search().SearchFilesChanged(r, c.Dirs, c.Full)
		rm.a.LSP().symFilesChanged(r, c.Dirs, c.Full)
		rm.wtTouched(r)
	}
}

// watchStopped 是仓库的监听停了或没开起来：记进输出栏，之后靠切回窗口和 ⌘R 刷新。
func (rm ReposMod) watchStopped(r *Repo, err error) {
	if r.bg.watcher != nil {
		w := r.bg.watcher
		core.Spawn(func() { w.Close() }) // 等它的 goroutine 退出，别在主线程上等
	}
	r.bg.watcher, r.bg.watching, r.bg.WatchErr = nil, false, err
	if slices.Contains(rm.a.Ws.Repos, r) {
		rm.a.Log(r, i18n.T("文件监听停了"), KeyHint("git.refresh", "%s\n之后切回窗口或按 %s 刷新。", "%s\n之后切回窗口或运行“刷新 Git 状态”。", err.Error()), true)
	}
}

// unwatch 停掉一个仓库的监听（移除仓库）。
func (r *Repo) unwatch() {
	if r.bg.watcher != nil {
		r.bg.watcher.Close()
	}
	r.bg.watcher, r.bg.watching = nil, false
	r.stopWtWatch()
}

// stopWatching 停掉所有监听（关窗口）。
func (rm ReposMod) stopWatching() {
	rm.a.Ws.life.watching = false
	for _, r := range rm.a.Ws.Repos {
		r.unwatch()
	}
}
