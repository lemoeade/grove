//go:build unix

package git

import (
	"os"
	"syscall"
)

// ownedByUser 是 p 属于当前用户（p 是符号链接时看链接自己，同 git）；看不了算不是。是变量，测试里换掉。
var ownedByUser = func(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}
