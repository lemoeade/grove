//go:build darwin || linux

package termd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestStopKeepsLockFile：Stop 关闭锁文件句柄但不 unlink .lock，避免并发进程锁到不同 inode。
func TestStopKeepsLockFile(t *testing.T) {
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

// flakyListener 的第一次 Accept 报 err，之后照常。
type flakyListener struct {
	net.Listener
	err error
}

func (l *flakyListener) Accept() (net.Conn, error) {
	if err := l.err; err != nil {
		l.err = nil
		return nil, err
	}
	return l.Listener.Accept()
}

// TestAcceptOutOfFiles：系统或进程的文件描述符一时用完了、接不进新连接，不能因此挂断所有 shell 退出：等一会儿再接。
func TestAcceptOutOfFiles(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EMFILE, syscall.ENFILE} {
		sock := testSock(t)
		s := &Server{Sock: sock, Idle: -1}
		if err := s.Listen(); err != nil {
			t.Fatal(err)
		}
		s.ln = &flakyListener{s.ln, &net.OpError{Op: "accept", Net: "unix", Err: os.NewSyscallError("accept", errno)}}
		served := make(chan error, 1)
		go func() { served <- s.Serve() }()
		if err := Ping(sock); err != nil {
			t.Errorf("%v 之后 termd 不在了：%v", errno, err)
		}
		s.Stop()
		if err := <-served; err != nil {
			t.Errorf("%v：Serve 返回 %v", errno, err)
		}
	}
}

// TestSilentClient：只建连不发首帧的客户端会在 handshakeTimeout 后被断开，
// 不会永久阻断空闲退出；Stop 也会主动关闭尚未完成握手的连接。
func TestSilentClient(t *testing.T) {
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

// 开会话的那头没等到 hello 就走了（等了 5 秒超时、进程退出了）：会话的 sid 只在 hello 里，没人知道，谁也接不回来。
// 留着的话它的 shell 一直跑着，termd 有会话就永远不会自己退出。hello 写不出去的新会话要关掉。
func TestNewAbandonedBeforeHello(t *testing.T) {
	var mu sync.Mutex
	hups := map[int]bool{} // 挂断过的 shell
	old := killGroup
	killGroup = func(pid int, sig syscall.Signal) error {
		if sig == syscall.SIGHUP {
			mu.Lock()
			hups[pid] = true
			mu.Unlock()
		}
		return old(pid, sig)
	}
	t.Cleanup(func() { killGroup = old })

	sock := testSock(t)
	s := &Server{Sock: sock, Idle: -1}
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	// 先发请求、断开，再开始接连接：termd 读到请求时那头肯定已经走了（请求还在套接字里，读得到）
	b, _ := json.Marshal(shReq(t))
	c, err := dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFrame(c, frameNew, b); err != nil {
		t.Fatal(err)
	}
	c.Close()
	served := make(chan struct{})
	go func() {
		s.Serve()
		close(served)
	}()
	t.Cleanup(func() {
		s.Stop()
		<-served
	})
	waitFor(t, "没人知道的会话关掉、它的 shell 挂断", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for pid := range hups {
			if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				return false // 还没退
			}
		}
		return len(hups) == 1 && len(mustList(t, sock)) == 0
	})

	// 收到了 hello 再断开的照旧留着：窗口记着 sid，之后接回来
	keep, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	sid := keep.Hello.Sid
	keep.Close()
	waitFor(t, "断开", func() bool { l := mustList(t, sock); return len(l) == 1 && !l[0].Attached })
	time.Sleep(2 * clientEndGrace)
	if l := mustList(t, sock); len(l) != 1 || l[0].Sid != sid || l[0].Exited {
		t.Fatalf("收到 hello 以后断开的会话该留着：%+v", l)
	}
	back, err := Attach(sock, AttachReq{Sid: sid, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("接不回来：%v", err)
	}
	back.Kill()
	// 等它也挂断了再收场：之后 termd 那边不再读 killGroup，Cleanup 才好换回去
	waitFor(t, "接回来的会话关掉", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return hups[keep.Hello.Pid]
	})
}

// 窗口不读时 shell 一直输出：积压到 clientMaxBytes 就不再给它画新的（撑不爆内存），也不断开；读起来以后接着收到最新的屏幕。
func TestSlowClientHeld(t *testing.T) {
	oldCap := clientMaxBytes
	clientMaxBytes = 16 << 10
	t.Cleanup(func() { clientMaxBytes = oldCap })
	s, sock := startServer(t, -1)
	c, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	se := s.get(c.Hello.Sid)
	if _, err := c.Write([]byte("i=0; while [ $i -lt 20000 ]; do i=$((i+1)); echo line-$i-$i-$i-$i-$i-$i; done; echo end-$((2+3))\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "shell 输出完", func() bool { return strings.Contains(se.term.Text(), "end-5") })
	se.mu.Lock()
	cl := se.cl
	se.mu.Unlock()
	if cl == nil {
		t.Fatal("读得慢的窗口被断开了")
	}
	if q := cl.queued.Load(); q > 4<<20 {
		t.Errorf("积压了 %d 字节", q)
	}
	show(t, c).waitText(t, "end-5")
}

// 窗口还积压着的时候 shell 退出：最后的输出在退出消息之前到，一行不少。
func TestSlowClientExit(t *testing.T) {
	oldCap := clientMaxBytes
	clientMaxBytes = 16 << 10
	t.Cleanup(func() { clientMaxBytes = oldCap })
	s, sock := startServer(t, -1)
	c, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	se := s.get(c.Hello.Sid)
	if _, err := c.Write([]byte("i=0; while [ $i -lt 20000 ]; do i=$((i+1)); echo line-$i-$i-$i-$i-$i-$i; done; echo end-$((2+3)); exit 7\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "shell 退出", func() bool { return se.snapshot().Exited })
	v := show(t, c)
	select {
	case code := <-v.exited:
		if code != 7 || !strings.Contains(v.term.Text(), "end-5") {
			t.Errorf("退出码 %d，到退出时屏幕上没有最后一行", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("没等到退出消息")
	}
}

// failWrite 是写什么都出错（对面已经关了连接）、读照常的连接。
type failWrite struct{ net.Conn }

func (failWrite) Write([]byte) (int, error) { return 0, syscall.EPIPE }

// 写不出去（那头已经关了连接）不在 writeLoop 里关连接：那头关之前写的帧还读得到。后面的帧不写、也不算积压；
// 读的那头一直读不到头的，过 clientWriteTimeout 超时（stream 就此 detach、end）。
func TestWriteFailedKeepsReading(t *testing.T) {
	old := clientWriteTimeout
	clientWriteTimeout = 300 * time.Millisecond
	t.Cleanup(func() { clientWriteTimeout = old })
	r, w := net.Pipe()
	defer r.Close()
	defer w.Close()
	cl := newClient(failWrite{w})
	defer cl.close()

	go r.Write([]byte("kill")) // 那头关之前写的
	cl.send(frameOutput, []byte("写不出去"))
	cl.send(frameOutput, []byte("不写了"))
	waitFor(t, "写不出去以后的帧不算积压", func() bool { return cl.queued.Load() == 0 })
	select {
	case <-cl.done:
		t.Fatal("写出错就关了连接")
	default:
	}
	read := make(chan error, 1)
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(w, buf); err != nil || string(buf) != "kill" {
			read <- fmt.Errorf("写出错以后读到 %q：%v", buf, err)
			return
		}
		_, err := w.Read(buf)
		read <- err
	}()
	select {
	case err := <-read:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("读不到头的该超时：%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("读的那头一直等着")
	}
	cl.end()
	select {
	case <-cl.done:
	case <-time.After(time.Second):
		t.Fatal("end 以后连接没关")
	}
}

// TestStuckClientClosed：对端卡住不读时，writeLoop 写超时和 end() 宽限都能及时关闭套接字，
// Server.Stop() 不会被卡住的连接挂死。
func TestStuckClientClosed(t *testing.T) {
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
