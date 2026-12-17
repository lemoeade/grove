package ui

import (
	"os"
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
	"github.com/lemoeade/grove/internal/workspace"
)

// TestScreenshotLSPSettings 是设置“语言服务器”页的截图（WORKBENCH_SHOT=目录 时才跑），三个临时仓库 + 进程内的假服务器：
// gopls 在跑，TypeScript 开着但找不到，自定义的 zz（.zz、.h）在三个仓库各一个进程，clangd 的 .h 归了 zz。
//
//	lsp4-collapsed-{zh,en}-{light,dark}   整页都收着：每行名字、语言 / 扩展名、短状态、开关
//	lsp4-expanded-{zh,en}-{light,dark}    展开 gopls：说明、命令框、状态行和停止 / 重启
//	lsp4-missing-{zh,en}                  展开 TypeScript：没找到、安装命令和“复制”
//	lsp4-taken-{zh,en}                    展开 clangd：说明，.h 归 zz
//	lsp4-custom-{zh,en}                   展开 zz：四个框、还原 / 移除 / 保存、三个仓库的进程各一行
//	lsp4-add-error-{zh,en}                添加表开着：提醒、没填扩展名被拒的原因
//	lsp4-failed-{zh,en}                   gopls 一起来就退出：状态行是它 stderr 的那一行
func TestScreenshotLSPSettings(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	t.Cleanup(func() { i18n.Set("") })
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			for _, dark := range []bool{false, true} {
				shotLSPSettings(t, dir, lang, dark)
			}
			shotLSPFailed(t, dir, lang)
			shotLSPRuff(t, dir, lang)
		})
	}
}

// lspShotTester 是拍设置窗口的 Tester：翻到语言服务器页。
func lspShotTester(t *testing.T, a *app.App, h float32, dark bool) *uitest.Tester {
	st := newTester(t, SettingsView(a), 860, h)
	st.SetScale(2)
	st.SetDark(dark)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, i18n.T(lspPageName))
	return st
}

// lspShotLang 按 lang 设界面语言（写进设置：SettingsChanged 按设置重设语言）。
func lspShotLang(a *app.App, tt *uitest.Tester, lang string) {
	if lang == "en" {
		uitest.Settings(a).Lang = "en"
	}
	i18n.Set(lang)
	a.Prefs().ApplySettings()
	tt.SetLocale(i18n.Locale())
}

func shotLSPSettings(t *testing.T, dir, lang string, dark bool) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	for _, r := range []*testutil.Repo{alpha, beta, gamma} {
		r.Write("x.zz", "hi\n")
	}
	alpha.Write("a.go", "package a\n")
	alpha.Write("x.ts", "export const x = 1\n")
	uiFakeLSP(t, lsptest.Config{}, langserver.Gopls, "zzls") // typescript-language-server 不在 PATH 里
	keepMem := app.System.LSPSampleMem
	app.System.LSPSampleMem = func(pgids []int) map[int]langclient.LSPMem {
		out := map[int]langclient.LSPMem{}
		for i, p := range pgids {
			out[p] = langclient.LSPMem{Procs: 1, RSS: int64(38+9*i) << 20}
		}
		return out
	}
	t.Cleanup(func() { app.System.LSPSampleMem = keepMem })
	app.System.ForgetLSPMem()
	t.Cleanup(app.System.ForgetLSPMem)

	a, tt, wait := newUI(t, ws, termState(t, false))
	lspShotLang(a, tt, lang)
	lspLoaded(a, wait)
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	uitest.Settings(a).LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}, langserver.TSServer: {On: true}}
	a.Prefs().SettingsChanged()
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls --stdio", Exts: []string{".zz", ".h"}}, true); err != nil {
		t.Fatal(err)
	}
	uitest.ClearToast(a)
	open := func(r *app.Repo, rel string) {
		d := a.Ed().OpenFile(r, rel, true)
		wait("读好 "+rel, func() bool { tt.Frame(); return uitest.Ready(d) })
	}
	for _, r := range uitest.Repos(a) {
		open(r, "x.zz")
	}
	ra := a.RepoFor(alpha.Root)
	open(ra, "x.ts")
	open(ra, "a.go")
	wait("gopls 在跑、TypeScript 没找到、zz 三个进程", func() bool {
		tt.Frame()
		g, ts, zz := lspServerInfo(a.LSP().LSPServers, langserver.Gopls), lspServerInfo(a.LSP().LSPServers, langserver.TSServer), lspServerInfo(a.LSP().LSPServers, "zz")
		n := 0
		for _, st := range uitest.ServerProcStates(zz) {
			if st == lsp.Ready {
				n++
			}
		}
		return uitest.ServerState(g) == lsp.Ready && uitest.ServerState(ts) == lsp.Missing && n == 3
	})

	theme := "light"
	if dark {
		theme = "dark"
	}
	st := lspShotTester(t, a, 760, dark)
	writeShot(t, st, dir, "lsp4-collapsed-"+lang+"-"+theme+".png")
	toggle := func(name string) {
		t.Helper()
		label := i18n.Tf("展开 %s", name)
		if settingsFormOf(a.W.Proc).lsp.open[name] {
			label = i18n.Tf("收起 %s", name)
		}
		mustClick(t, st, label)
	}
	toggle(langserver.Gopls)
	writeShot(t, st, dir, "lsp4-expanded-"+lang+"-"+theme+".png")
	toggle(langserver.Gopls)
	if dark {
		return
	}
	for _, x := range []struct{ name, shot string }{{langserver.TSServer, "missing"}, {langserver.Clangd, "taken"}, {"zz", "custom"}} {
		toggle(x.name)
		writeShot(t, st, dir, "lsp4-"+x.shot+"-"+lang+".png")
		toggle(x.name)
	}

	// 添加表：填了名字和命令、没填扩展名，按添加被拒
	mustClick(t, st, i18n.T(lspAddLabel))
	who := i18n.T("新服务器")
	mustClick(t, st, i18n.Tf("%s的%s", who, i18n.T("名字")))
	st.Type("zls")
	mustClick(t, st, i18n.Tf("%s的%s", who, i18n.T("命令")))
	st.Type("zls --stdio")
	mustClick(t, st, i18n.T("添加这个语言服务器"))
	if !st.HasText(langclient.LSPCustomErrorText(langserver.ErrCustomNoExt)) {
		t.Fatalf("没有被拒的原因：%q", st.Texts())
	}
	writeShot(t, st, dir, "lsp4-add-error-"+lang+".png")
}

// shotLSPFailed 拍一起来就退出的 gopls（命令里多写了一个参数）。
func shotLSPFailed(t *testing.T, dir, lang string) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	line := "flag provided but not defined: -rpc.tracee"
	uiFakeLSP(t, lsptest.Config{Mode: lsptest.EarlyExit, ExitLine: line}, langserver.Gopls)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspShotLang(a, tt, lang)
	lspLoaded(a, wait)
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	uitest.Settings(a).LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true, Cmd: "gopls -rpc.tracee"}}
	a.Prefs().SettingsChanged()
	d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "a.go", true)
	wait("读好 a.go", func() bool { tt.Frame(); return uitest.Ready(d) })
	wait("出错", func() bool {
		tt.Frame()
		return uitest.ServerState(lspServerInfo(a.LSP().LSPServers, langserver.Gopls)) == lsp.Failed
	})
	st := lspShotTester(t, a, 560, false)
	mustClick(t, st, i18n.Tf("展开 %s", langserver.Gopls))
	if !st.HasText(line) {
		t.Errorf("状态行没有 stderr 那一行：%q", st.Texts())
	}
	writeShot(t, st, dir, "lsp4-failed-"+lang+".png")
}

// shotLSPRuff 拍一个 Python 文件交给 ty + ruff（假的）：窗口（状态栏写两个名字、两个服务器的诊断），
// 设置页里展开的 ruff。
func shotLSPRuff(t *testing.T, dir, lang string) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.py", "import os\n\nx = 1  # BAD\n")
	uiFakeLSP(t, lsptest.Config{UTF8: true}, langserver.TyServer, langserver.Ruff)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspShotLang(a, tt, lang)
	lspLoaded(a, wait)
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	uitest.Settings(a).LangServers = map[string]workspace.LangServer{langserver.TyServer: {On: true}, langserver.Ruff: {On: true}}
	a.Prefs().SettingsChanged()
	d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "a.py", true)
	wait("读好 a.py", func() bool { tt.Frame(); return uitest.Ready(d) })
	wait("两个都就绪、各报一条", func() bool {
		tt.Frame()
		st := a.LSP().LSPStatuses()
		list, _, _ := a.Probs().ProblemList()
		return len(st) == 2 && uitest.ServerState(st[0]) == lsp.Ready && uitest.ServerState(st[1]) == lsp.Ready && len(list) == 2
	})
	a.Probs().ToggleProblems()
	tt.Frame()
	writeShot(t, tt, dir, "lsp5-ty-ruff-"+lang+".png")
	st := lspShotTester(t, a, 760, false)
	mustClick(t, st, i18n.Tf("展开 %s", langserver.Ruff))
	writeShot(t, st, dir, "lsp5-ruff-settings-"+lang+".png")
}
