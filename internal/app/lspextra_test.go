package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 一个文件交给几个语言服务器（一个主服务器加附加的：ty + ruff）的测试。都是假服务器（进程内）、三个临时仓库。

const extraSrc = "x = 1\ny = 2  # BAD\n"

// extraApp 建三个仓库（各有一个 a.py，alpha 还有 main.go）、开着 ls 这几个语言服务器的窗口；tweak 不为空时先改一遍
// 每个内置 Spec（给 ruff 加白名单命令之类）。假服务器认 ty、ruff、gopls、pyls-fake 这几个命令。
func extraApp(t *testing.T, cfg lsptest.Config, ls map[string]workspace.LangServer, tweak func(*lsp.Spec)) (*App, func(string, func() bool), *lsptest.Spawner, *lsptest.Clock) {
	t.Helper()
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	for _, r := range []*testutil.Repo{alpha, beta, gamma} {
		r.Write("a.py", extraSrc)
	}
	alpha.Write("main.go", "package main\n")
	cfg.UTF8 = true
	sp, clock := useFakeLSP(t, cfg, false, langserver.TyServer, langserver.Ruff, langserver.Gopls, "pyls-fake")
	if tweak != nil {
		old := System.LSPSpecs
		System.LSPSpecs = func() []lsp.Spec {
			ss := lsp.Specs()
			for i := range ss {
				tweak(&ss[i])
			}
			return ss
		}
		t.Cleanup(func() { System.LSPSpecs = old })
	}
	a, wait := lspTestApp(t, ws)
	a.W.Shared.Settings.LangServers = ls
	return a, wait, sp, clock
}

// lsOn 是只开着这几个内置服务器的设置。
func lsOn(names ...string) map[string]workspace.LangServer {
	m := map[string]workspace.LangServer{}
	for _, n := range names {
		m[n] = workspace.LangServer{On: true}
	}
	return m
}

// fakeCmd 是服务器名对应的假命令（自定义的 pyls 用 pyls-fake）。
func fakeCmd(name string) string {
	if name == "pyls" {
		return "pyls-fake"
	}
	return name
}

// fakeOpen 说明名为 name 的服务器（假的）开着 abs。
func fakeOpen(sp *lsptest.Spawner, name, abs string) bool {
	for _, s := range sp.Named(fakeCmd(name)) {
		if slices.Contains(s.Open(), lsp.FileURI(abs)) {
			return true
		}
	}
	return false
}

// fakeText 是名为 name 的服务器（假的）收到的 abs 的文本。
func fakeText(sp *lsptest.Spawner, name, abs string) string {
	for _, s := range sp.Named(fakeCmd(name)) {
		if text, _, ok := s.Text(lsp.FileURI(abs)); ok {
			return text
		}
	}
	return ""
}

// regNames 是 d 登记的服务器名，主服务器在前。
func regNames(a *App, d *docs.Doc) []string {
	reg := a.Ws.lsps.docs[d.Buf]
	if reg == nil {
		return nil
	}
	var out []string
	for _, s := range reg.servers() {
		out = append(out, s.Name())
	}
	return out
}

// allReady 等 d 交给了 want 这几个服务器（按这个顺序）、都就绪了、假服务器都开着它。
func allReady(t *testing.T, a *App, wait func(string, func() bool), sp *lsptest.Spawner, d *docs.Doc, want ...string) {
	t.Helper()
	wait(d.Rel+" 交给 "+strings.Join(want, ", "), func() bool {
		a.LSP().SyncLSP(d)
		reg := a.Ws.lsps.docs[d.Buf]
		if reg == nil || !slices.Equal(regNames(a, d), want) {
			return false
		}
		for _, s := range reg.servers() {
			if s.State() != lsp.Ready {
				return false
			}
		}
		for _, n := range want {
			if !fakeOpen(sp, n, d.Abs) {
				return false
			}
		}
		return true
	})
}

// initOpts 是假服务器 s 收到的 initializationOptions（JSON）。
func initOpts(s *lsptest.Server) string {
	b, _ := json.Marshal(s.Init().InitializationOptions)
	return string(b)
}

// 三个仓库的 a.py 都交给 ty 和 ruff（各一个进程，三个仓库共用）：打开、改、存、关两个都收到；诊断各报各的，问题列表里
// 都在、写着各自的服务器名，编辑器里两条都标。
func TestLSPExtraSync(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff), nil)
	var ds []*docs.Doc
	for _, r := range a.Ws.Repos {
		d := openSynced(t, a, wait, r, "a.py")
		allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
		ds = append(ds, d)
	}
	if ty, ruff := len(sp.Named(langserver.TyServer)), len(sp.Named(langserver.Ruff)); ty != 1 || ruff != 1 {
		t.Fatalf("ty %d 个、ruff %d 个进程（都该三个仓库共用一个）", ty, ruff)
	}
	tySrv, ruffSrv := sp.Named(langserver.TyServer)[0], sp.Named(langserver.Ruff)[0]
	if len(ruffSrv.Folders()) != 3 || len(tySrv.Folders()) != 3 {
		t.Errorf("folder：ty %v，ruff %v", tySrv.Folders(), ruffSrv.Folders())
	}
	if u := lsp.FileURI(ds[0].Abs); tySrv.LanguageID(u) != "python" || ruffSrv.LanguageID(u) != "python" {
		t.Errorf("languageId：%q %q", tySrv.LanguageID(u), ruffSrv.LanguageID(u))
	}
	if reg := a.Ws.lsps.docs[ds[0].Buf]; reg.name != langserver.TyServer || len(reg.extras) != 1 || reg.extras[0].spec.Name != langserver.Ruff {
		t.Fatalf("登记：主 %q，附加 %+v", reg.name, reg.extras)
	}

	wait("两个服务器各报三条", func() bool {
		return len(probsFrom(a, langserver.TyServer)) == 3 && len(probsFrom(a, langserver.Ruff)) == 3
	})
	if list, _, _ := a.Probs().ProblemList(); len(list) != 6 {
		t.Fatalf("问题列表该有 6 条（两个服务器的不互相去重）：%+v", list)
	}
	d := ds[0]
	a.Probs().SyncProblems(d)
	if n := len(d.Diagnostics()); n != 2 {
		t.Errorf("编辑器里该标两条：%d", n)
	}

	// 改：两个都收到
	i := strings.Index(d.Buf.String(), "BAD")
	d.Buf.Edit(text.Edit{Start: i, End: i + 3, Text: "ok"})
	a.LSP().SyncLSP(d)
	want := strings.Replace(extraSrc, "BAD", "ok", 1)
	wait("两个都收到改动", func() bool {
		return fakeText(sp, langserver.TyServer, d.Abs) == want && fakeText(sp, langserver.Ruff, d.Abs) == want
	})
	wait("这个文件的问题两边都清掉", func() bool {
		return len(probsFrom(a, langserver.TyServer)) == 2 && len(probsFrom(a, langserver.Ruff)) == 2
	})

	// 存：两个都收到 didSave
	nt, nr := tySrv.Count(lsp.MethodDidSave), ruffSrv.Count(lsp.MethodDidSave)
	a.Ed().Save(d)
	wait("两个都收到 didSave", func() bool {
		return !d.Modified() && tySrv.Count(lsp.MethodDidSave) == nt+1 && ruffSrv.Count(lsp.MethodDidSave) == nr+1
	})

	// 关标签：两个都 didClose，别的仓库的照旧开着
	a.Ed().RemoveDoc(d)
	wait("两个都关掉", func() bool { return !fakeOpen(sp, langserver.TyServer, d.Abs) && !fakeOpen(sp, langserver.Ruff, d.Abs) })
	for _, o := range ds[1:] {
		if !fakeOpen(sp, langserver.TyServer, o.Abs) || !fakeOpen(sp, langserver.Ruff, o.Abs) {
			t.Errorf("%s 不该关", o.Abs)
		}
	}
	if len(sp.Named(langserver.TyServer)) != 1 || len(sp.Named(langserver.Ruff)) != 1 || len(sp.Servers()) != 2 {
		t.Errorf("不该重起：%d 个起过", len(sp.Servers()))
	}
}

// 问题按服务器分开清：关掉 ruff 只清它的（ty 的进程、登记、问题都不动），再开时开着的文件交给新的 ruff；
// ty 崩了只清 ty 的，ruff 照常收改动、报问题，状态栏两个各是各的状态。
func TestLSPExtraDiagnosticsIndependent(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff), nil)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	wait("各一条", func() bool {
		return len(probsFrom(a, langserver.TyServer)) == 1 && len(probsFrom(a, langserver.Ruff)) == 1
	})
	tySrv := sp.Named(langserver.TyServer)[0]

	a.LSP().LSPToggle(langserver.Ruff)
	a.LSP().SyncLSP(d)
	if len(probsFrom(a, langserver.Ruff)) != 0 || len(probsFrom(a, langserver.TyServer)) != 1 {
		t.Fatalf("关 ruff：ruff %d 条、ty %d 条", len(probsFrom(a, langserver.Ruff)), len(probsFrom(a, langserver.TyServer)))
	}
	if got := regNames(a, d); !slices.Equal(got, []string{langserver.TyServer}) {
		t.Fatalf("关 ruff 后登记 %q", got)
	}
	wait("ruff 的进程停掉", func() bool { return len(sp.Named(langserver.Ruff)) == 0 })
	if sp.Named(langserver.TyServer)[0] != tySrv || tySrv.Count(lsp.MethodDidClose) != 0 {
		t.Fatal("关 ruff 不该碰 ty")
	}

	a.LSP().LSPToggle(langserver.Ruff)
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	wait("ruff 又报了", func() bool { return len(probsFrom(a, langserver.Ruff)) == 1 })
	if sp.Named(langserver.TyServer)[0] != tySrv || tySrv.Count(lsp.MethodDidOpen) != 1 {
		t.Fatalf("开 ruff 不该重开 ty：didOpen %d 次", tySrv.Count(lsp.MethodDidOpen))
	}

	tySrv.Crash()
	wait("ty 的清掉", func() bool { return len(probsFrom(a, langserver.TyServer)) == 0 })
	if len(probsFrom(a, langserver.Ruff)) != 1 {
		t.Fatalf("ty 崩了不该清 ruff 的：%+v", probsFrom(a, langserver.Ruff))
	}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "z = 0  # BAD\n"})
	a.LSP().SyncLSP(d)
	wait("ruff 照常", func() bool { return len(probsFrom(a, langserver.Ruff)) == 2 })
	st := a.LSP().LSPStatuses()
	if len(st) != 2 || st[0].Name != langserver.TyServer || st[0].State != lsp.Failed || st[1].Name != langserver.Ruff || st[1].State != lsp.Ready {
		t.Fatalf("状态栏：%+v", st)
	}
}

// 代码操作同时问 ty 和 ruff：合在一起列，ty 的在前，每项后面写服务器名；resolve、执行命令找它来自的那个；
// 等一个白名单命令时只接那个服务器的 applyEdit；慢的、出错的不挡别人，都出错才提示。
func TestLSPExtraCodeActions(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff), func(s *lsp.Spec) {
		if s.Name == langserver.Ruff {
			s.EditCommands = []string{lsptest.CmdApplyEdit}
		}
	})
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	wait("各一条", func() bool {
		return len(probsFrom(a, langserver.TyServer)) == 1 && len(probsFrom(a, langserver.Ruff)) == 1
	})
	tySrv, ruffSrv := sp.Named(langserver.TyServer)[0], sp.Named(langserver.Ruff)[0]
	ask := func(needle string, k int) {
		t.Helper()
		a.Palette().ClosePalette()
		a.LSP().SyncLSP(d)
		cursorAt(t, d, needle, k)
		a.LSP().CodeAction(d)
		wait("列代码操作", func() bool { return a.Ws.Palette.actions != nil })
		a.Palette().UpdatePalette()
	}
	rows := func() []string {
		var out []string
		for _, it := range a.Ws.Palette.Items {
			out = append(out, it.Text+" | "+it.Detail)
		}
		return out
	}
	index := func(title, srv string) int {
		return slices.IndexFunc(a.Ws.Palette.Items, func(it PaletteItem) bool {
			return it.Text == title && strings.HasSuffix(it.Detail, " · "+srv)
		})
	}

	ask("BAD", 1)
	want := []string{
		lsptest.TitleFixBad + " | 快速修复 · ty", lsptest.TitleUpper + " | 重构 · ty", lsptest.TitleInline + " | 重构 · ty",
		lsptest.TitleDisabled + " | " + lsptest.DisabledReason + " · ty",
		lsptest.TitleFixBad + " | 快速修复 · ruff", lsptest.TitleUpper + " | 重构 · ruff", lsptest.TitleInline + " | 重构 · ruff",
		lsptest.TitleExtract + " | 重构 · ruff", lsptest.TitleDisabled + " | " + lsptest.DisabledReason + " · ruff",
	}
	if got := rows(); !slices.Equal(got, want) {
		t.Fatalf("合在一起的列表：\n%q\n要\n%q", got, want)
	}
	if a.Ws.Palette.actions.name != "ty, ruff" {
		t.Errorf("面板标题的服务器：%q", a.Ws.Palette.actions.name)
	}
	for _, s := range []*lsptest.Server{tySrv, ruffSrv} {
		if ctx := s.CodeActionContexts(); len(ctx) != 1 || strings.Count(string(ctx[0]), "bad line") != 1 {
			t.Errorf("各自只带自己的诊断：%s", ctx)
		}
	}
	// ruff 的快速修复：直接改缓冲区
	a.Palette().AcceptPalette(index(lsptest.TitleFixBad, langserver.Ruff))
	if got := d.Buf.String(); got != strings.Replace(extraSrc, "BAD", "GOOD", 1) || !d.Buf.Undo() {
		t.Fatalf("ruff 的快速修复：%q", got)
	}

	// 要 resolve 的：找它来自的 ruff
	ask("BAD", 1)
	a.Palette().AcceptPalette(index(lsptest.TitleInline, langserver.Ruff))
	wait("resolve 完套上", func() bool { return strings.Contains(d.Buf.String(), "BAD_inlined") })
	if ruffSrv.Count(lsp.MethodCodeActionResolve) != 1 || tySrv.Count(lsp.MethodCodeActionResolve) != 0 {
		t.Fatalf("resolve：ruff %d 次、ty %d 次", ruffSrv.Count(lsp.MethodCodeActionResolve), tySrv.Count(lsp.MethodCodeActionResolve))
	}
	if !d.Buf.Undo() || d.Buf.String() != extraSrc {
		t.Fatal("一步撤销")
	}

	// 白名单命令（只有 ruff 的）：执行它、等它回复的时候只接 ruff 的 applyEdit，ty 主动发的拒绝
	ruffSrv.SetSlow(lsp.MethodExecuteCommand, time.Second)
	ask("x = 1", 0)
	i := index(lsptest.TitleExtract, langserver.Ruff)
	if i < 0 || index(lsptest.TitleExtract, langserver.TyServer) >= 0 {
		t.Fatalf("白名单是按服务器的：%q", rows())
	}
	a.Palette().AcceptPalette(i)
	if a.Ws.lsps.edit.cmdWait != 1 || a.Ws.lsps.edit.cmdBy[langserver.Ruff] != 1 || a.Ws.lsps.edit.cmdBy[langserver.TyServer] != 0 {
		t.Fatalf("等的命令：%d %v", a.Ws.lsps.edit.cmdWait, a.Ws.lsps.edit.cmdBy)
	}
	unsolicited(t, wait, tySrv, d.Abs)
	if d.Buf.String() != extraSrc {
		t.Fatalf("ty 主动发的改了缓冲区：%q", d.Buf.String())
	}
	wait("ruff 的 applyEdit 套上", func() bool { return len(ruffSrv.ApplyReplies()) == 1 })
	if r := string(ruffSrv.ApplyReplies()[0]); !strings.Contains(r, `"applied":true`) || !strings.HasPrefix(d.Buf.String(), "X = 1") {
		t.Fatalf("回复 %s，缓冲区 %q", r, d.Buf.String())
	}
	wait("命令回复了", func() bool { return a.Ws.lsps.edit.cmdWait == 0 && len(a.Ws.lsps.edit.cmdBy) == 0 })
	if !slices.Equal(ruffSrv.Executed(), []string{lsptest.CmdApplyEdit}) || len(tySrv.Executed()) != 0 {
		t.Fatalf("执行的命令：ruff %q、ty %q", ruffSrv.Executed(), tySrv.Executed())
	}
	unsolicited(t, wait, ruffSrv, d.Abs)
	d.Buf.Undo()
	ruffSrv.SetSlow(lsp.MethodExecuteCommand, 0)

	// ty 慢：先回来的 ruff 不等它太久，列表只有 ruff 的（这时不写服务器名）
	old := a.W.Proc.LSPActionGrace
	a.W.Proc.LSPActionGrace = 50 * time.Millisecond
	t.Cleanup(func() { a.W.Proc.LSPActionGrace = old })
	tySrv.SetSlow(lsp.MethodCodeAction, 3*time.Second)
	start := time.Now()
	ask("BAD", 1)
	if got := rows(); len(got) != 5 || got[0] != lsptest.TitleFixBad+" | 快速修复" || time.Since(start) > 2*time.Second {
		t.Fatalf("ty 慢的时候（%v）：%q", time.Since(start), got)
	}
	tySrv.SetSlow(lsp.MethodCodeAction, 0)

	// ty 出错：照样列 ruff 的；都出错才提示，两个的原因都写上
	tySrv.SetFail(lsp.MethodCodeAction, true)
	ask("BAD", 1)
	if got := rows(); len(got) != 5 || !strings.HasPrefix(got[0], lsptest.TitleFixBad) {
		t.Fatalf("ty 出错的时候：%q", got)
	}
	ruffSrv.SetFail(lsp.MethodCodeAction, true)
	a.Palette().ClosePalette()
	a.Ws.Toast = ""
	a.LSP().CodeAction(d)
	wait("都出错的提示", func() bool { return a.Ws.Toast != "" })
	if !strings.HasPrefix(a.Ws.Toast, "代码操作失败：ty：") || !strings.Contains(a.Ws.Toast, "，ruff：") || a.Ws.Palette.Open {
		t.Fatalf("都出错：%q", a.Ws.Toast)
	}
}

// 格式化设成 "lsp"：用第一个支持格式化的（主服务器在前），都不支持才说不支持（两个名字都写）。
func TestLSPExtraFormat(t *testing.T) {
	without := lsptest.Config{UTF8: true, Without: []string{"documentFormattingProvider"}}
	a, wait, sp, _ := extraApp(t, without, lsOn(langserver.TyServer), nil)
	a.W.Shared.Settings.Formatters = map[string]string{"Python": FormatLSP}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "w = 0   \n"})
	run := func() {
		t.Helper()
		a.Ws.Toast = ""
		a.LSP().SyncLSP(d)
		a.LSP().Format(d)
		wait("格式化完", func() bool { return !FormatOf(d).Running })
	}
	allReady(t, a, wait, sp, d, langserver.TyServer)
	run()
	if a.Ws.Toast != "ty 不支持格式化" {
		t.Fatalf("只有 ty（不支持）：%q", a.Ws.Toast)
	}

	// 开 ruff（支持）：用它
	sp.SetConfig(lsptest.Config{UTF8: true})
	a.LSP().LSPToggle(langserver.Ruff)
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	run()
	tySrv, ruffSrv := sp.Named(langserver.TyServer)[0], sp.Named(langserver.Ruff)[0]
	if !strings.HasPrefix(d.Buf.String(), "w = 0\n") || ruffSrv.Count(lsp.MethodFormatting) != 1 || tySrv.Count(lsp.MethodFormatting) != 0 {
		t.Fatalf("该用 ruff 格式化：%q（提示 %q）", d.Buf.String(), a.Ws.Toast)
	}

	// 两个都不支持
	sp.SetConfig(without)
	a.LSP().LSPToggle(langserver.Ruff)
	a.LSP().SyncLSP(d)
	a.LSP().LSPToggle(langserver.Ruff)
	wait("新的 ruff", func() bool { a.LSP().SyncLSP(d); s := sp.Named(langserver.Ruff); return len(s) == 1 && s[0] != ruffSrv })
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	run()
	if a.Ws.Toast != "ty, ruff 不支持格式化" {
		t.Fatalf("都不支持：%q", a.Ws.Toast)
	}

	// 两个都支持：主服务器在前
	sp.SetConfig(lsptest.Config{UTF8: true})
	a.LSP().LSPToggle(langserver.TyServer)
	a.LSP().SyncLSP(d)
	a.LSP().LSPToggle(langserver.TyServer)
	wait("新的 ty、ruff", func() bool {
		a.LSP().SyncLSP(d)
		ty, ruff := sp.Named(langserver.TyServer), sp.Named(langserver.Ruff)
		return len(ty) == 1 && ty[0] != tySrv && len(ruff) == 1 && ruff[0] != ruffSrv
	})
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	run()
	if ty, ruff := sp.Named(langserver.TyServer)[0], sp.Named(langserver.Ruff)[0]; ty.Count(lsp.MethodFormatting) != 1 || ruff.Count(lsp.MethodFormatting) != 0 {
		t.Fatalf("都支持时该用 ty：ty %d 次、ruff %d 次（%q）", ty.Count(lsp.MethodFormatting), ruff.Count(lsp.MethodFormatting), a.Ws.Toast)
	}
}

// 开关 ruff（命令面板）：开着的文件都接上、都断开；ty 开着时 ruff 不报语法错误（initializationOptions），
// 关掉 ty 后 ruff 自己接着管（重起一个报语法错误的），代码操作照样能问，改名这些只问主服务器。
func TestLSPExtraToggle(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff), nil)
	var ds []*docs.Doc
	for _, r := range a.Ws.Repos {
		ds = append(ds, openSynced(t, a, wait, r, "a.py"))
	}
	for _, d := range ds {
		allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	}
	if !Find("lsp.toggle.ruff").Checked(a) {
		t.Fatal("ruff 开着")
	}
	ruffSrv := sp.Named(langserver.Ruff)[0]
	if o := initOpts(ruffSrv); o != `{"settings":{"showSyntaxErrors":false}}` {
		t.Fatalf("ty 开着时 ruff 的 initializationOptions：%s", o)
	}

	a.Exec("lsp.toggle.ruff")
	if Find("lsp.toggle.ruff").Checked(a) {
		t.Fatal("命令面板关掉 ruff")
	}
	for _, d := range ds {
		a.LSP().SyncLSP(d)
		if got := regNames(a, d); !slices.Equal(got, []string{langserver.TyServer}) {
			t.Fatalf("%s 关 ruff 后登记 %q", d.Abs, got)
		}
		if !fakeOpen(sp, langserver.TyServer, d.Abs) {
			t.Fatalf("%s ty 不该关", d.Abs)
		}
	}
	wait("ruff 停掉", func() bool { return len(sp.Named(langserver.Ruff)) == 0 })

	a.Exec("lsp.toggle.ruff")
	for _, d := range ds {
		allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	}

	// 关掉 ty：只剩 ruff，它重起（报语法错误了）
	a.LSP().LSPToggle(langserver.TyServer)
	for _, d := range ds {
		allReady(t, a, wait, sp, d, langserver.Ruff)
	}
	if len(sp.Named(langserver.TyServer)) != 0 || len(sp.Named(langserver.Ruff)) != 1 {
		t.Fatalf("ty %d、ruff %d", len(sp.Named(langserver.TyServer)), len(sp.Named(langserver.Ruff)))
	}
	if o := initOpts(sp.Named(langserver.Ruff)[0]); o != "null" {
		t.Fatalf("没有 ty 时 ruff 该报语法错误：%s", o)
	}
	wait("只有 ruff 的问题", func() bool {
		return len(probsFrom(a, langserver.Ruff)) == 3 && len(probsFrom(a, langserver.TyServer)) == 0
	})
	d := ds[0]
	a.Ed().OpenFile(a.Ws.Repos[0], "a.py", true)
	if st := a.LSP().LSPStatuses(); len(st) != 1 || st[0].Name != langserver.Ruff {
		t.Fatalf("状态栏：%+v", st)
	}
	if !a.LSP().HasLSP(d) || a.LSP().CodeActionWhy(d) != "" {
		t.Fatalf("只有 ruff 也能问代码操作：%q", a.LSP().CodeActionWhy(d))
	}
	if why := a.LSP().RenameSymbolWhy(d); why != "ruff 不支持重命名" {
		t.Fatalf("改名只问主服务器：%q", why)
	}
	ask := func() {
		a.Palette().ClosePalette()
		cursorAt(t, d, "BAD", 1)
		a.LSP().CodeAction(d)
		wait("列代码操作", func() bool { return a.Ws.Palette.actions != nil })
		a.Palette().UpdatePalette()
	}
	ask()
	if len(a.Ws.Palette.Items) == 0 || a.Ws.Palette.Items[0].Text != lsptest.TitleFixBad || a.Ws.Palette.Items[0].Detail != "快速修复" {
		t.Fatalf("只有 ruff 时的列表：%+v", a.Ws.Palette.Items)
	}
}

// 管 .py 的自定义服务器是主服务器时 ruff 照样跟着（报语法错误：主服务器不是 ty）；ty 不起；去掉自定义的回到 ty + ruff。
func TestLSPExtraCustomPrimary(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff), nil)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "pyls", Command: "pyls-fake", Exts: []string{".py"}}, true); err != nil {
		t.Fatal(err)
	}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	allReady(t, a, wait, sp, d, "pyls", langserver.Ruff)
	if len(sp.Named(langserver.TyServer)) != 0 {
		t.Fatal("自定义的管 .py 时 ty 不该起")
	}
	if o := initOpts(sp.Named(langserver.Ruff)[0]); o != "null" {
		t.Fatalf("主服务器不是 ty 时 ruff 该报语法错误：%s", o)
	}
	wait("各报一条", func() bool { return len(probsFrom(a, "pyls")) == 1 && len(probsFrom(a, langserver.Ruff)) == 1 })
	if st := a.LSP().LSPStatuses(); len(st) != 2 || st[0].Name != "pyls" || st[1].Name != langserver.Ruff {
		t.Fatalf("状态栏：%+v", st)
	}

	if err := a.LSP().LSPRemoveCustom("pyls"); err != nil {
		t.Fatal(err)
	}
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	wait("pyls 停掉", func() bool { return len(sp.Named("pyls-fake")) == 0 })
	if o := initOpts(sp.Named(langserver.Ruff)[0]); o != `{"settings":{"showSyntaxErrors":false}}` {
		t.Fatalf("回到 ty 时 ruff 不报语法错误：%s", o)
	}
}

// ruff server 接上的文件不再跑内置默认的 Python 检查命令（ruff check），之前它报的这个文件的问题丢掉；
// 设置里自己填了检查命令的照跑；ruff 失败了、没接上时回到默认的。
func TestLSPExtraLintSkip(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff), nil)
	s := &a.W.Shared.Settings
	s.Shell, s.LintOnSave = "/bin/sh", true
	root := a.Ws.Repos[0].Root
	a.Probs().SetLint(root, "Python", []problems.Problem{
		{Root: root, Rel: "a.py", Line: 1, Col: 1, Msg: "F401 stale", Source: "ruff"},
		{Root: root, Rel: "other.py", Line: 1, Col: 1, Msg: "F401 other", Source: "ruff"},
	})
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	if ps := a.Probs().LintSet(root, "Python"); len(ps) != 1 || ps[0].Rel != "other.py" {
		t.Fatalf("接上 ruff server 后 a.py 旧的命令行问题该丢掉、别的文件的留着：%+v", ps)
	}

	a.Probs().Lint(d)
	if a.Ws.Toast != "ruff 语言服务器已经在检查这个文件（设置里另填检查命令才会再跑命令行的）" || len(a.Probs().LintRunning()) != 0 {
		t.Fatalf("手动检查：%q，%d 个在跑", a.Ws.Toast, len(a.Probs().LintRunning()))
	}
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\n"})
	a.Ed().Save(d)
	wait("存好", func() bool { return !d.Modified() })
	if len(a.Probs().LintRunning()) != 0 {
		t.Fatal("保存时不该跑默认的检查")
	}

	// 自己填的检查命令照跑
	s.Linters = map[string]string{"Python": "printf 'a.py:1:1: boom\\n'; exit 1"}
	a.Probs().Lint(d)
	if len(a.Probs().LintRunning()) == 0 {
		t.Fatal("自己填的检查命令该跑")
	}
	wait("检查完", func() bool { return len(a.Probs().LintRunning()) == 0 })
	if ps := probsFrom(a, "printf"); len(ps) != 1 || ps[0].Msg != "boom" {
		t.Fatalf("自己填的命令报的：%+v", ps)
	}
	s.Linters = nil

	// ruff 崩了：回到默认的命令（这里不真跑）
	if a.Probs().LintByLSP(d, "Python") != langserver.Ruff {
		t.Fatal("接着时交给 ruff")
	}
	sp.Named(langserver.Ruff)[0].Crash()
	wait("ruff 失败", func() bool { return a.Probs().LintByLSP(d, "Python") == "" })
	// 关掉 ruff：也是
	a.LSP().LSPToggle(langserver.Ruff)
	a.LSP().SyncLSP(d)
	if a.Probs().LintByLSP(d, "Python") != "" {
		t.Fatal("关掉 ruff 后回到默认的")
	}
}

// 空闲停止还是按服务器算：别的仓库还开着 .py 时 ty、ruff 都不停；都关了两个都停，gopls（还开着 main.go）不停；
// 再打开时两个都重起、接上。
func TestLSPExtraIdle(t *testing.T) {
	a, wait, sp, clock := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff, langserver.Gopls), nil)
	da := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	db := openSynced(t, a, wait, a.Ws.Repos[1], "a.py")
	dg := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	allReady(t, a, wait, sp, da, langserver.TyServer, langserver.Ruff)
	allReady(t, a, wait, sp, db, langserver.TyServer, langserver.Ruff)
	allReady(t, a, wait, sp, dg, langserver.Gopls)

	a.Ed().RemoveDoc(da)
	wait("a 关掉", func() bool {
		return !fakeOpen(sp, langserver.TyServer, da.Abs) && !fakeOpen(sp, langserver.Ruff, da.Abs)
	})
	clock.Advance(2 * time.Hour)
	pause(wait, 50*time.Millisecond)
	if len(sp.Named(langserver.TyServer)) != 1 || len(sp.Named(langserver.Ruff)) != 1 {
		t.Fatal("还有 .py 开着，不该停")
	}

	a.Ed().RemoveDoc(db)
	wait("b 关掉", func() bool {
		return !fakeOpen(sp, langserver.TyServer, db.Abs) && !fakeOpen(sp, langserver.Ruff, db.Abs)
	})
	clock.Advance(2 * time.Hour)
	wait("ty、ruff 都空闲停掉", func() bool { return len(sp.Named(langserver.TyServer)) == 0 && len(sp.Named(langserver.Ruff)) == 0 })
	if len(sp.Named(langserver.Gopls)) != 1 {
		t.Fatal("gopls 还有文件开着，不该停")
	}

	da = openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	allReady(t, a, wait, sp, da, langserver.TyServer, langserver.Ruff)
}

// 状态栏那一项的重启、停止作用在当前文件的所有服务器上；只给一个名字时只动那一个。
func TestLSPExtraRestartStop(t *testing.T) {
	a, wait, sp, _ := extraApp(t, lsptest.Config{}, lsOn(langserver.TyServer, langserver.Ruff, langserver.Gopls), nil)
	dg := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	allReady(t, a, wait, sp, dg, langserver.Gopls)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.py")
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)
	var names []string
	for _, in := range a.LSP().LSPStatuses() {
		names = append(names, in.Name)
	}
	if !slices.Equal(names, []string{langserver.TyServer, langserver.Ruff}) {
		t.Fatalf("状态栏的服务器：%q", names)
	}

	a.LSP().LSPStop(names...)
	wait("两个都停", func() bool { return len(sp.Named(langserver.TyServer)) == 0 && len(sp.Named(langserver.Ruff)) == 0 })
	for _, in := range a.LSP().LSPStatuses() {
		if in.State != lsp.Stopped {
			t.Errorf("%s：%v", in.Name, in.State)
		}
	}
	if len(sp.Named(langserver.Gopls)) != 1 {
		t.Fatal("gopls 不该停")
	}
	a.LSP().LSPRestart(names...)
	if a.Ws.Toast != "正在重启 ty, ruff…" {
		t.Errorf("提示 %q", a.Ws.Toast)
	}
	allReady(t, a, wait, sp, d, langserver.TyServer, langserver.Ruff)

	ty := sp.Named(langserver.TyServer)[0]
	a.LSP().LSPStop(langserver.Ruff)
	wait("只停 ruff", func() bool { return len(sp.Named(langserver.Ruff)) == 0 })
	if s := sp.Named(langserver.TyServer); len(s) != 1 || s[0] != ty {
		t.Fatal("ty 不该动")
	}
	// 用户停了的 ruff 到 Restart 前不会再起：默认的检查命令接着管 Python
	if by := a.Probs().LintByLSP(d, "Python"); by != "" {
		t.Errorf("停了 ruff 后检查还交给 %q", by)
	}
}
