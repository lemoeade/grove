package app

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/termd"
	"github.com/lemoeade/grove/internal/testutil"
)

// "停止终端后台进程…"：termd 卡住（连上了不回话）的时候，点菜单不卡界面，问 termd 在后台；
// 问不出来（连接断了）说没有会话。
func TestStopTermDaemonStuck(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	ln, err := net.Listen("unix", termd.SockPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var held []net.Conn
	go func() { // 卡住的 termd：收下连接，一个字也不回
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	a, wait := newTestAppIn(t, ws, stateDir)
	a.Ws.saying = Saying{}

	start := time.Now()
	a.Term().StopTermDaemon()
	if d := time.Since(start); d > testutil.Budget(200*time.Millisecond) {
		t.Fatalf("主线程等 termd 等了 %v", d)
	}
	if a.Win().Confirming() != nil || a.Ws.saying.Text != "" {
		t.Fatalf("还没问到 termd 就问了 / 报了：%q", a.Ws.saying.Text)
	}
	wait("连上卡住的 termd", func() bool { mu.Lock(); defer mu.Unlock(); return len(held) > 0 })
	mu.Lock()
	for _, c := range held {
		c.Close()
	}
	mu.Unlock()
	wait("问完", func() bool { return a.Ws.saying.Text == "终端后台进程里没有会话" })
}

// 上次存下的回滚（关窗口时本地的终端写进 termhist）在后台模式下开新会话时随请求交给 termd、喂在 shell 前面：
// 以前读了文件就删、接上 termd 后又把它丢了，开了"后台运行"之后上次的输出就没了。
func TestTermHistIntoTermd(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	inProcTermd(t, a)
	r := a.Ws.Repos[0]
	tm := a.Term()
	_, _, p := tm.ActivePane()
	dir := tm.termHistDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1-1.vt"), []byte("saved-line-1\r\nsaved-line-2\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.hist = "1-1.vt"
	tm.StartPane(r, p)
	wait("接上 termd", func() bool { return p.Daemon() || p.Err != nil })
	if p.Err != nil {
		t.Fatal(p.Err)
	}
	wait("上次的输出", func() bool { return strings.Contains(p.Term.Text(), "saved-line-2") })
	if _, err := os.Stat(filepath.Join(dir, "1-1.vt")); err == nil {
		t.Error("用过的回滚文件还在")
	}
	tm.killPane(p)
}

// 和 termd 的连接断了（termd 里 shell 还在跑）：会话照记着 sid，下次接得回来；重新启动、关掉这一格时原来的 shell 也关掉，
// 不留一个哪儿都够不着的。
func TestTermdConnLost(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	inProcTermd(t, a)
	r := a.Ws.Repos[0]
	tm := a.Term()
	_, _, p := tm.ActivePane()
	start := func() string {
		t.Helper()
		tm.StartPane(r, p)
		wait("接上 termd", func() bool { return p.Daemon() && p.lost == "" || p.Err != nil })
		if p.Err != nil {
			t.Fatal(p.Err)
		}
		return p.Sid
	}
	gone := func(sid string) func() bool {
		return func() bool {
			infos, err := termd.List(termd.SockPath(stateDir))
			return err == nil && !slices.ContainsFunc(infos, func(in termd.Info) bool { return in.Sid == sid })
		}
	}

	first := start()
	p.conn.Close()
	wait("连接断了", func() bool { return p.lost != "" })
	if ts := tm.sessionTerms(r); ts == nil || !slices.Equal(ts.Tabs[0].Sids, []string{first}) {
		t.Errorf("会话里没记断了的：%+v", ts)
	}
	second := start()
	wait("重新启动：原来的 shell 关掉", gone(first))

	p.conn.Close()
	wait("连接断了", func() bool { return p.lost != "" })
	tm.killPane(p)
	wait("关掉：shell 关掉", gone(second))
}

// inProcTermd 让 a 的终端都跑在测试进程里起的 termd 里（/bin/sh），测试完停掉它。
func inProcTermd(t *testing.T, a *App) {
	t.Helper()
	var srv *termd.Server
	a.W.Proc.TermdStart = func(_ *Process, sock string) error {
		s := &termd.Server{Sock: sock, Idle: -1}
		if err := s.Listen(); err != nil {
			return err
		}
		go s.Serve()
		srv = s
		return nil
	}
	t.Cleanup(func() {
		if srv != nil {
			srv.Stop()
			<-srv.Done()
		}
	})
	a.W.Shared.Settings.TermDaemon = true
	a.W.Shared.Settings.Shell = "/bin/sh"
	a.Ws.Term.agents = &agentPoller{quit: true}
}

// 在后台跑的终端标签再多也都记进会话：没记下的，窗口关了以后 shell 还在 termd 里跑，却再也接不回来。
func TestTermTabsAllRemembered(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	r := a.Ws.Repos[0]
	tm := a.Term()
	tm.ActivePane()
	want := make([]string, 60)
	for i := range want {
		want[i] = fmt.Sprintf("sid-%02d", i)
		if i > 0 {
			tm.addTermTab(r, i, "", "")
		}
		TermsOf(r).Tabs[i].Active.Sid = want[i]
	}
	a.MarkDirty()
	st, err := loadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tab := range st.Sessions[ws].Terms[r.Root].Tabs {
		got = append(got, tab.Sids...)
	}
	if !slices.Equal(got, want) {
		t.Errorf("记了 %d 个，开着 %d 个", len(got), len(want))
	}
}

// 记着的会话接不上、又不是没了（termd 忙得没答上来）：不开新 shell 顶替，会话照记，重新启动再接一次就回来。
func TestTermdAttachFailsKeepsSession(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	inProcTermd(t, a)
	r := a.Ws.Repos[0]
	tm := a.Term()
	_, _, p := tm.ActivePane()
	tm.StartPane(r, p)
	wait("开在 termd 里", p.Daemon)
	sid, pid := p.Sid, p.pid

	// 中间隔一个只答 ping、别的请求一概断开的
	sock := termd.SockPath(stateDir)
	if err := os.Rename(sock, sock+".real"); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			var head [5]byte // 一帧的类型和长度
			if _, err := io.ReadFull(c, head[:]); err == nil && head[0] == 'p' {
				c.Write([]byte{'o', 0, 0, 0, 0})
			}
			c.Close()
		}
	}()
	closePane(a.W.Proc, p, false)
	p.Term = nil
	tm.StartPane(r, p)
	wait("接不上", func() bool { return !p.Connecting() })
	if p.Term != nil || p.Err == nil || p.savedSid() != sid {
		t.Errorf("接不上时：开了新的 %v，说明 %v，记着 %q（要 %q）", p.Term != nil, p.Err, p.savedSid(), sid)
	}

	ln.Close()
	if err := os.Rename(sock+".real", sock); err != nil {
		t.Fatal(err)
	}
	tm.RestartPane(r, p)
	wait("再接一次", func() bool { return !p.Connecting() })
	if !p.Daemon() || p.Sid != sid || p.pid != pid {
		t.Errorf("没接回原来的 shell：%q %d，原来 %q %d（%v）", p.Sid, p.pid, sid, pid, p.Err)
	}
}

// 关了窗口、agent 还在终端后台进程里干活：重开后没点进终端也要接回来，不然标签和工作树上什么都不画，不知道它在等你。
// 只接前台跑着 agent 的；空着的 shell、跑着别的命令的、别的窗口接着的照旧等第一次显示。
func TestRejoinAgents(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	inProcTermd(t, a)
	sids, pids := make([]string, 3), make([]int, 3)
	for i, r := range a.Ws.Repos {
		a.UseRepo(r)
		_, _, p := a.Term().ActivePane()
		a.Term().StartPane(r, p)
		wait("开在 termd 里", func() bool { return p.Daemon() || p.Err != nil })
		if p.Err != nil {
			t.Fatal(p.Err)
		}
		if i > 0 { // beta 跑着别的命令，gamma 跑着 agent，alpha 空着
			if _, err := p.conn.Write([]byte("sleep 60\r")); err != nil {
				t.Fatal(err)
			}
		}
		sids[i], pids[i] = p.Sid, p.pid
	}
	infos := func() map[string]termd.Info {
		l, err := termd.List(termd.SockPath(stateDir))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]termd.Info{}
		for _, in := range l {
			out[in.Sid] = in
		}
		return out
	}
	wait("命令跑起来", func() bool { in := infos(); return in[sids[1]].Busy && in[sids[2]].Busy })
	a.UseRepo(a.Ws.Repos[0])
	a.Flush()
	a.Close()
	wait("都断开了", func() bool {
		in := infos()
		return len(in) == 3 && !in[sids[0]].Attached && !in[sids[1]].Attached && !in[sids[2]].Attached
	})

	open := func() (*App, func(string, func() bool), []*TermPane) {
		b, wait := newTestAppIn(t, ws, stateDir)
		b.W.Shared.Settings.TermDaemon, b.W.Shared.Settings.Shell = true, "/bin/sh"
		b.Ws.Term.agents = &agentPoller{quit: true}
		b.W.Host.fgJobs = func(ask []int) map[int]string {
			return map[int]string{pids[0]: "sh", pids[1]: "vim", pids[2]: "claude"}
		}
		b.Start()
		ps := make([]*TermPane, 3)
		return b, wait, ps
	}
	b, wait, ps := open()
	gamma := b.Ws.Repos[2]
	wait("接回 gamma 的 agent", func() bool {
		b.Term().eachRepoPane(gamma, func(_ *Repo, p *TermPane) { ps[2] = p })
		return ps[2] != nil && ps[2].Daemon()
	})
	if ps[2].Sid != sids[2] || ps[2].pid != pids[2] {
		t.Errorf("接的不是原来的会话：%s %d，要 %s %d", ps[2].Sid, ps[2].pid, sids[2], pids[2])
	}
	if in := infos(); !in[sids[2]].Attached || in[sids[0]].Attached || in[sids[1]].Attached {
		t.Errorf("只该接 gamma 的：%+v", in)
	}
	if b.Ws.Current() != b.Ws.Repos[0] {
		t.Error("接回后台的 agent 把当前仓库换走了")
	}
	b.Flush()
	b.Close()
	wait("断开", func() bool { return !infos()[sids[2]].Attached })
	c, wait, _ := open() // 只接回来、没点开过的格也记着会话
	wait("再重开一次还接得回", func() bool { return infos()[sids[2]].Attached })
	c.Close()
}

// 窗口关着时 agent 干了一阵活停下来，接回来就是等你，从停下的时候算起；只闪了一下的、还在干的不是。
func TestRejoinWaiting(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		from, to time.Duration // 离现在多久以前
		waiting  bool
	}{
		{"干了一小时，十分钟前停的", 70 * time.Minute, 10 * time.Minute, true},
		{"只闪了一下", 10*time.Minute + time.Second, 10 * time.Minute, false},
		{"还在干", time.Hour, time.Second, false},
	} {
		a, _ := newTestApp(t, ws)
		a.Ws.Term.agents = &agentPoller{quit: true}
		a.W.Host.clock = func() time.Time { return now }
		a.W.Proc.TermdStart = func(*Process, string) error { return errors.New("测试里没有 termd") }
		a.W.Shared.Settings.Shell = "/usr/bin/true"
		tm := a.Term()
		_, _, p := tm.ActivePane()
		p.Sid = "s1"
		tm.rejoin(termd.Info{Sid: "s1", AwayFrom: now.Add(-tc.from), AwayTo: now.Add(-tc.to)})
		if !p.Started() {
			t.Fatalf("%s：没接", tc.name)
		}
		if got := !p.waitAt.IsZero(); got != tc.waiting || got && (!p.waitAt.Equal(now.Add(-tc.to)) || !p.waitStop) {
			t.Errorf("%s：waitAt=%v waitStop=%v", tc.name, p.waitAt, p.waitStop)
		}
		a.Close()
	}
	_, ws2 := testutil.TempRepo(t) // 没有 termd 在跑：什么都不做，也不起一个
	a, _ := newTestApp(t, ws2)
	a.W.Proc.TermdStart = func(*Process, string) error { t.Error("为了接回 agent 起了 termd"); return nil }
	_, _, p := a.Term().ActivePane()
	p.Sid = "s1"
	a.Term().rejoinAgents()
	if p.Started() {
		t.Error("没有 termd 也启动了一格")
	}
}
