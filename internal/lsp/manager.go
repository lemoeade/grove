package lsp

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Manager 管所有语言服务器：整个进程一个（app.Windows 持有），所有窗口共用。
//
// 按 (Spec 名、命令、Spec.Env) 共享 Server：Spec.Folders 为 true 时所有仓库根共用一个进程（folder 集合是各窗口登记的
// 根的并集，增减发 didChangeWorkspaceFolders），为 false 时每个根一个进程。Server 懒启动（Ensure / Open 时），
// 没有登记文档满 Idle 后停掉，意外退出后按 1、2、4…60 秒退避重启，5 分钟内崩溃 5 次就停用到 Restart。
//
// 窗口（owner，app 里是 *App）用 Subscribe 登记回调，用 Detach 退订并关掉它登记的文档。
// 所有方法都可以在任意 goroutine 上调；除了 StopAll，都不阻塞。
type Manager struct {
	o        Options
	loginEnv *LoginEnv // Options.Env 为 nil 时用的登录环境；Restart 时清缓存
	idle     atomic.Int64

	mu      sync.Mutex
	servers map[string]*Server
	subs    map[any]Sub
	specs   []Spec // SetSpecs 给的集合；specsOn 为 false 时没设过，什么 Spec 都认
	specsOn bool
}

// Options 是 Manager 的可注入项；零值都有默认。
type Options struct {
	// Spawner 起进程；nil 是 ExecSpawner（真的 exec）。测试用 lsptest 的假服务器。
	Spawner Spawner
	// Env 返回起服务器用的基础环境（之后按 Spec.Env 覆盖）；nil 是 Shell 的登录环境（LoginEnv，缓存 10 分钟）。
	// 测试必须注入，免得跑用户的登录 shell。出错时仍用返回的环境（为 nil 时用本进程的），错误记进 stderr 缓冲。
	Env func(ctx context.Context) ([]string, error)
	// Shell 是取登录环境用的 shell（app 的 Shell 设置）；空是 $SHELL。只在 Env 为 nil 时用。
	Shell string
	// Clock 是防抖、空闲关闭、退避和崩溃计数用的时钟；nil 是真的时钟。shutdown 的等待总是真的时间。
	Clock Clock
	// Idle 是没有登记文档多久后停掉服务器；0 是 DefaultIdle。之后可以用 SetIdle 改。
	Idle time.Duration
	// Debounce 是改动后多久发 didChange；0 是 DefaultDebounce，负数是不防抖（立刻排队）。
	Debounce time.Duration
	// InitTimeout 是从取环境到 initialize 回复的总时限；0 是 DefaultInitTimeout。
	InitTimeout time.Duration
	// StopTimeout 是 Stop、Restart、空闲关闭时 shutdown → exit → SIGKILL 的总时限；0 是 DefaultStopTimeout。
	StopTimeout time.Duration
	// PidDir 不为空时，每个起来的服务器进程在这里记一份（见 CleanOrphans），退出后删掉；app 给 <state>/lsp。
	// 空是不记（没有默认目录）。
	PidDir string
}

// 默认值。
const (
	DefaultIdle        = 10 * time.Minute
	DefaultDebounce    = 200 * time.Millisecond
	DefaultInitTimeout = 30 * time.Second
	DefaultStopTimeout = time.Second
	// MaxDiagnostics 是一次 publishDiagnostics 最多留几条（多的丢掉）。
	MaxDiagnostics = 1000
	// 崩溃退避：第 n 次（crashWindow 内）崩溃后等 1s<<(n-1)，最多 maxBackoff；crashWindow 内 maxCrashes 次就停用。
	maxBackoff  = 60 * time.Second
	crashWindow = 5 * time.Minute
	maxCrashes  = 5
)

// Clock 是可注入的时钟（lsptest.Clock 是手动拨的假时钟）。
type Clock interface {
	Now() time.Time
	// AfterFunc 在 d 之后在别的 goroutine 上调 f。
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer 是 Clock.AfterFunc 返回的定时器。
type Timer interface {
	// Stop 取消定时器；返回 false 说明 f 已经调了或正在调。
	Stop() bool
}

type realClock struct{}

func (realClock) Now() time.Time                            { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Sub 是一个窗口登记的回调。都在后台 goroutine 上调（同一个 Server 的事件按发生顺序），不能阻塞：
// 只该把事情转回自己的主线程（app 里是登记时捕获的 a.Update）。
type Sub struct {
	// Diagnostics 收到它持有的文档（或它登记的根下的文件）的诊断。
	Diagnostics func(Diagnostics)
	// Changed 在某个 Server 的状态变了时调（启动、就绪、崩溃、停用、停止、找不到……），st 是变化后的快照。
	Changed func(st Status)
	// ApplyEdit 收到服务器在 ExecuteCommand 之后发来的 workspace/applyEdit（第 3 期），只发给执行命令的那个窗口
	// （CodeAction 来自的 Doc.Owner）。这个包什么都不改：app 预览、应用之后（可以晚些、在别的 goroutine 上）
	// 调一次 req.Reply 把结果回给服务器；ApplyEditTimeout 内没回就当没应用。为 nil 时一律回 applied=false。
	ApplyEdit func(req *ApplyEditRequest)
}

// 错误。
var (
	// ErrNotReady 是服务器还没就绪（启动中、停了、崩了、找不到）：调用方退回按名字查找的路径。
	ErrNotReady = errors.New("lsp: 语言服务器没有就绪")
	// ErrNotOpen 是请求的文档没有用 Open 登记（或持有者不对）。
	ErrNotOpen = errors.New("lsp: 文档没有登记")
	// ErrUnsupported 是服务器不支持这个请求。
	ErrUnsupported = errors.New("lsp: 语言服务器不支持这个功能")
	// ErrCrashed 是服务器意外退出（Status.Err 里包着退出原因）。
	ErrCrashed = errors.New("lsp: 语言服务器意外退出")
	// ErrInitFailed 是 initialize 失败或超时（Status.Err 里包着原因）。
	ErrInitFailed = errors.New("lsp: 语言服务器初始化失败")
)

// NewManager 建一个 Manager；还不起任何进程。
func NewManager(o Options) *Manager {
	m := &Manager{servers: map[string]*Server{}, subs: map[any]Sub{}}
	if o.Spawner == nil {
		o.Spawner = ExecSpawner{}
	}
	if o.Env == nil {
		m.loginEnv = &LoginEnv{Shell: o.Shell}
		o.Env = m.loginEnv.Get
	}
	if o.Clock == nil {
		o.Clock = realClock{}
	}
	if o.Idle <= 0 {
		o.Idle = DefaultIdle
	}
	if o.Debounce == 0 {
		o.Debounce = DefaultDebounce
	}
	if o.InitTimeout <= 0 {
		o.InitTimeout = DefaultInitTimeout
	}
	if o.StopTimeout <= 0 {
		o.StopTimeout = DefaultStopTimeout
	}
	m.o = o
	m.idle.Store(int64(o.Idle))
	return m
}

// SetIdle 改空闲关闭的时长（设置里的分钟数；<=0 是 DefaultIdle）；对之后开始计时的空闲生效。
func (m *Manager) SetIdle(d time.Duration) {
	if d <= 0 {
		d = DefaultIdle
	}
	m.idle.Store(int64(d))
}

// Subscribe 登记（或替换）owner 的回调。
func (m *Manager) Subscribe(owner any, s Sub) {
	m.mu.Lock()
	m.subs[owner] = s
	m.mu.Unlock()
}

func (m *Manager) subsOf(owners []any) []Sub {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Sub
	for _, o := range owners {
		if s, ok := m.subs[o]; ok {
			out = append(out, s)
		}
	}
	return out
}

func (m *Manager) allSubs() []Sub {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Sub, 0, len(m.subs))
	for _, s := range m.subs {
		out = append(out, s)
	}
	return out
}

func (m *Manager) list() []*Server {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Server, 0, len(m.servers))
	for _, s := range m.servers {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b *Server) int {
		if c := strings.Compare(a.spec.Name, b.spec.Name); c != 0 {
			return c
		}
		return strings.Compare(a.root, b.root)
	})
	return out
}

// Ensure 返回管 root 下 spec 文件的 Server（没有就建），把 root 记成 owner 的 workspace folder，需要时在后台启动它。
// 不阻塞；启动的结果看 Server.State / Sub.Changed。spec.Cmd 是要跑的命令（用户改过的命令先替换进去）。
// root 是仓库根的绝对路径；不在仓库里的文件传 ""。
//
// 用 SetSpecs 设过集合后，spec 不在集合里（和其中一个不完全一样）时返回一个不登记、不启动的 Server（Stopped），
// 免得还没跟上新设置的调用方把删掉、改掉的服务器又起起来。
func (m *Manager) Ensure(owner any, spec Spec, root string) *Server {
	key := spec.key()
	if !spec.Folders {
		key += "\x00" + root
	}
	m.mu.Lock()
	if m.specsOn && !slices.ContainsFunc(m.specs, func(x Spec) bool { return specEqual(x, spec) }) {
		m.mu.Unlock()
		s := newServer(m, key, spec)
		s.state = Stopped
		s.stateAtom.Store(int32(Stopped))
		return s
	}
	s := m.servers[key]
	if s == nil {
		s = newServer(m, key, spec)
		if !spec.Folders {
			s.root = root
		}
		m.servers[key] = s
	}
	m.mu.Unlock()
	s.mu.Lock()
	if s.gone { // 拿到手之后被 forget 去掉了：表里已经没有它，重新建一个
		s.mu.Unlock()
		return m.Ensure(owner, spec, root)
	}
	s.addFolderLocked(owner, root)
	s.wakeLocked()
	s.mu.Unlock()
	return s
}

// forget 把每个根一个进程的 Server 在没人要了（没有登记的文档和 folder）时停掉、从表里去掉：它的根移出了工作区、
// 窗口关了，Status 里不该还留着那个根的一行，表也不该每开过一个仓库就多一项。之后 Ensure 那个根是新的一个 Server。
// 所有根共用的（Spec.Folders）一个 Spec 只有一项，留着（空闲到点自己停）。
func (m *Manager) forget(s *Server) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spec.Folders || s.wantedLocked() || m.servers[s.key] != s {
		return
	}
	delete(m.servers, s.key)
	s.gone = true
	s.logf("%s 没有窗口要了，停止", s.root)
	s.stopLocked(m.o.StopTimeout, Stopped, nil)
}

// SetSpecs 换掉 Manager 认的服务器集合：app 在启动和设置变了时传开着的内置服务器（命令已经换成用户填的）
// 加上自定义的（CustomSpecs）。已有的 Server 里，Spec 和新集合里的哪一个都不完全一样的（删掉、关掉、改了任何一项的）
// 停掉（Stopped，清掉它的诊断）并从表里去掉，不再出现在 Status 里，Restart 也碰不到；一样的不动（进程接着跑）。
// 之后 Ensure 只给集合里的 Spec 建 Server。不调 SetSpecs 时什么 Spec 都认（以前的行为）。不阻塞。
func (m *Manager) SetSpecs(specs []Spec) {
	m.mu.Lock()
	m.specs, m.specsOn = slices.Clone(specs), true
	var gone []*Server
	for k, s := range m.servers {
		if !slices.ContainsFunc(m.specs, func(x Spec) bool { return specEqual(x, s.spec) }) {
			s.mu.Lock()
			s.gone = true // 在从表里删除前标为 gone，避免并发 Ensure 拿到旧 Server 后继续唤醒它
			s.mu.Unlock()
			gone = append(gone, s)
			delete(m.servers, k)
		}
	}
	m.mu.Unlock()
	for _, s := range gone {
		s.mu.Lock()
		s.logf("设置里去掉或改了 %s，停止", s.spec.Name)
		s.stopLocked(m.o.StopTimeout, Stopped, nil)
		s.mu.Unlock()
	}
}

// Specs 是 SetSpecs 给的集合（一份拷贝）；没设过时为 nil。
func (m *Manager) Specs() []Spec {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.specs)
}

// SpecForPath 是现在的集合里管 path 的 Spec（见 Resolve：自定义的优先）；没设过集合时为 false。
func (m *Manager) SpecForPath(path string) (Spec, bool) {
	return Resolve(m.Specs(), path)
}

// specEqual 说明两个 Spec 每一项都一样（命令、环境、设置、扩展名表、白名单……）。
func specEqual(a, b Spec) bool { return reflect.DeepEqual(a, b) }

// Detach 退订 owner：关掉它登记的所有文档（最后一个持有者走了就发 didClose），去掉只有它要的 folder。
// 窗口关闭、切换工作区时调。每个根一个进程的 Server 就此没人要了的停掉、从表里去掉（forget）。
func (m *Manager) Detach(owner any) {
	m.mu.Lock()
	delete(m.subs, owner)
	m.mu.Unlock()
	for _, s := range m.list() {
		s.mu.Lock()
		dropped := s.dropLocked(owner, "", true)
		s.mu.Unlock()
		if dropped {
			m.forget(s)
		}
	}
}

// DropRoot 关掉 owner 在 root 下登记的文档、去掉 owner 的这个 folder（仓库从工作区移除时调）。
// 每个根一个进程的 Server 就此没人要了的停掉、从表里去掉（forget）。
func (m *Manager) DropRoot(owner any, root string) {
	for _, s := range m.list() {
		s.mu.Lock()
		dropped := s.dropLocked(owner, root, false)
		s.mu.Unlock()
		if dropped {
			m.forget(s)
		}
	}
}

// Stop 停掉名为 name 的服务器（所有根的），状态改为 Stopped，直到 Restart；不阻塞。
func (m *Manager) Stop(name string) {
	for _, s := range m.list() {
		if s.spec.Name == name {
			s.mu.Lock()
			s.stopLocked(m.o.StopTimeout, Stopped, nil)
			s.mu.Unlock()
		}
	}
}

// StopAll 停掉所有服务器（退出前调）：并行发 shutdown → exit，到 timeout 还没退的连进程组 SIGKILL。
// 最多阻塞 timeout 再加一点收尾。之后状态都是 Stopped。
func (m *Manager) StopAll(timeout time.Duration) {
	var dones []<-chan struct{}
	for _, s := range m.list() {
		s.mu.Lock()
		dones = append(dones, s.stopLocked(timeout, Stopped, nil))
		s.mu.Unlock()
	}
	deadline := time.NewTimer(timeout + 100*time.Millisecond)
	defer deadline.Stop()
	for _, d := range dones {
		select {
		case <-d:
		case <-deadline.C:
			return
		}
	}
}

// SetShell 换掉取登录环境用的 shell（设置里的"Shell"）：之后起的、重启的服务器按新 shell 的 PATH 找；
// 已经在跑的不动。Options.Env 是自己给的（测试）时什么都不做。
func (m *Manager) SetShell(sh string) {
	if m.loginEnv != nil {
		m.loginEnv.SetShell(sh)
	}
}

// Restart 重启名为 name 的服务器（所有根的）：清掉崩溃计数和停用、找不到、停止的状态，丢掉登录环境的缓存，
// 有登记的文档或 folder 就重新启动。不阻塞。
func (m *Manager) Restart(name string) {
	if m.loginEnv != nil {
		m.loginEnv.Reset()
	}
	for _, s := range m.list() {
		if s.spec.Name == name {
			s.mu.Lock()
			s.restartLocked()
			s.mu.Unlock()
		}
	}
}

// ServerPid 是一个正在运行的语言服务器的名称和进程号（供内存统计等轻量查询，避免复制整份 Status 和 Stderr）。
type ServerPid struct {
	Name string
	Pid  int
}

// HasWatchers 返回当前是否有任意就绪的语言服务器注册了文件监视（零分配，不复制 Stderr）。
func (m *Manager) HasWatchers() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.mu.Lock()
		ok := s.sess != nil && s.sess.ready && watchingLocked(s.sess) > 0
		s.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// HasWatchersFor 返回当前是否有就绪的语言服务器以 root 为 folder 且注册了文件监视（零分配，不复制 Stderr）。
func (m *Manager) HasWatchersFor(root string) bool {
	if root == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.mu.Lock()
		ok := s.sess != nil && s.sess.ready && watchingLocked(s.sess) > 0 && slices.Contains(s.sess.folders, root)
		s.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// ServerPids 返回当前所有在跑的语言服务器的名称和 PID（按名称、根排序，不复制 Stderr / Folders）。
func (m *Manager) ServerPids() []ServerPid {
	var out []ServerPid
	for _, s := range m.list() {
		s.mu.Lock()
		pid := 0
		if s.sess != nil {
			pid = s.sess.pid
		}
		s.mu.Unlock()
		if pid > 0 {
			out = append(out, ServerPid{Name: s.spec.Name, Pid: pid})
		}
	}
	return out
}

// Status 是所有 Server 的状态快照，按名字、根排序（设置页和状态栏读它）。
func (m *Manager) Status() []Status {
	var out []Status
	for _, s := range m.list() {
		out = append(out, s.Status())
	}
	return out
}

// Server 返回已经建好的、管 root 下 spec 文件的 Server；没有时为 nil。不启动任何东西。
func (m *Manager) Server(spec Spec, root string) *Server {
	key := spec.key()
	if !spec.Folders {
		key += "\x00" + root
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.servers[key]
}

// env 取起服务器用的环境。
func (m *Manager) env(ctx context.Context) ([]string, error) {
	env, err := m.o.Env(ctx)
	if env == nil {
		env = os.Environ()
	}
	return env, err
}
