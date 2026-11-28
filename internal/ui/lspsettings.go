package ui

import (
	"strings"
	"sync/atomic"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置窗口的"语言服务器"那一页（和界面语言的"语言"页不是一回事）：每个内置服务器一块——开关、命令
// （空着用内置的，灰字是内置的命令）、状态（在跑的进程号、内存、几个文件夹；找不到时是安装命令，能复制，Grove 不替你装）、
// 停止 / 重启；下面是空闲多久停掉，和一段说明。内存只在这一页画着时量，5 秒一次，量整个进程组（app.LSPMemory）。

// lspPage 是设置里"语言服务器"页的号；lspPageName 是它的名字（中文原文）。
const (
	lspPage     = 8
	lspPageName = "语言服务器"
)

// lspDescs 是每个内置服务器那一块的说明（中文原文，搜索时中英文都认）。
var lspDescs = map[string]string{
	lsp.Gopls:    "Go：跳到定义、悬停时的类型和文档、诊断（问题面板）、补全、签名帮助、大纲和工作区符号、查找引用、重命名符号、代码操作；格式化设置里写 lsp 时也由它格式化",
	lsp.TSServer: "TypeScript、JavaScript：跳到定义、悬停时的类型和文档、诊断（问题面板）、补全、签名帮助、大纲和工作区符号、查找引用、重命名符号、代码操作；格式化设置里写 lsp 时也由它格式化",
}

// lspIdleLabel 是"空闲多久停掉"那一项的名字。
const lspIdleLabel = "关掉文件多久后停止（分钟）"

// lspFoot 是这一页底下那段说明。
const lspFoot = "语言服务器可能在用户缓存目录里写缓存（gopls 在 ~/Library/Caches/gopls）；Grove 不让它们下载依赖（Go 关掉了模块代理和工具链下载，TypeScript 不自动取类型包）。每个打开的工作树单独加载一份，开的工作树越多内存越大。"

// lspSettingRows 是"语言服务器"页的几项：每个内置服务器一项（一块），最后是空闲时长。
func lspSettingRows(a *app.App, s *workspace.Settings, done func()) []settingRow {
	var rows []settingRow
	for _, in := range a.LSPServers() {
		name := in.Name
		rows = append(rows, settingRow{lspPage, name, lspDescs[name], func(c *wui.Context, l, d string) { lspServerField(a, c, name, l, d) }})
	}
	rows = append(rows, settingRow{lspPage, lspIdleLabel, "一个仓库里这种语言的文件都关了，过这么久停掉它的语言服务器；再打开时重新启动", func(c *wui.Context, l, d string) {
		v := float32(s.LSPIdle)
		if v == 0 {
			v = float32(lsp.DefaultIdle / time.Minute)
		}
		number(c, l, d, &v, float64(lsp.DefaultIdle/time.Minute), 1, workspace.MaxLSPIdle, 1, func() {
			s.LSPIdle = int(v)
			s.Clamp()
			done()
		})
	}})
	return rows
}

// lspCmdW 是命令框的宽：比别的框宽一截，内置的 "typescript-language-server --stdio" 整个放得下（右边照样和别的框对齐）。
const lspCmdW = settingCtlW + 80

// lspWake 是这一页已经约好了过一会儿重画（有服务器正在启动时，设置窗口收不到主窗口的重画）。
var lspWake atomic.Bool

// lspServerField 画一个内置服务器那一块：开关、命令、状态和停止 / 重启。
func lspServerField(a *app.App, c *wui.Context, name, label, desc string) {
	t := c.Theme()
	var in app.LSPServerInfo
	for _, x := range a.LSPServers() {
		if x.Name == name {
			in = x
		}
	}
	if in.State == lsp.Starting && lspWake.CompareAndSwap(false, true) {
		inv := c.Services().Invalidate // Services 不带着这一帧的东西，哪个 goroutine 都能调
		time.AfterFunc(500*time.Millisecond, func() {
			lspWake.Store(false)
			inv()
		})
	}
	// 开关
	settingField(c, label, desc, func() {
		on := in.On
		if settingControl(wui.Switch(c, &on)).Changed() {
			a.LSPToggle(name)
		}
	})
	settingsSep(c.Key("sep1"))
	// 命令：回车或失焦时才存（打字中间存的话，半截命令也会被当成服务器起）
	def := lspDefaultCmd(name)
	wui.Row(c).Padding(settingPadY, 14).Gap(16).AlignItems(wui.Center).Children(func() {
		wui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			wui.Text(c, i18n.T("命令")).FontSize(13).TextColor(t.Text)
			wui.Text(c, i18n.T("空着用内置的；回车生效")).FontSize(11).TextColor(t.TextMuted)
		})
		box := wui.Row(c).Shrink(0).AlignItems(wui.Center)
		buf := wui.Local(box, "cmd", func() string { return a.St.Settings.LangServers[name].Cmd })
		focused := wui.Local(box, "focused", func() bool { return false })
		box.Children(func() {
			x := wui.TextInput(c, buf).Width(lspCmdW).Font(mono()).FontSize(bodyFont).Placeholder(def).Label(i18n.Tf("%s 的命令", name)).
				Tooltip(i18n.Tf("内置的命令：%s", def))
			now := x.Focused()
			switch {
			case x.Submitted(), *focused && !now:
				a.LSPSetCommand(name, *buf)
				*buf = a.St.Settings.LangServers[name].Cmd
			case !now:
				*buf = a.St.Settings.LangServers[name].Cmd // 别处改了（JSON、导入）跟着变
			}
			*focused = now
		})
	})
	settingsSep(c.Key("sep2"))
	// 状态和停止 / 重启
	wui.Row(c).Padding(settingPadY, 14).Gap(16).AlignItems(wui.Center).Children(func() {
		wui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			msg, col := lspStatusLine(a, c, in)
			st := wui.Text(c, msg).FontSize(bodyFont).TextColor(col).MinWidth(0)
			if in.Pid > 0 { // 运行中的一行（带着进度）不换行：进度来来去去，下面不跳；放不下截断，全文在悬停提示里
				st.SingleLine().Ellipsis("…").Tooltip(msg)
			}
			if in.State == lsp.Missing && in.Install != "" {
				wui.Row(c).Gap(6).AlignItems(wui.Center).MinWidth(0).Children(func() {
					wui.Text(c, in.Install).Font(mono()).FontSize(11.5).TextColor(t.Text).Selectable().MinWidth(0)
					if linkButton(c, i18n.T("复制"), i18n.T("复制安装命令，到终端里自己跑")).Label(i18n.Tf("复制 %s 的安装命令", name)).Clicked() {
						app.CopyText(in.Install)
						a.Toast = i18n.T("已复制安装命令")
					}
				})
			}
		})
		running := in.Pid > 0 || in.State == lsp.Starting
		wui.Row(c).Gap(8).Shrink(0).AlignItems(wui.Center).Children(func() {
			if wui.Button(c, i18n.T("停止")).Label(i18n.Tf("停止 %s", name)).Tooltip(i18n.Tf("停掉 %s，到重启之前不再起", name)).Disabled(!running).Clicked() {
				a.LSPStop(name)
			}
			if wui.Button(c, i18n.T("重启")).Label(i18n.Tf("重启 %s", name)).Tooltip(i18n.Tf("重新启动 %s（装好了以后也按这个）", name)).Disabled(!in.On).Clicked() {
				a.LSPRestart(name)
			}
		})
	})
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

// lspStatusLine 是一个服务器那一块的状态行和它的颜色："运行中 · 进程 123 · 180 MB · 2 个文件夹"、"未找到 gopls"……
func lspStatusLine(a *app.App, c *wui.Context, in app.LSPServerInfo) (string, wui.Color) {
	t := c.Theme()
	switch {
	case !in.On:
		return i18n.T("关着"), t.TextMuted
	case in.State == lsp.Missing:
		cmd, _, _ := strings.Cut(in.Cmd, " ")
		return i18n.Tf("没找到 %s，装好后按“重启”：", cmd), t.Warning
	case in.State == lsp.Failed:
		msg := i18n.T("出错")
		if in.Err != "" {
			msg = i18n.Tf("出错：%s", firstLine(in.Err))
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
		if m, ok := a.LSPMemory(c.Services().Invalidate)[in.Name]; ok {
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
	return i18n.T("开着；打开这种语言的文件时启动"), t.TextMuted
}

// settingsWant 是下一帧设置窗口要翻到的页（名字，中文原文）：状态栏的"语言服务器设置…"先记下再开设置窗口。
var settingsWant string

// OpenSettingsPage 打开设置窗口（开着的拿到前面），翻到名为 page 的那一页（中文原文）。
func OpenSettingsPage(a *app.App, page string) {
	settingsWant = page
	a.Exec("app.settings")
}
