package ui

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置窗口的"语言服务器"那一页（和界面语言的"语言"页不是一回事），排成一张紧凑的表：
//   - 第一块是内置的服务器，一个一行：箭头、名字、服务的语言，右边一个短的状态（关着 / 等待文件 / 运行中 / 出错 / 未找到）和开关。
//     点这一行展开：说明、命令框（空着用内置的，灰字是内置的命令）、找不到时的安装命令（能复制，Grove 不替你装）、
//     状态行和停止 / 重启、被别的服务器接手的扩展名、每个仓库一个进程的每个进程一行。
//   - 第二块"自定义服务器"：设置里加的（lspcustom），一个一行，副标题是扩展名；展开后是名字 / 扩展名 / languageId / 命令
//     几个框和还原 / 移除 / 保存，下面和内置的一样的状态。最底下是"添加语言服务器…"按钮，点开是一张小表（加上后收起，
//     新的一行就在按钮上面）。
//   - 第三块是关掉文件多久后停止；最后一段说明。
// 内存只在这一页画着时量，5 秒一次，量整个进程组（app.LSPMemory）。
// 移除自定义服务器不问：和网页风格、终端配置、格式化 / 检查表的"移除"一样，是改设置，不丢数据（danger_test 的名单里没有）。

// lspPageName 是这一页的名字（中文原文）。
const lspPageName = "语言服务器"

// lspDescs 是每个内置服务器展开后的说明（中文原文，搜索时中英文都认）。
var lspDescs = map[string]string{
	langserver.Gopls:        "Go：跳到定义、悬停时的类型和文档、诊断（问题面板）、补全、签名帮助、大纲和工作区符号、查找引用、重命名符号、代码操作；格式化设置里写 lsp 时也由它格式化",
	langserver.TSServer:     "TypeScript、JavaScript：跳到定义、悬停时的类型和文档、诊断（问题面板）、补全、签名帮助、大纲和工作区符号、查找引用、重命名符号、代码操作；格式化设置里写 lsp 时也由它格式化。工作区符号只搜最近打开的文件所在的项目。要 TypeScript 6 或更早（TypeScript 7 没有它要的 tsserver.js）。注意：第一个仓库里有 node_modules/typescript 时，它用 node 运行里面的 tsserver.js，也就是运行仓库里的代码；只对信得过的仓库打开",
	langserver.Clangd:       "C、C++、Objective-C：跳到定义、悬停、诊断、补全、签名帮助、大纲、查找引用、重命名符号、快速修复和重构；格式化设置里写 lsp 时也由它格式化（没有 .clang-format 也行）。每个仓库一个进程；后台索引关着，所以查找引用、重命名只看得到打开着的文件。随 Xcode 命令行工具提供（xcode-select --install）",
	langserver.RustAnalyzer: "Rust：跳到定义、悬停、诊断、补全、签名帮助、大纲和工作区符号、查找引用、重命名符号、代码操作；格式化设置里写 lsp 时也由它格式化（rustfmt）。关掉了构建脚本、过程宏、保存时检查和缓存预热，cargo 离线运行，所以宏生成的代码看不到。注意：它一打开项目就运行 cargo；仓库 .cargo/config.toml 里指定的 rustc 和 rustc-wrapper 已被 Grove 挡住，但仓库的 cargo 配置和 rust-toolchain.toml 还有别的办法让它运行程序；只对信得过的仓库打开",
	langserver.TyServer:     "Python（Astral 的 ty）：跳到定义、悬停、诊断、补全、签名帮助、大纲和工作区符号、查找引用、重命名符号、快速修复；只给打开着的文件报诊断。它不格式化：Python 的格式化用命令行的 ruff（在“格式化”设置页里），或打开下面的 ruff。以不信任仓库的方式运行，实测不执行仓库虚拟环境里的 Python，也不跑 uv。安装：uv tool install ty@latest",
	langserver.Ruff:         "Python 的检查和修复（Astral 的 ruff server）：和 ty（或管 .py 的自定义服务器）一起拿到 Python 文件，报 ruff 的诊断（问题面板里写着 ruff），给快速修复、整理 import、修复全部；格式化设置里写 lsp、ty 又不格式化时由它格式化。悬停、跳到定义这些还是问 ty。它接上的文件不再跑内置的 ruff check 检查命令（设置里自己填了检查命令的照跑）；ty 开着时它不报语法错误（ty 已经报了）。以不信任仓库的方式运行，仓库配置里的 uv 格式化后端不会启用。安装：uv tool install ruff@latest",
}

// lspAddLabel 是"添加语言服务器"那一项的名字；lspAddButton 是收起时那个按钮上的字。
const (
	lspAddLabel  = "添加语言服务器"
	lspAddButton = "添加语言服务器…"
)

// lspAddDesc 是它的说明。
const lspAddDesc = "给内置的没有的语言（或换掉内置的）加一个：按扩展名认文件，每个仓库一个进程，只在开着、打开了它管的文件时启动"

// lspTrust 是添加表里那句提醒：自定义服务器的命令照原样运行。
const lspTrust = "任何仓库里打开了它管的文件，Grove 就照原样运行这个命令；它要是联网、写文件，Grove 拦不住。只添加信得过的服务器。"

// lspBuiltinTitle、lspCustomTitle 是内置的、自定义的服务器那两块上面的小标题。
const (
	lspBuiltinTitle = "内置服务器"
	lspCustomTitle  = "自定义服务器"
)

// lspIdleLabel 是"空闲多久停掉"那一项的名字。
const lspIdleLabel = "关掉文件多久后停止"

// lspFoot 是这一页底下那段说明。
const lspFoot = "语言服务器可能在用户缓存目录里写缓存（gopls 在 ~/Library/Caches/gopls）；Grove 不让它们下载依赖（Go 关掉了模块代理和工具链下载，TypeScript 不自动取类型包）。每个打开的工作树单独加载一份，开的工作树越多内存越大。"

// lspSettings 是画语言服务器页（和搜索结果里它的几项）要的东西。
type lspSettings struct {
	sf   *settingsForm
	t    settingsTable
	proc *app.Process
	act  langclient.Mod
	app  repoForSayActs
}

// lspEvery 是这一页画着时多久看一次服务器的状态：它们在后台变，只告诉工作台窗口。正在启动的看得勤一点。
const lspEvery, lspStartEvery = time.Second, 500 * time.Millisecond

// servers 是所有服务器（内置的，后面是自定义的）。只在 read 里调。
func (l lspSettings) servers(h *winHook) []langclient.LSPServerInfo {
	all := l.act.LSPServers()
	d := lspEvery
	if slices.ContainsFunc(all, func(in langclient.LSPServerInfo) bool { return in.State == lsp.Starting }) {
		d = lspStartEvery
	}
	h.wakeIn(d)
	return all
}

// page 是语言服务器页的三块：内置的服务器，自定义服务器（最底下是"添加语言服务器"），空闲时长。
func (l lspSettings) page() {
	h := hook()
	names := func(custom bool) *wui.Memo[[]string] {
		return readList(func() []string {
			var out []string
			for _, in := range l.servers(h) {
				if in.Custom == custom {
					out = append(out, in.Name)
				}
			}
			return out
		})
	}
	key := func(name string) string { return name }
	settingsCard(lspBuiltinTitle, func() {
		first := true
		wui.For(names(false), key, func(name string) { // 内置的不增不减
			if !first {
				settingsSep()
			}
			first = false
			l.server(l.sf.field(l.row(name), false), name)
		})
	})
	settingsCard(lspCustomTitle, func() {
		wui.For(names(true), key, func(name string) {
			l.server(l.sf.field(l.row(name), false), name)
			settingsSep()
		})
		add := l.addRow()
		add.Draw(l.sf.field(add, false))
	})
	idle := l.idleRow()
	settingsCard(idle.Block, func() {
		idle.Draw(l.sf.field(idle, false))
	})
}

// rows 是这一页的各项，给搜索用：每个服务器一项，"添加语言服务器"，空闲时长。自定义服务器的说明是它的扩展名。
func (l lspSettings) rows() []settingRow {
	var out []settingRow
	for _, in := range l.act.LSPServers() {
		r := l.row(in.Name)
		if in.Custom {
			r.Block, r.Desc = lspCustomTitle, strings.Join(in.Exts, " ")
		}
		out = append(out, r)
	}
	return append(out, l.addRow(), l.idleRow())
}

// row 是服务器 name 那一项；Desc 是内置的说明，自定义的没有。
func (l lspSettings) row(name string) settingRow {
	changed := func() bool { // 开过、换过命令的内置服务器，和自己加的
		_, ok := l.t.set.LangServers[name]
		return ok
	}
	return settingRow{Page: lspPage, Block: lspBuiltinTitle, Label: name, Desc: lspDescs[name], Changed: changed, Draw: func(f settingField) { l.server(f, name) }}
}

func (l lspSettings) addRow() settingRow {
	return settingRow{Page: lspPage, Block: lspCustomTitle, Label: lspAddLabel, Desc: lspAddDesc, Draw: l.add}
}

func (l lspSettings) idleRow() settingRow {
	return settingRow{Page: lspPage, Block: "内存", Key: "languageServerIdleMinutes", Label: lspIdleLabel, Desc: "一个仓库里这种语言的文件都关了，过这么久停掉它的语言服务器；再打开时重新启动", Draw: func(f settingField) {
		f.row(func() wui.Element {
			return numberBox(f, workspace.NumberSetting{Unit: "分钟", Min: 1, Max: workspace.MaxLSPIdle, Step: 1}, func() float64 {
				return float64(cmp.Or(l.t.set.LSPIdle, int(lsp.DefaultIdle/time.Minute)))
			}, func(v float64) {
				if int(v) == int(lsp.DefaultIdle/time.Minute) {
					v = 0 // 等于默认的存 0，不算改过
				}
				l.t.set.SetLSPIdle(int(v))
				l.t.done()
			})
		})
	}}
}

// lspPageState 是设置窗口里语言服务器页的状态（settingsForm.lsp）。
type lspPageState struct {
	open   map[string]bool         // 展开着的服务器（按名字）
	adding bool                    // 添加表开着
	forms  map[string]*lspForm     // 正在填的表，按服务器的名字（"" 是添加表）
	cmds   map[string]*lspCmdDraft // 内置服务器命令框里的字，按名字
}

// lspCmdDraft 是内置服务器命令框里的字。放在设置窗口的状态里：翻到别的页、收起这一项、关掉设置窗口时框没了，打了没按
// 回车的字要替它存（flushCmds）；换了外观、语言窗口重建时字还在。
type lspCmdDraft struct {
	buf    *wui.Signal[string]
	typing bool // 敲过、还没存
	shown  bool // 框在窗口里
}

// flushCmds 在每次跳完之后看一遍：框没了、字还没存的，替它存（和失焦一样）。
func (st *lspPageState) flushCmds(lspSetCommand func(name string, cmd string)) {
	for name, dr := range st.cmds {
		if !dr.shown && dr.typing {
			dr.typing = false
			lspSetCommand(name, dr.buf.Peek())
		}
	}
}

// SettingsClosed 在设置窗口关掉时调：还在打字的命令框存下来（和失焦一样）。
func SettingsClosed(proc *app.Process, lspSetCommand func(name string, cmd string)) {
	sf := settingsFormOf(proc)
	if sf == nil {
		return
	}
	for _, dr := range sf.lsp.cmds {
		dr.shown = false
	}
	sf.lsp.flushCmds(lspSetCommand)
}

// lspIndent 是展开后的内容往里缩的量：和名字左边对齐（箭头 16 + 间距 8）。
const lspIndent = 16 + 8

// server 画一个服务器（内置的或自定义的）那一项：一行头（箭头、名字、语言 / 扩展名、短状态、开关），展开时下面是详情。
func (l lspSettings) server(f settingField, name string) {
	h := hook()
	in := func() langclient.LSPServerInfo {
		return lspServerInfo(func() []langclient.LSPServerInfo { return l.servers(h) }, name)
	}
	l.header(f, name, in)
	when(func() bool { return l.sf.lsp.open[name] }, func() {
		wui.Column().Style(s.Padding(0, setPadX, f.pad+4, setPadX+lspIndent), s.Gap(8)).Children(func() {
			if d := lspDescs[name]; d != "" {
				wui.Text(i18n.T(d)).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			}
			if in().Custom {
				l.customForm(name)
			} else {
				l.command(name)
			}
			l.status(name, in)
		})
	})
}

// header 是一项的头：左边能点的一片（箭头、名字、副标题、短状态）展开 / 收起，右边是开关。
func (l lspSettings) header(f settingField, name string, in func() langclient.LSPServerInfo) {
	t, st := theme(), &l.sf.lsp
	open := read(func() bool { return st.open[name] })
	wui.Row().Style(s.Padding(f.pad, setPadX), s.Gap(12), s.Align(s.Center)).Children(func() {
		wui.ButtonBase().Label(foldName(name, open.Get)).Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer), s.TextColor(t.TextMuted), s.Hover(s.TextColor(t.Text))).
			OnClick(func() { st.open[name] = !st.open[name] }).Children(func() {
			wui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				foldArrow(iconInline, open.Get)
				f.mark(2)
			})
			x := wui.Text(f.label).Style(s.FontSize(bodyFont), s.TextColor(t.Text), s.SingleLine(true), s.NoShrink(true))
			if f.hit {
				x.Style(s.FontWeight(600))
			}
			wui.Text(read(func() string {
				if in := in(); !in.Custom {
					return strings.Join(in.Langs, ", ")
				}
				return strings.Join(in().Exts, " ")
			})).Style(s.FontSize(capFont), s.TextColor(t.TextMuted), oneLine(), s.Grow(1))
			now := read(func() lspLine { return lspShortState(t, in()) })
			wui.Text(func() string { return now.Get().text }).Style(s.FontSize(noteFont), s.TextColor(func() s.Color { return now.Get().color }), s.SingleLine(true), s.NoShrink(true))
		})
		switchBox(boundTo(func() bool { return in().On }, func(bool) { l.act.LSPToggle(name) })).
			Label(i18n.Tf("启用 %s", name)).Tooltip(i18n.Tf("开着时打开 %s 管的文件就启动它", name))
	})
}

// lspLine 是一句状态和它的颜色。
type lspLine struct {
	text  string
	color s.Color
}

// lspShortState 是一项头上的短状态。
func lspShortState(t *wui.Theme, in langclient.LSPServerInfo) lspLine {
	switch {
	case !in.On:
		return lspLine{i18n.T("关着"), t.TextMuted}
	case in.State == lsp.Missing:
		return lspLine{i18n.T("未找到"), t.TextMuted}
	case in.State == lsp.Failed:
		return lspLine{i18n.T("出错"), t.Danger}
	case in.State == lsp.Disabled:
		return lspLine{i18n.T("已停用"), t.Danger}
	case in.State == lsp.Stopped:
		return lspLine{i18n.T("已停止"), t.TextMuted}
	case in.State == lsp.Starting && in.Pid == 0:
		return lspLine{i18n.T("正在启动…"), t.TextMuted}
	case in.Pid > 0:
		n := 0
		for _, p := range in.Procs {
			if p.Pid > 0 {
				n++
			}
		}
		if n > 1 {
			return lspLine{i18n.Tn("运行中 · %d 个进程", n), t.TextMuted}
		}
		return lspLine{i18n.T("运行中"), t.TextMuted}
	}
	return lspLine{i18n.T("等待文件"), t.TextMuted} // 开着、还没起：显示它管的文件时才起，不是出了错
}

// lspCaption 是表里一个框上面的小字（名字和一句提示）。
func lspCaption(title, hint string) {
	wui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
		wui.Text(title).Style(s.FontSize(capFont), s.FontWeight(500), s.TextColor(s.Palette.Text), s.SingleLine(true), s.NoShrink(true))
		if hint != "" {
			wui.Text(hint).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), oneLine())
		}
	})
}

// command 是内置服务器展开后的命令框：回车、失焦或框没了（翻页、收起、关窗口，见 flushCmds）时才存
// （打字中间存的话，半截命令也会被当成服务器起）。
func (l lspSettings) command(name string) {
	def := lspDefaultCmd(name)
	saved := read(func() string { return l.t.set.LangServers[name].Cmd })
	dr := l.sf.lsp.cmds[name]
	if dr == nil {
		dr = &lspCmdDraft{buf: wui.NewSignal(saved.Peek())}
		l.sf.lsp.cmds[name] = dr
	}
	dr.shown = true
	wui.OnCleanup(func() { dr.shown = false })
	wui.Watch(saved.Get, func(v, _ string) { // 别处改了（JSON、导入）跟着变
		if !dr.typing {
			dr.buf.Set(v)
		}
	})
	save := func() {
		if dr.typing {
			dr.typing = false
			l.act.LSPSetCommand(name, dr.buf.Peek())
			dr.buf.Set(l.t.set.LangServers[name].Cmd)
		}
	}
	wui.Column().Style(s.Gap(4)).Children(func() {
		lspCaption(i18n.T("命令"), i18n.T("空着用内置的；回车生效"))
		textField(dr.buf).Keyboard(wui.KeyboardASCII).Placeholder(def).OnChange(func() { dr.typing = true }).OnSubmit(save).Style(s.Font(mono())).
			Label(i18n.Tf("%s 的命令", name)).Tooltip(i18n.Tf("内置的命令：%s", def)).OnFocus(act1(func(on bool) {
			if !on && dr.shown {
				save()
			}
		}))
	})
}

// lspServerInfo 是名为 name 的服务器的状态（没有为零）。
func lspServerInfo(lspServers func() []langclient.LSPServerInfo, name string) langclient.LSPServerInfo {
	for _, x := range lspServers() {
		if x.Name == name {
			return x
		}
	}
	return langclient.LSPServerInfo{}
}

// status 是展开后的状态：状态行（错误、一起来就退出的那行 stderr）和停止 / 重启，找不到时的安装命令，
// 下面是被别的服务器接手的扩展名、每个进程一行。
func (l lspSettings) status(name string, in func() langclient.LSPServerInfo) {
	t, h := theme(), hook()
	remeasured := func() { h.c.Post(h.changed) }
	wui.Column().Style(s.Gap(4)).Children(func() {
		wui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			now := read(func() lspLine {
				in := in()
				var mem langclient.LSPMem
				if in.Pid > 0 {
					mem = l.act.LSPMemory(remeasured)[name]
				}
				return lspStatusLine(t, in, mem)
			})
			up := read(func() bool { return in().Pid > 0 }) // 运行中的一行（带着进度）不换行：进度来来去去，下面不跳；放不下截断，全文在悬停提示里
			wui.Text(func() string { return now.Get().text }).Style(s.FontSize(bodyFont), s.Grow(1), s.MinWidth(0), s.TextColor(func() s.Color { return now.Get().color }), s.Dynamic(func() s.Attr {
				if up.Get() {
					return s.Of(s.SingleLine(true), s.Ellipsis("…"))
				}
				return s.Attr{}
			})).Selectable().Tooltip(func() string {
				if up.Get() {
					return now.Get().text
				}
				return ""
			})
			wui.Row().Style(s.Gap(8), s.NoShrink(true), s.Align(s.Center)).Children(func() {
				pushButton(i18n.T("停止"), btnPlain).Label(i18n.Tf("停止 %s", name)).Tooltip(i18n.Tf("停掉 %s，到重启之前不再起", name)).
					Disabled(read(func() bool { return in().Pid == 0 && in().State != lsp.Starting })).OnClick(func() { l.act.LSPStop(name) })
				pushButton(i18n.T("重启"), btnPlain).Label(i18n.Tf("重启 %s", name)).Tooltip(i18n.Tf("重新启动 %s（装好了以后也按这个）", name)).
					Disabled(read(func() bool { return !in().On })).OnClick(func() { l.act.LSPRestart(name) })
			})
		})
		remake(func() string { // 找不到时的安装命令
			if in := in(); in.State == lsp.Missing {
				return in.Install
			}
			return ""
		}, func(install string) {
			if install == "" {
				return
			}
			wui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				wui.Text(install).Style(s.Font(mono()), s.FontSize(noteFont), s.TextColor(t.Text), s.MinWidth(0)).Selectable()
				linkButton(i18n.T("复制"), i18n.T("复制安装命令，到终端里自己跑")).Label(i18n.Tf("复制 %s 的安装命令", name)).OnClick(func() {
					l.proc.CopyText(install)
					l.app.Say(i18n.T("已复制安装命令"))
				})
			})
		})
		notes := readList(func() []string { return lspNotes(l.app.RepoFor, in()) })
		eachRow(func() int { return len(notes.Get()) }, func(i int) {
			wui.Text(func() string { return rowAt(notes.Get(), i) }).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.MinWidth(0)).Selectable()
		})
	})
}

// lspNotes 是状态下面的几行小字：哪些扩展名归了别的服务器，每个仓库一个进程时每个进程一行（进程号 · 仓库 · 内存 · 状态 · 进度）。
func lspNotes(repoFor func(root string) *app.Repo, in langclient.LSPServerInfo) []string {
	var lines []string
	if len(in.Taken) > 0 {
		var parts []string
		for _, tk := range in.Taken {
			parts = append(parts, i18n.Tf("%s 归 %s", tk.Ext, tk.By))
		}
		msg := i18n.Tf("别的服务器接手了：%s", strings.Join(parts, " · "))
		if in.AllTaken {
			msg = i18n.Tf("全被别的服务器接手了，开着也不会用到：%s", strings.Join(parts, " · "))
		}
		lines = append(lines, msg)
	}
	perRoot := false
	for _, p := range in.Procs {
		perRoot = perRoot || p.Root != ""
	}
	if perRoot {
		for _, p := range in.Procs {
			lines = append(lines, lspProcLine(repoFor, p))
		}
	}
	return lines
}

// lspProcLine 是一个进程那一行："进程 123 · alpha · 150.0 MB · 运行中 · 进度"。
func lspProcLine(repoFor func(root string) *app.Repo, p langclient.LSPProc) string {
	var parts []string
	if p.Pid > 0 {
		parts = append(parts, i18n.Tf("进程 %d", p.Pid))
	}
	repo := filepath.Base(p.Root)
	if r := repoFor(p.Root); r != nil {
		repo = r.Name
	}
	parts = append(parts, repo)
	if p.Mem.RSS > 0 {
		parts = append(parts, docs.HumanSize(p.Mem.RSS))
	}
	switch p.State {
	case lsp.Ready:
		parts = append(parts, i18n.T("运行中"))
	case lsp.Starting:
		parts = append(parts, i18n.T("正在启动"))
	case lsp.Failed:
		parts = append(parts, i18n.Tf("出错：%s", firstLine(p.Err)))
	case lsp.Disabled:
		parts = append(parts, i18n.T("崩溃太多次，已停用"))
	case lsp.Missing:
		parts = append(parts, i18n.T("没找到命令"))
	case lsp.Stopped:
		parts = append(parts, i18n.T("已停止"))
	}
	if p.Progress != "" {
		parts = append(parts, p.Progress)
	}
	return strings.Join(parts, " · ")
}

// lspDefaultCmd 是名为 name 的内置服务器自带的命令（命令框里的灰字）。
func lspDefaultCmd(name string) string {
	for _, sp := range lsp.Specs() {
		if sp.Name == name {
			return strings.Join(sp.Cmd, " ")
		}
	}
	return ""
}

// lspStatusLine 是展开后的状态行："运行中 · 进程 123 · 180 MB · 2 个文件夹"、"没找到 gopls…"……mem 是量到的内存（没量到是零值）。
func lspStatusLine(t *wui.Theme, in langclient.LSPServerInfo, mem langclient.LSPMem) lspLine {
	switch {
	case !in.On:
		return lspLine{i18n.T("关着"), t.TextMuted}
	case in.State == lsp.Missing:
		cmd, _, _ := strings.Cut(in.Cmd, " ")
		if in.Install == "" {
			return lspLine{i18n.Tf("没找到 %s，装好后按“重启”", cmd), t.TextMuted}
		}
		return lspLine{i18n.Tf("没找到 %s，装好后按“重启”：", cmd), t.TextMuted}
	case in.State == lsp.Failed:
		msg := i18n.T("出错")
		if in.Err != "" {
			msg = i18n.Tf("出错：%s", firstLine(in.Err))
		}
		return lspLine{msg, t.Danger}
	case in.State == lsp.Disabled:
		msg := i18n.T("崩溃太多次，已停用；按“重启”再试")
		if in.Err != "" {
			msg += " · " + firstLine(in.Err)
		}
		return lspLine{msg, t.Danger}
	case in.State == lsp.Stopped:
		return lspLine{i18n.T("已停止；按“重启”再起"), t.TextMuted}
	case in.State == lsp.Starting && in.Pid == 0:
		return lspLine{i18n.T("正在启动…"), t.TextMuted}
	case in.Pid > 0:
		parts := []string{i18n.T("运行中"), i18n.Tf("进程 %d", in.Pid)}
		if in.State == lsp.Starting {
			parts[0] = i18n.T("正在启动")
		}
		if mem != (langclient.LSPMem{}) {
			size := docs.HumanSize(mem.RSS)
			if mem.Procs > 1 {
				size = i18n.Tn("%s（%d 个进程）", size, mem.Procs)
			}
			parts = append(parts, size)
		}
		parts = append(parts, i18n.Tn("%d 个文件夹", in.Folders))
		if in.Progress != "" {
			parts = append(parts, in.Progress)
		}
		return lspLine{strings.Join(parts, " · "), t.TextMuted}
	}
	return lspLine{i18n.Tf("开着，还没启动：标签里显示 %s 文件时才启动", lspFiles(in)), t.TextMuted}
}

// lspFiles 是一个服务器管的文件怎么称呼：内置的是语言名（"TypeScript, JavaScript"），自定义的是扩展名（".zig .zon"）。
func lspFiles(in langclient.LSPServerInfo) string {
	if len(in.Langs) > 0 {
		return strings.Join(in.Langs, ", ")
	}
	return strings.Join(in.Exts, " ")
}

// ---- 自定义服务器 ----

// lspForm 是自定义服务器展开后（或添加表里）正在填的四个框；base 是上次从设置里取的样子（别处改了设置、
// 这里又没动过时跟着换）。设置窗口只有一个、只在主线程上画，表按服务器的名字放在 settingsForm.lsp.forms 里（"" 是添加表）。
type lspForm struct {
	name, cmd, exts, lid string
	base                 langserver.Custom
	err                  string // 上次保存 / 添加被拒的原因（已过 i18n）
}

// lspFormOf 是名为 name 的自定义服务器的表（name 为空是添加表）。
func (sf *settingsForm) lspFormOf(set *workspace.Settings, name string) *lspForm {
	var cur langserver.Custom
	if name != "" {
		cur = set.LangServers[name].Custom(name)
	}
	f := sf.lsp.forms[name]
	if f == nil {
		f = &lspForm{}
		f.reset(cur)
		sf.lsp.forms[name] = f
	} else if !lspCustomEqual(f.base, cur) && lspCustomEqual(f.custom(), f.base) {
		f.reset(cur) // 别处（JSON、导入、另一个窗口）改了，这里没动过：跟着换
	}
	return f
}

func (f *lspForm) reset(c langserver.Custom) {
	f.name, f.cmd, f.exts, f.lid, f.base, f.err = c.Name, c.Command, strings.Join(c.Exts, " "), c.LangID, c, ""
}

// custom 是表里填的样子（扩展名按空格、逗号分开）。
func (f *lspForm) custom() langserver.Custom {
	exts := strings.FieldsFunc(f.exts, func(r rune) bool { return r == ' ' || r == ',' || r == '，' || r == '\t' })
	return langserver.Custom{Name: f.name, Command: f.cmd, Exts: exts, LangID: f.lid}
}

func lspCustomEqual(x, y langserver.Custom) bool {
	return x.Name == y.Name && x.Command == y.Command && x.LangID == y.LangID && slices.Equal(x.Exts, y.Exts)
}

// lspFormInputs 画表 form() 的四个框：名字、扩展名、languageId 一排，命令占一整行；每个框上面一行小字。
// who 是框的无障碍名字里的服务器名（添加表是"新服务器"）。
func lspFormInputs(form func() *lspForm, who string) {
	field := func(title, hint string, p func() *string, place func() string, grow float32, attrs ...s.Attr) {
		wui.Column().Style(s.Grow(grow), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
			lspCaption(title, "")
			textField(bound(p, nil)).Keyboard(wui.KeyboardASCII).Placeholder(place).Style(attrs...).Label(i18n.Tf("%s的%s", who, title)).Tooltip(hint)
		})
	}
	fixed := func(text string) func() string { return func() string { return text } }
	wui.Row().Style(s.Gap(8)).Children(func() {
		field(i18n.T("名字"), i18n.T("不能和内置的重名"), func() *string { return &form().name }, fixed("zls"), 1)
		field(i18n.T("扩展名"), i18n.T("空格分开，如 .zig .zon"), func() *string { return &form().exts }, fixed(".zig .zon"), 1.3, s.Font(mono()))
		lid := read(func() string { // 灰字是空着时实际用的（第一个扩展名去掉点）
			if exts := form().custom().Exts; len(exts) > 0 {
				return strings.ToLower(strings.TrimPrefix(exts[0], "."))
			}
			return "zig"
		})
		field("languageId", i18n.T("空着用扩展名去掉点"), func() *string { return &form().lid }, lid.Get, 1, s.Font(mono()))
	})
	wui.Row().Children(func() {
		field(i18n.T("命令"), i18n.T("程序和参数；程序带路径时写绝对路径"), func() *string { return &form().cmd }, fixed("zls --stdio"), 1, s.Font(mono()))
	})
}

// lspFormButtons 是表最下面一行：左边被拒的原因（没有时空着），右边 buttons 画的按钮。
func lspFormButtons(form func() *lspForm, buttons func()) {
	wui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		why := read(func() string { return form().err })
		wui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			when(func() bool { return why.Get() != "" }, func() {
				wui.Text(why).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.Danger)).Selectable()
			})
		})
		wui.Row().Style(s.Gap(8), s.NoShrink(true), s.Align(s.Center)).Children(buttons)
	})
}

// customForm 是自定义服务器展开后的表：四个框、还原 / 移除 / 保存、被拒的原因。
func (l lspSettings) customForm(name string) {
	sf := l.sf
	form := func() *lspForm { return sf.lspFormOf(l.t.set, name) }
	forget := func() { // 改了名的下次按新名字取
		delete(sf.lsp.forms, name)
		delete(sf.lsp.open, name)
	}
	wui.Column().Style(s.Gap(8)).Children(func() {
		lspFormInputs(form, name)
		lspFormButtons(form, func() {
			same := read(func() bool { return lspCustomEqual(form().custom(), form().base) })
			pushButton(i18n.T("还原修改"), btnPlain).Label(i18n.Tf("还原 %s 的修改", name)).Tooltip(i18n.T("放弃没保存的修改")).Disabled(same).OnClick(func() { form().reset(form().base) })
			pushButton(i18n.T("移除"), btnPlain).Label(i18n.Tf("移除 %s", name)).Tooltip(i18n.Tf("移除 %s，停掉它的进程", name)).OnClick(func() {
				if err := l.act.LSPRemoveCustom(name); err != nil {
					form().err = langclient.LSPCustomErrorText(err)
					return
				}
				forget()
			})
			pushButton(i18n.T("保存"), btnPrimary).Label(i18n.Tf("保存 %s", name)).Tooltip(i18n.T("改了的服务器的进程停掉，下次按新的样子启动")).Disabled(same).OnClick(func() {
				c := form().custom()
				if err := l.act.LSPEditCustom(name, c); err != nil {
					form().err = langclient.LSPCustomErrorText(err)
					return
				}
				forget()
				sf.lsp.open[strings.TrimSpace(c.Name)] = true
			})
		})
	})
}

// add 画自定义服务器那一块最底下的"添加语言服务器"：收起时是说明和一个按钮；点开是一张小表（四个框、
// 那句提醒、取消 / 添加、被拒的原因）。加上就开着（打开它管的文件时才启动），表收起，新的一行就在上面。
func (l lspSettings) add(f settingField) {
	st := &l.sf.lsp
	desc := func() {
		wui.Text(f.desc()).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
	}
	when(func() bool { return !st.adding }, func() {
		wui.Row().Style(s.Padding(f.pad, setPadX), s.Gap(16), s.Align(s.Center)).Children(func() {
			desc()
			pushButton(i18n.T(lspAddButton), btnPlain).Label(f.label).Tooltip(i18n.T("给一种语言加一个语言服务器")).OnClick(func() { st.adding = true })
		})
	}, func() {
		form := func() *lspForm { return l.sf.lspFormOf(l.t.set, "") }
		done := func() {
			form().reset(langserver.Custom{})
			st.adding = false
		}
		wui.Column().Style(s.Padding(f.pad+4, setPadX), s.Gap(8)).Children(func() {
			wui.Column().Style(s.Gap(2)).Children(func() {
				wui.Text(f.label).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.Text))
				desc()
			})
			lspFormInputs(form, i18n.T("新服务器"))
			wui.Text(i18n.T(lspTrust)).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			lspFormButtons(form, func() {
				pushButton(i18n.T("取消"), btnPlain).Label(i18n.T("取消添加")).Tooltip(i18n.T("收起，不添加")).OnClick(done)
				pushButton(i18n.T("添加"), btnPrimary).Label(i18n.T("添加这个语言服务器")).Tooltip(i18n.T("加上就开着；Grove 不替你装，命令要能在登录 shell 的 PATH 里找到")).OnClick(func() {
					if err := l.act.LSPAddCustom(form().custom(), true); err != nil {
						form().err = langclient.LSPCustomErrorText(err)
						return
					}
					done()
				})
			})
		})
	})
}

// firstLine 是 s 的第一行。
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
