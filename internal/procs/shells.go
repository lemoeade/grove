package procs

import (
	"cmp"
	"context"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Shells 认出应用起的终端 shell 各是哪个进程。终端插件不说进程号，只知道它是应用的子进程、有自己的终端（别的子进程没有）。
// 同时起的几个分不清谁是谁：插件各在自己的 goroutine 里起，先后不定，按先后猜两个里就有三成是反的。
// 所以一次只起一个：前一个认出来（Ready）之后才建下一个终端，那时新冒出来的只能是它。
//
// 几个窗口的 shell 都是这个进程的子进程，共用一份 Shells。零值可用，哪个 goroutine 上都能调。
type Shells struct {
	mu   sync.Mutex
	last *Shell        // 最近起的
	old  map[int]int64 // 它起之前就有的子进程：进程号 → 什么时候起的（号会重用）
}

// Shell 是一个 shell。
type Shell struct {
	of   *Shells
	exe  string          // 跑的程序；只有 Windows 上看它
	done <-chan struct{} // 终端结束了
	at   time.Time
	pid  int
}

// shellWait 是最多等一个 shell 多久认出来。没画出来的终端，插件过半秒也会起它；再久就是认不出来了，不能挡着后面的。
const shellWait = 3 * time.Second

// Known 是已经知道进程号的 shell（终端后台进程里的，那边报了进程号）。
func Known(pid int) *Shell { return &Shell{of: &Shells{}, pid: pid} }

// Ready 是可以起下一个 shell 了：最近的那个认出来了，或者不用认了（没认出来就结束了、等得太久）。
func (q *Shells) Ready() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.last
	return s == nil || q.find(s) != 0 || s.ended() || time.Since(s.at) > shellWait
}

// Add 记下一个刚建好终端、还没起进程的 shell，在 Ready 之后调；exe 是它跑的程序，done 在终端结束时关上（没起就关掉的也是）。
func (q *Shells) Add(exe string, done <-chan struct{}) *Shell {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.old = map[int]int64{}
	for _, p := range ttyChildren("") {
		q.old[p.PID] = p.Start
	}
	q.last = &Shell{of: q, exe: exe, done: done, at: time.Now()}
	return q.last
}

// PID 是 s 的进程号；还没起、认不出来为 0。
func (s *Shell) PID() int {
	if s == nil {
		return 0
	}
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	return s.of.find(s)
}

func (s *Shell) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// find 在 q.mu 里调。后面又起了别的，就不再认 s：新冒出来的可能是那一个。
func (q *Shells) find(s *Shell) int {
	if q.last != s || s.ended() {
		return s.pid
	}
	if s.pid != 0 && (runtime.GOOS != "windows" || Alive(s.pid)) {
		return s.pid
	}
	s.pid = 0 // Windows 上只按程序名认，可能认成了同一刻起的同名命令，它已经跑完了
	for _, p := range ttyChildren(s.exe) {
		if start, ok := q.old[p.PID]; !ok || start != p.Start {
			s.pid = p.PID
			break
		}
	}
	return s.pid
}

// ttyChildren 是应用的子进程里像终端 shell 的，先起的在前。Windows 上没有终端可看，按程序名 exe 挑（空为都算）。
func ttyChildren(exe string) []Proc {
	me, _ := Get(os.Getpid())
	kids := slices.DeleteFunc(children(os.Getpid()), func(p Proc) bool {
		if runtime.GOOS == "windows" {
			return exe != "" && !strings.EqualFold(Base(p.Name), Base(exe))
		}
		return p.TTY == 0 || p.TTY == me.TTY // 从终端里起的 Grove（mygo dev），git 这些子进程跟着它的终端
	})
	slices.SortFunc(kids, func(a, b Proc) int { return cmp.Compare(a.Start, b.Start) })
	return kids
}

// Job 是 s 前台在跑的命令的名字：没在跑为 ""，还不知道是哪个进程为 "?"。
func (s *Shell) Job() string {
	if pid := s.PID(); pid != 0 {
		return Job(pid)
	}
	return "?"
}

// Wait 等到 Ready，或者 ctx 取消。越等看得越稀：Linux 和 Windows 上看一次要扫一遍全部进程。
func (q *Shells) Wait(ctx context.Context) {
	for d := 2 * time.Millisecond; !q.Ready(); d = min(2*d, 50*time.Millisecond) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
	}
}
