package ui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是右栏历史的"所有仓库"视图：有改动的仓库各一行，再是各仓库的提交按时间合并。没有提交图，每行左边一个仓库圆点。

const (
	allDotLeft   = 8                                 // 圆点离行左边多远
	allDotGap    = 6                                 // 标题离圆点多远
	allTitleLeft = allDotLeft + histDotD + allDotGap // 标题离行左边多远：卡片、文件行和它对齐
)

// allMods 是有改动的仓库那一行的右键菜单要的。
type allMods struct {
	repos  app.ReposMod
	search app.SearchMod
	term   app.TermMod
	tree   app.TreeMod
	wt     app.WtMod
}

// allRepos 是"所有仓库"视图。
func (p histPage) allRepos(actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod) {
	p.all, p.day, p.mods = true, today(), allMods{actRepos, actSearch, actTerm, actTree, actWt}
	p.rows = histRowsOf(p.hist.AllHistRows, allRows)
	h := hook()
	loading := p.hist.AllHistLoading
	onBeat(func() {
		was := loading()
		if p.hist.EnsureAllHistory(); loading() != was {
			h.changed() // 头部的转圈跟上
		}
	})
	const (
		list    = iota
		reading // 还在读：先空着
		later   // 读到的几页里没有对得上的（只看 agent 的是读完一页再筛），后面还有：给"再读"
		nomatch
		none
	)
	more := func(shown func() int) {
		moreRow(shown, i18n.T("每个仓库各读一页再按时间合并；有仓库那一页读完了，后面的等再读一页才排得准"), func() {
			if !loading() {
				p.hist.LoadMoreAllHistory()
			}
		})
	}
	type view struct {
		state int
		order string // 仓库的顺序：圆点、胶囊的颜色照它，换了整张列表重做
	}
	remake(func() view {
		filtered := strings.TrimSpace(p.wsp.Hist.Query) != "" || p.wsp.Hist.Agent
		switch {
		case len(p.rows.Get().keys) > 0:
			var order strings.Builder
			for _, r := range p.wsp.Repos {
				order.WriteString(r.Root + "\n")
			}
			return view{list, order.String()}
		case loading() || p.wsp.AnyLoading():
			return view{state: reading}
		case filtered && !p.hist.AllHistDone():
			return view{state: later}
		case filtered:
			return view{state: nomatch}
		}
		return view{state: none}
	}, func(v view) {
		switch v.state {
		case list:
			p.list(app.ListAllHist, nil, wsOf(p.win, p.wsp).scroll(app.ListAllHist), actWin, p.hist.OnAllHistSelected)
			when(func() bool { return !p.hist.AllHistDone() }, func() {
				more(func() int { _, n := p.hist.AllHistRowsWithShown(); return n })
			})
		case later:
			histNote(i18n.T("没有对得上的提交"))
			wui.Spacer().Style(style.Grow(1))
			more(func() int { return 0 })
		case nomatch:
			message(iconHistory, i18n.T("没有对得上的提交"), "", style.Palette.TextMuted)
		case none:
			message(iconHistory, i18n.T("还没有提交"), "", style.Palette.TextMuted)
		}
	})
}

// allRows 是"所有仓库"的行换成按 histKey 认的。
func allRows(rows []app.AllHistRow) *histRows {
	out := &histRows{keys: make([]histKey, len(rows)), at: make([]histAt, len(rows))}
	var prev *app.Repo // 上一个提交的仓库
	for i, row := range rows {
		k, at := histKey{repo: row.Repo, path: row.Title}, histAt{ci: row.CI, file: row.File}
		switch row.Kind {
		case app.AllHeader:
			k.kind = rowHead
		case app.AllDirty:
			k.kind = rowDirty
		case app.AllDay:
			k.kind, k.hash = rowDay, row.Commit().Hash
		case app.AllFile:
			k.kind, k.hash, k.path = rowFile, row.Commit().Hash, app.HistOf(row.Repo).FileAt(row.CI, row.File).Path
		case app.AllCommit:
			k.kind, k.hash = rowCommit, row.Commit().Hash
			at.turn, prev = row.Repo != prev, row.Repo
		}
		out.keys[i], out.at[i] = k, at
	}
	return out
}

// allHead 是"未提交的改动""提交"两段的段头；"提交"那个只是一条细线，和上面那段分开。
func allHead(title string) {
	t := theme()
	if title != i18n.T("未提交的改动") {
		wui.Box().Style(style.Height(9), style.Background(t.Background)).Draw(func(p *wui.Painter, rc wui.Rect) {
			p.Fill(wui.Rect{X: rc.X + 8, Y: rc.Y + 4, W: rc.W - 16, H: 1}, cardLine(t), 0)
		})
		return
	}
	wui.Row().Style(style.Height(histDayH), style.Padding(0, 8), style.Align(style.Center), style.Background(t.Background)).Children(func() {
		wui.Text(title).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(t.TextMuted), style.SingleLine(true))
	})
}

// repoRow 是有改动的一个仓库：圆点、名字、改动数。
func (p *histPage) repoRow(k histKey, on func() bool) {
	r, m := k.repo, p.mods
	el := wui.Row().Style(style.Height(histRowH()), style.PaddingRight(8), style.PaddingLeft(allDotLeft), style.Gap(allDotGap), style.Align(style.Center)).Tooltip(i18n.T("在侧栏的 Git 栏里看这个仓库"))
	ctxMenu(el, func(mn menu) {
		repoMenu(p.win, p.wsp, p.act, p.git, p.hist, p.ops, m.repos, m.search, m.term, m.tree, m.wt, mn, r, false)
	})
	el.Children(func() {
		repoDot(p.wsp.Repos, r, on)
		wui.Text(read(func() string { return r.Name })).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0)).Tooltip(read(func() string { return changeSummary(r.Status) }))
		pill(read(func() string { return strconv.Itoa(r.Status.Count) }), theme().Warning, on)
	})
}

// repoChip 是一行右边写着仓库名的胶囊：仓库颜色（和左边的圆点、文件树里的一样）的淡底、深一点的字。
func repoChip(repos []*app.Repo, r *app.Repo, on func() bool) {
	t := theme()
	col := repoColor(repos, t, r)
	wui.Row().Style(style.Padding(1, 6), style.Radius(999), style.NoShrink(true), style.MaxWidth(96), style.Dynamic(func() style.Attr {
		if on != nil && on() {
			return style.Of(style.Background(t.AccentText.Alpha(0.18)), style.TextColor(t.AccentText))
		}
		return style.Of(style.Background(col.Alpha(0.22)), style.TextColor(col.MixOklab(t.Text, 0.35)))
	})).Tooltip(r.Root).Children(func() {
		wui.Text(read(func() string { return r.Name })).Style(style.FontSize(11), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
	})
}
