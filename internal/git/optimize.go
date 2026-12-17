package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Optimize 是“优化仓库”要跑的两条命令，只写 git 自己的缓存，不碰设置、提交和工作区里的文件：
//   - graph 写提交图（commit-graph，连同每个提交改了哪些路径）：按日期排的历史、一个文件的历史、求合并基点快几倍。
//     之后的新提交不在里面，照旧一个个读；git gc 会重写它。
//   - cache 让 status 把未跟踪文件的缓存（untracked cache）写进索引：目录没变过就不用再读，刷新时的 status 快几倍。
//     在 -c 里开一次就够，写进去以后 git 一直留着它。它按目录的修改时间认，有的磁盘不更新，那里为 nil。
func Optimize(ctx context.Context, root string) (graph, cache []string, err error) {
	dir, err := RunCtx(ctx, root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil, nil, err
	}
	graph = []string{"commit-graph", "write", "--reachable"}
	if out, _ := RunCtx(ctx, root, "config", "--get-regexp", `^remote\..*\.partialclonefilter$`, "^tree:"); len(out) == 0 {
		graph = append(graph, "--changed-paths") // 没取下目录树的克隆会为它一个个去远程取
	}
	if dirTimes(strings.TrimSuffix(string(dir), "\n")) {
		cache = []string{"-c", "core.untrackedCache=true", "status", "--porcelain"}
	}
	return graph, cache, nil
}

// dirTimes 是 dir 所在的磁盘在目录里多了文件时会不会更新目录的修改时间：在里面建个临时目录试一下。
func dirTimes(dir string) bool {
	tmp, err := os.MkdirTemp(dir, "grove-mtime-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(tmp)
	old := time.Now().Add(-time.Hour)
	if os.Chtimes(tmp, old, old) != nil || os.WriteFile(filepath.Join(tmp, "x"), nil, 0o600) != nil {
		return false
	}
	st, err := os.Stat(tmp)
	return err == nil && st.ModTime().After(old.Add(time.Minute))
}
