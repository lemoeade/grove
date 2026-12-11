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
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

// Stop 让 termd 挂断所有 shell 后马上退出。
func Stop(sock string) error {
	_, _, err := roundTrip(sock, frameStop, nil)
	return err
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
	// OnBell 是程序响了铃（BEL）或要了通知（OSC 9、OSC 777，said 是它的文字，光响铃为空）；没接着时响的，接上时补一次。
	OnBell func(said string)
	// OnOutput 是来了一帧屏幕（有输出）：在读的 goroutine 上调，要快。
	OnOutput func()

	c             net.Conn
	r             *bufio.Reader
	out           chan outFrame // 要写的帧，writer 一帧一帧写（send 不等写完：调的是界面线程）
	done          chan struct{} // Close 时关上
	hdr           [5]byte       // 复用帧头缓冲，避免每帧逃逸分配
	rem           uint32        // 当前活跃 frameOutput 尚未读完的字节数
	ctrl          []byte        // 控制帧复用临时缓冲（上限 maxCtrlScratch）
	ready         chan struct{}
	startOnce     sync.Once
	closeOnce     sync.Once
	closeDeadline atomic.Int64 // Close 设的短写时限（UnixNano），防止在卡住的 termd 写循环后卡 10 秒
	mu            sync.Mutex
	closed        bool
	closeTimer    *time.Timer
}

// outFrame 是排着要写给 termd 的一帧；last 是写完就关连接（kill、detach）；typ 为 0 不写，只关（Close）。
type outFrame struct {
	typ  byte
	p    []byte
	last bool
}

// 写连接的两个上限：最多排几帧（再多的丢掉、send 报错），一帧最多写多久（termd 卡住了：断开，会话留在 termd 里）。
const (
	sendQueue   = 512
	sendTimeout = 10 * time.Second
)

// closeTimeout 是 Close 等待未写帧冲刷的最长时间，超时即直接关套接字，不让读循环在卡住的 termd 上等 10 秒。
var closeTimeout = 100 * time.Millisecond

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
	conn := &Conn{c: c, r: r, ready: make(chan struct{}), out: make(chan outFrame, sendQueue), done: make(chan struct{})}
	if err := json.Unmarshal(p, &conn.Hello); err != nil {
		c.Close()
		return nil, err
	}
	go conn.writer()
	return conn, nil
}

// writer 按顺序把排着的帧写给 termd；写不出去（出错、超过 sendTimeout）就断开。
func (c *Conn) writer() {
	for {
		select {
		case f := <-c.out:
			if f.typ != 0 {
				dl := time.Now().Add(sendTimeout)
				if cd := c.closeDeadline.Load(); cd != 0 {
					if t := time.Unix(0, cd); t.Before(dl) {
						dl = t
					}
				}
				c.c.SetWriteDeadline(dl)
				if err := writeFrame(c.c, f.typ, f.p); err != nil {
					c.shut()
					return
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

// Start 放帧进来。
func (c *Conn) Start() { c.startOnce.Do(func() { close(c.ready) }) }

// maxCtrlScratch 是 Conn.ctrl 保留复用的上限；超过该长度的罕见控制帧一次性分配，不长期占内存。
const maxCtrlScratch = 4 << 10

func (c *Conn) readCtrl(n uint32) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	if n <= maxCtrlScratch {
		if uint32(cap(c.ctrl)) < n {
			c.ctrl = make([]byte, n)
		} else {
			c.ctrl = c.ctrl[:n]
		}
		if _, err := io.ReadFull(c.r, c.ctrl); err != nil {
			return nil, err
		}
		return c.ctrl, nil
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(c.r, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (c *Conn) Read(p []byte) (int, error) {
	<-c.ready
	for c.rem == 0 {
		if _, err := io.ReadFull(c.r, c.hdr[:]); err != nil {
			c.shut() // termd 那头没了：排着的帧写不出去了，关掉套接字、放掉写帧的 goroutine
			return 0, io.EOF
		}
		typ := c.hdr[0]
		n := binary.BigEndian.Uint32(c.hdr[1:])
		if n > maxFrame {
			c.shut()
			return 0, io.EOF
		}
		if typ == frameOutput {
			if c.OnOutput != nil {
				c.OnOutput()
			}
			if n == 0 {
				continue
			}
			c.rem = n
			break
		}
		payload, err := c.readCtrl(n)
		if err != nil {
			c.shut()
			return 0, io.EOF
		}
		switch typ {
		case frameResized:
			if len(payload) == 8 && c.OnResized != nil {
				cols := int(binary.BigEndian.Uint32(payload[0:4]))
				rows := int(binary.BigEndian.Uint32(payload[4:8]))
				c.OnResized(cols, rows)
			}
		case frameDir:
			if c.OnDir != nil {
				c.OnDir(string(payload))
			}
		case frameExited:
			if len(payload) == 4 && c.OnExited != nil {
				c.OnExited(int(int32(binary.BigEndian.Uint32(payload))))
			}
		case frameBell:
			if c.OnBell != nil {
				c.OnBell(strings.ToValidUTF8(string(payload), ""))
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
	want := min(len(p), int(c.rem))
	n, err := c.r.Read(p[:want])
	if n > 0 {
		c.rem -= uint32(n)
		return n, nil
	}
	if err != nil {
		c.shut()
		if err == io.EOF {
			return 0, io.ErrUnexpectedEOF
		}
		return 0, err
	}
	return 0, nil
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

// Close 断开（和 Detach 一样，会话留着）：正常情况下把排在前面的帧很快冲刷完就关；
// 若 termd 卡住导致写循环阻塞，最多等 closeTimeout 就立刻关套接字，不再拖慢 10 秒。
func (c *Conn) Close() error {
	dl := time.Now().Add(closeTimeout)
	if c.closeDeadline.CompareAndSwap(0, dl.UnixNano()) {
		_ = c.c.SetWriteDeadline(dl)
		c.mu.Lock()
		if !c.closed && c.closeTimer == nil {
			c.closeTimer = time.AfterFunc(closeTimeout, c.shut)
		}
		c.mu.Unlock()
	}
	return c.sendLast(0)
}

// shut 马上关连接，还排着没写的帧不写了。
func (c *Conn) shut() {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		if c.closeTimer != nil {
			c.closeTimer.Stop()
			c.closeTimer = nil
		}
		c.mu.Unlock()
		close(c.done)
		c.Start() // 还在等 Start 的 Read 也放出来
		c.c.Close()
	})
}
