package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是编辑器装订线上改动块的就地卡：点改动条（或改动块里的行号）、命令 diff.peekHunk，在这一块下面弹一张卡，
// 看 HEAD 里的旧行，还原（编辑器里直接变，⌘Z 能撤）、暂存（保存了才行，git apply --cached）、在 Diff 中打开。
// 块是 docs.HunkTracker 拿 d.Base 和 d.Buf 比的，和装订线上的改动条是同一份；卡画在 ui/peek.go。

// Peek 是开着的那张卡：哪个标签、第几块；Doc 为 nil 是没开。sel 是开卡 / 挪卡时编辑器的选区：
// 之后选区变了（点了编辑器别处、打字），光标停在某块开头（上 / 下一处改动）就把卡挪过去，不然关掉。
type Peek struct {
	Doc  *docs.Doc
	Hunk int
	sel  text.Selection
}

// peekCache 记着一个标签的块：卡开着时每帧都要，装订线接管点击也每帧问。tr 一直留着用：它记着上次的块和版本，
// 缓冲区改了只重比改动附近的几行，每次新建一个就得整篇和 HEAD 重跑一遍 diff，大文件每敲一个键都来一遍会掉帧。
type peekCache struct {
	d  *docs.Doc
	tr docs.HunkTracker
}

// peekCacheMax：最近用过的几个标签的缓存在进程共用的状态里（procState.peek；分栏同时开着几个文件时不互相挤掉），前面的是最近的。
const peekCacheMax = 4

var hunkRebuild atomic.Int64

// HunkRebuilds 是到现在为止改动块从头整篇算的次数（只给测试用）。
func HunkRebuilds() int64 { return hunkRebuild.Load() }

// DocHunks 是文件标签 d 和 HEAD（历史版本：父提交）比的改动块；没有对比基准（新文件、仓库外、大文件、NoBase）是 nil。
func (em EdMod) DocHunks(d *docs.Doc) []text.DiffHunk {
	if d == nil || d.Buf == nil || d.Base == nil || d.DiffBase() == nil || d.Big {
		return nil
	}
	peekCaches := &em.a.W.Proc.shared.peek
	var c *peekCache
	for i, e := range *peekCaches {
		if e.d == d {
			c = e
			copy((*peekCaches)[1:i+1], (*peekCaches)[:i])
			(*peekCaches)[0] = c
			break
		}
	}
	if c == nil {
		c = &peekCache{d: d}
		*peekCaches = append([]*peekCache{c}, (*peekCaches)[:min(len(*peekCaches), peekCacheMax-1)]...)
	}
	n := c.tr.Fulls()
	hs := c.tr.Hunks(d.Base, d.Buf)
	hunkRebuild.Add(int64(c.tr.Fulls() - n))
	return hs
}

// dropHunks 把标签 d 从改动块的缓存里拿掉（标签关了、窗口关了、换了工作区）：缓存是进程共用的，
// 不拿掉就一直拿着关掉的标签的缓冲区和 HEAD 那份，要等别的标签把它挤出去。
func (em EdMod) dropHunks(d *docs.Doc) {
	cs := &em.a.W.Proc.shared.peek
	*cs = slices.DeleteFunc(*cs, func(c *peekCache) bool { return c.d == d })
}

// HunkAt 是新文件第 line 行落在哪一块（-1 为不在）：块里的行，或纯删除的块标记的那一行（删在它上面；删在文件末尾的标在最后一行）。
func HunkAt(hunks []text.DiffHunk, line, lines int) int {
	for i, h := range hunks {
		switch {
		case h.NewStart <= line && line < h.NewEnd:
			return i
		case h.NewStart == h.NewEnd && (h.NewStart == line || h.NewStart >= lines && line == lines-1):
			return i
		}
	}
	return -1
}

// hunkLine 是光标停到第 i 块时在的那一行（块的第一行；删在文件末尾的是最后一行）。
func hunkLine(h text.DiffHunk, lines int) int {
	return max(0, min(h.NewStart, lines-1))
}

// TogglePeek 是点了装订线上第 line 行（或光标在那一行时的 diff.peekHunk）：落在一块里就开它的卡，那块的卡已经开着就关；
// 不在块里返回 false。
func (em EdMod) TogglePeek(d *docs.Doc, line int) bool {
	hs := em.DocHunks(d)
	i := HunkAt(hs, line, d.Buf.LineCount())
	if i < 0 {
		return false
	}
	if em.st().Peek.Doc == d && em.st().Peek.Hunk == i {
		em.ClosePeek()
		return true
	}
	em.st().Peek = Peek{Doc: d, Hunk: i, sel: d.Selection()}
	return true
}

// ClosePeek 关掉卡。
func (em EdMod) ClosePeek() { em.st().Peek = Peek{} }

// PeekHunk 是 d 上开着的卡的块和块数；没开（或开在别的标签上、块已经没了）ok 为 false。
func (em EdMod) PeekHunk(d *docs.Doc) (h text.DiffHunk, i, n int, ok bool) {
	if em.st().Peek.Doc != d || d == nil {
		return h, 0, 0, false
	}
	hs := em.DocHunks(d)
	if len(hs) == 0 {
		return h, 0, 0, false
	}
	i = min(em.st().Peek.Hunk, len(hs)-1)
	return hs[i], i, len(hs), true
}

// SyncPeek 是界面每帧画 d 之前：块没了就关；选区变了，光标停在某块开头（上 / 下一处改动、卡上的 ↑ ↓）卡跟过去，不然关掉。
func (em EdMod) SyncPeek(d *docs.Doc) {
	if em.st().Peek.Doc != d {
		return
	}
	hs := em.DocHunks(d)
	if len(hs) == 0 {
		em.ClosePeek()
		return
	}
	em.st().Peek.Hunk = min(em.st().Peek.Hunk, len(hs)-1)
	sel := d.Selection()
	if sel == em.st().Peek.sel {
		return
	}
	em.st().Peek.sel = sel
	if sel.Anchor == sel.Head {
		p := d.Buf.Pos(sel.Head)
		n := d.Buf.LineCount()
		for i, h := range hs {
			if p.Col == 0 && p.Line == hunkLine(h, n) {
				em.st().Peek.Hunk = i
				return
			}
		}
	}
	em.ClosePeek()
}

// PeekStep 把卡挪到上一块（dir < 0）或下一块，光标到那块开头、滚到视图中间；到头了不动。
func (em EdMod) PeekStep(dir int) {
	d := em.st().Peek.Doc
	_, i, n, ok := em.PeekHunk(d)
	if !ok || i+dir < 0 || i+dir >= n {
		return
	}
	h := em.DocHunks(d)[i+dir]
	d.GoTo(text.Pos{Line: hunkLine(h, d.Buf.LineCount())})
	em.st().Peek.Hunk, em.st().Peek.sel = i+dir, d.Selection()
}

// CanStepPeek 是卡上的 ↑（dir < 0）↓ 能不能点。
func (em EdMod) CanStepPeek(dir int) bool {
	_, i, n, ok := em.PeekHunk(em.st().Peek.Doc)
	return ok && i+dir >= 0 && i+dir < n
}

// PeekEditable 是卡上的“还原”能不能点：可编辑的文件标签。
func PeekEditable(d *docs.Doc) bool {
	return d != nil && d.IsFile() && !d.ReadOnly()
}

// PeekRevert 把卡上那块换回 HEAD 里的旧行（编辑器里直接改，进撤销，不问）；
// 还剩别的块，卡留在原来的序号上（就是下面那块），没有了就关。
func (em EdMod) PeekRevert() {
	d := em.st().Peek.Doc
	_, i, _, ok := em.PeekHunk(d)
	if !ok || !PeekEditable(d) {
		return
	}
	em.revertHunk(d, i)
	em.st().Peek.sel = d.Selection()
	em.SyncPeek(d)
}

// RevertHunkAt 把文件标签 d 第 line 行落在的那块改动换回 HEAD 里的旧行（编辑器的“丢弃这一块”：进撤销，不问）；
// 不在改动里、改不了时返回 false。
func (em EdMod) RevertHunkAt(d *docs.Doc, line int) bool {
	if !PeekEditable(d) {
		return false
	}
	i := HunkAt(em.DocHunks(d), line, d.Buf.LineCount())
	if i < 0 {
		return false
	}
	em.revertHunk(d, i)
	return true
}

// revertHunk 把 d 的第 i 块改动换回 HEAD 里的旧行（编辑器里直接改，进撤销）。
func (em EdMod) revertHunk(d *docs.Doc, i int) {
	hs := em.DocHunks(d)
	if i < 0 || i >= len(hs) {
		return
	}
	docs.RevertHunk(d.Base, d.Buf, hs[i])
}

// PeekStage 暂存卡上那块：文件得先保存（磁盘上就是编辑器里这份）。补丁按 HEAD 里的原样字节和磁盘上的算（行号同编辑器里的块，
// 换行照 HEAD 的，见 likeIndex），交给 git apply --cached；暂存区里这个文件已经有别的改动、和这一块挨着时 git 可能不接，
// 报出来。git add 会转换内容的文件不做（stagesAsIs）。
func (em EdMod) PeekStage() {
	d := em.st().Peek.Doc
	h, _, _, ok := em.PeekHunk(d)
	r := em.RepoOf(d)
	if !ok || r == nil || !d.IsFile() || d.Modified() || d.Rel == "" {
		return
	}
	label := i18n.T("暂存这一块")
	// 主线程先拷贝路径，避免后台读取 d.Rel / d.Abs 时与 d.Moved 产生数据竞争
	root, rel, abs := r.Root, d.Rel, d.Abs
	mtime, size, base := d.Mtime, d.Size, d.BaseSum
	type staging struct {
		patch string
		check func(ctx context.Context, root string) error
	}
	core.Go(repoScope(em.a, r), func(ctx context.Context) (st staging, err error) {
		disk, fi, err := files.ReadRegular(abs, git.MaxDiffBytes)
		if errors.Is(err, files.ErrTooLarge) {
			return st, errors.New(i18n.T("文件超过 2 MB"))
		}
		if err != nil {
			return st, err
		}
		head := git.Blob(root, "HEAD", rel)
		// 卡上的块是拿标签里的文字和基准算的：磁盘上、HEAD 里已经不是那两份，行号就指着没看过的行了
		if !fi.ModTime().Equal(mtime) || fi.Size() != size || docs.SumOf(head) != base {
			return st, errHunkStale()
		}
		if to, ok := git.ReplaceLines(head, likeIndex(head, disk), git.LineEdit{Start: h.OldStart, End: h.OldEnd, From: h.NewStart, To: h.NewEnd}); ok {
			st.patch = git.Patch(rel, head, to)
		}
		st.check = stagesAsIs(rel, head, disk)
		if st.patch == "" { // 存成别的编码的（working-tree-encoding=UTF-16）两边按行对不上：说要转换
			return st, cmp.Or(st.check(ctx, root), errHunkStale())
		}
		return st, nil
	}, func(st staging, err error) {
		if r.Gone() || errors.Is(err, context.Canceled) {
			return
		}
		if err == nil && (d.Rel != rel || d.Abs != abs) {
			err = errHunkStale()
		}
		switch {
		case errors.Is(err, errHunkMoved):
			em.a.SayNot(err.Error())
			return
		case err != nil:
			em.a.Fail(i18n.Tf("%s失败", i18n.Gap(label)), err)
			return
		}
		em.a.Ops().stagePatch(r, label, st.patch, i18n.Tf("（%s 第 %d 行起的一块）", rel, h.NewStart+1), st.check)
	})
}

// PeekOpenDiff 打开这个文件未提交改动的 Diff 标签（未暂存的优先），滚到卡上这块（新文件里同一行所在的那块：
// Diff 标签比的是暂存区，块的序号不一定一样）。
func (em EdMod) PeekOpenDiff() {
	d := em.st().Peek.Doc
	h, _, _, ok := em.PeekHunk(d)
	r := em.RepoOf(d)
	if !ok || r == nil || d.Rel == "" {
		return
	}
	var found *git.Change
	for i, ch := range r.Status.Changes {
		if ch.Path == d.Rel && (found == nil || ch.Kind == git.Unstaged) {
			found = &r.Status.Changes[i]
		}
	}
	if found == nil {
		em.a.SayNot(i18n.Tf("%s 没有未提交的改动", d.Rel))
		return
	}
	em.ClosePeek()
	dd := em.OpenDiff(r, *found, true)
	dd.HunkLine, dd.ToHunk = h.NewStart+1, true
}
