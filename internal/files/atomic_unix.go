//go:build unix

package files

import (
	"os"
	"syscall"
)

// sameIdentity 是换成新 inode 不会改掉别的：没有别的硬链接，属主是自己。
func sameIdentity(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink <= 1 && int(st.Uid) == os.Geteuid()
}

// likeOriginal 让临时文件 tmp 带上原文件 real 的权限位、所属组和扩展属性。
func likeOriginal(tmp *os.File, real string, fi os.FileInfo) error {
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		return err
	}
	gid := fi.Sys().(*syscall.Stat_t).Gid
	if ti, err := tmp.Stat(); err == nil && ti.Sys().(*syscall.Stat_t).Gid != gid {
		if err := tmp.Chown(-1, int(gid)); err != nil {
			return err
		}
	}
	return copyXattrs(real, tmp)
}
