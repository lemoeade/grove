//go:build darwin || linux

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
		se.kill(nil)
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
		return len(s2.conns) == 1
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
		b, _ := json.Marshal(req)
		if err := writeFrame(raw, frameNew, b); err != nil {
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
			return len(s.conns) == 0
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

// readingConn 是一个从 raw 里读帧的 Conn。
func readingConn(t *testing.T, raw []byte) *Conn {
	c1, c2 := net.Pipe()
	t.Cleanup(func() { c1.Close(); c2.Close() })
	return &Conn{
		c:     c1,
		r:     bufio.NewReader(bytes.NewReader(raw)),
		ready: make(chan struct{}),
		out:   make(chan outFrame, sendQueue),
		done:  make(chan struct{}),
	}
}

// Conn.Read 一次读不完一帧的接着给，空帧不给 (0, nil)，别的帧在它们的位置上回调。
func TestConnRead(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789"), 10)
	longDir := "/" + strings.Repeat("长", 3000)
	var raw bytes.Buffer
	for _, f := range []struct {
		typ byte
		p   []byte
	}{
		{frameOutput, nil},
		{frameOutput, payload},
		{frameResized, uint32s(120, 40)},
		{frameDir, []byte(longDir)},
		{frameBell, []byte("做完了")},
		{frameNoClear, nil},
		{frameExited, binary.BigEndian.AppendUint32(nil, 42)},
		{frameOutput, []byte("tail")},
		{frameGone, []byte("kicked")},
	} {
		if err := writeFrame(&raw, f.typ, f.p); err != nil {
			t.Fatal(err)
		}
	}
	c := readingConn(t, raw.Bytes())
	var got strings.Builder
	log := func(format string, args ...any) { fmt.Fprintf(&got, format, args...) }
	c.OnOutput = func() { log("<out>") }
	c.OnResized = func(cols, rows int) { log("<%dx%d>", cols, rows) }
	c.OnDir = func(dir string) { log("<%s>", dir) }
	c.OnBell = func(said string) { log("<%s>", said) }
	c.OnNoClear = func() { log("<noclear>") }
	c.OnExited = func(code int) { log("<exit %d>", code) }
	c.OnGone = func(kicked bool) { log("<gone %v>", kicked) }
	c.Start()
	buf := make([]byte, 7)
	for {
		n, err := c.Read(buf)
		got.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if n == 0 || err != nil {
			t.Fatalf("Read = %d, %v", n, err)
		}
	}
	want := "<out><out>" + string(payload) + "<120x40><" + longDir + "><做完了><noclear><exit 42><out>tail<gone true>"
	if got.String() != want {
		t.Errorf("读到 %q\n要 %q", got.String(), want)
	}
}

// 一帧没读完 termd 就没了：Read 返回 io.EOF，连接关掉。
func TestConnReadCut(t *testing.T) {
	c := readingConn(t, encodeFrame(frameOutput, make([]byte, 100))[:45])
	c.Start()
	if n, err := c.Read(make([]byte, 64)); n != 0 || err != io.EOF {
		t.Errorf("Read = %d, %v，要 0, io.EOF", n, err)
	}
	select {
	case <-c.done:
	default:
		t.Error("连接没关")
	}
}

// client 按顺序写完排着的帧，end 之后关连接。
func TestClientWritesAllThenEnds(t *testing.T) {
	r, w := net.Pipe()
	defer r.Close()
	cl := newClient(w)
	defer cl.close()
	sizes := []int{0, 1, 300, 64 << 10}
	go func() {
		for i := range 80 {
			cl.send(frameOutput, bytes.Repeat([]byte{byte(i)}, sizes[i%len(sizes)]))
		}
		cl.end()
	}()
	br := bufio.NewReader(r)
	for i := range 80 {
		typ, got, err := readFrame(br)
		if err != nil || typ != frameOutput || !bytes.Equal(got, bytes.Repeat([]byte{byte(i)}, sizes[i%len(sizes)])) {
			t.Fatalf("第 %d 帧：%q，%d 字节，%v", i, typ, len(got), err)
		}
	}
	if _, _, err := readFrame(br); !errors.Is(err, io.EOF) {
		t.Fatalf("end 之后读到 %v，要 EOF", err)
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
