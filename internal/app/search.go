package app

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// SearchMod 是搜索模块：侧栏的跨仓库搜索和替换、搜索编辑器。零值不能用：从 App.Search() 拿。
type SearchMod struct{ a *App }

// Search 是搜索模块：侧栏的跨仓库搜索和替换、搜索编辑器。
func (a *App) Search() SearchMod { return SearchMod{a} }

// st 是这个工作区里搜索模块的状态。每次现取：换了工作区，拿到的是新的那份。
func (sm SearchMod) st() *SearchState { return &sm.a.Ws.Search }

// 这个文件是侧栏的搜索页：在列表里所有仓库的文件里搜文字（internal/search，只读），
// 结果按文件分组。敲字停 150 ms 后自动搜，回车立刻搜；新的一次取消还没搜完的上一次。
// 点一处结果就在预览标签里打开那个文件并选中那一处，双击 / 回车固定标签。
// 可以只搜一个仓库 / 目录（Scope）、排除某几处，↑ ↓ 翻最近搜索；替换在 replace.go。

// SearchDebounce 是停止敲字后多久开始搜。
const SearchDebounce = 150 * time.Millisecond

// SearchState 是搜索页的状态。
type SearchState struct {
	Query search.Query
	Globs bool // 展开着"包含 / 排除"那一块；收着时填了的条件写成小标签（Limits）

	Replace   string // 替换成的文字（空的就是删掉）
	Replacing bool   // 显示替换框（⇧⌘H、页签那一行的"替换"）
	Scope     *SearchScope

	Running bool
	Done    bool          // Res 是一次搜完的结果
	Res     search.Result // 最近一次搜完的结果
	Rows    []SearchRow   // 结果列表的行：文件，展开时跟着它的每一处（排除了的不算）
	sel     SearchKey     // 选中的行，零值为没有
	selRow  int           // 它在 Rows 里的行号（keepSel）

	resQ          search.Query      // Res 是按它搜出来的：替换按它核对（框里可能已经改了、还没搜）
	matcher       *search.Matcher   // resQ 编译好的，替换和预览里展开 $1 用
	dismissed     map[matchKey]bool // 排除了的几处：不显示、不替换；新搜一次就清掉
	ver           int               // Res 或排除的变了就递增（问"全部替换？"时记下，点了再核对）
	hist          searchHist        // ↑ ↓ 翻最近搜索的状态
	aux           searchAux         // 收起的文件、停手计时、搜完开编辑器、缓存的统计
	gen           core.Latest       // 每次开始搜一次，旧的结果作废
	cancel        context.CancelFunc
	lastReplace   *replaceUndo       // 上次替换直接写了盘的文件，"撤销上次替换"用（replaceundo.go）；换了搜索词也留着
	replaceRun    *replaceRun        // 在后台写盘的替换（replace.go）；没有为 nil
	replaceCancel context.CancelFunc // 中断后台替换（退出 / 换工作区时由 stopWrites 调）
	follow        map[fileKey]bool   // 结果里变了、等着重搜的文件（searchfollow.go）
	touched       []searchTouch      // 搜着的时候变了的，搜完再看
	followTimer   *time.Timer
	following     bool // 在后台重搜，回来之前不再起定时器

	EditorLines int // 搜索编辑器每处前后几行上下文（顶栏的菜单，默认 2；只在这个窗口里，不存设置）
}

// searchHist 是搜索框里 ↑ ↓ 翻最近搜索的游标和暂存草稿。
type searchHist struct {
	pos   int          // 翻到第几条（从 1 起），0 是没在翻
	draft search.Query // 开始翻之前框里的字和开关，翻回最近那条之后再 ↓ 回到它
}

// searchCounts 是 rebuild 顺手算好的结果统计，避免 SearchSummary 每帧全扫两次 Res.Matches。
type searchCounts struct {
	ver       int
	n         int // len(Res.Matches) 校验：测试直接改 Res.Matches 时退回现算
	matches   int
	files     int
	dismissed int
}

// searchAux 是搜索页的辅助视图和计时状态。
type searchAux struct {
	collapsed map[fileKey]bool
	typing    debounce // 改了查询之后停手 SearchDebounce 再搜
	toEditor  int      // 第几次搜索（gen）搜完就开成搜索编辑器（⌥⏎），0 是不开
	counts    searchCounts
}

// SearchScope 是只在一个仓库（Dir 空）或它的一个目录里搜（文件树右键"在此搜索"）。只在这个窗口里，不存进 state.json。
type SearchScope struct {
	Root string // 仓库根
	Repo string // 仓库名（显示用）
	Dir  string // 仓库内的目录，空是整个仓库
}

// Label 是范围胶囊上的字：仓库名，或 仓库/目录（repos 是工作区的仓库，只有一个时只写目录）。
func (sc *SearchScope) Label(repos []*Repo) string {
	if sc.Dir == "" {
		return sc.Repo
	}
	return repo.Path(repos, sc.Repo, sc.Dir)
}

// MaxSearches 是最近搜索最多记几条（state.json 的 "searchHistory"，所有窗口共用，最近的在前）。
const MaxSearches = 20

// SearchRow 是结果列表的一行：File 时是一个文件（Match 是它的第一处、Count 是处数），否则是第 Match 处。
type SearchRow struct {
	File  bool
	Match int
	Count int
	Open  bool
}

// SearchKey 是结果列表里一行的身份：一个文件，或文件里的一处。按位置而不是结果的下标认，重搜、排除了别的行以后
// 没变的行还是它。零值是没有。
type SearchKey struct {
	matchKey
	len  int
	file bool
}

// Key 是 r 这一行的键，m 是它的那一处（文件行是第一处）。
func (r SearchRow) Key(m search.Match) SearchKey {
	if r.File {
		return SearchKey{matchKey: matchKey{root: m.Root, path: m.Path}, file: true}
	}
	return SearchKey{matchKey: keyOf(m), len: m.Len}
}

func (s *SearchState) keyAt(r SearchRow) SearchKey { return r.Key(s.Res.Matches[r.Match]) }

// Sel 是选中的那一行，零值为没有；SelRow 是它的行号，没有为 -1。
func (s *SearchState) Sel() SearchKey { return s.sel }

// SelRow 见 Sel。
func (s *SearchState) SelRow() int {
	if s.sel == (SearchKey{}) {
		return -1
	}
	return s.selRow
}

// CurRow 是选中的那一行，没有为 false。
func (s *SearchState) CurRow() (SearchRow, bool) {
	if i := s.SelRow(); i >= 0 {
		return s.Rows[i], true
	}
	return SearchRow{}, false
}

// pickRow 选中第 i 行，没有这一行就是不选。
func (s *SearchState) pickRow(i int) {
	s.sel, s.selRow = SearchKey{}, i
	if i >= 0 && i < len(s.Rows) {
		s.sel = s.keyAt(s.Rows[i])
	}
}

// keepSel 在行重算以后找回选中的那一行：还在就还是它，收起来了是它的文件，没有了（排除了、换掉了、磁盘上改了）是顶上来的
// 那一行，接着按 ⌫、⌘↩ 就一处一处往下走。
func (s *SearchState) keepSel() {
	if s.sel == (SearchKey{}) {
		return
	}
	head := SearchKey{matchKey: matchKey{root: s.sel.root, path: s.sel.path}, file: true}
	folded := s.aux.collapsed[fileKey{s.sel.root, s.sel.path}]
	i := slices.IndexFunc(s.Rows, func(r SearchRow) bool {
		k := s.keyAt(r)
		return k == s.sel || folded && k == head
	})
	if i < 0 {
		i = min(s.selRow, len(s.Rows)-1)
	}
	s.pickRow(i)
}

type fileKey struct{ root, path string }

// matchKey 是一处结果在哪：排除按它记。
type matchKey struct {
	root, path string
	line, col  int
}

func keyOf(m search.Match) matchKey { return matchKey{m.Root, m.Path, m.Line, m.Col} }

// ShowSearch 打开侧栏的搜索页并把焦点给搜索框（⇧⌘F）；编辑器里选着一行内的文字就拿它来搜：
// 要找的是这几个字，开着正则时先转义（a.b(c) 不转义会配到别的，或者写错了）。
// 选着的就是搜到的一处（从结果跳过来的，字和框里的可以不一样：大小写、正则）或正好是框里的字时，词和结果都不动。
func (sm SearchMod) ShowSearch() {
	sm.a.Ed().ShowSidebar(workspace.ModeSearch)
	sm.a.Win().RequestFocus(FocusSearch)
	if d := sm.a.Ed().CurrentDoc(); d != nil && d.Buf != nil {
		s, q := d.SelectedText(), &sm.st().Query
		if s == "" || s == q.Text || strings.ContainsAny(s, "\r\n") || q.Text != "" && sm.st().hitAt(d) >= 0 {
			return
		}
		if q.Regexp {
			s = regexp.QuoteMeta(s)
		}
		if s != q.Text {
			q.Text = s
			sm.SearchNow()
		}
	}
}

// hitAt 是 d 里选着的正好是结果的第几处，不是哪一处时为 -1。
func (s *SearchState) hitAt(d *docs.Doc) int {
	if !d.IsFile() || d.Buf == nil || len(d.Selections()) != 1 {
		return -1
	}
	sel := d.Selection()
	at := d.Buf.Pos(sel.Start())
	return slices.IndexFunc(s.Res.Matches, func(m search.Match) bool {
		return m.Line == at.Line && m.Col == at.Col && m.BufLen() == sel.End()-sel.Start() && m.Root == d.Root && m.Path == d.Rel
	})
}

// SearchChanged 在查询（文字、开关、包含 / 排除）变了之后调：停 SearchDebounce 再搜；清空了就清掉结果。
func (sm SearchMod) SearchChanged() {
	s := sm.st()
	if s.Query.Text == "" {
		s.aux.typing.stop()
		sm.SearchNow()
		return
	}
	s.aux.typing.kick(sm.a.W.Update, SearchDebounce, sm.SearchNow)
}

// SearchNow 立刻搜（回车、停止敲字之后），取消还没搜完的上一次；"再读"加上去的上限回到 search.MaxMatches。
func (sm SearchMod) SearchNow() { sm.search(0, false) }

// MoreStep 是"再读"一次多收几处。
const MoreStep = search.MaxMatches

// CanSearchMore 是结果到了上限、还能"再读"（没到 search.MaxLimit）。
func (s *SearchState) CanSearchMore() bool {
	return s.Done && !s.Running && s.Res.Err == nil && s.Res.Truncated && s.resQ.MatchCap() < search.MaxLimit
}

// AtMaxLimit 是结果到了 search.MaxLimit，不能再读了。
func (s *SearchState) AtMaxLimit() bool {
	return s.Done && s.Res.Err == nil && s.Res.Truncated && s.resQ.MatchCap() >= search.MaxLimit
}

// SearchMore 是摘要后面的"再读 5000"：照同样的条件多收 MoreStep 处重搜（从头搜，前面的结果不变），
// 收起的文件、排除的几处、滚动和选中都留着。框里的条件已经改了（还没搜）就是普通的重搜。
func (sm SearchMod) SearchMore() {
	s := sm.st()
	if !s.CanSearchMore() {
		return
	}
	if EntryOf(s.Query) != EntryOf(s.resQ) {
		sm.SearchNow()
		return
	}
	sm.search(min(s.resQ.MatchCap()+MoreStep, search.MaxLimit), true)
}

// Research 是页签那一行的"重新搜索"：按搜出这些结果的条件、同样的处数再搜一遍（结果跟着磁盘变只重读结果里有的文件，
// 外面新配上的要靠它），收起的、排除的、选中的留着。框里的条件已经改了（还没搜）就是普通的重搜。
func (sm SearchMod) Research() {
	s := sm.st()
	if !s.Done || s.Running {
		return
	}
	if EntryOf(s.Query) != EntryOf(s.resQ) {
		sm.SearchNow()
		return
	}
	sm.search(s.resQ.Limit, true)
}

// search 按框里的条件、最多 limit 处（0 是默认）搜；more 时是"再读"，搜完不清收起、排除，不回到顶上。
func (sm SearchMod) search(limit int, more bool) {
	s := sm.st()
	s.Query.Limit = limit
	s.aux.typing.stop()
	s.stop()
	s.stopFollow()
	gen := s.gen.Next()
	if s.Query.Text == "" {
		s.Running, s.Done, s.Res, s.Rows = false, false, search.Result{}, nil
		s.pickRow(-1)
		s.ver++
		s.aux.counts = searchCounts{ver: s.ver}
		return
	}
	roots, fill := sm.searchRoots()
	q := s.Query
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.Running = cancel, true
	up, ws := sm.a.W.Update, wsScope(sm.a)
	core.Spawn(func() {
		fill()
		res := search.Search(ctx, roots, q)
		up(func() {
			if !ws.Alive() || !sm.st().gen.Is(gen) {
				return
			}
			sm.st().stop()
			sm.st().Running = false
			if more && res.Err == nil {
				sm.st().showMore(res, q)
			} else {
				sm.st().show(res, q)
				sm.a.Win().ListDo(ListSearch, ScrollStart, 0)
			}
			touched := sm.st().touched
			sm.st().touched = nil
			for _, c := range touched {
				sm.SearchFilesChanged(c.r, c.dirs, c.full)
			}
			if sm.st().aux.toEditor == gen {
				sm.st().aux.toEditor = 0
				sm.OpenSearchEditor()
			}
		})
	})
}

// Searches 是开始过几次搜索（测试用它等"又搜了一次"）。
func (s *SearchState) Searches() int { return s.gen.Count() }

// init 是新工作区里搜索的初值：搜索编辑器每处前后 2 行。
func (s *SearchState) init() { s.EditorLines = 2 }

// close 停掉在跑的搜索、跟随定时器、停手计时和后台替换（工作区关了）。
func (s *SearchState) close() {
	s.stop()
	s.stopFollow()
	s.aux.typing.stop()
	s.cancelReplace()
}

func (s *SearchState) cancelReplace() {
	if s.replaceCancel != nil {
		s.replaceCancel()
		s.replaceCancel = nil
	}
}

// setText 换掉搜索框里的字（别的开关不动）。
func (s *SearchState) setText(q string) { s.Query.Text = q }

// finished 是最近一次搜完的结果；还在搜、或还没搜完一次时 done 为 false。
func (s *SearchState) finished() (res search.Result, done bool) { return s.Res, !s.Running && s.Done }

// setQueryText 把侧栏搜索框里的字换成 q（不搜，SearchNow 才搜）。
func (sm SearchMod) setQueryText(q string) { sm.st().setText(q) }

// searchFinished 是侧栏搜索最近一次搜完的结果；还在搜、或还没搜完一次时 done 为 false。
func (sm SearchMod) searchFinished() (res search.Result, done bool) { return sm.st().finished() }

// findReferencesByName 是按名字找引用：在侧栏搜索里整词、区分大小写地搜整个工作区的 word；include 是"包含"那一栏
// （同一种语言的文件）。
func (sm SearchMod) findReferencesByName(word, include string) {
	sm.st().Scope = nil
	sm.useQuery(search.Query{Text: word, CaseSensitive: true, WholeWord: true, Include: include})
	sm.a.Ed().ShowSidebar(workspace.ModeSearch)
	sm.SearchSubmitted()
}

// searchFor 在侧栏搜索里从头搜 text：所有文件、别的条件都不带（快速打开没找到时的那一行）。
func (sm SearchMod) searchFor(text string) {
	sm.st().Scope = nil
	sm.useQuery(search.Query{Text: text})
	sm.a.Ed().ShowSidebar(workspace.ModeSearch)
	sm.a.Win().RequestFocus(FocusSearch)
	sm.SearchSubmitted()
}

// stop 取消正在搜的那一次。
func (s *SearchState) stop() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

// searchRoots 是要搜的仓库（rootsIn 搜索页的范围）；范围那个仓库已经不在列表里了就去掉范围、搜全部。
// fill 同 rootsIn，在后台、搜之前调。
func (sm SearchMod) searchRoots() (roots []search.Root, fill func()) {
	roots, fill, gone := sm.rootsIn(sm.st().Scope)
	if gone {
		sm.a.Say(i18n.Tf("%s 已经不在列表里了，改成搜全部", sm.st().Scope.Repo))
		sm.st().Scope = nil
	}
	return roots, fill
}

// rootsIn 是在范围 sc（nil 是全部）里要搜的仓库：文件树读过的直接用它的文件列表，没读过的由搜索自己跑 git ls-files。
// 有范围时只搜那一个仓库（的那个目录）；那个仓库已经不在列表里了 gone 为真，给的是全部。
// 没读过的仓库的 files.exclude 要读它的 .vscode/settings.json：不在主线程读，fill 在后台、搜之前把它们补进 roots。
func (sm SearchMod) rootsIn(sc *SearchScope) (roots []search.Root, fill func(), gone bool) {
	repos := sm.a.Ws.Repos
	if sc != nil {
		if r := sm.a.RepoFor(sc.Root); r != nil {
			repos = []*Repo{r}
		} else {
			sc, gone = nil, true
		}
	}
	roots = make([]search.Root, 0, len(repos))
	var lazy []int
	base := sm.a.Tree().excludeBase()
	for _, r := range repos {
		root := search.Root{Name: r.Name, Dir: r.Root, Plain: r.Plain}
		if sc != nil {
			root.Sub = sc.Dir
		}
		if FilesOf(r).Loaded && FilesOf(r).Err == nil {
			root.Files = FilesOf(r).Paths             // 已经去掉了 files.exclude 的
			root.Exclude = sm.a.Tree().treeExclude(r) // 被忽略的另列，也要去掉
		} else {
			lazy = append(lazy, len(roots))
		}
		roots = append(roots, root)
	}
	fill = func() {
		for _, i := range lazy {
			roots[i].Exclude, _ = repoExclude(roots[i].Dir, base) // 读一个小文件
		}
	}
	return roots, fill, gone
}

// show 放进一次搜完的结果（按 q 搜的）：文件都展开，排除的、选中清掉，列表回到顶上。
func (s *SearchState) show(res search.Result, q search.Query) {
	s.Res, s.Done = res, true
	s.pickRow(-1)
	s.resQ, s.matcher = q, nil
	if res.Err == nil {
		s.matcher, _ = search.Compile(q)
	}
	s.aux.collapsed, s.dismissed = nil, nil
	s.rebuild()
}

// showMore 放进"再读"、"重新搜索"搜完的结果：收起的、排除的、选中的、滚动都留着（文件变过的，排除的跟着挪）。
func (s *SearchState) showMore(res search.Result, q search.Query) {
	old := s.fileMatches()
	s.Res, s.Done = res, true
	s.carryDismissed(old, s.fileMatches())
	s.resQ = q
	s.matcher, _ = search.Compile(q)
	s.rebuild()
}

// rebuild 按结果、收起的文件和排除的几处重算列表的行和统计缓存：全排除了的文件不显示。
func (s *SearchState) rebuild() {
	s.ver++
	s.Rows = s.Rows[:0]
	ms := s.Res.Matches
	hasDismissed := len(s.dismissed) > 0
	hasCollapsed := len(s.aux.collapsed) > 0
	if !hasDismissed && !hasCollapsed && len(ms) > 0 {
		s.Rows = slices.Grow(s.Rows, len(ms))
	}
	matches, files, dismissed := 0, 0, 0
	var keep []int
	for i := 0; i < len(ms); {
		j := i + 1
		for j < len(ms) && ms[j].Root == ms[i].Root && ms[j].Path == ms[i].Path {
			j++
		}
		if !hasDismissed {
			count := j - i
			matches += count
			files++
			open := !hasCollapsed || !s.aux.collapsed[fileKey{ms[i].Root, ms[i].Path}]
			s.Rows = append(s.Rows, SearchRow{File: true, Match: i, Count: count, Open: open})
			if open {
				for k := i; k < j; k++ {
					s.Rows = append(s.Rows, SearchRow{Match: k})
				}
			}
			i = j
			continue
		}
		keep = keep[:0]
		for k := i; k < j; k++ {
			if !s.dismissed[keyOf(ms[k])] {
				keep = append(keep, k)
			} else {
				dismissed++
			}
		}
		if len(keep) > 0 {
			matches += len(keep)
			files++
			open := !hasCollapsed || !s.aux.collapsed[fileKey{ms[i].Root, ms[i].Path}]
			s.Rows = append(s.Rows, SearchRow{File: true, Match: keep[0], Count: len(keep), Open: open})
			if open {
				for _, k := range keep {
					s.Rows = append(s.Rows, SearchRow{Match: k})
				}
			}
		}
		i = j
	}
	s.aux.counts = searchCounts{ver: s.ver, n: len(ms), matches: matches, files: files, dismissed: dismissed}
	s.keepSel()
}

// Count 是没排除的结果有几处、几个文件。
func (s *SearchState) Count() (matches, files int) {
	if s.aux.counts.ver == s.ver && s.aux.counts.n == len(s.Res.Matches) {
		return s.aux.counts.matches, s.aux.counts.files
	}
	ms := s.Res.Matches
	for i := 0; i < len(ms); {
		_, j := s.fileRange(i)
		n := 0
		for k := i; k < j; k++ {
			if !s.dismissed[keyOf(ms[k])] {
				n++
			}
		}
		if n > 0 {
			files++
		}
		matches += n
		i = j
	}
	return matches, files
}

// fileRange 是第 i 处所在的文件在 Res.Matches 里的下标范围 [lo, hi)。
func (s *SearchState) fileRange(i int) (lo, hi int) {
	ms := s.Res.Matches
	lo, hi = i, i+1
	for lo > 0 && ms[lo-1].Root == ms[i].Root && ms[lo-1].Path == ms[i].Path {
		lo--
	}
	for hi < len(ms) && ms[hi].Root == ms[i].Root && ms[hi].Path == ms[i].Path {
		hi++
	}
	return lo, hi
}

// DismissMatch 把第 i 处排除：不显示、全部替换时跳过（结果列表的 ×、⌫）。
func (sm SearchMod) DismissMatch(i int) {
	s := sm.st()
	if i < 0 || i >= len(s.Res.Matches) {
		return
	}
	s.dismiss(i, i+1)
}

// DismissFile 把第 i 处所在的文件整个排除。
func (sm SearchMod) DismissFile(i int) {
	s := sm.st()
	if i < 0 || i >= len(s.Res.Matches) {
		return
	}
	s.dismiss(s.fileRange(i))
}

func (s *SearchState) dismiss(lo, hi int) {
	if s.dismissed == nil {
		s.dismissed = map[matchKey]bool{}
	}
	for k := lo; k < hi; k++ {
		s.dismissed[keyOf(s.Res.Matches[k])] = true
	}
	s.rebuild()
}

// Dismissed 是排除了几处。
func (s *SearchState) Dismissed() int {
	if s.aux.counts.ver == s.ver && s.aux.counts.n == len(s.Res.Matches) {
		return s.aux.counts.dismissed
	}
	n := 0
	for _, m := range s.Res.Matches {
		if s.dismissed[keyOf(m)] {
			n++
		}
	}
	return n
}

// ToggleSearchFile 收起 / 展开第 row 行（文件行，或某一处所在的文件）；选中的那一处收起来了就选它的文件（keepSel）。
func (sm SearchMod) ToggleSearchFile(row int) {
	s := sm.st()
	if row < 0 || row >= len(s.Rows) {
		return
	}
	m := s.Res.Matches[s.Rows[row].Match]
	k := fileKey{m.Root, m.Path}
	if s.aux.collapsed == nil {
		s.aux.collapsed = map[fileKey]bool{}
	}
	s.aux.collapsed[k] = !s.aux.collapsed[k]
	s.rebuild()
}

// AllSearchFilesFolded 是结果里的文件是不是都收着。每次跳都看：只比两个记着的数。
func (s *SearchState) AllSearchFilesFolded() bool {
	_, files := s.Count()
	return len(s.Rows) > 0 && len(s.Rows) == files
}

// FoldAllSearchFiles 收起 / 展开结果里所有的文件；选中的那一处收起来了就选它的文件（keepSel）。
func (sm SearchMod) FoldAllSearchFiles(fold bool) {
	s := sm.st()
	s.aux.collapsed = map[fileKey]bool{}
	if fold {
		for _, r := range s.Rows {
			if m := s.Res.Matches[r.Match]; r.File {
				s.aux.collapsed[fileKey{m.Root, m.Path}] = true
			}
		}
	}
	s.rebuild()
}

// FoldSearchFile 是结果列表里的 ← →：← 收起选中行所在的文件，→ 展开选中的文件行。
func (sm SearchMod) FoldSearchFile(open bool) {
	row, ok := sm.st().CurRow()
	if isOpen := !row.File || row.Open; ok && open != isOpen {
		sm.ToggleSearchFile(sm.st().SelRow())
	}
}

// PickSearchRow 是结果列表的选中到了 k 那一行（方向键、按下指针）：选中它，一处就在预览标签里打开。
func (sm SearchMod) PickSearchRow(k SearchKey) {
	s := sm.st()
	s.pickRow(slices.IndexFunc(s.Rows, func(r SearchRow) bool { return s.keyAt(r) == k }))
	sm.OnSearchRow(false, false)
}

// OnSearchRow 处理结果列表的选择：点文件行收起 / 展开它；选中一处就在预览标签里打开并选中那一处，
// pin（双击、回车）时固定标签。clicked 是鼠标点的（不是方向键走过来的）。
func (sm SearchMod) OnSearchRow(clicked, pin bool) {
	row, ok := sm.st().CurRow()
	switch {
	case !ok:
	case row.File && (clicked || pin):
		sm.ToggleSearchFile(sm.st().SelRow())
	case !row.File:
		sm.OpenSearchMatch(row.Match, pin)
	}
}

// OpenSearchMatch 打开第 i 处结果所在的文件并选中它。
func (sm SearchMod) OpenSearchMatch(i int, pin bool) {
	if r, path, to := sm.matchTarget(i); r != nil {
		sm.a.Ed().OpenAt(r, path, to, pin)
	}
}

// OpenSearchMatchSide 在侧边的组里打开第 i 处所在的文件并选中它（结果的右键菜单）。
func (sm SearchMod) OpenSearchMatchSide(i int) {
	if r, path, to := sm.matchTarget(i); r != nil {
		if d := sm.a.Ed().OpenFileSide(r, path); d != nil {
			sm.a.Ed().jumpIn(d, to, false)
		}
	}
}

// matchTarget 是第 i 处结果在哪个仓库的哪个文件、跳到哪，这次的搜索记进最近搜索；没有这一处、仓库不在列表里了 r 为 nil。
func (sm SearchMod) matchTarget(i int) (r *Repo, path string, to docs.Jump) {
	if i < 0 || i >= len(sm.st().Res.Matches) {
		return nil, "", to
	}
	m := sm.st().Res.Matches[i]
	if r = sm.a.RepoFor(m.Root); r == nil {
		sm.a.SayNot(i18n.Tf("%s 已经不在列表里了", m.Repo))
		return nil, "", to
	}
	sm.noteSearch(sm.st().resQ)
	return r, m.Path, docs.Jump{Line: m.Line, Col: m.Col, Len: m.BufLen()}
}

// SearchIn 只在仓库 r 的目录 dir（空是整个仓库）里搜：打开搜索页、显示范围胶囊，框里有字就马上搜（树右键"在此搜索"）。
func (sm SearchMod) SearchIn(r *Repo, dir string) {
	sm.st().Scope = &SearchScope{Root: r.Root, Repo: r.Name, Dir: dir}
	sm.a.Ed().ShowSidebar(workspace.ModeSearch)
	sm.a.Win().RequestFocus(FocusSearch)
	sm.SearchNow()
}

// ClearScope 去掉范围，重新搜全部（胶囊上的 ×）。
func (sm SearchMod) ClearScope() {
	if sm.st().Scope == nil {
		return
	}
	sm.st().Scope = nil
	sm.SearchNow()
}

// EntryOf 是 q 记进最近搜索的那一条（开关、包含 / 排除都记，"再读 5000"的上限不记）。
func EntryOf(q search.Query) workspace.SearchEntry {
	return workspace.SearchEntry{Text: q.Text, Case: q.CaseSensitive, Word: q.WholeWord, Regexp: q.Regexp,
		Include: q.Include, Exclude: q.Exclude, Ignored: q.Ignored, Big: q.Big}
}

// queryOf 是最近搜索里的一条要搜的条件。
func queryOf(e workspace.SearchEntry) search.Query {
	return search.Query{Text: e.Text, CaseSensitive: e.Case, WholeWord: e.Word, Regexp: e.Regexp,
		Include: e.Include, Exclude: e.Exclude, Ignored: e.Ignored, Big: e.Big}
}

// noteSearch 把 q 记到最近搜索最前面（字、开关、包含 / 排除都一样才算重复，最多 MaxSearches 条）：搜索框里回车、打开了一处结果时。
func (sm SearchMod) noteSearch(q search.Query) {
	e := EntryOf(q)
	hist := sm.a.W.Shared.SearchHistory
	if e.Text == "" || len(hist) > 0 && hist[0] == e {
		return
	}
	rest := slices.DeleteFunc(slices.Clone(hist), func(h workspace.SearchEntry) bool { return h == e })
	sm.a.W.Shared.SearchHistory = append([]workspace.SearchEntry{e}, rest[:min(len(rest), MaxSearches-1)]...)
	sm.a.MarkDirty()
}

// useQuery 把框里换成 q（字和开关、包含 / 排除）；包含 / 排除那一块收着时，它们在搜索框下面的小标签上。
func (sm SearchMod) useQuery(q search.Query) { sm.st().Query = q }

// SearchSubmitted 是搜索框里的回车：立刻搜，记进最近搜索。
func (sm SearchMod) SearchSubmitted() {
	sm.st().hist.pos = 0
	sm.noteSearch(sm.st().Query)
	sm.SearchNow()
}

// SearchEdited 是用户在搜索框里改了字：不再是翻最近搜索。
func (sm SearchMod) SearchEdited() {
	sm.st().hist.pos = 0
	sm.SearchChanged()
}

// StepSearch 是搜索框里的 ↑（dir 1，更早的）/ ↓（dir -1，更近的）：翻最近搜索（连开关、包含 / 排除一起换），每翻一条就搜。
// 翻过最近那条再按 ↓ 回到开始翻之前框里的字和开关；没在翻时 ↓ 返回 false（交给"进结果列表"）。
func (sm SearchMod) StepSearch(dir int) bool {
	s := sm.st()
	hist := sm.a.W.Shared.SearchHistory
	if s.hist.pos == 0 {
		if dir < 0 || len(hist) == 0 {
			return false
		}
		s.hist.draft = s.Query
	}
	next := s.hist.pos + dir
	if next == 1 && dir > 0 && hist[0] == EntryOf(s.hist.draft) && len(hist) > 1 {
		next = 2 // 框里就是最近那条：↑ 直接到上一条
	}
	if next > len(hist) {
		if dir > 0 {
			return true
		}
		next = len(hist) // 翻着的时候别的窗口去掉了几条、全清了
	}
	s.hist.pos = next
	if next == 0 {
		s.Query = s.hist.draft
	} else {
		sm.useQuery(queryOf(hist[next-1]))
	}
	sm.SearchNow()
	return true
}

// UseSearch 用最近搜索里的第 i 条搜（搜索框空着时下面那张表）：开关、包含 / 排除也换成它的。
func (sm SearchMod) UseSearch(i int) {
	if i < 0 || i >= len(sm.a.W.Shared.SearchHistory) {
		return
	}
	sm.useQuery(queryOf(sm.a.W.Shared.SearchHistory[i]))
	sm.st().hist.pos = 0
	sm.a.Win().RequestFocus(FocusSearch)
	sm.noteSearch(sm.st().Query)
	sm.SearchNow()
}

// ForgetSearch 从最近搜索里去掉第 i 条（行上的 ×）。
func (sm SearchMod) ForgetSearch(i int) {
	if i < 0 || i >= len(sm.a.W.Shared.SearchHistory) {
		return
	}
	sm.a.W.Shared.SearchHistory = slices.Delete(slices.Clone(sm.a.W.Shared.SearchHistory), i, i+1)
	sm.a.MarkDirty()
}

// ClearSearches 清掉最近搜索（表头的"清除"）。
func (sm SearchMod) ClearSearches() {
	sm.a.W.Shared.SearchHistory = nil
	sm.a.MarkDirty()
}

// SearchSummary 是结果列表上面的一行：搜索中 / 出错 / 没有结果 / N 处、M 个文件。
func (sm SearchMod) SearchSummary() (text string, failed bool) {
	s := sm.st()
	switch {
	case s.Running && !s.Done:
		return i18n.T("搜索中…"), false
	case !s.Done:
		return "", false
	case s.Res.Err != nil:
		return i18n.T(s.Res.Err.Error()), true
	}
	n, files := s.Count()
	switch {
	case len(s.Res.Matches) == 0:
		text = i18n.T("没有结果")
	case s.Res.Truncated:
		text = i18n.Tn("只显示前 %d 处，%d 个文件", s.resQ.MatchCap(), files)
	default:
		text = i18n.Tn("%d 处，%d 个文件", n, files)
	}
	if d := s.Dismissed(); d > 0 {
		text += i18n.Tf("（排除了 %d 处）", d)
	}
	return text + sm.searchNotes(), false
}

// searchNotes 是这次搜索另外要说的，每条前面带 " · "：被忽略的没搜全、正则超时、用的是高级正则。范围写在搜索框下面的小标签上。
func (sm SearchMod) searchNotes() string {
	s, text := sm.st(), ""
	switch {
	case s.Res.IgnoredCut && sm.a.Ws.OneRepo() != nil:
		text += i18n.Tf(" · 被忽略的文件太多，只搜了前 %d 个", git.MaxIgnoredFiles)
	case s.Res.IgnoredCut:
		text += i18n.Tf(" · 被忽略的文件太多，每个仓库只搜了前 %d 个", git.MaxIgnoredFiles)
	}
	if s.Res.TimedOut > 0 {
		text += i18n.Tn(" · %d 个文件正则超时", s.Res.TimedOut)
	}
	if s.Res.Advanced { // 这次的正则走的 regexp2（反向引用、环视）
		text += i18n.T(" · 高级正则")
	}
	return text
}

// SearchEmpty 是搜完了一行都没有时列表中间写的：没有结果（或搜不了、都排除了）和为什么；bad 是搜索本身出错了。
func (sm SearchMod) SearchEmpty() (title, why string, bad bool) {
	s := sm.st()
	switch d := s.Dismissed(); {
	case s.Res.Err != nil:
		return i18n.T("搜不了"), i18n.T(s.Res.Err.Error()), true
	case d > 0:
		return i18n.T("结果都排除了"), i18n.T("在搜索框里按回车重新搜"), false
	}
	limits := queryLimits(s.Query)
	if s.Scope != nil {
		limits = append(limits, i18n.Tf("范围 %s", s.Scope.Label(sm.a.Ws.Repos)))
	}
	return i18n.T("没有结果"), strings.TrimPrefix(strings.Join(limits, " · ")+sm.searchNotes(), " · "), false
}

// BadRegexp 是搜索框里的正则写错了（搜索框的边是红的）。
func (s *SearchState) BadRegexp() bool {
	var bad *search.RegexpError
	return s.Done && errors.As(s.Res.Err, &bad)
}

// queryLimits 是查询 q 的条件，一条一段字；"也搜"的两个和范围另外说。
func queryLimits(q search.Query) []string {
	var out []string
	if q.CaseSensitive {
		out = append(out, i18n.T("区分大小写"))
	}
	if q.WholeWord {
		out = append(out, i18n.T("全字"))
	}
	if q.Regexp {
		out = append(out, i18n.T("正则"))
	}
	if q.Include != "" {
		out = append(out, i18n.Tf("包含 %s", q.Include))
	}
	if q.Exclude != "" {
		out = append(out, i18n.Tf("排除 %s", q.Exclude))
	}
	return out
}

// SearchNarrowed 是有没有让结果变少的条件开着：区分大小写、全字匹配、包含 / 排除的文件、范围。
func (s *SearchState) SearchNarrowed() bool {
	q := s.Query
	return q.CaseSensitive || q.WholeWord || q.Include != "" || q.Exclude != "" || s.Scope != nil
}

// WidenSearch 是没有结果时的"去掉条件再搜"：SearchNarrowed 说的几个都去掉，在所有仓库里重新搜。
func (sm SearchMod) WidenSearch() {
	s := sm.st()
	q := &s.Query
	q.CaseSensitive, q.WholeWord, q.Include, q.Exclude = false, false, "", ""
	s.Scope = nil
	sm.SearchNow()
}

// Search 是搜索页的状态（界面读；改它走下面的方法，控件绑着的值走 SearchInputs）。
func (sm SearchMod) State() *SearchState { return sm.st() }

// Rev 是结果列表的版本：Rows（就地重算）、Res 或排除的变了就递增，界面按它决定要不要重读几千行。
func (s *SearchState) Rev() int { return s.ver }

// SearchInputs 是搜索页上的控件直接绑着的值：输入框改字、开关切换就写在这里，改完界面调 SearchEdited / SearchNow。
type SearchInputs struct {
	Text, Replace, Include, Exclude  *string
	Case, Word, Regexp, Ignored, Big *bool
}

// SearchInputs 见 SearchInputs 类型。
func (sm SearchMod) SearchInputs() SearchInputs {
	s := sm.st()
	q := &s.Query
	return SearchInputs{
		Text: &q.Text, Replace: &s.Replace, Include: &q.Include, Exclude: &q.Exclude,
		Case: &q.CaseSensitive, Word: &q.WholeWord, Regexp: &q.Regexp, Ignored: &q.Ignored, Big: &q.Big,
	}
}

// SetReplacing 显示 / 收起替换框（页签那一行的"替换"）。
func (sm SearchMod) SetReplacing(on bool) { sm.st().Replacing = on }

// SelectSearchRow 选中结果列表的第 i 行（在搜索框里按 ↓ 进结果列表）。
func (sm SearchMod) SelectSearchRow(i int) { sm.st().pickRow(i) }

// ToggleSearchGlobs 展开 / 收起"包含 / 排除"（页签那一行的按钮）：收起来条件还在，写成搜索框下面的小标签。
func (sm SearchMod) ToggleSearchGlobs() { sm.st().Globs = !sm.st().Globs }

// SearchLimits 是"包含 / 排除"那一块里的四个条件；收起来时填了的写成小标签。
type SearchLimits struct {
	Include, Exclude string
	Ignored, Big     bool
}

// Limits 是现在的四个条件。
func (s *SearchState) Limits() SearchLimits {
	return SearchLimits{Include: s.Query.Include, Exclude: s.Query.Exclude, Ignored: s.Query.Ignored, Big: s.Query.Big}
}

// SearchLimit 是四个条件里的一个。
type SearchLimit uint8

const (
	LimitInclude SearchLimit = iota
	LimitExclude
	LimitIgnored
	LimitBig
)

// DropLimit 去掉条件 l，重新搜（小标签上的 ×）。
func (sm SearchMod) DropLimit(l SearchLimit) {
	q := &sm.st().Query
	switch l {
	case LimitInclude:
		q.Include = ""
	case LimitExclude:
		q.Exclude = ""
	case LimitIgnored:
		q.Ignored = false
	case LimitBig:
		q.Big = false
	}
	sm.SearchNow()
}
