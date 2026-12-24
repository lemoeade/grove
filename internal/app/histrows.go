package app

import (
	"slices"
	"time"
	"unsafe"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是右栏历史三种列表的行："当前仓库"、"所有仓库"和一个文件的本地历史（路径模式）。三种都是几串按时间排好的东西
// （一个仓库读到的提交、一个文件的本地历史）合成一列（mergeHist），上面可以有"未提交的改动"和比较段。
//
// 一行就是它的身份（HistKey：哪个仓库、哪个提交、哪个文件），不是第几行：选中、滚到哪都按身份记，刷新后上面多出几个提交、
// 展开收起、换了筛选，选着的还是原来那一行，不用跟着改行号。

// HistKind 是历史列表里一行是什么。
type HistKind uint8

const (
	HistCommit      HistKind = iota + 1 // 一个提交
	HistFile                            // 展开的提交改的一个文件
	HistDay                             // 日期段头（列表的 Header，选不中，滚动时钉在顶上）：Hash 或 T 是下面第一行的
	HistDirty                           // 未提交的改动（"所有仓库"里一个有改动的仓库一行）
	HistCompare                         // 比较段的标题
	HistCompareFile                     // 比较的两个提交之间改了的一个文件
	HistLocal                           // 一条本地历史
	HistTail                            // 列表最后的一行灰字：正在读更早的提交，或还没有提交。Hash 是上面最后一个提交（提交图的线接着它）
)

// HistKey 是历史列表的一行；零值是没有。
type HistKey struct {
	Kind       HistKind
	Repo       *Repo  // 路径模式的本地历史没有
	Hash, Path string // 比较段的 Hash 是两头的哈希（Compare.id）
	T          int64  // 本地历史的哪一条（history.Entry.T）
}

// histSource 是一串按时间从新到旧的行：一个仓库读到的提交，或一个文件的本地历史。
type histSource struct {
	repo  *Repo
	cs    []git.Commit
	local []history.Entry // 旧的在前，从后面取
	more  bool            // 后面还有没读到的：取完了要停下等它，不然比它们早的先排上去，顺序就错了
}

// top 是下一行和它的时间，取完了是 false。
func (s *histSource) top() (k HistKey, at time.Time, ok bool) {
	switch n := len(s.local); {
	case len(s.cs) > 0:
		return HistKey{Kind: HistCommit, Repo: s.repo, Hash: s.cs[0].Hash}, s.cs[0].Date, true
	case n > 0:
		return HistKey{Kind: HistLocal, Repo: s.repo, T: s.local[n-1].T}, s.local[n-1].Time(), true
	}
	return HistKey{}, time.Time{}, false
}

func (s *histSource) pop() {
	if len(s.cs) > 0 {
		s.cs = s.cs[1:]
	} else {
		s.local = s.local[:len(s.local)-1]
	}
}

// mergeHist 把 srcs 按时间合并接到 rows 后面：每一串自己的顺序不变，同一时刻的前面的串在前；换一个日期段（Bucket）先是段头，
// 展开的提交后面跟着它的文件。
func mergeHist(rows []HistKey, now time.Time, srcs ...*histSource) []HistKey {
	bc, prev := newBucketClock(now), -1
	for {
		var from *histSource
		var next HistKey
		var at time.Time
		for _, s := range srcs {
			switch k, t, ok := s.top(); {
			case !ok && s.more:
				return rows
			case ok && (from == nil || t.After(at)):
				from, next, at = s, k, t
			}
		}
		if from == nil {
			return rows
		}
		from.pop()
		if b := bc.bucket(at); b != prev {
			day := next
			day.Kind = HistDay
			rows, prev = append(rows, day), b
		}
		rows = append(rows, next)
		if next.Kind == HistCommit {
			fs, _ := HistOf(next.Repo).ShownFiles(next.Hash)
			for i := range fs {
				rows = append(rows, HistKey{Kind: HistFile, Repo: next.Repo, Hash: next.Hash, Path: fs[i].Path})
			}
		}
	}
}

// SameDay 是两个时刻在本地时区是同一天。
func SameDay(x, y time.Time) bool {
	x, y = x.Local(), y.Local()
	return x.YearDay() == y.YearDay() && x.Year() == y.Year()
}

// Bucket 是历史里 d 落在哪个日期段（离 now 越远数越大）：0 今天、1 昨天、2 本周（从周一算）、3 上周、4 本月，
// 再早的一个月一段（10 + 隔了几个月）。start 是这一段的开头（段头的字用）。
func Bucket(d, now time.Time) (n int, start time.Time) {
	bc := newBucketClock(now)
	if n = bc.bucket(d); n < len(bc.starts) {
		return n, bc.starts[n]
	}
	d = d.Local()
	return n, time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.Local)
}

// bucketClock 是某一刻的各日期段的开头，列几万条提交时不用每条都从 now 算一遍；bucket 是 Bucket 的段号。
type bucketClock struct {
	now    time.Time
	starts [5]time.Time // 今天、昨天、本周、上周、本月
}

func newBucketClock(now time.Time) bucketClock {
	now = now.Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	week := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7)) // 这周一
	return bucketClock{now, [...]time.Time{
		today, today.AddDate(0, 0, -1), week, week.AddDate(0, 0, -7),
		time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local),
	}}
}

func (bc bucketClock) bucket(d time.Time) int {
	for n, start := range bc.starts {
		if !d.Before(start) {
			return n
		}
	}
	d = d.Local()
	return 10 + (bc.now.Year()*12 + int(bc.now.Month())) - (d.Year()*12 + int(d.Month()))
}

// dayDeps 是日期段头由哪些东西定：本地的今天和时区（过了半夜、换了时区要重排）。
func dayDeps(now time.Time) []any {
	_, off := now.Local().Zone()
	return []any{now.Local().Format(time.DateOnly), off}
}

// histDeps 是仓库 r 的历史列出哪些提交、展开着哪些文件由哪些东西定。
func histDeps(r *Repo) []any {
	h := HistOf(r)
	deps := []any{r, h.Loaded, h.Done, h.Err != nil, unsafe.SliceData(h.Commits), len(h.Commits), h.Exp.rev}
	if n := len(h.Commits); n > 0 {
		deps = append(deps, h.Commits[0].Hash, h.Commits[n-1].Hash)
	}
	return deps
}

// uncommittedRow 是"当前仓库"第一行要不要"未提交的改动"。它数的是整个工作区，所以只在看整段历史时有：搜索、只看 agent、
// 一个文件的、一个标签的历史没有；这个仓库自己的历史、工作区干净时也没有。
func uncommittedRow(r *Repo) bool {
	h := HistOf(r)
	if h.src.narrowed() || h.At.Kind == RefTag {
		return false
	}
	return !r.Loaded || r.Err != nil || r.Status.Count > 0 || h.At.Kind == RefWorktree
}

// allDirty 是"所有仓库"视图里有没有仓库 r 的"未提交的改动"；筛过的历史没有，同 uncommittedRow。
func allDirty(r *Repo) bool {
	return r.Loaded && r.Err == nil && r.Status.Count > 0 && !HistOf(r).src.narrowed()
}

// HistRows 是"当前仓库"的历史列表现在的行。没变时给的是同一片，调用的人不能改它。
func HistRows(r *Repo) []HistKey {
	h, now := HistOf(r), time.Now()
	deps := append(dayDeps(now), uncommittedRow(r), h.Compare, unsafe.SliceData(h.Local), len(h.Local))
	if cp := h.Compare; cp != nil {
		deps = append(deps, cp.Open, len(cp.Files))
	}
	return h.rowsCache.get(append(deps, histDeps(r)...), func() []HistKey {
		rows := make([]HistKey, 0, 2+len(h.Commits))
		if uncommittedRow(r) {
			rows = append(rows, HistKey{Kind: HistDirty, Repo: r})
		}
		if cp := h.Compare; cp != nil {
			rows = append(rows, cp.row(r))
			if cp.Open {
				for i := range cp.Files {
					rows = append(rows, HistKey{Kind: HistCompareFile, Repo: r, Hash: cp.id(), Path: cp.Files[i].Path})
				}
			}
		}
		// 本地历史插在比它早的提交前面；提交还没读完时，比读到的最后一个还早的先不列。一个提交都没有就全列
		rows = mergeHist(rows, now, &histSource{repo: r, cs: h.Commits, more: !h.Done && len(h.Commits) > 0}, &histSource{repo: r, local: h.Local})
		tail := HistKey{Kind: HistTail, Repo: r}
		if n := len(h.Commits); n > 0 {
			tail.Hash = h.Commits[n-1].Hash
		}
		if !h.Done || len(h.Commits) == 0 && len(rows) > 0 { // 只有"未提交的改动"、比较段时也说一声下面为什么没有提交
			rows = append(rows, tail)
		}
		return rows
	})
}

// AllHistRows 是"所有仓库"视图现在的行：先是有未提交改动的仓库各一行，再是各仓库读到的提交按时间合并。有仓库读到的那页
// 用完了、后面还有没读的，就停在那里，等 LoadMoreAllHistory 读了下一页再接着排。没变时给的是同一片，调用的人不能改它。
func (hm HistMod) AllHistRows() []HistKey {
	now := time.Now()
	deps := dayDeps(now)
	for _, r := range hm.a.Ws.Repos {
		deps = append(deps, r.Err != nil, r.Plain, allDirty(r))
		deps = append(deps, histDeps(r)...)
	}
	return hm.st().allCache.get(deps, func() []HistKey {
		var rows []HistKey
		for _, r := range hm.a.Ws.Repos {
			if allDirty(r) {
				rows = append(rows, HistKey{Kind: HistDirty, Repo: r})
			}
		}
		dirty := len(rows)
		var srcs []*histSource
		for r := range hm.allHistRepos() {
			h := HistOf(r)
			srcs = append(srcs, &histSource{repo: r, cs: h.Commits, more: !h.Loaded || !h.Done})
		}
		rows = mergeHist(rows, now, srcs...)
		if hm.AllHistMore() || dirty > 0 && len(rows) == dirty && hm.AllHistDone() {
			rows = append(rows, HistKey{Kind: HistTail})
		}
		return rows
	})
}

// LocalRows 是路径模式（LocalPath 一个文件的本地历史）的行，最后一行写一共几条。没变时给的是同一片，调用的人不能改它。
func (hm HistMod) LocalRows() []HistKey {
	st, now := hm.st(), time.Now()
	deps := append(dayDeps(now), unsafe.SliceData(st.Local), len(st.Local))
	return st.localCache.get(deps, func() []HistKey {
		return append(mergeHist(nil, now, &histSource{local: st.Local}), HistKey{Kind: HistTail})
	})
}

// AllHistShown 是"所有仓库"视图里排出来的提交数。
func AllHistShown(rows []HistKey) int {
	n := 0
	for _, k := range rows {
		if k.Kind == HistCommit {
			n++
		}
	}
	return n
}

// LocalPass 是时刻 t 的一条本地历史在圆点模式下要不要一条竖线穿过去：它夹在中间的那两个提交连着（DotLink）。
func (h *History) LocalPass(t time.Time) bool {
	i := slices.IndexFunc(h.Commits, func(c git.Commit) bool { return t.After(c.Date) })
	return i > 0 && DotLink(h.Commits[i-1], h.Commits[i])
}

// IndexOf 是提交 hash 在 Commits 里的下标，没读到是 -1。从上次找到的地方往两头找：列表里挨着的几行要的也挨着。
func (h *History) IndexOf(hash string) int {
	n := len(h.Commits)
	if hash == "" || n == 0 {
		return -1
	}
	from := min(h.near, n-1)
	for d := 0; from+d < n || from-d >= 0; d++ {
		for _, i := range [...]int{from + d, from - d} {
			if i >= 0 && i < n && h.Commits[i].Hash == hash {
				h.near = i
				return i
			}
		}
	}
	return -1
}

// selRef 是列表 l 选着的行：ListHistory 是仓库 r 的，别的不看 r。选着的行现在不一定列着（换了筛选、收起了工作区的改动），
// 用的时候都按"还在不在"看；又列出来时还选着它。
func (hm HistMod) selRef(l ListID, r *Repo) *HistKey {
	switch l {
	case ListAllHist:
		return &hm.st().AllSel
	case ListLocal:
		return &hm.st().LocalSel
	}
	return &HistOf(r).Sel
}

// Picked 是列表 l（ListHistory、ListAllHist、ListLocal）选着的行，零值是没选。
func (hm HistMod) Picked(l ListID, r *Repo) HistKey { return *hm.selRef(l, r) }

// Pick 处理历史列表里的点击 / 方向键：选中 k。"未提交的改动"把侧栏切到 Git 栏、滚到那个仓库那一段；文件、本地历史在主区的
// 预览 Diff 标签里显示。提交和比较段的标题只是选中（点标题、回车才展开 / 收起，界面上接 ToggleRow；方向键走过它们不动）。
// "所有仓库"里点到提交或文件时，当前仓库切到它的仓库。
func (hm HistMod) Pick(l ListID, r *Repo, k HistKey) {
	*hm.selRef(l, r) = k
	if l == ListAllHist && (k.Kind == HistCommit || k.Kind == HistFile) {
		hm.a.UseRepo(k.Repo)
	}
	if k.Kind == HistDirty {
		hm.a.Ed().ShowSidebar(workspace.ModeGit)
		hm.a.JumpRepo(slices.Index(hm.a.Ws.Repos, k.Repo))
		return
	}
	hm.OpenRow(k, false)
}

// OpenRow 在主区打开行 k 的比较（文件、本地历史；别的行什么也不做），pin 是固定标签。
func (hm HistMod) OpenRow(k HistKey, pin bool) {
	switch k.Kind {
	case HistFile, HistCompareFile:
		if ch, ok := hm.RowChange(k); ok {
			hm.a.Ed().OpenDiff(k.Repo, ch, pin)
		}
	case HistLocal:
		if e, ok := hm.RowLocal(k); ok {
			hm.OpenLocalCompare(hm.LocalAbs(k.Repo), e, pin)
		}
	}
}

// ToggleRow 展开 / 收起行 k（提交、比较段的标题；别的行什么也不做）。
func (hm HistMod) ToggleRow(k HistKey) {
	switch k.Kind {
	case HistCommit:
		hm.a.UseRepo(k.Repo)
		hm.ToggleCommit(k.Repo, k.Hash)
	case HistCompare:
		hm.ToggleCompare(k.Repo)
	}
}

// RowFiles 是文件行 k 所在的提交（比较段）的那些文件，不在了为空。
func (hm HistMod) RowFiles(k HistKey) []git.Change {
	h := HistOf(k.Repo)
	switch cp := h.Compare; {
	case k.Kind == HistFile:
		fs, _ := h.FilesOf(k.Hash)
		return fs
	case k.Kind == HistCompareFile && cp != nil && cp.id() == k.Hash:
		return cp.Files
	}
	return nil
}

// RowChange 是文件行 k 的那个文件；不在了是 false。
func (hm HistMod) RowChange(k HistKey) (git.Change, bool) {
	fs := hm.RowFiles(k)
	if i := slices.IndexFunc(fs, func(ch git.Change) bool { return ch.Path == k.Path }); i >= 0 {
		return fs[i], true
	}
	return git.Change{}, false
}

// RowLocal 是行 k（一条本地历史，或它打头的日期段头）的条目；不在了是 false。
func (hm HistMod) RowLocal(k HistKey) (history.Entry, bool) {
	es := hm.st().Local
	if k.Repo != nil {
		es = HistOf(k.Repo).Local
	}
	if i := slices.IndexFunc(es, func(e history.Entry) bool { return e.T == k.T }); i >= 0 {
		return es[i], true
	}
	return history.Entry{}, false
}

// moveSel 是 r 的历史收起了几行：选着其中一行（gone）的退到 to。两种视图选着的都看，在哪种里收的都一样。
func (hm HistMod) moveSel(r *Repo, to HistKey, gone func(k HistKey) bool) {
	for _, sel := range [...]*HistKey{&HistOf(r).Sel, &hm.st().AllSel} {
		if sel.Repo == r && gone(*sel) {
			*sel = to
		}
	}
}

// followStep 在换到同一个提交（比较的两个提交）的另一个文件以后跟上：历史里选着 r 的 from 那一行时改选 to 的，滚出来。
func (hm HistMod) followStep(r *Repo, from, to git.Change) {
	l := ListHistory
	if hm.All() {
		l = ListAllHist
	}
	sel := hm.selRef(l, r)
	if sel.Repo != r || sel.Path != from.Path {
		return
	}
	if ch, ok := hm.RowChange(*sel); !ok || ch.Commit != from.Commit || ch.Parent != from.Parent { // 选着的是别处的同名文件
		return
	}
	sel.Path = to.Path
	k := *sel
	rows := func() []HistKey { return HistRows(r) }
	if l == ListAllHist {
		rows = hm.AllHistRows
	}
	hm.a.Win().ListDoAt(l, ScrollIntoView, func() int { return slices.Index(rows(), k) })
}

// dropRepo 在仓库 r 移出工作区时放掉选着的它的行。
func (hm HistMod) dropRepo(r *Repo) {
	if st := hm.st(); st.AllSel.Repo == r {
		st.AllSel = HistKey{}
	}
}

// scrollTo 请求列表把行 k 滚出来；到时候没有这一行就不滚。
func (hm HistMod) scrollTo(r *Repo, k HistKey, op ListOp) {
	hm.a.Win().ListDoAt(ListHistory, op, func() int { return slices.Index(HistRows(r), k) })
}
