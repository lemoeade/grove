package ui

import (
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/text"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

// 设置窗口里每一项可选的值（state.json 里存的）对应的名字；显示时过 i18n.T。
var (
	themeNames      = map[string]string{"": "跟随系统", "light": "浅色", "dark": "深色"}
	lookNames       = map[string]string{"": "VS Code", "grove": "Grove"}
	backdropNames   = map[string]string{"": "柔和", "flat": "纯色", "vibrancy": "通透"}
	materialNames   = map[string]string{"": "侧栏", "under-window": "窗口下", "popover": "弹出层", "menu": "菜单", "glass": "玻璃"}
	accentNames     = withDefault(map[string]string{"system": "跟随系统", "black": "黑", "blue": "蓝", "forest": "森绿", "steel": "钢蓝", "ink": "墨蓝", "graphite": "石墨", "teal": "青绿", "indigo": "靛紫"}, workspace.DefaultAccent)
	indentNames     = map[string]string{"": "按语言", "tab": "Tab", "2": "2 个空格", "4": "4 个空格", "8": "8 个空格"}
	wrapNames       = map[string]string{"": "Markdown 和纯文本", "all": "所有文件", "off": "关"}
	whitespaceNames = map[string]string{"": "只在选中的文字里", "all": "全部", "trailing": "只在行尾", "none": "不显示"}
	autoSaveNames   = map[string]string{"": "关", "blur": "窗口切走时", "delay": "停手 1 秒后"}
	termThemeNames  = map[string]string{"": "跟随外观", "light": "浅色", "dark": "深色"}
	termDockNames   = map[string]string{"": "底栏", "right": "右边"}
	pullModeNames   = map[string]string{"": "只快进（--ff-only）", "rebase": "变基（--rebase）", "merge": "合并（--no-rebase）"}
	langNames       = map[string]string{"en": "English", "zh": "中文"}
	iconStyleNames  = map[string]string{"": "彩色底块", "plain": "线形"}
	webKindNames    = map[string]string{"github": "GitHub", "gitlab": "GitLab", "bitbucket": "Bitbucket", "gitea": "Gitea / Forgejo", "generic": "通用（GitHub 的路径）"}
)

// settingsPages 是设置窗口左边侧栏的分组；settingsPageIcons 是每组前面的图标，一一对应。
var (
	settingsPages     = []string{"外观", "编辑器", "格式化", "文件树", "终端", "Git", "片段", "语言", lspPageName, "更新", "快捷键"}
	settingsPageIcons = []*wui.SVG{iconPalette, iconType, iconOutput, iconFiles, iconTerminal, iconBranch, iconBraces, iconGlobe, iconCode, iconFetch, iconKeyboard}
)

const (
	settingsNavW      = 184 // 设置窗口左边侧栏的宽
	settingsNavRowH   = 28  // 侧栏一行的高
	settingsTitleFont = 17  // 右边顶上这一组的标题
	settingCtlW       = 220 // 右边一列下拉、文字框的宽，几项的右边对齐
)

// settingsNavRow 是设置侧栏的一行：图标和分组名，选中的照“选中行用淡底”画（淡底是强调色淡淡的一层，实心是强调色的块），
// 悬停一层淡灰。是按钮（Tab 能按到，读屏念名字）；返回这一帧点没点。
func settingsNavRow(set *workspace.Settings, c *wui.Context, ic *wui.SVG, name string, sel bool) bool {
	t := c.Theme()
	b := wui.ButtonBase(c).Label(name).Height(settingsNavRowH).Padding(0, 8).Gap(8).AlignItems(wui.Center).Justify(wui.Start).Radius(rowRadius).
		Cursor(wui.CursorPointer)
	fg, ifg := t.Text, t.TextMuted
	f := softFills(t)
	switch {
	case sel && onAccent(set, true):
		b.Background(t.Accent)
		fg, ifg = t.AccentText, t.AccentText
	case sel:
		b.Background(f.active)
		ifg = t.Text
		if !vscode() {
			ifg = accentTint(t)
		}
	case b.Pressed():
		b.Background(toolFill(t, 0.12))
	case b.Hovered():
		b.Background(f.hover)
	}
	b.Children(func() {
		wui.Icon(c, ic).FontSize(iconRow).TextColor(ifg)
		x := wui.Text(c, name).FontSize(bodyFont).TextColor(fg).SingleLine().MinWidth(0)
		if sel {
			x.FontWeight(500)
		}
	})
	return b.Clicked()
}

// SettingsView 是设置窗口（⌘,）的内容：左边侧栏是搜索框（⌘F 到框里，Esc 清空）和一组一行的分组，右边是这一组的标题和
// 设置；搜着的时候是所有组里对得上的几项，按组分开。改了马上生效（主窗口、开着的终端跟着变），并存进 state.json。
// 搜索框旁边的 ⋯ 是编辑 JSON、导出、导入、恢复默认。最后一页是快捷键（keybind.go），搜索时对得上的命令也列出来。
func SettingsView(a *app.App) func(c *wui.Context) {
	var page int
	var query string      // 搜索框里的字（不记：关了设置窗口再开是空的）
	var box wui.Handle    // 搜索框
	var families []string // 等宽字体，第一次画字体那一项时读
	var themes []string   // 终端配色：跟随外观 / 浅 / 深，然后是 Ghostty 的主题（第一次画那一项时读）
	var profEdit []profileEdit
	var keys keysView // 快捷键页
	sf := newSettingsForm()
	*a.W.Proc.SettingsViewSlot() = sf // 开一次窗口一份：再开是新的（展开的服务器、填了一半的表不留）
	a.Prefs().SetKeyRecording(false)  // 新的一份没有在录的键：上一个窗口录着键时关掉没还回来的菜单快捷键，这里也还回去
	return func(c *wui.Context) {
		if want := a.W.Proc.TakeSettingsPage(); want != "" { // 别处要翻到某一页（状态栏的"语言服务器设置…"）
			if i := slices.Index(settingsPages, want); i >= 0 {
				page, query = i, ""
			}
		}
		t := c.Theme()
		applyAccent(a.W.Settings(), t)
		c.SetZoom(a.Prefs().ZoomFactor())
		c.Root().Background(t.Background)
		s := a.SettingsInput()
		done := a.Prefs().SettingsChanged
		mono := func() []string {
			if families == nil {
				families = []string{""}
				for _, f := range wui.FontFamilies() {
					if f.Monospaced && f.Name != fonts.Mono() {
						families = append(families, f.Name)
					}
				}
			}
			return families
		}
		termThemes := func() []string {
			if themes == nil {
				themes = append(slices.Clone(workspace.TermThemes), terminal.GhosttyThemes()...)
			}
			return themes
		}
		termThemeName := func(x string) string {
			if n, ok := termThemeNames[x]; ok {
				return i18n.T(n)
			}
			return x // Ghostty 的主题名不翻译
		}
		fontName := func(f string) string {
			if f == "" {
				return i18n.Tf("默认（%s）", fonts.Mono())
			}
			return f
		}
		// 回到工作台窗口（编辑 JSON、恢复默认的确认都在那里）
		toMain := func() {
			if a.W.Win != nil {
				a.W.Win.Focus()
			}
		}
		pages := make([]string, len(settingsPages))
		for i, p := range settingsPages {
			pages[i] = i18n.T(p)
		}
		// 设置窗口里的每一项：分在哪一组、名字和说明（中文原文，搜索时中英文都认），怎么画（拿到的名字、说明已经过 i18n.T）。
		// 控件按键（json 名）找设置表（workspace.SettingsSchema）里的那一项来读、改，不碰 Settings 的字段；存反面的开关
		// 表里已经翻过来了（开 = 功能开着）。表格一样的几项走 workspace 带下标的方法。
		rows := []settingRow{
			{0, "外观", "", func(c *wui.Context, l, d string) { sf.choice(c, l, d, s, "theme", nil, themeNames, done) }},
			{0, "风格", "VS Code 是不透明的平面和 VS Code 的代码配色；Grove 是窗口底上的圆角卡片，窗口底和材质只在 Grove 风格里用", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "look", nil, lookNames, done)
			}},
			{0, "窗口底", "柔和是纯色底上几团淡淡的颜色；纯色一色到底；通透透出桌面的系统材质，稍费内存", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "backdrop", nil, backdropNames, done)
			}},
			{0, "材质", "透出桌面的是哪种系统材质，改了马上换；玻璃要 macOS 26，更早的系统里像弹出层", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "material", nil, materialNames, done)
			}},
			{0, "强调色", "按钮、选中的行、焦点环和选中的文字用的颜色；跟随系统是系统设置里的强调色", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "accent", nil, accentNames, done)
			}},
			{0, "选中行用淡底", "列表里选中的行是强调色淡淡的一层、左边一道竖条，字不换色；关着是强调色的实心块", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "solidSelection", done)
			}},
			{0, "浮层不透明度（%）", "菜单、命令面板、对话框、悬停提示的底色盖多少：越小越透，底下的内容糊开透出来；100 是不透明的。系统开了“减少透明度”时总是不透明", func(c *wui.Context, l, d string) {
				sf.number(c, l, d, s, "frostOpacity", done)
			}},
			{0, "界面缩放（%）", "放大、缩小、回到 100% 的快捷键；所有窗口一起", func(c *wui.Context, l, d string) {
				z := workspace.Number("zoom") // 改了走 Prefs().SetZoom：所有窗口一起，提示一行百分数
				sf.numberField(c, l, zoomDesc(), z.Get(s), z.Min, z.Max, z.Step, func(v float64) { a.Prefs().SetZoom(int(v)) })
			}},
			{0, "Markdown 预览里渲染 Mermaid 图和公式", "关了只显示代码块和公式的 TeX 原文；渲染用一个看不见的网页视图，60 秒不用就关掉", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noDiagrams", done)
			}},
			{0, "Markdown 预览里显示网上的图片", "README 里 https 地址的徽章、截图；只取图片本身，不带 Cookie。关了显示图片的说明文字", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noRemoteImages", done)
			}},
			{0, "并排预览跟着编辑器滚", "滚源文件时并排的 Markdown 预览滚到对应的地方（VS Code 的 scrollPreviewWithEditor）", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noPreviewScrollSync", done)
			}},
			{0, "编辑器跟着并排预览滚", "在并排的 Markdown 预览上滚时源文件跟过去（VS Code 的 scrollEditorWithPreview）", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noEditorScrollSync", done)
			}},
			{1, "字体", "", func(c *wui.Context, l, d string) { sf.choice(c, l, d, s, "editorFont", mono(), nil, done, fontName) }},
			{1, "字号", "", func(c *wui.Context, l, d string) { sf.number(c, l, d, s, "editorSize", done) }},
			{1, "缩进", "", func(c *wui.Context, l, d string) { sf.choice(c, l, d, s, "indent", nil, indentNames, done) }},
			{1, "软换行", "长行折到窗口宽度；快捷键只切换当前文件", func(c *wui.Context, l, d string) {
				sf.choice(c, l, app.Tip(d, "view.softWrap"), s, "wrap", nil, wrapNames, done)
			}},
			{1, "粘性滚动", "滚动时把当前函数 / 类 / 标题吸在编辑器顶上", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noStickyScroll", done)
			}},
			{1, "敲字时提示补全", "代码文件里敲字就列出这个文件、开着的文件和符号索引里的词；⌃Space 随时手动提示", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noWordComplete", done)
			}},
			{1, "悬停时显示定义", "指针停在代码里的名字上，给出它的声明、注释和在哪个仓库哪一行；看光标处的用命令面板里的“显示悬停提示”", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noHoverDefinition", done)
			}},
			{1, "显示空白字符", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "whitespace", nil, whitespaceNames, done)
			}},
			{1, "自动保存", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "autoSave", nil, autoSaveNames, done)
			}},
			{1, "保存时去掉行尾空白", "光标所在的行不动；Markdown 里正好两个空格的硬换行留着", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "trimTrailing", done)
			}},
			{1, "保存时补上末尾换行", "", func(c *wui.Context, l, d string) { sf.toggle(c, l, d, s, "finalNewline", done) }},
			{1, "本地历史", "每次保存在状态目录里留一份（大于 256 KB、二进制、图片、隐藏的文件不记）；文件历史里和提交按时间排在一起，能比较、恢复。删掉的文件用“从本地历史恢复文件…”拿回来", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "noLocalHistory", done)
			}},
			{1, "本地历史保留", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "historyDays", nil, nil, done, func(v string) string { return i18n.Tf("%s 天", v) }).Disabled(!workspace.Toggle("noLocalHistory").Get(s))
				localUsageLine(a.W.Hooks(), a.Hist().LocalHistDir, a.Hist().LocalUsage, c)
			}},
			{2, "保存时格式化", "保存时先跑这种语言的格式化命令再存；失败了照样存，提示一次", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, formatOnSaveDesc(), s, "formatOnSave", done)
			}},
			// 格式化表算一项（名字不画：每行是语言名），说明是这一页底下那段
			{2, "格式化命令", formatterFoot, func(c *wui.Context, _, _ string) {
				formatterTable(a.LSP().ExtraFormatterLangs, s).draw(sf, c, done)
			}},
			// 检查：画在格式化那段说明后面另起的一组（afterFoot）
			{2, "保存时检查", "保存后跑这种语言的检查命令，问题标进编辑器（波浪线）、列进底栏的问题面板；没装、失败提示一次", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "lintOnSave", done)
			}},
			{2, "检查命令", lintFoot, func(c *wui.Context, _, _ string) {
				linterTable(a.Probs().ExtraLinterLangs, s).draw(sf, c, done)
			}},
			{3, "文件树跟随当前文件", "换了标签，文件树展开到那个文件、选中它（不抢焦点）；关着时用文件树头上的“定位当前文件”", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, app.Tip(d, "file.revealCurrent"), s, "treeNoFollow", done)
			}},
			{3, "合并只有一个子目录的目录", "只有一个子目录、没有文件的目录跟它的子目录显示成一行，如 internal / ui", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "treeNoCompact", done)
			}},
			{3, "缩进参考线", "每一层缩进画一道细竖线，光标所在的那一层深一点", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "treeNoGuides", done)
			}},
			{3, "按 Git 状态给文件名着色", "改了的黄、新的和没跟踪的绿、删了的灰加删除线、冲突的红；关着时只有名字后面的字母带色", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "treeNoStatusColors", done)
			}},
			{3, "图标风格", "彩色底块是类别色的淡色圆角块上一个同色的图标，目录按名字上色、带用途符号；线形是单色的线框图标。文件树、标签、快速打开、搜索结果都跟着换", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "treeIconsPlain", nil, iconStyleNames, done)
			}},
			{3, "显示被忽略的文件", "被 .gitignore 忽略的文件和目录灰显在文件树里；搜索和快速打开仍不含它们", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "showIgnored", done)
			}},
			{3, "显示打开的编辑器", "文件树上面一段，所有编辑器组的标签各一行；拆分了按组分开。视图菜单里也能开关", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "showOpenEditors", done)
			}},
			{3, "隐藏的文件", "glob，逗号分开，从每个仓库的根算起（**/ 开头的哪一级都算）；和工作区文件、仓库 .vscode/settings.json 的 files.exclude 并在一起。文件树、快速打开、搜索都看不到，Git 栏的改动照常列", func(c *wui.Context, l, d string) {
				sf.textSetting(c, l, d, s, "exclude", "**/node_modules, **/*.log", done)
			}},
			{4, "Shell", "默认是 $SHELL；新开的终端生效，格式化命令也用它", func(c *wui.Context, l, d string) { sf.textSetting(c, l, d, s, "shell", "", done) }},
			{4, "其他配置", termProfilesDesc, func(c *wui.Context, _, _ string) { sf.termProfilesField(c, s, &profEdit, done) }},
			{4, "字体", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "termFont", append([]string{""}, mono()[1:]...), nil, done, func(f string) string {
					if f == "" {
						return i18n.T("跟编辑器一样")
					}
					return f
				})
			}},
			{4, "字号", "", func(c *wui.Context, l, d string) { sf.number(c, l, d, s, "termSize", done) }},
			{4, "配色", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "termTheme", termThemes(), termThemeNames, done, termThemeName)
			}},
			{4, "回滚（MB）", "", func(c *wui.Context, l, d string) {
				sf.number(c, l, d, s, "scrollback", done)
			}},
			{4, "光标闪烁", "默认不闪（闪烁的光标让窗口一直在画，多占内存）；新开的终端生效", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "termBlink", done)
			}},
			{4, "⌥ 作为 Meta 键", "⌥ 加一个键发 Esc 加那个键（Emacs、shell 里的 ⌥B / ⌥F 跳词），⌥ 就打不出特殊字符了；新开的终端生效", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "termOptionAsAlt", done)
			}},
			{4, "选中即复制", "在终端里拖选文字，松手就复制到剪贴板", func(c *wui.Context, l, d string) { sf.toggle(c, l, d, s, "termCopyOnSelect", done) }},
			{4, "位置", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "termDock", nil, termDockNames, done)
			}},
			{4, "关掉窗口后终端继续在后台运行", termdDesc, func(c *wui.Context, l, d string) {
				sf.toggle(c, l, i18n.Tf(termdDesc, termdMB), s, "termDaemon", func() {
					done()
					a.Prefs().TermDaemonChanged()
				})
			}},
			{4, "后台", "终端后台进程在不在跑、几个会话；停止…", func(c *wui.Context, l, d string) {
				sf.termdField(a.W.Update, a.W.Win, a.Term().StopTermDaemon, a.Term().TermdStatus, c, l)
			}},
			{4, "agent 命令", "终端前台是这些命令时，标签上标出 agent 在等你（响铃、通知）或运行中；claude、codex、gemini、aider、opencode 不用写。逗号分开", func(c *wui.Context, l, d string) {
				sf.textSetting(c, l, d, s, "agentNames", "goose, amp", done)
			}},
			{5, "拉取方式", "", func(c *wui.Context, l, d string) {
				sf.choice(c, l, d, s, "pullMode", nil, pullModeNames, done)
			}},
			{5, "提交后推送", "提交成功后马上推送当前分支（默认关）", func(c *wui.Context, l, d string) { sf.toggle(c, l, d, s, "autoPush", done) }},
			{5, "在 Git 栏显示工作树", "工作树组、顶上的“需要你”条和段头的工作树数；关着时都不出现，也不再盯各工作树的目录（默认关）", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "showWorktrees", done)
			}},
			{5, "在 Git 栏显示贮藏", "贮藏组和段头的贮藏数；关着时贮藏还在，贮藏、弹出贮藏照常能用（默认关）", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "showStashes", done)
			}},
			{5, "行内 blame", "光标所在行的行尾显示作者、多久前和提交摘要（改了没保存时不显示）", func(c *wui.Context, l, d string) {
				sf.toggle(c, l, d, s, "inlineBlame", done)
			}},
			{5, "作者名字", "名字和邮箱都填了才用，否则用 git 自己的配置", func(c *wui.Context, l, d string) { sf.textSetting(c, l, d, s, "authorName", "", done) }},
			{5, "作者邮箱", "", func(c *wui.Context, l, d string) { sf.textSetting(c, l, d, s, "authorEmail", "", done) }},
			{5, "网页风格", webHostsDesc, func(c *wui.Context, _, _ string) {
				sf.webHostsField(a.Ws.Current, c, s, done)
			}},
			{6, "片段目录", snippetDirDesc, func(c *wui.Context, l, d string) { sf.snippetDirField(a.LSP(), c, l, d) }},
			{7, "界面语言", "", func(c *wui.Context, l, d string) { sf.langField(c, l, d, s, done) }},
			{9, "自动检查更新", "每天在后台看一次 GitHub 上有没有新版本，有就弹窗说改了什么，装不装由你", func(c *wui.Context, l, d string) {
				sf.updateToggle(a.W.Proc.Updates, c, l, d, func(u *app.UpdateHooks) func() bool { return u.AutoCheck }, func(u *app.UpdateHooks) func(bool) { return u.SetAutoCheck }, nil)
			}},
			{9, "自动下载并安装更新", "有新版本不问就下载、验签、装好，下次启动时生效", func(c *wui.Context, l, d string) {
				sf.updateToggle(a.W.Proc.Updates, c, l, d, func(u *app.UpdateHooks) func() bool { return u.AutoDownload }, func(u *app.UpdateHooks) func(bool) { return u.SetAutoDownload },
					func(u *app.UpdateHooks) bool { return u.AutoCheck != nil && u.AutoCheck() })
			}},
			{9, "版本", "", func(c *wui.Context, l, _ string) {
				sf.updateStatusField(a.W.Proc, a.W.Update, a.Space().CheckUpdates, c, l)
			}},
		}
		rows = append(rows, sf.lspSettingRows(a.W, a, a.LSP(), s, done)...) // 语言服务器页（lspsettings.go）
		q := strings.ToLower(strings.TrimSpace(query))
		c.OnShortcut(wui.Cmd, wui.KeyF, func() { box.Focus(c) })
		wui.Row(c).Fill().AlignItems(wui.Stretch).Children(func() {
			// 左边侧栏：搜索框和 ⋯，下面一组一行（图标 + 名字）；搜着的时候哪一行都不亮，点一行清掉搜索、去那一组
			wui.Column(c).Width(settingsNavW).Shrink(0).Padding(12, 10).Gap(2).Background(toolFill(t, 0.025)).
				BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Children(func() {
				wui.Row(c).Gap(4).AlignItems(wui.Center).Margin(0, 0, 10, 0).Children(func() {
					filterBox(c, &query, &box, i18n.T("搜索设置"), i18n.T("搜索设置"), nil).Tooltip(i18n.T("在所有分组里找设置，名字、说明都算，中英文都行（⌘F）"))
					iconButton(c, iconMore, i18n.T("更多"), func() {}).Menu(func(m *wui.Menu) {
						if m.Item(i18n.T("编辑 JSON…")).Chosen() {
							a.W.Update(a.Prefs().OpenSettingsDoc)
							toMain()
						}
						m.Separator()
						if m.Item(i18n.T("导出…")).Chosen() {
							a.Prefs().ExportSettings(a.W.Main.SettingsWin)
						}
						if m.Item(i18n.T("导入…")).Chosen() {
							a.Prefs().ImportSettings(a.W.Main.SettingsWin)
						}
						m.Separator()
						if m.Item(i18n.T("恢复默认…")).Chosen() {
							toMain()
							a.W.Update(a.Prefs().ResetSettings)
						}
					})
				})
				nav := wui.Column(c).Gap(2).Label(i18n.T("设置分组"))
				nav.Children(func() {
					for i := range settingsPages {
						if settingsNavRow(a.W.Settings(), c.Key(i), settingsPageIcons[i], pages[i], q == "" && page == i) {
							page, query = i, ""
						}
					}
				})
			})
			// 右边：这一组的标题，下面这一组的设置（搜着的时候是“搜索结果”和所有组里对得上的）
			wui.Column(c).Grow(1).MinWidth(0).Children(func() {
				title := pages[page]
				if q != "" {
					title = i18n.T("搜索结果")
				}
				wui.Text(c, title).FontSize(settingsTitleFont).FontWeight(600).TextColor(t.Text).Padding(18, 28, 10).Shrink(0).SingleLine()
				if page == keysPage && q == "" {
					shortcutsPage(a.W.Settings(), a.W.Update, a.Prefs(), c, &keys, toMain)
					return
				}
				key := any(page)
				if q != "" {
					key = "search"
				}
				wui.Scroll(c.Key(key)).Grow(1).MinHeight(0).Children(func() { // 每组各记各的滚动位置，换一组从顶上看起
					wui.Column(c).Padding(4, 28, 28).Gap(14).Children(func() {
						if q != "" {
							found := sf.settingsResults(c, rows, q)
							if keyResults(a.W.Settings(), a.Prefs(), c, q, &keys.rec, func() { page, keys.query, query = keysPage, query, "" }) {
								found = true
							}
							if !found {
								wui.Text(c, i18n.T("没有匹配的设置")).FontSize(bodyFont).TextColor(t.TextMuted).AlignSelf(wui.Center).Margin(24, 0, 0, 0)
							}
							return
						}
						vib := s.Backdrop == "vibrancy"
						sf.settingsCards(c.Key("cards"), rows, page, vib, false)
						foot := func(s string) { wui.Text(c, s).FontSize(11.5).TextColor(t.TextMuted).Padding(0, 4) }
						switch page {
						case 2:
							foot(formatterFootText())
							sf.settingsCards(c.Key("after"), rows, page, vib, true)
							foot(lintFootText())
						case 4:
							foot(i18n.T("Shell、回滚大小、光标闪烁、⌥ 作为 Meta 键和后台运行新开的终端才用（开着的按“重新启动终端”）；字体、配色和选中即复制马上换。"))
						case 6:
							snippetTables(a.LSP().Snippets, c)
						case lspPage:
							foot(i18n.T(lspFoot))
						}
					})
				})
			})
		})
		keyRecorder(a.Prefs().SetKeyRecording, a.Prefs().SetKeybinding, c, &keys.rec)
	}
}

// settingRow 是设置窗口里的一项（SettingsView 的表）：Label、Desc 是中文原文（显示时过 i18n.T；搜索时中文、英文都认），
// Draw 画这一项，拿到的名字、说明已经过 i18n.T。一项可以画好几行（格式化表、其他配置、网页风格）。
type settingRow struct {
	Page        int
	Label, Desc string
	Draw        func(c *wui.Context, label, desc string)
}

// afterFoot 是画在这一页底下那段说明后面、另起一组的几项（格式化页的检查两项）：说明各管各的那张表。
var afterFoot = map[string]bool{"保存时检查": true, "检查命令": true}

// 说明里讲到快捷键的几项：Desc 是不带键的一句（给搜索用），画的时候拼上命令现在的键（app.Tip / 下面几个），
// 改过的键跟着变、没绑键时不剩空括号。

// zoomDesc 是“界面缩放”的说明：放大 / 缩小 / 实际大小现在的键（zoomKeys），没绑键的不列。
func zoomDesc() string {
	if keys := zoomKeys(); len(keys) > 0 {
		return i18n.Tf("%s；所有窗口一起", i18n.List(keys))
	}
	return i18n.T("所有窗口一起")
}

// formatOnSaveDesc 是“保存时格式化”的说明：保存、全部保存现在的键。
func formatOnSaveDesc() string {
	if k := app.KeyList("file.save", "file.saveAll"); k != "" {
		return i18n.Tf("%s 先跑这种语言的格式化命令再存；失败了照样存，提示一次", k)
	}
	return i18n.T("保存时先跑这种语言的格式化命令再存；失败了照样存，提示一次")
}

// formatterFootText 是格式化页底下那段：手动格式化的键跟着 editor.format。
func formatterFootText() string {
	return app.KeyHint("editor.format", "命令从标准输入读文件内容、把格式化好的写到标准输出，用 login shell 在仓库根目录（仓库外的文件：文件所在的目录）跑，10 秒超时；{file} 换成文件的完整路径。空着用内置默认（灰字），写 - 就不格式化这种语言，写 lsp 让这种语言的语言服务器格式化（要先在“语言服务器”页打开它；服务器没就绪、不支持时不格式化，也不退回命令，保存时格式化照样保存）。手动格式化：%s 或编辑器右键。",
		"命令从标准输入读文件内容、把格式化好的写到标准输出，用 login shell 在仓库根目录（仓库外的文件：文件所在的目录）跑，10 秒超时；{file} 换成文件的完整路径。空着用内置默认（灰字），写 - 就不格式化这种语言，写 lsp 让这种语言的语言服务器格式化（要先在“语言服务器”页打开它；服务器没就绪、不支持时不格式化，也不退回命令，保存时格式化照样保存）。手动格式化：编辑器右键。")
}

// lintFootText 是检查那组底下那段：手动检查的键跟着 lint.run（默认没有键）。
func lintFootText() string {
	return app.KeyHint("lint.run", "命令读磁盘上存好的文件，用 login shell 在仓库根目录（仓库外的文件：文件所在的目录）跑，60 秒超时；输出（标准输出、标准错误都看）里认 路径:行:列: 信息 和 tsc 的 路径(行,列): error TS…: 信息 两种行，error / warning / note 这些级别词认得，没写算错误。{file} 换成文件的完整路径（只换掉这个文件的问题），{dir} 换成文件所在的目录（仓库里的路径，根目录是 .；换掉这个目录的），都不带时换掉这个仓库这种语言的全部。空着用内置默认（灰字），写 - 就不检查这种语言。手动检查：%s、编辑器右键“检查”或问题面板头上的按钮。",
		"命令读磁盘上存好的文件，用 login shell 在仓库根目录（仓库外的文件：文件所在的目录）跑，60 秒超时；输出（标准输出、标准错误都看）里认 路径:行:列: 信息 和 tsc 的 路径(行,列): error TS…: 信息 两种行，error / warning / note 这些级别词认得，没写算错误。{file} 换成文件的完整路径（只换掉这个文件的问题），{dir} 换成文件所在的目录（仓库里的路径，根目录是 .；换掉这个目录的），都不带时换掉这个仓库这种语言的全部。空着用内置默认（灰字），写 - 就不检查这种语言。手动检查：编辑器右键“检查”、命令面板“检查当前文件”或问题面板头上的按钮。")
}

// 几项的说明在别处也要用（这一页底下那段、带数的那句），单独放着。
const (
	lintFoot         = "命令读磁盘上存好的文件，用 login shell 在仓库根目录（仓库外的文件：文件所在的目录）跑，60 秒超时；输出（标准输出、标准错误都看）里认 路径:行:列: 信息 和 tsc 的 路径(行,列): error TS…: 信息 两种行，error / warning / note 这些级别词认得，没写算错误。{file} 换成文件的完整路径（只换掉这个文件的问题），{dir} 换成文件所在的目录（仓库里的路径，根目录是 .；换掉这个目录的），都不带时换掉这个仓库这种语言的全部。空着用内置默认（灰字），写 - 就不检查这种语言。"
	formatterFoot    = "命令从标准输入读文件内容、把格式化好的写到标准输出，用 login shell 在仓库根目录（仓库外的文件：文件所在的目录）跑，10 秒超时；{file} 换成文件的完整路径。空着用内置默认（灰字），写 - 就不格式化这种语言，写 lsp 让这种语言的语言服务器格式化（要先在“语言服务器”页打开它；服务器没就绪、不支持时不格式化，也不退回命令，保存时格式化照样保存）。"
	termdDesc        = "shell 跑在一个独立的后台进程里，关窗口、退出 Grove 都不断；再打开同一个工作区接回去。多一个常驻进程（约 %d MB）。新开的终端生效"
	webHostsDesc     = "“在网页打开”的地址怎么拼：github.com、bitbucket.org，主机名里带 gitlab、gitea、forgejo、codeberg 的自己认得；自建的主机名不带这些字时在这里指定，别的按 GitHub 的路径拼"
	snippetDirDesc   = "一种语言一个 JSON（go.json、python.json…；global.json 所有语言都有），VS Code 的片段格式：认 $1、${1:默认}、$0，不认变量和选择项。文件里的同名片段覆盖内置的；改了自动重读。敲前缀时补全里有，Tab 插入后 Tab / ⇧Tab 在跳位之间走；命令面板“插入片段…”"
	termProfilesDesc = "别的 shell、带参数、加环境变量开终端，最多 %d 个：底栏「+」右键或 ⌥点、终端菜单、“用配置新建终端…”里挑。新开的终端生效"
)

// matches 是这一项对不对得上搜索词 q（小写、去掉了首尾空白）：名字、说明、所在分组的名字，中文原文或英文译文里有 q 就算，
// 不分大小写。label 是名字对上了（名字着强调色）。
func (r settingRow) matches(q string) (hit, label bool) {
	has := func(s string) bool {
		return s != "" && (strings.Contains(strings.ToLower(s), q) || strings.Contains(strings.ToLower(i18n.English()[s]), q))
	}
	label = has(r.Label)
	return label || has(r.Desc) || has(settingsPages[r.Page]), label
}

// settingsForm 是开着的设置窗口画的时候的状态：SettingsView 每开一次窗口建一份，挂在 Process 的设置窗口槽上
// （设置窗口一个进程只有一个；测试从槽上取，看展开了哪些、表里填着什么）。只在主线程上用。
type settingsForm struct {
	hit    bool               // 正在画的这一项名字对上了搜索词：field 把名字加粗
	padY   float32            // field 一行上下的空：平常 9，格式化 / 检查表里一种语言一行，挤一点（toolTable.draw）
	ctl    *wui.Element       // field 的 fn 里 control 记下的控件（拿名字当它的标签）
	drafts map[string]*string // 文字框绑着的草稿（draft），按设置的键（表格的一格是 "webHosts.3.host" 这样）
	lsp    lspPageState       // 语言服务器页
}

func newSettingsForm() *settingsForm {
	return &settingsForm{padY: 9, drafts: map[string]*string{}, lsp: lspPageState{open: map[string]bool{}, forms: map[string]*lspForm{}, cmds: map[string]*lspCmdDraft{}, firstCustom: lspAddLabel}}
}

// draft 是键为 key 的文字框绑的那份字：每帧画之前装上设置里现在的值 v（别处改了跟着变），敲了的在控件的 Changed 里
// 拿去调设置的 Set。mygo 的文字框绑一个 *string，有了它界面就不用拿 Settings 字段的地址。
func (sf *settingsForm) draft(key, v string) *string {
	p := sf.drafts[key]
	if p == nil {
		p = new(string)
		sf.drafts[key] = p
	}
	*p = v
	return p
}

// settingsFormOf 是 proc 上开着的设置窗口的状态；还没开过为 nil。
func settingsFormOf(proc *app.Process) *settingsForm {
	sf, _ := (*proc.SettingsViewSlot()).(*settingsForm)
	return sf
}

// settingField 是设置窗口里一块里的一行：左边名字（13）、下面一行灰的说明（desc，空的不写），右边 fn 画的控件。
// 名字是控件的标签（点名字等于点控件、读屏读它）：控件是 fn 里 settingControl 记下的那个；没记的（几个按钮、一张表）
// 各自有名字，名字只是字。说明是右边那一格的说明。
// 搜索时名字对上了的，名字加粗（sf.hit）。返回这一行，好整行 Disabled。
func (sf *settingsForm) field(c *wui.Context, label, desc string, fn func()) wui.Element {
	t := c.Theme()
	var name, hint wui.Element
	row := wui.Row(c).Padding(sf.padY, 14).Gap(16).AlignItems(wui.Center)
	row.Children(func() {
		wui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			name = wui.Text(c, label).FontSize(13).TextColor(t.Text)
			if sf.hit {
				name.FontWeight(600)
			}
			if desc != "" {
				hint = wui.Text(c, desc).FontSize(11).TextColor(t.TextMuted)
			}
		})
		sf.ctl = nil
		box := wui.Row(c).Shrink(0).MaxWidth(420).AlignItems(wui.Center).Children(fn)
		ctl := box
		if sf.ctl != nil {
			ctl = *sf.ctl
			sf.ctl = nil
			if label != "" {
				ctl.LabelledBy(name)
			}
		}
		if desc != "" {
			ctl.DescribedBy(hint)
		}
	})
	return row
}

// settingControl 记下 e 是这一行的控件，原样返回。
func (sf *settingsForm) control(e wui.Element) wui.Element {
	sf.ctl = &e
	return e
}

// settingsResults 是搜着的时候的设置：所有分组里对得上 q 的项，一个分组一块（分组名是块的小标题）；返回有没有对得上的
// （命令另算，keyResults；都没有时 SettingsView 写“没有匹配的设置”）。
func (sf *settingsForm) settingsResults(c *wui.Context, rows []settingRow, q string) bool {
	found := false
	for p := range settingsPages {
		var hits []int
		var labels []bool
		for i, r := range rows {
			if hit, label := r.matches(q); hit && r.Page == p {
				hits, labels = append(hits, i), append(labels, label)
			}
		}
		if len(hits) == 0 {
			continue
		}
		found = true
		settingsCard(c.Key(p), settingsPages[p], func() {
			for j, i := range hits {
				if j > 0 {
					settingsSep(c.Key(-1 - i))
				}
				sf.hit = labels[j]
				wui.Column(c.Key(i)).Children(func() { rows[i].Draw(c, i18n.T(rows[i].Label), i18n.T(rows[i].Desc)) })
				sf.hit = false
			}
		})
	}
	return found
}

// termdMB 是终端后台进程自己大约占多少内存（MB，不算里面的 shell），是实测的数。
const termdMB = 10

// termdField 是终端设置里"后台"一项：终端后台进程在不在跑、几个会话、几个没在任何窗口里，和"停止…"。
// 停止要问一声，问的对话框在工作台窗口里（先把它叫到前面）。
func (sf *settingsForm) termdField(update func(func()), mwin *mygo.Window, stopTermDaemon func(), termdStatus func(redraw func()) app.TermdState, c *wui.Context, label string) {
	t := c.Theme()
	st := termdStatus(c.Invalidate)
	msg := i18n.T("没在运行")
	if st.Running {
		msg = i18n.Tn("%d 个会话（%d 个没在任何窗口里）", st.Total, st.Loose)
	}
	sf.field(c, label, "", func() {
		wui.Row(c).Gap(10).AlignItems(wui.Center).Children(func() {
			wui.Text(c, msg).FontSize(bodyFont).TextColor(t.TextMuted)
			if wui.Button(c, i18n.T("停止…")).Disabled(!st.Running || st.Total == 0).Tooltip(i18n.T("停止终端后台进程…")).Clicked() {
				if mwin != nil {
					mwin.Focus()
				}
				update(stopTermDaemon)
			}
		})
	})
}

// withDefault 给 names 加上 "" 的名字：存成 "" 的是默认的那个 def。
func withDefault(names map[string]string, def string) map[string]string {
	names[""] = names[def]
	return names
}

// localUsageLine 是“本地历史保留”下面那行灰字：现在占多少、几个文件（后台算），和“在访达中显示”。
func localUsageLine(host *app.Host, localHistDir func() string, localUsage func() (bytes int64, files int, ok bool), c *wui.Context) {
	msg := i18n.T("正在算…")
	if b, n, ok := localUsage(); ok {
		msg = i18n.Tn("现在 %s · %d 个文件", docs.HumanSize(b), n)
	}
	wui.Row(c).Gap(8).AlignItems(wui.Center).Padding(0, 14, 10, 14).Children(func() {
		wui.Text(c, msg).FontSize(11.5).TextColor(c.Theme().TextMuted)
		if linkButton(c, i18n.T("在访达中显示"), i18n.T("本地历史的目录")).Clicked() {
			if d := localHistDir(); d != "" {
				host.InFinder(d)
			}
		}
	})
}

// choice 是设置表里键为 key 的一项下拉：values 是能选的值，nil 用表里的（字体、终端配色表里不列，这里给）；
// 显示的名字由 names 给（再过 i18n.T），或者由 name 算（如字体）。选了调表里的 Set 再 done。返回这一行，好整行 Disabled。
func (sf *settingsForm) choice(c *wui.Context, label, desc string, s *workspace.Settings, key string, values []string, names map[string]string, done func(), name ...func(string) string) wui.Element {
	set := workspace.Choice(key)
	if values == nil {
		values = set.Values
	}
	return sf.pick(c, label, desc, set.Get(s), values, names, func(v string) {
		set.Set(s, v)
		done()
	}, name...)
}

// pick 是一项下拉选择：cur 是现在的值，values 是能选的值；显示的名字由 names 给（再过 i18n.T），
// 或者由 name 算。选了别的调 set。返回这一行。
func (sf *settingsForm) pick(c *wui.Context, label, desc, cur string, values []string, names map[string]string, set func(string), name ...func(string) string) wui.Element {
	opts := make([]string, len(values))
	sel := ""
	for i, x := range values {
		if len(name) > 0 {
			opts[i] = name[0](x)
		} else {
			opts[i] = i18n.T(names[x])
		}
		if x == cur {
			sel = opts[i]
		}
	}
	if sel == "" && cur != "" { // 存的值不在列表里（比如卸掉了的字体）：照样显示出来
		opts, values = append(opts, cur), append(values, cur)
		sel = cur
	}
	return sf.field(c, label, desc, func() {
		if sf.control(wui.Select(c, &sel, opts).MinWidth(settingCtlW)).Changed() {
			if i := slices.Index(opts, sel); i >= 0 {
				set(values[i])
			}
		}
	})
}

// langField 是界面语言：没选过（存的 ""）时显示现在用着的那种（应用默认英文），选了存 "en" / "zh"。
func (sf *settingsForm) langField(c *wui.Context, label, desc string, s *workspace.Settings, done func()) wui.Element {
	set := workspace.Choice("lang")
	v := set.Get(s)
	if v == "" {
		v = "zh"
		if i18n.Lang() == "en" {
			v = "en"
		}
	}
	return sf.pick(c, label, desc, v, i18n.Langs, langNames, func(x string) {
		set.Set(s, x)
		done()
	})
}

// number 是设置表里键为 key 的一项数字（范围、步长、存 0 时显示的默认都在表里）；改了调表里的 Set 再 done。
func (sf *settingsForm) number(c *wui.Context, label, desc string, s *workspace.Settings, key string, done func()) wui.Element {
	n := workspace.Number(key)
	return sf.numberField(c, label, desc, n.Get(s), n.Min, n.Max, n.Step, func(v float64) {
		n.Set(s, v)
		done()
	})
}

// numberField 是一项数字：v 是现在的值，改了调 set。返回这一行，好整行 Disabled。
func (sf *settingsForm) numberField(c *wui.Context, label, desc string, v, lo, hi, step float64, set func(float64)) wui.Element {
	return sf.field(c, label, desc, func() {
		if sf.numberBox(c, label, &v, lo, hi, step) {
			set(v)
		}
	})
}

// numberBox 是一个数字框：输入框（敲完对得上范围的数就算，↑↓ 加减 step）和 −、+ 两个按钮；返回这一帧改没改 v。
// 和 wui.NumberInput 一样，只是自己拼：NumberInput 里的输入框够不着，没法拿这一行的名字当它的标签（settingControl）。
func (sf *settingsForm) numberBox(c *wui.Context, label string, v *float64, lo, hi, step float64) bool {
	decimals := 0
	if s := strconv.FormatFloat(step, 'f', -1, 64); strings.Contains(s, ".") {
		decimals = len(s) - strings.IndexByte(s, '.') - 1
	}
	format := func(x float64) string { return strconv.FormatFloat(x, 'f', decimals, 64) }
	changed := false
	set := func(x float64) {
		p := math.Pow(10, float64(decimals))
		if x = math.Round(math.Max(lo, math.Min(hi, x))*p) / p; x != *v {
			*v, changed = x, true
		}
	}
	row := wui.Row(c).Gap(4).Shrink(0).AlignItems(wui.Center)
	text := wui.Local(row, "text", func() string { return format(*v) })
	row.Children(func() {
		in := sf.control(wui.TextInput(c, text).Width(56))
		if in.Changed() {
			if x, err := strconv.ParseFloat(strings.TrimSpace(*text), 64); err == nil && x >= lo && x <= hi {
				set(x)
			}
		}
		for _, k := range []struct {
			key wui.Key
			d   float64
		}{{wui.KeyUp, step}, {wui.KeyDown, -step}} {
			if in.Shortcut(0, k.key) {
				set(*v + k.d)
				*text = format(*v)
			}
		}
		if !in.Focused() {
			*text = format(*v)
		}
		for _, b := range []struct {
			text, tip string
			d         float64
		}{{"−", i18n.Tf("%s 减小", label), -step}, {"+", i18n.Tf("%s 加大", label), step}} {
			if wui.Button(c, b.text).Label(b.tip).Width(toolSize).Height(toolSize).Padding(0).Disabled(b.d < 0 && *v <= lo || b.d > 0 && *v >= hi).Clicked() {
				set(*v + b.d)
				*text = format(*v)
			}
		}
	})
	return changed
}

// toggle 是设置表里键为 key 的一项开关（存反面的表里已经翻过来，开 = 功能开着），desc 写在下面。
func (sf *settingsForm) toggle(c *wui.Context, label, desc string, s *workspace.Settings, key string, done func()) {
	set := workspace.Toggle(key)
	on := set.Get(s)
	sf.field(c, label, desc, func() {
		if sf.control(wui.Switch(c, &on)).Changed() {
			set.Set(s, on)
			done()
		}
	})
}

// textSetting 是设置表里键为 key 的一项文字输入（placeholder 空的不写），desc 写在下面；框绑着这一项的草稿（draft）。
func (sf *settingsForm) textSetting(c *wui.Context, label, desc string, s *workspace.Settings, key, placeholder string, done func()) {
	set := workspace.Text(key)
	v := sf.draft(key, set.Get(s))
	sf.field(c, label, desc, func() {
		in := sf.control(wui.TextInput(c, v).Width(settingCtlW))
		if placeholder != "" {
			in.Placeholder(placeholder)
		}
		if in.Changed() {
			set.Set(s, *v)
			done()
		}
	})
}

// webHostsField 是 Git 页的"网页风格"表：一行一台主机 → 风格（下拉五种）、"移除"；最后"添加主机"，
// 当前仓库的主机还没列就先填它。没列的主机按名字认（git.KindOf）。
func (sf *settingsForm) webHostsField(current func() *app.Repo, c *wui.Context, s *workspace.Settings, done func()) {
	drop := -1
	for i := range s.WebHosts {
		h := s.WebHosts[i]
		label, desc := "", ""
		if i == 0 {
			label, desc = i18n.T("网页风格"), i18n.T(webHostsDesc)
		}
		sf.field(c, label, desc, func() {
			wui.Row(c).Gap(8).AlignItems(wui.Center).Children(func() {
				host := sf.draft("webHosts."+strconv.Itoa(i)+".host", h.Host)
				if wui.TextInput(c, host).Width(170).Placeholder("git.example.com").Label(i18n.T("主机")).Changed() {
					s.SetWebHost(i, *host) // 存的是整理过的（去空白、小写），下一帧框里也是
					done()
				}
				opts := make([]string, len(workspace.WebKinds))
				sel := ""
				for j, k := range workspace.WebKinds {
					opts[j] = i18n.T(webKindNames[k])
					if k == h.Kind {
						sel = opts[j]
					}
				}
				if wui.Select(c, &sel, opts).MinWidth(150).Changed() {
					s.SetWebHostKind(i, workspace.WebKinds[slices.Index(opts, sel)])
					done()
				}
				if wui.Button(c, i18n.T("移除")).Tooltip(i18n.Tf("从网页风格表里拿掉 %s", h.Host)).Clicked() {
					drop = i
				}
			})
		})
	}
	if drop >= 0 { // 画完这一遍再删，循环里删会越界
		s.RemoveWebHost(drop)
		done()
	}
	label, desc := "", ""
	if len(s.WebHosts) == 0 {
		label, desc = i18n.T("网页风格"), i18n.T(webHostsDesc)
	}
	sf.field(c, label, desc, func() {
		if wui.Button(c, i18n.T("添加主机")).Clicked() {
			host, kind := "", "gitlab"
			if r := current(); r != nil && r.Extra.Web.OK() && s.WebKindFor(r.Extra.Web.Host) == "" {
				host, kind = r.Extra.Web.Host, string(r.Extra.Web.Kind)
			}
			s.AddWebHost(host, kind)
			done()
		}
	})
}

// profileEdit 是"其他配置"表一行里参数、环境两个框正在编辑的字：存的是拆好的 []string，边敲边拆了再拼会吃掉空格和引号。
// argsOf / envOf 是这两段字对应的存的值：存的变得和它不一样（别的窗口、JSON、导入改了）才按存的重新拼。
type profileEdit struct {
	args, env     string
	argsOf, envOf []string
}

// sync 让这一行的字跟上存的 p：存的没变（包括是这里刚敲的）就不动，免得边敲边重拼。
func (e *profileEdit) sync(p workspace.TermProfile) {
	if !slices.Equal(e.argsOf, p.Args) {
		args := make([]string, len(p.Args))
		for j, a := range p.Args {
			args[j] = shellrun.Quote(a)
		}
		e.args, e.argsOf = strings.Join(args, " "), slices.Clone(p.Args)
	}
	if !slices.Equal(e.envOf, p.Env) {
		e.env, e.envOf = strings.Join(p.Env, "\n"), slices.Clone(p.Env)
	}
}

// termProfilesField 是终端页的"其他配置"表：一行一个终端配置——名字、命令、"移除"，下面参数
// （空格分开，引号照 shell 的）和环境变量（每行一个 K=V）；最后"添加配置"。上面的 Shell 是默认。
func (sf *settingsForm) termProfilesField(c *wui.Context, s *workspace.Settings, edit *[]profileEdit, done func()) {
	t := c.Theme()
	if n := len(s.TermProfiles); len(*edit) > n { // 别的窗口删了几个
		*edit = (*edit)[:n]
	}
	for len(*edit) < len(s.TermProfiles) {
		*edit = append(*edit, profileEdit{})
	}
	for i, p := range s.TermProfiles { // 第一次画、别处改了：按存的重新拼
		(*edit)[i].sync(p)
	}
	drop := -1
	seen := map[string]bool{}
	for i := range s.TermProfiles {
		p, e := s.TermProfiles[i], &(*edit)[i]
		name := strings.TrimSpace(p.Name)
		why := ""
		switch {
		case name == "" || strings.TrimSpace(p.Shell) == "":
			why = i18n.T("名字和命令都填了才用")
		case seen[name]:
			why = i18n.T("和前面的重名，不用")
		}
		seen[name] = true
		label, desc := "", ""
		if i == 0 {
			label, desc = i18n.T("其他配置"), i18n.Tf(termProfilesDesc, workspace.MaxTermProfiles)
		}
		sf.field(c.Key(i), label, desc, func() {
			wui.Column(c).Gap(6).Children(func() {
				wui.Row(c).Gap(8).AlignItems(wui.Center).Children(func() {
					at := "termProfiles." + strconv.Itoa(i)
					if v := sf.draft(at+".name", p.Name); wui.TextInput(c, v).Width(100).Placeholder(i18n.T("名字")).Label(i18n.T("配置的名字")).Changed() {
						s.SetProfileName(i, *v)
						done()
					}
					if v := sf.draft(at+".shell", p.Shell); wui.TextInput(c, v).Width(152).Placeholder("/opt/homebrew/bin/fish").Label(i18n.T("命令")).Changed() {
						s.SetProfileShell(i, *v)
						done()
					}
					if wui.Button(c, i18n.T("移除")).Tooltip(i18n.Tf("从其他配置里拿掉 %s", name)).Clicked() {
						drop = i
					}
				})
				if wui.TextInput(c, &e.args).Width(260).Placeholder(i18n.T("参数，空格分开；空着是 -l")).Label(i18n.T("参数")).Changed() {
					s.SetProfileArgs(i, git.SplitWords(e.args))
					e.argsOf = slices.Clone(s.TermProfiles[i].Args)
					done()
				}
				if wui.TextArea(c, &e.env).Width(260).Height(48).Placeholder(i18n.T("环境变量，每行一个 KEY=value")).Label(i18n.T("环境变量")).Changed() {
					s.SetProfileEnv(i, e.env)
					e.envOf = slices.Clone(s.TermProfiles[i].Env)
					done()
				}
				if why != "" {
					wui.Text(c, why).FontSize(11).TextColor(t.Danger)
				}
			})
		})
	}
	if drop >= 0 { // 画完这一遍再删
		s.RemoveTermProfile(drop)
		*edit = slices.Delete(*edit, drop, drop+1)
		done()
	}
	label, desc := "", ""
	if len(s.TermProfiles) == 0 {
		label, desc = i18n.T("其他配置"), i18n.Tf(termProfilesDesc, workspace.MaxTermProfiles)
	}
	sf.field(c, label, desc, func() {
		if wui.Button(c, i18n.T("添加配置")).AlignSelf(wui.Start).Disabled(len(s.TermProfiles) >= workspace.MaxTermProfiles).Clicked() { // 按钮不跟着撑满一行
			if s.AddTermProfile() {
				*edit = append(*edit, profileEdit{})
				done()
			}
		}
	})
}

// toolTable 是格式化表和检查表共用的一张表：每种语言一行命令输入框，空着时灰字是内置默认；
// 先列有内置默认的几种（langs），再是设置里另加的（后面有“移除”），最后“添加一种语言”。
type toolTable struct {
	cmds      map[string]string                       // s.Formatters / s.Linters（只读：改走下面两个）
	set       func(lang, cmd string, hasDefault bool) // s.SetFormatter / s.SetLinter
	remove    func(lang string)                       // s.RemoveFormatter / s.RemoveLinter
	defaults  map[string]string                       // 内置默认
	langs     []string                                // 先列的（都有内置默认），按这个顺序
	extra     []string                                // 设置里另加的
	what      func(lang string) string
	hint      string // 没有内置默认的语言空着时的灰字
	removeTip func(lang string) string
}

// formatterTable 是格式化表。
func formatterTable(extraFormatterLangs func() []string, s *workspace.Settings) toolTable {
	return toolTable{s.Formatters, s.SetFormatter, s.RemoveFormatter, app.DefaultFormatters, app.FormatterLangs, extraFormatterLangs(),
		func(l string) string { return i18n.Tf("%s 的格式化命令", l) }, i18n.T("从标准输入读、写到标准输出的命令"),
		func(l string) string { return i18n.Tf("从格式化表里拿掉 %s", l) }}
}

// linterTable 是检查表。
func linterTable(extraLinterLangs func() []string, s *workspace.Settings) toolTable {
	return toolTable{s.Linters, s.SetLinter, s.RemoveLinter, problems.DefaultLinters, problems.LinterLangs, extraLinterLangs(),
		func(l string) string { return i18n.Tf("%s 的检查命令", l) }, i18n.T("输出 路径:行:列: 信息 的命令"),
		func(l string) string { return i18n.Tf("从检查表里拿掉 %s", l) }}
}

// draw 画整张表。
func (t toolTable) draw(sf *settingsForm, c *wui.Context, done func()) {
	sf.padY = 4
	defer func() { sf.padY = 9 }()
	for _, l := range append(slices.Clone(t.langs), t.extra...) {
		t.field(sf, c.Key(l), l, done)
	}
	t.add(sf, c, done)
}

// field 是表里一种语言的一行。
func (t toolTable) field(sf *settingsForm, c *wui.Context, lang string, done func()) {
	v := t.cmds[lang]
	def, builtin := t.defaults[lang]
	sf.field(c, lang, "", func() {
		wui.Row(c).Gap(8).AlignItems(wui.Center).Children(func() {
			in := wui.TextInput(c, &v).Width(260).Label(t.what(lang)) // 自己有名字（"Go 的格式化命令"），不拿语言名当标签
			if builtin {
				in.Placeholder(def)
			} else {
				in.Placeholder(t.hint)
			}
			if in.Changed() {
				t.set(lang, v, builtin) // 有内置默认的空着是回到默认（拿掉这一项）
				done()
			}
			if !builtin && wui.Button(c, i18n.T("移除")).Tooltip(t.removeTip(lang)).Clicked() {
				t.remove(lang)
				done()
			}
		})
	})
}

// add 是表最后的“添加一种语言”：表里还没有的语言里选一种，加一行空的命令。
func (t toolTable) add(sf *settingsForm, c *wui.Context, done func()) {
	opts := []string{i18n.T("选一种语言…")}
	for _, l := range highlight.Languages() {
		name := text.LanguageName(l)
		_, builtin := t.defaults[name]
		if _, listed := t.cmds[name]; !builtin && !listed {
			opts = append(opts, name)
		}
	}
	sel := opts[0]
	sf.field(c, i18n.T("添加一种语言"), "", func() {
		if sf.control(wui.Select(c, &sel, opts).MinWidth(settingCtlW)).Changed() && sel != opts[0] {
			t.set(sel, "", false) // 新加的语言没有内置默认：空着也留一行
			done()
		}
	})
}

// snippetDirFieldActs 是 snippetDirField 要语言服务器模块做的事（app.LSPMod 满足它）。
type snippetDirFieldActs interface {
	OpenSnippetDir()
	ReloadSnippets()
	SnippetDir() string
	SnippetDirExists() bool
	Snippets() *snippets.Set
}

// snippetDirField 是"片段"页的片段目录一项：路径（还没建的说一声），"打开片段目录"（没有就建、复制一份内置的当样板，在访达里打开）、
// "重新加载"，和读不了的文件。
func (sf *settingsForm) snippetDirField(act snippetDirFieldActs, c *wui.Context, label, desc string) {
	t := c.Theme()
	dir := act.SnippetDir()
	set := act.Snippets()
	sf.field(c, label, desc, func() {
		wui.Row(c).Gap(8).AlignItems(wui.Center).Children(func() {
			if wui.Button(c, i18n.T("打开片段目录")).Disabled(dir == "").Tooltip(i18n.T("没有就建，并复制一份内置的片段当样板；在访达里打开")).Clicked() {
				act.OpenSnippetDir()
			}
			if wui.Button(c, i18n.T("重新加载")).Tooltip(i18n.T("马上重读片段目录里的 JSON（平时用到时自己会看）")).Clicked() {
				act.ReloadSnippets()
			}
		})
	})
	where := dir
	if !act.SnippetDirExists() {
		where = i18n.Tf("%s（还没建，现在只有内置的）", dir)
	}
	if dir == "" && len(set.Errs) == 0 {
		return
	}
	wui.Column(c).Gap(4).Padding(0, 14, 10, 14).MinWidth(0).Children(func() {
		if dir != "" {
			wui.Text(c, where).Font(mono()).FontSize(11).TextColor(t.TextMuted).MinWidth(0)
		}
		for _, e := range set.Errs {
			wui.Text(c, i18n.Tf("读不了 %s", e)).FontSize(11.5).TextColor(t.Danger).MinWidth(0)
		}
	})
}

// snippetTables 是"片段"页底下的表：一种语言一节（所有语言的在最前），每行前缀、名字、来源（内置 / 文件名）、说明。只看不改：
// 改在片段目录的 JSON 里。
func snippetTables(snippets func() *snippets.Set, c *wui.Context) {
	t := c.Theme()
	set := snippets()
	cols := [3]float32{96, 120, 96} // 前缀、名字、来源；说明占剩下的
	row := func(cells [4]string, head bool) {
		wui.Row(c).Gap(10).Padding(3, 0).AlignItems(wui.Start).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			for i, s := range cells {
				x := wui.Text(c, s).FontSize(noteFont).MinWidth(0)
				switch {
				case head:
					x.FontSize(11).FontWeight(600).TextColor(t.TextMuted)
				case i == 0:
					x.Font(mono())
				case i == 2 || i == 3:
					x.TextColor(t.TextMuted)
				}
				if i < 3 {
					x.Width(cols[i]).Shrink(0).SingleLine()
				} else {
					x.Grow(1)
				}
			}
		})
	}
	for _, lang := range set.Langs() {
		wui.Column(c.Key(lang)).Gap(0).Margin(10, 0, 0, 0).Children(func() {
			wui.Text(c, snippetLangName(lang)).FontSize(bodyFont).FontWeight(600).Margin(0, 0, 4, 0)
			row([4]string{i18n.T("前缀"), i18n.T("名字"), i18n.T("来源"), i18n.T("说明")}, true)
			for _, sn := range set.Of(lang) {
				row([4]string{sn.Prefix, sn.Name, app.SnippetFileOf(sn), sn.Description()}, false)
			}
		})
	}
}

// snippetLangName 是片段文件名对应的语言名（go → Go）；global 是"所有语言"，编辑器不认识的照写文件名。
func snippetLangName(lang string) string {
	if lang == snippets.Global {
		return i18n.T("所有语言")
	}
	for _, l := range highlight.Languages() {
		if name := text.LanguageName(l); snippets.LangKey(name) == lang {
			return name
		}
	}
	return lang
}

// settingsGroups 是一页怎么分块：从这一项起另起一块，值是块上面的小标题（空的不写，中文原文）。
// 一页的第一项没列的，第一块没有标题；只有一项的页一整块。
var settingsGroups = map[[2]any]string{
	{0, "外观"}: "主题", {0, "界面缩放（%）"}: "界面", {0, "Markdown 预览里渲染 Mermaid 图和公式"}: "Markdown",
	{1, "字体"}: "文字", {1, "软换行"}: "显示", {1, "自动保存"}: "保存", {1, "本地历史"}: "本地历史",
	{2, "格式化命令"}: "格式化命令", {2, "检查命令"}: "检查命令",
	{3, "显示被忽略的文件"}: "列出什么",
	{4, "Shell"}:    "启动", {4, "字体"}: "外观", {4, "回滚（MB）"}: "行为", {4, "关掉窗口后终端继续在后台运行"}: "后台", {4, "agent 命令"}: "",
	{5, "拉取方式"}: "同步", {5, "在 Git 栏显示工作树"}: "显示", {5, "作者名字"}: "作者", {5, "网页风格"}: "在网页打开",
}

// settingsCards 画一页（after：格式化页底下那段说明后面的检查那组，afterFoot）：一块一块圆角底，块里一行一项、细线隔开。
// “材质”收在“窗口底”下面，选了通透才出来、往里缩一点。
func (sf *settingsForm) settingsCards(c *wui.Context, rows []settingRow, page int, vibrancy, after bool) {
	var groups [][]int
	var titles []string
	for i, r := range rows {
		if r.Page != page || afterFoot[r.Label] != after || r.Label == "材质" && !vibrancy {
			continue
		}
		title, ok := settingsGroups[[2]any{page, r.Label}]
		if page == lspPage { // 自定义服务器的名字是用户起的，没法列在 settingsGroups 里（lspGroup）
			title, ok = sf.lspGroup(r.Label)
		}
		if ok || len(groups) == 0 {
			groups, titles = append(groups, nil), append(titles, title)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], i)
	}
	wui.Column(c).Gap(14).Children(func() {
		for g, ids := range groups {
			settingsCard(c.Key(g), titles[g], func() {
				for j, i := range ids {
					if j > 0 {
						settingsSep(c.Key(-1 - i))
					}
					r := rows[i]
					indent := float32(0)
					if r.Label == "材质" {
						indent = 18
					}
					wui.Column(c.Key(i)).Padding(0, 0, 0, indent).Children(func() {
						r.Draw(c, i18n.T(r.Label), i18n.T(r.Desc))
					})
				}
			})
		}
	})
}

// settingsCard 是设置里的一块：上面灰的小标题（title 是中文原文，空的不写），下面一块圆角底，body 画里面的行。
func settingsCard(c *wui.Context, title string, body func()) {
	t := c.Theme()
	wui.Column(c).Gap(6).Children(func() {
		if title != "" {
			wui.Text(c, i18n.T(title)).FontSize(11.5).FontWeight(600).TextColor(t.TextMuted).Padding(0, 4)
		}
		wui.Column(c).Radius(10).Background(toolFill(t, 0.035)).BorderWidth(1).BorderColor(t.Border.Alpha(0.55)).Children(body)
	})
}

// settingsSep 是一块里两项之间的细线（两头空 14）。
func settingsSep(c *wui.Context) {
	wui.Box(c).Height(1).Margin(0, 14).Background(c.Theme().Border.Alpha(0.5))
}

// updateToggle 是“更新”页的一项开关（u 是这个窗口的 Proc.Updates），值在 mygo 的 updater 插件里（PathUserData 的 updater.json），不进 state.json。
// 这个构建不能自己更新（go run、开发构建、测试里没接上）时灰着；on 给了时还要它为真才能开（自动安装要先开着自动检查）。
func (sf *settingsForm) updateToggle(u *app.UpdateHooks, c *wui.Context, label, desc string, get func(*app.UpdateHooks) func() bool, set func(*app.UpdateHooks) func(bool), on func(*app.UpdateHooks) bool) {
	usable := u != nil && u.Enabled != nil && u.Enabled() && get(u) != nil && set(u) != nil
	v := usable && get(u)()
	row := sf.field(c, label, desc, func() {
		sw := sf.control(wui.Switch(c, &v))
		if usable && sw.Changed() {
			set(u)(v)
		}
	})
	if !usable || (on != nil && !on(u)) {
		row.Disabled(true)
	}
}

// updateStatusField 是“更新”页的“版本”：现在的版本、上次检查、找到的新版本，和“检查更新…”（开更新窗口，
// 最新、出错、这个构建不能自己更新都在窗口里说）。
func (sf *settingsForm) updateStatusField(proc *app.Process, update func(func()), checkUpdates func(), c *wui.Context, label string) {
	t := c.Theme()
	u := proc.Updates
	msg := version.App
	switch {
	case u == nil || u.Enabled == nil || !u.Enabled():
		msg += " · " + i18n.T("这个构建不能自己更新")
	case u.Available != nil && u.Available() != "":
		msg += " · " + i18n.Tf("%s 可以更新", u.Available())
	case u.LastCheck != nil && !u.LastCheck().IsZero():
		msg += " · " + i18n.Tf("%s检查过", git.Ago(u.LastCheck()))
	}
	sf.field(c, label, "", func() {
		wui.Row(c).Gap(10).AlignItems(wui.Center).Children(func() {
			wui.Text(c, msg).FontSize(bodyFont).TextColor(t.TextMuted)
			if wui.Button(c, i18n.T("检查更新…")).Disabled(u == nil).Tooltip(i18n.T("现在就去 GitHub 看有没有新版本")).Clicked() {
				update(checkUpdates)
			}
		})
	})
}
