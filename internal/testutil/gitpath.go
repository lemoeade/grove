package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// macOS 自带的 /usr/bin/git 是 xcrun 的转发壳，每起一次先找一遍真的 git，多花十几到二十毫秒；一个界面测试连搭仓库带刷新
// 要起十几个 git，整套测试有近一半时间花在这上面。测试进程一起来就把真的那个所在的目录放到 PATH 最前面，测试自己跑的 git
// 和被测的应用跑的都用它。装了别的 git（Homebrew）、不在 macOS 上的不动。
func init() {
	if runtime.GOOS != "darwin" {
		return
	}
	if p, err := exec.LookPath("git"); err != nil || p != "/usr/bin/git" {
		return
	}
	out, err := exec.Command("git", "--exec-path").Output() // 里面只有 git 自己的程序，不会顺带换掉别的命令
	if err != nil {
		return
	}
	dir := strings.TrimSpace(string(out))
	if _, err := os.Stat(filepath.Join(dir, "git")); err != nil {
		return
	}
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
