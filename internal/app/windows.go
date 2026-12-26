package app

import (
	"cmp"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/cli"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是多窗口（VS Code 的样子）：一个窗口一个工作区，可以同时开几个窗口，同一个工作区只开在一个窗口里
// （再开就把那个窗口叫到前面）。Windows 是开着的窗口的注册表，每个窗口一个 App；槽位定窗口记位置用的 StateKey
// （1 是 main，2 是 main-2……，关掉的槽位新窗口先用）。几个窗口共用一个 workspace.Store（SaveState）。
// 同一个仓库开在两个窗口里就是两份文件监听、两套终端，互相不知道。
//
// 菜单栏是整个应用的（mygo.App.SetMenu），只有前台窗口（Focused）同步它；菜单项的 Click 按传进来的窗口找 App（For）。
//
// 退出（⌘Q、程序坞、关机）：mygo 先发 OnBeforeQuit，没拦住就一个个关窗口，中间有一个拦住了，前面关掉的也回不来了。
// 所以要问的（有没保存的文件、有 git 写命令在跑）在 OnBeforeQuit 里就拦下来（RequestQuit），一个窗口一个窗口地问
// （RequestLeave("")）：问完的窗口关掉后再问下一个，都关完了再退一次；中途取消就停在那里，已经关掉的不再开回来。
//
// 启动时开回几个窗口：每个窗口刚开时要几块整窗的帧内存，一起开峰值就叠在一起（实测两个窗口 327 MiB），
// 所以排成队一个一个开：前一个画完第一帧（Ready，main 里接 mygo 的 OnReadyToShow）再隔 RestoreGap 开下一个。
// 只开一个窗口时没有队列、不等。还原中关掉已开的窗口队列照走、不退出；⌘Q 时没开的也记进 windows（paths）。

// Windows 是开着的工作台窗口（设置、关于窗口不算）。
type Windows struct {
	Apps      []*App                           // 开着的窗口，按槽位
	NewWindow func(a, from *App)               // 给 a 建窗口：设好 a.Win、a.Update 和窗口的回调，from 不为 nil 时错开它一点放（main 里给；测试里是桩）
	Setup     func(a *App)                     // 新的 App 建窗口之前：设好跟着进程走的（设置、关于、日志目录……；main 里给）
	Quit      func()                           // 退出整个应用（main 里给：关掉设置、关于窗口再 mygo.App.Quit；测试里是桩）
	Later     func(d time.Duration, fn func()) // 过 d 之后在主线程上跑 fn（还原时错开开窗口；main 里给，测试里是桩）；nil 时还原的窗口一次开完
	Restored  func()                           // 还原的窗口都开完了（main 里把这期间攒着的路径派出去）

	focused  *App      // 最后到前台的窗口
	quitting *App      // 退出时正在问的窗口；nil 为不在问
	ending   bool      // 问完了、要退出了：不再拦，最后一个窗口关掉时不再退一次
	keep     []openWin // 退出（或关最后一个窗口）时开着的窗口，存进 state.json 的 windows；nil 为按现在开着的算
	store    *workspace.Store
	shared   *workspace.Shared // 所有窗口的 Shared 指着它：最近的表、设置一处改各窗口都看到
	lspHub   *langclient.Hub   // 所有窗口共用的语言服务器（langclient）

	queue   []restoring // 还原时还没开的窗口，按 state.json 的顺序
	waiting *App        // 还原时等它画完第一帧（Ready）再开下一个
	due     bool        // 已经约了 Later 开下一个
	trim    memTrimmer  // 闲下来之后还内存（memtrim.go）
	front   wsTarget    // 还原完叫到前面的工作区（命令行给的、本来就在 windows 里）
	failed  *wsMiss     // 命令行给的工作区打不开：还原完报在前台窗口上
	missed  []wsMiss    // 上次开着、这次没开成的：还原完在前台窗口里说一声

	// frames 是还没画出第一帧的窗口：菜单栏等着（menuWaits）。值是最多等到什么时候的计时器（holdAtMost），还没约的是 nil
	frames map[*App]*time.Timer
}

// openWin 是记进 state.json 的一个窗口：开着的工作区；空工作区的还有里面开着的文件，在 win.loose 里（窗口存一次更新一次），
// 还原时还没开的在 loose 里。
type openWin struct {
	ws    string
	win   *Window
	loose *workspace.Session
}

func (o openWin) files() *workspace.Session {
	if o.win != nil {
		return o.win.save.loose
	}
	return o.loose
}

// restoring 是还原时排着的一个窗口。
type restoring struct {
	wsTarget
	loose   *workspace.Session // 空工作区里上次开着的文件
	cascade bool               // 命令行给的：错开前台窗口放
	instead []wsMiss           // 该开的是它们，都没开成才开的这个：提示一声（sayInstead）
}

// NewWindows 读 stateDir 里的 state.json（stateDir 为空就不保存）。窗口由 Restore、Open 开。
func NewWindows(stateDir string) *Windows {
	st := workspace.Default()
	if stateDir != "" {
		var err error
		if st, err = workspace.LoadState(stateDir); err != nil {
			log.Printf("读 %s: %v", workspace.StateFile, err)
		}
	}
	w := &Windows{store: workspace.NewStore(stateDir, st), lspHub: langclient.NewHub(&System.Env, st.Settings, stateDir)}
	w.shared = w.store.State().Shared
	return w
}

// Settings 是 state.json 里的设置（启动时建窗口之前先套上外观和语言）。
func (w *Windows) Settings() workspace.Settings { return w.shared.Settings }

// MonoFont 是上次启动挑出来的等宽字体（state.json 里记着的），没记过是空的。
func (w *Windows) MonoFont() string { return w.shared.MonoFont }

// SetMonoFont 记下这次挑出来的等宽字体，下次启动先用它（fonts.Remember）。
func (w *Windows) SetMonoFont(name string) {
	if w.shared.MonoFont == name {
		return
	}
	w.shared.MonoFont = name
	if a := w.Focused(); a != nil {
		a.MarkDirty()
	}
}

// state 是新开窗口的 State：存过的那份的拷贝，Shared 换成大家共用的。
func (w *Windows) state() workspace.State {
	st := w.store.State()
	st.Shared = w.shared
	return st
}

// Restore 是启动：state.json 里记着的窗口一个个开回来（打不开的跳过，同一个工作区只开一次），再开 ws（命令行或
// WORKBENCH_WORKSPACE 给的，已经开着就只叫到前面）；一个都没开成就开最近的工作区（都打不开是空工作区）。
// 上次开着的哪个没开成，开完说一声：不说的话只看得到少了一个窗口。
// ws 打不开时照样开别的（一个都没有就是最近的工作区或空工作区），开完报在前台窗口上：从访达、程序坞起来的
// 没有终端看日志，不能一个窗口都不开就退出。第一个窗口当场开，别的排队（next），都开完调 Restored。
func (w *Windows) Restore(ws string) {
	st := w.store.State()
	var todo []restoring
	has := func(p string) bool { return slices.ContainsFunc(todo, func(r restoring) bool { return r.path == p }) }
	loose := st.Loose
	for _, p := range st.Windows {
		if p == "" { // 空工作区：第几个空的对着第几份开着的文件
			r := restoring{}
			if len(loose) > 0 {
				r.loose, loose = loose[0], loose[1:]
			}
			todo = append(todo, r)
			continue
		}
		t, err := findWs(p)
		if err != nil {
			log.Printf("开回窗口 %s: %v", p, err)
			w.missed = append(w.missed, wsMiss{p, err})
			if l := w.shared.RecentWs; !slices.Contains(l, p) && len(l) < workspace.MaxRecentWs { // 清除过最近的工作区：留一处能再点它
				w.shared.RecentWs = append(slices.Clone(l), p)
			}
			continue
		}
		if !has(t.path) {
			todo = append(todo, restoring{wsTarget: t})
		}
	}
	if ws != "" {
		t, err := findWs(ws)
		switch {
		case err != nil:
			w.failed = &wsMiss{absPath(ws), err}
			w.missed = slices.DeleteFunc(w.missed, func(m wsMiss) bool { return m.path == w.failed.path }) // 只报一次
		case has(t.path):
			w.front = t
		default:
			todo = append(todo, restoring{wsTarget: t, cascade: true})
		}
	}
	if len(todo) == 0 {
		t, skipped := startWorkspace(&st)
		if len(w.missed) == 0 {
			w.missed = skipped[:min(len(skipped), 1)] // 上次用的就是最近的那个；再往前的不提
		}
		todo = append(todo, restoring{wsTarget: t, instead: w.missed})
		w.missed = nil
	}
	w.queue = todo
	w.next()
}

// Restoring 是还原的窗口还没开完（main 的 deliver 这期间攒着外面交进来的路径）。
func (w *Windows) Restoring() bool { return len(w.queue) > 0 }

// next 开队列里的下一个窗口，有 Later 时开一个就停下等它画完第一帧（Ready）；队列空了收尾：
// 命令行给的、本来就开着的叫到前面，打不开的报在前台窗口上，调 Restored。在退出（问着、要退了）就停着。
func (w *Windows) next() {
	w.due = false
	for len(w.queue) > 0 {
		if w.quitting != nil || w.ending {
			return
		}
		r := w.queue[0]
		w.queue = w.queue[1:]
		if r.path != "" && w.Find(r.path) != nil { // 这期间从别处开了
			continue
		}
		var from *App
		if r.cascade {
			from = w.Focused()
		}
		a := w.open(r.wsTarget, r.loose, from)
		a.Space().sayInstead(r.instead)
		if len(w.queue) > 0 && w.Later != nil {
			w.waiting = a
			return
		}
	}
	w.waiting = nil
	if o := w.Find(w.front.path); o != nil {
		w.Show(o)
		o.Space().showDir(w.front.dir)
	}
	if f := w.Focused(); f != nil {
		if w.failed != nil {
			f.Space().cantOpen(w.failed.path, w.failed.err)
		}
		f.Space().sayMissed(w.missed)
	}
	w.front, w.failed, w.missed = wsTarget{}, nil, nil
	if w.Restored != nil {
		w.Restored()
	}
}

// Ready 在窗口 a 画完第一帧时调（main 里接 OnReadyToShow，只来一次）：菜单栏等的是它（menuWaits），归它管的话要一跳去建，
// 不一定还有下一跳；还原时等的也是它，就隔 RestoreGap 开下一个。
func (w *Windows) Ready(a *App) {
	if a == nil {
		return
	}
	if w.release(a) && a.W.Update != nil && a.ownsMenu() {
		a.W.Update(func() {})
	}
	w.shown(a)
}

// hold 是窗口 a 刚建、还没画出第一帧：菜单栏等它画出来再建（menuWaits）。
func (w *Windows) hold(a *App) {
	if w.frames == nil {
		w.frames = map[*App]*time.Timer{}
	}
	w.frames[a] = nil
}

// held 是还在等窗口 a 的第一帧。
func (w *Windows) held(a *App) bool {
	_, ok := w.frames[a]
	return ok
}

// release 是不再等窗口 a 的第一帧（画出来了、等够了、关掉了），返回之前是不是等着。
func (w *Windows) release(a *App) bool {
	t, ok := w.frames[a]
	if t != nil {
		t.Stop()
	}
	delete(w.frames, a)
	return ok
}

// holdAtMost 约好最多再等 d：到点还没画出第一帧就不等了，跳一下去建菜单栏。mygo 说藏着的窗口也画第一帧，这是兜底：
// 应用到了前台、菜单栏不能一直空着。只约一次；画出来了、关掉了收掉（release）。
func (w *Windows) holdAtMost(a *App, d time.Duration) {
	if t, ok := w.frames[a]; !ok || t != nil || a.W.Update == nil {
		return
	}
	up := a.W.Update // 计时器上别读 a 的字段
	w.frames[a] = time.AfterFunc(d, func() { up(func() { w.release(a) }) })
}

// shown 是还原时等的窗口 a 画完第一帧了，或者没画完就关了：不再等它，隔 RestoreGap 开下一个。
func (w *Windows) shown(a *App) {
	if a != w.waiting {
		return
	}
	w.waiting = nil
	w.after()
}

// after 约 RestoreGap 之后开队列里的下一个（已经约了就不再约）。
func (w *Windows) after() {
	if len(w.queue) > 0 && !w.due && w.Later != nil {
		w.due = true
		w.Later(System.RestoreGap, w.next)
	}
}

// Open 在新窗口里打开工作区 ws（.code-workspace 或目录，"" 是空工作区），新窗口错开 from（为 nil 时是前台窗口）放。
// ws 已经开在哪个窗口里就把那个窗口叫到前面、在那里说一声，返回它；打不开的报在 from（或前台窗口）上，返回 nil。
// ws 是仓库里的一个子目录时打开整个仓库，文件树展开到它。
func (w *Windows) Open(ws string, from *App) *App {
	from = cmp.Or(from, w.Focused())
	if ws == "" {
		return w.open(wsTarget{}, nil, from)
	}
	ws = absPath(ws)
	if o := w.Find(ws); o != nil {
		w.Show(o)
		o.Say(i18n.Tf("已经开着工作区 %s", o.Ws.WsName()))
		o.W.Update(func() {})
		return o
	}
	t, err := findWs(ws)
	if err != nil {
		if from != nil {
			from.Space().cantOpen(ws, err)
		}
		return nil
	}
	if o := w.Find(t.path); o != nil { // 开着的仓库里的一个子目录
		w.Show(o)
		o.W.Update(func() { o.Space().showDir(t.dir) })
		return o
	}
	return w.open(t, nil, from)
}

// open 建工作区 t 的 App，占最小的空槽位，建窗口，再启动（终端、状态读取要等窗口建好）。
// loose 是空工作区里要重开的文件。
func (w *Windows) open(t wsTarget, loose *workspace.Session, from *App) *App {
	win := newWindow()
	win.Windows = w
	st := w.state()
	st.Loose = nil
	if loose != nil {
		st.Loose = []*workspace.Session{loose}
	}
	t.takeOver(&st)
	a := newApp(t.path, t.roots, st, win)
	a.W.StateDir = w.store.Dir()
	a.defaults()
	if w.Setup != nil {
		w.Setup(a)
	}
	a.W.Slot = 1
	for w.slotUsed(a.W.Slot) {
		a.W.Slot++
	}
	i, _ := slices.BinarySearchFunc(w.Apps, a.W.Slot, func(o *App, s int) int { return o.W.Slot - s })
	w.Apps = slices.Insert(w.Apps, i, a)
	w.hold(a)
	if w.NewWindow != nil {
		w.NewWindow(a, from)
	}
	w.focused = a
	a.Start()
	a.Space().showDir(t.dir)
	return a
}

func (w *Windows) slotUsed(slot int) bool {
	return slices.ContainsFunc(w.Apps, func(a *App) bool { return a.W.Slot == slot })
}

// StateKey 是窗口记位置和大小用的键：第一个槽位是 main（和单窗口时一样），往后是 main-2、main-3……
func (sp SpaceMod) StateKey() string {
	if sp.a.W.Slot <= 1 {
		return "main"
	}
	return "main-" + strconv.Itoa(sp.a.W.Slot)
}

// Title 是窗口的标题（窗口菜单、调度中心里看得到）：工作区名 — Grove，空工作区就是 Grove。
func (sp SpaceMod) Title() string {
	if sp.a.Ws.WsPath == "" {
		return "Grove"
	}
	return sp.a.Ws.WsName() + " — Grove"
}

// Find 是开着工作区 ws（绝对路径）的窗口，没有为 nil。写法不一样、磁盘上是同一个的也算（经符号链接的目录、大小写不同）：
// 同一个工作区开成两个窗口，会话各存各的，同一个文件也是两份缓冲区。
func (w *Windows) Find(ws string) *App {
	if ws == "" {
		return nil
	}
	for _, a := range w.Apps {
		if a.Ws.WsPath == ws {
			return a
		}
	}
	fi := wsInfo(ws)
	if fi == nil {
		return nil
	}
	for _, a := range w.Apps {
		if o := wsInfo(a.Ws.WsPath); o != nil && os.SameFile(fi, o) {
			return a
		}
	}
	return nil
}

// wsInfo 是工作区 ws 在磁盘上是哪一个（os.SameFile 比）：目录跟着符号链接走；工作区文件不跟——里面的相对路径从它所在的
// 目录算，别处一个指着它的链接是另一个工作区。空的、没有的是 nil。
func wsInfo(ws string) os.FileInfo {
	if ws == "" {
		return nil
	}
	if fi, err := os.Stat(ws); err != nil {
		return nil
	} else if fi.IsDir() {
		return fi
	}
	fi, err := os.Lstat(ws)
	if err != nil {
		return nil
	}
	return fi
}

// Focused 是前台的工作台窗口：最后到前台的那个，没有就是第一个；一个窗口都没有时是 nil。
func (w *Windows) Focused() *App {
	if w.focused != nil && slices.Contains(w.Apps, w.focused) {
		return w.focused
	}
	if len(w.Apps) > 0 {
		return w.Apps[0]
	}
	return nil
}

// of 是窗口 win 的 App；win 不是工作台窗口（设置、关于）或为 nil 时是 nil。
func (w *Windows) of(win *mygo.Window) *App {
	for _, a := range w.Apps {
		if win != nil && a.W.Win == win {
			return a
		}
	}
	return nil
}

// For 是窗口 win 的 App（菜单项的 Click 带着前台窗口）；win 不是工作台窗口（设置、关于在前面）或为 nil 时是前台的工作台窗口。
func (w *Windows) For(win *mygo.Window) *App { return cmp.Or(w.of(win), w.Focused()) }

// Route 打开外面交进来的路径（命令行、第二个实例、open -a、拖到 Dock；绝对路径。OnOpenFiles 分不出是哪一种，一起走这里）：
//   - 工作区文件开着就叫到前面，不然见 place；
//   - 目录见 routeDir：开着的工作区或仓库叫到前面，不然见 place；
//   - 文件进开着它的仓库的那个窗口（homeOf），都没有就进前台窗口；找不到的由前台窗口说一声。
//
// 拖进窗口里的（OnFileDrop）和"打开文件…"不走这里，都留在那个窗口：目录问要不要加进当前工作区（OpenArgs）。
func (w *Windows) Route(paths []string) {
	fs := make([]cli.File, len(paths))
	for i, p := range paths {
		fs[i].Path = p
	}
	w.route(fs, nil)
}

// Hand 打开终端里的 grove 命令交进来的（internal/cli）：分窗口同 Route，文件跳到写着的行列；--diff 开成一个比较标签；
// 什么都没带就把刚才用的窗口叫到前面。
func (w *Windows) Hand(req cli.Request) {
	wait, err := cli.Attach(req)
	if err != nil { // 那边已经 ⌃C 了：照开
		log.Printf("grove --wait: %v", err)
	}
	if !req.Diff || len(req.Files) != 2 {
		if len(req.Files) == 0 {
			w.Show(w.Focused())
		}
		w.route(req.Files, wait)
		return
	}
	left, right := req.Files[0].Path, req.Files[1].Path
	to := cmp.Or(w.homeOf(right), w.homeOf(left), w.Focused())
	if to == nil {
		wait.Drop()
		return
	}
	w.Show(to)
	to.W.Update(func() { to.Ed().waitFor(to.Tree().CompareFiles(left, right), wait) })
}

func (w *Windows) route(fs []cli.File, wait *cli.Waiter) {
	type part struct {
		to    *App
		files []cli.File
	}
	var parts []part // 一个窗口一次交齐；最后交进来的那个文件的窗口留在最前面
	for _, f := range fs {
		p := f.Path
		info, err := os.Stat(p)
		switch {
		case err == nil && !info.IsDir() && filepath.Ext(p) == ".code-workspace":
			w.place(absPath(p))
		case err == nil && info.IsDir():
			w.routeDir(filepath.Clean(p))
		default:
			to := w.Focused()
			if err == nil {
				to = cmp.Or(w.homeOf(p), to)
			}
			rest := []cli.File{f}
			if i := slices.IndexFunc(parts, func(f part) bool { return f.to == to }); i >= 0 {
				rest = append(parts[i].files, f)
				parts = slices.Delete(parts, i, i+1)
			}
			parts = append(parts, part{to, rest})
		}
	}
	for _, f := range parts {
		if f.to == nil {
			wait.Drop()
			continue
		}
		w.Show(f.to)
		f.to.W.Update(func() { f.to.Space().openFiles(f.files, wait) })
	}
}

// homeOf 是文件 p 该开在哪个窗口里：开着它所在仓库的那个，不然是已经开着这个文件的；都没有为 nil。同一个文件开在两个
// 窗口里是两份缓冲区，各改各的。几个窗口都有时要仓库最靠里的，一样的先要前台的。
func (w *Windows) homeOf(p string) *App {
	var home *App
	deepest := 0
	for _, a := range w.byFront() {
		if r, rel := a.MD().linkRepo(p); r != nil && rel != "" {
			if n := len(cmp.Or(files.RealPath(r.Root), r.Root)); n > deepest {
				home, deepest = a, n
			}
		}
	}
	if home != nil {
		return home
	}
	for _, a := range w.byFront() {
		if slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return d.IsFile() && d.Abs == p }) {
			return a
		}
	}
	return nil
}

// byFront 是开着的窗口，前台的排在最前。
func (w *Windows) byFront() []*App {
	f := w.Focused()
	if f == nil {
		return nil
	}
	return append([]*App{f}, slices.DeleteFunc(slices.Clone(w.Apps), func(a *App) bool { return a == f })...)
}

// routeDir 打开外面交进来的目录 p：
//  1. 它就是哪个窗口的工作区：叫到前面（Open）；
//  2. 它（或它的 git 根）是哪个开着的窗口里的仓库：叫到前面、跳到那个仓库（同一个仓库不开第二个窗口），
//     是仓库里的一个子目录时在文件树里选中它；
//  3. 别的见 place。
func (w *Windows) routeDir(p string) {
	p = absPath(p)
	if w.Find(p) != nil {
		w.Open(p, nil)
		return
	}
	roots := []string{p}
	// 它所在仓库的根要跑一次 git 才知道，只有哪个窗口开着仓库时才对得上：都没开着（第一次用、只有空工作区时
	// `open -a Grove 目录`）就不跑。那一次 git 在主线程上，正好排在窗口显示出来之前。
	if slices.ContainsFunc(w.Apps, func(a *App) bool { return len(a.Ws.Repos) > 0 }) {
		if root, err := git.Toplevel(p); err == nil && root != p {
			roots = append(roots, root)
		}
	}
	for _, a := range w.byFront() {
		for _, root := range roots {
			if r, rel := a.MD().linkRepo(root); r != nil && rel == "" {
				w.Show(a)
				a.W.Update(func() {
					a.JumpRepo(slices.Index(a.Ws.Repos, r))
					a.Space().showDir(p)
				})
				return
			}
		}
	}
	w.place(p)
}

// place 给外面交进来的工作区 p（工作区文件或目录）找个窗口：前台窗口是空工作区就在它里面开（一起交进来几个时只有第一个），
// 不然开新窗口；开着的叫到前面（Open）。
func (w *Windows) place(p string) {
	t := w.Focused()
	if t == nil || t.Ws.WsPath != "" || w.Find(p) != nil {
		w.Open(p, nil)
		return
	}
	w.Show(t)
	t.W.Update(func() { // Update 是排队的：一起交进来几个时，轮到这个，前一个可能已经开在这里、或正在问没保存的文件
		switch {
		case t.Ws.WsPath != "":
			w.Route([]string{p})
		case t.Ws.Quit.Leave != nil:
			w.Open(p, t)
		default:
			t.Space().OpenWorkspace(p)
		}
	})
}

// Focus 在窗口 a 到前台时调（OnFocus）：菜单栏归它管了，不是它最后建的下一跳就换成它的（menuStale）。
func (w *Windows) Focus(a *App) { w.focused = a }

// Show 把窗口 a 叫到前面。
func (w *Windows) Show(a *App) {
	w.focused = a
	if a.W.Win != nil && !a.W.Win.IsDestroyed() {
		mygo.App.Focus()
		a.W.Win.Show()
		a.W.Win.Focus()
	}
}

// list 是存进 state.json 的 windows 和 loose：退出时冻结的，或者现在开着的（按槽位）。只有一个窗口、开的是最近的工作区
// （或空工作区、里面没开着文件）时不记——下次启动本来就开最近的，和以前的文件一样。
func (w *Windows) list(recent []string) (ws []string, loose []*workspace.Session) {
	open := w.keep
	if open == nil {
		open = w.windows()
	}
	files := false // 有哪个空工作区开着文件
	for _, o := range open {
		ws = append(ws, o.ws)
		if o.ws == "" {
			f := o.files()
			files = files || f != nil
			loose = append(loose, cmp.Or(f, workspace.NoFiles()))
		}
	}
	if !files {
		loose = nil
	}
	if len(ws) == 1 && (ws[0] == "" && !files || len(recent) > 0 && ws[0] == recent[0]) {
		return nil, nil
	}
	return ws, loose
}

// windows 是开着的窗口（按槽位），还原时后面再跟着还没开的（按 state.json 的顺序）：还原到一半退出，下次照样都回来。
func (w *Windows) windows() []openWin {
	l := make([]openWin, 0, len(w.Apps)+len(w.queue))
	for _, a := range w.Apps {
		l = append(l, openWin{ws: a.Ws.WsPath, win: a.W})
	}
	for _, r := range w.queue {
		if r.path == "" || !slices.ContainsFunc(l, func(o openWin) bool { return o.ws == r.path }) {
			l = append(l, openWin{ws: r.path, loose: r.loose})
		}
	}
	return l
}

// freeze 记下现在开着的窗口（退出、关最后一个窗口时；还原时连同还没开的），之后一个个关掉也照这个存。
func (w *Windows) freeze() {
	if w.keep == nil {
		w.keep = w.windows()
	}
}

// Closed 在窗口 a 关掉之后调（OnClosed）：记下终端在哪、存会话、关掉终端和文件监听，让出槽位，
// 把关掉的窗口占的内存还给系统。关的是最后一个窗口就退出（下次启动开回它）；退出时一个个问的，接着问下一个。
// 还原中（还有没开的）关掉的不算最后一个：队列照走，不退出，下次启动不开回它。
func (w *Windows) Closed(a *App) {
	i := slices.Index(w.Apps, a)
	if i < 0 {
		return
	}
	restoring := w.Restoring()
	if len(w.Apps) == 1 && !restoring || w.quitting != nil || w.ending {
		w.freeze()
	}
	w.Apps = slices.Delete(w.Apps, i, i+1)
	if w.focused == a {
		w.focused = nil
	}
	a.Term().SaveTermHist()
	a.Ed().hotLeave(w.quitting != nil || w.ending || len(w.Apps) == 0 || a.Ws.WsPath != "")
	a.Flush()
	a.Close()
	if a.W.Rend != nil { // 渲染器跟着窗口走（换工作区的 Close 不关它）
		a.W.Rend.Close()
		a.W.Rend = nil
	}
	debug.FreeOSMemory()
	w.release(a)
	w.shown(a) // 没画完第一帧就关了：不等它
	switch {
	case w.quitting == a:
		w.quitting = nil
		if !w.ask() {
			w.ending = true
			a.LSP().StopShared()
			w.Quit()
		}
	case w.quitting == nil && len(w.Apps) == 0 && !w.ending && !restoring:
		w.ending = true
		a.LSP().StopShared()
		w.Quit()
	case w.ending && len(w.Apps) == 0: // 退出时一个个关窗口，关到最后一个
		a.LSP().StopShared()
	}
}

// CanClose 在窗口 a 要关时调（OnClose）：没什么要问的、或已经问完了就让它关；否则拦下来先问（RequestLeave("")）。
// 退出时关到它才发现有要问的（刚改的），就接着一个个问。
func (w *Windows) CanClose(a *App) bool {
	if a.Ws.Quit.Force || !a.Space().mustAsk(w.ending) {
		return true
	}
	if w.ending {
		w.ending, w.quitting = false, a
	}
	a.W.Update(func() { a.Space().RequestLeave("") })
	return false
}

// RequestQuit 在要退出时调（OnBeforeQuit）：没有要问的窗口就放行（true）；有就拦下来，从第一个要问的窗口问起。
func (w *Windows) RequestQuit() bool {
	if w.ending {
		return true
	}
	if w.quitting != nil { // 已经在问了：把它叫到前面
		w.Show(w.quitting)
		return false
	}
	w.freeze()
	if !w.ask() {
		w.ending = true
		return true
	}
	return false
}

// ask 问下一个要问的窗口；没有了返回 false。
func (w *Windows) ask() bool {
	for _, a := range w.Apps {
		if a.Space().mustAsk(true) {
			w.quitting = a
			w.Show(a)
			a.W.Update(func() { a.Space().RequestLeave("") })
			return true
		}
	}
	return false
}

// leaveDropped 在退出没走完就放弃时调（取消、文件存不上、中断后留下了锁文件、换成了另一个工作区）：退出时一个个问的就停在这里，
// 已经关掉的窗口不再开回来，state.json 的 windows 按还开着的记。还原到一半时取消退出就当没按过 ⌘Q：
// 还没开的接着开（不然它们只在 windows 里、下次启动才回来，这次要自己一个个再开）。
func (sp SpaceMod) leaveDropped() {
	if w := sp.a.W.Windows; w != nil && w.quitting == sp.a {
		w.quitting, w.keep = nil, nil
		sp.a.Flush()
		if w.waiting == nil {
			w.after()
		}
	}
}

// mustAsk 是关窗口（quitting：整个应用退出）前要不要问：有留不住的没保存的文件，或有 git 写命令在跑。
func (sp SpaceMod) mustAsk(quitting bool) bool {
	return len(sp.a.Ed().hotKeep(quitting || sp.staysUnsaved(true))) > 0 || len(sp.a.Ops().WritesRunning()) > 0
}

// staysUnsaved 是这个工作区里没保存的改动离开以后还回得来（closing：关窗口，不是换工作区）：有工作区的再打开它就在；
// 空工作区的只有连窗口一起记下来（退出、关最后一个窗口）才回得来，几个窗口里关掉一个、换成别的工作区，都没有地方再打开它。
func (sp SpaceMod) staysUnsaved(closing bool) bool {
	if sp.a.Ws.WsPath != "" {
		return true
	}
	w := sp.a.W.Windows
	return closing && (w == nil || w.quitting != nil || w.ending || len(w.Apps) == 1 && !w.Restoring())
}

// sharedLSPHub 是所有窗口共用的语言服务器那一套（窗口注册表上的）；没有注册表（测试、New 之后还没进 Windows）时为 nil。
func (sp SpaceMod) sharedLSPHub() *langclient.Hub {
	if w := sp.a.W.Windows; w != nil {
		return w.lspHub
	}
	return nil
}

// flushPeers 让别的窗口排着没存的会话先存上（没有注册表时不做）。
func (sp SpaceMod) flushPeers() {
	if w := sp.a.W.Windows; w != nil {
		for _, o := range w.Apps {
			if o.W.save.queued {
				o.Flush()
			}
		}
	}
}

// peers 是所有开着的窗口（没有注册表时只有自己）。
func (sp SpaceMod) peers() []*App {
	if sp.a.W.Windows == nil {
		return []*App{sp.a}
	}
	return sp.a.W.Windows.Apps
}

// target 是菜单项该交给的 App：Click 带来的窗口是哪个工作台窗口就是哪个，否则是前台的工作台窗口（a 建的菜单）。
func (sp SpaceMod) target(win *mygo.Window) *App {
	if sp.a.W.Windows == nil {
		return sp.a
	}
	return cmp.Or(sp.a.W.Windows.For(win), sp.a)
}

// aside 是 win 开着、但不是工作台窗口：设置、关于。
func (sp SpaceMod) aside(win *mygo.Window) bool {
	return win != nil && sp.a.W.Windows != nil && sp.a.W.Windows.of(win) == nil
}

// NewWindow 开一个空工作区的新窗口（⇧⌘N）。
func (sp SpaceMod) NewWindow() {
	if sp.a.W.Windows != nil {
		sp.a.W.Windows.Open("", sp.a)
	}
}

// openNewWindow 在新窗口里打开工作区 p（已经开着就叫到前面）；没有注册表（测试）时在这个窗口里换。
func (sp SpaceMod) openNewWindow(p string) {
	if sp.a.W.Windows == nil {
		sp.OpenWorkspace(p)
		return
	}
	sp.a.W.Windows.Open(p, sp.a)
}
