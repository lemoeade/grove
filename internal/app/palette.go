package app

import (
	"bytes"
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/workspace"
)

// PaletteMod 是命令面板模块：快速打开、命令、符号、跳行。零值不能用：从 App.Palette() 拿。
type PaletteMod struct{ a *App }

// Palette 是命令面板模块：快速打开、命令、符号、跳行。
func (a *App) Palette() PaletteMod { return PaletteMod{a} }

// st 是这个工作区里命令面板模块的状态。每次现取：换了工作区，拿到的是新的那份。
func (pa PaletteMod) st() *PaletteState { return &pa.a.Ws.Palette }

// 这个文件是快速打开和命令面板：同一个浮层，不带前缀时文件、仓库、命令一起找，按输入的开头分别的模式。
//
//	（空）        最近打开的文件（当前的除外）
//	名字          文件、仓库、命令混着列（palettemix.go）。文件是所有仓库的，按"仓库/路径"模糊匹配，最近打开的靠前
//	名字:12[:3]   只找文件，打开后跳到第 12 行（第 3 列）
//	:12[:3]       在当前文件里跳到第 12 行
//	@名字         当前文件大纲里的符号（"父 › 子" 模糊匹配），回车跳过去
//	名字@符号     名字打分第一的文件和它大纲里的符号，回车打开文件跳过去（palettesym.go）
//	#名字         所有仓库里名字模糊匹配的符号，回车打开文件跳过去（langclient 的 symindex.go）
//	>名字         命令（菜单里的全部）和设置，显示分组和快捷键，现在不能用的灰掉；没敲字时最近用过的在最前
//	>git 参数     在最后碰过的仓库（GitRepo）里跑一条 git 命令，下面列最近跑过的
//	>term 名字    默认的 shell 和设置里的终端配置，回车在当前仓库开一个新终端（"用配置新建终端…"）
//	>snip 前缀    当前语言和所有语言的代码片段，回车插到光标处、开始跳位（"插入片段…"，langclient 的 snippets.go）
//	?名字         全部找法，每种一行，回车换过去（palettefind.go）
//	!名字         所有仓库的任务（npm scripts、make / just 目标……），回车在那个仓库的终端里跑（tasks.go）
//
// ⌘P 打开时输入是空的，⇧⌘P 带着 ">"，“运行 git 命令…”带着 ">git "，⌘T 带着 "#"，⇧⌘B 带着 "!"。

const (
	maxPaletteItems = 100 // 列表最多列多少项
	maxRecent       = 50  // 记住多少个最近打开的文件（state.json）
	maxGitHistory   = 20  // 记住多少条跑过的 git 命令
	recentBonus     = 30  // 最近打开的文件加的分（最近的一个加满，越早越少）
)

// PaletteState 是面板的状态。
type PaletteState struct {
	olCache olCache // 快速打开"名字@符号"读的没开着的文件的大纲（palettesym.go）
	Open    bool
	Text    string
	Sel     int
	Items   []PaletteItem
	Note    string // 输入框下面的一行提示（怎么用、没有匹配、不能跳行的原因……）
	hold    bool   // 这次的第一项不预选（palettemix.go）：回车什么都不做，按 ↓ 才选中它
	first   int    // 这次预选第几项（名字@符号 是第一个符号，@ 是光标所在的符号）
	reading bool   // Note 说的是还在后台读（文件列表、大纲、本地历史、符号索引）：前面转圈
	moved   bool   // 这次的输入下用户自己挪过选中：列表重算时留在原来那一项上
	listed  string // 上次算 Items 时的输入

	onDisk map[string]diskSeen // 最近打开的里不在文件列表上的，磁盘上有没有（palettequery.go）

	peek palettePeek // 编辑器跟着选着的行、符号预看到哪（palettepeek.go）

	History []string    // 跑过的 git 命令的参数，最新的在最后
	seen    paletteSeen // 上次算 Items 时看到的，变了才重算
	stale   bool        // 不管变没变，下一帧重算

	// 跳到定义找到好几处时开的面板（langclient 的 definition.go）：输入还是 "#"+defs 时只列同名的，按离 defFrom 近排
	defs    string
	defFrom *docs.Doc
	defQual string
	lspDefs []PaletteItem // 语言服务器给的几处：有就列它们，不按名字找
	lspNote string        // 列 lspDefs 时的提示（查找引用："N 处引用"）

	ask   paletteAsk   // 语言服务器的写操作借面板问用户；没在问是零值
	caret paletteCaret // 下一帧输入框里的光标放哪
}

// paletteAsk 是借面板问用户的一件事：在问的时候输入不按开头分找法，列表由 list 给。
type paletteAsk struct {
	mode   PaletteMode
	of     any    // 是哪一次问（*langclient.RenameAsk、*langclient.ActionAsk）
	sym    string // 标题里对着的符号（改名时的旧名字）
	server string // 标题里的语言服务器名，几个时用 ", " 连起来
	list   func(text string) ([]langclient.Item, string)

	busy string // 正在向服务器要第 pick 项的改动：输入框下面的那句，那一行转圈；空的是没在等
	pick int
}

// paletteSeen 是列表跟着变的东西：输入、各仓库的文件列表，和这种找法自己的（finder.follows）。
type paletteSeen struct {
	text, files string
	own         any
}

// paletteCaret 是面板自己换了输入框里的字以后，光标放哪。
type paletteCaret int8

const (
	caretStay paletteCaret = iota // 没换过，不动
	caretEnd                      // 末尾，接着打（开着时换了找法：开头已经填好了）
	caretAll                      // 全选着，打字就换掉（改名：旧名字）
)

// PaletteSel 是面板列表选中的行，列表绑着它：面板里没有别的动作会挪行，按行号就行。
func (pa PaletteMod) PaletteSel() *int { return &pa.st().Sel }

// PaletteInputs 是命令面板上绑着的值：开着（Esc、点外面时控件关掉它）和输入框里的字。
func (pa PaletteMod) PaletteInputs() (open *bool, text *string) {
	p := pa.st()
	return &p.Open, &p.Text
}

// handOver 是换工作区时新工作区 to 的面板从这里带过去的：跑过的 git 命令。
func (pa PaletteMod) handOver(to *Workspace) { to.Palette.History = pa.st().History }

// showDefs 开 "#"+word 面板，只列 word 的定义（跳到定义找到好几处）：离 from 近的在前，qual 是限定词；
// items 不空时列语言服务器给的这几处（定义、查找引用），note 是这时的提示。
func (pa PaletteMod) showDefs(word string, from *docs.Doc, qual string, items []PaletteItem, note string) {
	pa.OpenPalette("#" + word)
	p := pa.st()
	p.defs, p.defFrom, p.defQual, p.lspDefs, p.lspNote = word, from, qual, items, note
}

// openAsk 开面板问 ask 这件事，输入框里先放着 text，选着。
func (pa PaletteMod) openAsk(ask paletteAsk, text string) {
	pa.OpenPalette("")
	p := pa.st()
	p.ask, p.Text = ask, text
	if text != "" {
		p.caret = caretAll
	}
}

// asking 是面板还在问 of 这一次（等服务器补全操作时面板关了、换了就不做）。
func (pa PaletteMod) asking(of any) bool { return pa.st().ask.of == of }

// askBusy 是开始（pick ≥ 0）、结束（pick < 0）向服务器要第 pick 项的改动：那一行转圈，note 是输入框下面的那句。
// 面板已经不在问 of 了（关了、换了）就不管。
func (pa PaletteMod) askBusy(of any, pick int, note string) {
	if pa.asking(of) {
		p := pa.st()
		p.ask.busy, p.ask.pick = note, pick
	}
}

// symbolsChanged 是工作区符号变了：开着的 "#" 面板下一帧重算。
func (pa PaletteMod) symbolsChanged() {
	p := pa.st()
	if f, _ := finderOf(p.query()); p.Open && f.prefix == "#" {
		p.stale = true
	}
}

// resetAsk 清掉跳到定义、改名、代码操作这几种面板的状态（开、关面板时）。
func (p *PaletteState) resetAsk() {
	p.defs, p.defFrom, p.defQual, p.lspDefs, p.lspNote = "", nil, "", nil, ""
	p.ask, p.caret = paletteAsk{}, caretStay
}

// TakeCaret 是这一帧输入框里该选着的一段（按字符数；from == to 是光标），不用动时 ok 是 false。只回一次，界面调。
func (p *PaletteState) TakeCaret() (from, to int, ok bool) {
	c := p.caret
	p.caret = caretStay
	to = utf8.RuneCountInString(p.Text)
	if c == caretEnd {
		from = to
	}
	return from, to, c != caretStay
}

// Heading 是改名、代码操作模式在输入框上面的标题：做什么（“重命名”“代码操作”）、对着的符号（改名时的旧名字）、
// 哪个语言服务器；普通模式 what 为空。界面画成“重命名 helper · gopls”。
func (p *PaletteState) Heading() (what, sym, server string) {
	switch p.ask.mode {
	case PaletteRename:
		what = i18n.T("重命名")
	case PaletteCodeAction:
		what = i18n.T("代码操作")
	}
	return what, p.ask.sym, p.ask.server
}

// Resolving 是代码操作 it 正在向服务器要它的改动（resolve）：那一行转圈，回车先不接。
func (p *PaletteState) Resolving(it PaletteItem) bool {
	return p.ask.busy != "" && it.Kind == ItemCodeAction && it.pick == p.ask.pick
}

// Reading 是说明那一行说的事还在后台做着：文件列表、大纲、本地历史没读完，符号索引没建完，或者在等语言服务器。
func (p *PaletteState) Reading() bool { return p.reading || p.Busy() != "" }

// Busy 是代码操作模式里在等服务器时输入框下面的那句（不等时为空）。
func (p *PaletteState) Busy() string { return p.ask.busy }

// PaletteMode 是面板现在是哪种：普通（快速打开和命令）、改名、代码操作。
type PaletteMode int

const (
	PaletteNormal PaletteMode = iota
	PaletteRename
	PaletteCodeAction
)

// Mode 是面板现在的模式（界面按它换输入框的名字和占位）。
func (p *PaletteState) Mode() PaletteMode { return p.ask.mode }

// OpenPalette 打开面板，输入框里预先放 prefix（"" 快速打开、">" 命令、">git " git 命令、"@" 当前文件的符号、"#" 所有仓库里的符号），
// 并开始读还没读过的仓库的文件列表。
func (pa PaletteMod) OpenPalette(prefix string) {
	p := pa.st()
	if !p.Open {
		pa.a.Term().lendKeys()
	}
	p.Open, p.Text, p.Sel, p.stale, p.moved = true, prefix, 0, true, false
	p.resetAsk()
	p.caret = caretEnd
	pa.a.Hist().forgetDeleted()
	pa.a.Tree().EnsureAllFiles()
}

// ClosePalette 关掉面板。
func (pa PaletteMod) ClosePalette() {
	p := pa.st()
	pa.endPeek(true)
	p.Open, p.Text, p.Items, p.Note, p.seen = false, "", nil, "", paletteSeen{} // 关了不再留着标签
	p.resetAsk()
	pa.a.Hist().forgetDeleted()
	pa.a.LSP().LSPCancelSymbols()
}

// beginFrame 是开着时每帧重算一遍列表。
func (pa PaletteMod) beginFrame() {
	if pa.st().Open {
		pa.UpdatePalette()
	} else {
		pa.a.Term().keysBack()
	}
}

// Item 是列表里第 i 项。
func (p *PaletteState) Item(i int) *PaletteItem { return &p.Items[i] }

// UpdatePalette 在输入或文件列表变了之后重算列表；界面每帧画面板前调。
func (pa PaletteMod) UpdatePalette() {
	defer pa.syncPeek()
	p := pa.st()
	var b strings.Builder
	for _, r := range pa.a.Ws.Repos {
		f := FilesOf(r)
		fmt.Fprintf(&b, "%s:%t:%d\x00", r.Root, f.Loaded, f.Count)
	}
	seen := paletteSeen{text: p.Text, files: b.String()}
	if f, _ := finderOf(p.query()); f.follows != nil {
		seen.own = f.follows(pa)
	}
	if p.stale || seen != p.seen {
		p.seen, p.stale = seen, false
		pa.relist()
		return
	}
	// 列表没重算：命令能不能用不在签名里（算它得过一遍所有命令），就地刷新命令行，选中和滚动不动
	for i := range p.Items {
		switch it := &p.Items[i]; it.Kind {
		case ItemCommand:
			it.Detail, it.Off = pa.commandState(it.cmd)
		case ItemRepo:
			it.Detail = repoDetail(it.repo)
		}
	}
}

// relist 重算列表，定下选中哪一项：输入变了选第一项（hold 时不选）；输入没变——文件列表读完了、符号索引更新了——而用户已经
// 自己挪过选中，就留在那一项上，不把它从指头底下换走。
func (pa PaletteMod) relist() {
	p := pa.st()
	var kept *PaletteItem
	if p.moved = p.moved && p.Text == p.listed; p.moved && p.Sel >= 0 && p.Sel < len(p.Items) {
		kept = &p.Items[p.Sel]
	}
	p.hold, p.reading, p.first, p.listed = false, false, 0, p.Text
	p.Items, p.Note = pa.paletteItems(p.Text)
	if kept != nil {
		if i := slices.IndexFunc(p.Items, kept.same); i >= 0 {
			p.Sel = i
			pa.a.Win().ListDo(ListPalette, ScrollIntoView, i)
			return
		}
	}
	p.Sel = min(p.first, len(p.Items)-1)
	if p.hold {
		p.Sel = -1
	}
	if p.Sel > 0 { // "@" 从光标所在的符号开始
		pa.a.Win().ListDo(ListPalette, ScrollCenter, p.Sel)
		return
	}
	pa.a.Win().ListDo(ListPalette, ScrollStart, 0)
}

// MovePalette 把选中项上下移 d 项（↑ ↓，到头了绕回另一头；还没选中时 ↓ 是第一项、↑ 是最后一项）。
func (pa PaletteMod) MovePalette(d int) {
	p := pa.st()
	if n := len(p.Items); n > 0 {
		if p.Sel < 0 && d < 0 {
			p.Sel = 0
		}
		p.Sel, p.moved = ((p.Sel+d)%n+n)%n, true
		pa.a.Win().ListDo(ListPalette, ScrollIntoView, p.Sel)
	}
}

// paletteItems 按输入算列表和提示。
func (pa PaletteMod) paletteItems(text string) ([]PaletteItem, string) {
	if list := pa.st().ask.list; list != nil {
		items, note := list(text)
		return pa.langRows(items), note
	}
	f, q := finderOf(paletteQuery(text))
	return f.items(pa, q)
}

// quickItems 是不带开头的：最近打开的文件、粘来的路径、名字、名字:行、名字@符号。
func (pa PaletteMod) quickItems(text string) ([]PaletteItem, string) {
	text = dropMessage(text)
	if isPath(text) {
		if it, ok := pa.pathItem(text); ok {
			if it.at {
				return []PaletteItem{it}, i18n.Tf("回车打开并跳到%s", lineText(it.jump))
			}
			return []PaletteItem{it}, ""
		}
		text = plainPath(text)
	}
	if name, sym, ok := splitAt(text); ok {
		return pa.fileSymbolItems(text, name, sym)
	}
	name, j, at := splitLine(text)
	if name == "" {
		return pa.recentItems(), "" // 第一次用时什么都没有：输入框里那句够了，全部找法在 "?" 里
	}
	if at {
		return pa.orSearch(pa.fileItems(name, j, at))
	}
	return pa.mixItems(name)
}

// wsSymbolItems 是 "#名字"：所有仓库里的符号；跳到定义找到好几处时（showDefs）只列那几处。
func (pa PaletteMod) wsSymbolItems(q string) ([]PaletteItem, string) {
	p, lm := pa.st(), pa.a.LSP()
	list := lm.WorkspaceSymbolItems
	if q != "" && q == p.defs {
		if len(p.lspDefs) > 0 {
			return p.lspDefs, p.lspNote
		}
		list = func(q string) ([]langclient.Item, string) { return lm.DefinitionItems(q, p.defFrom, p.defQual) }
	}
	items, note := list(q)
	p.reading = lm.Indexing()
	return pa.langRows(items), note
}

// restoreItems 是 ">restore 名字"：本地历史里删掉的文件。
func (pa PaletteMod) restoreItems(q string) ([]PaletteItem, string) {
	items, note := pa.a.Hist().deletedItems(q)
	pa.st().reading = pa.a.Hist().readingDeleted()
	return items, note
}

// splitLine 拆开 "名字:行[:列]"（行、列从 1 数）；没有行号时 at 为 false。
func splitLine(s string) (name string, j docs.Jump, at bool) {
	s = strings.TrimSuffix(s, ":") // 行号、列号还没敲，或者从 grep -n、编译器的输出里粘来的 "名字:12:"
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return s, j, false
	}
	n, err := strconv.Atoi(s[i+1:])
	if err != nil || n < 1 {
		return s, j, false
	}
	if k := strings.LastIndexByte(s[:i], ':'); k >= 0 {
		if l, err := strconv.Atoi(s[k+1 : i]); err == nil && l >= 1 {
			return s[:k], docs.Jump{Line: l - 1, Col: n - 1}, true
		}
	}
	return s[:i], docs.Jump{Line: n - 1}, true
}

func lineText(j docs.Jump) string {
	s := i18n.Tf("第 %d 行", j.Line+1)
	if j.Col > 0 {
		s += i18n.Tf("第 %d 列", j.Col+1)
	}
	return s
}

// lineItems 是 ":行[:列]"：在当前文件里跳。没敲行号时说能敲几到几；比最后一行还大的跳到最后一行。
func (pa PaletteMod) lineItems(text string) ([]PaletteItem, string) {
	d := pa.a.Ed().CurrentDoc()
	if d == nil {
		return nil, i18n.T("先打开一个文件再跳行")
	}
	n := 0
	if d.IsChangeDiff() && d.UsingGed() { // Grove 自己画的 Diff：跳新的一边的行
		n = d.DiffModel.View.LineCount()
	} else if _, ok := d.Cursor(); ok {
		n = d.Buf.LineCount()
	} else {
		return nil, i18n.T("先打开一个文件再跳行")
	}
	name, j, at := splitLine(":" + strings.TrimSpace(text))
	if !at || name != "" {
		return nil, i18n.Tf("输入行号，1 到 %d（后面可以接 :列号）", n)
	}
	it := PaletteItem{Kind: ItemLine, Text: i18n.Tf("跳到%s", lineText(j)), Detail: i18n.Tn("%s · 共 %d 行", d.Title, n), jump: j, at: true}
	if j.Line >= n {
		it.Text, it.Detail, it.jump = i18n.T("跳到最后一行"), i18n.Tn("%s 只有 %d 行", d.Title, n), docs.Jump{Line: n - 1}
	}
	return []PaletteItem{it}, pa.peekNote(d, it.jump.Line, lineText(it.jump))
}

// symbolItems 是 "@"：当前文件大纲里模糊匹配 q 的符号（匹配"父 › 子"，名字里命中的靠前）；q 为空时按文件里的顺序，先选着光标所在的那个。
func (pa PaletteMod) symbolItems(q string) ([]PaletteItem, string) {
	d := pa.a.Ed().CurrentDoc()
	if d == nil || d.IsChangeDiff() || d.Buf == nil {
		return nil, i18n.T("先打开一个文件再找符号")
	}
	tree := d.Outline()
	if tree == nil || d.Buf.Len() > outline.MaxBytes {
		return nil, i18n.Tf("%s 没有大纲", d.Title)
	}
	if len(tree.Flat) == 0 {
		return nil, i18n.T("没有符号")
	}
	items := symbolsOf(tree.Flat, q, 0)
	if len(items) == 0 {
		return nil, i18n.T("没有匹配的符号")
	}
	if line, ok := d.ReadingLine(); ok && q == "" {
		pa.st().first = max(tree.At(line), 0)
	}
	return items, ""
}

// fileHit 是快速打开匹配上的一个文件；命中的字等留下来的定了再算。
type fileHit struct {
	repo  *Repo
	rel   string
	score int
	tight bool // 命中的字对得齐（fuzzy.Pattern.Rank）
	here  bool // 在当前仓库里
}

// cmpFileHit 排快速打开的文件：分高的、当前仓库的、短的靠前，再按字母。
func cmpFileHit(x, y fileHit) int {
	if x.score == y.score && x.here != y.here {
		if x.here {
			return -1
		}
		return 1
	}
	if c := cmp.Or(y.score-x.score, len(x.repo.Name)+len(x.rel)-len(y.repo.Name)-len(y.rel)); c != 0 {
		return c
	}
	if x.repo == y.repo { // 每敲一个字要比几十万次，不拼串
		return strings.Compare(x.rel, y.rel)
	}
	return cmp.Or(strings.Compare(x.repo.Name, y.repo.Name), strings.Compare(x.rel, y.rel))
}

// fileItems 是所有仓库里按"仓库/路径"（repo.Path）模糊匹配 q 的文件（bestFiles）；at 时回车打开并跳到 j。
func (pa PaletteMod) fileItems(q string, j docs.Jump, at bool) ([]PaletteItem, string) {
	pat := fuzzy.New(q)
	top, total, loading := pa.bestFiles(pat)
	note := filesNote(total, loading)
	if at && len(top) > 0 {
		note = i18n.Tf("回车打开并跳到%s", lineText(j))
	}
	return pa.fileRows(pat, top, j, at), note
}

// bestFiles 是所有仓库里匹配 pat 的文件：分高的、最近打开的、短的靠前，最多留 maxPaletteItems 个；有对得齐的（tight）
// 就只要对得齐的，零零散散凑得出这几个字的不列。total 是一共几个，loading 是还有仓库的文件列表没读完。每敲一个字所有文件都要过一遍：先只打分，只有最好的那些才算命中了哪些字（fileRows）。
func (pa PaletteMod) bestFiles(pat fuzzy.Pattern) (top []fileHit, total int, loading bool) {
	type file struct {
		repo *Repo
		rel  string
	}
	recent := map[file]int{}
	beside := map[*Repo][]string{} // 不在文件列表里的（.env.local 这样 Git 忽略的）：打开过就找得到
	for i, f := range pa.RecentFiles() {
		recent[file{f.Repo, f.Rel}] = i
		if t := FilesOf(f.Repo); t.Loaded && !inFileList(t, f.Rel) {
			beside[f.Repo] = append(beside[f.Repo], f.Rel)
		}
	}
	var text []byte
	here, onlyTight := pa.a.Ws.Current(), false
	for _, r := range pa.a.Ws.Repos {
		if !FilesOf(r).Loaded {
			loading = true
			pa.st().reading = true
			continue
		}
		text = append(text[:0], repo.Path(pa.a.Ws.Repos, r.Name, "")...)
		prefix := len(text)
		for _, paths := range [][]string{FilesOf(r).Paths, beside[r]} {
			for _, rel := range paths {
				text = append(text[:prefix], rel...)
				sc, tight, ok := pat.RankPathBytes(text, bytes.LastIndexByte(text, '/')+1)
				if !ok || onlyTight && !tight {
					continue
				}
				if tight && !onlyTight { // 前面留下的都是散的
					top, total, onlyTight = top[:0], 0, true
				}
				total++
				h := fileHit{repo: r, rel: rel, score: sc, tight: tight, here: r == here}
				if k, ok := recent[file{r, rel}]; ok {
					h.score += recentBonus * (maxRecent - k) / maxRecent
				}
				if n := len(top); n == maxPaletteItems && cmpFileHit(top[n-1], h) <= 0 {
					continue // 比留着的都差：绝大多数在这里就过了
				}
				if i, _ := slices.BinarySearchFunc(top, h, cmpFileHit); i < maxPaletteItems {
					top = slices.Insert(top[:min(len(top), maxPaletteItems-1)], i, h)
				}
			}
		}
	}
	return top, total, loading
}

// filesNote 是文件的结果下面的提示。
func filesNote(total int, loading bool) string {
	switch {
	case total == 0 && loading:
		return i18n.T("正在读文件列表…")
	case total == 0:
		return i18n.T("没有匹配的文件")
	case total > maxPaletteItems:
		return i18n.Tf("%d 个文件匹配，只列最好的 %d 个", total, maxPaletteItems)
	}
	return ""
}

// fileRows 是 bestFiles 留下的文件列成的行，命中的字这时才算。
func (pa PaletteMod) fileRows(pat fuzzy.Pattern, top []fileHit, j docs.Jump, at bool) []PaletteItem {
	items := make([]PaletteItem, len(top))
	for i, h := range top {
		text := repo.Path(pa.a.Ws.Repos, h.repo.Name, h.rel)
		name := strings.LastIndexByte(text, '/') + 1
		_, hits, _ := pat.MatchPath(text, name)
		items[i] = PaletteItem{Kind: ItemFile, Text: text, Name: name, Hits: hits, repo: h.repo, path: h.rel, jump: j, at: at}
	}
	return items
}

// commandState 是命令那一行右边的说明和它现在能不能用；能不能用随状态变（取回做完、换了标签），
// 列表不重算时 UpdatePalette 每帧拿它刷新命令行。
func (pa PaletteMod) commandState(c *Command) (string, bool) {
	detail := i18n.T(cmp.Or(c.Group, c.Context.String()))
	if r := pa.a.Ws.GitRepo(); r != nil && !r.Plain && c.onGitRepo() { // 在哪个仓库、哪个分支上跑；只有一个仓库时不写它的名字
		if len(pa.a.Ws.Repos) > 1 {
			detail += " · " + r.Name
		}
		if b := r.HeadName(); b != "" {
			detail += " · " + b
		}
	}
	if c.Section != "" {
		detail += " · " + i18n.T(c.Section)
	}
	if r := pa.a.Ws.GitRepo(); c.ID == "git.openWeb" && r != nil && r.Extra.Web.OK() {
		detail += " · " + pa.a.Git().WebOf(r).Host // 在哪个网站开
	}
	if l := pa.a.Tree().FileUndoLabel(); c.ID == "tree.undo" && l != "" {
		detail += " · " + l // 要撤的是什么
	}
	if why := pa.a.WhyNot(c); why != "" {
		detail += " · " + why // 灰着的 Git 操作写上为什么
	}
	return detail, !pa.a.CanRun(c)
}

// commandItems 是 ">q"：名字对得上 q 的命令和设置。q 为空时最近用过的在最前，下面是全部命令，按菜单的次序。名字就是 q 的在最前，
// 然后是能用的命令、设置、现在不能用的命令；零散凑得齐几个字的只在没有对得齐的时才列（和文件一样，fuzzy.Pattern.Rank）。
func (pa PaletteMod) commandItems(q string) ([]PaletteItem, string) {
	pat := fuzzy.New(q)
	if pat.Empty() {
		return pa.allCommands(), ""
	}
	hs := slices.Concat(pa.commandHits(q, &pat), pa.settingHits(q))
	if slices.ContainsFunc(hs, func(h rowHit) bool { return h.tight }) {
		hs = slices.DeleteFunc(hs, func(h rowHit) bool { return !h.tight })
	}
	slices.SortStableFunc(hs, func(x, y rowHit) int { return cmp.Or(x.rank()-y.rank(), y.score-x.score) })
	items := make([]PaletteItem, len(hs), len(hs)+1)
	for i, h := range hs {
		items[i] = h.item
	}
	// 敲的不是命令名也行：最后一项把它当 shell 命令放进当前仓库的终端，回不回车自己定。
	if r := pa.a.Ws.Current(); r != nil {
		text := i18n.Tf("在终端运行：%s", q)
		items = append(items, PaletteItem{Kind: ItemTerm, Text: text, Name: len(text) - len(q),
			Detail: i18n.Tf("放进 %s 的终端，不回车", r.Name), run: func() { pa.a.Term().RunInTerminal(q) }})
	}
	if len(hs) == 0 {
		pa.st().hold = true // 只剩“在终端运行”：不预选，回车不该把敲错的命令名送进终端
		return items, i18n.T("没有匹配的命令；在当前仓库跑 git 命令请敲 >git 加参数")
	}
	return items, ""
}

// allCommands 是还没敲字时的命令面板：最近用过的（现在能用的），隔一道线，然后是别的命令，按菜单的次序。
func (pa PaletteMod) allCommands() []PaletteItem {
	hs := pa.commandHits("", nil)
	var items []PaletteItem
	for _, id := range pa.a.W.Shared.RecentCommands {
		if i := slices.IndexFunc(hs, func(h rowHit) bool { return h.item.cmd.ID == id && !h.item.Off }); i >= 0 {
			it := hs[i].item
			it.Recent = len(items) == 0
			items = append(items, it)
			hs = slices.Delete(hs, i, i+1)
		}
	}
	for i, h := range hs {
		h.item.Rule = i == 0 && len(items) > 0
		items = append(items, h.item)
	}
	return items
}

// noteCommand 把在面板里跑的命令记到最前面（去重，最多 workspace.MaxRecentCommands 个）。
func (pa PaletteMod) noteCommand(c *Command) {
	sh := pa.a.W.Shared
	rest := slices.DeleteFunc(slices.Clone(sh.RecentCommands), func(id string) bool { return id == c.ID })
	sh.RecentCommands = append([]string{c.ID}, rest[:min(len(rest), workspace.MaxRecentCommands-1)]...)
	pa.a.MarkDirty()
}

// gitItems 是 ">git 参数"：第一项跑这条命令，下面是最近跑过的（匹配参数的）。
func (pa PaletteMod) gitItems(args string) ([]PaletteItem, string) {
	r := pa.a.Ws.GitRepo()
	if r == nil {
		return nil, i18n.T("列表里没有仓库")
	}
	where := r.Name
	if b := r.HeadName(); b != "" {
		where += " · " + b
	}
	var items []PaletteItem
	why := git.NeedsTerminal(git.SplitArgs(args))
	if args != "" {
		detail := "" // 在哪个仓库里跑，底下那句说了
		if why != "" {
			detail = i18n.Tf("在 %s 的终端里运行", where)
		}
		items = append(items, PaletteItem{Kind: ItemGit, Text: "git " + args, Detail: detail, run: func() {
			if r := pa.a.Ws.GitRepo(); r != nil {
				pa.RunCommand(r, args)
			}
		}})
	}
	pat := fuzzy.New(args)
	for _, h := range slices.Backward(pa.st().History) {
		if h == args {
			continue
		}
		if _, ok := pat.Score(h, 0); ok {
			items = append(items, PaletteItem{Kind: ItemGitHistory, Text: "git " + h, Detail: i18n.T("最近运行过"),
				stay: true, run: func() { pa.st().Text = ">git " + h }})
		}
	}
	if why != "" {
		return items, i18n.Tf("这条会在终端里跑：%s", why)
	}
	return items, i18n.Tf("在 %s 里运行，输出在底栏的“输出”里", where)
}

// profileItems 是 ">term 名字"：默认的 shell 和每个终端配置（名字模糊匹配），右边是跑的命令；一个都对不上的找命令。
func (pa PaletteMod) profileItems(q string) ([]PaletteItem, string) {
	s := &pa.a.W.Shared.Settings
	pat := fuzzy.New(q)
	var items []PaletteItem
	add := func(name, text string, cmd []string) {
		if _, hits, ok := pat.Match(text, 0); ok {
			quoted := make([]string, len(cmd))
			for i, w := range cmd {
				quoted[i] = shellrun.Quote(w)
			}
			items = append(items, PaletteItem{Kind: ItemProfile, Text: text, Hits: hits, Detail: strings.Join(quoted, " "),
				run: func() { pa.a.Term().NewTerminalProfile(pa.a.Term().TermRepo(), "", name) }})
		}
	}
	add("", i18n.T("默认"), workspace.DefaultShellCommand(cmp.Or(s.Shell, shellrun.Default())))
	for _, pr := range s.Profiles() {
		add(pr.Name, pr.Name, pr.Command())
	}
	if len(items) == 0 {
		return pa.commandItems("term " + q) // 当成找命令（英文界面敲 "term..." 找终端的命令）
	}
	return items, i18n.Tf("在 %s 里新建终端；配置在设置 → 终端 → 其他配置里加", pa.a.Term().TermRepo().Name)
}

// snippetItems 是 ">snip 前缀"：当前标签能用的片段（它的语言的和所有语言的），前缀或说明模糊匹配，右边是说明。
func (pa PaletteMod) snippetItems(q string) ([]PaletteItem, string) {
	d := pa.a.Ed().CurrentDoc()
	snips, ok := pa.a.LSP().SnippetsFor(d)
	if !ok {
		return nil, i18n.T("当前标签不是能改的文件，插不了片段")
	}
	pat := fuzzy.New(q)
	var items []PaletteItem
	for _, sn := range snips {
		_, hits, ok := pat.Match(sn.Prefix, 0)
		if !ok {
			if _, ok = pat.Score(sn.Description(), 0); !ok {
				continue
			}
			hits = nil
		}
		items = append(items, PaletteItem{Kind: ItemSnippet, Text: sn.Prefix, Hits: hits, Detail: sn.Description(), run: func() {
			pa.a.LSP().InsertSnippet(pa.a.Ed().CurrentDoc(), sn)
			pa.a.Win().RequestFocus(FocusEditor)
		}})
	}
	if len(items) == 0 {
		return nil, i18n.T("没有对得上的片段；片段在设置 → 片段里看，目录里的 JSON 自己加")
	}
	return items, i18n.T("回车插到光标处，Tab / ⇧Tab 在跳位之间走")
}

// AcceptPalette 执行第 i 项（回车、点击）：打开文件（固定标签）、跳行、跑命令；
// 选最近跑过的 git 命令只是把它填回输入框，再回车才跑。
func (pa PaletteMod) AcceptPalette(i int) { pa.acceptPalette(i, false) }

// AcceptPaletteSide 是面板里的 ⌥回车、一行右边的“在侧边打开”（Side）：文件项在侧边打开（OpenFileSide，带行号的再跳过去），别的项和回车一样。
func (pa PaletteMod) AcceptPaletteSide(i int) { pa.acceptPalette(i, true) }

func (pa PaletteMod) acceptPalette(i int, side bool) {
	p := pa.st()
	if i < 0 || i >= len(p.Items) {
		return
	}
	it := p.Items[i]
	switch {
	case it.cmd != nil:
		if !pa.a.CanRun(it.cmd) { // 按现在的状态判，不按列表上次算的
			if it.cmd.Tells && pa.a.WhyNot(it.cmd) != "" {
				pa.ClosePalette() // 提示上有按钮，别让面板挡着
				pa.a.run(it.cmd)
				return
			}
			pa.a.SayNot(cmp.Or(pa.a.WhyNot(it.cmd), i18n.Tf("“%s”现在不能用", it.Text)))
			return
		}
		pa.ClosePalette()
		pa.noteCommand(it.cmd)
		pa.a.run(it.cmd)
	case it.run != nil:
		if !it.stay {
			pa.ClosePalette()
		}
		it.run()
	case !it.stay:
		pa.goTo(it, side)
	}
}

// goTo 关掉面板，去 it 指的地方：打开文件（固定标签；side 是在侧边），或者就在当前文件里跳。
func (pa PaletteMod) goTo(it PaletteItem, side bool) {
	ed := pa.a.Ed()
	here := it.repo == nil && it.abs == ""
	if here {
		pa.endPeek(false) // 预看着的地方就是要去的：看得见，跳过去不再滚
	}
	pa.ClosePalette()
	if it.repo != nil && pa.a.RepoFor(it.repo.Root) == nil {
		pa.a.SayNot(i18n.Tf("%s 已经不在列表里了", it.repo.Name))
		return
	}
	switch {
	case it.locked:
		pa.a.LSP().OpenLocked(it.abs, it.jump)
	case it.abs != "":
		if d := ed.OpenPath(it.abs); it.at {
			ed.jumpIn(d, it.jump, false)
		}
	case here && it.Kind == ItemSymbol:
		ed.ShowLine(it.jump)
	case here:
		ed.JumpHere(it.jump)
	case side:
		if d := ed.OpenFileSide(it.repo, it.path); it.at {
			ed.jumpIn(d, it.jump, false)
		}
	case it.at:
		ed.OpenAt(it.repo, it.path, it.jump, true)
	default:
		ed.OpenFile(it.repo, it.path, true)
	}
	pa.a.Win().RequestFocus(FocusEditor)
	if it.opened != nil {
		it.opened()
	}
}

// noteRecent 把刚切到的文件标签记到最近打开的最前面（快速打开里靠前，存进 state.json）。
func (pa PaletteMod) noteRecent(d *docs.Doc) {
	if !d.IsFile() || d.Root == "" || d.Abs == "" {
		return
	}
	rs := pa.a.W.Shared.Recent
	if len(rs) > 0 && rs[0] == d.Abs {
		return
	}
	if i := slices.Index(rs, d.Abs); i >= 0 {
		rs = slices.Delete(rs, i, i+1)
	}
	rs = slices.Insert(rs, 0, d.Abs)
	pa.a.W.Shared.Recent = rs[:min(len(rs), maxRecent)]
	pa.a.MarkDirty()
}

// recentMoved 是应用里把 from（磁盘路径，文件或目录）改名成了 to：最近打开的跟着换，不然快速打开里还列着没了的那个。
func (pa PaletteMod) recentMoved(from, to string) {
	for i, abs := range pa.a.W.Shared.Recent {
		if files.Under(filepath.ToSlash(abs), filepath.ToSlash(from)) {
			pa.a.W.Shared.Recent[i] = to + abs[len(from):]
			pa.a.MarkDirty()
		}
	}
}

// RunCommand 在仓库 r 里跑一条用户敲的 git 命令（命令面板的 ">git "，git 可省）：排进仓库的队列（queue.go），
// 跑完输出记进底栏的"输出"并切过去（Ending.Output），失败再弹一句。不开编辑器（git.RunOp）；要凭据时弹凭据框（askpass.go）。
func (pa PaletteMod) RunCommand(r *Repo, line string) {
	args := git.SplitArgs(line)
	if len(args) == 0 {
		return
	}
	if r.Plain && args[0] != "init" {
		pa.a.SayNot(i18n.T("当前文件夹不是 Git 仓库")) // git init 能跑：跑完重读就成了仓库
		return
	}
	cmd := "git " + strings.Join(args, " ")
	p := pa.st()
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "git "))
	if i := slices.Index(p.History, line); i >= 0 {
		p.History = slices.Delete(p.History, i, i+1)
	}
	p.History = append(p.History, line)
	if len(p.History) > maxGitHistory {
		p.History = p.History[len(p.History)-maxGitHistory:]
	}
	if why := git.NeedsTerminal(args); why != "" { // 这里不开编辑器、不能一块块选：交给终端
		pa.a.Term().runGitInTerm(r, line)
		pa.a.Say(i18n.Tf("%s：%s，已在终端里运行", cmd, why))
		return
	}
	pa.a.Ops().enqueue(r, &Op{Label: cmd, Cmd: "$ " + cmd, Args: args, End: func(out string, err error) Ending {
		e := Ending{Output: true}
		if strings.TrimSpace(out) == "" {
			e.Log = i18n.T("（没有输出）")
		}
		return e
	}})
}

// SelectPaletteRow 选中面板的第 i 项（鼠标真的动到了那一行上）。
func (pa PaletteMod) SelectPaletteRow(i int) { pa.st().Sel, pa.st().moved = i, true }
