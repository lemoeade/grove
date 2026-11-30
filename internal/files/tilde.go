package files

import (
	"os"
	"path/filepath"
	"strings"
)

// Tilde 是给人看的路径：家目录开头的写成 ~/…，家目录本身写成 ~（internal/app 的 untilde 反过来）。
func Tilde(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}
