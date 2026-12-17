package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是工作区：打开文件夹（⌘O）和 .code-workspace、最近的工作区，以及退出和换工作区之前要问的
// （有文件没保存、有 git 写命令在跑；换工作区时还有终端里在跑的程序）。一个窗口一个工作区：换工作区时
// 先按工作区记下会话，关掉终端、所有标签和还在跑的 git 命令，再读新的工作区、放回它上次的会话。
// 要换去的工作区已经开在别的窗口里就只把那个窗口叫到前面（windows.go）；"在新窗口中打开"见 Windows.Open。
// 打开文件夹和打开工作区文件是两个面板：mygo 的 Dialog.Open 要么只能选文件、要么只能选目录。

// workspaceRoots 是工作区 p 里的仓库：.code-workspace 读它的 folders；目录在 Git 仓库里就是那个仓库，
// 不在就找下面一层的仓库（不进点开头的目录），也没有就把它当普通文件夹打开。
func workspaceRoots(p string) ([]string, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return workspace.Load(p)
	}
	if root, err := git.Toplevel(p); err == nil {
		return []string{root}, nil
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(p, e.Name())
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			roots = append(roots, dir)
		}
	}
	if len(roots) == 0 {
		return []string{p}, nil
	}
	return roots, nil
}

// startWorkspace 是没指定工作区时打开的：最近一个还打得开的；一个都没有（第一次用）或都打不开就是空工作区
// （p 为 ""、没有仓库），都打不开时 failed。
func startWorkspace(st *workspace.State) (p string, roots []string, failed bool) {
	for _, p := range st.RecentWs {
		if roots, err := workspaceRoots(p); err == nil {
			return p, roots, false
		}
	}
	return "", nil, len(st.RecentWs) > 0
}

// wsName 是工作区的名字：工作区文件去掉 .code-workspace，目录就是目录名。
func wsName(p string) string { return strings.TrimSuffix(filepath.Base(p), ".code-workspace") }

// WsLabel 是菜单里最近工作区的一项：名字，后面是它所在的目录（~ 开头）。
func WsLabel(p string) string {
	return wsName(p) + "  —  " + files.Tilde(filepath.Dir(p))
}

// untilde 把开头的 ~（~ 或 ~/…）换成家目录（files.Tilde 反过来）；别的路径、取不到家目录时原样返回。
func untilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// absPath 是 p 的绝对路径（取不到就原样）。
func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

// RecentWorkspaces 是最近打开过的别的工作区，最近的在前；磁盘上已经没有的不列。
func (sp SpaceMod) RecentWorkspaces() []string {
	var out []string
	for _, p := range sp.a.W.Shared.RecentWs {
		if p == sp.a.Ws.WsPath {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// noteWs 把现在的工作区记成最近打开的（放到最前；文件菜单和程序坞菜单里列）。
func (sp SpaceMod) noteWs() {
	if p := sp.a.Ws.WsPath; p != "" { // 空工作区不记
		sp.a.W.Shared.RecentWs = slices.Insert(slices.DeleteFunc(sp.a.W.Shared.RecentWs, func(s string) bool { return s == p }), 0, p)
		if len(sp.a.W.Shared.RecentWs) > workspace.MaxRecentWs {
			sp.a.W.Shared.RecentWs = sp.a.W.Shared.RecentWs[:workspace.MaxRecentWs]
		}
	}
	sp.a.MarkDirty()
}

// ClearRecentWs 清空最近的工作区（菜单里的"清除最近工作区"）。
func (sp SpaceMod) ClearRecentWs() {
	sp.a.W.Shared.RecentWs = nil
	sp.a.MarkDirty()
	sp.a.Ws.Toast = i18n.T("已清除最近工作区")
}

// ChooseFolder 用系统的打开面板选一个文件夹当工作区（⌘O）。
func (sp SpaceMod) ChooseFolder() {
	sp.chooseWorkspace(mygo.OpenDialogOptions{
		Title:     i18n.T("打开文件夹"),
		Message:   i18n.T("选一个文件夹：Git 仓库、下面一层有仓库的文件夹，或普通文件夹；会换掉现在的工作区"),
		Directory: true,
	}, false)
}

// ChooseWsFile 用系统的打开面板选一个 .code-workspace。
func (sp SpaceMod) ChooseWsFile() {
	sp.chooseWorkspace(mygo.OpenDialogOptions{
		Title:   i18n.T("打开工作区文件"),
		Message: i18n.T("选一个 VS Code 的 .code-workspace；会换掉现在的工作区"),
		Filters: []mygo.FileFilter{{Name: i18n.T("VS Code 工作区"), Extensions: []string{"code-workspace"}}},
	}, false)
}

// ChooseFolderNewWindow 选一个文件夹，在新窗口里打开（⌥⌘O）。
func (sp SpaceMod) ChooseFolderNewWindow() {
	sp.chooseWorkspace(mygo.OpenDialogOptions{
		Title:     i18n.T("在新窗口中打开文件夹"),
		Message:   i18n.T("选一个文件夹：Git 仓库、下面一层有仓库的文件夹，或普通文件夹；在新窗口里打开"),
		Directory: true,
	}, true)
}

// ChooseWsFileNewWindow 选一个 .code-workspace，在新窗口里打开。
func (sp SpaceMod) ChooseWsFileNewWindow() {
	sp.chooseWorkspace(mygo.OpenDialogOptions{
		Title:   i18n.T("在新窗口中打开工作区文件"),
		Message: i18n.T("选一个 VS Code 的 .code-workspace；在新窗口里打开"),
		Filters: []mygo.FileFilter{{Name: i18n.T("VS Code 工作区"), Extensions: []string{"code-workspace"}}},
	}, true)
}

// chooseWorkspace 弹打开面板，选好了换到那个工作区（newWin 时在新窗口里开）。
func (sp SpaceMod) chooseWorkspace(opts mygo.OpenDialogOptions, newWin bool) {
	opts.ButtonLabel, opts.DefaultPath = i18n.T("打开"), filepath.Dir(sp.a.Ws.WsPath)
	if sp.a.Ws.WsPath == "" {
		opts.DefaultPath, _ = os.UserHomeDir()
	}
	openDialog(sp.a, sp.a.W.Win, opts, func(paths []string) {
		if newWin {
			sp.openNewWindow(paths[0])
		} else {
			sp.OpenWorkspace(paths[0])
		}
	})
}

// OpenWorkspace 换到工作区 p（.code-workspace 或目录）：先问该问的（RequestLeave），再关掉现在的、打开 p。
// p 已经开在别的窗口里就把那个窗口叫到前面，这个窗口不换。
func (sp SpaceMod) OpenWorkspace(p string) {
	p = absPath(p)
	if p == sp.a.Ws.WsPath {
		sp.a.Ws.Toast = i18n.Tf("已经开着工作区 %s", sp.a.Ws.WsName())
		return
	}
	if sp.a.W.Windows != nil && sp.a.W.Windows.Find(p) != nil {
		sp.a.W.Windows.Open(p, sp.a)
		return
	}
	sp.RequestLeave(p)
}

// QuitState 是退出或换工作区之前问到哪了。
type QuitState struct {
	Leave *Leave // 在问的，nil 为没有
	Force bool   // 问完了要退出，这次关窗口不再拦
}

// Leave 是退出或换工作区之前一步一步问的（LeaveQuestion、LeaveAnswer）：没保存的文件、
// 在跑的 git 写命令，换工作区时还有终端里在跑的程序。不用问的步骤直接跳过。
type Leave struct {
	To      string // 要换去的工作区；空为退出
	Step    int    // LeaveDirty / LeaveWrites / LeaveJobs
	Waiting bool   // 选了中断，等在跑的 git 命令结束
	alert   *Alert // 开始等时最上面的出错提示（早就开着的，比如克隆失败）：等完了还是它就接着走，换了新的才停
	roots   []string
	jobs    []string
}

// Leave 的步骤。
const (
	LeaveDirty  = iota // 有文件没保存
	LeaveWrites        // 有 git 写命令在跑或排队
	LeaveJobs          // 换工作区时终端里有程序在跑
	leaveDone
)

// RequestLeave 开始退出（to 为空）或换到工作区 to：问完了才真的关窗口或换工作区。
// 工作区打不开就报错，现在的工作区不动。
func (sp SpaceMod) RequestLeave(to string) {
	if l := sp.a.Ws.Quit.Leave; l != nil && l.Waiting {
		sp.a.Ws.Toast = i18n.T("正在中断 git 命令…")
		return
	}
	l := &Leave{To: to}
	if to != "" {
		roots, err := workspaceRoots(to)
		if err != nil {
			sp.a.W.Shared.RecentWs = slices.DeleteFunc(sp.a.W.Shared.RecentWs, func(s string) bool { return s == to })
			sp.a.Fail(i18n.T("打不开工作区"), err)
			return
		}
		l.roots = roots
	}
	// 上一次还在问（⌘W 没回答又按了 ⌘Q）：先收掉它的对话框，换成这一次的。不收的话旧的留在对话框栈里，
	// 回答却总落在新的上，取消了新的以后旧的再也关不掉
	if old := sp.a.Ws.Quit.Leave; old != nil {
		sp.win().Dismiss(old)
	}
	sp.a.Ws.Quit.Leave = l
	sp.leaveNext()
}

// leaveNext 从现在这一步往下找要问的；都问完了就退出或换工作区。
func (sp SpaceMod) leaveNext() {
	l := sp.a.Ws.Quit.Leave
	for ; l.Step < leaveDone; l.Step++ {
		if sp.leaveNeeds(l) {
			sp.win().ShowDialog(l)
			return
		}
	}
	sp.a.Ws.Quit.Leave = nil
	if l.To == "" {
		sp.a.Ws.Quit.Force = true
		if sp.a.W.Win != nil {
			sp.a.W.Win.Close()
		}
		return
	}
	sp.leaveDropped() // 问到一半按过 ⌘Q 的：窗口还开着，不算在退出了
	sp.switchTo(l.To, l.roots)
}

func (sp SpaceMod) leaveNeeds(l *Leave) bool {
	switch l.Step {
	case LeaveDirty:
		return sp.edTabs().DirtyDocs() > 0
	case LeaveWrites:
		return len(sp.ops().WritesRunning()) > 0
	case LeaveJobs:
		if l.To == "" { // 退出时终端照旧直接关
			return false
		}
		l.jobs = sp.term().foregroundJobs() // 后台的会话只断开，命令照跑
		return len(l.jobs) > 0
	}
	return false
}

// LeaveQuestion 是这一步对话框的标题、正文和按钮（第一个是取消，最后一个是默认）。
func (sp SpaceMod) LeaveQuestion() (title, msg string, buttons []string) {
	l := sp.a.Ws.Quit.Leave
	if l == nil {
		return "", "", nil
	}
	quit := l.To == ""
	pick := func(q, s string) string {
		if quit {
			return i18n.T(q)
		}
		return i18n.T(s)
	}
	switch l.Step {
	case LeaveDirty:
		var names []string
		for _, d := range sp.edTabs().LiveDocs() {
			if d.Modified() && d.Copy == 0 && len(names) < 3 {
				names = append(names, d.Title)
			}
		}
		list := i18n.List(names)
		if n := sp.edTabs().DirtyDocs(); n > len(names) {
			list += i18n.Tn(" 等 %d 个文件", n)
		}
		if quit {
			msg = i18n.Tf("%s还没保存，退出前要保存吗？", list)
		} else {
			msg = i18n.Tf("%s还没保存，换工作区前要保存吗？", list)
		}
		return i18n.T("有文件没保存"), msg, []string{i18n.T("取消"), pick("不保存退出", "不保存并切换"), pick("全部保存并退出", "全部保存并切换")}
	case LeaveWrites:
		ops := sp.ops().WritesRunning()
		list := i18n.List(ops[:min(len(ops), 3)])
		if len(ops) > 3 {
			list += i18n.Tf(" 等 %d 条", len(ops))
		}
		if quit {
			msg = i18n.Tf("%s 还没跑完。退出会中断正在跑的、不跑排着的。", list)
		} else {
			msg = i18n.Tf("%s 还没跑完。换工作区会中断正在跑的、不跑排着的。", list)
		}
		return i18n.T("还有 git 命令在跑"), msg, []string{i18n.T("取消"), pick("中断并退出", "中断并切换")}
	case LeaveJobs:
		return i18n.T("关掉终端？"), jobMessage(l.jobs), []string{i18n.T("取消"), i18n.T("结束并切换")}
	}
	return "", "", nil
}

// LeaveAnswer 是这一步对话框选了第 i 个按钮（0 和 Esc 是取消）。
func (sp SpaceMod) LeaveAnswer(i int) {
	l := sp.a.Ws.Quit.Leave
	if l == nil {
		return
	}
	sp.win().Dismiss(l)
	if i <= 0 {
		sp.a.Ws.Quit.Leave = nil
		sp.leaveDropped()
		return
	}
	switch l.Step {
	case LeaveDirty:
		if i == 2 {
			sp.edTabs().SaveAll()
			if sp.edTabs().DirtyDocs() > 0 { // 有没存上的：WriteDoc 已经报了错，留下来
				sp.a.Ws.Quit.Leave = nil
				sp.leaveDropped()
				return
			}
		}
	case LeaveWrites:
		sp.stopWrites()
		if len(sp.ops().WritesRunning()) > 0 {
			l.Waiting, l.alert = true, sp.win().Alerting()
			sp.a.Ws.Toast = i18n.T("正在中断 git 命令…")
			return // writesStopped 接着走
		}
	}
	l.Step++
	sp.leaveNext()
}

// stopWrites 停掉全部抓取 / 拉取，清空每个仓库的队列，取消正在跑的写命令、克隆和后台替换。
func (sp SpaceMod) stopWrites() {
	sp.ops().StopBatch()
	sp.ops().cancelClones()
	sp.search().CancelReplace()
	for _, r := range sp.a.Ws.Repos {
		for len(r.Ops.Queue) > 0 {
			sp.ops().Dequeue(r, 0)
		}
		sp.ops().CancelOp(r)
	}
}

// writesStopped 在一条写命令跑完后调（opDone）：在等中断的退出 / 换工作区，命令都结束了就接着走。
// 中断后留下了锁文件（opDone 弹了提示）就不走了，先让人看到提示；等之前就开着的提示不算（不然退出悄悄没了）。
func (sp SpaceMod) writesStopped() {
	l := sp.a.Ws.Quit.Leave
	if l == nil || !l.Waiting || len(sp.ops().WritesRunning()) > 0 {
		return
	}
	l.Waiting = false
	if al := sp.win().Alerting(); al != nil && al != l.alert {
		sp.a.Ws.Quit.Leave = nil
		sp.leaveDropped()
		return
	}
	l.Step++
	sp.leaveNext()
}

// switchTo 换到工作区 p（问完之后）：存下现在的会话，关掉终端、文件监听、还在跑的 git 命令和所有标签，
// 按 p 和它上次的会话建新的 Workspace 换上。Window（窗口、输出栏……）和命令面板的历史留着。
func (sp SpaceMod) switchTo(p string, roots []string) {
	sp.term().NoteTermDirs()
	sp.a.Flush()
	sp.a.Close() // 也作废了标签还在后台读的结果
	// 新的应用不在禅模式：没记过布局的工作区接着用进禅模式之前的三个面板（keptPanels）
	st := sp.a.state()
	st.Shared = sp.a.W.Shared                   // 还是同一份，不要拷贝
	st.Sessions = sp.a.store().State().Sessions // 别的窗口存过的会话也在里面
	if sp.a.Ws.WsPath != "" {
		st.Added, st.Hidden = nil, nil // 现在这个工作区的已经存进它的会话（空工作区没有会话，老版本顶层的归给下一个）
	}
	n := newApp(p, roots, st, sp.a.W)
	sp.palette().handOver(n.Ws)
	// 旧的后台回调经 a 读这两个计数认出自己过期了（停手计时器在 Close 里停了，回调读的是旧 Workspace 里的 tick）
	sp.lsp().HandOver(&n.Ws.lsps)                                                     // Manager 留着（Close 里已经退订）；旧的语言服务器回调认出旧 Workspace 的 ctx 取消了
	sp.a.Ws = n.Ws                                                                    // Window（窗口、设置窗口、系统接口、输出栏、取消后留下锁文件的提示）留着
	sp.a.W.after = nil                                                                // 旧工作区排下的 AfterFrame 回调不带到新工作区
	sp.win().dismissIf(func(d Dialog) bool { _, alert := d.(*Alert); return !alert }) // 问的都是旧工作区里的东西；出错提示留着
	sp.a.W.focus = focusState{}                                                       // 焦点请求说的也是旧工作区里的东西
	if sp.a.W.Win != nil {
		sp.a.W.Win.SetTitle(sp.Title())
	}
	sp.a.Start()
	sp.a.Ws.Toast = i18n.Tf("已打开工作区 %s", sp.a.Ws.WsName())
}

// SpaceMod 是工作区模块：打开和切换工作区、会话、多窗口、更新检查（37 个方法，原来挂在 App 上）。零值不能用：从 App.Space() 拿。
type SpaceMod struct{ a *App }

// Space 是工作区模块：打开和切换工作区、会话、多窗口、更新检查。
func (a *App) Space() SpaceMod { return SpaceMod{a} }

// 工作区模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// spaceEdOpenDeps 是工作区模块打开命令行参数里的文件和“全打开”用的编辑器模块方法。
type spaceEdOpenDeps interface {
	OpenDiff(r *Repo, ch git.Change, pin bool) *docs.Doc
	OpenPath(abs string) *docs.Doc
	SelectDoc(i int)
	ShowSidebar(mode string)
}

func (sp SpaceMod) edOpen() spaceEdOpenDeps { return sp.a.Ed() }

// spaceEdTabsDeps 是工作区模块关窗口前看没存的标签、存和重开会话里的标签用的编辑器模块方法。
type spaceEdTabsDeps interface {
	AllDocs() []*docs.Doc
	CurrentDoc() *docs.Doc
	DirtyDocs() int
	LiveDocs() []*docs.Doc
	SaveAll()
	docIndex(d *docs.Doc) int
	restoreTabs(s *workspace.Session)
	saveTabs(s *workspace.Session)
}

func (sp SpaceMod) edTabs() spaceEdTabsDeps { return sp.a.Ed() }

// spaceMDDeps 是工作区模块用的 Markdown 模块方法。
type spaceMDDeps interface {
	linkRepo(p string) (*Repo, string)
}

func (sp SpaceMod) md() spaceMDDeps { return sp.a.MD() }

// spaceOpsDeps 是工作区模块用的Git 操作模块方法。
type spaceOpsDeps interface {
	CancelOp(r *Repo)
	cancelClones()
	Dequeue(r *Repo, i int)
	StopBatch()
	WritesRunning() []string
}

func (sp SpaceMod) ops() spaceOpsDeps { return sp.a.Ops() }

// spacePaletteDeps 是工作区模块用的命令面板模块方法。
type spacePaletteDeps interface {
	handOver(to *Workspace)
}

func (sp SpaceMod) palette() spacePaletteDeps { return sp.a.Palette() }

// spaceLSPDeps 是工作区模块用的语言服务模块方法。
type spaceLSPDeps interface {
	HandOver(to *langclient.State)
	StopShared()
}

func (sp SpaceMod) lsp() spaceLSPDeps { return sp.a.LSP() }

// spaceReposDeps 是工作区模块用的仓库模块方法。
type spaceReposDeps interface {
	AddRepoDir(dir string) error
}

func (sp SpaceMod) repos() spaceReposDeps { return sp.a.Repos() }

// spaceSearchDeps 是工作区模块用的搜索模块方法。
type spaceSearchDeps interface {
	CancelReplace()
	SearchNow()
	searchFinished() (res search.Result, done bool)
	setQueryText(q string)
}

func (sp SpaceMod) search() spaceSearchDeps { return sp.a.Search() }

// spaceTreeDeps 是工作区模块存、放回会话里文件树的展开用的文件树模块方法。
type spaceTreeDeps interface {
	restoreRepoTree(s *workspace.Session, r *Repo)
	saveRepoTree(s *workspace.Session, r *Repo)
}

func (sp SpaceMod) tree() spaceTreeDeps { return sp.a.Tree() }

// spaceGitDeps 是工作区模块存、放回会话里 Git 栏各段的折叠用的 Git 栏模块方法。
type spaceGitDeps interface {
	restorePanel(s *workspace.Session, r *Repo)
	savePanel(s *workspace.Session, r *Repo)
}

func (sp SpaceMod) git() spaceGitDeps { return sp.a.Git() }

// spaceTermDeps 是工作区模块用的终端模块方法。
type spaceTermDeps interface {
	NoteTermDirs()
	StartedPanes() int
	foregroundJobs() []string
	restoreTerms(r *Repo, s *workspace.Terms)
	sessionTerms(r *Repo) *workspace.Terms
	startPanes(r *Repo)
}

func (sp SpaceMod) term() spaceTermDeps { return sp.a.Term() }

// spaceWinDeps 是工作区模块用的窗口模块方法。
type spaceWinDeps interface {
	Alerting() *Alert
	Dismiss(d Dialog)
	ShowDialog(d Dialog)
	dismissIf(drop func(Dialog) bool)
}

func (sp SpaceMod) win() spaceWinDeps { return sp.a.Win() }
