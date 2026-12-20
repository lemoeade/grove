//go:build windows

package shellrun

import (
	"os/exec"
	"syscall"
	"time"
)

// createNoWindow 是 CREATE_NO_WINDOW。
const createNoWindow = 0x08000000

// HideConsole 让 c 在 Windows 上不弹控制台窗口：Grove.exe 是图形程序，自己没有控制台，起 git 这类控制台程序时
// 系统会给每个进程新开一个黑窗口。CREATE_NO_WINDOW 给它一个看不见的控制台，它再起的子进程（ssh、hook）也接着用。
// 不用 HideWindow（SW_HIDE）：那会连子进程自己的图形窗口一起藏掉。
func HideConsole(c *exec.Cmd) {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.CreationFlags |= createNoWindow
}

// SetProcGroup 在 Windows 上取消或超时时结束子进程，并且不弹控制台窗口（HideConsole）。
func SetProcGroup(c *exec.Cmd, _ time.Duration) {
	HideConsole(c)
	c.Cancel = func() error { return c.Process.Kill() }
	c.WaitDelay = time.Second
}

// SetProcSession 在 Windows 上同 SetProcGroup（没有会话和控制终端这回事）。
func SetProcSession(c *exec.Cmd) { SetProcGroup(c, 0) }
