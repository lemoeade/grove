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

// SetProcGroup 让命令独占一个进程组；ctx 取消或超时时，若 grace > 0 先向整组发 SIGTERM、
// 等进程组清空或超过 grace 再 SIGKILL，grace <= 0 直接 SIGKILL，并设置 WaitDelay（在 Wait 回收前结束残留子进程，避免 PID 复用误杀）。
func SetProcGroup(c *exec.Cmd, grace time.Duration) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		pid := c.Process.Pid
		if grace <= 0 {
			if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
				return err
			}
			return nil
		}
		if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		deadline := time.Now().Add(grace)
		for time.Now().Before(deadline) {
			if errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) {
				return nil
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	c.WaitDelay = max(grace, 0) + time.Second
}
