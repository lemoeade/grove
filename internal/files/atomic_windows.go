//go:build windows

package files

import "os"

func sameIdentity(os.FileInfo) bool { return true }

// likeOriginal 让临时文件 tmp 带上原文件的权限位。
func likeOriginal(tmp *os.File, _ string, fi os.FileInfo) error {
	return tmp.Chmod(fi.Mode().Perm())
}
