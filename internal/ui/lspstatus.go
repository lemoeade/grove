package ui

import (
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
)

// 这个文件是状态栏右边的语言服务器那一项（lspStatus，statusbar.go 摆在当前标签那几项前面）和点开的菜单：
// 当前标签的语言有内置的语言服务器、并且设置里开着时才有。字是服务器的名字（一个文件交给了几个时用 ", " 连起来，
// 主服务器在前："ty, ruff"）；有一个正在启动、在报进度（加载包、建索引）时带个转圈，进度的字在悬停提示和无障碍标签里；
// 有一个出错带个琥珀色的点，全都找不到、停了的字更淡。点开：重启、停止（这个文件的几个服务器一起）、显示日志、
// 打开设置（到"语言服务器"那一页）。

// lspDotD 是出错时名字前那个琥珀色圆点的直径。
const lspDotD = 6

// lspStateWord 是一个语言服务器状态的说法（状态栏的标签、设置页的状态行用）。
func lspStateWord(s lsp.State) string {
	switch s {
	case lsp.Starting:
		return i18n.T("正在启动")
	case lsp.Ready:
		return i18n.T("就绪")
	case lsp.Failed:
		return i18n.T("出错")
	case lsp.Missing:
		return i18n.T("未找到")
	case lsp.Disabled:
		return i18n.T("已停用")
	case lsp.Stopped:
		return i18n.T("已停止")
	}
	return i18n.T("未启动")
}

// lspStatusLabel 是状态栏那一项的无障碍标签：带着状态，如"语言服务器：gopls（就绪）"；服务器在报进度时后面跟着进度
// （"语言服务器：gopls（就绪）：Loading packages…"）。
func lspStatusLabel(in app.LSPServerInfo) string {
	if in.Progress != "" {
		return i18n.Tf("语言服务器：%s（%s）：%s", in.Name, lspStateWord(in.State), in.Progress)
	}
	return i18n.Tf("语言服务器：%s（%s）", in.Name, lspStateWord(in.State))
}

// lspStatusesLabel 是几个服务器时状态栏那一项的无障碍标签：每个一段，用逗号（i18n.Comma）连起来（一个时就是 lspStatusLabel）。
func lspStatusesLabel(ins []app.LSPServerInfo) string {
	parts := make([]string, len(ins))
	for i, in := range ins {
		parts[i] = lspStatusLabel(in)
	}
	return strings.Join(parts, i18n.Comma())
}

// lspStatusTip 是状态栏那一项的悬停提示：状态、进程号、管着几个仓库、出错的原因，最后一句点开做什么。
func lspStatusTip(in app.LSPServerInfo) string {
	return lspStatusesTip([]app.LSPServerInfo{in})
}

// lspStatusesTip 是几个服务器时的悬停提示：每个服务器一段（lspTipLines），最后一句点开做什么。
func lspStatusesTip(ins []app.LSPServerInfo) string {
	var lines []string
	for _, in := range ins {
		lines = append(lines, lspTipLines(in)...)
	}
	lines = append(lines, i18n.T("点开可以重启、停止、看日志"))
	return strings.Join(lines, "\n")
}

// lspTipLines 是一个服务器在悬停提示里的那几行。
func lspTipLines(in app.LSPServerInfo) []string {
	lines := []string{i18n.Tf("语言服务器：%s（%s）", in.Name, lspStateWord(in.State))}
	if in.Pid > 0 {
		lines = append(lines, i18n.Tf("进程 %d · %s", in.Pid, i18n.Tn("%d 个文件夹", in.Folders)))
	}
	if in.Progress != "" {
		lines = append(lines, in.Progress) // 服务器报的进度（"Setting up workspace: Loading packages..."）
	}
	switch {
	case in.State == lsp.Missing:
		lines = append(lines, i18n.Tf("找不到命令 %s；安装：%s", in.Cmd, in.Install))
	case in.Err != "":
		lines = append(lines, firstLine(in.Err))
	}
	return lines
}

// firstLine 是 s 的第一行。
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// lspStatusAppActs 是 lspStatus 要应用做的事（*app.App 满足它）。
type lspStatusAppActs interface {
	Exec(id string)
}

// lspStatusLSPActs 是 lspStatus 要语言服务器模块做的事（app.LSPMod 满足它）。
type lspStatusLSPActs interface {
	LSPRestart(names ...string)
	LSPStatuses() []app.LSPServerInfo
	LSPStop(names ...string)
	ShowLSPLog()
}

// lspStatus 是状态栏的语言服务器那一项（当前标签有开着的语言服务器时；主服务器、附加的几个合成一项）。
// 状态栏挤（statusTight）时不写名字，只在转圈或出错时留那个小图标。
func lspStatus(proc *app.Process, ws *wsView, actApp lspStatusAppActs, actLSP lspStatusLSPActs, c *wui.Context, fit statusFit) {
	ins := actLSP.LSPStatuses()
	if len(ins) == 0 {
		return
	}
	t := c.Theme()
	names := make([]string, len(ins))
	shown := make([]string, len(ins))
	spin, failed, dim := false, false, true
	for i, in := range ins {
		names[i], shown[i] = in.Name, in.Name
		switch in.State {
		case lsp.Missing:
			shown[i] = i18n.Tf("%s 未找到", in.Name)
		case lsp.Starting:
			spin = true
		case lsp.Ready:
			spin = spin || in.Progress != "" // 就绪了还在加载（进度）也转
		case lsp.Failed:
			failed = true
		}
		switch in.State {
		case lsp.Missing, lsp.Disabled, lsp.Stopped, lsp.Idle:
		default:
			dim = false
		}
	}
	if fit == statusTight && !spin && !failed {
		return
	}
	fg := t.TextMuted
	if dim {
		fg = t.TextMuted.Alpha(0.7)
	}
	x := wui.Row(c).Gap(4).AlignItems(wui.Center).Shrink(0).Cursor(wui.CursorPointer).
		Label(lspStatusesLabel(ins)).Tooltip(lspStatusesTip(ins))
	if x.Hovered() {
		fg = t.Text
	}
	x.Children(func() {
		// 转圈、圆点总占着一个小图标的位置（没有时空着）：进度来来去去，名字和左边几项不跳
		wui.Row(c).Size(iconInline, iconInline).Shrink(0).AlignItems(wui.Center).Justify(wui.Center).Children(func() {
			switch {
			case spin:
				wui.Spinner(c).Size(iconInline, iconInline)
			case failed:
				wui.Box(c).Size(lspDotD, lspDotD).Radius(lspDotD / 2).Background(t.Warning).Shrink(0)
			}
		})
		if fit != statusTight {
			wui.Text(c, strings.Join(shown, ", ")).FontSize(10.5).TextColor(fg).SingleLine().Shrink(0)
		}
	})
	key := strings.Join(names, ",")
	menuButton(ws, c, x, menuOwner{"status.lsp", key}, func(m menu) { lspMenu(proc, actApp, actLSP, m, names) })
}

// lspMenuAppActs 是 lspMenu 要应用做的事（*app.App 满足它）。
type lspMenuAppActs interface {
	Exec(id string)
}

// lspMenuLSPActs 是 lspMenu 要语言服务器模块做的事（app.LSPMod 满足它）。
type lspMenuLSPActs interface {
	LSPRestart(names ...string)
	LSPStop(names ...string)
	ShowLSPLog()
}

// lspMenu 是点状态栏语言服务器那一项弹的菜单：重启、停止都对这个文件的几个服务器一起。
func lspMenu(proc *app.Process, actApp lspMenuAppActs, actLSP lspMenuLSPActs, m menu, names []string) {
	all := strings.Join(names, ", ")
	if m.Item(i18n.Tf("重启 %s", all)).Chosen() {
		actLSP.LSPRestart(names...)
	}
	if m.Item(i18n.Tf("停止 %s", all)).Chosen() {
		actLSP.LSPStop(names...)
	}
	m.Separator()
	if shortcut(m.Item(i18n.T("显示语言服务器日志")), "lsp.log").Chosen() {
		actLSP.ShowLSPLog()
	}
	if m.Item(i18n.T("语言服务器设置…")).Chosen() {
		OpenSettingsPage(proc, actApp.Exec, lspPageName)
	}
}
