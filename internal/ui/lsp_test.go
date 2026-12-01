package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// lspSafeOptions 是界面测试里默认的语言服务器选项（TestMain 里装上）：起不来任何进程，PATH 里什么都没有，
// 不跑用户的登录 shell。要假服务器的测试用 uiFakeLSP 换掉。
func lspSafeOptions() lsp.Options {
	sp := lsptest.NewSpawner(lsptest.Config{})
	sp.FailWith(errors.New("测试里不起语言服务器"))
	return lsp.Options{Spawner: sp, Debounce: -1, StopTimeout: 200 * time.Millisecond,
		Env: func(context.Context) ([]string, error) { return []string{"PATH=/nonexistent"}, nil }}
}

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

// lspLabel 是状态栏语言服务器那一项现在的标签（没有时为 ""）。
func lspLabel(tt *wui.Tester) string {
	for _, st := range []lsp.State{lsp.Idle, lsp.Starting, lsp.Ready, lsp.Failed, lsp.Missing, lsp.Disabled, lsp.Stopped} {
		s := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: st})
		if shown(tt, s) {
			return s
		}
	}
	return ""
}

// 状态栏的语言服务器：只在当前标签的语言有内置服务器、并且开着时出现；标签带着状态；点开是重启、停止、日志、设置。
func TestLSPStatusItem(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nfunc Foo() {}\n")
	beta.Write("notes.txt", "没有语言服务器\n")
	uiFakeLSP(t, lsptest.Config{}, langserver.Gopls)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	ra, rb := a.RepoFor(alpha.Root), a.RepoFor(beta.Root)
	ready := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})

	// 关着：Go 文件也没有这一项
	d := a.Ed().OpenFile(ra, "a.go", true)
	wait("读好 a.go", func() bool { return uitest.Ready(d) })
	tt.Frame()
	if l := lspLabel(tt); l != "" {
		t.Fatalf("没开语言服务器时状态栏有 %q", l)
	}
	lspOn(t, a, langserver.Gopls)
	wait("就绪", func() bool { tt.Frame(); return shown(tt, ready) })
	if !tt.HasText(langserver.Gopls) {
		t.Errorf("状态栏没写服务器的名字：%q", tt.Texts())
	}
	// 别的仓库里没有内置服务器的文件：没有这一项
	a.Ed().OpenFile(rb, "notes.txt", true)
	tt.Frame()
	if l := lspLabel(tt); l != "" {
		t.Errorf("纯文本标签的状态栏有 %q", l)
	}
	a.Ed().OpenFile(ra, "a.go", true)
	tt.Frame()

	open := func(item string) {
		t.Helper()
		l := lspLabel(tt)
		if l == "" {
			t.Fatalf("状态栏没有语言服务器那一项：%q", tt.Texts())
		}
		mustClick(t, tt, l)
		if !wsOf(a.W, a.Ws).menu.IsOpen() {
			t.Fatal("语言服务器那一项该开 Grove 菜单")
		}
		want := []string{i18n.Tf("重启 %s", langserver.Gopls), i18n.Tf("停止 %s", langserver.Gopls), i18n.T("显示语言服务器日志"), i18n.T("语言服务器设置…")}
		got := shownMenu(t, tt)
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Fatalf("菜单 %q 里没有 %q", got, w)
			}
		}
		if err := chooseMenu(t, tt, item); err != nil {
			t.Fatalf("选 %q：%v", item, err)
		}
		tt.Frame()
	}

	// 停止：标签是"已停止"，字淡一档
	open(i18n.Tf("停止 %s", langserver.Gopls))
	stopped := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Stopped})
	wait("停了", func() bool { tt.Frame(); return shown(tt, stopped) })
	// 重启：又就绪
	open(i18n.Tf("重启 %s", langserver.Gopls))
	wait("重启后就绪", func() bool { tt.Frame(); return shown(tt, ready) })
	// 日志：打开底栏的输出页
	open(i18n.T("显示语言服务器日志"))
	if uitest.BottomTab(a) != app.BottomOutput || !uitest.BottomBar(a) {
		t.Errorf("显示日志后底栏 %v、页 %v", uitest.BottomBar(a), uitest.BottomTab(a))
	}
	// 设置：开设置窗口，翻到"语言服务器"页
	opened := 0
	uitest.OnOpenSettings(a, func() { opened++ })
	t.Cleanup(func() { a.W.Proc.TakeSettingsPage() })
	open(i18n.T("语言服务器设置…"))
	if want := a.W.Proc.TakeSettingsPage(); opened != 1 || want != lspPageName {
		t.Fatalf("开设置 %d 次、要翻到 %q", opened, want)
	}
	a.W.Proc.WantSettingsPage(lspPageName) // 看过了放回去，下面的设置窗口取走
	st := wui.NewTester(SettingsView(a), 860, 900)
	st.SetLocale(i18n.Locale())
	st.Frame()
	if a.W.Proc.TakeSettingsPage() != "" || !st.HasText(i18n.Tf("展开 %s", langserver.Gopls)) {
		t.Fatalf("设置窗口没翻到语言服务器页：%q", st.Texts())
	}

	// 关掉：这一项没了
	a.LSP().LSPToggle(langserver.Gopls)
	tt.Frame()
	if l := lspLabel(tt); l != "" {
		t.Errorf("关了以后状态栏还有 %q", l)
	}
}

// 一个 Python 文件交给 ty 和 ruff：状态栏那一项写 "ty, ruff"，无障碍标签两段各带状态；有一个出错就带琥珀色的点；
// 点开的重启、停止对两个一起，日志、设置照旧。
func TestLSPStatusTwoServers(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.py", "x = 1  # BAD\n")
	sp := uiFakeLSP(t, lsptest.Config{}, langserver.TyServer, langserver.Ruff)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	lspOn(t, a, langserver.TyServer, langserver.Ruff)
	d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "a.py", true)
	wait("读好 a.py", func() bool { return uitest.Ready(d) })
	label := func(ty, ruff lsp.State) string {
		return lspStatusesLabel([]app.LSPServerInfo{{Name: langserver.TyServer, State: ty}, {Name: langserver.Ruff, State: ruff}})
	}
	ready := label(lsp.Ready, lsp.Ready)
	wait("两个都就绪", func() bool { tt.Frame(); return shown(tt, ready) })
	if !tt.HasText("ty, ruff") {
		t.Fatalf("状态栏该写两个名字：%q", tt.Texts())
	}
	if want := i18n.Tf("语言服务器：%s（%s）", langserver.TyServer, lspStateWord(lsp.Ready)) + i18n.Comma() +
		i18n.Tf("语言服务器：%s（%s）", langserver.Ruff, lspStateWord(lsp.Ready)); ready != want {
		t.Errorf("标签 %q", ready)
	}
	open := func(item string) {
		t.Helper()
		cur := ""
		for _, l := range []string{ready, label(lsp.Stopped, lsp.Stopped), label(lsp.Failed, lsp.Ready)} {
			if shown(tt, l) {
				cur = l
			}
		}
		if cur == "" {
			t.Fatalf("状态栏没有那一项：%q", tt.Texts())
		}
		mustClick(t, tt, cur)
		got := shownMenu(t, tt)
		for _, w := range []string{i18n.Tf("重启 %s", "ty, ruff"), i18n.Tf("停止 %s", "ty, ruff"), i18n.T("显示语言服务器日志")} {
			if !slices.Contains(got, w) {
				t.Fatalf("菜单 %q 里没有 %q", got, w)
			}
		}
		if err := chooseMenu(t, tt, item); err != nil {
			t.Fatalf("选 %q：%v", item, err)
		}
		tt.Frame()
	}
	open(i18n.Tf("停止 %s", "ty, ruff"))
	wait("两个都停了", func() bool {
		tt.Frame()
		return shown(tt, label(lsp.Stopped, lsp.Stopped)) && len(sp.Named(langserver.TyServer)) == 0 && len(sp.Named(langserver.Ruff)) == 0
	})
	open(i18n.Tf("重启 %s", "ty, ruff"))
	wait("两个都重启", func() bool { tt.Frame(); return shown(tt, ready) })

	// ty 崩了：ruff 照常，标签里 ty 出错
	sp.Named(langserver.TyServer)[0].Crash()
	wait("ty 出错", func() bool { tt.Frame(); return shown(tt, label(lsp.Failed, lsp.Ready)) })
	if !strings.Contains(lspStatusesTip(a.LSP().LSPStatuses()), i18n.Tf("语言服务器：%s（%s）", langserver.Ruff, lspStateWord(lsp.Ready))) {
		t.Errorf("悬停提示：%q", lspStatusesTip(a.LSP().LSPStatuses()))
	}
}

// 找不到命令：字是"gopls 未找到"、标签是"未找到"；起不来（不回 initialize）：先转圈"正在启动"，超时后是"出错"带琥珀色的点。
func TestLSPStatusStates(t *testing.T) {
	setup := func(t *testing.T, cfg lsptest.Config, names ...string) (*app.App, *wui.Tester, func(string, func() bool)) {
		alpha, _, _, ws := testutil.ThreeRepos(t)
		alpha.Write("a.go", "package a\n")
		uiFakeLSP(t, cfg, names...)
		a, tt, wait := newUI(t, ws, termState(t, false))
		lspLoaded(a, wait)
		lspOn(t, a, langserver.Gopls)
		d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "a.go", true)
		wait("读好 a.go", func() bool { return uitest.Ready(d) })
		return a, tt, wait
	}
	t.Run("missing", func(t *testing.T) {
		_, tt, wait := setup(t, lsptest.Config{})
		missing := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Missing})
		wait("未找到", func() bool { tt.Frame(); return shown(tt, missing) })
		if !tt.HasText(i18n.Tf("%s 未找到", langserver.Gopls)) {
			t.Errorf("状态栏的字：%q", tt.Texts())
		}
	})
	t.Run("failed", func(t *testing.T) {
		_, tt, wait := setup(t, lsptest.Config{Mode: lsptest.Garbage}, langserver.Gopls)
		starting := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Starting})
		wait("正在启动", func() bool { tt.Frame(); return shown(tt, starting) })
		failed := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Failed})
		wait("出错", func() bool { tt.Frame(); return shown(tt, failed) })
	})
}

// 设置的"语言服务器"页：一个服务器一块；开关、命令（回车才存）、找不到时的安装命令（能复制）、在跑的进程号和内存、
// 停止 / 重启；搜索框找得到。
// lspTestH 是语言服务器页测试的窗口高：收着的一页加上展开的两项刚好放下（再矮就要滚，点不到底下的）。
const lspTestH = 680

func TestLSPSettingsPage(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	alpha.Write("x.ts", "export const x = 1\n")
	sp := uiFakeLSP(t, lsptest.Config{}, langserver.Gopls) // typescript-language-server 不在 PATH 里
	keepMem, keepCopy := app.System.LSPSampleMem, app.System.CopyText
	app.System.LSPSampleMem = func(pgids []int) map[int]app.LSPMem {
		out := map[int]app.LSPMem{}
		for _, p := range pgids {
			out[p] = app.LSPMem{Procs: 2, RSS: 150 << 20}
		}
		return out
	}
	copied := ""
	app.System.CopyText = func(s string) { copied = s }
	t.Cleanup(func() { app.System.LSPSampleMem, app.System.CopyText = keepMem, keepCopy })
	app.System.ForgetLSPMem()
	t.Cleanup(app.System.ForgetLSPMem)

	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	st := wui.NewTester(SettingsView(a), 860, lspTestH) // 收着的六行（含 ruff）、自定义那块、空闲时长，加上展开的 gopls、TypeScript 两项，一屏放下
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, lspPageName)
	until := func(what string, cond func() bool) {
		t.Helper()
		wait(what, func() bool { st.Frame(); return cond() })
	}
	for _, s := range []string{langserver.Gopls, langserver.TSServer, i18n.T(lspIdleLabel)} {
		if !st.HasText(s) {
			t.Fatalf("语言服务器页没有 %q：%q", s, st.Texts())
		}
	}
	if !st.HasText(i18n.T("关着")) {
		t.Errorf("默认关着：%q", st.Texts())
	}
	if st.HasText(lspDescs[langserver.Gopls]) || shown(st, i18n.Tf("%s 的命令", langserver.Gopls)) {
		t.Errorf("收着时就有说明、命令框：%q", st.Texts())
	}

	// 开关在行头上；点名字那一片展开
	mustClick(t, st, i18n.Tf("启用 %s", langserver.Gopls))
	if !a.LSP().LSPOn(langserver.Gopls) {
		t.Fatal("点开关没打开 gopls")
	}
	until("开着、还没起", func() bool { return st.HasText(i18n.T("等待文件")) })
	if settingsFormOf(a.W.Proc).lsp.open[langserver.Gopls] {
		t.Error("点开关不该展开")
	}
	mustClick(t, st, langserver.Gopls)
	if !st.HasText(lspDescs[langserver.Gopls]) || !shown(st, i18n.Tf("%s 的命令", langserver.Gopls)) || !shown(st, i18n.Tf("收起 %s", langserver.Gopls)) {
		t.Fatalf("点名字没展开：%q", st.Texts())
	}
	until("展开后的状态行", func() bool {
		return st.HasText(i18n.Tf("开着，还没启动：标签里显示 %s 文件时才启动", "Go"))
	})

	// 打开 Go 文件：在跑，进程号、内存（整个进程组）、文件夹数
	ra := a.RepoFor(alpha.Root)
	d := a.Ed().OpenFile(ra, "a.go", true)
	wait("读好 a.go", func() bool { tt.Frame(); return uitest.Ready(d) })
	until("在跑", func() bool {
		tt.Frame()
		return st.HasText(i18n.T("运行中")) && st.HasText(i18n.Tf("%s（%d 个进程）", "150.0 MB", 2)) && st.HasText(i18n.Tn("%d 个文件夹", 1))
	})
	if s := sp.Live(); len(s) != 1 || !st.HasText(i18n.Tf("进程 %d", s[0].Pid())) {
		t.Errorf("进程号：%q", st.Texts())
	}

	// TypeScript 打开但找不到命令：行头写没找到；展开后状态行说没找到，下面是安装命令和"复制"
	mustClick(t, st, i18n.Tf("启用 %s", langserver.TSServer))
	mustClick(t, st, i18n.Tf("展开 %s", langserver.TSServer))
	x := a.Ed().OpenFile(ra, "x.ts", true)
	wait("读好 x.ts", func() bool { tt.Frame(); return uitest.Ready(x) })
	install := "npm install -g typescript-language-server typescript@6"
	until("未找到", func() bool { tt.Frame(); return st.HasText(install) })
	if !st.HasText(i18n.Tf("没找到 %s，装好后按“重启”：", langserver.TSServer)) || !st.HasText(i18n.T("未找到")) {
		t.Errorf("找不到时的状态行：%q", st.Texts())
	}
	mustClick(t, st, i18n.Tf("复制 %s 的安装命令", langserver.TSServer))
	if copied != install {
		t.Errorf("复制了 %q", copied)
	}

	// 命令：打字时不存，回车才存
	mustClick(t, st, i18n.Tf("%s 的命令", langserver.Gopls))
	st.Type("gopls -rpc.trace")
	st.Frame()
	if c := uitest.Settings(a).LangServers[langserver.Gopls].Cmd; c != "" {
		t.Fatalf("打字中间就存了命令 %q", c)
	}
	st.Key(0, wui.KeyEnter)
	st.Frame()
	if c := uitest.Settings(a).LangServers[langserver.Gopls]; c.Cmd != "gopls -rpc.trace" || !c.On {
		t.Fatalf("回车后的设置 %+v", c)
	}
	a.Ed().OpenFile(ra, "a.go", true) // 看得见的标签按新命令重新登记
	tt.Frame()
	until("按新命令起", func() bool {
		tt.Frame()
		for _, s := range sp.Live() {
			if filepath.Base(s.Cmd.Path) == langserver.Gopls && slices.Equal(s.Cmd.Args, []string{"-rpc.trace"}) {
				return true
			}
		}
		return false
	})

	// 停止 / 重启
	mustClick(t, st, i18n.Tf("停止 %s", langserver.Gopls))
	until("停了", func() bool { return st.HasText(i18n.T("已停止；按“重启”再起")) })
	mustClick(t, st, i18n.Tf("重启 %s", langserver.Gopls))
	until("又在跑", func() bool { tt.Frame(); return st.HasText(i18n.T("运行中")) })

	// 空闲时长（先收起 TypeScript：它的说明长，展开着会把这一项挤出窗口）
	mustClick(t, st, i18n.Tf("收起 %s", langserver.TSServer))
	mustClick(t, st, i18n.Tf("%s 加大", i18n.T(lspIdleLabel)))
	if n := uitest.Settings(a).LSPIdle; n != 11 {
		t.Errorf("默认 10 分钟加一档是 %d", n)
	}

	// 搜索：服务器名、页名都找得到
	mustClick(t, st, i18n.T("搜索设置"))
	st.Type("gopls")
	st.Frame()
	if !st.HasText(i18n.T("搜索结果")) || !shown(st, langserver.Gopls) || shown(st, langserver.TSServer) {
		t.Errorf("搜 gopls：%q", st.Texts())
	}
	st.Key(wui.Cmd, wui.KeyA)
	st.Type("language server")
	st.Frame()
	if !shown(st, langserver.Gopls) || !shown(st, langserver.TSServer) || !shown(st, i18n.T(lspIdleLabel)) {
		t.Errorf("按英文页名搜：%q", st.Texts())
	}
}

// ged 的编辑器里悬停：先给按名字找的，语言服务器的回复到了原地换掉；回复到之前提示关了就不再弹出来（回复进缓存，
// 下次悬停直接用）。
func TestLSPHoverReplace(t *testing.T) {
	uiFakeLSP(t, lsptest.Config{Mode: lsptest.Slow, Delay: 300 * time.Millisecond}, langserver.Gopls)
	a, tt, d, _, wait := openGedFile(t)
	lspOn(t, a, langserver.Gopls)
	ready := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("就绪", func() bool { tt.Frame(); return shown(tt, ready) })
	at := uitest.Buf(d).Offset(text.Pos{Line: 10, Col: len("\tfoo")}) // g 里调 foobar 的那处
	wait("符号索引", func() bool { tt.Frame(); return a.LSP().HoverAt(d, at) != nil })
	uitest.Select(d, at, at)
	tt.Frame()

	// 先关掉再等回复：不弹出来
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil || !strings.Contains(uitest.TipCode(d), "foobar() int") {
		t.Fatalf("先该是按名字找的声明：%+v", uitest.Tip(d))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	wait("回复进了缓存", func() bool { tt.Frame(); return a.LSP().LSPHover(d, at, nil) != nil })
	tt.Frame()
	if uitest.Tip(d) != nil {
		t.Fatalf("关掉以后回复到了又弹出来：%+v", uitest.Tip(d))
	}

	// 回复已经进了缓存：再悬停直接是服务器的
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil || uitest.TipCode(d) != "func foobar()" {
		t.Fatalf("缓存里的服务器提示：%+v", uitest.Tip(d))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()

	// 改了内容（缓存对不上了）：先按名字的，回复到了原地换掉（提示一直开着）
	uitest.Buf(d).Edit(text.Edit{Start: uitest.Buf(d).Len(), End: uitest.Buf(d).Len(), Text: "\n"})
	wait("交过去改动", func() bool { tt.Frame(); return a.LSP().HoverAt(d, at) != nil })
	uitest.Select(d, at, at)
	tt.Frame()
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil || !strings.Contains(uitest.TipCode(d), "foobar() int") {
		t.Fatalf("改了以后先该是按名字找的：%+v", uitest.Tip(d))
	}
	wait("换成服务器的", func() bool {
		tt.Frame()
		return uitest.Tip(d) != nil && uitest.TipCode(d) == "func foobar()"
	})
}

// 跳到仓库外的定义（服务器知道、客户端没开的文件，比如模块缓存）：只读打开，状态栏写"只读 · 不在工作区的仓库里"，
// 打不了字；在里面还能接着跳。
func TestLSPDefinitionOutsideRepos(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tOutside()\n}\n")
	ext := filepath.Join(t.TempDir(), "modcache", "ext", "outside.go")
	extSrc := "package ext\n\nfunc Outside() {\n\tdeeper()\n}\n\nfunc deeper() {}\n"
	os.MkdirAll(filepath.Dir(ext), 0o755)
	os.WriteFile(ext, []byte(extSrc), 0o644)
	sp := uiFakeLSP(t, lsptest.Config{UTF8: true}, langserver.Gopls)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	lspOn(t, a, langserver.Gopls)
	d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "main.go", true)
	ready := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("就绪", func() bool { tt.Frame(); return uitest.Buf(d) != nil && shown(tt, ready) && len(sp.Live()) == 1 })
	wait("main.go 交过去了", func() bool {
		tt.Frame()
		_, _, ok := sp.Live()[0].Text(lsp.FileURI(uitest.Abs(d)))
		return ok
	})
	sp.Live()[0].Index(lsp.FileURI(ext), extSrc)

	i := strings.Index(uitest.Text(d), "Outside()")
	a.LSP().GoToDefinition(d, i+2)
	wait("开仓库外的", func() bool {
		tt.Frame()
		c := a.Ed().CurrentDoc()
		return c != nil && uitest.Abs(c) == ext && uitest.Ready(c)
	})
	o := a.Ed().CurrentDoc()
	wait("跳到行", func() bool { tt.Frame(); return o.CaretPos().Line == 2 })
	if !uitest.Locked(o) || o.Editable() || !o.ReadOnly() {
		t.Fatalf("仓库外的定义应只读打开：locked=%v editable=%v ro=%v", uitest.Locked(o), o.Editable(), o.ReadOnly())
	}
	if !tt.HasText(i18n.T("只读 · 不在工作区的仓库里")) {
		t.Errorf("状态栏没写只读：%q", tt.Texts())
	}
	if !tt.HasText("outside.go") || !tt.HasText("只读打开") {
		t.Errorf("应提示只读打开：%q", tt.Texts())
	}
	// 打不了字
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	before := uitest.Text(o)
	tt.Type("zzz")
	tt.Frame()
	if uitest.Text(o) != before || o.Modified() {
		t.Error("只读打开的仓库外文件被改了")
	}
	// 在里面接着跳：仓库外的文件也交给了服务器（这次是客户端打开的）
	wait("仓库外的也交过去了", func() bool {
		tt.Frame()
		_, _, ok := sp.Live()[0].Text(lsp.FileURI(ext))
		return ok
	})
	j := strings.Index(uitest.Text(o), "deeper()")
	a.LSP().GoToDefinition(o, j+1)
	wait("接着跳", func() bool { tt.Frame(); return a.Ed().CurrentDoc() == o && o.CaretPos().Line == 6 })
}

// 命令框里打了字没按回车：翻到别的页、关掉设置窗口时也存下来（和失焦一样），不悄悄丢掉。
func TestLSPCommandDraftKept(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _, _ := newUI(t, ws, termState(t, false))
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	cmd := func() string { return uitest.Settings(a).LangServers[langserver.Gopls].Cmd }
	st := wui.NewTester(SettingsView(a), 860, lspTestH)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, lspPageName)
	mustClick(t, st, i18n.Tf("展开 %s", langserver.Gopls))
	field := i18n.Tf("%s 的命令", langserver.Gopls)
	mustClick(t, st, field)
	st.Type("gopls -v")
	st.Frame()
	if c := cmd(); c != "" {
		t.Fatalf("打字中间就存了命令 %q", c)
	}
	// 别处要翻到别的页（框没失焦）：框不再画，替它存
	a.W.Proc.WantSettingsPage("外观")
	st.Frame()
	st.Frame()
	if c := cmd(); c != "gopls -v" {
		t.Fatalf("翻页后命令是 %q", c)
	}
	// 翻回来接着打，没回车就关掉设置窗口
	mustClick(t, st, lspPageName)
	if !shown(st, field) {
		t.Fatalf("翻回来 gopls 该还展开着：%q", st.Texts())
	}
	mustClick(t, st, field)
	st.Key(wui.Cmd, wui.KeyA)
	st.Type("gopls -rpc.trace")
	st.Frame()
	if c := cmd(); c != "gopls -v" {
		t.Fatalf("打字中间就存了命令 %q", c)
	}
	SettingsClosed(a.W.Proc, a.LSP().LSPSetCommand)
	if c := cmd(); c != "gopls -rpc.trace" {
		t.Fatalf("关掉设置窗口后命令是 %q", c)
	}
}
