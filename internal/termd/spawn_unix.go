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
