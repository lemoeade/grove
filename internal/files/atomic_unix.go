//go:build unix

package files

import (
	"os"
	"syscall"
)

// atomicMeta 是在 Unix 上检查原文件能否原子替换并同步属组所需的信息。
type atomicMeta struct {
	st *syscall.Stat_t
}

// inspectAtomic 检查原文件能不能用“临时文件 + rename”安全替换：
// 必须是普通文件、有属主写权限（0444 只读文件退回 os.WriteFile 让内核报 EACCES，不借 rename 静默覆写）、
// 没有其它硬链接且属主是当前用户。
func inspectAtomic(fi os.FileInfo) (atomicMeta, bool) {
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 == 0 {
		return atomicMeta{}, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink > 1 || int(st.Uid) != os.Geteuid() {
		return atomicMeta{}, false
	}
	return atomicMeta{st: st}, true
}

// likeOriginal 让临时文件 tmp 带上原文件 real 的权限位、所属组和扩展属性。
func likeOriginal(tmp *os.File, real string, fi os.FileInfo, m atomicMeta) error {
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		return err
	}
	if ti, err := tmp.Stat(); err == nil {
		if ts, ok := ti.Sys().(*syscall.Stat_t); ok && ts.Gid != m.st.Gid {
			if err := tmp.Chown(-1, int(m.st.Gid)); err != nil {
				return err
			}
		}
	}
	return copyXattrs(real, tmp)
}
