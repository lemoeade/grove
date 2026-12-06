//go:build unix

package history

import (
	"os"
	"syscall"
)

// openNoFollow 不跟符号链接、不阻塞地只读打开文件（防止 FIFO / 设备卡住）。
func openNoFollow(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
