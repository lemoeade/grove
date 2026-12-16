//go:build darwin || linux

package termd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// proc 是跑在自己那个伪终端里的 shell：自己一个会话，伪终端是它的控制终端，
// 所以 ⌃C 之类的信号给前台进程组，和 termd 不沾边。
type proc struct {
	master *os.File
	cmd    *exec.Cmd
	done   chan struct{} // shell 退出时关上，之后 code 可读
	code   int
}

func startProc(o procSpec) (*proc, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("pty: %w", err)
	}
	p := &proc{master: master, done: make(chan struct{})}
	if err := p.start(o); err != nil {
		master.Close()
		return nil, fmt.Errorf("pty: %w", err)
	}
	go func() {
		p.code = exitCode(p.cmd.Wait())
		close(p.done)
	}()
	return p, nil
}

func (p *proc) start(o procSpec) error {
	var name string
	if err := p.control(func(fd int) (err error) {
		name, err = unlockPty(fd)
		return err
	}); err != nil {
		return err
	}
	slave, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return err
	}
	defer slave.Close() // shell 有它自己的一份
	if err := p.resize(o.Cols, o.Rows, o.CellW, o.CellH); err != nil {
		return err
	}
	p.cmd = &exec.Cmd{Path: o.Path, Args: o.Args, Dir: o.Dir, Env: o.Env, Stdin: slave, Stdout: slave, Stderr: slave}
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	return p.cmd.Start()
}

// control 拿伪终端的文件描述符调 fn。不用 master.Fd()：那样会把它改成阻塞的，Close 就叫不醒卡着的 Read 了。
func (p *proc) control(fn func(fd int) error) error {
	c, err := p.master.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	err = c.Control(func(fd uintptr) { ferr = fn(int(fd)) })
	return errors.Join(err, ferr)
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

// Read 读 shell 的输出；没人再开着伪终端时是 io.EOF。
func (p *proc) Read(b []byte) (int, error) {
	n, err := p.master.Read(b)
	if err != nil && n == 0 && (errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed)) {
		err = io.EOF
	}
	return n, err
}

func (p *proc) Write(b []byte) (int, error) { return p.master.Write(b) }

func (p *proc) pid() int { return p.cmd.Process.Pid }

func (p *proc) closeMaster() { p.master.Close() }

func (p *proc) resize(cols, rows, cellW, cellH int) error {
	ws := &unix.Winsize{Row: clamp16(rows), Col: clamp16(cols), Xpixel: pixels(cols, cellW), Ypixel: pixels(rows, cellH)}
	return p.control(func(fd int) error { return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws) })
}

// busy 是前台有 shell 以外的进程组（在跑命令）。
func (p *proc) busy() bool {
	var pgid int
	err := p.control(func(fd int) (err error) {
		pgid, err = unix.IoctlGetInt(fd, unix.TIOCGPGRP)
		return err
	})
	return err == nil && pgid > 0 && pgid != p.pid()
}

// killGroup 给 pid 的进程组发信号。测试换掉它来看 hangup 发了什么、没发什么（不真的去碰复用了 pid 的进程）。
var killGroup = func(pid int, sig syscall.Signal) error { return syscall.Kill(-pid, sig) }

// hangup 挂断：进程组收到 SIGHUP、伪终端关掉；2 秒还没退的 SIGKILL。已经退了的不发信号：pid 可能已经是别人的了。
func (p *proc) hangup() {
	defer p.closeMaster()
	if p.exited() {
		return
	}
	kill := killGroup
	kill(p.pid(), syscall.SIGHUP)
	go func() {
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			if !p.exited() && kill(p.pid(), syscall.SIGKILL) != nil {
				p.cmd.Process.Kill()
			}
		}
	}()
}

func (p *proc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}
