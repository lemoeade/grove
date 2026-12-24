package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// lspBig 是交给语言服务器、重构改的文件最多多少字节（langclient 的 lspMaxBytes）。
const lspBig = 2 << 20

// useFakeLSP 让之后建的 Manager 用进程内的假服务器（lsptest），PATH 里只有 names 这几个假命令；
// perRoot 为 true 时 gopls 当成不支持 workspace folder（每个仓库根一个进程）。测试结束换回来。
func useFakeLSP(t *testing.T, cfg lsptest.Config, perRoot bool, names ...string) (*lsptest.Spawner, *lsptest.Clock) {
	t.Helper()
	sp, clock := lsptest.NewSpawner(cfg), lsptest.NewClock()
	if names == nil {
		names = []string{langserver.Gopls}
	}
	env := lsptest.Env(t, names...)
	oldOpt, oldSpecs, oldTO := System.LSPOptions, System.LSPSpecs, System.LSPTimeout
	System.LSPOptions = func() lsp.Options {
		return lsp.Options{Spawner: sp, Env: env, Clock: clock, Debounce: -1, StopTimeout: 200 * time.Millisecond,
			InitTimeout: 2 * time.Second}
	}
	if perRoot {
		System.LSPSpecs = func() []lsp.Spec {
			ss := lsp.Specs()
			for i := range ss {
				if ss[i].Name == langserver.Gopls {
					ss[i].Folders = false
				}
			}
			return ss
		}
	}
	t.Cleanup(func() { System.LSPOptions, System.LSPSpecs, System.LSPTimeout = oldOpt, oldSpecs, oldTO })
	return sp, clock
}

// lspApp 建一个开着 gopls 的测试窗口；结束时关窗口、停掉服务器。
func lspApp(t *testing.T, ws string) (*App, func(string, func() bool)) {
	t.Helper()
	a, wait := lspTestApp(t, ws)
	a.W.Shared.Settings.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	return a, wait
}

// openSynced 打开 r 里的 rel，读好后交给语言服务器（界面每帧做的那一步）。
func openSynced(t *testing.T, a *App, wait func(string, func() bool), r *Repo, rel string) *docs.Doc {
	t.Helper()
	d := a.Ed().OpenFile(r, rel, true)
	wait("读好 "+rel, func() bool { return d.Buf != nil && !d.Loading })
	a.LSP().SyncLSP(d)
	return d
}

// readyIn 等 d 的服务器就绪、假服务器收到了 uris 这几个文件。
func readyIn(t *testing.T, a *App, wait func(string, func() bool), sp *lsptest.Spawner, d *docs.Doc, abs ...string) {
	t.Helper()
	wait("服务器就绪", func() bool {
		a.LSP().SyncLSP(d)
		return srvState(a, d) == lsp.Ready
	})
	wait("文件都交过去了", func() bool {
		for _, p := range abs {
			found := false
			for _, s := range sp.Live() {
				if _, _, ok := s.Text(lsp.FileURI(p)); ok {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	})
}

// srvState 是 d 的主语言服务器的状态；没交给服务器时是 -1。
func srvState(a *App, d *docs.Doc) lsp.State {
	if ss := a.LSP().ServersOf(d); len(ss) > 0 {
		return ss[0].State()
	}
	return -1
}

// cursorAt 把光标放在 d 里第一个 needle 的第 k 个字节处，返回偏移。
func cursorAt(t *testing.T, d *docs.Doc, needle string, k int) int {
	t.Helper()
	i := strings.Index(d.Buf.String(), needle)
	if i < 0 {
		t.Fatalf("%s 里没有 %q", d.Rel, needle)
	}
	d.Select(i+k, i+k)
	return i + k
}

func lspProbs(a *App) []problems.Problem { return probsFrom(a, langserver.Gopls) }

// 三个仓库共用一个 gopls 进程，每个仓库是一个 workspace folder（每个根一个进程的见 TestLSPClangdPerRepo，没开时一个进程都不起
// 见 TestLSPAllOff）。
func TestLSPOneProcessForRepos(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	beta.Write("b.go", "package beta\n")
	gamma.Write("g.go", "package gamma\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	var ds []*docs.Doc
	for i, rel := range []string{"a.go", "b.go", "g.go"} {
		ds = append(ds, openSynced(t, a, wait, a.Ws.Repos[i], rel))
	}
	for _, d := range ds {
		readyIn(t, a, wait, sp, d, d.Abs)
	}
	if n := len(sp.Servers()); n != 1 {
		t.Fatalf("应只起一个进程，起了 %d 个", n)
	}
	wait("三个 folder", func() bool { return len(sp.Servers()[0].Folders()) == 3 })
	if got := sp.Servers()[0].Folders(); !slices.Contains(got, beta.Root) || !slices.Contains(got, gamma.Root) {
		t.Errorf("folders：%v", got)
	}
	in, ok := lspStatus(a)
	if !ok || !in.On || in.State != lsp.Ready || in.Folders != 3 || in.Docs != 3 || in.Pid == 0 {
		t.Errorf("状态：%+v %v", in, ok)
	}
}

// 跳到定义问语言服务器：定义在别的仓库直接开过去；几处时开面板列服务器给的；仓库外的只读打开。
func TestLSPDefinitionAcrossRepos(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tHelper()\n\tTwice()\n\tOutside()\n}\n")
	beta.Write("helper.go", "package beta\n\n// Helper 帮忙。\nfunc Helper() {}\n\nfunc Twice() {}\n")
	gamma.Write("twice.go", "package gamma\n\nfunc Twice() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{UTF8: true}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	h := openSynced(t, a, wait, a.Ws.Repos[1], "helper.go")
	g := openSynced(t, a, wait, a.Ws.Repos[2], "twice.go")
	readyIn(t, a, wait, sp, d, d.Abs, h.Abs, g.Abs)

	// 一处：开 beta/helper.go，跳到第 4 行
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().GoToDefinition(d, cursorAt(t, d, "Helper()", 2))
	wait("跳到 Helper", func() bool { c := a.Ed().CurrentDoc(); return c == h && c.CaretPos().Line == 3 })
	if sp.Servers()[0].Count(lsp.MethodDefinition) == 0 {
		t.Fatal("应问了语言服务器")
	}

	// 两处：面板列服务器给的两处
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().GoToDefinition(d, cursorAt(t, d, "Twice()", 1))
	wait("开面板", func() bool { return a.Ws.Palette.Open })
	a.Palette().UpdatePalette()
	if got := symLocs(a.Ws.Palette.Items); !slices.Equal(got, []string{"Twice beta/helper.go:6", "Twice gamma/twice.go:3"}) {
		t.Fatalf("面板：%q", got)
	}
	a.Palette().AcceptPalette(1)
	if c := a.Ed().CurrentDoc(); c != g || c.CaretPos().Line != 2 {
		t.Fatalf("选第二个开了 %s:%d", c.Rel, c.CaretPos().Line)
	}

	// 仓库外：另一个窗口（共用 Manager）开着仓库外的文件，这个窗口跳过去只读打开
	ext := filepath.Join(t.TempDir(), "ext", "outside.go")
	os.MkdirAll(filepath.Dir(ext), 0o755)
	os.WriteFile(ext, []byte("package ext\n\nfunc Outside() {}\n"), 0o644)
	b, waitB := newTestApp(t, testutil.Workspace(t, t.TempDir()))
	b.W.Shared.Settings.LangServers = a.W.Shared.Settings.LangServers
	a.LSP().HandOver(&b.Ws.lsps)
	t.Cleanup(b.Close)
	e := b.Ed().OpenPath(ext)
	waitB("读好仓库外的", func() bool { return e.Buf != nil && !e.Loading })
	b.LSP().SyncLSP(e)
	if len(b.LSP().ServersOf(e)) != 1 {
		t.Fatal("仓库外的文件也该交给服务器")
	}
	readyIn(t, a, wait, sp, d, ext)
	if fs := sp.Servers()[0].Folders(); slices.Contains(fs, filepath.Dir(ext)) {
		t.Errorf("仓库外的文件没有根，不该加 folder：%v", fs)
	}
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().GoToDefinition(d, cursorAt(t, d, "Outside()", 1))
	wait("开仓库外的", func() bool { c := a.Ed().CurrentDoc(); return c.Abs == ext && c.Buf != nil && !c.Loading })
	o := a.Ed().CurrentDoc()
	if !o.Locked || o.Editable() || !o.ReadOnly() {
		t.Errorf("仓库外的定义应只读打开：locked=%v editable=%v ro=%v", o.Locked, o.Editable(), o.ReadOnly())
	}
	wait("跳到行", func() bool { return o.CaretPos().Line == 2 })
	if !strings.Contains(a.Ws.saying.Text, "outside.go") {
		t.Errorf("应提示只读打开：%q", a.Ws.saying.Text)
	}
}

// 跳到实现、跳到类型定义（⌘F12）：一处直接开，几处列在侧栏的搜索页里、写几处和哪个服务器；没有时说一声，不按名字乱找；服务器不会的灰着。
func TestLSPImplementation(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tvar store Store\n\tstore.Load()\n\tstore.Save()\n\tnobody()\n}\n")
	alpha.Write("store.go", "package main\n\ntype Store interface{ Load(); Save() }\n\nfunc (m mem) Load() {}\n\nfunc (d disk) Save() {}\n\nfunc (m mem) Save() {}\n\nfunc nobody() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	if why := a.LSP().ImplementationWhy(d); why == "" {
		t.Error("没就绪时应说原因")
	}
	st := openSynced(t, a, wait, a.Ws.Repos[0], "store.go")
	readyIn(t, a, wait, sp, d, d.Abs, st.Abs)
	from := func(needle string) {
		t.Helper()
		a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
		cursorAt(t, d, needle, 1)
	}
	from("Load()")
	a.Exec("editor.implementation")
	wait("跳到实现", func() bool { return a.Ed().CurrentDoc() == st && st.CaretPos().Line == 4 })
	from("store.Load")
	a.Exec("editor.typeDefinition")
	wait("跳到类型定义", func() bool { return a.Ed().CurrentDoc() == st && st.CaretPos().Line == 2 })

	from("Save()")
	a.Exec("editor.implementation")
	wait("列出来", func() bool { return a.Ws.Search.places.found.Done })
	if got := placeLocs(a); !slices.Equal(got, []string{"alpha/store.go:7 func (d disk) Save() {}", "alpha/store.go:9 func (m mem) Save() {}"}) {
		t.Errorf("列的是 %q", got)
	}
	if title := a.Search().PlacesTitle(); title != "Save 的实现" || a.Ws.Palette.Open || a.W.Lay.SidebarMode != workspace.ModeSearch {
		t.Errorf("标题 %q，侧栏 %q", title, a.W.Lay.SidebarMode)
	}
	if sum, _ := a.Search().Places().SearchSummary(); sum != "2 处，1 个文件 · gopls" {
		t.Errorf("下面写着 %q", sum)
	}
	a.Search().BackToSearch()

	from("nobody()")
	a.Exec("editor.implementation")
	wait("说没找到", func() bool { return strings.Contains(a.Ws.saying.Text, "没找到光标处的实现") })
	if a.Ed().CurrentDoc() != d {
		t.Error("没有实现时不该按名字跳走")
	}

	// 出错、超时：说没查到和为什么，不说没找到
	sv := sp.Servers()[0]
	said := func(what, want string) {
		t.Helper()
		a.Ws.saying = Saying{}
		a.Exec("editor.implementation")
		wait(what, func() bool { return a.Ws.saying.Text != "" })
		if got := a.Ws.saying.Text; !strings.HasPrefix(got, "没查到实现：") || !strings.Contains(got, want) {
			t.Errorf("%s：说的是 %q", what, got)
		}
	}
	sv.SetFail(lsp.MethodImplementation, true)
	said("出错", "")
	sv.SetFail(lsp.MethodImplementation, false)
	defer func(old time.Duration) { langclient.LSPRefTimeout = old }(langclient.LSPRefTimeout)
	langclient.LSPRefTimeout = 20 * time.Millisecond
	sv.SetSlow(lsp.MethodImplementation, 2*time.Second)
	said("超时", "没有及时回复")
}

// 服务器按符号链接那边的路径报工作区里的文件：开的是仓库里的那个，照常能改，不说它在仓库外。
func TestOpenLockedThroughLink(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	a.LSP().OpenLocked(filepath.Join(link, "a.txt"), docs.Jump{})
	d := a.Ed().CurrentDoc()
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
	if d.Root == "" || d.Locked || !d.Editable() || a.Ws.saying.Text != "" {
		t.Fatalf("root=%q locked=%v editable=%v 提示 %q", d.Root, d.Locked, d.Editable(), a.Ws.saying.Text)
	}
}

// 几处定义都在没保存的新行里（磁盘上的文件没那么长）：按缓冲区换算行号、去重、写那一行的预览，几处都列出来。
func TestLSPDefinitionUnsaved(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\n// on disk\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	d.Buf.Edit(text.Edit{Start: 0, End: d.Buf.Len(), Text: "package main\n\nvar _ = Dup\n\n\nfunc Dup() {} // one\n\nfunc Dup() {} // two\n"})
	off := cursorAt(t, d, "Dup", 1)
	a.LSP().GoToDefinition(d, off)
	wait("列出来或跳了", func() bool { return a.Ws.Palette.Open || d.Caret() != off })
	if !a.Ws.Palette.Open {
		t.Fatalf("两处定义并成了一处，跳到了 %v", d.CaretPos())
	}
	a.Palette().UpdatePalette()
	var got []string
	for _, it := range a.Ws.Palette.Items {
		got = append(got, it.Loc+" "+it.Detail)
	}
	if want := []string{"alpha/main.go:6 func Dup() {} // one", "alpha/main.go:8 func Dup() {} // two"}; !slices.Equal(got, want) {
		t.Fatalf("面板 %q，要 %q", got, want)
	}
}

// 语言服务器没开、找不到、太慢、起不来时跳到定义照样按名字找；找不到只在输出栏记一次。
func TestLSPDefinitionFallback(t *testing.T) {
	setup := func(t *testing.T, cfg lsptest.Config, names ...string) (*App, func(string, func() bool), *docs.Doc, *lsptest.Spawner) {
		alpha, _, _, ws := testutil.ThreeRepos(t)
		alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
		sp, _ := useFakeLSP(t, cfg, false, names...)
		a, wait := lspApp(t, ws)
		if cfg.Mode == "off" {
			a.W.Shared.Settings.LangServers = nil
		}
		d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
		return a, wait, d, sp
	}
	jumped := func(t *testing.T, a *App, wait func(string, func() bool), d *docs.Doc) {
		t.Helper()
		a.LSP().GoToDefinition(d, cursorAt(t, d, "helper()", 1))
		wait("按名字跳到 helper", func() bool {
			return a.Ed().CurrentDoc() == d && d.CaretPos().Line == 6 && !a.LSP().Activity().Defining
		})
	}

	t.Run("off", func(t *testing.T) {
		a, wait, d, sp := setup(t, lsptest.Config{Mode: "off"})
		jumped(t, a, wait, d)
		if len(sp.Servers()) != 0 {
			t.Error("没开不该起")
		}
	})
	t.Run("missing", func(t *testing.T) {
		a, wait, d, _ := setup(t, lsptest.Config{}, "nothing")
		wait("找不到", func() bool { a.LSP().SyncLSP(d); return srvState(a, d) == lsp.Missing })
		jumped(t, a, wait, d)
		wait("记一次", func() bool { return len(a.W.Output) > 0 })
		a.LSP().LSPStop("")
		a.LSP().LSPRestart(langserver.Gopls) // 重启后又找不到：不再记
		wait("又找不到", func() bool { a.LSP().SyncLSP(d); return srvState(a, d) == lsp.Missing })
		n := 0
		for _, e := range a.W.Output {
			if strings.Contains(e.Title, "gopls") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("找不到应只记一次，记了 %d 次", n)
		}
		if in, _ := lspStatus(a); in.State != lsp.Missing || in.Install == "" {
			t.Errorf("状态：%+v", in)
		}

		// 装好了再重启：起来了（不再标着找不到：langclient 的 TestLSPMissingForgotten）
		env, _ := System.LSPOptions().Env(context.Background())
		bin := filepath.Join(strings.TrimPrefix(env[0], "PATH="), langserver.Gopls)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		a.LSP().LSPRestart(langserver.Gopls)
		wait("装好后起来", func() bool { a.LSP().SyncLSP(d); return srvState(a, d) == lsp.Ready })
		// 又卸掉了：再起时照样标上找不到，输出栏也不再记
		os.Remove(bin)
		a.LSP().LSPRestart(langserver.Gopls)
		wait("又找不到", func() bool { a.LSP().SyncLSP(d); return srvState(a, d) == lsp.Missing })
		if in, _ := lspStatus(a); in.State != lsp.Missing {
			t.Errorf("卸掉后状态：%+v", in)
		}
		n = 0
		for _, e := range a.W.Output {
			if strings.Contains(e.Title, "gopls") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("找不到应只记一次，记了 %d 次", n)
		}
	})
	t.Run("slow", func(t *testing.T) {
		a, wait, d, sp := setup(t, lsptest.Config{Mode: lsptest.Slow, Delay: 3 * time.Second})
		a.W.Proc.LSPTimeout = 100 * time.Millisecond
		readyIn(t, a, wait, sp, d)
		start := time.Now()
		jumped(t, a, wait, d)
		if el := time.Since(start); el > testutil.Budget(2*time.Second) {
			t.Errorf("超时后应按名字找，用了 %v", el)
		}
	})
	t.Run("garbage", func(t *testing.T) {
		a, wait, d, _ := setup(t, lsptest.Config{Mode: lsptest.Garbage})
		jumped(t, a, wait, d) // 还没就绪（永远不会）：直接按名字找
	})
}

// 等回复的时候改了内容：服务器的结果作废（不跳，也不按名字找）。
func TestLSPDefinitionStale(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{Mode: lsptest.Slow, Delay: 300 * time.Millisecond}, false)
	a, wait := lspApp(t, ws)
	a.W.Proc.LSPTimeout = 5 * time.Second
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d)
	off := cursorAt(t, d, "helper()", 1)
	a.LSP().GoToDefinition(d, off)
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// 改了\n"})
	d.Select(off, off)
	wait("回复到了", func() bool { return sp.Servers()[0].Count(lsp.MethodDefinition) > 0 })
	deadline := time.Now().Add(testutil.Budget(time.Second))
	wait("等一会儿", func() bool { return time.Now().After(deadline) })
	if d.CaretPos().Line != 3 {
		t.Errorf("改过的不该跳，光标在第 %d 行", d.CaretPos().Line+1)
	}
}

// 等着的时候又跳了一次：前一次在服务器那头取消，不让它白算到超时；只跳后一次。
func TestLSPDefinitionReplaced(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{Mode: lsptest.Slow, Delay: 300 * time.Millisecond}, false)
	a, wait := lspApp(t, ws)
	a.W.Proc.LSPTimeout = 5 * time.Second
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d)
	off := cursorAt(t, d, "helper()", 1)
	a.LSP().GoToDefinition(d, off)
	wait("第一次到了服务器", func() bool { return sp.Servers()[0].Count(lsp.MethodDefinition) == 1 })
	a.LSP().GoToDefinition(d, off)
	wait("第一次取消了", func() bool { return len(sp.Servers()[0].Cancelled()) == 1 })
	wait("第二次跳过去了", func() bool { return d.CaretPos().Line == 6 })
}

// 悬停：第一次先给按名字找的（这里返回 nil），回复到了交给界面；再悬停用缓存；等的时候改了内容就丢掉。
func TestLSPHover(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{Mode: lsptest.Slow, Delay: 200 * time.Millisecond}, false)
	a, wait := lspApp(t, ws)
	a.W.Proc.LSPTimeout = 5 * time.Second
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d)
	off := cursorAt(t, d, "helper()", 2)

	var got *langclient.Hover
	if h := a.LSP().LSPHover(d, off, func(h *langclient.Hover) { got = h }); h != nil {
		t.Fatal("第一次应先发请求")
	}
	wait("悬停回来", func() bool { return got != nil })
	if got.Code != "func helper()" || got.Source != langserver.Gopls || got.Loc != "main.go:7" && got.Loc != "alpha/main.go:7" || d.Buf.String()[got.Start:got.End] != "helper" {
		t.Fatalf("悬停：%+v", got)
	}
	if h := a.LSP().LSPHover(d, off, nil); h == nil || h.Code != got.Code {
		t.Fatal("再悬停应用缓存")
	}

	// 等的时候改了：丢掉
	got = nil
	n := sp.Servers()[0].Count(lsp.MethodHover)
	a.LSP().LSPHover(d, cursorAt(t, d, "main()", 1), func(h *langclient.Hover) { got = h })
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "\n"})
	wait("回复到了", func() bool { return sp.Servers()[0].Count(lsp.MethodHover) > n })
	deadline := time.Now().Add(testutil.Budget(600 * time.Millisecond))
	wait("等一会儿", func() bool { return time.Now().After(deadline) })
	if got != nil {
		t.Error("内容变了的回复不该交给界面")
	}

	// 设置里关了悬停：不问
	a.W.Shared.Settings.NoHoverDef = true
	n = sp.Servers()[0].Count(lsp.MethodHover)
	if a.LSP().LSPHover(d, off+1, func(*langclient.Hover) { t.Error("关了悬停还回调") }) != nil {
		t.Error("关了悬停不该给")
	}
	pause(wait, 50*time.Millisecond)
	if sp.Servers()[0].Count(lsp.MethodHover) != n {
		t.Error("关了悬停不该发请求")
	}
}

// 问题：服务器报的进对的仓库、进问题面板、带范围；和检查命令同一行同一句的只列一次；崩了清掉；
// 移除仓库时去掉它的 folder 和问题。
func TestLSPDiagnostics(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nvar x = 1 // BAD\n")
	beta.Write("b.go", "package beta\n\n// 中文 BAD\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	da := openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	db := openSynced(t, a, wait, a.Ws.Repos[1], "b.go")
	readyIn(t, a, wait, sp, da, da.Abs, db.Abs)
	wait("两条问题", func() bool { return len(lspProbs(a)) == 2 })
	ps := lspProbs(a)
	if ps[0].Root != alpha.Root || ps[0].Rel != "a.go" || ps[0].Line != 3 || ps[0].Col != 14 || ps[0].EndLine != 3 || ps[0].EndCol != 17 || ps[0].Msg != "bad line" {
		t.Errorf("alpha 的问题：%+v", ps[0])
	}
	// utf-16 的列（"// 中文 " 是 6 个 UTF-16 单位、10 个字节）换成字节
	if ps[1].Root != beta.Root || ps[1].Rel != "b.go" || ps[1].Line != 3 || ps[1].Col != 11 || ps[1].EndCol != 14 {
		t.Errorf("beta 的问题：%+v", ps[1])
	}
	// 编辑器里的诊断按范围
	a.Probs().SyncProblems(da)
	if ds := da.Diagnostics(); len(ds) != 1 || da.Buf.String()[ds[0].Start:ds[0].End] != "BAD" {
		t.Errorf("编辑器诊断：%+v", ds)
	}

	// 检查命令报了同一行同一句：只列一次；不同的照列
	a.Probs().SetLint(alpha.Root, "Go", []problems.Problem{
		{Root: alpha.Root, Rel: "a.go", Line: 3, Col: 1, Msg: "vet: Bad  Line", Source: "go"},
		{Root: alpha.Root, Rel: "a.go", Line: 3, Col: 1, Msg: "something else", Source: "go"},
	})
	list, errs, _ := a.Probs().ProblemList()
	if len(list) != 3 || errs != 3 {
		t.Errorf("去重后应剩 3 条：%d 条 %d 个错误 %+v", len(list), errs, list)
	}

	// 改掉 BAD：那条没了
	da.Buf.Edit(text.Edit{Start: strings.Index(da.Buf.String(), "BAD"), End: strings.Index(da.Buf.String(), "BAD") + 3, Text: "ok"})
	a.LSP().SyncLSP(da)
	wait("改好了", func() bool { return len(lspProbs(a)) == 1 })

	// 移除 beta：folder 和问题都去掉
	a.Ed().RemoveDoc(db)
	a.Repos().removeRepo(a.Ws.Repos[1])
	wait("beta 的问题没了", func() bool { return len(lspProbs(a)) == 0 })
	wait("folder 去掉", func() bool { return !slices.Contains(sp.Servers()[0].Folders(), beta.Root) })

	// 崩了：清掉
	da.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// BAD\n"})
	a.LSP().SyncLSP(da)
	wait("又有了", func() bool { return len(lspProbs(a)) == 1 })
	sp.Servers()[0].Crash()
	wait("崩了清掉", func() bool { return len(lspProbs(a)) == 0 })
	if in, _ := lspStatus(a); in.State != lsp.Failed {
		t.Errorf("崩了之后：%v", in.State)
	}
}

// 关窗口：退订、关掉它的文档；换工作区：旧的回调作废，新的标签重新登记。
func TestLSPDetachAndSwitch(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	readyIn(t, a, wait, sp, d, d.Abs)

	// 换工作区（同一个）：Detach 之后旧的作用域作废，重新打开的标签重新登记
	old := wsScope(a)
	roots, err := workspaceRoots(a.Ws.WsPath)
	if err != nil {
		t.Fatal(err)
	}
	a.Space().switchTo(wsTarget{path: a.Ws.WsPath, roots: roots})
	if act := a.LSP().Activity(); old.Alive() || !wsScope(a).Alive() || act.Docs != 0 || act.Subscribed {
		t.Fatalf("换工作区应清掉登记：旧作用域还活着=%v %+v", old.Alive(), act)
	}
	wait("旧的关掉", func() bool { return len(sp.Servers()[0].Open()) == 0 })
	wait("仓库读好", func() bool { return len(a.Ws.Repos) == 3 })
	d = openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	wait("重新登记", func() bool { return len(sp.Live()) == 1 && slices.Contains(sp.Live()[0].Open(), lsp.FileURI(d.Abs)) })

	// 关标签：didClose
	a.Ed().RemoveDoc(d)
	wait("关标签", func() bool { return len(sp.Live()[0].Open()) == 0 })

	// 关窗口：退订
	d = openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	wait("又登记", func() bool { return len(sp.Live()[0].Open()) == 1 })
	a.Close()
	wait("关窗口", func() bool { return len(sp.Live()[0].Open()) == 0 })
	if act := a.LSP().Activity(); act.Subscribed || act.Docs != 0 {
		t.Error("关窗口应退订")
	}
}

// 不交给语言服务器的：编码会丢字的、GB18030 的、大文件。
func TestLSPExcluded(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	os.WriteFile(filepath.Join(alpha.Root, "gbk.go"), []byte("package a\n\n// \xc4\xe3\xba\xc3\xa3\xac\xca\xc0\xbd\xe7\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "lossy.go"), []byte("package a\n\n// \xff\xfe\x80 broken\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "big.go"), []byte("package a\n\n"+strings.Repeat("// 填充\n", lspBig/10+1)), 0o644)
	alpha.Write("ok.go", "package a\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	for _, rel := range []string{"gbk.go", "lossy.go", "big.go"} {
		d := openSynced(t, a, wait, a.Ws.Repos[0], rel)
		if len(a.LSP().ServersOf(d)) != 0 {
			t.Errorf("%s（enc=%s lossy=%v broken=%v big=%v）不该交给语言服务器", rel, d.Enc, d.Lossy, d.Broken, d.Big)
		}
	}
	if len(sp.Servers()) != 0 {
		t.Error("一个能交的都没有，不该起进程")
	}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "ok.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	if got := sp.Servers()[0].Open(); len(got) != 1 {
		t.Errorf("只该交 ok.go：%v", got)
	}
}

// 设置：命令面板里开关；关掉时清掉问题、关掉登记；改空闲时长套到 Manager 上。
func TestLSPToggle(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a // BAD\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := newTestApp(t, ws)
	t.Cleanup(func() { a.Close(); a.LSP().LSPManager().StopAll(time.Second) })
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	if a.LSP().LSPOn(langserver.Gopls) || Find("lsp.toggle.gopls").Checked(a) {
		t.Fatal("默认关着")
	}
	a.Exec("lsp.toggle.gopls")
	if !a.LSP().LSPOn(langserver.Gopls) || !Find("lsp.toggle.gopls").Checked(a) {
		t.Fatal("命令面板里打开")
	}
	readyIn(t, a, wait, sp, d, d.Abs)
	wait("有问题", func() bool { return len(lspProbs(a)) == 1 })
	a.Exec("lsp.toggle.gopls")
	if a.LSP().LSPOn(langserver.Gopls) || len(lspProbs(a)) != 0 || len(a.LSP().ServersOf(d)) != 0 {
		t.Fatal("关掉应清掉问题和登记")
	}
	a.LSP().SyncLSP(d)
	if len(a.LSP().ServersOf(d)) != 0 {
		t.Fatal("关掉之后不再交")
	}
	wait("进程停掉", func() bool { return len(sp.Live()) == 0 })
	if len(a.W.Shared.Settings.LangServers) != 0 {
		t.Errorf("关掉后设置里不该留空项：%v", a.W.Shared.Settings.LangServers)
	}
}

// SyncLSP 每帧对每个看得见的标签跑：200 个登记过的标签一帧的开销要很小。
func TestLSPSyncCost(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for i := range 200 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("f%03d.go", i)), []byte("package a\n"), 0o644)
	}
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	ents, _ := os.ReadDir(root)
	var ds []*docs.Doc
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".go") {
			d := a.Ed().OpenFile(a.Ws.Repos[0], e.Name(), true)
			ds = append(ds, d)
		}
	}
	wait("都读好", func() bool {
		for _, d := range ds {
			if d.Buf == nil || d.Loading {
				return false
			}
		}
		return true
	})
	for _, d := range ds {
		a.LSP().SyncLSP(d)
	}
	wait("都交过去", func() bool { return len(sp.Live()) == 1 && len(sp.Live()[0].Open()) == len(ds) })
	start := testutil.CPUTime(t) // 不用墙上时间：机器忙时等核的那段会算进来
	const frames = 20
	for range frames {
		for _, d := range ds {
			a.LSP().SyncLSP(d)
		}
	}
	per := (testutil.CPUTime(t) - start) / frames
	if per > testutil.Budget(2*time.Millisecond) {
		t.Errorf("%d 个标签一帧 SyncLSP 用了 %v", len(ds), per)
	}
	t.Logf("%d 个标签一帧 SyncLSP %v", len(ds), per)
}

// 检查命令的问题和语言服务器的各记各的锚点：在上面加了几行、服务器按新的文字发了诊断，检查命令那条照样跟着它那段字挪，
// 不能按服务器那一版重新解释它的行号（落到别的行上）。
func TestLSPAnchorKeepsLintRows(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nvar x = 1\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	s := &a.W.Shared.Settings
	s.Shell, s.Linters = "/bin/sh", map[string]string{"Go": "printf 'a.go:5:6: helper unused\\n'; exit 1"}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "a.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	a.Probs().Lint(d)
	wait("检查完", func() bool {
		return len(a.Probs().LintRunning()) == 0 && len(lspProbs(a)) == 0 && func() bool {
			list, _, _ := a.Probs().ProblemList()
			return len(list) == 1
		}()
	})
	under := func() map[string]string {
		a.Probs().SyncProblems(d)
		out := map[string]string{}
		txt := d.Buf.String()
		for _, g := range d.Diagnostics() {
			out[g.Message] = txt[g.Start:g.End]
		}
		return out
	}
	if got := under(); got["helper unused"] != "helper" {
		t.Fatalf("检查完：%q", got)
	}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// BAD\n// more\n"})
	a.LSP().SyncLSP(d)
	wait("服务器报了新的", func() bool { return len(lspProbs(a)) == 1 })
	if got := under(); got["helper unused"] != "helper" || got["bad line"] != "BAD" {
		t.Fatalf("服务器发了诊断以后：%q", got)
	}
}

// ⌘点跳到定义：编辑器在点的那一下先叫 GoToDefinition（标签的光标还在原处），输入处理完才把光标挪到点的位置。
// 回复到的时候光标已经在点的地方，这不算"移走了"，第一次点就要跳（以前要点第二次）。
func TestLSPDefinitionCmdClick(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{Mode: lsptest.Slow, Delay: 100 * time.Millisecond}, false)
	a, wait := lspApp(t, ws)
	a.W.Proc.LSPTimeout = 5 * time.Second
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d)
	off := cursorAt(t, d, "helper()", 1)
	d.Select(0, 0) // 光标在别处
	a.LSP().GoToDefinition(d, off)
	d.Select(off, off) // 编辑器随后把点的位置交给标签
	wait("第一次点就跳到 helper 的定义", func() bool { return d.CaretPos().Line == 6 })

	// 等的时候又挪到别处：照旧作废
	d.Select(0, 0)
	n := sp.Servers()[0].Count(lsp.MethodDefinition)
	a.LSP().GoToDefinition(d, off)
	d.Select(off, off)
	d.Select(3, 3)
	wait("回复到了", func() bool { return sp.Servers()[0].Count(lsp.MethodDefinition) > n })
	deadline := time.Now().Add(testutil.Budget(500 * time.Millisecond))
	wait("等一会儿", func() bool { return time.Now().After(deadline) })
	if d.Caret() != 3 {
		t.Errorf("挪走了不该跳，光标在 %d", d.Caret())
	}
}
