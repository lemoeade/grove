package lsp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type slowSpawnProc struct {
	inR       *io.PipeReader
	inPipeW   *io.PipeWriter
	outR      *io.PipeReader
	outW      *io.PipeWriter
	killed    atomic.Bool
	waited    atomic.Bool
	waitDone  chan struct{}
	closeOnce sync.Once
}

func (p *slowSpawnProc) Stdin() io.WriteCloser { return p.inPipeW }

func (p *slowSpawnProc) Stdout() io.ReadCloser { return p.outR }

func (p *slowSpawnProc) Pid() int { return 999999 }

func (p *slowSpawnProc) Kill() error {
	p.killed.Store(true)
	p.closeOnce.Do(func() {
		p.inR.Close()
		p.inPipeW.Close()
		p.outR.Close()
		p.outW.Close()
		close(p.waitDone)
	})
	return nil
}

func (p *slowSpawnProc) Wait() error {
	<-p.waitDone
	p.waited.Store(true)
	return nil
}

func newSlowSpawnProc() *slowSpawnProc {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	return &slowSpawnProc{inR: inR, inPipeW: inW, outR: outR, outW: outW, waitDone: make(chan struct{})}
}

type funcSpawner func(Command) (Process, error)

func (f funcSpawner) Spawn(cmd Command) (Process, error) { return f(cmd) }

// TestShutdownWaitsDuringSlowSpawn：在 Spawner.Spawn 尚未返回（ss.proc == nil）期间调用 StopAll，
// shutdown 必须等待 ss.exited（最多 timeout），确保新进程清理完才返回，且超时时不会永久卡死。
func TestShutdownWaitsDuringSlowSpawn(t *testing.T) {
	t.Run("waits until spawn cleans up", func(t *testing.T) {
		inSpawn := make(chan struct{})
		release := make(chan struct{})
		proc := newSlowSpawnProc()

		m := NewManager(Options{
			Spawner: funcSpawner(func(Command) (Process, error) {
				close(inSpawn)
				<-release
				return proc, nil
			}),
			Env:         func(context.Context) ([]string, error) { return os.Environ(), nil },
			InitTimeout: 10 * time.Second,
		})
		root := t.TempDir()
		_ = m.Ensure("w", Spec{Name: "slow-spawn", Cmd: []string{"/bin/sh"}, Folders: true}, root)

		select {
		case <-inSpawn:
		case <-time.After(2 * time.Second):
			t.Fatal("未进入 Spawner.Spawn")
		}

		stopDone := make(chan struct{})
		go func() {
			defer close(stopDone)
			m.StopAll(2 * time.Second)
		}()

		// Spawn 还未返回前，StopAll 必须继续等，不能因 proc == nil 提前返回
		select {
		case <-stopDone:
			t.Fatal("proc == nil 时 shutdown 未等待 ss.exited 就提前返回")
		case <-time.After(80 * time.Millisecond):
		}

		close(release)
		select {
		case <-stopDone:
		case <-time.After(2 * time.Second):
			t.Fatal("放行 Spawn 后 StopAll 未返回")
		}
		if !proc.killed.Load() || !proc.waited.Load() {
			t.Fatalf("StopAll 返回时进程尚未清理完毕：killed=%v waited=%v", proc.killed.Load(), proc.waited.Load())
		}
	})

	t.Run("bounded by timeout", func(t *testing.T) {
		inSpawn := make(chan struct{})
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		m := NewManager(Options{
			Spawner: funcSpawner(func(Command) (Process, error) {
				close(inSpawn)
				<-release
				return nil, errors.New("aborted")
			}),
			Env:         func(context.Context) ([]string, error) { return os.Environ(), nil },
			InitTimeout: 10 * time.Second,
		})
		_ = m.Ensure("w", Spec{Name: "stuck-spawn", Cmd: []string{"/bin/sh"}, Folders: true}, t.TempDir())

		select {
		case <-inSpawn:
		case <-time.After(2 * time.Second):
			t.Fatal("未进入 Spawner.Spawn")
		}

		start := time.Now()
		m.StopAll(100 * time.Millisecond)
		if el := time.Since(start); el < 80*time.Millisecond || el > time.Second {
			t.Fatalf("StopAll 耗时 %v（期望约 100ms 超时退出）", el)
		}
	})
}

// TestExecProcKillsGrandchildOnWrapperExit：包装进程退出时（不论孙进程是否关闭了 stdio），
// execProc 回收主进程后必须清理同进程组内残留的孙进程，不能因 p.done 关闭把清理跳过。
func TestExecProcKillsGrandchildOnWrapperExit(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{"孙进程关闭 stdio", `sleep 30 </dev/null >/dev/null 2>&1 & echo $!; exit 1`},
		{"孙进程继承 stderr", `sleep 30 </dev/null >/dev/null & echo $!; exit 1`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ring Ring
			p, err := (ExecSpawner{}).Spawn(Command{
				Path:   "/bin/sh",
				Args:   []string{"-c", tc.script},
				Env:    os.Environ(),
				Dir:    t.TempDir(),
				Stderr: &ring,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Stdin().Close()
			defer p.Stdout().Close()

			line, err := bufio.NewReader(p.Stdout()).ReadString('\n')
			if err != nil {
				t.Fatalf("读孙进程 PID 失败：%v", err)
			}
			childPid, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil || childPid <= 0 {
				t.Fatalf("无效孙进程 PID：%q %v", line, err)
			}
			t.Cleanup(func() { _ = syscall.Kill(childPid, syscall.SIGKILL) })

			_ = p.Wait()
			// 再调一次 Kill() 确认幂等安全
			if err := p.Kill(); err != nil {
				t.Fatalf("退出后再调 Kill 报错：%v", err)
			}

			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if errors.Is(syscall.Kill(childPid, 0), syscall.ESRCH) {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("包装进程退出后孙进程 %d 仍存活（进程组未清理）", childPid)
		})
	}
}
