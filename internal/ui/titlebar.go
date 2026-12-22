package ui

import (
	"log"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// titleBar 占着窗口按钮那一行（整行可拖）：
//
//	左：侧栏开关、工作区菜单、‹ ›、面包屑（组和组之间 8 pt）
//	中：快速打开（⌘P）
//	右：最后碰过的仓库（GitRepo）的分支胶囊、抓取 / 拉取 / 推送、⋯ Git 操作，右栏和底栏开关
//
// 左右两组都 Grow(1)（基准宽 0），所以中间的按钮正好居中。行高固定 barHeight，红绿灯（TrafficLights）
// 和图标的中心都在 barHeight/2；字的墨迹比图标低半点，标题栏上的字都加 textNudge 往上挪回来。
func titleBar(a *app.App, mn *ctxMenus) {
	tb := &titleItems{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), hist: a.Hist(), ops: a.Ops(), tree: a.Tree(), menus: mn}
	c := wui.Current()
	bar := c.TitleBar()
	wui.Watch(bar.Get, func(b, _ wui.TitleBar) { // 红绿灯占的位置（启动、全屏时变）记一笔，对齐用
		log.Printf("标题栏：窗口按钮 %+v，行高 %v，红绿灯放在 %+v", b, barHeight, TrafficLights)
	})
	wui.Row().Style(style.Height(barHeight), style.Gap(10), style.Align(style.Center), style.NoShrink(true), style.Dynamic(func() style.Attr {
		b := bar.Get()
		return style.Padding(0, b.Right+8, 0, b.Left+8)
	})).DragWindow().Children(func() {
		wui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			toggleButton(iconSidebar, app.Tip(i18n.T("侧栏"), "view.sidebar"), func() bool { return a.W.Lay.Sidebar }, func() { a.Exec("view.sidebar") })
			tb.wsButton()
			// ‹ › 挨着，看着是一对
			wui.Row().Style(style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ed := a.Ed()
				toolButton(iconChevronLeft, app.Tip(i18n.T("后退"), "nav.back"), func() bool { return !ed.CanBack() }, ed.Back)
				toolButton(iconChevronRight, app.Tip(i18n.T("前进"), "nav.forward"), func() bool { return !ed.CanForward() }, ed.Forward)
			})
			tb.breadcrumb()
		})
		tb.quickOpen()
		wui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2), style.Align(style.Center), style.Justify(style.End)).Children(func() {
			remake(a.Ws.GitRepo, func(r *app.Repo) {
				if r != nil {
					tb.repoControls(r)
					divider()
				}
			})
			toggleButton(iconRightbar, app.Tip(i18n.T("右栏（历史）"), "view.right"), func() bool { return a.W.Lay.RightBar }, func() { a.Exec("view.right") })
			toggleButton(iconBottombar, app.Tip(i18n.T("底栏（终端 / 输出）"), "view.bottom"), func() bool { return a.W.Lay.BottomBar }, func() { a.Exec("view.bottom") })
		})
	})
}

// titleItems 是标题栏上的几样：工作区、面包屑、快速打开、最后碰过的仓库的分支和同步。
type titleItems struct {
	win   *app.Window
	wsp   *app.Workspace
	app   execActs
	ed    app.EdMod
	hist  app.HistMod
	ops   app.OpsMod
	tree  app.TreeMod
	menus *ctxMenus
}

// wsButton 是工作区名（空工作区写"没有打开的工作区"），点开是工作区菜单。
func (tb *titleItems) wsButton() {
	name := read(func() string {
		if tb.wsp.WsPath == "" {
			return i18n.T("没有打开的工作区")
		}
		return tb.wsp.WsName()
	})
	label := func() string {
		if n := name.Get(); tb.wsp.WsPath != "" {
			return i18n.Tf("工作区 %s", n)
		}
		return name.Get()
	}
	b := wui.ButtonBase().Label(label).Tooltip(read(func() string { return tb.wsp.WsPath })).Style(style.Gap(4), style.Align(style.Center), style.Padding(3, 6), style.Radius(ctlRadius),
		style.Cursor(style.CursorPointer), style.MinWidth(0), style.MaxWidth(200), style.NoShrink(true), // 面包屑先缩
		style.Hover(style.Background(toolFill(theme(), 0.06))))
	b.Children(func() {
		wui.Icon(iconLayers).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted))
		wui.Text(name).Style(style.FontSize(bodyFont), style.FontWeight(600), oneLine(), style.Margin(0, 0, textNudge, 0))
		wui.Icon(iconChevron).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted))
	})
	menuButton(b, func(m menu) { tb.menus.wsMenu(m) })
}

// breadcrumb 是当前标签的位置：仓库 › 目录 › 文件 › 光标所在的函数 / 类 / 标题，目录太深时中间收成"…"，位置不够时见 crumbFit。
// 仓库和目录段点开是那个目录的菜单（在文件树里显示、子目录、文件），文件段点了在文件树里显示它，符号段点了是“跳到符号”。
// 每段的文字带标签"位置 仓库/路径"，免得测试按文字找文件树里同名的行时找到这里。仓库外的文件只显示路径。
func (tb *titleItems) breadcrumb() {
	// 这一行 Grow(1)，宽度就是左边那组剩下的位置、和内容无关，所以按它收不会来回变。ClipX 兜底：算差了也不画到快速打开上。
	row := wui.Row().Style(style.Gap(1), style.Align(style.Center), style.MinWidth(0), style.Grow(1), style.Basis(0), style.Overflow(style.ClipX))
	size := row.Size()
	at := read(func() crumbAt { return tb.crumbOf() })
	type key struct {
		at  crumbAt
		fit crumbLayout
	}
	row.Children(func() {
		wui.DynamicOn(func() key {
			k := key{at: at.Get()}
			if k.at.repo != nil && k.at.rel != "" {
				dirs, file := k.at.parts()
				k.fit = crumbFit(size.Get().Width, k.at.repo.Name, dirs, file, k.at.syms != nil)
			}
			return k
		}, func(k key) {
			if k.at != (crumbAt{}) {
				tb.crumbs(k.at, k.fit)
			}
		})
	})
}

// crumbDirs 是面包屑最多显示几层目录：第一层和最后几层，中间的收成"…"。
const crumbDirs = 2

// 面包屑各段最宽、挤的时候最窄多少（DIP）。
const (
	crumbRepoMax, crumbDirMax, crumbFileMax = 220, 160, 260
	crumbRepoMin, crumbDirMin, crumbFileMin = 60, 40, 80
	crumbSymMax, crumbSymMin                = 260, 80 // 符号段，连前面的分隔符
)

// crumbLayout 是面包屑这一帧怎么摆：目录 dirs[lo:hi] 收成一个"…"，仓库段和文件段最宽多少；sym 是给符号段的宽度，
// 0 为没有它。
type crumbLayout struct {
	lo, hi                int
	repoMax, fileMax, sym float32
}

// crumbFit 算面包屑这一帧怎么摆。目录多于 crumbDirs 层时中间的收起来。位置不够时一步步让：
// 先缩目录段（一行里只有它们 Shrink），按每段缩到 crumbDirMin 算还放不下，就把目录全收进"…"
// （仓库 › … › 文件）；再不够缩文件段，文件段到 crumbFileMin 了才缩仓库段。
// 符号段（withSym：这个文件有大纲）拿别的段都不缩时剩下的；剩不到 crumbSymMin，目录也先全收进"…"给它让，还不到就不要它。
// 只看别的段，不看现在是哪个符号：光标走过一个个函数时前面的不跟着动。
// avail 是这一行能用的宽度，0 为还不知道（只收中间的目录）。
func crumbFit(avail float32, repo string, dirs []string, file string, withSym bool) crumbLayout {
	l := crumbLayout{repoMax: crumbRepoMax, fileMax: crumbFileMax}
	if n := len(dirs) - crumbDirs; n > 0 {
		l.lo, l.hi = 1, n+1
	}
	if avail <= 0 {
		return l
	}
	w := func(s string) float32 { return wui.ShapeText(s, style.FontSize(noteFont), 0).Width + 8 } // 左右各 4 的内边距
	sep := w("›") - 8 + 2                                                                          // 分隔符和它两边各 1 的间隔
	more := sep + w("…")
	room := avail - 14 - sep // 文件段前面的类型图标（彩色的 14，连边距和间隔）和分隔符
	repoW, fileW := min(w(repo), crumbRepoMax), min(w(file), crumbFileMax)
	var dirsW, dirsFull float32 // 都缩到最窄、都不缩
	if l.hi > l.lo {
		dirsW, dirsFull = more, more
	}
	for i, d := range dirs {
		if i < l.lo || i >= l.hi {
			dirsW += sep + min(w(d), crumbDirMin)
			dirsFull += sep + min(w(d), crumbDirMax)
		}
	}
	if left := room - 2 - repoW - dirsFull - fileW; withSym && left >= crumbSymMin {
		l.sym = min(left, crumbSymMax)
		return l
	}
	packed := room - 2 - repoW - fileW // 目录全收起来以后剩下的
	if len(dirs) > 0 {
		packed -= more
	}
	if withSym && packed >= crumbSymMin {
		l.lo, l.hi, l.sym = 0, len(dirs), min(packed, crumbSymMax)
		return l
	}
	if repoW+dirsW+fileW <= room {
		return l
	}
	if len(dirs) > 0 {
		l.lo, l.hi = 0, len(dirs)
		room -= more
	}
	if f := max(room-repoW, crumbFileMin); f < fileW {
		fileW, l.fileMax = f, f
	}
	if r := max(room-fileW, crumbRepoMin); r < repoW {
		l.repoMax = r
	}
	return l
}

// crumbMore 是面包屑里收起来的目录 dirs[lo:hi]：点开列出它们，每个是那个目录的菜单。
func (tb *titleItems) crumbMore(r *app.Repo, dirs []string, lo, hi int) {
	b := crumb("…", i18n.T("位置 省略的目录"), false, func() { tb.tree.EnsureFiles(r) }).Style(style.NoShrink(true)).Tooltip(strings.Join(dirs[lo:hi], "/"))
	menuButton(b, func(m menu) {
		for i := lo; i < hi; i++ { // 几个目录的菜单分 crumbMenuTotal 项
			path := strings.Join(dirs[:i+1], "/")
			m.Submenu(dirs[i], func(m menu) { tb.menus.dirMenu(m, r, path, 0, crumbMenuTotal/(hi-lo)) })
		}
	})
}

// crumbMenuMax 是面包屑菜单每一层最多列几项，再多用快速打开找。
const crumbMenuMax = 80

// crumbMenuTotal 是面包屑一个目录菜单连子菜单最多放几项，crumbSubMin 是子目录分到少于这么多项就不给子菜单（见 dirMenu）。
const (
	crumbMenuTotal = 4000
	crumbSubMin    = 8
)

// crumb 是面包屑的一段；last 为最后的文件段（正文色）。ready 在鼠标移上来时跑：先读文件列表，点开菜单时就有了。
// 位置不够时只缩目录段，仓库段和文件段由 crumbs 给最宽多少、不让。
func crumb(text, label string, last bool, ready func()) wui.Element {
	color := style.Palette.TextMuted
	if last {
		color = style.Palette.Text
	}
	b := wui.ButtonBase().Label(label).Style(style.Padding(2, 4), style.Radius(ctlRadius), style.MinWidth(0), style.Shrink(1), style.MaxWidth(crumbDirMax), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(toolFill(theme(), 0.06))))
	b.OnHover(act1(func(in bool) {
		if in {
			ready()
		}
	}))
	return b.Children(func() {
		wui.Text(text).Label(label).Style(style.FontSize(noteFont), style.TextColor(color), oneLine(), style.Margin(0, 0, textNudge, 0))
	})
}

// dirMenu 是面包屑里目录段的菜单：在文件树里显示，然后是目录里的子目录（子菜单，最多两层）和文件（选了打开）。
// mygo 的子菜单不是展开时才建：打开菜单时一起建，两层 × 每层 80 项不设总数能到上百万项。
// 所以 budget 是这个菜单连同它的子菜单最多放几项（crumbMenuTotal 往下分）：自己的项先放（多了收进"还有 N 项"），
// 剩下的平分给子目录的子菜单；分到的不够 crumbSubMin 项的子目录不再有子菜单，选了在文件树里显示它（同第三层）。返回放了几项。
func (c *ctxMenus) dirMenu(m menu, r *app.Repo, dir string, depth, budget int) int {
	c.tree.EnsureFiles(r)
	items := 0
	if depth == 0 {
		m.Item(i18n.T("在文件树里显示")).Do(func() { c.tree.Reveal(r, dir) })
		m.Item(i18n.T("在此打开终端")).Do(func() { c.term.NewTerminal(r, filepath.Join(r.Root, filepath.FromSlash(dir))) })
		m.Separator()
		items += 3
	}
	n := app.FilesOf(r).Dir(dir)
	switch {
	case n == nil && !app.FilesOf(r).Loaded:
		m.Item(i18n.T("正在读文件列表…")).Disabled(true)
		return items + 1
	case n == nil || len(n.Dirs)+len(n.Files) == 0:
		m.Item(i18n.T("（没有文件）")).Disabled(true)
		return items + 1
	}
	most := min(crumbMenuMax, len(n.Dirs)+len(n.Files)) // 这一层列几项
	if most < len(n.Dirs)+len(n.Files) || most > budget-items {
		most = max(1, min(most, budget-items-1)) // 留一项写"还有 N 项"
	}
	dirs := n.Dirs[:min(len(n.Dirs), most)]
	share := 0 // 每个子目录的子菜单分到几项
	if len(dirs) > 0 && depth < 2 {
		share = (budget - items - most - 1) / len(dirs)
	}
	for _, sub := range dirs {
		if share >= crumbSubMin {
			m.Submenu(sub.Name, func(m menu) { items += c.dirMenu(m, r, sub.Path, depth+1, share) })
		} else {
			m.Item(sub.Name + "/").Do(func() { c.tree.Reveal(r, sub.Path) })
		}
	}
	names := n.Files[:min(len(n.Files), most-len(dirs))]
	for _, name := range names {
		m.Item(name).Do(func() {
			c.ed.OpenFile(r, files.JoinPath(dir, name), true)
			c.focus.RequestFocus(app.FocusEditor)
		})
	}
	items += len(dirs) + len(names)
	if rest := len(n.Dirs) + len(n.Files) - len(dirs) - len(names); rest > 0 {
		m.Item(app.KeyHint("file.quickOpen", "还有 %d 项，用快速打开（%s）找", "还有 %d 项，用快速打开找", rest)).Disabled(true)
		items++
	}
	return items
}

// quickOpen 是标题栏中间的"快速打开"按钮（= ⌘P，打开快速打开面板）。
func (tb *titleItems) quickOpen() {
	t := theme()
	b := wui.ButtonBase().Label(i18n.T("快速打开")).Tooltip(app.Tip(i18n.T("按文件名快速打开"), "file.quickOpen")).Style(style.Gap(6), style.Align(style.Center), style.Padding(3, 10),
		style.Radius(ctlRadius), style.Width(260), style.MinWidth(120), style.Shrink(1), style.BorderWidth(1), style.Cursor(style.CursorPointer))
	// VS Code 2026 的命令中心：白底（深色和标题栏一色）、#D8D8D8 2/3 的框，悬停淡淡一层灰（commandCenter.*）
	bg := pick(t, style.Hex("#ffffff"), sideBg(t))
	b.Style(style.Background(bg), style.BorderColor(pick(t, style.Hex("#d8d8d8").Alpha(0xaa/255.0), style.Hex("#2e3031"))),
		style.Hover(style.Background(pick(t, style.Hex("#dadada").Alpha(0x4f/255.0), style.RGBA(255, 255, 255, 0x0f/255.0)).Over(bg))))
	b.Children(func() {
		wui.Icon(iconSearch).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted))
		wui.Text(i18n.T("快速打开")).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Margin(0, 0, textNudge, 0))
		wui.Text(app.Find("file.quickOpen").Keys()).Style(style.FontSize(capFont), style.TextColor(style.Palette.TextMuted.Alpha(0.7)), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
	}).OnClick(func() { tb.app.Exec("file.quickOpen") })
}

// repoControls 是标题栏右边仓库 r（GitRepo）的分支胶囊、同步按钮和"⋯ Git 操作"。
func (tb *titleItems) repoControls(r *app.Repo) {
	type state struct {
		err          string
		loaded, flat bool // flat 为普通文件夹，不是 Git 仓库
	}
	remake(func() state {
		s := state{loaded: r.Loaded, flat: r.Plain}
		if r.Err != nil {
			s.err = r.Err.Error()
		}
		return s
	}, func(s state) {
		switch {
		case s.err != "":
			chip(iconAlert, i18n.Tf("%s：git status 失败", r.Name), style.Palette.Danger, style.Palette.Danger.Alpha(0.12)).Tooltip(s.err)
			return
		case !s.loaded:
			spinner(iconRow)
			return
		}
		when(func() bool { return repoBusy(r) }, func() { queueButton(tb.wsp.NetView(), tb.ops, r) })
		if s.flat { // 普通文件夹：灰的"无 Git"、点不了，git 按钮都灰着
			off := func() bool { return true }
			chip(iconBranch, i18n.T("无 Git"), style.Palette.TextMuted, style.Palette.Text.Alpha(0.06)).Style(style.Margin(0, 4, 0, 0)).
				Tooltip(i18n.Tf("%s 不是 Git 仓库", r.Name))
			toolButton(iconFetch, i18n.T("抓取（git fetch --prune）"), off, nil)
			toolButton(iconPull, i18n.T("拉取"), off, nil)
			toolButton(iconPush, i18n.T("推送（git push）"), off, nil)
			toolButton(iconMore, i18n.T("Git 操作"), off, nil)
			return
		}
		tb.branchButton(r)
		sync := read(func() syncState { return syncOf(tb.win.Settings(), r) })
		toolButton(iconFetch, read(func() string {
			if why := app.FetchWhy(r); why != "" {
				return withWhy(i18n.T("抓取"), why)
			}
			return i18n.T("抓取（git fetch --prune）")
		}), func() bool { return app.FetchWhy(r) != "" }, func() { tb.ops.Fetch(r) })
		toolButton(iconPull, func() string { return sync.Get().pullTip }, func() bool { return sync.Get().pullOff }, func() { tb.ops.Pull(r) })
		push := toolButton(iconPush, func() string { return sync.Get().pushTip }, func() bool { return sync.Get().pushOff }, func() { tb.ops.Push(r) })
		ctxMenu(push, func(m menu) { pushMenu(tb.ops, m, r) })
		more := wui.ButtonBase().Label(i18n.T("Git 操作")).Tooltip(i18n.T("更多 git 操作")).Style(style.Width(toolSize), style.Height(toolSize), toolStyle(false))
		more.Children(func() { wui.Icon(iconMore).Style(style.FontSize(iconTool)) })
		menuButton(more, func(m menu) { tb.menus.gitMenu(m, r) })
	})
}

// syncState 是一个仓库的拉取 / 推送按钮该怎么画：悬停提示（带 git 命令和领先 / 落后的数）、灰不灰。
// 标题栏的同步按钮和 Git 栏段头的那一组共用它，两处的说法和规矩一样。
type syncState struct {
	pullTip, pushTip string
	pullOff, pushOff bool // 灰着、点了没反应
	pulling, pushing bool // 这个仓库的拉取 / 推送在跑或在排队
	noUpstream       bool
	ahead, behind    int
}

func syncOf(set *workspace.Settings, r *app.Repo) syncState {
	s := syncState{
		pullTip:    i18n.Tf("拉取（git %s）", strings.Join(app.PullArgs(set.PullMode), " ")),
		pushTip:    i18n.T("推送（git push）"),
		noUpstream: app.Upstream(r) == "",
		ahead:      r.Status.Ahead,
		behind:     r.Status.Behind,
		pulling:    app.Pulling(r),
		pushing:    app.Pushing(r),
	}
	if s.noUpstream {
		s.pushTip = i18n.T("推送并设置上游（git push -u origin）")
	}
	if s.behind > 0 {
		s.pullTip += i18n.Tf("，落后 %s", strconv.Itoa(s.behind))
	}
	if s.ahead > 0 {
		s.pushTip += i18n.Tf("，领先 %s", strconv.Itoa(s.ahead))
	}
	// 不能做的原因都从 app 的 PullWhy / PushWhy 来（和菜单、命令面板同一处）
	if why := app.PullWhy(r); why != "" {
		s.pullTip, s.pullOff = withWhy(i18n.T("拉取"), why), true
	}
	if why := app.PushWhy(r); why != "" {
		s.pushTip, s.pushOff = withWhy(i18n.T("推送"), why), true
	}
	if s.pulling {
		s.pullTip = i18n.Tf("正在%s…", i18n.T("拉取"))
	}
	if s.pushing {
		s.pushTip = i18n.Tf("正在%s…", i18n.T("推送"))
	}
	return s
}

// pushMenu 是推送按钮的右键菜单：强制推送、同步。
func pushMenu(ops app.OpsMod, m menu, r *app.Repo) {
	whyItem(m, i18n.T("强制推送（--force-with-lease）…"), app.PushForceWhy(r)).Danger().Do(func() {
		ops.PushForce(r)
	})
	whyItem(m, i18n.T("同步（拉取再推送）"), app.SyncWhy(r)).Do(func() {
		ops.Sync(r)
	})
}

// branchButton 是分支名：平放的字，悬停才垫底（同标题栏的图标按钮）。点开是本地分支和远程分支的菜单，可以切换和新建。
// 面包屑里写的不是这个仓库（侧栏里点了别的仓库、没开标签）时前面带上仓库名：旁边的推送推的是它。
func (tb *titleItems) branchButton(r *app.Repo) {
	t := theme()
	b := wui.ButtonBase().Label(read(func() string { return i18n.Tf("分支 %s", r.Status.Branch) })).Tooltip(i18n.Tf("切换 %s 的分支", r.Name)).
		Style(style.Gap(5), style.Align(style.Center), style.Padding(2, 6, 2, 8), style.Cursor(style.CursorPointer), style.MinWidth(0), style.Shrink(1), style.Margin(0, 4, 0, 0),
			style.Radius(ctlRadius), style.Hover(style.Background(toolFill(t, 0.08))))
	b.Children(func() {
		wui.Icon(iconBranch).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted))
		wui.Text(read(func() string {
			text := r.Status.Branch
			if len(tb.wsp.Repos) > 1 && tb.crumbOf().repo != r {
				text = r.Name + " · " + text
			}
			if s := app.UpDown(r.Status); s != "" {
				text += "  " + s
			}
			return text
		})).Style(style.FontSize(capFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Margin(0, 0, textNudge, 0))
		wui.Icon(iconChevron).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted))
	})
	menuButton(b, func(m menu) { tb.menus.branchMenu(m, r) })
}

// crumbAt 是面包屑要写的位置：当前标签的种类（图标）、完整路径、在哪个仓库的哪里、历史版本的提交。没有标签时是零值。
type crumbAt struct {
	icon     *wui.SVG // nil 为文件，按名字上色（fileGlyph）
	abs, tip string
	repo     *app.Repo
	rel, rev string
	syms     *docs.Doc // 有大纲的文件：后面跟光标所在的符号；没有时是 nil
}

func (tb *titleItems) crumbOf() crumbAt {
	d := tb.ed.CurrentDoc()
	if d == nil {
		return crumbAt{}
	}
	at := crumbAt{icon: docKindIcon(d), abs: d.Abs, tip: d.Abs, repo: tb.ed.RepoOf(d), rel: d.Rel, rev: d.Rev()}
	if at.tip == "" {
		at.tip = d.Where()
	}
	if _, ok := d.Cursor(); ok && !d.Hex && outline.Supported(d.Name()) && d.Buf.Len() <= outline.MaxBytes {
		at.syms = d
	}
	if app.IsLocalCompare(d) { // 本地历史比较：左边是历史里的内容文件，面包屑给工作区里的那个
		at.tip = app.CompareRight(d)
		at.repo, at.rel = tb.hist.LocalCompareFile(d)
	}
	return at
}

// parts 是在仓库里的位置的目录各段和最后的文件名（历史版本后面带提交）。
func (at crumbAt) parts() (dirs []string, file string) {
	dirs = strings.Split(at.rel, "/")
	file = dirs[len(dirs)-1]
	if at.rev != "" {
		file += " @ " + at.rev
	}
	return dirs[:len(dirs)-1], file
}

// crumbs 画一个位置 at 的面包屑，fit 是各段怎么摆。
func (tb *titleItems) crumbs(at crumbAt, fit crumbLayout) {
	// 标签的类型（文件、Diff、历史版本）的图标挨着最后的文件名那段；墨迹（彩色底块是块的边）离文件名 3.5
	kind := func() {
		if at.icon != nil {
			wui.Icon(at.icon).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.Margin(0, -3.5, 0, 2))
			return
		}
		gap := float32(-2)
		if tb.win.Settings().TreeIconsPlain {
			gap = -3.5
		}
		fileGlyph(tb.win.Settings(), at.abs, nil).Style(style.Margin(0, gap, 0, 2))
	}
	r := at.repo
	if r == nil || at.rel == "" {
		kind()
		wui.Text(at.tip).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Margin(0, 0, textNudge, 4)).Tooltip(at.tip)
		return
	}
	dirs, file := at.parts()
	base := i18n.Tf("位置 %s", r.Name)
	menuOf := func(path string) func(menu) {
		return func(m menu) { tb.menus.dirMenu(m, r, path, 0, crumbMenuTotal) }
	}
	ready := func() { tb.tree.EnsureFiles(r) }
	sep := func() {
		wui.Text("›").Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted.Alpha(0.6)), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
	}
	menuButton(crumb(r.Name, base, false, ready).Style(style.NoShrink(true), style.MaxWidth(fit.repoMax)).Tooltip(r.Root), menuOf(""))
	for i := 0; i < len(dirs); i++ {
		sep()
		if i == fit.lo && fit.hi > fit.lo {
			tb.crumbMore(r, dirs, fit.lo, fit.hi)
			i = fit.hi - 1
			continue
		}
		path := strings.Join(dirs[:i+1], "/")
		menuButton(crumb(dirs[i], base+"/"+path, false, ready).Tooltip(r.Root+"/"+path), menuOf(path))
	}
	sep()
	kind()
	crumb(file, base+"/"+files.JoinPath(files.DirOf(at.rel), file), true, ready).Style(style.NoShrink(true), style.MaxWidth(fit.fileMax)).
		Tooltip(i18n.Tf("%s\n点一下在文件树里显示", at.tip)).OnClick(func() { tb.tree.Reveal(r, at.rel) })
	if at.syms != nil && fit.sym > 0 {
		wui.Row().Style(style.Width(fit.sym), style.NoShrink(true), style.Gap(1), style.Align(style.Center)).Children(func() { tb.crumbSymbol(at.syms, sep) })
	}
}

// crumbSymbol 是面包屑最后光标所在的符号（函数、类、标题），前面是分隔符；光标不在哪个符号里时空着。
func (tb *titleItems) crumbSymbol(d *docs.Doc, sep func()) {
	type at struct {
		name, path string
		kind       outline.Kind
	}
	h := hook()
	remake(func() at {
		p, ok := d.Cursor()
		if !ok {
			return at{}
		}
		tree, wait := d.StickyOutline(h.c.Now())
		if wait > 0 {
			h.wakeIn(wait)
		}
		if p.Line > 0 && closesBlock(d.Buf, p.Line) { // 符号到配对的 } 那行为止（不含）
			p.Line--
		}
		i := tree.Around(p.Line)
		if i < 0 {
			return at{}
		}
		s := &tree.Flat[i]
		return at{s.Name, s.Path, s.Kind}
	}, func(s at) {
		if s.name == "" {
			return
		}
		sep()
		wui.Text(symbolGlyph(s.kind)).Style(style.FontSize(noteFont), style.TextColor(symbolColor(theme(), s.kind, style.Palette.TextMuted)), style.NoShrink(true), style.Margin(0, -2, textNudge, 3))
		crumb(s.name, i18n.Tf("位置 %s", s.path), true, func() {}).Style(style.MaxWidth(crumbSymMax)).Tooltip(app.Tip(s.path, "editor.symbol")).OnClick(func() { tb.app.Exec("editor.symbol") })
	})
}

// closesBlock 是第 line 行以 } 开头（前面只有空白）。
func closesBlock(b *text.Buffer, line int) bool {
	s := b.Snapshot()
	from := s.LineStart(line)
	return strings.HasPrefix(strings.TrimLeft(s.Slice(from, min(from+256, s.LineEnd(line))), " \t"), "}")
}
