package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestScreenshotLSPEditor 是语言服务器在编辑器里那几样的截图（WORKBENCH_SHOT=目录 时才跑），用进程内的假 gopls：
//
//	lsp-compl-{zh,en}-{light,dark}        补全列表：服务器的项带种类记号、detail 靠右，选中的旁边是文档
//	lsp-compl-narrow-{zh,en}              窄的编辑器：文档放不下不画，列表变窄
//	lsp-sig-{zh,en}-{light,dark}          签名帮助：正在填的参数、第几个重载、参数和签名的文档
//	lsp-sig-compl-{zh,en}-{light,dark}    签名帮助和补全列表一起开着（列表在光标下面，卡片在上面）
//	lsp-sig-compl-above-{zh,en}           编辑器矮：列表翻到光标上面，卡片放到光标下面（文档放不下不画）
func TestScreenshotLSPEditor(t *testing.T) {
	dir := shotDir(t)
	t.Cleanup(func() { i18n.Set("") })
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			i18n.Set(lang)
			for _, dark := range []bool{false, true} {
				shotLSPEditor(t, dir, lang, dark)
			}
		})
	}
}

// shotLSPEditor 开 ged 的 demo.go（假 gopls 就绪），按顺序拍那几张；dark 的只拍补全和签名那三张。
func shotLSPEditor(t *testing.T, dir, lang string, dark bool) {
	a, tt, d, wait, sp := gedLSPFile(t, lsptest.Config{Completions: lspViewCompls, Overloads: true})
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
	indexShotExt(t, sp.Live()[0])
	cur := uitest.Cursor(d)
	uitest.Buf(d).Edit(text.Edit{Start: uitest.Buf(d).Len(), End: uitest.Buf(d).Len(), Text: sigSrcGed})
	uitest.Select(d, cur, cur)
	tt.Frame()

	// 补全列表 + 文档
	tt.Type("f")
	tt.Type("o")
	wait("服务器的项", func() bool { tt.Frame(); return slices.Contains(edLabels(d), "fooServer") })
	selectCompl(t, d, "fooServer")
	wait("文档", func() bool { tt.Frame(); return tt.HasText("fooServer starts the server") })
	editorShot(t, tt, d, dir, "lsp-compl-"+lang+"-"+theme+".png")
	if !dark {
		win := tt.Image().Bounds()
		tt.SetSize(900, 600)
		tt.Frame()
		tt.Frame()
		editorShot(t, tt, d, dir, "lsp-compl-narrow-"+lang+".png")
		tt.SetSize(win.Dx()/2, win.Dy()/2)
		tt.Frame()
	}
	tt.Key(0, wui.KeyEscape)
	for range 2 {
		tt.Key(0, wui.KeyBackspace)
	}
	tt.Frame()

	// 签名帮助
	for _, s := range []string{"add", "(", "1", ",", " "} {
		tt.Type(s)
		tt.Frame()
	}
	langclient.PopupsOf(d).CloseCompl()
	wait("签名帮助", func() bool {
		tt.Frame()
		in, ok := a.LSP().SignatureInfo(d)
		return ok && uitest.SigParam(in) == "b int" && shows(tt, i18n.T("签名帮助"))
	})
	editorShot(t, tt, d, dir, "lsp-sig-"+lang+"-"+theme+".png")

	// 签名帮助 + 补全列表
	tt.Type("f")
	tt.Type("o")
	wait("补全列表", func() bool { tt.Frame(); return slices.Contains(edLabels(d), "fooServer") })
	selectCompl(t, d, "fooMethod")
	wait("文档", func() bool { tt.Frame(); return tt.HasText("doc for fooMethod") })
	editorShot(t, tt, d, dir, "lsp-sig-compl-"+lang+"-"+theme+".png")
	if dark {
		return
	}
	win := tt.Image().Bounds()
	tt.SetSize(win.Dx()/2, win.Dy()/2-200) // 光标那行靠近编辑器底下：列表翻到上面
	tt.Frame()
	tt.Frame()
	tt.Frame()
	t.Logf("矮的编辑器 %v，光标 %v", edViewOf(d).ed.Bounds(), caretRect(t, d))
	editorShot(t, tt, d, dir, "lsp-sig-compl-above-"+lang+".png")
	tt.SetSize(win.Dx()/2, win.Dy()/2)
	tt.Key(0, wui.KeyEscape)
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
}

// editorShot 只存编辑器那块（四周多留一点，看得出浮层有没有出界）。
func editorShot(t *testing.T, tt *uitest.Tester, d *docs.Doc, dir, name string) {
	t.Helper()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	b := edViewOf(d).ed.Bounds()
	cropShot(t, tt, filepath.Join(dir, name), wui.Rect{X: b.X - 12, Y: b.Y - 12, W: b.W + 24, H: b.H + 24})
}

// cropShot 存窗口里 r（DIP）那块，按图的大小换算（缩放 2 时是两倍）。
func cropShot(t *testing.T, tt *uitest.Tester, path string, r wui.Rect) {
	t.Helper()
	img := tt.Image()
	b := img.Bounds()
	s := float32(2)
	rr := image.Rect(int(r.X*s), int(r.Y*s), int((r.X+r.W)*s), int((r.Y+r.H)*s)).Intersect(b)
	savePNG(t, path, img.SubImage(rr))
}

// lspShotExt 是假服务器“知道”、工作区里没有的一个文件（像模块缓存里的）：⌘T 和查找引用里有它，
// 看得出哪些是服务器给的。
const lspShotExt = "package server\n\n// Serve 开始服务。\nfunc Serve() { foobar() }\n\ntype fooConfig struct {\n\tAddr string\n}\n\nfunc (c *fooConfig) fooListen() error { return nil }\n"

// indexShotExt 把 lspShotExt 写进一个临时文件，交给假服务器。
func indexShotExt(t *testing.T, srv *lsptest.Server) {
	t.Helper()
	ext := filepath.Join(t.TempDir(), "mod", "server", "server.go")
	if err := os.MkdirAll(filepath.Dir(ext), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ext, []byte(lspShotExt), 0o644); err != nil { // 查找引用读它取那一行的字
		t.Fatal(err)
	}
	srv.Index(lsp.FileURI(ext), lspShotExt)
}

// TestScreenshotLSPPanels 是语言服务器在状态栏和命令面板里的截图（WORKBENCH_SHOT=目录 时才跑）：
//
//	lsp-status-progress-{zh,en}           状态栏：服务器在报进度（转圈）
//	lsp-refs-{zh,en}                      查找引用：列在侧栏的搜索页里，标着定义、谁给的
//	lsp-symbols-{zh,en}                   ⌘T：服务器给的符号（种类、所在的包）
//	lsp-hover-{zh,en}                     悬停说明：声明上了色，文档排好了
//	lsp-off-{zh,en}                       服务器没启用时按 F2：提示带着“启用”
//	lsp-missing-{zh,en}                   没有装：提示带着“复制安装命令”
func TestScreenshotLSPPanels(t *testing.T) {
	dir := shotDir(t)
	t.Cleanup(func() { i18n.Set("") })
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			i18n.Set(lang)
			shotLSPPanels(t, dir, lang)
			shotLSPMissing(t, dir, lang)
		})
	}
}

func shotLSPPanels(t *testing.T, dir, lang string) {
	a, tt, d, wait, sp := gedLSPFile(t, lsptest.Config{Completions: lspViewCompls, Overloads: true})
	if lang == "en" {
		uitest.Settings(a).Lang = "en"
	}
	a.Prefs().ApplySettings()
	tt.SetLocale(i18n.Locale())
	tt.SetScale(2)
	srv := sp.Live()[0]
	indexShotExt(t, srv)

	// 状态栏的进度
	if err := srv.CreateProgress("load"); err != nil {
		t.Fatal(err)
	}
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Setting up workspace", Message: "Loading packages..."})
	busy := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready, Progress: "Setting up workspace: Loading packages..."})
	wait("进度", func() bool { tt.Frame(); return shows(tt, busy) })
	statusShot(t, tt, dir, "lsp-status-progress-"+lang+".png")
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "end"})

	// 查找引用（服务器的）
	off := strings.Index(uitest.Text(d), "\tfoobar()") + 2
	uitest.Select(d, off, off)
	a.LSP().FindReferences(d, off)
	wait("引用", func() bool { tt.Frame(); return uitest.PlacesDone(a) && tt.HasText(" · "+langserver.Gopls) })
	pause(wait, tt, 200*time.Millisecond) // 哪一处是定义晚一点来
	sidebarShot(t, tt, dir, "lsp-refs-"+lang+".png")
	a.Search().BackToSearch()
	tt.Frame()

	// ⌘T：服务器给的符号
	a.Palette().OpenPalette("#foo")
	wait("服务器的符号", func() bool { tt.Frame(); return tt.HasText("fooListen") })
	paletteShot(t, tt, dir, "lsp-symbols-"+lang+".png")
	a.Palette().ClosePalette()
	tt.Frame()

	// 悬停说明：上色的声明、排好的 Markdown
	uitest.ShowHover(d, &langclient.Hover{Start: off, End: off + 1, Code: "func foobar(ctx context.Context, limit int) (int, error)",
		Doc: langclient.DocText{Text: "Uses `ctx` and **stops** early.\n\n- one\n- two\n\n```go\nfunc example() {}\n```\n\nSee [the docs](https://example.com/docs).", Markdown: true}})
	windowShot(t, tt, dir, "lsp-hover-"+lang+".png")
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Key(0, wui.KeyEscape)

	// 没启用时按 F2：提示里带着“启用”
	lspOn(t, a)
	pressF2(a, tt)
	mustText(t, tt, i18n.Tf("%s要用 %s，它还没启用", i18n.T("重命名"), langserver.Gopls))
	windowShot(t, tt, dir, "lsp-off-"+lang+".png")
}

// shotLSPMissing 是电脑上没有装服务器时按 F2：提示里带着“复制安装命令”。
func shotLSPMissing(t *testing.T, dir, lang string) {
	uiFakeLSP(t, lsptest.Config{}, "别的程序")
	a, tt, _, _, wait := openGedFile(t)
	if lang == "en" {
		uitest.Settings(a).Lang = "en"
	}
	a.Prefs().ApplySettings()
	tt.SetLocale(i18n.Locale())
	tt.SetScale(2)
	lspOn(t, a, langserver.Gopls)
	missing := i18n.Tf("%s要用 %s，这台电脑上没有装", i18n.T("重命名"), langserver.Gopls)
	pressF2(a, tt)
	wait("说没有装", func() bool { tt.Frame(); return shows(tt, missing) })
	windowShot(t, tt, dir, "lsp-missing-"+lang+".png")
}

// pressF2 是键盘在编辑器里时按 F2。
func pressF2(a *app.App, tt *uitest.Tester) {
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	tt.Frame()
	tt.Frame()
}

// windowShot 存整个窗口，等动画走完。
func windowShot(t *testing.T, tt *uitest.Tester, dir, name string) {
	t.Helper()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(dir, name), tt.Image())
}

// sidebarShot 存窗口左边那一半（侧栏和编辑器的左边）。
func sidebarShot(t *testing.T, tt *uitest.Tester, dir, name string) {
	t.Helper()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	b := img.Bounds()
	savePNG(t, filepath.Join(dir, name), img.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()*2/3)))
}

// pause 是等 d 这么久，一边画。
func pause(wait func(string, func() bool), tt *uitest.Tester, d time.Duration) {
	until := time.Now().Add(d)
	wait("等一会儿", func() bool { tt.Frame(); return time.Now().After(until) })
}

// paletteShot 存窗口上面那一半（面板在那）。
func paletteShot(t *testing.T, tt *uitest.Tester, dir, name string) {
	t.Helper()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	b := img.Bounds()
	savePNG(t, filepath.Join(dir, name), img.SubImage(image.Rect(b.Min.X+b.Dx()/5, b.Min.Y, b.Max.X-b.Dx()/5, b.Min.Y+b.Dy()/2)))
}
