package app

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/termd"
)

// Process 是 app 和这个进程外面打交道的接缝：系统剪贴板、上网取图、起 termd、语言服务器、自动更新，和测试要调的时限、上限。
// System 是真的那份；每个窗口建的时候拿一份副本（Window.Proc），测试改自己 App 的那份，不动包级变量、不串到别的测试。
// 整个进程只有一份的东西（语言服务器的 Manager、孤儿清理、termd）按建它的那个窗口（或 Windows 注册表用 System）的选项。
type Process struct {
	CopyText      func(string)                     // 写剪贴板
	ReadClipboard func() string                    // 读剪贴板（打开克隆对话框时看是不是 git 地址、和剪贴板比较、粘贴）
	CopyFiles     func([]string)                   // 把文件放到系统剪贴板（访达里能粘贴）
	FetchImage    func(url string) ([]byte, error) // 取一张网上的图片

	// TermdStart 在套接字 sock 上起一个 termd，等它能连上：默认是带 termd 参数再起一个自己（termd.Spawn），
	// 测试里换成进程内的 termd.Server。TermdLog 是 termd 的日志（main 里给 <日志目录>/termd.log；空则不写）。
	TermdStart func(p *Process, sock string) error
	TermdLog   string

	// Env 是编辑器语言功能的那些：起语言服务器、量它们的内存、清孤儿，和它们的时限、上限（langclient/env.go）。
	langclient.Env

	// 时限和上限（测试调短、调小）。
	LintTimeout     time.Duration // 一次检查最多等多久（cargo check、tsc 慢）
	RepoReadTimeout time.Duration // 刷新时读一次仓库最多等多久：卡住的 git 杀掉、仓库报错（不然 Loading 不清，再也不刷新）
	LoadingDelay    time.Duration // 标签读了多久还没读完才画"读取中…"（Doc.SlowLoad）：读得快的不闪转圈
	// QuickLoad 是新开的文件 / 历史版本 / Diff 标签主线程最多等多久读完、同步放上内容（预览换文件时编辑区不空一帧）；
	// 过了这么久还没读完照旧在后台读。0 是不等。
	QuickLoad    time.Duration
	BigReloadGap time.Duration // 一直在变的大文件（日志）两次重读之间至少隔多久：期间的变化合并，到点读最新的
	ExcludeDelay time.Duration // 设置里的"隐藏的文件"停手多久才重读文件树（打字时每个字都重读太费）
	AllOpenWait  time.Duration // 开始搜之后至少等多久才打"全开"那行（shell 起好）
	TermHistCap  int           // 一格终端最多存多少回滚（从一行的开头截，留最后的）
	TermHistMax  int64         // 整个 termhist 目录的上限：超过了先删最老的
	// RestoreGap 是还原时一个窗口画完第一帧之后隔多久开下一个（调试：WORKBENCH_RESTORE_GAP；Windows 注册表读 System 的）。
	// 前一个窗口启动时多拿的 drawable 第一帧后约 2.2–2.5 s 才还，比这短两个窗口的启动峰值照样叠在一起：实测间隔 2 s
	// 两个窗口峰值 322，2.5 s 259，一个窗口 ~217–246。要改先重新量（TestRestoreGapDefault 守着）。
	RestoreGap time.Duration
	// MemTrim 是画了一帧之后隔多久看一次有没有内存可以还给系统（memtrim.go）；0 是不看（测试）。
	MemTrim time.Duration
	// MenuWait 是菜单栏最多等窗口的第一帧多久（menuWaits）：到点还没画出来也建，应用到了前台菜单栏不能一直空着。
	MenuWait time.Duration

	// SetMenus 换上菜单栏和程序坞图标的菜单（SyncMenu 重建时）；程序坞的要主线程，测试里没有，数次数的测试换掉。
	SetMenus func(bar, dock *mygo.Menu)

	// LsFiles 列仓库里的文件和模式（测试数调用次数）。
	LsFiles func(ctx context.Context, root string) (git.Listing, error)

	// InstallCLI 把 grove 命令装进登录 shell shell 的 PATH（clitool.go）。
	InstallCLI func(ctx context.Context, shell string) (path string, onPath bool, err error)

	// Updates 是这个进程的自动更新；测试和 go run 里为 nil（菜单项灰着，设置页写"这个构建没带自动更新"）。
	Updates *UpdateHooks

	// shared 是整个进程共用的可变状态（procstate.go）：副本共用这个指针。
	shared *procState
}

// System 是真的实现。main 在开第一个窗口之前填 TermdLog、Updates；测试的 TestMain 把会碰系统的换掉。
var System = Process{
	CopyText:      func(s string) { mygo.Clipboard.WriteText(s) },
	ReadClipboard: func() string { return mygo.Clipboard.ReadText() },
	CopyFiles: func(paths []string) {
		if d, err := transfer.FileData(paths...); err == nil {
			mygo.Clipboard.Write(d)
		}
	},
	FetchImage: fetchImage,
	TermdStart: func(p *Process, sock string) error {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return termd.Spawn(exe, sock, p.TermdLog, nil)
	},
	SetMenus: func(bar, dock *mygo.Menu) {
		mygo.App.SetMenu(bar)
		mygo.App.Dock.SetMenu(dock)
	},
	LsFiles:    git.LsFilesModes,
	InstallCLI: installCLI,
	Env:        langclient.NewEnv(),

	LintTimeout:     60 * time.Second,
	RepoReadTimeout: 2 * time.Minute,
	LoadingDelay:    150 * time.Millisecond,
	QuickLoad:       40 * time.Millisecond,
	BigReloadGap:    2 * time.Second,
	ExcludeDelay:    600 * time.Millisecond,
	AllOpenWait:     5 * time.Second,
	TermHistCap:     256 << 10,
	TermHistMax:     20 << 20,
	RestoreGap:      2500 * time.Millisecond,
	MemTrim:         MemTrimDelay,
	MenuWait:        time.Second,
	shared:          newProcState(),
}

// newProcess 是 System 的一份副本（新窗口用）。
func newProcess() *Process {
	p := System
	return &p
}

// Offline 是 p 换掉碰系统的那几样：剪贴板是进程内的一个字符串（写了能读回来），放文件什么都不做，不上网取图、不装 grove 命令，
// 不起真的语言服务器（LSPOptions 为空时给一个什么都起不来的）。测试的 TestMain 用：app.System = app.System.Offline()。
func (p Process) Offline() Process {
	var mu sync.Mutex
	var clip string
	p.CopyText = func(s string) { mu.Lock(); clip = s; mu.Unlock() }
	p.ReadClipboard = func() string { mu.Lock(); defer mu.Unlock(); return clip }
	p.CopyFiles = func([]string) {}
	p.FetchImage = func(string) ([]byte, error) { return nil, errOffline }
	p.InstallCLI = func(context.Context, string) (string, bool, error) { return "", false, errOffline }
	p.MemTrim = 0 // 测试里不在背后跑整堆的 GC（测试会拖慢、计时的断言会抖）
	return p
}

var errOffline = errors.New("offline")
