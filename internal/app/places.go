package app

import (
	"path"
	"path/filepath"
	"slices"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是列在侧栏搜索页里的引用和实现：语言服务器给的，或者没有服务器时按名字搜出来的。它是另一份 SearchState，行、
// 排除、F4、编辑器里的标记都和搜索结果一样；用户自己的搜索原样放着，“回到搜索”就是它。找是 langclient 的事。

// SearchPages 是侧栏的搜索页记着的两份：用户自己的搜索，和找到的引用、实现（开着时显示它）。
type SearchPages struct {
	SearchState
	places placesState
}

func (p *SearchPages) close() {
	p.SearchState.close()
	p.places.found.close()
}

// SearchView 是用户自己的搜索，PlacesView 是找到的引用、实现。
func (ws *Workspace) SearchView() *SearchState { return &ws.Search.SearchState }
func (ws *Workspace) PlacesView() *SearchState { return &ws.Search.places.found }

// placesState 是找到的引用、实现；ask 为 nil 是没开着（搜索页是用户自己的搜索）。
type placesState struct {
	found SearchState
	ask   *langclient.PlacesAsk
	decl  map[langclient.PlaceLine]bool // 哪几行是定义
	stale string                        // 列不出来了：为什么
}

// Places 是管找到的引用、实现那一份的 SearchMod：State 是它的结果，打开、排除、收起、复制都对它做。
func (sm SearchMod) Places() SearchMod { return SearchMod{a: sm.a, places: true} }

// Shown 是搜索页现在显示的那一份。
func (sm SearchMod) Shown() SearchMod {
	if sm.PlacesOpen() {
		return sm.Places()
	}
	return SearchMod{a: sm.a}
}

// PlacesOpen 是搜索页显示的是找到的引用、实现。
func (sm SearchMod) PlacesOpen() bool { return sm.a.Ws.Search.places.ask != nil }

// List 是这一份结果在界面上是哪个列表。
func (sm SearchMod) List() ListID {
	if sm.places {
		return ListPlaces
	}
	return ListSearch
}

// PlacesTitle 是那一页的标题：“Serve 的引用”。
func (sm SearchMod) PlacesTitle() string {
	pl := sm.a.Ws.Search.places.ask
	switch {
	case pl == nil:
		return ""
	case pl.Kind == langclient.Implementations:
		return i18n.Tf("%s 的实现", pl.Word)
	}
	return i18n.Tf("%s 的引用", pl.Word)
}

// PlacesStale 是列不出来了的原因（等的时候文件改了），空的是没有这回事。
func (sm SearchMod) PlacesStale() string { return sm.a.Ws.Search.places.stale }

// IsDecl 是第 i 处在定义那一行上。
func (sm SearchMod) IsDecl(i int) bool {
	if ms := sm.st().Res.Matches; sm.places && i < len(ms) {
		return sm.a.Ws.Search.places.decl[langclient.PlaceLine{Root: ms[i].Root, Path: ms[i].Path, Line: ms[i].Line}]
	}
	return false
}

// MatchPath 是结果 m 的文件写成什么；仓库外的（引用列到了依赖里）是从 ~ 起的整条路径。
func MatchPath(repos []*Repo, m search.Match) string {
	if m.Repo == "" {
		return files.Tilde(filepath.Join(m.Root, filepath.FromSlash(m.Path)))
	}
	return repo.Path(repos, m.Repo, m.Path)
}

// placesBy 是结果是谁给的，前面带 " · "；用户自己的搜索是空的。
func (sm SearchMod) placesBy() string {
	pl := sm.a.Ws.Search.places.ask
	switch {
	case !sm.places || pl == nil:
		return ""
	case pl.Server == "":
		return i18n.T(" · 按名字搜的")
	}
	return " · " + pl.Server
}

// placesNone 是一处都没有时写的。
func (sm SearchMod) placesNone() string {
	if pl := sm.a.Ws.Search.places.ask; pl != nil {
		return i18n.Tf("没找到 %s 的引用", pl.Word)
	}
	return ""
}

// openPlaces 换成 pl 这一次，侧栏翻到搜索页；原来那次的结果、排除的都不要了。
func (sm SearchMod) openPlaces(pl *langclient.PlacesAsk) {
	sm.dropPlaces()
	p := &sm.a.Ws.Search.places
	p.ask, p.found.Running = pl, true
	sm.a.Ed().ShowSidebar(workspace.ModeSearch)
}

// dropPlaces 停下来、清掉；请求号、版本接着往上数（晚回来的搜索、编辑器里的标记按它们认）。
func (sm SearchMod) dropPlaces() {
	p := &sm.a.Ws.Search.places
	p.found.close()
	p.found.gen.Cancel()
	gen, ver := p.found.gen, p.found.ver
	*p = placesState{}
	p.found.gen, p.found.ver = gen, ver+1
}

// closePlaces 是搜索页回到用户自己的搜索：还在找的不等了。
func (sm SearchMod) closePlaces() {
	if sm.PlacesOpen() {
		sm.a.LSP().DropPlaces()
		sm.dropPlaces()
	}
}

// BackToSearch 是“回到搜索”：搜索页还是刚才的样子，键盘给搜索框。
func (sm SearchMod) BackToSearch() {
	sm.closePlaces()
	sm.a.Win().RequestFocus(FocusSearch)
}

// FindPlacesAgain 再找一次（页签那一行的“再找一次”，和文件改了、列不出来时的那个）。
func (sm SearchMod) FindPlacesAgain() {
	p := &sm.a.Ws.Search.places
	switch pl := p.ask; {
	case pl == nil || p.found.Running || pl.Again():
	case pl.Server == "":
		sm.Places().search(p.found.resQ.Limit, true)
	default:
		sm.a.SayNot(i18n.Tf("%s 关了：打开它，光标放在 %s 上再找", path.Base(pl.From.Path), pl.Word))
	}
}

// findingPlaces 是开始找了：结果来之前那一页就开着。
func (sm SearchMod) findingPlaces(pl *langclient.PlacesAsk) { sm.openPlaces(pl) }

// placesByName 是没有服务器时按名字搜（整词、区分大小写、同一种语言的文件，整个工作区）。
func (sm SearchMod) placesByName(pl *langclient.PlacesAsk) {
	sm.openPlaces(pl)
	sm.a.Ws.Search.places.found.Query = placesQuery(pl)
	sm.Places().search(0, false)
}

func placesQuery(pl *langclient.PlacesAsk) search.Query {
	return search.Query{Text: pl.Word, CaseSensitive: true, WholeWord: true, Include: pl.Include}
}

// showPlaces 列出服务器给的 ms。
func (sm SearchMod) showPlaces(pl *langclient.PlacesAsk, ms []search.Match, more bool) {
	p := &sm.a.Ws.Search.places
	if p.ask != pl {
		return
	}
	p.found.Running = false
	q := placesQuery(pl) // 开成搜索编辑器时的名字、重新搜的词
	if more {
		q.Limit = len(ms)
	}
	p.found.show(search.Result{Matches: ms, Truncated: more}, q)
	p.found.Query, p.found.matcher = p.found.resQ, nil // 不是搜出来的：不跟着磁盘重搜，没有更多可读
	sm.Places().placesListed()
}

// placesListed 是刚列出来：选中按下时光标处的那一处，人还停在那里就把键盘给列表，↑ ↓ 就能一处一处看。
func (sm SearchMod) placesListed() {
	s, pl := sm.st(), sm.a.Ws.Search.places.ask
	if pl == nil {
		return
	}
	sm.a.Win().ListDo(ListPlaces, ScrollStart, 0)
	if i := slices.IndexFunc(s.Res.Matches, func(m search.Match) bool { return keyOf(m) == keyOf(pl.From) }); i >= 0 {
		s.pickRow(s.rowOf(i))
		sm.a.Win().ListDoAt(ListPlaces, ScrollIntoView, s.SelRow)
	}
	if len(s.Rows) > 0 && pl.Here() {
		sm.a.Win().RequestFocus(FocusResults)
	}
}

// placesStale 是列不出来了：结果的位置对不上了。
func (sm SearchMod) placesStale(pl *langclient.PlacesAsk, why string) {
	if p := &sm.a.Ws.Search.places; p.ask == pl {
		p.found.Running, p.stale = false, why
	}
}

// markDecls 标出哪几行是定义。
func (sm SearchMod) markDecls(pl *langclient.PlacesAsk, lines []langclient.PlaceLine) {
	p := &sm.a.Ws.Search.places
	if p.ask != pl {
		return
	}
	p.decl = make(map[langclient.PlaceLine]bool, len(lines))
	for _, l := range lines {
		p.decl[l] = true
	}
	p.found.ver++ // 列表按它决定要不要重读
}
