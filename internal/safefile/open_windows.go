//go:build windows

package safefile

import (
	"os"
	"syscall"
)

// OpenNoFollow 在 Windows 上只读打开文件，不跟符号链接 / 联接点：带 FILE_FLAG_OPEN_REPARSE_POINT 打开的是链接本身，
// 打开后按句柄看属性，是重解析点就拒绝（ELOOP，同 unix 上 O_NOFOLLOW 的报错）。检查和读的是同一个句柄，路径中途被换也读不到别处。
func OpenNoFollow(p string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		syscall.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		syscall.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: p, Err: syscall.ELOOP}
	}
	return os.NewFile(uintptr(h), p), nil
}
