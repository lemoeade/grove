package ui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是右栏历史的"所有仓库"视图：有改动的仓库各一行，再是各仓库的提交按时间合并。没有提交图，每行右边写仓库的全名。

// allLeft 是标题离行左边多远：仓库名、卡片、文件行和它对齐。
const allLeft = 8

// allRepos 是"所有仓库"视图。
func (p histPage) allRepos() {
	p.all, p.day = true, today()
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
	remake(func() int {
		filtered := strings.TrimSpace(p.wsp.Hist.Query) != "" || p.wsp.Hist.Agent
		switch {
		case len(p.rows.Get().keys) > 0:
			return list
		case loading() || p.wsp.AnyLoading():
			return reading
		case filtered && !p.hist.AllHistDone():
			return later
		case filtered:
			return nomatch
		}
		return none
	}, func(state int) {
		switch state {
		case list:
			p.list(app.ListAllHist, nil, wsOf(p.win, p.wsp).scroll(app.ListAllHist), p.hist.OnAllHistSelected)
			when(func() bool { return !p.hist.AllHistDone() }, func() {
				more(func() int { return app.AllHistShown(p.hist.AllHistRows()) })
			})
		case later:
			histNote(i18n.T("没有对得上的提交"))
			wui.Spacer()
			more(func() int { return 0 })
		case nomatch:
			message(iconHistory, i18n.T("没有对得上的提交"), "")
		case none:
			message(iconHistory, i18n.T("还没有提交"), "")
		}
	})
}

// allRows 是"所有仓库"的行换成按 histKey 认的。
func allRows(rows []app.AllHistRow) *histRows {
	out := &histRows{keys: make([]histKey, len(rows)), at: make([]histAt, len(rows))}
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
			p.Fill(wui.Rect{X: rc.X + 8, Y: rc.Y + 4, W: rc.W - 16, H: 1}, lineColor(t), 0)
		})
		return
	}
	wui.Row().Style(style.Height(sideHeadH), style.Padding(0, 8, 0, allLeft), style.Align(style.Center), style.Background(t.Background)).Children(func() {
		wui.Text(title).Style(style.FontSize(noteFont), style.FontWeight(600), style.TextColor(t.TextMuted), style.SingleLine(true))
	})
}

// repoRow 是有改动的一个仓库：名字、改动数。
func (p *histPage) repoRow(k histKey, on func() bool) {
	r := k.repo
	el := wui.Row().Style(style.Height(histRowH), style.PaddingRight(8), style.PaddingLeft(allLeft), style.Gap(6), style.Align(style.Center)).Tooltip(i18n.T("在侧栏的 Git 栏里看这个仓库"))
	ctxMenu(el, func(mn menu) {
		p.menus.repoMenu(mn, r, false)
	})
	el.Children(func() {
		wui.Text(read(func() string { return r.Name })).Style(style.FontSize(bodyFont), oneLine(), style.Grow(1)).Tooltip(read(func() string { return changeSummary(r.Status) }))
		pill(read(func() string { return strconv.Itoa(r.Status.Count) }), theme().TextMuted, on)
	})
}

// repoLabelMax 是历史一行右边的仓库名最宽多少，repoLabelTight 是右栏窄时。
const (
	repoLabelMax   = 144
	repoLabelTight = 96
)

// repoMax 是现在的仓库名最宽多少。"所有仓库"里先要看出是哪个仓库的：地方不够时先截分支名（refMark.minW），名字留到这么宽。
func (p *histPage) repoMax() float32 {
	if p.tight() {
		return repoLabelTight
	}
	return repoLabelMax
}

// repoLabel 是一行右边的仓库名，次级的灰字，比 repoMax 长的省略。
func (p *histPage) repoLabel(r *app.Repo, on func() bool) {
	wui.Text(read(func() string { return r.Name })).Style(style.FontSize(noteFont), mutedText(on), oneLine(), style.NoShrink(true), style.MaxWidth(p.repoMax)).Tooltip(r.Root)
}
