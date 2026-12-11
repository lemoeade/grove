package app

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
)

// 终端里的 agent（claude、codex……）的状态，按工作树汇总：工作树就是 agent 的工位。
// 全在本机算，只看 Grove 自己的终端：前台进程名在 agent 名单里算有 agent；最近 10 秒有输出算"运行中"，否则"空闲"。
// 用户没在看这一格时，程序响铃（BEL）或要通知（OSC 9 / 777）、agent 干了一阵活停下来，都算"等你"，一直到用户切进这一格。
// 光靠响铃不够：claude 默认只在它认识的几个终端里提醒，在 Grove 里一声不响。等你时的系统通知在 agentnotify.go。
// 不读 agent 的日志，不接它的接口，换一个 agent 也一样。

// AgentKind 是一格终端（或一个工作树）上 agent 的状态，越往后越需要你。
type AgentKind int

const (
	AgentNone    AgentKind = iota // 没有 agent
	AgentIdle                     // 前台是 agent，超过 10 秒没输出
	AgentRunning                  // 前台是 agent，最近 10 秒有输出
	AgentWaiting                  // 响了铃 / 要了通知，或者干完一阵活停下了，用户还没切进这一格
)

// AgentState 是 agent 的状态和它在哪个终端。
type AgentState struct {
	State     AgentKind
	RunSince  time.Time // 运行中：这一段从什么时候起有输出
	WaitSince time.Time // 等你：从什么时候起
	Repo      *Repo
	Tab       *TermTab
	Pane      *TermPane
}

// Waited 是到 now 等了多久；不在等为 0。
func (s AgentState) Waited(now time.Time) time.Duration {
	if s.State != AgentWaiting {
		return 0
	}
	return now.Sub(s.WaitSince)
}

// DefaultAgents 是默认认作 agent 的前台命令；设置里的「agent 命令」接在后面。
var DefaultAgents = []string{"claude", "codex", "gemini", "aider", "opencode"}

const (
	agentQuiet = 10 * time.Second // 这么久没输出就从运行中变成空闲
	agentPoll  = 2 * time.Second  // 前台进程、本地终端的屏幕隔这么久看一次
)

// now 是现在（测试换成可拨的钟）。
func (tm TermMod) now() time.Time {
	if tm.a.W.Host.clock != nil {
		return tm.a.W.Host.clock()
	}
	return time.Now()
}

// agentExtra 是设置里额外填的 agent 命令名（不含 DefaultAgents），按配置字符串缓存，未改时零分配。
func (tm TermMod) agentExtra() []string {
	cfg := tm.a.W.Shared.Settings.AgentNames
	t := &tm.a.Ws.Term
	if cfg == t.agentCfg {
		return t.agentExtra
	}
	t.agentCfg = cfg
	t.agentExtra = t.agentExtra[:0]
	if cfg != "" {
		for _, f := range strings.FieldsFunc(cfg, func(r rune) bool { return r == ',' || r == ' ' || r == '，' }) {
			if f = strings.TrimSpace(f); f != "" && !slices.Contains(DefaultAgents, f) && !slices.Contains(t.agentExtra, f) {
				t.agentExtra = append(t.agentExtra, f)
			}
		}
	}
	return t.agentExtra
}

// agentNames 是认作 agent 的命令名：默认的加设置里的（逗号或空格分开）。
func (tm TermMod) agentNames() []string {
	extra := tm.agentExtra()
	if len(extra) == 0 {
		return DefaultAgents
	}
	names := make([]string, 0, len(DefaultAgents)+len(extra))
	names = append(names, DefaultAgents...)
	return append(names, extra...)
}

// isAgent 是前台命令 job 在名单里（零分配快路径：先过滤空/未知，再查默认名单与缓存的设置名单）。
func (tm TermMod) isAgent(job string) bool {
	if job == "" || job == "?" {
		return false
	}
	for _, n := range DefaultAgents {
		if strings.EqualFold(job, n) {
			return true
		}
	}
	for _, n := range tm.agentExtra() {
		if strings.EqualFold(job, n) {
			return true
		}
	}
	return false
}

// paneLooked 是用户正看着这一格：窗口在最前面，键盘在它上面（切到别的应用时窗口里的焦点不动，光看它不够）。
func (tm TermMod) paneLooked(p *TermPane) bool {
	if !tm.a.Ws.Term.focused || !tm.inFront() {
		return false
	}
	_, _, cur := tm.ActivePane()
	return cur == p
}

// paneBell 是这一格响了铃 / 要了通知（主线程；said 是通知的文字，光响铃为空）：用户没在看它就记成等你。
func (tm TermMod) paneBell(p *TermPane, gen int, said string) {
	if !p.gen.Is(gen) || tm.paneLooked(p) {
		return
	}
	tm.wait(p, tm.now(), false, said)
}

// paneOutput 记下这一格刚有输出（任意 goroutine：termd 的帧是在读连接的 goroutine 上到的）。
func (p *TermPane) paneOutput(t time.Time) { p.outNs.Store(t.UnixNano()) }

// lastOutput 是这一格最近一次有输出的时候；没有为零。
func (p *TermPane) lastOutput() time.Time {
	if n := p.outNs.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// seen 是用户切进了这一格（键盘到了它上面）：等你的记号去掉，系统通知收回。
func (tm TermMod) seen(p *TermPane) {
	p.waitAt, p.lookAt = time.Time{}, tm.now()
	p.unnotify(tm.a.W.Proc)
}

// PaneAgent 是一格终端上 agent 的状态（只看记下的，不跑命令）。
func (tm TermMod) PaneAgent(p *TermPane) AgentKind {
	if p == nil || p.Term == nil || p.Exited { // shell 退了的格谁也不等：响过的铃没人能应（留着就一直是"等你"）
		return AgentNone
	}
	agent := tm.isAgent(p.job)
	out := p.lastOutput()
	running := agent && !out.IsZero() && tm.now().Sub(out) < agentQuiet
	if !p.waitAt.IsZero() && !(running && p.waitStop && p.workedSince(p.waitAt)) { // 停下来之后自己又干起活来的不算在等
		return AgentWaiting
	}
	switch {
	case running:
		return AgentRunning
	case agent:
		return AgentIdle
	}
	return AgentNone
}

// TabAgent 是终端标签里最需要你的那一格的状态。
func (tm TermMod) TabAgent(tab *TermTab) AgentKind {
	k := AgentNone
	tab.Root.Each(func(p *TermPane) {
		k = max(k, tm.PaneAgent(p))
	})
	return k
}

// AgentJob 是这一格前台的命令名（后台轮询记下的，不跑命令）；没认出来为 ""。
func (p *TermPane) AgentJob() string { return p.job }

// Since 是工作树上的 agent 这一状态从什么时候起（等你的从响铃或停下来起、运行中的从这一段有输出起），别的为零。
func (s AgentState) Since() time.Time {
	switch s.State {
	case AgentWaiting:
		return s.WaitSince
	case AgentRunning:
		return s.RunSince
	}
	return time.Time{}
}

// agentKind 是 WtAgent 给的 s 的状态（Git 栏从它一帧缓存的 AgentState 里取，见 GitMod.WtAgent）。
func (tm TermMod) agentKind(s AgentState) AgentKind { return s.State }

// agentHasPane 是 WtAgent 给的 s 落在一格开着的终端上（工作树里有开着的终端格）。
func (tm TermMod) agentHasPane(s AgentState) bool { return s.Pane != nil }

// WtAgent 是工作树 w（主工作树也算）上的 agent：这个窗口开着的终端里，现在的目录落在 w 里的那些格中最需要你的一个
// （等你 > 运行中 > 空闲；一样的取先开的）。套在 w 里面的别的工作树的目录算那个工作树的。
func (tm TermMod) WtAgent(r *Repo, w Worktree) AgentState {
	var best AgentState
	path := w.Path
	if w.Real != "" {
		path = w.Real
	}
	var pathReal string
	tm.eachPane(func(pr *Repo, p *TermPane) {
		k := tm.PaneAgent(p)
		if k <= best.State {
			return
		}
		dir := p.workDir(false)
		if dir == "" {
			dir = pr.Root
		}
		if pathReal == "" {
			pathReal = tm.realPath(path)
		}
		if !tm.inWorktree(r, path, pathReal, dir) {
			return
		}
		best = AgentState{State: k, Repo: pr, Tab: tm.tabOfPane(p), Pane: p}
		switch k {
		case AgentWaiting:
			best.WaitSince = p.waitAt
		case AgentRunning:
			best.RunSince = p.runAt
		}
	})
	return best
}

// realPath 缓存 git.RealPath（每 5 秒刷新、最多 64 条），避免每帧查各工作树状态时反复 EvalSymlinks。
func (tm TermMod) realPath(p string) string {
	if p == "" {
		return ""
	}
	t := &tm.a.Ws.Term
	now := tm.now()
	if t.realCache != nil && !now.Before(t.realAt) && now.Sub(t.realAt) < 5*time.Second {
		if r, ok := t.realCache[p]; ok {
			return r
		}
	} else {
		t.realAt = now
		if t.realCache == nil {
			t.realCache = map[string]string{}
		} else {
			clear(t.realCache)
		}
	}
	if len(t.realCache) >= 64 {
		clear(t.realCache)
	}
	r := git.RealPath(p)
	t.realCache[p] = r
	return r
}

// pathMatchReal 零分配判断已 Clean 且解开符号链接的路径 p 是否等于 base 或严格位于 base 之下。
func pathMatchReal(base, p string) (same, under bool) {
	if base == "" || p == "" {
		return false, false
	}
	if base == p {
		return true, false
	}
	fold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	if len(p) == len(base) {
		return fold && strings.EqualFold(base, p), false
	}
	if len(p) < len(base) {
		return false, false
	}
	sep := byte(filepath.Separator)
	var prefixOK bool
	if base[len(base)-1] == sep {
		prefixOK = p[:len(base)] == base || (fold && strings.EqualFold(p[:len(base)], base))
	} else {
		prefixOK = p[len(base)] == sep && (p[:len(base)] == base || (fold && strings.EqualFold(p[:len(base)], base)))
	}
	if prefixOK {
		return false, true
	}
	return false, false
}

// inWorktree 是目录 dir 落在工作树 path（其真实路径为 pathReal）里，而且不在仓库 r 别的、套在 path 里面的工作树里。
func (tm TermMod) inWorktree(r *Repo, path, pathReal, dir string) bool {
	if path == dir {
		return true
	}
	dirReal := tm.realPath(dir)
	same, under := pathMatchReal(pathReal, dirReal)
	if same {
		return true
	}
	if !under {
		return false
	}
	for _, o := range r.Wt.List {
		if o.Path == path || o.Real == path {
			continue
		}
		op := o.Real
		if op == "" {
			op = o.Path
		}
		oReal := tm.realPath(op)
		if osame, _ := pathMatchReal(pathReal, oReal); osame {
			continue
		}
		if _, oUnder := pathMatchReal(pathReal, oReal); oUnder {
			if ds, du := pathMatchReal(oReal, dirReal); ds || du {
				return false
			}
		}
	}
	return true
}

// GoToPane 切到这一格终端（工作树行上的终端按钮、"需要你"条的上一个 / 下一个用）：底栏的打开底栏、切到它的仓库和标签，
// 编辑器区的切到那个标签；键盘给这一格，等你的记号随之去掉。
func (tm TermMod) GoToPane(r *Repo, tab *TermTab, p *TermPane) {
	if r == nil || tab == nil || p == nil || tab.Root.Find(p) == nil {
		return
	}
	tab.Active = p
	tm.seen(p)
	if tab.InEditor {
		if d := tm.termDocOf(r, tab); d != nil {
			if g, i := tm.ed().locate(d.Key()); g != nil {
				tm.ed().SelectIn(g, i)
			}
		}
		tm.a.Ws.Term.edTab, tm.a.Ws.Term.edRepo = tab, r
		tm.FocusTermTab(tab)
		return
	}
	if i := slices.Index(TermsOf(r).Tabs, tab); i >= 0 {
		tm.a.UseRepo(r)
		tm.a.W.Lay.BottomBar = true
		tm.SelectTermTab(r, i)
		tm.FocusTermTab(tab)
	}
}

// agentPoller 是后台看前台进程的那个 goroutine 和它要看的格（主线程换表，goroutine 拿副本读）。
// 一轮只跑一次 ps -A；读到的和上一轮一样就不回主线程（回主线程会重画一帧，空闲时不该有帧）。
type agentPoller struct {
	mu      sync.Mutex
	panes   []agentJob
	names   []string
	running bool
	quit    bool
}

type agentJob struct {
	p     *TermPane
	pid   int
	term  *terminal.Terminal // 本地终端（没有输出回调，看屏幕变没变）；termd 的格为 nil
	job   string
	run   bool
	local bool
	dead  bool // 认领到的进程已经没了、终端还开着：认错了（见 reclaimDead）
}

// syncAgents 把开着的终端交给后台轮询（主线程：格认领到进程号、接上 termd、关了、shell 退了、前台换了之后）；有格没起就起。
// 关了、退了也要换表：不然表里只剩死格，轮询停不下来（每 2 秒一次 ps -A），关掉的终端也一直被它拿着。
func (tm TermMod) syncAgents() {
	var jobs []agentJob
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Term != nil && !p.Exited && p.pid != 0 {
			j := agentJob{p: p, pid: p.pid, local: p.conn == nil}
			if j.local {
				j.term = p.Term
			}
			jobs = append(jobs, j)
		}
	})
	if tm.a.Ws.Term.agents == nil {
		if len(jobs) == 0 {
			return
		}
		tm.a.Ws.Term.agents = &agentPoller{}
	}
	ap := tm.a.Ws.Term.agents
	ap.mu.Lock()
	defer ap.mu.Unlock()
	ap.panes, ap.names = jobs, tm.agentNames()
	if ap.running || ap.quit || len(jobs) == 0 || tm.a.W.Update == nil {
		return
	}
	ap.running = true
	jobsOf := tm.a.W.Host.fgJobs
	if jobsOf == nil {
		jobsOf = foregroundJobs
	}
	up, note := tm.a.W.Update, tm.noteAgents
	core.Spawn(func() { ap.poll(up, jobsOf, note) }) // 长期轮询，回主线程好几次：不是一来一回的 core.Go
}

// stopAgents 停掉后台轮询（窗口关了）。
func (tm TermMod) stopAgents() {
	if ap := tm.a.Ws.Term.agents; ap != nil {
		ap.mu.Lock()
		ap.quit = true
		ap.mu.Unlock()
	}
}

type agentSeen struct {
	job  string
	run  bool
	sig  uint64
	dead bool
}

// reclaimDead：认领到的进程没了而本地终端还开着时重新认领。Windows 上没有 tty 可看，ttyChildren 只按程序名挑，
// 同一时刻起的同名短命 shell（格式化、任务经 cmd / pwsh 跑的）可能被认成某格的终端，它一退就该换回真的那个。
// Unix 上按 tty 认，不会认错；shell 退出时进程先没、终端的 Done 后到，不在那几毫秒里白起一轮 ps -A。
const reclaimDead = runtime.GOOS == "windows"

// pollAgents 隔 agentPoll 看一次：各格前台的命令（一次 ps）、本地终端的屏幕指纹（变了算有输出；termd 的格跟着帧记），
// 前台换了、运行中 / 空闲翻了才回主线程（note）。没有开着的终端就停，syncAgents 再起。
// 不碰 App：换工作区时 a.Workspace 会被换掉（switchTo）。
func (ap *agentPoller) poll(up func(func()), jobsOf func([]int) map[int]string, note func([]agentJob)) {
	last := map[*TermPane]agentSeen{}
	for {
		time.Sleep(agentPoll)
		ap.mu.Lock()
		if ap.quit || len(ap.panes) == 0 {
			ap.running = false
			ap.mu.Unlock()
			return
		}
		jobs, names := slices.Clone(ap.panes), ap.names
		ap.mu.Unlock()
		pids := make([]int, len(jobs))
		for i, j := range jobs {
			pids[i] = j.pid
		}
		fg := jobsOf(pids)
		now := time.Now()
		var changed []agentJob
		seen := make(map[*TermPane]agentSeen, len(jobs))
		for _, j := range jobs {
			old := last[j.p]
			s := agentSeen{job: fg[j.pid], dead: reclaimDead && j.local && !pidAlive(j.pid)}
			agent := matchAgent(names, s.job)
			if agent && j.term != nil {
				s.sig = fnv64aString(j.term.Text())
				if old.sig != 0 && s.sig != old.sig {
					j.p.paneOutput(now)
				}
			}
			if out := j.p.lastOutput(); agent && !out.IsZero() && now.Sub(out) < agentQuiet {
				s.run = true
			}
			if _, ok := last[j.p]; !ok || s.job != old.job || s.run != old.run || s.dead != old.dead {
				j.job, j.run, j.dead = s.job, s.run, s.dead
				changed = append(changed, j)
			}
			seen[j.p] = s
		}
		last = seen
		if len(changed) > 0 {
			up(func() { note(changed) })
		}
	}
}

// noteAgents 记下后台读到的（主线程）：前台的命令、运行从什么时候起，停下来了而用户没在看的记成等你；顺手按现在的格和名单换一次表。
func (tm TermMod) noteAgents(jobs []agentJob) {
	for _, j := range jobs {
		p := j.p
		if p.pid != j.pid {
			continue
		}
		if j.dead && p.Term != nil && !p.Exited && p.conn == nil {
			tm.reclaimPane(p)
			continue
		}
		p.job = j.job
		if j.run && tm.isAgent(j.job) {
			if p.runAt.IsZero() {
				p.runAt = p.lastOutput()
			}
		} else {
			if tm.isAgent(j.job) && p.Term != nil && !p.Exited && p.workedSince(p.lookAt) && !tm.paneLooked(p) {
				tm.wait(p, p.lastOutput(), true, "")
			}
			p.runAt = time.Time{}
		}
	}
	tm.syncAgents()
}

// fnv64aString 原地计算字符串的 FNV-1a 64 位哈希（与 hash/fnv.New64a 一致，避免整份 []byte 拷贝）。
func fnv64aString(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

// matchAgent 是前台命令 job 在名单 names 里（不分大小写）。
func matchAgent(names []string, job string) bool {
	if job == "" || job == "?" {
		return false
	}
	for _, n := range names {
		if strings.EqualFold(job, n) {
			return true
		}
	}
	return false
}
