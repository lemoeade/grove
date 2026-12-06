//go:build windows

package shellrun

import (
	"os/exec"
	"time"
)

// SetProcGroup 在 Windows 上取消或超时时结束子进程。
func SetProcGroup(c *exec.Cmd, _ time.Duration) {
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		return c.Process.Kill()
	}
	c.WaitDelay = time.Second
}
