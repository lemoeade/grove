package app

import (
	"errors"
	"log"
	"os"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/termd"
)

// Process 是 app 和这个进程外面打交道的接缝：系统剪贴板、上网取图、起 termd、语言服务器、自动更新。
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

	// LSPOptions 建 Manager 用的选项；nil 是真的：exec 起进程、按 Shell 设置跑登录 shell 取环境。
	// 测试换成假服务器和假环境（TestMain 里先放一个什么都起不来的），不起真的语言服务器、不跑用户的登录 shell。
	LSPOptions func() lsp.Options
	// LSPSampleMem 量每个进程组（组号就是语言服务器的进程号）里的进程数和常驻内存；跑一次 ps，在后台调。
	LSPSampleMem func(pgids []int) map[int]LSPMem
	// CleanOrphans 清上次留下的语言服务器进程，OrphanLogf 记清掉了什么（测试换成记录调用的假的，不碰真的进程）。
	CleanOrphans func(dir string) ([]int, error)
	OrphanLogf   func(format string, args ...any)

	// Updates 是这个进程的自动更新；测试和 go run 里为 nil（菜单项灰着，设置页写"这个构建没带自动更新"）。
	Updates *UpdateHooks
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
	LSPSampleMem: sampleLSPMem,
	CleanOrphans: lsp.CleanOrphans,
	OrphanLogf:   log.Printf,
}

// newProcess 是 System 的一份副本（新窗口用）。
func newProcess() *Process {
	p := System
	return &p
}

// Offline 是 p 换掉碰系统的那几样：剪贴板是进程内的一个字符串（写了能读回来），放文件什么都不做，不上网取图，
// 不起真的语言服务器（LSPOptions 为空时给一个什么都起不来的）。测试的 TestMain 用：app.System = app.System.Offline()。
func (p Process) Offline() Process {
	var mu sync.Mutex
	var clip string
	p.CopyText = func(s string) { mu.Lock(); clip = s; mu.Unlock() }
	p.ReadClipboard = func() string { mu.Lock(); defer mu.Unlock(); return clip }
	p.CopyFiles = func([]string) {}
	p.FetchImage = func(string) ([]byte, error) { return nil, errOffline }
	return p
}

var errOffline = errors.New("offline")
