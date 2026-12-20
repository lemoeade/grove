//go:build darwin || linux

package termd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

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

// TestConnCloseWhileWriteStuck：termd 停止读导致 writer 卡住时，
// Conn.Close 必须在 closeTimeout 内关闭连接并放行 Read，不拖慢 10 秒。
func TestConnCloseWhileWriteStuck(t *testing.T) {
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

// 这一格的会话被别的窗口接走（termd 发 gone "kicked"、关了连接）时这边正好在写：写不出去不当成连接断了，
// "被接走了"照样读得到（OnGone(true)）。读不到的话这一格还记着会话号，关它、重启它的时候会去关那个会话，
// 而它正在别的窗口里用着。
func TestKickedWhileWriting(t *testing.T) {
	_, sock := startServer(t, -1)
	a, err := New(sock, shReq(t))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Attach(sock, AttachReq{Sid: a.Hello.Sid, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	// termd 这时关了（或者马上关）a 的连接：多写几次，等 a 的 writer 真有一次写不出去
	for range 50 {
		a.ResizePixels(100, 30, 8, 16)
		time.Sleep(10 * time.Millisecond)
	}
	gone := make(chan bool, 1)
	a.OnGone = func(kicked bool) { gone <- kicked }
	a.Start()
	go io.Copy(io.Discard, a)
	select {
	case kicked := <-gone:
		if !kicked {
			t.Fatal("读到的是会话没了，不是被接走了")
		}
	case <-time.After(testutil.Budget(5 * time.Second)):
		t.Fatal("写不出去之后没读到“被接走了”")
	}
	v := show(t, b)
	v.typeLine(t, "echo still-$((40+2))")
	v.waitText(t, "still-42")
	if l := mustList(t, sock); len(l) != 1 || l[0].Sid != a.Hello.Sid || !l[0].Attached {
		t.Fatalf("接走的会话：%+v", l)
	}
}

// brokenWrite 是写什么都报 err、读一直等到关掉的连接。
type brokenWrite struct {
	net.Conn
	err    error
	closed chan struct{}
	once   sync.Once
}

func (c *brokenWrite) Write([]byte) (int, error) { return 0, c.err }
func (c *brokenWrite) Read([]byte) (int, error)  { <-c.closed; return 0, net.ErrClosed }
func (c *brokenWrite) Close() error              { c.once.Do(func() { close(c.closed) }); return nil }

// brokenConn 是写不出去的 Conn（writer 已经在跑）。
func brokenConn(t *testing.T, err error) *Conn {
	c1, c2 := net.Pipe()
	t.Cleanup(func() { c1.Close(); c2.Close() })
	bw := &brokenWrite{Conn: c1, err: err, closed: make(chan struct{})}
	c := &Conn{c: bw, r: bufio.NewReader(bw), ready: make(chan struct{}), out: make(chan outFrame, sendQueue), done: make(chan struct{})}
	go c.writer()
	t.Cleanup(c.shut)
	return c
}

// 写不出去：termd 卡住不读（写超时）的马上断开；那头关了连接的先不断，后面的帧不写、也排不满，等 Read 读到头；
// Read 起来以后过 sendTimeout 还没读到头的（那头其实还开着）再断，不留一个写不进去又不报错的终端。
func TestConnWriteFailed(t *testing.T) {
	old := sendTimeout
	sendTimeout = 300 * time.Millisecond
	t.Cleanup(func() { sendTimeout = old })
	shut := func(c *Conn, within time.Duration) bool {
		select {
		case <-c.done:
			return true
		case <-time.After(within):
			return false
		}
	}

	stuck := brokenConn(t, os.ErrDeadlineExceeded)
	stuck.Write([]byte("x"))
	if !shut(stuck, testutil.Budget(time.Second)) {
		t.Fatal("写超时了没断开")
	}

	c := brokenConn(t, syscall.EPIPE)
	for range 2 * sendQueue { // 后面的帧丢掉，不堆在队里
		if _, err := c.Write([]byte("x")); err != nil {
			time.Sleep(time.Millisecond)
		}
	}
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatalf("写不出去以后再写：%v", err)
	}
	if shut(c, 2*sendTimeout) {
		t.Fatal("那头关了连接、Read 还没起来就断开了：它关之前发的帧读不到了")
	}
	c.Start()
	if shut(c, sendTimeout/2) {
		t.Fatal("Read 刚起来就断开了")
	}
	if !shut(c, testutil.Budget(2*time.Second)) {
		t.Fatal("一直读不到头的没断开")
	}
}
