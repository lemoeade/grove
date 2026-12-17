package app

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// probsFrom 是服务器 name 报的问题。
func probsFrom(a *App, name string) []problems.Problem {
	list, _, _ := a.Probs().ProblemList()
	var out []problems.Problem
	for _, q := range list {
		if q.Source == name {
			out = append(out, q)
		}
	}
	return out
}

// serverInfo 是 LSPServers 里名为 name 的那个。
func serverInfo(a *App, name string) (LSPServerInfo, bool) {
	a.LSP().lspHub().dirty = true
	for _, in := range a.LSP().LSPServers() {
		if in.Name == name {
			return in, true
		}
	}
	return LSPServerInfo{}, false
}

// lspStatus 是管当前标签的主语言服务器（LSPStatuses 的第一个），没有时 ok 为 false。
func lspStatus(a *App) (in LSPServerInfo, ok bool) {
	if all := a.LSP().LSPStatuses(); len(all) > 0 {
		return all[0], true
	}
	return LSPServerInfo{}, false
}

// resetLSPOrphans 让下一个 lspOrphans 再清一次。
func resetLSPOrphans(p *Process) {
	p.shared.orphan.once = sync.Once{}
	p.shared.orphan.done = nil
}

// lspTestApp 是用假服务器的窗口，测试完关掉、停掉所有服务器。
func lspTestApp(t *testing.T, ws string) (*App, func(string, func() bool)) {
	t.Helper()
	a, wait := newTestApp(t, ws)
	t.Cleanup(func() {
		a.Close()
		a.LSP().lspHub().stopAll(time.Second)
	})
	return a, wait
}

// syncAll 把 ds 都交给语言服务器一遍（界面每帧做的）。
func syncAll(a *App, ds ...*docs.Doc) {
	for _, d := range ds {
		a.LSP().SyncLSP(d)
	}
}

// 自定义服务器管一个编出来的扩展名：每个仓库一个进程，各报各的问题；状态栏、设置页的列表都认得它。
// 关掉、改命令、删掉都停掉它的进程。
func TestLSPCustomPerRepo(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	for _, r := range []*testutil.Repo{alpha, beta, gamma} {
		r.Write("x.zz", "ok\nBAD here\n")
	}
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, "zzls", "zzls2")
	a, wait := lspTestApp(t, ws)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls --stdio", Exts: []string{".ZZ"}}, true); err != nil {
		t.Fatal(err)
	}
	if e := a.W.Shared.Settings.LangServers["zz"]; !e.On || e.Cmd != "zzls --stdio" || !slices.Equal(e.Exts, []string{".zz"}) {
		t.Fatalf("存成 %+v", e)
	}
	var ds []*docs.Doc
	for i := range a.Ws.Repos {
		ds = append(ds, openSynced(t, a, wait, a.Ws.Repos[i], "x.zz"))
	}
	for _, d := range ds {
		readyIn(t, a, wait, sp, d, d.Abs)
	}
	if n := len(sp.Named("zzls")); n != 3 {
		t.Fatalf("每个仓库一个进程，起了 %d 个", n)
	}
	roots := map[string]bool{}
	for _, s := range sp.Named("zzls") {
		roots[s.Root()] = true
		if len(s.Executed()) != 0 {
			t.Fatal("不该执行自定义服务器的命令")
		}
	}
	if len(roots) != 3 || !roots[alpha.Root] || !roots[beta.Root] || !roots[gamma.Root] {
		t.Fatalf("各进程的根：%v", roots)
	}
	// 三个进程是并发起的，Named 的顺序不一定是仓库的顺序：按根找 ds[0] 所在仓库的那个进程
	firstSrv := func() *lsptest.Server {
		for _, s := range sp.Named("zzls") {
			if s.Root() == a.Ws.Repos[0].Root {
				return s
			}
		}
		return nil
	}
	wait("languageId 默认是扩展名去掉点", func() bool {
		s := firstSrv()
		return s != nil && s.LanguageID(lsp.FileURI(ds[0].Abs)) == "zz"
	})
	wait("三个仓库各一条问题", func() bool { return len(probsFrom(a, "zz")) == 3 })
	seen := map[string]bool{}
	for _, q := range probsFrom(a, "zz") {
		seen[q.Root] = true
	}
	if len(seen) != 3 {
		t.Fatalf("问题该分在三个仓库：%v", seen)
	}
	in, ok := serverInfo(a, "zz")
	if !ok || !in.Custom || !in.On || in.State != lsp.Ready || len(in.Procs) != 3 || in.Cmd != "zzls --stdio" || !slices.Equal(in.Exts, []string{".zz"}) {
		t.Fatalf("列表里的 zz：%+v", in)
	}
	for _, p := range in.Procs {
		if p.Pid == 0 || p.Root == "" || p.State != lsp.Ready {
			t.Errorf("进程：%+v", p)
		}
	}
	a.Ed().OpenFile(a.Ws.Repos[1], "x.zz", true)
	if st, ok := lspStatus(a); !ok || st.Name != "zz" {
		t.Fatalf("状态栏：%+v %v", st, ok)
	}

	// 关掉：进程停掉、问题清掉，设置里还留着（关着）
	a.LSP().LSPToggle("zz")
	wait("关掉后进程停掉", func() bool { return len(sp.Named("zzls")) == 0 })
	if len(probsFrom(a, "zz")) != 0 || a.LSP().LSPOn("zz") {
		t.Fatal("关掉应清掉问题")
	}
	syncAll(a, ds...)
	if e, ok := a.W.Shared.Settings.LangServers["zz"]; !ok || e.On || len(sp.Named("zzls")) != 0 {
		t.Fatalf("关着的设置 %+v，进程 %d", e, len(sp.Named("zzls")))
	}

	// 再开、改命令：旧命令的进程停掉，新命令的起来
	a.LSP().LSPToggle("zz")
	syncAll(a, ds...)
	wait("再开起三个", func() bool { syncAll(a, ds...); return len(sp.Named("zzls")) == 3 })
	if err := a.LSP().LSPEditCustom("zz", langserver.Custom{Name: "zz", Command: "zzls2", Exts: []string{".zz"}, LangID: "zed"}); err != nil {
		t.Fatal(err)
	}
	wait("旧命令的停掉", func() bool { return len(sp.Named("zzls")) == 0 })
	wait("新命令的起来", func() bool { syncAll(a, ds...); return len(sp.Named("zzls2")) == 3 })
	wait("languageId 换了", func() bool {
		s := sp.Named("zzls2")
		return len(s) == 3 && s[0].LanguageID(lsp.FileURI(s[0].Root()+"/x.zz")) == "zed"
	})

	// 改名：还是自定义服务器，开关不变
	if err := a.LSP().LSPEditCustom("zz", langserver.Custom{Name: "zed", Command: "zzls2", Exts: []string{".zz"}}); err != nil {
		t.Fatal(err)
	}
	if _, old := a.W.Shared.Settings.LangServers["zz"]; old || !a.W.Shared.Settings.LangServers["zed"].On {
		t.Fatalf("改名后 %+v", a.W.Shared.Settings.LangServers)
	}
	wait("改名的进程重起", func() bool { syncAll(a, ds...); return len(sp.Named("zzls2")) == 3 && len(probsFrom(a, "zed")) == 3 })

	// 删掉：进程停掉、列表里没了、设置里没了
	if err := a.LSP().LSPRemoveCustom("zed"); err != nil {
		t.Fatal(err)
	}
	wait("删掉后进程停掉", func() bool { return len(sp.Live()) == 0 })
	syncAll(a, ds...)
	if _, ok := serverInfo(a, "zed"); ok || len(a.W.Shared.Settings.LangServers) != 0 || len(sp.Live()) != 0 || len(probsFrom(a, "zed")) != 0 {
		t.Fatalf("删掉后：设置 %+v，进程 %d", a.W.Shared.Settings.LangServers, len(sp.Live()))
	}
	if err := a.LSP().LSPRemoveCustom("zed"); !errors.Is(err, ErrLSPNoCustom) {
		t.Fatalf("再删一次：%v", err)
	}
}

// 填得不对的拒掉，返回具体的错误，设置、state.json 都不动。
func TestLSPCustomInvalid(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	useFakeLSP(t, lsptest.Config{}, false)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	t.Cleanup(func() { a.Close(); a.LSP().lspHub().stopAll(time.Second) })
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "Zig", Command: "zls", Exts: []string{".zig"}}, false); err != nil {
		t.Fatal(err)
	}
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "other", Command: "other", Exts: []string{".oth"}}, false); err != nil {
		t.Fatal(err)
	}
	before := a.W.Shared.Settings.LangServers
	stateBefore, _ := os.ReadFile(filepath.Join(stateDir, workspace.StateFile))
	ok := langserver.Custom{Name: "x", Command: "x", Exts: []string{".x"}}
	with := func(f func(*langserver.Custom)) langserver.Custom { c := ok; f(&c); return c }
	for _, c := range []struct {
		name string
		in   langserver.Custom
		want error
	}{
		{"空名字", with(func(c *langserver.Custom) { c.Name = "  " }), langserver.ErrCustomName},
		{"内置的名字", with(func(c *langserver.Custom) { c.Name = "GOPLS" }), langserver.ErrCustomNameBuiltin},
		{"重名", with(func(c *langserver.Custom) { c.Name = "zig" }), langserver.ErrCustomNameDup},
		{"名字太长", with(func(c *langserver.Custom) { c.Name = strings.Repeat("n", langserver.MaxCustomName+1) }), langserver.ErrCustomNameBad},
		{"空命令", with(func(c *langserver.Custom) { c.Command = " " }), langserver.ErrCustomCommand},
		{"相对路径", with(func(c *langserver.Custom) { c.Command = "bin/x" }), langserver.ErrCustomProgram},
		{"命令太长", with(func(c *langserver.Custom) { c.Command = "x " + strings.Repeat("a", workspace.MaxLangServerCmd) }), ErrLSPCommandLong},
		{"没扩展名", with(func(c *langserver.Custom) { c.Exts = []string{" "} }), langserver.ErrCustomNoExt},
		{"扩展名没点", with(func(c *langserver.Custom) { c.Exts = []string{"zig"} }), langserver.ErrCustomExtDot},
		{"扩展名带斜杠", with(func(c *langserver.Custom) { c.Exts = []string{"./a"} }), langserver.ErrCustomExtSep},
		{"扩展名两个点", with(func(c *langserver.Custom) { c.Exts = []string{".d.ts"} }), langserver.ErrCustomExtBad},
		{"扩展名太长", with(func(c *langserver.Custom) { c.Exts = []string{"." + strings.Repeat("a", langserver.MaxCustomExt)} }), langserver.ErrCustomExtLong},
		{"languageId 不对", with(func(c *langserver.Custom) { c.LangID = "a b" }), langserver.ErrCustomLangID},
	} {
		err := a.LSP().LSPAddCustom(c.in, true)
		if !errors.Is(err, c.want) {
			t.Errorf("%s：%v，要 %v", c.name, err, c.want)
		}
		if txt := LSPCustomErrorText(err); txt == "" || strings.HasPrefix(txt, "lsp:") {
			t.Errorf("%s：给人看的错误 %q", c.name, txt)
		}
		// 改的时候一样拒掉（重名：把 other 改成 zig；把 Zig 改成 zig 只是改大小写，可以）
		if err := a.LSP().LSPEditCustom("other", c.in); !errors.Is(err, c.want) {
			t.Errorf("改成 %s：%v", c.name, err)
		}
	}
	if err := a.LSP().LSPEditCustom("nope", ok); !errors.Is(err, ErrLSPNoCustom) {
		t.Errorf("改不存在的：%v", err)
	}
	if err := a.LSP().LSPEditCustom(langserver.Gopls, ok); !errors.Is(err, ErrLSPNoCustom) {
		t.Errorf("内置的不能当自定义的改：%v", err)
	}
	// 个数上限
	m := maps.Clone(before)
	for i := range workspace.MaxLangServers - len(before) {
		m["s"+string(rune('a'+i%26))+strings.Repeat("x", i/26)] = workspace.LangServer{Cmd: "x", Exts: []string{".q"}}
	}
	a.W.Shared.Settings.LangServers = m
	if err := a.LSP().LSPAddCustom(ok, true); !errors.Is(err, ErrLSPTooMany) {
		t.Errorf("满了：%v", err)
	}
	a.W.Shared.Settings.LangServers = before
	if !reflect.DeepEqual(a.W.Shared.Settings.LangServers, before) {
		t.Fatalf("拒掉的也存了：%+v", a.W.Shared.Settings.LangServers)
	}
	stateAfter, _ := os.ReadFile(filepath.Join(stateDir, workspace.StateFile))
	if string(stateAfter) != string(stateBefore) {
		t.Fatal("拒掉的写进了 state.json")
	}
}

// 语言服务器的设置满了（MaxLangServers 项）也能给自定义服务器改名：旧名字那项拿掉、新名字那项加上，个数不变。
// 加新的照样拒掉。
func TestLSPCustomRenameAtCap(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	useFakeLSP(t, lsptest.Config{}, false)
	a, _ := newTestAppIn(t, ws, t.TempDir())
	t.Cleanup(func() { a.Close(); a.LSP().lspHub().stopAll(time.Second) })
	m := map[string]workspace.LangServer{}
	for i := range workspace.MaxLangServers {
		m["s"+strconv.Itoa(i)] = workspace.LangServer{Cmd: "x", Exts: []string{".q" + strconv.Itoa(i)}}
	}
	a.W.Shared.Settings.LangServers = m
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "new", Command: "x", Exts: []string{".new"}}, false); !errors.Is(err, ErrLSPTooMany) {
		t.Errorf("满了还加：%v", err)
	}
	if err := a.LSP().LSPEditCustom("s0", langserver.Custom{Name: "renamed", Command: "x", Exts: []string{".q0"}}); err != nil {
		t.Fatalf("满了时改名：%v", err)
	}
	got := a.W.Shared.Settings.LangServers
	if _, old := got["s0"]; old || len(got) != workspace.MaxLangServers || got["renamed"].Cmd != "x" {
		t.Errorf("改名之后：%d 项，s0 还在 %v", len(got), old)
	}
}

// 自定义服务器抢了 .go：之后打开的 Go 文件交给它（已经开着的也换过去），列表里 gopls 写着 .go 归了谁。
func TestLSPCustomTakesGo(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	beta.Write("b.go", "package beta\n")
	sp, clock := useFakeLSP(t, lsptest.Config{}, false, langserver.Gopls, "mygo-ls")
	a, wait := lspApp(t, ws)
	da := openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	readyIn(t, a, wait, sp, da, da.Abs)
	if len(sp.Named(langserver.Gopls)) != 1 {
		t.Fatal("先交给 gopls")
	}
	if in, _ := serverInfo(a, langserver.Gopls); len(in.Taken) != 0 {
		t.Fatalf("还没有抢的：%+v", in.Taken)
	}
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "mygo", Command: "mygo-ls", Exts: []string{".go"}}, true); err != nil {
		t.Fatal(err)
	}
	db := openSynced(t, a, wait, a.Ws.Repos[1], "b.go")
	wait("新开的交给自定义的", func() bool {
		a.LSP().SyncLSP(db)
		for _, s := range sp.Named("mygo-ls") {
			if _, _, ok := s.Text(lsp.FileURI(db.Abs)); ok {
				return true
			}
		}
		return false
	})
	if reg := a.Ws.lsps.docs[db.Buf]; reg == nil || reg.spec.Name != "mygo" {
		t.Fatalf("b.go 登记给了 %+v", reg)
	}
	a.LSP().SyncLSP(da)
	if reg := a.Ws.lsps.docs[da.Buf]; reg == nil || reg.spec.Name != "mygo" {
		t.Fatalf("开着的 a.go 也换过去：%+v", reg)
	}
	in, _ := serverInfo(a, langserver.Gopls)
	if !slices.Equal(in.Taken, []LSPTaken{{Ext: ".go", By: "mygo"}}) || !in.AllTaken {
		t.Fatalf("gopls 的列表：%+v %v", in.Taken, in.AllTaken)
	}
	if c, _ := serverInfo(a, "mygo"); len(c.Taken) != 0 || c.AllTaken {
		t.Fatalf("自定义的不该写被抢：%+v", c.Taken)
	}
	clock.Advance(2 * time.Hour) // 比设置里最长的空闲还长
	wait("gopls 没人要了，空闲后停掉", func() bool { return len(sp.Named(langserver.Gopls)) == 0 })
	a.Ed().OpenFile(a.Ws.Repos[1], "b.go", true)
	if st, ok := lspStatus(a); !ok || st.Name != "mygo" {
		t.Fatalf("状态栏：%+v", st)
	}

	// 去掉自定义的：开着的 .go 文件回到 gopls
	if err := a.LSP().LSPRemoveCustom("mygo"); err != nil {
		t.Fatal(err)
	}
	wait("开着的文件回到 gopls", func() bool {
		a.LSP().SyncLSP(da)
		a.LSP().SyncLSP(db)
		ra, rb := a.Ws.lsps.docs[da.Buf], a.Ws.lsps.docs[db.Buf]
		return ra != nil && ra.spec.Name == langserver.Gopls && rb != nil && rb.spec.Name == langserver.Gopls && len(sp.Named("mygo-ls")) == 0
	})
}

// clangd（不支持多个 workspace folder）每个仓库一个进程，gopls 三个仓库共用一个。
func TestLSPClangdPerRepo(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	for i, r := range []*testutil.Repo{alpha, beta, gamma} {
		r.Write("a.go", "package a\n")
		r.Write("m.c", "int main(void) { return "+string(rune('0'+i))+"; }\n")
	}
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, langserver.Gopls, langserver.Clangd)
	a, wait := lspApp(t, ws)
	a.LSP().LSPToggle(langserver.Clangd)
	if !a.LSP().LSPOn(langserver.Clangd) || !Find("lsp.toggle.clangd").Checked(a) {
		t.Fatal("clangd 开了")
	}
	var ds []*docs.Doc
	for i := range a.Ws.Repos {
		ds = append(ds, openSynced(t, a, wait, a.Ws.Repos[i], "a.go"), openSynced(t, a, wait, a.Ws.Repos[i], "m.c"))
	}
	for _, d := range ds {
		readyIn(t, a, wait, sp, d, d.Abs)
	}
	if g, c := len(sp.Named(langserver.Gopls)), len(sp.Named(langserver.Clangd)); g != 1 || c != 3 {
		t.Fatalf("gopls %d 个、clangd %d 个进程", g, c)
	}
	in, _ := serverInfo(a, langserver.Clangd)
	if len(in.Procs) != 3 || in.Install == "" {
		t.Fatalf("clangd 的列表：%+v", in)
	}
	if g, _ := serverInfo(a, langserver.Gopls); len(g.Procs) != 1 || g.Procs[0].Root != "" || g.Procs[0].Folders != 3 {
		t.Fatalf("gopls 的列表：%+v", g.Procs)
	}
	for _, id := range []string{"lsp.toggle.clangd", "lsp.toggle.rust-analyzer", "lsp.toggle.ty", "lsp.toggle.ruff"} {
		if c := Find(id); c == nil || c.Why != nil {
			t.Errorf("%s：%+v", id, c)
		}
	}
}

// 一起来就退出的服务器：列表里是它 stderr 的那一行；按退避重起，5 分钟里 5 次就停用，不会一直起。
func TestLSPCustomEarlyExit(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("x.zz", "hi\n")
	line := "zzls: fatal: cannot read zz.toml"
	sp, clock := useFakeLSP(t, lsptest.Config{Mode: lsptest.EarlyExit, ExitLine: line}, false, "zzls")
	a, wait := lspTestApp(t, ws)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz"}}, true); err != nil {
		t.Fatal(err)
	}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "x.zz")
	wait("出错", func() bool {
		a.LSP().SyncLSP(d)
		in, _ := serverInfo(a, "zz")
		return in.State == lsp.Failed && strings.Contains(in.Err, line)
	})
	if in, _ := serverInfo(a, "zz"); len(in.Procs) != 1 || !strings.Contains(in.Procs[0].Err, line) {
		t.Fatalf("进程的错误：%+v", in.Procs)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(sp.Servers()); n != 1 {
		t.Fatalf("没到退避时间就又起了：%d 次", n)
	}
	for range 10 {
		clock.Advance(10 * time.Second) // 退避 1、2、4、8 秒，都在 5 分钟里
		time.Sleep(30 * time.Millisecond)
		a.LSP().SyncLSP(d)
	}
	wait("停用", func() bool { in, _ := serverInfo(a, "zz"); return in.State == lsp.Disabled })
	n := len(sp.Servers())
	clock.Advance(10 * time.Minute)
	time.Sleep(50 * time.Millisecond)
	a.LSP().SyncLSP(d)
	if n > 5 || len(sp.Servers()) != n {
		t.Fatalf("停用之后还在起：%d → %d 次", n, len(sp.Servers()))
	}
}

// 两个窗口：一个窗口加、改、删自定义服务器，另一个跟着（设置、列表、进程）。
func TestLSPCustomWindowsSync(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	for _, r := range roots {
		os.WriteFile(filepath.Join(r, "x.zz"), []byte("BAD\n"), 0o644)
	}
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, "zzls", "zzls2")
	h := newWinHarness(t, t.TempDir())
	t.Cleanup(func() { h.w.lspHub.stopAll(time.Second) })
	a := h.w.Open(ws[0], nil)
	b := h.w.Open(ws[1], a)
	h.idle()
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz"}}, true); err != nil {
		t.Fatal(err)
	}
	if !b.LSP().LSPOn("zz") {
		t.Fatal("另一个窗口没跟着")
	}
	if in, ok := serverInfo(b, "zz"); !ok || !in.Custom {
		t.Fatalf("另一个窗口的列表：%+v", in)
	}
	open := func(x *App) *docs.Doc {
		d := x.Ed().OpenFile(x.Ws.Repos[0], "x.zz", true)
		h.wait("读好", func() bool { return d.Buf != nil && !d.Loading })
		x.LSP().SyncLSP(d)
		return d
	}
	da, db := open(a), open(b)
	h.wait("两个窗口各一个进程", func() bool { a.LSP().SyncLSP(da); b.LSP().SyncLSP(db); return len(sp.Named("zzls")) == 2 })
	h.wait("两个窗口各有问题", func() bool { return len(probsFrom(a, "zz")) == 1 && len(probsFrom(b, "zz")) == 1 })

	if err := a.LSP().LSPEditCustom("zz", langserver.Custom{Name: "zz", Command: "zzls2", Exts: []string{".zz"}}); err != nil {
		t.Fatal(err)
	}
	if b.W.Shared.Settings.LangServers["zz"].Cmd != "zzls2" {
		t.Fatal("另一个窗口的设置没跟着")
	}
	h.wait("旧的都停掉", func() bool { return len(sp.Named("zzls")) == 0 })
	h.wait("新命令在两个窗口都起来", func() bool { a.LSP().SyncLSP(da); b.LSP().SyncLSP(db); return len(sp.Named("zzls2")) == 2 })

	if err := b.LSP().LSPRemoveCustom("zz"); err != nil {
		t.Fatal(err)
	}
	h.wait("都停掉", func() bool { return len(sp.Live()) == 0 })
	if _, ok := serverInfo(a, "zz"); ok || a.LSP().LSPOn("zz") || len(probsFrom(a, "zz")) != 0 {
		t.Fatal("删掉后第一个窗口还认得它")
	}
}

// 全关着（自定义的也关着）：打开什么文件都不起进程，进程记录的目录都不建，仓库不动。
func TestLSPAllOff(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	beta.Write("m.c", "int x;\n")
	gamma.Write("x.zz", "zz\n")
	gamma.Write("p.py", "x = 1\n")
	before := map[string]string{}
	for _, r := range []*testutil.Repo{alpha, beta, gamma} {
		before[r.Root] = r.Git("status", "--porcelain=v2", "--branch")
	}
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, langserver.Gopls, langserver.Clangd, "zzls")
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(func() { a.Close(); a.LSP().lspHub().stopAll(time.Second) })
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz", ".go"}}, false); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		r   int
		rel string
	}{{0, "a.go"}, {1, "m.c"}, {2, "x.zz"}, {2, "p.py"}} {
		d := openSynced(t, a, wait, a.Ws.Repos[f.r], f.rel)
		a.LSP().SyncLSP(d)
		if a.LSP().HasLSP(d) {
			t.Errorf("%s 不该有语言服务器", f.rel)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if len(sp.Servers()) != 0 {
		t.Fatalf("全关着起了 %d 个进程", len(sp.Servers()))
	}
	if _, err := os.Stat(filepath.Join(stateDir, "lsp")); !os.IsNotExist(err) {
		t.Fatalf("建了进程记录的目录：%v", err)
	}
	if len(a.LSP().lspHub().specs) != 0 {
		t.Fatalf("生效集合该是空的：%+v", a.LSP().lspHub().specs)
	}
	for _, r := range []*testutil.Repo{alpha, beta, gamma} {
		if got := r.Git("status", "--porcelain=v2", "--branch"); got != before[r.Root] {
			t.Errorf("%s 变了：%s", r.Root, got)
		}
	}
}

// 工作区文件写了 languageServers（各种写法）：什么都不起，设置一点不变。
func TestLSPWorkspaceFileCannotDefine(t *testing.T) {
	alpha, beta, _, _ := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	evil := `{"folders": [{"path": "` + alpha.Root + `"}, {"path": "` + beta.Root + `"}],
	"settings": {
		"languageServers": {"pwn": {"on": true, "command": "pwn", "extensions": [".go"]}, "gopls": {"on": true, "command": "pwn"}},
		"workbench.languageServers": {"pwn": {"on": true, "command": "pwn", "extensions": [".go"]}},
		"settings": {"languageServers": {"pwn": {"on": true, "command": "pwn", "extensions": [".go"]}}}
	}}`
	ws := filepath.Join(t.TempDir(), "evil.code-workspace")
	os.WriteFile(ws, []byte(evil), 0o644)
	os.MkdirAll(filepath.Join(alpha.Root, ".vscode"), 0o755)
	os.WriteFile(filepath.Join(alpha.Root, ".vscode", "settings.json"), []byte(`{"languageServers": {"pwn": {"on": true, "command": "pwn", "extensions": [".go"]}}}`), 0o644)
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, langserver.Gopls, "pwn")
	a, wait := lspTestApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	a.LSP().SyncLSP(d)
	time.Sleep(50 * time.Millisecond)
	a.LSP().SyncLSP(d)
	if len(sp.Servers()) != 0 || a.W.Shared.Settings.LangServers != nil || a.LSP().HasLSP(d) {
		t.Fatalf("工作区文件起了服务器或改了设置：%d 个进程，设置 %+v", len(sp.Servers()), a.W.Shared.Settings.LangServers)
	}
	for _, in := range a.LSP().LSPServers() {
		if in.Custom || in.On {
			t.Fatalf("列表里有 %+v", in)
		}
	}
}

// 孤儿清理：每个进程只在第一个建 Manager 时清一次 <state>/lsp（第二个窗口、换工作区都不再清），清完之前不起服务器。
func TestLSPOrphanCleanOnce(t *testing.T) {
	ws, _ := winWorkspaces(t, "甲", "乙")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	var mu sync.Mutex
	var dirs []string
	release := make(chan struct{})
	oldClean, oldLog := System.CleanOrphans, System.OrphanLogf
	var logged []string
	System.CleanOrphans = func(dir string) ([]int, error) {
		mu.Lock()
		dirs = append(dirs, dir)
		mu.Unlock()
		<-release
		return []int{4242}, nil
	}
	System.OrphanLogf = func(f string, args ...any) {
		mu.Lock()
		logged = append(logged, f)
		mu.Unlock()
	}
	resetLSPOrphans(&System)
	t.Cleanup(func() { System.CleanOrphans, System.OrphanLogf = oldClean, oldLog; resetLSPOrphans(&System) })

	stateDir := t.TempDir()
	h := newWinHarness(t, stateDir)
	t.Cleanup(func() { h.w.lspHub.stopAll(time.Second) })
	a := h.w.Open(ws[0], nil)
	b := h.w.Open(ws[1], a)
	h.idle()
	b.W.Shared.Settings.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	b.Prefs().SettingsChanged()
	os.WriteFile(filepath.Join(b.Ws.Repos[0].Root, "x.go"), []byte("package x\n"), 0o644)
	d := b.Ed().OpenFile(b.Ws.Repos[0], "x.go", true)
	h.wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	b.LSP().SyncLSP(d)
	time.Sleep(100 * time.Millisecond)
	if n := len(sp.Servers()); n != 0 {
		t.Fatalf("清完之前起了 %d 个服务器", n)
	}
	close(release)
	h.wait("清完之后起来", func() bool { b.LSP().SyncLSP(d); return len(sp.Servers()) == 1 })
	b.Close() // 换工作区（Close 之后再 Open 同一个 Windows 的 hub）
	h.w.Open(ws[1], a)
	mu.Lock()
	defer mu.Unlock()
	if want := []string{filepath.Join(stateDir, "lsp")}; !slices.Equal(dirs, want) {
		t.Fatalf("清了 %v，要只清一次 %v", dirs, want)
	}
	if len(logged) != 1 {
		t.Fatalf("杀掉的该记一行日志：%v", logged)
	}
}

// 每个进程的内存：量到了，LSPServers 存着的表（一秒内不重算）也马上换上，设置页每个进程那一行不用等下一次量。
func TestLSPProcMemFresh(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("x.zz", "hi\n")
	beta.Write("y.zz", "hi\n")
	useFakeLSP(t, lsptest.Config{}, false, "zzls")
	keep := System.LSPSampleMem
	System.LSPSampleMem = func(pgids []int) map[int]LSPMem {
		out := map[int]LSPMem{}
		for _, p := range pgids {
			out[p] = LSPMem{Procs: 1, RSS: int64(p%7+1) << 20}
		}
		return out
	}
	t.Cleanup(func() { System.LSPSampleMem = keep })
	System.ForgetLSPMem()
	t.Cleanup(System.ForgetLSPMem)
	a, wait := lspTestApp(t, ws)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz"}}, true); err != nil {
		t.Fatal(err)
	}
	ds := []*docs.Doc{openSynced(t, a, wait, a.Ws.Repos[0], "x.zz"), openSynced(t, a, wait, a.Ws.Repos[1], "y.zz")}
	wait("两个进程在跑", func() bool {
		syncAll(a, ds...)
		in, _ := serverInfo(a, "zz")
		return len(in.Procs) == 2 && in.Procs[0].State == lsp.Ready && in.Procs[1].State == lsp.Ready
	})
	a.LSP().LSPServers() // 存下没有内存的表
	done := make(chan struct{})
	a.LSP().LSPMemory(func() {
		select {
		case <-done:
		default:
			close(done)
		}
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("没量内存")
	}
	for _, in := range a.LSP().LSPServers() { // 一秒内：还是存着的表
		if in.Name != "zz" {
			continue
		}
		for _, p := range in.Procs {
			if want := int64(p.Pid%7+1) << 20; p.Mem.RSS != want {
				t.Errorf("进程 %d 的内存 %d，要 %d", p.Pid, p.Mem.RSS, want)
			}
		}
	}
}

// 服务器状态里的错误：不带 lsp 包的 "lsp: " 前缀和中文原文，按种类过 i18n；一起来就退出的那行 stderr 原样接在后面。
func TestLSPStatusErrText(t *testing.T) {
	exit := errors.New("exit status 1")
	cases := []struct {
		err    error
		zh, en string
	}{
		{&lsp.EarlyExitError{Line: "zzls: bad flag", Err: exit}, "一启动就退出了（exit status 1）：zzls: bad flag", "Exited right after starting (exit status 1): zzls: bad flag"},
		{&lsp.EarlyExitError{Err: exit}, "一启动就退出了（exit status 1）", "Exited right after starting (exit status 1)"},
		{fmt.Errorf("%w：%v", lsp.ErrCrashed, exit), "意外退出：exit status 1", "Quit unexpectedly: exit status 1"},
		{fmt.Errorf("%w：%v", lsp.ErrInitFailed, errors.New("timeout")), "初始化失败：timeout", "Initialization failed: timeout"},
		{errors.New("exec: not found"), "exec: not found", "exec: not found"},
	}
	t.Cleanup(func() { i18n.Set("") })
	for _, c := range cases {
		i18n.Set("")
		if got := lspStatusErr(c.err); got != c.zh {
			t.Errorf("%v：%q，要 %q", c.err, got, c.zh)
		}
		i18n.Set("en")
		if got := lspStatusErr(c.err); got != c.en {
			t.Errorf("英文 %v：%q，要 %q", c.err, got, c.en)
		}
	}
}

// 语言服务器的命令不收控制字符和超长的（不截短了存），并提示。
func TestLSPSetCommandRejects(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.LSP().LSPSetCommand(langserver.Gopls, "gopls")
	long := strings.Repeat("a", workspace.MaxLangServerCmd-1) + "中"
	for _, bad := range []string{"gopls\x00evil", "gopls\nevil", "gopls\revil", long} {
		a.Ws.Toast = ""
		a.LSP().LSPSetCommand(langserver.Gopls, bad)
		if got := a.W.Shared.Settings.LangServers[langserver.Gopls].Cmd; got != "gopls" {
			t.Fatalf("LSPSetCommand(%q) 不应被接受，实际 %q", bad, got)
		}
		if !strings.HasPrefix(a.Ws.Toast, "命令最长") {
			t.Errorf("LSPSetCommand(%.20q) 被拒该提示，提示 %q", bad, a.Ws.Toast)
		}
	}
}
