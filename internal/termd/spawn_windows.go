//go:build windows

package termd

import "os/exec"

// setDaemonProcAttr 在 Windows 上为空操作（termd 守护进程仅用于 Unix）。
func setDaemonProcAttr(*exec.Cmd) {}
