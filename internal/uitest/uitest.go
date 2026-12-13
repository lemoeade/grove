// Package uitest 是界面测试的驱动层：起一个不开窗口的 App + Tester，并把测试要读写的状态
// （所有仓库读完没有、仓库闲不闲、文档读好没有、文档的文字、光标和选区、改设置）收成函数。
//
// 重构会挪 App / Repo / Doc 的字段、换掉底下的编辑器、整个界面库；测试经过这里取状态，
// 挪的时候只改这一个包，不用改 150 个测试文件（见 docs/architecture/ui.md 的 Tests 一节）。
// internal/arch 的 uitest/*-field-refs 指标数测试里还直接碰字段的地方，只许降不许升。
package uitest

import (
	"errors"
	"github.com/lemoeade/grove/internal/repo"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// Timeout 是 Wait 默认等多久。
const Timeout = 20 * time.Second

// Driver 是一个不开窗口的 App 和画它的 Tester（1440×880）。
type Driver struct {
	t  testing.TB
	A  *app.App
	T  *Tester
	ok func(what string, cond func() bool)
}

// Start 建一个读 ws 的 App（stateDir 为空就用临时目录），画 build(a) 返回的视图。
// 后台回调排进队列，由 Wait 推帧时在测试 goroutine 上跑掉。
// 测试里不开浏览器、访达、快速查看、系统的打开 / 存储面板（当成点了取消），不往废纸篓扔东西（报错），也不碰系统剪贴板：
// 要看开了什么、扔了什么的测试自己再换成记下来的（OnTrash、OnOpenDialog……）。
// 读不了工作区就 Skip（读真实工作区的只读测试靠这个在没设 WORKBENCH_TEST_WS 时跳过）。
func Start(t testing.TB, ws, stateDir string, build func(a *app.App) func()) *Driver {
	t.Helper()
	if stateDir == "" {
		stateDir = t.TempDir()
	}
	FlushDir(stateDir)
	a, err := app.New(ws, stateDir)
	if err != nil {
		t.Skipf("读不了工作区 %s: %v", ws, err)
	}
	live.Lock()
	live.l = append(live.l, a)
	live.Unlock()
	t.Cleanup(func() {
		live.Lock()
		live.l = slices.DeleteFunc(live.l, func(x *app.App) bool { return x == a })
		live.Unlock()
	})
	q := testutil.NewQueue()
	a.W.SetUpdate(q.Post)
	a.W.Host.OpenURL = func(string) error { return nil }
	a.W.Host.ShowPath = func(string) error { return nil }
	a.W.Host.InFinder = func(string) {}
	a.W.Host.Preview = func(string) error { return nil }
	a.W.Host.Trash = func(string) error { return errNoTrash }
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) { return nil, nil } // 像点了取消
	a.W.Host.SaveDialog = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	t.Cleanup(a.Close)
	tt := NewTester(t, build(a), 1440, 880)
	tt.Beat = a.W.Changed
	tt.SetLocale(i18n.Locale())
	return &Driver{t: t, A: a, T: tt, ok: testutil.Waiter(t, tt, q, Timeout)}
}

// errNoTrash 是 Start 换上的"移到废纸篓"报的错：测试要扔东西就用 OnTrash 换成记下来的。
var errNoTrash = errors.New("uitest: 测试里没有废纸篓（用 OnTrash）")

// live 是 Start 建的、还没收掉的 App：重开同一个 stateDir、读 state.json 之前先把它们排着的存盘做掉
// （真窗口是关窗口 / 退出时 Flush）。
var live struct {
	sync.Mutex
	l []*app.App
}

// FlushDir 把 state.json 写在 dir 的 App 排着的存盘马上做掉。
func FlushDir(dir string) {
	live.Lock()
	l := slices.Clone(live.l)
	live.Unlock()
	for _, a := range l {
		if a.W.StateDir == dir {
			a.Flush()
		}
	}
}

// LoadState 先 FlushDir 再读 dir 里的 state.json。
func LoadState(dir string) (workspace.State, error) {
	FlushDir(dir)
	return workspace.LoadState(dir)
}

// Wait 推帧直到 cond 成立，超时就 Fatal（报 what 和界面上的字）。
func (d *Driver) Wait(what string, cond func() bool) {
	d.t.Helper()
	d.ok(what, cond)
}

// WaitLoaded 等所有仓库读完状态。
func (d *Driver) WaitLoaded() {
	d.t.Helper()
	d.ok("仓库读完", AllLoaded(d.A))
}

// WaitIdle 等仓库 r 没有在跑的操作、也没有在读状态。
func (d *Driver) WaitIdle(r *app.Repo) {
	d.t.Helper()
	d.ok(r.Name+" 闲下来", Idle(r))
}

// WaitReady 等文档读好。
func (d *Driver) WaitReady(doc *docs.Doc) {
	d.t.Helper()
	d.ok("读好 "+doc.Title, func() bool { return Ready(doc) })
}

// Replaced 是搜索页的替换写完了：没开着的文件在后台写盘（app.SearchMod.ReplaceMatches），写完才有结果和提示。
func Replaced(a *app.App) func() bool {
	return func() bool { return len(a.Ops().WritesRunning()) == 0 }
}

// SetSettings 改设置，和在设置窗口里改一样走 SettingsChanged。
func (d *Driver) SetSettings(fn func(s *workspace.Settings)) { SetSettings(d.A, fn) }

// --- 不需要 Driver 的条件和取值：给还拿着 a / tt / wait 三件套的测试用 ---

// AllLoaded 是所有仓库都读完了状态。
func AllLoaded(a *app.App) func() bool {
	return func() bool {
		for _, r := range a.Ws.Repos {
			if !r.Loaded || r.Loading {
				return false
			}
		}
		return true
	}
}

// Idle 是仓库没有在跑的操作、也没有在读状态。
func Idle(r *app.Repo) func() bool {
	return func() bool { return r.Ops.Busy == "" && len(r.Ops.Queue) == 0 && !r.Loading && r.Loaded }
}

// SetSettings 改设置，和在设置窗口里改一样走 SettingsChanged。
func SetSettings(a *app.App, fn func(s *workspace.Settings)) {
	fn(&a.W.Shared.Settings)
	a.Prefs().SettingsChanged()
}

// Ready 是文档读好了（有缓冲区、不在读）。
func Ready(d *docs.Doc) bool { return d.Buf != nil && !d.Loading }

// Text 是文档的全部文字。
func Text(d *docs.Doc) string { return d.Buf.String() }

// Line 是文档第 i 行（从 0 数，不带换行）。
func Line(d *docs.Doc, i int) string { return d.Buf.Line(i) }

// Cursor 是光标的字节偏移。
func Cursor(d *docs.Doc) int { return d.Caret() }

// Select 选中 [start, end)（字节偏移）；start == end 就是把光标放到那里。
func Select(d *docs.Doc, start, end int) { d.Select(start, end) }

// Selected 是选中的文字。
func Selected(d *docs.Doc) string { return d.SelectedText() }

// Palette 是命令面板开着没有、框里的字。
func Palette(a *app.App) (open bool, text string) { p := &a.Ws.Palette; return p.Open, p.Text }

// --- 窗口布局：在 a.Lay（workspace.Panels，归窗口）里 ---

// BottomBar 是底栏（终端、输出）开着没有。
func BottomBar(a *app.App) bool { return a.W.Lay.BottomBar }

// SetBottomBar 开关底栏（直接改状态，不走命令；要测命令的用 a.Exec）。
func SetBottomBar(a *app.App, on bool) { a.W.Lay.BottomBar = on }

// RightBar 是右栏（历史）开着没有。
func RightBar(a *app.App) bool { return a.W.Lay.RightBar }

// SetRightBar 开关右栏。
func SetRightBar(a *app.App, on bool) { a.W.Lay.RightBar = on }

// Sidebar 是左侧栏开着没有。
func Sidebar(a *app.App) bool { return a.W.Lay.Sidebar }

// SetSidebar 开关左侧栏。
func SetSidebar(a *app.App, on bool) { a.W.Lay.Sidebar = on }

// SidebarMode 是左侧栏现在显示哪一页（workspace.ModeFiles / ModeGit / ……）。
func SidebarMode(a *app.App) string { return a.W.Lay.SidebarMode }

// SetSidebarMode 切左侧栏的页。
func SetSidebarMode(a *app.App, mode string) { a.W.Lay.SidebarMode = mode }

// FullDiff 是 diff 显示全文（Full-File Diff）。
func FullDiff(a *app.App) bool { return a.W.Lay.FullDiff }

// SetFullDiff 切 diff 全文 / 只看改动附近。
func SetFullDiff(a *app.App, on bool) { a.W.Lay.FullDiff = on }

// Unified 是 diff 用统一视图（Unified）而不是左右对照。
func Unified(a *app.App) bool { return a.W.Lay.Unified }

// SetUnified 切 diff 统一视图 / 左右对照。
func SetUnified(a *app.App, on bool) { a.W.Lay.Unified = on }

// DiffUnified 是 Diff 标签 d 这一帧排成统一的一栏（diffLook 定的）。
func DiffUnified(d *docs.Doc) bool { return d != nil && d.DiffModel != nil && d.DiffModel.Unified }

// DiffEditable 是 Diff 标签 d 在就地编辑（新的一边接着文件标签的缓冲区）。
func DiffEditable(d *docs.Doc) bool { return d != nil && d.DiffModel != nil && d.DiffModel.Editable }

// DiffNew 是 Diff 标签 d 新的一边的缓冲区；还没读出来是 nil。
func DiffNew(d *docs.Doc) *text.Buffer {
	if d == nil || d.DiffModel == nil {
		return nil
	}
	return d.DiffModel.New
}

// DiffLineSelection 是 Diff 标签 d 能点行号选行（行级暂存）。
func DiffLineSelection(d *docs.Doc) bool {
	return d != nil && d.DiffModel != nil && d.DiffModel.LineSelection
}

// Completions 是 d 编辑器上开着的补全列表（nil 没开）。
func Completions(d *docs.Doc) *docs.Completions { return app.PopupsOf(d).Compl }

// SetCompletions 设置 d 的补全列表（供基准与测试使用）。
func SetCompletions(d *docs.Doc, c *docs.Completions) { app.PopupsOf(d).Compl = c }

// Tip 是 d 编辑器上的悬停提示（nil 没有）。
func Tip(d *docs.Doc) *docs.Tip { return app.PopupsOf(d).Tip }

// Blame 是 d 读好的 blame（nil 为还没读或读不了）。
func Blame(d *docs.Doc) *git.Blame { return app.BlameOf(d).Blame }

// BlameShown 是 d 开着 blame 装订线。
func BlameShown(d *docs.Doc) bool { return app.BlameOf(d).Show }

// BlameLoading 是 d 的 blame 正在读。
func BlameLoading(d *docs.Doc) bool { return app.BlameOf(d).Loading }

// BlameInlay 是 d 现在交给编辑器的行内 blame（Text 为空 = 没放）。
func BlameInlay(d *docs.Doc) text.Inlay { return app.BlameOf(d).Inlay }

// Snippet 是 d 上的片段跳位会话（nil 没有）。
func Snippet(d *docs.Doc) *snippets.Session { return app.SnippetsOf(d).Active }

// SnippetOffer 是 d 上给过补全的那批片段（nil 没有）。
func SnippetOffer(d *docs.Doc) *snippets.Offer { return app.SnippetsOf(d).Offer }

// Formatting 是 d 正在后台格式化。
func Formatting(d *docs.Doc) bool { return app.FormatOf(d).Running }

// PreviewSource 是并排预览 d 跟着的 Markdown 标签；PreviewLocked 是它锁定了没有。
func PreviewSource(d *docs.Doc) *docs.Doc { return d.Side.Source }

// PreviewLocked 见 PreviewSource。
func PreviewLocked(d *docs.Doc) bool { return d.Side.Locked }

// SearchHits 是搜索编辑器 d 每一行指向的地方。
func SearchHits(d *docs.Doc) []docs.SearchHit { return d.Search.Hits }

// TermTabs 是仓库 r 底栏的终端标签；EdTerms 是开在编辑器区的；TermSel 是当前的那个（下标）。
func TermTabs(r *app.Repo) []*app.TermTab { return app.TermsOf(r).Tabs }

// EdTerms 见 TermTabs。
func EdTerms(r *app.Repo) []*app.TermTab { return app.TermsOf(r).Ed }

// TermSel 见 TermTabs。
func TermSel(r *app.Repo) int { return app.TermsOf(r).Sel }

// TermRename 是正在改名的终端标签（nil 为没有）。
func TermRename(a *app.App) *app.TermRename { return a.Ws.Term.Rename }

// HistQuery 是右栏历史搜索框里的字。
func HistQuery(a *app.App) string { return a.Ws.Hist.Query }

// SetHistQuery 直接换掉右栏历史搜索框里的字（不经过停手计时，截图用）。
func SetHistQuery(a *app.App, q string) { a.Ws.Hist.Query = q }

// SetHistAllSel 选中"所有仓库"视图里的第 i 行。
func SetHistAllSel(a *app.App, i int) { a.Ws.Hist.AllSel = i }

// SetProbSel 选中问题列表里的第 i 行。
func SetProbSel(a *app.App, i int) { a.Ws.Probs.Sel = i }

// TreeSel 是文件树的光标行，-1 为无。
func TreeSel(a *app.App) int { return a.Ws.Tree.Sel }

// SetTreeSel 把文件树的光标放到第 i 行。
func SetTreeSel(a *app.App, i int) { a.Ws.Tree.Sel = i }

// TreeChosen 是文件树里选中的多行。
func TreeChosen(a *app.App) *wui.Set[app.FileKey] { return a.Ws.Tree.Chosen }

// TreeClip 是文件树里 ⌘C 复制的文件。
func TreeClip(a *app.App) []string { return a.Ws.Tree.Clip }

// TreeEdit 是文件树里正在输入的名字，nil 为没有。
func TreeEdit(a *app.App) *app.TreeEdit { return a.Ws.Tree.Edit }

// TreeFilter 是文件树筛选框里的字。
func TreeFilter(a *app.App) string { return a.Ws.Tree.Filter }

// GitSel 是 Git 栏里选中的行，-1 为无。
func GitSel(a *app.App) int { return a.Ws.Git.Sel }

// SetGitSel 把 Git 栏的选中放到第 i 行。
func SetGitSel(a *app.App, i int) { a.Ws.Git.Sel = i }

// GitChosen 是 Git 栏里选中的多行。
func GitChosen(a *app.App) *wui.Set[app.ChangeKey] { return a.Ws.Git.Chosen }

// GitWtExp 是 Git 栏里展开着的工作树，nil 为没有。
func GitWtExp(a *app.App) *app.WtExpand { return a.Ws.Git.WtExp }

// CommitMsg 是仓库 r 的提交框里的字。
func CommitMsg(r *app.Repo) string { return app.PanelOf(r).CommitMsg }

// SetCommitMsg 往仓库 r 的提交框里填字。
func SetCommitMsg(r *app.Repo, s string) { app.PanelOf(r).CommitMsg = s }

// CommitOpen 是仓库 r 段底的提交框开着。
func CommitOpen(r *app.Repo) bool { return app.PanelOf(r).CommitOpen }

// SetCommitOpen 开 / 关仓库 r 段底的提交框。
func SetCommitOpen(r *app.Repo, on bool) { app.PanelOf(r).CommitOpen = on }

// Amend 是仓库 r 的提交框里勾着"修改上一次提交"。
func Amend(r *app.Repo) bool { return app.PanelOf(r).Amend }

// StashOpen 是仓库 r 在 Git 栏里展开着的贮藏。
func StashOpen(r *app.Repo) map[string]bool { return app.PanelOf(r).StashOpen }

// DirOpen 是仓库 r 在 Git 栏里展开着的未跟踪目录。
func DirOpen(r *app.Repo) map[string]bool { return app.PanelOf(r).DirOpen }

// SetGitFold 设仓库 r 在 Git 栏里的折叠（app.FoldAuto / FoldOpen / FoldClosed）。
func SetGitFold(r *app.Repo, f int) { app.PanelOf(r).Fold = f }

// Docs 是有键盘的那组的标签。
func Docs(a *app.App) []*docs.Doc { return a.Ws.Editor.Docs }

// DocSel 是有键盘的那组的当前标签，-1 为没有。
func DocSel(a *app.App) int { return a.Ws.Editor.Sel }

// EdRoot 是编辑器组的拆分树（不建组：还没建过时是 nil）。
func EdRoot(a *app.App) *app.EdNode { return a.Ws.Editor.Ed }

// Peek 是编辑器里就地看的那块改动。
func Peek(a *app.App) app.Peek { return a.Ws.Editor.Peek }

// PeekDoc 是就地看改动的那个标签，没开是 nil。
func PeekDoc(a *app.App) *docs.Doc { return a.Ws.Editor.Peek.Doc }

// Host 是窗口和系统打交道的接缝，测试换成记录的版本。
func Host(a *app.App) *app.Host { return &a.W.Host }

// Main 是 main 给窗口的钩子和目录。
func Main(a *app.App) *app.MainHooks { return &a.W.Main }

// Zen 是禅模式开着。
func Zen(a *app.App) bool { return a.Ws.Zen.On }

// Batch 是正在跑的全部抓取 / 拉取，nil 为没有。
func Batch(a *app.App) *app.Batch { return a.Ws.Net.Batch }

// Clones 是正在跑的克隆。
func Clones(a *app.App) []*app.Clone { return a.Ws.Net.Clones }

// SetClones 换掉正在跑的克隆（画侧栏顶上的克隆行用）。
func SetClones(a *app.App, cs []*app.Clone) { a.Ws.Net.Clones = cs }

// Leave 是退出或换工作区之前在问的，nil 为没有。
func Leave(a *app.App) *app.Leave { return a.Ws.Quit.Leave }

// ForceClose 是问完了要退出、这次关窗口不再拦。
func ForceClose(a *app.App) bool { return a.Ws.Quit.Force }

// Wt 是仓库的 Git 工作树（列表、懒算的信息、自己是不是链接的工作树）。
func Wt(r *app.Repo) *repo.Worktrees { return &r.Wt }

// Ops 是仓库的 git 写命令队列。
func Ops(r *app.Repo) *repo.OpQueue { return &r.Ops }

// RepoTree 是文件树在仓库上记的（按 files.exclude 藏了多少……）。
func RepoTree(r *app.Repo) *app.RepoTree { return app.TreeOf(r) }

// StashFiles 是读过的贮藏改了的文件（按 Stash.Hash）。
func StashFiles(r *app.Repo) map[string][]git.Change { return app.PanelOf(r).StashFiles }

// HistExp 是仓库历史里展开着的提交和它的文件。
func HistExp(r *app.Repo) *app.HistExpand { return &app.HistOf(r).Exp }

// HistAt 是仓库历史在看的别处（工作树的分支、标签）。
func HistAt(r *app.Repo) *app.HistRef { return &app.HistOf(r).At }

// Settings 是 a 所在窗口的设置（进程共享的那份）：读，或者测试里直接改一项。
func Settings(a *app.App) *workspace.Settings { return &a.W.Shared.Settings }

// SetLoadedAt 改仓库 r 上次刷新的时间。
func SetLoadedAt(r *app.Repo, at time.Time) { r.LoadedAt = at }
