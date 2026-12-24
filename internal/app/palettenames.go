package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是命令面板里按名字找命令和设置：一个东西有几个名字（界面语言的、另一种语言的），哪个对上了、标哪些字、谁排前面。
// ">" 后面和不带前缀时（palettemix.go）用的是同一套。

const (
	minNameQuery = 2   // 一个字母谁都对得上
	maxNameQuery = 200 // 比这还长的不是命令的名字，多半是粘进来的一段字
)

// namesRow 报不带前缀时要不要拿 q 找命令和设置：太短、太长的不找，带斜杠的是路径。
func namesRow(q string) bool {
	q = strings.TrimSpace(q)
	return len(q) >= minNameQuery && len(q) <= maxNameQuery && !strings.ContainsAny(q, "/\\")
}

// rowHit 是名字对得上的一行，和它对得有多好。
type rowHit struct {
	item  PaletteItem
	repo  bool // 是切仓库的命令
	score int
	tight bool // 对得齐，不是零散凑的
	exact bool // 有一个名字就是查询
}

// rank 是几种行的先后：名字就是查询的，能用的命令，设置，现在不能用的命令。
func (h rowHit) rank() int {
	switch {
	case h.exact:
		return 0
	case h.item.Kind == ItemSetting:
		return 2
	case h.item.Off:
		return 3
	}
	return 1
}

// find 拿 q 对 names（写出来的在最前），对得上时填好分、标哪些字。写出来的那个对不上、别的名字对上了时，那个名字也写出来（Alt），
// 不然看不出为什么列着它。按词对（nameWords）；pat 不是 nil 时，模糊匹配得上的也算。
func (h *rowHit) find(q string, names, groups []string, pat *fuzzy.Pattern) bool {
	found := false
	for i, name := range names {
		sc, at, ok := nameWords(q, name, groups)
		tight := ok
		h.exact = h.exact || ok && sc >= fuzzy.WordsExact
		if pat != nil {
			if s, t, o := pat.Rank(name, 0); o && (t || !ok) {
				_, at, _ = pat.Match(name, 0)
				sc, tight, ok = s, t, true
			}
		}
		switch {
		case !ok:
		case !found || tight && !h.tight:
			found, h.score, h.tight = true, sc, tight
			if i == 0 {
				h.item.Hits = at
			} else {
				h.item.Hits, h.item.Alt, h.item.AltHits = nil, name, at
			}
		case tight == h.tight:
			h.score = max(h.score, sc)
		}
	}
	return found
}

// nameWords 是 q 按词对一个名字；对不上的词是它的分组（groups，中文原文；中文、英文都认）也行，但至少一个词在名字里。
func nameWords(q, name string, groups []string) (score int, hits []int, ok bool) {
	if len(q) > maxNameQuery {
		return 0, nil, false
	}
	if sc, at, ok := fuzzy.Words(q, name); ok {
		return sc, at, true
	}
	var rest []string
	for w := range strings.FieldsSeq(q) {
		if !slices.ContainsFunc(groups, func(g string) bool { return strings.EqualFold(w, g) || strings.EqualFold(w, i18n.En(g)) }) {
			rest = append(rest, w)
		}
	}
	if len(rest) == 0 {
		return 0, nil, false
	}
	return fuzzy.Words(strings.Join(rest, " "), name)
}

// commandHits 是名字对得上 q 的命令（q 为空是全部），按菜单的次序。名字写出来一样的只留一条（“查找下一个”终端里、编辑器里各有
// 一个）：留现在能用的，不然留前面的。
func (pa PaletteMod) commandHits(q string, pat *fuzzy.Pattern) []rowHit {
	var hs []rowHit
	seen := map[string]int{}
	for _, c := range pa.paletteCommands() {
		h := rowHit{repo: c.repo, item: PaletteItem{Kind: ItemCommand, Text: c.names[0], cmd: c.cmd}}
		if strings.TrimSpace(q) != "" && !h.find(q, c.names, []string{cmp.Or(c.cmd.Group, c.cmd.Context.String())}, pat) {
			continue
		}
		h.item.Detail, h.item.Off = pa.commandState(c.cmd)
		h.item.Keys = ShownKeys(c.cmd)
		if i, twin := seen[h.item.Text]; twin && !c.repo {
			if hs[i].item.Off && !h.item.Off {
				hs[i] = h
			}
			continue
		}
		seen[h.item.Text] = len(hs)
		hs = append(hs, h)
	}
	return hs
}

// SettingRef 是设置窗口里的一项，给命令面板找（设置窗口有哪些项是界面层的事，见 Window.OnListSettings）。
type SettingRef struct {
	SettingAt
	Name  string        // 全名（中文原文）：那一页里写短了的（“字体”），带上是哪一页的（“编辑器字体”）
	Value func() string // 现在的值，照界面语言写；nil 是没有一个值的（一张表、几个按钮）
}

// settingHits 是名字对得上 q 的设置，照设置窗口里的次序。中文、英文的全名和短名都认，词里可以有一个是哪一页。
func (pa PaletteMod) settingHits(q string) []rowHit {
	if len(strings.TrimSpace(q)) < minNameQuery {
		return nil
	}
	var hs []rowHit
	for _, ref := range pa.a.W.SettingRefs() {
		if h, ok := settingHit(q, ref); ok {
			h.item.run = func() {
				pa.a.W.Proc.WantSetting(ref.SettingAt)
				pa.a.Exec("app.settings")
			}
			hs = append(hs, h)
		}
	}
	return hs
}

// settingHit 是一项设置对不对得上 q。
func settingHit(q string, ref SettingRef) (rowHit, bool) {
	name := i18n.T(ref.Name)
	h := rowHit{item: PaletteItem{Kind: ItemSetting, Text: name, Detail: i18n.T("设置") + " › " + i18n.T(ref.Page)}}
	names := []string{name}
	for _, n := range []string{i18n.T(ref.Label), ref.Name, i18n.En(ref.Name), ref.Label, i18n.En(ref.Label)} {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if !h.find(q, names, []string{ref.Page, "设置"}, nil) {
		return h, false
	}
	if ref.Value != nil {
		h.item.Value = ref.Value()
	}
	return h, true
}
