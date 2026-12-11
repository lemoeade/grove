package termd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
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

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestHeadlessQueryNoDeadlock：前台程序不读 stdin 且终端持续收到 DSR/DA/OSC 查询时，
// headless.Write 经异步 inq 排队，绝不在持有 s.mu 时阻塞写伪终端，list / kill / Stop 都不会死锁。
func TestHeadlessQueryNoDeadlock(t *testing.T) {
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
		se.kill()
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("headless.Write 触发死锁：output / snapshot / kill 超过 3 秒未返回")
	}
	waitFor(t, "会话已关掉", func() bool { return len(mustList(t, sock)) == 0 })
}

// TestPTYMasterClosedOnNormalExit：shell 正常退出时（pump 先返回 EOF，未走 200ms 超时分支），
// 伪终端主端 FD 必须被关闭，不能泄漏。
func TestPTYMasterClosedOnNormalExit(t *testing.T) {
	s, sock := startServer(t, -1)
	c, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	se := s.get(c.Hello.Sid)
	if se == nil {
		t.Fatal("找不到会话")
	}
	v := show(t, c)
	v.typeLine(t, "exit 0")
	select {
	case code := <-v.exited:
		if code != 0 {
			t.Fatalf("退出码 %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("没收到退出")
	}
	var buf [1]byte
	if _, err := se.proc.master.Read(buf[:]); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("正常退出后 PTY master 未关闭：err=%v", err)
	}
}

// TestLockFilePreservedOnStop：Stop 关闭锁文件句柄但不 unlink .lock，避免并发进程锁到不同 inode。
func TestLockFilePreservedOnStop(t *testing.T) {
	sock := testSock(t)
	s := &Server{Sock: sock, Idle: -1}
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() {
		s.Serve()
		close(served)
	}()
	s.Stop()
	<-served

	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Errorf("套接字应已删除：%v", err)
	}
	if _, err := os.Stat(sock + ".lock"); err != nil {
		t.Errorf(".lock 文件不应在 Stop 时被 unlink：%v", err)
	}

	// 同路径可以立刻重新 Listen（前一个锁已随 Close 释放）
	s2 := &Server{Sock: sock, Idle: -1}
	if err := s2.Listen(); err != nil {
		t.Fatalf("重启 Listen 失败：%v", err)
	}
	s2.Stop()
}

// TestSilentClientHandshakeTimeoutAndStop：只建连不发首帧的客户端会在 handshakeTimeout 后被断开，
// 不会永久阻断空闲退出；Stop 也会主动关闭尚未完成握手的连接。
func TestSilentClientHandshakeTimeoutAndStop(t *testing.T) {
	oldTimeout := handshakeTimeout
	handshakeTimeout = 120 * time.Millisecond
	t.Cleanup(func() { handshakeTimeout = oldTimeout })

	s, sock := startServer(t, 120*time.Millisecond)
	silent, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	// 静默客户端超时断开后，服务端应照常空闲退出
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("静默客户端阻断了服务端空闲退出")
	}

	// Stop 时立即关闭挂起中的非会话连接
	handshakeTimeout = 10 * time.Second
	s2, sock2 := startServer(t, -1)
	silent2, err := net.DialTimeout("unix", sock2, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer silent2.Close()
	waitFor(t, "服务端记录了挂起连接", func() bool {
		s2.mu.Lock()
		defer s2.mu.Unlock()
		return s2.conns == 1
	})
	s2.Stop()
	_ = silent2.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := silent2.Read(b[:]); err == nil {
		t.Fatal("Stop 后静默连接未关闭")
	}
}

// TestAttachDuringMode2026SyncUpdate：在程序开启 Mode 2026 同步更新期间重连会话时，
// attach 必须响应 m.Frame() 返回的 due=true 排一次补帧，确保同步更新结束/超时后终端不会永久空白。
func TestAttachDuringMode2026SyncUpdate(t *testing.T) {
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

// TestClientOutByteCapDisconnectsSlowClient：慢客户端待写队列超过 clientMaxBytes 时主动断开，防止撑爆内存。
func TestClientOutByteCapDisconnectsSlowClient(t *testing.T) {
	oldCap := clientMaxBytes
	clientMaxBytes = 16 << 10
	t.Cleanup(func() { clientMaxBytes = oldCap })

	r, w := net.Pipe()
	defer r.Close()
	defer w.Close()
	cl := newClient(w)
	defer cl.close()

	payload := bytes.Repeat([]byte("z"), 4<<10)
	for range 16 {
		cl.send(frameOutput, payload)
	}
	select {
	case <-cl.done:
	case <-time.After(time.Second):
		t.Fatal("超过 clientMaxBytes 后慢客户端没有被断开")
	}
}

// TestConnCloseDoesNotBlockBehindStalledWriter：termd 停止读导致 writer 卡住时，
// Conn.Close 必须在 closeTimeout 内关闭连接并放行 Read，不拖慢 10 秒。
func TestConnCloseDoesNotBlockBehindStalledWriter(t *testing.T) {
	oldClose := closeTimeout
	closeTimeout = 80 * time.Millisecond
	t.Cleanup(func() { closeTimeout = oldClose })

	sock := testSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	serverHold := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		serverHold <- conn
		// 读出 new 请求帧，回 hello，之后永远不再读（模拟卡死的 termd）
		r := bufio.NewReader(conn)
		_, _, _ = readFrame(r)
		hello, _ := json.Marshal(Hello{Sid: "stalled", Pid: os.Getpid(), Cols: 80, Rows: 24})
		_ = writeFrame(conn, frameHello, hello)
	}()
	defer func() {
		select {
		case sc := <-serverHold:
			sc.Close()
		default:
		}
	}()

	c, err := New(sock, NewReq{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	readDone := make(chan error, 1)
	go func() {
		var buf [64]byte
		_, err := c.Read(buf[:])
		readDone <- err
	}()

	// 塞满本端与对端套接字缓冲，让 writer 卡在 writeFrame 的 10 秒写超时上
	big := bytes.Repeat([]byte("X"), 64<<10)
	for range 64 {
		if _, err := c.Write(big); err != nil {
			break
		}
	}
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	_ = c.Close()
	select {
	case err := <-readDone:
		if err != io.EOF {
			t.Fatalf("Read 返回 %v，要 io.EOF", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close 后 Read 卡住超过 1 秒（疑似等 10 秒 sendTimeout）")
	}
	if el := time.Since(start); el > time.Second {
		t.Fatalf("Close 收尾耗时 %v", el)
	}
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

// TestMaxFrameCap：超过 maxFrame（32 MB）的帧头被直接拒绝。
func TestMaxFrameCap(t *testing.T) {
	if maxFrame != 32<<20 {
		t.Fatalf("maxFrame = %d，要 32 MiB", maxFrame)
	}
	var head [5]byte
	head[0] = frameOutput
	binary.BigEndian.PutUint32(head[1:5], maxFrame+1)
	if _, _, err := readFrame(bufio.NewReader(bytes.NewReader(head[:]))); err == nil {
		t.Fatal("超过 maxFrame 的帧头应报错")
	}
}

// TestHangupAfterExitSafe：已退出回收的 proc 再调 hangup 只关伪终端，不再发信号——那个 pid 可能已经被别的进程复用了。
// 对照：活着的 proc 挂断时给它的进程组发 SIGHUP（证明 killGroup 这个口子真的在 hangup 的路上）。
func TestHangupAfterExitSafe(t *testing.T) {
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

// TestWedgedClientClosedByDeadlineAndEnd：对端卡住不读时，writeLoop 写超时和 end() 宽限都能及时关闭套接字，
// Server.Stop() 不会被卡住的连接挂死。
func TestWedgedClientClosedByDeadlineAndEnd(t *testing.T) {
	// 1. writeLoop 写超时：对端不读时在 clientWriteTimeout 后自动断连
	t.Run("write deadline", func(t *testing.T) {
		oldWrite := clientWriteTimeout
		clientWriteTimeout = 80 * time.Millisecond
		t.Cleanup(func() { clientWriteTimeout = oldWrite })

		r, w := net.Pipe()
		defer r.Close()
		defer w.Close()
		cl := newClient(w)
		defer cl.close()

		cl.send(frameOutput, []byte("blocked"))
		select {
		case <-cl.done:
		case <-time.After(time.Second):
			t.Fatal("卡住的写未在 clientWriteTimeout 内关闭连接")
		}
	})

	// 2. end() 宽限计时器：即使 writeTimeout 很长，end() 在 clientEndGrace 后立即强关，不拖慢退出
	t.Run("end grace", func(t *testing.T) {
		oldWrite, oldGrace := clientWriteTimeout, clientEndGrace
		clientWriteTimeout = 5 * time.Second
		clientEndGrace = 80 * time.Millisecond
		t.Cleanup(func() {
			clientWriteTimeout = oldWrite
			clientEndGrace = oldGrace
		})

		r, w := net.Pipe()
		defer r.Close()
		defer w.Close()
		cl := newClient(w)
		defer cl.close()

		cl.send(frameOutput, []byte("blocked"))
		time.Sleep(20 * time.Millisecond) // 让 writeLoop 进到阻塞写
		start := time.Now()
		cl.end()
		select {
		case <-cl.done:
		case <-time.After(time.Second):
			t.Fatal("end() 未在 clientEndGrace 内强关阻塞连接")
		}
		if el := time.Since(start); el > time.Second {
			t.Fatalf("end() 耗时 %v", el)
		}
	})

	// 3. 真实 Server.Stop() 面对卡住不读的客户端不会挂死，且连接计数及时归零
	t.Run("server stop with wedged client", func(t *testing.T) {
		oldWrite, oldGrace := clientWriteTimeout, clientEndGrace
		clientWriteTimeout = 5 * time.Second
		clientEndGrace = 80 * time.Millisecond
		t.Cleanup(func() {
			clientWriteTimeout = oldWrite
			clientEndGrace = oldGrace
		})

		s, sock := startServer(t, -1)
		raw, err := net.DialTimeout("unix", sock, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		req := shReq(t)
		if err := writeJSON(raw, frameNew, req); err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(raw)
		typ, payload, err := readFrame(br)
		if err != nil || typ != frameHello {
			t.Fatalf("期望 frameHello，得 %q %v", typ, err)
		}
		var hello Hello
		if err := json.Unmarshal(payload, &hello); err != nil {
			t.Fatal(err)
		}
		se := s.get(hello.Sid)
		if se == nil {
			t.Fatal("找不到会话")
		}
		// 停止读 raw，往会话灌入足够帧让服务端 writeLoop 阻塞在套接字写上
		big := bytes.Repeat([]byte("W"), 32<<10)
		se.mu.Lock()
		cl := se.cl
		se.mu.Unlock()
		for range 32 {
			cl.send(frameOutput, big)
		}
		time.Sleep(20 * time.Millisecond)

		start := time.Now()
		s.Stop()
		select {
		case <-s.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("Server.Stop() 被卡住的客户端阻塞")
		}
		waitFor(t, "服务端连接归零", func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.conns == 0
		})
		if el := time.Since(start); el > 2*time.Second {
			t.Fatalf("Server.Stop() 耗时 %v", el)
		}
	})
}

// TestKickedClientCannotKillOrResizeNewClient：被新客户端挤掉的旧客户端在途发来的 frameResize / frameInput / frameKill
// 必须全部丢弃，不能修改新客户端的大小或杀掉会话。
func TestKickedClientCannotKillOrResizeNewClient(t *testing.T) {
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

// TestSockFallbackDirHardening：SockPath 过长回退时优先采纳已校验 0700 的 $XDG_RUNTIME_DIR，
// 拒绝权限过宽或符号链接的目录，否则在临时目录下建 0700 且属主为当前用户的 grove-<uid> 子目录。
func TestSockFallbackDirHardening(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("x", 80))

	// 1. 合法 0700 的 XDG_RUNTIME_DIR 直接采纳
	xdg := filepath.Join(t.TempDir(), "xdg")
	if err := os.Mkdir(xdg, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	if p := SockPath(long); filepath.Dir(p) != xdg {
		t.Errorf("合法 XDG_RUNTIME_DIR 未被使用：%q（要位于 %q）", p, xdg)
	}

	// 2. 权限过宽（0755）的 XDG_RUNTIME_DIR 必须被拒绝
	wide := filepath.Join(t.TempDir(), "wide")
	if err := os.Mkdir(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(wide, 0o755)
	t.Setenv("XDG_RUNTIME_DIR", wide)
	if p := SockPath(long); filepath.Dir(p) == wide {
		t.Errorf("0755 的 XDG_RUNTIME_DIR 不应被采纳：%q", p)
	}

	// 3. 符号链接的 XDG_RUNTIME_DIR 必须被拒绝
	link := filepath.Join(t.TempDir(), "xdg-link")
	if err := os.Symlink(xdg, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", link)
	if p := SockPath(long); filepath.Dir(p) == link {
		t.Errorf("符号链接 XDG_RUNTIME_DIR 不应被采纳：%q", p)
	}

	// 4. 无 XDG_RUNTIME_DIR 时在临时目录下建 0700 且非符号链接的 grove-<uid> 子目录
	t.Setenv("XDG_RUNTIME_DIR", "")
	p := SockPath(long)
	dir := filepath.Dir(p)
	fi, err := os.Lstat(dir)
	if err != nil {
		t.Fatalf("Lstat(%q) 失败：%v", dir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("回退目录属性不安全：%q mode=%v", dir, fi.Mode())
	}
	if !strings.HasPrefix(filepath.Base(dir), "grove-") {
		t.Errorf("回退目录应为专属 grove-<uid> 子目录，得 %q", dir)
	}

	// 5. 临时目录下的 grove-<uid> 被别人抢占（这里用符号链接模拟）：退到用户自己缓存目录下的 grove-sock，
	// 而且每次算出同一个路径（app 多处重算 SockPath 去连、去起 termd），不建随机目录、不落回共享的临时目录
	tmp, home := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := os.Symlink(t.TempDir(), filepath.Join(tmp, fmt.Sprintf("grove-%d", os.Geteuid()))); err != nil {
		t.Fatal(err)
	}
	p1, p2 := SockPath(long), SockPath(long)
	if p1 != p2 {
		t.Errorf("同一个状态目录两次得到不同的套接字：%q / %q", p1, p2)
	}
	cache, _ := os.UserCacheDir()
	if want := filepath.Join(cache, "grove-sock"); filepath.Dir(p1) != want {
		t.Errorf("抢占后该退到 %q，得 %q", want, p1)
	}
	if fi, err := os.Lstat(filepath.Dir(p1)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("缓存目录下的回退目录不是 0700：%v %v", fi, err)
	}
	if ents, _ := os.ReadDir(tmp); len(ents) != 1 {
		t.Errorf("临时目录里多建了目录：%d 项", len(ents))
	}
}

// TestConnReadStreamingAndEdgeCases 验证 Conn.Read 零拷贝流式读取的边界情况：
// 空 frameOutput、跨多次 Read 的分片读取、控制帧穿插、帧中途 EOF、超大控制帧不常驻缓冲、以及 0 堆分配。
func TestConnReadStreamingAndEdgeCases(t *testing.T) {
	// 1. 构造含空输出帧、分片输出帧、全套控制帧和 frameGone 的混合流
	var raw bytes.Buffer
	mustWrite := func(typ byte, p []byte) {
		if err := writeFrame(&raw, typ, p); err != nil {
			t.Fatal(err)
		}
	}
	payload1 := bytes.Repeat([]byte("0123456789"), 10) // 100 B
	payload2 := []byte("tail-frame")
	mustWrite(frameOutput, nil) // 空输出帧：触发 OnOutput 但不返回 (0, nil)
	mustWrite(frameOutput, payload1)
	mustWrite(frameResized, uint32s(120, 40))
	mustWrite(frameDir, []byte("/tmp/work"))
	mustWrite(frameBell, nil)
	mustWrite(frameNoClear, nil)
	mustWrite(frameExited, binary.BigEndian.AppendUint32(nil, uint32(int32(42))))
	mustWrite(frameOutput, payload2)
	mustWrite(frameGone, []byte("kicked"))

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	conn := &Conn{
		c:     c1,
		r:     bufio.NewReaderSize(bytes.NewReader(raw.Bytes()), 64<<10),
		ready: make(chan struct{}),
		out:   make(chan outFrame, sendQueue),
		done:  make(chan struct{}),
	}
	conn.Start()

	var outputs, bells, noClears int
	var gotCols, gotRows, gotCode int
	var gotDir string
	var gotGone, gotKicked bool
	conn.OnOutput = func() { outputs++ }
	conn.OnResized = func(cols, rows int) { gotCols, gotRows = cols, rows }
	conn.OnDir = func(dir string) { gotDir = dir }
	conn.OnBell = func(string) { bells++ }
	conn.OnNoClear = func() { noClears++ }
	conn.OnExited = func(code int) { gotCode = code }
	conn.OnGone = func(kicked bool) { gotGone, gotKicked = true, kicked }

	// 每次只读 7 字节，强迫跨多次 Conn.Read 分片消费同一帧
	var got []byte
	small := make([]byte, 7)
	for {
		n, err := conn.Read(small)
		if n == 0 && err == nil {
			t.Fatal("Conn.Read 不应返回 (0, nil)")
		}
		got = append(got, small[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("意外错误：%v", err)
		}
	}
	want := append(append([]byte(nil), payload1...), payload2...)
	if !bytes.Equal(got, want) {
		t.Fatalf("流式读取结果不符：len=%d want=%d", len(got), len(want))
	}
	if outputs != 3 { // 1 空帧 + payload1 + payload2
		t.Errorf("OnOutput 次数 = %d，要 3", outputs)
	}
	if gotCols != 120 || gotRows != 40 || gotDir != "/tmp/work" || bells != 1 || noClears != 1 || gotCode != 42 || !gotGone || !gotKicked {
		t.Errorf("控制帧回调异常：resized=%dx%d dir=%q bell=%d noclear=%d code=%d gone=%v/%v",
			gotCols, gotRows, gotDir, bells, noClears, gotCode, gotGone, gotKicked)
	}

	// 2. 帧中途 EOF 必须返回 io.ErrUnexpectedEOF 并关闭连接
	t.Run("mid-frame EOF", func(t *testing.T) {
		var trunc bytes.Buffer
		var hdr [5]byte
		hdr[0] = frameOutput
		binary.BigEndian.PutUint32(hdr[1:], 100)
		trunc.Write(hdr[:])
		trunc.Write(bytes.Repeat([]byte("x"), 40))

		p1, p2 := net.Pipe()
		defer p1.Close()
		defer p2.Close()
		tc := &Conn{
			c:     p1,
			r:     bufio.NewReaderSize(&trunc, 64<<10),
			ready: make(chan struct{}),
			out:   make(chan outFrame, sendQueue),
			done:  make(chan struct{}),
		}
		tc.Start()
		buf := make([]byte, 64)
		n, err := tc.Read(buf)
		if n != 40 || err != nil {
			t.Fatalf("首次读 = (%d, %v)，要 (40, nil)", n, err)
		}
		n, err = tc.Read(buf)
		if n != 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("帧中途 EOF = (%d, %v)，要 (0, io.ErrUnexpectedEOF)", n, err)
		}
		select {
		case <-tc.done:
		default:
			t.Error("帧中途 EOF 后连接未关闭")
		}
	})

	// 3. 超大控制帧（> maxCtrlScratch）能正常读取，且不撑大常驻 c.ctrl 容量
	t.Run("oversized ctrl frame not retained", func(t *testing.T) {
		bigDir := strings.Repeat("/a", (maxCtrlScratch/2)+64)
		var buf bytes.Buffer
		_ = writeFrame(&buf, frameDir, []byte(bigDir))
		p1, p2 := net.Pipe()
		defer p1.Close()
		defer p2.Close()
		tc := &Conn{
			c:     p1,
			r:     bufio.NewReaderSize(&buf, 64<<10),
			ready: make(chan struct{}),
			out:   make(chan outFrame, sendQueue),
			done:  make(chan struct{}),
		}
		tc.Start()
		var gotBig string
		tc.OnDir = func(d string) { gotBig = d }
		var out [16]byte
		_, err := tc.Read(out[:])
		if err != io.EOF {
			t.Fatalf("期望 io.EOF，得 %v", err)
		}
		if gotBig != bigDir {
			t.Fatalf("超大 frameDir 内容不符：len=%d want=%d", len(gotBig), len(bigDir))
		}
		if cap(tc.ctrl) > maxCtrlScratch {
			t.Fatalf("c.ctrl 容量 %d 超过了上限 %d", cap(tc.ctrl), maxCtrlScratch)
		}
	})

	// 4. 复用读缓冲读取 frameOutput + 控制帧应为 0 堆分配
	t.Run("zero allocs", func(t *testing.T) {
		var stream bytes.Buffer
		chunk := bytes.Repeat([]byte("A"), 4<<10)
		_ = writeFrame(&stream, frameResized, uint32s(80, 24))
		_ = writeFrame(&stream, frameBell, nil)
		_ = writeFrame(&stream, frameExited, binary.BigEndian.AppendUint32(nil, 0))
		_ = writeFrame(&stream, frameOutput, chunk)
		rawBytes := stream.Bytes()

		p1, p2 := net.Pipe()
		defer p1.Close()
		defer p2.Close()
		br := bytes.NewReader(rawBytes)
		tc := &Conn{
			c:     p1,
			r:     bufio.NewReaderSize(br, 64<<10),
			ready: make(chan struct{}),
			out:   make(chan outFrame, sendQueue),
			done:  make(chan struct{}),
		}
		tc.OnResized = func(int, int) {}
		tc.OnBell = func(string) {}
		tc.OnExited = func(int) {}
		tc.OnOutput = func() {}
		tc.Start()
		readBuf := make([]byte, 8<<10)

		// 预热一次使 c.ctrl 就位
		if n, err := tc.Read(readBuf); err != nil || n != len(chunk) {
			t.Fatalf("预热失败：(%d, %v)", n, err)
		}
		allocs := testing.AllocsPerRun(50, func() {
			br.Reset(rawBytes)
			tc.r.Reset(br)
			n, err := tc.Read(readBuf)
			if err != nil || n != len(chunk) {
				t.Fatalf("读取失败：(%d, %v)", n, err)
			}
		})
		if allocs != 0 {
			t.Fatalf("Conn.Read 产生 %.1f 次堆分配，要求 0", allocs)
		}
	})
}

// TestWriteFramePathsAndClientBatching 验证 writeFrame 大小路径（栈缓冲 / writev / 普通 io.Writer）
// 与 client.writeLoop 批量写 + end() 收尾语义。
func TestWriteFramePathsAndClientBatching(t *testing.T) {
	sizes := []int{0, 1, 16, smallFrameLimit, smallFrameLimit + 1, 16 << 10, 64 << 10}

	// 1. 普通 io.Writer（*bytes.Buffer）回退路径
	var plain bytes.Buffer
	for i, sz := range sizes {
		p := bytes.Repeat([]byte{byte('a' + i)}, sz)
		if err := writeFrame(&plain, frameOutput, p); err != nil {
			t.Fatalf("plain writeFrame(%d): %v", sz, err)
		}
	}
	br := bufio.NewReader(&plain)
	for i, sz := range sizes {
		typ, got, err := readFrame(br)
		if err != nil || typ != frameOutput || len(got) != sz {
			t.Fatalf("plain readFrame(%d): typ=%q len=%d err=%v", sz, typ, len(got), err)
		}
		want := bytes.Repeat([]byte{byte('a' + i)}, sz)
		if !bytes.Equal(got, want) {
			t.Fatalf("plain 帧 %d 内容不符", i)
		}
	}

	// 2. 真实 unix 套接字：writeFrame 路径 + client.writeLoop 80 帧批量合并写 + end()
	sock := testSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srvCh := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			srvCh <- c
		}
	}()
	cliNet, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer cliNet.Close()
	srvNet := <-srvCh

	cl := newClient(srvNet)
	defer cl.close()

	const nFrames = 80
	go func() {
		for i := range nFrames {
			sz := sizes[i%len(sizes)]
			p := bytes.Repeat([]byte{byte(i)}, sz)
			cl.send(frameOutput, p)
		}
		cl.end()
	}()

	ur := bufio.NewReaderSize(cliNet, 64<<10)
	for i := range nFrames {
		typ, got, err := readFrame(ur)
		if err != nil {
			t.Fatalf("第 %d 帧读取失败：%v", i, err)
		}
		sz := sizes[i%len(sizes)]
		if typ != frameOutput || len(got) != sz {
			t.Fatalf("第 %d 帧头异常：typ=%q len=%d want=%d", i, typ, len(got), sz)
		}
		if sz > 0 && (got[0] != byte(i) || got[sz-1] != byte(i)) {
			t.Fatalf("第 %d 帧内容损坏", i)
		}
	}
	if _, _, err := readFrame(ur); !errors.Is(err, io.EOF) {
		t.Fatalf("end() 后期望 EOF，得 %v", err)
	}
}

// TestAdaptiveFrameTimerAndLockFreeInput 验证单会话复用 frameTimer（空闲首帧 4ms、持续输出 16ms、停用防重复触发）
// 与无锁 session.input() 在并发 output / snapshot / attach / kill 下的正确性和零数据竞争。
func TestAdaptiveFrameTimerAndLockFreeInput(t *testing.T) {
	inq := make(chan []byte, inputQueue)
	h := &headless{inq: inq, closed: make(chan struct{})}
	term, err := terminal.New(terminal.Options{Conn: h, ClipboardRead: terminal.ClipboardForward})
	if err != nil {
		t.Fatal(err)
	}
	term.Resize(80, 24)

	pr, err := startProc(procSpec{
		Path: "/bin/sh",
		Args: []string{"sh", "-c", "exec sleep 30"},
		Env:  []string{"PATH=/usr/bin:/bin"},
		Dir:  t.TempDir(),
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		term.Close()
		t.Fatal(err)
	}
	defer func() {
		pr.hangup()
		<-pr.done
		term.Close()
	}()

	s := &session{
		srv:    &Server{sessions: map[string]*session{}},
		info:   Info{Sid: "adaptive", Pid: pr.pid(), Started: time.Now()},
		term:   term,
		proc:   pr,
		pumped: make(chan struct{}),
		inq:    inq,
		cols:   80,
		rows:   24,
	}

	p1, p2 := net.Pipe()
	defer p1.Close()
	go io.Copy(io.Discard, p1)
	cl := newClient(p2)
	defer cl.close()
	if !s.attach(cl, 80, 24, 0, 0) {
		t.Fatal("attach 失败")
	}

	// 1. 验证自适应间隔与 frameTimer 指针复用
	s.mu.Lock()
	s.stopFrameTimerLocked()
	s.lastFrame = time.Time{}
	t0 := time.Now()
	s.frameSoon()
	timer1 := s.frameTimer
	dFirst := s.frameAt.Sub(t0)
	if timer1 == nil {
		s.mu.Unlock()
		t.Fatal("frameTimer 未初始化")
	}
	if dFirst < frameDelay || dFirst >= frameStreamDelay-2*time.Millisecond {
		s.mu.Unlock()
		t.Fatalf("空闲首帧延迟 = %v，要约 %v", dFirst, frameDelay)
	}

	// 模拟刚发过帧：持续输出应切换到 frameStreamDelay（16ms）并复用同一个 timer
	s.stopFrameTimerLocked()
	s.lastFrame = time.Now()
	t1 := time.Now()
	s.frameSoon()
	dStream := s.frameAt.Sub(t1)
	if s.frameTimer != timer1 {
		s.mu.Unlock()
		t.Fatal("持续输出未复用同一个 frameTimer")
	}
	if dStream < frameStreamDelay || dStream > frameStreamDelay+50*time.Millisecond {
		s.mu.Unlock()
		t.Fatalf("持续流合帧延迟 = %v，要约 %v", dStream, frameStreamDelay)
	}

	// 模拟安静超过 frameQuiet（32ms）：恢复 4ms 交互延迟并继续复用同一个 timer
	s.stopFrameTimerLocked()
	s.lastFrame = time.Now().Add(-frameQuiet - time.Millisecond)
	t2 := time.Now()
	s.frameSoon()
	dQuiet := s.frameAt.Sub(t2)
	if s.frameTimer != timer1 {
		s.mu.Unlock()
		t.Fatal("安静恢复后未复用同一个 frameTimer")
	}
	if dQuiet < frameDelay || dQuiet >= frameStreamDelay-2*time.Millisecond {
		s.mu.Unlock()
		t.Fatalf("安静恢复后延迟 = %v，要约 %v", dQuiet, frameDelay)
	}

	// 提前滞后回调（now < frameAt）与停用后的回调都不应误触发
	s.frameAt = time.Now().Add(time.Hour)
	s.mu.Unlock()
	s.onFrameTimer() // 应被 now.Before(frameAt) 忽略，framing 仍为 true
	s.mu.Lock()
	if !s.framing {
		s.mu.Unlock()
		t.Fatal("未到期回调误清除了 framing")
	}
	s.stopFrameTimerLocked()
	s.mu.Unlock()

	// 2. 并发洪峰下验证无锁 input()、锁外 snapshot() 与挤掉/关掉后的过滤
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		burst := bytes.Repeat([]byte("hello world\r\n"), 512)
		for !stop.Load() {
			s.output(burst)
		}
	}()
	go func() {
		defer wg.Done()
		for !stop.Load() {
			_ = s.snapshot()
		}
	}()
	go func() {
		defer wg.Done()
		for !stop.Load() {
			select {
			case <-inq:
			default:
				time.Sleep(time.Microsecond)
			}
		}
	}()

	for range 200 {
		s.input(cl, []byte("a"))
	}
	// 新客户端挤掉 cl 后，cl 的在途 input 必须丢弃
	q1, q2 := net.Pipe()
	defer q1.Close()
	go io.Copy(io.Discard, q1)
	cl2 := newClient(q2)
	defer cl2.close()
	if !s.attach(cl2, 80, 24, 0, 0) {
		t.Fatal("attach cl2 失败")
	}
	stop.Store(true)
	wg.Wait()

	// 排空队列后核对被挤掉的 cl 无法再入队
	for len(inq) > 0 {
		<-inq
	}
	s.input(cl, []byte("stale"))
	if len(inq) != 0 {
		t.Fatal("被挤掉客户端的 input 不应入队")
	}
	// 当前客户端 cl2 可以入队
	s.input(cl2, []byte("ok"))
	if len(inq) != 1 {
		t.Fatalf("当前客户端 input 未入队：len=%d", len(inq))
	}
	<-inq
	// 会话关闭后 cl2 的 input 必须丢弃
	s.kill()
	s.input(cl2, []byte("after-kill"))
	if len(inq) != 0 {
		t.Fatal("会话 kill 后的 input 不应入队")
	}
	s.detach(cl2)
}
