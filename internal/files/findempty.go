package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// FindEmpty 是 root（磁盘路径）下的空目录，仓库内路径、排好序；in 不空时只在这几个目录（仓库内路径）里找。不进 .git，也不进
// skip 里的目录（仓库内路径，末尾的 / 可有可无），它们自己也不列：被忽略的 node_modules 那样的目录里的空目录反正不显示，
// 整棵走一遍却要几秒。不跟符号链接（Windows 的目录联接 ReadDir 也不算目录），读不了的目录跳过，读到的照用。
// 子模块、嵌套仓库里的也会列出来，调用方去掉。只读磁盘，在后台调；ctx 取消了返回 nil。
//
// 不起 find：它读的是同样的目录，多一个进程，每一项还要和跳过的逐个比名字，量下来慢 2–4 倍。
func FindEmpty(ctx context.Context, root string, in, skip []string) []string {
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
