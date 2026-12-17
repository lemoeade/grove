package langclient

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/watch"
)

// 这个文件把文件监听看到的变化告诉语言服务器：gopls 只从 workspace/didChangeWatchedFiles 知道磁盘上新建、
// 删掉、在别处改了的文件（切分支、git pull、终端里生成代码）。
//   - watchChanged 里（Files 时）先记下文件树原来的路径，后台看变了的目录：最近改过的、原来有的是 Changed，原来没有的
//     是 Created；原来有、磁盘上没了的是 Deleted；交给 Manager.FilesChanged（它按服务器注册的 glob 筛、超过上限改重载）。
//   - 文件列表重读好以后（LSPFilesListed）再报多出来的旧文件：挪过来的（mv、文件树里改名）修改时间没变，上面那遍认不出。
//   - 切了分支（RefreshRepo 读到的分支名变了）ReloadRoot：一下子变的文件太多，让服务器整个重读。
//   - 一个目录下多于 lspScanMax 个条目时也 ReloadRoot。
// 没开语言服务器、或者没有服务器在这个仓库上注册要看文件时什么都不做（不 stat、不起 goroutine）。

const (
	lspScanMax    = 50000           // 看变化时最多看这么多个条目，再多改成重载
	lspRecentScan = 5 * time.Second // 修改时间在这么久以内算"刚改的"（监听合并 300 ms，加上排队）
)

// lspWatching 是有语言服务器在 root 上注册了要看的文件。
func (lm Mod) lspWatching(root string) bool {
	if !lm.st().subbed {
		return false
	}
	return lm.lsp().HasWatchersFor(root)
}

// LSPFilesChanged 是监听报来 r 的工作区变化 c（watchChanged，在 RefreshRepo 换掉文件树之前）。
func (lm Mod) LSPFilesChanged(r *repo.Repo, c watch.Change) {
	if !c.Files || !lm.lspWatching(r.Root) {
		return
	}
	var old map[string]bool
	if lm.h.Files(r).Loaded {
		old = make(map[string]bool, len(lm.h.Files(r).Paths))
		for _, p := range lm.h.Files(r).Paths {
			old[p] = true
		}
	}
	m, root := lm.lsp(), r.Root
	dirs, full := slices.Clone(c.Dirs), c.Full || len(c.Dirs) == 0
	since := time.Now().Add(-lspRecentScan)
	core.Spawn(func() { // 扫完直接交给语言服务器，不回主线程
		changes, over := lspScanChanges(root, dirs, full, old, since)
		if over {
			m.ReloadRoot(root)
			return
		}
		if len(changes) > 0 {
			m.FilesChanged(root, changes)
		}
	})
}

// lspScanChanges 看 root 下 dirs（仓库内路径；full 时整个仓库）里变了的文件（后台）。old 是原来的文件（仓库内路径，
// nil 是不知道：不报删掉的，刚改的都当 Changed）。over 是条目太多，该整个重载。
func lspScanChanges(root string, dirs []string, full bool, old map[string]bool, since time.Time) (changes []lsp.FileChange, over bool) {
	if full {
		dirs = []string{"."}
	}
	n := 0
	seen := map[string]bool{}
	for _, dir := range dirs {
		base := filepath.Join(root, filepath.FromSlash(dir))
		_ = filepath.WalkDir(base, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if n++; n > lspScanMax {
				return filepath.SkipAll
			}
			name := e.Name()
			if e.IsDir() {
				if p != base && (name == ".git" || name == "node_modules" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			seen[rel] = true
			fi, ierr := e.Info()
			if ierr != nil || !fi.Mode().IsRegular() || fi.ModTime().Before(since) {
				return nil
			}
			t := lsp.FileChanged
			if old != nil && !old[rel] {
				t = lsp.FileCreated
			}
			changes = append(changes, lsp.FileChange{Path: p, Type: t})
			return nil
		})
		if n > lspScanMax {
			return nil, true
		}
	}
	for p := range old {
		if seen[p] || !lspUnder(p, dirs) {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(p))
		if _, err := os.Lstat(abs); err != nil && os.IsNotExist(err) {
			changes = append(changes, lsp.FileChange{Path: abs, Type: lsp.FileDeleted})
		}
	}
	return changes, false
}

// LSPFilesListed 是 r 的文件列表重读好了，从 old 换成 now：多出来的、不是刚改的文件是挪过来的，报新建（刚改的
// LSPFilesChanged 报过了）。
func (lm Mod) LSPFilesListed(r *repo.Repo, old, now []string) {
	if !lm.lspWatching(r.Root) {
		return
	}
	m, root, since := lm.lsp(), r.Root, time.Now().Add(-lspRecentScan)
	core.Spawn(func() { // 直接交给语言服务器，不回主线程
		was := make(map[string]bool, len(old))
		for _, p := range old {
			was[p] = true
		}
		var changes []lsp.FileChange
		for _, p := range now {
			if was[p] {
				continue
			}
			abs := filepath.Join(root, filepath.FromSlash(p))
			if fi, err := os.Lstat(abs); err == nil && fi.Mode().IsRegular() && fi.ModTime().Before(since) {
				changes = append(changes, lsp.FileChange{Path: abs, Type: lsp.FileCreated})
			}
		}
		if len(changes) > 0 {
			m.FilesChanged(root, changes)
		}
	})
}

// lspUnder 是仓库内路径 p 在 dirs 里的某一个下面（"." 是整个仓库）。
func lspUnder(p string, dirs []string) bool {
	for _, d := range dirs {
		if d == "." || d == "" || p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return false
}

// LSPReloadRoot 让在 root 上的语言服务器整个重读（切了分支）。没开语言服务器时什么都不做。
func (lm Mod) LSPReloadRoot(root string) {
	if lm.st().subbed {
		lm.lsp().ReloadRoot(root)
	}
}
