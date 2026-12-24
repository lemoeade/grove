package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// 以前搜过的、找过的词：搜索页的最近搜索（搜索框空着时的表、框里的 ↑ ↓）和查找条的 ↑ ↓。连同当时的开关一起记。

// MaxSearches 是最近搜索、查找条以前找过的各最多记几条（state.json 的 "searchHistory"、"findHistory"，所有窗口共用，最近的在前）。
const MaxSearches = 20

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
	sm.note(&sm.a.W.Shared.SearchHistory, EntryOf(q))
}

// NoteFind 把编辑器、Diff 的查找条里的字和开关记到以前找过的最前面（和最近搜索分开记，规则一样）：↩ 跳了、换了、关了时。
func (sm SearchMod) NoteFind(e workspace.SearchEntry) { sm.note(&sm.a.W.Shared.FindHistory, e) }

// FindHistory 是查找条里以前找过的，最近的在前。
func (sm SearchMod) FindHistory() []workspace.SearchEntry { return sm.a.W.Shared.FindHistory }

func (sm SearchMod) note(hist *[]workspace.SearchEntry, e workspace.SearchEntry) {
	if e.Text == "" || len(*hist) > 0 && (*hist)[0] == e {
		return
	}
	rest := slices.DeleteFunc(slices.Clone(*hist), func(h workspace.SearchEntry) bool { return h == e })
	*hist = append([]workspace.SearchEntry{e}, rest[:min(len(rest), MaxSearches-1)]...)
	sm.a.MarkDirty()
}

// RecentWalk 是在一个框里用 ↑ ↓ 翻以前的词（搜索页、查找条）：翻到第几条，和开始翻之前框里的。
type RecentWalk struct {
	pos   int // 从 1 起，0 是没在翻
	start workspace.SearchEntry
}

// Step 是 ↑（dir 1，更早的）/ ↓（dir -1，更近的）：hist 是以前的词（最近的在前），now 是框里现在的，返回框里该换成什么。
// 翻过最近那条再按 ↓ 回到开始翻之前的；没在翻时按 ↓、一条都没有时返回假。
func (w *RecentWalk) Step(hist []workspace.SearchEntry, now workspace.SearchEntry, dir int) (workspace.SearchEntry, bool) {
	if w.pos == 0 {
		if dir < 0 || len(hist) == 0 {
			return now, false
		}
		w.start = now
	}
	next := w.pos + dir
	if next == 1 && dir > 0 && hist[0] == w.start && len(hist) > 1 {
		next = 2 // 框里就是最近那条：↑ 直接到上一条
	}
	if w.pos = min(next, len(hist)); w.pos == 0 { // 夹住：到头了，或者翻着的时候别的窗口去掉了几条、全清了
		return w.start, true
	}
	return hist[w.pos-1], true
}

// Stop 是不翻了（框里打了字）：下一次 ↑ 从最近那条起。
func (w *RecentWalk) Stop() { w.pos = 0 }

// useQuery 把框里换成 q（字和开关、包含 / 排除）；包含 / 排除那一块收着时，它们在搜索框下面的小标签上。
func (sm SearchMod) useQuery(q search.Query) { sm.st().Query = q }

// SearchSubmitted 是搜索框里的回车：立刻搜，记进最近搜索。
func (sm SearchMod) SearchSubmitted() {
	sm.st().hist.Stop()
	sm.noteSearch(sm.st().Query)
	sm.SearchNow()
}

// SearchEdited 是用户在搜索框里改了字：不再是翻最近搜索。
func (sm SearchMod) SearchEdited() {
	sm.st().hist.Stop()
	sm.SearchChanged()
}

// StepSearch 是搜索框里的 ↑（dir 1，更早的）/ ↓（dir -1，更近的）：翻最近搜索（连开关、包含 / 排除一起换），每翻一条就搜。
// 翻过最近那条再按 ↓ 回到开始翻之前框里的字和开关；没在翻时 ↓ 返回 false（交给"进结果列表"）。
func (sm SearchMod) StepSearch(dir int) bool {
	now := EntryOf(sm.st().Query)
	e, ok := sm.st().hist.Step(sm.a.W.Shared.SearchHistory, now, dir)
	if ok && e != now {
		sm.useQuery(queryOf(e))
		sm.SearchNow()
	}
	return ok
}

// UseSearch 用最近搜索里的第 i 条搜（搜索框空着时下面那张表）：开关、包含 / 排除也换成它的。
func (sm SearchMod) UseSearch(i int) {
	if i < 0 || i >= len(sm.a.W.Shared.SearchHistory) {
		return
	}
	sm.useQuery(queryOf(sm.a.W.Shared.SearchHistory[i]))
	sm.st().hist.Stop()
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
