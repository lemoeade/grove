package app

import (
	"container/list"
	"crypto/sha256"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/backup"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/procs"
	"github.com/lemoeade/grove/internal/text"
)

// procState 是整个进程只有一份、几个窗口共用的可变状态：快捷键表、本地历史的库、Markdown 图片缓存、凭据提示的套接字和
// 登记、终端的 shell 是哪些进程、termd 的样子、改动块的缓存、只做一次的标记。
// 它挂在 Process 上（Process.shared）：System 建的时候给一份，每个窗口的 Proc 是 System 的副本、共用这个指针，
// 所以哪个窗口里改的别的窗口都看得到。app 里没有别的在 init 以外被写的包级变量（arch 的 pkg-vars-written/app 只剩 System）。
type procState struct {
	keys Keymap

	hist struct {
		sync.Mutex
		stores map[string]*history.Store // 几个窗口同一个状态目录共用一个（锁在 Store 里）
		pruned map[string]bool           // 这个进程里清理过的（几个窗口只清一次）
	}

	hot struct {
		sync.Mutex
		stores map[string]*backup.Store // 没保存的改动的备份，几个窗口同一个状态目录共用一个
		owner  map[string]*Workspace    // 备份的文件名 → 哪个窗口的：两个空工作区的窗口都改着同一个文件时，后来的不盖前面的
	}

	images *imageCache
	asks   askRegistry

	shells procs.Shells // 终端的 shell 各是哪个进程（都是这个进程的子进程，几个窗口只能一起认）

	launchLogged bool       // 已经给第一个窗口打过启动用时（ready.go）
	menuBuilds   int        // 菜单栏建过几次（menu.go 的 menuBuilt）：工作区记着自己建的是第几次，不是最近的那次就重建；只在主线程上用
	code         copiedCode // 编辑器里最近一次复制的字是怎么拿来的；只在主线程上用
	copied       []string   // 文件树里 ⌘C 复制的文件 / 目录（绝对路径），在哪个窗口都能 ⌘V 粘贴；应用里记着，不读系统剪贴板；只在主线程上用

	peek []*peekCache // 最近用过的几个标签的改动块（peek.go），前面的是最近的；只在主线程上用

	termd struct {
		sync.Mutex
		sock   string
		at     time.Time
		asking bool
		st     TermdState
	}

	settingsAt   SettingAt // 下一帧设置窗口要翻到哪里；别的窗口记下、设置窗口取走
	settingsView any       // 开着的设置窗口的界面状态（ui 的，应用不看里面是什么；设置窗口一个进程只有一个）
}

func newProcState() *procState {
	s := &procState{images: &imageCache{lru: list.New(), m: map[imgCacheKey]*list.Element{}, squeezed: map[string]squeeze{}, sem: make(chan struct{}, imageFetchers), dec: make(chan struct{}, imageDecoders)}}
	s.keys.defaults = map[*Command]keyDefault{}
	s.hot.stores = map[string]*backup.Store{}
	s.hot.owner = map[string]*Workspace{}
	s.hist.stores = map[string]*history.Store{}
	s.hist.pruned = map[string]bool{}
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

// copiedCode 是编辑器里最近一次复制的：c 的 Text 空着（几十兆的字不多留一份），sum 是那些字的校验和。
type copiedCode struct {
	c   text.Copied
	sum [sha256.Size]byte
}

// CopyCode 把编辑器里复制的字放进剪贴板，另外记着它是怎么拿来的（整行、原来的缩进）。
func (p *Process) CopyCode(c text.Copied) {
	p.CopyText(c.Text)
	p.shared.code.sum = sha256.Sum256([]byte(c.Text))
	c.Text = ""
	p.shared.code.c = c
}

// ReadCode 是剪贴板里的字；还是编辑器里最近复制的那些时（哪个窗口复制的都算）带上它是怎么拿来的。
func (p *Process) ReadCode() text.Copied {
	t := p.ReadClipboard()
	c := text.Copied{Text: t}
	if t != "" && sha256.Sum256([]byte(t)) == p.shared.code.sum {
		c = p.shared.code.c
		c.Text = t
	}
	return c
}

// SettingAt 是设置窗口里的一处，都是中文原文：哪一页，这一页里叫什么的那一项（空的是整页）。
type SettingAt struct{ Page, Label string }

// WantSettingsPage 记下设置窗口下一帧要翻到名为 page 的那一页（中文原文）。
func (p *Process) WantSettingsPage(page string) { p.WantSetting(SettingAt{Page: page}) }

// WantSetting 记下设置窗口下一帧要翻到 at。
func (p *Process) WantSetting(at SettingAt) { p.shared.settingsAt = at }

// SettingsViewSlot 是设置窗口挂自己界面状态的地方（每开一次窗口换一份）。
func (p *Process) SettingsViewSlot() *any { return &p.shared.settingsView }

// TakeSetting 是记下的要翻到的地方，取了就清掉；没有为空。
func (p *Process) TakeSetting() SettingAt {
	at := p.shared.settingsAt
	p.shared.settingsAt = SettingAt{}
	return at
}
