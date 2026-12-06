//go:build windows

package git

import "os"

// openNoFollow 在 Windows 上只读打开文件（调用前已 Lstat 过滤符号链接和非常规文件）。
func openNoFollow(p string) (*os.File, error) {
	return os.Open(p)
}
