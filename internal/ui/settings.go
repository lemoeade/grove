package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/workspace"
)

// 设置窗口的分组（settingsPages 的下标）。
const (
	pageLook = iota
	pageLang
	pageEditor
	lspPage // 语言服务器（lspsettings.go）
	pageFormat
	pageSnippets
	pageTree
	pageGit
	pageTerm
	keysPage // 快捷键（keybind.go）
	pageUpdates
)

// 别处要翻到的几页的名字（中文原文）；“语言服务器”那页是 lspPageName。
const (
	formatPageName = "格式化和检查"
	termPageName   = "终端"
)

// openSettings 打开设置窗口，翻到名为 page 的那一页。
func openSettings(proc *app.Process, act execActs, page string) {
	proc.WantSettingsPage(page) // 设置窗口下一帧取走（app.Process.TakeSetting）
	act.Exec("app.settings")
}

// settingsPages 是设置窗口左边侧栏的分组：先是整个窗口的，再是写代码的几组挨着，然后是工作台的各块，最后是快捷键和更新。
// settingsPageIcons 是每组前面的图标，一一对应。
var (
	settingsPages     = []string{"外观", "语言", "编辑器", lspPageName, formatPageName, "片段", "文件树", "Git", termPageName, "快捷键", "更新"}
	settingsPageIcons = []*wui.SVG{iconPalette, iconGlobe, iconType, iconCode, iconOutput, iconBraces, iconFiles, iconBranch, iconTerminal, iconKeyboard, iconFetch}
)

const (
	settingsNavW    = 192         // 设置窗口左边侧栏的宽
	settingsNavRowH = stripHeight // 侧栏一行的高
	setPageX        = 24          // 右边一页左右的空白
	setPageW        = 720         // 一页最宽多少：窗口再宽，名字和它的控件也不离得太远
	settingCtlW     = 240         // 右边一列下拉、数字、文字框都这么宽，左右两边都对齐；开关靠右
)

// sideWindow 是工作台以外的窗口（设置、关于）的内容：底是主题的底色；外观、语言变了 build 整个重建，别的 build 里自己跟。
func sideWindow(settings func() *workspace.Settings, zoom func() float32, build func()) {
	setupWindow(settings, zoom)
	wui.Current().Root().Style(s.Background(s.Palette.Background))
	wui.DynamicOn(read(func() lookKey { return lookKeyOf(settings()) }).Get, func(lookKey) { build() })
}

// settingsForm 是开着的设置窗口的状态：SettingsView 每开一次窗口建一份，挂在 Process 的设置窗口槽上（设置窗口一个进程
// 只有一个；测试从槽上取，看展开了哪些、表里填着什么）。换了外观、语言整个窗口重建，这里的都留着。只在主线程上用。
type settingsForm struct {
	t        settingsTable // 改的是哪一份、改完怎么办
	rows     []settingRow  // 各页的项，照画的次序（语言服务器页的在 lspSettings.rows，快捷键页是另一张表）
	page     *wui.Signal[int]
	query    *wui.Signal[string] // 搜索框里的字（不记：关了设置窗口再开是空的）
	only     *wui.Signal[bool]   // 只看改过的（⋯ 里勾上的）
	scroll   *wui.ScrollState    // 这一组滚到哪；换一组从顶上看起
	scrollAt settingsAt
	found    settingsFound
	focus    string                       // 键盘在哪个控件上（keep 的 key，搜索框是 "search"），窗口重建后还给它
	want     settingKey                   // 要翻到的那一项（goTo），画到它时用掉
	asked    *wui.Signal[int]             // goTo 过几次：已经在那一页上时也重画
	jump     bool                         // 正在画要翻到的那一项
	keys     keysView                     // 快捷键页
	lsp      lspPageState                 // 语言服务器页
	tables   map[string]*wui.Signal[bool] // 每种语言一行的那两张表（按设置键）展没展开这个工作区里没有的语言
}

// tableOpen 是键为 key 的那张表展没展开。
func (sf *settingsForm) tableOpen(key string) *wui.Signal[bool] {
	if sf.tables[key] == nil {
		sf.tables[key] = wui.NewSignal(false)
	}
	return sf.tables[key]
}

// settingsAt 是右边现在是什么：一组，或者各组里挑出来的（搜索结果、改过的）。
type settingsAt struct {
	page         int
	search, only bool
}

// picked 是挑出来的，不是一组。
func (at settingsAt) picked() bool { return at.search || at.only }

func newSettingsForm() *settingsForm {
	return &settingsForm{page: wui.NewSignal(0), asked: wui.NewSignal(0), query: wui.NewSignal(""), only: wui.NewSignal(false), keys: newKeysView(), tables: map[string]*wui.Signal[bool]{},
		lsp: lspPageState{open: map[string]bool{}, forms: map[string]*lspForm{}, cmds: map[string]*lspCmdDraft{}}}
}

// settingsFormOf 是 proc 上开着的设置窗口的状态；还没开过为 nil。
func settingsFormOf(proc *app.Process) *settingsForm {
	sf, _ := (*proc.SettingsViewSlot()).(*settingsForm)
	return sf
}

// at 是右边现在是什么（跟着信号）。
func (sf *settingsForm) at() settingsAt {
	if at := (settingsAt{search: sf.q() != "", only: sf.only.Get()}); at.picked() {
		return at
	}
	return settingsAt{page: sf.page.Get()}
}

// q 是搜索词：小写、去掉了首尾空白（跟着信号）。
func (sf *settingsForm) q() string { return strings.ToLower(strings.TrimSpace(sf.query.Get())) }

// show 翻到名为 want 的那一组（中文原文，空的不动），清掉搜索和“只看改过的”。
func (sf *settingsForm) show(want string) {
	if i := slices.Index(settingsPages, want); i >= 0 {
		sf.page.Set(i)
		sf.query.Set("")
		sf.only.Set(false)
	}
}

// goTo 翻到 at 那一页；说了是哪一项的，滚到那一项（draw），已经在那一页上也滚。
func (sf *settingsForm) goTo(at app.SettingAt) {
	sf.show(at.Page)
	if i := slices.Index(settingsPages, at.Page); i >= 0 && at.Label != "" {
		sf.want = settingKey{i, at.Label}
		sf.asked.Set(sf.asked.Peek() + 1)
	}
}

// draw 画 r 这一项。是要翻到的那一项（goTo）时滚到中间，名字加粗，键盘给它的控件：看得出是哪一项，接着就能改。
func (sf *settingsForm) draw(r settingRow) {
	if sf.want != (settingKey{r.Page, r.Label}) {
		r.Draw(sf.field(r, false))
		return
	}
	sf.want, sf.focus = settingKey{}, fieldKey(r)
	sf.jump = true
	wui.Column().Children(func() { r.Draw(sf.field(r, true)) }).ScrollIntoView(wui.ScrollIntoViewOptions{Align: s.Center})
	sf.jump = false
}

// keep 记着键盘在不在控件 el（key 是它的名字）上：换外观、强调色、语言时整个窗口重建，建到同一个控件时把键盘还给它。
func (sf *settingsForm) keep(key string, el wui.Element) {
	if sf.focus == key && sf.jump { // 滚到哪由 draw 定；用鼠标点过来的也画焦点环
		el.Focus(wui.FocusOptions{PreventScroll: true, FocusVisible: true})
	} else if sf.focus == key {
		el.Focus()
	}
	wui.Watch(el.FocusWithin, func(on, _ bool) {
		if on {
			sf.focus = key
		} else if sf.focus == key {
			sf.focus = ""
		}
	})
}

// SettingsView 是设置窗口（⌘,）的内容：左边侧栏是搜索框（⌘F 到框里，Esc 清空）和一组一行的分组，右边是这一组的标题和
// 设置；搜着的时候是所有组里对得上的几项，按组分开。改了马上生效（主窗口、开着的终端跟着变），并存进 state.json。
// 搜索框旁边的 ⋯ 是只看改过的、编辑 JSON、导出、导入、恢复默认。快捷键那一页在 keybind.go，搜索时对得上的命令也列出来。
// 在这里问的、出的错和提示都画在这个窗口里（app 的 settingsWin）。
func SettingsView(a *app.App) func() {
	sf := newSettingsForm()
	*a.W.Proc.SettingsViewSlot() = sf // 开一次窗口一份：再开是新的（展开的服务器、填了一半的表不留）
	a.Prefs().SetKeyRecording(false)  // 上一个窗口录着键时关掉，菜单快捷键没还回来的话这里还回去
	toMain := func() {                // 回到工作台窗口（设置和快捷键的 JSON 在那边编辑）
		if a.W.Win != nil {
			a.W.Win.Focus()
		}
	}
	wanted := func() { sf.goTo(a.W.Proc.TakeSetting()) } // 别处要翻到某一页（状态栏的"语言服务器设置…"）、某一项（命令面板）
	return func() {
		wanted()
		live(nil, nil, func(h *winHook) {
			a.Win().SettingsShown(h.changed)
			wui.OnCleanup(func() { a.Win().SettingsShown(nil) })
			onBeat(wanted)
			sideWindow(a.W.Settings, a.Prefs().ZoomFactor, func() {
				t := settingsTable{set: a.SettingsInput(), done: a.Prefs().SettingsChanged, act: a.Prefs()}
				sf.t = t
				sf.rows = settingsSource{t: t, win: a.W, prefs: a.Prefs(), hist: a.Hist(), lsp: a.LSP(), probs: a.Probs(), tree: a.Tree(), term: a.Term(),
					current: func() *app.Repo { return a.Ws.Current() }, checkUpdates: a.Space().CheckUpdates}.rows(sf.tableOpen)
				lsp := lspSettings{sf: sf, t: t, proc: a.W.Proc, act: a.LSP(), app: a}
				say := copyAndSay(a.W.Proc, a)
				keys := keysPane{v: sf.keys, set: t.set, act: a.Prefs(), update: a.W.Update, toMain: toMain, copy: say}
				sf.found = settingsFound{hits: sf.hits(lsp), cmds: keys.hits(sf.q, sf.only.Get)}
				wui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
					sf.nav(t.set, func(m menu) { sf.menu(m, a.W, a.Prefs(), toMain) })
					wui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { sf.pane(a.LSP().Snippets, lsp, keys) })
				})
				keys.recorder()
				settingsDialogs(a.Win(), say)
			})
			sayings(h, func() float32 { return setPageX }, a.TakeSaidAtSettings)
			onBeat(func() { sf.lsp.flushCmds(a.LSP().LSPSetCommand) })
		})
	}
}

// settingsSource 是造各页的项要的东西。设置窗口拿它画，工作台窗口拿它给命令面板列（refs）。
type settingsSource struct {
	t            settingsTable
	win          *app.Window
	prefs        app.PrefsMod
	hist         app.HistMod
	lsp          langclient.Mod
	probs        problems.Mod
	tree         app.TreeMod
	term         app.TermMod
	current      func() *app.Repo
	checkUpdates func()
}

// rows 是各页的项，照画的次序（语言服务器页的在 lspSettings.rows）。open 是每种语言一行的那两张表展没展开，只在画的时候用。
func (src settingsSource) rows(open func(key string) *wui.Signal[bool]) []settingRow {
	rows := slices.Concat(
		lookRows(src.t, src.prefs.SetZoom),
		langRows(src.t),
		editorRows(src.t, src.win.Hooks(), src.hist),
		formatRows(src.t, src.lsp.ExtraFormatterLangs, src.probs.ExtraLinterLangs, src.tree, open),
		snippetRows(src.lsp),
		treeRows(src.t),
		gitRows(src.t, src.current, src.prefs.GitAuthor),
		termRows(src.t, src.win, src.term, src.prefs.TermDaemonChanged),
		updateRows(src.win.Proc, src.win.Update, src.checkUpdates),
	)
	inBlocks(rows)
	return rows
}

// refs 是设置窗口里的各项，给命令面板找：在哪一页、叫什么、现在的值。不画，只列。
func (src settingsSource) refs() []app.SettingRef {
	rows := byPage(src.rows(func(string) *wui.Signal[bool] { return nil }), lspSettings{t: src.t, act: src.lsp}.rows())
	out := make([]app.SettingRef, len(rows))
	for i, r := range rows {
		out[i] = app.SettingRef{SettingAt: app.SettingAt{Page: settingsPages[r.Page], Label: r.Label}, Name: cmp.Or(workspace.SettingLabel(r.Key), r.Label), Value: r.Value}
	}
	return out
}

// menu 是搜索框旁边的 ⋯。
func (sf *settingsForm) menu(m menu, win *app.Window, act app.PrefsMod, toMain func()) {
	only := sf.only.Peek()
	m.Item(i18n.T("只看改过的")).Checked(only).Do(func() { sf.only.Set(!only) })
	m.Separator()
	m.Item(i18n.T("编辑 JSON…")).Do(func() {
		win.Update(act.OpenSettingsDoc)
		toMain()
	})
	m.Separator()
	m.Item(i18n.T("导出…")).Do(func() { act.ExportSettings(win.Main.SettingsWin) })
	m.Item(i18n.T("导入…")).Do(func() { act.ImportSettings(win.Main.SettingsWin) })
	m.Separator()
	m.Item(i18n.T("恢复默认…")).Do(func() { win.Update(act.ResetSettings) })
}

// nav 是左边侧栏：搜索框和 ⋯，下面一组一行（图标 + 名字）；搜着、只看改过的时候哪一行都不亮，右边写着这一组有几项，没有的
// 变淡，点一行清掉搜索、去那一组。
func (sf *settingsForm) nav(set *workspace.Settings, more func(menu)) {
	t := theme()
	wui.Column().Style(s.Width(settingsNavW), s.NoShrink(true), s.Padding(12), s.Gap(2), s.Background(sideBg(t)),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(t.Border)).Children(func() {
		wui.Row().Style(s.Gap(4), s.Align(s.Center), s.Margin(0, 0, 8, 0)).Children(func() {
			box := searchBox(sf.query, i18n.T("搜索设置"), i18n.T("搜索")).Tooltip(i18n.T("在所有分组里找设置，名字、说明都算，中英文都行（⌘F）"))
			sf.keep("search", box)
			wui.Shortcut(wui.Cmd, wui.KeyF, func() { box.Focus() })
			menuButton(iconButton(iconMore, i18n.T("更多"), func() {}), more)
		})
		wui.Column().Style(s.Gap(2)).Label(i18n.T("设置分组")).Children(func() {
			for i, p := range settingsPages {
				settingsNavRow(set.SolidSelection, settingsPageIcons[i], i18n.T(p), func() bool { return sf.at() == settingsAt{page: i} }, func() int {
					if !sf.at().picked() {
						return -1
					}
					return sf.found.count(i)
				}, func() { sf.show(p) })
			}
		})
	})
}

// settingsNavRow 是设置侧栏的一行：图标和分组名，选中的照“选中行用淡底”画（淡底是中性的灰，solid 是强调色的块），
// 悬停一层淡灰。右边写着挑出来几项（hits；-1 是没在挑）。是按钮（Tab 能按到，读屏念名字和几项）。
func settingsNavRow(solid bool, ic *wui.SVG, name string, sel func() bool, hits func() int, fn func()) {
	t := theme()
	f := rowFills(t)
	on, n := wui.NewMemo(sel), wui.NewMemo(hits)
	count := func() string {
		if n.Get() <= 0 {
			return ""
		}
		return strconv.Itoa(n.Get())
	}
	b := wui.ButtonBase().Label(name).Description(func() string {
		if n.Get() < 0 {
			return ""
		}
		return i18n.Tn("%d 项", n.Get())
	}).Style(s.Height(settingsNavRowH), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.Radius(ctlRadius),
		s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			switch {
			case n.Get() == 0:
				return s.Of(s.TextColor(faintInk(t)), s.Hover(s.Background(f.hover)), s.Pressed(s.Background(gray(t, grayPress))))
			case !on.Get():
				return s.Of(s.TextColor(t.Text), s.Hover(s.Background(f.hover)), s.Pressed(s.Background(gray(t, grayPress))))
			case solid:
				return s.Of(s.TextColor(t.AccentText), s.Background(t.Accent))
			}
			return s.Of(s.TextColor(t.Text), s.Background(f.selected))
		}))
	b.OnClick(fn).Children(func() {
		wui.Icon(ic).Style(s.FontSize(iconRow), s.TextColor(func() s.Color {
			switch {
			case n.Get() == 0:
				return faintIcon(t)
			case !on.Get():
				return t.TextMuted
			case solid:
				return t.AccentText
			}
			return t.Text
		}))
		wui.Text(name).Style(s.FontSize(bodyFont), s.SingleLine(true), s.MinWidth(0), s.Grow(1), s.Dynamic(func() s.Attr {
			if on.Get() {
				return s.FontWeight(500)
			}
			return s.Attr{}
		}))
		wui.Text(count).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true), s.NoShrink(true))
	})
}

// title 是右边的标题：这一组的名字，或者挑的是什么、一共几项。
func (sf *settingsForm) title() string {
	at := sf.at()
	if !at.picked() {
		return i18n.T(settingsPages[at.page])
	}
	n, q := sf.found.total(), search.Clip(strings.TrimSpace(sf.query.Get()), 30) // 字号 20，窗口最窄时一行放得下
	switch {
	case at.search && at.only:
		return i18n.Tn("“%s”：改过的 %d 项", q, n)
	case at.search:
		return i18n.Tn("“%s”：%d 项", q, n)
	case n == 0:
		return i18n.T("改过的设置")
	}
	return i18n.Tn("改过的设置：%d 项", n)
}

// pane 是右边：标题，下面这一组的设置（搜着、只看改过的时候是所有组里挑出来的）。
func (sf *settingsForm) pane(snips func() *snippets.Set, lsp lspSettings, keys keysPane) {
	wui.Text(sf.title).Style(s.FontSize(headFont), s.FontWeight(600), s.TextColor(s.Palette.Text), s.Padding(16, setPageX, 8), s.NoShrink(true), s.SingleLine(true))
	type showing struct {
		at    settingsAt
		asked int
	}
	wui.DynamicOn(func() showing { return showing{sf.at(), sf.asked.Get()} }, func(now showing) {
		at := now.at
		if at == (settingsAt{page: keysPage}) {
			keys.page()
			return
		}
		if sf.scroll == nil || sf.scrollAt != at {
			sf.scroll, sf.scrollAt = wui.NewScrollState(), at
			if sf.focus != "search" { // 原来那一页的控件没了
				sf.focus = ""
			}
		}
		wui.ScrollView().TrackScroll(sf.scroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			wui.Column().Style(s.Padding(4, setPageX, 24), s.Gap(16), s.MaxWidth(setPageW+2*setPageX)).Children(func() {
				if at.picked() {
					sf.results(lsp, keys)
				} else {
					sf.group(at.page, snips, lsp)
				}
			})
		})
	})
}

// termPageNote 是终端页最上面的一句：哪些改了马上换，哪些要等新开的终端。
const termPageNote = "字体、字号、配色、位置和选中即复制改了马上换；别的新开的终端才用，开着的要按“重新启动终端”。"

// group 是一组的设置，和它的说明：讲整页的一句在最上面，讲一张表怎么写的在表底下。
func (sf *settingsForm) group(page int, snips func() *snippets.Set, lsp lspSettings) {
	note := func(text func() string) {
		wui.Text(read(text)).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted))
	}
	if page == lspPage {
		lsp.page()
		note(func() string { return i18n.T(lspFoot) })
		return
	}
	if page == pageTerm {
		note(func() string { return i18n.T(termPageNote) })
	}
	sf.cards(page, false)
	switch page {
	case pageFormat:
		note(formatterFootText)
		sf.cards(page, true)
		note(lintFootText)
	case pageSnippets:
		h := hook()
		remake(func() *snippets.Set { // 重读了换一份新的
			h.wakeIn(time.Second) // 片段目录在后台看，读好了只告诉工作台窗口
			return snips()
		}, snippetTables)
	}
}

// afterFoot 是画在这一页底下那段说明后面、另起一组的几项（“格式化和检查”页的检查两项）：说明各管各的那张表。
var afterFoot = map[string]bool{"保存时检查": true, "检查命令": true}

// cards 画一组（after：格式化那段说明后面的检查那组，afterFoot）：一块一块圆角底，块里一行一项、细线隔开。
func (sf *settingsForm) cards(page int, after bool) {
	var groups [][]settingRow
	for _, r := range sf.rows {
		if r.Page != page || afterFoot[r.Label] != after {
			continue
		}
		if n := len(groups); n == 0 || groups[n-1][0].Block != r.Block {
			groups = append(groups, nil)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], r)
	}
	for _, rs := range groups {
		settingsCard(rs[0].Block, func() {
			for i, r := range rs {
				if i > 0 {
					settingsSep()
				}
				sf.draw(r)
			}
		})
	}
}

// settingsCard 是设置里的一块：上面灰的小标题（title 是中文原文或者名字，空的不写），下面一块圆角底，body 画里面的行。
func settingsCard(title string, body func()) {
	t := theme()
	wui.Column().Style(s.Gap(6)).Children(func() {
		if title != "" {
			wui.Text(i18n.T(title)).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(t.TextMuted))
		}
		groupCard().Children(body)
	})
}

// groupCard 是把几行圈在一起的一块（设置的一组、起始页的一段、关于里的版本）：淡灰的底、一道线、圆角。
func groupCard() wui.Element {
	t := theme()
	return wui.Column().Style(s.Radius(cardRadius), s.Background(gray(t, grayRow)), s.BorderWidth(1), s.BorderColor(lineColor(t)))
}

// setPadX 是一组里每行左右的留白。
const setPadX = 12

// settingsSep 是一块里两项之间的细线（两头空 12，和行里的字对齐）。
func settingsSep() {
	wui.Box().Style(s.Height(1), s.Margin(0, setPadX), s.Background(lineColor(theme())))
}

// changed 是 r 改过：和默认的不一样。
func (sf *settingsForm) changed(r settingRow) bool {
	if r.Changed != nil {
		return r.Changed()
	}
	return r.Key != "" && workspace.SettingChanged(sf.t.set, r.Key)
}

// settingsGroups 是一页怎么分块：从这一项起另起一块，值是块上面的小标题（中文原文）。有几块的页每块都有标题，
// 只有一块的页一个也不写，和页的标题说的是一件事（TestSettingsGroups）。
var settingsGroups = map[settingKey]string{
	{pageLook, "主题"}: "颜色", {pageLook, "界面缩放"}: "界面", {pageLook, "渲染 Mermaid 图和公式"}: "Markdown",
	{pageEditor, "字体"}: "文字", {pageEditor, "软换行"}: "显示", {pageEditor, "敲字时提示补全"}: "敲字", {pageEditor, "自动保存"}: "保存", {pageEditor, "记下每次保存"}: "本地历史",
	{pageFormat, "保存时格式化"}: "格式化", {pageFormat, "保存时检查"}: "检查",
	{pageTree, "文件树跟随当前文件"}: "显示", {pageTree, "显示被忽略的文件"}: "列出什么",
	{pageGit, "拉取方式"}: "同步", {pageGit, "在 Git 栏显示工作树"}: "显示", {pageGit, "作者名字"}: "作者", {pageGit, "自建的 Git 网站"}: "在网页打开",
	{pageTerm, "Shell"}: "启动", {pageTerm, "字体"}: "外观", {pageTerm, "回滚"}: "行为", {pageTerm, "关掉窗口后终端继续在后台运行"}: "后台", {pageTerm, "agent 命令"}: "Agent",
}

// inBlocks 照 settingsGroups 给每一项写上它在哪一块。
func inBlocks(rows []settingRow) {
	for i, r := range rows {
		if title, ok := settingsGroups[settingKey{r.Page, r.Label}]; ok {
			rows[i].Block = title
		} else if i > 0 && rows[i-1].Page == r.Page {
			rows[i].Block = rows[i-1].Block
		}
	}
}

// settingKey 是一组里的一项（名字是中文原文）。
type settingKey struct {
	page  int
	label string
}
