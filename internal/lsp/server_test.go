package lsp

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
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
