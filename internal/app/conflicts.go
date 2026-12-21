package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是三方合并：git 合并 / 变基 / 拣选留下的冲突标记，在编辑器里按块解决（界面是 ui 的 mergeBar、
// docMenu 和状态栏）。解决一块只改缓冲区（能 ⌘Z），"标记为已解决"才保存并 git add。

// Conflicted 是文件标签 d 要不要显示冲突条：blocks 是缓冲区里的冲突块，flagged 是所属仓库的状态把它列成冲突
// （仓库外的文件没有这一项，只看标记）。两样都没有就不显示。
func (om OpsMod) Conflicted(d *docs.Doc) (blocks []docs.ConflictBlock, flagged bool) {
	if !d.IsFile() || d.Buf == nil {
		return nil, false
	}
	return d.ConflictBlocks(), om.repoConflict(om.a.RepoFor(d.Root), d.Rel)
}

// repoConflict 是仓库 r 的状态里 rel 是不是冲突文件（冲突排在 Changes 最前面）。
func (om OpsMod) repoConflict(r *Repo, rel string) bool {
	if r == nil || rel == "" {
		return false
	}
	for _, ch := range r.Status.Changes {
		if ch.Kind != git.Conflict {
			return false
		}
		if ch.Path == rel {
			return true
		}
	}
	return false
}

// CurrentConflict 是 d 的光标所在（或后面第一处）冲突块的序号，没有为 -1。
func (om OpsMod) CurrentConflict(d *docs.Doc) int {
	return docs.CurrentConflict(d.ConflictBlocks(), d.CaretPos().Line)
}

// ConflictAtCursor 是光标所在的冲突块的序号（含标记行）；光标不在块里为 -1。
func (om OpsMod) ConflictAtCursor(d *docs.Doc) int {
	blocks, line := d.ConflictBlocks(), d.CaretPos().Line
	if i := docs.CurrentConflict(blocks, line); i >= 0 && blocks[i].Contains(line) {
		return i
	}
	return -1
}

// GoToConflict 把光标放到 d 的下一处（dir 1）或上一处（dir -1）冲突的 <<<<<<< 行，走到头绕回另一头。
func (om OpsMod) GoToConflict(d *docs.Doc, dir int) {
	blocks := d.ConflictBlocks()
	if i := docs.NextConflict(blocks, d.CaretPos().Line, dir); i >= 0 {
		d.JumpTo(docs.Jump{Line: blocks[i].Start})
	}
}

// stashedLabel 是 git 放回贮藏冲突时写在 >>>>>>> 后面的名字（上半块是 Updated upstream），不跟语言走。
const stashedLabel = "Stashed changes"

// MineBelow 是 d 的冲突块里"我的"在下半：变基是把我的提交一个个重新放到上游上面，停下来时 HEAD（<<<<<<< 到 =======）
// 是上游那边，我的提交在下半；放回贮藏时下半才是没提交的改动。合并、拣选、还原时我的在上半。
func (om OpsMod) MineBelow(d *docs.Doc) bool {
	if r := om.a.RepoFor(d.Root); r != nil && r.Extra.Ongoing == git.Rebasing {
		return true
	}
	blocks := d.ConflictBlocks()
	return len(blocks) > 0 && blocks[0].TheirsLabel == stashedLabel
}

// mineTake 把界面上的 how（ours 是我的）换成按位置的（ours 是上半）。
func (om OpsMod) mineTake(d *docs.Doc, how docs.Take) docs.Take {
	if om.MineBelow(d) {
		return how.Flip()
	}
	return how
}

// ResolveConflict 把 d 的第 i 处冲突换成 how 那样（用我的 / 用他们的 / 两个都要），光标放到换上的第一行。
// 只改缓冲区，一次 ⌘Z 撤回；保存、git add 是"标记为已解决"的事。
func (om OpsMod) ResolveConflict(d *docs.Doc, i int, how docs.Take) {
	blocks := d.ConflictBlocks()
	if i < 0 || i >= len(blocks) || !d.Editable() {
		return
	}
	start, end, repl := docs.Resolved(d.Buf.String(), blocks[i], om.mineTake(d, how))
	d.Buf.Edit(text.Edit{Start: start, End: end, Text: repl})
	d.JumpTo(docs.Jump{Line: blocks[i].Start})
}

// ResolveCurrent 解决光标所在（或后面第一处）的冲突：冲突条的按钮和 ⌃⌥1 / 2 / 3。
func (om OpsMod) ResolveCurrent(d *docs.Doc, how docs.Take) {
	om.ResolveConflict(d, om.CurrentConflict(d), how)
}

// ResolveAll 先问，再把 d 的每处冲突都换成 how（全部用我的 / 他们的），一次 ⌘Z 撤回全部。
func (om OpsMod) ResolveAll(d *docs.Doc, how docs.Take) {
	n := len(d.ConflictBlocks())
	if n == 0 || !d.Editable() {
		return
	}
	title, msg, button := i18n.Tn("%d 处冲突全部用我的？", n), i18n.T("他们那边的改动会丢掉；能 ⌘Z 撤销。"), i18n.T("全部用我的")
	if how == docs.TakeTheirs {
		title, msg, button = i18n.Tn("%d 处冲突全部用他们的？", n), i18n.T("我们这边的改动会丢掉；能 ⌘Z 撤销。"), i18n.T("全部用他们的")
	}
	om.a.Ask(title, msg, button, func() { om.resolveAll(d, how) })
}

func (om OpsMod) resolveAll(d *docs.Doc, how docs.Take) {
	if d == nil || d.Buf == nil || !d.Editable() || om.a.Ed().GroupOf(d) == nil {
		return
	}
	blocks := d.ConflictBlocks()
	if len(blocks) == 0 {
		return
	}
	d.Buf.Edit(docs.ResolvedAll(d.Buf.String(), blocks, om.mineTake(d, how))...) // 偏移都按改之前的文字算，Edit 一次改完
	d.JumpTo(docs.Jump{Line: blocks[0].Start})
}

// MarkResolved 是冲突条和右键的"标记为已解决"：没保存就先保存（失败就停），再 git add。
// 缓冲区里还有冲突标记就先问一声，标记会原样进提交。
func (om OpsMod) MarkResolved(d *docs.Doc) {
	r := om.a.RepoFor(d.Root)
	if r == nil || d.Rel == "" || !d.IsFile() || d.Buf == nil {
		return
	}
	if d.NeedsOverwrite() {
		om.a.SayNot(i18n.T("这个文件在磁盘上被改过了：先在上面那条里选重新读取或保留我的"))
		return
	}
	mark := func() {
		if r.Gone() || d.Buf == nil {
			return
		}
		if d.NeedsOverwrite() {
			om.a.SayNot(i18n.T("这个文件在磁盘上被改过了：先在上面那条里选重新读取或保留我的"))
			return
		}
		if d.Modified() && om.a.Ed().WriteDoc(d, true) != nil {
			return
		}
		om.addResolved(r, d.Rel)
	}
	if n := len(d.ConflictBlocks()); n > 0 {
		om.askMarkers(n, mark)
		return
	}
	mark()
}

// addResolved 是标记为已解决的 git add：就是要暂存冲突的文件，不做 Stage 那个核对。
func (om OpsMod) addResolved(r *Repo, rel string) {
	om.a.Git().markGitAfter(r, []string{rel})
	om.RunOp(r, i18n.T("暂存"), onPaths([]string{rel}, "add", "-A")...)
}

// MarkResolvedPath 是 Git 栏冲突行的"标记为已解决"（行上的 ✓、右键）：文件开着就照它的标签来（先保存）；
// 没开着就看磁盘上的文件还有没有冲突标记，有就先问。读文件、数标记在后台（文件可能很大、卷可能很慢），
// 回来了再问 / 暂存。
func (om OpsMod) MarkResolvedPath(r *Repo, rel string) {
	for _, d := range om.a.Ed().LiveDocs() {
		if d.IsFile() && d.Root == r.Root && d.Rel == rel && d.Buf != nil {
			om.MarkResolved(d)
			return
		}
	}
	mark := func() {
		if !r.Gone() {
			om.addResolved(r, rel)
		}
	}
	abs := filepath.Join(r.Root, filepath.FromSlash(rel))
	core.Go(repoScope(om.a, r), func(context.Context) (int, error) {
		return conflictsOnDisk(abs)
	}, func(n int, err error) {
		if r.Gone() || errors.Is(err, context.Canceled) {
			return
		}
		switch {
		case err != nil:
			om.a.Fail(i18n.T("标记为已解决失败"), err)
		case n > 0:
			om.askMarkers(n, mark)
		default:
			mark()
		}
	})
}

// conflictsOnDisk 数磁盘上的文件 abs 里还有几处冲突标记。文件没了（一边删了：git add -A 按删掉记）、是目录（子模块的冲突）、
// 大过 git.MaxDiffBytes（不为了数标记把它整个读进来）都算没有；FIFO、套接字、设备报错，读它们会一直卡着。
func conflictsOnDisk(abs string) (int, error) {
	f, _, err := files.OpenRegular(abs)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return 0, nil
	case errors.Is(err, files.ErrNotRegular):
		if fi, lerr := os.Lstat(abs); lerr == nil && fi.IsDir() {
			return 0, nil
		}
		return 0, err
	case err != nil:
		return 0, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, git.MaxDiffBytes+1))
	if err != nil || len(b) > git.MaxDiffBytes {
		return 0, err
	}
	return len(docs.ParseConflicts(string(b))), nil
}

func (om OpsMod) askMarkers(n int, fn func()) {
	om.a.Ask(i18n.Tn("还有 %d 处冲突标记，标成已解决？", n), i18n.T("标记（<<<<<<< 等）会原样进提交。"), i18n.T("仍然标记"), fn)
}

// OpenConflict 是 Git 栏单击冲突行：在编辑器里打开那个文件（冲突条在上面）。工作区里没有这个文件
// （我们这边删了）时还是开 HEAD ↔ 工作区的 Diff。
func (om OpsMod) OpenConflict(r *Repo, ch git.Change, pin bool) *docs.Doc {
	if _, err := os.Stat(filepath.Join(r.Root, filepath.FromSlash(ch.Path))); err != nil {
		return om.a.Ed().OpenDiff(r, ch, pin)
	}
	return om.a.Ed().OpenFile(r, ch.Path, pin)
}

// OpenStagesDiff 开冲突文件"两边的 diff"：索引里的 :2（HEAD 那边）↔ :3（合进来的），只读。
func (om OpsMod) OpenStagesDiff(r *Repo, rel string) *docs.Doc {
	return om.a.Ed().OpenDiff(r, git.Change{Kind: git.Conflict, Path: rel, Code: 'S'}, true)
}
