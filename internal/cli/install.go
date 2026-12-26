package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/safefile"
	"github.com/lemoeade/grove/internal/shellrun"
)

// mark 是 Grove 装的脚本里的一行：认得出是自己的才覆盖。
const mark = "# Installed by Grove: opens files and folders in Grove."

// Script 是装到 PATH 里的 grove：调 exe。
func Script(exe string) string {
	return "#!/bin/sh\n" + mark + "\napp=" + shellrun.Quote(exe) + "\n" +
		"[ -x \"$app\" ] || { echo \"grove: $app is gone; install the command again from Grove's menu\" >&2; exit 1; }\n" +
		"exec \"$app\" cli \"$@\"\n"
}

// ErrTaken 是选中的位置已经有别的程序叫 grove。
type ErrTaken struct{ Path string }

func (e ErrTaken) Error() string { return e.Path + ": another program" }

// ErrMoved 是 Grove 还没放好（从磁盘映像里、被系统挪到随机路径上跑着）：现在的路径过后就没了。
var ErrMoved = errors.New("Grove is running from a temporary place")

// Install 把 grove 装进 dirs（登录 shell 的 PATH，按顺序）里能写的第一个常用目录；都写不了就装进 home/.local/bin，
// onPath 为 false：要用户自己把它加进 PATH。PATH 里排在前面的别的程序也叫 grove 时不装，返回 ErrTaken。
func Install(exe string, dirs []string, home string) (path string, onPath bool, err error) {
	if strings.Contains(exe, "/AppTranslocation/") {
		return "", false, ErrMoved
	}
	local := filepath.Join(home, ".local", "bin")
	usual := []string{"/usr/local/bin", "/opt/homebrew/bin", local, filepath.Join(home, "bin")}
	for _, d := range dirs { // 已经装过的原地更新；别人的不碰，也不装到它后面去（装了也轮不到）
		p := filepath.Join(d, "grove")
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if !ours(p) {
			return "", false, ErrTaken{p}
		}
		return p, true, write(p, exe)
	}
	for _, d := range usual {
		if !slices.Contains(dirs, d) {
			continue
		}
		if d == local {
			_ = os.MkdirAll(d, 0o755)
		}
		if p := filepath.Join(d, "grove"); write(p, exe) == nil {
			return p, true, nil
		}
	}
	p := filepath.Join(local, "grove")
	if _, err := os.Lstat(p); err == nil && !ours(p) {
		return "", false, ErrTaken{p}
	}
	if err := os.MkdirAll(local, 0o755); err != nil {
		return "", false, err
	}
	return p, slices.Contains(dirs, local), write(p, exe)
}

// ours 是 p 就是 Grove 写的脚本；符号链接一律当别人的。
func ours(p string) bool {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return false
	}
	b, err := os.ReadFile(p)
	return err == nil && strings.Contains(string(b), "\n"+mark+"\n")
}

func write(p, exe string) error {
	if err := safefile.Replace(p, []byte(Script(exe)), 0o755); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	return nil
}
