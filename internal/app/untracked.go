package app

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏里的未跟踪目录：git status 不带 -uall 时把整个未跟踪的目录折叠成一项（"harness/"，
// Change.Dir），计数照它；读完状态后另外列出里面的文件（git.ListUntrackedDirs → Status.DirFiles，RefreshRepo 里和分支、
// 标签一起跑）。目录行点一下、← →、回车展开 / 收起，不开 Diff；展开后里面的文件一项一行（一层扁平，不分树），就是普通的
// 未跟踪文件：看 Diff、暂存、删除、多选都照走。

// dirWait 是状态读完、分支那几样也读完以后，最多再等列未跟踪目录多久：等不到就先贴上状态（目录先用上一次列的），列完再补。
const dirWait = 50 * time.Millisecond

// dirLists 是在后台列的未跟踪目录（git.ListUntrackedDirs 的结果）。
type dirLists struct {
	files map[string][]string
	more  map[string]bool
	err   error
}

// listDirs 在后台列 st 里的未跟踪目录。
func listDirs(r *Repo, st git.Status) dirLists {
	var dl dirLists
	dl.files, dl.more, dl.err = git.ListUntrackedDirs(r.Ctx(), r.Root, st)
	if dl.err != nil && !errors.Is(dl.err, git.ErrCanceled) {
		log.Printf("列 %s 的未跟踪目录: %v", r.Root, dl.err)
	}
	return dl
}

// waitDirs 等 dirs（nil 是没有要列的）最多 dirWait：等到了返回结果，没等到返回还要等的 late。
func waitDirs(dirs chan dirLists) (dl dirLists, late chan dirLists) {
	if dirs == nil {
		return dl, nil
	}
	select {
	case dl = <-dirs:
		return dl, nil
	case <-time.After(dirWait):
		return dl, dirs
	}
}

// lateDirs 是这次贴上去的状态里的未跟踪目录还没列完：列完了、状态还是这一次的（LoadedAt 没变）就补上。
func (gm GitMod) lateDirs(r *Repo, late chan dirLists) {
	at := r.LoadedAt
	core.Go(repoScope(gm.a, r), func(context.Context) (dirLists, error) {
		return <-late, nil
	}, func(dl dirLists, err error) {
		if err != nil || r.Gone() || r.LoadedAt != at || dl.err != nil { // err 只会是仓库移除了（scope 取消）
			return
		}
		r.Status.DirFiles, r.Status.DirMore = dl.files, dl.more
		gm.syncChangeSel()
	})
}

// keepDirs 是新状态 st 里的未跟踪目录先用 old 里列过的（同一个目录），这次的还没列完时不闪成"…"。
func keepDirs(old, st git.Status) (files map[string][]string, more map[string]bool) {
	for _, ch := range st.Changes {
		fs, ok := old.DirFiles[ch.Path]
		if !ch.Dir || !ok {
			continue
		}
		if files == nil {
			files = map[string][]string{}
		}
		files[ch.Path] = fs
		if old.DirMore[ch.Path] {
			if more == nil {
				more = map[string]bool{}
			}
			more[ch.Path] = true
		}
	}
	return files, more
}

// appendDirFiles 加上展开的未跟踪目录 dir 里的文件：一项一行；还没列到是"读取中…"，超了上限最后一行说明。
func appendDirFiles(rows []ChangeRow, r *Repo, dir string) []ChangeRow {
	files, ok := r.Status.DirFiles[dir]
	if !ok {
		return append(rows, ChangeRow{Kind: RowNote, Repo: r, InDir: dir, Title: i18n.T("读取中…")})
	}
	for _, p := range files {
		rows = append(rows, ChangeRow{Kind: RowChange, Repo: r, InDir: dir, Change: git.Change{Kind: git.Untracked, Path: p, Code: '?'}})
	}
	if r.Status.DirMore[dir] {
		rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, InDir: dir, Title: i18n.T("还有更多，整个目录请用目录行暂存或删除")})
	}
	return rows
}

// ToggleUntrackedDir 展开 / 收起 Git 栏里仓库 r 的未跟踪目录 dir（点目录行、回车、右键），选中停在它那一行。
func (gm GitMod) ToggleUntrackedDir(r *Repo, dir string) {
	gm.setDirOpen(r, dir, !PanelOf(r).DirOpen[dir])
}

func (gm GitMod) setDirOpen(r *Repo, dir string, open bool) {
	if open {
		if PanelOf(r).DirOpen == nil {
			PanelOf(r).DirOpen = map[string]bool{}
		}
		PanelOf(r).DirOpen[dir] = true
	} else {
		delete(PanelOf(r).DirOpen, dir)
	}
	gm.stopOnDir(r, dir)
}

// stopOnDir 让 Git 栏的选中停在仓库 r 的未跟踪目录 dir 那一行；换了标签就跟着标签走（同停在贮藏上）。
func (gm GitMod) stopOnDir(r *Repo, dir string) {
	gm.a.Ws.Git.wt, gm.a.Ws.Git.stash, gm.a.Ws.Git.multi = "", "", false
	gm.a.Ws.Git.dir, gm.a.Ws.Git.dirDoc = ChangeKey{r.Root, RowChange, git.Untracked, dir}, gm.a.Ed().CurrentDoc()
	gm.syncChangeSel()
}

// FoldGitDir 是 Git 栏里的 ← →：选中停在未跟踪目录上时收起 / 展开它；停在展开的目录里的文件上时 ← 回到目录那行。
func (gm GitMod) FoldGitDir(open bool) {
	rows := gm.GitRows()
	if gm.a.Ws.Git.Sel < 0 || gm.a.Ws.Git.Sel >= len(rows) {
		return
	}
	switch cr := rows[gm.a.Ws.Git.Sel]; {
	case cr.Kind == RowChange && cr.Change.Dir:
		gm.setDirOpen(cr.Repo, cr.Change.Path, open)
	case cr.InDir != "" && !open:
		gm.stopOnDir(cr.Repo, cr.InDir)
	}
}
