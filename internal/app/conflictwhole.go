package app

import (
	"context"
	"errors"
	"path"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是整个文件选一边的冲突：一边删了、一边改了的，图片和别的二进制文件，git 没往里写标记的（.gitattributes 里的 -merge）。
// 它们没有冲突标记可以一处处解决：冲突条（ui 的 wholeBar）和右键菜单上选留哪边。选一边、留下、删掉都照 git 里的来，
// 会盖掉手工改过的、会删掉文件的先问。

// ConflictSide 是冲突的哪一边，照 git 说：HEAD 那边、合进来的那边。界面上说成"我的""他们的"是 ui 的事（变基时是反的）。
type ConflictSide uint8

const (
	NoSide   ConflictSide = iota // 哪边的都不是（手工改过、带着标记），或者还不知道
	HeadSide                     // HEAD 那边（:2）
	InSide                       // 合进来的那边（:3）
)

// WholeKind 是没有标记的冲突是哪一种。
type WholeKind uint8

const (
	NotWhole     WholeKind = iota // 不是：有标记一处处解决，或者标记都处理完了
	WholeLook                     // 还在看是哪一种
	WholeOne                      // 只有一边有它：另一边删了，或者改了名
	WholeNone                     // 哪边都没留着：两边各改了名，这是原来的名字
	WholeMissing                  // 两边都有，工作区里却没有了
	WholeImage                    // 两边都换了这张图
	WholeBinary                   // 两边都改了的二进制文件
	WholePlain                    // git 没往里写标记，或者在编辑器里改不了（太大、编码写不回去）
)

// Whole 是没有标记的冲突文件现在什么样。
type Whole struct {
	Kind  WholeKind
	Lost  ConflictSide // WholeOne：哪边没有它
	Moved bool         // WholeOne：另一边不是删了它，是它只在这一边叫这个名字（改名、新加的）
	Now   ConflictSide // 工作区里现在是哪一边的
	Marks int          // WholePlain：里面还有几处冲突标记（在编辑器里改不了的文件）
}

// Shape 是 w 去掉现在是哪一边的：来回换的时候按钮还是那几个，冲突条不用重建。
func (w Whole) Shape() Whole {
	w.Now = NoSide
	return w
}

// wholeLook 是在后台看来的：现在是哪一边的、是不是二进制、改不了的文件里还有几处标记。
type wholeLook struct {
	now    ConflictSide
	binary bool
	marks  int
}

// ConflictNames 是仓库 r 的冲突两边各是谁的，说得短：HEAD 那边、合进来的那边。变基时 HEAD 那边是上游，合进来的是正在变基的分支；
// 不是这几种操作停下来的（放回贮藏、终端里做的）合进来的说不出是哪，in 为空。
func ConflictNames(r *Repo) (head, in string) {
	p := r.Extra.Progress
	head = r.HeadName()
	switch r.Extra.Ongoing {
	case git.Merging:
		in = p.From
	case git.Rebasing:
		head, in = p.Onto, p.Branch
		if in == "" {
			in = git.Short(p.Head)
		}
	case git.CherryPicking:
		in = git.Short(p.Head)
	case git.Reverting:
		in = i18n.Tf("还原 %s", git.Short(p.Head))
	}
	return head, in
}

// SideName 是 r 的冲突里 side 那一边叫什么；说不出是哪个分支的说"HEAD""合进来的"。
func SideName(r *Repo, side ConflictSide) string {
	head, in := ConflictNames(r)
	switch {
	case side == HeadSide && head != "":
		return head
	case side == HeadSide:
		return "HEAD"
	case in != "":
		return in
	}
	return i18n.T("合进来的")
}

// conflictAtPath 是仓库 r 的状态里冲突的文件 rel（冲突排在 Changes 最前面）。
func conflictAtPath(r *Repo, rel string) (git.Change, bool) {
	if r == nil || rel == "" {
		return git.Change{}, false
	}
	for _, ch := range r.Status.Changes {
		if ch.Kind != git.Conflict {
			break
		}
		if ch.Path == rel {
			return ch, true
		}
	}
	return git.Change{}, false
}

// conflictOf 是标签 d 就是处理它的那个冲突（docs.OnConflict：文件标签，工作区里没有这个文件时是它的 Diff）。
func (om OpsMod) conflictOf(d *docs.Doc) (r *Repo, ch git.Change, ok bool) {
	r = om.a.RepoFor(d.Root)
	if ch, ok = conflictAtPath(r, d.Rel); !ok || !d.OnConflict(ch) {
		return r, git.Change{}, false
	}
	return r, ch, true
}

// WholeOf 是标签 d 上没有标记可以一处处解决的冲突是哪一种；不是的 Kind 是 NotWhole。
func (om OpsMod) WholeOf(d *docs.Doc) Whole {
	r, ch, ok := om.conflictOf(d)
	if !ok || ch.Sub != "" {
		return Whole{}
	}
	if blocks, _ := om.Conflicted(d); len(blocks) > 0 { // 改名撞上的也可能有标记：先一处处解决
		return Whole{}
	}
	switch {
	case ch.OneSide():
		w := Whole{Kind: WholeOne, Lost: InSide, Moved: ch.Sides == "AU" || ch.Sides == "UA"}
		if ch.NoHead() {
			w.Lost = HeadSide
		}
		return w
	case ch.NoHead():
		return Whole{Kind: WholeNone}
	case ch.Gone:
		return Whole{Kind: WholeMissing}
	}
	seen := docs.ExtIf(d, conflictSeenKey())
	switch {
	case seen == nil || seen.at != conflictAtOf(r):
		return Whole{Kind: WholeLook}
	case seen.total > 0: // 见过标记：是一处处解决完的
		return Whole{}
	}
	w := Whole{Now: seen.got.now, Marks: seen.got.marks}
	if d.Modified() {
		w.Now = NoSide
	}
	switch {
	case d.Image != nil:
		w.Kind = WholeImage
	case !seen.known:
		w.Kind = WholeLook
	case seen.got.binary:
		w.Kind = WholeBinary
	case w.Now != NoSide || w.Marks > 0:
		w.Kind = WholePlain
	default: // 不是哪一边的，也没有标记：在这里或者别处手工解决好了
		return Whole{}
	}
	return w
}

// lookWhole 在后台看标签 d 的冲突文件 ch 现在是哪一边的；标签读过一次看一次。
func (om OpsMod) lookWhole(r *Repo, d *docs.Doc, ch git.Change, seen *conflictSeen) {
	gen := d.Gen.Count()
	if seen.total > 0 || seen.asked && seen.gen == gen || ch.NoHead() || ch.NoIn() || ch.Gone || ch.Sub != "" {
		return
	}
	seen.asked, seen.gen = true, gen
	root, rel, abs, deep := r.Root, ch.Path, d.Abs, !d.Editable()
	core.GoLatest(&seen.looking, repoScope(om.a, r), func(ctx context.Context) (look wholeLook, err error) {
		c, _, err := git.ReadConflict(ctx, root, rel)
		if err != nil {
			return look, err
		}
		look.now = sideOf(c)
		if deep {
			left, err := conflictsOnDisk(ctx, abs)
			if err != nil {
				return look, err
			}
			look.binary, look.marks = left.binary, left.marks
		}
		return look, nil
	}, func(look wholeLook, err error) { // 没看成的（git 出错、文件刚没了）照不知道是哪边的来，按钮照样能用
		seen.got, seen.known = look, true
	})
}

// sideOf 是工作区里现在的那份是哪一边的。两边一样的算 HEAD 的。
func sideOf(c git.ConflictCopies) ConflictSide {
	switch c.Work {
	case "":
		return NoSide
	case c.Head:
		return HeadSide
	case c.In:
		return InSide
	}
	return NoSide
}

// TakeSide 把冲突的文件 rel 整个换成 side 那一边的（git checkout --ours / --theirs）；还算冲突，换回来、标记为已解决都行。
// 手工改过的（磁盘上的、编辑器里没保存的）先问：换掉就没了。那一边没有这个文件的就是删掉它。
func (om OpsMod) TakeSide(r *Repo, rel string, side ConflictSide) {
	ch, ok := conflictAtPath(r, rel)
	if !ok || r.Gone() || ch.Sub != "" {
		return
	}
	if side == HeadSide && ch.NoHead() || side == InSide && ch.NoIn() {
		om.DropFile(r, rel)
		return
	}
	root := r.Root
	core.Go(repoScope(om.a, r), func(ctx context.Context) (git.ConflictCopies, error) {
		c, ok, err := git.ReadConflict(ctx, root, rel)
		if err == nil && !ok {
			err = humanErr(i18n.Tf("%s 已经不是冲突的了", rel))
		}
		return c, err
	}, func(c git.ConflictCopies, err error) {
		if r.Gone() || errors.Is(err, context.Canceled) {
			return
		}
		if err != nil {
			om.a.Fail(i18n.Tf("%s 没有换掉", path.Base(rel)), err)
			return
		}
		unsaved := false
		for _, d := range om.conflictTabs(r, rel) {
			unsaved = unsaved || d.Modified()
		}
		name := SideName(r, side)
		switch {
		case unsaved || c.Touched():
			om.a.AskDanger(i18n.Tf("把 %s 整个换成 %s 的？", path.Base(rel), name), i18n.T("在里面手工改过的会被盖掉，不能撤销。"),
				i18n.T("换掉"), func() { om.takeSide(r, rel, side) })
		case sideOf(c) == side:
			om.a.SayNot(i18n.Tf("%s 现在就是 %s 的", path.Base(rel), name))
		default:
			om.takeSide(r, rel, side)
		}
	})
}

func (om OpsMod) takeSide(r *Repo, rel string, side ConflictSide) {
	flag, name := "--ours", SideName(r, side)
	if side == InSide {
		flag = "--theirs"
	}
	o := &Op{Label: i18n.T("换成一边的"), Args: onPaths([]string{rel}, "checkout", flag), Check: stillConflict(rel), End: quietDone}
	o.Cmd = opCmdLine(o.Args)
	o.Then = func(string) {
		for _, d := range om.conflictTabs(r, rel) {
			om.a.Ed().Reload(d)
		}
		if om.facing(r, rel) { // 眼前的标签自己换了样子
			return
		}
		om.a.Say(i18n.Tf("%s 换成了 %s 的", path.Base(rel), name))
		om.a.Offer(i18n.T("标记为已解决"), func() { om.MarkResolvedPath(r, rel) })
	}
	om.enqueue(r, o)
}

// KeepFile 是只有一边有的冲突文件 rel 上的"保留"：留下它，算解决了。工作区里没有了的先从有它的那边拿出来。
func (om OpsMod) KeepFile(r *Repo, rel string) {
	ch, ok := conflictAtPath(r, rel)
	switch {
	case !ok || r.Gone():
		return
	case !ch.Gone || !ch.OneSide():
		om.MarkResolvedPath(r, rel)
		return
	}
	flag := "--ours"
	if ch.NoHead() {
		flag = "--theirs"
	}
	o := &Op{Label: i18n.T("保留文件"), Args: onPaths([]string{rel}, "checkout", flag), Check: stillConflict(rel)}
	settle := onPaths([]string{rel}, settleArgs(r, rel)...)
	o.Rest = func(context.Context, string) ([]string, error) { return settle, nil }
	o.Cmd = opCmdLine(o.Args)
	om.markAndRun(r, []string{rel}, true, o)
}

// DropFile 是冲突文件 rel 上的"删除…"：从仓库和工作区里删掉它，算解决了。工作区里有它的先问。
func (om OpsMod) DropFile(r *Repo, rel string) {
	ch, ok := conflictAtPath(r, rel)
	if !ok || r.Gone() || ch.Sub != "" {
		return
	}
	run := func() {
		o := pathOp(i18n.T("删除"), []string{rel}, "rm", "-fq")
		o.Check = stillConflict(rel)
		if settle := settleArgs(r, rel); settle[0] == "reset" {
			o.Rest = func(context.Context, string) ([]string, error) { return onPaths([]string{rel}, settle...), nil }
		}
		o.Then = func(string) {
			for _, d := range om.conflictTabs(r, rel) {
				docs.Ext(d, conflictSeenKey()).dropped = true
			}
		}
		om.markAndRun(r, []string{rel}, true, o)
	}
	if ch.Gone {
		run()
		return
	}
	has := HeadSide
	if ch.NoHead() {
		has = InSide
	}
	om.a.AskDanger(i18n.Tf("删除 %s？", path.Base(rel)),
		i18n.Tf("%s 里对它的改动不会进结果，手工改过的也一起没了；提交过的那几版还在历史里。", SideName(r, has)), i18n.T("删除"), run)
}

// ConflictDropped 是 d 的冲突是删掉这个文件解决的。
func (om OpsMod) ConflictDropped(d *docs.Doc) bool {
	seen := docs.ExtIf(d, conflictSeenKey())
	return seen != nil && seen.dropped
}

// conflictTabs 是开着的、仓库 r 里 rel 这个文件的标签。
func (om OpsMod) conflictTabs(r *Repo, rel string) (all []*docs.Doc) {
	for _, d := range om.a.Ed().LiveDocs() {
		if d.IsFile() && d.Root == r.Root && d.Rel == rel {
			all = append(all, d)
		}
	}
	return all
}

// facing 是眼前的标签就是 rel 的：做了什么它自己看得见，不用再说。
func (om OpsMod) facing(r *Repo, rel string) bool {
	d := om.a.Ed().CurrentDoc()
	return d != nil && d.Root == r.Root && d.Rel == rel && (d.IsFile() || d.IsChangeDiff())
}

// stillConflict 是选一边、删掉之前在后台的核对：rel 还是冲突的。排着队时在别处解决了的不动它。
func stillConflict(rel string) func(ctx context.Context, root string) error {
	return func(ctx context.Context, root string) error {
		un, err := git.Unmerged(ctx, root, rel)
		if err != nil {
			return err
		}
		if _, ok := un[rel]; !ok {
			return humanErr(i18n.Tf("%s 已经不是冲突的了", rel))
		}
		return nil
	}
}

// keptSaid 是把没有标记的冲突 rel 标记为已解决以后说的：留下的是哪一边的。眼前就是它的标签时看得见，不说。
func (om OpsMod) keptSaid(r *Repo, rel string, left leftover) string {
	ch, ok := conflictAtPath(r, rel)
	base := path.Base(rel)
	switch {
	case !ok || ch.Sub != "" || om.facing(r, rel):
		return ""
	case left.gone && ch.OneSide():
		return i18n.Tf("%s 按删除解决了", base)
	case ch.OneSide() && ch.NoHead():
		return i18n.Tf("留下了 %s（%s 里没有它）", base, SideName(r, HeadSide))
	case ch.OneSide():
		return i18n.Tf("留下了 %s（%s 里没有它）", base, SideName(r, InSide))
	case left.binary && left.now != NoSide:
		return i18n.Tf("%s 用了 %s 的", base, SideName(r, left.now))
	case left.binary:
		return i18n.Tf("%s 用了工作区里现在的这份", base)
	}
	return ""
}
