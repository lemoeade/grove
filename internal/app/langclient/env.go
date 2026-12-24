package langclient

import (
	"log"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
)

// Env 是这个包和进程外面打交道的接缝（起服务器、量内存、清孤儿），和测试要调的时限、上限。它嵌在 app.Process 里：
// app.System 是真的那份，每个窗口拿一份副本，测试改自己 App 的那份；整个进程只有一份的东西在 shared 里，副本共用。
type Env struct {
	// LSPOptions 建 Manager 用的选项；nil 是真的：exec 起进程、按 Shell 设置跑登录 shell 取环境。
	// 测试换成假服务器和假环境（TestMain 里先放一个什么都起不来的），不起真的语言服务器、不跑用户的登录 shell。
	LSPOptions func() lsp.Options
	// LSPSpecs 是内置的语言服务器表（测试换成 Folders 为 false 的量"每个根一个进程"）；生效的集合由 lspSpecSet 从它和设置算。
	LSPSpecs func() []lsp.Spec
	// LSPSampleMem 量每个进程组（组号就是语言服务器的进程号）里的进程数和常驻内存。
	LSPSampleMem func(pgids []int) map[int]LSPMem
	// CleanOrphans 清上次留下的语言服务器进程，OrphanLogf 记清掉了什么（测试换成记录调用的假的，不碰真的进程）。
	CleanOrphans func(dir string) ([]int, error)
	OrphanLogf   func(format string, args ...any)

	LSPTimeout          time.Duration // 跳到定义、悬停等语言服务器回复的时限：过了走按名字找
	LSPPlaceTimeout     time.Duration // 悬停回来以后再等定义在哪多久：过了按名字找
	LSPEditTimeout      time.Duration // 改名、代码操作、resolve 等回复的时限（比悬停的长：gopls 改名要看整个模块）
	LSPSignatureTimeout time.Duration // 等签名帮助的时限
	LSPActionGrace      time.Duration // 第一个服务器带回代码操作之后，别的服务器最多再等多久
	FormatTimeout       time.Duration // 一次格式化最多等多久
	LSPInfoAge          time.Duration // LSPServers 那张表存着用多久（状态变了马上重算）
	MaxIndexSymbols     int           // 符号索引里最多放多少个符号：到了就不再加文件（提示"只建了前 N 个文件"）
	MaxRefactorBytes    int           // 一次编辑里没开着的文件合计最多多少字节（每个文件另有 lspMaxBytes）

	// readSymbols 在后台读一个文件的符号，建符号索引用（测试换掉它数读了几个、卡住它）。
	readSymbols func(j symJob) symResult

	shared *envShared
}

// envShared 是整个进程只有一份、几个窗口共用的：量到的内存、孤儿清过没有。
type envShared struct {
	mem struct {
		sync.Mutex
		at     time.Time
		asking bool
		by     map[int]LSPMem // 进程组 → 量到的
	}
	orphan struct {
		once sync.Once
		done chan struct{} // 清完关掉
	}
}

// NewEnv 是真的那份。
func NewEnv() Env {
	return Env{
		LSPSpecs:            lsp.Specs,
		LSPSampleMem:        sampleLSPMem,
		CleanOrphans:        lsp.CleanOrphans,
		OrphanLogf:          log.Printf,
		LSPTimeout:          1500 * time.Millisecond,
		LSPPlaceTimeout:     300 * time.Millisecond,
		LSPEditTimeout:      10 * time.Second,
		LSPSignatureTimeout: 1500 * time.Millisecond,
		LSPActionGrace:      1500 * time.Millisecond,
		FormatTimeout:       10 * time.Second,
		LSPInfoAge:          time.Second,
		MaxIndexSymbols:     200_000,
		MaxRefactorBytes:    64 << 20,
		readSymbols:         readSymbols,
		shared:              &envShared{},
	}
}
