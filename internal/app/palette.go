package app

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/tasks"
)

// 这个文件是快速打开和命令面板：同一个浮层，按输入的开头分模式。
//
//	（空）        最近打开的文件（当前的除外）
//	名字          所有仓库的文件按"仓库/路径"模糊匹配，最近打开的靠前；"名字:12[:3]" 打开后跳到第 12 行（第 3 列）
//	:12[:3]       在当前文件里跳到第 12 行
//	@名字         当前文件大纲里的符号（"父 › 子" 模糊匹配），回车跳过去
//	名字@符号     名字打分第一的文件和它大纲里的符号，回车打开文件跳过去（palettesym.go）
//	#名字         所有仓库里名字模糊匹配的符号，回车打开文件跳过去（symindex.go）
//	>名字         命令（菜单里的全部），显示分组和快捷键，现在不能用的灰掉
//	>git 参数     在当前仓库里跑一条 git 命令（替代原来的 ⌘K 对话框），下面列最近跑过的
//	>term 名字    默认的 shell 和设置里的终端配置，回车在当前仓库开一个新终端（"用配置新建终端…"）
//	>snip 前缀    当前语言和所有语言的代码片段，回车插到光标处、开始跳位（"插入片段…"，snippets.go）
//	!名字         所有仓库的任务（npm scripts、make / just 目标……），回车在那个仓库的终端里跑（tasks.go）
//
// ⌘P 打开时输入是空的，⇧⌘P 带着 ">"，⌘K 带着 ">git "，⌘T 带着 "#"，⇧⌘B 带着 "!"。

const (
	maxPaletteItems = 100 // 列表最多列多少项
	maxRecent       = 50  // 记住多少个最近打开的文件（state.json）
	maxGitHistory   = 20  // 记住多少条跑过的 git 命令
	recentBonus     = 30  // 最近打开的文件加的分（最近的一个加满，越早越少）
)

// PaletteKind 是面板里的一项是什么。
type PaletteKind int

const (
	ItemFile       PaletteKind = iota // 仓库里的文件
	ItemLine                          // 当前文件里的一行
	ItemCommand                       // 注册表里的命令
	ItemGit                           // 跑输入的这条 git 命令
	ItemGitHistory                    // 跑过的 git 命令：选它把它填回输入框
	ItemTerm                          // 把输入的这行放进当前仓库的终端（不回车）
	ItemSymbol                        // 当前文件大纲里的一个符号（@）
	ItemProfile                       // 用这个终端配置新建终端（>term ）
	ItemTask                          // 在仓库的终端里跑这个任务（!）
	ItemSnippet                       // 把这条片段插进当前标签（>snip ）
	ItemDeleted                       // 从本地历史恢复这个删掉的文件（>restore ）
	ItemRename                        // 改名模式：用输入的名字改名（lsprename.go）
	ItemCodeAction                    // 代码操作模式：执行这个代码操作（lspaction.go）
)

// PaletteItem 是面板列表的一项。
type PaletteItem struct {
	Kind   PaletteKind
	Text   string       // 匹配和显示的文字：仓库/路径、命令名、git 命令
	Name   int          // Text 里文件名开始的字节下标（"@" 符号是名字、"!" 任务是命令开始的；其他项为 0）
	Hits   []int        // 命中的字在 Text 里的字节下标
	Detail string       // 右边的灰字：命令的分组、git 命令在哪个仓库跑
	Keys   string       // 命令的快捷键
	Recent bool         // 最近打开过的文件、最近跑过的任务
	Off    bool         // 现在不能用的命令
	Sym    outline.Kind // ItemSymbol 的种类（界面画小字）
	Under  bool         // "名字@符号"里列在文件下面的符号（界面缩进一格）
	Loc    string       // "#" 工作区符号在哪：仓库/路径:行号（界面画在右边）

	repo *Repo
	path string
	cmd  *Command
	args string    // git 命令的参数（不带 git）
	jump docs.Jump // ItemLine、ItemSymbol，和带 :行号 的文件
	at   bool      // 有 jump
	task tasks.Task
	snip snippets.Snippet
	abs  string // 仓库外的文件（语言服务器给的定义在标准库、模块缓存里）：只读打开再跳到 jump
	ref  bool   // 查找引用的一处（不记进最近跳过的符号）
	pick int    // ItemCodeAction 在 actionAsk.list 里的下标

	Group     int  // ItemCodeAction 的分组：0 快速修复、1 重构、2 源代码操作、3 其他（界面按它画图标）
	Preferred bool // ItemCodeAction 是服务器推荐的（界面画“推荐”）
}

// PaletteState 是面板的状态。
type PaletteState struct {
	olCache olCache // 快速打开"名字@符号"读的没开着的文件的大纲（palettesym.go）
	Open    bool
	Text    string
	Sel     int
	Items   []PaletteItem
	Note    string // 输入框下面的一行提示（怎么用、没有匹配、不能跳行的原因……）

	History []string // 跑过的 git 命令的参数，最新的在最后
	sig     string   // 上次算 Items 时的输入和文件数，变了才重算

	// 跳到定义找到好几处时开的面板（definition.go）：输入还是 "#"+defs 时只列同名的，按离 defFrom 近排
	defs    string
	defFrom *docs.Doc
	defQual string
	lspDefs []PaletteItem // 语言服务器给的几处（lsp.go）：有就列它们，不按名字找
	lspNote string        // 列 lspDefs 时的提示（查找引用："N 处引用"）

	// 语言服务器的写操作借面板问用户（第 3 期）：有一个时输入不按开头分模式
	rename    *renameAsk // 改名模式：输入是新名字（lsprename.go）
	actions   *actionAsk // 代码操作模式：输入筛标题（lspaction.go）
	selectAll bool       // 下一帧选中输入框里的字（改名模式开的时候：旧名字选着，打字就换掉）
}

// selRef 是面板列表的选中行（ListSel 绑它）。
func (p *PaletteState) selRef() *int { return &p.Sel }

// inputs 是面板上绑着的开关和输入框里的字（PaletteInputs）。
func (p *PaletteState) inputs() (*bool, *string) { return &p.Open, &p.Text }

// inherit 是换工作区时从旧面板带过来的：跑过的 git 命令。
func (p *PaletteState) inherit(o *PaletteState) { p.History = o.History }

// showDefs 让刚开的 "#"+word 面板只列 word 的定义（跳到定义找到好几处）：离 from 近的在前，qual 是限定词；
// items 不空时列语言服务器给的这几处（定义、查找引用），note 是这时的提示。
func (p *PaletteState) showDefs(word string, from *docs.Doc, qual string, items []PaletteItem, note string) {
	p.defs, p.defFrom, p.defQual, p.lspDefs, p.lspNote = word, from, qual, items, note
}

// defOrigin 是跳到定义时开面板的文件和限定词（definitionItems 按它排、筛）。
func (p *PaletteState) defOrigin() (*docs.Doc, string) { return p.defFrom, p.defQual }

// askRename 把刚开的面板换成改名模式：输入框里是旧名字，选着。
func (p *PaletteState) askRename(ask *renameAsk) {
	p.rename, p.Text, p.selectAll = ask, ask.old, true
}

// askActions 把刚开的面板换成代码操作模式。
func (p *PaletteState) askActions(ask *actionAsk) { p.actions = ask }

// askingActions 是面板还在问 ask 这一组代码操作（等服务器补全操作时面板关了、换了就不做）。
func (p *PaletteState) askingActions(ask *actionAsk) bool { return p.actions == ask }

// symbolsChanged 是工作区符号变了：开着的 "#" 面板下一帧重算。
func (p *PaletteState) symbolsChanged() {
	if p.Open && strings.HasPrefix(p.Text, "#") {
		p.sig = "\x00"
	}
}

// TakeSelectAll 是这一帧要不要选中输入框里的字（只回一次 true，界面调）。
func (p *PaletteState) TakeSelectAll() bool {
	s := p.selectAll
	p.selectAll = false
	return s
}

// Heading 是改名、代码操作模式在输入框上面的标题：做什么（“重命名”“代码操作”）、对着的符号（改名时的旧名字）、
// 哪个语言服务器；普通模式 what 为空。界面画成“重命名 helper · gopls”。
func (p *PaletteState) Heading() (what, sym, server string) {
	switch {
	case p.rename != nil:
		return i18n.T("重命名"), p.rename.old, p.rename.srv
	case p.actions != nil:
		return i18n.T("代码操作"), "", p.actions.name
	}
	return "", "", ""
}

// Resolving 是代码操作 it 正在向服务器要它的改动（resolve）：那一行转圈，回车先不接。
func (p *PaletteState) Resolving(it PaletteItem) bool {
	ask := p.actions
	return ask != nil && ask.busy && it.Kind == ItemCodeAction && it.pick == ask.at
}

// Busy 是代码操作模式里在等服务器时输入框下面的那句（不等时为空）。
func (p *PaletteState) Busy() string {
	if ask := p.actions; ask != nil && ask.busy && ask.at < len(ask.list) {
		name := ask.name
		if s := ask.list[ask.at].srv; s != nil {
			name = s.Name()
		}
		return i18n.Tf("正在向 %s 要“%s”的改动…", name, ask.list[ask.at].a.Title)
	}
	return ""
}

// PaletteMode 是面板现在是哪种：普通（快速打开和命令）、改名、代码操作。
type PaletteMode int

const (
	PaletteNormal PaletteMode = iota
	PaletteRename
	PaletteCodeAction
)

// Mode 是面板现在的模式（界面按它换输入框的名字和占位）。
func (p *PaletteState) Mode() PaletteMode {
	switch {
	case p.rename != nil:
		return PaletteRename
	case p.actions != nil:
		return PaletteCodeAction
	}
	return PaletteNormal
}

// OpenPalette 打开面板，输入框里预先放 prefix（"" 快速打开、">" 命令、">git " git 命令、"@" 当前文件的符号、"#" 所有仓库里的符号），
// 并开始读还没读过的仓库的文件列表。
func (pa PaletteMod) OpenPalette(prefix string) {
	p := &pa.a.Ws.Palette
	p.Open, p.Text, p.Sel, p.sig = true, prefix, 0, "\x00"
	p.defs, p.defFrom, p.defQual, p.lspDefs, p.lspNote = "", nil, "", nil, ""
	p.rename, p.actions, p.selectAll = nil, nil, false
	for _, r := range pa.a.Ws.Repos {
		pa.tree().EnsureFiles(r)
	}
}

// ClosePalette 关掉面板。
func (pa PaletteMod) ClosePalette() {
	p := &pa.a.Ws.Palette
	p.Open, p.Text, p.Items, p.Note, p.sig = false, "", nil, "", ""
	p.defs, p.defFrom, p.defQual, p.lspDefs, p.lspNote = "", nil, "", nil, ""
	p.rename, p.actions, p.selectAll = nil, nil, false
	pa.lspItems().lspCancelWsym()
}

// UpdatePalette 在输入或文件列表变了之后重算列表；界面每帧画面板前调。
func (pa PaletteMod) UpdatePalette() {
	p := &pa.a.Ws.Palette
	var b strings.Builder
	b.WriteString(p.Text)
	for _, r := range pa.a.Ws.Repos {
		fmt.Fprintf(&b, "\x00%s:%v:%d", r.Root, FilesOf(r).Loaded, FilesOf(r).Count)
	}
	if d := pa.ed().CurrentDoc(); strings.HasPrefix(p.Text, "@") && d != nil && d.Buf != nil {
		fmt.Fprintf(&b, "\x00@%p:%d", d, d.Buf.Version()) // 符号跟着当前标签和它的内容
	}
	if strings.HasPrefix(p.Text, "#") {
		iv, sv := pa.a.Ws.lsps.symVer()
		fmt.Fprintf(&b, "\x00#%d:%d", iv, sv) // 索引建着、更新了，语言服务器的结果回来了
	}
	if strings.HasPrefix(p.Text, "!") {
		fmt.Fprintf(&b, "\x00!%d", pa.a.Ws.taskVer) // 读完状态才有任务
	}
	if sig := b.String(); sig != p.sig {
		p.sig = sig
		p.Items, p.Note = pa.paletteItems(p.Text)
		p.Sel = min(0, len(p.Items)-1)
		pa.win().ListDo(ListPalette, ScrollStart, 0)
	}
}

// MovePalette 把选中项上下移 d 项（↑ ↓，到头了绕回另一头）。
func (pa PaletteMod) MovePalette(d int) {
	p := &pa.a.Ws.Palette
	if n := len(p.Items); n > 0 {
		p.Sel = ((p.Sel+d)%n + n) % n
		pa.win().ListDo(ListPalette, ScrollIntoView, p.Sel)
	}
}

// paletteItems 按输入算列表和提示。
func (pa PaletteMod) paletteItems(text string) ([]PaletteItem, string) {
	if ask := pa.a.Ws.Palette.rename; ask != nil {
		return pa.lspItems().renameItems(ask, text)
	}
	if ask := pa.a.Ws.Palette.actions; ask != nil {
		return pa.lspItems().actionItems(ask, text)
	}
	if rest, ok := strings.CutPrefix(text, "@"); ok {
		return pa.symbolItems(strings.TrimSpace(rest))
	}
	if rest, ok := strings.CutPrefix(text, "#"); ok {
		if w := pa.a.Ws.Palette.defs; w != "" && strings.TrimSpace(rest) == w {
			if ds := pa.a.Ws.Palette.lspDefs; len(ds) > 0 {
				return ds, pa.a.Ws.Palette.lspNote
			}
			return pa.lspItems().definitionItems(w)
		}
		return pa.lspItems().workspaceSymbolItems(strings.TrimSpace(rest))
	}
	if rest, ok := strings.CutPrefix(text, "!"); ok {
		return pa.term().taskItems(strings.TrimSpace(rest))
	}
	if rest, ok := strings.CutPrefix(text, ">"); ok {
		rest = strings.TrimLeft(rest, " ")
		if args, ok := strings.CutPrefix(rest, "git "); ok {
			return pa.gitItems(strings.TrimSpace(args))
		}
		if q, ok := strings.CutPrefix(rest, "term "); ok {
			if items, note := pa.profileItems(strings.TrimSpace(q)); len(items) > 0 {
				return items, note
			}
			// 一个配置都对不上：当成找命令（英文界面敲 "term..." 找终端的命令）
		}
		if q, ok := strings.CutPrefix(rest, "snip "); ok {
			return pa.snippetItems(strings.TrimSpace(q))
		}
		if q, ok := strings.CutPrefix(rest, "restore "); ok {
			return pa.hist().deletedItems(strings.TrimSpace(q))
		}
		return pa.commandItems(strings.TrimSpace(rest))
	}
	text = strings.TrimSpace(text)
	if name, sym, ok := splitAt(text); ok {
		return pa.fileSymbolItems(text, name, sym)
	}
	name, j, at := splitLine(text)
	switch {
	case name == "" && at:
		return pa.lineItems(j)
	case name == "":
		items := pa.recentItems()
		if len(items) == 0 {
			return nil, i18n.T("敲文件名在所有仓库里找 · 名字:行号 打开到那一行 · :行号 在当前文件跳行 · @ 当前文件的符号 · 名字@符号 别的文件里的符号 · # 所有仓库里的符号 · > 命令 · >git 运行 git 命令 · ! 运行任务")
		}
		return items, ""
	}
	return pa.fileItems(name, j, at)
}

// splitLine 拆开 "名字:行[:列]"（行、列从 1 数）；没有行号时 at 为 false。
func splitLine(s string) (name string, j docs.Jump, at bool) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return s, j, false
	}
	if i == len(s)-1 {
		return s[:i], j, false // 还没敲行号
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

// lineItems 是 ":行号"：在当前文件里跳。
func (pa PaletteMod) lineItems(j docs.Jump) ([]PaletteItem, string) {
	d := pa.ed().CurrentDoc()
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
	it := PaletteItem{Kind: ItemLine, Text: i18n.Tf("跳到%s", lineText(j)), Detail: i18n.Tn("%s · 共 %d 行", d.Title, n),
		jump: j, at: true}
	return []PaletteItem{it}, ""
}

// symbolItems 是 "@"：当前文件大纲里模糊匹配 q 的符号（匹配"父 › 子"，名字里命中的靠前）；q 为空时按文件里的顺序。
func (pa PaletteMod) symbolItems(q string) ([]PaletteItem, string) {
	d := pa.ed().CurrentDoc()
	if d == nil || d.IsChangeDiff() || d.Buf == nil {
		return nil, i18n.T("先打开一个文件再找符号")
	}
	tree := d.Outline()
	if !outline.Supported(d.Name()) || d.Buf.Len() > outline.MaxBytes {
		return nil, i18n.Tf("%s 没有大纲", d.Title)
	}
	if len(tree.Flat) == 0 {
		return nil, i18n.T("没有符号")
	}
	items := symbolsOf(tree.Flat, q)
	if len(items) == 0 {
		return nil, i18n.T("没有匹配的符号")
	}
	return items, ""
}

// recentItems 是最近打开过、还在列表里某个仓库下的文件，当前标签的除外。
func (pa PaletteMod) recentItems() []PaletteItem {
	cur := ""
	if d := pa.ed().CurrentDoc(); d != nil && d.IsFile() {
		cur = d.Abs
	}
	var items []PaletteItem
	for _, abs := range pa.a.W.Shared.Recent {
		if abs == cur {
			continue
		}
		r, rel := pa.a.Ws.repoOfPath(abs)
		if r == nil {
			continue
		}
		text := r.Name + "/" + rel
		items = append(items, PaletteItem{Kind: ItemFile, Text: text, Name: strings.LastIndexByte(text, '/') + 1,
			Recent: true, repo: r, path: rel})
	}
	return items
}

// fileItems 是所有仓库里按"仓库/路径"模糊匹配 q 的文件，分高的、最近打开的、短的靠前，最多 maxPaletteItems 个。
func (pa PaletteMod) fileItems(q string, j docs.Jump, at bool) ([]PaletteItem, string) {
	pat := fuzzy.New(q)
	recent := map[*Repo]map[string]int{}
	for i, abs := range pa.a.W.Shared.Recent {
		if r, rel := pa.a.Ws.repoOfPath(abs); r != nil {
			if recent[r] == nil {
				recent[r] = map[string]int{}
			}
			recent[r][rel] = i
		}
	}
	type hit struct {
		item  PaletteItem
		score int
	}
	var hs []hit
	loading := false
	for _, r := range pa.a.Ws.Repos {
		if !FilesOf(r).Loaded {
			loading = true
			continue
		}
		prefix := r.Name + "/"
		for _, rel := range FilesOf(r).Paths {
			text := prefix + rel
			name := strings.LastIndexByte(text, '/') + 1
			sc, hits, ok := pat.Match(text, name)
			if !ok {
				continue
			}
			it := PaletteItem{Kind: ItemFile, Text: text, Name: name, Hits: hits, repo: r, path: rel, jump: j, at: at}
			if k, ok := recent[r][rel]; ok {
				sc += recentBonus * (maxRecent - k) / maxRecent
				it.Recent = true
			}
			hs = append(hs, hit{it, sc})
		}
	}
	slices.SortFunc(hs, func(x, y hit) int {
		return cmp.Or(y.score-x.score, len(x.item.Text)-len(y.item.Text), strings.Compare(x.item.Text, y.item.Text))
	})
	note := ""
	switch {
	case len(hs) == 0 && loading:
		note = i18n.T("正在读文件列表…")
	case len(hs) == 0:
		note = i18n.T("没有匹配的文件")
	case len(hs) > maxPaletteItems:
		note = i18n.Tf("%d 个文件匹配，只列最好的 %d 个", len(hs), maxPaletteItems)
		hs = hs[:maxPaletteItems]
	}
	if at && len(hs) > 0 {
		note = i18n.Tf("回车打开并跳到%s", lineText(j))
	}
	items := make([]PaletteItem, len(hs))
	for i, h := range hs {
		items[i] = h.item
	}
	return items, note
}

// commandItems 是名字模糊匹配 q 的命令（菜单里的全部）；q 为空时按菜单顺序。
func (pa PaletteMod) commandItems(q string) ([]PaletteItem, string) {
	pat := fuzzy.New(q)
	type hit struct {
		item  PaletteItem
		score int
	}
	var hs []hit
	for _, c := range Commands {
		if c.Run == nil || (c.Group == "" && c.Context != Editor && c.Context != DiffTab && c.Context != GitList) {
			continue
		}
		title := c.Label()
		if n, ok := strings.CutPrefix(c.ID, "repo."); ok {
			if i, err := strconv.Atoi(n); err == nil {
				if i > len(pa.a.Ws.Repos) {
					continue
				}
				title = i18n.Tf("切到仓库 %s", pa.a.Ws.Repos[i-1].Name)
			}
		}
		sc, hits, ok := pat.Match(title, 0)
		// 编辑器自带的命令也按 mygo 的英文名搜（"foldAll" 找得到"全部折叠"），取分高的；英文名赢了标题上不标字
		if en, found := strings.CutPrefix(c.ID, "editor."); found && c.Section != "" {
			if esc, _, eok := pat.Match(en, 0); eok && (!ok || esc > sc) {
				sc, hits, ok = esc, nil, true
			}
		}
		if !ok {
			continue
		}
		detail := i18n.T(cmp.Or(c.Group, c.Context.String()))
		if c.Section != "" {
			detail += " · " + i18n.T(c.Section)
		}
		if r := pa.a.Ws.Current(); c.ID == "git.openWeb" && r != nil && r.Extra.Web.OK() {
			detail += " · " + pa.git().WebOf(r).Host // 在哪个网站开
		}
		if l := pa.tree().FileUndoLabel(); c.ID == "tree.undo" && l != "" {
			detail += " · " + l // 要撤的是什么
		}
		if why := pa.a.WhyNot(c); why != "" {
			detail += " · " + why // 灰着的 Git 操作写上为什么
		}
		hs = append(hs, hit{PaletteItem{Kind: ItemCommand, Text: title, Hits: hits, Detail: detail, Keys: ShownKeys(c),
			Off: !pa.a.CanRun(c), cmd: c}, sc})
	}
	if !pat.Empty() {
		slices.SortStableFunc(hs, func(x, y hit) int { return y.score - x.score })
	}
	items := make([]PaletteItem, len(hs))
	for i, h := range hs {
		items[i] = h.item
	}
	// 敲的不是命令名也行：最后一项把它当 shell 命令放进当前仓库的终端，回不回车自己定。
	if r := pa.a.Ws.Current(); q != "" && r != nil {
		items = append(items, PaletteItem{Kind: ItemTerm, Text: i18n.Tf("在终端运行：%s", q),
			Detail: i18n.Tf("放进 %s 的终端，不回车", r.Name), args: q})
	}
	if len(hs) == 0 {
		return items, i18n.T("没有匹配的命令；在当前仓库跑 git 命令请敲 >git 加参数")
	}
	return items, ""
}

// gitItems 是 ">git 参数"：第一项跑这条命令，下面是最近跑过的（匹配参数的）。
func (pa PaletteMod) gitItems(args string) ([]PaletteItem, string) {
	r := pa.a.Ws.Current()
	if r == nil {
		return nil, i18n.T("列表里没有仓库")
	}
	where := r.Name
	if r.Status.Branch != "" {
		where += " · " + r.Status.Branch
	}
	var items []PaletteItem
	why := git.NeedsTerminal(git.SplitArgs(args))
	if args != "" {
		detail := i18n.Tf("在 %s 里运行", where)
		if why != "" {
			detail = i18n.Tf("在 %s 的终端里运行", where)
		}
		items = append(items, PaletteItem{Kind: ItemGit, Text: "git " + args, Detail: detail, args: args})
	}
	pat := fuzzy.New(args)
	for _, h := range slices.Backward(pa.a.Ws.Palette.History) {
		if h == args {
			continue
		}
		if _, _, ok := pat.Match(h, 0); ok {
			items = append(items, PaletteItem{Kind: ItemGitHistory, Text: "git " + h, Detail: i18n.T("最近运行过"), args: h})
		}
	}
	if why != "" {
		return items, i18n.Tf("这条会在终端里跑：%s", why)
	}
	return items, i18n.Tf("在 %s 里运行；不弹密码提示、不开编辑器，会改仓库的命令也照跑；输出在底栏的“输出”里", where)
}

// profileItems 是 ">term 名字"：默认的 shell 和每个终端配置（名字模糊匹配），右边是跑的命令。
func (pa PaletteMod) profileItems(q string) ([]PaletteItem, string) {
	s := &pa.a.W.Shared.Settings
	pat := fuzzy.New(q)
	var items []PaletteItem
	add := func(name, text string, cmd []string) {
		if _, hits, ok := pat.Match(text, 0); ok {
			quoted := make([]string, len(cmd))
			for i, w := range cmd {
				quoted[i] = ShellQuote(w)
			}
			items = append(items, PaletteItem{Kind: ItemProfile, Text: text, Hits: hits, Detail: strings.Join(quoted, " "), args: name})
		}
	}
	def := []string{"$SHELL", "-l"}
	if s.Shell != "" {
		def[0] = s.Shell
	}
	add("", i18n.T("默认"), def)
	for _, pr := range s.Profiles() {
		add(pr.Name, pr.Name, pr.Command())
	}
	return items, i18n.Tf("在 %s 里新建终端；配置在设置 → 终端 → 其他配置里加", pa.term().TermRepo().Name)
}

// snippetItems 是 ">snip 前缀"：当前标签能用的片段（它的语言的和所有语言的），前缀或说明模糊匹配，右边是说明。
func (pa PaletteMod) snippetItems(q string) ([]PaletteItem, string) {
	d := pa.ed().CurrentDoc()
	if !snipEditable(d) {
		return nil, i18n.T("当前标签不是能改的文件，插不了片段")
	}
	pat := fuzzy.New(q)
	var items []PaletteItem
	for _, sn := range pa.lspItems().Snippets().For(snipLang(d)) {
		if _, hits, ok := pat.Match(sn.Prefix, 0); ok {
			items = append(items, PaletteItem{Kind: ItemSnippet, Text: sn.Prefix, Hits: hits, Detail: sn.Description(), snip: sn})
		} else if _, _, ok := pat.Match(sn.Description(), 0); ok {
			items = append(items, PaletteItem{Kind: ItemSnippet, Text: sn.Prefix, Detail: sn.Description(), snip: sn})
		}
	}
	if len(items) == 0 {
		return nil, i18n.T("没有对得上的片段；片段在设置 → 片段里看，目录里的 JSON 自己加")
	}
	return items, i18n.T("回车插到光标处，Tab / ⇧Tab 在跳位之间走")
}

// AcceptPalette 执行第 i 项（回车、点击）：打开文件（固定标签）、跳行、跑命令；
// 选最近跑过的 git 命令只是把它填回输入框，再回车才跑。
func (pa PaletteMod) AcceptPalette(i int) { pa.acceptPalette(i, false) }

// AcceptPaletteSide 是面板里的 ⌥回车：文件项在侧边打开（OpenFileSide，带行号的再跳过去），别的项和回车一样。
func (pa PaletteMod) AcceptPaletteSide(i int) { pa.acceptPalette(i, true) }

func (pa PaletteMod) acceptPalette(i int, side bool) {
	p := &pa.a.Ws.Palette
	if i < 0 || i >= len(p.Items) {
		return
	}
	it := p.Items[i]
	kind := it.Kind
	switch {
	case kind == ItemRename && p.rename != nil:
		if !it.Off { // 新名字空的、没改：回车不做什么（那一项灰着写了原因）
			pa.lspAccept().acceptRename(p.rename, it.args)
		}
		return
	case kind == ItemCodeAction && p.actions != nil:
		pa.lspAccept().acceptAction(p.actions, it.pick)
		return
	}
	if it.abs != "" {
		pa.ClosePalette()
		pa.lspAccept().openLocked(it.abs, it.jump)
		return
	}
	if kind == ItemSymbol && it.repo != nil {
		kind = ItemFile // "名字@符号"、"#"：别的文件里的符号，打开它再跳过去
		if it.Loc != "" && !it.ref {
			pa.lspAccept().noteSymbol(it)
		}
	}
	switch kind {
	case ItemFile:
		pa.ClosePalette()
		if pa.a.RepoFor(it.repo.Root) == nil {
			pa.a.Ws.Toast = i18n.Tf("%s 已经不在列表里了", it.repo.Name)
			return
		}
		switch {
		case side:
			if d := pa.ed().OpenFileSide(it.repo, it.path); it.at {
				pa.ed().jumpIn(d, it.jump, false)
			}
		case it.at:
			pa.ed().OpenAt(it.repo, it.path, it.jump, true)
		default:
			pa.ed().OpenFile(it.repo, it.path, true)
		}
		pa.win().RequestFocus(FocusEditor)
	case ItemLine, ItemSymbol:
		pa.ClosePalette()
		pa.ed().JumpHere(it.jump)
		pa.win().RequestFocus(FocusEditor)
	case ItemCommand:
		if it.Off {
			pa.a.Ws.Toast = cmp.Or(pa.a.WhyNot(it.cmd), i18n.Tf("“%s”现在不能用", it.Text))
			return
		}
		pa.ClosePalette()
		pa.a.run(it.cmd)
	case ItemGit:
		pa.ClosePalette()
		if r := pa.a.Ws.Current(); r != nil {
			pa.RunCommand(r, it.args)
		}
	case ItemGitHistory:
		p.Text = ">git " + it.args
	case ItemTerm:
		pa.ClosePalette()
		pa.term().RunInTerminal(it.args)
	case ItemProfile:
		pa.ClosePalette()
		pa.term().NewTerminalProfile(pa.term().TermRepo(), "", it.args)
	case ItemTask:
		pa.ClosePalette()
		if !it.repo.Gone() {
			pa.term().RunTask(it.repo, it.task)
		}
	case ItemSnippet:
		pa.ClosePalette()
		pa.lspAccept().InsertSnippet(pa.ed().CurrentDoc(), it.snip)
		pa.win().RequestFocus(FocusEditor)
	case ItemDeleted:
		pa.ClosePalette()
		pa.hist().RestoreDeleted(it.path)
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

// RunCommand 在仓库 r 里跑一条用户敲的 git 命令（命令面板的 ">git "，git 可省）：排进仓库的队列（queue.go），
// 跑完输出记进底栏的"输出"并切过去，失败再弹一个 toast。不开编辑器（git.RunOp）；要凭据时弹凭据框（askpass.go）。
func (pa PaletteMod) RunCommand(r *Repo, line string) {
	args := git.SplitArgs(line)
	if len(args) == 0 {
		return
	}
	if r.Plain && args[0] != "init" {
		pa.a.Ws.Toast = i18n.T("当前文件夹不是 Git 仓库") // git init 能跑：跑完重读就成了仓库
		return
	}
	cmd := "git " + strings.Join(args, " ")
	p := &pa.a.Ws.Palette
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "git "))
	if i := slices.Index(p.History, line); i >= 0 {
		p.History = slices.Delete(p.History, i, i+1)
	}
	p.History = append(p.History, line)
	if len(p.History) > maxGitHistory {
		p.History = p.History[len(p.History)-maxGitHistory:]
	}
	if why := git.NeedsTerminal(args); why != "" { // 这里不开编辑器、不能一块块选：交给终端
		pa.term().runGitInTerm(r, line)
		pa.a.Ws.Toast = i18n.Tf("%s：%s，已在终端里运行", cmd, why)
		return
	}
	pa.ops().enqueue(r, &Op{Label: cmd, Cmd: "$ " + cmd, Args: args, Done: func(out string, err error) {
		text := logText(out, err)
		switch {
		case errors.Is(err, git.ErrCanceled):
			text = canceledText(out, cmd, nil)
		case text == "":
			text = i18n.T("（没有输出）")
		}
		pa.a.Log(r, "$ "+cmd, text, err != nil)
		if r.Gone() {
			return
		}
		pa.a.W.BottomTab = BottomOutput
		if !pa.a.W.Lay.BottomBar {
			pa.win().ToggleArea(&pa.a.W.Lay.BottomBar)
		}
		if err != nil && !errors.Is(err, git.ErrCanceled) {
			pa.a.Ws.Toast = i18n.Tf("%s 失败，输出在底栏", cmd)
		}
	}})
}

// RepoOfPath 是 abs 在哪个仓库里、仓库内的路径（斜杠分隔）；不在任何仓库里是 nil。
func (pa PaletteMod) RepoOfPath(abs string) (*Repo, string) { return pa.a.Ws.repoOfPath(abs) }

// SelectPaletteRow 选中面板的第 i 项（鼠标真的动到了那一行上）。
func (pa PaletteMod) SelectPaletteRow(i int) { pa.a.Ws.Palette.Sel = i }

// Palette 是命令面板的状态（界面读；改它走 OpenPalette、SelectPaletteRow…，控件绑着的值走 PaletteInputs）。
func (pa PaletteMod) State() *PaletteState { return &pa.a.Ws.Palette }

// PaletteMod 是命令面板模块：快速打开、命令、符号、跳行（24 个方法，原来挂在 App 上）。零值不能用：从 App.Palette() 拿。
type PaletteMod struct{ a *App }

// Palette 是命令面板模块：快速打开、命令、符号、跳行。
func (a *App) Palette() PaletteMod { return PaletteMod{a} }

// 命令面板模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// paletteEdDeps 是命令面板模块用的编辑器模块方法。
type paletteEdDeps interface {
	AllDocs() []*docs.Doc
	CurrentDoc() *docs.Doc
	JumpHere(j docs.Jump)
	OpenAt(r *Repo, rel string, j docs.Jump, pin bool) *docs.Doc
	OpenFile(r *Repo, rel string, pin bool) *docs.Doc
	OpenFileSide(r *Repo, rel string) *docs.Doc
	jumpIn(d *docs.Doc, j docs.Jump, same bool)
}

func (pa PaletteMod) ed() paletteEdDeps { return pa.a.Ed() }

// paletteGitDeps 是命令面板模块用的Git 栏模块方法。
type paletteGitDeps interface {
	WebOf(r *Repo) git.Web
}

func (pa PaletteMod) git() paletteGitDeps { return pa.a.Git() }

// paletteHistDeps 是命令面板模块用的历史模块方法。
type paletteHistDeps interface {
	RestoreDeleted(abs string)
	deletedItems(q string) ([]PaletteItem, string)
}

func (pa PaletteMod) hist() paletteHistDeps { return pa.a.Hist() }

// paletteLSPAcceptDeps 是命令面板模块选中语言服务面板的条目用的语言服务模块方法。
type paletteLSPAcceptDeps interface {
	InsertSnippet(d *docs.Doc, sn snippets.Snippet)
	acceptAction(ask *actionAsk, i int)
	acceptRename(ask *renameAsk, name string)
	noteSymbol(it PaletteItem)
	openLocked(abs string, j docs.Jump)
}

func (pa PaletteMod) lspAccept() paletteLSPAcceptDeps { return pa.a.LSP() }

// paletteLSPItemsDeps 是命令面板模块列语言服务那几种面板（重命名、代码操作、定义、工作区符号、片段）的条目用的语言服务模块方法。
type paletteLSPItemsDeps interface {
	Snippets() *snippets.Set
	actionItems(ask *actionAsk, text string) ([]PaletteItem, string)
	definitionItems(word string) ([]PaletteItem, string)
	lspCancelWsym()
	renameItems(ask *renameAsk, text string) ([]PaletteItem, string)
	workspaceSymbolItems(q string) ([]PaletteItem, string)
}

func (pa PaletteMod) lspItems() paletteLSPItemsDeps { return pa.a.LSP() }

// paletteOpsDeps 是命令面板模块用的Git 操作模块方法。
type paletteOpsDeps interface {
	enqueue(r *Repo, o *Op)
}

func (pa PaletteMod) ops() paletteOpsDeps { return pa.a.Ops() }

// paletteTermDeps 是命令面板模块用的终端模块方法。
type paletteTermDeps interface {
	NewTerminalProfile(r *Repo, dir string, profile string)
	RunInTerminal(line string)
	RunTask(r *Repo, t tasks.Task)
	TermRepo() *Repo
	runGitInTerm(r *Repo, line string)
	taskItems(q string) ([]PaletteItem, string)
}

func (pa PaletteMod) term() paletteTermDeps { return pa.a.Term() }

// paletteTreeDeps 是命令面板模块用的文件树模块方法。
type paletteTreeDeps interface {
	EnsureFiles(r *Repo)
	FileUndoLabel() string
}

func (pa PaletteMod) tree() paletteTreeDeps { return pa.a.Tree() }

// paletteWinDeps 是命令面板模块用的窗口模块方法。
type paletteWinDeps interface {
	ListDo(l ListID, op ListOp, row int)
	RequestFocus(to FocusTarget)
	ToggleArea(area *bool)
}

func (pa PaletteMod) win() paletteWinDeps { return pa.a.Win() }
