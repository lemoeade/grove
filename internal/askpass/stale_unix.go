//go:build unix

package askpass

import (
	"errors"
	"syscall"
)

// processDead 是 pid 对应的进程已经不存在（kill(pid, 0) 返回 ESRCH）。
func processDead(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
