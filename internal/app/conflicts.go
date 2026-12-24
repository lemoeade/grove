package app

import (
	"context"
	"errors"
	"os"
	"path"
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

// Conflicted 是标签 d 要不要显示冲突条：blocks 是缓冲区里的冲突块，flagged 是所属仓库的状态把它列成冲突
// （仓库外的文件没有这一项，只看标记）。两样都没有就不显示。
func (om OpsMod) Conflicted(d *docs.Doc) (blocks []docs.ConflictBlock, flagged bool) {
	if d.IsFile() && d.Buf != nil {
		blocks = d.ConflictBlocks()
	}
	_, _, flagged = om.conflictOf(d)
	return blocks, flagged
}

// conflictSeen 挂在文件标签上：这一次冲突里见过它几处、见没见过它被仓库当成冲突。
type conflictSeen struct {
	at      conflictAt
	total   int  // 见过的最多几处：少了的就是解决掉的
	flagged bool // 仓库把它当过冲突
	dropped bool // 是删掉这个文件解决的（DropFile）

	// 没有标记的（lookWhole）：第 gen 次读的标签问过了、有没有结果、结果是什么
	asked, known bool
	gen          int
	got          wholeLook
	looking      core.Latest
}

// conflictAt 是哪一次冲突：操作走到下一个提交、结束了，HEAD 换了，都是另一次。
type conflictAt struct {
	op   git.Ongoing
	step int
	head string // 停在的那个提交
	on   string // HEAD
}

func conflictSeenKey() docs.ExtKey[conflictSeen] {
	return docs.ExtKey[conflictSeen]{Name: "app.conflicts", Path: true}
}

func conflictAtOf(r *Repo) conflictAt {
	if r == nil {
		return conflictAt{}
	}
	p := r.Extra.Progress
	return conflictAt{op: r.Extra.Ongoing, step: p.Step, head: p.Head, on: r.Status.HeadOID}
}

// syncConflicts 每帧记下标签 d 的冲突（conflictSeen）：冲突条上的“已解决几处”、解决完以后还留着那一条，都靠它。
func (om OpsMod) syncConflicts(d *docs.Doc) {
	blocks, flagged := om.Conflicted(d)
	if len(blocks) == 0 && !flagged {
		return
	}
	seen, at := docs.Ext(d, conflictSeenKey()), conflictAtOf(om.a.RepoFor(d.Root))
	if seen.at != at {
		seen.looking.Cancel()
		*seen = conflictSeen{at: at, looking: seen.looking}
	}
	seen.total, seen.flagged = max(seen.total, len(blocks)), seen.flagged || flagged
	if r, ch, ok := om.conflictOf(d); ok {
		om.lookWhole(r, d, ch, seen)
	}
}

// ConflictsSolved 是 d 的冲突里已经解决了几处（⌘Z 回来的又算没解决）。
func (om OpsMod) ConflictsSolved(d *docs.Doc) int {
	seen := docs.ExtIf(d, conflictSeenKey())
	if seen == nil || seen.at != conflictAtOf(om.a.RepoFor(d.Root)) {
		return 0
	}
	return max(0, seen.total-len(d.ConflictBlocks()))
}

// ConflictDone 是 d 是个刚解决完的冲突文件，而这一趟还没完：别的文件还有冲突，或者停下来的操作等着继续。
// 冲突条因此还留着，接着去下一个文件、继续，都不用回 Git 栏里找。
func (om OpsMod) ConflictDone(d *docs.Doc) bool {
	r, seen := om.a.RepoFor(d.Root), docs.ExtIf(d, conflictSeenKey())
	if r == nil || seen == nil || !seen.flagged || seen.at != conflictAtOf(r) {
		return false
	}
	blocks, flagged := om.Conflicted(d)
	return len(blocks) == 0 && !flagged && (r.Status.Conflicts > 0 || r.Extra.Ongoing != git.NoOp)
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
		om.a.Ed().hidePreview(d)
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

// ResolveAll 把 d 的每处冲突都换成 how（全部用我的 / 他们的）。只改缓冲区，不先问：一次 ⌘Z 撤回全部，提示上也有"撤销"。
func (om OpsMod) ResolveAll(d *docs.Doc, how docs.Take) {
	blocks := d.ConflictBlocks()
	if len(blocks) == 0 || !d.Editable() {
		return
	}
	d.Buf.Edit(docs.ResolvedAll(d.Buf.String(), blocks, om.mineTake(d, how))...) // 偏移都按改之前的文字算，Edit 一次改完
	d.JumpTo(docs.Jump{Line: blocks[0].Start})
	said := i18n.Tn("%d 处冲突都用了我的", len(blocks))
	if how == docs.TakeTheirs {
		said = i18n.Tn("%d 处冲突都用了他们的", len(blocks))
	}
	om.a.Say(said)
	v := d.Buf.Version()
	om.a.Offer(i18n.T("撤销"), func() { // 之后又改过、关掉了的不撤：撤的就不是这一步了
		if !om.a.Ed().live(d) || d.Buf == nil || d.Buf.Version() != v {
			om.a.SayNot(i18n.Tf("%s 之后又改过了，没有撤销；在编辑器里 ⌘Z", d.Title))
			return
		}
		d.Buf.Undo()
	})
}

// MarkResolved 是冲突条和右键的"标记为已解决"：没保存就先保存（失败就停），再 git add。要先问的见 askResolved。
// 只读的标签（大文件、二进制）里没有要存的，也没扫过标记：照磁盘上的文件来。
func (om OpsMod) MarkResolved(d *docs.Doc) {
	r := om.a.RepoFor(d.Root)
	if r == nil || d.Rel == "" {
		return
	}
	if !d.IsFile() || d.Buf == nil { // 图片、打不开的、工作区里没有了的
		om.markOnDisk(r, d.Rel)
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
		if d.Modified() && om.a.Ed().writeQuiet(d) != nil {
			return
		}
		om.addResolved(r, d.Rel, om.keptSaid(r, d.Rel, leftover{}))
	}
	if !d.Editable() {
		om.markOnDisk(r, d.Rel)
		return
	}
	om.askResolved(r, d.Rel, leftover{marks: len(d.ConflictBlocks())}, mark)
}

// addResolved 是标记为已解决的 git add（放回贮藏时有冲突的是 git reset，见 settleArgs）：就是要暂存冲突的文件，不做 Stage 那个核对。做成了只说 said（空是不说）：列表里
// 挪走了，冲突条换成下一步（ConflictDone），只有留下了哪一边看不出来（keptSaid）。选中的行往下挪，主区留在原来的标签上。
func (om OpsMod) addResolved(r *Repo, rel, said string) {
	o := pathOp(i18n.T("标记为已解决"), []string{rel}, settleArgs(r, rel)...)
	if said != "" {
		o.Then = func(string) { om.a.Say(said) }
	}
	om.markAndRun(r, []string{rel}, true, o)
}

// MarkResolvedPath 是 Git 栏冲突行的"标记为已解决"（行上的 ✓、右键）：文件开着就照它的标签来（先保存）；
// 没开着就照磁盘上的文件来。
func (om OpsMod) MarkResolvedPath(r *Repo, rel string) {
	for _, d := range om.a.Ed().LiveDocs() {
		if d.IsFile() && d.Root == r.Root && d.Rel == rel && d.Buf != nil {
			om.MarkResolved(d)
			return
		}
	}
	om.markOnDisk(r, rel)
}

// markOnDisk 照磁盘上的文件把 rel 标记为已解决。读文件、数标记在后台（文件可能很大、卷可能很慢），回来了再问 / 暂存。
func (om OpsMod) markOnDisk(r *Repo, rel string) {
	root, abs := r.Root, filepath.Join(r.Root, filepath.FromSlash(rel))
	core.Go(repoScope(om.a, r), func(ctx context.Context) (leftover, error) {
		left, err := conflictsOnDisk(ctx, abs)
		if err == nil && left.binary {
			if c, _, err := git.ReadConflict(ctx, root, rel); err == nil {
				left.now = sideOf(c)
			}
		}
		return left, err
	}, func(left leftover, err error) {
		if r.Gone() || errors.Is(err, context.Canceled) {
			return
		}
		if err != nil {
			om.a.Fail(i18n.T("标记为已解决失败"), err)
			return
		}
		om.askResolved(r, rel, left, func() {
			if !r.Gone() {
				om.addResolved(r, rel, om.keptSaid(r, rel, left))
			}
		})
	})
}

// leftover 是一个冲突文件里还剩什么没处理：几处冲突标记；没有标记可看的是哪一种，什么都不剩是零值。
type leftover struct {
	marks             int
	gone, sub, binary bool         // 工作区里没有它、是子模块、是二进制
	now               ConflictSide // 二进制的现在是哪一边的
}

// conflictsOnDisk 看磁盘上的文件 abs 还剩什么没处理，多大的文件都扫完；FIFO、套接字、设备报错，读它们会一直卡着。
func conflictsOnDisk(ctx context.Context, abs string) (left leftover, err error) {
	f, _, err := files.OpenRegular(abs)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return leftover{gone: true}, nil
	case errors.Is(err, files.ErrNotRegular):
		if fi, lerr := os.Lstat(abs); lerr == nil && fi.IsDir() {
			return leftover{sub: true}, nil
		}
		return left, err
	case err != nil:
		return left, err
	}
	defer f.Close()
	left.marks, left.binary, err = docs.CountConflicts(ctx, f)
	return left, err
}

// askResolved 把冲突文件 rel 标记为已解决（mark）之前先看还剩什么，要问的有三样：标记没处理完，会原样进提交；两边都有的文件
// 工作区里却没有了，标记就是删掉它；子模块，标记就是选了现在检出的那个提交，另一边的不进结果。一边删了的、二进制的不问：
// 冲突条和右键菜单上写着留下的是哪一边、能换。
func (om OpsMod) askResolved(r *Repo, rel string, left leftover, mark func()) {
	ch, _ := conflictAtPath(r, rel)
	var msg, button string
	switch {
	case left.marks > 0:
		om.a.Ask(i18n.Tn("还有 %d 处冲突标记，标成已解决？", left.marks), i18n.T("标记（<<<<<<< 等）会原样进提交。"), i18n.T("仍然标记"), mark)
		return
	case left.gone && !ch.NoHead() && !ch.NoIn():
		msg, button = i18n.T("工作区里没有这个文件：标记以后按删除提交，两边对它的改动都不会进结果。"), i18n.T("按删除提交")
	case left.sub:
		msg, button = i18n.T("两边把这个子模块指到了不同的提交：标记以后记下它现在检出的那个。要用别的，先在子模块里切过去。"), i18n.T("用现在的提交")
	default:
		mark()
		return
	}
	om.a.Ask(i18n.Tf("把 %s 标记为已解决？", path.Base(rel)), msg, button, mark)
}

// OpenConflict 是 Git 栏单击冲突行：在编辑器里打开那个文件（冲突条在上面），光标放到第一处冲突；它本来就在眼前的不动光标。
// 工作区里没有这个文件（我们这边删了）时还是开 HEAD ↔ 工作区的 Diff。
func (om OpsMod) OpenConflict(r *Repo, ch git.Change, pin bool) *docs.Doc {
	if _, err := os.Stat(filepath.Join(r.Root, filepath.FromSlash(ch.Path))); err != nil {
		return om.a.Ed().OpenDiff(r, ch, pin)
	}
	was := om.a.Ed().CurrentDoc()
	d := om.a.Ed().OpenFile(r, ch.Path, pin)
	if d != nil && d != was && (d.Loading || len(d.ConflictBlocks()) > 0) { // 标记都处理完了的留在原来的地方
		om.a.Ed().hidePreview(d)
		d.JumpTo(docs.Jump{Conflict: true})
	}
	return d
}

// OpenStagesDiff 开冲突文件"两边的 diff"：索引里的 :2（HEAD 那边）↔ :3（合进来的），只读。
func (om OpsMod) OpenStagesDiff(r *Repo, rel string) *docs.Doc {
	return om.a.Ed().OpenDiff(r, git.Change{Kind: git.Conflict, Path: rel, Code: 'S'}, true)
}
