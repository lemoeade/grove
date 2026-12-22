package langclient

import (
	"cmp"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
)

// 这个文件是工作区符号（⌘T，面板的 "#"）：所有仓库里大纲认的文件的符号放进一个索引，按符号名模糊匹配。
// 第一次用时建：主线程从 Files.Paths 里挑出语言认的文件，后台 symWorkers 个 worker 读盘、解析，
// 每 symFlush 交回主线程并进来一次（面板跟着重算，提示里报进度）；之后 watch 报的目录标脏、文件列表整个换了的，
// 下次用时只重新 stat 脏的和新加的、版本（docs.DiskKey）变了才重新解析。开着的文件用标签的大纲（改了没存的也算）。
// 不常驻监听、不存盘；每个窗口一份。

const (
	maxSymbolItems = 200 // 列表最多列几条
	maxRecentSyms  = 10  // 记住最近跳过的几个符号（空查询时列出来）
	maxSymDetail   = 160 // 符号的小字（签名）最多记多少字节
	maxSymDirty    = 256 // 一个仓库标脏的目录多过这么多就当整个仓库都脏了
	symFlush       = 100 * time.Millisecond
)

// symSoughtMax 是 unname 在名字 → 文件的表里至少找过多少项才把表扔掉重建（另加索引里符号数的 16 倍）：
// 小索引、零星的增减到不了，表一直跟着改。
const symSoughtMax = 1 << 16

// symEntry 是索引里的一个符号：名字和小字是从文件内容里打包进每文件一块连续字符串的（不钉住整份文件，也少建堆对象）。
type symEntry struct {
	Name, Detail string
	Line         int32
	Kind         outline.Kind
}

// symFile 是索引里的一个文件：读的那一版、语言（langFamily）和它的符号。
type symFile struct {
	r    *repo.Repo
	rel  string
	lang string
	key  docs.DiskKey
	syms []symEntry
}

// symDirty 是一个仓库里 watch 报过变化、下次用时要重新 stat 的地方。
type symDirty struct {
	full bool
	dirs []string
}

func (d *symDirty) covers(rel string) bool {
	return d != nil && (d.full || slices.ContainsFunc(d.dirs, func(dir string) bool { return files.Under(rel, dir) }))
}

// symIndex 是工作区符号的索引（App.syms）。
type symIndex struct {
	files  map[string]*symFile     // 磁盘路径 → 文件
	paths  map[*repo.Repo][]string // 每个仓库上次对照过的 Files.Paths（整个换掉了才要再对照）
	dirty  map[*repo.Repo]*symDirty
	count  int // 符号总数
	capped bool
	byName map[string][]string // 声明的名字 → 有它的文件（defFiles 第一次用时建，之后跟着索引里的文件增减：name / unname）
	sought int                 // byName 建好之后 unname 在它的清单里找过多少项（见 unname）

	building    bool
	stop        *atomic.Bool
	full        *atomic.Bool // 这一轮封顶了：后台不再读新文件（已经在索引里的照样更新）
	done, total int          // 这一轮读了几个、一共要读几个

	ver    int    // 变了就加一，面板据此重算
	recent []Item // 最近跳过的符号，最新的在前
}

// symJob 是后台要读的一个文件；old 是索引里那一版（新加的为零值）。
type symJob struct {
	r        *repo.Repo
	rel, abs string
	old      docs.DiskKey
	known    bool // 已经在索引里：封顶了也照样更新
}

// symResult 是读完一个文件：same 是版本没变，gone 是没了、太大、读不了、是二进制。
type symResult struct {
	symJob
	key        docs.DiskKey
	syms       []symEntry
	same, gone bool
}

// symWorkers 是后台几个 worker 读盘、解析：一半的核，至少一个。
func symWorkers() int { return max(1, runtime.GOMAXPROCS(0)/2) }

func (ix *symIndex) drop(abs string) {
	if f := ix.files[abs]; f != nil {
		ix.count -= len(f.syms)
		delete(ix.files, abs)
		ix.unname(abs, f.syms)
	}
}

// name 把文件 abs 声明的名字记进 byName，unname 拿掉：索引里的文件一个个增减时 byName 跟着改，不整个扔掉。
// 以前每并进来一批（建索引时每 100ms 一批）就扔掉，下一次悬停在主线程上把所有文件的所有符号重走一遍。
// byName 还没建过（nil）时什么都不做：defFiles 第一次用时照索引整个建。
func (ix *symIndex) name(abs string, syms []symEntry) {
	if ix.byName == nil {
		return
	}
	for _, s := range syms {
		l := ix.byName[s.Name]
		if !isDefKind(s.Kind) || len(l) > 0 && l[len(l)-1] == abs { // 一个文件里同名的只记一次（一个文件的是连着加的）
			continue
		}
		ix.byName[s.Name] = append(l, abs)
	}
}

func (ix *symIndex) unname(abs string, syms []symEntry) {
	if ix.byName == nil {
		return
	}
	for _, s := range syms {
		l := ix.byName[s.Name]
		// 很多文件都声明的名字（__init__、main、toString）的清单有文件数那么长：一个仓库的文件一起拿掉、重读时每个文件都把它
		// 找一遍是文件数的平方，两万个文件要卡主线程一两秒。找过的项数比整个重建一遍还费事了就扔掉，defFiles 下次用时照索引建。
		if ix.sought += len(l); ix.sought > symSoughtMax+16*ix.count {
			ix.byName = nil
			return
		}
		i := slices.Index(l, abs)
		if i < 0 { // 不算定义的，或同名的第二个（第一个已经拿掉了）
			continue
		}
		if len(l) == 1 {
			delete(ix.byName, s.Name)
			continue
		}
		l[i] = l[len(l)-1] // 顺序不要紧：definitions 自己排
		ix.byName[s.Name] = l[:len(l)-1]
	}
}

// defFiles 是索引里声明了名字 word 的文件（磁盘路径）：按名字查，不用每次悬停、跳到定义都把整个索引比一遍。
func (ix *symIndex) defFiles(word string) []string {
	if ix.byName == nil {
		ix.byName, ix.sought = map[string][]string{}, 0
		for abs, f := range ix.files {
			ix.name(abs, f.syms)
		}
	}
	return ix.byName[word]
}

// SymbolFilesChanged 是 watch 报仓库 r 里 dirs 下面（full：说不清哪里）的文件变了、或在应用里保存了：
// 索引建过的话记下来，下次用 "#" 时重新 stat 那些文件；面板正开着 "#" 就马上重算。
func (lm Mod) SymbolFilesChanged(r *repo.Repo, dirs []string, full bool) {
	ix := &lm.st().syms
	if _, ok := ix.paths[r]; !ok {
		return
	}
	if ix.dirty == nil {
		ix.dirty = map[*repo.Repo]*symDirty{}
	}
	d := ix.dirty[r]
	if d == nil {
		d = &symDirty{}
		ix.dirty[r] = d
	}
	if !d.full {
		d.full = full || len(d.dirs)+len(dirs) > maxSymDirty
		d.dirs = append(d.dirs, dirs...)
	}
	if d.full {
		d.dirs = nil
	}
	lm.h.SymbolsChanged()
}

// samePaths 是同一个 Files.Paths（文件列表只整个换掉、不改里面的，所以看底层数组就行）。
func samePaths(x, y []string) bool {
	return len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
}

// refreshSymbols 在算 "#" 的列表时调：没在建的话，把文件列表换了的、标脏的仓库里要读的文件交给后台。
// 文件列表还没读好的仓库先跳过（读好了面板会重算，再调到这里）。
func (lm Mod) refreshSymbols() {
	ix := &lm.st().syms
	if ix.building {
		return
	}
	if ix.files == nil {
		ix.files, ix.paths = map[string]*symFile{}, map[*repo.Repo][]string{}
	}
	live := map[*repo.Repo]bool{}
	for _, r := range lm.h.Repos() {
		live[r] = true
	}
	for abs, f := range ix.files {
		if !live[f.r] {
			ix.drop(abs)
		}
	}
	for r := range ix.paths {
		if !live[r] {
			delete(ix.paths, r)
			delete(ix.dirty, r)
		}
	}
	// 封顶后删掉了文件、移除了仓库，符号少到九成以下：解封，所有仓库重新对照一遍，把没加的新文件补上
	// （留一成，免得补满了又封、每次刷新都重读一遍新文件）
	if ix.capped && ix.count < lm.h.Env().MaxIndexSymbols*9/10 {
		ix.capped = false
		clear(ix.paths)
	}
	var jobs []symJob
	for _, r := range lm.h.Repos() {
		if lm.h.Files(r).Loaded {
			jobs = append(jobs, ix.stale(r, lm.h.Files(r).Paths)...)
		}
	}
	if len(jobs) == 0 {
		return
	}
	ix.building, ix.stop, ix.full, ix.done, ix.total = true, new(atomic.Bool), new(atomic.Bool), 0, len(jobs)
	lm.readSymbolFiles(jobs, ix.stop, ix.full)
}

// readSymbolFiles 在后台几个 worker 一起读 jobs，读到一批就回主线程并进索引；stop 置上就停，full 置上就不再读新文件。
func (lm Mod) readSymbolFiles(jobs []symJob, stop, full *atomic.Bool) {
	// 挂在工作区上：换了工作区、关了窗口（Close）worker 读完手上那个就停，不接着把没人要的工作区读完
	// （那时新工作区可能也在建自己的索引），也不再往主线程交
	ws, read := lm.h.Scope(), lm.h.Env().readSymbols
	up := ws.Up
	// 不用 core.Go：读到一批就回主线程并进去一批，回好几次
	core.Spawn(func() {
		out := make(chan symResult, 64)
		var next atomic.Int64
		var wg sync.WaitGroup
		for range min(symWorkers(), len(jobs)) {
			wg.Add(1)
			core.Spawn(func() { // 结果交给下面汇总，不回主线程
				defer wg.Done()
				for !stop.Load() && ws.Alive() {
					i := int(next.Add(1)) - 1
					if i >= len(jobs) {
						return
					}
					if !jobs[i].known && full.Load() {
						out <- symResult{symJob: jobs[i], same: true} // 封顶了：新文件不读
						continue
					}
					out <- read(jobs[i])
				}
			})
		}
		core.Spawn(func() { wg.Wait(); close(out) })
		var batch []symResult
		last := time.Now()
		for res := range out {
			batch = append(batch, res)
			if time.Since(last) >= symFlush && ws.Alive() {
				b := batch
				batch, last = nil, time.Now()
				up(func() { lm.mergeSymbols(b, stop, false) })
			}
		}
		if ws.Alive() { // 取消了的不交：那份索引跟着工作区一起不要了
			up(func() { lm.mergeSymbols(batch, stop, true) })
		}
	})
}

// stale 是仓库 r 里要（重）读的文件：索引里没有的，和报过变化的；paths 里没有了的从索引里拿掉。
func (ix *symIndex) stale(r *repo.Repo, paths []string) []symJob {
	old, seen := ix.paths[r]
	dirty := ix.dirty[r]
	if seen && samePaths(old, paths) && dirty == nil {
		return nil
	}
	var jobs []symJob
	want := make(map[string]bool, len(paths))
	for _, rel := range paths {
		if !outline.Supported(rel) {
			continue
		}
		abs := filepath.Join(r.Root, filepath.FromSlash(rel))
		want[abs] = true
		j := symJob{r: r, rel: rel, abs: abs}
		switch f := ix.files[abs]; {
		case f == nil && ix.capped:
			continue // 封顶了：新文件不加
		case f != nil && !dirty.covers(rel):
			continue // 没报过变化
		case f != nil:
			j.old, j.known = f.key, true
		}
		jobs = append(jobs, j)
	}
	for abs, f := range ix.files {
		if f.r == r && !want[abs] {
			ix.drop(abs)
		}
	}
	ix.paths[r] = paths
	delete(ix.dirty, r)
	return jobs
}

// readSymbols 在后台读一个文件的符号：版本和索引里的一样就不读。
func readSymbols(j symJob) symResult {
	res := symResult{symJob: j}
	key, ok := docs.StatOutline(j.abs)
	if !ok {
		res.gone = true
		return res
	}
	res.key = key
	if res.key == j.old {
		res.same = true
		return res
	}
	t := docs.ReadOutline(j.abs, j.rel)
	if t == nil {
		res.gone = true
		return res
	}
	res.syms = symEntries(t.Flat)
	return res
}

// symEntries 把摊平的大纲拷成索引里的符号。一个文件的名字和小字拷进同一个字符串：不拷的话整个文件的文字都留在内存里，
// 一个个拷几十万个符号要多占十几 MB。
func symEntries(flat []outline.Flat) []symEntry {
	var b strings.Builder
	for _, f := range flat {
		b.WriteString(f.Name)
		b.WriteString(search.Clip(f.Detail, maxSymDetail))
	}
	rest := b.String()
	cut := func(n int) string {
		s := rest[:n]
		rest = rest[n:]
		return s
	}
	out := make([]symEntry, len(flat))
	for i, f := range flat {
		out[i] = symEntry{Name: cut(len(f.Name)), Detail: cut(len(search.Clip(f.Detail, maxSymDetail))), Kind: f.Kind, Line: int32(f.Line)}
	}
	return out
}

// mergeSymbols 把后台读好的一批并进索引（主线程）；符号到了 Env.MaxIndexSymbols 就不再加新文件（叫后台别读了），
// 已经在索引里的文件照样换成新读的：不然改过的文件的定义、悬停一直指着旧的行。这样总数可以略超上限。
func (lm Mod) mergeSymbols(rs []symResult, stop *atomic.Bool, last bool) {
	ix := &lm.st().syms
	if ix.stop != stop {
		return
	}
	for _, res := range rs {
		ix.done++
		switch {
		case res.same:
			continue
		case res.gone:
			ix.drop(res.abs)
			continue
		}
		old := ix.files[res.abs]
		n := len(res.syms)
		if old != nil {
			n -= len(old.syms)
		}
		if old == nil && ix.count+n > lm.h.Env().MaxIndexSymbols {
			ix.capped = true
			ix.full.Store(true)
			continue
		}
		if old != nil {
			ix.unname(res.abs, old.syms)
		}
		ix.files[res.abs] = &symFile{r: res.r, rel: res.rel, lang: langFamily(res.rel), key: res.key, syms: res.syms}
		ix.count += n
		ix.name(res.abs, res.syms)
	}
	if last {
		ix.building, ix.stop, ix.full = false, nil, nil
	}
	ix.ver++
	if last {
		lm.defIndexed() // 跳到定义等着索引的，接着找
	}
}

// WorkspaceSymbolItems 是 "#"：所有仓库里名字模糊匹配 q 的符号，分高的、路径短的、名字短的靠前，最多 maxSymbolItems 条；
// q 为空时列最近跳过的符号。
func (lm Mod) WorkspaceSymbolItems(q string) ([]Item, string) {
	lm.refreshSymbols()
	ix := &lm.st().syms
	progress := func(note string) string {
		switch {
		case ix.building:
			return i18n.Tf("正在建索引 %d / %d…", ix.done, ix.total)
		case ix.capped:
			return i18n.Tf("索引太大，只建了前 %d 个文件", len(ix.files))
		}
		return note
	}
	pat := fuzzy.New(q)
	if pat.Empty() {
		var items []Item
		for _, it := range ix.recent {
			if lm.h.RepoFor(it.Repo.Root) == it.Repo {
				items = append(items, it)
			}
		}
		return items, progress(i18n.T("敲符号名在所有仓库里找；名字@符号 只找一个文件"))
	}
	best, total := lm.matchSymbols(pat)
	note := ""
	switch {
	case total == 0:
		note = i18n.T("没有匹配的符号")
	case total > maxSymbolItems:
		note = i18n.Tf("%d 个符号匹配，只列最好的 %d 个", total, maxSymbolItems)
	}
	items := make([]Item, len(best))
	for i, h := range best {
		_, hits, _ := pat.MatchPath(h.s.Name, 0)
		items[i] = Item{Kind: ItemSymbol, Text: h.s.Name, Hits: hits, Detail: h.s.Detail, Sym: h.s.Kind,
			Loc: repo.Path(lm.h.Repos(), h.r.Name, h.rel) + ":" + strconv.Itoa(int(h.s.Line)+1), Repo: h.r, Path: h.rel, Jump: docs.Jump{Line: int(h.s.Line)}}
	}
	return lm.lspWorkspaceMerge(q, items, progress(note)) // 语言服务器的接在后面（lspsym.go）
}

// matchSymbols 在开着的文件和索引里找 pat，返回最好的 maxSymbolItems 个（排好序），一共匹配上 total 个。
func (lm Mod) matchSymbols(pat fuzzy.Pattern) (best []symHit, total int) {
	ix := &lm.st().syms
	add := func(r *repo.Repo, rel string, e symEntry) {
		sc, ok := pat.ScorePath(e.Name, 0)
		if !ok {
			return
		}
		total++
		h := symHit{r: r, rel: rel, s: e, score: sc}
		if len(best) == maxSymbolItems && h.cmp(best[len(best)-1]) >= 0 {
			return // 几十万个符号匹配上大半时不用全排
		}
		i, _ := slices.BinarySearchFunc(best, h, symHit.cmp)
		best = slices.Insert(best, i, h)
		best = best[:min(len(best), maxSymbolItems)]
	}
	// 开着的文件用标签的大纲
	open := map[string]bool{}
	for _, d := range lm.h.AllDocs() {
		if !d.IsFile() || d.Buf == nil || open[d.Abs] || !outline.Supported(d.Name()) {
			continue
		}
		r, rel := lm.h.RepoOfPath(d.Abs)
		if r == nil {
			continue
		}
		open[d.Abs] = true
		tree := d.Outline()
		if tree == nil {
			continue
		}
		for _, f := range tree.Flat {
			add(r, rel, symEntry{Name: f.Name, Detail: f.Detail, Kind: f.Kind, Line: int32(f.Line)})
		}
	}
	live := map[*repo.Repo]bool{}
	for _, r := range lm.h.Repos() {
		live[r] = true
	}
	for abs, f := range ix.files {
		if open[abs] || !live[f.r] {
			continue
		}
		for _, e := range f.syms {
			add(f.r, f.rel, e)
		}
	}
	return best, total
}

// symHit 是 "#" 匹配上的一个符号。
type symHit struct {
	r     *repo.Repo
	rel   string
	s     symEntry
	score int
}

// cmp 排先后：分高的、仓库/路径短的、名字短的靠前，再按仓库、路径、行号。
func (x symHit) cmp(y symHit) int {
	if x.score != y.score {
		return y.score - x.score
	}
	return cmp.Or(len(x.r.Name)+len(x.rel)-len(y.r.Name)-len(y.rel), len(x.s.Name)-len(y.s.Name),
		strings.Compare(x.r.Name, y.r.Name), strings.Compare(x.rel, y.rel), int(x.s.Line-y.s.Line))
}

// NoteSymbol 把刚跳过去的工作区符号记到最近跳过的最前面（只在内存里）。
func (lm Mod) NoteSymbol(it Item) {
	ix := &lm.st().syms
	it.Hits = nil
	ix.recent = slices.DeleteFunc(ix.recent, func(o Item) bool {
		return o.Repo == it.Repo && o.Path == it.Path && o.Jump == it.Jump && o.Text == it.Text
	})
	ix.recent = slices.Insert(ix.recent, 0, it)
	ix.recent = ix.recent[:min(len(ix.recent), maxRecentSyms)]
	ix.ver++
}
