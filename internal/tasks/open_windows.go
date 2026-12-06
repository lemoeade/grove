//go:build windows

package tasks

import "os"

// openNoBlock 在 Windows 上只读打开文件（调用前已校验边界与 Lstat 常规文件）。
func openNoBlock(p string) (*os.File, error) {
	return os.Open(p)
}
