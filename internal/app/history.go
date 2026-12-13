package app

import (
	"cmp"
	"context"
	"github.com/lemoeade/grove/internal/repo"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/graph"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是右栏历史的状态：分页读 git log，展开一个提交看它改的文件，
// 点文件在主区开 Diff 标签。"当前仓库"视图第一行固定是"未提交的改动"；"所有仓库"视图把
// 各仓库读到的提交按时间合并成一列，上面一段是有改动的仓库各一行。

// HistPanel 是右栏历史在窗口一级的状态（各仓库自己的在 HistOf(r)）：搜索框（不记；所有分支的开关在设置里）、
// "所有仓库"视图的选中，和本地历史的路径模式（localhist.go：仓库外、普通文件夹里、未跟踪的文件"查看本地历史"时，
// 窗口级，不按仓库）。
type HistPanel struct {
	Query  string
	Agent  bool     // 只看 agent 写的提交（头部的四角星开关），见 ToggleHistAgent
	typing debounce // 搜索框停手之后重读
	AllSel int      // "所有仓库"视图里选中的行，-1 为无

	LocalPath  string
	LocalRows  []history.Entry // LocalPath 的条目（旧的在前，界面倒着列）
	LocalSel   int             // 选中的行（倒序后的下标），-1 为无
	localUsage localUsage      // 设置页那行的占用（后台算）
	deleted    deletedList     // ">restore " 列的删掉的文件（面板这次打开后在后台读一次）
	allCache   allHistCache    // AllHistRows 的缓存（任意输入变化或跨天时重算）
	lineBlame  lineBlameRun    // 正在为光标所在行读的 blame（blame.go）
	qCache     histQueryCache  // ParseHistQuery 缓存（HistQueryErr 每帧调用避免重复跑正则）
}

func (h *HistPanel) init()  { h.AllSel, h.LocalSel = -1, -1 }
func (h *HistPanel) close() { h.typing.stop() }

// allSelRef、localSelRef、queryRef 是给界面绑定的（ListSel、HistQueryInput）。
func (h *HistPanel) allSelRef() *int   { return &h.AllSel }
func (h *HistPanel) localSelRef() *int { return &h.LocalSel }
func (h *HistPanel) queryRef() *string { return &h.Query }

// active 是这个仓库的历史读过或在读（刷新时要跟着重读）。
func (h *History) active() bool { return h.Loaded || h.Loading }

// reset 是仓库换了（重新打开、换成普通文件夹）：清掉读好的历史和选中，留着文件历史的路径；在读的那次作废。
func (h *History) reset() {
	*h = History{Sel: -1, PrevSel: -1, Path: h.Path, PathDir: h.PathDir, gen: h.gen}
	h.gen.Cancel()
}

// selRef 是历史列表选中行的绑定（ListSel）。
func (h *History) selRef() *int { return &h.Sel }

// withPrefix 是读到的 HEAD 往前的提交里哈希以 short 开头的那个。
func (h *History) withPrefix(short string) (string, bool) {
	for _, c := range h.Commits {
		if strings.HasPrefix(c.Hash, short) {
			return c.Hash, true
		}
	}
	return "", false
}

func histExtKey() repo.ExtKey[History] { return repo.ExtKey[History]{Name: "app.hist"} }

// HistOf 是仓库 r 右栏的历史（仓库上的挂件；第一次要时建，选中行从"无"开始）。
func HistOf(r *Repo) *History {
	if h := repo.ExtIf(r, histExtKey()); h != nil {
		return h
	}
	h := repo.Ext(r, histExtKey())
	h.Sel, h.PrevSel = -1, -1
	return h
}

// History 是一个仓库的提交历史。
type History struct {
	Commits []git.Commit
	Loaded  bool
	Loading bool
	Done    bool // 已经读到最早的提交
	Err     error
	gen     core.Latest // 每次重读一次，旧的结果作废

	Exp          HistExpand // 展开着的提交和读过的提交文件
	Sel, PrevSel int        // 列表里选中的行（含有改动时第一行的"未提交的改动"）

	Path    string // 文件历史：只看动过它的提交（仓库内路径），空为不筛
	PathDir bool   // Path 是目录（不跟重命名）

	At       HistRef  // 别处的历史（工作树的分支、标签）：代替 HEAD 从那里往前读
	src      histSrc  // Commits 是按什么读的（筛选变了才重读）
	BadDates []string // 读的时候查询里 git 也认不出的日期（没算进条件）
	want     histWant // ShowInHistory 要选中、还没读到的提交

	// Graph 和 Commits 一一对应，是提交图的每一行；读的时候有搜索词或是文件历史（只是一部分提交，连线没意义）就是空的。
	Graph  []graph.Row
	GraphW int         // Graph 里最宽的一行用到几条泳道
	lanes  graph.Lanes // 提交图算到哪了：读下一页接着算

	CompareFrom *git.Commit // 右键"标记为比较起点"标的提交
	Compare     *Compare    // 正在比较的两个提交（在"未提交的改动"下面一段），× 才清

	// Local 是文件历史（Path 是文件）那个文件的本地历史（localhist.go），旧的在前；HistRows 把它和提交按时间混排
	Local    []history.Entry
	localFor string // Local 是哪个文件的（绝对路径），空为没有

	reach headReach // HEAD 往前、在读进来的历史里走得到的提交（inHead 用，HEAD 或历史变了才重算）

	// unpushed 是当前分支的历史读到的那些里没推送的（读了不止 git.MaxUnpushed 条时另列的，见 HistMod.Unpushed）；
	// 没另列时为 nil
	unpushed  map[string]bool
	rowsCache histRowsCache // HistRows 的缓存（提交、展开、比较、本地历史或日期段变化时重算）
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
// Expanded 是最近展开、还开着的那个，Files / FilesFor / FilesLoading / FilesSince 说的是它（syncCur 跟着改）；
// 每个提交的文件在 files 里（提交不会变，读过一次就不再读）。
type HistExpand struct {
	Open         map[string]bool
	Expanded     string
	BodyOpen     string       // 卡片里正文全露出来的提交（"展开全文"）
	Files        []git.Change // Expanded 改的文件
	FilesFor     string
	FilesLoading bool
	FilesSince   time.Time
	files        map[string][]git.Change // 读过的提交的文件
	loading      map[string]time.Time    // 正在读文件的提交和开始读的时候
	rev          int                     // Open 或 files 每次变化加一，供 HistRows / AllHistRows 缓存校验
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

// HistRow 是历史列表的一行："未提交的改动"（CI = -1）、比较段（CI = CompareRow）、日期段头（CI = DayRow）、提交、
// 展开的提交下的一个文件，或文件历史里的一条本地历史（CI = LocalRow）。
type HistRow struct {
	CI   int // Commits 下标；-1 为"未提交的改动"，CompareRow 为比较段，LocalRow 为本地历史，DayRow 为日期段头
	File int // -1 为提交行（比较段的标题），否则 Files（比较段是 Compare.Files，本地历史是 Local）下标；段头是这一天第一个提交的下标
}

// CompareRow 是 HistRow.CI 里比较段的行；LocalRow 是本地历史的行；DayRow 是日期段头（列表的 Header，选不中，滚动时钉在顶上）。
const (
	CompareRow = -2
	LocalRow   = -3
	DayRow     = -4
)

// SameDay 是两个时刻在本地时区是同一天。
func SameDay(x, y time.Time) bool {
	x, y = x.Local(), y.Local()
	return x.YearDay() == y.YearDay() && x.Year() == y.Year()
}

// Bucket 是历史里 d 落在哪个日期段（离 now 越远数越大）：0 今天、1 昨天、2 本周（从周一算）、3 上周、4 本月，
// 再早的一个月一段（10 + 隔了几个月）。start 是这一段的开头（段头的字用）。
func Bucket(d, now time.Time) (n int, start time.Time) {
	d, now = d.Local(), now.Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	week := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7)) // 这周一
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	switch {
	case !d.Before(today):
		return 0, today
	case !d.Before(today.AddDate(0, 0, -1)):
		return 1, today.AddDate(0, 0, -1)
	case !d.Before(week):
		return 2, week
	case !d.Before(week.AddDate(0, 0, -7)):
		return 3, week.AddDate(0, 0, -7)
	case !d.Before(month):
		return 4, month
	}
	return 10 + (now.Year()*12 + int(now.Month())) - (d.Year()*12 + int(d.Month())), time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.Local)
}

// dayStamp 是本地日期和时区偏移：Bucket 依赖本地当天日期，跨天或切时区时缓存失效。
type dayStamp struct {
	year, yday, off int
}

func dayStampOf(now time.Time) dayStamp {
	now = now.Local()
	_, off := now.Zone()
	return dayStamp{now.Year(), now.YearDay(), off}
}

// bucketClock 预先算好某一刻对应的日期段边界（Unix 秒），避免在遍历提交列表时对每条提交反复调 time.Now / Local / AddDate。
type bucketClock struct {
	today, yesterday, week, lastWeek, month int64
	ym                                      int
}

func newBucketClock(now time.Time) bucketClock {
	now = now.Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	week := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7)) // 这周一
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	return bucketClock{
		today:     today.Unix(),
		yesterday: today.AddDate(0, 0, -1).Unix(),
		week:      week.Unix(),
		lastWeek:  week.AddDate(0, 0, -7).Unix(),
		month:     month.Unix(),
		ym:        now.Year()*12 + int(now.Month()),
	}
}

func (bc bucketClock) bucket(d time.Time) int {
	return bc.bucketSec(d.Unix(), d)
}

func (bc bucketClock) bucketSec(sec int64, d time.Time) int {
	switch {
	case sec >= bc.today:
		return 0
	case sec >= bc.yesterday:
		return 1
	case sec >= bc.week:
		return 2
	case sec >= bc.lastWeek:
		return 3
	case sec >= bc.month:
		return 4
	}
	d = d.Local()
	return 10 + bc.ym - (d.Year()*12 + int(d.Month()))
}

type histRowsKey struct {
	uncommitted bool
	commitsPtr  *git.Commit
	commitsLen  int
	firstHash   string
	lastHash    string
	done        bool
	expRev      int
	expOpen     int
	expFiles    int
	cmpPtr      *Compare
	cmpOpen     bool
	cmpFiles    int
	localPtr    *history.Entry
	localLen    int
	localLastT  int64
	day         dayStamp
}

type histRowsCache struct {
	valid bool
	key   histRowsKey
	rows  []HistRow
}

func histRowsKeyOf(r *Repo, h *History, now time.Time) histRowsKey {
	k := histRowsKey{
		uncommitted: uncommittedRow(r),
		commitsLen:  len(h.Commits),
		done:        h.Done,
		expRev:      h.Exp.rev,
		expOpen:     len(h.Exp.Open),
		expFiles:    len(h.Exp.files),
		cmpPtr:      h.Compare,
		localLen:    len(h.Local),
		day:         dayStampOf(now),
	}
	if len(h.Commits) > 0 {
		k.commitsPtr = &h.Commits[0]
		k.firstHash = h.Commits[0].Hash
		k.lastHash = h.Commits[len(h.Commits)-1].Hash
	}
	if h.Compare != nil {
		k.cmpOpen = h.Compare.Open
		k.cmpFiles = len(h.Compare.Files)
	}
	if len(h.Local) > 0 {
		k.localPtr = &h.Local[0]
		k.localLastT = h.Local[len(h.Local)-1].T
	}
	return k
}

// uncommittedRow 是历史列表第一行要不要"未提交的改动"：这个仓库自己的历史、工作区干净时没有这一行。
func uncommittedRow(r *Repo) bool {
	return !r.Loaded || r.Err != nil || r.Status.Count > 0 || HistOf(r).At.Kind != RefNone
}

// keepRowSel 在第一行"未提交的改动"来了 / 走了之后（had 是之前有没有）让选中还落在原来那行；选着它的就不选了。
func keepRowSel(r *Repo, had bool) {
	h := HistOf(r)
	switch now := uncommittedRow(r); {
	case now == had || h.Sel < 0:
	case now:
		h.Sel++
	default:
		h.Sel--
	}
}

// HistRows 是历史列表现在的行（缓存结果，输入或日期变化时重算）。
func HistRows(r *Repo) []HistRow {
	h := HistOf(r)
	now := time.Now()
	key := histRowsKeyOf(r, h, now)
	if h.rowsCache.valid && h.rowsCache.key == key {
		return h.rowsCache.rows
	}
	rows := make([]HistRow, 0, 2+len(h.Commits)+len(h.Exp.Files))
	// 展开的几个提交的文件各自跟在它下面（File 是 FilesOf(那个提交) 的下标）
	if key.uncommitted {
		rows = append(rows, HistRow{-1, -1})
	}
	if cp := h.Compare; cp != nil {
		rows = append(rows, HistRow{CompareRow, -1})
		if cp.Open {
			for j := range cp.Files {
				rows = append(rows, HistRow{CompareRow, j})
			}
		}
	}
	// 本地历史倒着（新的在前）插在比它早的提交前面；提交还没读完时比最后一个读到的提交还早的先不列（下一页可能更新）
	lj := len(h.Local) - 1
	local := func(before time.Time) {
		for ; lj >= 0 && (before.IsZero() || h.Local[lj].Time().After(before)); lj-- {
			rows = append(rows, HistRow{LocalRow, lj})
		}
	}
	bc := newBucketClock(now)
	prevBucket := -1
	for i, c := range h.Commits {
		local(c.Date)
		b := bc.bucket(c.Date)
		if i == 0 || b != prevBucket {
			rows = append(rows, HistRow{DayRow, i})
			prevBucket = b
		}
		rows = append(rows, HistRow{i, -1})
		if fs, ok := h.ShownFiles(c.Hash); ok {
			for j := range fs {
				rows = append(rows, HistRow{i, j})
			}
		}
	}
	if h.Done || len(h.Commits) == 0 {
		local(time.Time{})
	}
	h.rowsCache = histRowsCache{valid: true, key: key, rows: rows}
	return rows
}

// LocalPass 是第 i 行（本地历史）在圆点模式下要不要一条竖线穿过去：上下挨着的两个提交连着（DotLink）。
func LocalPass(r *Repo, rows []HistRow, i int) bool {
	h := HistOf(r)
	above, below := -1, -1
	for j := i - 1; j >= 0 && above < 0; j-- {
		if rows[j].CI >= 0 && rows[j].File < 0 {
			above = rows[j].CI
		}
	}
	for j := i + 1; j < len(rows) && below < 0; j++ {
		if rows[j].CI >= 0 && rows[j].File < 0 {
			below = rows[j].CI
		}
	}
	return above >= 0 && below >= 0 && DotLink(h.Commits[above], h.Commits[below])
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

// loadHistory 是 LoadHistory；ifMoved 是引用和上次读时一样就留着读好的。
func (hm HistMod) loadHistory(r *Repo, reset, ifMoved bool) {
	h := HistOf(r)
	if r.Plain {
		return
	}
	if h.Loading && !reset {
		return
	}
	gen := h.gen.Next()
	h.Loading = true
	skip := 0
	if !reset {
		skip = h.src.read
	}
	agent := hm.a.Ws.Hist.Agent
	ci, file := histKey(r)
	var selHash, selPath string
	var selLocal int64 // 选着的本地历史那条的 T
	if ci == LocalRow && file >= 0 && file < len(h.Local) {
		selLocal = h.Local[file].T
	}
	if ci >= 0 {
		selHash = h.Commits[ci].Hash
		if fs, ok := h.FilesOf(selHash); ok && file >= 0 && file < len(fs) {
			selPath = fs[file].Path
		}
	}
	q, hq := hm.logQuery(r)
	raw := strings.TrimSpace(hm.a.Ws.Hist.Query)
	// 按同样的条件重读（仓库变了刷新）：读过几页就重读几页，"再读"读出来的、选在后面几页的提交都还在；换了筛选只读第一页
	count := git.LogPage
	keep := "" // 读好的历史对着的引用：现在还是这样就不重读
	if reset && h.Loaded && h.Err == nil && h.src == (histSrc{query: raw, path: q.Path, ref: q.Rev, all: q.All, agent: agent, read: h.src.read, refs: h.src.refs}) {
		count = max(1, (h.src.read+git.LogPage-1)/git.LogPage) * git.LogPage
		if ifMoved && !q.Narrowed() { // 搜索条件里的日期可以是相对今天的，照样重读
			keep = h.src.refs
		}
	}
	hm.repos().readyAsk(r, readyHist)
	t0 := time.Now()
	// 当前分支的历史（--date-order，和 git.UnpushedN 同一个次序）读到的比仓库 Extra 列的没推送的多：读到几条就列几个，
	// 不然更老的没推送的提交当成推送过（没有"未推送"标记，"在网页上打开"能点、打开是 404）
	plainHead := q.Rev == "" && !q.All && q.Path == "" && len(q.Paths) == 0 && !q.Narrowed()
	listUnpushed := plainHead && r.Extra.HasRemote && skip+count > git.MaxUnpushed
	if listUnpushed && h.unpushed == nil { // 上次读时还不知道有远端，没列
		keep = ""
	}
	const histFirstBatch = 50
	scope := repoScope(hm.a, r)
	firstBatch := 0
	earlyShown := 0 // 先摆出来的首批有几条（主线程上读写）：整页读失败时它们还在，再读从它们后面接
	if reset && skip == 0 && count > histFirstBatch && scope.Up != nil && !agent && len(h.Commits) == 0 {
		firstBatch = histFirstBatch
	}
	core.Go(scope, func(ctx context.Context) (histPage, error) {
		var refs string // 先记指纹再读：读的时候又变了的，下次对不上，会重读
		if reset {
			if refs = git.RefStamp(ctx, r.Root); refs != "" && refs == keep {
				return histPage{same: true}, nil
			}
		}
		var head string // 开着"所有分支"时提交图把泳道 0 留给它（看工作树的历史时是那个工作树的 HEAD）
		if reset && q.All {
			head = git.RevHash(ctx, r.Root, cmp.Or(q.Rev, "HEAD"))
		}
		bad := hq.resolveDates(ctx, r.Root, &q)
		var onFirst func([]git.Commit)
		if firstBatch > 0 {
			onFirst = func(early []git.Commit) {
				if ctx.Err() != nil {
					return
				}
				scope.Up(func() {
					if !h.gen.Is(gen) || r.Gone() || len(h.Commits) != 0 {
						return
					}
					h.Commits = early
					earlyShown = len(early)
					h.Graph, h.GraphW, h.lanes = nil, 0, graph.Lanes{}
					h.lanes.Reserve(head)
					if !q.Narrowed() && q.Path == "" {
						h.Graph = make([]graph.Row, 0, len(early))
						for _, c := range early {
							row := h.lanes.Next(c.Hash, c.Parents)
							h.Graph = append(h.Graph, row)
							h.GraphW = max(h.GraphW, row.Width())
						}
					}
				})
			}
		}
		cs, err := git.LogStream(ctx, r.Root, skip, count, q, firstBatch, onFirst)
		var unpushed map[string]bool
		if err == nil && listUnpushed {
			unpushed, _, _ = git.UnpushedN(ctx, r.Root, skip+count) // 读不了就算了：退回 Extra 列的那些
		}
		took := time.Since(t0)
		return histPage{head: head, bad: bad, cs: cs, took: took, unpushed: unpushed, refs: refs}, err
	}, func(p histPage, err error) {
		head, bad, cs, took := p.head, p.bad, p.cs, p.took
		if !h.gen.Is(gen) || r.Gone() {
			return
		}
		hm.repos().readyStep(r, readyHist, took)
		// 选中的提交 / 文件还在就还选着它
		keepSel := func() {
			if selHash != "" {
				ci := slices.IndexFunc(h.Commits, func(c git.Commit) bool { return c.Hash == selHash })
				file := -1
				if fs, ok := h.ShownFiles(selHash); ok && selPath != "" {
					file = slices.IndexFunc(fs, func(c git.Change) bool { return c.Path == selPath })
				}
				setHistSel(r, ci, file)
			}
			if selLocal != 0 {
				setHistSel(r, LocalRow, slices.IndexFunc(h.Local, func(e history.Entry) bool { return e.T == selLocal }))
			}
		}
		if p.same { // 提交还是那些，本地历史可能多了
			h.Loading = false
			hm.readLocal(r)
			keepSel()
			hm.findWanted(r)
			return
		}
		h.Loading, h.Loaded, h.Err = false, true, err
		h.src.query, h.src.path, h.src.all, h.src.ref, h.BadDates, h.src.agent = raw, q.Path, q.All, q.Rev, bad, agent
		if err != nil {
			h.want.hash = ""
			if earlyShown > 0 && len(h.Commits) == earlyShown {
				// 首批已经摆出来了：记成读过这么多，"再读"从后面接（不然按 skip=0 再读一遍，前 50 条重复）
				h.src.read = earlyShown
			}
			return
		}
		n := len(cs)
		if agent { // 只看 agent 写的：读一页再筛，提交不连续，和搜索一样不算提交图
			cs = slices.DeleteFunc(cs, func(c git.Commit) bool { return c.Agent == "" })
		}
		if reset || p.unpushed != nil {
			h.unpushed = p.unpushed // 列的是读到的全部（skip+count 个）：接着读的那页也换掉整份
		}
		if reset {
			h.src.read, h.src.refs = n, p.refs
			h.Commits = cs
			h.Graph, h.GraphW, h.lanes = nil, 0, graph.Lanes{}
			h.lanes.Reserve(head)
			hm.readLocal(r)
		} else {
			h.src.read += n
			h.Commits = append(h.Commits, cs...)
		}
		if !agent && !q.Narrowed() && q.Path == "" && len(h.Graph) == len(h.Commits)-len(cs) {
			// 上一页的 Lanes 接着算；汇入时会改上一页最后一行的 Edges（Graph 里存的就是那一份）
			h.Graph = slices.Grow(h.Graph, len(cs))
			for _, c := range cs {
				row := h.lanes.Next(c.Hash, c.Parents)
				h.Graph = append(h.Graph, row)
				h.GraphW = max(h.GraphW, row.Width())
			}
		}
		h.Done = n < count
		// 展开着的提交不在新读的里面了（换了筛选、改写了历史）就收起；还在的不用重读文件（提交不会变）
		if reset {
			for hash := range h.Exp.Open {
				if !slices.ContainsFunc(h.Commits, func(c git.Commit) bool { return c.Hash == hash }) {
					delete(h.Exp.Open, hash)
					h.Exp.rev++
				}
			}
			if !h.Exp.Open[h.Exp.Expanded] {
				h.Exp.Expanded = ""
			}
			h.syncCur()
			keepSel()
		}
		hm.findWanted(r)
	})
}

// histPage 是后台读到的一页历史：提交图泳道 0 留给的 HEAD、认不出的日期、提交、读了多久，
// 读到的当前分支历史里没推送的（History.unpushed；没另列为 nil）、读第一页之前的 git.RefStamp。same 是引用没动、没读。
type histPage struct {
	head     string
	bad      []string
	cs       []git.Commit
	took     time.Duration
	unpushed map[string]bool
	refs     string
	same     bool
}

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

// FileAt 是第 ci 个提交下面的第 j 个文件（HistRow{ci, j}）。
func (h *History) FileAt(ci, j int) git.Change {
	fs, _ := h.FilesOf(h.Commits[ci].Hash)
	return fs[j]
}

// LoadingOf 是提交 hash 的文件还在读，和从什么时候开始读的。
func (h *History) LoadingOf(hash string) (time.Time, bool) {
	t, ok := h.Exp.loading[hash]
	return t, ok
}

// syncCur 让 Files / FilesFor / FilesLoading / FilesSince 跟上 Expanded。
func (h *History) syncCur() {
	fs, ok := h.Exp.files[h.Exp.Expanded]
	since, ld := h.Exp.loading[h.Exp.Expanded]
	h.Exp.Files, h.Exp.FilesFor = nil, ""
	if h.Exp.Expanded != "" && ok {
		h.Exp.Files, h.Exp.FilesFor = fs, h.Exp.Expanded
	}
	h.Exp.FilesLoading, h.Exp.FilesSince = h.Exp.Expanded != "" && ld, since
}

// filesCacheMax 是 History.files 最多记几个提交：多了把没展开的扔掉。
const filesCacheMax = 64

// ToggleCommit 展开 / 收起第 ci 个提交（点它的标题、回车）。展开别的不收这个。
func (hm HistMod) ToggleCommit(r *Repo, ci int) {
	h := HistOf(r)
	if ci < 0 || ci >= len(h.Commits) {
		return
	}
	c := h.Commits[ci]
	sci, file := histKey(r)
	if h.Exp.Open[c.Hash] {
		delete(h.Exp.Open, c.Hash)
		h.Exp.rev++
		if h.Exp.Expanded == c.Hash {
			h.Exp.Expanded = ""
		}
		h.syncCur()
		if sci == ci { // 选着它下面的文件：选中回到它自己
			file = -1
		}
		if sci >= 0 {
			setHistSel(r, sci, file)
		}
		return
	}
	hm.ExpandCommit(r, ci)
}

// ExpandCommit 展开第 ci 个提交（开着的不动），选中的行照旧选着；ShowInHistory 也用它。
func (hm HistMod) ExpandCommit(r *Repo, ci int) {
	h := HistOf(r)
	if ci < 0 || ci >= len(h.Commits) {
		return
	}
	c := h.Commits[ci]
	sci, file := histKey(r)
	if h.Exp.Open == nil {
		h.Exp.Open = map[string]bool{}
	}
	if !h.Exp.Open[c.Hash] {
		h.Exp.rev++
	}
	h.Exp.Open[c.Hash], h.Exp.Expanded = true, c.Hash
	hm.loadCommitFiles(r, c)
	h.syncCur()
	if sci >= 0 {
		setHistSel(r, sci, file)
	}
}

// loadCommitFiles 在后台读一次提交改的文件；读过的不再读（这一帧就排好，下面的行不会先跳一下再跳回来）。
// 读好时列表变长，选中的行（histKey）照旧选着。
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
		ci, file := histKey(r)
		delete(h.Exp.loading, c.Hash)
		defer h.syncCur()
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
		h.syncCur()
		if ci >= 0 {
			setHistSel(r, ci, file)
		}
	})
}

// histKey 是选中的行对应的 (提交下标, 文件下标)；没选或选的是"未提交的改动"为 (-1, -1)，比较段的 CI 是 CompareRow。
func histKey(r *Repo) (ci, file int) {
	rows := HistRows(r)
	sel := HistOf(r).Sel
	if sel < 0 || sel >= len(rows) {
		return -1, -1
	}
	return rows[sel].CI, rows[sel].File
}

// setHistSel 让选中落在 (ci, file) 上；行号变了（展开、折叠、重读）之后用。
// 文件行还没有（没展开或没读完）就落在它的提交行上（比较段的就落在它的标题上）。
func setHistSel(r *Repo, ci, file int) {
	h := HistOf(r)
	h.Sel = -1
	if ci == -1 {
		return
	}
	rows := HistRows(r)
	for i, row := range rows {
		if row.CI == ci && row.File == file {
			h.Sel = i
			return
		}
	}
	for i, row := range rows {
		if row.CI == ci && row.File < 0 {
			h.Sel = i
			return
		}
	}
}

// OnHistSelected 处理历史列表里的点击 / 方向键："未提交的改动"把侧栏切到 Git 栏、滚到这个仓库那一段；
// 点到文件就在主区的预览 Diff 标签里显示。提交和比较段的标题只是选中（点标题、回车才展开 / 收起，
// 界面上接 ToggleCommit / ToggleCompare；方向键走过它们不动）。
func (hm HistMod) OnHistSelected(r *Repo) {
	h := HistOf(r)
	rows := HistRows(r)
	if h.Sel < 0 || h.Sel >= len(rows) {
		return
	}
	row := rows[h.Sel]
	switch {
	case row.CI == CompareRow && row.File < 0:
	case row.CI == CompareRow:
		hm.edOpen().OpenDiff(r, h.Compare.Files[row.File], false)
	case row.CI == LocalRow:
		hm.OpenLocalCompare(h.localFor, h.Local[row.File], false)
	case row.CI == DayRow:
	case row.CI < 0:
		hm.edOpen().ShowSidebar(workspace.ModeGit)
		hm.a.JumpRepo(slices.Index(hm.a.Ws.Repos, r))
	case row.File < 0:
	default:
		hm.edOpen().OpenDiff(r, h.FileAt(row.CI, row.File), false)
	}
}

// ToggleCommitBody 展开 / 收起卡片里提交 cm 的正文。
func (hm HistMod) ToggleCommitBody(r *Repo, cm git.Commit) {
	h := HistOf(r)
	if h.Exp.BodyOpen == cm.Hash {
		h.Exp.BodyOpen = ""
		return
	}
	h.Exp.BodyOpen = cm.Hash
}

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

// 右栏"所有仓库"视图的行的种类。
const (
	AllHeader = iota // 段标题："未提交的改动" / "提交"（列表的 Header）
	AllDirty         // 一个有未提交改动的仓库
	AllCommit        // 一个提交
	AllFile          // 展开的提交改的一个文件
	AllDay           // 日期段头（列表的 Header）：下面第一个提交是 HistOf(r).Commits[CI]
)

// AllHistRow 是右栏"所有仓库"视图的一行。
type AllHistRow struct {
	Kind  int
	Repo  *Repo
	CI    int    // AllCommit / AllFile / AllDay：HistOf(r).Commits 下标
	File  int    // AllFile：HistOf(r).Files 下标
	Title string // AllHeader
}

// allHistKey 是"所有仓库"视图一行的身份（列表的 Key）。
type allHistKey struct {
	kind       int
	root, hash string
	path       string
}

// Key 是这一行在列表里的身份。
func (row AllHistRow) Key() any {
	k := allHistKey{kind: row.Kind, path: row.Title}
	if row.Repo != nil {
		k.root = row.Repo.Root
	}
	if row.Kind == AllCommit || row.Kind == AllFile || row.Kind == AllDay {
		k.hash = HistOf(row.Repo).Commits[row.CI].Hash
	}
	if row.Kind == AllFile {
		k.path = HistOf(row.Repo).FileAt(row.CI, row.File).Path
	}
	return k
}

// Commit 是这一行的提交（AllCommit / AllFile / AllDay）。
func (row AllHistRow) Commit() git.Commit { return HistOf(row.Repo).Commits[row.CI] }

type allRepoSnap struct {
	r          *Repo
	dirty      bool
	skip       bool
	loaded     bool
	done       bool
	commitsPtr *git.Commit
	commitsLen int
	firstHash  string
	lastHash   string
	expRev     int
	expOpen    int
	expFiles   int
}

type allHistCache struct {
	valid bool
	day   dayStamp
	lang  string
	repos []allRepoSnap
	rows  []AllHistRow
	shown int
}

func allRepoSnapOf(r *Repo, h *History) allRepoSnap {
	s := allRepoSnap{
		r:          r,
		dirty:      r.Loaded && r.Err == nil && r.Status.Count > 0,
		skip:       r.Plain || r.Err != nil || h.Err != nil,
		loaded:     h.Loaded,
		done:       h.Done,
		commitsLen: len(h.Commits),
		expRev:     h.Exp.rev,
		expOpen:    len(h.Exp.Open),
		expFiles:   len(h.Exp.files),
	}
	if len(h.Commits) > 0 {
		s.commitsPtr = &h.Commits[0]
		s.firstHash = h.Commits[0].Hash
		s.lastHash = h.Commits[len(h.Commits)-1].Hash
	}
	return s
}

// AllHistRows 是"所有仓库"视图现在的行（结果缓存在 HistPanel 上，见 AllHistRowsWithShown）。
func (hm HistMod) AllHistRows() []AllHistRow {
	rows, _ := hm.AllHistRowsWithShown()
	return rows
}

// AllHistRowsWithShown 是"所有仓库"视图现在的行和排出来的提交数（O(1) 命中缓存）：
// 先一段"未提交的改动"（有改动的仓库各一行，都干净就没有这段），再是各仓库读到的提交按时间合并
// （每个仓库自己的顺序不变），换一个日期段（Bucket）先是一个段头。有仓库读到的那页用完了、后面还有没读的，
// 就停在那里：再往下的提交可能比它没读的那些早，等"再读"读了下一页再接着排，免得顺序错。
// 结果缓存在 HistPanel 上，输入、语言或日期变化时才重算。
func (hm HistMod) AllHistRowsWithShown() ([]AllHistRow, int) {
	rs := hm.a.Ws.Repos
	now := time.Now()
	day := dayStampOf(now)
	lang := i18n.Lang()
	cache := &hm.a.Ws.Hist.allCache

	if cache.valid && cache.day == day && cache.lang == lang && len(cache.repos) == len(rs) {
		hit := true
		for i, r := range rs {
			if allRepoSnapOf(r, HistOf(r)) != cache.repos[i] {
				hit = false
				break
			}
		}
		if hit {
			return cache.rows, cache.shown
		}
	}
	var hsBuf [16]*History
	var hs []*History
	if len(rs) <= len(hsBuf) {
		hs = hsBuf[:len(rs)]
	} else {
		hs = make([]*History, len(rs))
	}
	var reposBuf [8]mergeRepo
	mrepos := reposBuf[:0]
	var nodesBuf [8]mergeNode
	nodes := nodesBuf[:0]
	if len(rs) > len(reposBuf) {
		mrepos = make([]mergeRepo, 0, len(rs))
		nodes = make([]mergeNode, 0, len(rs))
	}
	dirtyCount := 0
	blocked := false
	estCommits := 0
	estExpFiles := 0
	for i, r := range rs {
		h := HistOf(r)
		hs[i] = h
		if r.Loaded && r.Err == nil && r.Status.Count > 0 {
			dirtyCount++
		}
		if r.Plain || r.Err != nil || h.Err != nil {
			continue // 普通文件夹没有历史，读不了的仓库不挡别的
		}
		if len(h.Commits) == 0 {
			if !h.Loaded || !h.Done {
				blocked = true // 它后面的还没读到
			}
			continue
		}
		slot := int32(len(mrepos))
		d0 := h.Commits[0].Date
		mrepos = append(mrepos, mergeRepo{
			r:       r,
			h:       h,
			commits: h.Commits,
			hasOpen: len(h.Exp.Open) > 0,
			done:    h.Loaded && h.Done,
		})
		nodes = append(nodes, mergeNode{
			sec:  d0.Unix(),
			nsec: int32(d0.Nanosecond()),
			slot: slot,
		})
		estCommits += len(h.Commits)
		if len(h.Exp.Open) > 0 {
			for hash := range h.Exp.Open {
				estExpFiles += len(h.Exp.files[hash])
			}
		}
	}

	var rows []AllHistRow
	capRows := 0
	if dirtyCount > 0 {
		capRows += dirtyCount + 2
	}
	if !blocked && len(nodes) > 0 {
		capRows += estCommits + estExpFiles + min(estCommits, 16)
	}
	if capRows > 0 {
		rows = make([]AllHistRow, 0, capRows)
	}
	shown := 0
	if dirtyCount > 0 {
		rows = append(rows, AllHistRow{Kind: AllHeader, Title: i18n.T("未提交的改动")})
		for _, r := range rs {
			if r.Loaded && r.Err == nil && r.Status.Count > 0 {
				rows = append(rows, AllHistRow{Kind: AllDirty, Repo: r})
			}
		}
		rows = append(rows, AllHistRow{Kind: AllHeader, Title: i18n.T("提交")})
	}
	if !blocked && len(nodes) > 0 {
		bc := newBucketClock(now)
		prevBucket := -1
		if len(nodes) <= 4 {
			for len(nodes) > 0 {
				best := 0
				for i := 1; i < len(nodes); i++ {
					if mergeNodeBetter(nodes[i], nodes[best]) {
						best = i
					}
				}
				nd := nodes[best]
				mr := &mrepos[nd.slot]
				ci := mr.ci
				c := &mr.commits[ci]
				if b := bc.bucketSec(nd.sec, c.Date); prevBucket < 0 || b != prevBucket {
					rows = append(rows, AllHistRow{Kind: AllDay, Repo: mr.r, CI: ci, File: -1})
					prevBucket = b
				}
				rows = append(rows, AllHistRow{Kind: AllCommit, Repo: mr.r, CI: ci, File: -1})
				shown++
				if mr.hasOpen {
					if fs, ok := mr.h.ShownFiles(c.Hash); ok {
						for j := range fs {
							rows = append(rows, AllHistRow{Kind: AllFile, Repo: mr.r, CI: ci, File: j})
						}
					}
				}
				ci++
				mr.ci = ci
				if ci >= len(mr.commits) {
					if !mr.done {
						break
					}
					last := len(nodes) - 1
					nodes[best] = nodes[last]
					nodes = nodes[:last]
				} else {
					dn := mr.commits[ci].Date
					nodes[best].sec = dn.Unix()
					nodes[best].nsec = int32(dn.Nanosecond())
				}
			}
		} else {
			for i := len(nodes)/2 - 1; i >= 0; i-- {
				siftDownMerge(nodes, i)
			}
			for len(nodes) > 0 {
				nd := nodes[0]
				mr := &mrepos[nd.slot]
				ci := mr.ci
				c := &mr.commits[ci]
				if b := bc.bucketSec(nd.sec, c.Date); prevBucket < 0 || b != prevBucket {
					rows = append(rows, AllHistRow{Kind: AllDay, Repo: mr.r, CI: ci, File: -1})
					prevBucket = b
				}
				rows = append(rows, AllHistRow{Kind: AllCommit, Repo: mr.r, CI: ci, File: -1})
				shown++
				if mr.hasOpen {
					if fs, ok := mr.h.ShownFiles(c.Hash); ok {
						for j := range fs {
							rows = append(rows, AllHistRow{Kind: AllFile, Repo: mr.r, CI: ci, File: j})
						}
					}
				}
				ci++
				mr.ci = ci
				if ci >= len(mr.commits) {
					if !mr.done {
						break
					}
					last := len(nodes) - 1
					nodes[0] = nodes[last]
					nodes = nodes[:last]
					if len(nodes) > 1 {
						siftDownMerge(nodes, 0)
					}
				} else {
					dn := mr.commits[ci].Date
					nodes[0].sec = dn.Unix()
					nodes[0].nsec = int32(dn.Nanosecond())
					siftDownMerge(nodes, 0)
				}
			}
		}
	}
	if cap(cache.repos) < len(rs) {
		cache.repos = make([]allRepoSnap, len(rs))
	} else {
		cache.repos = cache.repos[:len(rs)]
	}
	for i, r := range rs {
		cache.repos[i] = allRepoSnapOf(r, hs[i])
	}
	cache.valid, cache.day, cache.lang, cache.rows, cache.shown = true, day, lang, rows, shown
	return rows, shown
}

// mergeRepo 存每个活跃仓库在 AllHistRowsWithShown 多路归并里的静态元信息与游标下标。
type mergeRepo struct {
	r       *Repo
	h       *History
	commits []git.Commit
	ci      int
	hasOpen bool
	done    bool
}

// mergeNode 是无指针 16 字节堆节点：堆调整零写屏障、纯整数比较（slot 按原仓库顺序递增，与下标同序）。
type mergeNode struct {
	sec  int64
	nsec int32
	slot int32
}

// mergeNodeBetter 比较两个堆节点谁先输出：时间更新的在前，同时间按原仓库下标（slot）小的在前。
func mergeNodeBetter(a, b mergeNode) bool {
	if a.sec != b.sec {
		return a.sec > b.sec
	}
	if a.nsec != b.nsec {
		return a.nsec > b.nsec
	}
	return a.slot < b.slot
}

// siftDownMerge 在无指针大顶堆里用空洞下沉法把第 i 位往下调，减少一半写入次数。
func siftDownMerge(h []mergeNode, i int) {
	n := len(h)
	v := h[i]
	for {
		left := 2*i + 1
		if left >= n {
			break
		}
		best := left
		if right := left + 1; right < n && mergeNodeBetter(h[right], h[left]) {
			best = right
		}
		if !mergeNodeBetter(h[best], v) {
			break
		}
		h[i] = h[best]
		i = best
	}
	h[i] = v
}

// AllHistShown 是"所有仓库"视图里排出来的提交数。
func AllHistShown(rows []AllHistRow) int {
	n := 0
	for _, row := range rows {
		if row.Kind == AllCommit {
			n++
		}
	}
	return n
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

// ToggleAllCommit 是"所有仓库"视图里展开 / 收起一个提交（点标题、回车）：当前仓库切到它的仓库，选中留在这个提交上。
func (hm HistMod) ToggleAllCommit(row AllHistRow) {
	if row.Kind != AllCommit {
		return
	}
	hm.a.UseRepo(row.Repo)
	hm.ToggleCommit(row.Repo, row.CI)
	hm.a.Ws.Hist.AllSel = slices.IndexFunc(hm.AllHistRows(), func(x AllHistRow) bool {
		return x.Kind == AllCommit && x.Repo == row.Repo && x.CI == row.CI
	})
}

// AllHistDone 是每个仓库的历史都读到头了。
func (hm HistMod) AllHistDone() bool {
	return !slices.ContainsFunc(hm.a.Ws.Repos, func(r *Repo) bool { return !r.Plain && r.Err == nil && HistOf(r).Err == nil && !HistOf(r).Done })
}

// LoadMoreAllHistory 是"所有仓库"视图的"再读 200 条"：每个还没读到头的仓库各读一页。
func (hm HistMod) LoadMoreAllHistory() {
	for _, r := range hm.a.Ws.Repos {
		if h := HistOf(r); !r.Plain && r.Err == nil && h.Loaded && h.Err == nil && !h.Done {
			hm.LoadHistory(r, false)
		}
	}
}

// OnAllHistSelected 处理"所有仓库"视图里的点击 / 方向键：有改动的仓库把侧栏切到 Git 栏、滚到它那一段；
// 提交只是选中（点标题、回车才展开 / 收起，界面上接 ToggleCommit）；文件在预览 Diff 标签里显示。
// 点到提交或文件时当前仓库切到它的仓库。
func (hm HistMod) OnAllHistSelected() {
	rows := hm.AllHistRows()
	if hm.a.Ws.Hist.AllSel < 0 || hm.a.Ws.Hist.AllSel >= len(rows) {
		return
	}
	row := rows[hm.a.Ws.Hist.AllSel]
	r := row.Repo
	switch row.Kind {
	case AllDirty:
		hm.edOpen().ShowSidebar(workspace.ModeGit)
		hm.a.JumpRepo(slices.Index(hm.a.Ws.Repos, r))
	case AllCommit:
		hm.a.UseRepo(r)
	case AllFile:
		hm.a.UseRepo(r)
		hm.edOpen().OpenDiff(r, HistOf(r).FileAt(row.CI, row.File), false)
	}
}

// HistMod 是历史模块：右栏的提交历史、本地历史、比较、blame（83 个方法，原来挂在 App 上）。零值不能用：从 App.Hist() 拿。
type HistMod struct{ a *App }

// Hist 是历史模块：右栏的提交历史、本地历史、比较、blame。
func (a *App) Hist() HistMod { return HistMod{a} }

// 历史模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// histEdOpenDeps 是历史模块打开文件、历史版本和 Diff 用的编辑器模块方法。
type histEdOpenDeps interface {
	OpenDiff(r *Repo, ch git.Change, pin bool) *docs.Doc
	OpenPath(abs string) *docs.Doc
	OpenVersion(r *Repo, ch git.Change) *docs.Doc
	ShowSidebar(mode string)
}

func (hm HistMod) edOpen() histEdOpenDeps { return hm.a.Ed() }

// histEdTabsDeps 是历史模块看、重读、关标签和放自己那种标签（本地历史的比较）用的编辑器模块方法。
type histEdTabsDeps interface {
	AllDocs() []*docs.Doc
	CloseDoc(d *docs.Doc)
	CurrentDoc() *docs.Doc
	LiveDocs() []*docs.Doc
	Reload(d *docs.Doc)
	addDoc(d *docs.Doc, pin bool)
	loadDoc(d *docs.Doc)
	reuse(k docs.Key, pin bool) *docs.Doc
}

func (hm HistMod) edTabs() histEdTabsDeps { return hm.a.Ed() }

// histGitDeps 是历史模块用的Git 栏模块方法。
type histGitDeps interface {
	leaveWorktree(wt string) bool
	syncChangeSel()
}

func (hm HistMod) git() histGitDeps { return hm.a.Git() }

// histPaletteDeps 是历史模块用的命令面板模块方法。
type histPaletteDeps interface {
	OpenPalette(prefix string)
}

func (hm HistMod) palette() histPaletteDeps { return hm.a.Palette() }

// histPrefsDeps 是历史模块用的设置模块方法。
type histPrefsDeps interface {
	SettingsChanged()
	keybindingsSaved(d *docs.Doc)
}

func (hm HistMod) prefs() histPrefsDeps { return hm.a.Prefs() }

// histReposDeps 是历史模块用的仓库模块方法。
type histReposDeps interface {
	RefreshRepo(r *Repo, why string)
	readyAsk(r *Repo, step int)
	readyStep(r *Repo, step int, d time.Duration)
}

func (hm HistMod) repos() histReposDeps { return hm.a.Repos() }

// histSearchDeps 是历史模块用的搜索模块方法。
type histSearchDeps interface {
	SearchFilesChanged(r *Repo, dirs []string, full bool)
}

func (hm HistMod) search() histSearchDeps { return hm.a.Search() }

// histTreeDeps 是历史模块用的文件树模块方法。
type histTreeDeps interface {
	excluded(r *Repo, rel string) bool
	openCompareAs(d *docs.Doc, pin bool) *docs.Doc
}

func (hm HistMod) tree() histTreeDeps { return hm.a.Tree() }

// histWinDeps 是历史模块用的窗口模块方法。
type histWinDeps interface {
	ListDo(l ListID, op ListOp, row int)
}

func (hm HistMod) win() histWinDeps { return hm.a.Win() }
