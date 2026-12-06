//go:build unix && !darwin && !freebsd && !netbsd && !dragonfly

package files

import "syscall"

// statMtimeNano 从 syscall.Stat_t 提取修改时间的纳秒时间戳（与 FileInfo.ModTime().UnixNano 一致）。
func statMtimeNano(st *syscall.Stat_t) int64 {
	return st.Mtim.Nano()
}
