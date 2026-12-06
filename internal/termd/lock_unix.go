//go:build unix

package termd

import (
	"os"
	"syscall"
)

// tryLockFile 以非阻塞方式对锁文件加排他锁。
func tryLockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
