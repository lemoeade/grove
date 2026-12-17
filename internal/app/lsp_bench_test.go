package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/repo"
)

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
