//go:build darwin || linux

package termd

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestQueriesWhileInputStuck：前台程序不读 stdin 且终端持续收到 DSR/DA/OSC 查询时，
// headless.Write 经异步 inq 排队，绝不在持有 s.mu 时阻塞写伪终端，list / kill / Stop 都不会死锁。
func TestQueriesWhileInputStuck(t *testing.T) {
	s, sock := startServer(t, -1)
	req := shReq(t)
	// 前台程序进入 raw 模式、不读 stdin，并不断发 DSR（查询光标位置 \x1b[6n）和 DA（\x1b[c）和 OSC 10 查询
	req.Args = []string{"-c", `stty raw -echo; i=0; while [ $i -lt 500 ]; do printf '\033[6n\033[c\033]10;?\007'; i=$((i+1)); done; sleep 30`}
	c, err := New(sock, req)
	if err != nil {
		t.Fatal(err)
	}
	v := show(t, c)
	defer v.term.Close()

	// 再把 PTY 输入缓冲彻底塞满
	chunk := bytes.Repeat([]byte("A"), 32<<10)
	for range 32 {
		c.Write(chunk)
	}
	// 同时直接通过 session.output 喂入大量 DSR 查询（确保在持有 s.mu 时触发 headless.Write）
	se := s.get(c.Hello.Sid)
	if se == nil {
		t.Fatal("找不到会话")
	}
	dsr := bytes.Repeat([]byte("\x1b[6n\x1b[c"), 200)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.output(dsr)
		_ = se.snapshot()
		se.kill(nil)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("headless.Write 触发死锁：output / snapshot / kill 超过 3 秒未返回")
	}
	waitFor(t, "会话已关掉", func() bool { return len(mustList(t, sock)) == 0 })
}

// TestAttachDuringSyncUpdate：在程序开启 Mode 2026 同步更新期间重连会话时，
// attach 必须响应 m.Frame() 返回的 due=true 排一次补帧，确保同步更新结束/超时后终端不会永久空白。
func TestAttachDuringSyncUpdate(t *testing.T) {
	s, sock := startServer(t, -1)
	c, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	c.Detach()
	waitFor(t, "断开", func() bool { l := mustList(t, sock); return len(l) == 1 && !l[0].Attached })

	se := s.get(c.Hello.Sid)
	if se == nil {
		t.Fatal("找不到会话")
	}
	// 喂入 Mode 2026 同步更新开头和文本，但暂不发结束序列（模拟 Claude Code / vim 输出中途重连）
	se.output([]byte("\x1b[?2026hSYNC_MARKER_2026"))

	c2, err := Attach(sock, AttachReq{Sid: c.Hello.Sid})
	if err != nil {
		t.Fatal(err)
	}
	v2 := show(t, c2)
	// 不再喂入任何额外字节，依靠 attach 对 due=true 排的补帧（待同步更新超时）自动恢复显示
	v2.waitText(t, "SYNC_MARKER_2026")
}

// TestShellEnvDuplicatesAndLookPathRelative：shellEnv 替换并去重所有同名键；lookPath 忽略空项和相对 PATH。
func TestShellEnvDuplicatesAndLookPathRelative(t *testing.T) {
	env := shellEnv([]string{
		"FOO=1",
		"TERM=dumb",
		"TERM=vt100",
		"COLORTERM=no",
		"COLORTERM=yes",
		"TERM_PROGRAM=Old1",
		"TERM_PROGRAM=Old2",
		"LANG=C.UTF-8",
	})
	count := func(k string) (n int, last string) {
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, k+"="); ok {
				n++
				last = v
			}
		}
		return n, last
	}
	for k, want := range map[string]string{
		"TERM":         "xterm-256color",
		"COLORTERM":    "truecolor",
		"TERM_PROGRAM": "Grove",
	} {
		n, v := count(k)
		if n != 1 || v != want {
			t.Errorf("%s 出现 %d 次，值 %q（要 1 次 %q）；env=%q", k, n, v, want, env)
		}
	}

	// lookPath 忽略空项和相对目录
	dir := t.TempDir()
	fake := filepath.Join(dir, "relsh")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if got := lookPath("relsh", []string{"PATH=:.:./"}); got != "relsh" {
		t.Errorf("相对/空 PATH 不应解析到当前目录文件，得 %q", got)
	}
	if got := lookPath("relsh", []string{"PATH=" + dir}); got != fake {
		t.Errorf("绝对 PATH 应找到 %q，得 %q", fake, got)
	}
}

// TestHangupAfterExit：已退出回收的 proc 再调 hangup 只关伪终端，不再发信号——那个 pid 可能已经被别的进程复用了。
// 对照：活着的 proc 挂断时给它的进程组发 SIGHUP（证明 killGroup 这个口子真的在 hangup 的路上）。
func TestHangupAfterExit(t *testing.T) {
	type sent struct {
		pid int
		sig syscall.Signal
	}
	var mu sync.Mutex
	var got []sent
	old := killGroup
	killGroup = func(pid int, sig syscall.Signal) error {
		mu.Lock()
		got = append(got, sent{pid, sig})
		mu.Unlock()
		return old(pid, sig)
	}
	t.Cleanup(func() { killGroup = old })
	spec := func(script string) procSpec {
		return procSpec{
			Path: "/bin/sh", Args: []string{"sh", "-c", script},
			Env: []string{"PATH=/usr/bin:/bin"}, Dir: t.TempDir(), Cols: 80, Rows: 24,
		}
	}

	p, err := startProc(spec("exit 0"))
	if err != nil {
		t.Fatal(err)
	}
	<-p.done
	p.hangup()
	mu.Lock()
	if len(got) != 0 {
		t.Errorf("已退出的进程挂断时不该发信号，发了 %+v", got)
	}
	mu.Unlock()
	if _, err := p.master.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
		t.Errorf("挂断后伪终端该关掉，Read 得 %v", err)
	}

	live, err := startProc(spec("sleep 30"))
	if err != nil {
		t.Fatal(err)
	}
	pid := live.pid()
	live.hangup()
	select {
	case <-live.done:
	case <-time.After(testutil.Budget(5 * time.Second)):
		t.Fatal("活着的进程挂断后没退出")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || got[0] != (sent{pid, syscall.SIGHUP}) {
		t.Errorf("活着的进程挂断该先给进程组 %d 发 SIGHUP，发了 %+v", pid, got)
	}
}

// 不理 SIGHUP 的 shell（伪终端关了也不退）：挂断 2 秒后整组 SIGKILL，连它起的子进程。信号是真的发出去的（不换 killGroup）。
func TestHangupKillsStubborn(t *testing.T) {
	p, err := startProc(procSpec{
		Path: "/bin/sh", Args: []string{"sh", "-c", `trap '' HUP; sleep 300 & echo ready $!; wait`},
		Env: []string{"PATH=/usr/bin:/bin"}, Dir: t.TempDir(), Cols: 80, Rows: 24,
	})
	if err != nil {
		t.Fatal(err)
	}
	pid, child := p.pid(), 0
	t.Cleanup(func() { // 没被挂断收掉的，直接杀；子进程还在这一组里才是测试起的
		if !p.exited() {
			p.cmd.Process.Kill()
		}
		if pgid, err := syscall.Getpgid(child); child > 1 && err == nil && pgid == pid {
			syscall.Kill(child, syscall.SIGKILL)
		}
	})
	line, err := bufio.NewReader(p.master).ReadString('\n')
	if _, err2 := fmt.Sscanf(line, "ready %d", &child); err != nil || err2 != nil || child <= 1 {
		t.Fatalf("没等到 shell 就绪：%q %v %v", line, err, err2)
	}
	start := time.Now()
	p.hangup()
	select {
	case <-p.done:
	case <-time.After(testutil.Budget(10 * time.Second)):
		t.Fatal("不理 SIGHUP 的 shell 挂断以后一直没被杀掉")
	}
	if d := time.Since(start); d < 1500*time.Millisecond {
		t.Errorf("不理 SIGHUP 的 shell %v 就退了，应该是 2 秒后被 SIGKILL 的", d)
	}
	for end := time.Now().Add(testutil.Budget(3 * time.Second)); ; time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("shell 起的子进程 %d 还在：SIGKILL 没发给整个进程组", child)
		}
	}
}

// 一直有输出时，敲的字、list、换窗口照样走得通。
func TestInputUnderFlood(t *testing.T) {
	s, sock := startServer(t, -1)
	req := shReq(t)
	req.Args = []string{"-c", "exec sleep 30"}
	c, err := New(sock, req)
	if err != nil {
		t.Fatal(err)
	}
	se := s.get(c.Hello.Sid)
	attach := func() *client {
		r, w := net.Pipe()
		t.Cleanup(func() { r.Close() })
		go io.Copy(io.Discard, r)
		cl := newClient(w)
		t.Cleanup(cl.close)
		if !se.attach(cl, 80, 24, 0, 0) {
			t.Fatal("接不上")
		}
		return cl
	}
	first := attach()
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				se.output(bytes.Repeat([]byte("hello world\r\n"), 512))
			}
		}
	}()
	for range 200 {
		se.input(first, []byte("a"))
		se.snapshot()
	}
	attach()
	close(stop)
	<-stopped
	waitFor(t, "敲的字写完", func() bool { return len(se.inq) == 0 })
}

// 只收接着的窗口敲的字：被挤掉的、会话退出了或者关掉了的不收。
func TestInputOnlyFromAttached(t *testing.T) {
	cl, other := &client{}, &client{}
	for _, c := range []struct {
		what string
		se   *session
		want int
	}{
		{"接着的窗口", &session{cl: cl}, 1},
		{"被挤掉的窗口", &session{cl: other}, 0},
		{"没有窗口", &session{}, 0},
		{"shell 退出了", &session{cl: cl, exited: true}, 0},
		{"会话关掉了", &session{cl: cl, killed: true}, 0},
	} {
		c.se.inq = make(chan []byte, 1)
		c.se.input(cl, []byte("x"))
		if len(c.se.inq) != c.want {
			t.Errorf("%s：收了 %d 笔，要 %d", c.what, len(c.se.inq), c.want)
		}
	}
}

// 安静之后的第一帧很快就发，一直有输出时按屏幕的刷新率发。
func TestFramePace(t *testing.T) {
	s, sock := startServer(t, -1)
	req := shReq(t)
	req.Args = []string{"-c", "exec sleep 30"}
	c, err := New(sock, req)
	if err != nil {
		t.Fatal(err)
	}
	var frames atomic.Int32
	c.OnOutput = func() { frames.Add(1) }
	v := show(t, c)
	se := s.get(c.Hello.Sid)
	n := frames.Load()
	start := time.Now()
	for i := 0; time.Since(start) < 500*time.Millisecond; i++ {
		se.output(fmt.Appendf(nil, "line %d\r\n", i))
		time.Sleep(time.Millisecond)
	}
	if got, most := int(frames.Load()-n), int(time.Since(start)/frameStreamDelay)+2; got < 2 || got > most {
		t.Errorf("%v 里发了 %d 帧，最多该 %d", time.Since(start), got, most)
	}
	se.output([]byte("LAST"))
	v.waitText(t, "LAST")
}

// TestKickedClientIgnored：被新客户端挤掉的旧客户端在途发来的 frameResize / frameInput / frameKill
// 必须全部丢弃，不能修改新客户端的大小或杀掉会话。
func TestKickedClientIgnored(t *testing.T) {
	s, sock := startServer(t, -1)
	// 先创建会话并断开，再用 net.Pipe 挂上受控的“旧客户端”模拟流经 Server.stream 的竞态帧
	initConn, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	sid := initConn.Hello.Sid
	initConn.Detach()
	waitFor(t, "初始连接已断开", func() bool {
		l := mustList(t, sock)
		return len(l) == 1 && !l[0].Attached
	})
	se := s.get(sid)
	if se == nil {
		t.Fatal("找不到会话")
	}

	// 旧客户端通过 net.Pipe 进入 s.stream；读完 Hello 后暂停读，确保新客户端挤掉它时它的写通道暂未关掉，
	// 从而让旧客户端在被挤掉之后把 frameResize 和 frameKill 真正送进 s.stream 循环。
	oldGrace := clientEndGrace
	clientEndGrace = 400 * time.Millisecond
	t.Cleanup(func() { clientEndGrace = oldGrace })

	clientEnd, serverEnd := net.Pipe()
	defer clientEnd.Close()
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		s.stream(serverEnd, bufio.NewReader(serverEnd), se, 80, 24, 0, 0)
	}()

	// 读出旧客户端的 Hello（以及可能的首帧输出），确认旧客户端已经 attach
	oldReader := bufio.NewReader(clientEnd)
	typ, _, err := readFrame(oldReader)
	if err != nil || typ != frameHello {
		t.Fatalf("旧客户端期望 Hello，得 %q %v", typ, err)
	}
	se.mu.Lock()
	oldCl := se.cl
	se.mu.Unlock()
	if oldCl == nil {
		t.Fatal("旧客户端未挂载到会话")
	}

	// 新客户端以 100×30 接管同一会话，挤掉旧客户端
	c2, err := Attach(sock, AttachReq{Sid: sid, Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	if c2.Hello.Cols != 100 || c2.Hello.Rows != 30 {
		t.Fatalf("新客户端尺寸 = %dx%d，要 100x30", c2.Hello.Cols, c2.Hello.Rows)
	}

	// 此时 s.cl 已经是新客户端，而旧客户端的 serverEnd 还在等 frameGone 写完（被 clientEnd 不读卡住）：
	// 旧客户端发出在途的 resize(40×10)、input、clear、kill
	for _, fn := range []func() error{
		func() error { return writeFrame(clientEnd, frameResize, uint32s(40, 10, 0, 0)) },
		func() error { return writeFrame(clientEnd, frameInput, []byte("exit 99\n")) },
		func() error { return writeFrame(clientEnd, frameClear, nil) },
		func() error { return writeFrame(clientEnd, frameKill, nil) },
	} {
		if err := fn(); err != nil {
			t.Fatalf("向旧客户端连接写入竞态帧失败：%v", err)
		}
	}

	// 等旧客户端的 stream 退出（说明上面几帧已被 s.stream 读完并处理完毕）
	select {
	case <-streamDone:
	case <-time.After(2 * time.Second):
		t.Fatal("旧客户端 stream 未退出")
	}

	// 核对新客户端的会话安然无恙：没被杀、尺寸仍是 100×30、当前仍是新客户端
	se.mu.Lock()
	killed, cols, rows, curCl := se.killed, se.cols, se.rows, se.cl
	se.mu.Unlock()
	if killed {
		t.Fatal("被挤掉的旧客户端的 frameKill 杀掉了新客户端的会话")
	}
	if cols != 100 || rows != 30 {
		t.Fatalf("被挤掉的旧客户端的 frameResize 改坏了尺寸：%dx%d（要 100x30）", cols, rows)
	}
	if curCl == nil || curCl == oldCl {
		t.Fatal("会话当前客户端异常")
	}
	if s.get(sid) == nil {
		t.Fatal("会话从 Server.sessions 中消失了")
	}
	// 新客户端仍可正常交互
	v2 := show(t, c2)
	v2.typeLine(t, "echo STILL_ALIVE_AFTER_KICK")
	v2.waitText(t, "STILL_ALIVE_AFTER_KICK")
}

// 接上一个回滚很长的会话、第一帧还没画完就关掉它（刚恢复窗口就关标签页）：kill 帧是窗口关连接之前写的，termd 写第一帧时
// 那头已经没了。会话照样关掉、shell 挂断，不留成一个没人知道的。新开的和接回来的都一样。
func TestKillBeforeFirstFrame(t *testing.T) {
	_, sock := startServer(t, -1)
	req := shReq(t)
	req.Scrollback = 256 << 20
	var feed strings.Builder
	for i := range 50000 {
		fmt.Fprintf(&feed, "old-output-%05d %s\r\n", i, strings.Repeat("=", 60))
	}
	req.Feed = []byte(feed.String())
	gone := func(what string, pid int) {
		t.Helper()
		waitFor(t, what, func() bool {
			return len(mustList(t, sock)) == 0 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
		})
	}

	fresh, err := New(sock, req)
	if err != nil {
		t.Fatal(err)
	}
	fresh.Kill()
	gone("新开的会话关掉、shell 退出", fresh.Hello.Pid)

	keep, err := New(sock, req)
	if err != nil {
		t.Fatal(err)
	}
	keep.Close()
	waitFor(t, "断开", func() bool { l := mustList(t, sock); return len(l) == 1 && !l[0].Attached })
	back, err := Attach(sock, AttachReq{Sid: keep.Hello.Sid, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	back.Kill()
	gone("接回来的会话关掉、shell 退出", keep.Hello.Pid)
}
