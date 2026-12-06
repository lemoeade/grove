//go:build windows

package termd

import (
	"os"

	"golang.org/x/sys/windows"
)

// tryLockFile 以非阻塞方式对锁文件加排他锁。
func tryLockFile(f *os.File) error {
	var ol windows.Overlapped
	return windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &ol,
	)
}
