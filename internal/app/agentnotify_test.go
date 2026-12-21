package app

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// notices 记下发出去、收回的系统通知（不碰真的通知中心）。
type notices struct {
	sync.Mutex
	sent    []Notice
	dropped []string
	err     error
}

func (n *notices) hook(a *App) {
	a.W.Proc.Notify = func(x Notice) error {
		n.Lock()
		defer n.Unlock()
		n.sent = append(n.sent, x)
		return n.err
	}
	a.W.Proc.Unnotify = func(id string) {
		n.Lock()
		defer n.Unlock()
		n.dropped = append(n.dropped, id)
	}
}

func (n *notices) count() (sent, dropped int) {
	n.Lock()
	defer n.Unlock()
	return len(n.sent), len(n.dropped)
}

// agentRig 是三个仓库的工作区：每个仓库一格不起 shell 的终端，钟、"窗口在最前面"都能拨，后台轮询不起。
type agentRig struct {
	a     *App
	wait  func(string, func() bool)
	clock time.Time
	front bool
	panes []*TermPane // 和 a.Ws.Repos 一一对应
	n     *notices
}

func newAgentRig(t *testing.T) *agentRig {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, wait := newTestApp(t, ws)
	g := &agentRig{a: a, wait: wait, clock: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC), n: &notices{}}
	a.Ws.Term.agents = &agentPoller{quit: true}
	a.W.Host.clock = func() time.Time { return g.clock }
	a.W.Host.front = func() bool { return g.front }
	g.n.hook(a)
	for i, r := range a.Ws.Repos {
		a.UseRepo(r)
		_, _, p := a.Term().ActivePane()
		fakeTerm(t, a, r, p, 910001+i)
		g.panes = append(g.panes, p)
	}
	return g
}

// work 让 p 上的 claude 从现在起输出 d 这么久再停：后台轮询看到它在跑，过了 agentQuiet 看到它停了。
func (g *agentRig) work(p *TermPane, d time.Duration) {
	note := func(run bool) {
		g.a.Term().noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: run}})
	}
	p.paneOutput(g.clock)
	note(true)
	g.clock = g.clock.Add(d)
	p.paneOutput(g.clock)
	g.clock = g.clock.Add(agentQuiet + time.Second)
	note(false)
}

// agent 干了一阵活停下来、用户没在看，就是等你，从最后一次输出算起；只闪了一下的（刚起来、失去焦点重画）不算，
// 用户看着它干完的不算，看到一半走开的从走开起算。切进去就不等了；自己又干起来的不算在等，闪一下的照旧在等。
func TestAgentStopped(t *testing.T) {
	g := newAgentRig(t)
	tm, r, p := g.a.Term(), g.a.Ws.Repos[0], g.panes[0]
	state := func(want AgentKind, what string) {
		t.Helper()
		if got := tm.PaneAgent(p); got != want {
			t.Fatalf("%s：%v，要 %v", what, got, want)
		}
	}
	g.a.UseRepo(r)
	g.front = true
	g.a.Ws.Term.focused = false // 窗口在前面，键盘不在终端里
	g.work(p, time.Second)
	state(AgentIdle, "只输出了一下")

	stop := g.clock.Add(20 * time.Second)
	g.work(p, 20*time.Second)
	state(AgentWaiting, "干了 20 秒停下")
	if !p.waitAt.Equal(stop) {
		t.Errorf("从 %v 起等，要 %v（停下来的时候）", p.waitAt, stop)
	}
	g.work(p, 0)
	state(AgentWaiting, "等着时重画了一下")
	p.paneOutput(g.clock)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: true}})
	g.clock = g.clock.Add(agentWorked)
	p.paneOutput(g.clock)
	state(AgentRunning, "自己又干起来了")
	g.clock = g.clock.Add(agentQuiet + time.Second)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: false}})
	state(AgentWaiting, "又停下了")

	tm.FocusPane(r, p)
	state(AgentIdle, "切进去看了")
	g.work(p, time.Minute)
	state(AgentIdle, "看着它干完的")

	// 敲了一分钟字（有回显）、看着，然后走开：回显不算它干的活
	p.paneOutput(g.clock)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: true}})
	g.clock = g.clock.Add(time.Minute)
	p.paneOutput(g.clock)
	tm.FocusPane(r, p)
	g.a.Ws.Term.focused = false
	g.clock = g.clock.Add(agentQuiet + time.Second)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: false}})
	state(AgentIdle, "走开之后没再输出")

	// 走开之后它又干了几秒才停
	p.paneOutput(g.clock)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: true}})
	g.clock = g.clock.Add(time.Minute)
	tm.FocusPane(r, p)
	g.a.Ws.Term.focused = false
	g.clock = g.clock.Add(agentWorked)
	p.paneOutput(g.clock)
	g.clock = g.clock.Add(agentQuiet + time.Second)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: false}})
	state(AgentWaiting, "走开之后又干了几秒")

	// agent 退出了（回到 shell）：谁也不等
	tm.FocusPane(r, p)
	g.a.Ws.Term.focused = false
	p.paneOutput(g.clock)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "claude", run: true}})
	g.clock = g.clock.Add(time.Minute)
	p.paneOutput(g.clock)
	tm.noteAgents([]agentJob{{p: p, pid: p.pid, job: "", run: false}})
	state(AgentNone, "claude 退出了")
	if sent, _ := g.n.count(); sent != 0 {
		t.Errorf("窗口一直在最前面，发了 %d 条通知", sent)
	}
}

// 键盘留在终端里、切到别的应用：那一格不算看着，停下来、响铃都记上；回到窗口就去掉。
func TestAgentStoppedBehind(t *testing.T) {
	g := newAgentRig(t)
	tm, r, p := g.a.Term(), g.a.Ws.Repos[2], g.panes[2]
	g.front = true
	tm.FocusPane(r, p)
	g.front = false
	g.clock = g.clock.Add(time.Second)
	tm.FocusPane(r, p) // 窗口在后面照样画帧
	g.work(p, 5*time.Second)
	if tm.PaneAgent(p) != AgentWaiting {
		t.Fatalf("切走之后停下来：%v", tm.PaneAgent(p))
	}
	tm.FocusPane(r, p)
	if tm.PaneAgent(p) != AgentWaiting {
		t.Fatal("窗口还在后面，画一帧就当看过了")
	}
	g.front = true
	tm.FocusPane(r, p)
	if tm.PaneAgent(p) != AgentIdle {
		t.Fatalf("回到窗口：%v", tm.PaneAgent(p))
	}
	g.front = false
	p.Term.Feed([]byte("\a"))
	g.wait("响铃", func() bool { return tm.PaneAgent(p) == AgentWaiting })
}

// 系统通知：窗口不在最前面时，哪个仓库的 agent 等你都发一条，写清是谁、在哪、在做什么；一段等待只发一条，点了回到那一格，
// 看过、关了就收回。窗口在最前面、设置里关了时不发。
func TestAgentNotice(t *testing.T) {
	g := newAgentRig(t)
	a, tm := g.a, g.a.Term()
	sent := func(want int, what string) Notice {
		t.Helper()
		g.wait(what, func() bool { n, _ := g.n.count(); return n >= want })
		g.wait("回调跑完", func() bool { return true })
		g.n.Lock()
		defer g.n.Unlock()
		if len(g.n.sent) != want {
			t.Fatalf("%s：发了 %d 条，要 %d：%+v", what, len(g.n.sent), want, g.n.sent)
		}
		return g.n.sent[want-1]
	}
	a.Repos().RefreshAll(WhyOpen) // 读完工作树列表，下面要往里加一个
	for _, r := range a.Ws.Repos {
		g.wait(r.Name, idle(r))
	}

	// 停下来的：标题里是它在做的事
	g.panes[1].Title = "✳ 修登录的 bug"
	g.work(g.panes[1], time.Minute)
	n := sent(1, "第二个仓库的 claude 停下")
	if n.Title != "claude 在等你" || n.Subtitle != a.Ws.Repos[1].Name || n.Body != "修登录的 bug" {
		t.Errorf("通知：%+v", n)
	}
	g.panes[1].Term.Feed([]byte("\a")) // 停下来之后才响的铃：还是那一段等待
	sent(1, "停下之后响铃")

	// 链接工作树里的、自己说了话的
	r0 := a.Ws.Repos[0]
	wt := t.TempDir()
	r0.Wt.List = append(slices.Clone(r0.Wt.List), Worktree{Worktree: git.Worktree{Path: wt}})
	g.panes[0].Term.Feed([]byte("\x1b]7;file://localhost" + wt + "\x07\x1b]777;notify;Claude Code;要跑  Bash\x07"))
	n = sent(2, "第一个仓库要通知")
	if base := wt[strings.LastIndex(wt, "/")+1:]; n.Title != "终端在等你" || n.Subtitle != r0.Name+" · "+base || n.Body != "要跑 Bash" {
		t.Errorf("通知：%+v", n)
	}

	// 点第二个仓库那条：切到它的终端，通知收回，不再等
	g.n.Lock()
	click, id := g.n.sent[0].Click, g.n.sent[0].ID
	g.n.Unlock()
	a.UseRepo(r0)
	click()
	g.wait("点了通知", func() bool { return a.Ws.Current() == a.Ws.Repos[1] })
	if _, _, p := tm.ActivePane(); p != g.panes[1] || tm.PaneAgent(p) == AgentWaiting {
		t.Errorf("没切到那一格，或者还在等")
	}
	if !slices.Contains(g.n.dropped, id) {
		t.Errorf("看过了没收回：%v", g.n.dropped)
	}

	// 又干了一阵再停：再发一条；关掉那一格：收回，晚到的点击不出错
	g.work(g.panes[1], time.Minute)
	n = sent(3, "又停下来")
	tm.closeTab(tm.tabOfPane(g.panes[1]))
	if _, d := g.n.count(); d != 2 {
		t.Errorf("关掉之后收回了 %d 条，要 2", d)
	}
	n.Click()
	g.wait("点了关掉的", func() bool { return true })

	// 在最前面、设置里关了：不发，圆点照亮
	g.front = true
	a.Ws.Term.focused = false
	g.work(g.panes[2], time.Minute)
	sent(3, "窗口在最前面")
	if tm.PaneAgent(g.panes[2]) != AgentWaiting {
		t.Error("标签上的圆点该亮")
	}
	g.front = false
	a.W.Shared.Settings.NoAgentNotify = true
	g.work(g.panes[2], time.Minute)
	sent(3, "设置里关了")
}

// 系统没让发通知：说一次在哪里打开，之后不再说；没有通知可用的（没打包）不说。
func TestAgentNoticeDenied(t *testing.T) {
	g := newAgentRig(t)
	g.a.Ws.saying = Saying{}
	g.n.err = errors.ErrUnsupported
	g.work(g.panes[0], time.Minute)
	g.wait("没有通知可用", func() bool { n, _ := g.n.count(); return n == 1 })
	g.wait("回调跑完", func() bool { return true })
	if g.a.Ws.saying.Text != "" {
		t.Errorf("没打包时不该说：%q", g.a.Ws.saying.Text)
	}
	g.n.Lock()
	g.n.err = mygo.ErrNotificationsDenied
	g.n.Unlock()
	g.work(g.panes[1], time.Minute)
	g.wait("说一次", func() bool { return strings.Contains(g.a.Ws.saying.Text, "系统设置 → 通知") })
	g.a.Ws.saying = Saying{}
	g.work(g.panes[2], time.Minute)
	g.wait("第三条", func() bool { n, _ := g.n.count(); return n == 3 })
	g.wait("回调跑完", func() bool { return true })
	if g.a.Ws.saying.Text != "" {
		t.Errorf("说了两次：%q", g.a.Ws.saying.Text)
	}
}

func TestNoticeText(t *testing.T) {
	for in, want := range map[string]string{
		"✳ Fix login":            "Fix login",
		"⠐ 改 README":             "改 README",
		"~/code/grove":           "~/code/grove",
		"~ home":                 "~ home",
		"a\x1b\n\tb  c":          "a b c",
		strings.Repeat("长", 300): strings.Repeat("长", 199) + "…",
	} {
		if got := noticeText(trimMark(in)); got != want {
			t.Errorf("%q → %q，要 %q", in, got, want)
		}
	}
}
