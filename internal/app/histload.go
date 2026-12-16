package app

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/graph"
	"github.com/lemoeade/grove/internal/history"
)

// 这个文件是读一遍提交历史：start 在主线程上定好读什么，read 在后台跑 git，apply 回到主线程放进 History。

// histFirstBatch 是头一次读时先摆出来的提交数：整页读完要等，先看到最上面一屏。
const histFirstBatch = 50

// histLoad 是仓库 r 的一次读历史。
type histLoad struct {
	hm    HistMod
	r     *Repo
	h     *History
	gen   int
	scope core.Scope
	at    time.Time // 什么时候开始的

	reset        bool         // 从第一页读起；false 是接着读下一页
	src          histSrc      // 按什么读（read、refs 读完才有）
	q            git.LogQuery // 日期在 read 里才认出来
	hq           HistQuery
	skip, count  int
	keep         string // 读好的历史对着的引用（git.RefStamp）：现在还是这样就不重读；空为一定要读
	listUnpushed bool   // 另外列一遍没推送的（History.unpushed）
	first        int    // 读到几条就先摆出来，0 为不先摆
	early        int    // 先摆出来的首批有几条（主线程上读写）

	selHash, selPath string // 开始时选着的提交和它的文件
	selLocal         int64  // 开始时选着的本地历史那条的 T
}

// histPage 是后台读到的一页历史。
type histPage struct {
	same     bool            // 引用没动，没读
	refs     string          // 读第一页之前的 git.RefStamp
	head     string          // 提交图的泳道 0 留给的 HEAD
	bad      []string        // 认不出的日期
	cs       []git.Commit    // 读到的提交
	unpushed map[string]bool // 当前分支里没推送的（没另列为 nil）
	took     time.Duration
}

// loadHistory 是 LoadHistory；ifMoved 是引用和上次读时一样就留着读好的。
func (hm HistMod) loadHistory(r *Repo, reset, ifMoved bool) {
	h := HistOf(r)
	if r.Plain || h.Loading && !reset {
		return
	}
	ld := &histLoad{hm: hm, r: r, h: h, gen: h.gen.Next(), scope: repoScope(hm.a, r), at: time.Now(), reset: reset}
	h.Loading = true
	ld.saveSel()
	ld.plan(ifMoved)
	hm.repos().readyAsk(r, readyHist)
	core.Go(ld.scope, ld.read, ld.apply)
}

// plan 定读哪几条、要不要重读。
func (ld *histLoad) plan(ifMoved bool) {
	h := ld.h
	ld.q, ld.hq = ld.hm.logQuery(ld.r)
	q := ld.q
	ld.src = histSrc{query: strings.TrimSpace(ld.hm.a.Ws.Hist.Query), path: q.Path, ref: q.Rev, all: q.All, agent: ld.hm.a.Ws.Hist.Agent}
	ld.count = git.LogPage
	if !ld.reset {
		ld.skip = h.src.read
	}
	had := h.src
	had.read, had.refs = 0, ""
	// 按同样的条件重读（仓库变了刷新）：读过几页就重读几页，"再读"读出来的、选在后面几页的提交都还在；换了筛选只读第一页
	if ld.reset && h.Loaded && h.Err == nil && had == ld.src {
		ld.count = max(1, (h.src.read+git.LogPage-1)/git.LogPage) * git.LogPage
		if ifMoved && !q.Narrowed() && ld.hq.After == "" && ld.hq.Before == "" { // 日期可以是相对今天的，照样重读
			ld.keep = h.src.refs
		}
	}
	if ld.reset && ld.count > histFirstBatch && !ld.src.agent && len(h.Commits) == 0 {
		ld.first = histFirstBatch
	}
	// 当前分支的历史（--date-order，和 git.UnpushedN 同一个次序）读到的比仓库 Extra 列的没推送的多：读到几条就列几个，
	// 不然更老的没推送的提交当成推送过（没有"未推送"标记，"在网页上打开"能点、打开是 404）
	plainHead := q.Rev == "" && !q.All && q.Path == "" && len(q.Paths) == 0 && !q.Narrowed()
	ld.listUnpushed = plainHead && ld.r.Extra.HasRemote && ld.skip+ld.count > git.MaxUnpushed
	if ld.listUnpushed && h.unpushed == nil { // 上次读时还不知道有远端，没列
		ld.keep = ""
	}
}

// read 在后台读这一页。
func (ld *histLoad) read(ctx context.Context) (histPage, error) {
	var p histPage
	root, q := ld.r.Root, &ld.q
	if ld.reset {
		// 先记引用再读：读的时候又变了的，下次对不上，会重读
		if p.refs = git.RefStamp(ctx, root); p.refs != "" && p.refs == ld.keep {
			return histPage{same: true}, nil
		}
		if q.All { // 开着"所有分支"时提交图把泳道 0 留给它（看工作树的历史时是那个工作树的 HEAD）
			p.head = git.RevHash(ctx, root, cmp.Or(q.Rev, "HEAD"))
		}
	}
	p.bad = ld.hq.resolveDates(ctx, root, q)
	var err error
	p.cs, err = git.LogStream(ctx, root, ld.skip, ld.count, *q, ld.first, func(early []git.Commit) {
		if ctx.Err() == nil {
			ld.scope.Up(func() { ld.showEarly(early, p.head) })
		}
	})
	if err == nil && ld.listUnpushed {
		p.unpushed, _, _ = git.UnpushedN(ctx, root, ld.skip+ld.count) // 读不了就算了：退回 Extra 列的那些
	}
	p.took = time.Since(ld.at)
	return p, err
}

// showEarly 先摆出首批提交（整页还在读）；列表里已经有东西就不动它。
func (ld *histLoad) showEarly(cs []git.Commit, head string) {
	if ld.stale() || len(ld.h.Commits) > 0 {
		return
	}
	ld.h.Commits, ld.early = cs, len(cs)
	ld.resetGraph(head)
	ld.growGraph(cs)
}

// apply 把读到的放进 History。
func (ld *histLoad) apply(p histPage, err error) {
	h, r, hm := ld.h, ld.r, ld.hm
	if ld.stale() {
		return
	}
	hm.repos().readyStep(r, readyHist, p.took)
	h.Loading = false
	if p.same { // 提交还是那些，本地历史可能多了
		hm.readLocal(r)
		ld.restoreSel()
		hm.findWanted(r)
		return
	}
	ld.src.read, ld.src.refs = h.src.read, h.src.refs
	h.Loaded, h.Err, h.BadDates, h.src = true, err, p.bad, ld.src
	if err != nil {
		h.want.hash = ""
		if ld.early > 0 && len(h.Commits) == ld.early {
			h.src.read = ld.early // 首批已经摆出来了："再读"从它们后面接，不然前几十条重复
		}
		return
	}
	cs := p.cs
	if ld.src.agent { // 只看 agent 写的：读一页再筛，提交不连续，和搜索一样不算提交图
		cs = slices.DeleteFunc(cs, func(c git.Commit) bool { return c.Agent == "" })
	}
	if ld.reset || p.unpushed != nil {
		h.unpushed = p.unpushed // 列的是读到的全部（skip+count 个）：接着读的那页也换掉整份
	}
	if ld.reset {
		h.src.read, h.src.refs, h.Commits = len(p.cs), p.refs, cs
		ld.resetGraph(p.head)
		hm.readLocal(r)
	} else {
		h.src.read += len(p.cs)
		h.Commits = append(h.Commits, cs...)
	}
	ld.growGraph(cs)
	h.Done = len(p.cs) < ld.count
	if ld.reset {
		h.foldMissing()
		ld.restoreSel()
	}
	hm.findWanted(r)
}

// stale 是这次读作废了：又读了一遍，或仓库移除了。
func (ld *histLoad) stale() bool { return !ld.h.gen.Is(ld.gen) || ld.r.Gone() }

// resetGraph 从头算提交图，泳道 0 留给 head（空为不留）。
func (ld *histLoad) resetGraph(head string) {
	ld.h.Graph, ld.h.GraphW, ld.h.lanes = nil, 0, graph.Lanes{}
	ld.h.lanes.Reserve(head)
}

// growGraph 给刚放到 Commits 末尾的 cs 接着算提交图；搜索、文件历史里的提交不连续，没有提交图。
// 上一页的 Lanes 接着用：汇入时会改上一页最后一行的 Edges（Graph 里存的就是那一份）。
func (ld *histLoad) growGraph(cs []git.Commit) {
	h := ld.h
	if ld.src.agent || ld.q.Narrowed() || ld.q.Path != "" || len(h.Graph) != len(h.Commits)-len(cs) {
		return
	}
	for _, c := range cs {
		row := h.lanes.Next(c.Hash, c.Parents)
		h.Graph = append(h.Graph, row)
		h.GraphW = max(h.GraphW, row.Width())
	}
}

// foldMissing 收起不在新读的里面了的提交（换了筛选、改写了历史）；还在的不用重读文件（提交不会变）。
func (h *History) foldMissing() {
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
}

// saveSel 记下现在选着的提交、文件或本地历史：读完还在就还选着它。
func (ld *histLoad) saveSel() {
	h := ld.h
	ci, file := histKey(ld.r)
	switch {
	case ci == LocalRow && file >= 0 && file < len(h.Local):
		ld.selLocal = h.Local[file].T
	case ci >= 0:
		ld.selHash = h.Commits[ci].Hash
		if fs, ok := h.FilesOf(ld.selHash); ok && file >= 0 && file < len(fs) {
			ld.selPath = fs[file].Path
		}
	}
}

func (ld *histLoad) restoreSel() {
	h := ld.h
	if ld.selHash != "" {
		file := -1
		if fs, ok := h.ShownFiles(ld.selHash); ok && ld.selPath != "" {
			file = slices.IndexFunc(fs, func(c git.Change) bool { return c.Path == ld.selPath })
		}
		setHistSel(ld.r, slices.IndexFunc(h.Commits, func(c git.Commit) bool { return c.Hash == ld.selHash }), file)
	}
	if ld.selLocal != 0 {
		setHistSel(ld.r, LocalRow, slices.IndexFunc(h.Local, func(e history.Entry) bool { return e.T == ld.selLocal }))
	}
}
