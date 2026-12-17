package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestScreenshotLSP 是语言服务器那几样的截图（WORKBENCH_SHOT=目录 时才跑），用进程内的假服务器：
//
//	lsp-settings-{zh,en}-{light,dark}   设置的"语言服务器"页，展开着两行：gopls 在跑（内存是假的），TypeScript 开着但找不到命令
//	lsp-status-{zh,en}-<状态>           状态栏右半边：ready / starting / failed / missing
func TestScreenshotLSP(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	t.Cleanup(func() { i18n.Set("") })
	keepMem := app.System.LSPSampleMem
	app.System.LSPSampleMem = func(pgids []int) map[int]langclient.LSPMem {
		out := map[int]langclient.LSPMem{}
		for _, p := range pgids {
			out[p] = langclient.LSPMem{Procs: 2, RSS: 182 << 20}
		}
		return out
	}
	t.Cleanup(func() { app.System.LSPSampleMem = keepMem })
	app.System.ForgetLSPMem()
	t.Cleanup(app.System.ForgetLSPMem)

	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			i18n.Set(lang)
			shotLSP(t, dir, lang, lsptest.Config{}, "ready")
			// 回乱码的服务器一直不回 initialize：先是"正在启动"，InitTimeout 到了变"出错"
			shotLSP(t, dir, lang, lsptest.Config{Mode: lsptest.Garbage}, "starting", "failed")
		})
	}
}

// shotLSP 起一个窗口：gopls 用 cfg 的假服务器，TypeScript 找不到命令；拍状态栏（Go 标签、ts 标签），ready 时再拍设置页。
func shotLSP(t *testing.T, dir, lang string, cfg lsptest.Config, states ...string) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nfunc Foo() {}\n")
	alpha.Write("x.ts", "export const x = 1\n")
	uiFakeLSP(t, cfg, langserver.Gopls)
	a, tt, wait := newUI(t, ws, termState(t, false))
	if lang == "en" {
		uitest.Settings(a).Lang = "en"
	}
	tt.SetLocale(i18n.Locale())
	tt.SetScale(2)
	lspLoaded(a, wait)
	lspOn(t, a, langserver.Gopls, langserver.TSServer)
	ra := a.RepoFor(alpha.Root)
	d := a.Ed().OpenFile(ra, "a.go", true)
	wait("读好 a.go", func() bool { return uitest.Ready(d) })
	for _, state := range states {
		want := map[string]lsp.State{"ready": lsp.Ready, "starting": lsp.Starting, "failed": lsp.Failed}[state]
		label := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: want})
		wait(label, func() bool { tt.Frame(); return shows(tt, label) })
		statusShot(t, tt, dir, "lsp-status-"+lang+"-"+state+".png")
	}
	if states[0] != "ready" {
		return
	}
	x := a.Ed().OpenFile(ra, "x.ts", true)
	wait("读好 x.ts", func() bool { return uitest.Ready(x) })
	missing := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.TSServer, State: lsp.Missing})
	wait(missing, func() bool { tt.Frame(); return shows(tt, missing) })
	statusShot(t, tt, dir, "lsp-status-"+lang+"-missing.png")
	a.Ed().OpenFile(ra, "a.go", true)
	tt.Frame()
	for _, dark := range []bool{false, true} {
		st := newTester(t, SettingsView(a), 860, 900)
		st.SetScale(2)
		st.SetLocale(i18n.Locale())
		if dark {
			st.SetDark(true)
		}
		st.Frame()
		mustClick(t, st, i18n.T(lspPageName))
		for _, name := range []string{langserver.Gopls, langserver.TSServer} { // 内存、安装命令展开才有；浅色那遍展开过的还开着
			if !settingsFormOf(a.W.Proc).lsp.open[name] {
				mustClick(t, st, i18n.Tf("展开 %s", name))
			}
		}
		wait("内存", func() bool { st.Frame(); return st.HasText("182.0 MB") })
		name := "lsp-settings-" + lang + "-light.png"
		if dark {
			name = "lsp-settings-" + lang + "-dark.png"
		}
		writeShot(t, st, dir, name)
	}
}

// statusShot 只存窗口底下状态栏的右半边（看得清那一项和它旁边的几项）。
func statusShot(t *testing.T, tt *uitest.Tester, dir, name string) {
	t.Helper()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	b := img.Bounds()
	r := image.Rect(b.Min.X+b.Dx()/2, b.Max.Y-80, b.Max.X, b.Max.Y)
	savePNG(t, filepath.Join(dir, name), img.SubImage(r))
}
