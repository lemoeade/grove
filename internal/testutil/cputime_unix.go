//go:build unix

package testutil

import (
	"syscall"
	"testing"
	"time"
)

// CPUTime 是这个进程到现在用掉的 CPU 时间（用户态加内核态，各线程合计）。计时的验收用它的差、不用墙上时间：
// 机器忙（别的包、别的程序抢核，CI 的机器）时等核的那段不算进来，量的只是干了多少活。
func CPUTime(t testing.TB) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
