package ui

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestScreenshotLSPWrite 是语言服务器写操作的截图（WORKBENCH_SHOT=目录 时才跑），三个临时仓库 + 进程内的假 gopls：
//
//	lsp-rename-{zh,en}-{light,dark}        F2 的框：在名字下面，旧名字选着，下面一行小字
//	lsp-rename-bad-{zh,en}                 名字里有空格：框变色，下面写原因
//	lsp-preview-{zh,en}-{light,dark}       改名改到三个仓库的预览标签：顶栏（计数、按“应用改动”会怎样、取消 / 应用改动）、按仓库分组的文件、diff
//	lsp-preview-refused-{zh,en}            开着的文件在预览之后改了：顶栏换成警告色的“不能应用”和原因，列表里标着，多一个“重新算一遍”
//	lsp-preview-refused-narrowest-{zh,en}  同上，最窄的窗口
//	lsp-preview-narrow-{zh,en}             窄窗口（1000 宽）里的预览：按钮放到字下面
//	lsp-preview-narrowest-{zh,en}          更窄（760 宽，编辑器区只剩一百多）：列表缩、标签只画图标
//	lsp-actions-{zh,en}-{light,dark}       ⌘. 的代码操作菜单：在光标旁边，按种类分组、推荐的在前、禁用的灰着写原因
//	lsp-undo-refactor-{zh,en}              应用之后搜索页摘要行的“撤销上次重构”
//	lsp-settings-format-{zh,en}            设置“格式化和检查”页：说明里讲 lsp
//	lsp-settings-descs-{zh,en}             设置“语言服务器”页：两种服务器的说明带上重命名符号、代码操作、格式化
func TestScreenshotLSPWrite(t *testing.T) {
	dir := shotDir(t)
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

// shotLSPWrite 按顺序拍那几张；dark 的只拍改名框、预览和代码操作菜单。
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
		return uitest.RenameBox(a) != nil && tt.Focused(i18n.T("新名字"))
	})
	paletteShot(t, tt, dir, "lsp-rename-"+lang+"-"+theme+".png")

	// 预览
	if !dark {
		tt.Type("New Name")
		wait("不能有空格", func() bool { tt.Frame(); return shows(tt, i18n.T("名字里不能有空格")) })
		paletteShot(t, tt, dir, "lsp-rename-bad-"+lang+".png")
	}
	*uitest.RenameBox(a).Input() = "Common"
	a.LSP().AcceptRename(uitest.RenameBox(a))
	wait("预览", func() bool {
		tt.Frame()
		cur := a.Ed().CurrentDoc()
		return cur != nil && uitest.Kind(cur) == docs.RefactorPreview && uitest.DiffModel(cur) != nil && shows(tt, i18n.T("应用改动"))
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
		wait("不能应用", func() bool { tt.Frame(); return shows(tt, i18n.T("不能应用")) })
		writeShot(t, tt, dir, "lsp-preview-refused-"+lang+".png")
		tt.SetSize(760, 620)
		tt.Frame()
		tt.Frame()
		writeShot(t, tt, dir, "lsp-preview-refused-narrowest-"+lang+".png")
		tt.SetSize(1440, 880)
		tt.Frame()
		a.LSP().CancelRefactor(prev)
		uitest.Buf(d).Edit(text.Edit{Start: 0, End: len(uitest.Text(d)), Text: orig})
		tt.Frame()

		// 再改一次、应用：搜索页的摘要行出现“撤销上次重构”
		a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
		uitest.Select(d, at, at)
		a.Exec("editor.rename")
		wait("问新名字", func() bool {
			tt.Frame()
			return uitest.RenameBox(a) != nil && tt.Focused(i18n.T("新名字"))
		})
		*uitest.RenameBox(a).Input() = "Common"
		a.LSP().AcceptRename(uitest.RenameBox(a))
		wait("预览", func() bool {
			tt.Frame()
			cur := a.Ed().CurrentDoc()
			return cur != nil && uitest.Kind(cur) == docs.RefactorPreview && shows(tt, i18n.T("应用改动"))
		})
		a.LSP().ApplyRefactor(a.Ed().CurrentDoc())
		a.Exec("view.search")
		wait("撤销上次重构", func() bool { tt.Frame(); return shows(tt, i18n.T("撤销上次重构")) })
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
		return uitest.ActionMenu(a) != nil && shows(tt, lsptest.DisabledReason)
	})
	paletteShot(t, tt, dir, "lsp-actions-"+lang+"-"+theme+".png")
	a.LSP().CloseEditBox()
	tt.Frame()
	if dark {
		return
	}

	// 设置：格式化页的说明、语言服务器页的说明
	st := newTester(t, SettingsView(a), 860, 1300) // 格式化页的说明在一长串语言下面
	st.SetScale(2)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, i18n.T(formatPageName))
	writeShot(t, st, dir, "lsp-settings-format-"+lang+".png")
	mustClick(t, st, i18n.T(lspPageName))
	writeShot(t, st, dir, "lsp-settings-descs-"+lang+".png")
}
