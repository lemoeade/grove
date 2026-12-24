package app

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 这个文件是合并、变基、拣选、还原做完了怎么说：说结果（"paging 合并进了 main"），不说哪条命令跑完了。一口气做完的、
// 停下来又继续完的说同一句。变基改写了推送过的提交时接着给"强制推送…"；没提交的改动放回时有冲突的，见 putback.go。

// landing 是一条合并类的命令做完了要说的。
type landing struct {
	said    string // 说的结果，空是"X完成"
	already string // git 说什么都不用做时说的，空是照 said
	rewrote *bool  // 变基：做完以后和推送过的不一样了，要强制推送（见 watchPushed）；别的是 nil
	wt      string // 从工作树那里合并的：那个工作树的路径，它的提交都进来了，多半不用留着
}

// wtMerge 是最近一次点的合并合的是哪个分支、从哪个工作树那里点的（分支菜单里合并的 path 为空）：停在冲突上再继续完的，
// 做完时照样认得出是哪个工作树的。
type wtMerge struct{ branch, path string }

func wtMergeExtKey() repo.ExtKey[wtMerge] { return repo.ExtKey[wtMerge]{Name: "app.wtmerge"} }

func wtMergeOf(r *Repo) *wtMerge { return repo.Ext(r, wtMergeExtKey()) }

// mergedInto、rebasedOnto 是合并、变基的结果。onto 说不出是哪个分支的（main~2、哈希）只说变基完了。
func mergedInto(r *Repo, from string) landing {
	l := landing{said: i18n.Tf("%s 合并进了 %s", from, r.HeadName()),
		already: i18n.Tf("%s 的提交 %s 里都有了", from, r.HeadName())}
	if m := wtMergeOf(r); m.branch == from {
		l.wt = m.path
	}
	return l
}

func rebasedOnto(r *Repo, branch, onto string) landing {
	if !slices.ContainsFunc(r.Branches, func(b git.Branch) bool { return b.Name == onto }) {
		return landing{said: i18n.Tf("%s 变基好了", branch)}
	}
	return landing{said: i18n.Tf("%s 变基到 %s 了", branch, onto)}
}

func pickedOnto(r *Repo, short string) landing {
	return landing{said: i18n.Tf("%s 拣选到 %s 了", short, r.HeadName())}
}

func reverted(short string) landing { return landing{said: i18n.Tf("还原了 %s", short)} }

// stepLanding 是继续（skip 是跳过）以后这次操作做完了说的：停着的是什么照命令跑之前的 r.Extra。
func stepLanding(r *Repo, skip bool) landing {
	p, short := r.Extra.Progress, git.Short(r.Extra.Progress.Head)
	switch op := r.Extra.Ongoing; {
	case op == git.Merging && p.From != "":
		l := mergedInto(r, p.From)
		l.already = ""
		return l
	case op == git.Rebasing && rebaseOf(r).plan != nil:
		return planLanding(rebaseOf(r).plan)
	case op == git.Rebasing && p.Branch != "":
		return rebasedOnto(r, p.Branch, p.Onto)
	case (op == git.CherryPicking || op == git.Reverting) && skip:
		return landing{said: i18n.Tf("跳过了 %s", short)}
	case op == git.CherryPicking && p.Head != "":
		return pickedOnto(r, short)
	case op == git.Reverting && p.Head != "":
		return reverted(short)
	}
	return landing{}
}

// watchPushed 让变基 o 做成以后在后台看一眼：和推送过的是不是不一样了。状态重读之前提示里就要说。
func watchPushed(o *Op) *bool {
	rewrote := new(bool)
	o.Rest = func(ctx context.Context, root string) ([]string, error) {
		*rewrote = git.Rewrote(ctx, root)
		return nil, nil
	}
	return rewrote
}

// landed 是 o 做成了的 Ending（out 是它的输出）。放回没提交的改动时有冲突的先说那个：文件里已经有冲突标记了。
func (om OpsMod) landed(r *Repo, o *Op, out string, l landing) Ending {
	e := Ending{Done: l.said}
	if l.already != "" && strings.Contains(out, "Already up to date") {
		e.Done = l.already
	}
	switch {
	case autostashKept(out):
		return om.keptBack(r, o, e.Done)
	case l.rewrote != nil && *l.rewrote:
		if e.Done == "" {
			e.Done = i18n.Tf("%s完成", i18n.Gap(o.Label))
		}
		e.Done = i18n.Tf("%s，和推送过的不一样了", e.Done)
		e.Action, e.Do = i18n.T("强制推送…"), func() { om.PushForce(r) }
	case l.wt != "":
		e.Action, e.Do = i18n.T("移除工作树…"), func() { om.a.Wt().removeAt(r, l.wt) }
	}
	return e
}

// openFirst 给 e 配上"打开 X"：第一个有冲突的文件。
func (om OpsMod) openFirst(r *Repo, e Ending, conflicts []string) Ending {
	if len(conflicts) > 0 {
		first := conflicts[0]
		e.Action, e.Do = i18n.Tf("打开 %s", path.Base(first)), func() { om.showConflict(r, first) }
	}
	return e
}
