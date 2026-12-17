package ui

import (
	"cmp"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置窗口里有哪些项：一组一个函数，名字和说明是中文原文。怎么画在 settingsctl.go。

// 设置窗口里每一项可选的值（state.json 里存的）对应的名字；显示时过 i18n.T。
var (
	themeNames      = map[string]string{"": "跟随系统", "light": "浅色", "dark": "深色"}
	lookNames       = map[string]string{"": "VS Code", "grove": "Grove"}
	backdropNames   = map[string]string{"": "柔和", "flat": "纯色", "vibrancy": "通透"}
	materialNames   = map[string]string{"": "侧栏", "under-window": "窗口下", "popover": "弹出层", "menu": "菜单", "glass": "玻璃"}
	accentNames     = withDefault(map[string]string{"system": "跟随系统", "black": "黑", "blue": "蓝", "forest": "森绿", "steel": "钢蓝", "ink": "墨蓝", "graphite": "石墨", "teal": "青绿", "indigo": "靛紫"}, workspace.DefaultAccent)
	indentNames     = map[string]string{"": "跟文件里用的", "tab": "Tab", "2": "2 个空格", "4": "4 个空格", "8": "8 个空格"}
	wrapNames       = map[string]string{"": "Markdown 和纯文本", "all": "所有文件", "off": "关"}
	whitespaceNames = map[string]string{"": "只在选中的文字里", "all": "全部", "trailing": "只在行尾", "none": "不显示"}
	autoSaveNames   = map[string]string{"": "关", "blur": "窗口切走时", "delay": "停手 1 秒后"}
	termThemeNames  = map[string]string{"": "跟随外观", "light": "浅色", "dark": "深色"}
	termDockNames   = map[string]string{"": "底栏", "right": "右边"}
	pullModeNames   = map[string]string{"": "只快进（--ff-only）", "rebase": "变基（--rebase --autostash）", "merge": "合并（--no-rebase）"}
	langNames       = map[string]string{"en": "English", "zh": "中文"}
	iconStyleNames  = map[string]string{"": "彩色底块", "plain": "线形"}
	webKindNames    = map[string]string{"github": "GitHub", "gitlab": "GitLab", "bitbucket": "Bitbucket", "gitea": "Gitea / Forgejo", "generic": "通用（GitHub 的路径）"}
)

// withDefault 给 names 加上 "" 的名字：存成 "" 的是默认的那个 def。
func withDefault(names map[string]string, def string) map[string]string {
	names[""] = names[def]
	return names
}

// lookRows 是“外观”一组。
func lookRows(t settingsTable, setZoom func(percent int)) []settingRow {
	material := t.choice(pageLook, "材质", "透出桌面的是哪种系统材质，改了马上换；玻璃要 macOS 26，更早的系统里像弹出层", "material", materialNames)
	material.When = func() bool { return t.set.Backdrop == "vibrancy" }
	return []settingRow{
		t.choice(pageLook, "外观", "", "theme", themeNames),
		t.choice(pageLook, "风格", "VS Code 是不透明的平面和 VS Code 的代码配色；Grove 是窗口底上的圆角卡片，窗口底和材质只在 Grove 风格里用", "look", lookNames),
		t.choice(pageLook, "窗口底", "柔和是纯色底上几团淡淡的颜色；纯色一色到底；通透透出桌面的系统材质，稍费内存", "backdrop", backdropNames),
		material,
		t.choice(pageLook, "强调色", "按钮、选中的行、焦点环和选中的文字用的颜色；跟随系统是系统设置里的强调色", "accent", accentNames),
		t.toggle(pageLook, "选中行用淡底", "列表里选中的行是强调色淡淡的一层、左边一道竖条，字不换色；关着是强调色的实心块", "solidSelection"),
		t.number(pageLook, "浮层不透明度（%）", "菜单、命令面板、对话框、悬停提示的底色盖多少：越小越透，底下的内容糊开透出来；100 是不透明的。系统开了“减少透明度”时总是不透明", "frostOpacity"),
		settingRow{Page: pageLook, Label: "界面缩放（%）", Desc: "放大、缩小、回到 100% 的快捷键；所有窗口一起", Draw: func(f settingField) {
			z := workspace.Number("zoom") // 改了走 Prefs().SetZoom：所有窗口一起，提示一行百分数
			f.row(func() wui.Element {
				return numberBox(f, z.Min, z.Max, z.Step, func() float64 { return z.Get(t.set) }, func(v float64) { setZoom(int(v)) })
			})
		}}.now(zoomDesc),
		t.toggle(pageLook, "Markdown 预览里渲染 Mermaid 图和公式", "关了只显示代码块和公式的 TeX 原文；渲染用一个看不见的网页视图，60 秒不用就关掉", "noDiagrams"),
		t.toggle(pageLook, "Markdown 预览里显示网上的图片", "README 里 https 地址的徽章、截图；只取图片本身，不带 Cookie。关了显示图片的说明文字", "noRemoteImages"),
		t.toggle(pageLook, "并排预览跟着编辑器滚", "滚源文件时并排的 Markdown 预览滚到对应的地方（VS Code 的 scrollPreviewWithEditor）", "noPreviewScrollSync"),
		t.toggle(pageLook, "编辑器跟着并排预览滚", "在并排的 Markdown 预览上滚时源文件跟过去（VS Code 的 scrollEditorWithPreview）", "noEditorScrollSync"),
	}
}

// editorRows 是“编辑器”一组。
func editorRows(t settingsTable, host *app.Host, hist app.HistMod) []settingRow {
	return []settingRow{
		t.pick(pageEditor, "字体", "", "editorFont", monoFonts, func(f string) string { return cmp.Or(f, i18n.Tf("默认（%s）", fonts.Mono())) }),
		t.number(pageEditor, "字号", "", "editorSize"),
		t.choice(pageEditor, "缩进", "文件里还看不出来时按语言的习惯", "indent", indentNames),
		t.choice(pageEditor, "软换行", "长行折到窗口宽度；快捷键只切换当前文件", "wrap", wrapNames).now(func() string {
			return app.Tip(i18n.T("长行折到窗口宽度；快捷键只切换当前文件"), "view.softWrap")
		}),
		t.toggle(pageEditor, "粘性滚动", "滚动时把当前函数 / 类 / 标题吸在编辑器顶上", "noStickyScroll"),
		t.toggle(pageEditor, "敲字时提示补全", "代码文件里敲字就列出这个文件、开着的文件和符号索引里的词；⌃Space 随时手动提示", "noWordComplete"),
		t.toggle(pageEditor, "悬停时显示定义", "指针停在代码里的名字上，给出它的声明、注释和在哪个仓库哪一行；看光标处的用命令面板里的“显示悬停提示”", "noHoverDefinition"),
		t.choice(pageEditor, "显示空白字符", "", "whitespace", whitespaceNames),
		t.choice(pageEditor, "自动保存", "", "autoSave", autoSaveNames),
		t.toggle(pageEditor, "保存时去掉行尾空白", "光标所在的行不动；Markdown 里正好两个空格的硬换行留着", "trimTrailing"),
		t.toggle(pageEditor, "保存时补上末尾换行", "", "finalNewline"),
		t.toggle(pageEditor, "本地历史", "每次保存在状态目录里留一份（大于 256 KB、二进制、图片、隐藏的文件不记）；文件历史里和提交按时间排在一起，能比较、恢复。删掉的文件用“从本地历史恢复文件…”拿回来", "noLocalHistory"),
		localHistoryRow(t, host, hist),
	}
}

// formatRows 是“格式化”一组；检查那两项画在格式化那段说明后面另起的一组（afterFoot）。
func formatRows(t settingsTable, extraFormatters, extraLinters func() []string) []settingRow {
	return []settingRow{
		t.toggle(pageFormat, "保存时格式化", "保存时先跑这种语言的格式化命令再存；失败了照样存，提示一次", "formatOnSave").now(formatOnSaveDesc),
		// 格式化表算一项（名字不画：每行是语言名），说明是这一页底下那段
		{Page: pageFormat, Label: "格式化命令", Desc: formatterFoot, Draw: formatterTable(t, extraFormatters).draw},
		t.toggle(pageFormat, "保存时检查", "保存后跑这种语言的检查命令，问题标进编辑器（波浪线）、列进底栏的问题面板；没装、失败提示一次", "lintOnSave"),
		{Page: pageFormat, Label: "检查命令", Desc: lintFoot, Draw: linterTable(t, extraLinters).draw},
	}
}

// treeRows 是“文件树”一组。
func treeRows(t settingsTable) []settingRow {
	return []settingRow{
		t.toggle(pageTree, "文件树跟随当前文件", "换了标签，文件树展开到那个文件、选中它（不抢焦点）；关着时用文件树头上的“定位当前文件”", "treeNoFollow").now(func() string {
			return app.Tip(i18n.T("换了标签，文件树展开到那个文件、选中它（不抢焦点）；关着时用文件树头上的“定位当前文件”"), "file.revealCurrent")
		}),
		t.toggle(pageTree, "合并只有一个子目录的目录", "只有一个子目录、没有文件的目录跟它的子目录显示成一行，如 internal / ui", "treeNoCompact"),
		t.toggle(pageTree, "缩进参考线", "每一层缩进画一道细竖线，光标所在的那一层深一点", "treeNoGuides"),
		t.toggle(pageTree, "按 Git 状态给文件名着色", "改了的黄、新的和没跟踪的绿、删了的灰加删除线、冲突的红；关着时只有名字后面的字母带色", "treeNoStatusColors"),
		t.choice(pageTree, "图标风格", "彩色底块是类别色的淡色圆角块上一个同色的图标，目录按名字上色、带用途符号；线形是单色的线框图标。文件树、标签、快速打开、搜索结果都跟着换", "treeIconsPlain", iconStyleNames),
		t.toggle(pageTree, "显示被忽略的文件", "被 .gitignore 忽略的文件和目录灰显在文件树里；搜索和快速打开仍不含它们", "showIgnored"),
		t.toggle(pageTree, "显示打开的编辑器", "文件树上面一段，所有编辑器组的标签各一行；拆分了按组分开。视图菜单里也能开关", "showOpenEditors"),
		t.text(pageTree, "隐藏的文件", "glob，逗号分开，从每个仓库的根算起（**/ 开头的哪一级都算）；和工作区文件、仓库 .vscode/settings.json 的 files.exclude 并在一起。文件树、快速打开、搜索都看不到，Git 栏的改动照常列", "exclude", "**/node_modules, **/*.log"),
	}
}

// termRows 是“终端”一组。
func termRows(t settingsTable, win *app.Window, term app.TermMod, daemonChanged func()) []settingRow {
	return []settingRow{
		t.text(pageTerm, "Shell", "默认是 $SHELL；新开的终端生效，格式化命令也用它", "shell", ""),
		settingRow{Page: pageTerm, Label: "其他配置", Desc: termProfilesDesc, Draw: t.termProfiles}.now(func() string { return i18n.Tf(termProfilesDesc, workspace.MaxTermProfiles) }),
		t.pick(pageTerm, "字体", "", "termFont", monoFonts, func(f string) string { return cmp.Or(f, i18n.T("跟编辑器一样")) }),
		t.number(pageTerm, "字号", "", "termSize"),
		t.pick(pageTerm, "配色", "", "termTheme", func() []string { return append(slices.Clone(workspace.TermThemes), terminal.GhosttyThemes()...) }, named(termThemeNames)),
		t.number(pageTerm, "回滚（MB）", "", "scrollback"),
		t.toggle(pageTerm, "光标闪烁", "默认不闪（闪烁的光标让窗口一直在画，多占内存）；新开的终端生效", "termBlink"),
		t.toggle(pageTerm, "⌥ 作为 Meta 键", "⌥ 加一个键发 Esc 加那个键（Emacs、shell 里的 ⌥B / ⌥F 跳词），⌥ 就打不出特殊字符了；新开的终端生效", "termOptionAsAlt"),
		t.toggle(pageTerm, "选中即复制", "在终端里拖选文字，松手就复制到剪贴板", "termCopyOnSelect"),
		t.choice(pageTerm, "位置", "", "termDock", termDockNames),
		settingsTable{set: t.set, done: func() { t.done(); daemonChanged() }}.toggle(pageTerm, "关掉窗口后终端继续在后台运行", termdDesc, "termDaemon").now(func() string { return i18n.Tf(termdDesc, termdMB) }),
		{Page: pageTerm, Label: "后台", Desc: "终端后台进程在不在跑、几个会话；停止…", Draw: func(f settingField) { termdField(f.titled(f.label), win, term) }},
		t.text(pageTerm, "agent 命令", "终端前台是这些命令时，标签上标出 agent 在等你（停下来了、响铃）或运行中；claude、codex、gemini、aider、opencode 不用写。逗号分开", "agentNames", "goose, amp"),
		t.toggle(pageTerm, "agent 等你时发系统通知", "Grove 的窗口不在最前面时弹一条，点了回到那个终端；第一次 macOS 会问让不让发。声音和样式在系统设置 → 通知里调", "noAgentNotify"),
	}
}

// gitRows 是“Git”一组；current 是当前仓库。
func gitRows(t settingsTable, current func() *app.Repo) []settingRow {
	return []settingRow{
		t.choice(pageGit, "拉取方式", "", "pullMode", pullModeNames),
		t.toggle(pageGit, "提交后推送", "提交成功后马上推送当前分支（默认关）", "autoPush"),
		t.toggle(pageGit, "在 Git 栏显示工作树", "工作树组、顶上的“需要你”条和段头的工作树数；关着时都不出现，也不再盯各工作树的目录（默认关）", "showWorktrees"),
		t.toggle(pageGit, "在 Git 栏显示贮藏", "贮藏组和段头的贮藏数；关着时贮藏还在，贮藏、弹出贮藏照常能用（默认关）", "showStashes"),
		t.toggle(pageGit, "行内 blame", "光标所在行的行尾显示作者、多久前和提交摘要（改了没保存时不显示）", "noInlineBlame"),
		t.toggle(pageGit, "状态栏 blame", "状态栏写光标所在行是谁、多久前改的；点了在右栏历史里看那次提交（改了没保存时不显示）", "noBlameStatus"),
		t.text(pageGit, "作者名字", "名字和邮箱都填了才用，否则用 git 自己的配置", "authorName", ""),
		t.text(pageGit, "作者邮箱", "", "authorEmail", ""),
		{Page: pageGit, Label: "网页风格", Desc: webHostsDesc, Draw: func(f settingField) { t.webHosts(f, current) }},
	}
}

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

// termdMB 是终端后台进程自己大约占多少内存（MB，不算里面的 shell），是实测的数。
const termdMB = 10

// termdField 是终端设置里"后台"一项：终端后台进程在不在跑、几个会话、几个没在任何窗口里，和"停止…"。
// 停止要问一声，问的对话框在工作台窗口里（先把它叫到前面）。
func termdField(f settingField, win *app.Window, term app.TermMod) {
	h := hook()
	st := read(func() app.TermdState { return term.TermdStatus(func() { h.c.Post(h.changed) }) })
	f.row(func() (none wui.Element) {
		buttonRow(10, func() {
			wui.Text(func() string {
				if st := st.Get(); st.Running {
					return i18n.Tn("%d 个会话（%d 个没在任何窗口里）", st.Total, st.Loose)
				}
				return i18n.T("没在运行")
			}).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.TextMuted))
			wui.Button(i18n.T("停止…")).Disabled(func() bool { return !st.Get().Running || st.Get().Total == 0 }).Tooltip(i18n.T("停止终端后台进程…")).OnClick(func() {
				if win.Win != nil {
					win.Win.Focus()
				}
				win.Update(term.StopTermDaemon)
			})
		})
		return
	})
}

// localHistoryRow 是“本地历史保留”：几天，下面一行灰字——现在占多少、几个文件（后台算），和“在访达中显示”。
func localHistoryRow(t settingsTable, host *app.Host, hist app.HistMod) settingRow {
	r := t.pick(pageEditor, "本地历史保留", "", "historyDays", nil, func(v string) string { return i18n.Tf("%s 天", v) })
	days := r.Draw
	r.Draw = func(f settingField) {
		f.off = func() bool { return !workspace.Toggle("noLocalHistory").Get(t.set) }
		days(f)
		h := hook()
		wui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 14, 10, 14)).Children(func() {
			wui.Text(read(func() string {
				b, n, ok := hist.LocalUsage()
				if !ok {
					h.wakeIn(200 * time.Millisecond) // 算好了只告诉工作台窗口
					return i18n.T("正在算…")
				}
				return i18n.Tn("现在 %s · %d 个文件", docs.HumanSize(b), n)
			})).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			linkButton(i18n.T("在访达中显示"), i18n.T("本地历史的目录")).OnClick(func() {
				if d := hist.LocalHistDir(); d != "" {
					host.InFinder(d)
				}
			})
		})
	}
	return r
}

// monoFonts 是能选的等宽字体："" 是自带的那款，后面是系统里的。
func monoFonts() []string {
	out := []string{""}
	for _, f := range wui.FontFamilies() {
		if f.Monospaced && f.Name != fonts.Mono() {
			out = append(out, f.Name)
		}
	}
	return out
}

// langRows 是“语言”一组：界面语言，没选过（存的 ""）时显示现在用着的那种（应用默认英文），选了存 "en" / "zh"。
func langRows(t settingsTable) []settingRow {
	c := workspace.Choice("lang")
	return []settingRow{{Page: pageLang, Label: "界面语言", Draw: func(f settingField) {
		f.row(func() wui.Element {
			return pickBox(boundTo(func() string {
				if v := c.Get(t.set); v != "" {
					return v
				}
				if i18n.Lang() == "en" {
					return "en"
				}
				return "zh"
			}, func(v string) {
				c.Set(t.set, v)
				t.done()
			}), func() []string { return i18n.Langs }, named(langNames))
		})
	}}}
}

// snippetRows 是“片段”一组（底下的表是 snippetTables）：片段目录的路径（还没建的说一声），"打开片段目录"
// （没有就建、复制一份内置的当样板，在访达里打开）、"重新加载"，和读不了的文件。
func snippetRows(act langclient.Mod) []settingRow {
	return []settingRow{{Page: pageSnippets, Label: "片段目录", Desc: snippetDirDesc, Draw: func(f settingField) {
		dir := act.SnippetDir()
		f.row(func() (none wui.Element) {
			buttonRow(8, func() {
				wui.Button(i18n.T("打开片段目录")).Disabled(dir == "").Tooltip(i18n.T("没有就建，并复制一份内置的片段当样板；在访达里打开")).OnClick(act.OpenSnippetDir)
				wui.Button(i18n.T("重新加载")).Tooltip(i18n.T("马上重读片段目录里的 JSON（平时用到时自己会看）")).OnClick(act.ReloadSnippets)
			})
			return
		})
		errs := readList(func() []string { return act.Snippets().Errs })
		wui.Column().Style(s.Gap(4), s.Padding(0, 14, 10, 14), s.MinWidth(0)).Hidden(func() bool { return dir == "" && len(errs.Get()) == 0 }).Children(func() {
			if dir != "" {
				wui.Text(read(func() string {
					if act.SnippetDirExists() {
						return dir
					}
					return i18n.Tf("%s（还没建，现在只有内置的）", dir)
				})).Style(s.Font(mono()), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			}
			wui.For(errs, func(e string) string { return e }, func(e string) {
				wui.Text(i18n.Tf("读不了 %s", e)).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger), s.MinWidth(0))
			})
		})
	}}}
}

// snippetTables 是"片段"页底下的表：一种语言一节（所有语言的在最前），每行前缀、名字、来源（内置 / 文件名）、说明。只看不改：
// 改在片段目录的 JSON 里。
func snippetTables(set *snippets.Set) {
	t := theme()
	cols := [3]float32{96, 120, 96} // 前缀、名字、来源；说明占剩下的
	row := func(cells [4]string, head bool) {
		wui.Row().Style(s.Gap(10), s.Padding(3, 0), s.Align(s.Start), s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border)).Children(func() {
			for i, c := range cells {
				x := wui.Text(c).Style(s.FontSize(noteFont), s.MinWidth(0))
				switch {
				case head:
					x.Style(s.FontSize(11), s.FontWeight(600), s.TextColor(t.TextMuted))
				case i == 0:
					x.Style(s.Font(mono()))
				case i == 2 || i == 3:
					x.Style(s.TextColor(t.TextMuted))
				}
				if i < 3 {
					x.Style(s.Width(cols[i]), s.NoShrink(true), s.SingleLine(true))
				} else {
					x.Style(s.Grow(1))
				}
			}
		})
	}
	for _, lang := range set.Langs() {
		wui.Column().Style(s.Margin(10, 0, 0, 0)).Children(func() {
			wui.Text(snippetLangName(lang)).Style(s.FontSize(bodyFont), s.FontWeight(600), s.Margin(0, 0, 4, 0))
			row([4]string{i18n.T("前缀"), i18n.T("名字"), i18n.T("来源"), i18n.T("说明")}, true)
			for _, sn := range set.Of(lang) {
				row([4]string{sn.Prefix, sn.Name, langclient.SnippetFileOf(sn), sn.Description()}, false)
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

// updateRows 是“更新”一组。两个开关的值在 mygo 的 updater 插件里（PathUserData 的 updater.json），不进 state.json；这个构建
// 不能自己更新（go run、开发构建、测试里没接上）时灰着，自动安装还要先开着自动检查。
func updateRows(proc *app.Process, update func(func()), checkUpdates func()) []settingRow {
	hooks := func() app.UpdateHooks { // 没接上是零值
		if u := proc.Updates; u != nil {
			return *u
		}
		return app.UpdateHooks{}
	}
	toggle := func(label, desc string, get func(app.UpdateHooks) func() bool, set func(app.UpdateHooks) func(bool), need func() bool) settingRow {
		usable := func() bool {
			u := hooks()
			return u.Enabled != nil && u.Enabled() && get(u) != nil && set(u) != nil
		}
		on := func() bool { return usable() && get(hooks())() }
		return settingRow{Page: pageUpdates, Label: label, Desc: desc, Draw: func(f settingField) {
			f.off = func() bool { return !usable() || !need() }
			f.row(func() wui.Element {
				return wui.Switch(boundTo(on, func(v bool) {
					if usable() {
						set(hooks())(v)
					}
				}), "")
			})
		}}
	}
	return []settingRow{
		toggle("自动检查更新", "每天在后台看一次 GitHub 上有没有新版本，有就弹窗说改了什么，装不装由你",
			func(u app.UpdateHooks) func() bool { return u.AutoCheck }, func(u app.UpdateHooks) func(bool) { return u.SetAutoCheck },
			func() bool { return true }),
		toggle("自动下载并安装更新", "有新版本不问就下载、验签、装好，下次启动时生效",
			func(u app.UpdateHooks) func() bool { return u.AutoDownload }, func(u app.UpdateHooks) func(bool) { return u.SetAutoDownload },
			func() bool { return hooks().AutoCheck != nil && hooks().AutoCheck() }),
		{Page: pageUpdates, Label: "版本", Draw: func(f settingField) { versionField(f, proc, hooks, update, checkUpdates) }},
	}
}

// versionField 是“更新”页的“版本”：现在的版本、上次检查、找到的新版本，和“检查更新…”（开更新窗口，
// 最新、出错、这个构建不能自己更新都在窗口里说）。
func versionField(f settingField, proc *app.Process, hooks func() app.UpdateHooks, update func(func()), checkUpdates func()) {
	f.row(func() (none wui.Element) {
		buttonRow(10, func() {
			wui.Text(read(func() string {
				u := hooks()
				msg := version.App
				switch {
				case u.Enabled == nil || !u.Enabled():
					msg += " · " + i18n.T("这个构建不能自己更新")
				case u.Available != nil && u.Available() != "":
					msg += " · " + i18n.Tf("%s 可以更新", u.Available())
				case u.LastCheck != nil && !u.LastCheck().IsZero():
					msg += " · " + i18n.Tf("%s检查过", agoNow(u.LastCheck()))
				}
				return msg
			})).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.TextMuted))
			wui.Button(i18n.T("检查更新…")).Disabled(read(func() bool { return proc.Updates == nil })).Tooltip(i18n.T("现在就去 GitHub 看有没有新版本")).OnClick(func() { update(checkUpdates) })
		})
		return
	})
}
