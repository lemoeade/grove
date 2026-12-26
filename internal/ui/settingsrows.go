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
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置窗口里有哪些项：一组一个函数，名字和说明是中文原文。怎么画在 settingsctl.go。

// 设置窗口里每一项可选的值（state.json 里存的）对应的名字；显示时过 i18n.T。
var (
	themeNames      = map[string]string{"": "跟随系统", "light": "浅色", "dark": "深色"}
	accentNames     = withDefault(map[string]string{"system": "跟随系统", "black": "黑", "blue": "蓝", "forest": "森绿", "steel": "钢蓝", "ink": "墨蓝", "graphite": "石墨", "teal": "青绿", "indigo": "靛紫"}, workspace.DefaultAccent)
	indentNames     = map[string]string{"": "跟文件里用的", "tab": "Tab", "2": "2 个空格", "4": "4 个空格", "8": "8 个空格"}
	wrapNames       = map[string]string{"": "Markdown 和纯文本", "all": "所有文件", "off": "关"}
	whitespaceNames = map[string]string{"": "只在选中的文字里", "all": "全部", "trailing": "只在行尾", "none": "不显示"}
	problemNames    = map[string]string{"": "光标所在的行", "all": "每一行", "off": "关"}
	autoSaveNames   = map[string]string{"": "关", "blur": "窗口切走时", "delay": "停手 1 秒后"}
	termThemeNames  = map[string]string{"": "跟随外观", "light": "浅色", "dark": "深色"}
	termDockNames   = map[string]string{"": "下面", "right": "右边"}
	pullModeNames   = map[string]string{"": "只快进（--ff-only）", "rebase": "变基（--rebase --autostash）", "merge": "合并（--no-rebase）"}
	langNames       = map[string]string{"en": "English", "zh": "中文"}
	iconStyleNames  = map[string]string{"": "彩色", "plain": "线形"}
	webKindNames    = map[string]string{"github": "GitHub", "gitlab": "GitLab", "bitbucket": "Bitbucket", "gitea": "Gitea / Forgejo", "generic": "通用（GitHub 的路径）"}
)

// withDefault 给 names 加上 "" 的名字：存成 "" 的是默认的那个 def。
func withDefault(names map[string]string, def string) map[string]string {
	names[""] = names[def]
	return names
}

// lookRows 是“外观”一组。
func lookRows(t settingsTable, setZoom func(percent int)) []settingRow {
	return []settingRow{
		t.choice(pageLook, "theme", "", themeNames),
		t.choice(pageLook, "accent", "按钮、选中的行、焦点环和选中的文字；跟随系统是系统设置里的强调色", accentNames),
		t.toggle(pageLook, "solidSelection", "关着时，选中的行是强调色的实心块"),
		t.number(pageLook, "frostOpacity", "菜单、命令面板、对话框和提示；越小越透，系统开了“减少透明度”时总是不透明"),
		zoomRow(t, setZoom),
		t.toggle(pageLook, "noDiagrams", "关了显示代码块和 TeX 原文").as("渲染 Mermaid 图和公式"),
		t.toggle(pageLook, "noRemoteImages", "README 里的徽章、截图；只取图片，不带 Cookie").as("显示网上的图片"),
		t.toggle(pageLook, "noPreviewScrollSync", "滚源文件时，并排的预览滚到对应的地方"),
		t.toggle(pageLook, "noEditorScrollSync", "滚并排的预览时，源文件跟过去"),
	}
}

// zoomRow 是界面缩放。改了走 Prefs().SetZoom：所有窗口一起，提示一行百分数。
func zoomRow(t settingsTable, setZoom func(percent int)) settingRow {
	z := workspace.Number("zoom")
	r := t.number(pageLook, "zoom", "放大、缩小、回到 100% 的快捷键；所有窗口一起").now(zoomDesc)
	r.Draw = func(f settingField) {
		f.row(func() wui.Element {
			return numberBox(f, z, func() float64 { return z.Get(t.set) }, func(v float64) { setZoom(int(v)) })
		})
	}
	return r
}

// editorRows 是“编辑器”一组。
func editorRows(t settingsTable, host *app.Host, hist app.HistMod) []settingRow {
	return []settingRow{
		t.pick(pageEditor, "editorFont", "", monoFonts, func(f string) string { return cmp.Or(f, i18n.Tf("默认（%s）", fonts.Mono())) }).as("字体"),
		t.number(pageEditor, "editorSize", "").as("字号"),
		t.number(pageEditor, "lineHeight", "Diff 也用它"),
		t.choice(pageEditor, "indent", "文件里还看不出来时按语言的习惯", indentNames),
		t.choice(pageEditor, "wrap", "快捷键只切换当前文件", wrapNames).now(func() string {
			return app.Tip(i18n.T("快捷键只切换当前文件"), "view.softWrap")
		}),
		t.toggle(pageEditor, "minimap", "编辑器右边整个文件的缩略图"),
		t.choice(pageEditor, "problemText", "指针停上去看全文", problemNames),
		t.toggle(pageEditor, "noStickyScroll", "滚动时把当前函数、类、标题吸在编辑器顶上"),
		t.toggle(pageEditor, "noHoverDefinition", "指针停在名字上，给出它的声明、注释和在哪一行"),
		t.choice(pageEditor, "whitespace", "", whitespaceNames),
		t.toggle(pageEditor, "noWordComplete", "从这个文件、开着的文件和符号索引里找词；⌃Space 随时提示"),
		t.toggle(pageEditor, "noContinueLines", "在空的一行上再回车就结束；⌘Z 只撤掉补上的记号"),
		t.toggle(pageEditor, "noCloseTags", "HTML 和 JSX 里，打完开始标签的 > 就补"),
		t.toggle(pageEditor, "noPasteIndent", "几行代码整块挪到光标那里的缩进；⌘Z 只撤掉挪的缩进"),
		t.choice(pageEditor, "autoSave", "", autoSaveNames),
		t.toggle(pageEditor, "noKeepUnsaved", "退出和换工作区时不问，下次打开还在；崩溃了也能恢复"),
		t.toggle(pageEditor, "trimTrailing", "光标所在的行不动，Markdown 的硬换行留着"),
		t.toggle(pageEditor, "finalNewline", ""),
		t.toggle(pageEditor, "noLocalHistory", "能比较、恢复；大于 256 KB 的和二进制文件不记").as("记下每次保存"),
		localHistoryRow(t, host, hist),
	}
}

// formatRows 是“格式化和检查”一组；检查那两项画在格式化那段说明后面另起的一组（afterFoot）。tree 知道工作区里有哪些语言，
// open 是按设置键取的“展没展开别的语言”。
func formatRows(t settingsTable, extraFormatters, extraLinters func() []string, tree app.TreeMod, open func(key string) *wui.Signal[bool]) []settingRow {
	return []settingRow{
		t.toggle(pageFormat, "formatOnSave", "失败了照样存，提示一次"),
		formatterTable(t, extraFormatters, tree, open("formatters")).setting(pageFormat, "formatters", formatterFoot),
		t.toggle(pageFormat, "lintOnSave", "问题标进编辑器，列进底栏的问题面板"),
		linterTable(t, extraLinters, tree, open("linters")).setting(pageFormat, "linters", lintFoot),
	}
}

// treeRows 是“文件树”一组。
func treeRows(t settingsTable) []settingRow {
	return []settingRow{
		t.toggle(pageTree, "treeNoFollow", "换了标签就展开到那个文件；关着时用“在文件树里显示当前文件”").now(func() string {
			return app.Tip(i18n.T("换了标签就展开到那个文件；关着时用“在文件树里显示当前文件”"), "file.revealCurrent")
		}),
		t.toggle(pageTree, "treeNoCompact", "显示成一行，如 internal / ui"),
		t.toggle(pageTree, "treeNoGuides", "光标所在的那一层深一点"),
		t.toggle(pageTree, "treeNoStatusColors", "关着时只有名字后面的字母带色"),
		t.choice(pageTree, "treeIconsPlain", "文件树、标签、快速打开和搜索结果都用它", iconStyleNames),
		t.toggle(pageTree, "showIgnored", "灰着显示；搜索和快速打开还是不含它们"),
		t.toggle(pageTree, "showOpenEditors", "文件树上面一段，每个标签一行"),
		t.text(pageTree, "exclude", "glob，逗号分开，和仓库里的 files.exclude 一起算。文件树、快速打开和搜索里没有，Git 栏照常列", fixed("**/node_modules, **/*.log")),
	}
}

// termRows 是“终端”一组。
func termRows(t settingsTable, win *app.Window, term app.TermMod, daemonChanged func()) []settingRow {
	daemon := t
	daemon.done = func() { t.done(); daemonChanged() }
	return []settingRow{
		t.text(pageTerm, "shell", "格式化和检查命令也用它", shellrun.Default),
		settingRow{Page: pageTerm, Key: "termProfiles", Label: workspace.SettingLabel("termProfiles"), Desc: termProfilesDesc, Draw: t.termProfiles}.now(func() string { return i18n.Tf(termProfilesDesc, workspace.MaxTermProfiles) }),
		t.pick(pageTerm, "termFont", "", monoFonts, func(f string) string { return cmp.Or(f, i18n.T("跟编辑器一样")) }).as("字体"),
		t.number(pageTerm, "termSize", "").as("字号"),
		t.pick(pageTerm, "termTheme", "", func() []string { return append(slices.Clone(workspace.TermThemes), terminal.GhosttyThemes()...) }, named(termThemeNames)).as("配色"),
		t.choice(pageTerm, "termDock", "", termDockNames).as("位置"),
		t.number(pageTerm, "scrollback", ""),
		t.toggle(pageTerm, "termBlink", "闪着的光标让窗口一直在画，多占内存"),
		t.toggle(pageTerm, "termOptionAsAlt", "⌥B、⌥F 在 shell 里跳词，⌥ 就打不出特殊字符了"),
		t.toggle(pageTerm, "termCopyOnSelect", ""),
		daemon.toggle(pageTerm, "termDaemon", termdDesc).now(func() string { return i18n.Tf(termdDesc, termdMB) }),
		{Page: pageTerm, Label: "后台进程", Desc: "终端后台进程在不在跑、几个会话；停止…", Draw: func(f settingField) { termdField(f, win, term) }},
		t.text(pageTerm, "agentNames", "这些命令在输出时，标签上写“运行中”；claude、codex、gemini、aider、opencode 不用写。逗号分开", fixed("goose, amp")),
	}
}

// gitRows 是“Git”一组；current 是当前仓库，author 去读 git 配置里的作者（App.Prefs().GitAuthor）。
func gitRows(t settingsTable, current func() *app.Repo, author func(got func(names, emails []string))) []settingRow {
	who := gitAuthor{ask: author}
	return []settingRow{
		t.choice(pageGit, "pullMode", "", pullModeNames),
		t.toggle(pageGit, "autoPush", ""),
		t.toggle(pageGit, "showWorktrees", "有别的工作树时列在改动下面；关着时也不盯它们的目录"),
		t.toggle(pageGit, "showStashes", "有贮藏时列在最下面；关着时贮藏、弹出贮藏照常能用"),
		t.toggle(pageGit, "noInlineBlame", "光标所在行的行尾写谁、多久前、什么提交；改了没保存时不写"),
		t.toggle(pageGit, "blameStatus", "光标所在行是谁、多久前改的；点了在右栏历史里看那次提交"),
		who.row(t.text(pageGit, "authorName", "名字和邮箱都填了才用，不然用 git 的配置", func() string { return who.place(who.names) })),
		who.row(t.text(pageGit, "authorEmail", "", func() string { return who.place(who.emails) })),
		{Page: pageGit, Key: "webHosts", Label: workspace.SettingLabel("webHosts"), Desc: webHostsDesc, Draw: func(f settingField) { t.webHosts(f, current) }},
	}
}

// gitAuthor 是 git 自己的配置里的作者：设置里没填时写在框里当灰字，看得出提交会用谁。画到这两行时去读，读一次给两行用。
type gitAuthor struct {
	ask           func(got func(names, emails []string))
	names, emails []string // 各仓库里有哪几种；还没读到是 nil
	asking        bool
}

// place 是框里的灰字：一样的写出来，各仓库不一样、没设的说一声；还没读到是空的。
func (g *gitAuthor) place(vs []string) string {
	switch {
	case len(vs) == 0:
		return ""
	case len(vs) > 1:
		return i18n.T("每个仓库不一样")
	case vs[0] == "":
		return i18n.T("git 里还没设")
	}
	return vs[0]
}

// row 是 r，画的时候先去读一次。
func (g *gitAuthor) row(r settingRow) settingRow {
	draw := r.Draw
	r.Draw = func(f settingField) {
		h := hook()
		if !g.asking {
			g.asking = true
			wui.OnCleanup(func() { g.asking = false }) // 换了工作区的话不会来回话了
			g.ask(func(names, emails []string) {
				g.names, g.emails, g.asking = names, emails, false
				h.c.Post(h.changed) // 读好了只告诉工作台窗口
			})
		}
		draw(f)
	}
	return r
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

// formatterFootText 是格式化命令那张表底下那段；最后一行说怎么手动格式化，键跟着 editor.format。
func formatterFootText() string {
	return i18n.T(formatterFoot) + "\n" + app.KeyHint("editor.format", "手动格式化：%s 或编辑器右键。", "手动格式化：编辑器右键。")
}

// lintFootText 是检查命令那张表底下那段；最后一行说怎么手动检查，键跟着 lint.run（默认没有键）。
func lintFootText() string {
	return i18n.T(lintFoot) + "\n" + app.KeyHint("lint.run", "手动检查：%s、命令面板“检查当前文件”或问题面板头上的按钮。", "手动检查：命令面板“检查当前文件”或问题面板头上的按钮。")
}

// 几项的说明在别处也要用（这一页底下那段、带数的那句），单独放着。
const (
	lintFoot         = "命令读磁盘上的文件，在仓库根目录里用登录 shell 跑，60 秒超时；输出里认 路径:行:列: 信息 这样的行。{file} 换成文件的完整路径，{dir} 换成它所在的目录。空着用灰字那条，写 - 不检查。"
	formatterFoot    = "命令从标准输入读文件内容，把格式化好的写到标准输出；在仓库根目录里用登录 shell 跑，10 秒超时，{file} 换成文件的完整路径。空着用灰字那条，写 - 不格式化，写 lsp 交给语言服务器（要先在“语言服务器”页打开）。"
	termdDesc        = "退出 Grove 也不断，再打开同一个工作区接回去；多一个常驻进程（约 %d MB）"
	webHostsDesc     = "主机名里看不出是哪一种时，在这里指定"
	snippetDirDesc   = "一种语言一个 JSON（go.json、global.json…），用 VS Code 的片段格式；同名的盖住内置的，改了自动重读"
	termProfilesDesc = "别的 shell 或带参数的终端，在“+”旁边的箭头里挑，最多 %d 个"
)

// termdMB 是终端后台进程自己大约占多少内存（MB，不算里面的 shell），是实测的数。
const termdMB = 10

// termdField 是终端设置里“后台进程”一项：在不在跑、几个会话、几个没在任何窗口里，和“停止…”（停止要问一声）。
func termdField(f settingField, win *app.Window, term app.TermMod) {
	h := hook()
	st := read(func() app.TermdState { return term.TermdStatus(func() { h.c.Post(h.changed) }) })
	f.desc = func() string {
		if st := st.Get(); st.Running {
			return i18n.Tn("%d 个会话（%d 个没在任何窗口里）", st.Total, st.Loose)
		}
		return i18n.T("没在运行")
	}
	f.row(func() (none wui.Element) {
		pushButton(i18n.T("停止…"), btnPlain).Disabled(func() bool { return !st.Get().Running || st.Get().Total == 0 }).Tooltip(i18n.T("停止终端后台进程…")).OnClick(func() {
			win.Update(term.StopTermDaemon)
		})
		return
	})
}

// localHistoryRow 是本地历史留几天；说明里写着现在占多少、几个文件（后台算），后面是“在 Finder 中显示”。不记了也能改：
// 记过的到了日子照样在启动时清掉。
func localHistoryRow(t settingsTable, host *app.Host, hist app.HistMod) settingRow {
	r := t.pick(pageEditor, "historyDays", "", nil, func(v string) string { return i18n.Tf("%s 天", v) }).as("保留")
	days := r.Draw
	r.Draw = func(f settingField) {
		h := hook()
		f.desc = func() string {
			b, n, ok := hist.LocalUsage()
			if !ok {
				h.wakeIn(200 * time.Millisecond) // 算好了只告诉工作台窗口
				return i18n.T("正在算…")
			}
			return i18n.Tn("现在 %s · %d 个文件", docs.HumanSize(b), n)
		}
		f.tail = func() {
			linkButton(i18n.T("在 Finder 中显示"), i18n.T("本地历史的目录")).Style(s.Margin(-2, 0)).OnClick(func() {
				if d := hist.LocalHistDir(); d != "" {
					host.InFinder(d)
				}
			})
		}
		days(f)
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
	c, name := workspace.Choice("lang"), named(langNames)
	now := func() string {
		if v := c.Get(t.set); v != "" {
			return v
		}
		if i18n.Lang() == "en" {
			return "en"
		}
		return "zh"
	}
	value := func() string { return name(now()) }
	return []settingRow{{Page: pageLang, Key: "lang", Label: workspace.SettingLabel("lang"), Value: value, Draw: func(f settingField) {
		f.row(func() wui.Element {
			return pickBox(boundTo(now, func(v string) {
				c.Set(t.set, v)
				t.done()
			}), func() []string { return i18n.Langs }, name)
		})
	}}}
}

// snippetRows 是“片段”一组（底下的表是 snippetTables）：片段目录的路径（还没建的说一声），"打开片段目录"
// （没有就建、复制一份内置的当样板，在访达里打开）、"重新加载"，和读不了的文件。
func snippetRows(act langclient.Mod) []settingRow {
	return []settingRow{{Page: pageSnippets, Label: "片段目录", Desc: snippetDirDesc, Draw: func(f settingField) {
		dir := act.SnippetDir()
		f.row(func() (none wui.Element) { return }) // 说明长，占满一行，按钮放在路径下面
		errs := readList(func() []string { return act.Snippets().Errs })
		wui.Column().Style(s.Gap(4), s.Padding(0, setPadX, 12, setPadX), s.MinWidth(0)).Hidden(func() bool { return dir == "" && len(errs.Get()) == 0 }).Children(func() {
			if dir != "" {
				wui.Text(read(func() string {
					if act.SnippetDirExists() {
						return dir
					}
					return i18n.Tf("%s（还没建，现在只有内置的）", dir)
				})).Style(s.Font(mono()), s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			}
			wui.For(errs, func(e string) string { return e }, func(e string) {
				wui.Text(i18n.Tf("读不了 %s", e)).Style(s.FontSize(noteFont), s.TextColor(s.Palette.Danger), s.MinWidth(0))
			})
		})
		wui.Row().Style(s.Gap(8), s.Padding(0, setPadX, 12, setPadX)).Children(func() {
			pushButton(i18n.T("打开片段目录"), btnPlain).Disabled(dir == "").Tooltip(i18n.T("没有就建，并复制一份内置的片段当样板；在访达里打开")).OnClick(act.OpenSnippetDir)
			pushButton(i18n.T("重新加载"), btnPlain).Tooltip(i18n.T("马上重读片段目录里的 JSON（平时用到时自己会看）")).OnClick(act.ReloadSnippets)
		})
	}}}
}

// snippetTables 是"片段"页底下的表：一种语言一块（所有语言的在最前），每行前缀和说明；名字和前缀不一样的写在说明前面，
// 自己写的在行尾写着哪个文件，内置的不写。只看不改：改在片段目录的 JSON 里。
func snippetTables(set *snippets.Set) {
	t := theme()
	for _, lang := range set.Langs() {
		settingsCard(snippetLangName(lang), func() {
			for i, sn := range set.Of(lang) {
				if i > 0 {
					settingsSep()
				}
				wui.Row().Style(s.Gap(16), s.Padding(6, setPadX), s.Align(s.Center)).Children(func() {
					wui.Text(sn.Prefix).Style(s.Font(mono()), s.FontSize(noteFont), s.Width(snippetPrefixW), s.NoShrink(true), s.SingleLine(true)).TooltipTruncated()
					what := sn.Description()
					if sn.Name != sn.Prefix && sn.Name != what {
						what = sn.Name + " · " + what
					}
					wui.Text(what).Style(s.FontSize(noteFont), s.Grow(1), s.MinWidth(0))
					if sn.File {
						wui.Text(langclient.SnippetFileOf(sn)).Style(s.FontSize(capFont), s.TextColor(t.TextMuted), s.NoShrink(true))
					}
				})
			}
		})
	}
}

// snippetPrefixW 是片段表里前缀那一列的宽。
const snippetPrefixW = 96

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
		return settingRow{Page: pageUpdates, Label: label, Desc: desc, Value: func() string { return onOff(on()) }, Draw: func(f settingField) {
			f.off = func() bool { return !usable() || !need() }
			f.row(func() wui.Element {
				return switchBox(boundTo(on, func(v bool) {
					if usable() {
						set(hooks())(v)
					}
				}))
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
		{Page: pageUpdates, Label: "版本", Value: func() string { return version.App }, Now: func() string { return versionNow(hooks()) }, Draw: func(f settingField) {
			f.row(func() (none wui.Element) { // 开更新窗口：最新、出错、这个构建不能自己更新都在窗口里说
				pushButton(i18n.T("检查更新…"), btnPlain).Disabled(read(func() bool { return proc.Updates == nil })).Tooltip(i18n.T("现在就去 GitHub 看有没有新版本")).OnClick(func() { update(checkUpdates) })
				return
			})
		}},
	}
}

// versionNow 是“更新”页“版本”下面的一行：现在的版本，找到的新版本，或者上次检查是什么时候。
func versionNow(u app.UpdateHooks) string {
	switch {
	case u.Enabled == nil || !u.Enabled():
		return version.App + " · " + i18n.T("这个构建不能自己更新")
	case u.Available != nil && u.Available() != "":
		return version.App + " · " + i18n.Tf("%s 可以更新", u.Available())
	case u.LastCheck != nil && !u.LastCheck().IsZero():
		return version.App + " · " + i18n.Tf("%s检查过", agoNow(u.LastCheck()))
	}
	return version.App
}
