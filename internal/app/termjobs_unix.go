//go:build unix

package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// pidAlive 是进程 pid 还在不在（kill 0 只查不发信号；EPERM 是在、只是不归我们管）。
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ttyChildren 是应用有终端（tty）的子进程，按进程号排好。
func ttyChildren(ctx context.Context) []int {
	out, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,tty=").Output()
	if err != nil {
		return nil
	}
	me := os.Getpid()
	var kids []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[2] == "??" || f[2] == "-" {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		if ppid == me && pid > 0 {
			kids = append(kids, pid)
		}
	}
	slices.Sort(kids)
	return kids
}
