//go:build windows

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
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	// Windows FILETIME 单位是 100 纳秒
	toDur := func(ft syscall.Filetime) time.Duration {
		ticks := uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
		return time.Duration(ticks) * 100 * time.Nanosecond
	}
	return toDur(kernel) + toDur(user)
}
