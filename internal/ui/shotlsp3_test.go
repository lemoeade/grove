package ui

import (
	"os"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestScreenshotLSPWrite 是第 3 期语言服务器写操作的截图（WORKBENCH_SHOT=目录 时才跑），三个临时仓库 + 进程内的假 gopls：
//
//	lsp-rename-{zh,en}-{light,dark}        F2 的输入框：标题行“重命名 Shared · gopls”、旧名字选着、灰着的“和原来的名字一样”
//	lsp-preview-{zh,en}-{light,dark}       改名改到三个仓库的预览标签：顶栏（计数、按“应用改动”会怎样、取消 / 应用改动）、按仓库分组的文件、diff
//	lsp-preview-refused-{zh,en}            开着的文件在预览之后改了：顶栏换成警告色的“不能应用”和原因
//	lsp-preview-narrow-{zh,en}             窄窗口（1000 宽）里的预览：按钮放到字下面
//	lsp-preview-narrowest-{zh,en}          更窄（760 宽，编辑器区只剩一百多）：列表缩、标签只画图标
//	lsp-actions-{zh,en}-{light,dark}       ⌘. 的代码操作列表：推荐的在前、按种类分组、禁用的灰着写原因
//	lsp-undo-refactor-{zh,en}              应用之后搜索页摘要行的“撤销上次重构”
//	lsp-settings-format-{zh,en}            设置“格式化”页：说明里讲 lsp
//	lsp-settings-descs-{zh,en}             设置“语言服务器”页：两种服务器的说明带上重命名符号、代码操作、格式化
func TestScreenshotLSPWrite(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	t.Cleanup(func() { i18n.Set("") })
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			i18n.Set(lang)
			for _, dark := range []bool{false, true} {
				shotLSPWrite(t, dir, lang, dark)
			}
		})
	}
}

// shotLSPWrite 按顺序拍那几张；dark 的只拍输入框、预览和代码操作列表。
func shotLSPWrite(t *testing.T, dir, lang string, dark bool) {
	a, tt, wait, d, _, _ := refactorUI(t)
	if lang == "en" {
		uitest.Settings(a).Lang = "en"
	}
	a.Prefs().ApplySettings()
	tt.SetLocale(i18n.Locale())
	tt.SetDark(dark)
	tt.SetScale(2)
	theme := "light"
	if dark {
		theme = "dark"
	}
	at := strings.Index(refMain, "Shared()") + 2

	// F2 的输入框
	uitest.Select(d, at, at)
	a.Exec("editor.rename")
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
	})
	wait("没改的名字灰着", func() bool { tt.Frame(); return shown(tt, i18n.T("和原来的名字一样")) })
	paletteShot(t, tt, dir, "lsp-rename-"+lang+"-"+theme+".png")

	// 预览
	uitest.SetPaletteText(a, "Common")
	a.Palette().UpdatePalette()
	a.Palette().AcceptPalette(0)
	wait("预览", func() bool {
		tt.Frame()
		cur := a.Ed().CurrentDoc()
		return cur != nil && uitest.Kind(cur) == docs.RefactorPreview && uitest.DiffModel(cur) != nil && shown(tt, i18n.T("应用改动"))
	})
	prev := a.Ed().CurrentDoc()
	writeShot(t, tt, dir, "lsp-preview-"+lang+"-"+theme+".png")
	if !dark {
		for _, sz := range []struct {
			name string
			w, h int
		}{{"narrow", 1000, 700}, {"narrowest", 760, 620}} {
			tt.SetSize(sz.w, sz.h)
			tt.Frame()
			tt.Frame()
			writeShot(t, tt, dir, "lsp-preview-"+sz.name+"-"+lang+".png")
		}
		tt.SetSize(1440, 880)
		tt.Frame()

		orig := uitest.Text(d)
		uitest.Buf(d).Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
		wait("不能应用", func() bool { tt.Frame(); return shown(tt, i18n.T("不能应用")) })
		writeShot(t, tt, dir, "lsp-preview-refused-"+lang+".png")
		a.LSP().CancelRefactor(prev)
		uitest.Buf(d).Edit(text.Edit{Start: 0, End: len(uitest.Text(d)), Text: orig})
		tt.Frame()

		// 再改一次、应用：搜索页的摘要行出现“撤销上次重构”
		a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
		uitest.Select(d, at, at)
		a.Exec("editor.rename")
		wait("问新名字", func() bool {
			tt.Frame()
			return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
		})
		uitest.SetPaletteText(a, "Common")
		a.Palette().UpdatePalette()
		a.Palette().AcceptPalette(0)
		wait("预览", func() bool {
			tt.Frame()
			cur := a.Ed().CurrentDoc()
			return cur != nil && uitest.Kind(cur) == docs.RefactorPreview && shown(tt, i18n.T("应用改动"))
		})
		a.LSP().ApplyRefactor(a.Ed().CurrentDoc())
		a.Exec("view.search")
		wait("撤销上次重构", func() bool { tt.Frame(); return shown(tt, i18n.T("撤销上次重构")) })
		cropShot(t, tt, dir+"/lsp-undo-refactor-"+lang+".png", wui.Rect{X: 0, Y: 0, W: 520, H: 160})
		uitest.Buf(d).Edit(text.Edit{Start: 0, End: len(uitest.Text(d)), Text: orig})
	} else {
		a.LSP().CancelRefactor(prev)
	}
	tt.Frame()

	// ⌘. 的代码操作列表
	a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
	bad := strings.Index(uitest.Text(d), "BAD") + 1
	uitest.Select(d, bad, bad)
	a.Exec("editor.codeAction")
	wait("代码操作列表", func() bool {
		tt.Frame()
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteCodeAction && shown(tt, lsptest.DisabledReason)
	})
	paletteShot(t, tt, dir, "lsp-actions-"+lang+"-"+theme+".png")
	a.Palette().ClosePalette()
	tt.Frame()
	if dark {
		return
	}

	// 设置：格式化页的说明、语言服务器页的说明
	st := wui.NewTester(SettingsView(a), 860, 1300) // 格式化页的说明在一长串语言下面
	st.SetScale(2)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, i18n.T("格式化"))
	writeShot(t, st, dir, "lsp-settings-format-"+lang+".png")
	mustClick(t, st, i18n.T(lspPageName))
	writeShot(t, st, dir, "lsp-settings-descs-"+lang+".png")
}
