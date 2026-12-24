package app

import (
	"hash/maphash"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/procs"
	"github.com/lemoeade/grove/internal/testutil"
)

// fakeConn 是不接 shell 的终端连接：读一直等到关，写的扔掉。
type fakeConn struct{ r *io.PipeReader }

func (f fakeConn) Read(p []byte) (int, error)  { return f.r.Read(p) }
func (f fakeConn) Write(p []byte) (int, error) { return len(p), nil }
func (f fakeConn) Close() error                { return f.r.Close() }

// fakeTerm 给一格装上一个不起 shell 的终端（选项照常是 paneOptions 的），假装是进程 pid。
func fakeTerm(t *testing.T, a *App, r *Repo, p *TermPane, pid int) {
	t.Helper()
	p.gen.Cancel()
	opts := a.Term().paneOptions(r, p, p.gen.Count(), r.Root)
	pr, pw := io.Pipe()
	opts.Conn, opts.Command, opts.Dir, opts.Env = fakeConn{pr}, nil, "", nil
	term, err := terminal.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pw.Close()
		term.Close()
	})
	p.Term, p.shell = term, procs.Known(pid)
}

// 终端在工作树 B 的目录里跑着 agent → B 上有，主工作树上没有。前台命令在名单里（默认的、设置里加的）时按最近 10 秒有没有输出
// 分运行中 / 空闲，几个终端取最忙的；响铃（BEL / OSC 9 / OSC 777）什么都不标，点进那一格也不改它的状态。
// 钟和前台命令都是换的，不起 shell 也不起 agent。
func TestWtAgent(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true} // 后台轮询不起：前台命令由测试给
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读完状态", idle(r))
	clock := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	a.W.Host.clock = func() time.Time { return clock }

	wtB := t.TempDir()
	main := Worktree{Worktree: git.Worktree{Path: r.Root, Main: true}}
	b := Worktree{Worktree: git.Worktree{Path: wtB}}

	_, tab1, p1 := a.Term().ActivePane()
	a.Term().NewTerminal(r, "")
	_, tab2, p2 := a.Term().ActivePane()
	if tab1 == tab2 || p1 == p2 {
		t.Fatal("没开出第二个终端标签")
	}
	fakeTerm(t, a, r, p1, 900001)
	fakeTerm(t, a, r, p2, 900002)
	a.Ws.Term.focused = true // 键盘在第二个标签（p2）

	feed := func(p *TermPane, s string) {
		p.Term.Feed([]byte(s))
		wait("回调跑完", func() bool { return true })
	}
	feed(p1, "\x1b]7;file://localhost"+wtB+"\x07") // p1 cd 到了 B
	for _, seq := range []string{"\a", "\x1b]9;问你\x07", "\x1b]777;notify;Claude;问你\x07"} {
		if feed(p1, seq); a.Term().WtAgent(r, b).State != AgentNone || a.Term().TabAgent(tab1) != AgentNone {
			t.Fatalf("%q 之后 B：%+v", seq, a.Term().WtAgent(r, b))
		}
	}

	// 运行中 / 空闲：前台是 claude，有输出的 10 秒内运行中，之后空闲
	note := func(p *TermPane, job string, run bool) {
		a.Term().noteAgents([]agentJob{{p: p, shell: p.shell, job: job, run: run}})
	}
	p1.paneOutput(clock)
	note(p1, "claude", true)
	if s := a.Term().WtAgent(r, b); s.State != AgentRunning || s.Pane != p1 || s.Tab != tab1 || s.Repo != r || !s.RunSince.Equal(clock) {
		t.Fatalf("claude 在输出：%+v", s)
	}
	if s := a.Term().WtAgent(r, main); s.State != AgentNone {
		t.Fatalf("主工作树：%+v", s)
	}
	if a.Term().TabAgent(tab1) != AgentRunning || a.Term().TabAgent(tab2) != AgentNone {
		t.Fatalf("标签：%v %v", a.Term().TabAgent(tab1), a.Term().TabAgent(tab2))
	}
	a.Term().GoToPane(r, tab1, p1) // 跳到那个终端：切过去，状态不变
	if TermsOf(r).Sel != 0 || a.Term().CurTermTab(r) != tab1 || a.Term().PaneAgent(p1) != AgentRunning {
		t.Fatalf("跳过去之后 TermSel=%d，状态 %v", TermsOf(r).Sel, a.Term().PaneAgent(p1))
	}
	clock = clock.Add(9 * time.Second)
	if a.Term().PaneAgent(p1) != AgentRunning {
		t.Fatal("9 秒还该是运行中")
	}
	clock = clock.Add(2 * time.Second)
	if s := a.Term().WtAgent(r, b); s.State != AgentIdle {
		t.Fatalf("11 秒没输出：%+v", s)
	}
	// 不在名单里的不算；设置里加上就算
	note(p1, "goose", false)
	if a.Term().WtAgent(r, b).State != AgentNone {
		t.Fatal("goose 不在名单里")
	}
	a.W.Shared.Settings.AgentNames = "amp, goose"
	if a.Term().WtAgent(r, b).State != AgentIdle {
		t.Fatal("设置里加了 goose")
	}
	// 一个工作树几个终端：运行中 > 空闲
	feed(p2, "\x1b]7;file://localhost"+wtB+"\x07")
	p2.paneOutput(clock)
	note(p2, "codex", true)
	if s := a.Term().WtAgent(r, b); s.State != AgentRunning || s.Pane != p2 {
		t.Fatalf("运行中该压过空闲：%+v", s)
	}
}

// 关掉的、shell 退了的格要从后台轮询的表里拿掉：表空了轮询才停（不然每 2 秒看一次、跑到关窗口），
// 关掉的终端也不再被表拿着。
func TestAgentsDropClosedPanes(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true} // 后台轮询不起，只看交给它的表
	r := a.Ws.Repos[0]
	tm := a.Term()
	_, tab1, p1 := tm.ActivePane()
	tm.NewTerminal(r, "")
	_, tab2, p2 := tm.ActivePane()
	if tab1 == tab2 || p1 == p2 {
		t.Fatal("没开出第二个终端标签")
	}
	fakeTerm(t, a, r, p1, 900011)
	fakeTerm(t, a, r, p2, 900012)
	tm.syncAgents()
	table := func() []*TermPane {
		ap := a.Ws.Term.agents
		ap.mu.Lock()
		defer ap.mu.Unlock()
		var ps []*TermPane
		for _, j := range ap.panes {
			ps = append(ps, j.p)
		}
		return ps
	}
	if got := table(); len(got) != 2 {
		t.Fatalf("两格都该在表里：%d", len(got))
	}

	tm.closeTab(r, tab2) // 关标签
	if got := table(); len(got) != 1 || got[0] != p1 {
		t.Fatalf("关掉的格还在表里：%d", len(got))
	}

	// shell 退了（OnExit 在终端的 goroutine 上，回主线程记）
	tm.paneOptions(r, p1, p1.gen.Count(), r.Root).OnExit(1)
	wait("记下退出", func() bool { return p1.Exited })
	if got := table(); len(got) != 0 {
		t.Fatalf("退了的格还在表里：%d", len(got))
	}
}

// shell 退了的格上没有 agent：工作树行、标签上不能一直挂着“运行中”。
func TestExitedPaneNoAgent(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true}
	r := a.Ws.Repos[0]
	tm := a.Term()
	main := Worktree{Worktree: git.Worktree{Path: r.Root, Main: true}}
	_, tab, p := tm.ActivePane()
	fakeTerm(t, a, r, p, 900021)
	p.paneOutput(tm.now())
	tm.noteAgents([]agentJob{{p: p, shell: p.shell, job: "claude", run: true}})
	if s := tm.WtAgent(r, main); s.State != AgentRunning || s.Pane != p {
		t.Fatalf("claude 在输出：%+v", s)
	}
	p.Exited = true
	if k := tm.PaneAgent(p); k != AgentNone {
		t.Fatalf("退了的格还是 %v", k)
	}
	if k := tm.TabAgent(tab); k != AgentNone {
		t.Fatalf("标签还是 %v", k)
	}
	if s := tm.WtAgent(r, main); s.State != AgentNone || s.Pane != nil {
		t.Fatalf("工作树上还是 %+v", s)
	}
}

// 终端的指纹：有输出就变，没输出不变；滚上去看的时候连回滚一起算，新的输出照样认得出。
func TestScreenSig(t *testing.T) {
	in, out := net.Pipe()
	t.Cleanup(func() { out.Close() })
	term, err := terminal.New(terminal.Options{Conn: in})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	seed := maphash.MakeSeed()
	changes := func(what string, all bool) {
		t.Helper()
		was := screenSig(seed, term)
		if again := screenSig(seed, term); again != was {
			t.Errorf("%s：没输出，指纹变了", what)
		}
		term.Feed([]byte("more\r\n"))
		now := screenSig(seed, term)
		if now.hash == was.hash || now.all != all || was.all != all {
			t.Errorf("%s：输出了一行，%+v → %+v", what, was, now)
		}
	}
	changes("空屏", false)
	term.Feed([]byte(strings.Repeat("more\r\n", 200)))
	changes("屏幕上的字都一样，只有总行数变", false)
	term.ScrollToRow(3)
	changes("滚上去了", true)
}
