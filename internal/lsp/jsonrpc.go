// Package lsp 是 Grove 的语言服务器客户端：JSON-RPC 分帧和连接、手写的协议子集、位置换算、登录环境、
// 进程管理，以及按 (Spec, 命令, env) 共享服务器进程的 Manager。
//
// 这个包只用标准库，不碰 app、ui 或任何 mygo UI 包；所有可能阻塞的操作都带 context，
// 给主线程调的方法（Manager.Ensure、Server.Open/Change/Save/Close…）只改内存里的表、把要发的消息排进队列，立即返回。
// 回调（Sub.Diagnostics、Sub.Changed）在后台 goroutine 上调用，接收方只该把结果转回自己的主线程。
package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"sync"
)

// MaxMessage 是一条消息体的上限（字节）；更大的算坏帧（见 FrameError）。
const MaxMessage = 16 << 20

// ErrClosed 是连接已经关了（Close、对端关了管道、写失败）。
var ErrClosed = errors.New("lsp: 连接已关闭")

// JSON-RPC 和 LSP 的错误码。
const (
	CodeParseError       = -32700
	CodeInvalidRequest   = -32600
	CodeMethodNotFound   = -32601
	CodeInvalidParams    = -32602
	CodeInternalError    = -32603
	CodeRequestCancelled = -32800
	CodeContentModified  = -32801
	CodeServerCancelled  = -32802
)

// Error 是对端回的错误（或本端回给对端的错误）。
type Error struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("lsp: %s（%d）", e.Message, e.Code) }

// FrameError 是一条坏帧（长度不是数字、超过 MaxMessage、缺 Content-Length、消息体不是 JSON…）。frameReader 跳过它还能接着读，
// 但 Conn 把它当连接坏了：长度不可信时后面的消息会被吞掉或一直等不到，接着读只会让请求一个个超时、状态还显示正常。
// 头前面的杂字节（rc 打出来的字、服务器往 stdout 打的日志行）不算坏帧。
type FrameError struct{ Msg string }

func (e *FrameError) Error() string { return "lsp: 坏帧：" + e.Msg }

// ---- 分帧 ----

// frameReader 按 Content-Length 头读消息。头前面的杂字节（登录 shell 的 rc 打出来的字、上一条长度不对剩下的尾巴）跳过，
// 一行里 "Content-Length:" 前面的字也当杂字节；头里的其他字段（Content-Type）忽略。
type frameReader struct {
	br      *bufio.Reader
	max     int
	lineBuf []byte // 仅在单行超过 bufio 缓冲边界（ErrBufferFull）时复用
}

func newFrameReader(r io.Reader) *frameReader {
	return &frameReader{br: bufio.NewReaderSize(r, 64<<10), max: MaxMessage}
}

const (
	hdrLength = "content-length:"
	hdrType   = "content-type:"
	maxLine   = 1024 // 一行头最多留这么多字节，再长的是杂字节，丢掉
)

// asciiLower 把单个 ASCII 大写字母转小写，其它字节原样返回。
func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// hasPrefixASCIIFoldBytes 仅对 ASCII 字母忽略大小写检查字节切片前缀（零分配，不会因 Unicode 大小写变长越界）。
func hasPrefixASCIIFoldBytes(b []byte, lowerPrefix string) bool {
	if len(b) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		if asciiLower(b[i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

// indexASCIIFoldBytes 仅对 ASCII 字母忽略大小写查找 lowerSub 的字节偏移（零分配，保证索引落在 b 字节边界内）。
func indexASCIIFoldBytes(b []byte, lowerSub string) int {
	n := len(lowerSub)
	if n == 0 {
		return 0
	}
	for i := 0; i+n <= len(b); i++ {
		if asciiLower(b[i]) == lowerSub[0] && hasPrefixASCIIFoldBytes(b[i:], lowerSub) {
			return i
		}
	}
	return -1
}

// parseNonNegIntBytes 解析非负十进制整数（零分配，与 strconv.Atoi 语义一致并拒绝负数与溢出）。
func parseNonNegIntBytes(b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	if b[0] == '+' {
		b = b[1:]
		if len(b) == 0 {
			return 0, false
		}
	}
	const maxInt = int(^uint(0) >> 1)
	const cutoff = maxInt / 10
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := int(c - '0')
		if n > cutoff || (n == cutoff && d > maxInt-n*10) {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

// trimLineEndBytes 去掉行尾的 \r 和 \n（零分配）。
func trimLineEndBytes(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\r' || b[len(b)-1] == '\n') {
		b = b[:len(b)-1]
	}
	return b
}

// read 读一条消息体。坏帧返回 *FrameError（可以接着读）；读失败（EOF、管道关了）返回那个错，连接就该断了。
func (f *frameReader) read() ([]byte, error) {
	length := -1 // -1：还没读到 Content-Length
	inHeader := false
	var bad string // 头里有错：读完这组头再报
	for {
		line, err := f.lineBytes()
		if err != nil {
			return nil, err
		}
		if len(line) == 0 {
			if !inHeader {
				continue // 零散的空行
			}
			if bad != "" {
				return nil, &FrameError{bad}
			}
			if length < 0 {
				return nil, &FrameError{"缺少 Content-Length"}
			}
			break
		}
		// 只在行首（或尚未进入头块且前缀不含 ':' 时）匹配 Content-Length:，避免误伤其他头字段，也避免 Unicode ToLower 字节长度变化导致切片越界
		if i := indexASCIIFoldBytes(line, hdrLength); i >= 0 && (i == 0 || (!inHeader && bytes.IndexByte(line[:i], ':') < 0)) {
			v := bytes.TrimSpace(line[i+len(hdrLength):])
			n, ok := parseNonNegIntBytes(v)
			switch {
			case !ok:
				bad = "Content-Length 不是长度：" + string(v)
			case length >= 0:
				bad = "重复的 Content-Length"
			default:
				// 前面那行"长度不对"的多半是头前面的日志行碰巧带了 content-length:，真的头来了就不算数
				length, bad = n, ""
			}
			inHeader = true
			continue
		}
		if hasPrefixASCIIFoldBytes(line, hdrType) {
			inHeader = true
			continue
		}
		if inHeader && bytes.IndexByte(line, ':') >= 0 {
			continue // 别的头字段
		}
		// 杂字节：头组里出现的也算，重新找头
		length, inHeader, bad = -1, false, ""
	}
	if length > f.max {
		// 不读掉消息体：长度可能是乱的（读掉要一直等），连接反正要断
		return nil, &FrameError{fmt.Sprintf("消息体 %d 字节，超过上限 %d", length, f.max)}
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(f.br, body); err != nil {
		return nil, err
	}
	return body, nil
}

// lineBytes 读一行并去掉行尾的 \r\n；返回的切片只在下次调用前有效。太长的行只留开头 maxLine 字节。
func (f *frameReader) lineBytes() ([]byte, error) {
	chunk, err := f.br.ReadSlice('\n')
	if err == nil {
		if len(chunk) > maxLine {
			chunk = chunk[:maxLine]
		}
		return trimLineEndBytes(chunk), nil
	}
	if err != bufio.ErrBufferFull {
		return nil, err
	}
	f.lineBuf = f.lineBuf[:0]
	f.lineBuf = append(f.lineBuf, chunk[:min(len(chunk), maxLine)]...)
	for {
		chunk, err = f.br.ReadSlice('\n')
		if rem := maxLine - len(f.lineBuf); rem > 0 {
			f.lineBuf = append(f.lineBuf, chunk[:min(len(chunk), rem)]...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return nil, err
		}
		return trimLineEndBytes(f.lineBuf), nil
	}
}

func formatFrameHeader(hdr *[48]byte, n int) []byte {
	h := append(hdr[:0], "Content-Length: "...)
	h = strconv.AppendInt(h, int64(n), 10)
	return append(h, "\r\n\r\n"...)
}

// writeFrame 把 Content-Length 头和 body 写出去，用栈上小缓冲拼头，不把 body 复制一份。
// 对常见的 *bufio.Writer / *bytes.Buffer 走具体类型分支，避免接口调用导致栈上 hdr 逃逸到堆。
func writeFrame(w io.Writer, body []byte) error {
	switch ww := w.(type) {
	case *bufio.Writer:
		var hdr [48]byte
		if _, err := ww.Write(formatFrameHeader(&hdr, len(body))); err != nil {
			return err
		}
		if len(body) == 0 {
			return nil
		}
		_, err := ww.Write(body)
		return err
	case *bytes.Buffer:
		var hdr [48]byte
		ww.Write(formatFrameHeader(&hdr, len(body)))
		if len(body) > 0 {
			ww.Write(body)
		}
		return nil
	default:
		var hdr [48]byte
		if _, err := w.Write(formatFrameHeader(&hdr, len(body))); err != nil {
			return err
		}
		if len(body) == 0 {
			return nil
		}
		_, err := w.Write(body)
		return err
	}
}

// ---- 连接 ----

// wire 是读进来的一条消息：有 id 有 method 是请求，有 method 没 id 是通知，有 id 没 method 是回复。
type wire struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

type outRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type outResponse struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      json.RawMessage  `json:"id"`
	Result  *json.RawMessage `json:"result,omitempty"`
	Error   *Error           `json:"error,omitempty"`
}

// Incoming 是对端发来的请求或通知。
type Incoming struct {
	Method string
	Params json.RawMessage
	ID     json.RawMessage // 通知为 nil
}

// IsCall 说明它是要回复的请求（不是通知）；"id": null 视为通知。
func (m *Incoming) IsCall() bool { return len(m.ID) > 0 && !isNull(m.ID) }

// Handler 处理对端发来的请求和通知：在 Conn 的派发 goroutine 上按到达顺序一条一条调，所以不能阻塞
// （要等的事放到别的 goroutine 里）。请求的回复是返回值：err 是 *Error 时原样回，别的错误回 InternalError；
// 通知的返回值忽略。nil Handler 对请求一律回 MethodNotFound。
type Handler func(m *Incoming) (result any, err error)

// Deferred 是要晚点才回的回复（如要等用户在预览里点“应用”的 workspace/applyEdit）：Handler 对请求返回一个 Deferred 时，
// Conn 在一个新 goroutine 里调它，用它的返回值回复（规则同 Handler）。done 在连接断开时关闭，函数最晚那时要返回；
// Conn.Wait 也等这些 goroutine。对通知返回的 Deferred 不调。
type Deferred func(done <-chan struct{}) (result any, err error)

// 连接收发队列的上限，防止异常服务器洪泛或卡死不读导致内存暴涨。
var (
	maxInQueueMsgs   = 4096
	maxInQueueBytes  = 32 << 20
	maxOutQueueMsgs  = 4096
	maxOutQueueBytes = 32 << 20
)

type outMsg struct {
	body any   // outRequest / outResponse
	id   int64 // Call 的 id；0 是不等回复
	size int   // 估算占用字节数
}

type inItem struct {
	msg  *Incoming
	size int
	fn   func() // 派发队列屏障回调（用于 ExecuteCommand 清理未使用令牌）
}

type response struct {
	result json.RawMessage
	err    error
}

// Conn 是一条 JSON-RPC 连接：一个读 goroutine、一个写 goroutine（Notify 和回复只排队，从不阻塞调用方）、
// 一个派发 goroutine（对端的请求和通知按到达顺序交给 Handler）。回复按 id 交给等着的 Call。
type Conn struct {
	r       *frameReader
	w       io.Writer
	closer  io.Closer
	handler Handler
	logf    func(string)

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan response
	out      []outMsg
	outBytes int
	in       []inItem
	inBytes  int
	closed   bool
	err      error

	outSig chan struct{}
	inSig  chan struct{}
	done   chan struct{}
	wg     sync.WaitGroup
}

// NewConn 在 r（读对端）和 w（写对端）上开一条连接，立刻开始读。closer 在 Close 时关掉（要能让阻塞在 r 上的读返回，
// 通常是两头的管道）；logf 记坏帧和解不开的消息，可以为 nil。
func NewConn(r io.Reader, w io.Writer, closer io.Closer, h Handler, logf func(string)) *Conn {
	if logf == nil {
		logf = func(string) {}
	}
	c := &Conn{
		r: newFrameReader(r), w: w, closer: closer, handler: h, logf: logf,
		pending: map[int64]chan response{},
		outSig:  make(chan struct{}, 1),
		inSig:   make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	c.wg.Add(3)
	go c.readLoop()
	go c.writeLoop()
	go c.dispatchLoop()
	return c
}

// Done 在连接断开（Close、读失败、写失败）后关闭。
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err 是连接断开的原因；没断为 nil。
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close 断开连接：关掉 closer，等着的 Call 都返回 ErrClosed，队列里没写出去的消息丢掉。不等 goroutine 退出（见 Wait）。
func (c *Conn) Close() error {
	c.fail(ErrClosed)
	return nil
}

// Wait 等三个 goroutine 都退出：Close 之后用，测试里查泄漏。Handler 卡住时会一直等。
func (c *Conn) Wait() { c.wg.Wait() }

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.err = err
	pending := c.pending
	c.pending = map[int64]chan response{}
	c.out = nil
	c.outBytes = 0
	c.in = nil
	c.inBytes = 0
	c.mu.Unlock()
	close(c.done)
	if c.closer != nil {
		c.closer.Close()
	}
	for _, ch := range pending {
		ch <- response{err: err}
	}
}

func estimateOutBytes(body any) int {
	switch v := body.(type) {
	case outRequest:
		n := 64 + len(v.Method)
		switch p := v.Params.(type) {
		case string:
			n += len(p)
		case []byte:
			n += len(p)
		case json.RawMessage:
			n += len(p)
		case didOpenWire:
			if p.TextDocument.Text.t != nil {
				n += p.TextDocument.Text.t.Len()
			}
		case didChangeWire:
			for _, ch := range p.ContentChanges {
				if ch.cur == nil {
					continue
				}
				if ch.old != nil {
					// 增量同步只发差量，按长度变化加固定开销估算，避免大文件连续输入误触发出队字节上限
					delta := ch.cur.Len() - ch.old.Len()
					if delta < 0 {
						delta = -delta
					}
					n += max(4096, delta+256)
				} else {
					n += ch.cur.Len()
				}
			}
		case DidChangeWatchedFilesParams:
			n += len(p.Changes) * 128
		default:
			n += 128
		}
		return n
	case outResponse:
		n := 64 + len(v.ID)
		if v.Result != nil {
			n += len(*v.Result)
		}
		if v.Error != nil {
			n += len(v.Error.Message) + len(v.Error.Data)
		}
		return n
	}
	return 128
}

func (c *Conn) sendLocked(m outMsg) bool {
	if m.size <= 0 {
		m.size = estimateOutBytes(m.body)
	}
	if len(c.out) >= maxOutQueueMsgs || c.outBytes+m.size > maxOutQueueBytes {
		return false
	}
	c.out = append(c.out, m)
	c.outBytes += m.size
	select {
	case c.outSig <- struct{}{}:
	default:
	}
	return true
}

// afterDispatch 在派发队列当前已有消息都处理完之后运行 fn（用于清理不再需要的令牌）。
func (c *Conn) afterDispatch(fn func()) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.in = append(c.in, inItem{fn: fn})
	c.mu.Unlock()
	select {
	case c.inSig <- struct{}{}:
	default:
	}
}

// Notify 排队发一条通知，不等写出去；连接已断或队列溢出时返回 Err。
func (c *Conn) Notify(method string, params any) error {
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		return err
	}
	ok := c.sendLocked(outMsg{body: outRequest{JSONRPC: "2.0", Method: method, Params: params}})
	c.mu.Unlock()
	if !ok {
		c.logf("lsp: 发消息队列超出上限，断开连接")
		c.fail(fmt.Errorf("%w：发消息队列超出上限", ErrClosed))
		return c.Err()
	}
	return nil
}

// Call 发一条请求并等回复，结果解进 result（可以为 nil；回复是 null 时 result 不动）。
// ctx 取消时不再等，给对端发 $/cancelRequest，返回 ctx.Err()。对端回错误时返回 *Error。
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	return c.start(method, params).wait(ctx, result)
}

// call 是排进队列、还没等到回复的请求。
type call struct {
	c      *Conn
	id     int64
	method string
	ch     chan response
	err    error // 排队时连接已经断了
}

// start 把请求排进写队列就返回：调用方可以在自己的锁里排队（保证和之前排的通知的先后），在锁外 wait。
func (c *Conn) start(method string, params any) *call {
	ch := make(chan response, 1)
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		return &call{err: err}
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	idp := id
	ok := c.sendLocked(outMsg{body: outRequest{JSONRPC: "2.0", ID: &idp, Method: method, Params: params}, id: id})
	if !ok {
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if !ok {
		c.logf("lsp: 发消息队列超出上限，断开连接")
		c.fail(fmt.Errorf("%w：发消息队列超出上限", ErrClosed))
		return &call{err: c.Err()}
	}
	return &call{c: c, id: id, method: method, ch: ch}
}

func (k *call) wait(ctx context.Context, result any) error {
	if k.err != nil {
		return k.err
	}
	c, id, method, ch := k.c, k.id, k.method, k.ch
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if result != nil && len(r.result) > 0 && string(r.result) != "null" {
			if err := json.Unmarshal(r.result, result); err != nil {
				return fmt.Errorf("lsp: %s 的回复解不开：%w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		_, waiting := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if waiting {
			c.Notify(MethodCancelRequest, CancelParams{ID: id})
		}
		return ctx.Err()
	}
}

const (
	writeFlushThreshold = 32 << 10
	maxReuseBatchCap    = 64
)

func (c *Conn) writeLoop() {
	defer c.wg.Done()
	bw := bufio.NewWriterSize(c.w, 64<<10)
	var spare []outMsg
	for {
		select {
		case <-c.done:
			return
		case <-c.outSig:
		}
		c.mu.Lock()
		if len(c.out) == 0 {
			c.mu.Unlock()
			continue
		}
		batch := c.out
		c.out, spare = spare, nil
		c.outBytes = 0
		c.mu.Unlock()
		wrote := false
		for _, m := range batch {
			body, err := json.Marshal(m.body)
			if err != nil {
				c.logf("lsp: 消息编码失败：" + err.Error())
				if m.id != 0 {
					c.deliver(m.id, response{err: fmt.Errorf("lsp: 请求编码失败：%w", err)})
				}
				continue
			}
			if err := writeFrame(bw, body); err != nil {
				c.fail(fmt.Errorf("%w：%v", ErrClosed, err))
				return
			}
			wrote = true
			if bw.Buffered() >= writeFlushThreshold {
				if err := bw.Flush(); err != nil {
					c.fail(fmt.Errorf("%w：%v", ErrClosed, err))
					return
				}
				wrote = false
			}
		}
		if wrote {
			if err := bw.Flush(); err != nil {
				c.fail(fmt.Errorf("%w：%v", ErrClosed, err))
				return
			}
		}
		clear(batch)
		if cap(batch) <= maxReuseBatchCap {
			spare = batch[:0]
		}
	}
}

func (c *Conn) deliver(id int64, r response) {
	c.mu.Lock()
	ch, ok := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ok {
		ch <- r
	}
}

func (c *Conn) readLoop() {
	defer c.wg.Done()
	for {
		body, err := c.r.read()
		if err != nil {
			var fe *FrameError
			if errors.As(err, &fe) {
				// 坏帧之后流已经对不齐了：断开连接，让 Server 按崩溃重启（见 FrameError）
				c.logf(err.Error())
				c.fail(fmt.Errorf("%w：%w", ErrClosed, err))
				return
			}
			if err == io.EOF {
				err = ErrClosed
			} else {
				err = fmt.Errorf("%w：%v", ErrClosed, err)
			}
			c.fail(err)
			return
		}
		var m wire
		if err := json.Unmarshal(body, &m); err != nil {
			// 多半是 Content-Length 和实际长度对不上：同坏帧
			fe := &FrameError{"消息体不是 JSON：" + err.Error()}
			c.logf(fe.Error())
			c.fail(fmt.Errorf("%w：%w", ErrClosed, fe))
			return
		}
		switch {
		case m.Method != "":
			id := m.ID
			if isNull(id) {
				id = nil
			}
			c.mu.Lock()
			if c.closed {
				c.mu.Unlock()
				return
			}
			if len(c.in) >= maxInQueueMsgs || c.inBytes+len(body) > maxInQueueBytes {
				c.mu.Unlock()
				c.logf("lsp: 收消息队列超出上限，断开连接")
				c.fail(fmt.Errorf("%w：收消息队列超出上限", ErrClosed))
				return
			}
			c.in = append(c.in, inItem{msg: &Incoming{Method: m.Method, Params: m.Params, ID: id}, size: len(body)})
			c.inBytes += len(body)
			c.mu.Unlock()
			select {
			case c.inSig <- struct{}{}:
			default:
			}
		case len(m.ID) > 0 && !isNull(m.ID):
			id, ok := parseID(m.ID)
			if !ok {
				c.logf("lsp: 回复的 id 认不出：" + string(m.ID))
				continue
			}
			r := response{result: m.Result}
			if m.Error != nil {
				r.err = m.Error
			}
			c.deliver(id, r)
		default:
			c.logf("lsp: 既不是请求也不是回复的消息")
		}
	}
}

// parseInt64Bytes 直接从字节切片解析十进制 int64（零分配）。
func parseInt64Bytes(b []byte, allowPlus, allowLeadingZero bool) (int64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	switch b[0] {
	case '-':
		neg = true
		b = b[1:]
	case '+':
		if !allowPlus {
			return 0, false
		}
		b = b[1:]
	}
	if len(b) == 0 {
		return 0, false
	}
	if !allowLeadingZero && len(b) > 1 && b[0] == '0' {
		return 0, false
	}
	maxVal := uint64(math.MaxInt64)
	if neg {
		maxVal = uint64(math.MaxInt64) + 1
	}
	cutoff := maxVal / 10
	var u uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if u > cutoff || (u == cutoff && d > maxVal-u*10) {
			return 0, false
		}
		u = u*10 + d
	}
	if neg {
		return -int64(u), true
	}
	return int64(u), true
}

// parseID 认出本端发的请求 id：数字，或者写成字符串的数字（零分配快速路径）。
func parseID(raw json.RawMessage) (int64, bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return 0, false
	}
	if b[0] == '"' {
		if len(b) < 2 || b[len(b)-1] != '"' {
			return 0, false
		}
		inner := b[1 : len(b)-1]
		if bytes.IndexByte(inner, '\\') < 0 && bytes.IndexByte(inner, '"') < 0 {
			return parseInt64Bytes(inner, true, true)
		}
		var s string
		if json.Unmarshal(b, &s) == nil {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n, true
			}
		}
		return 0, false
	}
	return parseInt64Bytes(b, false, false)
}

func (c *Conn) dispatchLoop() {
	defer c.wg.Done()
	var spare []inItem
	for {
		c.mu.Lock()
		batch := c.in
		if len(batch) > 0 {
			c.in, spare = spare, nil
			c.inBytes = 0
		}
		closed := c.closed
		c.mu.Unlock()
		if len(batch) == 0 {
			if closed {
				return
			}
			select {
			case <-c.inSig:
			case <-c.done:
			}
			continue
		}
		for _, it := range batch {
			if it.fn != nil {
				it.fn()
				continue
			}
			c.handle(it.msg)
		}
		clear(batch)
		if cap(batch) <= maxReuseBatchCap {
			spare = batch[:0]
		}
	}
}

func (c *Conn) handle(m *Incoming) {
	var result any
	var err error
	if c.handler != nil {
		result, err = c.handler(m)
	} else if m.IsCall() {
		err = &Error{Code: CodeMethodNotFound, Message: "没有处理 " + m.Method}
	}
	if !m.IsCall() {
		return
	}
	if d, ok := result.(Deferred); ok && err == nil {
		c.wg.Add(1) // 派发 goroutine 自己还在 wg 里，Wait 不会先返回
		go func() {
			defer c.wg.Done()
			res, err := d(c.done)
			c.reply(m, res, err)
		}()
		return
	}
	c.reply(m, result, err)
}

// reply 把对 m 的回复排进写队列（连接断了就不发）。
func (c *Conn) reply(m *Incoming, result any, err error) {
	resp := outResponse{JSONRPC: "2.0", ID: m.ID}
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Code: CodeInternalError, Message: err.Error()}
		}
		resp.Error = e
	} else {
		raw, merr := json.Marshal(result)
		if merr != nil {
			resp.Error = &Error{Code: CodeInternalError, Message: merr.Error()}
		} else {
			r := json.RawMessage(raw)
			resp.Result = &r
		}
	}
	c.mu.Lock()
	ok := true
	if !c.closed {
		ok = c.sendLocked(outMsg{body: resp})
	}
	c.mu.Unlock()
	if !ok {
		c.logf("lsp: 发消息队列超出上限，断开连接")
		c.fail(fmt.Errorf("%w：发消息队列超出上限", ErrClosed))
	}
}
