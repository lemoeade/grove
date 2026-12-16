// Package safefile 是读写文件时几处都要当心的两样：打开时不被符号链接、管道骗了（OpenNoFollow），
// 写的时候中途出事不留半截的（Replace）。只用标准库，哪个包都能引。
//
// 写用户的文件用 files.WriteAtomic：它还照着原文件的属主、扩展属性、硬链接来。
package safefile

import (
	"os"
	"path/filepath"
)

// Replace 把 path 换成内容是 data、权限位是 mode 的文件：先写同目录的临时文件（.<名字>.*.tmp）、落盘，再改名换上。
// 中途崩溃、断电、盘满，path 还是旧的那份完整的。目录要已经有了。
func Replace(path string, data []byte, mode os.FileMode) error {
	return replace(path, data, mode, true)
}

// ReplaceNoSync 是不等落盘的 Replace：断电时换上去的可能是空的。丢了也不要紧的用。
func ReplaceNoSync(path string, data []byte, mode os.FileMode) error {
	return replace(path, data, mode, false)
}

func replace(path string, data []byte, mode os.FileMode, sync bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil && sync {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
