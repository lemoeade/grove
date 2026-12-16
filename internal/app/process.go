package app

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/lsp"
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
	Notify        func(Notice) error               // 发一条系统通知（在后台调：macOS 第一次要等用户答应）
	Unnotify      func(id string)                  // 收回一条系统通知

	// TermdStart 在套接字 sock 上起一个 termd，等它能连上：默认是带 termd 参数再起一个自己（termd.Spawn），
	// 测试里换成进程内的 termd.Server。TermdLog 是 termd 的日志（main 里给 <日志目录>/termd.log；空则不写）。
	TermdStart func(p *Process, sock string) error
	TermdLog   string

	// LSPOptions 建 Manager 用的选项；nil 是真的：exec 起进程、按 Shell 设置跑登录 shell 取环境。
	// 测试换成假服务器和假环境（TestMain 里先放一个什么都起不来的），不起真的语言服务器、不跑用户的登录 shell。
	LSPOptions func() lsp.Options
	// LSPSampleMem 量每个进程组（组号就是语言服务器的进程号）里的进程数和常驻内存；跑一次 ps，在后台调。
	LSPSampleMem func(pgids []int) map[int]LSPMem
	// CleanOrphans 清上次留下的语言服务器进程，OrphanLogf 记清掉了什么（测试换成记录调用的假的，不碰真的进程）。
	CleanOrphans func(dir string) ([]int, error)
	OrphanLogf   func(format string, args ...any)

	// 时限和上限（测试调短、调小）。
	CwdTimeout          time.Duration // 读 shell 现在的目录最多等多久：关窗口、换工作区时在主线程上读
	LSPTimeout          time.Duration // 跳到定义、悬停等语言服务器回复的时限：过了走按名字找
	LSPEditTimeout      time.Duration // 改名、代码操作、resolve 等回复的时限（比悬停的长：gopls 改名要看整个模块）
	LSPSignatureTimeout time.Duration // 等签名帮助的时限
	LSPActionGrace      time.Duration // 第一个服务器带回代码操作之后，别的服务器最多再等多久
	FormatTimeout       time.Duration // 一次格式化最多等多久
	LintTimeout         time.Duration // 一次检查最多等多久（cargo check、tsc 慢）
	RepoReadTimeout     time.Duration // 刷新时读一次仓库最多等多久：卡住的 git 杀掉、仓库报错（不然 Loading 不清，再也不刷新）
	LoadingDelay        time.Duration // 标签读了多久还没读完才画"读取中…"（Doc.SlowLoad）：读得快的不闪转圈
	// QuickLoad 是新开的文件 / 历史版本 / Diff 标签主线程最多等多久读完、同步放上内容（预览换文件时编辑区不空一帧）；
	// 过了这么久还没读完照旧在后台读。0 是不等。
	QuickLoad       time.Duration
	BigReloadGap    time.Duration // 一直在变的大文件（日志）两次重读之间至少隔多久：期间的变化合并，到点读最新的
	ExcludeDelay    time.Duration // 设置里的"隐藏的文件"停手多久才重读文件树（打字时每个字都重读太费）
	AllOpenWait     time.Duration // 开始搜之后至少等多久才打"全开"那行（shell 起好）
	TermHistCap     int           // 一格终端最多存多少回滚（从一行的开头截，留最后的）
	TermHistMax     int64         // 整个 termhist 目录的上限：超过了先删最老的
	MaxIndexSymbols int           // 符号索引里最多放多少个符号：到了就不再加文件（提示"只建了前 N 个文件"）
	// RestoreGap 是还原时一个窗口画完第一帧之后隔多久开下一个（调试：WORKBENCH_RESTORE_GAP；Windows 注册表读 System 的）。
	// 前一个窗口启动时多拿的 drawable 第一帧后约 2.2–2.5 s 才还，比这短两个窗口的启动峰值照样叠在一起：实测间隔 2 s
	// 两个窗口峰值 322，2.5 s 259，一个窗口 ~217–246。要改先重新量（TestRestoreGapDefault 守着）。
	RestoreGap time.Duration
	// MemTrim 是画了一帧之后隔多久看一次有没有内存可以还给系统（memtrim.go）；0 是不看（测试）。
	MemTrim time.Duration

	// LSPSpecs 是内置的语言服务器表（测试换成 Folders 为 false 的量"每个根一个进程"）；生效的集合由 lspSpecSet 从它和设置算。
	LSPSpecs func() []lsp.Spec
	// LsFiles 列仓库里的文件和模式（测试数调用次数）。
	LsFiles func(ctx context.Context, root string) (git.Listing, error)
	// readSymbols 在后台读一个文件的符号，建符号索引用（测试换掉它数读了几个、卡住它）。
	readSymbols func(j symJob) symResult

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
	Notify:     showNotice,
	Unnotify:   dropNotice,
	TermdStart: func(p *Process, sock string) error {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return termd.Spawn(exe, sock, p.TermdLog, nil)
	},
	LSPSampleMem: sampleLSPMem,
	LSPSpecs:     lsp.Specs,
	LsFiles:      git.LsFilesModes,
	readSymbols:  readSymbols,

	CwdTimeout:          500 * time.Millisecond,
	LSPTimeout:          1500 * time.Millisecond,
	LSPEditTimeout:      10 * time.Second,
	LSPSignatureTimeout: 1500 * time.Millisecond,
	LSPActionGrace:      1500 * time.Millisecond,
	FormatTimeout:       10 * time.Second,
	LintTimeout:         60 * time.Second,
	RepoReadTimeout:     2 * time.Minute,
	LoadingDelay:        150 * time.Millisecond,
	QuickLoad:           40 * time.Millisecond,
	BigReloadGap:        2 * time.Second,
	ExcludeDelay:        600 * time.Millisecond,
	AllOpenWait:         5 * time.Second,
	TermHistCap:         256 << 10,
	TermHistMax:         20 << 20,
	MaxIndexSymbols:     200_000,
	RestoreGap:          2500 * time.Millisecond,
	MemTrim:             MemTrimDelay,
	CleanOrphans:        lsp.CleanOrphans,
	OrphanLogf:          log.Printf,
	shared:              newProcState(),
}

// newProcess 是 System 的一份副本（新窗口用）。
func newProcess() *Process {
	p := System
	return &p
}

// Offline 是 p 换掉碰系统的那几样：剪贴板是进程内的一个字符串（写了能读回来），放文件什么都不做，不上网取图，
// 不发系统通知，不起真的语言服务器（LSPOptions 为空时给一个什么都起不来的）。测试的 TestMain 用：app.System = app.System.Offline()。
func (p Process) Offline() Process {
	var mu sync.Mutex
	var clip string
	p.CopyText = func(s string) { mu.Lock(); clip = s; mu.Unlock() }
	p.ReadClipboard = func() string { mu.Lock(); defer mu.Unlock(); return clip }
	p.CopyFiles = func([]string) {}
	p.FetchImage = func(string) ([]byte, error) { return nil, errOffline }
	p.Notify, p.Unnotify = func(Notice) error { return nil }, func(string) {}
	p.CwdTimeout = 15 * time.Second // 一起跑的测试多时 lsof 半秒跑不完
	p.MemTrim = 0                   // 测试里不在背后跑整堆的 GC（测试会拖慢、计时的断言会抖）
	return p
}

var errOffline = errors.New("offline")
