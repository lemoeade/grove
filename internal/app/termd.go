package app

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/termd"
)

// 这个文件是终端后台进程（internal/termd）在应用这边：设置里开了"关掉窗口后终端继续在后台运行"，
// 新开的格的 shell 就跑在 termd 里，格里的终端只是它的镜像（terminal.Options.Conn）。
// 关窗口、⌘Q、换工作区是断开（会话留在 termd 里，会话记下 sid，再打开同一个工作区接回去）；
// 关格、关标签、移除仓库、重新启动是关掉会话（shell 收到 SIGHUP）。设置关掉只影响新开的格。
// 一个状态目录一个 termd（套接字 termd.SockPath(StateDir)），用 WORKBENCH_STATE 的实例有自己的。

// termdSock 是这个窗口的 termd 的套接字；没有状态目录（测试）为空，终端都在进程里。
func (tm TermMod) termdSock() string {
	if tm.a.W.StateDir == "" {
		return ""
	}
	return termd.SockPath(tm.a.W.StateDir)
}

// Daemon 是这一格的 shell 跑在终端后台进程里（接上了）。
func (p *TermPane) Daemon() bool { return p.conn != nil }

// Connecting 是这一格在连终端后台进程（界面上转圈）。
func (p *TermPane) Connecting() bool { return p.dial != nil }

// Lost 是这一格和终端后台进程的连接断了时的说明（会话没了、被别的窗口接走了），没断为空。
func (p *TermPane) Lost() string { return p.lost }

// Ended 是这一格不活着了写的几个字（底栏标题行、状态栏）：shell 退出了是"已退出 2"；和后台会话断了（被别的窗口接走、
// 连接没了）是"已断开"，那边的 shell 可能还在跑，没有退出码。还活着为空。
func (p *TermPane) Ended() string {
	switch {
	case !p.Exited:
		return ""
	case p.lost != "":
		return i18n.T("已断开")
	}
	return i18n.Tf("已退出 %d", p.ExitCode)
}

// savedSid 是会话（state.json）里给这一格记的 termd 会话：shell 退出了的没用，不记；连接断了的照记，shell 可能还在 termd 里跑着。
func (p *TermPane) savedSid() string {
	if p.Exited && p.lost == "" {
		return ""
	}
	return p.Sid
}

// termDial 是一格正在连 termd：连上之前格就关了（drop）的，连上的会话按关的方式断开或关掉。
type termDial struct {
	drop int // 0 还要；dropDetach 断开；dropKill 关掉
}

const (
	dropDetach = 1
	dropKill   = 2
)

// spawnMu 让同时起的几格（还原分屏的标签）只有一个去起 termd，别的等它起好。
var spawnMu sync.Mutex

// dialResult 是在后台连 termd 的结果。
type dialResult struct {
	conn  *termd.Conn
	fresh bool  // 新开的会话（不是接回来的）
	lost  bool  // 记着的会话不在了（termd 重新起过）
	mute  bool  // termd 在跑、没答上来（忙）：记着的会话多半还在
	err   error // 起不来 / 连不上：这次用普通终端；mute 时不开新的顶替，等用户再接一次
}

// dialSession 在后台连 sock 上的 termd：接回会话 sid，不在了（或 sid 为空）开新的；termd 没在跑时，
// spawn 为真先起一个，否则结果里 conn 为空（用普通终端）。termd 没答上来不等于会话没了（mute）。
func dialSession(sock, sid string, req termd.NewReq, spawn bool, start func(string) error) dialResult {
	spawnMu.Lock()
	down := termd.Ping(sock)
	var ne net.Error
	mute := sid != "" && errors.As(down, &ne) && ne.Timeout()
	var err error
	if down != nil && !mute && spawn {
		err = start(sock)
	}
	spawnMu.Unlock()
	switch {
	case mute:
		return dialResult{mute: true, err: down}
	case err != nil:
		return dialResult{err: err}
	case down != nil && !spawn:
		return dialResult{lost: sid != ""}
	}
	var res dialResult
	if sid != "" {
		c, err := termd.Attach(sock, termd.AttachReq{Sid: sid})
		if err == nil {
			return dialResult{conn: c}
		}
		if !errors.Is(err, termd.ErrGone) {
			return dialResult{mute: true, err: err}
		}
		res.lost = true
		if !spawn {
			return res
		}
	}
	c, err := termd.New(sock, req)
	if err != nil {
		res.err = err
		return res
	}
	res.conn, res.fresh = c, true
	return res
}

// termdReq 是给这一格在 termd 里开新会话的请求：设置里的 shell 和回滚大小；用终端配置的，换成配置的 shell、参数，
// 环境接上配置的（同名的配置的算）。
func (tm TermMod) termdReq(r *Repo, p *TermPane, dir string) termd.NewReq {
	s := &tm.a.W.Shared.Settings
	req := termd.NewReq{WS: tm.a.Ws.WsPath, Repo: r.Root, Dir: dir, Env: os.Environ(), Shell: s.Shell}
	if pr := s.Profile(p.Profile); pr != nil {
		req.Shell, req.Args, req.Env = pr.Shell, pr.Args, append(req.Env, pr.Env...)
	}
	if s.Scrollback > 0 {
		req.Scrollback = s.Scrollback << 20
	}
	return req
}

// dialPane 在后台连 termd 给这一格接回 / 开一个会话（StartPane 在后台模式下），连上了在主线程上建终端。
func (tm TermMod) dialPane(r *Repo, p *TermPane, gen int, dir, sock string) {
	d := &termDial{}
	p.dial = d
	req := tm.termdReq(r, p, dir)
	req.Feed = p.feed // 开新会话（没有 sid、原来的没了）时 termd 先喂进去；接回原来的会话不用
	proc := tm.a.W.Proc
	sid, spawn, start := p.Sid, tm.a.W.Shared.Settings.TermDaemon, func(sock string) error { return proc.TermdStart(proc, sock) }
	core.Go(keepScope(tm.a), func(context.Context) (dialResult, error) { // 不挂工作区：过期的连接要在主线程上断开 / 关掉
		return dialSession(sock, sid, req, spawn, start), nil
	}, func(res dialResult, _ error) {
		if p.dial != d || !p.gen.Is(gen) { // 连上之前关掉 / 重新启动了
			if c := res.conn; c != nil {
				if d.drop == dropDetach && !res.fresh {
					c.Detach()
				} else {
					c.Kill()
				}
			}
			return
		}
		p.dial = nil
		switch {
		case res.mute: // p.Sid 留着：会话里照记，重新启动就是再接一次
			log.Printf("终端后台进程：接不上会话 %s：%v", sid, res.err)
			p.Err = errors.New(i18n.T("终端后台进程没有答复。原来的 shell 可能还在跑，重新启动终端会再接一次。"))
		case res.err != nil:
			log.Printf("终端后台进程：%v", res.err)
			tm.a.SayNot(i18n.T("终端后台进程没起来，这次用普通终端"))
			p.Sid = ""
			tm.startLocal(r, p, gen, dir)
		case res.conn == nil:
			p.Sid = ""
			tm.startLocal(r, p, gen, dir)
		default:
			tm.attachPane(r, p, gen, dir, res)
		}
		if res.lost && res.err == nil {
			tm.a.SayNot(i18n.T("上次的终端会话不在了，开了新的"))
		}
		tm.runReady(p)
	})
}

// rejoinAgents 在打开工作区后把上次留在终端后台进程里、前台还跑着 agent 的会话接回来。别的格等第一次显示才接（StartPane），
// agent 不行：不接上就不知道它在，标签和工作树上什么都不画，等着你的那个就漏了。
// 只问已经在跑的 termd，不为这个起它；别的窗口接着的不抢。
func (tm TermMod) rejoinAgents() {
	sock, saved := tm.termdSock(), map[string]bool{}
	for _, r := range tm.a.Ws.Repos {
		for _, sid := range tm.looseSids(r) {
			saved[sid] = true
		}
	}
	if sock == "" || len(saved) == 0 {
		return
	}
	names, jobsOf := tm.agentNames(), tm.jobsOf()
	core.Go(wsScope(tm.a), func(context.Context) ([]termd.Info, error) {
		all, err := termd.List(sock)
		if err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(in termd.Info) bool { return !saved[in.Sid] || in.Exited || in.Attached || !in.Busy })
		pids := make([]int, len(all))
		for i, in := range all {
			pids[i] = in.Pid
		}
		jobs := jobsOf(pids)
		return slices.DeleteFunc(all, func(in termd.Info) bool { return !matchAgent(names, jobs[in.Pid]) }), nil
	}, func(live []termd.Info, err error) {
		if err != nil {
			log.Printf("终端后台进程：没问到上次的会话：%v", err)
		}
		for _, in := range live {
			tm.rejoin(in)
		}
	})
}

// rejoin 接回会话 in 的那一格（已经显示过、自己接上了的不动）。窗口关着时它干过一阵活、现在停着的，记成等你。
func (tm TermMod) rejoin(in termd.Info) {
	for _, r := range tm.a.Ws.Repos {
		if !slices.Contains(tm.looseSids(r), in.Sid) {
			continue
		}
		tm.initTerms(r)
		tm.eachRepoPane(r, func(r *Repo, p *TermPane) {
			if p.Sid != in.Sid || p.Started() {
				return
			}
			tm.StartPane(r, p)
			if in.AwayTo.Sub(in.AwayFrom) >= agentWorked && tm.now().Sub(in.AwayTo) >= agentQuiet {
				p.waitAt, p.waitStop = in.AwayTo, true
			}
		})
		return
	}
}

// looseSids 是仓库 r 记着、这次还没接的会话：标签还没建的在 state.json 的那份里，建了的在没启动过的格上。
func (tm TermMod) looseSids(r *Repo) (sids []string) {
	if s := TermsOf(r).saved; s != nil {
		for _, t := range s.Tabs {
			sids = append(sids, t.Sids...)
			for _, l := range t.Split.Leaves() {
				sids = append(sids, l.Sid)
			}
		}
	}
	tm.eachRepoPane(r, func(_ *Repo, p *TermPane) {
		if !p.Started() {
			sids = append(sids, p.Sid)
		}
	})
	return slices.DeleteFunc(sids, func(s string) bool { return s == "" })
}

// attachPane 用连上的会话建这一格的终端：屏幕的大小跟着 termd 那边（ResizeByConn），⌘K 交给 termd 清，
// 进程号、退出了没有、shell 报的目录在 Hello 里。
func (tm TermMod) attachPane(r *Repo, p *TermPane, gen int, dir string, res dialResult) {
	conn := res.conn
	up := tm.a.W.Update
	opts := tm.paneOptions(r, p, gen, dir)
	opts.Conn, opts.ResizeByConn = conn, true
	opts.OnClear = func(terminal.Clear) bool {
		conn.Clear()
		return true
	}
	// 读到头了：会话没了、termd 退了，或者被别的窗口接走了（OnGone 先到）
	opts.OnExit = func(int) {
		up(func() {
			if p.gen.Is(gen) && p.conn == conn && !p.Exited {
				p.Exited = true
				if p.lost == "" {
					p.lost = i18n.T("和终端后台进程的连接断了")
				}
				tm.syncAgents()
			}
		})
	}
	term, err := terminal.New(opts)
	if err != nil {
		if res.fresh {
			conn.Kill()
		} else {
			conn.Detach()
		}
		p.Err = err
		return
	}
	h := conn.Hello
	p.Term, p.conn, p.Sid, p.pid = term, conn, h.Sid, h.Pid
	p.feed = nil // 上次的回滚：新会话开的时候随请求交给 termd 了，接回的会话本来就有自己的
	p.Exited, p.ExitCode, p.rdir = h.Exited, h.Code, h.Dir
	term.Resize(h.Cols, h.Rows)
	conn.OnResized = term.Resize
	conn.OnDir = func(d string) {
		up(func() {
			if p.gen.Is(gen) {
				p.rdir = d
			}
		})
	}
	conn.OnExited = func(code int) {
		up(func() {
			if p.gen.Is(gen) {
				p.Exited, p.ExitCode = true, code
				p.unnotify(tm.a.W.Proc)
				tm.syncAgents()
			}
		})
	}
	conn.OnGone = func(kicked bool) {
		up(func() {
			if !p.gen.Is(gen) {
				return
			}
			p.Sid = "" // 没了，或者归别的窗口了：会话里不记，关这一格也不关它
			if kicked {
				p.lost = i18n.T("这个终端在别的窗口里接上了")
			} else {
				p.lost = i18n.T("后台的会话不在了")
			}
		})
	}
	conn.OnBell = func(said string) { up(func() { tm.paneBell(p, gen, said) }) }
	conn.OnOutput = func() { p.paneOutput(time.Now()) }
	conn.OnNoClear = func() {
		up(func() {
			if p.gen.Is(gen) {
				tm.a.SayNot(i18n.T("全屏程序里不清屏"))
			}
		})
	}
	conn.Start()
	tm.syncAgents()
	tm.a.MarkDirty() // 会话里记下 sid
}

// runReady 跑这一格等着终端建好的事（RunInTerminal 之类在连 termd 时排的）。
func (tm TermMod) runReady(p *TermPane) {
	fns := p.ready
	p.ready = nil
	for _, fn := range fns {
		fn()
	}
}

// killLoose 在关掉、重新启动一格时关掉它记着、但没接着的会话：还原了但没显示过的，和连接断了的（conn 已经写不出去）。
func (tm TermMod) killLoose(p *TermPane) {
	if p.dial == nil && (p.conn == nil || p.lost != "") {
		tm.killSaved(p.Sid)
	}
}

// killSaved 关掉 termd 里一个没接着的会话（killLoose，和没建过终端的仓库移除时）。
func (tm TermMod) killSaved(sid string) {
	sock := tm.termdSock()
	if sid == "" || sock == "" {
		return
	}
	core.Spawn(func() { // 只管关掉，不回主线程
		if termd.Ping(sock) != nil {
			return
		}
		if c, err := termd.Attach(sock, termd.AttachReq{Sid: sid}); err == nil {
			c.Kill()
		}
	})
}

// TermdState 是终端后台进程现在的样子（设置页那一行、"停止终端后台进程…"灰不灰）：在跑没有、几个会话、
// 几个没在任何窗口里、几个前台在跑命令。查一次要连一下套接字，所以记下来，过 2 秒再问时在后台重新查，查完重画。
type TermdState struct {
	Running bool
	Total   int
	Loose   int // 没在任何窗口里（断开着）
	Busy    int
}

// TermdStatus 是记下的 termd 的样子；旧了（2 秒）在后台重新查，查完变了就调 redraw（任意 goroutine 里；
// 设置窗口让自己跳一下），nil 为重画这个窗口。
func (tm TermMod) TermdStatus(redraw func()) TermdState {
	sock := tm.termdSock()
	if sock == "" {
		return TermdState{}
	}
	m := &tm.a.W.Proc.shared.termd
	m.Lock()
	defer m.Unlock()
	if m.sock != sock {
		m.sock, m.at, m.st = sock, time.Time{}, TermdState{}
	}
	if redraw == nil && tm.a.W.Update != nil {
		up := tm.a.W.Update
		redraw = func() { up(func() {}) }
	}
	if time.Since(m.at) > 2*time.Second && !m.asking && redraw != nil {
		m.asking = true
		core.Spawn(func() { // 结果记在进程共用的 termd 里，变了才调 redraw（可能是设置窗口的），不一定回这个窗口的主线程
			st := askTermd(sock)
			m.Lock()
			changed := st != m.st
			if m.sock == sock {
				m.st, m.at = st, time.Now()
			}
			m.asking = false
			m.Unlock()
			if changed {
				redraw()
			}
		})
	}
	return m.st
}

// forgetTermd 让下一次 TermdStatus 重新查（开了、关了会话之后）。
func (p *Process) forgetTermd() {
	m := &p.shared.termd
	m.Lock()
	m.at = time.Time{}
	m.Unlock()
}

func askTermd(sock string) TermdState {
	infos, err := termd.List(sock)
	if err != nil {
		return TermdState{}
	}
	st := TermdState{Running: true, Total: len(infos)}
	for _, in := range infos {
		if !in.Attached {
			st.Loose++
		}
		if in.Busy {
			st.Busy++
		}
	}
	return st
}

// StopTermDaemon 是"停止终端后台进程…"：问过之后挂断 termd 里所有的 shell（SIGHUP）；
// 开着的格显示已退出，termd 没有会话、没有连接后自己退出。问之前先在后台问一遍 termd 现在有几个会话
// （连 termd 最多等好几秒：它卡住的时候正是用户要停它的时候，不能卡界面）。
func (tm TermMod) StopTermDaemon() {
	sock := tm.termdSock()
	core.Go(wsScope(tm.a), func(context.Context) (TermdState, error) {
		return askTermd(sock), nil
	}, func(st TermdState, err error) {
		if err == nil {
			tm.askStopTermd(sock, st)
		}
	})
}

// askStopTermd 是 StopTermDaemon 问到 termd 的样子之后：没有会话就说一声，有就问要不要停。
func (tm TermMod) askStopTermd(sock string, st TermdState) {
	if !st.Running || st.Total == 0 {
		tm.a.SayNot(i18n.T("终端后台进程里没有会话"))
		return
	}
	tm.a.Ask(i18n.T("停止终端后台进程？"),
		i18n.Tn("后台里的 %d 个 shell（%d 个还在跑命令）会被挂断（SIGHUP），开着的终端格会显示已退出。", st.Total, st.Busy),
		i18n.T("停止"), func() {
			// 用户确认过的操作：换了工作区也照样报结果
			proc := tm.a.W.Proc
			core.Go(keepScope(tm.a), func(context.Context) (int, error) {
				n, err := termd.Killall(sock)
				proc.forgetTermd()
				return n, err
			}, func(n int, err error) {
				if err != nil {
					tm.a.SayFailed(i18n.Tf("停止失败：%v", err))
					return
				}
				tm.a.Say(i18n.Tn("挂断了 %d 个 shell", n))
			})
		})
}

// termdRunning 是"停止终端后台进程…"能不能用：termd 在跑而且有会话（记下的样子）。
func termdRunning(a *App) bool {
	st := a.Term().TermdStatus(nil)
	return st.Running && st.Total > 0
}
