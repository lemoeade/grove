package app

import (
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是工作区符号（⌘T，面板的 "#"）：所有仓库里大纲认的文件的符号放进一个索引，按符号名模糊匹配。
// 第一次用时建：主线程从 Files.Paths 里挑出语言认的文件，后台 symWorkers 个 worker 读盘、解析，
// 每 symFlush 交回主线程并进来一次（面板跟着重算，提示里报进度）；之后 watch 报的目录标脏、文件列表整个换了的，
// 下次用时只重新 stat 脏的和新加的、版本（olKey）变了才重新解析。开着的文件用标签的大纲（改了没存的也算）。
// 不常驻监听、不存盘；每个窗口一份。

const (
	maxSymbolItems = 200 // 列表最多列几条
	maxRecentSyms  = 10  // 记住最近跳过的几个符号（空查询时列出来）
	maxSymDetail   = 160 // 符号的小字（签名）最多记多少字节
	maxSymDirty    = 256 // 一个仓库标脏的目录多过这么多就当整个仓库都脏了
	symFlush       = 100 * time.Millisecond
)

// symEntry 是索引里的一个符号：名字和小字是从文件内容里打包进每文件一块连续字符串的（不钉住整份文件，也少建堆对象）。
type symEntry struct {
	Name, Detail string
	Line         int32
	Kind         uint8
}

// symFile 是索引里的一个文件：读的那一版、缓存的语言族和它的符号。
type symFile struct {
	r    *Repo
	rel  string
	lang string // 缓存 langFamily(rel)，避免按词补全每次敲键重算
	key  olKey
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
	files  map[string]*symFile // 磁盘路径 → 文件
	paths  map[*Repo][]string  // 每个仓库上次对照过的 Files.Paths（整个换掉了才要再对照）
	dirty  map[*Repo]*symDirty
	count  int // 符号总数
	capped bool
	byName map[string][]string // 声明的名字 → 有它的文件（defFiles 第一次用时建，之后跟着索引里的文件增减：name / unname）

	building    bool
	stop        *atomic.Bool
	full        *atomic.Bool // 这一轮封顶了：后台不再读新文件（已经在索引里的照样更新）
	done, total int          // 这一轮读了几个、一共要读几个

	ver    int           // 变了就加一，面板据此重算
	recent []PaletteItem // 最近跳过的符号，最新的在前
}

// symJob 是后台要读的一个文件；old 是索引里那一版（新加的为零值）。
type symJob struct {
	r        *Repo
	rel, abs string
	old      olKey
	known    bool // 已经在索引里：封顶了也照样更新
}

// symResult 是读完一个文件：same 是版本没变，gone 是没了、太大、读不了、是二进制。
type symResult struct {
	symJob
	key        olKey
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
		if !isDefKind(outline.Kind(s.Kind)) || len(l) > 0 && l[len(l)-1] == abs { // 一个文件里同名的只记一次（一个文件的是连着加的）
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
		ix.byName = map[string][]string{}
		for abs, f := range ix.files {
			ix.name(abs, f.syms)
		}
	}
	return ix.byName[word]
}

// SymbolIndexBuilding 是索引在后台建（或重新 stat）着，和这一轮的进度。
func (lm LSPMod) SymbolIndexBuilding() (done, total int, ok bool) {
	ix := &lm.a.Ws.lsps.syms
	return ix.done, ix.total, ix.building
}

// symFilesChanged 是 watch 报仓库 r 里 dirs 下面（full：说不清哪里）的文件变了、或在应用里保存了：
// 索引建过的话记下来，下次用 "#" 时重新 stat 那些文件；面板正开着 "#" 就马上重算。
func (lm LSPMod) symFilesChanged(r *Repo, dirs []string, full bool) {
	ix := &lm.a.Ws.lsps.syms
	if _, ok := ix.paths[r]; !ok {
		return
	}
	if ix.dirty == nil {
		ix.dirty = map[*Repo]*symDirty{}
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
	lm.palette().symbolsChanged()
}

// samePaths 是同一个 Files.Paths（文件列表只整个换掉、不改里面的，所以看底层数组就行）。
func samePaths(x, y []string) bool {
	return len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
}

// refreshSymbols 在算 "#" 的列表时调：没在建的话，把文件列表换了的、标脏的仓库里要读的文件交给后台。
// 文件列表还没读好的仓库先跳过（读好了面板会重算，再调到这里）。
func (lm LSPMod) refreshSymbols() {
	ix := &lm.a.Ws.lsps.syms
	if ix.building {
		return
	}
	if ix.files == nil {
		ix.files, ix.paths = map[string]*symFile{}, map[*Repo][]string{}
	}
	live := map[*Repo]bool{}
	for _, r := range lm.a.Ws.Repos {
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
	if ix.capped && ix.count < lm.a.W.Proc.MaxIndexSymbols*9/10 {
		ix.capped = false
		clear(ix.paths)
	}
	var jobs []symJob
	for _, r := range lm.a.Ws.Repos {
		if !FilesOf(r).Loaded {
			continue
		}
		paths := FilesOf(r).Paths
		old, seen := ix.paths[r]
		dirty := ix.dirty[r]
		same := seen && samePaths(old, paths)
		if same && dirty == nil {
			continue
		}
		rootPrefix := ""
		if filepath.Separator == '/' {
			rootPrefix = strings.TrimRight(filepath.Clean(r.Root), "/") + "/"
		}
		if same && dirty != nil && !dirty.full {
			// 文件列表没换且只有局部目录标脏：跳过全量 want 表和删除扫描，只入队脏目录下受支持的文件
			for _, rel := range paths {
				if !dirty.covers(rel) || !outline.Supported(rel) {
					continue
				}
				abs := joinRepoRel(rootPrefix, r.Root, rel)
				f := ix.files[abs]
				if f == nil && ix.capped {
					continue // 封顶了：新文件不加
				}
				j := symJob{r: r, rel: rel, abs: abs}
				if f != nil {
					j.old, j.known = f.key, true
				}
				jobs = append(jobs, j)
			}
			delete(ix.dirty, r)
			continue
		}
		needSweep := len(ix.files) > 0
		var want map[string]bool
		if needSweep {
			want = make(map[string]bool, len(paths))
		}
		for _, rel := range paths {
			if !outline.Supported(rel) {
				continue
			}
			abs := joinRepoRel(rootPrefix, r.Root, rel)
			if needSweep {
				want[abs] = true
			}
			f := ix.files[abs]
			switch {
			case f == nil && ix.capped:
				continue // 封顶了：新文件不加
			case f != nil && !dirty.covers(rel):
				continue // 没报过变化
			}
			j := symJob{r: r, rel: rel, abs: abs}
			if f != nil {
				j.old, j.known = f.key, true
			}
			jobs = append(jobs, j)
		}
		if needSweep {
			for abs, f := range ix.files {
				if f.r == r && !want[abs] {
					ix.drop(abs)
				}
			}
		}
		ix.paths[r] = paths
		delete(ix.dirty, r)
	}
	if len(jobs) == 0 {
		return
	}
	stop, full := new(atomic.Bool), new(atomic.Bool)
	ix.building, ix.stop, ix.full, ix.done, ix.total = true, stop, full, 0, len(jobs)
	// 挂在工作区上：换了工作区、关了窗口（Close）worker 读完手上那个就停，不接着把没人要的工作区读完
	// （那时新工作区可能也在建自己的索引），也不再往主线程交
	up, ws, read := lm.a.W.Update, wsScope(lm.a), lm.a.W.Proc.readSymbols
	// 不用 core.Go：读到一批就回主线程并进去一批，回好几次
	core.Spawn(func() {
		out := make(chan symResult, 64)
		var next atomic.Int64
		var wg sync.WaitGroup
		for range min(symWorkers(), len(jobs)) {
			wg.Add(1)
			core.Spawn(func() { // 干活的，结果交给上面汇总，不回主线程
				defer wg.Done()
				var buf []byte
				for !stop.Load() && ws.Alive() {
					i := int(next.Add(1)) - 1
					if i >= len(jobs) {
						return
					}
					if !jobs[i].known && full.Load() {
						out <- symResult{symJob: jobs[i], same: true} // 封顶了：新文件不读
						continue
					}
					if read != nil {
						out <- read(jobs[i])
					} else {
						out <- readSymbolsBuf(jobs[i], &buf)
					}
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

// joinRepoRel 拼接仓库根与仓库内规范相对路径，Unix 快路径跳过 filepath.Clean。
func joinRepoRel(rootPrefix, root, rel string) string {
	if rootPrefix != "" && rel != "" && rel[0] != '/' && rel[len(rel)-1] != '/' && !strings.Contains(rel, "..") && !strings.Contains(rel, "//") && !strings.Contains(rel, "/.") {
		return rootPrefix + rel
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

// readSymbols 在后台读一个文件的符号：版本和索引里的一样就不读。
func readSymbols(j symJob) symResult {
	var buf []byte
	return readSymbolsBuf(j, &buf)
}

// readSymbolsBuf 复用 worker 局部缓冲 buf 读盘、零拷贝解 UTF-8 并直接走 outline.Parse（跳过 outline.Build）。
// 新文件（j.old 为零值）直接 ReadRegularInto 省去前置 os.Stat；已有文件先 statOutline 跳过未变文件的 open。
func readSymbolsBuf(j symJob, buf *[]byte) symResult {
	res := symResult{symJob: j}
	if j.old != (olKey{}) {
		key, ok := statOutline(j.abs)
		if !ok {
			res.gone = true
			return res
		}
		res.key = key
		if res.key == j.old {
			res.same = true
			return res
		}
	}
	raw, fi, err := files.ReadRegularInto(j.abs, buf, outline.MaxBytes)
	if err != nil {
		res.gone = true
		return res
	}
	res.key = olKey{abs: j.abs, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	if res.key == j.old {
		res.same = true
		return res
	}
	var text string
	if len(raw) > 0 {
		if !git.IsBinary(raw) && utf8.Valid(raw) {
			b := raw
			if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
				b = b[3:]
			}
			if len(b) > 0 {
				text = unsafe.String(unsafe.SliceData(b), len(b))
			}
		} else {
			dec := textenc.DecodeWith(raw, "", true, false)
			if dec.Enc == textenc.Binary {
				res.gone = true
				return res
			}
			text = dec.Text
		}
	}
	res.syms = symEntriesFromSyms(outline.Parse(j.rel, text))
	return res
}

// symEntriesFromSyms 直接摊平 outline.Parse 的符号树，把整份文件的 Name / Detail 打包进一块连续字符串，
// 返回后不再引用原文件缓冲，同时将每文件的活堆对象从几十上百个压到个位数。
func symEntriesFromSyms(syms []outline.Symbol) []symEntry {
	var count, totalBytes int
	var measure func([]outline.Symbol)
	measure = func(ss []outline.Symbol) {
		for i := range ss {
			s := &ss[i]
			if s.Line < 0 {
				continue
			}
			count++
			totalBytes += len(s.Name)
			if len(s.Detail) <= maxSymDetail {
				totalBytes += len(s.Detail)
			} else {
				totalBytes += maxSymDetail + len("…")
			}
			if len(s.Children) > 0 {
				measure(s.Children)
			}
		}
	}
	measure(syms)
	if count == 0 {
		return nil
	}
	var b strings.Builder
	b.Grow(totalBytes)
	type span struct{ n0, n1, d0, d1 int32 }
	out := make([]symEntry, 0, count)
	var spansBuf [64]span
	spans := spansBuf[:0]
	if count > len(spansBuf) {
		spans = make([]span, 0, count)
	}
	var fill func([]outline.Symbol)
	fill = func(ss []outline.Symbol) {
		for i := range ss {
			s := &ss[i]
			if s.Line < 0 {
				continue
			}
			n0 := int32(b.Len())
			b.WriteString(s.Name)
			n1 := int32(b.Len())
			d0 := n1
			if len(s.Detail) <= maxSymDetail {
				b.WriteString(s.Detail)
			} else {
				b.WriteString(s.Detail[:search.RuneFloor(s.Detail, maxSymDetail)])
				b.WriteString("…")
			}
			d1 := int32(b.Len())
			spans = append(spans, span{n0, n1, d0, d1})
			out = append(out, symEntry{Kind: uint8(s.Kind), Line: int32(s.Line)})
			if len(s.Children) > 0 {
				fill(s.Children)
			}
		}
	}
	fill(syms)
	packed := b.String()
	for i, sp := range spans {
		if sp.n1 > sp.n0 {
			out[i].Name = packed[sp.n0:sp.n1]
		}
		if sp.d1 > sp.d0 {
			out[i].Detail = packed[sp.d0:sp.d1]
		}
	}
	return out
}

// mergeSymbols 把后台读好的一批并进索引（主线程）；符号到了 maxIndexSymbols 就不再加新文件（叫后台别读了），
// 已经在索引里的文件照样换成新读的：不然改过的文件的定义、悬停一直指着旧的行。这样总数可以略超上限。
func (lm LSPMod) mergeSymbols(rs []symResult, stop *atomic.Bool, last bool) {
	ix := &lm.a.Ws.lsps.syms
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
		if old == nil && ix.count+n > lm.a.W.Proc.MaxIndexSymbols {
			ix.capped = true
			ix.full.Store(true)
			continue
		}
		lang := ""
		if old != nil {
			ix.unname(res.abs, old.syms)
			lang = old.lang
		}
		if lang == "" {
			lang = langFamily(res.rel)
		}
		ix.files[res.abs] = &symFile{r: res.r, rel: res.rel, lang: lang, key: res.key, syms: res.syms}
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

// workspaceSymbolItems 是 "#"：所有仓库里名字模糊匹配 q 的符号，分高的、路径短的、名字短的靠前，最多 maxSymbolItems 条；
// q 为空时列最近跳过的符号。
func (lm LSPMod) workspaceSymbolItems(q string) ([]PaletteItem, string) {
	lm.refreshSymbols()
	ix := &lm.a.Ws.lsps.syms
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
		var items []PaletteItem
		for _, it := range ix.recent {
			if lm.a.RepoFor(it.repo.Root) == it.repo {
				items = append(items, it)
			}
		}
		return items, progress(i18n.T("敲符号名在所有仓库里找；名字@符号 只找一个文件"))
	}
	// 只留最好的 maxSymbolItems 个（最小堆，最差的在堆顶）：几十万个符号匹配上大半时不用全排也不必平移切片
	best := make([]symHit, 0, maxSymbolItems)
	total := 0
	add := func(h symHit) {
		total++
		if len(best) < maxSymbolItems {
			best = append(best, h)
			for i := len(best) - 1; i > 0; {
				p := (i - 1) / 2
				if best[p].cmp(best[i]) >= 0 { // 堆顶放最差的（cmp 结果更大的）
					break
				}
				best[p], best[i] = best[i], best[p]
				i = p
			}
			return
		}
		if h.cmp(best[0]) >= 0 {
			return
		}
		best[0] = h
		for i := 0; ; {
			w, l := i, 2*i+1
			if l < len(best) && best[l].cmp(best[w]) > 0 {
				w = l
			}
			if rIdx := l + 1; rIdx < len(best) && best[rIdx].cmp(best[w]) > 0 {
				w = rIdx
			}
			if w == i {
				break
			}
			best[i], best[w] = best[w], best[i]
			i = w
		}
	}
	// 开着的文件用标签的大纲
	open := map[string]bool{}
	for _, d := range lm.edTabs().AllDocs() {
		if !d.IsFile() || d.Buf == nil || open[d.Abs] || !outline.Supported(d.Name()) {
			continue
		}
		r, rel := lm.a.Ws.repoOfPath(d.Abs)
		if r == nil {
			continue
		}
		open[d.Abs] = true
		tree := d.Outline()
		if tree == nil {
			continue
		}
		for _, f := range tree.Flat {
			if sc, ok := pat.ScorePath(f.Name, 0); ok {
				add(symHit{r: r, rel: rel, s: symEntry{Name: f.Name, Detail: f.Detail, Kind: uint8(f.Kind), Line: int32(f.Line)}, score: sc})
			}
		}
	}
	live := map[*Repo]bool{}
	for _, r := range lm.a.Ws.Repos {
		live[r] = true
	}
	for abs, f := range ix.files {
		if open[abs] || !live[f.r] {
			continue
		}
		for _, s := range f.syms {
			if sc, ok := pat.ScorePath(s.Name, 0); ok {
				add(symHit{r: f.r, rel: f.rel, s: s, score: sc})
			}
		}
	}
	slices.SortFunc(best, symHit.cmp)
	note := ""
	switch {
	case total == 0:
		note = i18n.T("没有匹配的符号")
	case total > maxSymbolItems:
		note = i18n.Tf("%d 个符号匹配，只列最好的 %d 个", total, maxSymbolItems)
	}
	items := make([]PaletteItem, len(best))
	for i, h := range best {
		_, hits, _ := pat.MatchPath(h.s.Name, 0)
		items[i] = PaletteItem{Kind: ItemSymbol, Text: h.s.Name, Hits: hits, Detail: h.s.Detail, Sym: outline.Kind(h.s.Kind),
			Loc: h.r.Name + "/" + h.rel + ":" + strconv.Itoa(int(h.s.Line)+1), repo: h.r, path: h.rel, jump: docs.Jump{Line: int(h.s.Line)}, at: true}
	}
	return lm.lspWorkspaceMerge(q, items, progress(note)) // 语言服务器的接在后面（lspsym.go）
}

// symHit 是 "#" 匹配上的一个符号。
type symHit struct {
	r     *Repo
	rel   string
	s     symEntry
	score int
}

// cmp 排先后：分高的、仓库/路径短的、名字短的靠前，再按仓库、路径、行号（短路比较，避免分数不等时比字符串）。
func (x symHit) cmp(y symHit) int {
	if d := y.score - x.score; d != 0 {
		return d
	}
	if d := (len(x.r.Name) + len(x.rel)) - (len(y.r.Name) + len(y.rel)); d != 0 {
		return d
	}
	if d := len(x.s.Name) - len(y.s.Name); d != 0 {
		return d
	}
	if d := strings.Compare(x.r.Name, y.r.Name); d != 0 {
		return d
	}
	if d := strings.Compare(x.rel, y.rel); d != 0 {
		return d
	}
	return int(x.s.Line - y.s.Line)
}

// noteSymbol 把刚跳过去的工作区符号记到最近跳过的最前面（只在内存里）。
func (lm LSPMod) noteSymbol(it PaletteItem) {
	ix := &lm.a.Ws.lsps.syms
	it.Hits = nil
	ix.recent = slices.DeleteFunc(ix.recent, func(o PaletteItem) bool {
		return o.repo == it.repo && o.path == it.path && o.jump == it.jump && o.Text == it.Text
	})
	ix.recent = slices.Insert(ix.recent, 0, it)
	ix.recent = ix.recent[:min(len(ix.recent), maxRecentSyms)]
	ix.ver++
}
