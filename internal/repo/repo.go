// Package repo 是工作区里一个仓库的领域模型：读到的 git 状态、分支、标签、工作树，排着队的 git 写命令，
// 后台读和文件监听的记账。不认界面、不认 app：怎么读、怎么跑队列、怎么开监听还在 app 的模块里，这里只有数据和
// 只看数据的方法。各模块按仓库记的状态（Git 栏的段、历史、文件树、终端……）不是这里的字段，而是挂件（ext.go），
// 跟着仓库走、仓库丢了一起丢。
package repo

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/tasks"
)

// Repo 是工作区里的一个仓库：它的 git 状态、工作树、写命令的队列和后台读的记账。
type Repo struct {
	Name string
	Root string

	Status   git.Status
	Branches []git.Branch
	Tags     []git.Tag // 标签，新的在前，最多 git.MaxTags 个（和分支一起读）
	Err      error
	Loading  bool
	Loaded   bool
	LoadedAt time.Time
	Plain    bool      // 不在 Git 仓库里的普通文件夹：没有 git 状态、历史和提交，文件树直接列目录。读状态时判断，不保存
	Extra    git.Extra // 状态以外的几样：进行到一半的合并、HEAD、没推送的提交

	Tasks []tasks.Task // 仓库根的 package.json / Makefile / justfile / Cargo.toml / go.mod 认出来的任务（读状态时后台扫，那几个文件变了才重扫）

	real string // Root 解开符号链接（认"已打开"用；第一次读完状态才有）

	Wt  Worktrees // 这个仓库的 Git 工作树（worktrees.go）
	Ops OpQueue   // git 写命令：正在跑的和排着的（queue.go）
	bg  background

	ext map[any]any // 各模块的挂件（ext.go）
}

// New 是一个还没读状态的仓库。
func New(root string) *Repo {
	r := &Repo{Name: filepath.Base(root), Root: root}
	r.bg.ctx, r.bg.stop = context.WithCancel(context.Background())
	return r
}

// Ctx 是这个仓库所有 git 命令的 ctx：移除仓库、切工作区、关窗口时取消（Cancel）。
func (r *Repo) Ctx() context.Context { return r.bg.ctx }

// Cancel 取消仓库所有在跑的 git 命令（读的和写的），之后 Gone 为真。
func (r *Repo) Cancel() { r.bg.stop() }

// Gone 是仓库已经不在用了（移除、切工作区、关窗口）：它的读命令和写命令都取消了。
func (r *Repo) Gone() bool { return r.bg.ctx.Err() != nil }

// SetReal 记下 Root 解开符号链接的路径（读完工作树列表时）。
func (r *Repo) SetReal(p string) { r.real = p }

// IsWorktree 是这个仓库就是工作树 w（Root 一样，或解开符号链接后一样）。
func (r *Repo) IsWorktree(w Worktree) bool {
	return r.Root == w.Path || r.real != "" && (r.real == w.Real || strings.EqualFold(r.real, w.Real))
}

// InWorktree 是这个仓库就是工作树 w，或在它的目录里（里面的子模块）。只比路径。
func (r *Repo) InWorktree(w Worktree) bool {
	return r.IsWorktree(w) || files.Under(r.Root, w.Path) || r.real != "" && w.Real != "" && files.Under(r.real, w.Real)
}

// IsSubmodule 是这个仓库就是 in 里的子模块 p（仓库内路径）。只比路径、不碰磁盘，画菜单时能问。
func (r *Repo) IsSubmodule(in *Repo, p string) bool {
	at := func(root string) bool {
		dir := filepath.Join(root, filepath.FromSlash(p))
		return r.Root == dir || r.real != "" && strings.EqualFold(r.real, dir)
	}
	return at(in.Root) || in.real != "" && at(in.real)
}

// HasDir 是目录 d（绝对路径，"" 为仓库根）在这个仓库里、不在套着的别的工作树里。
// 遇到符号链接（如 macOS 的 /var ↔ /private/var）或大小写不同时按解开链接与大小写折叠后的路径比。
func (r *Repo) HasDir(d string) bool {
	if d == "" {
		return true
	}
	notNested := func(rel string) bool {
		if rel == "." {
			return true
		}
		return !slices.ContainsFunc(r.Wt.nested, func(n string) bool {
			if files.Under(rel, n) {
				return true
			}
			return (runtime.GOOS == "darwin" || runtime.GOOS == "windows") &&
				files.Under(strings.ToLower(rel), strings.ToLower(n))
		})
	}
	rel, err := filepath.Rel(r.Root, d)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return notNested(filepath.ToSlash(rel))
	}
	root := r.Root
	if r.real != "" {
		root = r.real
	}
	if git.SamePath(root, d) {
		return true
	}
	if rel := git.Under(root, d); rel != "" {
		return notNested(rel)
	}
	return false
}

// HeadName 是检出着什么，界面上写分支的地方都用它：分支名；变基停在半路时 HEAD 不在分支上，写正在变基的那个分支；
// 别的不在分支上的是"分离 HEAD · 短哈希"。还没读到是空的。停在半路的是哪种操作在 Extra.Ongoing。
func (r *Repo) HeadName() string {
	switch st := r.Status; {
	case !st.Detached():
		return st.Branch
	case r.Extra.Ongoing == git.Rebasing && r.Extra.Progress.Branch != "":
		return r.Extra.Progress.Branch
	default:
		return git.DetachedName(st.HeadOID)
	}
}

// Submodule 是 r 里路径为 p 的子模块。
func (r *Repo) Submodule(p string) (git.Submodule, bool) {
	if i := slices.IndexFunc(r.Extra.Subs, func(s git.Submodule) bool { return s.Path == p }); i >= 0 {
		return r.Extra.Subs[i], true
	}
	return git.Submodule{}, false
}

// WebRef 是在网页上看工作区里的文件时用的版本：HEAD 推送过就钉在它上面，否则是远程的默认分支。
func (r *Repo) WebRef() string {
	if r.Extra.HeadPushed() {
		return r.Extra.Head
	}
	return "HEAD"
}

// UntrackedDirOf 是 path 在仓库的哪个未跟踪目录里（那项的 Path），不在为空。
func (r *Repo) UntrackedDirOf(path string) string {
	for i := range r.Status.Changes {
		ch := &r.Status.Changes[i]
		if ch.Dir && len(path) > len(ch.Path) && strings.HasPrefix(path, ch.Path) {
			return ch.Path
		}
	}
	return ""
}

// inUntrackedDir 是 path 落在某个未跟踪目录里（列过的按 DirFiles，超了上限、还没列到的在目录里就算）。
func (r *Repo) inUntrackedDir(path string) bool {
	dir := r.UntrackedDirOf(path)
	if dir == "" {
		return false
	}
	fs, ok := r.Status.DirFiles[dir]
	_, listed := slices.BinarySearch(fs, path)
	return !ok || listed || r.Status.DirMore[dir]
}

// HasChange 是仓库现在还有 k 这一组里 path 这项改动：Status.Changes 里有，或是一个未跟踪目录里的文件
// （列过的按 DirFiles，超了上限、还没列到的在目录里就算）。
func (r *Repo) HasChange(k git.Kind, path string) bool {
	for i := range r.Status.Changes {
		if ch := &r.Status.Changes[i]; ch.Kind == k && ch.Path == path {
			return true
		}
	}
	return k == git.Untracked && r.inUntrackedDir(path)
}

// ChangeOf 是文件 rel 的未提交改动：未暂存的优先，其次已暂存、未跟踪；在未跟踪目录里的是它自己一项未跟踪。没有时 ok 为假。
func (r *Repo) ChangeOf(rel string) (ch git.Change, ok bool) {
	if ch, ok = r.Status.ChangeAt(rel); ok {
		return ch, true
	}
	if r.inUntrackedDir(rel) {
		return git.Change{Kind: git.Untracked, Path: rel, Code: '?'}, true
	}
	return git.Change{}, false
}
