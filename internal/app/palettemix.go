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
// 会改东西的命令（Command.Writes）排在第一个也不预选：在这个框里敲完名字就回车是打开文件的习惯，不能因为没有这个文件就推了出去。
// 文件列表没读完时，排在第一个的命令、仓库同样不预选——下一刻读完了，那里可能就是要找的文件。

const (
	mixFiles    = 7 // 命令、仓库前面最多几个文件
	mixRepos    = 2
	mixCommands = 3

	maxCommandQuery = 200 // 比这还长的不是命令的名字，多半是粘进来的一段字
)

// mixItems 是不带前缀时找 q 的结果。
func (pa PaletteMod) mixItems(q string) ([]PaletteItem, string) {
	pat := fuzzy.New(q)
	top, total, loading := pa.bestFiles(pat)
	files := pa.fileRows(pat, top, docs.Jump{}, false)
	extra := append(pa.repoItems(q), pa.mixCommands(q)...)
	note := filesNote(total, loading)
	if len(extra) == 0 {
		if total == 0 && !loading {
			why := i18n.T("没有匹配的文件和命令")
			if pa.FindsRepos() {
				why = i18n.T("没有匹配的文件、命令和仓库")
			}
			return []PaletteItem{searchItem(q, why)}, ""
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
	case it.Kind == ItemCommand && it.cmd.Writes:
		pa.st().hold = true
		if slices.ContainsFunc(extra, func(it PaletteItem) bool { return it.Kind == ItemCommand && !it.Off }) { // 都不能用时，各行写着为什么
			note = i18n.T("会改东西的命令不预选：按 ↓ 选中再回车")
		}
	}
	return items, note
}

// searchItem 是什么都没找到时的那一行：到搜索页里搜这几个字；why 是灰字，说没找到什么。
func searchItem(q, why string) PaletteItem {
	q = strings.TrimSpace(q)
	return PaletteItem{Kind: ItemSearch, Text: i18n.Tf("在所有文件里搜 “%s”", q), Detail: why, Keys: ShownKeys(Find("view.search")), args: q}
}

// orSearch 是找文件的结果 items、note；一个文件都没有（不是还没读完）时换成“在所有文件里搜”输入的整段字。
func (pa PaletteMod) orSearch(items []PaletteItem, note string) ([]PaletteItem, string) {
	if len(items) > 0 || pa.st().reading {
		return items, note
	}
	return []PaletteItem{searchItem(pa.st().Text, note)}, ""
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
		it := PaletteItem{Kind: ItemRepo, Text: r.Name, Hits: hits, Detail: repoDetail(r), repo: r}
		if c := Find("repo." + strconv.Itoa(i+1)); c != nil {
			it.Keys = ShownKeys(c)
		}
		score[r] = sc
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y PaletteItem) int { return score[y.repo] - score[x.repo] })
	return items[:min(len(items), mixRepos)]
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
	if q = strings.TrimSpace(q); len(q) < 2 || len(q) > maxCommandQuery || strings.ContainsAny(q, "/\\") { // 一个字母谁都对得上；带斜杠的是路径
		return nil
	}
	type hit struct {
		item  PaletteItem
		score int
	}
	var hs []hit
	for _, c := range pa.paletteCommands() {
		if strings.HasPrefix(c.cmd.ID, "repo.") && c.repo {
			continue // 仓库自己有一行
		}
		best, hits, found := 0, []int(nil), false
		for i, name := range c.names {
			sc, at, ok := commandWords(q, name, c.cmd)
			if !ok {
				continue
			}
			if i == 0 { // 标字只标在写出来的那个名字上
				hits = at
			}
			if !found || sc > best {
				best, found = sc, true
			}
		}
		if !found {
			continue
		}
		detail, off := pa.commandState(c.cmd)
		hs = append(hs, hit{PaletteItem{Kind: ItemCommand, Text: c.names[0], Hits: hits, Detail: detail, Keys: ShownKeys(c.cmd),
			Off: off, Mixed: true, cmd: c.cmd}, best})
	}
	rank := func(h hit) int { // 名字就是查询的、能用的、不能用的
		switch {
		case h.score >= fuzzy.WordsExact:
			return 0
		case !h.item.Off:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(hs, func(x, y hit) int {
		return cmp.Or(rank(x)-rank(y), y.score-x.score, utf8.RuneCountInString(x.item.Text)-utf8.RuneCountInString(y.item.Text))
	})
	items := make([]PaletteItem, 0, mixCommands)
	for _, h := range hs[:min(len(hs), mixCommands)] {
		items = append(items, h.item)
	}
	return items
}

// commandWords 是 q 按词对命令 c 的一个名字 name；对不上的词是它的分组（中文、英文、菜单上写的）也行。
func commandWords(q, name string, c *Command) (score int, hits []int, ok bool) {
	if sc, at, ok := fuzzy.Words(q, name); ok {
		return sc, at, true
	}
	group := cmp.Or(c.Group, c.Context.String())
	var rest []string
	for w := range strings.FieldsSeq(q) {
		if strings.EqualFold(w, group) || strings.EqualFold(w, i18n.En(group)) {
			continue
		}
		rest = append(rest, w)
	}
	if len(rest) == 0 {
		return 0, nil, false
	}
	return fuzzy.Words(strings.Join(rest, " "), name)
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
