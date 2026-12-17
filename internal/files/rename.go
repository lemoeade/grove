package files

import (
	"errors"
	"os"
	"syscall"
)

// RenameNew 把 from 改名成 to，to 已经有了就失败（fs.ErrExist）：os.Rename 会把它盖掉，先看有没有再改名，
// 中间别人刚建的照样没了。看和改是系统的一步；卷不支持时（SMB、FAT……）退回先看再改。
func RenameNew(from, to string) error {
	err := renameExcl(from, to)
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) {
		if _, lerr := os.Lstat(to); lerr == nil {
			err = syscall.EEXIST
		} else {
			return os.Rename(from, to)
		}
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
