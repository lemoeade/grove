package repo

import (
	"maps"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/watch"
)

// Worktree 是仓库的一个别的工作树。
type Worktree struct {
	git.Worktree
	Real string    // 解开符号链接的路径（认"已打开"、套在仓库里面的目录用）
	Time time.Time // HEAD 的提交时间（排序用）；读不出来为零
}

// WtInfo 是一个工作树懒算的状态。
type WtInfo struct {
	Dirty         int // 未提交的改动数（git status --porcelain 的条数）
	Ahead, Behind int // 比主工作树的 HEAD 多 / 少几个提交
	Err           error
}

// Worktrees 是一个仓库的 Git 工作树：别的工作树的列表和懒算的信息、自己是不是链接的工作树、算着状态时对各工作树目录的监听。
// 读列表、懒算、开监听在 app（worktrees.go、wtwatch.go）。
type Worktrees struct {
	List     []Worktree            // 这个仓库的别的工作树（不含自己）：主的在最前，别的按提交时间倒序
	Linked   bool                  // 自己是链接的工作树（git worktree add 出来的）
	MainRoot string                // 链接的工作树：主工作树的目录（主仓库是 bare 时为空）
	Info     map[string]*WtInfo    // 工作树路径 → 懒算的改动数、领先 / 落后；nil 为还没算（块展开时算，重读状态时重算）
	Loading  bool                  // 正在算 Info
	Err      error                 // 上一次读工作树列表失败的原因
	gen      core.Latest           // 每次算 Info 一次，旧的结果作废
	nested   []string              // 套在 Root 下面的别的工作树（仓库内路径），文件树不显示
	watch    map[string]*WtWatcher // 算着状态时链接工作树目录的监听，键是 Worktree.Path
}

// Gen 是懒算 Info 的代际：每算一轮 Next，结果回来时 Is 不对就扔掉。
func (w *Worktrees) Gen() *core.Latest { return &w.gen }

// Nested 是套在仓库根下面的别的工作树（仓库内路径，斜杠分隔）：文件树不显示，终端不算在这个仓库里。
func (w *Worktrees) Nested() []string { return w.nested }

// SetNested 换掉套在里面的工作树，变了返回真（文件树要重读）。
func (w *Worktrees) SetNested(n []string) bool {
	if slices.Equal(w.nested, n) {
		return false
	}
	w.nested = n
	return true
}

// WtWatcher 是一个工作树目录的监听：开起来之前 w 是 nil；stop 是已经不要了（开起来了也马上关）。
type WtWatcher struct {
	w    *watch.Watcher
	stop bool
}

// Stopped 是这一条已经不要了（停了，或列表里没了）。
func (e *WtWatcher) Stopped() bool { return e.stop }

// Set 放进后台开好的监听（主线程，没停的时候）。
func (e *WtWatcher) Set(w *watch.Watcher) { e.w = w }

// close 停掉这一条（主线程）：Close 要等监听的 goroutine 退出，放到后台。
func (e *WtWatcher) close() {
	e.stop = true
	if e.w != nil {
		w := e.w
		core.Spawn(func() { w.Close() }) // 只管关掉，不回主线程
		e.w = nil
	}
}

// SyncWatches 让工作树目录的监听和 want（Worktree.Path 的集合）对上：不要了的停掉，返回新要开的那几条
// （路径 → 还没开起来的一条；调用方在后台开好后 Set）。
func (w *Worktrees) SyncWatches(want map[string]bool) map[string]*WtWatcher {
	for p, e := range w.watch {
		if !want[p] {
			e.close()
			delete(w.watch, p)
		}
	}
	var added map[string]*WtWatcher
	for p := range want {
		if _, ok := w.watch[p]; ok {
			continue
		}
		if w.watch == nil {
			w.watch = map[string]*WtWatcher{}
		}
		if added == nil {
			added = map[string]*WtWatcher{}
		}
		e := &WtWatcher{}
		w.watch[p], added[p] = e, e
	}
	return added
}

// StopWatch 停掉所有工作树监听（仓库移除、关窗口）。
func (w *Worktrees) StopWatch() {
	for _, e := range w.watch {
		e.close()
	}
	w.watch = nil
}

// WatchedPaths 是登记着监听的工作树路径（开着的和在开的），排好序。
func (w *Worktrees) WatchedPaths() []string { return slices.Sorted(maps.Keys(w.watch)) }

// Watched 是登记着的工作树监听数（开着的和在开的）。
func (w *Worktrees) Watched() int { return len(w.watch) }

// Watching 是现在在看的工作树目录数（开起来了的）。
func (w *Worktrees) Watching() int {
	n := 0
	for _, e := range w.watch {
		if e.w != nil {
			n++
		}
	}
	return n
}

// HasWorktrees 是 Git 栏里这个仓库段有"工作树"块：有别的工作树，或者自己就是链接的工作树。
func (r *Repo) HasWorktrees() bool { return len(r.Wt.List) > 0 || r.Wt.Linked }

// WtSummary 是"工作树"块头的数：几条有改动（还没算出来时 loaded 为假）、几条可清理。
func (r *Repo) WtSummary() (dirty, prunable int, loaded bool) {
	for _, w := range r.Wt.List {
		if w.Prunable {
			prunable++
		}
		if info := r.Wt.Info[w.Path]; info != nil && info.Dirty > 0 {
			dirty++
		}
	}
	return dirty, prunable, r.Wt.Info != nil
}

// WtFreeBranches 是新建工作树时可以检出的已有本地分支：没在任何工作树里检出的。
func (r *Repo) WtFreeBranches() []string {
	var names []string
	for _, b := range r.Branches {
		if !b.Remote && b.Worktree == "" {
			names = append(names, b.Name)
		}
	}
	return names
}
