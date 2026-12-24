package uitest

import (
	"testing"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// --- 提示（toast） ---

// Toast 是下一帧要显示的提示，空为没有（界面拿去显示以后也是空）。
func Toast(a *app.App) string { return a.Said().Text }

// ClearToast 清掉排着的提示，好看下一条。
func ClearToast(a *app.App) { a.TakeSaid() }

// --- 命令面板（快速打开、命令、跳行……） ---

// PaletteOpen 是命令面板开着。
func PaletteOpen(a *app.App) bool { return a.Ws.PaletteView().Open }

// PaletteText 是命令面板框里的字。
func PaletteText(a *app.App) string { return a.Ws.PaletteView().Text }

// SetPaletteText 直接换掉命令面板框里的字（和打字一样，下一帧按它重算列表）。
func SetPaletteText(a *app.App, s string) { a.Ws.PaletteView().Text = s }

// PaletteItems 是命令面板现在列的条目。
func PaletteItems(a *app.App) []app.PaletteItem { return a.Ws.PaletteView().Items }

// PaletteSel 是命令面板列表里选中的行。
func PaletteSel(a *app.App) int { return a.Ws.PaletteView().Sel }

// PaletteNote 是命令面板输入框下面的提示。
func PaletteNote(a *app.App) string { return a.Ws.PaletteView().Note }

// PaletteHistory 是在面板里跑过的 git 命令，最新的在最后。
func PaletteHistory(a *app.App) []string { return a.Ws.PaletteView().History }

// --- 侧栏的搜索（⇧⌘F） ---

// SearchQuery 是搜索框里的查询（字和开关）。
func SearchQuery(a *app.App) search.Query { return a.Ws.SearchView().Query }

// SetSearchText 往搜索框里填字（不经过停手计时；界面下一帧照常搜）。
func SetSearchText(a *app.App, s string) { a.Ws.SearchView().Query.Text = s }

// SetSearchRegexp 开关搜索的"正则"。
func SetSearchRegexp(a *app.App, on bool) { a.Ws.SearchView().Query.Regexp = on }

// SearchRunning 是正在搜。
func SearchRunning(a *app.App) bool { return a.Ws.SearchView().Running }

// SearchDone 是搜完了、没在搜。
func SearchDone(a *app.App) bool { s := a.Ws.SearchView(); return s.Done && !s.Running }

// SearchResult 是最近一次搜完的结果。
func SearchResult(a *app.App) search.Result { return a.Ws.SearchView().Res }

// SearchRows 是结果列表的行（文件，展开时跟着它的每一处）。
func SearchRows(a *app.App) []app.SearchRow { return a.Ws.SearchView().Rows }

// SearchSel 是结果列表里选中的行，-1 为无。
func SearchSel(a *app.App) int { return a.Ws.SearchView().SelRow() }

// SetSearchSel 选中结果列表里的第 i 行。
func SetSearchSel(a *app.App, i int) { a.Search().SelectSearchRow(i) }

// PlacesRunning 是正在找引用、实现；PlacesDone 是列出来了；PlacesRows、PlacesSel、PlacesResult 是列的那些。
func PlacesRunning(a *app.App) bool { return a.Ws.PlacesView().Running }

// PlacesDone 见 PlacesRunning。
func PlacesDone(a *app.App) bool { s := a.Ws.PlacesView(); return s.Done && !s.Running }

// PlacesRows 见 PlacesRunning。
func PlacesRows(a *app.App) []app.SearchRow { return a.Ws.PlacesView().Rows }

// PlacesSel 见 PlacesRunning。
func PlacesSel(a *app.App) int { return a.Ws.PlacesView().SelRow() }

// PlacesResult 见 PlacesRunning。
func PlacesResult(a *app.App) search.Result { return a.Ws.PlacesView().Res }

// SearchScope 是搜索限定的范围，nil 为整个工作区。
func SearchScope(a *app.App) *app.SearchScope { return a.Ws.SearchView().Scope }

// SearchGlobs 是"包含 / 排除"两个框露着。
func SearchGlobs(a *app.App) bool { return a.Ws.SearchView().Globs }

// ReplaceText 是替换框里的字；Replacing 是替换那一行露着。
func ReplaceText(a *app.App) string { return a.Ws.SearchView().Replace }

// SetReplaceText 往替换框里填字。
func SetReplaceText(a *app.App, s string) { a.Ws.SearchView().Replace = s }

// Replacing 见 ReplaceText。
func Replacing(a *app.App) bool { return a.Ws.SearchView().Replacing }

// SetReplacing 露出 / 收起替换那一行。
func SetReplacing(a *app.App, on bool) { a.Ws.SearchView().Replacing = on }

// --- 窗口：布局、底栏、输出、进程共享的那份状态 ---

// Layout 是窗口的布局（三栏开关和大小、侧栏的页、diff 和右栏历史的看法）：读，或者测试里直接摆好。
// 常用的几项另有 BottomBar / Sidebar / FullDiff ……
func Layout(a *app.App) *workspace.Panels { return &a.W.Lay }

// Shared 是 state.json 里跟着进程走的那份（最近的表、提交信息和搜索历史……）；设置见 Settings。
func Shared(a *app.App) *workspace.Shared { return a.W.Shared }

// Output 是"输出"里的记录，旧的在前。
func Output(a *app.App) []app.LogEntry { return a.W.Output }

// BottomTab 是底栏显示的那一页（终端、输出……）。
func BottomTab(a *app.App) int { return a.W.BottomTab }

// SetBottomTab 切底栏的页。
func SetBottomTab(a *app.App, i int) { a.W.BottomTab = i }

// --- 终端格（app.TermPane） ---

// Term 是格里的终端，nil 为还没建好（或者已经关了）。
func Term(p *app.TermPane) *terminal.Terminal { return p.Term }

// TermSession 是格的 shell 在 termd 里的会话，空为 shell 在应用进程里。
func TermSession(p *app.TermPane) string { return p.Sid }

// TermErr 是格启动失败的原因。
func TermErr(p *app.TermPane) error { return p.Err }

// TermExited 是格里的 shell 退出了；TermExitCode 是退出码。
func TermExited(p *app.TermPane) bool { return p.Exited }

// TermExitCode 见 TermExited。
func TermExitCode(p *app.TermPane) int { return p.ExitCode }

// TermProfile 是格用的终端配置，空为默认。
func TermProfile(p *app.TermPane) string { return p.Profile }

// TermName 是终端标签上的名字。
func TermName(t *app.TermTab) string { return t.Name }

// SetTermName 给终端标签起名字（界面上是双击改名的输入框）。
func SetTermName(t *app.TermTab, name string) { t.Name = name }

// TermNum 是终端标签在仓库里第几个开的（默认名和编辑器区的标签拿它认）。
func TermNum(t *app.TermTab) int { return t.Num }

// TermActive 是终端标签里最近有键盘的那一格。
func TermActive(t *app.TermTab) *app.TermPane { return t.Active }

// TermRoot 是终端标签的分屏树。
func TermRoot(t *app.TermTab) *app.TermNode { return t.Root }

// SetTermTitle 假装 shell 设了格的标题（sh 不设，测试里放着不会被盖掉）。
func SetTermTitle(p *app.TermPane, title string) { p.Title = title }

// TermFindOpen 是格的查找条开着。
func TermFindOpen(p *app.TermPane) bool { return p.Find.Open }

// TermFindText 是一格终端的查找条里敲的字。
func TermFindText(p *app.TermPane) string { return p.Find.Text }

// --- 分屏树：终端标签里的（app.TermNode）和编辑器区的（app.EdNode） ---
//
// 叶子是一格（终端的 Pane、编辑器的 G，均存在 Leaf），否则是左右（Row）或上下分的两半 A、B，A 占 Ratio。

// NodePane 是终端分屏树的叶子那一格；不是叶子为 nil。
func NodePane(n *app.TermNode) *app.TermPane { return n.Leaf }

// NodeRow 是终端分屏树这一层左右分（否则上下分）。
func NodeRow(n *app.TermNode) bool { return n.Row }

// NodeRatio 是终端分屏树这一层 A 占的比例。
func NodeRatio(n *app.TermNode) float32 { return n.Ratio }

// NodeB 是终端分屏树这一层的后一半（右或下）。
func NodeB(n *app.TermNode) *app.TermNode { return n.B }

// EdGroup 是编辑器区分屏树的叶子那一组；不是叶子为 nil。
func EdGroup(n *app.EdNode) *app.Group { return n.Leaf }

// EdRow 是编辑器区分屏树这一层左右分（否则上下分）。
func EdRow(n *app.EdNode) bool { return n.Row }

// EdA 是编辑器区分屏树这一层的前一半（左或上）。
func EdA(n *app.EdNode) *app.EdNode { return n.A }

// EdB 是编辑器区分屏树这一层的后一半（右或下）。
func EdB(n *app.EdNode) *app.EdNode { return n.B }

// ClosePalette 直接关掉命令面板（不走 Esc，不动焦点）。
func ClosePalette(a *app.App) { a.Ws.PaletteView().Open = false }

// --- Mermaid / 数学公式的渲染器 ---

// FakeRenderer 让窗口的渲染器从 open 开（不起真的 WebKit），测试结束时关掉开出来的渲染器。
func FakeRenderer(t testing.TB, a *app.App, open func() (render.Backend, error)) {
	a.W.RenderOpen = open
	t.Cleanup(func() {
		if a.W.Rend != nil {
			a.W.Rend.Close()
		}
	})
}

// Renderer 是窗口开着的渲染器，nil 为还没开（或关了）。
func Renderer(a *app.App) *render.Renderer { return a.W.Rend }
