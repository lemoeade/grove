package app

import (
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏里的未跟踪目录：git status 不带 -uall 时把整个未跟踪的目录折叠成一项（"harness/"，
// Change.Dir），计数照它；读完状态后另外列出里面的文件（git.ListUntrackedDirs → Status.DirFiles，RefreshRepo 里和分支、
// 标签一起跑）。目录行点一下、← →、回车展开 / 收起，不开 Diff；展开后里面的文件一项一行（一层扁平，不分树），就是普通的
// 未跟踪文件：看 Diff、暂存、删除、多选都照走。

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
	gm.a.Ws.Git.dir, gm.a.Ws.Git.dirDoc = ChangeKey{r.Root, RowChange, git.Untracked, dir}, gm.ed().CurrentDoc()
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
