package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是 Diff 标签里一块改动（hunk）上的按钮：未暂存的 diff（索引 ↔ 工作区）能暂存、丢弃这一块，
// 已暂存的（HEAD ↔ 索引）能取消暂存这一块。补丁由 git.ReplaceLines、git.Patch 按这个 Diff 标签两边原样的内容算（新的
// 一边能改时是缓冲区里的，newSide），交给 git apply：暂存是 --cached，取消暂存是 --cached -R。丢弃是改缓冲区（discardIn，能撤销）；
// 文件改不了时才是 git apply -R（改工作区，先问）。

// HunkOps 是 d 这个 Diff 标签的每一块上能点什么。未跟踪、有冲突、提交里的，以及新加 / 删掉 / 改了类型的
// 整个文件没有：那些在 Git 栏按整个文件做。
func HunkOps(d *docs.Doc) (stage, unstage, discard bool) {
	if d == nil || !d.IsChangeDiff() || d.DiffModel == nil {
		return false, false, false
	}
	ch := d.Change
	switch {
	case ch.Kind == git.Unstaged && ch.Code == 'M':
		return true, false, true
	case ch.Kind == git.Staged && (ch.Code == 'M' || ch.Code == 'R'):
		return false, true, false
	}
	return false, false, false
}

// hunkPatch 是 d 里第 h 块的补丁：stage 为真时从旧的一边套上这一块（git apply 正着打），否则从新的一边
// 去掉这一块（反着打）。ok 为 false 时这一块已经对不上（diff 刚重读过），什么也不做。
func hunkPatch(d *docs.Doc, h text.DiffHunk, stage bool) (string, bool) {
	old, nw := d.Raw[0], newSide(d)
	if stage {
		to, ok := git.ReplaceLines(old, likeIndex(old, nw), git.LineEdit{Start: h.OldStart, End: h.OldEnd, From: h.NewStart, To: h.NewEnd})
		return git.Patch(d.Change.Path, old, to), ok
	}
	from, ok := git.ReplaceLines(nw, old, git.LineEdit{Start: h.NewStart, End: h.NewEnd, From: h.OldStart, To: h.OldEnd})
	return git.Patch(d.Change.Path, from, nw), ok
}

// likeIndex 是工作区里的 nw 放进暂存区时的样子：暂存区里全是 LF、工作区里全是 CRLF 时（.gitattributes 的 eol=crlf、
// core.autocrlf）换成 LF，和 git add 一样。git apply --cached 不替我们换，原样放进去就成了两种换行混着。
// 还有单独的 \r 的不换：换完它会和后面的 \n 并成一个换行，行号就对不上了（git 真要换的，stagesAsIs 会拦下）。
func likeIndex(index, nw []byte) []byte {
	lf, crlf := []byte("\n"), []byte("\r\n")
	n := bytes.Count(nw, crlf)
	if !bytes.Contains(index, lf) || bytes.Contains(index, crlf) || bytes.Count(nw, lf) != n || bytes.Count(nw, []byte("\r")) != n {
		return nw
	}
	return bytes.ReplaceAll(nw, crlf, lf)
}

// stagesAsIs 是暂存 path 里的一块、几行之前在后台看的（index 是暂存区里的，nw 是工作区里的）：git add 时除了换行
// （likeIndex）不用转换。补丁里是工作区原样的字节，要转换编码的（working-tree-encoding）、过 filter 的（LFS）放进去就坏了：
// 不放，只能暂存整个文件。
func stagesAsIs(path string, index, nw []byte) func(ctx context.Context, root string) error {
	same := [][]byte{nw, likeIndex(index, nw)}
	if crlf := []byte("\r\n"); bytes.Contains(index, crlf) { // text=auto：暂存区里是 CRLF 的 git add 不换，HashAdded 却当要换
		same = append(same, bytes.ReplaceAll(nw, crlf, []byte("\n")))
	}
	return func(ctx context.Context, root string) error {
		added, err := git.HashAdded(ctx, root, path, nw)
		for _, b := range same {
			if err != nil {
				return err
			}
			var raw string
			if raw, err = git.HashRaw(ctx, root, b); err == nil && raw == added {
				return nil
			}
		}
		return cmp.Or(err, errors.New(i18n.Tf("%s 放进暂存区时 git 要转换内容（编码、换行或 filter），只能暂存整个文件。", path)))
	}
}

// hunkNote 是输出栏里那条 git apply 后面的说明：哪个文件、哪几行。
func hunkNote(d *docs.Doc, h text.DiffHunk) string {
	return i18n.Tf("（%s 第 %d 行起的一块）", d.Change.Path, h.NewStart+1)
}

// applyHunk 把补丁交给 git apply；补丁空了（两边已经一样）就不跑。
func (om OpsMod) applyHunk(d *docs.Doc, h text.DiffHunk, label string, stage bool, args ...string) {
	r := om.a.RepoFor(d.Root)
	if r == nil {
		return
	}
	patch, ok := hunkPatch(d, h, stage)
	if !ok || patch == "" {
		om.a.SayNot(errHunkStale().Error())
		return
	}
	var check func(ctx context.Context, root string) error
	if stage {
		check = stagesAsIs(d.Change.Path, d.Raw[0], newSide(d))
	}
	om.applyPatch(d, r, label, patch, hunkNote(d, h), check, args...)
}

// stagePatch 把补丁 patch 放进 r 的暂存区（git apply --cached）；check 见 Op.Check。
func (om OpsMod) stagePatch(r *Repo, label, patch, note string, check func(ctx context.Context, root string) error) {
	args := []string{"apply", "--cached", "--whitespace=nowarn", "-"}
	om.enqueue(r, &Op{Label: label, Cmd: opCmdLine(args) + note, Args: args, Input: patch, Check: check})
}

// applyPatch 把 d 里没保存的字存盘以后，把补丁交给 git apply（args）；check 见 Op.Check。做成了不说：那一处从 Diff 里没了，
// 后面一处成了当前的，没露在画面里就滚过去。选中的行也不再选着。
func (om OpsMod) applyPatch(d *docs.Doc, r *Repo, label, patch, note string, check func(ctx context.Context, root string) error, args ...string) {
	args = append(args, "-")
	om.afterSave(d, func() {
		om.enqueue(r, &Op{Label: label, Cmd: opCmdLine(args) + note, Args: args, Input: patch, Check: check, End: quietDone, Then: func(string) {
			ClearSelectedLines(d)
			d.ShowHunkAfter()
		}})
	})
}

// errHunkMoved 是这一块和 diff 读到的两边对不上了（刚重读过）；带话的用 errHunkStale。
var errHunkMoved = errors.New("app: hunk moved")

type hunkMoved struct{ humanErr }

func (e hunkMoved) Unwrap() []error { return []error{errHunkMoved, e.humanErr} }

// errHunkStale 是 errHunkMoved 配上给人看的话：什么都没做，等重读。
func errHunkStale() error {
	return hunkMoved{humanErr(i18n.T("这一块已经和磁盘上的对不上了，等 diff 重读后再试"))}
}

// StageHunk 暂存未暂存 diff 里的一块（git apply --cached）。
func (om OpsMod) StageHunk(d *docs.Doc, h text.DiffHunk) {
	om.applyHunk(d, h, i18n.T("暂存这一块"), true, "apply", "--cached", "--whitespace=nowarn")
}

// UnstageHunk 取消暂存已暂存 diff 里的一块（git apply --cached -R）。
func (om OpsMod) UnstageHunk(d *docs.Doc, h text.DiffHunk) {
	om.applyHunk(d, h, i18n.T("取消暂存这一块"), false, "apply", "--cached", "-R", "--whitespace=nowarn")
}

// DiscardHunk 丢弃未暂存 diff 里的一块：能改的改缓冲区（能撤销，不问）；不能改的 git apply -R，先问。补丁在问之前就按问的那一块算好：
// 问着的时候 diff 重读了（Raw 换了），按新内容和旧行号再算会丢掉别的行；算好的补丁带着上下文，
// 工作区变了 git apply 对不上就不改。
func (om OpsMod) DiscardHunk(d *docs.Doc, h text.DiffHunk) {
	r := om.a.RepoFor(d.Root)
	if r == nil {
		return
	}
	label := i18n.T("丢弃这一块")
	if f := diffFile(d); f != nil {
		if h.OldEnd > d.DiffModel.Old.LineCount() || h.NewEnd > f.Buf.LineCount() {
			om.a.SayNot(errHunkStale().Error())
			return
		}
		om.discardIn(d, label, docs.RevertHunkEdit(d.DiffModel.Old.Snapshot(), f.Buf.Snapshot(), h))
		return
	}
	patch, ok := hunkPatch(d, h, false)
	if !ok || patch == "" {
		om.a.SayNot(errHunkStale().Error())
		return
	}
	note := hunkNote(d, h)
	n := max(h.NewEnd-h.NewStart, h.OldEnd-h.OldStart)
	lines := strings.TrimSpace(i18n.Tn("第 %d 行起的 %d 行", h.NewStart+1, n))
	om.a.AskDanger(i18n.Tf("丢弃 %s 里的这一块改动？", d.Change.Path),
		i18n.Tf("工作区里%s会恢复成暂存区的样子，不能撤销。", lines), i18n.T("丢弃"), func() {
			om.applyPatch(d, r, label, patch, note, nil, "apply", "-R", "--whitespace=nowarn")
		})
}

// stepList 是一个提交里的 Diff 标签所在的那串文件（上一个 / 下一个文件用）：开它的时候给的，或者后来读的。
type stepList struct {
	files []git.Change
	asked bool // 读过了（读到的可能是空的）：不再读第二遍
}

func stepListExtKey() docs.ExtKey[stepList] { return docs.ExtKey[stepList]{Name: "app.stepList"} }

// openInList 开 files 里的 ch 的 Diff，记下它在哪一串里：列表后来收起、换了一个，照样能走到下一个文件。
func (om OpsMod) openInList(r *Repo, ch git.Change, files []git.Change, pin bool) {
	docs.Ext(om.a.Ed().OpenDiff(r, ch, pin), stepListExtKey()).files = files
}

// commitDiffFiles 是提交里的 Diff d 所在的那串文件：Git 栏里正在审查的工作树、正在比较的两个提交、历史里读过的那次提交，
// 都不是就用开它时记下的；都没有为 nil。
func (om OpsMod) commitDiffFiles(r *Repo, d *docs.Doc) []git.Change {
	if d.Change.Range {
		if fs := om.a.Git().wtReviewFiles(r, d.Change); fs != nil {
			return fs
		}
		if fs := om.a.Hist().compareFiles(r, d.Change.Parent, d.Change.Commit); fs != nil {
			return fs
		}
	} else if fs, ok := om.a.Hist().CommitFiles(r, d.Change.Commit); ok {
		return fs
	}
	if l := docs.ExtIf(d, stepListExtKey()); l != nil {
		return l.files
	}
	return nil
}

// readStepList 在后台读提交里的 Diff d 所在的那串文件（会话里恢复的、blame 打开的：没有哪个列表里有它），读完往 dir 走一个（walk 见 stepFile）。
func (om OpsMod) readStepList(r *Repo, d *docs.Doc, dir int, walk bool) {
	l := docs.Ext(d, stepListExtKey())
	if l.asked {
		return
	}
	l.asked = true
	root, ch := r.Root, d.Change
	core.Go(repoScope(om.a, r), func(ctx context.Context) ([]git.Change, error) {
		if ch.Work != "" {
			w, err := git.ReadWorktreeFiles(ctx, root, ch.Parent, ch.Commit, ch.Work)
			return w.Files, err
		}
		fs, err := git.DiffFiles(ctx, root, ch.Parent, ch.Commit)
		for i := range fs {
			fs[i].Range = ch.Range
		}
		return fs, err
	}, func(fs []git.Change, err error) {
		if err != nil {
			l.asked = false // 下次再按再试
			return
		}
		l.files = fs
		if len(fs) > 0 && om.a.Ed().CurrentDoc() == d {
			om.stepFile(dir, walk)
		}
	})
}

// diffFiles 是 d 这个 Diff 标签所在的那串文件和它在里面的位置：未提交的改动是所有仓库的
// （按 Git 栏的顺序，收起的段也算），提交里的是那次提交（那个工作树、那两个提交之间）改的文件，见 commitDiffFiles。
func (om OpsMod) diffFiles(d *docs.Doc) (r []*Repo, chs []git.Change, at int) {
	at = -1
	if d.Change.Kind == git.InCommit {
		x := om.a.RepoFor(d.Root)
		if x == nil {
			return nil, nil, -1
		}
		for i, ch := range om.commitDiffFiles(x, d) {
			r, chs = append(r, x), append(chs, ch)
			if ch.Path == d.Change.Path {
				at = i
			}
		}
		return r, chs, at
	}
	for _, x := range om.a.Ws.Repos {
		for _, ch := range x.Status.Changes {
			for _, ch := range stepChanges(x, ch) {
				if shows(d, x, ch) {
					at = len(chs)
				}
				r, chs = append(r, x), append(chs, ch)
			}
		}
	}
	return r, chs, at
}

// stepChanges 是 x 的一项未提交改动在那串文件里是哪几个：未跟踪目录是里面列出来的文件，别的是它自己。
func stepChanges(x *Repo, ch git.Change) []git.Change {
	fs, ok := x.Status.DirFiles[ch.Path]
	if !ch.Dir || !ok {
		return []git.Change{ch}
	}
	out := make([]git.Change, len(fs))
	for i, p := range fs {
		out[i] = git.Change{Kind: git.Untracked, Path: p, Code: '?'}
	}
	return out
}

// shows 是 Diff 标签 d 正是仓库 x 的未提交改动 ch。
func shows(d *docs.Doc, x *Repo, ch git.Change) bool {
	return x.Root == d.Root && ch.Kind == d.Change.Kind && ch.Path == d.Change.Path
}

// canStepFile 是 StepFile(dir) 从 d 走得动：那串文件里还有下一个（上一个）。提交的文件还没读过时当还有。每拍都问（标签条的按钮），
// 所以只看那一头是不是 d，不把整串列出来。
func (om OpsMod) canStepFile(d *docs.Doc, dir int) bool {
	if d == nil || !d.IsChangeDiff() {
		return false
	}
	if d.Change.Kind == git.InCommit {
		x := om.a.RepoFor(d.Root)
		if x == nil {
			return false
		}
		fs := om.commitDiffFiles(x, d)
		if len(fs) == 0 {
			l := docs.ExtIf(d, stepListExtKey())
			return l == nil || !l.asked
		}
		return end(fs, dir).Path != d.Change.Path
	}
	for i := range om.a.Ws.Repos {
		x := om.a.Ws.Repos[i]
		if dir > 0 {
			x = om.a.Ws.Repos[len(om.a.Ws.Repos)-1-i]
		}
		for chs := x.Status.Changes; len(chs) > 0; {
			if fs := stepChanges(x, end(chs, dir)); len(fs) > 0 {
				last := end(fs, dir)
				if d.Info == GoneNote { // 不在那串里了：看原来的位置后面（前面）还有没有
					return om.stepOrder(d, x, last)*dir > 0
				}
				return !shows(d, x, last)
			}
			if dir > 0 {
				chs = chs[:len(chs)-1]
			} else {
				chs = chs[1:]
			}
		}
	}
	return false
}

// stepOrder 是仓库 x 的未提交改动 ch 在那串文件里排在 d 那一项（可能已经不在了）的前面（< 0）还是后面（> 0）：先按仓库，
// 再按 Git 栏的分组，再按路径，和 Status.Changes 一个顺序。
func (om OpsMod) stepOrder(d *docs.Doc, x *Repo, ch git.Change) int {
	if x.Root != d.Root {
		at := func(root string) int {
			return slices.IndexFunc(om.a.Ws.Repos, func(r *Repo) bool { return r.Root == root })
		}
		return cmp.Compare(at(x.Root), at(d.Root))
	}
	group := func(k git.Kind) int {
		return slices.Index([]git.Kind{git.Conflict, git.Staged, git.Unstaged, git.Untracked}, k)
	}
	return cmp.Or(cmp.Compare(group(ch.Kind), group(d.Change.Kind)), cmp.Compare(ch.Path, d.Change.Path))
}

// AfterGone 是改动已经不在了的 Diff 标签 d 上接着看哪个文件：原来的位置后面的那个（dir 1），后面没有了是同一组里前面的那个（-1），
// 都没有 dir 是 0：这一组走完了，别把人带回刚暂存的那些。
func (om OpsMod) AfterGone(d *docs.Doc) (dir int, name string) {
	if d.Info != GoneNote || d.Change.Kind == git.InCommit {
		return 0, ""
	}
	for _, x := range om.a.Ws.Repos {
		for _, ch := range x.Status.Changes {
			for _, ch := range stepChanges(x, ch) {
				if om.stepOrder(d, x, ch) > 0 {
					return 1, path.Base(ch.Path)
				}
				if x.Root == d.Root && ch.Kind == d.Change.Kind {
					dir, name = -1, path.Base(ch.Path)
				}
			}
		}
	}
	return dir, name
}

// end 是 s 往 dir 那头的最后一个。
func end[T any](s []T, dir int) T {
	if dir > 0 {
		return s[len(s)-1]
	}
	return s[0]
}

// StepFile 打开那串文件里的下一个（dir 1）或上一个（-1）的 Diff，到头了就停在原处；
// 当前文件已经不在那串里（刚暂存、提交了）时从它原来的位置接着走。返回有没有换（那串文件还要在后台读的，读完再换，先返回假）。
func (om OpsMod) StepFile(dir int) bool { return om.stepFile(dir, false) }

// stepFile 是 StepFile；walk 是一处处改动走过来的（GoToHunk）：往下走停在新文件的第一处，往上走停在最后一处。
func (om OpsMod) stepFile(dir int, walk bool) bool {
	d := om.a.Ed().CurrentDoc()
	if d == nil || !d.IsChangeDiff() { // 比较、替换预览没有"下一个文件"
		return false
	}
	rs, chs, at := om.diffFiles(d)
	if len(chs) == 0 {
		if x := om.a.RepoFor(d.Root); x != nil && d.Change.Kind == git.InCommit {
			om.readStepList(x, d, dir, walk)
		}
		return false
	}
	next := at + dir
	switch {
	case at >= 0:
	case d.Change.Kind == git.InCommit && dir > 0:
		next = 0
	case d.Change.Kind == git.InCommit:
		next = len(chs) - 1
	default:
		next = 0
		for next < len(chs) && om.stepOrder(d, rs[next], chs[next]) < 0 {
			next++
		}
		if dir < 0 {
			next--
		}
	}
	if next < 0 || next >= len(chs) {
		om.sayNoFile(dir)
		return false
	}
	om.a.UseRepo(rs[next])
	// 和单击一样是预览标签：一路按下去不会堆一排标签
	to := om.a.Ed().OpenDiff(rs[next], chs[next], false)
	if d.Change.Kind == git.InCommit {
		docs.Ext(to, stepListExtKey()).files = chs
	}
	if walk {
		to.ToHunk, to.HunkEnd = true, dir
		om.a.Win().RequestFocus(FocusEditor) // 接着按 J / K
	}
	om.a.Git().revealSel()
	om.a.Hist().followStep(rs[next], d.Change, chs[next])
	return true
}

// sayNoFile 说一声往 dir 那头没有文件了。
func (om OpsMod) sayNoFile(dir int) {
	if dir < 0 {
		om.a.SayNot(i18n.T("已经是第一个文件"))
	} else {
		om.a.SayNot(i18n.T("已经是最后一个文件"))
	}
}
