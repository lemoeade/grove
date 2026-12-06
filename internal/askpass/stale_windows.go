//go:build windows

package askpass

import (
	"errors"

	"golang.org/x/sys/windows"
)

// stillActive 是 Windows GetExitCodeProcess 表示进程仍在运行的退出码（STILL_ACTIVE = 259）。
const stillActive = 259

// processDead 判断 pid 对应的 Windows 进程是否已退出。
func processDead(pid int) bool {
	if pid <= 0 {
		return true
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code != stillActive
}
