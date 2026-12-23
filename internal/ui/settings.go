package ui

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/workspace"
)

// 设置窗口的分组（settingsPages 的下标）。
const (
	pageLook = iota
	pageEditor
	pageFormat
	pageTree
	pageTerm
	pageGit
	pageSnippets
	pageLang
	lspPage // 语言服务器（lspsettings.go）
	pageUpdates
	keysPage // 快捷键（keybind.go）
)

// 别处要翻到的几页的名字（中文原文）；“语言服务器”那页是 lspPageName。
const (
	formatPageName = "格式化"
	termPageName   = "终端"
)

// openSettings 打开设置窗口，翻到名为 page 的那一页。
func openSettings(proc *app.Process, act execActs, page string) {
	proc.WantSettingsPage(page) // 设置窗口下一帧取走（app.Process.TakeSettingsPage）
	act.Exec("app.settings")
}

// settingsPages 是设置窗口左边侧栏的分组；settingsPageIcons 是每组前面的图标，一一对应。
var (
	settingsPages     = []string{"外观", "编辑器", formatPageName, "文件树", termPageName, "Git", "片段", "语言", lspPageName, "更新", "快捷键"}
	settingsPageIcons = []*wui.SVG{iconPalette, iconType, iconOutput, iconFiles, iconTerminal, iconBranch, iconBraces, iconGlobe, iconCode, iconFetch, iconKeyboard}
)

const (
	settingsNavW    = 184         // 设置窗口左边侧栏的宽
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
	focus    string       // 键盘在哪个控件上（keep 的 key，搜索框是 "search"），窗口重建后还给它
	keys     keysView     // 快捷键页
	lsp      lspPageState // 语言服务器页
}

// settingsAt 是右边现在是什么：一组，或者各组里挑出来的（搜索结果、改过的）。
type settingsAt struct {
	page         int
	search, only bool
}

// picked 是挑出来的，不是一组。
func (at settingsAt) picked() bool { return at.search || at.only }

func newSettingsForm() *settingsForm {
	return &settingsForm{page: wui.NewSignal(0), query: wui.NewSignal(""), only: wui.NewSignal(false), keys: newKeysView(),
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

// keep 记着键盘在不在控件 el（key 是它的名字）上：换外观、强调色、语言时整个窗口重建，建到同一个控件时把键盘还给它。
func (sf *settingsForm) keep(key string, el wui.Element) {
	if sf.focus == key {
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
// 搜索框旁边的 ⋯ 是只看改过的、编辑 JSON、导出、导入、恢复默认。最后一页是快捷键（keybind.go），搜索时对得上的命令也列出来。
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
	wanted := func() { sf.show(a.W.Proc.TakeSettingsPage()) } // 别处要翻到某一页（状态栏的"语言服务器设置…"）
	return func() {
		wanted()
		live(nil, nil, func(h *winHook) {
			a.Win().SettingsShown(h.changed)
			wui.OnCleanup(func() { a.Win().SettingsShown(nil) })
			onBeat(wanted)
			sideWindow(a.W.Settings, a.Prefs().ZoomFactor, func() {
				t := settingsTable{set: a.SettingsInput(), done: a.Prefs().SettingsChanged, act: a.Prefs()}
				sf.t = t
				sf.rows = slices.Concat(
					lookRows(t, a.Prefs().SetZoom),
					editorRows(t, a.W.Hooks(), a.Hist()),
					formatRows(t, a.LSP().ExtraFormatterLangs, a.Probs().ExtraLinterLangs),
					treeRows(t),
					termRows(t, a.W, a.Term(), a.Prefs().TermDaemonChanged),
					gitRows(t, func() *app.Repo { return a.Ws.Current() }),
					snippetRows(a.LSP()),
					langRows(t),
					updateRows(a.W.Proc, a.W.Update, a.Space().CheckUpdates),
				)
				lsp := lspSettings{sf: sf, t: t, proc: a.W.Proc, act: a.LSP(), app: a}
				keys := keysPane{v: sf.keys, set: t.set, act: a.Prefs(), update: a.W.Update, toMain: toMain}
				wui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
					sf.nav(t.set, func(m menu) { sf.menu(m, a.W, a.Prefs(), toMain) })
					wui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { sf.pane(a.LSP().Snippets, lsp, keys) })
				})
				keys.recorder()
				settingsDialogs(a.Win(), copyAndSay(a.W.Proc, a))
			})
			sayings(h, setPageX, a.TakeSaidAtSettings)
			onBeat(func() { sf.lsp.flushCmds(a.LSP().LSPSetCommand) })
		})
	}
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

// nav 是左边侧栏：搜索框和 ⋯，下面一组一行（图标 + 名字）；搜着、只看改过的时候哪一行都不亮，点一行清掉搜索、去那一组。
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
				settingsNavRow(set.SolidSelection, settingsPageIcons[i], i18n.T(p), func() bool { return sf.at() == settingsAt{page: i} }, func() { sf.show(p) })
			}
		})
	})
}

// settingsNavRow 是设置侧栏的一行：图标和分组名，选中的照“选中行用淡底”画（淡底是中性的灰，solid 是强调色的块），
// 悬停一层淡灰。是按钮（Tab 能按到，读屏念名字）。
func settingsNavRow(solid bool, ic *wui.SVG, name string, sel func() bool, fn func()) {
	t := theme()
	f := rowFills(t)
	on := wui.NewMemo(sel)
	b := wui.ButtonBase().Label(name).Style(s.Height(settingsNavRowH), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.Radius(ctlRadius),
		s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			switch {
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
			case !on.Get():
				return t.TextMuted
			case solid:
				return t.AccentText
			}
			return t.Text
		}))
		wui.Text(name).Style(s.FontSize(bodyFont), s.SingleLine(true), s.MinWidth(0), s.Dynamic(func() s.Attr {
			if on.Get() {
				return s.FontWeight(500)
			}
			return s.Attr{}
		}))
	})
}

// pane 是右边：这一组的标题，下面这一组的设置（搜着的时候是“搜索结果”和所有组里对得上的，只看改过的时候是改过的）。
func (sf *settingsForm) pane(snips func() *snippets.Set, lsp lspSettings, keys keysPane) {
	wui.Text(func() string {
		switch at := sf.at(); {
		case at.search:
			return i18n.T("搜索结果")
		case at.only:
			return i18n.T("改过的设置")
		default:
			return i18n.T(settingsPages[at.page])
		}
	}).Style(s.FontSize(headFont), s.FontWeight(600), s.TextColor(s.Palette.Text), s.Padding(16, setPageX, 8), s.NoShrink(true), s.SingleLine(true))
	wui.DynamicOn(sf.at, func(at settingsAt) {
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

// group 是一组的设置，和底下的说明。
func (sf *settingsForm) group(page int, snips func() *snippets.Set, lsp lspSettings) {
	foot := func(text func() string) {
		wui.Text(read(text)).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted))
	}
	if page == lspPage {
		lsp.page()
		foot(func() string { return i18n.T(lspFoot) })
		return
	}
	sf.cards(page, false)
	switch page {
	case pageFormat:
		foot(formatterFootText)
		sf.cards(page, true)
		foot(lintFootText)
	case pageTerm:
		foot(func() string {
			return i18n.T("Shell、回滚大小、光标闪烁、⌥ 作为 Meta 键和后台运行新开的终端才用（开着的按“重新启动终端”）；字体、配色和选中即复制马上换。")
		})
	case pageSnippets:
		h := hook()
		remake(func() *snippets.Set { // 重读了换一份新的
			h.wakeIn(time.Second) // 片段目录在后台看，读好了只告诉工作台窗口
			return snips()
		}, snippetTables)
	}
}

// afterFoot 是画在这一页底下那段说明后面、另起一组的几项（格式化页的检查两项）：说明各管各的那张表。
var afterFoot = map[string]bool{"保存时检查": true, "检查命令": true}

// matches 是这一项对不对得上搜索词 q（小写、去掉了首尾空白）：名字、说明、所在分组的名字，中文原文或英文译文里有 q 就算，
// 不分大小写；没有搜索词都算。label 是名字对上了（名字加粗）。
func (r settingRow) matches(q string) (hit, label bool) {
	has := func(s string) bool {
		return q != "" && s != "" && (strings.Contains(strings.ToLower(s), q) || strings.Contains(strings.ToLower(i18n.English()[s]), q))
	}
	label = has(r.Label)
	return q == "" || label || has(r.Desc) || has(settingsPages[r.Page]), label
}

// cards 画一组（after：格式化页底下那段说明后面的检查那组，afterFoot）：一块一块圆角底，块里一行一项、细线隔开。
func (sf *settingsForm) cards(page int, after bool) {
	var groups [][]settingRow
	var titles []string
	for _, r := range sf.rows {
		if r.Page != page || afterFoot[r.Label] != after {
			continue
		}
		if title, ok := settingsGroups[settingKey{page, r.Label}]; ok || len(groups) == 0 {
			groups, titles = append(groups, nil), append(titles, title)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], r)
	}
	for g, rs := range groups {
		settingsCard(titles[g], func() {
			for i, r := range rs {
				if i > 0 {
					settingsSep()
				}
				r.Draw(sf.field(r, false))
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

// settingHit 是搜索结果里的一项：哪一组的哪一项，名字对没对上，是不是这一组里的第一项（上面没有线）。
type settingHit struct {
	page        int
	label       string
	bold, first bool
}

// changed 是 r 改过：和默认的不一样。
func (sf *settingsForm) changed(r settingRow) bool {
	if r.Changed != nil {
		return r.Changed()
	}
	return r.Key != "" && workspace.SettingChanged(sf.t.set, r.Key)
}

// results 是搜着、只看改过的时候的设置：所有分组里对得上的项，一个分组一块（分组名是块的小标题），后面是对得上的命令；
// 都没有时说一声。
func (sf *settingsForm) results(lsp lspSettings, keys keysPane) {
	all := func() []settingRow { return append(slices.Clip(sf.rows), lsp.rows()...) }
	hits := readList(func() []settingHit {
		q, only := sf.q(), sf.only.Get()
		var out []settingHit
		if q == "" && !only { // 刚清空，这一块马上拆
			return nil
		}
		for _, r := range all() {
			if only && !sf.changed(r) {
				continue
			}
			if hit, label := r.matches(q); hit {
				first := !slices.ContainsFunc(out, func(h settingHit) bool { return h.page == r.Page })
				out = append(out, settingHit{r.Page, r.Label, label, first})
			}
		}
		return out
	})
	for p, title := range settingsPages {
		in := func(h settingHit) bool { return h.page == p }
		wui.Show(func() bool { return slices.ContainsFunc(hits.Get(), in) }, func() {
			settingsCard(title, func() {
				wui.For(func() []settingHit {
					return slices.DeleteFunc(slices.Clone(hits.Get()), func(h settingHit) bool { return !in(h) })
				}, func(h settingHit) string { return h.label }, func(h settingHit) {
					rs := all()
					i := slices.IndexFunc(rs, func(r settingRow) bool { return r.Page == p && r.Label == h.label })
					if i < 0 {
						return
					}
					if !h.first {
						settingsSep()
					}
					rs[i].Draw(sf.field(rs[i], h.bold))
				})
			})
		})
	}
	found := keys.results(sf.q, sf.only.Get, func() {
		sf.keys.query.Set(sf.query.Peek())
		sf.show(settingsPages[keysPage])
	})
	wui.Show(func() bool { return len(hits.Get()) == 0 && !found() }, func() {
		wui.Text(func() string {
			if sf.q() == "" {
				return i18n.T("都是默认的")
			}
			return i18n.T("没有匹配的设置")
		}).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.TextMuted), s.AlignSelf(s.Center), s.Margin(24, 0, 0, 0))
	})
}

// settingsGroups 是一页怎么分块：从这一项起另起一块，值是块上面的小标题（中文原文）。有几块的页每块都有标题，
// 只有一块的页一个也不写，和页的标题说的是一件事（TestSettingsGroups）。
var settingsGroups = map[settingKey]string{
	{pageLook, "外观"}: "主题", {pageLook, "界面缩放"}: "界面", {pageLook, "Markdown 预览里渲染 Mermaid 图和公式"}: "Markdown",
	{pageEditor, "字体"}: "文字", {pageEditor, "软换行"}: "显示", {pageEditor, "自动保存"}: "保存", {pageEditor, "本地历史"}: "本地历史",
	{pageFormat, "保存时格式化"}: "格式化", {pageFormat, "保存时检查"}: "检查",
	{pageTree, "文件树跟随当前文件"}: "显示", {pageTree, "显示被忽略的文件"}: "列出什么",
	{pageTerm, "Shell"}: "启动", {pageTerm, "字体"}: "外观", {pageTerm, "回滚"}: "行为", {pageTerm, "关掉窗口后终端继续在后台运行"}: "后台", {pageTerm, "agent 命令"}: "Agent",
	{pageGit, "拉取方式"}: "同步", {pageGit, "在 Git 栏显示工作树"}: "显示", {pageGit, "作者名字"}: "作者", {pageGit, "网页风格"}: "在网页打开",
}

// settingKey 是一组里的一项（名字是中文原文）。
type settingKey struct {
	page  int
	label string
}
