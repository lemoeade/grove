package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// uiFakeLSP 让之后建的窗口用进程内的假语言服务器（lsptest），PATH 里只有 names 这几个假命令（没有的就是"未找到"）。
// 要在 newUI 之前调：Manager 在第一帧建起来。测试结束换回来。
func uiFakeLSP(t *testing.T, cfg lsptest.Config, names ...string) *lsptest.Spawner {
	t.Helper()
	sp := lsptest.NewSpawner(cfg)
	env := lsptest.Env(t, names...)
	keep := app.System.LSPOptions
	app.System.LSPOptions = func() lsp.Options {
		return lsp.Options{Spawner: sp, Env: env, Debounce: -1, StopTimeout: 200 * time.Millisecond, InitTimeout: 2 * time.Second}
	}
	t.Cleanup(func() { app.System.LSPOptions = keep })
	return sp
}

// lspOn 打开名为 names 的语言服务器（像设置里打开那样），测试结束停掉所有服务器。
func lspOn(t *testing.T, a *app.App, names ...string) {
	t.Helper()
	m := map[string]workspace.LangServer{}
	for _, n := range names {
		m[n] = workspace.LangServer{On: true}
	}
	uitest.Settings(a).LangServers = m
	a.Prefs().SettingsChanged()
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
}

// lspLoaded 读好所有仓库的状态（收着的仓库不自己读）。
func lspLoaded(a *app.App, wait func(string, func() bool)) {
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
}

// hasSub 是 tt 上有一段字含着 s。
func hasSub(tt *uitest.Tester, s string) bool {
	for _, x := range tt.Texts() {
		if strings.Contains(x, s) {
			return true
		}
	}
	return false
}
