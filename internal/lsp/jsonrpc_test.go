package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

func frame(body string) string { return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body) }

// readAll 读到 EOF，返回读到的消息体和坏帧数。
func readAll(t *testing.T, r io.Reader, max int) (bodies []string, bad int) {
	t.Helper()
	f := newFrameReader(r)
	if max > 0 {
		f.max = max
	}
	for {
		b, err := f.read()
		if err != nil {
			var fe *FrameError
			if errors.As(err, &fe) {
				bad++
				continue
			}
			if err != io.EOF && err != io.ErrUnexpectedEOF {
				t.Fatalf("read: %v", err)
			}
			return bodies, bad
		}
		bodies = append(bodies, string(b))
	}
}

func TestFraming(t *testing.T) {
	a, b, c := `{"a":1}`, `{"b":"中文"}`, `{"c":[1,2,3]}`
	cases := []struct {
		name string
		in   io.Reader
		max  int
		want []string
		bad  int
	}{
		{"一次读一个字节", iotest.OneByteReader(strings.NewReader(frame(a) + frame(b))), 0, []string{a, b}, 0},
		{"一次读一半", iotest.HalfReader(strings.NewReader(frame(a) + frame(b) + frame(c))), 0, []string{a, b, c}, 0},
		{"一次读到几条", strings.NewReader(frame(a) + frame(b) + frame(c)), 0, []string{a, b, c}, 0},
		{"头前有杂字节", strings.NewReader("Welcome to zsh!\r\nlast login: today\n" + frame(a)), 0, []string{a}, 0},
		{"杂字节和头在同一行", strings.NewReader("junk junk" + frame(a)), 0, []string{a}, 0},
		{"两条之间有杂字节", strings.NewReader(frame(a) + "\r\noops\r\n" + frame(b)), 0, []string{a, b}, 0},
		{"Content-Type 头", strings.NewReader("Content-Length: 7\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n" + a), 0, []string{a}, 0},
		{"Content-Type 在前、大小写不同", strings.NewReader("content-type: x\r\ncontent-LENGTH:7\r\n\r\n" + a), 0, []string{a}, 0},
		{"只有 \\n 的换行", strings.NewReader("Content-Length: 7\n\n" + a), 0, []string{a}, 0},
		{"长度不是数字", strings.NewReader("Content-Length: abc\r\n\r\n" + frame(b)), 0, []string{b}, 1},
		{"长度是负数", strings.NewReader("Content-Length: -5\r\n\r\n" + frame(b)), 0, []string{b}, 1},
		{"缺 Content-Length", strings.NewReader("Content-Type: x\r\n\r\n" + frame(b)), 0, []string{b}, 1},
		{"消息体超过上限", strings.NewReader(frame(strings.Repeat("x", 100)) + frame(b)), 64, []string{b}, 1},
		{"很长的杂行", strings.NewReader(strings.Repeat("z", 200<<10) + "\n" + frame(a)), 0, []string{a}, 0},
		// 头前面的日志行里提到 content-length:（不是长度）：后面真的头一来就不算数了，这一帧照收
		{"日志行里带 content-length", strings.NewReader("[warn] bad Content-Length: unknown\r\n" + frame(a) + frame(b)), 0, []string{a, b}, 0},
		{"日志行里带 content-length，只有 \\n", strings.NewReader("proxy: content-length: n/a\n" + frame(a)), 0, []string{a}, 0},
		{"真的长度后面又来一个坏的", strings.NewReader("Content-Length: 7\r\nContent-Length: abc\r\n\r\n" + frame(b)), 0, []string{b}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, bad := readAll(t, tc.in, tc.max)
			if strings.Join(got, "|") != strings.Join(tc.want, "|") || bad != tc.bad {
				t.Fatalf("got %q bad=%d, want %q bad=%d", got, bad, tc.want, tc.bad)
			}
		})
	}
}

func TestFrameTruncated(t *testing.T) {
	f := newFrameReader(strings.NewReader("Content-Length: 50\r\n\r\n{\"short\":1}"))
	if _, err := f.read(); err != io.ErrUnexpectedEOF {
		t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
	}
}

func TestWriteFrame(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, []byte(`{"x":"中"}`)); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "Content-Length: 11\r\n\r\n{\"x\":\"中\"}" {
		t.Fatalf("got %q", got)
	}
}

// peer 是测试里手写的对端：直接读写帧。
type peer struct {
	t *testing.T
	f *frameReader
	w io.Writer
}

func (p *peer) next() wire {
	p.t.Helper()
	b, err := p.f.read()
	if err != nil {
		p.t.Fatalf("peer read: %v", err)
	}
	var m wire
	if err := json.Unmarshal(b, &m); err != nil {
		p.t.Fatalf("peer: %v: %s", err, b)
	}
	return m
}

func (p *peer) send(v any) {
	p.t.Helper()
	b, _ := json.Marshal(v)
	if err := writeFrame(p.w, b); err != nil {
		p.t.Fatalf("peer write: %v", err)
	}
}

// newPair 起一条 Conn 和手写的对端。
func newPair(t *testing.T, h Handler) (*Conn, *peer) {
	t.Helper()
	cr, pw := io.Pipe() // 对端 → Conn
	pr, cw := io.Pipe() // Conn → 对端
	c := NewConn(cr, cw, closeAll{cr, cw}, h, nil)
	t.Cleanup(func() {
		c.Close()
		pr.Close()
		pw.Close()
		c.Wait()
	})
	return c, &peer{t: t, f: newFrameReader(pr), w: pw}
}

type closeAll []io.Closer

func (c closeAll) Close() error {
	for _, x := range c {
		x.Close()
	}
	return nil
}

func TestCallCorrelation(t *testing.T) {
	c, p := newPair(t, nil)
	const n = 5
	var wg sync.WaitGroup
	results := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = c.Call(context.Background(), "echo", map[string]int{"i": i}, &results[i])
		}(i)
	}
	var reqs []wire
	for i := 0; i < n; i++ {
		reqs = append(reqs, p.next())
	}
	// 倒着回，有一个用字符串 id
	for i := n - 1; i >= 0; i-- {
		var params struct{ I int }
		json.Unmarshal(reqs[i].Params, &params)
		id := any(json.RawMessage(reqs[i].ID))
		if i == 2 {
			id = string(reqs[i].ID)
		}
		p.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": fmt.Sprintf("r%d", params.I)})
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil || results[i] != fmt.Sprintf("r%d", i) {
			t.Fatalf("call %d: %q %v", i, results[i], errs[i])
		}
	}
}

func TestCallErrorAndNull(t *testing.T) {
	c, p := newPair(t, nil)
	done := make(chan error, 2)
	res := "untouched"
	go func() { done <- c.Call(context.Background(), "a", nil, &res) }()
	m := p.next()
	if m.Method != "a" || m.Params != nil {
		t.Fatalf("request %+v", m)
	}
	p.send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": nil})
	if err := <-done; err != nil || res != "untouched" {
		t.Fatalf("null result: %q %v", res, err)
	}
	go func() { done <- c.Call(context.Background(), "b", nil, nil) }()
	m = p.next()
	p.send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": CodeContentModified, "message": "modified"}})
	var e *Error
	if err := <-done; !errors.As(err, &e) || e.Code != CodeContentModified {
		t.Fatalf("err = %v", err)
	}
}

func TestCallCancel(t *testing.T) {
	c, p := newPair(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "slow", nil, nil) }()
	req := p.next()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	m := p.next()
	if m.Method != MethodCancelRequest {
		t.Fatalf("got %q, want $/cancelRequest", m.Method)
	}
	var cp struct{ ID json.RawMessage }
	json.Unmarshal(m.Params, &cp)
	if string(cp.ID) != string(req.ID) {
		t.Fatalf("cancel id %s, want %s", cp.ID, req.ID)
	}
	// 迟到的回复丢掉，连接照常
	p.send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": 1})
	go func() { done <- c.Call(context.Background(), "next", nil, nil) }()
	m = p.next()
	p.send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": 2})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// 已经取消的 ctx：照样排出去再取消，不卡
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if err := c.Call(ctx2, "x", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestServerRequests(t *testing.T) {
	var mu sync.Mutex
	var got []string
	h := func(m *Incoming) (any, error) {
		mu.Lock()
		got = append(got, m.Method)
		mu.Unlock()
		switch m.Method {
		case "ok":
			return map[string]int{"n": 1}, nil
		case "nil":
			return nil, nil
		case "rpcerr":
			return nil, &Error{Code: CodeInvalidParams, Message: "bad"}
		case "err":
			return nil, errors.New("boom")
		}
		return nil, nil
	}
	_, p := newPair(t, h)
	p.send(map[string]any{"jsonrpc": "2.0", "id": "s1", "method": "ok"})
	p.send(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "nil"})
	p.send(map[string]any{"jsonrpc": "2.0", "id": 8, "method": "rpcerr"})
	p.send(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "err"})
	want := []struct {
		id, result string
		code       int64
	}{
		{`"s1"`, `{"n":1}`, 0},
		{`7`, `null`, 0},
		{`8`, ``, CodeInvalidParams},
		{`9`, ``, CodeInternalError},
	}
	for _, w := range want {
		m := p.next()
		if string(m.ID) != w.id {
			t.Fatalf("id %s, want %s", m.ID, w.id)
		}
		if w.code != 0 {
			if m.Error == nil || m.Error.Code != w.code {
				t.Fatalf("id %s: error %+v, want code %d", m.ID, m.Error, w.code)
			}
			continue
		}
		if string(m.Result) != w.result || m.Error != nil {
			t.Fatalf("id %s: result %s error %+v", m.ID, m.Result, m.Error)
		}
	}
}

func TestNilHandlerMethodNotFound(t *testing.T) {
	_, p := newPair(t, nil)
	p.send(map[string]any{"jsonrpc": "2.0", "method": "note"}) // 通知：不回
	p.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "q"})
	m := p.next()
	if m.Error == nil || m.Error.Code != CodeMethodNotFound {
		t.Fatalf("got %+v", m)
	}
}

func TestNotificationOrder(t *testing.T) {
	var mu sync.Mutex
	var got []string
	all := make(chan struct{})
	const n = 300
	h := func(m *Incoming) (any, error) {
		mu.Lock()
		got = append(got, m.Method)
		if len(got) == n {
			close(all)
		}
		mu.Unlock()
		return nil, nil
	}
	_, p := newPair(t, h)
	var want []string
	var buf bytes.Buffer
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("n%d", i)
		msg := map[string]any{"jsonrpc": "2.0", "method": name}
		if i%7 == 0 {
			msg["id"] = i // 夹着请求
		}
		b, _ := json.Marshal(msg)
		writeFrame(&buf, b)
		want = append(want, name)
	}
	go func() {
		// 回复读走，免得写 goroutine 卡住
		for {
			if _, err := p.f.read(); err != nil {
				return
			}
		}
	}()
	p.w.Write(buf.Bytes()) // 一次写进去：读 goroutine 一次读到很多条
	select {
	case <-all:
	case <-time.After(5 * time.Second):
		t.Fatal("没收全")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("顺序不对：%v", got)
	}
}

func TestNotifyNeverBlocks(t *testing.T) {
	c, _ := newPair(t, nil) // 对端从不读
	big := strings.Repeat("x", 64<<10)
	start := time.Now()
	for i := 0; i < 200; i++ {
		if err := c.Notify("big", big); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Notify 阻塞了 %v", d)
	}
}

func TestCloseFailsPending(t *testing.T) {
	c, p := newPair(t, nil)
	done := make(chan error, 1)
	go func() { done <- c.Call(context.Background(), "never", nil, nil) }()
	p.next()
	c.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	if err := c.Notify("after", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Notify after close: %v", err)
	}
	if err := c.Call(context.Background(), "after", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Call after close: %v", err)
	}
	<-c.Done()
	c.Wait()
}

func TestPeerEOF(t *testing.T) {
	cr, pw := io.Pipe()
	pr, cw := io.Pipe()
	defer pr.Close()
	c := NewConn(cr, cw, closeAll{cr, cw}, nil, nil)
	pw.Close()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("对端关了，连接没断")
	}
	if !errors.Is(c.Err(), ErrClosed) {
		t.Fatalf("Err = %v", c.Err())
	}
	c.Wait()
}

// 头前面的杂行（rc 打出来的字、服务器往 stdout 打的日志）跳过，后面的消息照收，连接不断。
func TestJunkLinesThenValid(t *testing.T) {
	cr, pw := io.Pipe()
	pr, cw := io.Pipe()
	got := make(chan string, 1)
	c := NewConn(cr, cw, closeAll{cr, cw}, func(m *Incoming) (any, error) {
		got <- m.Method
		return nil, nil
	}, nil)
	defer func() { c.Close(); pr.Close(); pw.Close(); c.Wait() }()
	go func() {
		io.WriteString(pw, "Welcome to zsh!\r\n[info] indexing...\n")
		io.WriteString(pw, frame(`{"jsonrpc":"2.0","method":"hello"}`))
	}()
	select {
	case m := <-got:
		if m != "hello" {
			t.Fatalf("got %q", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("杂行之后的消息没收到")
	}
	if c.Err() != nil {
		t.Fatalf("连接断了：%v", c.Err())
	}
}

// 坏帧之后流对不齐了：连接断开，错误既是 ErrClosed 也是 *FrameError，等着的请求一起返回（不是一个个超时）。
func TestBadFrameFails(t *testing.T) {
	cases := []struct{ name, in string }{
		{"长度不是数字", "Content-Length: nope\r\n\r\n" + frame(`{"jsonrpc":"2.0","method":"hello"}`)},
		{"缺 Content-Length", "Content-Type: x\r\n\r\n"},
		{"长度对不上", "Content-Length: 5\r\n\r\n" + `{"jsonrpc":"2.0","method":"hello"}`},
		{"超过上限（不等着读完）", "Content-Length: 99999999999\r\n\r\n{}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs []string
			var mu sync.Mutex
			cr, pw := io.Pipe()
			pr, cw := io.Pipe()
			c := NewConn(cr, cw, closeAll{cr, cw}, func(m *Incoming) (any, error) { return nil, nil },
				func(s string) { mu.Lock(); logs = append(logs, s); mu.Unlock() })
			defer func() { c.Close(); pr.Close(); pw.Close(); c.Wait() }()
			go io.Copy(io.Discard, pr)
			errc := make(chan error, 1)
			go func() { errc <- c.Call(context.Background(), "x", nil, nil) }()
			go io.WriteString(pw, tc.in)
			select {
			case <-c.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("坏帧之后连接没断")
			}
			var fe *FrameError
			if err := c.Err(); !errors.Is(err, ErrClosed) || !errors.As(err, &fe) {
				t.Fatalf("Err = %v", err)
			}
			select {
			case err := <-errc:
				if !errors.Is(err, ErrClosed) {
					t.Fatalf("Call = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("等着的请求没返回")
			}
			mu.Lock()
			defer mu.Unlock()
			if len(logs) != 1 || !strings.Contains(logs[0], "坏帧") {
				t.Fatalf("logs = %q", logs)
			}
		})
	}
}

// TestOddFieldTypes：消息是完整的 JSON、只是哪个字段的类型不对时，流没有错位：只丢这一条，连接和别的请求照常；
// error 写得不对的回复是失败，等着它的请求马上拿到错误，不是等到超时。
func TestOddFieldTypes(t *testing.T) {
	got := make(chan string, 8)
	c, p := newPair(t, func(m *Incoming) (any, error) { got <- m.Method + string(m.Params); return nil, nil })
	ask := func() (id json.RawMessage, reply chan error) {
		reply = make(chan error, 1)
		go func() { reply <- c.Call(context.Background(), "x", nil, nil) }()
		return p.next().ID, reply
	}
	result := func(reply chan error) error {
		t.Helper()
		select {
		case err := <-reply:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("请求没返回")
			return nil
		}
	}
	kept, keptReply := ask()
	for _, bad := range []string{
		`{"jsonrpc":"2.0","method":5}`,
		`{"jsonrpc":"2.0","id":` + string(kept) + `,"method":{"a":1}}`, // 服务器的请求，id 碰巧一样：不是回复
		`{"jsonrpc":"2.0","id":1.5,"result":1}`,
		`[]`,
		`7`,
	} {
		p.send(json.RawMessage(bad))
	}
	p.send(json.RawMessage(`{"jsonrpc":"2.0","method":"hello","params":3}`))
	select {
	case m := <-got:
		if m != "hello3" {
			t.Fatalf("got %q", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("后面的消息没收到，连接：%v", c.Err())
	}
	for _, e := range []string{`"boom"`, `{"code":1.5,"message":"boom"}`, `{"code":"E1","message":"boom"}`} {
		id, reply := ask()
		p.send(json.RawMessage(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":` + e + `}`))
		if err := result(reply); err == nil || errors.Is(err, ErrClosed) {
			t.Fatalf("error 是 %s：Call = %v", e, err)
		}
	}
	p.send(json.RawMessage(`{"jsonrpc":"2.0","id":` + string(kept) + `,"result":null}`))
	if err := result(keptReply); err != nil || c.Err() != nil {
		t.Fatalf("Call = %v，连接 %v", err, c.Err())
	}
}

func TestParseID(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
		ok   bool
	}{
		{`0`, 0, true},
		{`-0`, 0, true},
		{`42`, 42, true},
		{` 42 `, 42, true},
		{`-99`, -99, true},
		{`9223372036854775807`, math.MaxInt64, true},
		{`-9223372036854775808`, math.MinInt64, true},
		{`9223372036854775808`, 0, false},
		{`-9223372036854775809`, 0, false},
		{`+5`, 0, false},
		{`01`, 0, false},
		{`-01`, 0, false},
		{`1.5`, 0, false},
		{`null`, 0, false},
		{`""`, 0, false},
		{`"0"`, 0, true},
		{`"42"`, 42, true},
		{`"-42"`, -42, true},
		{`"+5"`, 5, true},
		{`"01"`, 1, true},
		{`"9223372036854775807"`, math.MaxInt64, true},
		{`"-9223372036854775808"`, math.MinInt64, true},
		{`"9223372036854775808"`, 0, false},
		{`"\u0031\u0032"`, 12, true},
		{`"abc"`, 0, false},
		{`{}`, 0, false},
		{``, 0, false},
	}
	for _, tc := range cases {
		got, ok := parseID(json.RawMessage(tc.raw))
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseID(%s) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestOutBytesIncremental(t *testing.T) {
	big := TextOf(strings.Repeat("a", 2<<20))
	bigPlus1 := TextOf(strings.Repeat("a", (2<<20)+1))
	inc := outBytes(outRequest{
		JSONRPC: "2.0",
		Method:  MethodDidChange,
		Params: didChangeWire{
			ContentChanges: []changeWire{{old: big, cur: bigPlus1, enc: UTF16}},
		},
	})
	if inc > 8192 {
		t.Fatalf("增量 didChangeWire 估算过大：%d（不应按全文 2 MB 计）", inc)
	}
	full := outBytes(outRequest{
		JSONRPC: "2.0",
		Method:  MethodDidChange,
		Params: didChangeWire{
			ContentChanges: []changeWire{{old: nil, cur: bigPlus1, enc: UTF16}},
		},
	})
	if full < 2<<20 {
		t.Fatalf("全量 didChangeWire 估算过小：%d", full)
	}
}

// TestFrameHeaderFoldsLonger：含 Unicode 大小写变长字符（如 İ U+0130：2 字节 → 3 字节）的杂行
// 绝不能因 ToLower 偏移错位引发切片越界 panic。
func TestFrameHeaderFoldsLonger(t *testing.T) {
	a := `{"a":1}`
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"单 İ 接头", "İContent-Length: 7\r\n\r\n" + a, []string{a}},
		{"多 İ 接头", "İİİİContent-Length: 7\r\n\r\n" + a, []string{a}},
		{"İ 杂行后正常帧", "İİİ日志行\r\n" + frame(a), []string{a}},
		{"İ 接零长度帧", "İContent-Length: 0\r\n\r\n" + frame(a), []string{"", a}},
		{"İ 后非法长度不越界", "İContent-Length: abc\r\n\r\n" + frame(a), []string{a}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFrameReader(strings.NewReader(tc.in))
			var got []string
			for {
				b, err := f.read()
				if err != nil {
					var fe *FrameError
					if errors.As(err, &fe) {
						continue
					}
					if err == io.EOF {
						break
					}
					t.Fatalf("read: %v", err)
				}
				got = append(got, string(b))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFrameContentLength：拒绝重复/冲突 Content-Length；忽略其他头字段值或前缀里的 Content-Length。
func TestFrameContentLength(t *testing.T) {
	a, b := `{"a":1}`, `{"b":2}`
	cases := []struct {
		name string
		in   string
		want []string
		bad  int
	}{
		{"冲突的重复 Content-Length", "Content-Length: 7\r\nContent-Length: 99\r\n\r\n" + frame(b), []string{b}, 1},
		{"相同的重复 Content-Length", "Content-Length: 7\r\nContent-Length: 7\r\n\r\n" + frame(b), []string{b}, 1},
		{"其他头值含 Content-Length", "Content-Length: 7\r\nX-Note: Content-Length: 99\r\n\r\n" + a, []string{a}, 0},
		{"其他头名含 Content-Length 后缀", "Content-Length: 7\r\nX-Content-Length: 99\r\n\r\n" + a, []string{a}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, bad := readAll(t, strings.NewReader(tc.in), 0)
			if !slices.Equal(got, tc.want) || bad != tc.bad {
				t.Fatalf("got %q bad=%d, want %q bad=%d", got, bad, tc.want, tc.bad)
			}
		})
	}
}

// TestIncomingNullIDIsNotification："id": null 必须视为通知（IsCall() == false），连接不回响应。
func TestIncomingNullIDIsNotification(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, {}, json.RawMessage("null"), json.RawMessage(" null ")} {
		if (&Incoming{Method: "m", ID: raw}).IsCall() {
			t.Fatalf("ID=%q 不应视为请求", raw)
		}
	}
	if !(&Incoming{Method: "m", ID: json.RawMessage("0")}).IsCall() {
		t.Fatal("ID=0 应视为请求")
	}

	gotNote := make(chan bool, 1)
	_, p := newPair(t, func(m *Incoming) (any, error) {
		if m.Method == "nullnote" {
			gotNote <- m.IsCall()
			return "ignored", nil
		}
		return "ok", nil
	})
	p.send(map[string]any{"jsonrpc": "2.0", "id": nil, "method": "nullnote"})
	p.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "realcall"})

	select {
	case isCall := <-gotNote:
		if isCall {
			t.Fatal("id:null 到达 handler 时 IsCall() 仍为 true")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("未收到 nullnote")
	}
	// 对端收到的第一条回复必须是 realcall（id=1），不能给 nullnote 回响应
	rep := p.next()
	if string(rep.ID) != "1" {
		t.Fatalf("收到了意外回复：%+v", rep)
	}
}

// TestConnQueueBounds：收发队列超过上限时自动断连，防止失控服务器或卡死写端撑爆内存。
func TestConnQueueBounds(t *testing.T) {
	t.Run("出队字节上限", func(t *testing.T) {
		oldBytes := maxOutQueueBytes
		maxOutQueueBytes = 8 << 10
		t.Cleanup(func() { maxOutQueueBytes = oldBytes })

		c, _ := newPair(t, nil) // 对端不读
		chunk := json.RawMessage(`"` + strings.Repeat("a", 4<<10) + `"`)
		var lastErr error
		for range 10 {
			if err := c.Notify("flood", chunk); err != nil {
				lastErr = err
				break
			}
		}
		if !errors.Is(lastErr, ErrClosed) {
			t.Fatalf("出队超限未断连：err=%v", lastErr)
		}
		select {
		case <-c.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("Conn.Done 未关闭")
		}
	})

	t.Run("入队条数上限", func(t *testing.T) {
		oldMsgs := maxInQueueMsgs
		maxInQueueMsgs = 4
		t.Cleanup(func() { maxInQueueMsgs = oldMsgs })

		block := make(chan struct{})
		entered := make(chan struct{}, 1)
		var once sync.Once
		cr, pw := io.Pipe()
		pr, cw := io.Pipe()
		c := NewConn(cr, cw, closeAll{cr, cw}, func(m *Incoming) (any, error) {
			once.Do(func() { close(entered) })
			<-block
			return nil, nil
		}, nil)
		defer func() {
			close(block)
			c.Close()
			pr.Close()
			pw.Close()
			c.Wait()
		}()
		go io.Copy(io.Discard, pr)

		msg := frame(`{"jsonrpc":"2.0","method":"spam"}`)
		if _, err := io.WriteString(pw, msg); err != nil {
			t.Fatalf("写入首条消息失败：%v", err)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("handler 未进入")
		}
		// 确认 handler 已阻塞后再连续灌入超额消息，避免调度竞争导致 readLoop 在首条分发前就先触发上限
		go func() {
			for range 20 {
				if _, err := io.WriteString(pw, msg); err != nil {
					return
				}
			}
		}()
		select {
		case <-c.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("入队超限后连接未断开")
		}
		if !errors.Is(c.Err(), ErrClosed) {
			t.Fatalf("Err = %v", c.Err())
		}
	})
}

// FuzzFrameReader：任意字节流喂给 frameReader 都不应 panic 或无限循环。
func FuzzFrameReader(f *testing.F) {
	f.Add([]byte("Content-Length: 7\r\n\r\n{\"a\":1}"))
	f.Add([]byte("İContent-Length: 7\r\n\r\n{\"a\":1}"))
	f.Add([]byte("Content-Length: 7\r\nContent-Length: 8\r\n\r\n{\"a\":1}"))
	f.Add([]byte("Content-Length: -1\r\n\r\n"))
	f.Add([]byte("Content-Length: 9999999999\r\n\r\n"))
	f.Add([]byte("Content-Type: x\r\n\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		r := newFrameReader(bytes.NewReader(data))
		r.max = 4096
		for range 128 {
			_, err := r.read()
			if err != nil {
				var fe *FrameError
				if errors.As(err, &fe) {
					continue
				}
				return
			}
		}
	})
}
