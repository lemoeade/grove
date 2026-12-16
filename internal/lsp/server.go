package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// State 是 Server 的状态。
type State int

const (
	// Idle 是没在跑：还没启动过，或者空闲关掉了；下次 Ensure / Open 时启动。
	Idle State = iota
	// Starting 是在取环境、起进程、等 initialize。
	Starting
	// Ready 是 initialize 完了，可以发请求。
	Ready
	// Failed 是崩溃或初始化失败，在退避；到时候有登记的文档就自动重启（没有就等下次需要）。
	Failed
	// Disabled 是 5 分钟内崩溃了 5 次，停用到 Restart。
	Disabled
	// Missing 是按登录环境的 PATH 找不到可执行文件（Status.Err 是 *MissingError），到 Restart 前不再找。
	Missing
	// Stopped 是用户停的（Stop / StopAll），到 Restart 前不再启动。
	Stopped
)

var stateNames = [...]string{"idle", "starting", "ready", "failed", "disabled", "missing", "stopped"}

func (s State) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return fmt.Sprintf("State(%d)", int(s))
}

// Status 是一个 Server 的状态快照（给 UI 读）。
type Status struct {
	Name    string   // Spec.Name
	Langs   []string // Spec.Langs
	Cmd     []string // 跑的命令
	Root    string   // 每个根一个进程时是那个根（不在仓库里的文件那个进程也是 ""）；共用进程时为 ""
	Shared  bool     // 所有根共用一个进程（Spec.Folders）：Root 为 "" 说的是全部，不是“不在仓库里的”
	State   State
	Pid     int       // 在跑时的进程号，否则 0
	Folders []string  // workspace folder（排好序）
	Docs    int       // 登记的文档数（按 URI）
	Err     error     // 最近一次失败的原因（崩溃、初始化失败、*MissingError）；就绪后清掉
	Stderr  string    // stderr 和服务器日志的最后 4 KB
	Crashes int       // 5 分钟内的崩溃次数
	RetryAt time.Time // Failed 时下次自动重启的时刻
	// Progress 是服务器现在的进度（如 "Loading packages… (40%)"），没有时为 ""；变化时 Changed 最多每 250ms 一次。
	Progress string
	// Watching 是服务器注册要看的文件 glob 个数（见 FilesChanged）。
	Watching int
}

// Doc 是一份登记的文档在某个持有者手里的样子。
type Doc struct {
	// Owner 是登记它的窗口（Subscribe 的 owner）：诊断发给它。
	Owner any
	// Holder 是持有这份文本的东西（app 里是 *editor.Buffer），要可比较。同一个文件可以有两个持有者（两个窗口各一个
	// Buffer）：服务器里只有一份，最后改动或发请求的持有者的文本是发出去的那份。
	Holder any
	// Path 是文件的绝对路径。
	Path string
	// Root 是文件所在的仓库根（workspace folder）；仓库外的文件为 ""。
	Root string
	// Version 是持有者的版本号（Buffer.Version()）：同一个持有者的同一个版本必须是同一份文本。
	Version uint64
	// Text 是这个版本的文本。
	Text Text
}

// Diagnostics 是服务器对一个文件报的诊断。
type Diagnostics struct {
	Server string      // Spec.Name
	URI    DocumentURI // 文件
	Path   string      // URI 的路径；不是 file URI 时为 ""
	// Holder、Version、Text 是诊断对着的那份文本（服务器带了 version 时按它查，没带时是最后发出去的那份）。
	// 文件没登记时（服务器自己从磁盘读的）三个都是零值。app 只在 Holder 是自己的、Version 还是当前版本
	// （或者能靠锚点偏移过去）时直接用。
	Holder   any
	Version  uint64
	Text     Text
	Encoding Encoding     // Items 里 Character 的数法
	Items    []Diagnostic // 为空（nil）是清掉这个文件的诊断（服务器停了、崩了时也发）
	// Root、Shared 是报它的那个进程（同 Status.Root、Status.Shared）：每个根一个进程时 app 按这个根存，进程停了按它清。
	Root   string
	Shared bool
}

// Definition 是跳到定义的结果。
type Definition struct {
	Holder    any      // 请求时的持有者
	Version   uint64   // 请求时的版本：和当前版本不同就该丢掉
	Encoding  Encoding // Locations 的 Character 的数法：用目标文件的文本 ToOff 换算
	Locations []Location
}

// Hover 是悬停的结果。
type Hover struct {
	Holder   any
	Version  uint64
	Contents MarkupContent // Value 为空是没有内容
	// Start、End 是服务器给的范围在请求的 Text 里的字节偏移；没给时都是 -1。
	Start, End int
}

// Server 是一个语言服务器实例（按 Spec 共享，或按 Spec + 根）。进程可以停了又起，Server 和它登记的文档、folder 一直在。
// 方法都可以在任意 goroutine 上调：Open / Change / Save / Close 只改表、排队，不阻塞；Definition / Hover 带 ctx。
type Server struct {
	m    *Manager
	key  string
	spec Spec
	root string // 每个根一个进程时是那个根

	ring Ring // stderr、服务器日志、本端记的事（跨进程重启留着）

	mu       sync.Mutex
	state    State
	err      error
	sess     *session
	docs     map[DocumentURI]*docState
	folders  map[folderRef]bool
	wire     int32 // 发给服务器的版本号，整个 Server 递增（同一个 URI 关了再开也不会倒退）
	crashes  []time.Time
	retry    Timer
	retryAt  time.Time
	idle     Timer
	debounce Timer
	events   []func()
	draining bool
	gone     bool // Manager.forget 把它从表里去掉了（Stopped）：Ensure 看到就另建一个

	feats     atomic.Pointer[Features] // 就绪时的能力，Features() 不拿锁读
	progText  string                   // Status.Progress
	progLast  time.Time                // 上次因为进度触发 Changed 的时刻
	progTimer Timer                    // 排着的下一次进度 Changed
}

type folderRef struct {
	owner any
	root  string
}

// session 是一次进程的生命。
type session struct {
	ctx       context.Context
	cancel    context.CancelFunc // stopLocked / endLocked 立即取消，打断 LoginEnv 并阻止启动已停用的进程
	proc      Process
	conn      *Conn
	pid       int
	ready     bool
	stopping  bool // 是本端要停（或已经按崩溃处理过）：watch 看到退出时不再当崩溃
	inFlight  int  // 正在等回复的请求数（>0 时空闲计时不触发，避免打断 WorkspaceSymbols 等长请求）
	caps      ServerCapabilities
	enc       Encoding
	folders   []string // 服务器现在有的 folder
	exited    chan struct{}
	published map[DocumentURI]bool // 这次报过非空诊断的 URI：停的时候清掉
	regs      map[string]string    // 动态注册 id → method
	watchers  map[string][]watcher // didChangeWatchedFiles 的注册 id → glob
	progress  map[string]*progressItem
	progSeq   int
	tokens    []*editToken // ExecuteCommand 开的一次性令牌队列：支持多窗口并发执行命令不互相覆盖
	errw      *headWriter  // 这次进程的 stderr（进环形缓冲，另外留开头一段）
	rec       *pidRecord   // Options.PidDir 下的记录（没记时为 nil）
	broken    error        // 连接断了而进程还活着（坏帧，见 FrameError；或它关了管道）：watch 拿它当崩溃原因
	teardown  sync.Once
}

// kill 杀掉进程组、关掉连接；可以多次调。
func (ss *session) kill() {
	ss.teardown.Do(func() {
		if ss.proc != nil {
			ss.proc.Kill()
		}
		if ss.conn != nil {
			ss.conn.Close()
		}
	})
}

type docState struct {
	uri     DocumentURI
	path    string
	langID  string
	holders map[any]*holding
	want    any // 下次要发谁的文本（最后改动或发请求的持有者）
	sender  any // 服务器现在有的是谁的文本
	opened  bool
	sent    []sentSnap // 最近发出去的几份，最新的在最后
	diags   []rawDiag  // 这次进程最近一次给它报的诊断（原样），代码操作的 context 用
}

type holding struct {
	owner   any
	root    string
	version uint64
	text    Text
}

type sentSnap struct {
	wire    int32
	holder  any
	version uint64
	text    Text
}

// keepSent 是每个 URI 留几份发出去的文本，用来把带 version 的诊断对回当时的文本。
const keepSent = 4

func newServer(m *Manager, key string, spec Spec) *Server {
	return &Server{m: m, key: key, spec: spec, docs: map[DocumentURI]*docState{}, folders: map[folderRef]bool{}}
}

// Name 是 Spec.Name。
func (s *Server) Name() string { return s.spec.Name }

// Spec 是它的 Spec。
func (s *Server) Spec() Spec { return s.spec }

// State 是现在的状态。
func (s *Server) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Capabilities 是服务器就绪后报的能力；没就绪时 ok 为 false。
func (s *Server) Capabilities() (caps ServerCapabilities, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess == nil || !s.sess.ready {
		return ServerCapabilities{}, false
	}
	return s.sess.caps, true
}

// Status 是状态快照。
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *Server) statusLocked() Status {
	st := Status{
		Name: s.spec.Name, Langs: slices.Clone(s.spec.Langs), Cmd: slices.Clone(s.spec.Cmd), Root: s.root, Shared: s.spec.Folders,
		State: s.state, Folders: s.folderListLocked(), Docs: len(s.docs), Err: s.err,
		Crashes: len(s.recentCrashesLocked()), Stderr: s.ring.Tail(4 << 10),
	}
	if s.sess != nil {
		st.Pid = s.sess.pid
		st.Progress, st.Watching = s.progText, watchingLocked(s.sess)
	}
	if s.state == Failed {
		st.RetryAt = s.retryAt
	}
	return st
}

// logf 往 stderr 缓冲里记一行本端的事。
func (s *Server) logf(format string, args ...any) {
	fmt.Fprintf(&s.ring, "[grove] "+format+"\n", args...)
}

// ---- 事件 ----

// emitLocked 把回调排进这个 Server 的事件队列：一个 goroutine 按顺序调，调的时候不拿锁。
func (s *Server) emitLocked(fn func()) {
	s.events = append(s.events, fn)
	if !s.draining {
		s.draining = true
		go s.drain()
	}
}

func (s *Server) drain() {
	for {
		s.mu.Lock()
		if len(s.events) == 0 {
			s.events = nil
			s.draining = false
			s.mu.Unlock()
			return
		}
		fn := s.events[0]
		s.events[0] = nil
		s.events = s.events[1:]
		s.mu.Unlock()
		fn()
	}
}

func (s *Server) setStateLocked(st State, err error) {
	s.state, s.err = st, err
	s.emitChangedLocked()
}

// emitChangedLocked 把现在的 Status 发给所有 Sub.Changed。
func (s *Server) emitChangedLocked() {
	snap := s.statusLocked()
	m := s.m
	s.emitLocked(func() {
		for _, sub := range m.allSubs() {
			if sub.Changed != nil {
				sub.Changed(snap)
			}
		}
	})
}

// ownersLocked 是该收 uri（路径 path）诊断的窗口：持有它的，加上登记的根包含它的。
func (s *Server) ownersLocked(uri DocumentURI, path string) []any {
	var out []any
	add := func(o any) {
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	if ds := s.docs[uri]; ds != nil {
		for _, h := range ds.holders {
			add(h.owner)
		}
	}
	if path != "" {
		for ref := range s.folders {
			if ref.root != "" && within(path, ref.root) {
				add(ref.owner)
			}
		}
	}
	return out
}

func within(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

func (s *Server) emitDiagLocked(ev Diagnostics) {
	ev.Root, ev.Shared = s.root, s.spec.Folders
	owners := s.ownersLocked(ev.URI, ev.Path)
	if len(owners) == 0 {
		return
	}
	m := s.m
	s.emitLocked(func() {
		for _, sub := range m.subsOf(owners) {
			if sub.Diagnostics != nil {
				sub.Diagnostics(ev)
			}
		}
	})
}

// clearDiagsLocked 给这次进程报过诊断的文件都发一次空诊断。
func (s *Server) clearDiagsLocked(ss *session) {
	uris := make([]DocumentURI, 0, len(ss.published))
	for u, nonEmpty := range ss.published {
		if nonEmpty {
			uris = append(uris, u)
		}
	}
	slices.Sort(uris)
	for _, u := range uris {
		p, _ := u.Path()
		s.emitDiagLocked(Diagnostics{Server: s.spec.Name, URI: u, Path: p, Encoding: ss.enc})
	}
	ss.published = map[DocumentURI]bool{}
}

// ---- folder ----

func (s *Server) addFolderLocked(owner any, root string) {
	if root == "" {
		return
	}
	ref := folderRef{owner, root}
	if s.folders[ref] {
		return
	}
	s.folders[ref] = true
	s.syncFoldersLocked()
}

// folderListLocked 是服务器该有的 folder：每个根一个进程时只有那个根；共用时是所有登记的根和文档的根的并集。
func (s *Server) folderListLocked() []string {
	if s.root != "" || !s.spec.Folders {
		if s.root == "" {
			return nil
		}
		return []string{s.root}
	}
	var out []string
	for ref := range s.folders {
		if !slices.Contains(out, ref.root) {
			out = append(out, ref.root)
		}
	}
	for _, ds := range s.docs {
		for _, h := range ds.holders {
			if h.root != "" && !slices.Contains(out, h.root) {
				out = append(out, h.root)
			}
		}
	}
	slices.Sort(out)
	return out
}

func workspaceFolders(roots []string) []WorkspaceFolder {
	out := make([]WorkspaceFolder, 0, len(roots))
	for _, r := range roots {
		out = append(out, WorkspaceFolder{URI: FileURI(r), Name: filepath.Base(r)})
	}
	return out
}

// syncFoldersLocked 让就绪的服务器的 folder 跟上登记的：支持 didChangeWorkspaceFolders 就发增减；
// 支持 workspace folder 但不接受增减、又多了新根时重启进程（initialize 里带上全部根）；只是少了根时不管，下次重启时去掉；
// 根本不支持 workspace folder 的不重启。
func (s *Server) syncFoldersLocked() {
	ss := s.sess
	if ss == nil || !ss.ready || !s.spec.Folders {
		return
	}
	want := s.folderListLocked()
	if slices.Equal(want, ss.folders) {
		return
	}
	var added, removed []string
	for _, r := range want {
		if !slices.Contains(ss.folders, r) {
			added = append(added, r)
		}
	}
	for _, r := range ss.folders {
		if !slices.Contains(want, r) {
			removed = append(removed, r)
		}
	}
	if ss.caps.FolderChanges {
		ss.conn.Notify(MethodDidChangeFolders, DidChangeWorkspaceFoldersParams{Event: WorkspaceFoldersChangeEvent{
			Added: workspaceFolders(added), Removed: workspaceFolders(removed),
		}})
		ss.folders = want
		return
	}
	if !ss.caps.Folders {
		// 根本没声明支持 workspace folder（typescript-language-server 6.1.0 就是）：它只看 initialize 的 rootUri
		// （第一个根，加根时不变），重启了也用不上新根，只会白白丢掉加载好的项目。照常服务新根下的文件，只记下来。
		if len(added) > 0 {
			s.logf("服务器不支持 workspace folder，不重启；新根 %s 下的文件照常发给它", strings.Join(added, ", "))
		}
		ss.folders = want
		return
	}
	if len(added) > 0 {
		s.logf("服务器不支持 didChangeWorkspaceFolders，重启以加入 %s", strings.Join(added, ", "))
		s.restartSessionLocked()
	}
}

// ---- 生命周期 ----

func (s *Server) recentCrashesLocked() []time.Time {
	now := s.m.o.Clock.Now()
	i := 0
	for i < len(s.crashes) && now.Sub(s.crashes[i]) >= crashWindow {
		i++
	}
	s.crashes = s.crashes[i:]
	return s.crashes
}

// wantedLocked 说明有没有人需要它跑：有登记的文档或 folder。
func (s *Server) wantedLocked() bool { return len(s.docs) > 0 || len(s.folders) > 0 }

// wakeLocked 在需要时启动：Idle 立刻起；Failed 时退避到了就起，没到就排一个到点的重启。
// Disabled、Missing、Stopped 不动（要 Restart）。
func (s *Server) wakeLocked() {
	switch s.state {
	case Idle:
		s.startLocked()
	case Failed:
		if s.retry != nil || s.sess != nil {
			return
		}
		if d := s.retryAt.Sub(s.m.o.Clock.Now()); d > 0 {
			s.armRetryLocked(d)
			return
		}
		s.startLocked()
	}
}

func (s *Server) armRetryLocked(d time.Duration) {
	var t Timer
	t = s.m.o.Clock.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.retry != t {
			return
		}
		s.retry = nil
		if s.state == Failed && s.sess == nil && s.wantedLocked() {
			s.startLocked()
		}
	})
	s.retry = t
}

func (s *Server) stopTimer(t *Timer) {
	if *t != nil {
		(*t).Stop()
		*t = nil
	}
}

func (s *Server) startLocked() {
	if s.sess != nil {
		return
	}
	s.stopTimer(&s.retry)
	sctx, scancel := context.WithCancel(context.Background())
	ss := &session{
		ctx: sctx, cancel: scancel,
		exited: make(chan struct{}), published: map[DocumentURI]bool{}, regs: map[string]string{},
		watchers: map[string][]watcher{}, progress: map[string]*progressItem{},
	}
	s.sess = ss
	folders := s.folderListLocked()
	ss.folders = folders
	s.setStateLocked(Starting, s.err)
	go s.run(ss, folders)
}

// run 在后台起进程、initialize，成功后发 initialized 和所有登记文档的 didOpen。
func (s *Server) run(ss *session, folders []string) {
	ctx, cancel := context.WithTimeout(ss.ctx, s.m.o.InitTimeout)
	defer cancel()
	if !s.launch(ctx, ss, folders) {
		return
	}
	res, ok := s.initialize(ctx, ss, folders)
	if !ok {
		return
	}
	ss.rec.refresh()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss || ss.stopping {
		return
	}
	ss.conn.Notify(MethodInitialized, struct{}{})
	if len(s.spec.Settings) > 0 {
		ss.conn.Notify(MethodDidChangeConfiguration, DidChangeConfigurationParams{Settings: s.spec.Settings})
	}
	ss.caps = res.Capabilities
	ss.enc = res.Capabilities.PositionEncoding
	if ss.enc != UTF8 {
		ss.enc = UTF16
	}
	ss.ready = true
	s.feats.Store(featuresOf(ss.caps, ss.enc))
	s.setStateLocked(Ready, nil)
	s.syncFoldersLocked()
	if s.sess != ss {
		return // 为了加 folder 重启了
	}
	s.syncAllLocked()
	if len(s.docs) == 0 {
		s.armIdleLocked()
	}
}

// launch 取登录环境、找到命令、起进程，连上以后由 watch、watchConn 看着。回 false 是没起来（状态已经设好），
// 或者起的时候被停了、移除了。
func (s *Server) launch(ctx context.Context, ss *session, folders []string) bool {
	watched := false
	defer func() {
		if !watched {
			close(ss.exited)
		}
	}()
	env, err := s.m.env(ctx)
	if ss.ctx.Err() != nil {
		return false // 取环境期间已被停掉或移除，绝不再找路径或起进程
	}
	if err != nil {
		s.logf("登录环境：%v", err)
	}
	var path string
	if len(s.spec.Cmd) == 0 {
		err = &MissingError{}
	} else {
		path, err = LookPath(s.spec.Cmd[0], env)
	}
	if ss.ctx.Err() != nil {
		return false
	}
	if err != nil {
		s.mu.Lock()
		s.failLocked(ss, Missing, err)
		s.mu.Unlock()
		return false
	}
	s.mu.Lock()
	stopped := s.sess != ss || ss.stopping
	s.mu.Unlock()
	if stopped {
		return false
	}
	dir := s.root
	if dir == "" && len(folders) > 0 {
		dir = folders[0]
	}
	ss.errw = &headWriter{ring: &s.ring}
	proc, err := s.m.o.Spawner.Spawn(Command{
		Path: path, Args: s.spec.Cmd[1:], Env: MergeEnv(env, s.spec.Env), Dir: dir, Stderr: ss.errw,
	})
	if err != nil {
		s.mu.Lock()
		s.crashLocked(ss, fmt.Errorf("%w：%v", ErrCrashed, err))
		s.mu.Unlock()
		return false
	}
	rec := newRecord(s.m.o.PidDir, proc.Pid(), path, s.spec.Name)
	conn := NewConn(proc.Stdout(), proc.Stdin(), closers{proc.Stdin(), proc.Stdout()}, s.handler(ss), func(msg string) { s.logf("%s", msg) })
	s.mu.Lock()
	ss.proc, ss.conn, ss.pid, ss.rec = proc, conn, proc.Pid(), rec
	if s.sess != ss || ss.stopping {
		// 起的时候被停了：自己收拾
		s.mu.Unlock()
		ss.kill()
		proc.Wait()
		rec.remove()
		return false
	}
	watched = true
	go s.watch(ss)
	go s.watchConn(ss)
	s.mu.Unlock()
	return true
}

// initialize 发 initialize、等服务器答；回 false 是没答成（状态已经设好）。
func (s *Server) initialize(ctx context.Context, ss *session, folders []string) (res InitializeResult, ok bool) {
	var root *DocumentURI
	if len(folders) > 0 {
		u := FileURI(folders[0])
		root = &u
	}
	k := ss.conn.start(MethodInitialize, InitializeParams{
		ProcessID:             os.Getpid(),
		ClientInfo:            &ClientInfo{Name: "Grove"},
		RootURI:               root,
		Capabilities:          clientCapabilities(),
		InitializationOptions: s.spec.InitOptions,
		WorkspaceFolders:      workspaceFolders(folders),
	})
	if err := k.wait(ctx, &res); err != nil {
		if errors.Is(err, ErrClosed) && ctx.Err() == nil {
			// 多半是进程一起来就退出了（命令不对、rustup 的代理没装组件）：等 watch 按退出处理，错误里带上 stderr 的第一行
			t := time.NewTimer(time.Second)
			select {
			case <-ss.exited:
			case <-t.C:
			}
			t.Stop()
		}
		s.mu.Lock()
		if s.sess == ss && !ss.stopping {
			s.crashLocked(ss, fmt.Errorf("%w：%v", ErrInitFailed, err))
		}
		s.mu.Unlock()
		return res, false
	}
	return res, true
}

// closers 一起关掉 stdin 和 stdout。
type closers []interface{ Close() error }

func (c closers) Close() error {
	for _, x := range c {
		x.Close()
	}
	return nil
}

// watch 等进程退出：不是本端要停的就按崩溃处理。
func (s *Server) watch(ss *session) {
	err := ss.proc.Wait()
	ss.rec.remove()
	s.mu.Lock()
	if s.sess == ss && !ss.stopping {
		if ss.broken != nil {
			err = ss.broken
		} else if err == nil {
			err = fmt.Errorf("退出码 0")
		}
		if ss.ready {
			s.crashLocked(ss, fmt.Errorf("%w：%v", ErrCrashed, err))
		} else {
			s.crashLocked(ss, &EarlyExitError{Line: ss.errw.firstLine(), Err: err})
		}
	}
	s.mu.Unlock()
	ss.kill() // 连同进程组里剩下的子进程
	close(ss.exited)
}

// connGrace 是连接断了（不是坏帧）之后等进程自己退出多久：崩溃时管道先断、退出码随后才到，等到了状态里带的是退出码。
const connGrace = time.Second

// watchConn 等连接断开：进程还活着、状态还是就绪的，就杀掉进程，watch 再按崩溃处理（退避重启、状态带上原因）。
// 坏帧断的马上杀；读到 EOF、写不进去的多半是进程退了（watch 自己会处理），等 connGrace 还没退才算
// （服务器或包着它的脚本关了 stdin / stdout、自己还活着：不杀的话一直显示就绪，请求全是 ErrClosed）。
func (s *Server) watchConn(ss *session) {
	<-ss.conn.Done()
	cause := ss.conn.Err()
	var fe *FrameError
	if errors.As(cause, &fe) {
		cause = fe
	} else {
		t := time.NewTimer(connGrace)
		select {
		case <-ss.exited:
			t.Stop()
			return
		case <-t.C:
		}
	}
	s.mu.Lock()
	mine := s.sess == ss && !ss.stopping
	if mine {
		ss.broken = cause
	}
	s.mu.Unlock()
	if mine {
		ss.kill()
	}
}

// EarlyExitError 是进程在 initialize 回复之前就退出了（命令写错、程序不是语言服务器、rustup 的代理没装这个组件……）。
// errors.Is(err, ErrCrashed) 为真；状态和别的崩溃一样（Failed，退避重启，5 分钟 5 次后 Disabled）。
type EarlyExitError struct {
	// Line 是它 stderr 的第一行非空的内容（最多 headLine 字节）；什么都没写时为 ""。
	Line string
	// Err 是退出的原因（"exit status 1"）。
	Err error
}

func (e *EarlyExitError) Error() string {
	msg := fmt.Sprintf("%v：%v", ErrCrashed, e.Err)
	if e.Line != "" {
		msg += "：" + e.Line
	}
	return msg
}

func (e *EarlyExitError) Unwrap() []error { return []error{ErrCrashed, e.Err} }

// headMax 是每次进程的 stderr 留开头多少字节；headLine 是 EarlyExitError.Line 最长多少字节。
const (
	headMax  = 4 << 10
	headLine = 300
)

// headWriter 把进程的 stderr 写进 Server 的环形缓冲（跨进程留着），同时留下这次进程最开始的 headMax 字节。
type headWriter struct {
	ring *Ring
	mu   sync.Mutex
	head []byte
}

func (w *headWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if n := headMax - len(w.head); n > 0 {
		w.head = append(w.head, p[:min(n, len(p))]...)
	}
	w.mu.Unlock()
	return w.ring.Write(p)
}

// firstLine 是开头那段里第一行非空的内容（去掉首尾空白，太长截断）。
func (w *headWriter) firstLine() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range bytes.Split(w.head, []byte("\n")) {
		if l = bytes.TrimSpace(l); len(l) > 0 {
			return strings.ToValidUTF8(string(l[:min(len(l), headLine)]), "")
		}
	}
	return ""
}

// endLocked 把 ss 从 Server 上摘下：清诊断、文档改回没打开。
func (s *Server) endLocked(ss *session) {
	ss.stopping = true
	if ss.cancel != nil {
		ss.cancel()
	}
	s.sess = nil
	s.clearDiagsLocked(ss)
	for _, ds := range s.docs {
		ds.opened, ds.sender, ds.sent, ds.diags = false, nil, nil, nil
	}
	ss.tokens = nil
	s.stopTimer(&s.idle)
	s.stopTimer(&s.debounce)
	s.feats.Store(nil)
	s.progText, s.progLast = "", time.Time{}
	s.stopTimer(&s.progTimer)
}

// failLocked 是没起来（找不到可执行文件）：不算崩溃。
func (s *Server) failLocked(ss *session, st State, err error) {
	if s.sess != ss {
		return
	}
	s.endLocked(ss)
	go ss.kill()
	s.logf("%v", err)
	s.setStateLocked(st, err)
}

// crashLocked 是意外退出或初始化失败：记一次崩溃，5 分钟内第 5 次就停用，否则退避后（有文档时）自动重启。
func (s *Server) crashLocked(ss *session, err error) {
	if s.sess != ss {
		return
	}
	s.endLocked(ss)
	go ss.kill()
	now := s.m.o.Clock.Now()
	s.recentCrashesLocked()
	s.crashes = append(s.crashes, now)
	n := len(s.crashes)
	s.logf("%v", err)
	if n >= maxCrashes {
		s.logf("%d 分钟内崩溃了 %d 次，停用到手动重启", int(crashWindow/time.Minute), n)
		s.setStateLocked(Disabled, err)
		return
	}
	delay := min(maxBackoff, time.Second<<(n-1))
	s.retryAt = now.Add(delay)
	s.setStateLocked(Failed, err)
	if len(s.docs) > 0 {
		s.armRetryLocked(delay)
	}
}

// stopLocked 停掉进程（shutdown → exit → 到 timeout 杀进程组），状态改为 next；返回的通道在进程收拾完后关闭。
// then 不为 nil 时在收拾完后调（不拿锁）。
func (s *Server) stopLocked(timeout time.Duration, next State, then func()) <-chan struct{} {
	done := make(chan struct{})
	s.stopTimer(&s.retry)
	ss := s.sess
	if ss == nil {
		if next != Idle || s.state == Starting || s.state == Ready {
			s.setStateLocked(next, nil)
		}
		go func() {
			if then != nil {
				then()
			}
			close(done)
		}()
		return done
	}
	s.endLocked(ss)
	s.setStateLocked(next, nil)
	go func() {
		s.shutdown(ss, timeout)
		if then != nil {
			then()
		}
		close(done)
	}()
	return done
}

// shutdown 按协议停进程：就绪时发 shutdown（最多等一半时间）→ exit → 等退出，到 timeout 的九成还没退就杀进程组；
// 还没就绪时直接杀进程组，不白等九成超时。
func (s *Server) shutdown(ss *session, timeout time.Duration) {
	start := time.Now()
	s.mu.Lock()
	proc, conn, ready := ss.proc, ss.conn, ss.ready
	s.mu.Unlock()
	if proc == nil {
		// 还在取环境或起进程（Spawner.Spawn / newRecord）：run 看到 stopping 会自己收拾并关闭 ss.exited，
		// 这里最多等 timeout，确保 StopAll 返回前新进程已清理完毕。
		wait := time.NewTimer(max(0, timeout))
		defer wait.Stop()
		select {
		case <-ss.exited:
		case <-wait.C:
			s.logf("启动期间停止超时，进程尚未收尾")
		}
		return
	}
	if ready {
		ctx, cancel := context.WithTimeout(context.Background(), timeout/2)
		conn.Call(ctx, MethodShutdown, nil, nil)
		cancel()
		conn.Notify(MethodExit, nil)
		killAt := time.NewTimer(max(0, timeout*9/10-time.Since(start)))
		defer killAt.Stop()
		select {
		case <-ss.exited:
		case <-killAt.C:
		}
	}
	ss.kill()
	grace := time.NewTimer(max(0, timeout-time.Since(start)) + 50*time.Millisecond)
	defer grace.Stop()
	select {
	case <-ss.exited:
	case <-grace.C:
		s.logf("SIGKILL 之后进程还没退出")
	}
}

func (s *Server) restartLocked() {
	s.crashes = nil
	s.retryAt = time.Time{}
	s.stopTimer(&s.retry)
	if s.sess != nil {
		s.restartSessionLocked()
		return
	}
	s.setStateLocked(Idle, nil)
	if s.wantedLocked() {
		s.startLocked()
	}
}

// restartSessionLocked 停掉现在的进程，收拾完后（还有人要、没被别人改了状态时）重新启动。
func (s *Server) restartSessionLocked() {
	s.stopLocked(s.m.o.StopTimeout, Idle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.state == Idle && s.sess == nil && s.wantedLocked() {
			s.startLocked()
		}
	})
}

// requestLocked 把请求排进 ss 的连接，记一个在途的（有在途的就不空闲关闭）：等完了要调 reqDone。
func (s *Server) requestLocked(ss *session, method string, params any) *call {
	ss.inFlight++
	s.stopTimer(&s.idle)
	return ss.conn.start(method, params)
}

func (s *Server) reqDone(ss *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ss.inFlight > 0 {
		ss.inFlight--
	}
	if s.sess == ss {
		s.armIdleLocked()
	}
}

func (s *Server) armIdleLocked() {
	if len(s.docs) > 0 || s.sess == nil || s.sess.inFlight > 0 || s.idle != nil {
		return
	}
	var t Timer
	t = s.m.o.Clock.AfterFunc(time.Duration(s.m.idle.Load()), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.idle != t {
			return
		}
		s.idle = nil
		if len(s.docs) == 0 && s.sess != nil && s.sess.inFlight == 0 {
			s.logf("没有打开的文档，空闲关闭")
			s.stopLocked(s.m.o.StopTimeout, Idle, nil)
		}
	})
	s.idle = t
}

// ---- 文档 ----

// Open 登记 d（持有者第一次拿到这个文件时调）：这个 URI 的第一个持有者会让服务器收到 didOpen（没就绪时等就绪后发），
// 已经有别的持有者时只登记。d.Root 记成 d.Owner 的 folder。需要时启动服务器。不阻塞。
func (s *Server) Open(d Doc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	uri := FileURI(d.Path)
	ds := s.docs[uri]
	if ds == nil {
		lang := s.spec.LanguageID(d.Path)
		if lang == "" {
			lang = "plaintext"
		}
		ds = &docState{uri: uri, path: d.Path, langID: lang, holders: map[any]*holding{}}
		s.docs[uri] = ds
	}
	h := ds.holders[d.Holder]
	if h == nil {
		h = &holding{owner: d.Owner, root: d.Root}
		ds.holders[d.Holder] = h
	}
	h.version, h.text = d.Version, d.Text
	ds.want = d.Holder
	s.stopTimer(&s.idle)
	if d.Root != "" {
		s.addFolderLocked(d.Owner, d.Root)
	}
	s.wakeLocked()
	if s.sess != nil && s.sess.ready && !ds.opened {
		s.syncDocLocked(s.sess, ds)
		return
	}
	s.scheduleSyncLocked()
}

// Change 记下 d 的新版本，防抖后发整份文本的 didChange（这个持有者成为发送者）。没登记过的当 Open。不阻塞。
func (s *Server) Change(d Doc) {
	s.mu.Lock()
	ds := s.docs[FileURI(d.Path)]
	var h *holding
	if ds != nil {
		h = ds.holders[d.Holder]
	}
	if h == nil {
		s.mu.Unlock()
		s.Open(d)
		return
	}
	defer s.mu.Unlock()
	h.version, h.text = d.Version, d.Text
	ds.want = d.Holder
	s.scheduleSyncLocked()
}

// Save 在 d 存盘后调：先把没发的改动发出去，服务器要 didSave 时再发（不带文本）。不阻塞。
func (s *Server) Save(d Doc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ds := s.docs[FileURI(d.Path)]
	if ds == nil || ds.holders[d.Holder] == nil {
		return
	}
	h := ds.holders[d.Holder]
	h.version, h.text = d.Version, d.Text
	ds.want = d.Holder
	ss := s.sess
	if ss == nil || !ss.ready {
		return
	}
	s.syncDocLocked(ss, ds)
	if ss.caps.Sync.Save {
		ss.conn.Notify(MethodDidSave, DidSaveParams{TextDocument: TextDocumentIdentifier{URI: ds.uri}})
	}
}

// Close 去掉 holder 对 path 的登记；最后一个持有者走了就发 didClose。没有文档了开始空闲计时。不阻塞。
func (s *Server) Close(holder any, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ds := s.docs[FileURI(path)]; ds != nil {
		s.closeLocked(ds, holder)
	}
	s.armIdleLocked()
}

func (s *Server) closeLocked(ds *docState, holder any) {
	if ds.holders[holder] == nil {
		return
	}
	delete(ds.holders, holder)
	if len(ds.holders) == 0 {
		if ss := s.sess; ss != nil && ss.ready && ds.opened {
			ss.conn.Notify(MethodDidClose, DidCloseParams{TextDocument: TextDocumentIdentifier{URI: ds.uri}})
		}
		delete(s.docs, ds.uri)
		return
	}
	if ds.want == holder || ds.sender == holder {
		for k := range ds.holders {
			ds.want = k // 换成剩下的随便哪个：它的文本可能不一样，下次同步时整份发
			break
		}
		s.scheduleSyncLocked()
	}
}

// dropLocked 关掉 owner 的文档、去掉它的 folder；root 不为空时只管这个根下的，all 为 true 时管全部。
// 返回有没有拿掉东西（owner 在这个 Server 上登记过）。
func (s *Server) dropLocked(owner any, root string, all bool) (dropped bool) {
	for _, ds := range s.docs {
		for holder, h := range ds.holders {
			if h.owner == owner && (all || h.root == root) {
				s.closeLocked(ds, holder)
				dropped = true
			}
		}
	}
	for ref := range s.folders {
		if ref.owner == owner && (all || ref.root == root) {
			delete(s.folders, ref)
			dropped = true
		}
	}
	s.syncFoldersLocked()
	s.armIdleLocked()
	return dropped
}

func (s *Server) scheduleSyncLocked() {
	if s.sess == nil || !s.sess.ready {
		return // 就绪时一起发
	}
	d := s.m.o.Debounce
	if d < 0 {
		s.syncAllLocked()
		return
	}
	if s.debounce == nil {
		var t Timer
		t = s.m.o.Clock.AfterFunc(d, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.debounce != t {
				return
			}
			s.debounce = nil
			s.syncAllLocked()
		})
		s.debounce = t
	}
}

func (s *Server) syncAllLocked() {
	ss := s.sess
	if ss == nil || !ss.ready {
		return
	}
	uris := make([]DocumentURI, 0, len(s.docs))
	for u := range s.docs {
		uris = append(uris, u)
	}
	slices.Sort(uris)
	for _, u := range uris {
		s.syncDocLocked(ss, s.docs[u])
	}
}

// syncDocLocked 让服务器拿到 ds.want 的最新文本：没打开发 didOpen，发送者或版本变了发 didChange（能增量时只发改动）。
// 消息只排进连接的写队列，文本在写 goroutine 里才拼出来。
func (s *Server) syncDocLocked(ss *session, ds *docState) {
	h := ds.holders[ds.want]
	if h == nil {
		for k, v := range ds.holders {
			ds.want, h = k, v
			break
		}
		if h == nil {
			return
		}
	}
	if ds.opened && ds.sender == ds.want && len(ds.sent) > 0 && ds.sent[len(ds.sent)-1].version == h.version {
		return
	}
	s.wire++
	v := s.wire
	if !ds.opened {
		var p didOpenWire
		p.TextDocument.URI, p.TextDocument.LanguageID, p.TextDocument.Version = ds.uri, ds.langID, v
		p.TextDocument.Text = lazyText{h.text}
		ss.conn.Notify(MethodDidOpen, p)
		ds.opened = true
	} else {
		// 服务器要增量、发送者没换、上次发的就是这个发送者的文本时只发改了的那段（在写 goroutine 里算，见 Diff）；
		// 否则发整份
		c := changeWire{cur: h.text, enc: ss.enc}
		if n := len(ds.sent); ss.caps.Sync.Kind == 2 && ds.sender == ds.want && n > 0 && ds.sent[n-1].holder == ds.want {
			c.old = ds.sent[n-1].text
		}
		ss.conn.Notify(MethodDidChange, didChangeWire{
			TextDocument:   VersionedTextDocumentIdentifier{URI: ds.uri, Version: v},
			ContentChanges: []changeWire{c},
		})
	}
	ds.sender = ds.want
	ds.sent = append(ds.sent, sentSnap{wire: v, holder: ds.want, version: h.version, text: h.text})
	if len(ds.sent) > keepSent {
		ds.sent = slices.Delete(ds.sent, 0, len(ds.sent)-keepSent)
	}
}

// ---- 服务器发来的 ----

func (s *Server) handler(ss *session) Handler {
	return func(m *Incoming) (any, error) {
		switch m.Method {
		case MethodPublishDiagnostics:
			p, raws, err := decodePublish(m.Params)
			if err != nil {
				s.logf("publishDiagnostics 解不开：%v", err)
				return nil, nil
			}
			s.onDiagnostics(ss, p, raws)
			return nil, nil
		case MethodLogMessage, MethodShowMessage, MethodShowMessageRequest:
			var p LogMessageParams
			json.Unmarshal(m.Params, &p)
			fmt.Fprintf(&s.ring, "%s\n", strings.TrimRight(p.Message, "\n"))
			return nil, nil // showMessageRequest 回 null：不替用户选（gopls 问要不要开遥测）
		case MethodConfiguration:
			var p ConfigurationParams
			if err := json.Unmarshal(m.Params, &p); err != nil {
				return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
			}
			out := make([]any, len(p.Items))
			for i, it := range p.Items {
				out[i] = section(s.spec.Settings, it.Section)
			}
			return out, nil
		case MethodWorkDoneProgressCreate:
			return nil, nil // token 不用先登记：$/progress 来了按 token 记
		case MethodProgress:
			var p ProgressParams
			if json.Unmarshal(m.Params, &p) == nil {
				s.onProgress(ss, p)
			}
			return nil, nil
		case MethodRegisterCapability:
			var p RegistrationParams
			if err := json.Unmarshal(m.Params, &p); err != nil {
				return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
			}
			s.onRegister(ss, p)
			return nil, nil
		case MethodUnregisterCapability:
			var p UnregistrationParams
			json.Unmarshal(m.Params, &p)
			s.onUnregister(ss, p)
			return nil, nil
		case MethodShowDocument:
			return ShowDocumentResult{Success: false}, nil // 不替服务器打开浏览器或文件
		case MethodApplyEdit:
			return s.onApplyEdit(ss, m.Params), nil // 没有令牌时立刻回 applied=false；有时是 Deferred
		case MethodWorkspaceFolders:
			s.mu.Lock()
			defer s.mu.Unlock()
			return workspaceFolders(ss.folders), nil
		}
		if m.IsCall() {
			return nil, &Error{Code: CodeMethodNotFound, Message: "不支持 " + m.Method}
		}
		return nil, nil // telemetry/event 等通知：不用
	}
}

// section 按 "a.b" 在 settings 里找一节；"" 是整份，找不到是 nil（回 null）。
func section(settings map[string]any, name string) any {
	if name == "" {
		if settings == nil {
			return nil
		}
		return settings
	}
	var cur any = settings
	for _, part := range strings.Split(name, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		if cur, ok = m[part]; !ok {
			return nil
		}
	}
	return cur
}

// decodePublish 解 publishDiagnostics：p.Diagnostics 是解好的，raws 是同样的那几条原样（最多 MaxDiagnostics 条），
// 代码操作的 context 要原样发回去（data、relatedInformation 等字段这里不解）。
func decodePublish(b json.RawMessage) (PublishDiagnosticsParams, []json.RawMessage, error) {
	var w struct {
		URI         DocumentURI       `json:"uri"`
		Version     *int32            `json:"version"`
		Diagnostics []json.RawMessage `json:"diagnostics"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return PublishDiagnosticsParams{}, nil, err
	}
	p := PublishDiagnosticsParams{URI: w.URI, Version: w.Version}
	raws := w.Diagnostics
	if len(raws) > MaxDiagnostics {
		raws = raws[:MaxDiagnostics]
	}
	p.Diagnostics = make([]Diagnostic, len(raws))
	for i, r := range raws {
		if err := json.Unmarshal(r, &p.Diagnostics[i]); err != nil {
			return PublishDiagnosticsParams{}, nil, err
		}
	}
	return p, raws, nil
}

func (s *Server) onDiagnostics(ss *session, p PublishDiagnosticsParams, raws []json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss {
		return
	}
	items := p.Diagnostics
	if len(items) > MaxDiagnostics {
		items = items[:MaxDiagnostics]
	}
	if len(items) == 0 {
		items = nil
	}
	path, _ := p.URI.Path()
	uri := p.URI
	if path != "" {
		uri = FileURI(path)
	}
	ev := Diagnostics{Server: s.spec.Name, URI: uri, Path: path, Encoding: ss.enc, Items: items}
	if ds := s.docs[uri]; ds != nil && len(ds.sent) > 0 {
		snap := ds.sent[len(ds.sent)-1]
		if p.Version != nil {
			i := slices.IndexFunc(ds.sent, func(x sentSnap) bool { return x.wire == *p.Version })
			if i < 0 {
				return // 对着太旧（或没发过）的版本：丢掉，新的会再来
			}
			snap = ds.sent[i]
		}
		ev.Holder, ev.Version, ev.Text = snap.holder, snap.version, snap.text
		ds.diags = nil
		for i := range min(len(raws), len(items)) {
			ds.diags = append(ds.diags, rawDiag{r: items[i].Range, raw: raws[i]})
		}
	}
	ss.published[uri] = items != nil
	s.emitDiagLocked(ev)
}

// ---- 请求 ----

// Definition 问 d 里字节 off 处的定义。会先把 d 的文本同步给服务器。没就绪返回 ErrNotReady，
// ctx 取消时给服务器发 $/cancelRequest 并返回 ctx.Err()。结果带请求时的 Holder 和 Version。
func (s *Server) Definition(ctx context.Context, d Doc, off int) (Definition, error) {
	var locs Locations
	_, enc, _, err := s.callRaw(ctx, &d, MethodDefinition, func(c ServerCapabilities) bool { return c.DefinitionProvider }, posParams(d, off), &locs)
	if err != nil {
		return Definition{}, err
	}
	return Definition{Holder: d.Holder, Version: d.Version, Encoding: enc, Locations: locs}, nil
}

// Hover 问 d 里字节 off 处的悬停内容；同 Definition。
func (s *Server) Hover(ctx context.Context, d Doc, off int) (Hover, error) {
	var res HoverResult
	_, enc, _, err := s.callRaw(ctx, &d, MethodHover, func(c ServerCapabilities) bool { return c.HoverProvider }, posParams(d, off), &res)
	if err != nil {
		return Hover{}, err
	}
	h := Hover{Holder: d.Holder, Version: d.Version, Contents: res.Contents, Start: -1, End: -1}
	if res.Range != nil {
		h.Start, h.End = ToOff(d.Text, res.Range.Start, enc), ToOff(d.Text, res.Range.End, enc)
	}
	return h, nil
}
