package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是开在编辑器区的终端：一个终端标签要么在底栏（Repo.Terms）、要么在编辑器区（Repo.EdTerms），
// 编辑器区的各是一个 docs.Term 标签（Root + TermNum 认回 TermTab），画法和底栏同一套（ui.termView）。
// 挪来挪去 shell 不重启：同一个 TermTab 换个地方画。会话里记在 Terms 里（InEditor、Num）和标签列表里（TabTerm）；
// 最近打开、⇧⌘T 不记。

// NewEditorTerminal 在仓库 r 里开一个终端标签，开在编辑器区有键盘的那组，键盘给它（⌃⇧⌘`）。
func (tm TermMod) NewEditorTerminal(r *Repo) {
	tm.initTerms(r) // 号接着底栏的数
	tab := tm.newTermTab(r, "", "")
	tab.InEditor = true
	TermsOf(r).Ed = append(TermsOf(r).Ed, tab)
	tm.numberTabs(r)
	tm.a.Ed().addDoc(docs.NewTerm(r.Root, tab.Num, tm.EdTitle(r, tab)), true)
	tm.FocusTermTab(tab)
	tm.a.MarkDirty()
}

// MoveTermToEditor 把底栏的终端标签挪到编辑器区（底栏标签的右键菜单）：shell 不重启，键盘给它。
func (tm TermMod) MoveTermToEditor(r *Repo, tab *TermTab) {
	i := slices.Index(TermsOf(r).Tabs, tab)
	if i < 0 {
		return
	}
	TermsOf(r).Tabs = slices.Delete(TermsOf(r).Tabs, i, i+1)
	if TermsOf(r).Sel > i || TermsOf(r).Sel >= len(TermsOf(r).Tabs) {
		TermsOf(r).Sel = max(TermsOf(r).Sel-1, 0)
	}
	if tm.TermRenaming(tab) != nil {
		tm.st().Rename = nil
	}
	tab.InEditor = true
	TermsOf(r).Ed = append(TermsOf(r).Ed, tab)
	tm.a.Ed().addDoc(docs.NewTerm(r.Root, tab.Num, tm.EdTitle(r, tab)), true)
	tm.foldEmpty(r)
	tm.FocusTermTab(tab)
	tm.a.MarkDirty()
}

// MoveTermToBottom 把编辑器区的终端标签 d 挪回底栏（标签的右键菜单、工具栏）：排在底栏最后、切过去，shell 不重启。
func (tm TermMod) MoveTermToBottom(d *docs.Doc) {
	r, tab := tm.TermTabOf(d)
	if tab == nil {
		return
	}
	TermsOf(r).Ed = slices.DeleteFunc(TermsOf(r).Ed, func(t *TermTab) bool { return t == tab })
	tab.InEditor = false
	if tm.TermRenaming(tab) != nil {
		tm.st().Rename = nil
	}
	tm.a.Ed().RemoveDoc(d) // 已经不在 EdTerms 里了：只关标签
	TermsOf(r).Tabs = append(TermsOf(r).Tabs, tab)
	TermsOf(r).Sel = len(TermsOf(r).Tabs) - 1
	tm.showTerm(r)
	tm.a.MarkDirty()
}

// isEdTerm 是 d 是开在编辑器区的终端标签。
func isEdTerm(d *docs.Doc) bool { return d.Kind == docs.Term }

// TermTabOf 是编辑器区终端标签 d 的仓库和终端标签；d 不是终端标签、对不上（仓库移除了、终端关了）为 nil。
func (tm TermMod) TermTabOf(d *docs.Doc) (*Repo, *TermTab) {
	if d == nil || !isEdTerm(d) {
		return nil, nil
	}
	r := tm.a.RepoFor(d.Root)
	if r == nil && tm.st().home != nil && tm.st().home.Root == d.Root { // 空工作区时开的（家目录的终端不记进会话）
		r = tm.st().home
	}
	if r == nil {
		return nil, nil
	}
	for _, t := range TermsOf(r).Ed {
		if t.Num == d.TermNum {
			return r, t
		}
	}
	return nil, nil
}

// termDocOf 是编辑器区终端标签 tab 的标签；没有为 nil。
func (tm TermMod) termDocOf(r *Repo, tab *TermTab) *docs.Doc {
	for _, d := range tm.a.Ed().AllDocs() {
		if isEdTerm(d) && d.Root == r.Root && d.TermNum == tab.Num {
			return d
		}
	}
	return nil
}

// syncTermDoc 让编辑器区终端标签的标签名跟上（syncTitles）。
func (tm TermMod) syncTermDoc(r *Repo, tab *TermTab) {
	if !tab.InEditor {
		return
	}
	if d := tm.termDocOf(r, tab); d != nil {
		d.Title = tm.EdTitle(r, tab)
	}
}

// syncTermTitles 让所有仓库的终端标签、终端输出标签的标签名跟上：仓库多了、少了（写不写仓库名，EdTitle），命令跑起来、停下来。
func (tm TermMod) syncTermTitles() {
	for _, r := range tm.a.Ws.Repos {
		tm.syncTitles(r)
	}
	if h := tm.st().home; h != nil {
		tm.syncTitles(h)
	}
}

// syncTitles 让仓库 r 的终端标签、终端输出标签的标签名跟上（改名、换了编号、命令跑起来和停下来）。
func (tm TermMod) syncTitles(r *Repo) {
	for _, tab := range allTerms(r) {
		tm.syncTermDoc(r, tab)
		tm.syncTextTitle(r, tab)
	}
}

// closeEdTab 关掉编辑器区的终端标签（不问）：连它的标签一起。
func (tm TermMod) closeEdTab(r *Repo, tab *TermTab) {
	if d := tm.termDocOf(r, tab); d != nil {
		tm.a.Ed().RemoveDoc(d) // RemoveDoc 再 killEdTab
		return
	}
	tm.killEdTab(r, tab)
}

// killEdTab 关掉编辑器区终端标签的 shell、从 EdTerms 拿掉（关它的标签时，RemoveDoc）。
func (tm TermMod) killEdTab(r *Repo, tab *TermTab) {
	i := slices.Index(TermsOf(r).Ed, tab)
	if i < 0 {
		return
	}
	TermsOf(r).Ed = slices.Delete(TermsOf(r).Ed, i, i+1)
	for _, p := range tab.Panes() {
		tm.killPane(p)
	}
	if tm.TermRenaming(tab) != nil {
		tm.st().Rename = nil
	}
	if tm.st().edTab == tab {
		tm.st().edTab, tm.st().edRepo = nil, nil
	}
	if tm.a.Win().focusingTerm(tab) {
		tm.a.Win().DropFocus(FocusTerminal)
	}
	tm.numberTabs(r)
	tm.a.MarkDirty()
}

// termBusy 是编辑器区的终端标签 d 里有格前台在跑命令（一起关好几个标签时留着它，不问）。
func (tm TermMod) termBusy(d *docs.Doc) bool {
	_, tab := tm.TermTabOf(d)
	if tab == nil {
		return false
	}
	return slices.ContainsFunc(tab.Panes(), func(p *TermPane) bool { return p.Job() != "" })
}

// busyToast 在一起关标签的提示 s 后面补上留着的、有命令在跑的终端标签数。
func busyToast(s string, busy int) string {
	if busy == 0 {
		return s
	}
	msg := i18n.Tn("%d 个终端标签有命令在运行，留着了", busy)
	if s == "" {
		return msg
	}
	return s + " · " + msg
}

// restoreTermDoc 重开会话里的一个编辑器区终端标签：仓库不在了、Terms 里对不上号的为 nil。不启动 shell。
func (tm TermMod) restoreTermDoc(t workspace.Tab) *docs.Doc {
	r := tm.a.RepoFor(t.Repo)
	if r == nil || t.TermNum <= 0 {
		return nil
	}
	tm.initTerms(r)
	for _, tab := range TermsOf(r).Ed {
		if tab.saved == t.TermNum {
			tab.saved = 0
			d := docs.NewTerm(r.Root, tab.Num, tm.EdTitle(r, tab))
			tm.a.Ed().addDoc(d, true)
			return d
		}
	}
	return nil
}

// settleEdTerms 在重开标签之后把会话里记着、却没对上标签的编辑器区终端标签放回底栏（标签超了上限、布局丢了）：
// 不然它的 shell 没地方画。
func (tm TermMod) settleEdTerms() {
	for _, r := range tm.a.Ws.Repos {
		if s := TermsOf(r).saved; s != nil && slices.ContainsFunc(s.Tabs, func(t workspace.TermTab) bool { return t.InEditor }) {
			tm.initTerms(r)
		}
		for _, tab := range slices.Clone(TermsOf(r).Ed) {
			if tab.saved == 0 {
				continue
			}
			tab.saved, tab.InEditor = 0, false
			TermsOf(r).Ed = slices.DeleteFunc(TermsOf(r).Ed, func(t *TermTab) bool { return t == tab })
			TermsOf(r).Tabs = append(TermsOf(r).Tabs, tab)
		}
	}
}
