package app

import (
	"context"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 这个文件是贮藏的改动放回工作区时有冲突：弹出、应用贮藏，和变基、拉取做完了放回自动贮藏的（--autostash）。这不是进行到
// 一半的操作（git 目录里没有记号，没有继续），原来没提交的改动解决完也还该是没提交、没暂存的，而那份贮藏 git 留着没删。

// putBack 是一次放回有冲突、还没解决完的贮藏。
type putBack struct {
	files []string // 有冲突的文件：解决完放回未暂存（settleArgs），不是暂存
	hash  string   // 留着的那份；自动贮藏的重读了才知道，先空着
	ask   bool     // 都解决了问要不要丢掉那份：弹出、自动贮藏的本来就该没了；应用贮藏本来就留着，不问
	seen  bool     // 重读的状态里见过这些冲突了：没见过就没有冲突的，是放回之前开始的那次重读
}

func putBackExtKey() repo.ExtKey[putBack] { return repo.ExtKey[putBack]{Name: "app.putback"} }

func putBackOf(r *Repo) *putBack { return repo.Ext(r, putBackExtKey()) }

// putStash 排一条把贮藏放回来的命令（stash pop / apply）；keep 是贮藏本来就留着的（应用），s 是哪一份，
// 零值是最新的（跑之前现看是哪一份：有冲突时留下的就是它）。
func (om OpsMod) putStash(r *Repo, o *Op, s git.Stash, keep bool) {
	var before []string // 放回之前就暂存着的
	check := o.Check
	o.Cmd, o.Halts = opCmdLine(o.Args), true
	o.Check = func(ctx context.Context, root string) error { // 跑之前现读：前面可能还排着暂存、贮藏
		if check != nil {
			if err := check(ctx, root); err != nil {
				return err
			}
		}
		if s.Hash == "" {
			out, err := git.RunCtx(ctx, root, "rev-parse", "--verify", "-q", "refs/stash")
			if err != nil {
				return err
			}
			s.Hash = strings.TrimSpace(string(out))
		}
		var err error
		before, err = git.StagedEdits(ctx, root)
		return err
	}
	o.End = func(out string, err error) Ending {
		h := o.Halted
		if err == nil || h == nil || len(h.Conflicts) == 0 || !strings.Contains(out, "CONFLICT (") {
			return Ending{}
		}
		*putBackOf(r) = putBack{files: h.Conflicts, hash: s.Hash, ask: !keep}
		said := i18n.Tn("放回的改动里 %d 个文件有冲突，贮藏还留着", len(h.Conflicts))
		return om.openFirst(r, Ending{Stopped: said, Next: om.unstageMerged(r, h, before)}, h.Conflicts)
	}
	om.enqueue(r, o)
}

// keptBack 是命令 o 做成了（said 是结果，空是"X完成"），可 --autostash 收起来的改动放回时有冲突：一句说完，按钮打开第一个文件。
func (om OpsMod) keptBack(r *Repo, o *Op, said string) Ending {
	if said == "" {
		said = i18n.Tf("%s完成", i18n.Gap(o.Label))
	}
	var files []string
	e := Ending{Mixed: true}
	if o.Halted != nil {
		files = o.Halted.Conflicts
		e.Next = om.unstageMerged(r, o.Halted, nil)
	}
	*putBackOf(r) = putBack{files: files, ask: true}
	e.Done = i18n.Tn("%s；没提交的改动放回时 %d 个文件有冲突", said, len(files))
	return om.openFirst(r, e, files)
}

// unstageMerged 是放回时没冲突的那些文件：没有冲突时 git 把它们放成未暂存的，有冲突时却留在暂存区里，这里照没有冲突时的来。
// 新加的文件两种情况都是暂存了的，不动；放回之前就暂存着的（before）也不动。
func (om OpsMod) unstageMerged(r *Repo, h *repo.Halt, before []string) func() {
	paths := slices.DeleteFunc(slices.Clone(h.Merged), func(p string) bool { return slices.Contains(before, p) })
	if len(paths) == 0 {
		return nil
	}
	return func() {
		o := pathOp(i18n.T("取消暂存"), paths, "reset", "-q")
		o.End = quietDone
		om.enqueue(r, o)
	}
}

// settleArgs 是解决完的冲突文件 rel 怎么记给 git：暂存（git add -A）；放回贮藏时有冲突的只清掉冲突，改动留在工作区里不暂存。
func settleArgs(r *Repo, rel string) []string {
	if r.Extra.Ongoing == git.NoOp && slices.Contains(putBackOf(r).files, rel) {
		return []string{"reset", "-q"}
	}
	return []string{"add", "-A"}
}

// followPutBack 在状态重读后跟上放回的贮藏：冲突都解决了，说一句那份贮藏还留着，按钮去丢掉它（照样先问）。
func (om OpsMod) followPutBack(r *Repo) {
	p := putBackOf(r)
	if len(p.files) == 0 {
		return
	}
	if r.Status.Conflicts > 0 {
		p.seen = true
	}
	if p.hash == "" { // 自动贮藏的：最新的那份就是它
		if i := slices.IndexFunc(r.Extra.Stashes, func(s git.Stash) bool { return s.Message == "autostash" }); i == 0 {
			p.hash = r.Extra.Stashes[0].Hash
		}
	}
	if !p.seen || r.Status.Conflicts > 0 {
		return
	}
	was := *p
	*p = putBack{}
	i := slices.IndexFunc(r.Extra.Stashes, func(s git.Stash) bool { return s.Hash == was.hash })
	if i < 0 || !was.ask {
		return
	}
	s := r.Extra.Stashes[i]
	om.a.Say(om.a.inRepo(r, i18n.T("冲突都解决了，那份贮藏还留着")))
	om.a.Offer(i18n.T("丢弃贮藏…"), func() { om.a.Git().StashDrop(r, s) })
}
