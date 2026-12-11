package termd

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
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

	mu         sync.Mutex
	term       *terminal.Terminal
	proc       *proc
	pumped     chan struct{} // 输出读完了
	inq        chan []byte   // 敲的字，inputLoop 一笔一笔写给伪终端（见 input）
	cols       int
	rows       int
	cellW      int
	cellH      int
	cl         *client
	curCl      atomic.Pointer[client] // 与 cl 同步维护（仅在 s.mu 下写），供 input() 无锁读取
	closed     atomic.Bool            // exited || killed 后置 true（仅在 s.mu 下写），供 input() 无锁读取
	framing    bool
	frameTimer *time.Timer // 单会话复用的补帧计时器，避免每帧分配 time.AfterFunc
	frameAt    time.Time   // 当前已排定补帧的到期时间，用于识别 Reset 前滞后的旧回调
	lastFrame  time.Time   // 上一次发出镜像帧的时间，用于空闲首帧 4ms / 持续流 16ms 自适应合帧
	dir        string      // OSC 7 最近报的
	rang       bool        // 这一笔输出里响了铃 / 要了通知（Feed 里的回调写，output 读完清；都在 s.mu 下）
	bell       bool        // 响过铃但当时没有窗口接着：接上时补一帧
	said       string      // 最近要的通知的文字，随下一个 frameBell 发；光响铃为空
	exited     bool
	killed     bool
	linger     int // 每排一次拿掉（lingerLocked）、每接上一次加一：到点时对不上就是作废了
}

// setClientLocked 更新当前连接的客户端并同步无锁快照。s.mu 拿着。
func (s *session) setClientLocked(c *client) {
	s.cl = c
	s.curCl.Store(c)
}

// headless 把 termd 这边的终端接到 shell：它什么也不读（termd 自己 Feed），
// 写的是终端对程序的问题的回答（光标在哪、颜色），经非阻塞的 inq 队列异步交给伪终端：
// Feed 是在 s.mu 锁里同步调 Write 的，这里绝不能直接阻塞写伪终端，否则会锁死 kill / attach / snapshot / Stop。
type headless struct {
	inq    chan []byte
	active atomic.Bool
	closed chan struct{}
	once   sync.Once
}

func (h *headless) Read([]byte) (int, error) {
	<-h.closed
	return 0, io.EOF
}

func (h *headless) Write(p []byte) (int, error) {
	if len(p) == 0 || !h.active.Load() {
		return len(p), nil
	}
	cp := bytes.Clone(p)
	select {
	case h.inq <- cp:
	default:
		// 伪终端输入队列满时不阻塞、不拿锁，直接丢弃本次应答，避免死锁
	}
	return len(p), nil
}

func (h *headless) Close() error {
	h.once.Do(func() {
		h.active.Store(false)
		close(h.closed)
	})
	return nil
}

func newSession(srv *Server, sid string, req NewReq) (*session, error) {
	cols, rows := req.Cols, req.Rows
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
	h.active.Store(true)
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
// 没设是 $SHELL（没有则依次回退），Windows 下优先 pwsh.exe / powershell.exe，其次 %COMSPEC% / cmd.exe；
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
			shell = os.Getenv("COMSPEC")
		}
		if shell == "" {
			shell = "cmd.exe"
		}
		return shell, []string{shell}
	}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok && v != "" {
			shell = v
		}
	}
	if shell == "" {
		shell = defaultUnixShell()
	}
	return shell, []string{"-" + filepath.Base(shell)}
}

// defaultUnixShell 在 $SHELL 未设置时依次探测常见 Unix shell。
func defaultUnixShell() string {
	for _, sh := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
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

// shellEnv 是给 shell 的环境：应用的，加上终端插件设的那几个和 TERM_PROGRAM=Grove（替换并去重所有同名键）。
func shellEnv(base []string) []string {
	env := append([]string(nil), base...)
	set := func(kv string) {
		k, _, _ := strings.Cut(kv, "=")
		prefix := k + "="
		replaced := false
		out := env[:0]
		for _, e := range env {
			if strings.HasPrefix(e, prefix) {
				if !replaced {
					out = append(out, kv)
					replaced = true
				}
				continue
			}
			out = append(out, e)
		}
		if !replaced {
			out = append(out, kv)
		}
		env = out
	}
	has := func(k string) bool {
		for _, e := range env {
			if strings.HasPrefix(e, k+"=") {
				return true
			}
		}
		return false
	}
	set("TERM=xterm-256color")
	set("COLORTERM=truecolor")
	set("TERM_PROGRAM=Grove")
	if !has("LANG") && !has("LC_ALL") && !has("LC_CTYPE") {
		set("LANG=en_US.UTF-8")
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
		s.proc.closeMaster()
		<-s.pumped
	}
	// 正常退出时 pump 读到 EOF 也会走到这里：总是幂等关闭伪终端主端，避免泄漏 FD
	s.proc.closeMaster()
	s.mu.Lock()
	s.exited = true
	s.closed.Store(true)
	s.info.Exited, s.info.Code = true, s.proc.code
	s.stopFrameTimerLocked()
	s.frame()
	cl := s.cl
	if cl != nil {
		cl.send(frameExited, binary.BigEndian.AppendUint32(nil, uint32(int32(s.proc.code))))
	}
	killed := s.killed
	if killed {
		s.setClientLocked(nil)
		s.stopFrameTimerLocked()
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

// kill 关掉会话：从 termd 里拿掉，shell 挂断（收到 SIGHUP）。
func (s *session) kill() {
	s.mu.Lock()
	s.killLocked()
}

// killBy 只在 c 仍是当前接着会话的客户端时拆掉它并关掉会话；被新客户端挤掉后的在途 frameKill 直接忽略。
func (s *session) killBy(c *client) {
	s.mu.Lock()
	if s.cl != c {
		s.mu.Unlock()
		return
	}
	s.setClientLocked(nil)
	s.stopFrameTimerLocked()
	c.mirror.Close()
	s.killLocked()
}

// killLocked 在已持有 s.mu 时关掉会话并在返回前解锁 s.mu。
func (s *session) killLocked() {
	if s.killed {
		s.mu.Unlock()
		return
	}
	s.killed = true
	s.closed.Store(true)
	s.stopFrameTimerLocked()
	exited := s.exited
	cl := s.cl
	if exited {
		s.setClientLocked(nil)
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
		s.setClientLocked(nil)
		s.stopFrameTimerLocked()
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
	first, due := m.Frame()
	c.mirror = m
	s.setClientLocked(c)
	hello, _ := json.Marshal(Hello{Sid: s.info.Sid, Pid: s.info.Pid, Cols: s.cols, Rows: s.rows, Exited: s.exited, Code: s.info.Code, Dir: s.dir})
	c.send(frameHello, hello)
	if len(first) > 0 {
		s.lastFrame = time.Now()
		c.send(frameOutput, first)
	}
	if due {
		// 同步更新（Mode 2026）进行中时 m.Frame() 暂缓输出，排一次补帧避免窗口永久空白
		s.frameSoon()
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
		s.setClientLocked(nil)
		s.stopFrameTimerLocked()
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
			s.kill()
		}
	})
}

// inputQueue 是一个会话最多排着几笔还没写进伪终端的输入，再多的丢掉。
const inputQueue = 256

// input 把敲的字排给 inputLoop，不在这里写：前台程序不读 stdin 时伪终端的输入满了、写会一直卡着，
// 读连接的循环（stream）卡在这里就收不到之后的 kill / detach，窗口那边写连接也跟着卡住。
// 只接受当前接着会话的客户端 c 发来的输入，丢弃被挤掉客户端的在途帧；全程无锁，不被输出洪峰下的 s.mu 阻塞。
func (s *session) input(c *client, p []byte) {
	if s.curCl.Load() != c || s.closed.Load() {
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

// 补帧节拍：空闲恢复后的首帧走 frameDelay（4ms 保持交互回显跟手），
// 持续输出时合并到 frameStreamDelay（16ms，约 62 Hz，贴合屏幕刷新），模式 2026 同步更新走 frameSyncDelay。
const (
	frameDelay       = 4 * time.Millisecond
	frameStreamDelay = 16 * time.Millisecond
	frameQuiet       = 32 * time.Millisecond
	frameSyncDelay   = 50 * time.Millisecond
)

// scheduleFrameLocked 复用单个 frameTimer 在 d 后补发一帧。s.mu 拿着。
func (s *session) scheduleFrameLocked(d time.Duration) {
	if s.framing || s.cl == nil || s.killed {
		return
	}
	s.framing = true
	s.frameAt = time.Now().Add(d)
	if s.frameTimer == nil {
		s.frameTimer = time.AfterFunc(d, s.onFrameTimer)
	} else {
		s.frameTimer.Reset(d)
	}
}

// stopFrameTimerLocked 停掉挂起的补帧计时器。s.mu 拿着。
func (s *session) stopFrameTimerLocked() {
	s.framing = false
	if s.frameTimer != nil {
		s.frameTimer.Stop()
	}
}

func (s *session) onFrameTimer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.framing || s.killed || s.cl == nil {
		return
	}
	if time.Now().Before(s.frameAt) {
		// Reset 之前已触发但刚拿到锁的滞后回调，交给新的到期时刻
		return
	}
	s.framing = false
	s.frame()
}

// frameSoon 过一会儿给窗口发一帧：刚从空闲恢复用 4ms，持续输出合并到 16ms。s.mu 拿着。
func (s *session) frameSoon() {
	if s.framing || s.cl == nil || s.killed {
		return
	}
	d := frameStreamDelay
	if s.lastFrame.IsZero() || time.Since(s.lastFrame) >= frameQuiet {
		d = frameDelay
	}
	s.scheduleFrameLocked(d)
}

// frame 发给窗口让它的终端和这边一样的那一帧；程序在同步更新里（模式 2026）时这一帧要晚点，50 毫秒后再来。s.mu 拿着。
func (s *session) frame() {
	if s.cl == nil {
		return
	}
	f, due := s.cl.mirror.Frame()
	if len(f) > 0 {
		s.lastFrame = time.Now()
		s.cl.send(frameOutput, f)
	}
	if due {
		s.scheduleFrameLocked(frameSyncDelay)
	}
}

// snapshot 是 list 里的这一条：读完会话字段后先放锁，再在锁外执行 TIOCGPGRP ioctl 检查前台进程组。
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

// clientMaxBytes 是单个客户端连接待写队列的总字节上限，防止慢客户端撑爆内存。
var clientMaxBytes int64 = 32 << 20

// clientWriteTimeout 是向客户端套接字单批写的超时，防止卡死客户端永久阻塞 writeLoop。
var clientWriteTimeout = 5 * time.Second

// clientEndGrace 是 client.end 等待 writeLoop 冲刷队列的宽限，超时立刻关闭连接。
var clientEndGrace = 200 * time.Millisecond

// outPacket 是排队发给客户端的一帧；end 为 true 表示写完前面的帧就关连接。
type outPacket struct {
	typ byte
	p   []byte
	end bool
}

// client 是接着一个会话的那条连接。帧先进 out，由 writeLoop 批量零拷贝写出去：会话的锁里不等网络。
type client struct {
	conn         net.Conn
	out          chan outPacket
	queued       atomic.Int64
	done         chan struct{}
	once         sync.Once
	endMu        sync.Mutex
	endTimer     *time.Timer
	closed       bool
	writeTimeout time.Duration
	endGrace     time.Duration
	mirror       *terminal.Mirror
}

func newClient(conn net.Conn) *client {
	c := &client{
		conn:         conn,
		out:          make(chan outPacket, 4096),
		done:         make(chan struct{}),
		writeTimeout: clientWriteTimeout,
		endGrace:     clientEndGrace,
	}
	go c.writeLoop()
	return c
}

// send 不等：窗口积压太多帧或超过 clientMaxBytes（卡住了）就断开它，它再接上时从头来一帧。
// 调用方须保证 p 的所有权已交出，后续不再修改其内容。
func (c *client) send(typ byte, p []byte) {
	select {
	case <-c.done:
		return
	default:
	}
	n := int64(5 + len(p))
	if c.queued.Add(n) > clientMaxBytes {
		c.queued.Add(-n)
		c.close()
		return
	}
	select {
	case c.out <- outPacket{typ: typ, p: p}:
	default:
		c.queued.Add(-n)
		c.close()
	}
}

// end 让 writeLoop 写完已经排着的帧再关连接；若超过 endGrace 仍未冲刷完（对端卡住不读），立即强制关连接。
func (c *client) end() {
	c.endMu.Lock()
	if c.closed {
		c.endMu.Unlock()
		return
	}
	if c.endTimer == nil {
		c.endTimer = time.AfterFunc(c.endGrace, c.close)
	}
	c.endMu.Unlock()
	select {
	case c.out <- outPacket{end: true}:
	case <-c.done:
	default:
		c.close()
	}
}

func (c *client) close() {
	c.once.Do(func() {
		c.endMu.Lock()
		c.closed = true
		if c.endTimer != nil {
			c.endTimer.Stop()
			c.endTimer = nil
		}
		c.endMu.Unlock()
		close(c.done)
		c.conn.Close()
	})
}

func (c *client) writeLoop() {
	const (
		maxBatch      = 64
		maxBatchBytes = 256 << 10
	)
	var hdrs [maxBatch][5]byte
	var iov [maxBatch * 2][]byte
	var bufs net.Buffers
	for {
		var pkt outPacket
		select {
		case pkt = <-c.out:
		case <-c.done:
			return
		}
		if pkt.end {
			c.close()
			return
		}
		var batchBytes int64
		ending := false
		nPkts, nIov := 0, 0
	drain:
		for {
			hdr := &hdrs[nPkts]
			hdr[0] = pkt.typ
			binary.BigEndian.PutUint32(hdr[1:], uint32(len(pkt.p)))
			iov[nIov] = hdr[:]
			nIov++
			if len(pkt.p) > 0 {
				iov[nIov] = pkt.p
				nIov++
			}
			batchBytes += int64(5 + len(pkt.p))
			nPkts++
			if nPkts >= maxBatch || batchBytes >= maxBatchBytes {
				break
			}
			select {
			case next := <-c.out:
				if next.end {
					ending = true
					break drain
				}
				pkt = next
			default:
				break drain
			}
		}
		_ = c.conn.SetWriteDeadline(time.Now().Add(c.writeTimeout))
		bufs = iov[:nIov]
		_, err := bufs.WriteTo(c.conn)
		clear(iov[:nIov])
		c.queued.Add(-batchBytes)
		if err != nil {
			c.close()
			return
		}
		if ending {
			c.close()
			return
		}
	}
}
