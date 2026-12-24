package app

import (
	"os"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// langHost 让编辑器的语言功能（internal/app/langclient）经过 langclient.Host 用这个窗口的东西：每个方法转给管它的模块。
type langHost struct{ a *App }

// LSP 是编辑器的语言功能：补全、悬停、跳转、重命名、格式化、符号、代码片段（internal/app/langclient）。
func (a *App) LSP() langclient.Mod { return langclient.New(langHost{a}) }

// langclient.Space
func (h langHost) LSPState() *langclient.State           { return &h.a.Ws.lsps }
func (h langHost) Scope() core.Scope                     { return wsScope(h.a) }
func (h langHost) Repos() []*Repo                        { return h.a.Ws.Repos }
func (h langHost) RepoFor(root string) *Repo             { return h.a.RepoFor(root) }
func (h langHost) RepoOfPath(abs string) (*Repo, string) { return h.a.Ws.repoOfPath(abs) }
func (h langHost) Files(r *Repo) *files.Tree             { return FilesOf(r) }
func (h langHost) EnsureFiles(r *Repo)                   { h.a.Tree().EnsureFiles(r) }

// langclient.Process
func (h langHost) Settings() *workspace.Settings { return &h.a.W.Shared.Settings }
func (h langHost) SettingsChanged()              { h.a.Prefs().SettingsChanged() }
func (h langHost) StateDir() string              { return h.a.W.StateDir }
func (h langHost) Env() *langclient.Env          { return &h.a.W.Proc.Env }
func (h langHost) Hub() *langclient.Hub          { return h.a.Space().sharedLSPHub() }

// langclient.Notices
func (h langHost) Say(s string)                                 { h.a.Say(s) }
func (h langHost) SayNot(s string)                              { h.a.SayNot(s) }
func (h langHost) SayFailed(s string)                           { h.a.SayFailed(s) }
func (h langHost) SayMore(s string)                             { h.a.SayMore(s) }
func (h langHost) Offer(label string, fn func())                { h.a.Offer(label, fn) }
func (h langHost) Copy(s string)                                { h.a.W.Proc.CopyText(s) }
func (h langHost) Log(r *Repo, title, text string, failed bool) { h.a.Log(r, title, text, failed) }
func (h langHost) ShowPath(path string) error                   { return h.a.W.Host.ShowPath(path) }
func (h langHost) ShowOutput()                                  { h.a.Win().ShowOutput() }

// langclient.Tabs
func (h langHost) AllDocs() []*docs.Doc           { return h.a.Ed().AllDocs() }
func (h langHost) LiveDocs() []*docs.Doc          { return h.a.Ed().LiveDocs() }
func (h langHost) DocsOn(real string) []*docs.Doc { return h.a.Ed().docsOn(real) }
func (h langHost) Unsaved(real string) bool {
	at, err := os.Stat(real)
	return err == nil && isUnsaved(h.a.Ed().unsavedFiles(), at)
}
func (h langHost) CurrentDoc() *docs.Doc            { return h.a.Ed().CurrentDoc() }
func (h langHost) Live(d *docs.Doc) bool            { return h.a.Ed().live(d) }
func (h langHost) HasTab(d *docs.Doc) bool          { return h.a.Ed().GroupOf(d) != nil }
func (h langHost) IndentOf(d *docs.Doc) (int, bool) { return h.a.MD().IndentOf(d) }

// langclient.Opener
func (h langHost) OpenAt(r *Repo, rel string, j docs.Jump) {
	h.a.Ed().OpenAt(r, rel, j, true)
	h.a.Win().RequestFocus(FocusEditor)
}
func (h langHost) OpenPath(abs string) *docs.Doc { return h.a.Ed().OpenPath(abs) }
func (h langHost) JumpIn(d *docs.Doc, j docs.Jump) {
	h.a.Ed().jumpIn(d, j, false)
	h.a.Win().RequestFocus(FocusEditor)
}
func (h langHost) ShowTab(d *docs.Doc) *docs.Doc {
	if old := h.a.Ed().reuse(d.Key(), true); old != nil {
		old.Title = d.Title
		d = old
	} else {
		h.a.Ed().addDoc(d, true)
	}
	h.a.Win().RequestFocus(FocusEditor)
	return d
}
func (h langHost) RemoveDoc(d *docs.Doc) { h.a.Ed().RemoveDoc(d) }

// langclient.Saver
func (h langHost) WriteDoc(d *docs.Doc, tidy bool) error  { return h.a.Ed().WriteDoc(d, tidy) }
func (h langHost) ConfirmWrite(d *docs.Doc, write func()) { h.a.Ed().confirmWrite(d, write) }
func (h langHost) Recorded(abs, why string, write func() error) error {
	return h.a.Hist().recorded(abs, why, write)
}
func (h langHost) Refactored(title string, done []langclient.Refactored) error {
	return reportRefactor(h.a, title, done)
}

// langclient.Palette
func (h langHost) ShowDefs(word string, from *docs.Doc, qual string, items []langclient.Item, note string) {
	h.a.Palette().showDefs(word, from, qual, h.a.Palette().langRows(items), note)
}
func (h langHost) AskRename(ask *langclient.RenameAsk, old, server string) {
	h.a.Palette().openAsk(paletteAsk{mode: PaletteRename, of: ask, sym: old, server: server,
		list: func(text string) ([]langclient.Item, string) { return h.a.LSP().RenameItems(ask, text) }}, old)
}
func (h langHost) AskAction(ask *langclient.ActionAsk, server string) {
	h.a.Palette().openAsk(paletteAsk{mode: PaletteCodeAction, of: ask, server: server,
		list: func(text string) ([]langclient.Item, string) { return h.a.LSP().ActionItems(ask, text) }}, "")
}
func (h langHost) AskingAction(ask *langclient.ActionAsk) bool {
	return h.a.Palette().asking(ask)
}
func (h langHost) ActionBusy(ask *langclient.ActionAsk, pick int, note string) {
	h.a.Palette().askBusy(ask, pick, note)
}
func (h langHost) ClosePalette()   { h.a.Palette().ClosePalette() }
func (h langHost) SymbolsChanged() { h.a.Palette().symbolsChanged() }

// langclient.Places
func (h langHost) FindingPlaces(pl *langclient.PlacesAsk) { h.a.Search().findingPlaces(pl) }
func (h langHost) FindByName(pl *langclient.PlacesAsk)    { h.a.Search().placesByName(pl) }
func (h langHost) ShowPlaces(pl *langclient.PlacesAsk, ms []search.Match, more bool) {
	h.a.Search().showPlaces(pl, ms, more)
}
func (h langHost) PlacesStale(pl *langclient.PlacesAsk, why string) {
	h.a.Search().placesStale(pl, why)
}
func (h langHost) MarkDecls(pl *langclient.PlacesAsk, lines []langclient.PlaceLine) {
	h.a.Search().markDecls(pl, lines)
}

func (h langHost) Problems() langclient.Problems { return h.a.Probs() }

// reportRefactor 说一次重构改了哪些文件 done（提示、每个仓库一条输出栏记录）：写了盘的记进"撤销上次重构"、刷新它的仓库；
// 有没写成的弹错误并返回它。
func reportRefactor(a *App, title string, done []langclient.Refactored) error {
	logs := fileLogs{all: a.Ws.Repos}
	var undo []undoFile
	open, skipped := 0, 0
	const maxShow = 10 // 没轮到的最多列几个
	for _, f := range done {
		switch {
		case f.Skipped:
			if skipped++; skipped <= maxShow {
				logs.skip(f.Repo, f.Rel, i18n.T("没应用"))
			}
		case f.Err != nil:
			logs.fail(f.Repo, f.Rel, f.Err)
		case f.Disk == nil:
			open++
			logs.add(f.Repo, i18n.Tn("%s：改了 %d 处（编辑器里，没保存）", f.Rel, f.N))
		default:
			w := f.Disk
			undo = append(undo, undoFile{root: f.Repo.Root, rel: w.Rel, before: w.Before, afterSum: w.Sum, mode: w.Mode})
			logs.add(f.Repo, i18n.Tn("%s：改了 %d 处，写了盘", f.Rel, f.N)).n++
		}
	}
	if n := skipped - maxShow; n > 0 {
		logs.fails = append(logs.fails, i18n.Tf("…还有 %d 个", n))
	}
	for _, l := range logs.repos {
		if l.n > 0 {
			a.Repos().RefreshRepo(l.repo, WhyFileOp)
		}
		a.Log(l.repo, title, l.text(), l.failed)
	}
	toast := i18n.Tn("%s：改了 %d 个文件", title, open+len(undo))
	if open > 0 {
		toast += i18n.Tn("；开着的 %d 个没保存，在编辑器里 ⌘Z 撤销", open)
	}
	u, big := a.Search().noteRefactor(undo, open)
	if big {
		toast += i18n.T("；这次太大（原文件合计超过 20 MB），写了盘的不能撤销")
	}
	a.Say(toast)
	if u != nil { // 写了盘的；开着没保存的在编辑器里撤
		a.Search().offerUndo(u)
	}
	err := logs.err()
	if err != nil {
		a.Fail(i18n.T("重构没写完"), err)
	}
	return err
}
