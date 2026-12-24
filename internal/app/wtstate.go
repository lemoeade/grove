package app

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏的工作树组：每个工作树算成八种状态之一（WtStateOf），组里按名字排，收起的组头只放最靠前的那一档；
// 点一个工作树展开看它比主分支多出的改动（main...分支），能审查、合并。

// WtState 是一个工作树在 Git 栏里的状态，从最要看的排到最不要看的（WtGroupTop 取最前的）。
type WtState int

const (
	WtRunning   WtState = iota // agent 在跑
	WtReview                   // agent 停下了（还开着），留着没提交的改动
	WtMergeable                // 没有 agent 在跑、工作区干净、比主分支领先 ≥ 1
	WtDirty                    // 有未提交的改动，没有 agent（主工作树上有没有都算这个：它的改动就在上面列着）
	WtIdle                     // 前台是 agent，但闲着
	WtPlain                    // 别的情况（没有 agent）
	WtMerged                   // 分支已经合进主分支、主分支又往前走了（领先 0、落后 ≥ 1）；
	//                            刚建、还没提交的工作树（领先、落后都是 0）不算已合并，是 WtPlain
	WtGone // 目录没了，只剩 Git 里的记录（可清理）
)

// WtStateOf 是工作树 w 的状态：ag 是它上面的 agent（WtAgent），info 是懒算的改动数和领先 / 落后（还没算为 nil）。
// 主工作树不会是可合并、已合并（它就是比较的基准）。
func WtStateOf(ag AgentKind, w Worktree, info *WtInfo) WtState {
	if ag == AgentRunning {
		return WtRunning
	}
	if w.Prunable && !w.Main {
		return WtGone
	}
	known := info != nil && info.Err == nil && !w.Bare
	switch {
	case known && info.Dirty > 0 && ag == AgentIdle && !w.Main:
		return WtReview
	case known && info.Dirty > 0:
		return WtDirty
	case known && !w.Main && info.Ahead > 0:
		return WtMergeable
	case ag == AgentIdle:
		return WtIdle
	case known && !w.Main && w.Branch != "" && w.Head != "" && info.Ahead == 0 && info.Behind > 0:
		return WtMerged
	}
	return WtPlain
}

// SortWts 把一个仓库的工作树按名字排（不分大小写）：主工作树在最前，已经合并的、目录没了的依次在最后。在跑、有改动不影响
// 顺序：状态一直在变，行跟着跳就找不着刚才看的那一个。
func SortWts(wts []Worktree, state func(Worktree) WtState) []Worktree {
	type at struct {
		w    Worktree
		rank int
		name string
	}
	ws := make([]at, len(wts))
	for i, w := range wts {
		ws[i] = at{w: w, name: strings.ToLower(WtTitle(w))}
		switch st := state(w); {
		case w.Main:
			ws[i].rank = -1
		case st >= WtMerged:
			ws[i].rank = int(st)
		}
	}
	slices.SortStableFunc(ws, func(a, b at) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.name, b.name), cmp.Compare(a.w.Path, b.w.Path))
	})
	out := make([]Worktree, len(ws))
	for i := range ws {
		out[i] = ws[i].w
	}
	return out
}

// WtTitle 是工作树的名字：分支，分离 HEAD 是"分离 HEAD · 短哈希"，bare 是目录名。
func WtTitle(w Worktree) string {
	switch {
	case w.Branch != "":
		return w.Branch
	case w.Head != "":
		return git.DetachedName(w.Head)
	}
	return filepath.Base(w.Path)
}

// WtState 是仓库 r 里工作树 w 现在的状态。
func (gm GitMod) WtState(r *Repo, w Worktree) WtState {
	return WtStateOf(gm.a.Term().agentKind(gm.WtAgent(r, w)), w, r.Wt.Info[w.Path])
}

// wtAgentKey 是一帧里缓存的一个工作树：哪个仓库段的哪个目录。
type wtAgentKey struct {
	r    *Repo
	path string
}

// wtSortedEntry 是排好的一份工作树列表，ptr、n 认出它是按哪份 Wt.List 排的。
type wtSortedEntry struct {
	ptr  *Worktree
	n    int
	list []Worktree
}

// wtAgentFrame 是这一帧算过的各工作树上的 agent（TermMod.WtAgent 要扫所有仓库的所有终端格，有 agent 的格还要
// 解开符号链接比目录）。Git 栏画一帧要问好多遍：SyncWtAuto、GitRows 排序、组头、每个工作树行、终端行，
// 工作树多、终端多时就是每帧几万次路径比较。BeginFrame 打开（清掉上一帧的）、EndFrame 关掉；
// 帧外（输入回调、命令、测试直接调）不缓存，照旧现算。
type wtAgentFrame struct {
	on     bool
	m      map[wtAgentKey]AgentState
	sorted map[*Repo]wtSortedEntry // 一帧内缓存 SortedWorktrees，EndFrame 清空
	runs   int                     // 现算了几次（测试数开销用）
}

// beginWtFrame 在 BeginFrame 里：这一帧开始缓存各工作树上的 agent，扔掉上一帧的。
func (gm GitMod) beginWtFrame() {
	f := &gm.st().wtAg
	clear(f.m)
	clear(f.sorted)
	f.on = true
}

// endWtFrame 在 EndFrame 里：帧画完了，不再缓存（之后终端的状态随时会变）。
func (gm GitMod) endWtFrame() {
	f := &gm.st().wtAg
	clear(f.m) // 不留着已经移除的仓库
	clear(f.sorted)
	f.on = false
}

// WtAgent 是仓库 r 里工作树 w 上的 agent（TermMod.WtAgent）；一帧之内同一个工作树只算一遍（wtAgentFrame）。
func (gm GitMod) WtAgent(r *Repo, w Worktree) AgentState {
	f := &gm.st().wtAg
	k := wtAgentKey{r, w.Path}
	if f.on {
		if s, ok := f.m[k]; ok {
			return s
		}
	}
	f.runs++
	s := gm.a.Term().WtAgent(r, w)
	if f.on {
		if f.m == nil {
			f.m = map[wtAgentKey]AgentState{}
		}
		f.m[k] = s
	}
	return s
}

// WtGroupTop 是仓库 r 的工作树组收起时组头右边的那一档：组里最靠前的状态，只算运行中、待审查、可合并；
// 都没有 ok 为假。
func (gm GitMod) WtGroupTop(r *Repo) (top WtState, ok bool) {
	top = WtGone
	for _, w := range r.Wt.List {
		top = min(top, gm.WtState(r, w))
	}
	return top, top <= WtMergeable
}

// SortedWorktrees 是 Git 栏里仓库 r 的工作树，排好（SortWts）；一帧内同一个仓库只排一次。
func (gm GitMod) SortedWorktrees(r *Repo) []Worktree {
	f := &gm.st().wtAg
	var ptr *Worktree
	if len(r.Wt.List) > 0 {
		ptr = &r.Wt.List[0]
	}
	if f.on {
		if e, ok := f.sorted[r]; ok && e.ptr == ptr && e.n == len(r.Wt.List) {
			return e.list
		}
	}
	ws := SortWts(r.Wt.List, func(w Worktree) WtState { return gm.WtState(r, w) })
	if f.on {
		if f.sorted == nil {
			f.sorted = map[*Repo]wtSortedEntry{}
		}
		f.sorted[r] = wtSortedEntry{ptr: ptr, n: len(r.Wt.List), list: ws}
	}
	return ws
}

// WtListed 是 Git 栏里仓库 r 这一段有工作树组：设置里开着，有别的工作树（或者读不出来，要说一声），而且它不是一个主仓库也
// 开着的链接的工作树——那样同一批工作树主仓库那一段已经列着了，不再列一遍。
func (gm GitMod) WtListed(r *Repo) bool {
	return gm.a.W.Shared.Settings.ShowWorktrees && (r.HasWorktrees() || r.Wt.Err != nil) && !gm.wtMainOpen(r)
}

// wtMainOpen 是 r 是链接的工作树，它的主仓库也是工作区里的一段。
func (gm GitMod) wtMainOpen(r *Repo) bool {
	i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Main })
	return r.Wt.Linked && i >= 0 && gm.a.Wt().WtRepo(r.Wt.List[i]) != nil
}

// WtShown 是 Git 栏里仓库段的工作树组展开着（列出各工作树的行）：只有用户点开的（WtOpen，记在会话里）。
// 在跑、可合并也不自动展开，收着的组头右边有状态符号（WtGroupTop）。
// 没有这一组（WtListed）时总是假（WtOpen 留着，再有时恢复）。
func (gm GitMod) WtShown(r *Repo) bool { return PanelOf(r).WtOpen && gm.WtListed(r) }

// wtTracked 是各工作树的状态在算、目录在盯（loadWtInfo、syncWtWatch）：组展开着，或者收着但有工作树
// 在跑、可合并（wtAuto）。和 WtShown 分开：组收着时组头的状态符号也要跟得上（可合并要有 WtInfo 才认得出）。
// 没有这一组（WtListed）时总是假：不算、不盯。
func (gm GitMod) wtTracked(r *Repo) bool {
	return (PanelOf(r).WtOpen || PanelOf(r).wtAuto) && gm.WtListed(r)
}

// SyncWtAuto 每帧画 Git 栏前对一次各仓库的 wtAuto：有工作树在跑或可合并就接着算状态（组不展开）；
// 刚开始算时懒算各工作树的状态、盯着它们的目录（和点开一样），不用再算了就停掉监听。
func (gm GitMod) SyncWtAuto() {
	for _, r := range gm.a.Ws.Repos {
		was := gm.wtTracked(r)
		if len(r.Wt.List) == 0 || !gm.WtListed(r) {
			PanelOf(r).wtAuto = false
		} else {
			_, auto := gm.WtGroupTop(r)
			PanelOf(r).wtAuto = auto || (r.Wt.Info == nil || r.Wt.Loading) && gm.idleAgentIn(r) // 还没算到它也接着算
		}
		switch now := gm.wtTracked(r); {
		case !was && now, now && r.Wt.Info == nil && !r.Wt.Loading && len(r.Wt.List) > 0: // 后一种是主仓库刚移除，这一段又有了
			gm.a.Wt().loadWtInfo(r)
			gm.a.Repos().syncWtWatch(r)
		case was && !now, !now && r.Wt.Watched() > 0: // 后一种是主仓库刚打开，这一段不列了
			gm.a.Repos().syncWtWatch(r)
		}
	}
}

// idleAgentIn 是仓库 r 的哪个链接工作树上有闲着的 agent：它留没留下没提交的改动要算过才知道（SyncWtAuto）。
func (gm GitMod) idleAgentIn(r *Repo) bool {
	return slices.ContainsFunc(r.Wt.List, func(w Worktree) bool {
		return !w.Main && !w.Prunable && gm.a.Term().agentKind(gm.WtAgent(r, w)) == AgentIdle
	})
}

// WtExpand 是 Git 栏里展开着的那个工作树（同时只展开一个，不保存）：摘要、比主分支多出的改动、终端。
type WtExpand struct {
	Repo        *Repo
	Path        string
	Head        string       // 读的时候工作树的 HEAD（变了重读）
	Base        string       // 主分支的 HEAD（main...分支 的 main）
	Files       []git.Change // 比主分支多出的文件（Range，Parent 是 merge-base）：提交了的，和没提交的（Work 是工作树的目录）
	Commits     int          // merge-base..分支 的提交数
	Uncommitted int          // Files 里有没提交改动的文件数
	Loading     bool
	Err         error
	review      bool     // 点了"审查"时还在读：读完开第一个文件
	readable    bool     // 有东西可读（主工作树、bare、目录没了的没有）
	reading     bool     // 在后台重读文件（rereadWtExpand）；Loading 是头一次读
	again       bool     // 读的时候又变了：读完再读一次
	heads       []string // 展开着的时候它的 HEAD 到过哪些（审查到一半 agent 提交了，开着的 Diff 还认得是这个工作树的）
}

func (x *WtExpand) set(w git.WorktreeFiles) {
	x.Files, x.Commits, x.Uncommitted = w.Files, w.Commits, w.Uncommitted
}

// WtExpanded 是 Git 栏里展开着的是仓库 r 的工作树 w。
func (gm GitMod) WtExpanded(r *Repo, w Worktree) bool {
	return gm.st().WtExp != nil && gm.st().WtExp.Repo == r && gm.st().WtExp.Path == w.Path
}

// ExpandWorktree 展开 Git 栏里的工作树 w（收起别的），在后台读它比主分支多出的改动（main...分支，加上没提交的；只读）。
// 主工作树、bare、目录没了的、没有 HEAD 的只展开不读。
func (gm GitMod) ExpandWorktree(r *Repo, w Worktree) {
	base := wtBase(r)
	if gm.WtExpanded(r, w) && gm.st().WtExp.Head == w.Head && gm.st().WtExp.Base == base {
		return
	}
	x := &WtExpand{Repo: r, Path: w.Path, Head: w.Head, Base: base, heads: []string{w.Head}}
	gm.st().WtExp = x
	if w.Main || w.Bare || w.Prunable || w.Head == "" || base == "" {
		return
	}
	x.Loading, x.readable = true, true
	gm.readWtExpand(x, func(fs git.WorktreeFiles, err error) {
		x.Err, x.Loading = err, false
		x.set(fs)
		if x.review && err == nil && len(x.Files) > 0 {
			gm.a.Ops().openInList(r, x.Files[0], x.Files, false)
		}
	})
}

// readWtExpand 在后台读 x 的文件，读完还展开着它就在主线程上调 apply；读的时候又变了（again）就接着再读一遍。
func (gm GitMod) readWtExpand(x *WtExpand, apply func(git.WorktreeFiles, error)) {
	r, root, base, head, dir := x.Repo, x.Repo.Root, x.Base, x.Head, x.Path
	core.Go(repoScope(gm.a, r), func(ctx context.Context) (git.WorktreeFiles, error) {
		return git.ReadWorktreeFiles(ctx, root, base, head, dir)
	}, func(fs git.WorktreeFiles, err error) {
		if gm.st().WtExp != x || r.Gone() { // scope 取消（仓库移除了）也在这里返回
			return
		}
		apply(fs, err)
		if x.again {
			x.again = false
			gm.rereadWtExpand(x)
		}
	})
}

// rereadWtExpand 重读展开着的 x 的文件（工作树里有文件变了）：读完之前列着原来的、不转圈；读失败也留着原来的。
func (gm GitMod) rereadWtExpand(x *WtExpand) {
	if !x.readable {
		return
	}
	if x.Loading || x.reading {
		x.again = true
		return
	}
	x.reading = true
	gm.readWtExpand(x, func(fs git.WorktreeFiles, err error) {
		x.reading = false
		if err != nil {
			return
		}
		x.set(fs)
		gm.syncChangeSel() // 行数变了，选中跟着走
	})
}

// wtInfoRead 在重算完仓库 r 的工作树状态之后调（path 是只算了哪一个，空为全算了）：展开着的那个有没提交的改动
// （或刚才有）就重读它的文件；里面的文件变了的，开着的 Diff 也重读。
func (gm GitMod) wtInfoRead(r *Repo, path string) {
	if x := gm.st().WtExp; x != nil && x.Repo == r && (path == "" || path == x.Path) {
		if info := r.Wt.Info[x.Path]; x.Uncommitted > 0 || info != nil && info.Dirty > 0 {
			gm.rereadWtExpand(x)
		}
	}
	if path != "" {
		gm.a.Ed().reloadWork(path)
	}
}

// wtReviewFiles 是审查工作树时 ch 这个文件所在的那串：展开着的就是它的那个工作树（它的 HEAD 到过 ch 的那个提交），不是为 nil。
func (gm GitMod) wtReviewFiles(r *Repo, ch git.Change) []git.Change {
	if x := gm.st().WtExp; x != nil && x.Repo == r && slices.Contains(x.heads, ch.Commit) && (ch.Work == "" || ch.Work == x.Path) {
		return x.Files
	}
	return nil
}

// syncWtExpand 在读完仓库 r 的工作树列表之后（setWorktrees）：展开着的那个工作树的 HEAD 或主分支动了（agent 在里面
// 提交了、主分支往前走了），摘要和比主分支多出的文件跟着重读；读完之前还列着上一次的文件（行不跳），摘要在转圈。
func (gm GitMod) syncWtExpand(r *Repo) {
	x := gm.st().WtExp
	if x == nil || x.Repo != r {
		return
	}
	i := slices.IndexFunc(r.Wt.List, func(w Worktree) bool { return w.Path == x.Path })
	if i < 0 || r.Wt.List[i].Head == x.Head && wtBase(r) == x.Base {
		return
	}
	gm.ExpandWorktree(r, r.Wt.List[i])
	if nx := gm.st().WtExp; nx != x && nx.Loading {
		nx.Files, nx.Commits, nx.Uncommitted = x.Files, x.Commits, x.Uncommitted
		nx.heads = append(nx.heads, x.heads...)
		nx.review = x.review && x.Loading // 点了"审查"还没读完：新的读完照样开第一个文件
	}
}

// ReviewWorktreeWhy 是"审查"不能点的原因：展开着的工作树 w 读完了，却没有文件可看。没展开、还在读时能点（读完再开）。
func (gm GitMod) ReviewWorktreeWhy(r *Repo, w Worktree) string {
	x := gm.st().WtExp
	switch {
	case !gm.WtExpanded(r, w) || x.Loading:
		return ""
	case x.Err != nil:
		return i18n.T("读不出来")
	case len(x.Files) == 0:
		return i18n.T("没有比主分支多出的改动")
	}
	return ""
}

// ToggleWorktree 展开 / 收起工作树 w（回车、点已经展开的那行）。
func (gm GitMod) ToggleWorktree(r *Repo, w Worktree) {
	if gm.WtExpanded(r, w) {
		gm.st().WtExp = nil
		return
	}
	gm.ExpandWorktree(r, w)
}

// ReviewWorktree 是"审查"：展开工作树 w，在主区开它比主分支多出的第一个文件的 Diff；还在读就读完再开。
// 接着按下一个文件（diff.nextFile）一路看完。
func (gm GitMod) ReviewWorktree(r *Repo, w Worktree) {
	gm.ExpandWorktree(r, w)
	x := gm.st().WtExp
	if x.Loading {
		x.review = true
		return
	}
	if len(x.Files) > 0 {
		gm.a.Ops().openInList(r, x.Files[0], x.Files, false)
	}
}

// MergeWtBranch 是工作树 w 的分支当 git.Branch 看（合并用）。
func MergeWtBranch(w Worktree) git.Branch {
	return git.Branch{Name: w.Branch, Hash: w.Head}
}

// MergeWorktreeWhy 是"合并到 main"不能做的原因：这一段自己是链接的工作树 → 分离 HEAD → 已经合并 → 有改动没提交 → MergeWhy。
func MergeWorktreeWhy(r *Repo, w Worktree) string {
	info := r.Wt.Info[w.Path]
	switch {
	case w.Main:
		return i18n.T("主工作树")
	case r.Wt.Linked:
		return i18n.T("这一段是链接的工作树：到主仓库那一段合并")
	case w.Branch == "":
		return i18n.T("分离 HEAD，没有分支")
	case info != nil && info.Err == nil && info.Ahead == 0:
		return i18n.T("已经合并")
	case info != nil && info.Dirty > 0:
		return i18n.T("工作树里有没提交的改动")
	}
	return MergeWhy(r, MergeWtBranch(w))
}

// MergeWorktree 是"合并到 main…"：在后台数出合进来几个提交、几个文件，再问，点了才把工作树的分支合并进这一段的当前分支
// （OpsMod.merge，git merge 分支）。
func (gm GitMod) MergeWorktree(r *Repo, w Worktree) {
	if gm.a.Ops().Blocked(MergeWorktreeWhy(r, w)) {
		return
	}
	type brings struct{ commits, files int }
	b := MergeWtBranch(w)
	root, rev := r.Root, branchRev(r, b)
	core.Go(repoScope(gm.a, r), func(ctx context.Context) (brings, error) {
		_, files, commits, err := git.BranchFiles(ctx, root, "HEAD", rev)
		return brings{commits: commits, files: len(files)}, err
	}, func(in brings, err error) {
		into := r.HeadName()
		switch {
		case r.Gone():
			return
		case err != nil:
			gm.a.Fail(i18n.T("数提交失败"), err)
			return
		case in.commits == 0:
			gm.a.SayNot(i18n.Tf("%s 的提交 %s 里都有了", w.Branch, into))
			return
		}
		gm.a.Ask(gm.a.inRepo(r, i18n.Tf("把 %s 合并到 %s？", w.Branch, into)),
			i18n.Sentences(i18n.Tn("合进来 %d 个提交，改了 %d 个文件。", in.commits, in.files), i18n.T("有冲突时会停下来，可以中止。")),
			i18n.T("合并进来"), func() { gm.a.Ops().merge(r, b, w.Path) })
	})
}

// Now 是现在（界面算"跑了多久"用；测试里是可拨的钟）。
func (gm GitMod) Now() time.Time { return gm.a.Term().now() }

// syncShownGroups 在设置改了之后（SettingsChanged 里对每个窗口）对一次"在 Git 栏显示工作树 / 贮藏"：
// 关掉工作树时收起展开着的工作树、右栏不再看工作树的历史、扔掉算好的状态、停掉各工作树目录的监听；
// 打开时按会话里的 WtOpen 恢复各仓库的展开，展开着的重算状态、接上监听。选中落在没了的行上的跟着清掉（syncChangeSel）。
func (gm GitMod) syncShownGroups() {
	s := &gm.a.W.Shared.Settings
	wt, st := s.ShowWorktrees != gm.st().wtShowOn, s.ShowStashes != gm.st().stashShowOn
	gm.st().wtShowOn, gm.st().stashShowOn = s.ShowWorktrees, s.ShowStashes
	if wt {
		if !s.ShowWorktrees {
			gm.st().WtExp = nil
			gm.a.Hist().clearRefHistories(nil)
		}
		for _, r := range gm.a.Ws.Repos {
			switch {
			case !s.ShowWorktrees:
				PanelOf(r).wtAuto, r.Wt.Info, r.Wt.Loading = false, nil, false
				r.Wt.Gen().Cancel() // 在算的那轮算完也不放进来
			case gm.wtTracked(r) && len(r.Wt.List) > 0:
				gm.a.Wt().loadWtInfo(r)
			}
			gm.a.Repos().syncWtWatch(r)
		}
	}
	if wt || st {
		gm.syncChangeSel()
	}
}

// ToggleWorktrees 展开 / 收起 Git 栏里仓库段的"工作树"块（记进会话的 wtOpen）；展开时重算各条的状态、开始盯着各工作树的目录。
// 收起时有工作树在跑、可合并（wtAuto）的话照旧接着算、接着盯（WtTracked）。
func (gm GitMod) ToggleWorktrees(r *Repo) {
	PanelOf(r).WtOpen = !PanelOf(r).WtOpen
	PanelOf(r).ver++
	if PanelOf(r).WtOpen && len(r.Wt.List) > 0 {
		gm.a.Wt().loadWtInfo(r) // 收着时没盯着，上次算的可能过时了
	}
	gm.a.Repos().syncWtWatch(r)
	gm.a.MarkDirty()
}
