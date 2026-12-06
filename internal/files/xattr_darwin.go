//go:build darwin

package files

import (
	"bytes"
	"os"

	"golang.org/x/sys/unix"
)

// copyXattrs 把 from 的扩展属性抄到 to 上（Finder 标签、quarantine、资源叉…）。from 所在的文件系统不支持扩展属性
// 不算错（没有可抄的）；别的错原样返回，调用方就不换文件了。
func copyXattrs(from string, to *os.File) error {
	n, err := unix.Listxattr(from, nil)
	if err != nil {
		if err == unix.ENOTSUP || err == unix.EPERM {
			return nil
		}
		return err
	}
	if n == 0 {
		return nil
	}
	names := make([]byte, n)
	if n, err = unix.Listxattr(from, names); err != nil {
		return err
	}
	for _, name := range bytes.Split(names[:n], []byte{0}) {
		if len(name) == 0 {
			continue
		}
		size, err := unix.Getxattr(from, string(name), nil)
		if err != nil {
			return err
		}
		val := make([]byte, size)
		if size > 0 {
			if size, err = unix.Getxattr(from, string(name), val); err != nil {
				return err
			}
		}
		if err := unix.Fsetxattr(int(to.Fd()), string(name), val[:size], 0); err != nil {
			return err
		}
	}
	return nil
}
