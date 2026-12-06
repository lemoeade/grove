package app

import (
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 右栏历史看别的引用（工作树的分支、标签）而不是仓库自己的 HEAD。

// ShowWorktreeHistory 是右键菜单的"查看分支历史"：右栏历史看工作树的那个分支（或分离的 HEAD）往前的提交，
// 提交图照画；已经在看就回到这个仓库自己的历史。在 Git 栏里选一项改动、或者点右栏那个胶囊上的 × 也回去。
func (hm HistMod) ShowWorktreeHistory(r *Repo, w Worktree) {
	if w.Bare || w.Head == "" {
		return
	}
	if HistOf(r).At.Path == w.Path {
		hm.a.UseRepo(r)
		hm.ClearRefHistory(r)
		return
	}
	hm.viewWorktree(r, w)
}

// viewWorktree 是 Git 栏的选中停在一个工作树上（单击、↑↓）：当前仓库切到它的仓库，右栏看它的历史；已经在看就不动。
func (hm HistMod) viewWorktree(r *Repo, w Worktree) {
	hm.a.UseRepo(r)
	if w.Bare || w.Head == "" || HistOf(r).At.Path == w.Path {
		return
	}
	hm.ShowRefHistory(r, RefWorktree, wtRev(w.Worktree), wtName(w.Worktree))
	HistOf(r).At.Path = w.Path
}

// RefKind 是右栏历史从哪读。
type RefKind int

const (
	RefNone     RefKind = iota // 仓库自己的 HEAD
	RefWorktree                // 一个工作树（RefPath 是它的目录）
	RefTag                     // 一个标签
)

// ShowRefHistory 让右栏（切到"当前仓库"视图）看 r 从 rev 往前的历史，标题写 name；r 成为当前仓库。
func (hm HistMod) ShowRefHistory(r *Repo, kind RefKind, rev, name string) {
	hm.a.UseRepo(r)
	h := HistOf(r)
	h.At.Kind, h.At.Ref, h.At.Name, h.At.Path = kind, rev, name, ""
	h.Sel, h.PrevSel = -1, -1
	hm.a.W.Lay.HistAll, hm.a.W.Lay.RightBar = false, true
	hm.a.MarkDirty()
	hm.LoadHistory(r, true)
}

// ShowTagHistory 是分支菜单里"标签"下的一项：右栏看那个标签往前的历史；已经在看就回到这个仓库自己的历史。
func (hm HistMod) ShowTagHistory(r *Repo, t git.Tag) {
	if HistOf(r).ViewingTag(t.Name) {
		hm.a.UseRepo(r)
		hm.ClearRefHistory(r)
		return
	}
	hm.ShowRefHistory(r, RefTag, t.Hash, t.Name)
}

// ViewingTag 是右栏正看着标签 name 的历史。
func (h *History) ViewingTag(name string) bool {
	return h.At.Kind == RefTag && h.At.Name == name
}

// syncRefHistory 是读完了标签或工作树：右栏在看的标签 / 工作树没了就回到自己的历史，标签挪到了别的提交、
// 工作树换了分支或分离 HEAD 动了就跟着重读。
func (hm HistMod) syncRefHistory(r *Repo) {
	h := HistOf(r)
	switch h.At.Kind {
	case RefTag:
		i := slices.IndexFunc(r.Tags, func(t git.Tag) bool { return t.Name == h.At.Name })
		switch {
		case i < 0 && len(r.Tags) < git.MaxTags: // 只读最新的 MaxTags 个：读满了还没有的不算删了
			hm.ClearRefHistory(r)
		case i >= 0 && r.Tags[i].Hash != h.At.Ref:
			h.At.Ref = r.Tags[i].Hash
			hm.LoadHistory(r, true)
		}
	case RefWorktree:
		i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Path == h.At.Path })
		switch {
		case i < 0 || r.Wt.List[i].Bare:
			hm.ClearRefHistory(r)
		case wtRev(r.Wt.List[i].Worktree) != h.At.Ref: // 分离 HEAD 动了，或换了分支
			h.At.Ref, h.At.Name = wtRev(r.Wt.List[i].Worktree), wtName(r.Wt.List[i].Worktree)
			hm.LoadHistory(r, true)
		}
	}
}

// ClearRefHistory 回到仓库自己的历史。Git 栏的选中停在那个工作树上的话也不再停（再点它就又看它的历史）。
func (hm HistMod) ClearRefHistory(r *Repo) {
	h := HistOf(r)
	if h.At.Kind == RefNone {
		return
	}
	wt := h.At.Path
	h.At.Kind, h.At.Ref, h.At.Name, h.At.Path = RefNone, "", "", ""
	h.Sel, h.PrevSel = -1, -1
	if h.Loaded || h.Loading {
		hm.LoadHistory(r, true)
	}
	if wt != "" && hm.git().leaveWorktree(wt) {
		hm.git().syncChangeSel()
	}
}

// clearRefHistories 是在 Git 栏里选了别的（"点别处"）：除了 keep，看着工作树历史的都回到自己的历史（看标签的不动）。
func (hm HistMod) clearRefHistories(keep *Repo) {
	for _, r := range hm.a.Ws.Repos {
		if r != keep && HistOf(r).At.Kind == RefWorktree {
			hm.ClearRefHistory(r)
		}
	}
}

// RefDirty 是右栏在看的工作树有几处未提交的改动（"未提交的改动"那行用）；没算出来、看的是标签是 -1。
func RefDirty(r *Repo) int {
	if HistOf(r).At.Kind != RefWorktree {
		return -1
	}
	if info := r.Wt.Info[HistOf(r).At.Path]; info != nil && info.Err == nil {
		return info.Dirty
	}
	return -1
}

// RefHead 是右栏在看的工作树的 HEAD 哈希（提交图在它的泳道上接"未提交的改动"）；看的是标签就是标签的提交。
func RefHead(r *Repo) string {
	if HistOf(r).At.Kind == RefTag {
		return HistOf(r).At.Ref
	}
	if i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Path == HistOf(r).At.Path }); i >= 0 {
		return r.Wt.List[i].Head
	}
	return ""
}

// viewsWorktree 是右栏历史正看着一个工作树。
func (h *History) viewsWorktree() bool { return h.At.Kind == RefWorktree }

// viewsWorktree 是仓库 r 的右栏在看它的一个工作树的历史。
func (hm HistMod) viewsWorktree(r *Repo) bool { return HistOf(r).viewsWorktree() }

// headHasPrefix 是 HEAD 往前的历史里有哈希以 short 开头的提交（分支列表里是短哈希）。
// 7 位及以上前缀走 headReach.short7 O(1) 查找（7 位碰撞或不足 7 位时退回线性扫描）。
func headHasPrefix(r *Repo, short string) bool {
	h := HistOf(r)
	if r.Extra.Head == "" || len(h.Commits) == 0 {
		return false
	}
	c := ensureHeadReach(r, h)
	if len(short) < 7 {
		if full, ok := h.withPrefix(short); ok {
			return c.set[full]
		}
		return false
	}
	if c.short7 == nil {
		m := make(map[string]string, min(len(h.Commits), len(c.set)))
		for _, cm := range h.Commits {
			if len(cm.Hash) < 7 || !c.set[cm.Hash] {
				continue
			}
			k := cm.Hash[:7]
			if prev, dup := m[k]; dup {
				if prev != cm.Hash {
					m[k] = "" // 7 位冲突哨兵：命中时回退线性扫描
				}
			} else {
				m[k] = cm.Hash
			}
		}
		c.short7 = m
	}
	full, ok := c.short7[short[:7]]
	if !ok {
		return false
	}
	if full != "" {
		return strings.HasPrefix(full, short)
	}
	for _, cm := range h.Commits {
		if strings.HasPrefix(cm.Hash, short) && c.set[cm.Hash] {
			return true
		}
	}
	return false
}

// headReach 是 inHead 算过的那份：哪个 HEAD、哪份历史（第一项的地址和长度：重读换新切片，往下读加长）。
type headReach struct {
	head   string
	first  *git.Commit
	n      int
	set    map[string]bool
	short7 map[string]string // 7 位前缀 → 完整哈希（仅含 h.Commits 中 HEAD 可达提交）；"" 表示 7 位碰撞
}

// ensureHeadReach 保证 h.reach 对齐当前的 r.Extra.Head 与 h.Commits。
func ensureHeadReach(r *Repo, h *History) *headReach {
	c := &h.reach
	if c.set == nil || c.head != r.Extra.Head || c.first != &h.Commits[0] || c.n != len(h.Commits) {
		*c = headReach{head: r.Extra.Head, first: &h.Commits[0], n: len(h.Commits), set: headSet(h.Commits, r.Extra.Head)}
	}
	return c
}

// inHead 是 hash 在 HEAD 往前的历史里：照右栏读进来的历史走父提交，读到的范围外的算不在。
// 只看当前分支的历史时每一行都在；拣选这样的提交只会停在空提交上。
// 走到的集合按 HEAD 和历史记着：分支菜单一次对每个分支问一遍，不用每次重走整段历史。
func inHead(r *Repo, hash string) bool {
	h := HistOf(r)
	if r.Extra.Head == "" || len(h.Commits) == 0 {
		return false
	}
	return ensureHeadReach(r, h).set[hash]
}

// headSet 从 head 照 commits 里的父提交往前走，返回走到的所有哈希（commits 里没有的父提交也算走到，不再往前）。
func headSet(commits []git.Commit, head string) map[string]bool {
	at := make(map[string]int, len(commits))
	for i, c := range commits {
		at[c.Hash] = i
	}
	seen := map[string]bool{}
	for todo := []string{head}; len(todo) > 0; {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[x] {
			continue
		}
		seen[x] = true
		if i, ok := at[x]; ok {
			todo = append(todo, commits[i].Parents...)
		}
	}
	return seen
}

// RebaseView 是 r 的右栏历史现在是当前分支的完整历史：不筛、不是所有分支、不是别的工作树 / 标签、
// 不是"所有仓库"视图。交互式变基只从这里开（别的视图里右键菜单没有那一项）。
func (hm HistMod) RebaseView(r *Repo) bool {
	h := HistOf(r)
	return !hm.a.W.Lay.HistAll && h.At.Kind == RefNone && h.At.Ref == "" && h.src.ref == "" && !h.src.all && h.Path == "" && h.src.path == "" && h.src.query == ""
}

// RebaseRange 是从 HEAD 到 cm（含）的提交，最新的在前（历史列表里的顺序）；why 不空时不能从这里开始
// （菜单项灰着、后面括着它）：范围是一条线、没有合并提交，最多 RebaseLimit 个，仓库里没有进行到一半的操作。
func (hm HistMod) RebaseRange(r *Repo, cm git.Commit) (commits []git.Commit, why string) {
	h := HistOf(r)
	switch {
	case !hm.RebaseView(r):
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
func (hm HistMod) RebaseCommit() (*Repo, git.Commit, bool) {
	r := hm.a.Ws.Current()
	if r == nil || hm.a.W.Lay.HistAll {
		return nil, git.Commit{}, false
	}
	rows := HistRows(r)
	h := HistOf(r)
	if h.Sel < 0 || h.Sel >= len(rows) {
		return nil, git.Commit{}, false
	}
	if row := rows[h.Sel]; row.CI >= 0 && row.CI < len(h.Commits) {
		return r, h.Commits[row.CI], true
	}
	return nil, git.Commit{}, false
}
