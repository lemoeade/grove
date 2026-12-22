package app

import (
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是把终端内容开成标签（⇧⌘C）和复制全部输出：终端插件没有键盘选区的 API，要用键盘选一段输出、
// 复制它，就把那一格的屏幕和回滚原样开成主区里一个只读标签，在编辑器里选。标签是那一刻的快照，横幅上能刷新。

// paneText 是一格终端现在的内容（屏幕和回滚，每行末尾的空格已去掉），末尾的空行不要。
func paneText(p *TermPane) string {
	if p == nil || p.Term == nil {
		return ""
	}
	return strings.TrimRight(p.Term.Text(), "\n")
}

// hasTermOutput 是有键盘的那格终端建好了（"把终端内容开成标签"、"复制全部输出"能不能用）。
func hasTermOutput(a *App) bool {
	_, _, p := a.Term().ActivePane()
	return p != nil && p.Term != nil
}

// OpenTermText 把有键盘的那格终端的内容开成一个只读标签（⇧⌘C）。
func (tm TermMod) OpenTermText() { tm.OpenPaneText(tm.ActivePane()) }

// OpenPaneText 把仓库 r 的终端标签 tab 里的一格 p 的内容开成一个只读标签，切过去、键盘给它；
// 这一格已经开过的话刷新那个标签。
func (tm TermMod) OpenPaneText(r *Repo, tab *TermTab, p *TermPane) {
	if p == nil || p.Term == nil {
		tm.a.SayNot(i18n.T("这个终端还没启动"))
		return
	}
	d := docs.NewTermText(r.Root, p.ID, tm.textTitle(r, tab))
	if old := tm.a.Ed().reuse(d.Key(), true); old != nil {
		d = old
	} else {
		tm.a.Ed().addDoc(d, true)
	}
	d.SetTermText(paneText(p), time.Now())
	tm.a.Win().RequestFocus(FocusEditor)
}

// textTitle 是终端输出标签的名字：终端 · 仓库；第 2 个起的终端标签带上它的号，改过名的带上名字。只有一个仓库时不写仓库。
func (tm TermMod) textTitle(r *Repo, tab *TermTab) string {
	s := i18n.T("终端")
	if tab.Name == "" && tab.Num > 1 {
		s = i18n.Tf("终端 %d", tab.Num)
	}
	if tm.a.Ws.OneRepo() == nil {
		s += " · " + r.Name
	}
	if tab.Name != "" {
		s += " · " + tab.Name
	}
	return s
}

// syncTextTitle 让从终端标签 tab 取内容的那些标签的名字跟上。
func (tm TermMod) syncTextTitle(r *Repo, tab *TermTab) {
	for _, d := range tm.a.Ed().AllDocs() {
		if d.Root == r.Root && slices.ContainsFunc(tab.Panes(), func(p *TermPane) bool { return d.FromPane(p.ID) }) {
			d.Title = tm.textTitle(r, tab)
		}
	}
}

// termTextPane 是终端输出标签取自的那一格；关掉了为 nil。
func (tm TermMod) termTextPane(d *docs.Doc) *TermPane {
	var found *TermPane
	tm.eachPane(func(r *Repo, p *TermPane) {
		if r.Root == d.Root && d.FromPane(p.ID) {
			found = p
		}
	})
	return found
}

// TermTextTaken 是终端输出标签 d 的内容是什么时候取的。
func TermTextTaken(d *docs.Doc) time.Time { return d.TermText.At }

// RefreshTermText 是终端输出标签横幅上的"刷新"：重新取那一格的内容；那一格关了就留着现在的。
func (tm TermMod) RefreshTermText(d *docs.Doc) {
	p := tm.termTextPane(d)
	if p == nil || p.Term == nil {
		tm.a.SayNot(i18n.T("这个终端已经关了，标签里是关之前的内容"))
		return
	}
	d.SetTermText(paneText(p), time.Now())
}

// CanRefreshTermText 是终端输出标签取自的那一格还在。
func (tm TermMod) CanRefreshTermText(d *docs.Doc) bool {
	p := tm.termTextPane(d)
	return p != nil && p.Term != nil
}

// copyLines 把 text 写进剪贴板，提示复制了几行。
func (tm TermMod) copyLines(text string) {
	n := docs.CountLines(text)
	if n == 0 {
		tm.a.SayNot(i18n.T("终端里没有输出"))
		return
	}
	tm.a.W.Proc.CopyText(text)
	tm.a.Say(i18n.Tn("已复制 %d 行", n))
}

// CopyTermText 是终端输出标签横幅上的"复制全部"。
func (tm TermMod) CopyTermText(d *docs.Doc) {
	if d.Buf != nil {
		tm.copyLines(d.Buf.String())
	}
}

// CopyAllOutput 是"复制全部输出"：有键盘的那格终端的屏幕和回滚，末尾的空行不要。
func (tm TermMod) CopyAllOutput() {
	_, _, p := tm.ActivePane()
	tm.CopyPaneOutput(p)
}

// CopyPaneOutput 复制一格终端的屏幕和回滚。
func (tm TermMod) CopyPaneOutput(p *TermPane) {
	if p == nil || p.Term == nil {
		tm.a.SayNot(i18n.T("这个终端还没启动"))
		return
	}
	tm.copyLines(paneText(p))
}
