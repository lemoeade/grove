package app

import (
	"context"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是右栏历史里的"比较两个提交"：在一个提交上右键"标记为比较起点"，再在同一个仓库的另一个提交上右键"与 … 比较"，
// "当前仓库"视图里"未提交的改动"下面多一段，列出两个提交之间改了的文件（只读，git diff-tree 起点 终点），点文件开 Diff。
// 起点和比较都记在仓库的历史上（换仓库不清），只有胶囊的 × 清掉比较。

// Compare 是正在比较的两个提交。
type Compare struct {
	From, To git.Commit   // 早的在前
	Files    []git.Change // InCommit、Commit 是 To、Parent 是 From（Range 为真）
	Loading  bool
	Open     bool // 文件行展开着（默认展开）
}

// id 是比较的两头的哈希：HistKey.Hash 里比较段的那几行写的。
func (cp *Compare) id() string { return cp.From.Hash + ".." + cp.To.Hash }

// row 是仓库 r 的比较段的标题那一行。
func (cp *Compare) row(r *Repo) HistKey {
	return HistKey{Kind: HistCompare, Repo: r, Hash: cp.id()}
}

// MarkCompareFrom 把 cm 标成比较起点（提交右键"标记为比较起点"）。
func (hm HistMod) MarkCompareFrom(r *Repo, cm git.Commit) {
	HistOf(r).CompareFrom = &cm
	hm.a.Say(i18n.Tf("起点：%s，再在另一个提交上右键“与 %s 比较”", cm.Short, cm.Short))
}

// CompareCommits 比较同一个仓库的两个提交：时间早的当起点（同一时间的保持点的顺序），在后台读它们之间改了的文件。
// 右栏换到"当前仓库"视图（比较段只在那里），列表滚到比较段。
func (hm HistMod) CompareCommits(r *Repo, from, to git.Commit) {
	if to.Date.Before(from.Date) {
		from, to = to, from
	}
	hm.a.UseRepo(r)
	hm.SetHistAll(false)
	h := HistOf(r)
	cp := &Compare{From: from, To: to, Loading: true, Open: true}
	hm.setCompare(r, cp)
	hm.scrollTo(r, cp.row(r), ScrollStart)
	root := r.Root
	core.Go(repoScope(hm.a, r), func(ctx context.Context) ([]git.Change, error) {
		return git.DiffFiles(ctx, root, from.Hash, to.Hash)
	}, func(fs []git.Change, err error) {
		if h.Compare != cp || r.Gone() { // 读的时候清掉了、又比了别的
			return
		}
		if err != nil {
			hm.setCompare(r, nil)
			hm.a.Fail(i18n.T("比较提交失败"), err)
			return
		}
		cp.Files, cp.Loading = fs, false
	})
}

// compareFiles 是正在比较的正好是 from、to 时它们之间改了的文件，不是为 nil。
func (hm HistMod) compareFiles(r *Repo, from, to string) []git.Change {
	if cp := HistOf(r).Compare; cp != nil && !cp.Loading && cp.From.Hash == from && cp.To.Hash == to {
		return cp.Files
	}
	return nil
}

// ToggleCompare 展开 / 收起比较段的文件（点它的标题、回车）。
func (hm HistMod) ToggleCompare(r *Repo) {
	if cp := HistOf(r).Compare; cp != nil {
		if cp.Open = !cp.Open; !cp.Open {
			hm.moveSel(r, cp.row(r), inCompare)
		}
	}
}

// ClearCompare 不再比较（胶囊的 ×、比较段的右键）。起点留着，还能和别的提交比。
func (hm HistMod) ClearCompare(r *Repo) { hm.setCompare(r, nil) }

// setCompare 换掉比较段（nil 是不再比较）：选着原来那段里的，换到新的标题上，没有了就不选。
func (hm HistMod) setCompare(r *Repo, cp *Compare) {
	HistOf(r).Compare = cp
	to := HistKey{}
	if cp != nil {
		to = cp.row(r)
	}
	hm.moveSel(r, to, inCompare)
}

// inCompare 是比较段里的一行。
func inCompare(k HistKey) bool { return k.Kind == HistCompare || k.Kind == HistCompareFile }
