package files

import (
	"os"
	"path/filepath"
	"syscall"
)

// WriteAtomic 把 data 写进 path，中途出事（盘满、I/O 错、崩溃、断电）不会把原来的文件留成空的或半截：
// 先写同目录的临时文件、落盘，再 rename 换上去，原文件要么还是旧内容、要么已是新内容。
// 符号链接写到它指的文件；权限位、所属组、扩展属性（Finder 标签、quarantine…）照原文件的。
//
// rename 换上去的是一个新 inode，下面几种换了会改掉别的东西，仍旧原地写（os.WriteFile，和以前一样）：
// 还没有这个文件（没有旧内容可丢）、不是普通文件、有别的硬链接（换了那些名字就看不到新内容）、
// 属主不是自己（换了属主就变成自己）、目录里建不了临时文件（只有文件本身可写）。
// mode 只在新建时用，已有的文件权限位不变（和 os.WriteFile 一样）。
func WriteAtomic(path string, data []byte, mode os.FileMode) error {
	return writeAtomic(path, data, mode, true)
}

// WriteAtomicNoSync 和 WriteAtomic 一样换文件，只是不等落盘（macOS 上一次 F_FULLFSYNC 要几毫秒）：
// 一次写很多个文件的地方用（Replace All、重命名符号、撤销它们），盘满 / I/O 错 / 崩溃照样不留半截文件，只有断电不保。
func WriteAtomicNoSync(path string, data []byte, mode os.FileMode) error {
	return writeAtomic(path, data, mode, false)
}

func writeAtomic(path string, data []byte, mode os.FileMode, sync bool) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return os.WriteFile(path, data, mode)
	}
	fi, err := os.Stat(real)
	if err != nil || !fi.Mode().IsRegular() {
		return os.WriteFile(path, data, mode)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink > 1 || int(st.Uid) != os.Geteuid() {
		return os.WriteFile(path, data, mode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), "."+filepath.Base(real)+".*")
	if err != nil {
		return os.WriteFile(path, data, mode)
	}
	name := tmp.Name()
	// 先把临时文件弄成和原文件一样的身份；弄不成（组改不了之类）就别换，原地写
	if err := likeOriginal(tmp, real, fi, st); err != nil {
		tmp.Close()
		os.Remove(name)
		return os.WriteFile(path, data, mode)
	}
	_, err = tmp.Write(data)
	if err == nil && sync {
		err = tmp.Sync()
	}
	if err2 := tmp.Close(); err == nil {
		err = err2
	}
	if err == nil {
		err = os.Rename(name, real)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// likeOriginal 让临时文件 tmp 带上原文件 real 的权限位、所属组和扩展属性。
func likeOriginal(tmp *os.File, real string, fi os.FileInfo, st *syscall.Stat_t) error {
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		return err
	}
	if ti, err := tmp.Stat(); err == nil {
		if ts, ok := ti.Sys().(*syscall.Stat_t); ok && ts.Gid != st.Gid {
			if err := tmp.Chown(-1, int(st.Gid)); err != nil {
				return err
			}
		}
	}
	return copyXattrs(real, tmp)
}
