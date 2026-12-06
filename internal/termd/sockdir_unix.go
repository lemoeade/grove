//go:build unix

package termd

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// verifiedPrivateDir 校验 dir 存在、不是符号链接、是目录、属主为当前有效 UID 且权限为 0700。
func verifiedPrivateDir(dir string, euid uint32) bool {
	fi, err := os.Lstat(dir)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != euid {
		return false
	}
	return fi.Mode().Perm() == 0o700
}

// sockFallbackDir 为过长状态目录挑选安全的套接字目录：
// 优先使用已校验（非符号链接、0700、当前用户属主）的 $XDG_RUNTIME_DIR；
// 否则在 os.TempDir() 下创建并校验 0700、当前用户属主的 grove-<euid> 子目录。
func sockFallbackDir() string {
	euid := uint32(os.Geteuid())
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" && filepath.IsAbs(xdg) {
		if verifiedPrivateDir(xdg, euid) {
			return xdg
		}
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("grove-%d", euid))
	if verifiedPrivateDir(dir, euid) {
		return dir
	}
	if err := os.Mkdir(dir, 0o700); err == nil {
		_ = os.Chmod(dir, 0o700)
		if verifiedPrivateDir(dir, euid) {
			return dir
		}
	} else if os.IsExist(err) {
		// 仅在非符号链接且属主为当前用户时修正权限，绝不 chmod 符号链接或他人目录
		if fi, lerr := os.Lstat(dir); lerr == nil && fi.Mode()&os.ModeSymlink == 0 && fi.IsDir() {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == euid {
				_ = os.Chmod(dir, 0o700)
				if verifiedPrivateDir(dir, euid) {
					return dir
				}
			}
		}
	}
	// 固定目录被他人抢占或篡改时用 MkdirTemp 建专属 0700 目录兜底，避免直接放进共享临时目录
	if tmp, err := os.MkdirTemp("", fmt.Sprintf("grove-%d-", euid)); err == nil {
		_ = os.Chmod(tmp, 0o700)
		if verifiedPrivateDir(tmp, euid) {
			return tmp
		}
	}
	return os.TempDir()
}
