// Grove（以前叫 Workbench）是一个"多仓库工作台"：左边侧栏（文件 / 搜索 / Git），中间标签页里的
// 编辑器和 Diff，右边提交历史，下面每个仓库一个终端和操作输出。读仓库状态都是只读的
// git 命令；会改仓库的操作（暂存、提交、切分支、拉取推送……）和保存文件只在用户明确
// 点了按钮、菜单或按了快捷键后才做。
//
// 一个窗口一个工作区，可以同时开几个窗口（app.Windows）。启动时开回上次退出时开着的窗口（一个画完第一帧再开下一个），没有就开最近的工作区
// （第一次用、或最近的都打不开了是空工作区：主区列着几种打开的办法和最近的工作区）；环境变量 WORKBENCH_WORKSPACE
// 或第一个命令行参数（.code-workspace 或目录）再开一个（已经开着就叫到前面）。开着时用 ⌘O 或菜单换，⇧⌘N 新窗口。
//
// 只开一个实例：`Grove 目录|文件` 再启动时把路径交给开着的那个（mygo 的单实例锁），
// `open -a Grove 路径` 和拖到 Dock 图标上的经 OnOpenFiles 来（分不出是哪种，一起走 app.Windows.Route）：
// 工作区文件和目录开着的叫到前面、前台是空工作区就在它里面开、不然开新窗口；
// 文件进开着它仓库的窗口，都没有就进前台的。拖进窗口里的（OnFileDrop）照旧走 OpenArgs，目录问要不要加进当前工作区。
// 崩溃（任何 goroutine 里没接住的 panic）和后台出的错写进 ~/Library/Logs/Grove/（internal/crash）。
//
// `Grove termd <套接字> [日志]` 是终端后台进程（internal/termd）：设置里开了"关掉窗口后终端继续在后台运行"时
// 应用带这个参数再起一个自己，main 第一行就分出去，不开窗口、不抢单实例锁。
//
// `Grove askpass <提示>` 是 git / ssh 要凭据时调的 helper（internal/askpass）：同样第一行就分出去，
// 把提示经 unix 套接字交给开着的应用弹框，回答写到 stdout。Windows 上 git / ssh 直接调 `Grove.exe <提示>`，
// 靠环境里的 WORKBENCH_ASKPASS_SOCK 认出来（askpass.HelperArgs）。
//
// `Grove cli <参数…>` 是终端里的 grove 命令（internal/cli、cli.go）：认完参数交给开着的那个，没开着就启动。
package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/cli"
	"github.com/lemoeade/grove/internal/crash"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/termd"
	"github.com/lemoeade/grove/internal/ui"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

func main() {
	app.Launched = time.Now() // 启动计时（日志里的“就绪”行）
	if len(os.Args) > 1 && os.Args[1] == "termd" {
		os.Exit(termd.Main(os.Args[2:]))
	}
	if args, ok := askpass.HelperArgs(os.Args[1:]); ok {
		os.Exit(askpass.Main(args))
	}
	if len(os.Args) > 1 && os.Args[1] == "cli" {
		os.Exit(cliMain(os.Args[2:]))
	}
	if len(os.Args) == 3 && os.Args[1] == cliSend {
		os.Exit(sendMain(os.Args[2]))
	}
	log.SetFlags(log.Ldate | log.Ltime)
	// 堆比活着的多出一半就收（Go 默认是多出一倍）：忙的时候 Go 堆的峰值少三成左右，画一帧、搜索的用时量不出差别。
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	if v := mygo.App.Version(); v != "" { // mygo build 从 mygo.json 链接进来的；go run 时没有，是 "dev"
		version.App = v
	}
	args := os.Args[1:]
	wsPath := "" // 空：最近的工作区（app.New）
	if p := os.Getenv("WORKBENCH_WORKSPACE"); p != "" {
		wsPath = p
	}
	if len(args) > 0 && filepath.Ext(args[0]) == ".code-workspace" {
		wsPath, args = args[0], args[1:]
	}

	// 单实例：已经开着一个就把参数交给它，自己退出。用另一份 state.json（WORKBENCH_STATE，量内存、手测）时不排队，
	// 好和平时开着的那个同时跑；WORKBENCH_SINGLE=1 时照样排队（测单实例本身）。
	if os.Getenv("WORKBENCH_STATE") == "" || os.Getenv("WORKBENCH_SINGLE") != "" {
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
	}

	logDir, lastCrash := setupLog()

	// state.json、updater.json 和窗口位置（window-state.json）的目录：平时是 PathUserData；WORKBENCH_STATE 换一个
	// （量内存、手测时不动平时的，updater.json 和窗口位置也不动）。要在 setupUpdates 和第一个窗口之前设好。
	stateDir := os.Getenv("WORKBENCH_STATE")
	if stateDir != "" {
		mygo.App.SetPath(mygo.PathUserData, stateDir)
	} else {
		stateDir, _ = mygo.App.Path(mygo.PathUserData)
	}
	if stateDir != "" {
		mygo.App.SetWindowStateStore(app.WindowStates(stateDir))
	}
	// Markdown 预览画 Mermaid 图和公式的渲染页（internal/render）从 wbrender:// 来：协议要在建窗口之前注册。
	if err := render.Register(); err != nil {
		log.Printf("渲染页协议: %v", err)
	}
	// 调试：WORKBENCH_RESTORE_GAP=600ms 改还原时两个窗口之间隔多久（默认 2.5s；量启动峰值、手测还原中 ⌘Q 用）。
	if d, err := time.ParseDuration(os.Getenv("WORKBENCH_RESTORE_GAP")); err == nil {
		app.System.RestoreGap = d
	}

	in := newInbox(wsPath)
	mygo.App.OnOpenFiles(func(paths []string) { in.deliver(paths, "") }) // 一次拖几个的一起来
	mygo.App.OnSecondInstance(func(args []string, wd string) {
		if req, ok := cli.FromArgs(args); ok {
			in.hand(req)
			return
		}
		in.deliver(app.Args(args), wd)
	})

	setupUpdates()

	// 设置里没选过语言（新装的）是英文；老版本的 state.json 读的时候补上了 "zh"，照旧中文
	i18n.Default("en")
	i18n.Set("")
	mygo.App.SetLanguages(i18n.Locale()) // 界面语言不跟系统走，由设置里的"语言"定（读完设置后 OnSettings 再设一次）
	mygo.App.WhenReady(func() {
		// 自带 Nerd Font 由 fonts.Pick() 按需加载（系统已装 Nerd Font 时省去约 20 MB 启动内存）
		wins := app.NewWindows(stateDir)
		in.wins = wins
		// 等宽字体先用上次挑的（state.json 里记着）：挑一次要列系统的字体家族，几十毫秒，正好在第一个窗口之前。
		// 窗口出来以后在后台核对，变了（装了、删了字体）就记下新的、每个窗口重画。
		fonts.Remember(wins.MonoFont(), func(name string) {
			mygo.RunOnMain(func() {
				wins.SetMonoFont(name)
				ui.ChangedAll()
			})
		})
		plain := os.Getenv("WORKBENCH_PLAIN") != ""

		aux := &auxWindows{}

		// 外观和语言：启动时和设置窗口改了之后套上。
		onSettings := func(s *workspace.Settings) {
			mygo.Theme.SetSource(themeSource(s.Theme))
			mygo.App.SetLanguages(i18n.Locale())
			aux.retitle()
			ui.ChangedAll() // 缩放、外观、别处改的值（⌘=、设置文档、导入）：每个窗口都跟上
		}
		// 自动更新的偏好、上次检查、找到的新版本变了（检查完、在更新窗口里答了）：设置窗口的“更新”页跟上。
		updater.OnChange(ui.ChangedAll)

		// 最近的工作区由 Grove 自己的程序坞菜单列（app.DockMenu），不再记进系统的"最近使用"：以前记的工作区文件
		// 会在程序坞菜单里再出现一遍，清掉。用另一份 state.json 时（量内存、手测）不动。
		if os.Getenv("WORKBENCH_STATE") == "" {
			mygo.App.ClearRecentDocuments()
		}

		// 每个新的 App：跟着进程走的回调和日志目录。
		wins.Setup = func(a *app.App) {
			a.W.HasMenu = true
			a.W.Main.LogDir, a.W.Main.LastCrash = logDir, lastCrash
			a.W.Main.OnSettings = onSettings
			a.W.Main.OpenSettings = func() { aux.showSettings(a) }
			a.W.Main.OpenAbout = func() { aux.showAbout(a) }
			a.W.Main.MenuLook = ui.MenuLook
		}
		// 每个工作台窗口：位置按槽位记（StateKey）；新开的（不是启动时开回来的）错开 from 24 pt、一样大。
		wins.NewWindow = func(a, from *app.App) { newWindow(wins, aux, a, from, plain) }
		wins.Quit = func() {
			aux.closeOf(nil)
			app.System.AskpassClose()
			mygo.App.Quit()
		}
		// 还原时开下一个窗口的计时器：到点回主线程（计时器上别读 App 的字段）。
		wins.Later = func(d time.Duration, fn func()) {
			time.AfterFunc(d, func() { mygo.RunOnMain(fn) })
		}
		// 还原的窗口都开完了：这期间外面交进来的（启动前 OnOpenFiles 来的、命令行参数、第二个实例）一次派出去。
		wins.Restored = in.flush
		// ⌘Q、程序坞的退出：有没保存的文件、在跑的 git 写命令的窗口一个个问完再退（app.Windows.RequestQuit）。
		// 不注册 OnWindowAllClosed：关最后一个工作台窗口时 Windows.Closed 自己退出。
		mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
			if !wins.RequestQuit() {
				e.PreventDefault()
			}
		})

		// 外观和语言在建窗口之前套上（不闪一下默认外观）。
		s := wins.Settings()
		i18n.Set(s.Lang)
		onSettings(&s)
		wins.Restore(wsPath) // 打不开的报在窗口上，不退出
		a := wins.Apps[0]    // 调试开关和启动提示只管第一个窗口

		a.W.Update(func() { a.Space().Greet(version.App) }) // 换了版本报版本号，上次崩了说一声
		debugSecond(wins, a)
		if req, ok := cli.FromArgs(args); ok {
			in.hand(req)
		} else if len(args) > 0 { // 命令行参数（-psn_… 之类的开关不算）
			wd, _ := os.Getwd()
			in.deliver(app.Args(args), wd)
		}
		debugStart(a)
	})
	err := mygo.App.Run()
	app.System.AskpassClose()
	if err != nil {
		log.Fatal(err)
	}
}

// setupLog 把日志接到日志目录里的文件（和 stderr）；返回日志目录（用不了为 ""）和上次崩溃的日志（没有为 ""）。
// WORKBENCH_LOGS=<目录> 换个地方（测崩溃日志时不动平时的）。
func setupLog() (dir, lastCrash string) {
	if d := os.Getenv("WORKBENCH_LOGS"); d != "" {
		mygo.App.SetPath(mygo.PathLogs, d)
	}
	dir, err := mygo.App.Path(mygo.PathLogs)
	if err == nil {
		var w io.Writer
		if lastCrash, w, err = crash.Setup(dir, version.String()); err == nil {
			log.SetOutput(io.MultiWriter(os.Stderr, w))
		}
	}
	if err != nil {
		log.Printf("日志目录 %s: %v", dir, err)
		return "", lastCrash
	}
	app.System.TermdLog = filepath.Join(dir, "termd.log")
	return dir, lastCrash
}

// inbox 收外面交进来的路径（命令行、第二个实例、open -a、拖到 Dock）：窗口好之前、还原的窗口没开完时来的先攒着。
// AppKit 可能把启动参数也当文件再交一遍给 OnOpenFiles，2 秒内同一个路径只开一次。
type inbox struct {
	wins    *app.Windows // 窗口好了才有
	pending []string
	asks    []cli.Request // grove 命令交进来的
	seen    map[string]time.Time
}

// newInbox 建一个 inbox；wsPath 是启动时自己开的工作区文件，AppKit 再交一遍时别再说"已经开着"。
func newInbox(wsPath string) *inbox {
	in := &inbox{seen: map[string]time.Time{}}
	if wsPath != "" {
		if abs, err := filepath.Abs(wsPath); err == nil {
			in.seen[abs] = time.Now()
		}
	}
	return in
}

// deliver 派出 paths（相对的从目录 wd 算起），或者先攒着。
func (in *inbox) deliver(paths []string, wd string) {
	var fresh []string
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(wd, p)
		}
		p = filepath.Clean(p)
		if time.Since(in.seen[p]) < 2*time.Second {
			continue
		}
		in.seen[p] = time.Now()
		log.Printf("打开 %s", p)
		fresh = append(fresh, p)
	}
	if in.early() {
		in.pending = append(in.pending, fresh...)
		return
	}
	if len(fresh) == 0 && len(paths) == 0 {
		in.wins.Show(in.wins.Focused()) // 不带参数再启动一次：叫回刚才用的那个窗口
		return
	}
	in.wins.Route(fresh)
}

// early 是窗口还没好、还原的没开完：先攒着。
func (in *inbox) early() bool {
	return in.wins == nil || len(in.wins.Apps) == 0 || in.wins.Restoring()
}

// hand 派出 grove 命令交进来的，或者先攒着。
func (in *inbox) hand(req cli.Request) {
	if in.early() {
		in.asks = append(in.asks, req)
		return
	}
	in.wins.Hand(req)
}

// flush 把攒着的一次派出去。
func (in *inbox) flush() {
	asks := in.asks
	in.asks = nil
	for _, r := range asks {
		in.wins.Hand(r)
	}
	if len(in.pending) > 0 {
		paths := in.pending
		in.pending = nil
		in.wins.Route(paths)
	}
}

// setupUpdates 接上自动更新：mygo 的 updater 插件（原生 UI 画的更新窗口），更新从 GitHub Releases 来、按 mygo.json 的
// updates.publicKey 验签（docs/release.md）。go run 和开发构建不带更新：插件不在后台检查，手动检查时窗口里说明。
// 用另一份 state.json 时（WORKBENCH_STATE：量内存、手测）不在后台检查——更新窗口会抢前台；菜单里手动检查照旧。
func setupUpdates() {
	// 打包应用已有 bundle 图标，updater 在 Icon 为 nil 时会自动加载，省去每次启动同步绘制+PNG 编码
	mygo.Use(updater.New(updater.Options{
		DisableAutomaticChecks: os.Getenv("WORKBENCH_STATE") != "",
	}))
	app.System.Updates = &app.UpdateHooks{
		Enabled:         mygo.Updater.Enabled,
		Check:           updater.CheckForUpdates,
		AutoCheck:       updater.AutomaticChecks,
		SetAutoCheck:    updater.SetAutomaticChecks,
		AutoDownload:    updater.AutomaticDownloads,
		SetAutoDownload: updater.SetAutomaticDownloads,
		LastCheck:       updater.LastCheck,
		Available:       updater.AvailableVersion,
	}
}
