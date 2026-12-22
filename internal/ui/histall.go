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

// allRepos 是"所有仓库"视图。
func (p histPage) allRepos() {
	p.all, p.day = true, today()
	p.rows = histRowsOf(p.hist.AllHistRows, p.allRows)
	p.tail = read(func() string {
		switch {
		case !p.hist.AllHistDone():
			return i18n.T("正在读更早的提交…")
		case p.filtered():
			return i18n.T("没有对得上的提交")
		}
		return i18n.T("还没有提交")
	})
	h := hook()
	onBeat(func() {
		was := p.hist.AllHistLoading()
		if p.hist.EnsureAllHistory(); p.hist.AllHistLoading() != was {
			h.changed() // 头部的转圈跟上
		}
	})
	remake(func() string { // 一个都没读出来、又有读失败的：说第一个是怎么失败的
		if len(p.rows.Get().keys) > 0 || p.allReading() {
			return ""
		}
		for _, r := range p.wsp.Repos {
			if err := app.HistOf(r).Err; err != nil {
				return r.Name + ": " + err.Error()
			}
		}
		return ""
	}, func(bad string) {
		if bad != "" {
			histFailed(bad, func() {
				for _, r := range p.wsp.Repos {
					if app.HistOf(r).Err != nil {
						p.hist.LoadHistory(r, true)
					}
				}
			})
			return
		}
		scroll := wsOf(p.win, p.wsp).scroll(app.ListAllHist)
		list := p.list(app.ListAllHist, nil, scroll, p.hist.OnAllHistSelected)
		p.readOn(list, scroll, p.hist.AllHistLoading, func() {
			if p.hist.AllHistMore() && !p.hist.AllLogLoading() {
				p.hist.LoadMoreAllHistory()
			}
		})
		p.noRows(list, nil, func() bool { return !p.allReading() })
	})
}

// allReading 是"所有仓库"的第一页还在读：没有行也先空着。
func (p *histPage) allReading() bool { return p.hist.AllHistLoading() || p.wsp.AnyLoading() }

// filtered 是"所有仓库"有筛选：搜索，或只看 agent 写的。
func (p *histPage) filtered() bool {
	return strings.TrimSpace(p.wsp.HistState().Query) != "" || p.wsp.HistState().Agent
}

// allRows 是"所有仓库"的行换成按 histKey 认的。
func (p *histPage) allRows(rows []app.AllHistRow) *histRows {
	out := &histRows{keys: make([]histKey, len(rows)), at: make([]histAt, len(rows))}
	for i, row := range rows {
		k, at := histKey{repo: row.Repo}, histAt{ci: row.CI, file: row.File}
		switch row.Kind {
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
	if n := len(rows); p.hist.AllHistMore() || n > 0 && rows[n-1].Kind == app.AllDirty && p.hist.AllHistDone() {
		out.add(tailKey(nil, ""), histAt{ci: -1})
	}
	return out
}

// repoRow 是有改动的一个仓库：名字，后面和"当前仓库"那一行一样写着未提交的改动和几处。
func (p *histPage) repoRow(k histKey, on func() bool) {
	r := k.repo
	el := wui.Row().Style(style.Height(histRowH), style.PaddingRight(sidePadR), style.PaddingLeft(sideTextX), style.Gap(6), style.Align(style.Center)).Tooltip(i18n.T("在侧栏的 Git 栏里看这个仓库"))
	ctxMenu(el, func(mn menu) {
		p.menus.repoMenu(mn, r, false)
	})
	el.Children(func() {
		wui.Text(read(func() string { return r.Name })).Style(style.FontSize(bodyFont), oneLine(), style.Shrink(1)).Tooltip(read(func() string { return changeSummary(r.Status) }))
		wui.Text(i18n.T("未提交的改动")).Style(style.FontSize(bodyFont), mutedText(on), style.SingleLine(true), style.NoShrink(true))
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
