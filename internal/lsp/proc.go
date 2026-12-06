package lsp

import (
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// 进程：语言服务器是 Grove 的直接子进程（不经过 shell），自己一个进程组（Setpgid），停的时候连同它起的子进程
// （tsserver）一起杀掉。stdin/stdout 是 JSON-RPC，stderr 进一个 64 KB 的环形缓冲，状态里能看最后几 KB。

// Command 是要起的进程。
type Command struct {
	Path   string    // 可执行文件的绝对路径
	Args   []string  // 不含程序名
	Env    []string  // 完整的环境
	Dir    string    // 工作目录（第一个仓库根）
	Stderr io.Writer // 进程的 stderr 写到这里（Server 给的环形缓冲）
}

// Process 是起来的语言服务器进程。
type Process interface {
	Stdin() io.WriteCloser // 写给服务器
	Stdout() io.ReadCloser // 从服务器读
	Pid() int
	// Kill 立刻杀掉整个进程组（SIGKILL）；进程已经退了也可以调。
	Kill() error
	// Wait 等进程退出，返回退出的原因；可以多次、并发地调，都返回同一个结果。
	Wait() error
}

// Spawner 起语言服务器进程；测试和别的包用 lsptest 换成进程内的假服务器。
type Spawner interface {
	Spawn(cmd Command) (Process, error)
}

// ExecSpawner 是真的起进程：exec，Setpgid，stdin/stdout 用自己建的管道（Wait 不会替我们关掉还没读完的 stdout）。
type ExecSpawner struct{}

// Spawn 起 cmd。
func (ExecSpawner) Spawn(cmd Command) (Process, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	var errR, errW *os.File
	if cmd.Stderr != nil {
		// 显式用 os.Pipe 接 stderr，避免 exec.Cmd 内部起拷贝 goroutine 导致 c.Wait 在进程已回收后
		// 仍被 WaitDelay 拖住 1 秒、使 p.reaped 长时间为 false
		errR, errW, err = os.Pipe()
		if err != nil {
			inR.Close()
			inW.Close()
			outR.Close()
			outW.Close()
			return nil, err
		}
	}
	c := exec.Command(cmd.Path, cmd.Args...)
	c.Env = cmd.Env
	c.Dir = cmd.Dir
	c.Stdin = inR
	c.Stdout = outW
	if errW != nil {
		c.Stderr = errW
	}
	setProcAttr(c)
	if err := c.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		if errR != nil {
			errR.Close()
			errW.Close()
		}
		return nil, err
	}
	inR.Close() // 子进程那一头，父进程不用
	outW.Close()
	var errDone chan struct{}
	var closeErrOnce sync.Once
	closeErrR := func() {
		if errR != nil {
			closeErrOnce.Do(func() { _ = errR.Close() })
		}
	}
	if errW != nil {
		errW.Close()
		errDone = make(chan struct{})
		dst := cmd.Stderr
		go func() {
			defer close(errDone)
			defer closeErrR()
			_, _ = io.Copy(dst, errR)
		}()
	}
	p := &execProc{cmd: c, in: inW, out: outR, done: make(chan struct{})}
	go func() {
		p.err = c.Wait()
		p.mu.Lock()
		p.killGroupLocked()
		p.reaped = true
		p.mu.Unlock()
		if errDone != nil {
			// 进程组已清理，正常情况下 stderr 写端立即关闭；若仍有脱离进程组的孙进程占着写端，最多等 200ms 后关闭读端防卡死
			t := time.NewTimer(200 * time.Millisecond)
			select {
			case <-errDone:
				t.Stop()
			case <-t.C:
				closeErrR()
			}
		}
		close(p.done)
	}()
	return p, nil
}

type execProc struct {
	cmd    *exec.Cmd
	in     *os.File
	out    *os.File
	done   chan struct{}
	err    error
	mu     sync.Mutex
	reaped bool
}

func (p *execProc) Stdin() io.WriteCloser { return p.in }
func (p *execProc) Stdout() io.ReadCloser { return p.out }
func (p *execProc) Pid() int              { return p.cmd.Process.Pid }

func (p *execProc) Wait() error {
	<-p.done
	return p.err
}

func (p *execProc) Kill() error {
	select {
	case <-p.done:
		return nil // 已经退出并回收，不再向可能被复用的 PID 发信号
	default:
	}
	return p.killProc()
}

// RingSize 是 stderr 环形缓冲的大小。
const RingSize = 64 << 10

// Ring 是定长的环形缓冲：只留最后 RingSize 字节。并发安全。
type Ring struct {
	mu   sync.Mutex
	buf  []byte
	pos  int // 下一个字节写到哪
	full bool
}

// Write 写进缓冲，满了覆盖最早的字节；从不失败。
func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.buf == nil {
		r.buf = make([]byte, RingSize)
	}
	n := len(p)
	if len(p) >= len(r.buf) {
		copy(r.buf, p[len(p)-len(r.buf):])
		r.pos, r.full = 0, true
		return n, nil
	}
	k := copy(r.buf[r.pos:], p)
	if k < len(p) {
		copy(r.buf, p[k:])
		r.full = true
	}
	r.pos = (r.pos + len(p)) % len(r.buf)
	if r.pos == 0 && len(p) > 0 {
		r.full = true
	}
	return n, nil
}

// Tail 是最后 n 字节（不到 n 时是全部）。
func (r *Ring) Tail(n int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []byte
	if r.full {
		all = append(append(all, r.buf[r.pos:]...), r.buf[:r.pos]...)
	} else {
		all = r.buf[:r.pos]
	}
	if n >= 0 && len(all) > n {
		all = all[len(all)-n:]
	}
	return string(all)
}
