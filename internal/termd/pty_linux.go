//go:build linux

package termd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// proc 是跑在自己那个伪终端里的 shell：自己一个会话，伪终端是它的控制终端，
// 所以 ⌃C 之类的信号给前台进程组，和 termd 不沾边。
type proc struct {
	master    *os.File
	cmd       *exec.Cmd
	done      chan struct{} // shell 退出时关上，之后 code 可读
	code      int
	closeOnce sync.Once
}

func (p *proc) closeMaster() {
	p.closeOnce.Do(func() {
		p.master.Close()
	})
}

func startProc(o procSpec) (*proc, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("pty: %w", err)
	}
	sc, err := master.SyscallConn()
	if err != nil {
		master.Close()
		return nil, fmt.Errorf("pty: %w", err)
	}
	var ptn uint32
	var ierr error
	if err := sc.Control(func(fd uintptr) {
		if err := unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err != nil {
			ierr = err
			return
		}
		ptn, ierr = unix.IoctlGetUint32(int(fd), unix.TIOCGPTN)
	}); err != nil {
		master.Close()
		return nil, fmt.Errorf("pty: %w", err)
	}
	if ierr != nil {
		master.Close()
		return nil, fmt.Errorf("pty: %w", ierr)
	}
	slavePath := fmt.Sprintf("/dev/pts/%d", ptn)
	slave, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, fmt.Errorf("pty: 打开 %s：%w", slavePath, err)
	}
	defer slave.Close() // shell 有它自己的一份
	if err := setSize(master, o.Cols, o.Rows, o.CellW, o.CellH); err != nil {
		master.Close()
		return nil, err
	}
	cmd := &exec.Cmd{Path: o.Path, Args: o.Args, Dir: o.Dir, Env: o.Env, Stdin: slave, Stdout: slave, Stderr: slave}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}
	p := &proc{master: master, cmd: cmd, done: make(chan struct{})}
	go func() {
		p.code = exitCode(cmd.Wait())
		close(p.done)
	}()
	return p, nil
}

// exitCode 是 shell 的退出码；被信号杀掉的是 128 + 信号，和 shell 里 $? 一样。
func exitCode(err error) int {
	var e *exec.ExitError
	if !errors.As(err, &e) {
		return 0
	}
	if ws, ok := e.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return e.ExitCode()
}

// Read 读 shell 的输出；没人再开着伪终端时是 io.EOF；遇到 EINTR / EAGAIN 重试，避免误终止会话。
func (p *proc) Read(b []byte) (int, error) {
	for {
		n, err := p.master.Read(b)
		if n == 0 && (errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN)) {
			if errors.Is(err, syscall.EAGAIN) {
				time.Sleep(5 * time.Millisecond)
			}
			continue
		}
		if err != nil && n == 0 && (errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed)) {
			err = io.EOF
		}
		return n, err
	}
}

func (p *proc) Write(b []byte) (int, error) { return p.master.Write(b) }

func (p *proc) pid() int { return p.cmd.Process.Pid }

func (p *proc) resize(cols, rows, cellW, cellH int) error {
	return setSize(p.master, cols, rows, cellW, cellH)
}

// busy 是前台有 shell 以外的进程组（在跑命令）。
func (p *proc) busy() bool {
	sc, err := p.master.SyscallConn()
	if err != nil {
		return false
	}
	var pgid uint32
	var ierr error
	if err := sc.Control(func(fd uintptr) {
		pgid, ierr = unix.IoctlGetUint32(int(fd), unix.TIOCGPGRP)
	}); err != nil || ierr != nil {
		return false
	}
	g := int32(pgid)
	return g > 0 && int(g) != p.pid()
}

// hangup 挂断：进程组收到 SIGHUP、伪终端关掉；2 秒还没退的 SIGKILL。已经回收的进程不再发信号。
func (p *proc) hangup() {
	select {
	case <-p.done:
		p.closeMaster()
		return
	default:
	}
	pid := p.pid()
	kill := killGroup
	kill(pid, syscall.SIGHUP)
	p.closeMaster()
	go func() {
		t := time.NewTimer(2 * time.Second)
		defer t.Stop()
		select {
		case <-p.done:
		case <-t.C:
			select {
			case <-p.done:
				return
			default:
			}
			if kill(pid, syscall.SIGKILL) != nil {
				p.cmd.Process.Kill()
			}
		}
	}()
}

func setSize(f *os.File, cols, rows, cellW, cellH int) error {
	sc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	ws := &unix.Winsize{
		Row:    clamp16(rows),
		Col:    clamp16(cols),
		Xpixel: pixels(cols, cellW),
		Ypixel: pixels(rows, cellH),
	}
	var ierr error
	if err := sc.Control(func(fd uintptr) {
		ierr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, ws)
	}); err != nil {
		return err
	}
	return ierr
}
