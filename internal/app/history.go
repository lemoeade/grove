package app

import (
	"context"
	"iter"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/repo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/graph"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
)

// HistMod 是历史模块：右栏的提交历史、本地历史、比较、blame。零值不能用：从 App.Hist() 拿。
type HistMod struct{ a *App }

// Hist 是历史模块：右栏的提交历史、本地历史、比较、blame。
func (a *App) Hist() HistMod { return HistMod{a} }

// st 是这个工作区里历史模块的状态。每次现取：换了工作区，拿到的是新的那份。
func (hm HistMod) st() *HistPanel { return &hm.a.Ws.Hist }

// 这个文件是右栏历史的状态：分页读 git log，展开一个提交看它改的文件，
// 点文件在主区开 Diff 标签。"当前仓库"视图工作区有改动时第一行是"未提交的改动"；"所有仓库"视图把
// 各仓库读到的提交按时间合并成一列，上面是有改动的仓库各一行。

// HistPanel 是右栏历史在窗口一级的状态（各仓库自己的在 HistOf(r)）：搜索框（开没开、里面的字都不记；所有分支的开关在设置里）、
// "所有仓库"视图的选中，和本地历史的路径模式（localhist.go：仓库外、普通文件夹里、未跟踪的文件"查看本地历史"时，
// 窗口级，不按仓库）。
type HistPanel struct {
	Query   string
	Finding bool     // 搜索框点开着；有字时不管它也在（HistFinding）
	focused bool     // 这一帧键盘在右栏历史里（界面每帧写），⌘F 看它
	Agent   bool     // 只看 agent 写的提交（头部“显示”菜单里勾），见 ToggleHistAgent
	typing  debounce // 搜索框停手之后重读
	AllSel  HistKey  // "所有仓库"视图里选中的行

	LocalPath  string
	Local      []history.Entry   // LocalPath 的条目，旧的在前
	LocalSel   HistKey           // 路径模式里选中的行
	localUsage localUsage        // 设置页那行的占用（后台算）
	deleted    deletedList       // ">restore " 列的删掉的文件（面板这次打开后在后台读一次）
	allCache   rowCache[HistKey] // AllHistRows 上次的行
	localCache rowCache[HistKey] // LocalRows 上次的行
	lineBlame  lineBlameRun      // 正在为光标所在行读的 blame（blame.go）
}

func (h *HistPanel) close() { h.typing.stop() }

// beginFrame 在一帧开头清掉焦点（右栏在的时候再报）。
func (h *HistPanel) beginFrame() { h.focused = false }

// queryRef 是给界面绑定的（HistQueryInput）。
func (h *HistPanel) queryRef() *string { return &h.Query }

// active 是这个仓库的历史读过或在读（刷新时要跟着重读）。
func (h *History) active() bool { return h.Loaded || h.Loading }

// reset 是仓库换了（重新打开、换成普通文件夹）：清掉读好的历史和选中，留着文件历史的路径；在读的那次作废。
func (h *History) reset() {
	*h = History{Path: h.Path, PathDir: h.PathDir, gen: h.gen}
	h.gen.Cancel()
}

func histExtKey() repo.ExtKey[History] { return repo.ExtKey[History]{Name: "app.hist"} }

// HistOf 是仓库 r 右栏的历史（仓库上的挂件；第一次要时建）。
func HistOf(r *Repo) *History { return repo.Ext(r, histExtKey()) }

// History 是一个仓库的提交历史。
type History struct {
	Commits []git.Commit
	Loaded  bool
	Loading bool
	Done    bool // 已经读到最早的提交
	Err     error
	gen     core.Latest // 每次重读一次，旧的结果作废

	Exp HistExpand // 展开着的提交和读过的提交文件
	Sel HistKey    // 列表里选中的行

	Path    string // 文件历史：只看动过它的提交（仓库内路径），空为不筛
	PathDir bool   // Path 是目录（不跟重命名）

	At       HistRef  // 别处的历史（工作树的分支、标签）：代替 HEAD 从那里往前读
	src      histSrc  // Commits 是按什么读的（筛选变了才重读）
	BadDates []string // 读的时候查询里 git 也认不出的日期（没算进条件）
	want     histWant // ShowInHistory 要选中、还没读到的提交

	// Graph 和 Commits 一一对应，是提交图的每一行；读的时候有搜索词或是文件历史（只是一部分提交，连线没意义）就是空的。
	Graph  []graph.Row
	GraphW int      // Graph 里最宽的一行用到几条泳道
	next   histNext // 读下一页从哪接着

	CompareFrom *git.Commit // 右键"标记为比较起点"标的提交
	Compare     *Compare    // 正在比较的两个提交（在"未提交的改动"下面一段），× 才清

	// Local 是文件历史（Path 是文件）那个文件的本地历史（localhist.go），旧的在前；HistRows 把它和提交按时间混排
	Local    []history.Entry
	localFor string // Local 是哪个文件的（绝对路径），空为没有

	reach headReach // HEAD 往前、在读进来的历史里走得到的提交（inHead 用，HEAD 或历史变了才重算）

	// unpushed 是当前分支的历史读到的那些里没推送的（读了不止 git.MaxUnpushed 条时另列的，见 HistMod.Unpushed）；
	// 没另列时为 nil
	unpushed  map[string]bool
	rowsCache rowCache[HistKey] // HistRows 上次的行
	near      int               // IndexOf 上次找到的下标
}

// histNext 是读下一页时接着用的：上一页留下的先后和提交图。从第一页重读时都清掉。
type histNext struct {
	order *git.LogOrder
	lanes graph.Lanes
}

// Unpushed 是提交 hash 在 HEAD 往前、还没在任何远程分支里（历史里标"未推送"）。仓库的 Extra 只列最新的
// git.MaxUnpushed 个：不止这些时（UnpushedCut），当前分支的历史读到的那几页另列过一份，读到的都核对得到。
func (hm HistMod) Unpushed(r *Repo, hash string) bool {
	if r.Extra.Unpushed[hash] {
		return true
	}
	return r.Extra.UnpushedCut && HistOf(r).unpushed[hash]
}

// Pushed 是提交 hash 在某个远程分支里（网页上看得到）：同 git.Extra.Pushed，只是读到的当前分支历史都核对过。
func (hm HistMod) Pushed(r *Repo, hash string) bool {
	return r.Extra.HasRemote && !hm.Unpushed(r, hash)
}

// HistExpand 是历史里展开着的提交：点标题开、再点收（回车也一样），开别的不收这个，方向键只移选中，像 VS Code 的源代码管理图。
// 每个提交的文件在 files 里（提交不会变，读过一次就不再读）。
type HistExpand struct {
	Open     map[string]bool
	BodyOpen string                  // 卡片里正文全露出来的提交（"展开全文"）
	files    map[string][]git.Change // 读过的提交的文件
	loading  map[string]time.Time    // 正在读文件的提交和开始读的时候
	rev      int                     // Open 或 files 每次变化加一，供 HistRows / AllHistRows 缓存校验
}

// HistRef 是别处的历史：单击 Git 栏"工作树"块里的一条，是从它的分支（分离 HEAD 时是哈希）往前读；
// 分支菜单里选一个标签，是从那个标签的提交往前读。都代替 HEAD。
type HistRef struct {
	Kind RefKind
	Ref  string // git log 的起点，空为不是
	Name string // 标题里的名字：分支，或"分离 HEAD · 短哈希"，或标签名
	Path string // 那个工作树的目录（看标签时为空）
}

// histSrc 是 Commits 是按什么读的。
type histSrc struct {
	query, path, ref string // 搜索词、文件、起点
	all              bool   // 按所有分支读的
	agent            bool   // 只留了 agent 写的（Commit.Agent 不空）
	read             int    // git log 一共读了几条（只看 agent 时 Commits 比它少，下一页从这里接着读）
	refs             string // 读第一页之前的 git.RefStamp：没变就不用重读（reloadHistory）
}

// narrowed 是按搜索词、一个文件或只看 agent 读的：列的不是整段历史。
func (s histSrc) narrowed() bool { return s.query != "" || s.path != "" || s.agent }

// histWant 是 ShowInHistory 要选中的提交（blame 上点的）：读完一页还没有就接着读，最多再读 left 页。
type histWant struct {
	hash string
	left int
}

// HasGraph 是读到的历史算了提交图（没有搜索词、不是文件历史）。
func (h *History) HasGraph() bool {
	return len(h.Graph) > 0 && len(h.Graph) == len(h.Commits)
}

// HeadIndex 是 HEAD 那个提交在 Commits 里的下标（提交图在它的泳道上接"未提交的改动"），没读到是 -1。
func (h *History) HeadIndex(head string) int {
	if head == "" {
		return -1
	}
	return slices.IndexFunc(h.Commits, func(c git.Commit) bool { return c.Hash == head })
}

// EnsureHistory 读第一页历史，已经读过或正在读就什么都不做。
func (hm HistMod) EnsureHistory(r *Repo) {
	if !HistOf(r).Loaded && !HistOf(r).Loading {
		hm.LoadHistory(r, true)
	}
}

// LoadHistory 在后台读第一页（reset）或下一页历史。普通文件夹没有历史，什么都不做。
func (hm HistMod) LoadHistory(r *Repo, reset bool) { hm.loadHistory(r, reset, false) }

// reloadHistory 是 .git 里有东西变了、跟着重读第一页：分支、标签、HEAD 都没动（只是暂存、git status 改写了 index）时
// 历史还是那些，不跑 git log——提交多又没有 commit-graph 的仓库里，它是一次刷新里最慢的一条。must 是一定要重读（⌘R）。
func (hm HistMod) reloadHistory(r *Repo, must bool) { hm.loadHistory(r, true, !must) }

// CommitFiles 是仓库 r 的历史里读过的提交 hash 改的文件。
func (hm HistMod) CommitFiles(r *Repo, hash string) ([]git.Change, bool) {
	return HistOf(r).FilesOf(hash)
}

// historyActive 是仓库 r 的历史读过或在读（仓库重读时跟着重读）。
func (hm HistMod) historyActive(r *Repo) bool { return HistOf(r).active() }

// resetHistory 清掉仓库 r 读好的历史（仓库换成普通文件夹、git init 了）。
func (hm HistMod) resetHistory(r *Repo) { HistOf(r).reset() }

// FilesOf 是读过的提交 hash 改的文件。
func (h *History) FilesOf(hash string) ([]git.Change, bool) {
	fs, ok := h.Exp.files[hash]
	return fs, ok
}

// ShownFiles 是列表里跟在提交 hash 下面的文件：展开着、文件读好了才有。
func (h *History) ShownFiles(hash string) ([]git.Change, bool) {
	if !h.Exp.Open[hash] {
		return nil, false
	}
	return h.FilesOf(hash)
}

// LoadingOf 是提交 hash 的文件还在读，和从什么时候开始读的。
func (h *History) LoadingOf(hash string) (time.Time, bool) {
	t, ok := h.Exp.loading[hash]
	return t, ok
}

// filesCacheMax 是 History.files 最多记几个提交：多了把没展开的扔掉。
const filesCacheMax = 64

// ToggleCommit 展开 / 收起提交 hash（点它的标题、回车）。展开别的不收这个。
func (hm HistMod) ToggleCommit(r *Repo, hash string) {
	h := HistOf(r)
	if !h.Exp.Open[hash] {
		hm.ExpandCommit(r, hash)
		return
	}
	delete(h.Exp.Open, hash)
	h.Exp.rev++
	hm.moveSel(r, HistKey{Kind: HistCommit, Repo: r, Hash: hash}, func(k HistKey) bool { return k.Kind == HistFile && k.Hash == hash })
}

// ExpandCommit 展开提交 hash（开着的不动，没读到的什么也不做）；ShowInHistory 也用它。
func (hm HistMod) ExpandCommit(r *Repo, hash string) {
	h := HistOf(r)
	i := h.IndexOf(hash)
	if i < 0 {
		return
	}
	if h.Exp.Open == nil {
		h.Exp.Open = map[string]bool{}
	}
	if !h.Exp.Open[hash] {
		h.Exp.Open[hash] = true
		h.Exp.rev++
	}
	hm.loadCommitFiles(r, h.Commits[i])
}

// commitTitles 是仓库里开过 Diff 的提交的标题，哈希 → 标题（没读到是空的）。自己一个挂件：历史重读、换到别的分支时它们还在。
type commitTitles map[string]string

func commitTitlesOf(r *Repo) commitTitles {
	m := repo.Ext(r, repo.ExtKey[commitTitles]{Name: "app.titles"})
	if *m == nil {
		*m = commitTitles{}
	}
	return *m
}

// CommitTitle 是仓库 r 里提交 hash 的标题：开过它的 Diff 才有（wantTitles），没读到是空的。
func CommitTitle(r *Repo, hash string) string { return commitTitlesOf(r)[hash] }

// wantTitles 备好几个提交的标题（开它们的 Diff 时），状态栏和两栏上面写：历史里读到的直接用，别的在后台读。
func (hm HistMod) wantTitles(r *Repo, hashes ...string) {
	h, titles := HistOf(r), commitTitlesOf(r)
	for _, hash := range hashes {
		if _, asked := titles[hash]; asked || hash == "" {
			continue
		}
		if titles[hash] = ""; h.IndexOf(hash) >= 0 {
			titles[hash] = h.Commits[h.IndexOf(hash)].Subject
			continue
		}
		core.Go(repoScope(hm.a, r), func(ctx context.Context) (string, error) {
			return git.Subject(ctx, r.Root, hash), nil
		}, func(title string, _ error) { titles[hash] = title })
	}
}

// loadCommitFiles 在后台读一次提交改的文件；读过的不再读（这一帧就排好，下面的行不会先跳一下再跳回来）。
func (hm HistMod) loadCommitFiles(r *Repo, c git.Commit) {
	h := HistOf(r)
	if _, ok := h.Exp.files[c.Hash]; ok {
		return
	}
	if _, ok := h.Exp.loading[c.Hash]; ok {
		return
	}
	if h.Exp.loading == nil {
		h.Exp.loading = map[string]time.Time{}
	}
	h.Exp.loading[c.Hash] = time.Now()
	core.Go(repoScope(hm.a, r), func(ctx context.Context) ([]git.Change, error) {
		return git.CommitFiles(ctx, r.Root, c)
	}, func(fs []git.Change, err error) {
		if r.Gone() {
			return
		}
		delete(h.Exp.loading, c.Hash)
		if err != nil {
			if h.Exp.Open[c.Hash] {
				hm.a.Fail(i18n.T("读提交的文件失败"), err)
			}
			return
		}
		if len(h.Exp.files) >= filesCacheMax {
			for k := range h.Exp.files {
				if !h.Exp.Open[k] {
					delete(h.Exp.files, k)
				}
			}
		}
		if h.Exp.files == nil {
			h.Exp.files = map[string][]git.Change{}
		}
		h.Exp.files[c.Hash] = fs
		h.Exp.rev++
	})
}

// ToggleCommitBody 展开 / 收起卡片里提交 hash 的正文。
func (hm HistMod) ToggleCommitBody(r *Repo, hash string) {
	h := HistOf(r)
	if h.Exp.BodyOpen == hash {
		hash = ""
	}
	h.Exp.BodyOpen = hash
}

// All 是右栏看的是"所有仓库"；只有一个仓库时没有这一页，开关记着的不算。
func (hm HistMod) All() bool { return hm.a.W.Lay.HistAll && hm.a.Ws.OneRepo() == nil }

// SetHistAll 切换右栏的"所有仓库"（头部的开关），记进 state.json。
func (hm HistMod) SetHistAll(all bool) {
	if hm.a.W.Lay.HistAll == all {
		return
	}
	hm.a.W.Lay.HistAll = all
	hm.ClearLocalPath()
	hm.a.MarkDirty()
	if all { // "所有仓库"不按文件筛
		for _, r := range hm.a.Ws.Repos {
			hm.ClearFileHistory(r)
		}
	}
}

// EnsureAllHistory 读每个仓库的第一页历史（"所有仓库"视图要用；读过、在读或状态还没读到的不动）。
func (hm HistMod) EnsureAllHistory() {
	for _, r := range hm.a.Ws.Repos {
		if r.Loaded && r.Err == nil && !r.Plain {
			hm.EnsureHistory(r)
		}
	}
}

// AllLogLoading 是有仓库的历史正在读（不算展开的提交读文件）。
func (hm HistMod) AllLogLoading() bool {
	return slices.ContainsFunc(hm.a.Ws.Repos, func(r *Repo) bool { return HistOf(r).Loading })
}

// AllHistLoading 是有仓库的历史或提交文件正在读。
func (hm HistMod) AllHistLoading() bool {
	return slices.ContainsFunc(hm.a.Ws.Repos, func(r *Repo) bool { return HistOf(r).Loading || len(HistOf(r).Exp.loading) > 0 })
}

// allHistRepos 是"所有仓库"视图里有历史的仓库：普通文件夹没有，读不了的不挡别的。
func (hm HistMod) allHistRepos() iter.Seq[*Repo] {
	return func(yield func(*Repo) bool) {
		for _, r := range hm.a.Ws.Repos {
			if !r.Plain && r.Err == nil && HistOf(r).Err == nil && !yield(r) {
				return
			}
		}
	}
}

// AllHistDone 是每个仓库的历史都读到头了。
func (hm HistMod) AllHistDone() bool {
	for r := range hm.allHistRepos() {
		if !HistOf(r).Done {
			return false
		}
	}
	return true
}

// AllHistMore 是每个仓库都读过第一页了，有的还没读到头：列表最后写着"正在读更早的提交…"，滚到那里 LoadMoreAllHistory。
func (hm HistMod) AllHistMore() bool {
	for r := range hm.allHistRepos() {
		if !HistOf(r).Loaded {
			return false
		}
	}
	return !hm.AllHistDone()
}

// allHistLow 是"所有仓库"视图里一个仓库读到了还没排出来的提交剩这么多就读它的下一页。
const allHistLow = git.LogPage / 2

// LoadMoreAllHistory 给"所有仓库"视图接着读：排到头的（后面的都等着它）和快排到头的仓库各读一页。读得多排得少的
// （提交稀的仓库，一页就是几年）不读，不然别的仓库每翻一页它都白读一页。
func (hm HistMod) LoadMoreAllHistory() {
	shown := map[*Repo]int{}
	for _, k := range hm.AllHistRows() {
		if k.Kind == HistCommit {
			shown[k.Repo]++
		}
	}
	for r := range hm.allHistRepos() {
		if h := HistOf(r); h.Loaded && !h.Done && len(h.Commits)-shown[r] < allHistLow {
			hm.LoadHistory(r, false)
		}
	}
}
