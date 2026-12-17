package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// lspSafeOptions 是测试里默认的语言服务器选项（TestMain 里装上）：起不来任何进程，PATH 里什么都没有，
// 不跑用户的登录 shell。要假服务器的测试用 useFakeLSP 换掉。
func lspSafeOptions() lsp.Options {
	sp := lsptest.NewSpawner(lsptest.Config{})
	sp.FailWith(errors.New("测试里不起语言服务器"))
	return lsp.Options{Spawner: sp, Debounce: -1, StopTimeout: 200 * time.Millisecond,
		Env: func(context.Context) ([]string, error) { return []string{"PATH=/nonexistent"}, nil }}
}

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
	a, wait := newTestApp(t, ws)
	a.W.Shared.Settings.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	t.Cleanup(func() {
		a.Close()
		a.LSP().lspHub().stopAll(time.Second)
	})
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
		reg := a.Ws.lsps.docs[d.Buf]
		return reg != nil && reg.srv != nil && reg.srv.State() == lsp.Ready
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

func lspProbs(a *App) []problems.Problem {
	list, _, _ := a.Probs().ProblemList()
	var out []problems.Problem
	for _, q := range list {
		if q.Source == langserver.Gopls {
			out = append(out, q)
		}
	}
	return out
}

// 三个仓库共用一个 gopls 进程（每个仓库是一个 workspace folder）；不支持 folder 的服务器每个仓库根一个进程。
// 默认关着：没开时一个进程都不起。
func TestLSPOneProcessForRepos(t *testing.T) {
	for _, perRoot := range []bool{false, true} {
		t.Run(map[bool]string{false: "folders", true: "perRoot"}[perRoot], func(t *testing.T) {
			alpha, beta, gamma, ws := testutil.ThreeRepos(t)
			alpha.Write("a.go", "package a\n")
			beta.Write("b.go", "package beta\n")
			gamma.Write("g.go", "package gamma\n")
			sp, _ := useFakeLSP(t, lsptest.Config{}, perRoot)
			a, wait := lspApp(t, ws)
			var ds []*docs.Doc
			for i, rel := range []string{"a.go", "b.go", "g.go"} {
				ds = append(ds, openSynced(t, a, wait, a.Ws.Repos[i], rel))
			}
			for _, d := range ds {
				readyIn(t, a, wait, sp, d, d.Abs)
			}
			if perRoot {
				if n := len(sp.Servers()); n != 3 {
					t.Fatalf("不支持 folder：应每个仓库一个进程，起了 %d 个", n)
				}
				return
			}
			if n := len(sp.Servers()); n != 1 {
				t.Fatalf("应只起一个进程，起了 %d 个", n)
			}
			wait("三个 folder", func() bool { return len(sp.Servers()[0].Folders()) == 3 })
			if got := sp.Servers()[0].Folders(); !slices.Contains(got, beta.Root) || !slices.Contains(got, gamma.Root) {
				t.Errorf("folders：%v", got)
			}
			in, ok := a.LSP().LSPStatus()
			if !ok || !in.On || in.State != lsp.Ready || in.Folders != 3 || in.Docs != 3 || in.Pid == 0 {
				t.Errorf("LSPStatus：%+v %v", in, ok)
			}
		})
	}

	// 没开：不起
	_, _, _, ws := testutil.ThreeRepos(t)
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	os.WriteFile(filepath.Join(a.Ws.Repos[1].Root, "x.go"), []byte("package beta\n"), 0o644)
	d := openSynced(t, a, wait, a.Ws.Repos[1], "x.go")
	a.LSP().SyncLSP(d)
	if len(sp.Servers()) != 0 || a.Ws.lsps.docs[d.Buf] == nil || a.Ws.lsps.docs[d.Buf].srv != nil {
		t.Fatal("没开语言服务器不该起进程")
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
	b.Ws.lsps.own = a.LSP().lspHub()
	t.Cleanup(b.Close)
	e := b.Ed().OpenPath(ext)
	waitB("读好仓库外的", func() bool { return e.Buf != nil && !e.Loading })
	b.LSP().SyncLSP(e)
	if reg := b.Ws.lsps.docs[e.Buf]; reg == nil || reg.srv == nil || reg.root != "" {
		t.Fatal("仓库外的文件也该交给服务器（root 为空）")
	}
	readyIn(t, a, wait, sp, d, ext)
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().GoToDefinition(d, cursorAt(t, d, "Outside()", 1))
	wait("开仓库外的", func() bool { c := a.Ed().CurrentDoc(); return c.Abs == ext && c.Buf != nil && !c.Loading })
	o := a.Ed().CurrentDoc()
	if !o.Locked || o.Editable() || !o.ReadOnly() {
		t.Errorf("仓库外的定义应只读打开：locked=%v editable=%v ro=%v", o.Locked, o.Editable(), o.ReadOnly())
	}
	wait("跳到行", func() bool { return o.CaretPos().Line == 2 })
	if !strings.Contains(a.Ws.Toast, "outside.go") {
		t.Errorf("应提示只读打开：%q", a.Ws.Toast)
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
			return a.Ed().CurrentDoc() == d && d.CaretPos().Line == 6 && !a.LSP().defPending() && a.Ws.lsps.defWait == nil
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
		wait("找不到", func() bool { a.LSP().SyncLSP(d); r := a.Ws.lsps.docs[d.Buf]; return r.srv.State() == lsp.Missing })
		jumped(t, a, wait, d)
		wait("记一次", func() bool { return len(a.W.Output) > 0 })
		a.LSP().LSPStop("")
		a.LSP().LSPRestart(langserver.Gopls) // 重启后又找不到：不再记
		wait("又找不到", func() bool { a.LSP().SyncLSP(d); r := a.Ws.lsps.docs[d.Buf]; return r.srv.State() == lsp.Missing })
		n := 0
		for _, e := range a.W.Output {
			if strings.Contains(e.Title, "gopls") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("找不到应只记一次，记了 %d 次", n)
		}
		if in, _ := a.LSP().LSPStatus(); in.State != lsp.Missing || in.Install == "" {
			t.Errorf("状态：%+v", in)
		}

		// 装好了再重启：起来了，不再标着找不到（以前标记一直留着，空闲关掉后又显示"找不到"和安装命令）
		env, _ := System.LSPOptions().Env(context.Background())
		bin := filepath.Join(strings.TrimPrefix(env[0], "PATH="), langserver.Gopls)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		a.LSP().LSPRestart(langserver.Gopls)
		wait("装好后起来", func() bool { a.LSP().SyncLSP(d); r := a.Ws.lsps.docs[d.Buf]; return r.srv.State() == lsp.Ready })
		if a.LSP().lspHub().missing[langserver.Gopls] {
			t.Error("起来了还标着找不到")
		}
		// 又卸掉了：再起时照样标上找不到，输出栏也不再记
		os.Remove(bin)
		a.LSP().LSPRestart(langserver.Gopls)
		wait("又找不到", func() bool { a.LSP().SyncLSP(d); r := a.Ws.lsps.docs[d.Buf]; return r.srv.State() == lsp.Missing })
		if in, _ := a.LSP().LSPStatus(); in.State != lsp.Missing {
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

	var got *Hover
	if h := a.LSP().LSPHover(d, off, func(h *Hover) { got = h }); h != nil {
		t.Fatal("第一次应先发请求")
	}
	wait("悬停回来", func() bool { return got != nil })
	if got.Code != "func helper()" || got.Source != langserver.Gopls || got.Loc != "" || d.Buf.String()[got.Start:got.End] != "helper" {
		t.Fatalf("悬停：%+v", got)
	}
	if h := a.LSP().LSPHover(d, off, nil); h == nil || h.Code != got.Code {
		t.Fatal("再悬停应用缓存")
	}

	// 等的时候改了：丢掉
	got = nil
	n := sp.Servers()[0].Count(lsp.MethodHover)
	a.LSP().LSPHover(d, cursorAt(t, d, "main()", 1), func(h *Hover) { got = h })
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "\n"})
	wait("回复到了", func() bool { return sp.Servers()[0].Count(lsp.MethodHover) > n })
	deadline := time.Now().Add(testutil.Budget(600 * time.Millisecond))
	wait("等一会儿", func() bool { return time.Now().After(deadline) })
	if got != nil {
		t.Error("内容变了的回复不该交给界面")
	}

	// 设置里关了悬停：不问
	a.W.Shared.Settings.NoHoverDef = true
	if a.LSP().LSPHover(d, off+1, func(*Hover) { t.Error("关了悬停还回调") }) != nil || a.Ws.lsps.hoverWait[lspHoverKey{d.Buf, d.Buf.Version(), off, a.Ws.lsps.docs[d.Buf]}] {
		t.Error("关了悬停不该发请求")
	}
}

// 悬停内容的 Markdown：第一个代码块是声明，其余去掉链接、强调；有上限。
func TestLSPHoverText(t *testing.T) {
	code, doc := lspHoverText(lsp.MarkupContent{Kind: "markdown", Value: "```go\nfunc Foo(x int) error\n```\n\n---\n\nFoo does **things** with _x_, see [Bar](https://x/y#Bar) and `baz`.\n\n## Notes\n\n```go\nFoo(1)\n```\n\\* not emphasis snake_case_name"})
	if code != "func Foo(x int) error" {
		t.Errorf("code：%q", code)
	}
	want := "Foo does things with x, see Bar and baz.\n\nNotes\n\nFoo(1)\n* not emphasis snake_case_name"
	if doc != want {
		t.Errorf("doc：%q\n应为 %q", doc, want)
	}
	if _, doc := lspHoverText(lsp.MarkupContent{Kind: "plaintext", Value: "  plain *text*  "}); doc != "plain *text*" {
		t.Errorf("纯文本：%q", doc)
	}
	_, doc = lspHoverText(lsp.MarkupContent{Kind: "markdown", Value: strings.Repeat("长", 3000)})
	if len(doc) > lspHoverMax || !strings.HasSuffix(doc, "…") {
		t.Errorf("上限：%d", len(doc))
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
	if in, _ := a.LSP().LSPStatus(); in.State != lsp.Failed {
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
	a.Space().switchTo(a.Ws.WsPath, roots)
	if old.Alive() || !wsScope(a).Alive() || len(a.Ws.lsps.docs) != 0 || a.Ws.lsps.subbed {
		t.Fatalf("换工作区应清掉登记：旧作用域还活着=%v docs=%d", old.Alive(), len(a.Ws.lsps.docs))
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
	if a.Ws.lsps.subbed || len(a.Ws.lsps.docs) != 0 {
		t.Error("关窗口应退订")
	}
}

// 不交给语言服务器的：编码会丢字的、GB18030 的、大文件。
func TestLSPExcluded(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	os.WriteFile(filepath.Join(alpha.Root, "gbk.go"), []byte("package a\n\n// \xc4\xe3\xba\xc3\xa3\xac\xca\xc0\xbd\xe7\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "lossy.go"), []byte("package a\n\n// \xff\xfe\x80 broken\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "big.go"), []byte("package a\n\n"+strings.Repeat("// 填充\n", lspMaxBytes/10+1)), 0o644)
	alpha.Write("ok.go", "package a\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	for _, rel := range []string{"gbk.go", "lossy.go", "big.go"} {
		d := openSynced(t, a, wait, a.Ws.Repos[0], rel)
		if reg := a.Ws.lsps.docs[d.Buf]; reg == nil || reg.srv != nil {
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
	t.Cleanup(func() { a.Close(); a.LSP().lspHub().stopAll(time.Second) })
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
	if a.LSP().LSPOn(langserver.Gopls) || len(lspProbs(a)) != 0 || a.Ws.lsps.docs[d.Buf] != nil && a.Ws.lsps.docs[d.Buf].srv != nil {
		t.Fatal("关掉应清掉问题和登记")
	}
	a.LSP().SyncLSP(d)
	if reg := a.Ws.lsps.docs[d.Buf]; reg == nil || reg.srv != nil {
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
	start := time.Now()
	const frames = 20
	for range frames {
		for _, d := range ds {
			a.LSP().SyncLSP(d)
		}
	}
	per := time.Since(start) / frames
	if per > testutil.Budget(2*time.Millisecond) {
		t.Errorf("%d 个标签一帧 SyncLSP 用了 %v", len(ds), per)
	}
	t.Logf("%d 个标签一帧 SyncLSP %v", len(ds), per)
}

// 每个根一个进程的服务器（clangd、自定义的）为仓库外的文件起了个根为 "" 的进程：它的状态变了只清仓库外文件的问题，
// 不清各仓库的（以前 "" 当成“全部”）；共用一个进程的服务器状态变了照旧全清。
func TestLSPClearRootless(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	outside := filepath.Join(t.TempDir(), "stdio.h")
	put := func() {
		for _, f := range []struct{ abs, root, rel string }{
			{filepath.Join(alpha.Root, "a.c"), alpha.Root, "a.c"},
			{filepath.Join(beta.Root, "b.c"), beta.Root, "b.c"},
			{outside, "", filepath.ToSlash(outside)},
		} {
			a.Probs().LSPReplace("clangd", f.abs, f.root, f.rel, []problems.Problem{{Line: 1, Col: 1, Msg: "bad", Source: "clangd"}})
		}
	}
	roots := func() []string {
		var out []string
		list, _, _ := a.Probs().ProblemList()
		for _, p := range list {
			out = append(out, p.Root)
		}
		slices.Sort(out)
		return out
	}
	put()
	if got := roots(); len(got) != 3 {
		t.Fatalf("放进去的：%q", got)
	}
	a.LSP().lspChanged(lsp.Status{Name: "clangd", State: lsp.Starting})
	if got, want := roots(), []string{alpha.Root, beta.Root}; !slices.Equal(got, want) {
		t.Errorf("仓库外的进程重启后剩 %q，应是 %q", got, want)
	}
	a.LSP().lspChanged(lsp.Status{Name: "clangd", Root: beta.Root, State: lsp.Stopped})
	if got, want := roots(), []string{alpha.Root}; !slices.Equal(got, want) {
		t.Errorf("beta 的进程停了后剩 %q，应是 %q", got, want)
	}
	put()
	a.LSP().lspChanged(lsp.Status{Name: "clangd", Shared: true, State: lsp.Failed})
	if got := roots(); len(got) != 0 {
		t.Errorf("共用进程崩了应全清：%q", got)
	}
}

// 设置里换了 Shell，下次用 Manager 时就套上（"重启"按新 shell 的 PATH 找服务器），不用重开 Grove。
func TestLSPShellSetting(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.LSP().LSPManager()
	a.W.Shared.Settings.Shell = "/opt/fish"
	a.LSP().LSPManager()
	if got := a.LSP().lspHub().shell; got != "/opt/fish" {
		t.Errorf("Shell 没套到语言服务器上：%q", got)
	}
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

// lsp.go & wordcomplete.go：lspRelease / lspSweep 在 lsps.docs 为空时仍彻底释放 ticks / outline / hovers / words / anchors，
// 且 docWords 使用紧凑独立字符串不钉住整篇 d.Buf.String()。
func TestLSPReleaseAndSweep(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("big.go", "package p\n\nfunc AlphaSymbol() {}\n"+strings.Repeat("// filler comment line\n", 500))
	alpha.Commit("init")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	d := a.Ed().OpenFile(r, "big.go", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })

	// 12a. docWords 提取的词应来自独立的紧凑 backing string，不指向原始大字符串
	raw := d.Buf.String()
	words := a.LSP().docWords(d)
	if !slices.Contains(words, "AlphaSymbol") {
		t.Fatalf("docWords 未提取 AlphaSymbol：%v", words)
	}
	rawStart := uintptr(unsafe.Pointer(unsafe.StringData(raw)))
	rawEnd := rawStart + uintptr(len(raw))
	for _, w := range words {
		p := uintptr(unsafe.Pointer(unsafe.StringData(w)))
		if p >= rawStart && p < rawEnd {
			t.Fatalf("词 %q 仍指向原始缓冲字符串", w)
		}
	}

	// 12b. 在 lsps.docs 为空的情况下填满各项缓存，关闭标签经 lspRelease 必须全部释放
	ls := &a.Ws.lsps
	populate := func(doc *docs.Doc) {
		ls.ticks = map[*docs.Doc]*lspTick{doc: {buf: doc.Buf}}
		ls.outline = map[*text.Buffer]*lspOutline{doc.Buf: {}}
		ls.hovers = []lspHoverHit{{key: lspHoverKey{buf: doc.Buf}}}
		ls.hoverWait = map[lspHoverKey]bool{{buf: doc.Buf}: true}
		ls.hoverWant = lspHoverKey{buf: doc.Buf}
		ls.words.docs = map[*docs.Doc]wordList{doc: {ver: doc.Buf.Version(), words: []string{"AlphaSymbol"}}}
		ls.words.offer = &wordOffer{d: doc}
		ls.compl.d, ls.compl.buf = doc, doc.Buf
		ls.sig.d, ls.sig.buf = doc, doc.Buf
		a.Probs().SetLint(r.Root, "Go", []problems.Problem{{Root: r.Root, Rel: "big.go", Line: 1, Col: 1, Sev: text.SeverityError, Msg: "x"}})
		a.Probs().SyncProblems(doc)
	}
	populate(d)
	a.Ed().RemoveDoc(d) // RemoveDoc 会调 lspRelease(d)
	if len(ls.ticks) != 0 || len(ls.outline) != 0 || len(ls.hovers) != 0 || len(ls.hoverWait) != 0 ||
		ls.hoverWant.buf != nil || len(ls.words.docs) != 0 || ls.words.offer != nil ||
		ls.compl.buf != nil || ls.sig.buf != nil {
		t.Fatalf("lspRelease 未清净缓存：ticks=%d outline=%d hovers=%d words=%d offer=%v compl=%v sig=%v",
			len(ls.ticks), len(ls.outline), len(ls.hovers), len(ls.words.docs), ls.words.offer, ls.compl.buf, ls.sig.buf)
	}

	// 12c. lspSweep 在 len(ls.docs) == 0 时也必须扫掉已关闭标签的 ticks / outline / hovers / words.docs
	orphan := docs.NewFile(r.Root, "big.go")
	orphan.Buf = text.NewBuffer("package p\n")
	ls.docs = nil
	ls.ticks = map[*docs.Doc]*lspTick{orphan: {buf: orphan.Buf}}
	ls.outline = map[*text.Buffer]*lspOutline{orphan.Buf: {}}
	ls.hovers = []lspHoverHit{{key: lspHoverKey{buf: orphan.Buf}}}
	ls.words.docs = map[*docs.Doc]wordList{orphan: {words: []string{"foo"}}}
	ls.words.offer = &wordOffer{d: orphan}
	ls.swept = time.Time{}
	a.LSP().lspSweep()
	if len(ls.ticks) != 0 || len(ls.outline) != 0 || len(ls.hovers) != 0 || len(ls.words.docs) != 0 || ls.words.offer != nil {
		t.Fatalf("lspSweep 在 docs 为空时未清净缓存：ticks=%d outline=%d hovers=%d words=%d offer=%v",
			len(ls.ticks), len(ls.outline), len(ls.hovers), len(ls.words.docs), ls.words.offer)
	}
}

// lsp.go & format.go：resolveLSPLocations UTF-8 截断、lspDiagHome 放行 ..env、fish shell 引号转义。
func TestLSPTargetsDiagHomeAndShellQuote(t *testing.T) {
	r0 := testutil.NewRepo(t, "misc")
	longLine := strings.Repeat("中文", 100) + "\n" // 600 字节多字节 UTF-8
	r0.Write("utf8.go", longLine)
	r0.Write("..env", "SECRET=1\n")
	r0.Commit("init")

	ts := resolveLSPLocations([]lsp.Location{{
		URI:   lsp.FileURI(filepath.Join(r0.Root, "utf8.go")),
		Range: lsp.Range{Start: lsp.Position{Line: 0, Character: 0}},
	}}, lsp.UTF8, nil, lspMaxTargets)
	if len(ts) != 1 || !utf8.ValidString(ts[0].text) || len(ts[0].text) > 160 || !strings.HasSuffix(ts[0].text, "…") {
		t.Fatalf("resolveLSPLocations UTF-8 截断异常：%q (valid=%v len=%d)", ts[0].text, utf8.ValidString(ts[0].text), len(ts[0].text))
	}

	a, _ := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	envAbs := filepath.Join(r.Root, "..env")
	root, rel, ok := a.LSP().lspDiagHome(lsp.Diagnostics{Root: r.Root, Path: envAbs}, envAbs)
	if !ok || root != r.Root || rel != "..env" {
		t.Fatalf("lspDiagHome 误拒 ..env：root=%q rel=%q ok=%v", root, rel, ok)
	}

	// fish shell 格式化命令应对 \ 和 ' 做 fish 风格转义
	a.W.Shared.Settings.Shell = "/opt/homebrew/bin/fish"
	d := docs.NewFile(r.Root, `evil\';echo pwned;'.go`)
	d.Buf = text.NewBuffer("package a\n")
	a.W.Shared.Settings.Formatters = map[string]string{"纯文本": "fmt-tool {file}"}
	cmd, why := a.LSP().formatCommand(d)
	if why != "" {
		t.Fatalf("formatCommand 失败：%q", why)
	}
	if !strings.Contains(cmd, `\\\'`) {
		t.Fatalf("fish shell 未转义反斜杠与单引号：%s", cmd)
	}
}
