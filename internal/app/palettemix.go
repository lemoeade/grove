package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 ⌘P 不带前缀时的一个框：文件、仓库、命令一起找。
//
// 排法：名字对得齐的文件（fuzzy.Pattern.Rank）最多 mixFiles 个，然后是仓库、命令，然后是剩下的文件——面板一屏 12 行，三种都看得见。
// 一个对得齐的都没有时才列零散凑得齐的（bestFiles），排在仓库、命令后面。什么都没有时列一行“在所有文件里搜”。
// 敲的正好是仓库的名字时，只有目录对得上的文件排到仓库后面：那个仓库里每个文件都对得上，不该把它挤下去。
// 命令和仓库按词对（fuzzy.Words），零零散散凑得齐几个字的不算，不然敲文件名时老是冒出不相干的命令。
//
// 最近的工作区（recentws.go）在有工作区时排在最后，空工作区里排在最前。
//
// 会改东西的命令（Command.Writes）排在第一个也不预选：在这个框里敲完名字就回车是打开文件的习惯，不能因为没有这个文件就推了出去。
// 文件列表没读完时，排在第一个的命令、仓库同样不预选——下一刻读完了，那里可能就是要找的文件。

const (
	mixFiles    = 7 // 命令、仓库前面最多几个文件
	mixRepos    = 2
	mixCommands = 3
	mixSettings = 2
)

// mixItems 是不带前缀时找 q 的结果。
func (pa PaletteMod) mixItems(q string) ([]PaletteItem, string) {
	pat := fuzzy.New(q)
	top, total, loading := pa.bestFiles(pat)
	files := pa.fileRows(pat, top, docs.Jump{}, false)
	extra, spaces := pa.repoItems(q), pa.workspaceItems(q)
	if pa.FindsWorkspaces() { // 空工作区：先是最近的工作区
		extra, spaces = spaces, nil
	}
	if namesRow(q) {
		extra = slices.Concat(extra, pa.mixCommands(q), pa.mixSettings(q))
	}
	extra = append(extra, spaces...)
	note := filesNote(total, loading)
	if len(extra) == 0 {
		if total == 0 && !loading {
			why := i18n.T("没有匹配的文件和命令")
			if pa.FindsWorkspaces() {
				return nil, i18n.T("没有匹配的工作区和命令")
			}
			if pa.FindsRepos() {
				why = i18n.T("没有匹配的文件、命令和仓库")
			}
			return []PaletteItem{pa.searchItem(q, why)}, ""
		}
		return files, note
	}
	if total == 0 && !loading {
		note = ""
	}
	repo := extra[0].Kind == ItemRepo && strings.EqualFold(extra[0].Text, strings.TrimSpace(q))
	var head, rest []PaletteItem
	for i, f := range files {
		if len(head) < mixFiles && top[i].tight && (!repo || f.Hits[0] >= f.Name) {
			head = append(head, f)
		} else {
			rest = append(rest, f)
		}
	}
	items := slices.Concat(head, extra, rest)
	switch it := items[0]; {
	case it.Kind == ItemFile:
	case loading:
		pa.st().hold, note = true, i18n.T("正在读文件列表…")
	case it.Kind == ItemWorkspace && !pa.FindsWorkspaces(): // 敲的多半是文件名：没有这个文件，不能就把整个工作区换掉
		pa.st().hold, note = true, i18n.T("会换掉现在的工作区，按 ↓ 再回车")
	case it.Kind == ItemCommand && it.cmd.Writes:
		pa.st().hold = true
		if slices.ContainsFunc(extra, func(it PaletteItem) bool { return it.Kind == ItemCommand && !it.Off }) { // 都不能用时，各行写着为什么
			note = i18n.T("会改东西，按 ↓ 再回车")
		}
	}
	return items, note
}

// searchItem 是什么都没找到时的那一行：到搜索页里搜这几个字；why 是灰字，说没找到什么。
func (pa PaletteMod) searchItem(q, why string) PaletteItem {
	q = strings.TrimSpace(q)
	return PaletteItem{Kind: ItemSearch, Text: i18n.Tf("在所有文件里搜 “%s”", q), Detail: why, Keys: ShownKeys(Find("view.search")),
		run: func() { pa.a.Search().searchFor(q) }}
}

// orSearch 是找文件的结果 items、note；一个文件都没有（不是还没读完）时换成“在所有文件里搜”输入的整段字。
func (pa PaletteMod) orSearch(items []PaletteItem, note string) ([]PaletteItem, string) {
	if len(items) > 0 || pa.st().reading {
		return items, note
	}
	return []PaletteItem{pa.searchItem(pa.st().Text, note)}, ""
}

// FindsRepos 报不带前缀时找不找仓库：只有一个仓库的工作区没有可切的，输入框里也不提。
func (pa PaletteMod) FindsRepos() bool { return len(pa.a.Ws.Repos) > 1 }

// repoItems 是名字对得上 q 的仓库；工作区只有一个仓库时没有。
func (pa PaletteMod) repoItems(q string) []PaletteItem {
	if !pa.FindsRepos() {
		return nil
	}
	var items []PaletteItem
	score := map[*Repo]int{}
	for i, r := range pa.a.Ws.Repos {
		sc, hits, ok := fuzzy.Words(q, r.Name)
		if !ok {
			continue
		}
		it := PaletteItem{Kind: ItemRepo, Text: r.Name, Hits: hits, Detail: repoDetail(r), repo: r, run: func() { pa.jumpRepo(r) }}
		if c := Find("repo." + strconv.Itoa(i+1)); c != nil {
			it.Keys = ShownKeys(c)
		}
		score[r] = sc
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y PaletteItem) int { return score[y.repo] - score[x.repo] })
	return items[:min(len(items), mixRepos)]
}

// jumpRepo 切到仓库 r。
func (pa PaletteMod) jumpRepo(r *Repo) {
	i := slices.Index(pa.a.Ws.Repos, r)
	if i < 0 {
		pa.a.SayNot(i18n.Tf("%s 已经不在列表里了", r.Name))
		return
	}
	pa.a.JumpRepo(i)
}

// repoDetail 是仓库那一行的灰字：它是什么、在哪个分支。
func repoDetail(r *Repo) string {
	if r.Plain {
		return i18n.T("文件夹")
	}
	if b := r.HeadName(); b != "" {
		return i18n.T("仓库") + " · " + b
	}
	return i18n.T("仓库")
}

// mixCommands 是和文件混着列的命令：名字（中文、英文都认）按词对得上 q 的，最好的 mixCommands 个。词里可以有一个是分组
// （"git push"），但至少一个在名字里。现在不能用的排在能用的后面，名字就是 q 的除外：敲 push 没东西可推，要看得到为什么。
func (pa PaletteMod) mixCommands(q string) []PaletteItem {
	hs := slices.DeleteFunc(pa.commandHits(q, nil), func(h rowHit) bool { return h.repo }) // 仓库自己有一行
	return bestRows(hs, mixCommands)
}

// mixSettings 是和文件混着列的设置，排在命令后面。
func (pa PaletteMod) mixSettings(q string) []PaletteItem {
	return bestRows(pa.settingHits(q), mixSettings)
}

// bestRows 是 hs 里最好的 n 行，画成和文件混着列的。
func bestRows(hs []rowHit, n int) []PaletteItem {
	slices.SortStableFunc(hs, func(x, y rowHit) int {
		return cmp.Or(x.rank()-y.rank(), y.score-x.score, utf8.RuneCountInString(x.item.Text)-utf8.RuneCountInString(y.item.Text))
	})
	items := make([]PaletteItem, 0, n)
	for _, h := range hs[:min(len(hs), n)] {
		h.item.Mixed = true
		items = append(items, h.item)
	}
	return items
}

// paletteCommand 是命令面板里列的一个命令和找它时认的几个名字：第一个是写出来的（界面语言的），后面是另一种语言的。
type paletteCommand struct {
	cmd   *Command
	names []string
	repo  bool // 是 ⌘1–9 切仓库的一条
}

// paletteCommands 是命令面板里列的命令，按菜单的顺序。
func (pa PaletteMod) paletteCommands() []paletteCommand {
	var out []paletteCommand
	for _, c := range Commands {
		if c.Run == nil || (c.Group == "" && !c.Palette && c.Context != Editor && c.Context != DiffTab && c.Context != GitList) {
			continue
		}
		pc := paletteCommand{cmd: c, names: []string{c.Label()}}
		zh, en := c.Title, i18n.En(c.Title)
		if n, ok := strings.CutPrefix(c.ID, "repo."); ok {
			if i, err := strconv.Atoi(n); err == nil {
				if i > len(pa.a.Ws.Repos) {
					continue
				}
				const to = "切到仓库 %s"
				name := pa.a.Ws.Repos[i-1].Name
				pc.repo, pc.names[0] = true, i18n.Tf(to, name)
				zh, en = fmt.Sprintf(to, name), fmt.Sprintf(i18n.En(to), name)
			}
		}
		for _, name := range []string{zh, en} {
			if name != "" && !slices.Contains(pc.names, name) {
				pc.names = append(pc.names, name)
			}
		}
		if id, ok := strings.CutPrefix(c.ID, "editor."); ok && c.Section != "" { // 编辑器自带的命令也按 mygo 的英文名（"foldAll"）
			pc.names = append(pc.names, id)
		}
		out = append(out, pc)
	}
	return out
}

// mixSpaces 是和文件混着列时最多几个最近的工作区；空工作区里没有别的可找，都列。
const mixSpaces = 3

// workspaceItems 是名字对得上 q 的最近工作区，q 为空时全列。磁盘上找不到的不列：点不了。
// 回车在这个窗口打开，⌘回车在新窗口打开（PaletteItem.beside）。
func (pa PaletteMod) workspaceItems(q string) []PaletteItem {
	var items []PaletteItem
	score := map[string]int{}
	for _, p := range pa.a.Space().openable() {
		name := wsName(p)
		it := PaletteItem{Kind: ItemWorkspace, Text: name, Detail: WsDir(p), abs: p,
			run:    func() { pa.a.Space().OpenWorkspace(p) },
			beside: func() { pa.a.Space().openNewWindow(p) }}
		if q == "" {
			it.Recent = len(items) == 0
		} else {
			sc, hits, ok := fuzzy.Words(q, name)
			if !ok {
				continue
			}
			it.Hits, score[p] = hits, sc
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y PaletteItem) int { return score[y.abs] - score[x.abs] })
	if pa.a.Ws.WsPath != "" {
		items = items[:min(len(items), mixSpaces)]
	}
	return items
}

// FindsWorkspaces 报面板里是不是主要找最近的工作区：空工作区里没有文件可找。
func (pa PaletteMod) FindsWorkspaces() bool { return pa.a.Ws.WsPath == "" }
