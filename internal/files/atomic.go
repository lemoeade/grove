package files

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// createTemp 是 os.CreateTemp；是变量只为测试换成建不了的。
var createTemp = os.CreateTemp

// WriteAtomic 把 data 写进 path，中途出事（盘满、I/O 错、崩溃、断电）不会把原来的文件留成空的或半截：
// 先写同目录的临时文件、落盘，再 rename 换上去，原文件要么还是旧内容、要么已是新内容。
// 符号链接写到它指的文件；权限位、所属组、扩展属性（Finder 标签、quarantine…）照原文件的。
//
// rename 换上去的是一个新 inode，下面几种换了会改掉别的东西，仍旧原地写（os.WriteFile，和以前一样）：
// 还没有这个文件（没有旧内容可丢）、不是普通文件、只读文件（0444 等无属主写位，让 os.WriteFile 报权限错）、
// 有别的硬链接（换了那些名字就看不到新内容）、属主不是自己（换了属主就变成自己）、目录里建不了临时文件（只有文件本身可写）。
// 临时文件是因为盘满、超了配额、读写出错才弄不成的，不退回原地写，照样报错（inPlace）。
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
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 == 0 || !sameIdentity(fi) {
		return os.WriteFile(path, data, mode)
	}
	tmp, err := createTemp(filepath.Dir(real), "."+filepath.Base(real)+".*")
	if err != nil {
		return inPlace(path, data, mode, err)
	}
	name := tmp.Name()
	// 先把临时文件弄成和原文件一样的身份；弄不成（组改不了之类）就别换，原地写
	if err := likeOriginal(tmp, real, fi); err != nil {
		tmp.Close()
		os.Remove(name)
		return inPlace(path, data, mode, err)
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

// inPlace 是临时文件弄不成（why）、改成原地写。盘满、超了配额、读写出错的不写，返回 why：os.WriteFile 先把原来的截断，
// 接着多半一样写不进去，旧内容就没了。
func inPlace(path string, data []byte, mode os.FileMode, why error) error {
	if errors.Is(why, syscall.ENOSPC) || errors.Is(why, syscall.EDQUOT) || errors.Is(why, syscall.EIO) {
		return why
	}
	return os.WriteFile(path, data, mode)
}
