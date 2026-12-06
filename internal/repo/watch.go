package repo

import (
	"context"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/tasks"
	"github.com/lemoeade/grove/internal/watch"
)

// background 是仓库的后台读和监听：所有 git 命令的 ctx、文件监听、上一次重读的原因、读的时候又要读的那一次、
// 下次重读时文件树要看的地方、任务按哪个样子扫的。开监听、重读在 app 的 watch.go。
type background struct {
	taskStamp string // Tasks 是按那几个文件的哪个样子扫的（tasks.Stamp）
	watcher   *watch.Watcher
	watching  bool            // 监听正在启动或在跑
	watchErr  error           // 监听停了的原因（这时切回窗口会重读，⌘R 也行）
	lastWhy   string          // 最近一次重读的原因（RefreshRepo 的 why）
	again     string          // 正在读的时候又要重读：读完以这个原因再读一遍
	loadStart time.Time       // 这一次读从什么时候开始（Loading 时才有意义）：界面读得快的不转圈
	hints     FileHints       // 下一次重读时文件树要看的地方（增量刷新）
	ctx       context.Context // 这个仓库所有 git 命令的 ctx：移除仓库、切工作区、关窗口时取消（Cancel）
	stop      context.CancelFunc
}

// TaskStamp 是 Tasks 按那几个文件的哪个样子扫的（tasks.Stamp）。
func (r *Repo) TaskStamp() string { return r.bg.taskStamp }

// SetTasks 放进重扫的任务和扫时那几个文件的样子。
func (r *Repo) SetTasks(tks []tasks.Task, stamp string) { r.Tasks, r.bg.taskStamp = tks, stamp }

// LastWhy 是最近一次重读的原因（RefreshRepo 的 why）。
func (r *Repo) LastWhy() string { return r.bg.lastWhy }

// SetLastWhy 记下这次重读的原因。
func (r *Repo) SetLastWhy(why string) { r.bg.lastWhy = why }

// BeginLoad 记下从 at 开始读状态（Loading 为真）。
func (r *Repo) BeginLoad(at time.Time) { r.Loading, r.bg.loadStart = true, at }

// LoadStart 是这一次读从什么时候开始（Loading 时才有意义）。
func (r *Repo) LoadStart() time.Time { return r.bg.loadStart }

// Again 是读的时候又要的那一次重读的原因，空为没有。
func (r *Repo) Again() string { return r.bg.again }

// SetAgain 记下读完要再读一遍（以 why 为原因）；"" 为不用了。
func (r *Repo) SetAgain(why string) { r.bg.again = why }

// Hints 是下一次重读时文件树要看的地方（监听报的、保存的，往里记）。
func (r *Repo) Hints() *FileHints { return &r.bg.hints }

// TakeHints 取走攒下的地方（RefreshRepo 开始读时），之后从空的重新攒。
func (r *Repo) TakeHints() FileHints {
	h := r.bg.hints
	r.bg.hints = FileHints{}
	return h
}

// Watching 是仓库的监听在跑。
func (r *Repo) Watching() bool { return r.bg.watcher != nil }

// WatchStarting 是监听正在启动或在跑（别再开一个）。
func (r *Repo) WatchStarting() bool { return r.bg.watching }

// WatchErr 是监听停了的原因（这时切回窗口会重读，⌘R 也行）。
func (r *Repo) WatchErr() error { return r.bg.watchErr }

// BeginWatch 记下监听开始启动（后台开好后 SetWatcher）。
func (r *Repo) BeginWatch() { r.bg.watching, r.bg.watchErr = true, nil }

// SetWatcher 放进后台开好的监听。
func (r *Repo) SetWatcher(w *watch.Watcher) { r.bg.watcher = w }

// EndWatch 是监听停了（err 不为 nil）或不要了：清掉，返回原来的监听（调用方关）。err 为 nil 时留着上一次停的原因。
func (r *Repo) EndWatch(err error) *watch.Watcher {
	w := r.bg.watcher
	r.bg.watcher, r.bg.watching = nil, false
	if err != nil {
		r.bg.watchErr = err
	}
	return w
}

// FileHints 是下一次刷新文件树要看的地方：监听报的目录（这棵子树里有变化）、保存的文件；Full 是说不清
// 哪里变了（.git 变了、根下的文件、太多、别的原因的刷新），整棵读。RefreshRepo 开始读时取走（TakeHints）。
type FileHints struct {
	Dirs, Files []string
	Full        bool
}

// Note 记下一批监听到的变化：.git 变了或说不清哪里变了就整棵读。
func (h *FileHints) Note(c watch.Change) {
	if h.Full || c.Git || c.Full {
		*h = FileHints{Full: true}
		return
	}
	if len(c.Dirs) == 0 {
		h.limit()
		return
	}
	if len(h.Dirs) == 0 {
		h.Dirs = make([]string, 0, min(len(c.Dirs), watch.MaxDirs))
	}
	for _, d := range c.Dirs {
		covered := false
		hasDesc := false
		for _, q := range h.Dirs {
			if len(q) <= len(d) {
				if files.Under(d, q) {
					covered = true
					break
				}
			} else if !hasDesc && files.Under(q, d) {
				hasDesc = true
			}
		}
		if covered {
			continue
		}
		if hasDesc {
			dst := h.Dirs[:0]
			for _, q := range h.Dirs {
				if !files.Under(q, d) {
					dst = append(dst, q)
				}
			}
			clear(h.Dirs[len(dst):])
			h.Dirs = dst
		}
		if len(h.Dirs)+len(h.Files) >= watch.MaxDirs {
			*h = FileHints{Full: true}
			return
		}
		h.Dirs = append(h.Dirs, d)
	}
	h.limit()
}

// NoteFile 记下保存了的文件 rel（仓库内路径）。
func (h *FileHints) NoteFile(rel string) {
	if h.Full {
		if len(h.Dirs) > 0 || len(h.Files) > 0 {
			*h = FileHints{Full: true}
		}
		return
	}
	if rel != "" && !slices.Contains(h.Files, rel) {
		h.Files = append(h.Files, rel)
	}
	h.limit()
}

func (h *FileHints) limit() {
	if h.Full || len(h.Dirs)+len(h.Files) > watch.MaxDirs {
		*h = FileHints{Full: true}
	}
}
