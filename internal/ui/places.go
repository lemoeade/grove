package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
)

// 这个文件是搜索页显示找到的引用、实现时的样子（app 的 places.go）：最上面是找的什么和“回到搜索”，下面的摘要、文件和一处处
// 用的就是搜索结果那一套，多标一个“定义”。用户自己的搜索在另一份里，一点没动。

// places 建这一页。
func (p *searchPage) places() {
	pl := *p
	pl.act, pl.given = p.act.Places(), true
	st := pl.act.State()
	wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		wui.Row().Style(s.Height(sideHeadH), s.Padding(0, sidePadR, 0, sideTextX), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			title := read(pl.act.PlacesTitle)
			wui.Text(title.Get).Style(s.FontSize(bodyFont), s.FontWeight(600), oneLine(), s.Grow(1), s.Shrink(1), s.MinWidth(0))
			textButton(i18n.T("回到搜索"), i18n.T("回到搜索：刚才的搜索和结果都还在"), pl.act.BackToSearch).Style(endText())
		})
		searchSummary(pl.act)
		const (
			waiting = iota
			stale
			none
			list
		)
		remake(func() int {
			switch {
			case pl.act.PlacesStale() != "":
				return stale
			case !st.Done:
				return waiting
			case len(st.Rows) == 0:
				return none
			}
			return list
		}, func(page int) {
			switch page {
			case waiting:
				remake(func() bool { return st.Query.Text != "" }, func(byName bool) {
					if byName {
						loading(i18n.T("正在按名字搜"))
					} else {
						loading(i18n.T("正在找引用"))
					}
				})
			case stale:
				emptyNote(iconSearch, i18n.T("引用没列出来"), pl.act.PlacesStale(), faintIcon(theme()), func() {
					pushButton(i18n.T("再找一次"), btnPlain).OnClick(pl.act.FindPlacesAgain)
				})
			case none:
				pl.nothingFound()
			case list:
				pl.list()
			}
		})
	})
}

// matchPlace 是文件行后面写的在哪：仓库外的写它的目录。
func matchPlace(repos []*repo.Repo, m search.Match, more string) place {
	if m.Repo == "" {
		return place{dir: files.Tilde(m.Root), more: more}
	}
	return placeOf(repos, m.Repo, m.Path, more)
}
