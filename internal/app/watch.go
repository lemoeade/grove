package app

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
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

// hintStatusPaths 把增量提示里的目录与保存文件去重合并成路径列表（最多 8 个），供 ReadStatusPaths 走局部 status。
func hintStatusPaths(h repo.FileHints) []string {
	if h.Full || len(h.Dirs)+len(h.Files) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(h.Dirs)+len(h.Files), 8))
	add := func(p string) bool {
		if p == "" {
			return false
		}
		for _, q := range out {
			if files.Under(p, q) {
				return true
			}
		}
		dst := out[:0]
		for _, q := range out {
			if !files.Under(q, p) {
				dst = append(dst, q)
			}
		}
		out = append(dst, p)
		return len(out) <= 8
	}
	for _, d := range h.Dirs {
		if !add(d) {
			return nil
		}
	}
	for _, f := range h.Files {
		if !add(f) {
			return nil
		}
	}
	return out
}

// RefreshAll 在后台重新读所有仓库的状态（⌘R、启动）。
func (rm ReposMod) RefreshAll(why string) {
	rm.a.Ws.life.lastRefresh = time.Now()
	rm.a.Ed().syncOutside()
	rm.a.Tree().checkWsSettings()
	for _, r := range rm.a.Ws.Repos {
		rm.RefreshRepo(r, why)
	}
}

// RefreshOnFocus 是切回窗口：监听停了（或没开）的仓库重读一次，在监听的不用；开着的仓库外的文件看一遍。
func (rm ReposMod) RefreshOnFocus() {
	rm.a.Ed().syncOutside()
	if time.Since(rm.a.Ws.life.lastRefresh) < 3*time.Second {
		return
	}
	rm.a.Ws.life.lastRefresh = time.Now()
	rm.a.Tree().checkWsSettings()
	for _, r := range rm.a.Ws.Repos {
		if !r.Watching() {
			rm.RefreshRepo(r, WhyFocus)
		}
	}
}

// RefreshRepo 在后台重读仓库的状态和分支；文件树和（不是只有文件变了时）历史已经读过的也重读；
// 跟着更新这个仓库的文件标签和 Diff 标签。正在读的时候又来一次，就等这次读完再读一遍，变化不会丢。
// 文件树：只有监听报的工作区变化和保存时按 r.hints 只看变了的地方（treediff.go），别的原因整棵读。
func (rm ReposMod) RefreshRepo(r *Repo, why string) {
	r.SetLastWhy(why)
	if why != WhyWatchFiles && why != WhySave {
		r.Hints().Full = true
	}
	if r.Loading {
		if r.Again() == "" || filesOnly(r.Again()) {
			r.SetAgain(why)
		}
		return
	}
	r.BeginLoad(time.Now())
	ld := rm.planLoad(r, why)
	core.Go(repoScope(rm.a, r), func(context.Context) (repoRead, error) { return ld.read() }, ld.apply)
	if !filesOnly(why) && rm.a.Hist().historyActive(r) {
		rm.a.Hist().reloadHistory(r, why == WhyManual)
	}
	if ld.inc == nil && (FilesOf(r).Loaded || FilesOf(r).Loading) {
		rm.a.Tree().LoadFiles(r)
	}
}

// refreshDelta 是读完一个仓库带来的变化，afterRefresh 按它让各模块跟上。
type refreshDelta struct {
	first     bool      // 第一次读完
	moved     bool      // 切了分支
	extra     bool      // 这次读了 HEAD、合并、stash、子模块、worktree（不是只有工作区的文件变了）
	checkBase bool      // 文件标签是否需要重新比对 HEAD 基准（HEAD 变了、首次加载或文件改名等）
	failed    bool      // 读状态出错（r.Status 已清空）
	plain     bool      // 读到的是普通文件夹
	wts       wtList    // extra 时读到的 worktree
	inc       *treeDiff // 文件树只看变了的地方；nil 是没在读文件树或整棵重读
}

// afterRefresh 是读完一个仓库（新状态已经放进 r）之后各模块跟上的流水线，顺序是有意的，别打乱：
// 语言服务器换分支 → Git 面板丢掉没了的 stash、文件树换子模块状态 → 跟上进行中的 rebase 和放回时有冲突的贮藏 → 历史的选中留在原来那行 →
// 普通文件夹 / 仓库互换 → worktree → 引用历史 → 文件树的增量 → 改动标记 → 这个仓库的标签 → 标签的 .editorconfig → Git 面板的选中。
func (rm ReposMod) afterRefresh(r *Repo, d refreshDelta) {
	if d.moved {
		rm.a.LSP().LSPReloadRoot(r.Root) // langclient
	}
	if d.extra || d.failed || d.plain {
		syncStashOpen(r)                            // gitpanel
		FilesOf(r).SetSubs(subStates(r.Extra.Subs)) // filetree
	}
	if d.extra && !d.failed {
		rm.a.Ops().followRebase(r)  // rebase
		rm.a.Ops().followPutBack(r) // stash
	}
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
	FilesOf(r).Version++               // 文件树上的改动标记跟着状态变
	rm.a.Ed().syncDocs(r, d.checkBase) // editors
	rm.a.Ed().syncRules()              // editors
	rm.a.Git().syncChangeSel()         // gitpanel
}

// refreshSaved 是保存了 d（写回了磁盘）：重读它仓库的状态，文件树只看这一个文件。
func (rm ReposMod) refreshSaved(d *docs.Doc) {
	if r := rm.a.RepoFor(d.Root); r != nil {
		r.Hints().NoteFile(d.Rel)
		rm.RefreshRepo(r, WhySave)
		rm.a.Search().SearchFilesChanged(r, []string{d.Rel}, false)
		rm.a.LSP().SymbolFilesChanged(r, []string{d.Rel}, false)
	}
	rm.a.Probs().LintSaved(d) // 保存时检查：开着才跑
	rm.a.LSP().LSPSaved(d)    // 交给语言服务器的：发 didSave
}

// setPlain 是读状态时发现仓库成了普通文件夹（本来就不是仓库，或 .git 被删了），或普通文件夹 git init 了。
// 第一次读状态就发现的只记下来（文件树、监听自己会按普通文件夹读和开）；读过之后变的，文件树换种方式重读、
// 历史清掉（重新要的时候再读）、监听按新的样子重开。
func (rm ReposMod) setPlain(r *Repo, plain, first bool) {
	r.Plain = plain
	rm.a.Tree().rowsChanged()
	if first {
		return
	}
	if FilesOf(r).Loaded || FilesOf(r).Loading {
		rm.a.Tree().LoadFiles(r)
	}
	rm.a.Hist().resetHistory(r)
	if r.WatchStarting() {
		unwatchAsync(r)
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

// watchRepo 在后台给仓库开监听（rev-parse、读忽略的目录要几十毫秒，不卡界面）。
func (rm ReposMod) watchRepo(r *Repo) {
	if !rm.a.Ws.life.watching || r.WatchStarting() {
		return
	}
	r.BeginWatch()
	up := rm.a.W.Update // 监听的回调也用它
	// 不挂仓库的 scope：开好了却过期的监听要在主线程上关掉
	core.Go(keepScope(rm.a), func(context.Context) (*watch.Watcher, error) {
		onChange := func(c watch.Change) {
			up(func() {
				if r.Watching() {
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
		case !rm.a.Ws.life.watching || !r.WatchStarting() || !slices.Contains(rm.a.Ws.Repos, r): // 等的时候关了窗口或移除了仓库
			core.Spawn(func() { w.Close() })
		default:
			r.SetWatcher(w)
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
		rm.a.LSP().LSPFilesChanged(r, c) // 先记下文件树原来的路径（RefreshRepo 会换掉）
	}
	r.Hints().Note(c)
	rm.RefreshRepo(r, why)
	if c.Files {
		rm.a.Search().SearchFilesChanged(r, c.Dirs, c.Full)
		rm.a.LSP().SymbolFilesChanged(r, c.Dirs, c.Full)
		rm.a.Probs().FilesChanged(r, c.Dirs, c.Full)
		rm.wtTouched(r)
	}
}

// watchStopped 是仓库的监听停了或没开起来：记进输出栏，之后靠切回窗口和 ⌘R 刷新。
func (rm ReposMod) watchStopped(r *Repo, err error) {
	if w := r.EndWatch(); w != nil {
		core.Spawn(func() { w.Close() }) // 等它的 goroutine 退出，别在主线程上等
	}
	if slices.Contains(rm.a.Ws.Repos, r) {
		rm.a.Log(r, i18n.T("文件监听停了"), KeyHint("git.refresh", "%s\n之后切回窗口或按 %s 刷新。", "%s\n之后切回窗口或运行“刷新所有仓库”。", err.Error()), true)
	}
}

// unwatchAsync 停掉仓库 r 的监听与工作树监听；watcher.Close 放到后台，不阻塞主线程。
func unwatchAsync(r *Repo) {
	if w := r.EndWatch(); w != nil {
		core.Spawn(func() { w.Close() })
	}
	r.Wt.StopWatch()
}

// stopWatching 停掉所有监听（关窗口）。
func (rm ReposMod) stopWatching() {
	rm.a.Ws.life.watching = false
	for _, r := range rm.a.Ws.Repos {
		unwatchAsync(r)
	}
}

// ---- 未跟踪目录（Git 栏的未跟踪目录行里的文件，见 untracked.go）：读状态时另外列，列不完的贴上状态后补上 ----

// dirWait 是状态读完、分支那几样也读完以后，最多再等列未跟踪目录多久：等不到就先贴上状态（目录先用上一次列的），列完再补。
const dirWait = 50 * time.Millisecond

// dirLists 是在后台列的未跟踪目录（git.ListUntrackedDirs 的结果）。
type dirLists struct {
	files map[string][]string
	more  map[string]bool
	err   error
}

// listDirs 在后台列 st 里的未跟踪目录。
func listDirs(ctx context.Context, r *Repo, st git.Status) dirLists {
	var dl dirLists
	dl.files, dl.more, dl.err = git.ListUntrackedDirs(ctx, r.Root, st)
	if dl.err != nil && !errors.Is(dl.err, git.ErrCanceled) {
		log.Printf("列 %s 的未跟踪目录: %v", r.Root, dl.err)
	}
	return dl
}

// waitDirs 等 dirs（nil 是没有要列的）最多 dirWait：等到了返回结果，没等到返回还要等的 late。
func waitDirs(dirs chan dirLists) (dl dirLists, late chan dirLists) {
	if dirs == nil {
		return dl, nil
	}
	t := time.NewTimer(dirWait)
	defer t.Stop()
	select {
	case dl = <-dirs:
		return dl, nil
	case <-t.C:
		return dl, dirs
	}
}

// lateDirs 是这次贴上去的状态里的未跟踪目录还没列完：列完了、状态还是这一次的（LoadedAt 没变）就补上。
func (rm ReposMod) lateDirs(r *Repo, late chan dirLists) {
	at := r.LoadedAt
	core.Go(repoScope(rm.a, r), func(ctx context.Context) (dirLists, error) {
		select {
		case dl := <-late:
			return dl, nil
		case <-ctx.Done():
			return dirLists{}, ctx.Err()
		}
	}, func(dl dirLists, err error) {
		if err != nil || r.Gone() || r.LoadedAt != at || dl.err != nil { // err 只会是仓库移除了（scope 取消）
			return
		}
		r.Status.DirFiles, r.Status.DirMore = dl.files, dl.more
		rm.a.Git().dirsUpdated(r)
	})
}

// keepDirs 是新状态 st 里的未跟踪目录先用 old 里列过的（同一个目录），这次的还没列完时不闪成"…"。
func keepDirs(old, st git.Status) (files map[string][]string, more map[string]bool) {
	for _, ch := range st.Changes {
		fs, ok := old.DirFiles[ch.Path]
		if !ch.Dir || !ok {
			continue
		}
		if files == nil {
			files = map[string][]string{}
		}
		files[ch.Path] = fs
		if old.DirMore[ch.Path] {
			if more == nil {
				more = map[string]bool{}
			}
			more[ch.Path] = true
		}
	}
	return files, more
}
