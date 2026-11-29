package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 右栏历史看别的引用（工作树的分支、标签）而不是仓库自己的 HEAD。

// ShowWorktreeHistory 是右键菜单的"查看分支历史"：右栏历史看工作树的那个分支（或分离的 HEAD）往前的提交，
// 提交图照画；已经在看就回到这个仓库自己的历史。在 Git 栏里选一项改动、或者点右栏那个胶囊上的 × 也回去。
func (a *App) ShowWorktreeHistory(r *Repo, w Worktree) {
	if w.Bare || w.Head == "" {
		return
	}
	if r.Hist.RefPath == w.Path {
		a.UseRepo(r)
		a.ClearRefHistory(r)
		return
	}
	a.viewWorktree(r, w)
}

// viewWorktree 是 Git 栏的选中停在一个工作树上（单击、↑↓）：当前仓库切到它的仓库，右栏看它的历史；已经在看就不动。
func (a *App) viewWorktree(r *Repo, w Worktree) {
	a.UseRepo(r)
	if w.Bare || w.Head == "" || r.Hist.RefPath == w.Path {
		return
	}
	a.ShowRefHistory(r, RefWorktree, wtRev(w.Worktree), wtName(w.Worktree))
	r.Hist.RefPath = w.Path
}

// RefKind 是右栏历史从哪读。
type RefKind int

const (
	RefNone     RefKind = iota // 仓库自己的 HEAD
	RefWorktree                // 一个工作树（RefPath 是它的目录）
	RefTag                     // 一个标签
)

// ShowRefHistory 让右栏（切到"当前仓库"视图）看 r 从 rev 往前的历史，标题写 name；r 成为当前仓库。
func (a *App) ShowRefHistory(r *Repo, kind RefKind, rev, name string) {
	a.UseRepo(r)
	h := &r.Hist
	h.RefKind, h.Ref, h.RefName, h.RefPath = kind, rev, name, ""
	h.Sel, h.PrevSel = -1, -1
	a.W.Lay.HistAll, a.W.Lay.RightBar = false, true
	a.MarkDirty()
	a.LoadHistory(r, true)
}

// ShowTagHistory 是分支菜单里"标签"下的一项：右栏看那个标签往前的历史；已经在看就回到这个仓库自己的历史。
func (a *App) ShowTagHistory(r *Repo, t git.Tag) {
	if r.ViewingTag(t.Name) {
		a.UseRepo(r)
		a.ClearRefHistory(r)
		return
	}
	a.ShowRefHistory(r, RefTag, t.Hash, t.Name)
}

// ViewingTag 是右栏正看着标签 name 的历史。
func (r *Repo) ViewingTag(name string) bool {
	return r.Hist.RefKind == RefTag && r.Hist.RefName == name
}

// syncRefHistory 是读完了标签或工作树：右栏在看的标签 / 工作树没了就回到自己的历史，标签挪到了别的提交、
// 工作树换了分支或分离 HEAD 动了就跟着重读。
func (a *App) syncRefHistory(r *Repo) {
	h := &r.Hist
	switch h.RefKind {
	case RefTag:
		i := slices.IndexFunc(r.Tags, func(t git.Tag) bool { return t.Name == h.RefName })
		switch {
		case i < 0 && len(r.Tags) < git.MaxTags: // 只读最新的 MaxTags 个：读满了还没有的不算删了
			a.ClearRefHistory(r)
		case i >= 0 && r.Tags[i].Hash != h.Ref:
			h.Ref = r.Tags[i].Hash
			a.LoadHistory(r, true)
		}
	case RefWorktree:
		i := slices.IndexFunc(r.Worktrees, func(w Worktree) bool { return w.Path == h.RefPath })
		switch {
		case i < 0 || r.Worktrees[i].Bare:
			a.ClearRefHistory(r)
		case wtRev(r.Worktrees[i].Worktree) != h.Ref: // 分离 HEAD 动了，或换了分支
			h.Ref, h.RefName = wtRev(r.Worktrees[i].Worktree), wtName(r.Worktrees[i].Worktree)
			a.LoadHistory(r, true)
		}
	}
}

// ClearRefHistory 回到仓库自己的历史。Git 栏的选中停在那个工作树上的话也不再停（再点它就又看它的历史）。
func (a *App) ClearRefHistory(r *Repo) {
	h := &r.Hist
	if h.RefKind == RefNone {
		return
	}
	wt := h.RefPath
	h.RefKind, h.Ref, h.RefName, h.RefPath = RefNone, "", "", ""
	h.Sel, h.PrevSel = -1, -1
	if h.Loaded || h.Loading {
		a.LoadHistory(r, true)
	}
	if wt != "" && a.Ws.gitWt == wt {
		a.Ws.gitWt = ""
		a.syncChangeSel()
	}
}

// clearRefHistories 是在 Git 栏里选了别的（"点别处"）：除了 keep，看着工作树历史的都回到自己的历史（看标签的不动）。
func (a *App) clearRefHistories(keep *Repo) {
	for _, r := range a.Ws.Repos {
		if r != keep && r.Hist.RefKind == RefWorktree {
			a.ClearRefHistory(r)
		}
	}
}

// RefDirty 是右栏在看的工作树有几处未提交的改动（"未提交的改动"那行用）；没算出来、看的是标签是 -1。
func (r *Repo) RefDirty() int {
	if r.Hist.RefKind != RefWorktree {
		return -1
	}
	if info := r.WtInfo[r.Hist.RefPath]; info != nil && info.Err == nil {
		return info.Dirty
	}
	return -1
}

// RefHead 是右栏在看的工作树的 HEAD 哈希（提交图在它的泳道上接"未提交的改动"）；看的是标签就是标签的提交。
func (r *Repo) RefHead() string {
	if r.Hist.RefKind == RefTag {
		return r.Hist.Ref
	}
	if i := slices.IndexFunc(r.Worktrees, func(w Worktree) bool { return w.Path == r.Hist.RefPath }); i >= 0 {
		return r.Worktrees[i].Head
	}
	return ""
}

// viewsWorktree 是右栏历史正看着一个工作树。
func (h *History) viewsWorktree() bool { return h.RefKind == RefWorktree }

// inHead 是 hash 在 HEAD 往前的历史里：照右栏读进来的历史走父提交，读到的范围外的算不在。
// 只看当前分支的历史时每一行都在；拣选这样的提交只会停在空提交上。
func inHead(r *Repo, hash string) bool {
	h := &r.Hist
	if r.Extra.Head == "" || len(h.Commits) == 0 {
		return false
	}
	at := make(map[string]int, len(h.Commits))
	for i, c := range h.Commits {
		at[c.Hash] = i
	}
	seen := map[string]bool{}
	for todo := []string{r.Extra.Head}; len(todo) > 0; {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if x == hash {
			return true
		}
		if i, ok := at[x]; ok && !seen[x] {
			seen[x] = true
			todo = append(todo, h.Commits[i].Parents...)
		}
	}
	return false
}

// RebaseView 是 r 的右栏历史现在是当前分支的完整历史：不筛、不是所有分支、不是别的工作树 / 标签、
// 不是"所有仓库"视图。交互式变基只从这里开（别的视图里右键菜单没有那一项）。
func (a *App) RebaseView(r *Repo) bool {
	h := &r.Hist
	return !a.W.Lay.HistAll && h.RefKind == RefNone && h.Ref == "" && h.ref == "" && !h.all && h.Path == "" && h.path == "" && h.query == ""
}

// RebaseRange 是从 HEAD 到 cm（含）的提交，最新的在前（历史列表里的顺序）；why 不空时不能从这里开始
// （菜单项灰着、后面括着它）：范围是一条线、没有合并提交，最多 RebaseLimit 个，仓库里没有进行到一半的操作。
func (a *App) RebaseRange(r *Repo, cm git.Commit) (commits []git.Commit, why string) {
	h := &r.Hist
	switch {
	case !a.RebaseView(r):
		return nil, i18n.T("只能在当前分支的历史里用（不筛选、不看所有分支）")
	case r.Extra.Ongoing != git.NoOp:
		return nil, i18n.T("有进行中的操作")
	case r.Extra.Head == "" || len(h.Commits) == 0 || h.Commits[0].Hash != r.Extra.Head:
		return nil, i18n.T("历史还没读到当前的 HEAD")
	}
	k := -1
	for i, c := range h.Commits {
		if len(c.Parents) > 1 {
			return nil, i18n.T("范围里有合并提交")
		}
		if c.Hash == cm.Hash {
			k = i
			break
		}
		if i+1 >= RebaseLimit {
			return nil, i18n.Tf("一次最多 %d 个提交", RebaseLimit)
		}
		if len(c.Parents) == 0 || i+1 >= len(h.Commits) || c.Parents[0] != h.Commits[i+1].Hash {
			return nil, i18n.T("这个提交不在当前分支上")
		}
	}
	if k < 0 {
		return nil, i18n.T("这个提交不在当前分支上")
	}
	return h.Commits[:k+1], ""
}

// RebaseCommit 是命令"交互式变基…"用的提交：当前仓库右栏历史里选中的那条。
func (a *App) RebaseCommit() (*Repo, git.Commit, bool) {
	r := a.Current()
	if r == nil || a.W.Lay.HistAll {
		return nil, git.Commit{}, false
	}
	rows := HistRows(r)
	h := &r.Hist
	if h.Sel < 0 || h.Sel >= len(rows) {
		return nil, git.Commit{}, false
	}
	if row := rows[h.Sel]; row.CI >= 0 && row.CI < len(h.Commits) {
		return r, h.Commits[row.CI], true
	}
	return nil, git.Commit{}, false
}
