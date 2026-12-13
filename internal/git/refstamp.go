package git

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// maxStampRefs 是 RefStamp 最多看几个松散引用：再多（没打过包的大仓库）看一遍不比直接读历史省多少。
const maxStampRefs = 1000

// RefStamp 是仓库 root 里决定历史长什么样的那些东西的指纹：HEAD、所有分支 / 标签 / 远程分支（松散的、打包的、reftable 的）、
// 配置和浅克隆的边界。两次一样，git log 的结果就一样；暂存、git status 顺手改写 index 时它不变。
// 松散的引用看内容（一行哈希），别的文件看大小和修改时间，普通仓库不起 git 进程；读不了、松散引用太多时返回空串，调用方当作变了。
func RefStamp(ctx context.Context, root string) string {
	gitDir, commonDir, err := GitDirsCtx(ctx, root)
	if err != nil {
		return ""
	}
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	dst := append(make([]byte, 0, 1024), head...)
	for _, n := range [...]string{"packed-refs", "config", "shallow", "info/grafts", "reftable/tables.list"} {
		dst = stampFile(dst, n, filepath.Join(commonDir, filepath.FromSlash(n)))
	}
	dirs := []string{filepath.Join(commonDir, "refs")}
	if gitDir != commonDir { // 链接的工作树自己的：config.worktree、reftable，和 refs/bisect 这些
		dst = stampFile(dst, "config.worktree", filepath.Join(gitDir, "config.worktree"))
		dst = stampFile(dst, "worktree reftable", filepath.Join(gitDir, "reftable", "tables.list"))
		dirs = append(dirs, filepath.Join(gitDir, "refs"))
	}
	n := 0
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			switch {
			case err != nil:
				if os.IsNotExist(err) { // 刚被删掉、打了包；没有 refs 目录
					return nil
				}
				return err
			case e.IsDir():
				return ctx.Err()
			}
			if n++; n > maxStampRefs {
				return fs.SkipAll
			}
			ref, err := os.ReadFile(p)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			dst = append(append(append(append(dst, p...), 0), ref...), '\n')
			return nil
		})
		if err != nil || n > maxStampRefs {
			return ""
		}
	}
	return string(dst)
}

// stampFile 把文件 p 的大小、修改时间记在名字 name 下追加进 dst；没有这个文件只记名字。
func stampFile(dst []byte, name, p string) []byte {
	dst = append(append(dst, name...), 0)
	if fi, err := os.Stat(p); err == nil {
		dst = strconv.AppendInt(dst, fi.Size(), 36)
		dst = strconv.AppendInt(append(dst, ' '), fi.ModTime().UnixNano(), 36)
	}
	return append(dst, '\n')
}
