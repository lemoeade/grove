package ui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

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
	app.System.LSPSampleMem = func(pgids []int) map[int]langclient.LSPMem {
		out := map[int]langclient.LSPMem{}
		for _, p := range pgids {
			out[p] = langclient.LSPMem{Procs: 2, RSS: 150 << 20}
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
	st := newTester(t, SettingsView(a), 860, lspTestH) // 收着的六行（含 ruff）、自定义那块、空闲时长，加上展开的 gopls、TypeScript 两项，一屏放下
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
	if a.LSP().LSPOn(langserver.Gopls) || st.HasText(i18n.T("运行中")) {
		t.Errorf("默认关着：%q", st.Texts())
	}
	if st.HasText(lspDescs[langserver.Gopls]) || shows(st, i18n.Tf("%s 的命令", langserver.Gopls)) {
		t.Errorf("收着时就有说明、命令框：%q", st.Texts())
	}

	// 开关在行头上；点名字那一片展开
	mustClick(t, st, i18n.Tf("启用 %s", langserver.Gopls))
	if !a.LSP().LSPOn(langserver.Gopls) {
		t.Fatal("点开关没打开 gopls")
	}
	st.Frame()
	if settingsFormOf(a.W.Proc).lsp.open[langserver.Gopls] {
		t.Error("点开关不该展开")
	}
	mustClick(t, st, langserver.Gopls)
	if !st.HasText(lspDescs[langserver.Gopls]) || !shows(st, i18n.Tf("%s 的命令", langserver.Gopls)) || !shows(st, i18n.Tf("收起 %s", langserver.Gopls)) {
		t.Fatalf("点名字没展开：%q", st.Texts())
	}
	until("展开后的状态行", func() bool {
		return st.HasText(i18n.Tf("开着，还没启动：标签里显示 %s 文件时才启动", "Go"))
	})
	stop, again := i18n.Tf("停止 %s", langserver.Gopls), i18n.Tf("重启 %s", langserver.Gopls)
	if shows(st, stop) || shows(st, again) {
		t.Errorf("还没启动就有停止、重启：%q", st.Texts())
	}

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
	st.Focus(stop)
	st.Key(0, wui.KeySpace)
	until("停了", func() bool { return st.HasText(i18n.T("已停止；按“重启”再起")) })
	if shows(st, stop) || !st.Focused(again) {
		t.Errorf("停了以后没有停止，键盘在重启上：%q", st.Texts())
	}
	mustClick(t, st, again)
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
	if !shows(st, langserver.Gopls) || shows(st, langserver.TSServer) {
		t.Errorf("搜 gopls：%q", st.Texts())
	}
	st.Key(wui.Cmd, wui.KeyA)
	st.Type("language server")
	st.Frame()
	if !shows(st, langserver.Gopls) || !shows(st, langserver.TSServer) || !shows(st, i18n.T(lspIdleLabel)) {
		t.Errorf("按英文页名搜：%q", st.Texts())
	}
}

// 命令框里打了字没按回车：翻到别的页、关掉设置窗口时也存下来（和失焦一样），不悄悄丢掉。
func TestLSPCommandDraftKept(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _, _ := newUI(t, ws, termState(t, false))
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	cmd := func() string { return uitest.Settings(a).LangServers[langserver.Gopls].Cmd }
	st := newTester(t, SettingsView(a), 860, lspTestH)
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
	if !shows(st, field) {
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

// 语言服务器页：三个新的内置服务器各一行；添加自定义服务器（表收在按钮后面，填错了显示原因、什么都不存；加上后表收起，
// 新的一行就在按钮上面、不用滚），每个仓库的进程各一行，改命令保存、改成内置的名字被拒、还原、删除。
func TestLSPCustomSettingsPage(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("x.zz", "BAD\n")
	beta.Write("y.zz", "ok\n")
	sp := uiFakeLSP(t, lsptest.Config{}, "zzls")
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	st := newTester(t, SettingsView(a), 860, lspTestH)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, lspPageName)
	until := func(what string, cond func() bool) {
		t.Helper()
		wait(what, func() bool { tt.Frame(); st.Frame(); return cond() })
	}
	for _, s := range []string{langserver.Clangd, langserver.RustAnalyzer, langserver.TyServer, i18n.T(lspAddLabel), i18n.T(lspCustomTitle)} {
		if !shows(st, s) {
			t.Fatalf("语言服务器页没有 %q：%q", s, st.Texts())
		}
	}
	who := i18n.T("新服务器")
	if shows(st, i18n.Tf("%s的%s", who, i18n.T("名字"))) || st.HasText(i18n.T(lspTrust)) {
		t.Fatalf("添加表该收着：%q", st.Texts())
	}

	// 添加：点按钮打开表（有那句提醒）；没填扩展名被拒，原因写在按钮旁边，设置不动
	mustClick(t, st, i18n.T(lspAddLabel))
	if !st.HasText(i18n.T(lspTrust)) {
		t.Errorf("添加表里没有提醒：%q", st.Texts())
	}
	mustClick(t, st, i18n.Tf("%s的%s", who, i18n.T("名字")))
	st.Type("zz")
	mustClick(t, st, i18n.Tf("%s的%s", who, i18n.T("命令")))
	st.Type("zzls --stdio")
	mustClick(t, st, i18n.T("添加这个语言服务器"))
	if !st.HasText(langclient.LSPCustomErrorText(langserver.ErrCustomNoExt)) || uitest.Settings(a).LangServers != nil {
		t.Fatalf("没填扩展名：设置 %+v，%q", uitest.Settings(a).LangServers, st.Texts())
	}
	mustClick(t, st, i18n.Tf("%s的%s", who, i18n.T("扩展名")))
	st.Type(".ZZ")
	mustClick(t, st, i18n.T("添加这个语言服务器"))
	if e := uitest.Settings(a).LangServers["zz"]; !e.On || e.Cmd != "zzls --stdio" || len(e.Exts) != 1 || e.Exts[0] != ".zz" {
		t.Fatalf("添加后的设置 %+v", uitest.Settings(a).LangServers)
	}
	if st.HasText(langclient.LSPCustomErrorText(langserver.ErrCustomNoExt)) || settingsFormOf(a.W.Proc).lsp.forms[""].name != "" {
		t.Error("添加成功后表应清空、原因去掉")
	}
	if settingsFormOf(a.W.Proc).lsp.adding || shows(st, i18n.Tf("%s的%s", who, i18n.T("名字"))) {
		t.Error("添加成功后表应收起")
	}
	// 新的一行在自定义服务器那块里、按钮上面，不用滚就看得见
	row, ok := st.Find(i18n.Tf("展开 %s", "zz"))
	btn, ok2 := st.Find(i18n.T(lspAddLabel))
	if !ok || !ok2 || row.Y >= btn.Y || row.Y+row.H > lspTestH {
		t.Fatalf("新加的 zz 那一行 %+v，添加按钮 %+v", row, btn)
	}
	if !st.HasText(".zz") {
		t.Errorf("zz 那一行没写扩展名：%q", st.Texts())
	}
	mustClick(t, st, i18n.Tf("展开 %s", "zz"))
	if !shows(st, i18n.Tf("保存 %s", "zz")) || !shows(st, i18n.Tf("移除 %s", "zz")) {
		t.Fatalf("zz 展开后没有保存、删除：%q", st.Texts())
	}

	// 打开两个仓库的 .zz：每个仓库一个进程，各一行
	for i, rel := range []string{"x.zz", "y.zz"} {
		d := a.Ed().OpenFile(uitest.Repos(a)[i], rel, true)
		wait("读好", func() bool { tt.Frame(); return uitest.Ready(d) })
	}
	until("两个进程", func() bool { return len(sp.Named("zzls")) == 2 })
	until("行头写两个进程", func() bool { return st.HasText(i18n.Tn("运行中 · %d 个进程", 2)) })
	until("每个进程一行", func() bool {
		ok := 0
		for _, s := range sp.Named("zzls") {
			name := uitest.RepoName(a.RepoFor(s.Root()))
			if st.HasText(i18n.Tf("进程 %d", s.Pid()) + " · " + name) {
				ok++
			}
		}
		return ok == 2
	})

	// 改命令、保存：旧进程停掉
	mustClick(t, st, i18n.Tf("%s的%s", "zz", i18n.T("命令")))
	st.Key(wui.Cmd, wui.KeyA)
	st.Type("zzls")
	st.Frame()
	if uitest.Settings(a).LangServers["zz"].Cmd != "zzls --stdio" {
		t.Fatal("没按保存就存了")
	}
	mustClick(t, st, i18n.Tf("保存 %s", "zz"))
	if c := uitest.Settings(a).LangServers["zz"].Cmd; c != "zzls" {
		t.Fatalf("保存后命令 %q", c)
	}

	// 改成内置的名字：被拒，原因写着，设置不动；还原
	mustClick(t, st, i18n.Tf("%s的%s", "zz", i18n.T("名字")))
	st.Key(wui.Cmd, wui.KeyA)
	st.Type(langserver.Gopls)
	mustClick(t, st, i18n.Tf("保存 %s", "zz"))
	if !st.HasText(langserver.Gopls) || !st.HasText(langclient.LSPCustomErrorText(&langserver.CustomError{Err: langserver.ErrCustomNameBuiltin, Value: langserver.Gopls})) {
		t.Errorf("改成内置的名字：%q", st.Texts())
	}
	if _, ok := uitest.Settings(a).LangServers["zz"]; !ok {
		t.Fatal("被拒的改名也存了")
	}
	mustClick(t, st, i18n.Tf("还原 %s 的修改", "zz"))
	if settingsFormOf(a.W.Proc).lsp.forms["zz"].name != "zz" {
		t.Fatalf("还原后名字 %q", settingsFormOf(a.W.Proc).lsp.forms["zz"].name)
	}

	// 删除：进程停掉、那一块没了
	mustClick(t, st, i18n.Tf("移除 %s", "zz"))
	if uitest.Settings(a).LangServers != nil {
		t.Fatalf("删掉后设置 %+v", uitest.Settings(a).LangServers)
	}
	until("进程停掉", func() bool { return len(sp.Live()) == 0 })
	if shows(st, i18n.Tf("移除 %s", "zz")) {
		t.Error("删掉后那一块还在")
	}
}
