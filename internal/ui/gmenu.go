package ui

import (
	"math"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/uikit"
)

// 右键菜单和按钮的菜单是 Grove 自己画的（issue #48、#58），状态机是 uikit.PopMenu（App.Menu），这里只管喂事件和画。
// 下面以文件树为例，别处用 ctxMenu / ctxMenuRow / menuButton 装上，行为一样：
//
//   - 文件树的行（文件 / 目录行、仓库行、钉在顶上的行、压缩目录的每一段）和列表的空白处在右键按下时打开它
//     （menuPress）；按下归了那一行，按着拖的移动和松开都还送到那一行，转给菜单（按住拖到项上松开选它）。
//   - 开着时窗口上盖一层透明的接收层（gmenuView）：点外面关掉菜单、这一下被吞掉（不落到底下的行上），
//     在外面滚动（滚文件树）、Esc、窗口失去焦点都关；键盘的 ↑↓→←、回车、打字跳项也是它接。
//   - 开着时在文件树别处右键（或 ⌃点）：关掉这份、在那里开一份新的（menuPress 每帧把能开菜单的地方登记给
//     PopMenu.AddTarget）；左键和别的键点外面只关、被吞掉。
//   - 文件树有键盘时 ⇧F10 / 菜单键在光标那一行下面打开它（openTreeMenuByKey），第一项高亮着。
//   - 建菜单的函数和 mygo 的菜单共用（menus.go 用 menu / menuItem 接口）。还是 mygo 菜单的：编辑器的右键菜单、
//     设置窗口的“更多”、标题栏的面包屑（为什么见 docs/architecture/menus.md）。
//
// 为什么不用 mygo 的 PopoverMenu：它不能按住右键拖到项上松开，子菜单没有悬停延迟和安全三角，灰着的项说不了原因，
// 点外面的那一下还会落到底下。见 docs/mygo-pitfalls.md。

// menu / menuItem 是建菜单的函数用的接口：系统菜单经 nativeMenu 适配，Grove 画的菜单是 uikit.PopMenu 自己的。
type (
	menu     = uikit.MenuSink
	menuItem = uikit.MenuItem
)

// nativeMenu 把 mygo 的 *wui.Menu（ContextMenu / Menu / PopoverMenu 给的）包成 menu。
func nativeMenu(m *wui.Menu) menu { return wuiMenu{m} }

type wuiMenu struct{ m *wui.Menu }

type wuiItem struct {
	it    *wui.MenuItem
	m     *wui.Menu
	label string
}

func (w wuiMenu) Item(label string) menuItem { return wuiItem{w.m.Item(label), w.m, label} }
func (w wuiMenu) Separator()                 { w.m.Separator() }
func (w wuiMenu) Submenu(label string, build func(menu)) menuItem {
	return wuiItem{w.m.Submenu(label, func(m *wui.Menu) { build(wuiMenu{m}) }), w.m, label}
}

func (w wuiItem) Disabled(d bool) menuItem { w.it.Disabled(d); return w }
func (w wuiItem) Checked(on bool) menuItem { w.it.Checked(on); return w }
func (w wuiItem) Shortcut(mods wui.Modifiers, key wui.Key) menuItem {
	w.it.Shortcut(mods, key)
	return w
}

// Why 在系统菜单里没有悬停说明：灰着时什么也不加（标签要带原因的，建菜单时用 whyItem / whySub 拼好）。
func (w wuiItem) Why(why string) menuItem { w.it.Disabled(why != ""); return w }
func (w wuiItem) Danger() menuItem        { return w } // 系统菜单画不了颜色
func (w wuiItem) Chosen() bool            { return w.it.Chosen() }

// whyItem 加一项灰着说原因的（why 为空就是普通的一项）：系统菜单把原因括在标签后面（withWhy），
// Grove 画的菜单悬停出提示。
func whyItem(m menu, label, why string) menuItem {
	if _, ok := m.(wuiMenu); ok {
		label = withWhy(label, why)
	}
	return m.Item(label).Why(why)
}

// 菜单的样子：字号 13，快捷键、子菜单箭头淡色右对齐；悬停是淡淡的一层填充（字色不变），不是实心的强调色块。
const (
	gmenuRadius  = 8
	gmenuItemRad = 5
	gmenuFont    = 13
)

// menuPress 给文件树里的元素装上右键菜单：右键按下打开 build 建的菜单（owner 是它对着的东西，那一行画描边），
// 按着时的移动和松开转给菜单。el 是装它的元素（建的时候取它上一帧的位置，事件里换算成窗口坐标）；other 是这个元素原来的 HandleInput（可以为空），
// 不是右键的事件照旧交给它。
func menuPress(ws *wsView, c *wui.Context, el wui.Element, owner any, build func(menu), other func(wui.InputEvent) bool) {
	b := el.Bounds() // 上一帧的位置（事件里不能再用元素）
	// 登记成能开菜单的地方：菜单开着时右键这里，关掉那份、在这里开新的（接收层盖着，事件到不了这个元素）
	ws.menu.AddTarget(uikit.MenuRect{X: b.X, Y: b.Y, W: b.W, H: b.H}, menuZ(owner), owner, build)
	h := menuPointer(ws, c, b, owner, build)
	el.HandleInput(func(ev wui.InputEvent) bool {
		if h(ev) {
			return true
		}
		if other != nil {
			return other(ev)
		}
		return false
	})
}

// menuPointer 是 menuPress 收事件的那一半：b 是收事件的元素在窗口里的位置（事件的坐标相对它）。
// 自己收事件的部件（ged 的 Diff）把右键的按下、拖、松开交给它。不登记 AddTarget：菜单对着按下的那一处的，
// 菜单开着时在部件别处右键只关掉（接收层盖着，部件记不了新按在哪）。
func menuPointer(ws *wsView, c *wui.Context, b wui.Rect, owner any, build func(menu)) func(wui.InputEvent) bool {
	// 这次右键按下是不是这个元素接的看菜单（HeldBy），不记在这里：这个函数每帧重建，按着时事件到的是最新那份
	root := c.Root().Bounds() // 上一帧的窗口大小：事件里再取是 0×0，菜单会按空窗口排成一小块（docs/mygo-pitfalls.md）
	return func(ev wui.InputEvent) bool {
		m := &ws.menu
		x, y := b.X+ev.X, b.Y+ev.Y
		switch ev.Kind {
		case wui.InputPointerDown:
			if ev.Button == 1 || ev.Button == 0 && ev.Mods&wui.Ctrl != 0 {
				ws.treeTip.Dismiss()
				gmenuMeasure(ws, c)
				m.OpenRow(owner, build, x, y, uikit.MenuRect{X: b.X, Y: b.Y, W: b.W, H: b.H}, root.W, root.H, true, ev.Time)
				return true
			}
		case wui.InputPointerMove:
			if m.HeldBy(owner) {
				m.Move(x, y, ev.Time)
				return true
			}
		case wui.InputPointerUp:
			if m.HeldBy(owner) {
				m.Up(x, y, ev.Button, ev.Time)
				return true
			}
		}
		return false
	}
}

// menuOwner 是文件树以外的菜单对着的东西（比较用，要可比较）：哪一类 + 哪个仓库 / 哪一项。
// ctxMenu / ctxMenuRow 的 owner 也可以是别的可比较的值（Git 栏的行用 app.ChangeKey，已暂存和未暂存的同一个文件是两行）。
type menuOwner struct{ Kind, Key string }

// ctxMenu 给 el 装上 Grove 画的右键菜单（文件树以外的地方用它代替 ContextMenu）：和文件树的行一样，
// 右键按下打开、按住拖到项上松开选它，菜单开着时在别处右键换成那里的。el 不能再挂别的 HandleInput。
//
// el 有键盘（或键盘在它里面）时 ⇧F10 / 菜单键在它左下角下面开同一份菜单，第一项高亮（menuKeyTarget）。
func ctxMenu(ws *wsView, c *wui.Context, el wui.Element, owner any, build func(menu)) {
	menuPress(ws, c, el, owner, build, nil)
	if el.FocusWithin() {
		menuKeyTarget(ws, el, owner, build)
	}
}

// ctxMenuRow 是列表行上的 ctxMenu：键盘在列表上、这一行是选中的那行时 ⇧F10 / 菜单键开它的菜单
// （行自己不拿键盘，键盘在列表上）。
func ctxMenuRow(ws *wsView, c *wui.Context, row wui.ListRow, el wui.Element, owner any, build func(menu)) {
	menuPress(ws, c, el, owner, build, nil)
	if row.Selected() && row.ListFocused() {
		menuKeyTarget(ws, el, owner, build)
	}
}

// menuDo 给建菜单的函数里"等列表建完再做"的动作（搜索结果的 do）用：Grove 菜单选中的项是在下一帧建树之前、
// gmenuRunChoice 里再跑一遍建菜单的函数时执行的，这时候不在建列表，直接做。建菜单时捕获的 do 是打开菜单那一帧的，
// 那一帧的列表早就过去了，交给它的动作没人执行。
func menuDo(fn func()) { fn() }

// menuKeyTarget 登记这一帧键盘能开菜单的地方（后登记的是里面的，盖掉外面的）；帧末 gmenuView 认 ⇧F10 / 菜单键。
func menuKeyTarget(ws *wsView, el wui.Element, owner any, build func(menu)) {
	b := el.Bounds()
	ws.menuKeyAt = &uikit.MenuKeyTarget{Owner: owner, Build: build, X: b.X, Y: b.Y + b.H}
}

// openMenuBelow 在按钮 b（上一帧的位置）左下角下面打开 build 建的 Grove 菜单（按钮的菜单用它代替 Menu）。
// 下面放不下翻到按钮上面（不盖住按钮，状态栏的按钮就是这样），窗口都放不下就滚（PopMenu.layout）。
// 按钮当成 OpenRow 的“那一行”，上下各让出 2。
func openMenuBelow(ws *wsView, c *wui.Context, b wui.Rect, owner menuOwner, build func(menu)) {
	root := c.Root().Bounds()
	gmenuMeasure(ws, c)
	ws.treeTip.Dismiss()
	ws.menu.OpenRow(owner, build, b.X, b.Y+b.H, uikit.MenuRect{X: b.X, Y: b.Y - 2, W: b.W, H: b.H + 4}, root.W, root.H, false, c.Now())
	c.Invalidate()
}

// menuButton 让 b 点了（鼠标或空格 / 回车）在它下面开 Grove 菜单（按钮的菜单用它代替 Menu），返回 b。
func menuButton(ws *wsView, c *wui.Context, b wui.Element, owner menuOwner, build func(menu)) wui.Element {
	if b.Clicked() {
		openMenuBelow(ws, c, b.Bounds(), owner, build)
	}
	return b
}

// filterMenuButton 同 menuButton，菜单顶上带筛选框（项很多的菜单用，见 uikit.PopMenu.Filterable）；hint 是框里没字时的灰字。
func filterMenuButton(ws *wsView, c *wui.Context, b wui.Element, owner menuOwner, hint string, build func(menu)) wui.Element {
	if b.Clicked() {
		openMenuBelow(ws, c, b.Bounds(), owner, build)
		ws.menu.Filterable(hint)
	}
	return b
}

// menuZ 是 owner 那块盖在谁上面：空白处（列表）0、行 1、合并行的一段 2，钉在顶上的再加 2（盖着底下滚过去的行）。
func menuZ(owner any) int {
	o, ok := owner.(treeOwner)
	if !ok { // 文件树以外的（Git 栏、标签……）：不受文件树列表的裁剪
		return uikit.MenuZFree
	}
	if o.Blank {
		return 0
	}
	z := 1
	if o.Seg != "" {
		z = 2
	}
	if o.Pin {
		z += 2
	}
	return z
}

// isMenuKey 报 ev 是键盘开右键菜单的键：菜单键，或者 ⇧F10（和 mygo 给 ContextMenu / PopoverMenu 的一样）。
func isMenuKey(ev wui.InputEvent) bool {
	return ev.Kind == wui.InputKeyDown && (ev.Key == wui.KeyContextMenu && ev.Mods == 0 || ev.Key == wui.KeyF10 && ev.Mods == wui.Shift)
}

// openTreeMenuByKeyAppActs 是 openTreeMenuByKey（连同它传下去的函数）用到的 App 方法。
type openTreeMenuByKeyAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
}

// openTreeMenuByKey 是文件树有键盘时按了 ⇧F10 / 菜单键：在光标那一行左边、紧挨着它下面打开那一行的菜单
// （和右键它的一样，多选里的一行对选中的全部），第一个能选的项高亮着；没有光标行（或它不在视野里）时开空白处的菜单，
// 在列表左上角。关菜单时没选什么（Esc、点外面）键盘回到文件树（gmenuView）。list 是列表上一帧的位置，root 是上一帧的窗口
// （它在按键的事件里调，那里取不到窗口大小，建元素时取好传进来）。
func openTreeMenuByKey(win *app.Window, wsp *app.Workspace, actApp openTreeMenuByKeyAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, c *wui.Context, rows []app.TreeRow, list, root wui.Rect, now time.Time) {
	wsOf(win, wsp).treeTip.Dismiss()
	gmenuMeasure(wsOf(win, wsp), c)
	owner, build := any(treeOwner{Blank: true}), func(m menu) { treeMenu(win.Settings(), wsp.Repos, actTree, m) }
	x, y := list.X+8, list.Y+4
	if i := wsp.Tree.Sel; i >= 0 && i < len(rows) {
		if r, ok := wsOf(win, wsp).treeSpans[i]; ok && r.H > 0 && r.Y+r.H > list.Y && r.Y < list.Y+list.H {
			tr := rows[i]
			owner, build = treeOwner{Key: tr.Key()}, treeRowBuild(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, tr)
			x, y = r.X, min(r.Y+r.H, list.Y+list.H)
		}
	}
	wsOf(win, wsp).menu.OpenByKey(owner, build, x, y, root.W, root.H, now)
	wsOf(win, wsp).menuByKey = true
}

// gmenuMeasure 设好量字的函数（按菜单的字号）。
func gmenuMeasure(ws *wsView, c *wui.Context) {
	ws.menu.Measure = func(s string) float32 {
		w, _ := c.MeasureText(0, wui.Span{Text: s, Size: gmenuFont})
		return w
	}
}

// menuOwned 报文件树里对着 owner 的菜单开着（那一行画描边）。
func menuOwned(ws *wsView, owner any) bool {
	return ws.menu.IsOpen() && ws.menu.Owner == owner
}

// gmenuRunChoice 执行上一帧之后在菜单里选了的项（在 root 的开头、建树之前），报选了没有。
func gmenuRunChoice(ws *wsView, c *wui.Context) bool {
	m := &ws.menu
	if !m.Chosen() {
		return false
	}
	m.RunChoice()
	c.Invalidate()
	return true
}

// gmenuView 画开着的菜单（在 root 里，所有东西之后）；chose 是这一帧开头执行了选中的项（gmenuRunChoice）。
func gmenuView(ws *wsView, requestFocus func(to app.FocusTarget), c *wui.Context, chose bool) {
	m := &ws.menu
	m.EndFrame() // 这一帧的树已经建完，能开菜单的地方都登记了
	if k := ws.menuKeyAt; k != nil {
		ws.menuKeyAt = nil
		// 只在有这样的元素时登记这两个键：别处照旧归 mygo（文本框的系统菜单）和文件树自己（openTreeMenuByKey）
		if !m.IsOpen() && (c.Shortcut(wui.Shift, wui.KeyF10) || c.Shortcut(0, wui.KeyContextMenu)) {
			root := c.Root().Bounds()
			gmenuMeasure(ws, c)
			ws.treeTip.Dismiss()
			m.OpenByKey(k.Owner, k.Build, k.X, k.Y, root.W, root.H, c.Now())
			c.Invalidate()
		}
	}
	if !m.IsOpen() {
		if ws.menuByKey && ws.menuShown > 0 && !chose {
			requestFocus(app.FocusFiles) // 键盘开的菜单没选就关了：键盘回到文件树
		}
		ws.menuShown, ws.menuByKey = 0, false
		return
	}
	root := c.Root().Bounds()
	gmenuMeasure(ws, c)
	m.Refresh(root.W, root.H)
	if !m.IsOpen() { // 建菜单的函数说对着的东西没了（见 PopMenu.Refresh）
		ws.menuShown, ws.menuByKey = 0, false
		c.Invalidate()
		return
	}
	now := c.Now()
	if wait := m.Tick(now); wait > 0 {
		c.After(wait)
	}
	t := c.Theme()
	wui.Overlay(c, func() {
		// 自己的 key：不然关掉以后同一处建的下一个 Overlay（比如选了一项弹出的出错框的底）会接着这一层的点击，当成点了它
		catcher := wui.Column(c.Key("treeMenu")).Absolute().Left(0).Top(0).Width(root.W).Height(root.H).Focusable().FocusRing(false)
		catcher.Label(i18n.T("右键菜单"))
		ws.menuShown++
		// 第一帧不拿键盘：mygo 在 Overlay 出现的那一帧（fn 跑完以后）记下当时有键盘的元素，接收层消失时把键盘还给它
		// （restoreFocus）。这一帧就 Focus 的话记下的是接收层自己，关了菜单键盘就没了着落。下一帧马上补上。
		if ws.menuShown > 1 {
			catcher.Focus()
		} else {
			c.Invalidate()
		}
		// 窗口不再是输入去的那个（切到别的窗口 / 应用）才关。不看接收层有没有键盘：窗口里别的元素会在按下时自己拿键盘
		// （列表），系统的浮层拿键盘时窗口也还活跃，这些时候菜单留着，下一帧接收层把键盘拿回来
		if ws.menuShown > 2 && !c.WindowActive() {
			m.Close()
			c.Invalidate()
		}
		// 项上标着的键（F2、⌥⏎、⌘⌫……）按了选那一项（同点它，对着右键的那一行）：键盘在菜单上，这些键原本只在
		// 文件树、搜索结果有键盘时才认，不由菜单接就成了摆设。登记在接收层上，排在窗口的同一个键前面；
		// 不带修饰键的回车、空格、方向键、Esc、退格归菜单自己（退格在下面菜单不接时再认）
		for _, k := range m.AccelKeys() {
			if k.Mods == 0 && menuNavKey(k.Key) {
				continue
			}
			catcher.OnShortcut(k.Mods, k.Key, func() { accel(m, c, k.Mods, k.Key) })
		}
		catcher.HandleInput(func(ev wui.InputEvent) bool {
			switch ev.Kind {
			case wui.InputPointerDown:
				b := ev.Button
				if b == 0 && ev.Mods&wui.Ctrl != 0 {
					b = 1 // ⌃点和右键一样
				}
				if b == 1 && !m.Contains(ev.X, ev.Y) {
					ws.treeTip.Dismiss()
					ws.menuByKey = false // 右键在别处开的新菜单是鼠标开的
				}
				return m.Down(ev.X, ev.Y, b, ev.Time)
			case wui.InputPointerUp:
				m.Up(ev.X, ev.Y, ev.Button, ev.Time)
			case wui.InputPointerMove:
				m.Move(ev.X, ev.Y, ev.Time)
			case wui.InputScroll:
				m.Scroll(ev.X, ev.Y, ev.DY)
			case wui.InputKeyDown:
				switch {
				case menuNavKey(ev.Key):
					// 菜单自己不接的（不筛选时的退格）是项上标着的 ⌫ 的话选那一项（搜索结果的"排除"）
					return m.Key(ev.Key, "", ev.Time) || ev.Mods == 0 && accel(m, c, 0, ev.Key)
				}
				return ev.Mods&(wui.Cmd|wui.Ctrl) == 0 // 菜单开着时别的键不落到底下（⌘ 的快捷键照旧）
			case wui.InputCommand: // 真窗口里 ⌘C ⌘V 由菜单栏"编辑"变成命令送来，不是按键
				if k, ok := editCommandKey(ev.Text); ok {
					return accel(m, c, wui.Cmd, k)
				}
				return false
			case wui.InputText:
				return m.Key(0, ev.Text, ev.Time)
			default:
				return false
			}
			return true
		})
		catcher.Children(func() {
			path := m.OpenPath()
			tipLv, tipIdx, why, tip := m.Tip(now)
			_, query, hint := m.Filter()
			for lv, l := range m.Levels() {
				open := -1
				if lv < len(path) {
					open = path[lv]
				}
				gmenuPanel(c, t, l, open, query, hint, func(i int) { m.Press(lv, i, now); c.Invalidate() })
				if tip && lv == tipLv {
					gmenuTip(c, t, l, tipIdx, why, root.W)
				}
			}
		})
	})
}

// accel 是 Grove 菜单开着时按了 mods+key：选标着这个键的那一项（PopMenu.Accel），下一帧执行。
func accel(m *uikit.PopMenu, c *wui.Context, mods wui.Modifiers, key wui.Key) bool {
	if !m.Accel(mods, key) {
		return false
	}
	c.Invalidate()
	return true
}

// menuNavKey 是 Grove 菜单自己用的键（不带修饰键时）：挪高亮、开关子菜单、选、关、筛选框里删字。
func menuNavKey(k wui.Key) bool {
	switch k {
	case wui.KeyEscape, wui.KeyUp, wui.KeyDown, wui.KeyLeft, wui.KeyRight, wui.KeyEnter, wui.KeySpace, wui.KeyBackspace:
		return true
	}
	return false
}

// editCommandKey 是菜单栏"编辑"送来的命令原本的键（⌘ 加它）：copy → C 之类。
func editCommandKey(cmd string) (wui.Key, bool) {
	switch cmd {
	case "copy":
		return wui.KeyC, true
	case "paste":
		return wui.KeyV, true
	case "cut":
		return wui.KeyX, true
	case "selectAll":
		return wui.KeyA, true
	}
	return 0, false
}

// gmenuHot 是高亮项（悬停、键盘挪到、开着子菜单的）的底和字：底是字色 8% 左右的淡填充，字色不变
// （实心的强调色块太重，侧栏里的行也是淡填充）。深色主题里同样的比例看着更淡，提一点。
func gmenuHot(t *wui.Theme) (bg, fg wui.Color) {
	if t.Dark {
		return t.Text.Alpha(0.1), t.Text
	}
	return t.Text.Alpha(0.08), t.Text
}

// contrast 是两个颜色的对比度（WCAG 的算法，1–21），不看透明度。
func contrast(a, b wui.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(c wui.Color) float64 {
	ch := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

// gmenuBg 是菜单面板的底色：浅色白、深色比卡片亮一档（raisedBg）。
func gmenuBg(t *wui.Theme) wui.Color { return raisedBg(t) }

// 面板是磨砂的（frost.go 的 frostMaterial）：窗口画在它底下的东西糊开，上面盖一层半透明的底色（gmenuTint）。

// gmenuTint 是盖在糊开的内容上的那层底色：gmenuBg 的颜色，浅色 44%、深色 60% 不透明。再透字就不清楚了：
// 底下是主题自己的底色时字（面板上的、高亮项上的）要够 4.5:1，底下是最坏的颜色（浅色主题底下全黑、深色主题底下全白，比如看图）时
// 也要够 3:1（TestGroveMenuTintContrast）。
// VS Code 风格照它的磨砂：menu.background（#FAFAFD / #202122）盖 frostAlpha()（设置里的浮层不透明度）。
func gmenuTint(t *wui.Theme) wui.Color {
	if vscode() {
		return vsOverlayBg(t).Alpha(frostAlpha())
	}
	if t.Dark {
		return gmenuBg(t).Alpha(0.60)
	}
	return gmenuBg(t).Alpha(0.44)
}

// gmenuFrosted 报面板要不要磨砂：系统开了“减少透明度”或“增强对比度”时不要（canFrost），用不透明的底色。
// 两种风格都磨砂：VS Code 风格照 VS Code 的 modernUIFrostedGlass（底色 80%），Grove 风格的底更透（gmenuTint）。
func gmenuFrosted(c *wui.Context) bool { return canFrost(c) }

// VS Code 风格的菜单照 VS Code 2026 的 menu.* 颜色：底 #FAFAFD（#202122），框 #E4E5E6（#2A2B2C），分隔线 #EEEEF1（#2A2B2C），
// 高亮项不照它的强调色淡底加框（描框会把字挤开一点，悬停时字像在跳）：只垫一层灰的半透明底（黑 8%，深色白 10%，同列表行的悬停），
// 不描框、字不换色。
func vsMenuLine(t *wui.Theme) wui.Color { return pick(t, wui.Hex("#e4e5e6"), wui.Hex("#2a2b2c")) }
func vsMenuSep(t *wui.Theme) wui.Color  { return pick(t, wui.Hex("#eeeef1"), wui.Hex("#2a2b2c")) }
func vsMenuHot(t *wui.Theme) wui.Color {
	return pick(t, wui.RGBA(0, 0, 0, 0x14/255.0), wui.RGBA(255, 255, 255, 0x1a/255.0))
}

// gmenuPanel 画一层：open 是这一层里开着子菜单的那项（高亮着）。l.Head 不为 0 的那层顶上钉着筛选框
// （query 是打的字，hint 是没字时的灰字），项在它下面滚。press 是无障碍树里按了第 i 项（读屏、按名字按；指针和键盘走接收层）。
func gmenuPanel(c *wui.Context, t *wui.Theme, l uikit.MenuLevel, open int, query, hint string, press func(i int)) wui.Element {
	r := l.Rect
	frosted := gmenuFrosted(c)
	vs := vscode()
	border, sep := t.Border.Alpha(0.9), t.Border.Alpha(0.5)
	if vs {
		border, sep = vsMenuLine(t), vsMenuSep(t)
	}
	panel := wui.Column(c).Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H).Radius(gmenuRadius).
		Border(1, border).Shadow(shadowMenu(t)).Clip().Role(wui.RoleMenu)
	switch {
	case frosted:
		panel.Material(frostMaterial{gmenuTint(t)}) // 糊开底下、按圆角盖半透明的底色，一层画完
	case vs:
		panel.Background(vsOverlayBg(t))
	default:
		panel.Background(gmenuBg(t))
	}
	items := func() {
		col := wui.Column(c).Absolute().Left(0).Top(-l.Scroll).Width(r.W).Padding(uikit.MenuPad)
		col.Children(func() {
			for i, it := range l.Items {
				if it.Sep {
					wui.Column(c).Height(uikit.MenuSepH).Shrink(0).Justify(wui.Center).Padding(0, 6).Children(func() {
						wui.Column(c).Height(1).Background(sep)
					})
					continue
				}
				hot := l.Hot == i || open == i
				if gmenuItem(c, t, it, hot, l.TextL()).Clicked() {
					press(i)
				}
			}
		})
	}
	panel.Children(func() {
		if l.Head == 0 {
			items()
			return
		}
		gmenuFilter(c, t, l, query, hint)
		wui.Column(c).Absolute().Left(0).Top(l.Head).Width(r.W).Height(r.H - l.Head).Clip().Children(items)
	})
	return panel
}

// gmenuFilter 画筛选框：放大镜、打的字（后面一根光标）或没字时的灰字，底下一条线和项隔开。
// 它不拿键盘（键盘在接收层上，打的字由 PopMenu.Key 收），只是把收到的字显示出来。
func gmenuFilter(c *wui.Context, t *wui.Theme, l uikit.MenuLevel, query, hint string) {
	label := hint
	if query != "" {
		label = i18n.Tf("筛选：%s", query)
	}
	row := wui.Row(c).Absolute().Left(0).Top(0).Width(l.Rect.W).Height(l.Head).AlignItems(wui.Center).
		Padding(0, uikit.MenuTextR, 0, uikit.MenuPad+uikit.MenuTextL0-2).Gap(6).Label(label)
	row.Children(func() {
		wui.Icon(c, iconSearch).FontSize(iconRow).TextColor(t.TextMuted).Shrink(0)
		wui.Row(c).Grow(1).MinWidth(0).AlignItems(wui.Center).Gap(1).Children(func() {
			if query != "" {
				wui.Text(c, query).FontSize(gmenuFont).TextColor(t.Text).SingleLine().Shrink(1).MinWidth(0)
			}
			wui.Column(c).Width(1).Height(15).Shrink(0).Background(t.Accent)
			if query == "" {
				wui.Text(c, hint).FontSize(gmenuFont).TextColor(t.TextMuted.Alpha(0.8)).SingleLine().Grow(1).MinWidth(0).Margin(0, 0, 0, 3)
			}
		})
	})
	wui.Column(c).Absolute().Left(0).Top(l.Head - 1).Width(l.Rect.W).Height(1).Background(t.Border.Alpha(0.6))
}

// gmenuItem 画一项；textL 是字左边留的（这一层有勾选项时留出勾的位置，见 MenuLevel.TextL）。
func gmenuItem(c *wui.Context, t *wui.Theme, it uikit.MenuEntry, hot bool, textL float32) wui.Element {
	fg, muted := t.Text, t.TextMuted
	row := wui.Row(c).Height(uikit.MenuItemH).Shrink(0).AlignItems(wui.Center).Radius(gmenuItemRad).
		Padding(0, uikit.MenuTextR, 0, 0).Label(it.Label)
	switch {
	case it.Disabled:
		fg, muted = t.TextMuted.Alpha(0.6), t.TextMuted.Alpha(0.45)
		row.Disabled(true)
	case it.Danger:
		fg, muted = t.Danger, t.Danger.Alpha(0.7)
		if hot {
			row.Background(t.Danger.Alpha(0.14))
		}
	case hot && vscode():
		row.Background(vsMenuHot(t))
	case hot:
		bg, text := gmenuHot(t)
		row.Background(bg)
		fg = text
	}
	switch {
	case it.HasSub:
		row.Role(wui.RoleMenuItem)
	case it.Checked:
		row.Role(wui.RoleMenuItemCheckBox).Checked(true)
	default:
		row.Role(wui.RoleMenuItem)
	}
	row.Children(func() {
		wui.Row(c).Width(textL).Shrink(0).Justify(wui.Center).Children(func() {
			if it.Checked {
				wui.Icon(c, iconCheck).FontSize(iconInline).TextColor(fg)
			}
		})
		wui.Text(c, it.Label).FontSize(gmenuFont).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
		if it.Keys != "" {
			wui.Text(c, it.Keys).FontSize(gmenuFont).TextColor(muted).SingleLine().Shrink(0).Margin(0, 0, 0, uikit.MenuKeysGap)
		}
		if it.HasSub {
			wui.Row(c).Width(uikit.MenuArrowW).Shrink(0).Justify(wui.End).Children(func() {
				wui.Icon(c, iconChevronRight).FontSize(iconInline).TextColor(muted)
			})
		}
	})
	return row
}

// gmenuTip 是灰着的项的原因：画在那项右边（右边放不下画在左边），和树行提示一样的反色小块。
func gmenuTip(c *wui.Context, t *wui.Theme, l uikit.MenuLevel, i int, why string, winW float32) {
	r := l.Rect
	y := r.Y + l.ItemY(i) - l.Scroll
	w := min(t.Space(80), winW/2)
	x := r.X + r.W + 4
	tip := wui.Column(c).Absolute().Top(y).MaxWidth(w).PassThrough().Role(wui.RoleTooltip)
	if x+w > winW && r.X-w-4 >= 0 {
		tip.Right(winW - r.X + 4)
	} else {
		tip.Left(x)
	}
	tipStyle(t, tip)
	tip.Children(func() { wui.Text(c, why).PassThrough() })
}
