//go:build windows

package termd

import (
	"os/exec"

	"github.com/lemoeade/grove/internal/shellrun"
)

// setDaemonProcAttr 在 Windows 上只是不弹控制台窗口（发布版的 Grove.exe 本来就没有，go run 出来的是控制台程序）。
func setDaemonProcAttr(c *exec.Cmd) { shellrun.HideConsole(c) }
