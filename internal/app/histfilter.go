package app

import (
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是右栏历史的筛选：搜索框（提交信息、作者、哈希，查询语法见 histquery.go）、"所有分支"和"提交图"开关（记进 state.json）、
// 文件历史（右键文件"查看文件历史"，只看动过它的提交，按仓库记）。筛选变了就按新的条件重读。

// HistDebounce 是历史搜索框停止敲字后多久重读。
const HistDebounce = 250 * time.Millisecond

// histQueryCache 缓存最近一次 ParseHistQuery 的结果，避免 HistQueryErr 每帧重复拆词跑日期正则。
type histQueryCache struct {
	valid  bool
	raw    string
	parsed HistQuery
}

// parseQuery 解析去空白后的查询词并缓存在 HistPanel 上（Bad 截断容量防止调用方 append 串改缓存）。
func (hm HistMod) parseQuery(raw string) HistQuery {
	c := &hm.a.Ws.Hist.qCache
	if c.valid && c.raw == raw {
		return c.parsed
	}
	q := ParseHistQuery(raw)
	q.Bad = slices.Clip(q.Bad)
	*c = histQueryCache{valid: true, raw: raw, parsed: q}
	return q
}

// logQuery 是读这个仓库的历史时用的筛选，日期还没认（hq.resolveDates 在后台填）。
func (hm HistMod) logQuery(r *Repo) (git.LogQuery, HistQuery) {
	h := HistOf(r)
	q := git.LogQuery{All: hm.a.W.Lay.HistBranches, Path: h.Path, Follow: h.Path != "" && !h.PathDir, Rev: h.At.Ref}
	hq := hm.parseQuery(strings.TrimSpace(hm.a.Ws.Hist.Query))
	hq.apply(&q)
	return q, hq
}

// HistFiltered 是这个仓库的历史现在有筛选（搜索、只看 agent 或文件历史；所有分支不算，它是另一种看法）。
func (hm HistMod) HistFiltered(r *Repo) bool {
	return strings.TrimSpace(hm.a.Ws.Hist.Query) != "" || hm.a.Ws.Hist.Agent || HistOf(r).Path != ""
}

// HistQueryErr 是搜索框下面那行小字：查询里看不懂的日期（写错的 yyyy-mm-dd 马上有；git 也认不出的读完才有），没有为空。
func (hm HistMod) HistQueryErr() string {
	raw := strings.TrimSpace(hm.a.Ws.Hist.Query)
	if raw == "" {
		return ""
	}
	bad := hm.parseQuery(raw).Bad
	for _, r := range hm.a.Ws.Repos {
		if h := HistOf(r); h.src.query == raw {
			for _, d := range h.BadDates {
				if !slices.Contains(bad, d) {
					bad = append(bad, d)
				}
			}
		}
	}
	if len(bad) == 0 {
		return ""
	}
	return i18n.Tf("日期看不懂：%s", i18n.List(bad))
}

// HistQueryChanged 在历史搜索框的字变了之后调：停 HistDebounce 再按新的字重读读过的历史。
func (hm HistMod) HistQueryChanged() {
	hm.a.Ws.Hist.typing.kick(hm.a.W.Update, HistDebounce, hm.ReloadHistories)
}

// ReloadHistories 按现在的筛选重读每个读过（或正在读）历史的仓库；回车、开关变了时直接调。
func (hm HistMod) ReloadHistories() {
	hm.a.Ws.Hist.typing.stop()
	q := strings.TrimSpace(hm.a.Ws.Hist.Query)
	for _, r := range hm.a.Ws.Repos {
		if h := HistOf(r); (h.Loaded || h.Loading) && (h.src.query != q || h.src.all != hm.a.W.Lay.HistBranches || h.src.agent != hm.a.Ws.Hist.Agent || h.src.path != h.Path || h.src.ref != h.At.Ref) {
			hm.LoadHistory(r, true)
		}
	}
}

// ToggleHistBranches 切换右栏历史的"所有分支"（本地、远程分支和标签），记进 state.json。
func (hm HistMod) ToggleHistBranches() {
	hm.a.W.Lay.HistBranches = !hm.a.W.Lay.HistBranches
	hm.a.MarkDirty()
	hm.ReloadHistories()
}

// ToggleHistAgent 切换右栏历史的"只看 agent 写的"（Commit.Agent 不空的提交），和搜索、所有分支叠加。
// 只在这个窗口里记着，不进 state.json（和搜索词一样）。
func (hm HistMod) ToggleHistAgent() {
	hm.a.Ws.Hist.Agent = !hm.a.Ws.Hist.Agent
	hm.ReloadHistories()
}

// ToggleHistGraph 开关右栏历史的提交图，记进 state.json。图是读历史时就算好的，不用重读。
func (hm HistMod) ToggleHistGraph() {
	hm.a.W.Lay.HistNoGraph = !hm.a.W.Lay.HistNoGraph
	hm.a.MarkDirty()
}

// HistGraph 是这个仓库的历史这会儿画不画提交图：开关开着，读的时候没有搜索词、也不是文件历史。
func (hm HistMod) HistGraph(r *Repo) bool {
	return !hm.a.W.Lay.HistNoGraph && HistOf(r).HasGraph()
}

// HistDots 是这个仓库的历史画圆点代替提交图：开关开着，但读的时候有搜索词或是文件历史——提交不连续，泳道没意义，
// 每个提交左边一个点，相邻两行在完整历史里是父子（DotLink）才连一条短线。
func (hm HistMod) HistDots(r *Repo) bool {
	return !hm.a.W.Lay.HistNoGraph && !r.Plain && len(HistOf(r).Commits) > 0 && !HistOf(r).HasGraph()
}

// DotLink 是搜出来挨着的两个提交（above 在上）在完整历史里是父子：above 的 Parents 里有 below。
func DotLink(above, below git.Commit) bool { return slices.Contains(above.Parents, below.Hash) }

// DotLinks 是右栏历史（当前仓库）第 ci 个提交的圆点和上 / 下一个提交连不连（HistDots 时用）。
func (h *History) DotLinks(ci int) (up, down bool) {
	cs := h.Commits
	up = ci > 0 && DotLink(cs[ci-1], cs[ci])
	down = ci+1 < len(cs) && DotLink(cs[ci], cs[ci+1])
	return up, down
}

// AllHistLinks 是"所有仓库"视图第 i 行（AllCommit；AllFile 算它那个提交）和上 / 下一个提交行连不连：得是同一个仓库，
// 画提交图时是它历史里挨着的两个提交（CI 差 1；别的仓库的行插在中间就断开，段与段之间不连），画圆点时是父子（DotLink）。
// 中间隔着的展开文件行和日期段头不算，隔着"提交"段头就不连。
func (hm HistMod) AllHistLinks(rows []AllHistRow, i int) (up, down bool) {
	row := rows[i]
	link := func(above, below AllHistRow) bool {
		if above.Repo != below.Repo {
			return false
		}
		if hm.HistGraph(above.Repo) {
			return below.CI == above.CI+1
		}
		return DotLink(above.Commit(), below.Commit())
	}
	near := func(from, step int) (AllHistRow, bool) {
		for j := from; j >= 0 && j < len(rows) && rows[j].Kind != AllHeader && rows[j].Kind != AllDirty; j += step {
			if rows[j].Kind == AllCommit {
				return rows[j], true
			}
		}
		return AllHistRow{}, false
	}
	if row.Kind == AllCommit {
		if above, ok := near(i-1, -1); ok {
			up = link(above, row)
		}
	}
	if below, ok := near(i+1, 1); ok {
		down = link(row, below)
	}
	return up, down
}

// ShowFileHistory 在右栏只看这个仓库里动过 rel 的提交（文件跟着重命名往前找），切到"当前仓库"视图。
func (hm HistMod) ShowFileHistory(r *Repo, rel string, dir bool) {
	hm.ClearLocalPath()
	hm.a.UseRepo(r)
	HistOf(r).Path, HistOf(r).PathDir = rel, dir
	hm.a.W.Lay.HistAll, hm.a.W.Lay.RightBar = false, true
	hm.a.MarkDirty()
	hm.LoadHistory(r, true)
}

// docHistory 是标签 d 的文件历史看哪个仓库的哪个文件：文件、某次提交里的版本、一项变更的 Diff；
// 别的标签、普通文件夹里的、没跟踪的没有（ok 为 false）。
func (hm HistMod) docHistory(d *docs.Doc) (r *Repo, rel string, ok bool) {
	if d == nil || d.Root == "" {
		return nil, "", false
	}
	switch {
	case d.FromGit():
		rel = d.Change.Path
	case d.IsFile():
		rel = d.Rel
	}
	r = hm.a.RepoFor(d.Root)
	if rel == "" || r == nil || r.Plain || ChangedIn(r, rel) == '?' {
		return nil, "", false
	}
	return r, rel, true
}

// CanShowDocHistory 是标签 d 有文件历史可看（file.history、标签右键）。
func (hm HistMod) CanShowDocHistory(d *docs.Doc) bool {
	_, _, ok := hm.docHistory(d)
	return ok
}

// ShowDocHistory 在右栏看标签 d 那个文件的历史。
func (hm HistMod) ShowDocHistory(d *docs.Doc) {
	if r, rel, ok := hm.docHistory(d); ok {
		hm.ShowFileHistory(r, rel, false)
	}
}

// ClearFileHistory 去掉文件历史的筛选（右栏里那个胶囊上的 ×）。
func (hm HistMod) ClearFileHistory(r *Repo) {
	if HistOf(r).Path == "" {
		return
	}
	HistOf(r).Path, HistOf(r).PathDir = "", false
	if HistOf(r).Loaded || HistOf(r).Loading {
		hm.LoadHistory(r, true)
	}
}

// ClearHistQuery 清掉历史搜索框里的字，按不筛重读（搜索框收起时）；本来就空什么都不做。
func (hm HistMod) ClearHistQuery() {
	if hm.a.Ws.Hist.Query != "" {
		hm.a.Ws.Hist.Query = ""
		hm.ReloadHistories()
	}
}
