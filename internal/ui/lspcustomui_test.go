package ui

import (
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// hasSub 是 tt 上有一段字含着 s。
func hasSub(tt *wui.Tester, s string) bool {
	for _, x := range tt.Texts() {
		if strings.Contains(x, s) {
			return true
		}
	}
	return false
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
	st := wui.NewTester(SettingsView(a), 860, lspTestH)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, lspPageName)
	until := func(what string, cond func() bool) {
		t.Helper()
		wait(what, func() bool { tt.Frame(); st.Frame(); return cond() })
	}
	for _, s := range []string{langserver.Clangd, langserver.RustAnalyzer, langserver.TyServer, i18n.T(lspAddLabel), i18n.T(lspCustomTitle)} {
		if !shown(st, s) {
			t.Fatalf("语言服务器页没有 %q：%q", s, st.Texts())
		}
	}
	who := i18n.T("新服务器")
	if shown(st, i18n.Tf("%s的%s", who, i18n.T("名字"))) || st.HasText(i18n.T(lspTrust)) {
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
	if !st.HasText(app.LSPCustomErrorText(langserver.ErrCustomNoExt)) || uitest.Settings(a).LangServers != nil {
		t.Fatalf("没填扩展名：设置 %+v，%q", uitest.Settings(a).LangServers, st.Texts())
	}
	mustClick(t, st, i18n.Tf("%s的%s", who, i18n.T("扩展名")))
	st.Type(".ZZ")
	mustClick(t, st, i18n.T("添加这个语言服务器"))
	if e := uitest.Settings(a).LangServers["zz"]; !e.On || e.Cmd != "zzls --stdio" || len(e.Exts) != 1 || e.Exts[0] != ".zz" {
		t.Fatalf("添加后的设置 %+v", uitest.Settings(a).LangServers)
	}
	if st.HasText(app.LSPCustomErrorText(langserver.ErrCustomNoExt)) || settingsFormOf(a.W.Proc).lsp.forms[""].name != "" {
		t.Error("添加成功后表应清空、原因去掉")
	}
	if settingsFormOf(a.W.Proc).lsp.adding || shown(st, i18n.Tf("%s的%s", who, i18n.T("名字"))) {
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
	if !shown(st, i18n.Tf("保存 %s", "zz")) || !shown(st, i18n.Tf("移除 %s", "zz")) {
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
			if hasSub(st, i18n.Tf("进程 %d", s.Pid())+" · "+name) {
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
	if !hasSub(st, langserver.Gopls) || !st.HasText(app.LSPCustomErrorText(&langserver.CustomError{Err: langserver.ErrCustomNameBuiltin, Value: langserver.Gopls})) {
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
	if shown(st, i18n.Tf("移除 %s", "zz")) {
		t.Error("删掉后那一块还在")
	}
}
