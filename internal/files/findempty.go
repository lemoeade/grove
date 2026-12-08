package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// walkEmpty 是不靠 find 的 findEmpty，Windows 用；各平台都编译，测试在 macOS 上也拿它和 find 比。
// 和 find 一样不跟符号链接（Windows 的目录联接 ReadDir 也不算目录），读不了的目录跳过。
func walkEmpty(ctx context.Context, root string, in, skip []string) []string {
	skipped := make(map[string]bool, len(skip))
	for _, d := range skip {
		skipped[strings.TrimSuffix(d, "/")] = true
	}
	var dirs []string
	var walk func(p string)
	walk = func(p string) { // p 是仓库内路径，根为空
		if ctx.Err() != nil || p != "" && (BaseName(p) == ".git" || skipped[p]) {
			return
		}
		ents, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(p)))
		if err == nil && len(ents) == 0 && p != "" {
			dirs = append(dirs, p)
		}
		for _, e := range ents {
			if e.IsDir() {
				walk(JoinPath(p, e.Name()))
			}
		}
	}
	if len(in) == 0 {
		in = []string{""}
	}
	for _, p := range in {
		if fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p))); p == "" || err == nil && fi.IsDir() {
			walk(p)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}
