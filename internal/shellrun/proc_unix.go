//go:build unix

package shellrun

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// HideConsole 只在 Windows 上有事做（不弹控制台窗口）。
func HideConsole(*exec.Cmd) {}

// SetProcGroup 让命令独占一个进程组。ctx 取消或超时时整组一起结束（KillGroup）：grace 大于 0 先发 SIGTERM，最多等 grace，
// 还有没退的再 SIGKILL。
func SetProcGroup(c *exec.Cmd, grace time.Duration) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return KillGroup(c.Process.Pid, grace) }
	c.WaitDelay = max(grace, 0) + time.Second
}

// SetProcSession 同 SetProcGroup(c, 0)，命令另外自己一个会话：没有控制终端，login shell 的 rc 文件读 /dev/tty 时不会被
// SIGTTIN 停住。会话的头也是进程组的头，取消时一样整组杀掉。
func SetProcSession(c *exec.Cmd) {
	SetProcGroup(c, 0)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// errNotChild 是 SignalGroup 不肯发信号的进程号。
var errNotChild = errors.New("shellrun: 不是子进程的进程号")

// SignalGroup 给 pid 带头的进程组发 sig（0 是只问这个组还在不在）。pid 不到 2 的不发：kill(0) 是 Grove 自己这一组，
// kill(-1) 是发得到的所有进程，负的 pid 取负以后是一个不相干的进程。
func SignalGroup(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return errNotChild
	}
	return syscall.Kill(-pid, sig)
}

// KillGroup 结束 pid 带头的进程组（SetProcGroup、SetProcSession 起的命令，或者自己 Setpgid 起的进程，连同它们起的子进程）：
// grace 大于 0 先发 SIGTERM，最多等 grace，还有没退的再 SIGKILL；不大于 0 直接 SIGKILL。这个组已经没有了不算错
// （发 SIGTERM 时就没有了是 os.ErrProcessDone，exec.Cmd 的 Cancel 靠它知道不用报错）。
// 宽限里等的是组里一个进程都不剩，退了还没被 Wait 收走的也算在：调的一方要像 exec.Cmd 那样同时在 Wait，不然等满 grace。
func KillGroup(pid int, grace time.Duration) error {
	if grace > 0 {
		err := SignalGroup(pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		if err != nil {
			return err
		}
		for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			if errors.Is(SignalGroup(pid, 0), syscall.ESRCH) {
				return nil
			}
		}
	}
	if err := SignalGroup(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
