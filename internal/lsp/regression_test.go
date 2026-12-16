package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestFrameReaderUnicodeToLowerNoPanic：含 Unicode 大小写变长字符（如 İ U+0130：2 字节 → 3 字节）的杂行
// 绝不能因 ToLower 偏移错位引发切片越界 panic。
func TestFrameReaderUnicodeToLowerNoPanic(t *testing.T) {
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

// TestFrameReaderHeaderPositionAndDuplicate：拒绝重复/冲突 Content-Length；忽略其他头字段值或前缀里的 Content-Length。
func TestFrameReaderHeaderPositionAndDuplicate(t *testing.T) {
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

// TestEditsOnLineEqualsCountWithNonZeroChar：Line == LineCount() 仅允许 Character == 0（文件末尾），Character > 0 报错。
func TestEditsOnLineEqualsCountWithNonZeroChar(t *testing.T) {
	txt := TextOf("a\nb") // LineCount() == 2
	okEdits, err := editsOn(txt, []TextEdit{{Range: Range{Start: Position{Line: 2, Character: 0}, End: Position{Line: 2, Character: 0}}, NewText: "\nc"}}, UTF8)
	if err != nil || len(okEdits) != 1 || okEdits[0].Start != txt.Len() {
		t.Fatalf("Line==n,Char==0 应允许：%+v %v", okEdits, err)
	}
	if _, err := editsOn(txt, []TextEdit{{Range: Range{Start: Position{Line: 2, Character: 1}, End: Position{Line: 2, Character: 1}}, NewText: "x"}}, UTF8); err == nil {
		t.Fatal("Line==n,Char>0 应报错")
	}
	if _, err := editsOn(txt, []TextEdit{{Range: Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 2, Character: 2}}, NewText: "x"}}, UTF8); err == nil {
		t.Fatal("End Line==n,Char>0 应报错")
	}
}

// TestLabelOffsetMidSurrogate：签名参数用标签里的 UTF-16 偏移标出时，落在代理对中间的退回到该字符开头，与 ToOff 一致。
func TestLabelOffsetMidSurrogate(t *testing.T) {
	s := "😀x"
	txt := TextOf(s)
	for ch := 0; ch <= 4; ch++ {
		got, _ := column(s, ch, UTF16)
		want := ToOff(txt, Position{Line: 0, Character: ch}, UTF16)
		if got != want {
			t.Errorf("ch=%d: column=%d, ToOff=%d", ch, got, want)
		}
	}
	if got, _ := column(s, 1, UTF16); got != 0 {
		t.Fatalf("代理对中间 ch=1 应退回 0，得 %d", got)
	}
}

// TestEnvEndMarkerKeyFilterCapAndShortErrorTTL：结束标记截断 EXIT trap 噪声、过滤控制字符/Tab 键、限制 stdout 缓冲、超时不负缓存 10 分钟。
func TestEnvEndMarkerKeyFilterCapAndShortErrorTTL(t *testing.T) {
	// 1. 结束标记截断 EXIT trap 输出 + 过滤控制字符键
	raw := []byte("banner\n" + envMarker +
		"GOOD=1\x00BAD\tKEY=2\x00CTRL\x01=3\x00DEL\x7f=4\x00OK_2=v\x00" +
		envEndMarker + "TRAP_POLLUTED=999\x00bye\n")
	env, err := ParseEnv(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(env, []string{"GOOD=1", "OK_2=v"}) {
		t.Fatalf("ParseEnv = %q", env)
	}

	// 2. cappedBuffer 上限截断且不报错
	cb := &cappedBuffer{max: 16}
	n, err := cb.Write(bytes.Repeat([]byte("x"), 100))
	if err != nil || n != 100 || cb.buf.Len() != 16 {
		t.Fatalf("cappedBuffer n=%d err=%v len=%d", n, err, cb.buf.Len())
	}

	// 3. 超时失败使用短退避 EnvErrorTTL（而非 10 分钟 EnvTTL）
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	fail := true
	le := &LoginEnv{
		Shell: "/bin/fakesh",
		Now:   func() time.Time { return now },
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			if fail {
				return nil, context.DeadlineExceeded
			}
			return []byte(envMarker + "PATH=/recovered\x00" + envEndMarker), nil
		},
	}
	if _, err := le.Get(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("第一次应超时：%v", err)
	}
	// 短退避期内复用缓存，避免惊群
	now = now.Add(EnvErrorTTL - time.Second)
	if _, err := le.Get(context.Background()); err == nil || calls != 1 {
		t.Fatalf("退避期内不应重跑：calls=%d err=%v", calls, err)
	}
	// 超过 EnvErrorTTL（远小于 10 分钟 EnvTTL）即恢复重试
	fail = false
	now = now.Add(2 * time.Second)
	got, err := le.Get(context.Background())
	if err != nil || Getenv(got, "PATH") != "/recovered" || calls != 2 {
		t.Fatalf("短退避过期后未重试恢复：calls=%d env=%q err=%v", calls, got, err)
	}
}

// TestDecodeCompletionItemDefaultsDirect：itemDefaults.editRange 不经 JSON 往返也正确产出范围与文本。
func TestDecodeCompletionItemDefaultsDirect(t *testing.T) {
	txt := TextOf("foo.ba\n")
	raw := json.RawMessage(`{
		"isIncomplete": false,
		"itemDefaults": {
			"editRange": {"insert":{"start":{"line":0,"character":4},"end":{"line":0,"character":6}},"replace":{"start":{"line":0,"character":4},"end":{"line":0,"character":6}}},
			"insertTextFormat": 2
		},
		"items": [
			{"label": "bar", "textEditText": "bar($1)"},
			{"label": "baz", "insertText": "baz()"},
			{"label": "qux"}
		]
	}`)
	_, items, err := decodeCompletion(raw, txt, UTF8)
	if err != nil || len(items) != 3 {
		t.Fatalf("decodeCompletion: %+v %v", items, err)
	}
	wants := []struct {
		text            string
		start, end, rep int
	}{
		{"bar($1)", 4, 6, 6},
		{"baz()", 4, 6, 6},
		{"qux", 4, 6, 6},
	}
	for i, w := range wants {
		it := items[i]
		if it.InsertText != w.text || it.Start != w.start || it.End != w.end || it.ReplaceEnd != w.rep || !it.Snippet {
			t.Errorf("item[%d] = %+v, want %+v", i, it, w)
		}
	}
}

// FuzzLSPFrameReader：任意字节流喂给 frameReader 都不应 panic 或无限循环。
func FuzzLSPFrameReader(f *testing.F) {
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

// TestOnDiagnosticsCanonicalURI：服务器发来含小写百分号编码（如 %5b / %5d）的 file URI 时，
// onDiagnostics 必须先按 FileURI(path) 规范化再查 s.docs、填 ev.URI 和写 ss.published。
func TestOnDiagnosticsCanonicalURI(t *testing.T) {
	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return nil, nil }})
	gotCh := make(chan Diagnostics, 4)
	m.Subscribe("w1", Sub{Diagnostics: func(d Diagnostics) { gotCh <- d }})

	spec := Spec{Name: "test-lsp", Folders: true}
	s := newServer(m, "k", spec)
	root := t.TempDir()
	docPath := filepath.Join(root, "[id].ts")
	canonURI := FileURI(docPath)
	if !strings.Contains(string(canonURI), "%5B") || !strings.Contains(string(canonURI), "%5D") {
		t.Fatalf("期望规范 URI 含大写 %%5B/%%5D，得 %q", canonURI)
	}
	lowerURI := DocumentURI(strings.ReplaceAll(strings.ReplaceAll(string(canonURI), "%5B", "%5b"), "%5D", "%5d"))
	if lowerURI == canonURI {
		t.Fatal("lowerURI 与 canonURI 相同")
	}

	txt := TextOf("const x = 1\n")
	ss := &session{
		ready:     true,
		enc:       UTF16,
		exited:    make(chan struct{}),
		published: map[DocumentURI]bool{},
	}
	s.mu.Lock()
	s.sess = ss
	s.docs[canonURI] = &docState{
		uri:     canonURI,
		path:    docPath,
		langID:  "typescript",
		holders: map[any]*holding{"h1": {owner: "w1", root: root, version: 7, text: txt}},
		want:    "h1",
		sender:  "h1",
		opened:  true,
		sent:    []sentSnap{{wire: 1, holder: "h1", version: 7, text: txt}},
	}
	s.mu.Unlock()

	rawDiagJSON := json.RawMessage(`{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},"message":"boom"}`)
	var diag Diagnostic
	if err := json.Unmarshal(rawDiagJSON, &diag); err != nil {
		t.Fatal(err)
	}
	s.onDiagnostics(ss, PublishDiagnosticsParams{URI: lowerURI, Diagnostics: []Diagnostic{diag}}, []json.RawMessage{rawDiagJSON})

	select {
	case ev := <-gotCh:
		if ev.URI != canonURI || ev.Path != docPath {
			t.Fatalf("ev.URI=%q ev.Path=%q，要 %q %q", ev.URI, ev.Path, canonURI, docPath)
		}
		if ev.Holder != "h1" || ev.Version != 7 || ev.Text != txt || len(ev.Items) != 1 {
			t.Fatalf("未匹配已登记文档：%+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到诊断事件")
	}

	s.mu.Lock()
	ds := s.docs[canonURI]
	nDiags := len(ds.diags)
	pubCanon, pubLower := ss.published[canonURI], ss.published[lowerURI]
	s.clearDiagsLocked(ss)
	s.mu.Unlock()

	if nDiags != 1 {
		t.Fatalf("ds.diags 长度 = %d，要 1", nDiags)
	}
	if !pubCanon || pubLower {
		t.Fatalf("published 应仅含规范 URI：canon=%v lower=%v", pubCanon, pubLower)
	}
	select {
	case ev := <-gotCh:
		if ev.URI != canonURI || len(ev.Items) != 0 {
			t.Fatalf("清理事件不对：%+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到清理诊断事件")
	}
}

type slowSpawnProc struct {
	inR       *io.PipeReader
	inPipeW   *io.PipeWriter
	outR      *io.PipeReader
	outW      *io.PipeWriter
	killed    atomic.Bool
	waited    atomic.Bool
	waitDone  chan struct{}
	closeOnce sync.Once
}

func newSlowSpawnProc() *slowSpawnProc {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	return &slowSpawnProc{inR: inR, inPipeW: inW, outR: outR, outW: outW, waitDone: make(chan struct{})}
}

func (p *slowSpawnProc) Stdin() io.WriteCloser { return p.inPipeW }
func (p *slowSpawnProc) Stdout() io.ReadCloser { return p.outR }
func (p *slowSpawnProc) Pid() int              { return 999999 }
func (p *slowSpawnProc) Kill() error {
	p.killed.Store(true)
	p.closeOnce.Do(func() {
		p.inR.Close()
		p.inPipeW.Close()
		p.outR.Close()
		p.outW.Close()
		close(p.waitDone)
	})
	return nil
}
func (p *slowSpawnProc) Wait() error {
	<-p.waitDone
	p.waited.Store(true)
	return nil
}

type funcSpawner func(Command) (Process, error)

func (f funcSpawner) Spawn(cmd Command) (Process, error) { return f(cmd) }

// TestShutdownWaitsDuringSlowSpawn：在 Spawner.Spawn 尚未返回（ss.proc == nil）期间调用 StopAll，
// shutdown 必须等待 ss.exited（最多 timeout），确保新进程清理完才返回，且超时时不会永久卡死。
func TestShutdownWaitsDuringSlowSpawn(t *testing.T) {
	t.Run("waits until spawn cleans up", func(t *testing.T) {
		inSpawn := make(chan struct{})
		release := make(chan struct{})
		proc := newSlowSpawnProc()

		m := NewManager(Options{
			Spawner: funcSpawner(func(Command) (Process, error) {
				close(inSpawn)
				<-release
				return proc, nil
			}),
			Env:         func(context.Context) ([]string, error) { return os.Environ(), nil },
			InitTimeout: 10 * time.Second,
		})
		root := t.TempDir()
		_ = m.Ensure("w", Spec{Name: "slow-spawn", Cmd: []string{"/bin/sh"}, Folders: true}, root)

		select {
		case <-inSpawn:
		case <-time.After(2 * time.Second):
			t.Fatal("未进入 Spawner.Spawn")
		}

		stopDone := make(chan struct{})
		go func() {
			defer close(stopDone)
			m.StopAll(2 * time.Second)
		}()

		// Spawn 还未返回前，StopAll 必须继续等，不能因 proc == nil 提前返回
		select {
		case <-stopDone:
			t.Fatal("proc == nil 时 shutdown 未等待 ss.exited 就提前返回")
		case <-time.After(80 * time.Millisecond):
		}

		close(release)
		select {
		case <-stopDone:
		case <-time.After(2 * time.Second):
			t.Fatal("放行 Spawn 后 StopAll 未返回")
		}
		if !proc.killed.Load() || !proc.waited.Load() {
			t.Fatalf("StopAll 返回时进程尚未清理完毕：killed=%v waited=%v", proc.killed.Load(), proc.waited.Load())
		}
	})

	t.Run("bounded by timeout", func(t *testing.T) {
		inSpawn := make(chan struct{})
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		m := NewManager(Options{
			Spawner: funcSpawner(func(Command) (Process, error) {
				close(inSpawn)
				<-release
				return nil, errors.New("aborted")
			}),
			Env:         func(context.Context) ([]string, error) { return os.Environ(), nil },
			InitTimeout: 10 * time.Second,
		})
		_ = m.Ensure("w", Spec{Name: "stuck-spawn", Cmd: []string{"/bin/sh"}, Folders: true}, t.TempDir())

		select {
		case <-inSpawn:
		case <-time.After(2 * time.Second):
			t.Fatal("未进入 Spawner.Spawn")
		}

		start := time.Now()
		m.StopAll(100 * time.Millisecond)
		if el := time.Since(start); el < 80*time.Millisecond || el > time.Second {
			t.Fatalf("StopAll 耗时 %v（期望约 100ms 超时退出）", el)
		}
	})
}

// TestExecProcKillsGrandchildOnWrapperExit：包装进程退出时（不论孙进程是否关闭了 stdio），
// execProc 回收主进程后必须清理同进程组内残留的孙进程，不能因 p.done 关闭把清理跳过。
func TestExecProcKillsGrandchildOnWrapperExit(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{"孙进程关闭 stdio", `sleep 30 </dev/null >/dev/null 2>&1 & echo $!; exit 1`},
		{"孙进程继承 stderr", `sleep 30 </dev/null >/dev/null & echo $!; exit 1`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ring Ring
			p, err := (ExecSpawner{}).Spawn(Command{
				Path:   "/bin/sh",
				Args:   []string{"-c", tc.script},
				Env:    os.Environ(),
				Dir:    t.TempDir(),
				Stderr: &ring,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Stdin().Close()
			defer p.Stdout().Close()

			line, err := bufio.NewReader(p.Stdout()).ReadString('\n')
			if err != nil {
				t.Fatalf("读孙进程 PID 失败：%v", err)
			}
			childPid, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil || childPid <= 0 {
				t.Fatalf("无效孙进程 PID：%q %v", line, err)
			}
			t.Cleanup(func() { _ = syscall.Kill(childPid, syscall.SIGKILL) })

			_ = p.Wait()
			// 再调一次 Kill() 确认幂等安全
			if err := p.Kill(); err != nil {
				t.Fatalf("退出后再调 Kill 报错：%v", err)
			}

			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if errors.Is(syscall.Kill(childPid, 0), syscall.ESRCH) {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("包装进程退出后孙进程 %d 仍存活（进程组未清理）", childPid)
		})
	}
}

// TestCallRawRejectsStaleVersion：滞后的请求带着旧版本号（d.Version < h.version）进来时，
// callRaw 必须直接返回 ErrEditVersion，不得把旧快照坐标发给已同步较新文本的服务器（防止改名改错符号）。
func TestCallRawRejectsStaleVersion(t *testing.T) {
	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return nil, nil }})
	s := newServer(m, "k", Spec{Name: "test-lsp", Folders: true})
	root := t.TempDir()
	docPath := filepath.Join(root, "a.go")
	uri := FileURI(docPath)

	conn, _ := newPair(t, nil)
	v3 := TextOf("package p\nfunc NewSym() {}\n")
	ss := &session{
		ready: true,
		enc:   UTF16,
		caps: ServerCapabilities{
			RenameProvider: true,
			HoverProvider:  true,
		},
		conn:      conn,
		exited:    make(chan struct{}),
		published: map[DocumentURI]bool{},
	}
	s.mu.Lock()
	s.sess = ss
	s.docs[uri] = &docState{
		uri:     uri,
		path:    docPath,
		langID:  "go",
		holders: map[any]*holding{"h1": {owner: "w1", root: root, version: 3, text: v3}},
		want:    "h1",
		sender:  "h1",
		opened:  true,
		sent:    []sentSnap{{wire: 1, holder: "h1", version: 3, text: v3}},
	}
	s.mu.Unlock()

	staleDoc := Doc{
		Owner:   "w1",
		Holder:  "h1",
		Path:    docPath,
		Root:    root,
		Version: 2,
		Text:    TextOf("package p\nfunc OldSym() {}\n"),
	}
	if _, err := s.Rename(context.Background(), staleDoc, 15, "Renamed"); !errors.Is(err, ErrEditVersion) {
		t.Fatalf("旧版本 Rename err=%v，要 ErrEditVersion", err)
	}
	if _, err := s.Hover(context.Background(), staleDoc, 15); !errors.Is(err, ErrEditVersion) {
		t.Fatalf("旧版本 Hover err=%v，要 ErrEditVersion", err)
	}
	s.mu.Lock()
	h := s.docs[uri].holders["h1"]
	gotVer, gotText, inFlight := h.version, h.text, ss.inFlight
	s.mu.Unlock()
	if gotVer != 3 || gotText != v3 || inFlight != 0 {
		t.Fatalf("旧版本请求污染了状态：ver=%d inFlight=%d", gotVer, inFlight)
	}
}
