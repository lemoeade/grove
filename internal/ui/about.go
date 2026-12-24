package ui

import (
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/appicon"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

// thirdParty 是打包进应用的第三方组件和它们的许可证；许可证全文在资源目录的 licenses/ 里。
var thirdParty = [][2]string{
	{"mygo", "MIT"},
	{"libghostty-vt (Ghostty)", "MIT"},
	{"JetBrains Mono Nerd Font", "SIL OFL 1.1"},
	{"Go, golang.org/x", "BSD-3-Clause"},
	{"go-text/typesetting", "BSD-3-Clause / Unlicense"},
	{"purego", "Apache-2.0"},
	{"regexp2", "MIT"},
	{"Mermaid", "MIT"},
	{"MathJax", "Apache-2.0"},
	{"Phosphor Icons", "MIT"},
	{"gemoji", "MIT"},
	{"Simple Icons", "CC0-1.0"},
}

// 关于窗口打开时多大：一屏放得下全部内容（cmd/workbench 照它开窗口，TestAboutView 照它看按钮点不点得到）。
const (
	AboutWidth  = 460
	AboutHeight = 680
)

// AboutView 是关于窗口：图标、版本、编进来的 mygo 和 Go 的版本、系统和芯片、日志目录（崩溃和错误日志）、第三方许可。
// licenses 是许可证全文所在的目录（应用资源目录的 licenses/），copyText 写进剪贴板。
func AboutView(set *workspace.Settings, host *app.Host, hooks app.MainHooks, fail func(title string, err error), zoomFactor func() float32, licenses string, copyText func(string)) func() {
	return func() {
		icon := wui.NewBitmap(appicon.Draw(256)) // 256 像素显示成 88
		settings := func() *workspace.Settings { return set }
		live(nil, nil, func(*winHook) {
			sideWindow(settings, zoomFactor, func() {
				show := func(p string) {
					if err := host.ShowPath(p); err != nil {
						fail(i18n.T("打不开"), err)
					}
				}
				wui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					wui.Column().Style(s.Padding(24), s.Gap(6), s.Align(s.Center)).Children(func() {
						aboutHead(icon)
						aboutBuild(hooks, show, copyText)
						aboutLicenses(licenses, show)
					})
				})
			})
		})
	}
}

// aboutHead 是关于窗口顶上的图标、名字、版本和一句介绍。
func aboutHead(icon *wui.Bitmap) {
	wui.Image(icon).Style(s.Width(88), s.Height(88)).Label(i18n.T("Grove 图标"))
	wui.Text("Grove").Style(s.FontSize(headFont), s.FontWeight(600), s.Margin(6, 0, 0, 0))
	wui.Text(i18n.Tf("版本 %s", version.App)).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.TextMuted))
	wui.Text(i18n.T("一个窗口打开所有仓库的代码编辑器")).
		Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center), s.Margin(4, 0, 8, 0))
}

// aboutInfo 是报问题时要写的几行：Grove、mygo、Go 的版本，系统和芯片。
func aboutInfo() string {
	return strings.Join([]string{
		"Grove " + version.App,
		"mygo " + version.Mygo(),
		"Go " + version.Go() + " (" + version.Platform() + ")",
		version.System(),
	}, "\n")
}

// copiedFor 是按了复制以后按钮上写多久“已复制”：这个窗口里没有别的地方说。
const copiedFor = 2 * time.Second

// aboutBuild 是编进来的 mygo 和 Go 的版本、系统和芯片、日志目录（能选中复制），和复制它们、打开日志的按钮。
func aboutBuild(hooks app.MainHooks, show, copyText func(string)) {
	logs := "—"
	if hooks.LogDir != "" {
		logs = files.Tilde(hooks.LogDir)
	}
	selectText(groupCard(), nil).Style(s.Gap(4), s.Padding(8, 12)).Children(func() {
		aboutRow("mygo", version.Mygo())
		aboutRow("Go", version.Go()+" · "+version.Platform())
		aboutRow(i18n.T("系统"), version.System())
		aboutRow(i18n.T("日志"), logs)
	})
	c, said := wui.Current(), wui.NewSignal(0)                                                           // said 是还有几次“已复制”没到时候
	wui.Row().Style(s.Gap(8), s.Margin(8, 0, 0, 0), s.Wrap(true), s.Justify(s.Center)).Children(func() { // 有崩溃日志时英文的三个排不进一行
		copied := func() string {
			if said.Get() > 0 {
				return i18n.T("已复制")
			}
			return i18n.T("复制版本信息")
		}
		pushButton(copied, btnPlain).Tooltip(i18n.T("Grove、mygo、Go 的版本，系统和芯片：报问题时贴上")).OnClick(func() {
			copyText(aboutInfo())
			said.Set(said.Peek() + 1)
			c.After(copiedFor, func() { said.Set(said.Peek() - 1) })
		})
		pushButton(i18n.T("打开日志目录"), btnPlain).Disabled(hooks.LogDir == "").
			Tooltip(i18n.T("崩溃日志（crash-….log）和错误日志（workbench.log）在这里")).OnClick(func() { show(hooks.LogDir) })
		if hooks.LastCrash != "" {
			pushButton(i18n.T("上次的崩溃日志"), btnPlain).Tooltip(filepath.Base(hooks.LastCrash)).OnClick(func() { show(hooks.LastCrash) })
		}
	})
}

// aboutLicenses 是第三方组件的许可证，和打开全文的按钮。
func aboutLicenses(licenses string, show func(path string)) {
	wui.Text(i18n.T("许可")).Style(s.FontSize(noteFont), s.FontWeight(600), s.Margin(16, 0, 2, 0))
	wui.Column().Style(s.Gap(4)).Children(func() {
		for _, p := range thirdParty {
			wui.Row().Style(s.Gap(8)).Children(func() {
				wui.Text(p[0]).Style(s.FontSize(noteFont), s.MinWidth(190), s.TextAlign(s.End))
				wui.Text(p[1]).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(190))
			})
		}
	})
	pushButton(i18n.T("查看许可证全文"), btnPlain).Style(s.Margin(8, 0, 0, 0)).Disabled(licenses == "").OnClick(func() { show(licenses) })
}

// aboutRow 是关于窗口里一行"名字　值"；值长得折行时名字还是和第一行对齐。
func aboutRow(name, value string) {
	wui.Row().Style(s.Gap(8), s.Align(s.Start)).Children(func() {
		wui.Text(name).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(44), s.NoShrink(true))
		wui.Text(value).Style(s.Font(mono()), s.FontSize(noteFont), s.MinWidth(0))
	})
}
