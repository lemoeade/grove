package termd

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

// SockPath 是状态目录 stateDir 的 termd 用的套接字：<stateDir>/termd.sock；
// 太长（macOS 的 sun_path 只有 104 字节）时改用当前用户私有的回退目录里按 stateDir 的哈希起名的一个。
func SockPath(stateDir string) string {
	p := filepath.Join(stateDir, "termd.sock")
	if len(p) < 100 {
		return p
	}
	dir := sockFallbackDir()
	if dir == "" { // Windows 上找不到私有的回退目录：宁可监听报错也不放进共享目录
		return p
	}
	sum := sha1.Sum([]byte(stateDir))
	return filepath.Join(dir, fmt.Sprintf("grove-termd-%x.sock", sum[:6]))
}

func dial(sock string) (net.Conn, error) {
	return net.DialTimeout("unix", sock, time.Second)
}

// roundTrip 发一个请求帧、读一个回答帧。
func roundTrip(sock string, typ byte, p []byte) (byte, []byte, error) {
	c, err := dial(sock)
	if err != nil {
		return 0, nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if err := writeFrame(c, typ, p); err != nil {
		return 0, nil, err
	}
	return readFrame(bufio.NewReader(c))
}

// Ping 是 sock 上有没有一个答话的 termd。
func Ping(sock string) error {
	typ, _, err := roundTrip(sock, framePing, nil)
	if err == nil && typ != frameOK {
		err = fmt.Errorf("termd: ping 回了 %q", typ)
	}
	return err
}

// List 列出 termd 里的会话，开的先后排。
func List(sock string) ([]Info, error) {
	typ, p, err := roundTrip(sock, frameList, nil)
	if err != nil {
		return nil, err
	}
	if typ != frameListed {
		return nil, fmt.Errorf("termd: list 回了 %q", typ)
	}
	var out []Info
	return out, json.Unmarshal(p, &out)
}

// Killall 关掉所有会话（shell 收到 SIGHUP），返回关了几个。没有会话、没有连接的 termd 过一会儿自己退出。
func Killall(sock string) (int, error) {
	typ, p, err := roundTrip(sock, frameKillall, nil)
	if err != nil {
		return 0, err
	}
	v, ok := parseUint32s(p, 1)
	if typ != frameOK || !ok {
		return 0, fmt.Errorf("termd: killall 回了 %q", typ)
	}
	return v[0], nil
}

// Conn 是一个会话的终端流，给 terminal.Options.Conn（配 ResizeByConn）：读到的是 termd 那边终端的镜像帧，
// 写的是敲的字；终端插件用 ResizePixels 告诉它视图的大小、UseTheme 告诉它颜色，都转给 termd。
//
// Read 在 Start 之前一直等着：应用先建好终端、按 Hello 的大小 Resize，再放第一帧进来。
// 回调都在终端读的那个 goroutine 里、在它后面的帧之前调用：Start 之前设好。
type Conn struct {
	Hello Hello

	// OnResized 是 termd 那边的屏幕换了大小：调 Terminal.Resize。
	OnResized func(cols, rows int)
	// OnDir 是 shell 报的目录（OSC 7，镜像帧里没有）。
	OnDir func(dir string)
	// OnExited 是 shell 退出了；会话还在，直到 Kill。
	OnExited func(code int)
	// OnGone 是会话没了；kicked 是被别的连接接走了。之后 Read 返回 io.EOF。
	OnGone func(kicked bool)
	// OnNoClear 是全屏程序里没清屏。
	OnNoClear func()
	// OnOutput 是来了一帧屏幕（有输出）：在读的 goroutine 上调，要快。
	OnOutput func()

	c         net.Conn
	r         *bufio.Reader
	out       chan outFrame // 要写的帧，writer 一帧一帧写（send 不等写完：调的是界面线程）
	done      chan struct{} // Close 时关上
	buf       []byte        // 读到的 frameOutput 里 Read 还没给出去的
	ready     chan struct{}
	startOnce sync.Once
	closeOnce sync.Once

	// 这个连接的两个时限，建的时候记下（newConn），之后不改：writer、drain 在自己的 goroutine 上读。
	sendTimeout, closeTimeout time.Duration
}

// outFrame 是排着要写给 termd 的一帧；last 是写完就关连接（kill、detach）；typ 为 0 不写，只关（Close）。
type outFrame struct {
	typ  byte
	p    []byte
	last bool
}

// sendQueue 是写连接最多排几帧（再多的丢掉、send 报错）。
const sendQueue = 512

// sendTimeout 是一帧最多写多久（termd 卡住了：断开，会话留在 termd 里）；closeTimeout 是 Close 最多等排着的帧写多久：
// termd 卡住了就不等了，直接关，不拖到 sendTimeout。每个连接建的时候各记一份（Conn.sendTimeout、closeTimeout），测试调短
// 的是自己那个连接的。它们以前是包级变量：测试一改，前面的测试留下的连接还在 writer、drain 的 goroutine 上读，
// -race 下偶尔报数据竞争（TestConnWriteFailed）。
const (
	sendTimeout  = 10 * time.Second
	closeTimeout = 100 * time.Millisecond
)

// ErrSendBusy 是排着要写给 termd 的帧太多（termd 卡住了），这一帧没发。
var ErrSendBusy = errors.New("termd: 写不进去，排着的太多")

// New 在 termd 里开一个新会话。
func New(sock string, req NewReq) (*Conn, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return open(sock, frameNew, b)
}

// Attach 接回会话 req.Sid；不在了是 ErrGone。
func Attach(sock string, req AttachReq) (*Conn, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return open(sock, frameAttach, b)
}

func open(sock string, typ byte, req []byte) (*Conn, error) {
	c, err := dial(sock)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if err := writeFrame(c, typ, req); err != nil {
		c.Close()
		return nil, err
	}
	r := bufio.NewReaderSize(c, 64<<10)
	t, p, err := readFrame(r)
	if err != nil {
		c.Close()
		return nil, err
	}
	switch t {
	case frameHello:
	case frameGone:
		c.Close()
		return nil, ErrGone
	case frameError:
		c.Close()
		return nil, fmt.Errorf("termd: %s", p)
	default:
		c.Close()
		return nil, fmt.Errorf("termd: 回了 %q", t)
	}
	c.SetDeadline(time.Time{})
	conn := newConn(c, r)
	if err := json.Unmarshal(p, &conn.Hello); err != nil {
		c.Close()
		return nil, err
	}
	go conn.writer()
	return conn, nil
}

// newConn 是接在 c 上、从 r 读的连接，两个时限是默认的；writer 还没起。
func newConn(c net.Conn, r *bufio.Reader) *Conn {
	return &Conn{
		c: c, r: r, ready: make(chan struct{}), out: make(chan outFrame, sendQueue), done: make(chan struct{}),
		sendTimeout: sendTimeout, closeTimeout: closeTimeout,
	}
}

// writer 按顺序把排着的帧写给 termd。写不出去分两种：termd 卡住不读（超过 sendTimeout）的马上断开；那头已经关了
// 连接的不在这里断，只是后面的帧不写了：它关之前发的帧（会话被别的窗口接走了的 gone "kicked"）Read 可能还没读到，
// 这里一断就读不到了。那样这一格当成连接断了、还记着会话号，关它的时候会把别的窗口正在用的会话关掉。
// Read 读到头自己断开（drain）。
func (c *Conn) writer() {
	gone := false
	for {
		select {
		case f := <-c.out:
			if f.typ != 0 && !gone {
				c.c.SetWriteDeadline(time.Now().Add(c.sendTimeout))
				if err := writeFrame(c.c, f.typ, f.p); err != nil {
					if errors.Is(err, os.ErrDeadlineExceeded) {
						c.shut()
						return
					}
					gone = true
					go c.drain()
				}
			}
			if f.last {
				c.shut()
				return
			}
		case <-c.done:
			return
		}
	}
}

// drain 在写不出去以后等 Read 把那头关之前发的读完：Read 起来以后给它 sendTimeout，到点还没读到头的（那头其实
// 还开着）断开，不留一个写不进去又不报错的终端。
func (c *Conn) drain() {
	select {
	case <-c.ready:
	case <-c.done:
		return
	}
	select {
	case <-time.After(c.sendTimeout):
		c.shut()
	case <-c.done:
	}
}

// Start 放帧进来。
func (c *Conn) Start() { c.startOnce.Do(func() { close(c.ready) }) }

func (c *Conn) Read(p []byte) (int, error) {
	<-c.ready
	for len(c.buf) == 0 {
		typ, payload, err := readFrame(c.r)
		if err != nil {
			c.shut() // termd 那头没了：排着的帧写不出去了，关掉套接字、放掉写帧的 goroutine
			return 0, io.EOF
		}
		switch typ {
		case frameOutput:
			c.buf = payload
			if c.OnOutput != nil {
				c.OnOutput()
			}
		case frameResized:
			if v, ok := parseUint32s(payload, 2); ok && c.OnResized != nil {
				c.OnResized(v[0], v[1])
			}
		case frameDir:
			if c.OnDir != nil {
				c.OnDir(string(payload))
			}
		case frameExited:
			if len(payload) == 4 && c.OnExited != nil {
				c.OnExited(int(int32(binary.BigEndian.Uint32(payload))))
			}
		case frameNoClear:
			if c.OnNoClear != nil {
				c.OnNoClear()
			}
		case frameGone:
			if c.OnGone != nil {
				c.OnGone(string(payload) == "kicked")
			}
			c.shut()
			return 0, io.EOF
		}
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

// send 把一帧排给 writer，不等写完（Write、Kill、Detach、Clear 都在界面线程上调）。连接断了是 net.ErrClosed，
// 排满了是 ErrSendBusy。
func (c *Conn) send(f outFrame) error {
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	select {
	case c.out <- f:
		return nil
	default:
		return ErrSendBusy
	}
}

func (c *Conn) Write(p []byte) (int, error) {
	if err := c.send(outFrame{typ: frameInput, p: bytes.Clone(p)}); err != nil { // io.Writer 不许留着 p
		return 0, err
	}
	return len(p), nil
}

// ResizePixels 告诉 termd 视图的大小（格子的像素大小给程序问的时候答）。
func (c *Conn) ResizePixels(cols, rows, cellW, cellH int) error {
	return c.send(outFrame{typ: frameResize, p: uint32s(cols, rows, cellW, cellH)})
}

// UseTheme 告诉 termd 视图的颜色，程序问前景 / 背景色时它答这个。
func (c *Conn) UseTheme(th *terminal.Theme) error {
	if th == nil {
		return nil
	}
	b, err := json.Marshal(th)
	if err != nil {
		return err
	}
	return c.send(outFrame{typ: frameTheme, p: b})
}

// Clear 让 termd 那边清屏（⌘K），下一帧就是清过的。
func (c *Conn) Clear() error { return c.send(outFrame{typ: frameClear}) }

// Kill 关掉会话：shell 收到 SIGHUP。排在前面的帧写完、写了 kill 之后关连接（不等）。
func (c *Conn) Kill() error { return c.sendLast(frameKill) }

// Detach 断开，会话留在 termd 里（同 Kill，写完关连接）。
func (c *Conn) Detach() error { return c.sendLast(frameDetach) }

// sendLast 排一个写完就关连接的帧；排不进去就直接断开（termd 那边当 detach，会话留着）。
func (c *Conn) sendLast(typ byte) error {
	err := c.send(outFrame{typ: typ, last: true})
	if errors.Is(err, ErrSendBusy) {
		c.shut()
	}
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// Close 断开（和 Detach 一样，会话留着）：排在前面的帧写完再关，最多等 closeTimeout（不在这里等）。
func (c *Conn) Close() error {
	time.AfterFunc(c.closeTimeout, c.shut)
	return c.sendLast(0)
}

// shut 马上关连接，还排着没写的帧不写了。
func (c *Conn) shut() {
	c.closeOnce.Do(func() {
		close(c.done)
		c.Start() // 还在等 Start 的 Read 也放出来
		c.c.Close()
	})
}
