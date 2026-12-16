package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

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

func (p *slowSpawnProc) Stdin() io.WriteCloser { return p.inPipeW }

func (p *slowSpawnProc) Stdout() io.ReadCloser { return p.outR }

func (p *slowSpawnProc) Pid() int { return 999999 }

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

func newSlowSpawnProc() *slowSpawnProc {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	return &slowSpawnProc{inR: inR, inPipeW: inW, outR: outR, outW: outW, waitDone: make(chan struct{})}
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
