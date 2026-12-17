// Package lsp 是 Grove 的语言服务器客户端：JSON-RPC 分帧和连接、手写的协议子集、位置换算、登录环境、
// 进程管理，以及按 (Spec, 命令, env) 共享服务器进程的 Manager。
//
// 这个包只用标准库和 linediff、shellrun 两个小包，不碰 app、ui 或任何 mygo UI 包；所有可能阻塞的操作都带 context，
// 给主线程调的方法（Manager.Ensure、Server.Open/Change/Save/Close…）只改内存里的表、把要发的消息排进队列，立即返回。
// 回调（Sub.Diagnostics、Sub.Changed）在后台 goroutine 上调用，接收方只该把结果转回自己的主线程。
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	br  *bufio.Reader
	max int
}

func newFrameReader(r io.Reader) *frameReader {
	return &frameReader{br: bufio.NewReaderSize(r, 64<<10), max: MaxMessage}
}

const (
	hdrType = "Content-Type:"
	maxLine = 1024 // 一行头最多留这么多字节，再长的是杂字节，丢掉
)

// hdrLength 用正则找，不用 strings.ToLower：有的字（İ）变成小写后长度不一样，拿它的下标切原来那行会错位、越界。
var hdrLength = regexp.MustCompile(`(?i)content-length:`)

// read 读一条消息体。坏帧返回 *FrameError（可以接着读）；读失败（EOF、管道关了）返回那个错，连接就该断了。
func (f *frameReader) read() ([]byte, error) {
	length := -1 // -1：还没读到 Content-Length
	inHeader := false
	var bad string // 头里有错：读完这组头再报
	for {
		line, err := f.line()
		if err != nil {
			return nil, err
		}
		if line == "" {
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
		// 头里只认行首的（X-Content-Length: 是别的字段）；还没进头时前面可以有杂字节，但不能像个头（带 :）
		if at := hdrLength.FindStringIndex(line); at != nil && (at[0] == 0 || !inHeader && !strings.Contains(line[:at[0]], ":")) {
			v := strings.TrimSpace(line[at[1]:])
			n, err := strconv.Atoi(v)
			switch {
			case err != nil || n < 0:
				bad = "Content-Length 不是长度：" + v
			case length >= 0:
				bad = "重复的 Content-Length"
			default:
				// 前面那行"长度不对"的多半是头前面的日志行碰巧带了 content-length:，真的头来了就不算数
				length, bad = n, ""
			}
			inHeader = true
			continue
		}
		if len(line) >= len(hdrType) && strings.EqualFold(line[:len(hdrType)], hdrType) {
			inHeader = true
			continue
		}
		if inHeader && strings.Contains(line, ":") {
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

// line 读一行，去掉行尾的 \r\n；太长的行只留开头 maxLine 字节。
func (f *frameReader) line() (string, error) {
	var keep []byte
	for {
		chunk, err := f.br.ReadSlice('\n')
		if len(keep) < maxLine {
			keep = append(keep, chunk[:min(len(chunk), maxLine-len(keep))]...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(keep), "\r\n"), nil
	}
}

// writeFrame 把 body 加上 Content-Length 头一次写出去。
func writeFrame(w io.Writer, body []byte) error {
	_, err := w.Write(append(fmt.Appendf(nil, "Content-Length: %d\r\n\r\n", len(body)), body...))
	return err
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
func (m *Incoming) IsCall() bool { return !isNull(m.ID) }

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

	lastID atomic.Int64 // 最近一个请求的 id

	mu       sync.Mutex
	pending  map[int64]chan response
	out      []outMsg
	outBytes int
	in       []func() // 派发 goroutine 要按顺序做的：处理一条请求或通知，或 afterDispatch 的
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
	c.out, c.in = nil, nil
	c.mu.Unlock()
	close(c.done)
	if c.closer != nil {
		c.closer.Close()
	}
	for _, ch := range pending {
		ch <- response{err: err}
	}
}

// outBytes 估算 body 写出去有多大（maxOutQueueBytes 用）：真正的编码在写 goroutine 里，这里只数可能很大的那几种。
func outBytes(body any) int {
	const small = 256
	switch v := body.(type) {
	case outRequest:
		switch p := v.Params.(type) {
		case didOpenWire:
			return small + p.TextDocument.Text.t.Len()
		case didChangeWire:
			n := small
			for _, ch := range p.ContentChanges {
				if ch.old == nil {
					n += ch.cur.Len()
				} else { // 只发改了的那段：按长度差估，不按全文算，大文件里连着打字才不会撞上限
					d := ch.cur.Len() - ch.old.Len()
					n += max(4096, d, -d)
				}
			}
			return n
		case json.RawMessage:
			return small + len(p)
		case DidChangeWatchedFilesParams:
			return small + 128*len(p.Changes)
		}
	case outResponse:
		if v.Result != nil {
			return small + len(*v.Result)
		}
	}
	return small
}

// enqueue 把 body 排进写队列；wait 不为 nil 时它是请求 id，回复交给 wait。连接断了返回 Err；队列满了
// （服务器卡住不读了）就断开连接。
func (c *Conn) enqueue(body any, id int64, wait chan response) error {
	size := outBytes(body)
	c.mu.Lock()
	if c.closed {
		defer c.mu.Unlock()
		return c.err
	}
	if len(c.out) >= maxOutQueueMsgs || c.outBytes+size > maxOutQueueBytes {
		c.mu.Unlock()
		return c.overflow("发")
	}
	if wait != nil {
		c.pending[id] = wait
	}
	c.out = append(c.out, outMsg{body, id})
	c.outBytes += size
	c.mu.Unlock()
	signal(c.outSig)
	return nil
}

// overflow 在收、发队列超过上限时断开连接。
func (c *Conn) overflow(dir string) error {
	c.logf("lsp: " + dir + "消息队列超出上限，断开连接")
	c.fail(fmt.Errorf("%w：%s消息队列超出上限", ErrClosed, dir))
	return c.Err()
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// afterDispatch 在已经收到的请求和通知都处理完之后，在派发 goroutine 上运行 fn。
func (c *Conn) afterDispatch(fn func()) {
	c.mu.Lock()
	if !c.closed {
		c.in = append(c.in, fn)
	}
	c.mu.Unlock()
	signal(c.inSig)
}

// Notify 排队发一条通知，不等写出去；连接已断或队列溢出时返回 Err。
func (c *Conn) Notify(method string, params any) error {
	return c.enqueue(outRequest{JSONRPC: "2.0", Method: method, Params: params}, 0, nil)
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
	k := &call{c: c, id: c.lastID.Add(1), method: method, ch: make(chan response, 1)}
	k.err = c.enqueue(outRequest{JSONRPC: "2.0", ID: &k.id, Method: method, Params: params}, k.id, k.ch)
	return k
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

func (c *Conn) writeLoop() {
	defer c.wg.Done()
	for {
		select {
		case <-c.done:
			return
		case <-c.outSig:
		}
		c.mu.Lock()
		batch := c.out
		c.out, c.outBytes = nil, 0
		c.mu.Unlock()
		for _, m := range batch {
			body, err := json.Marshal(m.body)
			if err != nil {
				c.logf("lsp: 消息编码失败：" + err.Error())
				if m.id != 0 {
					c.deliver(m.id, response{err: fmt.Errorf("lsp: 请求编码失败：%w", err)})
				}
				continue
			}
			if err := writeFrame(c.w, body); err != nil {
				c.fail(fmt.Errorf("%w：%v", ErrClosed, err))
				return
			}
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
		err = json.Unmarshal(body, &m)
		if te := (*json.UnmarshalTypeError)(nil); errors.As(err, &te) {
			// 完整的 JSON，只是有字段的类型不对（别的字段照样解好了）：流没错位，只丢这一条
			c.logf("lsp: 消息的字段类型不对，忽略：" + err.Error())
			if id, ok := parseID(m.ID); ok && m.Method == "" && m.Error != nil {
				c.deliver(id, response{err: fmt.Errorf("lsp: 回复的 error 解不开：%w", err)}) // 总归是失败，别让它等到超时
			}
			continue
		}
		if err != nil {
			// 多半是 Content-Length 和实际长度对不上：同坏帧
			fe := &FrameError{"消息体不是 JSON：" + err.Error()}
			c.logf(fe.Error())
			c.fail(fmt.Errorf("%w：%w", ErrClosed, fe))
			return
		}
		switch {
		case m.Method != "":
			in := &Incoming{Method: m.Method, Params: m.Params, ID: m.ID}
			c.mu.Lock()
			if c.closed {
				c.mu.Unlock()
				return
			}
			if len(c.in) >= maxInQueueMsgs || c.inBytes+len(body) > maxInQueueBytes {
				c.mu.Unlock()
				c.overflow("收")
				return
			}
			c.in = append(c.in, func() { c.handle(in) })
			c.inBytes += len(body)
			c.mu.Unlock()
			signal(c.inSig)
		case !isNull(m.ID):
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

// parseID 认出本端发的请求 id：数字，或者写成字符串的数字。
func parseID(raw json.RawMessage) (int64, bool) {
	if isNull(raw) {
		return 0, false
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func (c *Conn) dispatchLoop() {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		batch := c.in
		c.in, c.inBytes = nil, 0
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
		for _, do := range batch {
			do()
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
	c.enqueue(resp, 0, nil)
}
