//go:build unix

package procs

import (
	"errors"
	"syscall"
)

// alive：kill 0 只查不发信号；EPERM 是在、只是不归我们管。
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// job：shell 的进程组不是它终端的前台进程组时，前台那一组组长的名字。
func job(shell int) string {
	sh, ok := Get(shell)
	if !ok || sh.Front <= 0 || sh.Front == sh.Group {
		return ""
	}
	lead, ok := Get(sh.Front)
	if !ok {
		return "?"
	}
	return jobName(lead.Name, Args(lead.PID))
}
