//go:build unix

package tasks

import (
	"os"
	"syscall"
)

// openNoBlock 不跟符号链接、不阻塞地只读打开文件（防止 FIFO / 设备卡住）。
func openNoBlock(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
