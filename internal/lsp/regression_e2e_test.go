package lsp_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
)

// TestBeginAtMonotonicVersion：滞后的后台请求拿着旧版本快照（d.Version < h.version）调用请求，
// 必须直接返回 ErrEditVersion，既不把旧坐标发给服务器，也不把服务器文档版本往回覆盖成旧文本。
func TestBeginAtMonotonicVersion(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	p := filepath.Join(r1, "main.go")
	uri := lsp.FileURI(p)

	s.Open(doc("w", "h", p, r1, 1, "package p\nfunc V1() {}\n"))
	e.state(s, lsp.Ready)
	v3 := doc("w", "h", p, r1, 3, "package p\nfunc V3() {}\nvar _ = V3\n")
	s.Change(v3)

	// 用过时的版本 2 调 Hover：直接返回 ErrEditVersion，且不得覆盖服务器里的版本 3
	stale := doc("w", "h", p, r1, 2, "package p\nfunc V2() {}\n")
	if _, err := s.Hover(context.Background(), stale, 15); !errors.Is(err, lsp.ErrEditVersion) {
		t.Fatalf("旧版本请求 err=%v，要 ErrEditVersion", err)
	}
	// 用最新版本 3 触发同步后，服务器文本必须是 V3 而非 V2
	if _, err := s.Hover(context.Background(), v3, 15); err != nil {
		t.Fatal(err)
	}
	got, _, _ := e.nth(1).Text(uri)
	if !strings.Contains(got, "func V3()") || strings.Contains(got, "func V2()") {
		t.Fatalf("服务器文本被旧快照倒退覆盖：%q", got)
	}
}

// TestIdleDoesNotKillInFlightWorkspaceSymbols：没有打开文档但有在途 WorkspaceSymbols 请求时，
// 空闲计时不能把会话杀掉；请求结束后再按空闲时长关闭。
func TestIdleDoesNotKillInFlightWorkspaceSymbols(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock), func(o *lsp.Options) { o.Idle = 5 * time.Second })
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)

	f := e.nth(1)
	f.SetSlow(lsp.MethodWorkspaceSymbol, 200*time.Millisecond)
	errc := make(chan error, 1)
	go func() {
		_, err := s.WorkspaceSymbols(context.Background(), "Foo")
		errc <- err
	}()
	waitFor(t, "workspace/symbol 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodWorkspaceSymbol)) == 1 })
	// 请求在途时把假时钟拨过 Idle：绝不能杀会话
	clock.Advance(10 * time.Second)
	if err := <-errc; err != nil {
		t.Fatalf("在途 WorkspaceSymbols 被空闲关闭打断：%v", err)
	}
	if s.State() != lsp.Ready {
		t.Fatalf("请求刚完状态成了 %v", s.State())
	}
	// 请求结束后再空闲满 Idle，正常关闭
	clock.Advance(5 * time.Second)
	waitFor(t, "空闲关闭", 2*time.Second, func() bool { return s.State() == lsp.Idle })
}

// TestStopDuringLoginEnvAbortsWithoutSpawn：在 LoginEnv 阻塞期间 Stop / SetSpecs 必须立即取消其 ctx，
// 且绝不能在停用后继续 Spawn 进程。
func TestStopDuringLoginEnvAbortsWithoutSpawn(t *testing.T) {
	inEnv := make(chan struct{})
	envCanceled := make(chan struct{})
	var spawned atomic.Int32
	fakeSpawner := lsptest.NewSpawner(lsptest.Config{})
	counting := spawnerFunc(func(cmd lsp.Command) (lsp.Process, error) {
		spawned.Add(1)
		return fakeSpawner.Spawn(cmd)
	})
	m := lsp.NewManager(lsp.Options{
		Spawner: counting,
		Env: func(ctx context.Context) ([]string, error) {
			close(inEnv)
			<-ctx.Done()
			close(envCanceled)
			return nil, ctx.Err()
		},
		InitTimeout: 30 * time.Second,
	})
	t.Cleanup(func() { m.StopAll(time.Second) })
	r1, _, _ := roots(t)
	s := m.Ensure("w", lsptest.Spec(fakeName, true), r1)

	select {
	case <-inEnv:
	case <-time.After(2 * time.Second):
		t.Fatal("未进入 Env")
	}
	m.Stop(fakeName)
	select {
	case <-envCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop 没有取消进行中的 LoginEnv ctx")
	}
	time.Sleep(30 * time.Millisecond)
	if n := spawned.Load(); n != 0 {
		t.Fatalf("已停止的服务器仍被 Spawn 了 %d 次", n)
	}
	if s.State() != lsp.Stopped {
		t.Fatalf("状态 = %v，要 Stopped", s.State())
	}
}

type spawnerFunc func(cmd lsp.Command) (lsp.Process, error)

func (f spawnerFunc) Spawn(cmd lsp.Command) (lsp.Process, error) { return f(cmd) }

// TestShutdownWhileStartingSkipsGraceWait：initialize 尚未完成时停掉服务器，应立即 kill 而不白等 90% 超时。
func TestShutdownWhileStartingSkipsGraceWait(t *testing.T) {
	e := setup(t, lsptest.Config{Slow: map[string]time.Duration{lsp.MethodInitialize: 10 * time.Second}})
	r1, _, _ := roots(t)
	_ = e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	waitFor(t, "fake 进程起来", 2*time.Second, func() bool { return len(e.sp.Servers()) == 1 })

	start := time.Now()
	e.m.StopAll(2 * time.Second)
	if el := time.Since(start); el > 600*time.Millisecond {
		t.Fatalf("未就绪时 StopAll 白等了 %v（超时 2s）", el)
	}
}

// TestHasWatchersAndServerPids：轻量接口 HasWatchers / HasWatchersFor / ServerPids 准确反映在跑进程和文件监视状态。
func TestHasWatchersAndServerPids(t *testing.T) {
	e := setup(t, lsptest.Config{Watch: []any{"**/*.go"}})
	r1, r2, _ := roots(t)
	if e.m.HasWatchers() || e.m.HasWatchersFor(r1) || e.m.HasWatchersFor("") || len(e.m.ServerPids()) != 0 {
		t.Fatalf("初始应无监视、无进程：%v %v %v", e.m.HasWatchers(), e.m.HasWatchersFor(r1), e.m.ServerPids())
	}
	spec := lsptest.Spec(fakeName, true)
	s := e.m.Ensure("w", spec, r1)
	e.state(s, lsp.Ready)
	pids := e.m.ServerPids()
	if len(pids) != 1 || pids[0].Name != fakeName || pids[0].Pid <= 0 {
		t.Fatalf("ServerPids = %+v", pids)
	}
	waitFor(t, "HasWatchers 为 true", 2*time.Second, e.m.HasWatchers)
	if !e.m.HasWatchersFor(r1) || e.m.HasWatchersFor(r2) || e.m.HasWatchersFor("") {
		t.Fatalf("HasWatchersFor 状态不对：r1=%v r2=%v empty=%v", e.m.HasWatchersFor(r1), e.m.HasWatchersFor(r2), e.m.HasWatchersFor(""))
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if !e.m.HasWatchersFor(r1) {
			t.Fatal("HasWatchersFor(r1) 应为 true")
		}
	}); allocs != 0 {
		t.Fatalf("HasWatchersFor 应零分配，实际 %.1f", allocs)
	}
	// 加入 r2 后 HasWatchersFor(r2) 变为 true
	e.m.Ensure("w", spec, r2)
	waitFor(t, "HasWatchersFor(r2) 为 true", 2*time.Second, func() bool { return e.m.HasWatchersFor(r2) })

	f := e.nth(1)
	if err := f.Unregister("fake-watch"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "HasWatchers 为 false", 2*time.Second, func() bool { return !e.m.HasWatchers() })
	if e.m.HasWatchersFor(r1) || e.m.HasWatchersFor(r2) {
		t.Fatalf("注销后 HasWatchersFor 应为 false：r1=%v r2=%v", e.m.HasWatchersFor(r1), e.m.HasWatchersFor(r2))
	}
	e.m.StopAll(time.Second)
	if len(e.m.ServerPids()) != 0 {
		t.Fatalf("StopAll 后 ServerPids = %+v", e.m.ServerPids())
	}
	// SetSpecs 拒绝未知 spec 时原子 State() 必须准确返回 Stopped
	e.m.SetSpecs(nil)
	sUnknown := e.m.Ensure("w", spec, r1)
	if sUnknown.State() != lsp.Stopped {
		t.Fatalf("未知 spec 的 Server.State() = %v，要 Stopped", sUnknown.State())
	}
}

// TestExecuteCommandConcurrentWindowsTokens：两个窗口并发向共享服务器执行命令时，令牌队列互不覆盖，
// 各自收到属于自己文件的 workspace/applyEdit；未触发 applyEdit 的命令结束后令牌及时清理。
func TestExecuteCommandConcurrentWindowsTokens(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, r2, _ := roots(t)
	spec := lsptest.Spec(fakeName, true)
	spec.EditCommands = []string{lsptest.CmdApplyEdit, lsptest.CmdRun}
	s := e.m.Ensure("w1", spec, r1)
	_ = e.m.Ensure("w2", spec, r2)

	rec1 := newEdits()
	rec2 := newEdits()
	e.m.Subscribe("w1", rec1.sub())
	e.m.Subscribe("w2", rec2.sub())

	d1 := doc("w1", "b1", filepath.Join(r1, "a.go"), r1, 1, "package p\nvar alpha = 1\n")
	d2 := doc("w2", "b2", filepath.Join(r2, "b.go"), r2, 1, "package p\nvar beta = 2\n")
	s.Open(d1)
	s.Open(d2)
	e.state(s, lsp.Ready)
	f := e.nth(1)

	as1, err := s.CodeActions(context.Background(), d1, 16, 16, lsp.CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	as2, err := s.CodeActions(context.Background(), d2, 16, 16, lsp.CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	act1 := action(t, as1, lsptest.TitleExtract)
	act2 := action(t, as2, lsptest.TitleExtract)
	run1 := action(t, as1, lsptest.TitleRunTool)

	// 略微放慢 executeCommand，确保两个窗口的令牌在第一个 applyEdit 到达前同时存在于队列中
	f.SetSlow(lsp.MethodExecuteCommand, 80*time.Millisecond)
	err1 := make(chan error, 1)
	err2 := make(chan error, 1)
	go func() { err1 <- s.ExecuteCommand(context.Background(), act1) }()
	go func() { err2 <- s.ExecuteCommand(context.Background(), act2) }()

	got1, got2 := 0, 0
	for range 2 {
		select {
		case req := <-rec1.ch:
			got1++
			if len(req.Edit.Files) != 1 || req.Edit.Files[0].Path != d1.Path {
				t.Fatalf("w1 收到错误文件的编辑：%+v", req.Edit.Files)
			}
			req.Reply(true, "")
		case req := <-rec2.ch:
			got2++
			if len(req.Edit.Files) != 1 || req.Edit.Files[0].Path != d2.Path {
				t.Fatalf("w2 收到错误文件的编辑：%+v", req.Edit.Files)
			}
			req.Reply(true, "")
		case <-time.After(5 * time.Second):
			t.Fatalf("等待并发 applyEdit 超时：got1=%d got2=%d", got1, got2)
		}
	}
	if got1 != 1 || got2 != 1 {
		t.Fatalf("got1=%d got2=%d，要各 1 次", got1, got2)
	}
	if err := <-err1; err != nil {
		t.Fatalf("w1 ExecuteCommand: %v", err)
	}
	if err := <-err2; err != nil {
		t.Fatalf("w2 ExecuteCommand: %v", err)
	}

	// 不发 applyEdit 的命令执行完后，其令牌经派发屏障清理，随后的主动 applyEdit 必须被拒绝
	f.SetSlow(lsp.MethodExecuteCommand, 0)
	if err := s.ExecuteCommand(context.Background(), run1); err != nil {
		t.Fatalf("run1 ExecuteCommand: %v", err)
	}
	// 等派发屏障执行后，服务器主动发 applyEdit 应被拒绝
	waitFor(t, "未使用令牌已清理", 2*time.Second, func() bool {
		res, err := f.ApplyEdit("after-run", map[string]any{"changes": map[string]any{string(lsp.FileURI(d1.Path)): []any{}}}, time.Second)
		return err == nil && !res.Applied
	})
}

// TestSetSpecsMarksGone：SetSpecs 移除某规格后，旧 Server 标为 gone 且停止，新 Ensure 不会复活它。
func TestSetSpecsMarksGone(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	spec := lsptest.Spec(fakeName, true)
	e.m.SetSpecs([]lsp.Spec{spec})
	s := e.m.Ensure("w", spec, r1)
	e.state(s, lsp.Ready)

	e.m.SetSpecs(nil)
	waitFor(t, "旧服务器停止", 2*time.Second, func() bool { return s.State() == lsp.Stopped })
	if len(e.m.Status()) != 0 {
		t.Fatalf("SetSpecs(nil) 后 Status 应为空：%+v", e.m.Status())
	}
	// 不在集合里的 Ensure 返回未登记的 Stopped Server
	s2 := e.m.Ensure("w", spec, r1)
	if s2.State() != lsp.Stopped || len(e.m.Status()) != 0 {
		t.Fatalf("不在集合中的 Ensure 复活了服务器：state=%v status=%+v", s2.State(), e.m.Status())
	}
}
