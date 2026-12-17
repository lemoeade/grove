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
	"github.com/lemoeade/grove/internal/testutil"
)

// fakeConn 是不接 shell 的终端连接：读一直等到关，写的扔掉。
type fakeConn struct{ r *io.PipeReader }

func (f fakeConn) Read(p []byte) (int, error)  { return f.r.Read(p) }
func (f fakeConn) Write(p []byte) (int, error) { return len(p), nil }
func (f fakeConn) Close() error                { return f.r.Close() }

// fakeTerm 给一格装上一个不起 shell 的终端（选项照常是 paneOptions 的：响铃、通知的回调都在），假装认领到进程号 pid。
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
	p.Term, p.pid = term, pid
}

// 终端在工作树 B 的目录里响铃（BEL / OSC 9 / OSC 777）→ B 上是"等你"，主工作树上没有；用户正看着的那一格响铃不算；
// 切进那一格就不再等你。前台命令在名单里（默认的、设置里加的）时按最近 10 秒有没有输出分运行中 / 空闲，等你压过运行中。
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
	feed(p1, "\x1b]7;file://localhost"+wtB+"\x07") // p1 cd 到了 B（OSC 7 的 BEL 是结束符，不算响铃）
	if s := a.Term().WtAgent(r, b); s.State != AgentNone {
		t.Fatalf("OSC 7 的结束符当成了响铃：%+v", s)
	}
	for _, seq := range []string{"\a", "\x1b]9;等你\x07", "\x1b]777;notify;Claude;等你\x07"} {
		p1.waitAt = time.Time{}
		feed(p1, seq)
		s := a.Term().WtAgent(r, b)
		if s.State != AgentWaiting || s.Pane != p1 || s.Tab != tab1 || s.Repo != r || !s.WaitSince.Equal(clock) {
			t.Fatalf("%q 之后 B：%+v", seq, s)
		}
		if m := a.Term().WtAgent(r, main); m.State != AgentNone {
			t.Fatalf("%q 之后主工作树：%+v", seq, m)
		}
	}
	if a.Term().TabAgent(tab1) != AgentWaiting || a.Term().TabAgent(tab2) != AgentNone {
		t.Fatalf("标签：%v %v", a.Term().TabAgent(tab1), a.Term().TabAgent(tab2))
	}

	feed(p2, "\a") // 正看着的那一格响铃不算
	if a.Term().PaneAgent(p2) != AgentNone {
		t.Fatal("正看着的格响铃记成了等你")
	}

	a.Term().GoToPane(r, tab1, p1) // 跳到那个终端：切过去，等你去掉
	if TermsOf(r).Sel != 0 || a.Term().CurTermTab(r) != tab1 || a.Term().PaneAgent(p1) != AgentNone {
		t.Fatalf("跳过去之后 TermSel=%d，状态 %v", TermsOf(r).Sel, a.Term().PaneAgent(p1))
	}
	feed(p1, "\a")
	if a.Term().PaneAgent(p1) != AgentNone {
		t.Fatal("跳过去之后用户正看着它，响铃不该算")
	}
	a.Term().SelectTermTab(r, 1) // 换到 p2，p1 再响
	feed(p1, "\a")
	if a.Term().WtAgent(r, b).State != AgentWaiting {
		t.Fatal("换走之后响铃没记上")
	}
	a.Term().FocusPane(r, p1) // 用户点进 p1
	if s := a.Term().WtAgent(r, b); s.State != AgentNone {
		t.Fatalf("聚焦之后还是 %+v", s)
	}

	// 运行中 / 空闲：前台是 claude，有输出的 10 秒内运行中，之后空闲
	note := func(p *TermPane, job string, run bool) {
		a.Term().noteAgents([]agentJob{{p: p, pid: p.pid, job: job, run: run}})
	}
	p1.paneOutput(clock)
	note(p1, "claude", true)
	if s := a.Term().WtAgent(r, b); s.State != AgentRunning || s.Pane != p1 || !s.RunSince.Equal(clock) {
		t.Fatalf("claude 在输出：%+v", s)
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
	// 一个工作树几个终端：等你 > 运行中 > 空闲
	feed(p2, "\x1b]7;file://localhost"+wtB+"\x07")
	p2.paneOutput(clock)
	note(p2, "codex", true)
	if s := a.Term().WtAgent(r, b); s.State != AgentRunning || s.Pane != p2 {
		t.Fatalf("运行中该压过空闲：%+v", s)
	}
	a.Ws.Term.focused = false
	feed(p1, "\a")
	if s := a.Term().WtAgent(r, b); s.State != AgentWaiting || s.Pane != p1 {
		t.Fatalf("等你该压过运行中：%+v", s)
	}
}

// 关掉的、shell 退了的格要从后台轮询的表里拿掉：表空了轮询才停（不然每 2 秒一次 ps -A 跑到关窗口），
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
	tm.paneOptions(r, p1, p1.gen.Count(), r.Root).OnExit(0)
	wait("记下退出", func() bool { return p1.Exited })
	if got := table(); len(got) != 0 {
		t.Fatalf("退了的格还在表里：%d", len(got))
	}
}

// shell 退了的格不算"等你"：响过的铃没人能应，工作树行、标签上不能一直挂着。
func TestExitedPaneNotWaiting(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true}
	r := a.Ws.Repos[0]
	tm := a.Term()
	main := Worktree{Worktree: git.Worktree{Path: r.Root, Main: true}}
	_, tab, p := tm.ActivePane()
	fakeTerm(t, a, r, p, 900021)
	p.Term.Feed([]byte("\a")) // 键盘不在终端里：记成等你
	wait("响铃记上", func() bool { return tm.PaneAgent(p) == AgentWaiting })
	if s := tm.WtAgent(r, main); s.State != AgentWaiting || s.Pane != p {
		t.Fatalf("响铃之后：%+v", s)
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

// 前台命令的名字：路径、Windows 的 .exe、登录 shell 的 - 去掉；node / bun / python 跑的脚本按脚本名。
func TestJobName(t *testing.T) {
	for _, c := range []struct {
		comm string
		args []string
		want string
	}{
		{"", []string{"/opt/homebrew/bin/claude"}, "claude"},
		{"", []string{"-zsh"}, "zsh"},
		{"", []string{"node", "/usr/local/bin/gemini"}, "gemini"},
		{"", []string{"node", "--no-warnings", "/x/opencode.js", "run"}, "opencode"},
		{"", []string{"python3", "-m"}, "python3"},
		{"", nil, "?"},
		{"zsh", []string{"-zsh"}, "zsh"},
		{"node", []string{"/usr/local/bin/node", "/usr/local/bin/gemini"}, "gemini"},
		{"node", []string{"claude"}, "claude"},                                       // 改了进程名（process.title）
		{"Python", []string{"/usr/bin/python3", "/x/bin/aider"}, "aider"},            // 框架里的 Python 跑的脚本
		{"Electron", []string{"/Applications/Visual", "Studio", "Code"}, "Electron"}, // 路径带空格
		{"averyveryverylon", []string{"/x/averyveryverylongname"}, "averyveryverylongname"},
		{"sleep", []string{"sleep", "30"}, "sleep"},
		{"claude.exe", nil, "claude"},
		{"CODEX.EXE", nil, "CODEX"},
		{"node.exe", []string{`C:\Program Files\nodejs\node.exe`, `C:\Users\u\codex.js`}, "codex"},
		{"python.exe", []string{"python.exe", "-u", `C:\tools\aider.py`}, "aider"},
		{"", []string{`C:\bin\gemini.exe`}, "gemini"},
	} {
		if got := jobName(c.comm, c.args); got != c.want {
			t.Errorf("%q %q → %q，要 %q", c.comm, c.args, got, c.want)
		}
	}
}

func TestParseProcs(t *testing.T) {
	out := "  PID  PGID TPGID UCOMM            ARGS\n" +
		"  577   577     0 Claude Helper (R /Applications/Claude.app/Contents/Frameworks/Claude Helper (Renderer).app/x --type=renderer\n" +
		"  900   900   950 zsh              -zsh\n" +
		"  950   950   950 node             node /x/claude.js\n" +
		"  951   950   950 中文名字 /x/中文名字 a\n" + // 补齐对不上：退回按空白切
		"\n"
	rows := parseProcs(out)
	if r := rows[577]; r.comm != "Claude Helper (R" || r.args[0] != "/Applications/Claude.app/Contents/Frameworks/Claude" || r.pgid != 577 {
		t.Errorf("577: %+v", r)
	}
	if r := rows[951]; r.comm != "中文名字" || len(r.args) != 2 || r.pgid != 950 || r.tpgid != 950 {
		t.Errorf("951: %+v", r)
	}
	if got := fgJob(rows, rows[900]); got != "claude" {
		t.Errorf("900 前台 %q，要 claude", got)
	}
	if got := fgJob(rows, rows[950]); got != "" {
		t.Errorf("950 自己就是前台，要空：%q", got)
	}
	if got := fgJob(rows, proc{pgid: 1, tpgid: 2}); got != "?" {
		t.Errorf("组长没了要 ?：%q", got)
	}
	if parseProcs("") != nil {
		t.Error("没有表头要 nil")
	}
}

func TestParseShellPGIDs(t *testing.T) {
	if rows := parseShellPGIDs("  PID  PGID TPGID\n  900   900   950\n  901   901   901\n"); len(rows) != 2 || rows[900].tpgid != 950 || rows[901].pgid != 901 {
		t.Fatalf("parseShellPGIDs = %+v", rows)
	}
	if fg := foregroundJobs(nil); fg != nil {
		t.Fatalf("foregroundJobs(nil) = %v, want nil", fg)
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
