package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是面板的几种找法、列出它们的 "?"，和面板开着时输入框里先接的键。

// finder 是一种找法：输入以 prefix 开头，cmd 是直接开到这一种的命令（它的快捷键在面板里也管用），没有的是 ""。
// how、what 是 "?" 列表里写的：怎么敲、找什么；one 是只有一个仓库时的 what，一样的是 ""。
type finder struct {
	prefix, cmd, how, what, one string
	// items 按开头后面的字 q（两头没有空白）算列表和提示；nil 是第一种（quickItems）
	items func(pa PaletteMod, q string) ([]PaletteItem, string)
	// follows 是列表除了输入和文件列表还跟着什么变（能比较的值）：和上次的不一样就重算。nil 是没有别的
	follows func(pa PaletteMod) any
}

// finders 是全部找法，按 "?" 列表里的顺序。前三种都不带开头，认的是第一种；最后的 "?" 自己不列。
func finders() []finder {
	return []finder{
		{"", "file.quickOpen", "名字", "文件、命令和仓库一起找", "文件和命令一起找", PaletteMod.quickItems, nil},
		{"", "", "名字:行", "打开文件，跳到那一行", "", nil, nil},
		{"", "", "名字@", "那个文件里的符号", "", nil, nil},
		{">", "palette.commands", ">", "命令和设置", "", PaletteMod.commandItems, nil},
		{":", "edit.goToLine", ":行", "在当前文件里跳行", "", PaletteMod.lineItems, PaletteMod.shownDoc},
		{"@", "editor.symbol", "@", "当前文件的符号", "", PaletteMod.symbolItems, PaletteMod.shownDoc},
		{"#", "palette.symbols", "#", "所有仓库里的符号", "仓库里的符号", PaletteMod.wsSymbolItems, func(pa PaletteMod) any {
			index, server := pa.a.LSP().SymbolVersions() // 索引建着、更新了，语言服务器的结果回来了
			return [2]int{index, server}
		}},
		{"!", "task.run", "!", "运行任务", "", func(pa PaletteMod, q string) ([]PaletteItem, string) { return pa.a.Term().taskItems(q) },
			func(pa PaletteMod) any { return pa.a.Ws.taskVer }}, // 读完状态才有任务
		{">git ", "git.command", ">git", "运行 git 命令", "", PaletteMod.gitItems, nil},
		{">term ", "term.newProfile", ">term", "用一个终端配置新建终端", "", PaletteMod.profileItems, nil},
		{">snip ", "edit.insertSnippet", ">snip", "插入代码片段", "", PaletteMod.snippetItems,
			func(pa PaletteMod) any { return pa.a.LSP().Snippets() }}, // 片段目录在后台读，读好换了一份就重算
		{">restore ", "file.restoreFromHistory", ">restore", "恢复删掉的文件", "", PaletteMod.restoreItems,
			func(pa PaletteMod) any { return pa.a.Hist().deletedVer() }}, // 删掉的文件在后台读
		{prefix: finderHelp, items: PaletteMod.finderItems},
	}
}

// finderHelp 是列出全部找法的开头。
const finderHelp = "?"

// finderOf 是输入 q（半角写的，query）用的是哪种找法，和开头后面的字。
func finderOf(q string) (f finder, rest string) {
	if s, ok := strings.CutPrefix(q, ">"); ok {
		q = ">" + strings.TrimLeft(s, " ") // "> git …" 也是 ">git "
	}
	for i, g := range finders() { // ">git " 也是 ">" 开头的，认长的
		if i == 0 || len(g.prefix) > len(f.prefix) && strings.HasPrefix(q, g.prefix) {
			f = g
		}
	}
	return f, strings.TrimSpace(q[len(f.prefix):])
}

// shownDoc 是 "@"、":" 的列表跟着变的：当前标签和它的内容。拿着指针，关掉的标签不会被回收后让新的占了同一个地址。
func (pa PaletteMod) shownDoc() any {
	type shown struct {
		doc *docs.Doc
		ver uint64
	}
	d := pa.a.Ed().CurrentDoc()
	if d == nil || d.Buf == nil {
		return shown{doc: d}
	}
	return shown{d, uint64(d.Buf.Version())}
}

// finderItems 是 "?"：全部找法每种一行，怎么敲、找什么、快捷键，回车换过去。后面的字筛它们，中英文都认。
func (pa PaletteMod) finderItems(q string) ([]PaletteItem, string) {
	var items []PaletteItem
	for _, f := range finders() {
		if f.how == "" {
			continue
		}
		what := f.what
		if f.one != "" && !pa.FindsRepos() {
			what = f.one
		}
		how := i18n.T(f.how)
		it := PaletteItem{Kind: ItemFinder, Text: how + " " + i18n.T(what), Name: len(how) + 1, stay: true, run: func() { pa.OpenPalette(f.prefix) }}
		if q != "" {
			_, hits, ok := fuzzy.Words(q, it.Text)
			if _, _, other := fuzzy.Words(q, f.how+" "+what+" "+i18n.En(what)); !ok && !other {
				continue
			}
			it.Hits = hits
		}
		if c := Find(f.cmd); c != nil {
			it.Keys = ShownKeys(c)
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return nil, i18n.T("没有这种找法")
	}
	return items, ""
}

// FindWith 开面板用 prefix 那种找法（开面板的命令都走这里）。面板已经开着时换到那一种，输入重来；本来就是那一种就往下走一行：
// ⌘P ⌘P 回车是上上个文件。改名、代码操作正借着面板问的时候不换，不然打了一半的新名字就没了。
func (pa PaletteMod) FindWith(prefix string) {
	p := pa.st()
	switch {
	case !p.Open:
		pa.OpenPalette(prefix)
	case p.Mode() != PaletteNormal:
	default:
		if f, _ := finderOf(p.query()); f.prefix == prefix {
			pa.MovePalette(1)
		} else {
			pa.OpenPalette(prefix)
		}
	}
}

// PaletteKey 是面板开着时输入框先问它的键，返回接没接：↓ ↑（⌃N ⌃P）走一行，PageDown PageUp 走一屏（page 是一屏几行），
// ⌘回车、⌥回车在侧边打开，各种找法的快捷键换过去。窗口的快捷键这时被浮层挡着；有菜单栏时菜单先接到，走的也是 FindWith。
// 找法的键排在前面：在设置里改成了 ⌃P 的，听设置的。
func (pa PaletteMod) PaletteKey(mods ui.Modifiers, key ui.Key, page int) bool {
	if mods != 0 {
		for _, f := range finders() {
			if c := Find(f.cmd); c != nil && c.Key == key && c.Mods == mods {
				if pa.a.CanRun(c) {
					c.Run(pa.a)
				}
				return true
			}
		}
	}
	switch {
	case key == ui.KeyEnter && (mods == ui.Alt || mods == ui.Cmd):
		pa.AcceptPaletteSide(pa.st().Sel)
	case key == ui.KeyDown && mods == 0, key == ui.KeyN && mods == ui.Ctrl:
		pa.MovePalette(1)
	case key == ui.KeyUp && mods == 0, key == ui.KeyP && mods == ui.Ctrl:
		pa.MovePalette(-1)
	case key == ui.KeyPageDown && mods == 0:
		pa.pagePalette(page - 1) // 留一行接着看
	case key == ui.KeyPageUp && mods == 0:
		pa.pagePalette(1 - page)
	default:
		return false
	}
	return true
}

// pagePalette 把选中项上下移 d 项，到头就停。
func (pa PaletteMod) pagePalette(d int) {
	p := pa.st()
	if n := len(p.Items); n > 0 {
		p.Sel, p.moved = min(max(max(p.Sel, 0)+d, 0), n-1), true
		pa.a.Win().ListDo(ListPalette, ScrollIntoView, p.Sel)
	}
}
