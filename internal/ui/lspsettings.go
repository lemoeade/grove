package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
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

// lspPage 是设置里"语言服务器"页的号；lspPageName 是它的名字（中文原文）。
const (
	lspPage     = 8
	lspPageName = "语言服务器"
)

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

// lspCustomTitle 是自定义服务器那一块上面的小标题。
const lspCustomTitle = "自定义服务器"

// lspIdleLabel 是"空闲多久停掉"那一项的名字。
const lspIdleLabel = "关掉文件多久后停止（分钟）"

// lspFoot 是这一页底下那段说明。
const lspFoot = "语言服务器可能在用户缓存目录里写缓存（gopls 在 ~/Library/Caches/gopls）；Grove 不让它们下载依赖（Go 关掉了模块代理和工具链下载，TypeScript 不自动取类型包）。每个打开的工作树单独加载一份，开的工作树越多内存越大。"

// lspGroup 是语言服务器页从名为 label 的一项起要不要另起一块、块的小标题（中文原文）。
func (sf *settingsForm) lspGroup(label string) (string, bool) {
	switch label {
	case sf.lsp.firstCustom:
		return lspCustomTitle, true
	case lspIdleLabel:
		return "", true
	}
	return "", false
}

// lspSettingRowsAppActs 是 lspSettingRows（连同它传下去的函数）用到的 App 方法。
type lspSettingRowsAppActs interface {
	RepoFor(root string) *app.Repo
	ShowToast(msg string)
}

// lspSettingRows 是"语言服务器"页的几项：每个内置服务器一项，每个自定义服务器一项，"添加语言服务器"，空闲时长。
func (sf *settingsForm) lspSettingRows(win *app.Window, actApp lspSettingRowsAppActs, actLSP app.LSPMod, s *workspace.Settings, done func()) []settingRow {
	sf.lsp.flushCmds(actLSP.LSPSetCommand)
	var rows, customs []settingRow
	for _, in := range actLSP.LSPServers() {
		name := in.Name
		if in.Custom {
			customs = append(customs, settingRow{lspPage, name, strings.Join(in.Exts, " "), func(c *wui.Context, l, d string) { sf.lspServerField(win, actApp, actLSP, c, name, l, "") }})
			continue
		}
		rows = append(rows, settingRow{lspPage, name, lspDescs[name], func(c *wui.Context, l, d string) { sf.lspServerField(win, actApp, actLSP, c, name, l, d) }})
	}
	sf.lsp.firstCustom = lspAddLabel
	if len(customs) > 0 {
		sf.lsp.firstCustom = customs[0].Label
	}
	rows = append(rows, customs...)
	rows = append(rows, settingRow{lspPage, lspAddLabel, lspAddDesc, func(c *wui.Context, l, d string) { sf.lspAddField(win.Settings(), actLSP.LSPAddCustom, c, l, d) }})
	rows = append(rows, settingRow{lspPage, lspIdleLabel, "一个仓库里这种语言的文件都关了，过这么久停掉它的语言服务器；再打开时重新启动", func(c *wui.Context, l, d string) {
		v := float64(s.LSPIdle)
		if v == 0 {
			v = float64(lsp.DefaultIdle / time.Minute)
		}
		sf.numberField(c, l, d, v, 1, workspace.MaxLSPIdle, 1, func(x float64) {
			s.SetLSPIdle(int(x))
			done()
		})
	}})
	return rows
}

// lspPageState 是设置窗口里语言服务器页的状态（settingsForm.lsp）。firstCustom 是这一页第二块（自定义服务器）第一项的名字：
// 第一个自定义服务器，没有时是"添加语言服务器"；lspSettingRows 每帧记下，settingsCards 按它分块（自定义服务器的名字是
// 用户起的，没法列在 settingsGroups 里）。
type lspPageState struct {
	open        map[string]bool         // 展开着的服务器（按名字）
	adding      bool                    // 添加表开着
	forms       map[string]*lspForm     // 正在填的表，按服务器的名字（"" 是添加表）
	cmds        map[string]*lspCmdDraft // 内置服务器命令框里的字，按名字
	firstCustom string
}

// lspCmdDraft 是内置服务器命令框里的字。放在设置窗口的状态里、不放元素状态：翻到别的页、收起这一项、关掉设置窗口时
// 框不再画，元素状态跟着没了，打了没按回车的字就丢了；这里记着框上次画时有没有焦点，没再画的时候替它存。
type lspCmdDraft struct {
	buf     string
	focused bool // 上次画的时候框有焦点（在打字）
	drawn   bool // 上一帧画了这个框
}

// flushCmds 在每帧画之前看一遍：上一帧没画、之前在打字的命令框，替它存（和失焦一样）。
func (st *lspPageState) flushCmds(lspSetCommand func(name string, cmd string)) {
	for name, dr := range st.cmds {
		if !dr.drawn && dr.focused {
			lspSetCommand(name, dr.buf)
			dr.focused = false
		}
		dr.drawn = false
	}
}

// SettingsClosed 在设置窗口关掉时调：还在打字的命令框存下来（和失焦一样）。
func SettingsClosed(proc *app.Process, lspSetCommand func(name string, cmd string)) {
	sf := settingsFormOf(proc)
	if sf == nil {
		return
	}
	for _, dr := range sf.lsp.cmds {
		dr.drawn = false
	}
	sf.lsp.flushCmds(lspSetCommand)
}

// lspIndent 是展开后的内容往里缩的量：和名字左边对齐（箭头 16 + 间距 8）。
const lspIndent = 16 + 8

// lspWake 是这一页已经约好了过一会儿重画（有服务器正在启动时，设置窗口收不到主窗口的重画）。
var lspWake atomic.Bool

// lspServerFieldAppActs 是 lspServerField（连同它传下去的函数）用到的 App 方法。
type lspServerFieldAppActs interface {
	RepoFor(root string) *app.Repo
	ShowToast(msg string)
}

// lspServerField 画一个服务器（内置的或自定义的）那一项：一行头（箭头、名字、语言 / 扩展名、短状态、开关），展开时下面是详情。
// desc 是内置的说明（已过 i18n），自定义的为空。
func (sf *settingsForm) lspServerField(win *app.Window, actApp lspServerFieldAppActs, actLSP app.LSPMod, c *wui.Context, name, label, desc string) {
	in := lspServerInfo(actLSP.LSPServers, name)
	if in.State == lsp.Starting && lspWake.CompareAndSwap(false, true) {
		inv := c.Services().Invalidate // Services 不带着这一帧的东西，哪个 goroutine 都能调
		time.AfterFunc(500*time.Millisecond, func() {
			lspWake.Store(false)
			inv()
		})
	}
	open := sf.lsp.open[name]
	sf.lspHeader(actLSP.LSPToggle, c, in, label, open)
	if !open {
		return
	}
	wui.Column(c.Key("body")).Padding(0, 14, sf.padY+3, 14+lspIndent).Gap(10).Children(func() {
		if desc != "" {
			wui.Text(c, desc).FontSize(11.5).TextColor(c.Theme().TextMuted).MinWidth(0)
		}
		if in.Custom {
			sf.lspCustomForm(win.Settings(), actLSP.LSPEditCustom, actLSP.LSPRemoveCustom, c, name)
		} else {
			sf.lsp.commandInput(win.Settings(), actLSP.LSPSetCommand, c, name)
		}
		lspStatusRow(win.Proc, actLSP, actApp, c, in)
	})
}

// lspHeader 是一项的头：左边能点的一片（箭头、名字、副标题、短状态）展开 / 收起，右边是开关。
func (sf *settingsForm) lspHeader(lspToggle func(name string), c *wui.Context, in app.LSPServerInfo, label string, open bool) {
	t := c.Theme()
	name := in.Name
	sub := strings.Join(in.Langs, ", ")
	if in.Custom {
		sub = strings.Join(in.Exts, " ")
	}
	tip := i18n.Tf("展开 %s", name)
	if open {
		tip = i18n.Tf("收起 %s", name)
	}
	wui.Row(c).Padding(sf.padY, 14).Gap(12).AlignItems(wui.Center).Children(func() {
		b := wui.ButtonBase(c).Label(tip).Grow(1).MinWidth(0).Gap(8).AlignItems(wui.Center).Cursor(wui.CursorPointer)
		arrow := t.TextMuted
		if b.Hovered() {
			arrow = t.Text
		}
		b.Children(func() {
			wui.Box(c).Size(16, 16).AlignItems(wui.Center).Justify(wui.Center).Shrink(0).Children(func() {
				ic := wui.Icon(c, iconChevronRight).FontSize(iconInline).TextColor(arrow)
				if open {
					ic.Rotate(90)
				}
			})
			x := wui.Text(c, label).FontSize(13).TextColor(t.Text).SingleLine().Shrink(0)
			if sf.hit {
				x.FontWeight(600)
			}
			wui.Text(c, sub).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
			st, col := lspShortState(c, in)
			wui.Text(c, st).FontSize(11.5).TextColor(col).SingleLine().Shrink(0)
		})
		if b.Clicked() {
			sf.lsp.open[name] = !open
		}
		on := in.On
		if wui.Switch(c, &on).Label(i18n.Tf("启用 %s", name)).Tooltip(i18n.Tf("开着时打开 %s 管的文件就启动它", name)).Changed() {
			lspToggle(name)
		}
	})
}

// lspShortState 是一项头上的短状态和它的颜色。
func lspShortState(c *wui.Context, in app.LSPServerInfo) (string, wui.Color) {
	t := c.Theme()
	switch {
	case !in.On:
		return i18n.T("关着"), t.TextMuted
	case in.State == lsp.Missing:
		return i18n.T("未找到"), t.Warning
	case in.State == lsp.Failed:
		return i18n.T("出错"), t.Warning
	case in.State == lsp.Disabled:
		return i18n.T("已停用"), t.Warning
	case in.State == lsp.Stopped:
		return i18n.T("已停止"), t.TextMuted
	case in.State == lsp.Starting && in.Pid == 0:
		return i18n.T("正在启动…"), t.TextMuted
	case in.Pid > 0:
		n := 0
		for _, p := range in.Procs {
			if p.Pid > 0 {
				n++
			}
		}
		if n > 1 {
			return i18n.Tn("运行中 · %d 个进程", n), t.Success
		}
		return i18n.T("运行中"), t.Success
	}
	return i18n.T("等待文件"), t.TextMuted // 开着、还没起：显示它管的文件时才起，不是出了错
}

// lspCaption 是表里一个框上面的小字（名字和一句提示）。
func lspCaption(c *wui.Context, title, hint string) {
	t := c.Theme()
	wui.Row(c).Gap(6).AlignItems(wui.Center).MinWidth(0).Children(func() {
		wui.Text(c, title).FontSize(11).FontWeight(500).TextColor(t.Text).SingleLine().Shrink(0)
		if hint != "" {
			wui.Text(c, hint).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		}
	})
}

// commandInput 是内置服务器展开后的命令框：回车、失焦或框不再画（翻页、收起、关窗口，见 flushCmds）时才存
// （打字中间存的话，半截命令也会被当成服务器起）。
func (st *lspPageState) commandInput(set *workspace.Settings, lspSetCommand func(name string, cmd string), c *wui.Context, name string) {
	def := lspDefaultCmd(name)
	col := wui.Column(c.Key("cmd")).Gap(4)
	dr := st.cmds[name]
	if dr == nil {
		dr = &lspCmdDraft{buf: set.LangServers[name].Cmd}
		st.cmds[name] = dr
	}
	dr.drawn = true
	buf, focused := &dr.buf, &dr.focused
	col.Children(func() {
		lspCaption(c, i18n.T("命令"), i18n.T("空着用内置的；回车生效"))
		x := wui.TextInput(c, buf).Font(mono()).FontSize(bodyFont).Placeholder(def).Label(i18n.Tf("%s 的命令", name)).
			Tooltip(i18n.Tf("内置的命令：%s", def))
		now := x.Focused()
		switch {
		case x.Submitted(), *focused && !now:
			lspSetCommand(name, *buf)
			*buf = set.LangServers[name].Cmd
		case !now:
			*buf = set.LangServers[name].Cmd // 别处改了（JSON、导入）跟着变
		}
		*focused = now
	})
}

// lspServerInfo 是名为 name 的服务器的状态（没有为零）。
func lspServerInfo(lspServers func() []app.LSPServerInfo, name string) app.LSPServerInfo {
	for _, x := range lspServers() {
		if x.Name == name {
			return x
		}
	}
	return app.LSPServerInfo{}
}

// lspStatusRowLSPActs 是 lspStatusRow 要语言服务器模块做的事（app.LSPMod 满足它）。
type lspStatusRowLSPActs interface {
	LSPMemory(redraw func()) map[string]app.LSPMem
	LSPRestart(names ...string)
	LSPStop(names ...string)
}

// lspStatusRowAppActs 是 lspStatusRow 要应用做的事（*app.App 满足它）。
type lspStatusRowAppActs interface {
	RepoFor(root string) *app.Repo
	ShowToast(msg string)
}

// lspStatusRow 是展开后的状态：找不到时的安装命令，状态行（错误、一起来就退出的那行 stderr）和停止 / 重启，
// 下面是被别的服务器接手的扩展名、每个进程一行。
func lspStatusRow(proc *app.Process, actLSP lspStatusRowLSPActs, actApp lspStatusRowAppActs, c *wui.Context, in app.LSPServerInfo) {
	t := c.Theme()
	name := in.Name
	wui.Column(c.Key("status")).Gap(4).Children(func() {
		wui.Row(c).Gap(12).AlignItems(wui.Center).Children(func() {
			msg, col := lspStatusLine(actLSP.LSPMemory, c, in)
			st := wui.Text(c, msg).FontSize(bodyFont).TextColor(col).Grow(1).MinWidth(0).Selectable()
			if in.Pid > 0 { // 运行中的一行（带着进度）不换行：进度来来去去，下面不跳；放不下截断，全文在悬停提示里
				st.SingleLine().Ellipsis("…").Tooltip(msg)
			}
			running := in.Pid > 0 || in.State == lsp.Starting
			wui.Row(c).Gap(8).Shrink(0).AlignItems(wui.Center).Children(func() {
				if wui.Button(c, i18n.T("停止")).Label(i18n.Tf("停止 %s", name)).Tooltip(i18n.Tf("停掉 %s，到重启之前不再起", name)).Disabled(!running).Clicked() {
					actLSP.LSPStop(name)
				}
				if wui.Button(c, i18n.T("重启")).Label(i18n.Tf("重启 %s", name)).Tooltip(i18n.Tf("重新启动 %s（装好了以后也按这个）", name)).Disabled(!in.On).Clicked() {
					actLSP.LSPRestart(name)
				}
			})
		})
		if in.State == lsp.Missing && in.Install != "" {
			wui.Row(c).Gap(6).AlignItems(wui.Center).MinWidth(0).Children(func() {
				wui.Text(c, in.Install).Font(mono()).FontSize(11.5).TextColor(t.Text).Selectable().MinWidth(0)
				if linkButton(c, i18n.T("复制"), i18n.T("复制安装命令，到终端里自己跑")).Label(i18n.Tf("复制 %s 的安装命令", name)).Clicked() {
					proc.CopyText(in.Install)
					actApp.ShowToast(i18n.T("已复制安装命令"))
				}
			})
		}
		for _, l := range lspNotes(actApp.RepoFor, in) {
			wui.Text(c, l).FontSize(11.5).TextColor(t.TextMuted).Selectable().MinWidth(0)
		}
	})
}

// lspNotes 是状态下面的几行小字：哪些扩展名归了别的服务器，每个仓库一个进程时每个进程一行（进程号 · 仓库 · 内存 · 状态 · 进度）。
func lspNotes(repoFor func(root string) *app.Repo, in app.LSPServerInfo) []string {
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
func lspProcLine(repoFor func(root string) *app.Repo, p app.LSPProc) string {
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

// lspStatusLine 是展开后的状态行和它的颜色："运行中 · 进程 123 · 180 MB · 2 个文件夹"、"没找到 gopls…"……
func lspStatusLine(lspMemory func(redraw func()) map[string]app.LSPMem, c *wui.Context, in app.LSPServerInfo) (string, wui.Color) {
	t := c.Theme()
	switch {
	case !in.On:
		return i18n.T("关着"), t.TextMuted
	case in.State == lsp.Missing:
		cmd, _, _ := strings.Cut(in.Cmd, " ")
		if in.Install == "" {
			return i18n.Tf("没找到 %s，装好后按“重启”", cmd), t.Warning
		}
		return i18n.Tf("没找到 %s，装好后按“重启”：", cmd), t.Warning
	case in.State == lsp.Failed:
		msg := i18n.T("出错")
		if in.Err != "" {
			msg = i18n.Tf("出错：%s", firstLine(in.Err))
		}
		return msg, t.Warning
	case in.State == lsp.Disabled:
		msg := i18n.T("崩溃太多次，已停用；按“重启”再试")
		if in.Err != "" {
			msg += " · " + firstLine(in.Err)
		}
		return msg, t.Warning
	case in.State == lsp.Stopped:
		return i18n.T("已停止；按“重启”再起"), t.TextMuted
	case in.State == lsp.Starting && in.Pid == 0:
		return i18n.T("正在启动…"), t.TextMuted
	case in.Pid > 0:
		parts := []string{i18n.T("运行中"), i18n.Tf("进程 %d", in.Pid)}
		if in.State == lsp.Starting {
			parts[0] = i18n.T("正在启动")
		}
		if m, ok := lspMemory(c.Services().Invalidate)[in.Name]; ok {
			mem := docs.HumanSize(m.RSS)
			if m.Procs > 1 {
				mem = i18n.Tn("%s（%d 个进程）", mem, m.Procs)
			}
			parts = append(parts, mem)
		}
		parts = append(parts, i18n.Tn("%d 个文件夹", in.Folders))
		if in.Progress != "" {
			parts = append(parts, in.Progress)
		}
		return strings.Join(parts, " · "), t.TextMuted
	}
	return i18n.Tf("开着，还没启动：标签里显示 %s 文件时才启动", lspFiles(in)), t.TextMuted
}

// lspFiles 是一个服务器管的文件怎么称呼：内置的是语言名（"TypeScript, JavaScript"），自定义的是扩展名（".zig .zon"）。
func lspFiles(in app.LSPServerInfo) string {
	if len(in.Langs) > 0 {
		return strings.Join(in.Langs, ", ")
	}
	return strings.Join(in.Exts, " ")
}

// OpenSettingsPage 打开设置窗口（开着的拿到前面），翻到名为 page 的那一页（中文原文）。
func OpenSettingsPage(proc *app.Process, exec func(id string), page string) {
	proc.WantSettingsPage(page) // 设置窗口下一帧取走（app.Process.TakeSettingsPage）
	exec("app.settings")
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

// lspFormInputs 画表的四个框：名字、扩展名、languageId 一排，命令占一整行；每个框上面一行小字。
// who 是框的无障碍名字里的服务器名（添加表是"新服务器"）。
func lspFormInputs(c *wui.Context, f *lspForm, who string) {
	field := func(key, title, hint string, buf *string, placeholder string, isMono bool, grow float32) {
		wui.Column(c.Key(key)).Grow(grow).Basis(0).MinWidth(0).Gap(4).Children(func() {
			lspCaption(c, title, "")
			x := wui.TextInput(c, buf).FontSize(bodyFont).Placeholder(placeholder).Label(i18n.Tf("%s的%s", who, title)).Tooltip(hint)
			if isMono {
				x.Font(mono())
			}
		})
	}
	wui.Row(c.Key("line1")).Gap(10).Children(func() {
		field("name", i18n.T("名字"), i18n.T("不能和内置的重名"), &f.name, "zls", false, 1)
		field("exts", i18n.T("扩展名"), i18n.T("空格分开，如 .zig .zon"), &f.exts, ".zig .zon", true, 1.3)
		lid := "zig" // 灰字是空着时实际用的（第一个扩展名去掉点）
		if exts := f.custom().Exts; len(exts) > 0 {
			lid = strings.ToLower(strings.TrimPrefix(exts[0], "."))
		}
		field("lid", "languageId", i18n.T("空着用扩展名去掉点"), &f.lid, lid, true, 1)
	})
	wui.Row(c.Key("line2")).Children(func() {
		field("cmd", i18n.T("命令"), i18n.T("程序和参数；程序带路径时写绝对路径"), &f.cmd, "zls --stdio", true, 1)
	})
}

// lspFormButtons 是表最下面一行：左边被拒的原因（没有时空着），右边 buttons 画的按钮。
func lspFormButtons(c *wui.Context, f *lspForm, buttons func()) {
	wui.Row(c.Key("buttons")).Gap(8).AlignItems(wui.Center).Children(func() {
		if f.err == "" {
			wui.Box(c).Grow(1)
		} else {
			wui.Text(c, f.err).FontSize(bodyFont).TextColor(c.Theme().Warning).Selectable().Grow(1).MinWidth(0)
		}
		wui.Row(c).Gap(8).Shrink(0).AlignItems(wui.Center).Children(buttons)
	})
}

// lspCustomForm 是自定义服务器展开后的表：四个框、还原 / 移除 / 保存、被拒的原因。
func (sf *settingsForm) lspCustomForm(set *workspace.Settings, lspEditCustom func(name string, c langserver.Custom) error, lspRemoveCustom func(name string) error, c *wui.Context, name string) {
	f := sf.lspFormOf(set, name)
	wui.Column(c.Key("form")).Gap(8).Children(func() {
		lspFormInputs(c, f, name)
		lspFormButtons(c, f, func() {
			changed := !lspCustomEqual(f.custom(), f.base)
			if wui.Button(c, i18n.T("还原修改")).Label(i18n.Tf("还原 %s 的修改", name)).Tooltip(i18n.T("放弃没保存的修改")).Disabled(!changed).Clicked() {
				f.reset(f.base)
			}
			if wui.Button(c, i18n.T("移除")).Label(i18n.Tf("移除 %s", name)).Tooltip(i18n.Tf("移除 %s，停掉它的进程", name)).Clicked() {
				if err := lspRemoveCustom(name); err != nil {
					f.err = app.LSPCustomErrorText(err)
				} else {
					delete(sf.lsp.forms, name)
					delete(sf.lsp.open, name)
				}
			}
			if wui.Button(c, i18n.T("保存")).Label(i18n.Tf("保存 %s", name)).Tooltip(i18n.T("改了的服务器的进程停掉，下次按新的样子启动")).Disabled(!changed).Clicked() {
				nc := f.custom()
				if err := lspEditCustom(name, nc); err != nil {
					f.err = app.LSPCustomErrorText(err)
				} else {
					delete(sf.lsp.forms, name) // 改了名的下次按新名字取
					delete(sf.lsp.open, name)
					sf.lsp.open[strings.TrimSpace(nc.Name)] = true
				}
			}
		})
	})
}

// lspAddField 画自定义服务器那一块最底下的"添加语言服务器"：收起时是说明和一个按钮；点开是一张小表（四个框、
// 那句提醒、取消 / 添加、被拒的原因）。加上就开着（打开它管的文件时才启动），表收起，新的一行就在上面。
func (sf *settingsForm) lspAddField(set *workspace.Settings, lspAddCustom func(c langserver.Custom, on bool) error, c *wui.Context, label, desc string) {
	t := c.Theme()
	if !sf.lsp.adding {
		wui.Row(c).Padding(sf.padY, 14).Gap(16).AlignItems(wui.Center).Children(func() {
			wui.Text(c, desc).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0)
			if wui.Button(c, i18n.T(lspAddButton)).Label(label).Tooltip(i18n.T("给一种语言加一个语言服务器")).Clicked() {
				sf.lsp.adding = true
			}
		})
		return
	}
	f := sf.lspFormOf(set, "")
	wui.Column(c.Key("add")).Padding(sf.padY+2, 14).Gap(8).Children(func() {
		wui.Column(c).Gap(2).Children(func() {
			wui.Text(c, label).FontSize(13).TextColor(t.Text)
			wui.Text(c, desc).FontSize(11).TextColor(t.TextMuted)
		})
		lspFormInputs(c, f, i18n.T("新服务器"))
		wui.Text(c, i18n.T(lspTrust)).FontSize(11).TextColor(t.TextMuted).MinWidth(0)
		lspFormButtons(c, f, func() {
			if wui.Button(c, i18n.T("取消")).Label(i18n.T("取消添加")).Tooltip(i18n.T("收起，不添加")).Clicked() {
				f.reset(langserver.Custom{})
				sf.lsp.adding = false
			}
			if wui.Button(c, i18n.T("添加")).Label(i18n.T("添加这个语言服务器")).Tooltip(i18n.T("加上就开着；Grove 不替你装，命令要能在登录 shell 的 PATH 里找到")).Clicked() {
				if err := lspAddCustom(f.custom(), true); err != nil {
					f.err = app.LSPCustomErrorText(err)
				} else {
					f.reset(langserver.Custom{})
					sf.lsp.adding = false
				}
			}
		})
	})
}
