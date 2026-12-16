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

// SetProcGroup 让命令独占一个进程组。ctx 取消或超时时整组一起结束：grace 大于 0 先发 SIGTERM，最多等 grace，还有没退的再 SIGKILL。
func SetProcGroup(c *exec.Cmd, grace time.Duration) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		group := -c.Process.Pid
		if grace > 0 {
			err := syscall.Kill(group, syscall.SIGTERM)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			if err != nil {
				return err
			}
			for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
				if errors.Is(syscall.Kill(group, 0), syscall.ESRCH) {
					return nil
				}
			}
		}
		if err := syscall.Kill(group, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	c.WaitDelay = max(grace, 0) + time.Second
}
