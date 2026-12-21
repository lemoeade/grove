package termd

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/shellrun"
)

// session 是 termd 里的一个 shell：伪终端加一个没有界面的 terminal.Terminal，shell 的输出喂给它，
// 接着的窗口看它的镜像帧（terminal.Mirror），一格一格和它一样；窗口的大小、敲的字经 termd 给 shell。
// 一个会话同时只给一个窗口接（新接的把旧的挤掉）。shell 退出了会话还在，直到窗口关掉它，
// 或者没有窗口接着过了 Server.Linger（见 lingerLocked）。
type session struct {
	srv  *Server
	info Info // Sid、WS、Repo、Started 不变，其余在 mu 下

	mu        sync.Mutex
	term      *terminal.Terminal
	proc      *proc
	pumped    chan struct{} // 输出读完了
	inq       chan []byte   // 敲的字，inputLoop 一笔一笔写给伪终端（见 input）
	cols      int
	rows      int
	cellW     int
	cellH     int
	cl        *client
	framing   bool      // 排着一帧
	lastFrame time.Time // 上一帧是什么时候发的（见 frameSoon）
	dir       string    // OSC 7 最近报的
	rang      bool      // 这一笔输出里响了铃 / 要了通知（Feed 里的回调写，output 读完清；都在 s.mu 下）
	bell      bool      // 响过铃但当时没有窗口接着：接上时补一帧
	said      string    // 最近要的通知的文字，随下一个 frameBell 发；光响铃为空
	exited    bool
	killed    bool
	linger    int // 每排一次拿掉（lingerLocked）、每接上一次加一：到点时对不上就是作废了
}

// headless 把 termd 这边的终端接到 shell：它什么也不读（termd 自己 Feed），
// 写的是终端对程序的问题的回答（光标在哪、颜色），和敲的字一样排给 inputLoop。不能直接写伪终端：
// Feed 拿着 s.mu 调到这里，程序不读 stdin 时写会一直卡着，整个会话就锁死了。
type headless struct {
	inq     chan []byte
	started atomic.Bool // shell 起来了：之前喂的旧回滚里的问题不答
	closed  chan struct{}
	once    sync.Once
}

func (h *headless) Read([]byte) (int, error) {
	<-h.closed
	return 0, io.EOF
}

func (h *headless) Write(p []byte) (int, error) {
	if h.started.Load() {
		select {
		case h.inq <- bytes.Clone(p):
		default: // 排满了：程序不读，也就不等这个回答
		}
	}
	return len(p), nil
}

func (h *headless) Close() error {
	h.once.Do(func() { close(h.closed) })
	return nil
}

// maxCols、maxRows 是一个会话最大多少列、多少行，再大的按它算（窗口从 hello、resized 里知道实际的大小）。
// 大小是套接字上来的数：十万列 × 十万行的会话画一帧要走一百亿个格子，它拿着自己的锁出不来，list 也跟着等到超时。
// 8K 的屏上 5 像素宽的字是 1536 列。
const (
	maxCols = 4096
	maxRows = 2048
)

func newSession(srv *Server, sid string, req NewReq) (*session, error) {
	cols, rows := min(req.Cols, maxCols), min(req.Rows, maxRows)
	if cols <= 0 || rows <= 0 {
		cols, rows = 80, 24
	}
	inq := make(chan []byte, inputQueue)
	h := &headless{inq: inq, closed: make(chan struct{})}
	var s *session
	// 响铃、通知的回调在 Feed 里同步调（output 拿着 s.mu），这里只记一笔，output 喂完再告诉窗口。
	// 终端自己分得清 OSC 里当结束符的 BEL 和真的响铃，不用自己扫输出。
	rang := func(said string) {
		if s != nil {
			s.rang = true
			if said != "" { // 同一笔里又响铃又要通知的，留着文字
				s.said = said[:min(len(said), maxSaid)]
			}
		}
	}
	term, err := terminal.New(terminal.Options{
		Conn:       h,
		Scrollback: req.Scrollback,
		// 程序读剪贴板（OSC 52）交给接着的窗口去答，它照常问用户
		ClipboardRead: terminal.ClipboardForward,
		OnBell:        func() { rang("") },
		OnNotify:      func(title, body string) { rang(cmp.Or(body, title)) },
	})
	if err != nil {
		return nil, err
	}
	term.Resize(cols, rows)
	if req.CellW > 0 && req.CellH > 0 {
		term.ResizePixels(cols, rows, req.CellW, req.CellH)
	}
	if len(req.Feed) > 0 { // 上次的回滚赶在 shell 的第一笔输出之前，提示符接在它下面
		term.Feed(req.Feed)
	}
	dir := req.Dir
	if st, err := os.Stat(dir); dir == "" || err != nil || !st.IsDir() {
		dir, _ = os.UserHomeDir()
	}
	env := req.Env
	if len(env) == 0 {
		env = os.Environ()
	}
	path, args := shellCommand(req.Shell, req.Args, env)
	pr, err := startProc(procSpec{
		Path: path, Args: args, Dir: dir, Env: shellEnv(env),
		Cols: cols, Rows: rows, CellW: req.CellW, CellH: req.CellH,
	})
	if err != nil {
		term.Close()
		return nil, err
	}
	h.started.Store(true)
	s = &session{
		srv:  srv,
		info: Info{Sid: sid, WS: req.WS, Repo: req.Repo, Dir: dir, Pid: pr.pid(), Started: time.Now()},
		term: term, proc: pr, pumped: make(chan struct{}), inq: inq,
		cols: cols, rows: rows, cellW: req.CellW, cellH: req.CellH,
	}
	go s.pump()
	go s.wait()
	go s.inputLoop()
	return s, nil
}

// shellCommand 和终端插件一样：设置里的 shell 带 -l（终端配置有参数时是那些参数；Windows 上 cmd / PowerShell / wsl 不带 -l，见 shellrun.NoLoginFlag）；
// 没设是 env 里的 $SHELL（没有是 shellrun.System），Windows 下优先 pwsh.exe / powershell.exe，其次 %COMSPEC% / cmd.exe（也是 shellrun.System）；
// argv[0] 前面加 - 当登录 shell。不带路径分隔符的 shell（配置里写 fish）按 env 里的 PATH 找。
func shellCommand(shell string, args, env []string) (string, []string) {
	if shell != "" {
		path := lookPath(shell, env)
		if len(args) > 0 {
			return path, append([]string{shell}, args...)
		}
		if runtime.GOOS == "windows" && shellrun.NoLoginFlag(shell) {
			return path, []string{shell}
		}
		return path, []string{shell, "-l"}
	}
	if runtime.GOOS == "windows" {
		for _, cand := range []string{"pwsh.exe", "powershell.exe"} {
			if p := lookPath(cand, env); p != cand {
				return p, []string{p}
			}
		}
		for _, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "COMSPEC") && v != "" {
				shell = v
			}
		}
		if shell == "" {
			shell = shellrun.System()
		}
		return shell, []string{shell}
	}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok && v != "" {
			shell = v
		}
	}
	if shell == "" {
		shell = shellrun.System()
	}
	return shell, []string{"-" + filepath.Base(shell)}
}

// lookPath 是 name 在 env 的 PATH 里找到的可执行文件；带路径分隔符的、找不到的原样。跳过空项和相对路径。
func lookPath(name string, env []string) string {
	if strings.Contains(name, "/") || (runtime.GOOS == "windows" && strings.Contains(name, `\`)) {
		return name
	}
	for _, kv := range slices.Backward(env) {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || (k != "PATH" && !(runtime.GOOS == "windows" && strings.EqualFold(k, "PATH"))) {
			continue
		}
		for _, d := range filepath.SplitList(v) {
			if d == "" || !filepath.IsAbs(d) {
				continue
			}
			p := filepath.Join(d, name)
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && (runtime.GOOS == "windows" || fi.Mode()&0o111 != 0) {
				return p
			}
			if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
				pe := p + ".exe"
				if fi, err := os.Stat(pe); err == nil && fi.Mode().IsRegular() {
					return pe
				}
			}
		}
		break
	}
	return name
}

// shellEnv 是给 shell 的环境：应用的，加上终端插件设的那几个和 TERM_PROGRAM=Grove（原来有的同名的都换掉）。
func shellEnv(base []string) []string {
	env := slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "TERM" || k == "COLORTERM" || k == "TERM_PROGRAM"
	})
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=Grove")
	if !slices.ContainsFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "LANG" || k == "LC_ALL" || k == "LC_CTYPE"
	}) {
		env = append(env, "LANG=en_US.UTF-8")
	}
	return env
}

// pump 读 shell 的输出直到读完。
func (s *session) pump() {
	defer close(s.pumped)
	buf := make([]byte, 64<<10)
	for {
		n, err := s.proc.Read(buf)
		if n > 0 {
			s.output(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (s *session) output(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killed {
		return
	}
	s.term.Feed(p)
	if s.cl == nil {
		s.info.AwayTo = time.Now()
		if s.info.AwayFrom.IsZero() {
			s.info.AwayFrom = s.info.AwayTo
		}
	}
	if d := s.term.Dir(); d != "" && d != s.dir {
		// 镜像帧里没有 OSC 7：目录单独告诉窗口
		s.dir = d
		if s.cl != nil {
			s.cl.send(frameDir, []byte(d))
		}
	}
	if s.rang {
		s.rang = false
		if s.cl != nil {
			s.cl.send(frameBell, []byte(s.said))
			s.said = ""
		} else {
			s.bell = true
		}
	}
	s.frameSoon()
}

// wait 等 shell 退出：等输出读完（后台还有进程开着伪终端的话最多 200 毫秒，之后挂断它），
// 发最后一帧和退出码。被关掉的会话之后就没了。
func (s *session) wait() {
	<-s.proc.done
	select {
	case <-s.pumped:
	case <-time.After(200 * time.Millisecond):
	}
	s.proc.closeMaster() // 读完了的也要关，不然漏一个文件描述符
	<-s.pumped
	s.mu.Lock()
	s.exited = true
	s.info.Exited, s.info.Code = true, s.proc.code
	s.draw() // 积压着也发：要在退出消息前面到，后面也不会再有了
	cl := s.cl
	if cl != nil {
		cl.send(frameExited, binary.BigEndian.AppendUint32(nil, uint32(int32(s.proc.code))))
	}
	killed := s.killed
	if killed {
		s.cl = nil
		if cl != nil {
			cl.mirror.Close()
			cl.end()
		}
	}
	s.lingerLocked()
	s.mu.Unlock()
	s.srv.logf("会话 %s：shell %d 退出，退出码 %d", s.info.Sid, s.info.Pid, s.proc.code)
	if killed {
		s.term.Close()
	}
}

// kill 关掉会话：从 termd 里拿掉，shell 挂断（收到 SIGHUP）。by 是哪个窗口要关的（nil 是 termd 自己）：
// 它已经被别的窗口挤掉了就不算数。
func (s *session) kill(by *client) {
	s.mu.Lock()
	if s.killed || by != nil && s.cl != by {
		s.mu.Unlock()
		return
	}
	s.killed = true
	exited := s.exited
	cl := s.cl
	if exited {
		s.cl = nil
	}
	s.mu.Unlock()
	s.srv.remove(s)
	if exited {
		// shell 早退了，wait 已经走完：这里收尾
		if cl != nil {
			cl.mirror.Close()
			cl.end()
		}
		s.term.Close()
		return
	}
	s.proc.hangup()
}

// attach 让 c 接上会话：之前接着的被挤掉（收到 gone "kicked"）；先换成 c 的大小，
// 然后 hello、从头来的第一帧，之后跟着输出发帧。会话已经关了返回 false。
func (s *session) attach(c *client, cols, rows, cellW, cellH int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killed {
		return false
	}
	if old := s.cl; old != nil {
		s.cl = nil
		old.mirror.Close()
		old.send(frameGone, []byte("kicked"))
		old.end()
	}
	s.linger++
	s.resizeLocked(cols, rows, cellW, cellH)
	m, err := s.term.NewMirror()
	if err != nil {
		return false
	}
	c.mirror = m
	s.cl = c
	// Hello 先发：第一帧带着整个回滚，几十 MB 的要画好几秒，窗口等 Hello 是有时限的（open）
	hello, _ := json.Marshal(Hello{Sid: s.info.Sid, Pid: s.info.Pid, Cols: s.cols, Rows: s.rows, Exited: s.exited, Code: s.info.Code, Dir: s.dir})
	c.send(frameHello, hello)
	first, due := m.Frame()
	if len(first) > 0 {
		c.send(frameOutput, first)
	}
	if due { // 程序正在同步更新（模式 2026），这一帧是空的：晚点补，不然没有新输出就一直空着
		s.frameIn(frameSyncDelay)
	}
	if s.bell {
		s.bell = false
		c.send(frameBell, []byte(s.said))
		s.said = ""
	}
	return true
}

func (s *session) detach(c *client) {
	s.mu.Lock()
	if s.cl == c {
		s.cl = nil
		s.info.AwayFrom, s.info.AwayTo = time.Time{}, time.Time{}
		c.mirror.Close()
		s.lingerLocked()
	}
	s.mu.Unlock()
}

// lingerLocked 在 shell 退出了、没有窗口接着时排一次拿掉：过 Server.Linger 还是没人接（期间接上过就作废）就关掉会话。
// 退出了的会话留着没用，留着 termd 就永远闲不下来。s.mu 拿着。
func (s *session) lingerLocked() {
	if !s.exited || s.killed || s.cl != nil {
		return
	}
	s.linger++
	n := s.linger
	time.AfterFunc(s.srv.linger(), func() {
		s.mu.Lock()
		stale := n != s.linger || s.cl != nil || s.killed
		s.mu.Unlock()
		if !stale {
			s.srv.logf("会话 %s：退出了、没有窗口接着，拿掉", s.info.Sid)
			s.kill(nil)
		}
	})
}

// inputQueue 是一个会话最多排着几笔还没写进伪终端的输入，再多的丢掉。
const inputQueue = 256

// input 把敲的字排给 inputLoop，不在这里写：前台程序不读 stdin 时伪终端的输入满了、写会一直卡着，
// 读连接的循环（stream）卡在这里就收不到之后的 kill / detach，窗口那边写连接也跟着卡住。
// c 已经被别的窗口挤掉了的不收。
func (s *session) input(c *client, p []byte) {
	s.mu.Lock()
	ok := s.cl == c && !s.exited && !s.killed
	s.mu.Unlock()
	if !ok {
		return
	}
	select {
	case s.inq <- p:
	default:
		s.srv.logf("会话 %s：程序不读输入，排着的太多，丢掉 %d 字节", s.info.Sid, len(p))
	}
}

// inputLoop 按顺序把敲的字写进伪终端，直到 shell 退出；关掉会话时伪终端关了，卡着的写也就返回了。
func (s *session) inputLoop() {
	for {
		select {
		case p := <-s.inq:
			if _, err := s.proc.Write(p); err != nil {
				return
			}
		case <-s.proc.done:
			return
		}
	}
}

func (s *session) resize(c *client, cols, rows, cellW, cellH int) {
	s.mu.Lock()
	if s.cl == c {
		s.resizeLocked(cols, rows, cellW, cellH)
	}
	s.mu.Unlock()
}

// resizeLocked 换大小：只是格子的像素变了就只告诉终端和 shell；列 / 行变了先按旧大小发完帧，
// 再换、告诉窗口（resized，窗口的终端在这之后的帧前面跟着换），再发新大小的帧。s.mu 拿着。
func (s *session) resizeLocked(cols, rows, cellW, cellH int) {
	if cols <= 0 || rows <= 0 || s.killed {
		return
	}
	cols, rows = min(cols, maxCols), min(rows, maxRows)
	if cellW > 0 && cellH > 0 && (cellW != s.cellW || cellH != s.cellH) {
		s.cellW, s.cellH = cellW, cellH
		s.term.ResizePixels(s.cols, s.rows, cellW, cellH)
		if !s.exited {
			s.proc.resize(s.cols, s.rows, cellW, cellH)
		}
	}
	if cols == s.cols && rows == s.rows {
		return
	}
	s.frame()
	s.cols, s.rows = cols, rows
	s.term.Resize(cols, rows)
	if !s.exited {
		s.proc.resize(cols, rows, s.cellW, s.cellH)
	}
	if s.cl != nil {
		s.cl.send(frameResized, uint32s(cols, rows))
	}
	s.frame()
}

// clear 是窗口里的 ⌘K：清掉回滚和光标那行上面的，提示符挪到顶上；全屏程序里不清，告诉窗口。
func (s *session) clear(c *client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killed || s.cl != c {
		return
	}
	if !s.term.ClearScreen() {
		s.cl.send(frameNoClear, nil)
		return
	}
	s.frameSoon()
}

func (s *session) useTheme(c *client, p []byte) {
	var th terminal.Theme
	if json.Unmarshal(p, &th) != nil {
		return
	}
	s.mu.Lock()
	if !s.killed && s.cl == c {
		s.term.UseTheme(&th)
	}
	s.mu.Unlock()
}

// 输出之后等多久再发帧：程序重画是一块一块来的。刚安静过（frameQuiet）的很快就发，敲的字马上看得到；
// 一直在输出的按屏幕的刷新率发。同步更新里（模式 2026）的等它更新完。
const (
	frameDelay       = 4 * time.Millisecond
	frameStreamDelay = 16 * time.Millisecond
	frameQuiet       = 32 * time.Millisecond
	frameSyncDelay   = 50 * time.Millisecond
)

// frameSoon 过一会儿给窗口发一帧。s.mu 拿着。
func (s *session) frameSoon() {
	if time.Since(s.lastFrame) < frameQuiet {
		s.frameIn(frameStreamDelay)
	} else {
		s.frameIn(frameDelay)
	}
}

// frameIn 过 d 给窗口发一帧；已经排着一帧的就等那一帧。s.mu 拿着。
func (s *session) frameIn(d time.Duration) {
	if s.framing || s.cl == nil {
		return
	}
	s.framing = true
	time.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.framing = false
		s.frame()
	})
}

// frame 发给窗口让它的终端和这边一样的那一帧；程序在同步更新里（模式 2026）时这一帧要晚点，50 毫秒后再来。
// 窗口还积压着很多没读的也晚点：一帧只带和上一帧的差别，攒着一起发不少东西。s.mu 拿着。
func (s *session) frame() {
	if s.cl != nil && s.cl.behind() {
		s.frameIn(frameSyncDelay)
		return
	}
	s.draw()
}

// draw 是 frame，不管窗口积压了多少。s.mu 拿着。
func (s *session) draw() {
	if s.cl == nil {
		return
	}
	f, due := s.cl.mirror.Frame()
	if len(f) > 0 {
		s.lastFrame = time.Now()
		s.cl.send(frameOutput, f)
	}
	if due {
		s.frameIn(frameSyncDelay)
	}
}

// snapshot 是 list 里的这一条。
func (s *session) snapshot() Info {
	s.mu.Lock()
	in := s.info
	if s.dir != "" {
		in.Dir = s.dir
	}
	in.Attached = s.cl != nil
	exited := s.exited
	s.mu.Unlock()
	if !exited {
		in.Busy = s.proc.busy()
	}
	return in
}

var (
	// clientMaxBytes 是一个窗口积压的帧超过多少字节就先不给它画新的（behind）。
	clientMaxBytes int64 = 32 << 20
	// clientWriteTimeout 是一帧最多写多久。
	clientWriteTimeout = 5 * time.Second
	// clientEndGrace 是 end 之后最多再写多久。
	clientEndGrace = 200 * time.Millisecond
)

// maxOutput 是一段屏幕帧最多多少字节，更长的切开发。
const maxOutput = 1 << 20

// client 是接着一个会话的那条连接。帧先进 out，由 writeLoop 写出去：会话的锁里不等网络。
type client struct {
	conn   net.Conn
	out    chan []byte  // nil 是"写完前面的就关"
	queued atomic.Int64 // out 里有多少字节
	done   chan struct{}
	once   sync.Once
	mirror *terminal.Mirror
	// unheard 是第一帧（接上时的 hello）就没写出去：那头没等到回答就走了。writeLoop 在关 done 之前记
	unheard atomic.Bool

	maxBytes               int64
	writeTimeout, endGrace time.Duration
}

func newClient(conn net.Conn) *client {
	c := &client{
		conn: conn, out: make(chan []byte, 4096), done: make(chan struct{}),
		maxBytes: clientMaxBytes, writeTimeout: clientWriteTimeout, endGrace: clientEndGrace,
	}
	go c.writeLoop()
	return c
}

// behind 是窗口积压得太多了。读得慢的不断开它：接上、换大小时的屏幕帧带着整个回滚，一帧就可能比上限大，读完它之前
// shell 又有输出很平常。真卡住了的由写超时（writeLoop）断开；积压最多是上限加一帧。
func (c *client) behind() bool { return c.queued.Load() > c.maxBytes }

// send 不等写完。大的屏幕帧切成几段发（窗口那头当字节流读），每段不超过 maxFrame、各有各的写超时。
func (c *client) send(typ byte, p []byte) {
	select {
	case <-c.done:
		return
	default:
	}
	for typ == frameOutput && len(p) > maxOutput {
		c.push(encodeFrame(typ, p[:maxOutput]))
		p = p[maxOutput:]
	}
	c.push(encodeFrame(typ, p))
}

func (c *client) push(b []byte) {
	c.queued.Add(int64(len(b)))
	select {
	case c.out <- b:
	default:
		c.close()
	}
}

// end 让 writeLoop 写完已经排着的帧再关连接；对面不读的话最多等 clientEndGrace。
func (c *client) end() {
	time.AfterFunc(c.endGrace, c.close)
	select {
	case c.out <- nil:
	case <-c.done:
	default:
		c.close()
	}
}

func (c *client) close() {
	c.once.Do(func() {
		close(c.done)
		c.conn.Close()
	})
}

// writeLoop 把排着的帧按顺序写给窗口，写完（end）或者写不出去了关连接。写不出去分两种：那头卡住不读（写超时）的
// 马上关；那头已经关了连接的不在这里关，只是后面的帧不写了：它关之前写的帧（关掉会话的 kill）stream 可能还没读到，
// 这里一关就读不到了，会话留成一个没人知道的。stream 读到头自己 end；真读不到头的最多再等 writeTimeout。
func (c *client) writeLoop() {
	defer c.close()
	first, gone := true, false
	for {
		select {
		case b := <-c.out:
			if b == nil {
				return
			}
			if !gone {
				c.conn.SetWriteDeadline(time.Now().Add(c.writeTimeout))
				if _, err := c.conn.Write(b); err != nil {
					c.unheard.Store(first)
					if errors.Is(err, os.ErrDeadlineExceeded) {
						return
					}
					gone = true
					c.conn.SetReadDeadline(time.Now().Add(c.writeTimeout))
				}
				first = false
			}
			c.queued.Add(-int64(len(b)))
		case <-c.done:
			return
		}
	}
}
