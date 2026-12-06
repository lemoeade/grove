//go:build unix

package termd

import (
	"os/exec"
	"syscall"
)

// setDaemonProcAttr 让 termd 独立成会话，退出 Grove 时不被带走。
func setDaemonProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// killGroup 给 pid 的进程组发信号。测试换掉它来看 hangup 发了什么、没发什么（不真的去碰复用了 pid 的进程）。
var killGroup = func(pid int, sig syscall.Signal) error { return syscall.Kill(-pid, sig) }
