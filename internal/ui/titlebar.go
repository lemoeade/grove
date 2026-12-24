package ui

import (
	"cmp"
	"log"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// titleBar 占着窗口按钮那一行（整行可拖）：
//
//	左：侧栏开关、工作区菜单、‹ ›、面包屑（组和组之间 8 pt）
//	中：快速打开（⌘P）
//	右：最后碰过的仓库（GitRepo）的分支、拉取 / 推送、抓取、⋯ Git 操作，底栏和右栏开关（右栏的在最右，和它在窗口里一样）
//
// 能点的都是 toolSize 高，悬停、按下是同一档灰（titleButton、toolStyle），平时没有底；单独的图标 iconTool，
// 跟着字的 iconRow，小箭头 iconInline；工作区名 bodyFont，别的字都是 noteFont。窗口在后台时整条淡一档（offWindow）。
// 左右两组都 Grow(1)（基准宽 0），所以中间的按钮正好居中；右边一组的按钮加分支名超过一半时才多占一点。
// 窗口窄了先收什么见 titleFit。行高固定 barHeight，红绿灯（TrafficLights）
// 和图标的中心都在 barHeight/2；字的墨迹比图标低半点，标题栏上的字都加 textNudge 往上挪回来。
func titleBar(a *app.App, mn *ctxMenus) {
	tb := &titleItems{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), hist: a.Hist(), ops: a.Ops(), tree: a.Tree(), menus: mn}
	c := wui.Current()
	bar := c.TitleBar()
	wui.Watch(bar.Get, func(b, _ wui.TitleBar) { // 红绿灯占的位置（启动、全屏时变）记一笔，对齐用
		log.Printf("标题栏：窗口按钮 %+v，行高 %v，红绿灯放在 %+v", b, barHeight, TrafficLights)
	})
	row := wui.Row().Style(style.Height(barHeight), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Dynamic(func() style.Attr {
		b := bar.Get()
		return style.Padding(0, b.Right+8, 0, b.Left+8)
	}))
	active := c.WindowActive()
	row.Style(style.Opacity(func() float32 {
		if active.Get() {
			return 1
		}
		return offWindow
	}))
	width := row.Size()
	tb.fit = wui.NewMemo(func() titleFit { return titleFitFor(width.Get().Width) })
	atLeast := func(f titleFit) func() bool { return func() bool { return tb.fit.Get() >= f } }
	row.DragWindow().Children(func() {
		wui.Row().Style(style.Grow(1), style.Basis(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			panelToggle(iconSidebar, iconSidebarOn, app.Tip(i18n.T("侧栏"), "view.sidebar"), func() bool { return a.W.Lay.Sidebar }, func() { a.Exec("view.sidebar") })
			tb.wsButton()
			wui.Show(atLeast(titleNarrow), func() {
				// ‹ › 挨着，看着是一对
				wui.Row().Style(style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ed := a.Ed()
					toolButton(iconChevronLeft, app.Tip(i18n.T("后退"), "nav.back"), func() bool { return !ed.CanBack() }, ed.Back)
					toolButton(iconChevronRight, app.Tip(i18n.T("前进"), "nav.forward"), func() bool { return !ed.CanForward() }, ed.Forward)
				})
				tb.breadcrumb()
			})
		})
		wui.Show(atLeast(titleSmall), func() { wui.DynamicOn(tb.fit.Get, tb.quickOpen) })
		wui.Row().Style(style.Grow(1), style.Basis(0), style.Gap(2), style.Align(style.Center), style.Justify(style.End)).Children(func() {
			remake(a.Ws.GitRepo, func(r *app.Repo) {
				if r != nil {
					tb.repoControls(r)
				}
			})
			wui.Show(atLeast(titleSmall), func() {
				when(func() bool { return a.Ws.GitRepo() != nil }, divider)
				panelToggle(iconBottombar, iconBottombarOn, app.Tip(i18n.T("底栏"), "view.bottom"), func() bool { return a.W.Lay.BottomBar }, func() { a.Exec("view.bottom") })
				panelToggle(iconRightbar, iconRightbarOn, app.Tip(i18n.T("右栏（历史）"), "view.right"), func() bool { return a.W.Lay.RightBar }, func() { a.Exec("view.right") })
			})
		})
	})
}

// offWindow 是窗口在后台（键盘在别的窗口、别的应用里）时标题栏的不透明度：几个窗口叠着时看得出哪个是前面的。
const offWindow = 0.55

// titleButton 是标题栏上带字的按钮（工作区名、面包屑的一段、分支）的样子：和旁边的图标按钮一样高、一样圆角、
// 一样的悬停和按下，挤的时候能缩（按钮默认不缩）。左右留白由各自定。
func titleButton() style.Attr {
	t := theme()
	return style.Of(style.Height(toolSize), style.Align(style.Center), style.Gap(4), style.Radius(ctlRadius), style.Shrink(1),
		style.Cursor(style.CursorPointer), style.Hover(style.Background(gray(t, grayHover))), style.Pressed(style.Background(gray(t, grayPress))))
}

// titleFit 是标题栏按窗口多宽收（缩放后的点）：先让按钮和搜索框，文件名和分支名留到最后。只看窗口的宽，
// 换标签、分支名变长都不会让它换一档。收起来的在菜单里、有快捷键：抓取、拉取、推送在"⋯"里，三个开关在"显示"菜单里。
type titleFit int

const (
	titleTiny   titleFit = iota // 只剩侧栏开关、工作区名、分支、⋯：960 宽的窗口放大到 200% 以上
	titleSmall                  // 没有 ‹ › 和面包屑（标签上还有文件名）
	titleNarrow                 // 快速打开只剩放大镜，抓取收进"⋯"
	titleMid                    // 快速打开短一点
	titleWide                   // 全放
)

// titleFits 是每一档从多宽起。titleNarrow 不能再低：推送、拉取都在、分支名很长时，左边就摆不下文件名了
// （TestTitleBarFits 在每一档的最窄处都这么量）。
var titleFits = [...]float32{titleSmall: 520, titleNarrow: 680, titleMid: 800, titleWide: 1120}

// titleFitFor 是宽 w 的标题栏怎么收；还没量过（0）当宽的，免得第一帧先收再放。
func titleFitFor(w float32) titleFit {
	fit := titleWide
	for w > 0 && fit > titleTiny && w < titleFits[fit] {
		fit--
	}
	return fit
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
	fit   *wui.Memo[titleFit]
}

// wsButton 是工作区名（空工作区只写"工作区"，没有打开写在主区中间），点开是工作区菜单。
func (tb *titleItems) wsButton() {
	name := read(func() string {
		if tb.wsp.WsPath == "" {
			return i18n.T("工作区")
		}
		return tb.wsp.WsName()
	})
	label := func() string {
		if n := name.Get(); tb.wsp.WsPath != "" {
			return i18n.Tf("工作区 %s", n)
		}
		return name.Get()
	}
	b := wui.ButtonBase().Label(label).Tooltip(read(func() string { return tb.wsp.WsPath })).
		Style(titleButton(), style.Padding(0, 6), style.MaxWidth(200)) // 面包屑缩到最窄（crumbsMin）才轮到它让
	b.Children(func() {
		wui.Show(tb.roomy, func() {
			wui.Icon(iconLayers).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		})
		wui.Text(name).Style(style.FontSize(bodyFont), style.FontWeight(600), nameLine(name.Get, wsNameMin, style.FontSize(bodyFont), style.FontWeight(600)), style.Margin(0, 0, textNudge, 0))
		wui.Icon(iconChevron).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
	})
	menuButton(b, func(m menu) { tb.menus.wsMenu(m) })
}

// roomy 是还摆得下名字前面的小图标。
func (tb *titleItems) roomy() bool { return tb.fit.Get() > titleTiny }

// roomyFor 是仓库 r 的分支按钮还摆得下图标、旁边还摆得下拉取和推送。操作停在半路时按钮里多了"合并中"
// （英文最长的是 cherry-picking），要最宽那一档才够。
func (tb *titleItems) roomyFor(r *app.Repo) bool {
	return tb.roomy() && (r.Extra.Ongoing == git.NoOp || tb.fit.Get() == titleWide)
}

// 标题栏上的名字挤的时候最窄留多少：分支名、工作区名。
const (
	branchMin = 60
	wsNameMin = 24
)

// nameLine 是标题栏上一个名字的一行字：放不下时从尾巴截断，但至少留 least 宽（本来就短的留它自己那么宽）。
// 外面的按钮写明 Shrink(1)（按钮默认不缩）、不设 MinWidth，它的最小宽度就从这里来：后面的箭头不会画到按钮外面。
// look 是量字用的字号、粗细。
func nameLine(text func() string, least float32, look ...style.Attr) style.Attr {
	return style.Of(oneLine(), style.Dynamic(func() style.Attr {
		return style.MinWidth(min(least, textWidth(text(), look...)))
	}))
}

// textWidth 是一行字多宽，向上取整（正好那么宽的框不会因为零点几省略）。
func textWidth(s string, look ...style.Attr) float32 {
	return float32(math.Ceil(float64(wui.ShapeText(s, style.Of(look...), 0).Width)))
}

// breadcrumb 是当前标签的位置：仓库 › 目录 › 文件 › 光标所在的函数 / 类 / 标题，目录太深时中间收成"…"，位置不够时见 crumbFit。
// 仓库和目录段点开是那个目录的菜单（在文件树里显示、子目录、文件），文件段点了在文件树里显示它，符号段点了是“跳到符号”。
// 每段的文字带标签"位置 仓库/路径"，免得测试按文字找文件树里同名的行时找到这里。仓库外的文件只显示路径。
func (tb *titleItems) breadcrumb() {
	// 这一行 Grow(1)，宽度就是左边那组剩下的位置、和内容无关，所以按它收不会来回变。ClipX 兜底：算差了也不画到快速打开上。
	row := wui.Row().Style(style.Gap(hairline), style.Align(style.Center), style.MinWidth(crumbsMin), style.Grow(1), style.Basis(0), style.Overflow(style.ClipX))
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
				k.fit = crumbFit(size.Get().Width, k.at.name, dirs, file, k.at.syms != nil)
			} else if avail := size.Get().Width; avail > 0 {
				k.fit.file = k.at.tip
				if k.at.abs != "" { // 仓库外的文件：路径省略中间，留着文件名
					k.fit.file = midDir(k.at.tip, avail-crumbIcon-crumbPad)
				}
			}
			return k
		}, func(k key) {
			if k.at != (crumbAt{}) {
				tb.crumbs(k.at, k.fit)
			}
		})
	})
}

// crumbRepo 是面包屑里仓库那一段写什么。工作区就是它自己（打开的是一个仓库的文件夹）时是 ""：左边的工作区按钮上已经写着这个名字。
func (tb *titleItems) crumbRepo(r *app.Repo) string {
	if tb.wsp.OneRepo() == r && tb.wsp.WsName() == r.Name {
		return ""
	}
	return r.Name
}

// crumbDirs 是面包屑最多显示几层目录：第一层和最后几层，中间的收成"…"。
const crumbDirs = 2

// 面包屑各段最宽、挤的时候最窄多少（DIP）。
const (
	crumbRepoMax, crumbDirMax, crumbFileMax = 220, 160, 260
	crumbRepoMin, crumbDirMin               = 60, 40
	crumbSymMax, crumbSymMin                = 260, 80 // 符号段，连前面的分隔符

	crumbsMin = 84 // 整条最窄多少：类型图标和文件名的几个字。再挤就轮到工作区名和快速打开让
)

// crumbIcon 是文件段前面的类型图标连左边距和间隔的宽，crumbPad 是每一段左右的内边距。
const (
	crumbIcon = iconRow + 2 + hairline
	crumbPad  = 8
)

// crumbLayout 是面包屑这一帧怎么摆：目录 dirs[lo:hi] 收成一个"…"（bare 时连"…"也不画），仓库段最宽多少（0 是不画），
// file 是文件段写的字（太长时中间省略）；sym 是给符号段的宽度，0 为没有它。
type crumbLayout struct {
	lo, hi       int
	bare         bool
	repoMax, sym float32
	file         string
}

// crumbFit 算面包屑这一帧怎么摆（repo 是 "" 时没有仓库那一段）。目录多于 crumbDirs 层时中间的收起来。位置不够时一步步让，
// 文件名最后：先缩目录段（一行里只有它们 Shrink），按每段缩到 crumbDirMin 算还放不下，就把目录全收进"…"
// （仓库 › … › 文件）；再不够连"…"也不画，然后仓库段缩到 crumbRepoMin、不画；都没了还放不下，文件名省略中间，留着后缀
// （fitName）。完整的路径在文件段的提示里。
// 符号段（withSym：这个文件有大纲）拿别的段都不缩时剩下的；剩不到 crumbSymMin，目录也先全收进"…"给它让，还不到就不要它。
// 只看别的段，不看现在是哪个符号：光标走过一个个函数时前面的不跟着动。
// avail 是这一行能用的宽度，0 为还不知道（只收中间的目录）。
func crumbFit(avail float32, repo string, dirs []string, file string, withSym bool) crumbLayout {
	l := crumbLayout{repoMax: crumbRepoMax, file: file}
	if n := len(dirs) - crumbDirs; n > 0 {
		l.lo, l.hi = 1, n+1
	}
	if avail <= 0 {
		return l
	}
	w := func(s string) float32 { return textWidth(s, style.FontSize(noteFont)) + crumbPad }
	l.file = fitName(file, min(avail-crumbIcon, crumbFileMax)-crumbPad)
	sep := w("›") - crumbPad + 2 // 分隔符和它两边各 1 的间隔
	more := sep + w("…")
	room := avail - crumbIcon - w(l.file) // 文件段放下以后剩下的
	repoW := min(w(repo), crumbRepoMax) + sep
	if repo == "" { // 没有仓库段，它后面的分隔符也没有
		repoW = 0
	}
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
	if left := room - repoW - dirsFull; withSym && left >= crumbSymMin {
		l.sym = min(left, crumbSymMax)
		return l
	}
	packed := room - repoW // 目录全收起来以后剩下的
	if len(dirs) > 0 {
		packed -= more
	}
	if withSym && packed >= crumbSymMin {
		l.lo, l.hi, l.sym = 0, len(dirs), min(packed, crumbSymMax)
		return l
	}
	if repoW+dirsW <= room {
		return l
	}
	l.lo, l.hi = 0, len(dirs)
	if packed >= 0 {
		return l
	}
	l.bare = true
	if repoW > room {
		if l.repoMax = room - sep; l.repoMax < crumbRepoMin {
			l.repoMax = 0
		}
	}
	return l
}

// fitName 是文件名 name 在 w 宽里怎么写（noteFont）：放得下就是原样，放不下省略中间，留着开头和后缀
// （retry_fai…ents.go；后面带提交的 a.go @ 1a2b3c4 连提交一起留）。窄得连后缀都放不下时只留开头。
func fitName(name string, w float32) string {
	fits := func(s string) bool { return textWidth(s, style.FontSize(noteFont)) <= w }
	if fits(name) {
		return name
	}
	rs := []rune(name)
	tail := 0 // 后缀几个字，连点
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		tail = utf8.RuneCountInString(name[i:])
	}
	cut := func(keep int) string { // 一共留 keep 个字：后缀先留，其余前面占三分之二
		end := tail
		if rest := keep - tail; rest > 0 {
			end += rest / 3
		} else {
			end = 0
		}
		for end > 0 && unicode.IsMark(rs[len(rs)-end]) { // 别把声调和它的字母拆开
			end--
		}
		start := keep - end
		for start > 0 && unicode.IsMark(rs[start]) {
			start--
		}
		return string(rs[:start]) + "…" + string(rs[len(rs)-end:])
	}
	n := sort.Search(len(rs)-1, func(i int) bool { return !fits(cut(i + 1)) }) // 最多留几个字
	return cut(n)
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
	b := wui.ButtonBase().Label(label).Style(titleButton(), style.Padding(0, crumbPad/2), style.MinWidth(0), style.MaxWidth(crumbDirMax))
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
		cmdItemHere(m, "file.revealCurrent", app.MenuLabel("file.revealCurrent"), "", false).Do(func() { c.tree.Reveal(r, dir) })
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

// quickOpen 是标题栏中间的"快速打开"按钮（= ⌘P，打开快速打开面板）：一个输入框的样子，窄了短一截，再窄只剩放大镜。
func (tb *titleItems) quickOpen(fit titleFit) {
	t := theme()
	tip, open := app.Tip(i18n.T("按文件名快速打开"), "file.quickOpen"), func() { tb.app.Exec("file.quickOpen") }
	if fit < titleMid {
		squareButton(iconSearch, i18n.T("快速打开"), tip, toolSize, iconTool, nil, open)
		return
	}
	width := float32(160)
	if fit == titleWide {
		width = 260
	}
	// MinWidth：两边的名字都长、推送和拉取又都在时它再让一点
	b := wui.ButtonBase().Label(i18n.T("快速打开")).Tooltip(tip).Style(style.Height(toolSize), style.Gap(6), style.Align(style.Center), style.Padding(0, 8),
		style.Radius(ctlRadius), style.Width(width), style.MinWidth(120), style.Shrink(1), style.BorderWidth(1), style.Cursor(style.CursorPointer))
	// 和输入框一样的底和框，悬停淡淡一层灰
	b.Style(style.Background(t.Surface), style.BorderColor(fieldLine(t)), style.Hover(style.Background(gray(t, grayHover).Over(t.Surface))))
	b.Children(func() {
		wui.Icon(iconSearch).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted))
		wui.Text(i18n.T("快速打开")).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Margin(0, 0, textNudge, 0))
		wui.Text(app.Find("file.quickOpen").Keys()).Style(style.FontSize(capFont), style.TextColor(faintInk(theme())), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
	}).OnClick(open)
}

// repoControls 是标题栏右边仓库 r（GitRepo）的几个按钮：它检出着什么（headButton）、拉取和推送、抓取、"⋯ Git 操作"。
func (tb *titleItems) repoControls(r *app.Repo) {
	type state struct {
		bad, loaded, flat bool // flat 为普通文件夹，不是 Git 仓库
	}
	remake(func() state { return state{r.Err != nil, r.Loaded, r.Plain} }, func(s state) {
		switch {
		case s.bad: // 分支、同步都是上次读到的，说不准：只写读不出来，⋯ 留着
			tb.headButton(r, headBad)
		case !s.loaded:
			spinner(iconRow)
			return
		default:
			if s.flat { // 普通文件夹：别的 git 按钮一个都用不上
				tb.headButton(r, headNone)
				return
			}
			tb.headButton(r, headBranch)
			// 有东西才出的两个紧跟着分支，一直在的两个靠右：前面的来去不推着它们动
			// 窗口窄、又有操作停在半路时让这两个收起来：得先处理完它才拉得了，落后、领先几个状态栏上有
			wui.Show(func() bool { return tb.roomyFor(r) }, func() { syncPair(tb.win.Settings(), tb.ops, r, toolSize, false, nil) })
			when(func() bool { return len(r.Extra.Remotes) > 0 && tb.fit.Get() >= titleMid }, func() {
				toolButton(iconFetch, read(func() string {
					if why := app.FetchWhy(r); why != "" {
						return withWhy(i18n.T("抓取"), why)
					}
					return i18n.T("抓取（git fetch --prune）")
				}), func() bool { return app.FetchWhy(r) != "" }, func() { tb.ops.Fetch(r) })
			})
		}
		more := wui.ButtonBase().Label(i18n.T("Git 操作")).Tooltip(i18n.T("Git 操作")).Style(style.Width(toolSize), style.Height(toolSize), toolStyle(false))
		more.Children(func() { wui.Icon(iconMore).Style(style.FontSize(iconTool)) })
		menuButton(more, func(m menu) { tb.menus.gitMenu(m, r) })
	})
}

// headKind 是 headButton 说的是哪种情况。
type headKind int

const (
	headBranch headKind = iota // 分支、分离的 HEAD；合并、变基停在半路时后面跟着"合并中"
	headBad                    // 仓库读不出来
	headNone                   // 不是 Git 仓库
)

// headButton 是仓库 r 检出着什么：平放的字，悬停才垫底（titleButton），点开是菜单。读不出来、不是 Git 仓库也写在这里，
// 一样的按钮、一样的位置，菜单里是那时候能做的事。
// 面包屑里写的不是这个仓库（侧栏里点了别的仓库、没开标签）时前面带上仓库名：旁边的推送推的是它。
func (tb *titleItems) headButton(r *app.Repo, kind headKind) {
	icon, ink, build := iconBranch, style.Color(style.Palette.TextMuted), tb.menus.branchMenu
	head := r.HeadName
	label := func() string { return i18n.Tf("分支 %s", r.HeadName()) }
	tip := func() string { return i18n.Tf("切换 %s 的分支", r.Name) }
	switch kind {
	case headBad:
		icon, ink, build = iconAlert, style.Palette.Danger, tb.menus.badMenu
		head = func() string { return i18n.T("读取失败") }
		label = func() string { return i18n.Tf("%s 读取失败", r.Name) }
		tip = func() string { return badWhy(r) }
	case headNone:
		build = tb.menus.plainMenu
		head = func() string { return i18n.T("无 Git") }
		label = func() string { return i18n.Tf("%s 不是 Git 仓库", r.Name) }
		tip = label
	}
	name := read(func() string {
		if len(tb.wsp.Repos) > 1 && tb.crumbOf().repo != r {
			return r.Name + " · " + head()
		}
		return head()
	})
	// 停在半路的操作：跟在名字后面，名字让位时它不让
	going := read(func() string {
		if kind != headBranch || r.Extra.Ongoing == git.NoOp {
			return ""
		}
		return r.Extra.Ongoing.Badge()
	})
	b := wui.ButtonBase().Label(read(func() string {
		if s := going.Get(); s != "" {
			return label() + " · " + s
		}
		return label()
	})).Tooltip(read(func() string {
		if s := app.OngoingTitle(r); going.Get() != "" && s != "" {
			return s
		}
		return tip()
	})).Style(titleButton(), style.Padding(0, 6))
	b.Children(func() {
		wui.Show(func() bool { return tb.roomyFor(r) }, func() {
			wui.Icon(icon).Style(style.FontSize(iconRow), style.TextColor(ink), style.NoShrink(true))
		})
		line := style.Of(style.FontSize(noteFont), style.Margin(0, 0, textNudge, 0))
		wui.Text(name).Style(line, style.TextColor(ink), nameLine(name.Get, branchMin, style.FontSize(noteFont)))
		wui.Show(func() bool { return going.Get() != "" }, func() {
			wui.Text("·").Style(line, style.TextColor(ink), style.NoShrink(true))
			wui.Text(going).Style(line, style.FontWeight(500), style.TextColor(style.Palette.Text), style.NoWrap(true), style.NoShrink(true))
		})
		wui.Icon(iconChevron).Style(style.FontSize(iconInline), style.TextColor(ink), style.NoShrink(true))
	})
	menuButton(b, func(m menu) { build(m, r) })
}

// badWhy 是仓库读不出来的原因；这时候又读出来了是空的。
func badWhy(r *app.Repo) string {
	if r.Err == nil {
		return ""
	}
	return strings.TrimSpace(r.Err.Error())
}

// crumbAt 是面包屑要写的位置：当前标签的种类（图标）、完整路径、在哪个仓库的哪里、历史版本的提交。没有标签时是零值。
type crumbAt struct {
	icon     *wui.SVG // nil 为文件，按名字上色（fileGlyph）
	abs, tip string
	repo     *app.Repo
	name     string // 仓库那一段写什么，见 crumbRepo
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
	if at.repo != nil {
		at.name = tb.crumbRepo(at.repo)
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

// crumbs 画一个位置 at 的面包屑，fit 是各段怎么摆。最后那段（图标和文件名）的右键菜单就是标签的。
func (tb *titleItems) crumbs(at crumbAt, fit crumbLayout) {
	// 标签的类型（文件、Diff、历史版本）的图标在最后的文件名那段前面。文件名那段自己左边有 4 的留白，加上这里的 2 就和标签上差不多远；
	// 线形的文件图标比格子窄，往回拉 2，三种图标的墨迹离文件名一样远
	tabMenu := func(m menu) {
		if d := tb.ed.CurrentDoc(); d != nil {
			tb.menus.tabMenu(m, d)
		}
	}
	kind := func() {
		if at.icon != nil {
			ctxMenu(wui.Icon(at.icon).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.Margin(0, 0, 0, 2)), tabMenu)
			return
		}
		gap := float32(0)
		if tb.win.Settings().TreeIconsPlain {
			gap = -2
		}
		ctxMenu(fileTile(tb.win.Settings(), at.abs).Style(style.Margin(0, gap, 0, 2)), tabMenu)
	}
	r := at.repo
	if r == nil || at.rel == "" {
		kind()
		ctxMenu(wui.Text(cmp.Or(fit.file, at.tip)).Label(at.tip).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Margin(0, 0, textNudge, 4)).Tooltip(at.tip), tabMenu)
		return
	}
	dirs, file := at.parts()
	base := i18n.Tf("位置 %s", r.Name)
	menuOf := func(path string) func(menu) {
		return func(m menu) { tb.menus.dirMenu(m, r, path, 0, crumbMenuTotal) }
	}
	ready := func() { tb.tree.EnsureFiles(r) }
	sep := func() {
		wui.Text("›").Style(style.FontSize(noteFont), style.TextColor(faintIcon(theme())), style.NoShrink(true), style.Margin(0, 0, textNudge, 0))
	}
	first := true // 第一段前面没有分隔符
	next := func() {
		if !first {
			sep()
		}
		first = false
	}
	if name := at.name; name != "" && fit.repoMax > 0 {
		next()
		menuButton(crumb(name, base, false, ready).Style(style.NoShrink(true), style.MaxWidth(fit.repoMax)).Tooltip(r.Root), menuOf(""))
	}
	for i := 0; i < len(dirs) && !fit.bare; i++ {
		next()
		if i == fit.lo && fit.hi > fit.lo {
			tb.crumbMore(r, dirs, fit.lo, fit.hi)
			i = fit.hi - 1
			continue
		}
		path := strings.Join(dirs[:i+1], "/")
		menuButton(crumb(dirs[i], base+"/"+path, false, ready).Tooltip(r.Root+"/"+path), menuOf(path))
	}
	next()
	kind()
	ctxMenu(crumb(fit.file, base+"/"+files.JoinPath(files.DirOf(at.rel), file), true, ready).Style(style.NoShrink(true), style.MaxWidth(crumbFileMax)).
		Tooltip(i18n.Tf("%s\n点一下在文件树里显示", at.tip)).OnClick(func() { tb.tree.Reveal(r, at.rel) }), tabMenu)
	if at.syms != nil && fit.sym > 0 {
		wui.Row().Style(style.Width(fit.sym), style.NoShrink(true), style.Gap(hairline), style.Align(style.Center)).Children(func() { tb.crumbSymbol(at.syms, sep) })
	}
}

// crumbSymbol 是面包屑最后光标所在的符号（函数、类、标题；看着预览时是预览最上面的那一节），前面是分隔符；不在哪个符号里时空着。
func (tb *titleItems) crumbSymbol(d *docs.Doc, sep func()) {
	type at struct {
		name, path string
		kind       outline.Kind
	}
	h := hook()
	remake(func() at {
		line, ok := d.ReadingLine()
		if !ok {
			return at{}
		}
		tree, wait := d.StickyOutline(h.c.Now())
		if wait > 0 {
			h.wakeIn(wait)
		}
		if line > 0 && closesBlock(d.Buf, line) { // 符号到配对的 } 那行为止（不含）
			line--
		}
		i := tree.Around(line)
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
		wui.Text(symbolGlyph(s.kind)).Style(style.FontSize(noteFont), style.TextColor(symbolColor(theme(), s.kind, style.Palette.TextMuted)), style.NoShrink(true), style.Margin(0, -2, textNudge, 2))
		crumb(s.name, i18n.Tf("位置 %s", s.path), true, func() {}).Style(style.MaxWidth(crumbSymMax)).Tooltip(app.Tip(s.path, "editor.symbol")).OnClick(func() { tb.app.Exec("editor.symbol") })
	})
}

// closesBlock 是第 line 行以 } 开头（前面只有空白）。
func closesBlock(b *text.Buffer, line int) bool {
	s := b.Snapshot()
	from := s.LineStart(line)
	return strings.HasPrefix(strings.TrimLeft(s.Slice(from, min(from+256, s.LineEnd(line))), " \t"), "}")
}
