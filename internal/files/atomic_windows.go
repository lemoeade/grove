//go:build windows

package files

import "os"

// atomicMeta 在 Windows 上不需要额外的 POSIX Stat_t 元数据。
type atomicMeta struct{}

// inspectAtomic 检查原文件能不能原子替换：只读文件退回 os.WriteFile 报错。
func inspectAtomic(fi os.FileInfo) (atomicMeta, bool) {
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 == 0 {
		return atomicMeta{}, false
	}
	return atomicMeta{}, true
}

// likeOriginal 在 Windows 上保持原文件权限位。
func likeOriginal(tmp *os.File, real string, fi os.FileInfo, _ atomicMeta) error {
	return tmp.Chmod(fi.Mode().Perm())
}
