package app

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// SpaceMod 是工作区模块：打开和切换工作区、会话、多窗口、更新检查。零值不能用：从 App.Space() 拿。
type SpaceMod struct{ a *App }

// Space 是工作区模块：打开和切换工作区、会话、多窗口、更新检查。
func (a *App) Space() SpaceMod { return SpaceMod{a} }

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

// wsTarget 是要打开的一个工作区：path 是它的路径，roots 是里面的仓库。要打开的是 Git 仓库里的一个子目录时，工作区是整个仓库
// （Git 面板、标题栏说的都是它），dir 是那个子目录，打开以后在文件树里展开到它（showDir）；别的时候 dir 是空的。
type wsTarget struct {
	path  string
	roots []string
	dir   string
}

// findWs 看 p 打开的是哪个工作区；打不开时报错。
func findWs(p string) (wsTarget, error) {
	t := wsTarget{path: absPath(p)}
	if repo := repoAbove(t.path); repo != "" {
		t.path, t.dir = repo, t.path
	}
	var err error
	t.roots, err = workspaceRoots(t.path)
	return t, err
}

// repoAbove 是目录 p 所在的 Git 仓库，p 自己就是仓库的根、不是目录、不在仓库里时为空。照 p 的写法：
// 经符号链接的目录不换成 git 报的解开以后的，不然同一个仓库在最近的工作区里有两种写法。
func repoAbove(p string) string {
	if !isDir(p) || !inGit(p) && !inGit(files.RealPath(p)) { // 不在仓库里的不用跑 git
		return ""
	}
	if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
		return ""
	}
	root, err := git.Toplevel(p)
	if err != nil {
		return ""
	}
	at, err := os.Stat(root)
	if err != nil {
		return ""
	}
	for q := p; ; q = filepath.Dir(q) {
		if fi, err := os.Stat(q); err == nil && os.SameFile(fi, at) {
			if q == p {
				return ""
			}
			return q
		}
		if q == filepath.Dir(q) { // p 是从别处链接进仓库里的：没有一段是仓库的根
			return root
		}
	}
}

// takeOver 把以前按子目录 dir 记着的归到仓库名下（老版本里打开子目录，工作区就是那个子目录）：最近的工作区里不再列它，
// 仓库还没有会话时接着用它的。
func (t wsTarget) takeOver(st *workspace.State) {
	if t.dir == "" {
		return
	}
	st.RecentWs = slices.DeleteFunc(st.RecentWs, func(p string) bool { return p == t.dir })
	if s := st.Sessions[t.dir]; s != nil && st.Sessions[t.path] == nil {
		st.Sessions = maps.Clone(st.Sessions)
		st.Sessions[t.path] = s
	}
}

// showDir 在文件树里展开到磁盘上的目录 p 并选中它；p 是空的、不在哪个仓库里、就是仓库的根时什么都不做。
func (sp SpaceMod) showDir(p string) {
	if p == "" {
		return
	}
	if r, rel := sp.a.MD().linkRepo(p); r != nil && rel != "" {
		sp.a.Tree().Reveal(r, rel)
	}
}

// wsMiss 是启动时没开成的一个工作区。
type wsMiss struct {
	path string
	err  error
}

// startWorkspace 是没指定工作区时打开的：最近一个还打得开的；一个都没有（第一次用）或都打不开就是空工作区
// （没有路径、没有仓库）。skipped 是排在它前面、没开成的。
func startWorkspace(st *workspace.State) (t wsTarget, skipped []wsMiss) {
	for _, p := range st.RecentWs {
		t, err := findWs(p)
		if err == nil {
			return t, skipped
		}
		skipped = append(skipped, wsMiss{p, err})
	}
	return wsTarget{}, skipped
}

// sayInstead 是启动时该开的 missed 一个都没开成，说一声换成了哪个。
func (sp SpaceMod) sayInstead(missed []wsMiss) {
	switch {
	case len(missed) == 0:
	case sp.a.Ws.WsPath == "":
		sp.a.SayNot(i18n.T("最近的工作区都打不开了"))
	case onlyGone(missed):
		sp.a.SayNot(i18n.Tf("找不到 %s，打开了 %s", missNames(missed), sp.a.Ws.WsName()))
	default:
		sp.a.SayNot(i18n.Tf("%s 打不开，打开了 %s", missNames(missed), sp.a.Ws.WsName()))
	}
}

// sayMissed 是启动时有几个窗口没开回来，说一声是哪几个；它们还在最近的工作区里，硬盘接上就能点。
func (sp SpaceMod) sayMissed(missed []wsMiss) {
	switch {
	case len(missed) == 0:
	case onlyGone(missed):
		sp.a.SayNot(i18n.Tf("找不到 %s，硬盘可能没有接上", missNames(missed)))
	default:
		sp.a.SayNot(i18n.Tf("%s 打不开", missNames(missed)))
	}
}

// onlyGone 是 missed 都是磁盘上没有了；有别的（工作区文件写坏了、没有权限）就只说打不开。
func onlyGone(missed []wsMiss) bool {
	return !slices.ContainsFunc(missed, func(m wsMiss) bool { return !errors.Is(m.err, fs.ErrNotExist) })
}

func missNames(missed []wsMiss) string {
	var names []string
	for _, m := range missed {
		names = append(names, wsName(m.path))
	}
	return strings.Join(names, i18n.ListSep())
}

// cantOpen 说工作区 p 打不开。磁盘上没有它时多半是硬盘没接上：照样留在最近的工作区里，接上就能再点。
func (sp SpaceMod) cantOpen(p string, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		err = humanErr(i18n.Tf("找不到 %s，硬盘可能没有接上，或者它被移走、改名了。", files.Tilde(p)))
	}
	sp.a.Fail(i18n.T("打开工作区失败"), err)
}

// wsName 是工作区的名字：工作区文件去掉 .code-workspace，目录就是目录名。
func wsName(p string) string { return strings.TrimSuffix(filepath.Base(p), ".code-workspace") }

// WsLabel 是菜单里最近工作区的一项：名字，后面是它所在的目录（~ 开头）。
func WsLabel(p string) string {
	return wsName(p) + "  —  " + WsDir(p)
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

// ClearRecentWs 清空最近的工作区（菜单里的"清除最近工作区"）；提示上能撤销，这几秒里又打开过的排在找回来的前面。
func (sp SpaceMod) ClearRecentWs() {
	old := sp.a.W.Shared.RecentWs
	sp.a.W.Shared.RecentWs = nil
	sp.a.MarkDirty()
	sp.a.Say(i18n.T("已清除最近工作区"))
	sp.a.Offer(i18n.T("撤销"), func() {
		ps := slices.Clone(sp.a.W.Shared.RecentWs)
		for _, p := range old {
			if !slices.Contains(ps, p) {
				ps = append(ps, p)
			}
		}
		sp.a.W.Shared.RecentWs = ps[:min(len(ps), workspace.MaxRecentWs)]
		sp.a.MarkDirty()
	})
}

// ChooseFolder 用系统的打开面板选一个文件夹当工作区（⌘O）。
func (sp SpaceMod) ChooseFolder() {
	sp.chooseWorkspace(mygo.OpenDialogOptions{
		Title:     i18n.T("打开文件夹"),
		Message:   sp.replaces(i18n.T("选一个文件夹：Git 仓库、下面一层有仓库的文件夹，或普通文件夹")),
		Directory: true,
	}, false)
}

// ChooseWsFile 用系统的打开面板选一个 .code-workspace。
func (sp SpaceMod) ChooseWsFile() {
	sp.chooseWorkspace(mygo.OpenDialogOptions{
		Title:   i18n.T("打开工作区文件"),
		Message: sp.replaces(i18n.T("选一个 VS Code 的 .code-workspace")),
		Filters: []mygo.FileFilter{{Name: i18n.T("VS Code 工作区"), Extensions: []string{"code-workspace"}}},
	}, false)
}

// replaces 是打开面板上的说明 s；现在开着工作区时加一句会换掉它。
func (sp SpaceMod) replaces(s string) string {
	if sp.a.Ws.WsPath == "" {
		return s
	}
	return s + i18n.T("；会换掉现在的工作区")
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
// p 已经开在别的窗口里就把那个窗口叫到前面，这个窗口不换。p 是仓库里的一个子目录时打开整个仓库、文件树展开到它。
func (sp SpaceMod) OpenWorkspace(p string) {
	p = absPath(p)
	if p == sp.a.Ws.WsPath {
		sp.a.Say(i18n.Tf("已经开着工作区 %s", sp.a.Ws.WsName()))
		return
	}
	ws := sp.a.W.Windows
	if ws != nil && ws.Find(p) != nil { // 先找：开着的工作区磁盘上没有了，也还是叫到前面
		ws.Open(p, sp.a)
		return
	}
	t, err := findWs(p)
	switch {
	case err != nil:
		sp.cantOpen(p, err)
	case t.path == sp.a.Ws.WsPath:
		sp.showDir(t.dir)
	case t.dir != "" && ws != nil && ws.Find(t.path) != nil:
		ws.Open(p, sp.a)
	default:
		sp.leaveFor(t)
	}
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
	target  wsTarget
	Step    int    // LeaveDirty / LeaveWrites / LeaveJobs
	Waiting bool   // 选了中断，等在跑的 git 命令结束
	alert   *Alert // 开始等时最上面的出错提示（早就开着的，比如克隆失败）：等完了还是它就接着走，换了新的才停
	jobs    []string
	unkept  []*docs.Doc // LeaveDirty 问的：离开以后留不住的（hotKeep）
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
	if to == "" {
		sp.leaveFor(wsTarget{})
		return
	}
	t, err := findWs(to)
	if err != nil {
		sp.cantOpen(to, err)
		return
	}
	sp.leaveFor(t)
}

// leaveFor 是 RequestLeave：要换去的 t 已经看过、打得开；没有路径是退出。
func (sp SpaceMod) leaveFor(t wsTarget) {
	if l := sp.a.Ws.Quit.Leave; l != nil && l.Waiting {
		sp.a.Say(i18n.T("正在中断 git 命令…"))
		return
	}
	l := &Leave{To: t.path, target: t}
	// 上一次还在问（⌘W 没回答又按了 ⌘Q）：先收掉它的对话框，换成这一次的。不收的话旧的留在对话框栈里，
	// 回答却总落在新的上，取消了新的以后旧的再也关不掉
	if old := sp.a.Ws.Quit.Leave; old != nil {
		sp.a.Win().Dismiss(old)
	}
	sp.a.Ws.Quit.Leave = l
	sp.a.Ed().hotRemember() // 上一次选过不保存的，这次重新问
	sp.leaveNext()
}

// leaveNext 从现在这一步往下找要问的；都问完了就退出或换工作区。
func (sp SpaceMod) leaveNext() {
	l := sp.a.Ws.Quit.Leave
	for ; l.Step < leaveDone; l.Step++ {
		if sp.leaveNeeds(l) {
			sp.a.Win().ShowDialog(l)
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
	sp.switchTo(l.target)
}

func (sp SpaceMod) leaveNeeds(l *Leave) bool {
	switch l.Step {
	case LeaveDirty:
		l.unkept = sp.a.Ed().hotKeep(sp.staysUnsaved(l.To == ""))
		return len(l.unkept) > 0
	case LeaveWrites:
		return len(sp.a.Ops().WritesRunning()) > 0
	case LeaveJobs:
		if l.To == "" { // 退出时终端照旧直接关
			return false
		}
		l.jobs = sp.a.Term().foregroundJobs() // 后台的会话只断开，命令照跑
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
		one := ""
		for _, d := range l.unkept[:min(len(l.unkept), 3)] {
			names, one = append(names, d.FullTitle()), d.Title
		}
		n := len(l.unkept)
		if n == 1 {
			title = i18n.Tf("切换前保存 %s？", one)
			if quit {
				title = i18n.Tf("退出前保存 %s？", one)
			}
			return title, i18n.T("不保存的话这些改动就丢了。"), []string{i18n.T("取消"), pick("不保存退出", "不保存并切换"), pick("保存并退出", "保存并切换")}
		}
		title = i18n.Tn("切换前保存 %d 个文件？", n)
		if quit {
			title = i18n.Tn("退出前保存 %d 个文件？", n)
		}
		list := i18n.List(names)
		if n > len(names) {
			list += i18n.T(" 等")
		}
		return title, i18n.Tf("%s 还没保存，不保存的话改动就丢了。", list), []string{i18n.T("取消"), pick("不保存退出", "不保存并切换"), pick("全部保存并退出", "全部保存并切换")}
	case LeaveWrites:
		ops := sp.a.Ops().WritesRunning()
		list := i18n.List(ops[:min(len(ops), 3)])
		if len(ops) > 3 {
			list += i18n.Tf(" 等 %d 条", len(ops))
		}
		if quit {
			msg = i18n.Tf("%s 还没跑完。退出会中断正在跑的、不跑排着的。", list)
		} else {
			msg = i18n.Tf("%s 还没跑完。换工作区会中断正在跑的、不跑排着的。", list)
		}
		return pick("中断 git 命令再退出？", "中断 git 命令再切换？"), msg, []string{i18n.T("取消"), pick("中断并退出", "中断并切换")}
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
	sp.a.Win().Dismiss(l)
	if i <= 0 {
		sp.a.Ws.Quit.Leave = nil
		sp.a.Ed().hotRemember()
		sp.leaveDropped()
		return
	}
	switch l.Step {
	case LeaveDirty:
		if i == 1 {
			sp.a.Ed().hotForget(l.unkept)
		}
		if i == 2 {
			sp.a.Ed().SaveAll()
			if sp.a.Ed().DirtyDocs() > 0 { // 有没存上的：WriteDoc 已经报了错，留下来
				sp.a.Ws.Quit.Leave = nil
				sp.a.Ed().hotRemember()
				sp.leaveDropped()
				return
			}
		}
	case LeaveWrites:
		sp.stopWrites()
		if len(sp.a.Ops().WritesRunning()) > 0 {
			l.Waiting, l.alert = true, sp.a.Win().Alerting()
			sp.a.Say(i18n.T("正在中断 git 命令…"))
			return // writesStopped 接着走
		}
	}
	l.Step++
	sp.leaveNext()
}

// stopWrites 停掉全部抓取 / 拉取，清空每个仓库的队列，取消正在跑的写命令、克隆和后台替换。
func (sp SpaceMod) stopWrites() {
	sp.a.Ops().StopBatch()
	sp.a.Ops().cancelClones()
	sp.a.Search().CancelReplace()
	for _, r := range sp.a.Ws.Repos {
		for len(r.Ops.Queue) > 0 {
			sp.a.Ops().Dequeue(r, 0)
		}
		sp.a.Ops().CancelOp(r)
	}
}

// writesStopped 在一条写命令跑完后调（opDone）：在等中断的退出 / 换工作区，命令都结束了就接着走。
// 中断后留下了锁文件（opDone 弹了提示）就不走了，先让人看到提示；等之前就开着的提示不算（不然退出悄悄没了）。
func (sp SpaceMod) writesStopped() {
	l := sp.a.Ws.Quit.Leave
	if l == nil || !l.Waiting || len(sp.a.Ops().WritesRunning()) > 0 {
		return
	}
	l.Waiting = false
	if al := sp.a.Win().Alerting(); al != nil && al != l.alert {
		sp.a.Ws.Quit.Leave = nil
		sp.a.Ed().hotRemember()
		sp.leaveDropped()
		return
	}
	l.Step++
	sp.leaveNext()
}

// switchTo 换到工作区 t（问完之后）：存下现在的会话，关掉终端、文件监听、还在跑的 git 命令和所有标签，
// 按 t 和它上次的会话建新的 Workspace 换上。Window（窗口、输出栏……）和命令面板的历史留着。
func (sp SpaceMod) switchTo(t wsTarget) {
	sp.a.Term().SaveTermHist()
	kept := sp.a.Ed().hotLeave(sp.staysUnsaved(false))
	sp.a.Flush()
	open := sp.looseFiles() // 空工作区里开着的文件：是这个工作区里的就接着开着
	sp.a.Close()            // 也作废了标签还在后台读的结果
	// 新的应用不在禅模式：没记过布局的工作区接着用进禅模式之前的三个面板（keptPanels）
	st := sp.a.state()
	st.Shared = sp.a.W.Shared                   // 还是同一份，不要拷贝
	st.Sessions = sp.a.store().State().Sessions // 别的窗口存过的会话也在里面
	if sp.a.Ws.WsPath != "" {
		st.Added, st.Hidden = nil, nil // 现在这个工作区的已经存进它的会话（空工作区没有会话，老版本顶层的归给下一个）
	}
	t.takeOver(&st)
	n := newApp(t.path, t.roots, st, sp.a.W)
	sp.a.Palette().handOver(n.Ws)
	// 旧的后台回调经 a 读这两个计数认出自己过期了（停手计时器在 Close 里停了，回调读的是旧 Workspace 里的 tick）
	sp.a.LSP().HandOver(&n.Ws.lsps)                                                     // Manager 留着（Close 里已经退订）；旧的语言服务器回调认出旧 Workspace 的 ctx 取消了
	sp.a.Ws = n.Ws                                                                      // Window（窗口、设置窗口、系统接口、输出栏、取消后留下锁文件的提示）留着
	sp.a.W.after = nil                                                                  // 旧工作区排下的 AfterFrame 回调不带到新工作区
	sp.a.Win().dismissIf(func(d Dialog) bool { _, alert := d.(*Alert); return !alert }) // 问的都是旧工作区里的东西；出错提示留着
	sp.a.W.kbd.focus = focusState{}                                                     // 焦点请求说的也是旧工作区里的东西
	if sp.a.W.Win != nil {
		sp.a.W.Win.SetTitle(sp.Title())
	}
	sp.a.Start()
	sp.keepOpen(open)
	sp.showDir(t.dir)
	if kept > 0 { // 没问就换了：说一声没保存的改动在哪
		sp.a.Say(i18n.Tn("原来的工作区里有 %d 个文件没保存，换回去还在", kept))
		return
	}
	sp.a.Say(i18n.Tf("已打开工作区 %s", sp.a.Ws.WsName()))
}
