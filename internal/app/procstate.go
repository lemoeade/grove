package app

import (
	"container/list"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/history"
)

// procState 是整个进程只有一份、几个窗口共用的可变状态：快捷键表、本地历史的库、Markdown 图片缓存、凭据提示的套接字和
// 登记、终端认领过的进程号、语言服务器的内存和孤儿清理、termd 的样子、改动块的缓存、只做一次的标记。
// 它挂在 Process 上（Process.shared）：System 建的时候给一份，每个窗口的 Proc 是 System 的副本、共用这个指针，
// 所以哪个窗口里改的别的窗口都看得到。app 里没有别的在 init 以外被写的包级变量（arch 的 pkg-vars-written/app 只剩 System）。
type procState struct {
	keys Keymap

	hist struct {
		sync.Mutex
		stores map[string]*history.Store // 几个窗口同一个状态目录共用一个（锁在 Store 里）
		pruned map[string]bool           // 这个进程里清理过的（几个窗口只清一次）
	}

	images *imageCache
	asks   askRegistry

	claim struct {
		sync.Mutex
		pids map[int]bool // 认领过的终端 shell 进程号（termjobs.go）
		wait []pidWaiter  // 所有窗口启动了、还没认领到进程号的格，按启动先后（shell 都是这个进程的子进程，只能一起排）
	}

	launchLogged bool     // 已经给第一个窗口打过启动用时（ready.go）
	copied       []string // 文件树里 ⌘C 复制的文件 / 目录（绝对路径），在哪个窗口都能 ⌘V 粘贴；应用里记着，不读系统剪贴板；只在主线程上用

	noticeDenied bool // 已经说过系统没让发通知（agentnotify.go；只在主线程上用）

	lspMem struct {
		sync.Mutex
		at     time.Time
		asking bool
		by     map[int]LSPMem // 进程组 → 量到的
	}

	orphan struct {
		once sync.Once
		dir  string        // 清的是哪个目录
		done chan struct{} // 清完关掉
	}

	peek []*peekCache // 最近用过的几个标签的改动块（peek.go），前面的是最近的；只在主线程上用

	termd struct {
		sync.Mutex
		sock   string
		at     time.Time
		asking bool
		st     TermdState
	}

	settingsPage string // 下一帧设置窗口要翻到的页（中文原文）；别的窗口记下、设置窗口取走
	settingsView any    // 开着的设置窗口的界面状态（ui 的，应用不看里面是什么；设置窗口一个进程只有一个）
}

func newProcState() *procState {
	s := &procState{images: &imageCache{lru: list.New(), m: map[imgCacheKey]*list.Element{}, squeezed: map[string]squeeze{}, sem: make(chan struct{}, imageFetchers), dec: make(chan struct{}, imageDecoders)}}
	s.keys.defaults = map[*Command]keyDefault{}
	s.hist.stores = map[string]*history.Store{}
	s.hist.pruned = map[string]bool{}
	s.claim.pids = map[int]bool{}
	s.asks.owners = map[string]*askOwner{}
	return s
}

// askRegistry 是进程里唯一的凭据提示套接字和登记了的命令（id → askOwner）。
type askRegistry struct {
	mu     sync.Mutex
	srv    *askpass.Server
	failed bool // 起不来（记过一次日志）：之后的命令照旧用 git 包默认的 GIT_ASKPASS=true
	owners map[string]*askOwner
}

// Keys 是这个进程的快捷键表（keybindings.json 盖在默认键上的结果）。
func (p *Process) Keys() *Keymap { return &p.shared.keys }

// CopiedFiles 是文件树里最近一次 ⌘C 复制的文件 / 目录（绝对路径），哪个窗口复制的都算；没有为空。
func (p *Process) CopiedFiles() []string { return p.shared.copied }

// SetCopiedFiles 记下文件树里 ⌘C 复制的文件 / 目录，等着在任何一个窗口里粘贴。
func (p *Process) SetCopiedFiles(paths []string) { p.shared.copied = paths }

// WantSettingsPage 记下设置窗口下一帧要翻到名为 page 的那一页（中文原文）。
func (p *Process) WantSettingsPage(page string) { p.shared.settingsPage = page }

// SettingsViewSlot 是设置窗口挂自己界面状态的地方（每开一次窗口换一份）。
func (p *Process) SettingsViewSlot() *any { return &p.shared.settingsView }

// TakeSettingsPage 是记下的要翻到的页，取了就清掉；没有为空。
func (p *Process) TakeSettingsPage() string {
	s := p.shared.settingsPage
	p.shared.settingsPage = ""
	return s
}
