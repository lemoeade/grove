package app

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// BenchmarkLSPComplEntries2000 测从 2,000 条 lsp.CompletionItem 里挑出前 200 条并展开片段的开销。
func BenchmarkLSPComplEntries2000(b *testing.B) {
	const total = 2000
	items := make([]lsp.CompletionItem, total)
	for i := range total {
		// 伪打乱 sortText 顺序，覆盖真实排序/堆选择
		order := (i*73 + 19) % total
		it := lsp.CompletionItem{
			Label:      fmt.Sprintf("SymbolName_%04d", i),
			Detail:     "func(ctx context.Context, v int) error",
			SortText:   fmt.Sprintf("%04d_SymbolName_%04d", order, i),
			InsertText: fmt.Sprintf("SymbolName_%04d", i),
			Kind:       lsp.CompletionFunction,
		}
		if i%10 == 0 {
			it.Snippet = true
			it.InsertText = fmt.Sprintf("SymbolName_%04d(${1:ctx}, ${2:v})", i)
		}
		if i%5 == 0 {
			it.Documentation = lsp.MarkupContent{
				Kind:  "markdown",
				Value: "Simple plain description without fences or links.",
			}
		}
		items[i] = it
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		ents := lspComplEntries(items, nil, "\t", "\t")
		sink += len(ents)
	}
	if sink == 0 {
		b.Fatal("unexpected zero sink")
	}
}

// BenchmarkSyncLSPEditKeystroke 测已登记文档在版本递增按键时 SyncLSP 的开销。
func BenchmarkSyncLSPEditKeystroke(b *testing.B) {
	sp, clock := lsptest.NewSpawner(lsptest.Config{}), lsptest.NewClock()
	env := lsptest.Env(b, langserver.Gopls)
	oldOpt := System.LSPOptions
	System.LSPOptions = func() lsp.Options {
		return lsp.Options{
			Spawner:     sp,
			Env:         env,
			Clock:       clock,
			Debounce:    150 * time.Millisecond,
			StopTimeout: 200 * time.Millisecond,
			InitTimeout: 2 * time.Second,
		}
	}
	b.Cleanup(func() { System.LSPOptions = oldOpt })

	dir := b.TempDir()
	a, err := New("", b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	a.W.Update = func(fn func()) {}
	a.W.Shared.Settings.LangServers = map[string]workspace.LangServer{
		langserver.Gopls: {On: true},
	}
	b.Cleanup(func() {
		a.Close()
		a.LSP().lspHub().stopAll(time.Second)
	})

	r := repo.New(dir)
	r.Name = "bench"
	a.Ws.Repos = append(a.Ws.Repos, r)

	d := docs.NewFile(dir, "main.go")
	d.Enc = textenc.UTF8
	d.Buf = text.NewBuffer("package main\n\nfunc main() {\n\tprintln(1)\n}\n")
	d.Buf.SetLanguage(text.LanguageFor("main.go"))
	a.Ed().addDoc(d, true)

	a.LSP().SyncLSP(d)
	// 等假服务器就绪，确保已进入稳态登记
	deadline := time.Now().Add(3 * time.Second)
	for {
		reg := a.Ws.lsps.docs[d.Buf]
		if reg != nil && reg.srv != nil && reg.srv.State() == lsp.Ready {
			break
		}
		if time.Now().After(deadline) {
			var st lsp.State
			if reg != nil && reg.srv != nil {
				st = reg.srv.State()
			}
			b.Fatalf("等待假服务器就绪超时：reg=%v srv=%v state=%v specs=%d eligible=%v lang=%q",
				reg != nil, reg != nil && reg.srv != nil, st, len(a.Ws.lsps.specs), lspEligible(d), problems.LangName(d))
		}
		time.Sleep(time.Millisecond)
	}
	// 防止后台 sweep 触发
	a.Ws.lsps.swept = time.Now().Add(time.Hour)
	lm := a.LSP()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		a.Ws.lsps.docs[d.Buf].ver = d.Buf.Version() - 1
		lm.SyncLSP(d)
	}
	_ = context.Background()
}

// BenchmarkWtAgentFrame 测 10 个工作树 × 8 个终端格在一帧内查询 TabAgent 与 WtAgent 的开销。
func BenchmarkWtAgentFrame(b *testing.B) {
	a, err := New("", b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)
	a.Ws.Term.agents = &agentPoller{quit: true}
	a.W.Shared.Settings.AgentNames = "goose, amp"

	root := filepath.Join("/tmp", "bench-agent", "repo")
	r := repo.New(root)
	r.Name = "repo"
	wts := make([]Worktree, 10)
	for i := range wts {
		p := root
		if i > 0 {
			p = filepath.Join("/tmp", "bench-agent", fmt.Sprintf("wt-%02d", i))
		}
		wts[i] = Worktree{Worktree: git.Worktree{Path: p, Main: i == 0}, Real: p}
	}
	r.Wt.List = wts
	a.Ws.Repos = append(a.Ws.Repos, r)

	now := time.Now()
	a.W.Host.clock = func() time.Time { return now }

	// 4 个标签 × 每标签 2 分屏 = 8 格终端（多数空闲 shell，1 格运行 claude）
	rt := TermsOf(r)
	rt.inited = true
	var fakePanes []*TermPane
	for ti := range 4 {
		p1 := &TermPane{ID: ti*2 + 1, Term: new(terminal.Terminal), rdir: wts[ti*2].Path}
		p2 := &TermPane{ID: ti*2 + 2, Term: new(terminal.Terminal), rdir: wts[ti*2+1].Path}
		fakePanes = append(fakePanes, p1, p2)
		if ti == 0 {
			p1.job = "claude"
			p1.paneOutput(now.Add(-time.Second))
		} else if ti == 1 {
			p2.job = "zsh"
		}
		tab := &TermTab{
			Num: ti + 1,
			Root: &TermNode{
				Row:   true,
				Ratio: 0.5,
				A:     &TermNode{Leaf: p1},
				B:     &TermNode{Leaf: p2},
			},
			Active: p1,
		}
		rt.Tabs = append(rt.Tabs, tab)
	}
	b.Cleanup(func() {
		for _, p := range fakePanes {
			p.Term = nil
		}
	})

	tm := a.Term()
	b.ReportAllocs()
	b.ResetTimer()
	var sink AgentKind
	for range b.N {
		for _, tab := range rt.Tabs {
			sink += tm.TabAgent(tab)
		}
		for _, wt := range wts {
			sink += tm.WtAgent(r, wt).State
		}
	}
	if sink == 0 {
		b.Fatal("应命中至少一个运行中的 agent")
	}
}
