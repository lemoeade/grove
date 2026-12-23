package ui

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置窗口里挑出来的几项：搜索对得上的，和“只看改过的”。标题里的总数、左边每组的数、右边的结果用的是同一份（settingsFound）。

// settingHit 是挑出来的一项：在哪一块、叫什么。
type settingHit struct {
	at    settingBlock
	label string
	lang  string // 一张表里的一行（每种语言一行的那两张）；整张表、别的设置是空的
	bold  bool   // 名字对上了
	first bool   // 这一块里的第一项，上面没有线
}

func (h settingHit) key() string { return h.label + "\x00" + h.lang }

// settingBlock 是哪一组的哪一块。
type settingBlock struct {
	page  int
	title string // 块的小标题（中文原文），只有一块的组是空的
}

// name 是写在结果上面的：“编辑器 › 保存”。
func (b settingBlock) name() string {
	page := i18n.T(settingsPages[b.page])
	if b.title == "" {
		return page
	}
	return page + " › " + i18n.T(b.title)
}

// settingsFound 是挑出来的都有哪些；没在挑的时候是空的。
type settingsFound struct {
	hits *wui.Memo[[]settingHit]
	cmds *wui.Memo[[]keyItem] // 快捷键页的
}

// count 是一组里挑出来几项。
func (fd settingsFound) count(page int) int {
	if page == keysPage {
		return len(fd.cmds.Get())
	}
	n := 0
	for _, h := range fd.hits.Get() {
		if h.at.page == page {
			n++
		}
	}
	return n
}

func (fd settingsFound) total() int { return len(fd.hits.Get()) + len(fd.cmds.Get()) }

// has 是 text（中文原文或者名字）里有没有搜索词 q（小写、去掉了首尾空白）：原文、英文译文里有就算，不分大小写。
func has(text, q string) bool {
	return q != "" && text != "" && (strings.Contains(strings.ToLower(text), q) || strings.Contains(strings.ToLower(i18n.English()[text]), q))
}

// matches 是这一项对不对得上 q：名字、说明、所在分组的名字里有就算，没有搜索词都算。表的说明不算，那是讲怎么写命令的一大段。
// 页里写短了的（as），表里的全名也算：搜“终端字体”、“Markdown”照样找得到。label 是名字对上了（名字加粗）。
func (r settingRow) matches(q string) (hit, label bool) {
	label = has(r.Label, q)
	full := r.Key != "" && has(workspace.SettingLabel(r.Key), q)
	return q == "" || label || full || slices.ContainsFunc(r.Words, func(w string) bool { return has(w, q) }) || r.Table == nil && has(r.Desc, q) || has(settingsPages[r.Page], q), label
}

// hits 是挑出来的项，照各组画的次序。每种语言一行的表：表名、组名对上了是整张表（一项），不然只有语言名、命令对得上的那几行；
// 只看改过的时候永远只有改过的那几行。
func (sf *settingsForm) hits(lsp lspSettings) *wui.Memo[[]settingHit] {
	return readList(func() []settingHit {
		q, only := sf.q(), sf.only.Get()
		if q == "" && !only {
			return nil
		}
		var out []settingHit
		add := func(r settingRow, lang string, bold bool) {
			at := settingBlock{r.Page, r.Block}
			out = append(out, settingHit{at, r.Label, lang, bold, len(out) == 0 || out[len(out)-1].at != at})
		}
		for _, r := range sf.all(lsp) {
			hit, label := r.matches(q)
			switch {
			case r.Table != nil && (only || !hit):
				for _, l := range slices.Concat(r.Table.langs, r.Table.extra()) {
					named := has(l, q)
					if only && !r.Table.changed(l) || !hit && !named && !has(r.Table.command(l), q) {
						continue
					}
					add(r, l, named)
				}
			case hit && (!only || sf.changed(r)):
				add(r, "", label)
			}
		}
		return out
	})
}

// all 是各组的项（快捷键除外），照侧栏和页里的次序。
func (sf *settingsForm) all(lsp lspSettings) []settingRow { return byPage(sf.rows, lsp.rows()) }

// byPage 把语言服务器页的项放到 rows 里它那一页的位置。
func byPage(rows, lsp []settingRow) []settingRow {
	all := slices.Concat(rows, lsp)
	slices.SortStableFunc(all, func(a, b settingRow) int { return a.Page - b.Page })
	return all
}

// results 是挑出来的设置：一块一张卡片，上面写着是哪一组的哪一块，后面是命令；都没有时说一声。
func (sf *settingsForm) results(lsp lspSettings, keys keysPane) {
	hits := sf.found.hits
	blocks := wui.NewMemoFunc(func() []settingBlock {
		var out []settingBlock
		for _, h := range hits.Get() {
			if h.first {
				out = append(out, h.at)
			}
		}
		return out
	}, slices.Equal)
	wui.For(blocks, func(b settingBlock) settingBlock { return b }, func(b settingBlock) {
		settingsCard(b.name(), func() {
			wui.For(func() []settingHit {
				return slices.DeleteFunc(slices.Clone(hits.Get()), func(h settingHit) bool { return h.at != b })
			}, settingHit.key, func(h settingHit) { sf.result(h, lsp) })
		})
	})
	keys.results(sf.found.cmds, sf.only.Get, func() {
		sf.keys.query.Set(sf.query.Peek())
		sf.show(settingsPages[keysPage])
	})
	wui.Show(func() bool { return sf.found.total() == 0 }, func() {
		wui.Text(func() string {
			if sf.q() == "" {
				return i18n.T("都是默认的")
			}
			return i18n.T("没有匹配的设置")
		}).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.TextMuted), s.AlignSelf(s.Center), s.Margin(24, 0, 0, 0))
	})
}

// result 画挑出来的一项。
func (sf *settingsForm) result(h settingHit, lsp lspSettings) {
	rs := sf.all(lsp)
	i := slices.IndexFunc(rs, func(r settingRow) bool { return r.Page == h.at.page && r.Label == h.label })
	if i < 0 {
		return
	}
	if !h.first {
		settingsSep()
	}
	f := sf.field(rs[i], h.bold)
	if h.lang == "" {
		rs[i].Draw(f)
		return
	}
	rs[i].Table.row(f, h.lang)
}
