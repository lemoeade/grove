package app

import (
	"log"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/app/core"
	"github.com/lemoeade/grove/internal/lsp"
)

// 孤儿清理（lsp.CleanOrphans）：Grove 被强杀时语言服务器来不及停，被 launchd 收养后接着跑。每个服务器进程在
// <state>/lsp 下记一份（Options.PidDir，newLSPHub 给；state 目录是 WORKBENCH_STATE 或 mygo 的 PathUserData，
// 由 cmd/workbench 交给 NewWindows / New），下次启动时清掉还活着的那些。
//
// 每个进程只清一次：第一个建 Manager 的（NewWindows，或没有注册表的 App）在后台 goroutine 里清，第二个窗口、
// 换工作区都不再清。清完之前不起服务器：Spawner 包一层，Spawn（在服务器自己的 goroutine 里）先等清完（最多
// lspOrphanWait），免得新起的进程和清理撞在一起。stateDir 为空（测试、ui 的截图）时不记也不清。

// lspCleanOrphans 是清理用的函数（测试换成记录调用的假的，不碰真的进程）。
var lspCleanOrphans = lsp.CleanOrphans

// lspOrphanLogf 记清掉了什么（测试换掉）。
var lspOrphanLogf = log.Printf

// lspOrphanWait 是起服务器前最多等清理多久（ps 卡住时也不能一直不起）。
const lspOrphanWait = 5 * time.Second

var lspOrphan struct {
	once sync.Once
	dir  string        // 清的是哪个目录
	done chan struct{} // 清完关掉
}

// lspOrphans 第一次调时在后台清 dir 下的孤儿（dir 为空时什么都不做，原样返回 sp），返回先等清完再起进程的 Spawner。
func lspOrphans(dir string, sp lsp.Spawner) lsp.Spawner {
	if dir == "" {
		return sp
	}
	lspOrphan.once.Do(func() {
		done := make(chan struct{})
		lspOrphan.dir, lspOrphan.done = dir, done
		clean, orphanLogf := lspCleanOrphans, lspOrphanLogf
		core.Spawn(func() {
			defer close(done)
			killed, err := clean(dir)
			if len(killed) > 0 {
				orphanLogf("lsp: 清掉了上次留下的 %d 个语言服务器进程 %v（记录在 %s）", len(killed), killed, dir)
			}
			if err != nil {
				orphanLogf("lsp: 清理上次留下的语言服务器进程：%v", err)
			}
		})
	})
	if sp == nil {
		sp = lsp.ExecSpawner{}
	}
	return orphanGate{sp: sp, done: lspOrphan.done}
}

// orphanGate 是先等孤儿清完再起进程的 Spawner。
type orphanGate struct {
	sp   lsp.Spawner
	done <-chan struct{}
}

func (g orphanGate) Spawn(cmd lsp.Command) (lsp.Process, error) {
	select {
	case <-g.done:
	case <-time.After(lspOrphanWait):
	}
	return g.sp.Spawn(cmd)
}

// resetLSPOrphans 让下一个 lspOrphans 再清一次（测试用）。
func resetLSPOrphans() {
	lspOrphan.once = sync.Once{}
	lspOrphan.dir, lspOrphan.done = "", nil
}
