package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是右栏历史的列表："当前仓库"和"所有仓库"两页共用的行（histPage），和"当前仓库"那一页自己的几种行。
//
// 历史有几万个提交，列表是虚拟的，只建看得见的那些行。一行按 histKey 认（哪个仓库、哪个提交、哪个文件），不按第几行：
// 刷新之后上面多出几个提交，原来的行还是原来的元素，只挪地方，悬停、按到一半的点击、滚动的位置都不变。行里会变的
// （分支胶囊、没推送的箭头、展开没有、提交图）各自用 read 读，读的时候照 histKey 找它现在是第几个提交。

// histKind 是历史列表里一行是什么。
type histKind uint8

const (
	rowCommit      histKind = iota + 1
	rowFile                 // 展开的提交改的一个文件
	rowDay                  // 日期段头，下面第一行是提交 hash，或本地历史 t
	rowDirty                // 未提交的改动（"所有仓库"里一个有改动的仓库一行）
	rowCompare              // 比较段的标题
	rowCompareFile          // 比较的两个提交之间改了的一个文件
	rowLocal                // 一条本地历史
	rowTail                 // 列表最后的一行灰字（histPage.tail）：正在读更早的提交，或还没有提交。hash 是上面最后一个提交
)

// histKey 是历史列表一行的身份；零值是没有。
type histKey struct {
	kind       histKind
	repo       *app.Repo
	hash, path string // 比较段的 hash 是两头的哈希
	t          int64  // 本地历史的哪一条（history.Entry.T），段头是它打头时也有
}

// histAt 是一行现在在应用状态里的哪里。
type histAt struct {
	ci, file int // 第几个提交（日期段头是下面第一个，本地历史打头时是 -1），它的（比较的、本地历史的）第几个文件
}

// histRows 是列表现在的行，建好就不改。
type histRows struct {
	keys []histKey
	at   []histAt
	near int // 上次找到的地方：挨着的几行接着从这里找
}

// find 是 k 现在是第几行，没有是 -1。
func (h *histRows) find(k histKey) int {
	n := len(h.keys)
	from := max(0, min(h.near, n-1))
	for d := 0; d < n; d++ {
		for _, i := range [...]int{from + d, from - d} {
			if i >= 0 && i < n && h.keys[i] == k {
				h.near = i
				return i
			}
		}
	}
	return -1
}

// histPage 是历史的一页，行里要用的都在这里。
type histPage struct {
	win   *app.Window
	wsp   *app.Workspace
	app   histActs
	ed    app.EdMod
	git   app.GitMod
	hist  app.HistMod
	focus app.WinMod
	menus *ctxMenus
	width *wui.Memo[float32] // 右栏多宽，连左边盖着拖条的 grabW

	rows *wui.Memo[*histRows]
	day  *wui.Memo[time.Time] // 今天（today）
	lk   *listLook
	all  bool // "所有仓库"：没有提交图，每行右边写着仓库名
	tail *wui.Memo[string]

	// "当前仓库"那一页的提交图；"所有仓库"没有图，是零值
	geo *wui.Memo[histGeo]
	top *wui.Memo[histTop]

	doubled bool // 刚在提交（比较段）那一行上双击：第一下已经切过，接着来的 OnActivate 不再切
}

// histGeo 是行左边的图格怎么留。
type histGeo struct {
	graph, dots bool    // 画提交图；搜索结果、文件历史只画点（HistDots）
	w, left     float32 // 提交的图格的宽，标题离图格（没有图格时离行左边）多远
}

// histTop 是提交图要知道的：HEAD 是哪个，"未提交的改动"的虚线怎么连过去。
type histTop struct {
	head  string
	dirty dirtyTo
}

// histGraphW 是这个仓库的历史左边图格的宽：画提交图按 lanes 条泳道（看得见的行用到几条，histLanes），
// 画圆点一条，都不画是 0。
func histGraphW(actHist app.HistMod, r *app.Repo, lanes int) float32 {
	switch {
	case actHist.HistGraph(r):
		return graphWidth(lanes)
	case actHist.HistDots(r):
		return graphWidth(1)
	}
	return 0
}

// histLeft 是图格宽 w 时标题离它多远（没有图格时离行左边多远）：只有一条泳道时标题从 sideRowX 起，没有图格从 sideTextX 起，
// 和侧栏有三角、没有三角的行一样。
func histLeft(w float32) float32 {
	if w == 0 {
		return sideTextX
	}
	return sideRowX - graphLeft - graphLane - graphRight
}

// histRowsOf 是一页的行：src 是应用那边的，它没换（同一个切片）就不重算。
func histRowsOf[T any](src func() []T, build func(rows []T) *histRows) *wui.Memo[*histRows] {
	var last []T
	var out *histRows
	return read(func() *histRows {
		rows := src()
		if out == nil || len(rows) != len(last) || len(rows) > 0 && &rows[0] != &last[0] {
			last, out = rows, build(rows)
		}
		return out
	})
}

// oneRepo 是右栏的"当前仓库"视图。
func (p histPage) oneRepo(r *app.Repo) {
	h := hook()
	onBeat(func() {
		if was := app.HistOf(r).Loading; r.Loaded {
			if p.hist.EnsureHistory(r); app.HistOf(r).Loading != was {
				h.changed() // 头部的转圈跟上
			}
		}
	})
	type state struct {
		err    string
		loaded bool
	}
	remake(func() state {
		if err := app.HistOf(r).Err; err != nil {
			return state{err: err.Error()}
		}
		return state{loaded: app.HistOf(r).Loaded}
	}, func(v state) {
		switch {
		case v.err != "":
			histFailed(v.err, func() { p.hist.LoadHistory(r, true) })
		case v.loaded:
			p.commits(r)
		}
	})
}

// commits 是仓库 r 读到的历史：未提交的改动、比较段、按日期分段的提交和夹在中间的本地历史。
func (p histPage) commits(r *app.Repo) {
	p.day = today()
	scroll := wsOf(p.win, p.wsp).repo(r).hist
	from := int(wui.Untrack(scroll.Y) / histRowH)
	lanes := wui.NewSignal(lanesIn(r, from, from+histFirstRows)) // 列表还没摆好，先按一屏估
	p.geo = read(func() histGeo {
		w := histGraphW(p.hist, r, lanes.Get())
		return histGeo{graph: p.hist.HistGraph(r), dots: p.hist.HistDots(r), w: w, left: histLeft(w)}
	})
	p.top = read(func() histTop {
		head, _ := histHead(r)
		top := histTop{head: head, dirty: dirtyTo{-1, -1}}
		if p.hist.HistGraph(r) {
			top.dirty = dirtyLine(r)
		}
		return top
	})
	p.rows = histRowsOf(func() []app.HistRow { return app.HistRows(r) }, func(rows []app.HistRow) *histRows { return repoRows(r, rows) })
	p.tail = read(func() string {
		switch h := app.HistOf(r); {
		case !h.Done:
			return i18n.T("正在读更早的提交…")
		case p.hist.HistFiltered(r):
			return i18n.T("没有对得上的提交")
		}
		return i18n.T("还没有提交")
	})
	list := p.list(app.ListHistory, r, scroll, func() { p.hist.OnHistSelected(r) })
	p.followLanes(r, list, scroll, lanes)
	p.readOn(list, scroll, func() bool { return app.HistOf(r).Loading }, func() {
		if h := app.HistOf(r); !h.Done && !h.Loading && h.Err == nil {
			p.hist.LoadHistory(r, false)
		}
	})
	p.noRows(list, r, func() bool { return true })
}

// histFailed 是读历史失败：git 说了什么，和"重试"。
func histFailed(err string, again func()) {
	emptyNote(iconAlert, i18n.T("读历史失败"), err, theme().Danger, func() {
		pushButton(i18n.T("重试"), btnPlain).OnClick(again)
	})
}

// noRows 在列表一行都没有的时候（read 为真：读过了）代替它写在中间：没有对得上的提交，连去掉条件的按钮；还没有提交。
// 列表还在，只是不占地方：键盘留在它上面。r 是"当前仓库"，看"所有仓库"时是 nil。
func (p *histPage) noRows(list *wui.ListElement[histKey, histKey], r *app.Repo, readAll func() bool) {
	type none int
	const (
		some   none = iota // 有行，或者还没读
		search             // 搜的没有
		filter             // 只看 agent 的、一个文件的没有
		empty              // 还没有提交
	)
	now := read(func() none {
		switch {
		case len(p.rows.Get().keys) > 0 || !readAll():
			return some
		case strings.TrimSpace(p.wsp.HistState().Query) != "":
			return search
		case p.wsp.HistState().Agent || r != nil && p.hist.HistFiltered(r):
			return filter
		}
		return empty
	})
	list.Style(style.Dynamic(func() style.Attr {
		if len(p.rows.Get().keys) == 0 {
			return style.Grow(0)
		}
		return style.Grow(1)
	}))
	wui.DynamicOn(now.Get, func(v none) {
		switch v {
		case search:
			emptyNote(iconSearch, i18n.T("没有对得上的提交"), "", faintIcon(theme()), func() {
				pushButton(i18n.T("清除搜索"), btnPlain).OnClick(p.hist.CloseHistSearch)
			})
		case filter:
			emptyNote(iconHistory, i18n.T("没有对得上的提交"), "", faintIcon(theme()), func() {
				pushButton(i18n.T("清除筛选"), btnPlain).OnClick(func() { p.hist.ClearHistFilters(r) })
			})
		case empty:
			message(iconHistory, i18n.T("还没有提交"), "")
		}
	})
}

// tailRow 是列表的最后一行：下面还有时写着正在读，滚到这里已经在读了（readOn）；提交图的线从它穿过去。
func (p *histPage) tailRow(k histKey, r wui.ListRow) {
	r.Element().Label(p.tail)
	tailLine(p.tail, p.left, func() { p.graph(k, graphBelow, nil) })
}

// tailLine 是列表最后的一行灰字；graph 画左边的图格，可以没有。
func tailLine(text *wui.Memo[string], left func() float32, graph func()) {
	wui.Row().Style(style.Height(histRowH), style.Align(style.Stretch), style.NoShrink(true)).Children(func() {
		if graph != nil {
			graph()
		}
		wui.Row().Style(style.PaddingRight(sidePadR), style.PaddingLeft(left), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			wui.Text(text).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine())
		})
	})
}

// tailKey 是仓库 r 的历史（所有仓库是 nil）最后那行灰字的身份：last 是上面最后一个提交，图的线接着它。
func tailKey(r *app.Repo, last string) histKey { return histKey{kind: rowTail, repo: r, hash: last} }

// repoRows 是仓库 r 的历史的行 rows 换成按 histKey 认的。
func repoRows(r *app.Repo, rows []app.HistRow) *histRows {
	h := app.HistOf(r)
	out := &histRows{keys: make([]histKey, len(rows)), at: make([]histAt, len(rows))}
	for i, row := range rows {
		k, at := histKey{repo: r}, histAt{ci: row.CI, file: row.File}
		switch {
		case row.CI == app.CompareRow:
			k.kind, k.hash = rowCompare, h.Compare.From.Hash+".."+h.Compare.To.Hash
			if row.File >= 0 {
				k.kind, k.path = rowCompareFile, h.Compare.Files[row.File].Path
			}
		case row.CI == app.LocalRow:
			k.kind, k.t = rowLocal, h.Local[row.File].T
		case row.CI == app.DayRow && row.File < 0:
			at = histAt{ci: -1, file: ^row.File}
			k.kind, k.t = rowDay, h.Local[at.file].T
		case row.CI == app.DayRow:
			at.ci = row.File
			k.kind, k.hash = rowDay, h.Commits[at.ci].Hash
		case row.CI < 0:
			k.kind = rowDirty
		case row.File < 0:
			k.kind, k.hash = rowCommit, h.Commits[row.CI].Hash
		default:
			k.kind, k.hash, k.path = rowFile, h.Commits[row.CI].Hash, h.FileAt(row.CI, row.File).Path
		}
		out.keys[i], out.at[i] = k, at
	}
	n := len(h.Commits)
	switch {
	case n > 0 && !h.Done:
		out.add(tailKey(r, h.Commits[n-1].Hash), histAt{ci: n - 1})
	case !h.Done || n == 0 && len(rows) > 0: // 只有"未提交的改动"、比较段时也说一声下面为什么没有提交
		out.add(tailKey(r, ""), histAt{ci: -1})
	}
	return out
}

// add 在最后加一行。
func (h *histRows) add(k histKey, at histAt) { h.keys, h.at = append(h.keys, k), append(h.at, at) }

// list 建这一页的列表。应用按行号记选中的行（ListSel），列表按 histKey 选：用户选了一行，行号写回去、调 picked；
// 应用挪了选中（方向键之外的：展开、刷新、跳到一个提交），下一次跳的时候跟上。
func (p *histPage) list(id app.ListID, r *app.Repo, scroll *wui.ScrollState, picked func()) *wui.ListElement[histKey, histKey] {
	p.lk = newListLook(p.win.Settings())
	p.lk.scrolls(scroll)
	chosen := wui.NewSignal(histKey{})
	list := wui.List(func() []histKey { return p.rows.Get().keys }, func(k histKey) histKey { return k }, p.row).
		Select(chosen).RowLabel(p.label).OnActivate(p.enter).EstimatedRowHeight(histRowH).
		Header(func(k histKey) bool { return k.kind == rowDay || k.kind == rowTail }) // 选不中
	lookList(p.lk, list, true).Style(style.Grow(1), style.MinHeight(0), style.PaddingY(2))
	list.TrackScroll(scroll)
	list.OnChange(func() {
		*p.app.ListSel(id, r) = p.rows.Peek().find(chosen.Peek())
		picked()
	})
	onBeat(func() {
		rows, k := p.rows.Peek(), histKey{}
		if i := *p.app.ListSel(id, r); i >= 0 && i < len(rows.keys) {
			k = rows.keys[i]
		}
		chosen.Set(k)
	})
	takeFocus(list.Element, func() bool { return p.focus.TakeFocus(app.FocusHistList) })
	listReqs(p.focus.TakeListReq, id, list)
	return list
}

const (
	histFirstRows = 60                     // 列表还没摆好时按这么多行估图格多宽
	histSettle    = 200 * time.Millisecond // 滚动停下这么久，图格才跟着看得见的行变宽变窄

	histNear     = 50                    // 离最后一行不到这么多行就读下一页：一屏多一点，平常滚着看不到"正在读"
	histNearWait = 50 * time.Millisecond // 滚动、换了行之后隔这么久看一次
)

// readOn 让列表快到底时自己接着读：more 读下一页（没有了、在读着就什么也不做）。读回来的还不够一屏（只看 agent 的一页里
// 可能一个都没有）就再读一页。
func (p *histPage) readOn(list *wui.ListElement[histKey, histKey], scroll *wui.ScrollState, loading func() bool, more func()) {
	type place struct {
		rows    *histRows
		y, h    float32
		loading bool
	}
	h, busy := hook(), read(loading)
	var stop func()
	wui.OnCleanup(func() {
		if stop != nil {
			stop()
		}
	})
	look := func() { // 隔一会儿看一次，不是等停下来：按着滚动条往下拖也接着读
		if stop != nil {
			return
		}
		stop = h.c.After(histNearWait, func() {
			stop = nil
			if _, end := list.Visible(); end > 0 && end >= len(p.rows.Peek().keys)-histNear {
				if more(); loading() {
					h.changed() // 头部的转圈跟上
				}
			}
		})
	}
	wui.Watch(func() place { return place{p.rows.Get(), scroll.Y(), scroll.MaxY(), busy.Get()} }, func(_, _ place) { look() })
	look()
}

// lanesIn 是仓库 r 的提交图在第 from 到 to 个提交（不含）用到几条泳道，连同从前一个提交接下来的线和"未提交的改动"的虚线。
func lanesIn(r *app.Repo, from, to int) int {
	h, w := app.HistOf(r), 1
	from = max(0, min(from-1, len(h.Graph)))
	for _, row := range h.Graph[from:max(from, min(to, len(h.Graph)))] {
		w = max(w, row.Width())
	}
	if d := dirtyLine(r); d.lane >= 0 && from <= d.head {
		w = max(w, d.lane+1)
	}
	return w
}

// followLanes 让图格的宽（lanes 条泳道）跟着列表里看得见的行：滚动停下 histSettle 才变，免得滚着滚着整列标题左右跳；
// 换了历史（筛选、切分支、接着读）也一样等它摆好。
func (p *histPage) followLanes(r *app.Repo, list *wui.ListElement[histKey, histKey], scroll *wui.ScrollState, lanes *wui.Signal[int]) {
	type place struct {
		rows *histRows
		y, h float32
	}
	h := hook()
	stop := func() {}
	wui.OnCleanup(func() { stop() })
	settle := func() {
		stop()
		stop = h.c.After(histSettle, func() {
			first, end := list.Visible()
			rows := p.rows.Peek()
			if end = min(end, len(rows.at)); first < 0 || first >= end {
				return
			}
			lanes.Set(lanesIn(r, rows.at[first].ci, rows.at[end-1].ci+1))
		})
	}
	wui.Watch(func() place { return place{p.rows.Get(), scroll.Y(), scroll.MaxY()} }, func(_, _ place) { settle() })
}

// at 是 k 现在在哪，不在了是 false。
func (p *histPage) at(k histKey) (histAt, bool) {
	rows := p.rows.Get()
	if i := rows.find(k); i >= 0 {
		return rows.at[i], true
	}
	return histAt{}, false
}

// commit 是行 k（提交、它的文件、日期段头）的提交现在是第几个；-1 是没有：不在了（历史刚换过，这一行马上就拆），或是本地历史打头的段头。
func (p *histPage) commit(k histKey) int {
	at, ok := p.at(k)
	if cs := app.HistOf(k.repo).Commits; ok && at.ci >= 0 && at.ci < len(cs) && cs[at.ci].Hash == k.hash {
		return at.ci
	}
	return -1
}

// readCommit 读行 k 的提交的一样东西：ci 是它现在是第几个。它不在了时还是上次读到的。
func readCommit[T comparable](p *histPage, k histKey, fn func(h *app.History, ci int) T) *wui.Memo[T] {
	var last T
	return read(func() T {
		if ci := p.commit(k); ci >= 0 {
			last = fn(app.HistOf(k.repo), ci)
		}
		return last
	})
}

// label 是读屏念的一行，也是在列表里打字找行时比的。
func (p *histPage) label(k histKey) string {
	return wui.Untrack(func() string {
		if k.kind == rowTail {
			return p.tail.Get()
		}
		h := app.HistOf(k.repo)
		switch k.kind {
		case rowDirty:
			if p.all {
				return i18n.Tf("%s 未提交的改动", k.repo.Name)
			}
			return i18n.T("未提交的改动")
		case rowCompare:
			if h.Compare != nil {
				return compareTitle(k.repo, h.Compare)
			}
		case rowLocal:
			if e, ok := p.local(k); ok {
				return localLabel(e)
			}
		case rowDay:
			if d, ok := p.date(k); ok {
				return groupLabel(d, p.day.Get())
			}
		case rowCommit:
			ci := p.commit(k)
			switch {
			case ci < 0:
			case p.all:
				return k.repo.Name + " " + h.Commits[ci].Subject
			default:
				return h.Commits[ci].Subject
			}
		}
		return k.path
	})
}

// enter 是回车和双击：提交、比较段的标题展开 / 收起（双击的第一下已经切过），文件固定它的 Diff 标签。
func (p *histPage) enter(k histKey) {
	if p.doubled {
		p.doubled = false
		return
	}
	switch k.kind {
	case rowCommit:
		p.toggle(k)
	case rowCompare:
		p.hist.ToggleCompare(k.repo)
	case rowFile, rowCompareFile:
		if ch := p.change(k); ch.Path != "" {
			p.ed.OpenDiff(k.repo, ch, true)
		}
	case rowLocal:
		if e, ok := p.local(k); ok {
			p.hist.OpenLocalCompare(p.hist.LocalAbs(k.repo), e, true)
		}
	}
}

// toggle 展开 / 收起提交 k。
func (p *histPage) toggle(k histKey) {
	ci := p.commit(k)
	switch {
	case ci < 0:
	case p.all:
		p.hist.ToggleAllCommit(app.AllHistRow{Kind: app.AllCommit, Repo: k.repo, CI: ci, File: -1})
	default:
		p.hist.ToggleCommit(k.repo, ci)
	}
}

// files 是文件行 k 所在的提交（比较段）的那些文件。
func (p *histPage) files(k histKey) (fs []git.Change) {
	if h := app.HistOf(k.repo); k.kind == rowFile {
		fs, _ = h.FilesOf(k.hash)
	} else if h.Compare != nil {
		fs = h.Compare.Files
	}
	return fs
}

// change 是文件行 k 的那个文件；不在了（这一行马上就拆）是零值。
func (p *histPage) change(k histKey) git.Change {
	fs := p.files(k)
	if at, ok := p.at(k); ok && at.file < len(fs) && fs[at.file].Path == k.path {
		return fs[at.file]
	}
	return git.Change{}
}

// row 建一行。
func (p *histPage) row(k histKey, r wui.ListRow) {
	switch k.kind {
	case rowCommit:
		p.commitRow(k, r)
	case rowDay:
		p.dayRow(k, r)
	case rowTail:
		p.tailRow(k, r)
	case rowFile, rowCompareFile:
		wui.Column().Children(func() {
			p.lk.row(r, func() {
				if on := p.lk.on(r); k.kind == rowFile {
					p.fileRow(k, on)
				} else {
					p.compareFileRow(k, on)
				}
			})
			p.filesEnd(k)
		})
	default:
		p.lk.row(r, func() {
			on := p.lk.on(r)
			switch k.kind {
			case rowCompare:
				p.compareRow(k, r, on)
			case rowLocal:
				p.localRow(k, r, on)
			case rowDirty:
				if p.all {
					p.repoRow(k, on)
				} else {
					p.dirtyRow(k, on)
				}
			}
		})
	}
}

// titleClick 让点 title（行 r 里提交或比较段的标题那一行）调 toggle，点到已经选着的行也算：方向键、⇧ / ⌘ 点不算，
// 点在下面的详情上也不算（选字、按钮）。双击只切第一下。
func (p *histPage) titleClick(r wui.ListRow, title wui.Element, toggle func()) {
	hit := false
	r.Element().OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress && ev.Button == 0 {
			hit = ev.Clicks == 1 && ev.Mods == 0 && ev.Y < title.LayoutBounds().H
			p.doubled = ev.Clicks == 2
		}
	}).OnClick(func() {
		if hit {
			toggle()
		}
	})
}

// graphPart 是提交的哪一部分的图格。
type graphPart int

const (
	graphSelf  graphPart = iota // 它自己那一行
	graphBelow                  // 它下面的卡片、文件行
	graphAbove                  // 它上面的日期段头
)

// graph 在行左边画提交 k 的图格。
func (p *histPage) graph(k histKey, part graphPart, on func() bool) {
	if p.all {
		return
	}
	graphBox(func() float32 { return p.geo.Get().w }, readCommit(p, k, func(h *app.History, ci int) graphCell {
		g, top := p.geo.Get(), p.top.Get()
		if part == graphAbove {
			ci--
		}
		switch {
		case g.graph && part == graphSelf:
			return commitCell(h, ci, top.head, top.dirty)
		case g.graph:
			return passCell(h, ci, top.dirty)
		case g.dots && part == graphSelf:
			return dotCell(h, ci, top.head)
		case g.dots:
			return dotPassCell(h, ci)
		}
		return graphCell{}
	}), on)
}

// topRow 把 el 做成提交上面的一行（未提交的改动、比较段）：左边留一格和提交行同宽的，有提交图时画 cell，只画点时空着，
// 字和下面的提交标题对齐；几样东西之间 gap。
func (p *histPage) topRow(el wui.Element, gap float32, cell func() graphCell, on func() bool, body func()) {
	el.Style(style.Height(histRowH), style.Align(style.Stretch)).Children(func() {
		p.topGraph(cell, on)
		wui.Row().Style(style.PaddingRight(sidePadR), style.PaddingLeft(p.left), style.Gap(gap), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(body)
	})
}

// topGraph 是 topRow 左边的图格。
func (p *histPage) topGraph(cell func() graphCell, on func() bool) {
	graphBox(func() float32 { return p.geo.Get().w }, wui.NewMemo(func() graphCell {
		if !p.geo.Get().graph {
			return graphCell{}
		}
		return cell()
	}), on)
}

// dayHead 是日期段头（noteFont 半粗灰字）：列表的 Header，滚动时钉在顶上，所以有底色；graph 画左边的图格，可以没有。
func dayHead(text func() string, left func() float32, graph func()) {
	wui.Row().Style(style.Height(sideHeadH), style.Align(style.Stretch), style.NoShrink(true), style.Background(style.Palette.Background)).Children(func() {
		if graph != nil {
			graph()
		}
		wui.Row().Style(style.Padding(4, sidePadR, 0, 0), style.PaddingLeft(left), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			wui.Text(text).Style(style.FontSize(noteFont), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
	})
}

// date 是日期段头 k 下面第一行（提交、本地历史）的时间；不在了是 false。
func (p *histPage) date(k histKey) (time.Time, bool) {
	if k.t != 0 {
		e, ok := p.local(k)
		return e.Time(), ok
	}
	if ci := p.commit(k); ci >= 0 {
		return app.HistOf(k.repo).Commits[ci].Date, true
	}
	return time.Time{}, false
}

// dayRow 是一个日期段头；左边的图格接着上一行的线。
func (p *histPage) dayRow(k histKey, r wui.ListRow) {
	last := ""
	text := read(func() string {
		if d, ok := p.date(k); ok {
			last = groupLabel(d, p.day.Get())
		}
		return last
	})
	r.Element().Label(text)
	graph := func() { p.graph(k, graphAbove, nil) }
	if k.t != 0 { // 本地历史打头，夹在两个提交中间
		graph = func() {
			graphBox(func() float32 { return p.geo.Get().w }, read(func() graphCell { return dotLine(p.localPass(k)) }), nil)
		}
	}
	dayHead(text.Get, p.left, graph)
}

// left 是标题、卡片、文件行的内容离图格（没有图格时离行左边）多远。
func (p *histPage) left() float32 {
	if p.all {
		return sideTextX
	}
	return p.geo.Get().left
}

// fileRow 是展开的提交改的一个文件：文件图标、文件名、灰色的目录、+/− 计数。图标和标题左对齐，
// 像 VS Code 的源代码管理图里提交下面的文件。选中的底和列表的悬停一样铺满整行（连图格），不是从图格右边起：
// 两种底叠在相邻两行上时左边对得齐。
func (p *histPage) fileRow(k histKey, on func() bool) {
	ch := wui.Untrack(func() git.Change { return p.change(k) })
	el := wui.Row().Style(style.Height(histRowH), style.Align(style.Stretch), style.NoShrink(true))
	ctxMenu(el, func(m menu) { p.menus.changeMenu(m, k.repo, ch) })
	el.Children(func() {
		p.graph(k, graphBelow, on)
		wui.Row().Style(style.Grow(1), style.MinWidth(0), style.PaddingRight(sidePadR), style.PaddingLeft(p.left), style.Gap(8), style.Align(style.Center)).Children(func() {
			p.fileLabel(ch, on)
		})
	})
}

// filesEnd 是展开的提交（比较段）最后一个文件下面的一小截空：详情到这里完了，下一行是别的提交。图上的线从它穿过去，
// 选中、悬停的底只在文件那一行上。
func (p *histPage) filesEnd(k histKey) {
	last := func() bool {
		at, ok := p.at(k)
		return ok && at.file == len(p.files(k))-1
	}
	wui.Show(last, func() {
		wui.Row().Style(style.Height(cardGap), style.Align(style.Stretch), style.NoShrink(true), style.Background(theme().Background)).Children(func() {
			if k.kind == rowFile {
				p.graph(k, graphBelow, nil)
			} else {
				p.topGraph(p.dashCell, nil)
			}
		})
	})
}

// fileLabel 是历史里的一个文件：commitFileLabel 的小一号，行数不加粗，让文件名先被看到。
// 状态字母只写不是 M 的（A / D / R……）：提交里的文件大多是改的，+/− 已经说了，省下一列给路径。
func (p *histPage) fileLabel(ch git.Change, on func() bool) {
	changeLabel(p.win.Settings(), ch, on, bodyFont)
	lineCounts(ch, on, 400)
	if ch.Code != 'M' {
		codeLetter(ch.Code, on)
	}
}

// dirtyRow 是历史列表的第一行：工作区里还没提交的改动，字加改动数；有提交图时左边是虚线圈，连到 HEAD。
// 什么时候有这一行见 app 的 uncommittedRow；看工作树的历史时它干净也在（写着干净）。
func (p *histPage) dirtyRow(k histKey, on func() bool) {
	r := k.repo
	now := read(func() int { // 改动数，-1 是还不知道
		if !r.Loaded {
			return -1
		}
		_, n := histHead(r)
		return n
	})
	cell := read(func() graphCell {
		if !p.geo.Get().graph { // 关了提交图
			return graphCell{}
		}
		return uncommittedCell(r, p.top.Get().dirty)
	})
	el := wui.Row().Tooltip(app.Tip(i18n.T("未提交的改动：在侧栏的 Git 栏里看"), "view.git"))
	p.topRow(el, 6, cell.Get, on, func() {
		wui.Text(i18n.T("未提交的改动")).Style(style.FontSize(bodyFont), style.SingleLine(true), style.NoShrink(true))
		wui.Show(func() bool { return now.Get() > 0 }, func() {
			pill(func() string { return strconv.Itoa(now.Get()) }, theme().TextMuted, on)
		})
		wui.Show(func() bool { return now.Get() == 0 }, func() {
			wui.Icon(iconCheck).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted)).Tooltip(i18n.T("工作区干净"))
		})
	})
}

// compareRow 是比较段的标题："abc1234 → HEAD"、几个文件、增删行数，右边 × 不再比较；点它展开 / 收起。
func (p *histPage) compareRow(k histKey, row wui.ListRow, on func() bool) {
	type state struct {
		ends, tip, note string
		add, del        int
		open            bool
	}
	r := k.repo
	var last state
	now := read(func() state {
		if cp := app.HistOf(r).Compare; cp != nil {
			last = state{ends: compareEnds(r, cp), tip: compareTip(cp), open: cp.Open}
			last.add, last.del = lineTotals(cp.Files)
			switch {
			case cp.Loading:
				last.note = i18n.T("读取中…")
			case len(cp.Files) == 0:
				last.note = i18n.T("没有不同")
			default:
				last.note = i18n.Tn("%d 个文件", len(cp.Files))
			}
		}
		return last
	})
	toggle, stop := func() { p.hist.ToggleCompare(r) }, func() { p.hist.ClearCompare(r) }
	el := wui.Row().Tooltip(func() string { return now.Get().tip })
	ctxMenu(el, func(m menu) {
		cp := app.HistOf(r).Compare
		if cp == nil { // 刚没了：什么也不加，菜单不开
			return
		}
		m.Item(foldLabel(cp.Open)).Do(toggle)
		m.Item(i18n.T("不再比较")).Do(stop)
	})
	p.titleClick(row, el, toggle)
	p.topRow(el, 6, p.dashCell, on, func() {
		chevron(iconRow, func() bool { return now.Get().open }, wui.Untrack(now.Get).ends, mutedText(on), toggle)
		wui.Text(func() string { return now.Get().ends }).Style(style.FontSize(bodyFont), style.FontWeight(500), oneLine(), style.Shrink(1))
		wui.Text(func() string { return now.Get().note }).Style(style.FontSize(noteFont), mutedText(on), style.SingleLine(true), style.NoShrink(true))
		wui.DynamicOn(func() [2]int { return [2]int{now.Get().add, now.Get().del} }, func(n [2]int) { plusMinus(n[0], n[1], on, 400) })
		wui.Spacer()
		rowTools(p.lk, func() {
			rowButton(iconClose, i18n.T("不再比较这两个提交"), i18n.T("不再比较这两个提交"), stop)
		})
	})
}

// compareEnds 是比较的两头："abc1234 → HEAD"。
func compareEnds(r *app.Repo, cp *app.Compare) string {
	return endName(r, cp.From.Hash, cp.From.Short) + " → " + endName(r, cp.To.Hash, cp.To.Short)
}

// endName 是比较的一头怎么写：HEAD、它上面的标签或本地分支的名字，都不是就写短哈希。按现在的引用算，不用比较时记下的：
// 又提交了一次，原来的 HEAD 就不叫 HEAD 了。
func endName(r *app.Repo, hash, short string) string {
	if hash == r.Extra.Head {
		return "HEAD"
	}
	for _, t := range r.Tags {
		if t.Hash == hash {
			return t.Name
		}
	}
	for _, b := range r.Branches {
		if b.Hash == hash && !b.Remote {
			return b.Name
		}
	}
	return short
}

// compareFileRow 是比较的两个提交之间改了的一个文件。
func (p *histPage) compareFileRow(k histKey, on func() bool) {
	ch := wui.Untrack(func() git.Change { return p.change(k) })
	el := wui.Row()
	ctxMenu(el, func(m menu) { p.menus.changeMenu(m, k.repo, ch) })
	p.topRow(el, 8, p.dashCell, on, func() { p.fileLabel(ch, on) })
}

// compareTitle 是比较段标题的读屏名："比较 abc1234 → HEAD（3 个文件，+12 −4）"。
func compareTitle(r *app.Repo, cp *app.Compare) string {
	ends := compareEnds(r, cp)
	switch add, del := lineTotals(cp.Files); {
	case cp.Loading:
		return i18n.Tf("比较 %s（读取中…）", ends)
	case len(cp.Files) == 0:
		return i18n.Tf("比较 %s（没有不同）", ends)
	case add+del == 0:
		return i18n.Tn("比较 %s（%d 个文件）", ends, len(cp.Files))
	default:
		return i18n.Tn("比较 %s（%d 个文件，+%d −%d）", ends, len(cp.Files), add, del)
	}
}

// dashCell 是比较段那几行的图格：空白，只让"未提交的改动"连到 HEAD 的虚线穿过去。
func (p *histPage) dashCell() graphCell {
	var c graphCell
	p.top.Get().dirty.span(&c, spanAll)
	return c
}
