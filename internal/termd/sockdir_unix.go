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

// sockFallbackDir 为过长状态目录挑选安全的套接字目录。SockPath 对同一个状态目录每次都得算出同一个路径（app 多处重算它去连、
// 去起 termd），所以这里只挑确定的目录，不建随机的：
// 优先使用已校验（非符号链接、0700、当前用户属主）的 $XDG_RUNTIME_DIR；
// 否则在 os.TempDir() 下创建并校验 0700、当前用户属主的 grove-<euid> 子目录；
// 它被他人抢占或篡改时用用户自己的缓存目录下的 grove-sock（同样 0700、校验属主）。都不行也不退回共享的临时目录：
// 返回缓存目录下的那个路径，监听不成就报错，不在别人能动的目录里起套接字。
func sockFallbackDir() string {
	euid := uint32(os.Geteuid())
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" && filepath.IsAbs(xdg) {
		if verifiedPrivateDir(xdg, euid) {
			return xdg
		}
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("grove-%d", euid))
	if ensurePrivateDir(dir, euid) {
		return dir
	}
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		cache = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	own := filepath.Join(cache, "grove-sock")
	_ = os.MkdirAll(cache, 0o700) // 平常早就有；新建的用户目录里可能还没有
	ensurePrivateDir(own, euid)
	return own
}

// ensurePrivateDir 让 dir 是当前用户私有的目录（0700、属主是 euid、不是符号链接）：没有就建；
// 是自己的、权限不对就改。别人的、符号链接一概不碰，返回 false。
func ensurePrivateDir(dir string, euid uint32) bool {
	if verifiedPrivateDir(dir, euid) {
		return true
	}
	if err := os.Mkdir(dir, 0o700); err == nil {
		_ = os.Chmod(dir, 0o700)
		return verifiedPrivateDir(dir, euid)
	} else if !os.IsExist(err) {
		return false
	}
	// 仅在非符号链接且属主为当前用户时修正权限，绝不 chmod 符号链接或他人目录
	if fi, lerr := os.Lstat(dir); lerr == nil && fi.Mode()&os.ModeSymlink == 0 && fi.IsDir() {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == euid {
			_ = os.Chmod(dir, 0o700)
			return verifiedPrivateDir(dir, euid)
		}
	}
	return false
}
