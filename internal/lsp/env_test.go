package lsp

import (
	"bytes"

	"github.com/lemoeade/grove/internal/langserver"

	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseEnv(t *testing.T) {
	out := []byte("Welcome!\nPATH=/junk/from/rc\n" + envMarker + "PATH=/opt/homebrew/bin:/usr/bin\x00HOME=/Users/x\x00MULTI=a\nb\x00=bad\x00noequals\x00")
	env, err := ParseEnv(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PATH=/opt/homebrew/bin:/usr/bin", "HOME=/Users/x", "MULTI=a\nb"}
	if !slices.Equal(env, want) {
		t.Fatalf("got %q, want %q", env, want)
	}
	// rc 里也打了一次标记：用最后一个
	env, err = ParseEnv([]byte(envMarker + "A=1\x00" + envMarker + "B=2\x00"))
	if err != nil || !slices.Equal(env, []string{"B=2"}) {
		t.Fatalf("got %q %v", env, err)
	}
	if _, err := ParseEnv([]byte("PATH=/usr/bin\x00")); !errors.Is(err, ErrNoMarker) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoginEnv(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	var gotArgs []string
	output := []byte("rc noise\n" + envMarker + "PATH=/fake/bin\x00SHELL=/bin/fish\x00")
	var runErr error
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := &LoginEnv{
		Shell: "/bin/fakesh",
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			gotArgs = append([]string{name}, args...)
			return output, runErr
		},
		Now: func() time.Time { return now },
	}
	ctx := context.Background()
	env, err := e.Get(ctx)
	if err != nil || Getenv(env, "PATH") != "/fake/bin" {
		t.Fatalf("got %q %v", env, err)
	}
	if !slices.Equal(gotArgs, []string{"/bin/fakesh", "-lc", envScript}) {
		t.Fatalf("args %q", gotArgs)
	}
	now = now.Add(EnvTTL - time.Second)
	e.Get(ctx)
	if calls != 1 {
		t.Fatalf("缓存没用上：%d 次", calls)
	}
	now = now.Add(2 * time.Second)
	e.Get(ctx)
	if calls != 2 {
		t.Fatalf("过期后没重跑：%d 次", calls)
	}
	e.Reset()
	e.Get(ctx)
	if calls != 3 {
		t.Fatalf("Reset 后没重跑：%d 次", calls)
	}

	// rc 末尾报错（退出码非 0），但标记后面的环境完整：算成功
	e.Reset()
	runErr = errors.New("exit status 1")
	if env, err := e.Get(ctx); err != nil || Getenv(env, "PATH") != "/fake/bin" {
		t.Fatalf("got %q %v", env, err)
	}

	// 没有标记：退回本进程的环境，也缓存
	e.Reset()
	output = []byte("zsh: command not found: env\n")
	env, err = e.Get(ctx)
	if err == nil || !slices.Equal(env, os.Environ()) {
		t.Fatalf("got err %v", err)
	}
	n := calls
	if _, err2 := e.Get(ctx); err2 == nil || calls != n {
		t.Fatalf("失败没缓存：%d → %d, %v", n, calls, err2)
	}

	// 被取消的不缓存
	e.Reset()
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	runErr = context.Canceled
	output = nil
	if _, err := e.Get(cctx); err == nil {
		t.Fatal("取消了还成功")
	}
	runErr = nil
	output = []byte(envMarker + "PATH=/again\x00")
	n = calls
	if env, err := e.Get(ctx); err != nil || Getenv(env, "PATH") != "/again" || calls != n+1 {
		t.Fatalf("取消的结果被缓存了：%q %v", env, err)
	}
}

func TestLoginEnvConcurrent(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	e := &LoginEnv{Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		return []byte(envMarker + "PATH=/x\x00"), nil
	}}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); e.Get(context.Background()) }()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("并发时跑了 %d 次 shell", calls)
	}
}

// 登录 shell 正在跑（rc 慢）时点"重启"：Reset 不等 shell（它在界面线程上调）；跑着的那次的结果不进缓存，
// 之后的 Get 另跑一次；等着的 Get 被取消了就不等。
func TestLoginEnvResetWhileRunning(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	e := &LoginEnv{Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			<-release
			return []byte(envMarker + "PATH=/old\x00"), nil
		}
		return []byte(envMarker + "PATH=/new\x00"), nil
	}}
	got := make(chan []string, 1)
	go func() { env, _ := e.Get(context.Background()); got <- env }()
	waitUntil(t, "shell 跑起来", 5*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return calls == 1 })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	if _, err := e.Get(ctx); !errors.Is(err, context.DeadlineExceeded) { // 等着的被取消：不等了
		t.Errorf("等的 Get 取消后：%v", err)
	}
	cancel()
	start := time.Now()
	e.Reset()
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("Reset 等 shell 等了 %v", d)
	}
	close(release)
	if env := <-got; !slices.Equal(env, []string{"PATH=/old"}) {
		t.Fatalf("跑着的那次：%v", env)
	}
	if env, err := e.Get(context.Background()); err != nil || !slices.Equal(env, []string{"PATH=/new"}) || calls != 2 {
		t.Fatalf("Reset 之后：%v %v，跑了 %d 次", env, err, calls)
	}
}

func TestEnvHelpers(t *testing.T) {
	env := []string{"A=1", "PATH=/a", "B=x=y", "A=2"}
	if Getenv(env, "A") != "2" || Getenv(env, "B") != "x=y" || Getenv(env, "C") != "" {
		t.Fatal("Getenv")
	}
	got := MergeEnv([]string{"PATH=/a", "GOFLAGS=-v", "HOME=/h"}, []string{"GOFLAGS=-mod=readonly", "GOPROXY=off"})
	want := []string{"PATH=/a", "GOFLAGS=-mod=readonly", "HOME=/h", "GOPROXY=off"}
	if !slices.Equal(got, want) {
		t.Fatalf("MergeEnv = %q", got)
	}
}

func TestLookPath(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	write := func(d, name string, mode os.FileMode) string {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exe := write(other, "srv", 0o755)
	write(dir, "srv", 0o644) // 没有执行权限：跳过
	os.Mkdir(filepath.Join(dir, "adir"), 0o755)
	env := []string{"PATH=relative/bin:" + dir + "::" + other}
	if p, err := LookPath("srv", env); err != nil || p != exe {
		t.Fatalf("got %q %v", p, err)
	}
	for _, name := range []string{"adir", "nope", "", "./srv", "relative/srv"} {
		_, err := LookPath(name, env)
		var me *MissingError
		if !errors.As(err, &me) || !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("LookPath(%q) err = %v", name, err)
		}
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("错误里没有名字：%v", err)
		}
	}
	if p, err := LookPath(exe, nil); err != nil || p != exe {
		t.Fatalf("绝对路径：%q %v", p, err)
	}
}

func TestSpecs(t *testing.T) {
	g, ok := SpecForPath("/r/main.go")
	if !ok || g.Name != langserver.Gopls || g.LanguageID("/r/x.GO") != "go" || !g.Folders {
		t.Fatalf("gopls spec: %+v", g)
	}
	for _, kv := range []string{"GOPROXY=off", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=local"} {
		if !slices.Contains(g.Env, kv) {
			t.Fatalf("gopls Env 缺 %s", kv)
		}
	}
	if section(g.Settings, "gopls.vulncheck") != "Off" || section(g.Settings, "gopls.linksInHover") != false {
		t.Fatalf("gopls settings: %v", g.Settings)
	}
	ts, ok := SpecForPath("/r/a.tsx")
	if !ok || ts.Name != langserver.TSServer || ts.LanguageID("/r/a.tsx") != "typescriptreact" || ts.Cmd[1] != "--stdio" {
		t.Fatalf("ts spec: %+v", ts)
	}
	opts := ts.InitOptions.(map[string]any)
	if opts["disableAutomaticTypingAcquisition"] != true {
		t.Fatal("tsserver 没关 ATA")
	}
	if slices.Contains(ts.Cmd, "--allowLocalPluginLoads") {
		t.Fatal("不该加载仓库里的插件")
	}
	if _, ok := SpecForPath("/r/README.md"); ok {
		t.Fatal("md 不该有服务器")
	}
	if s, ok := SpecFor("JavaScript"); !ok || s.Name != langserver.TSServer {
		t.Fatal("SpecFor JavaScript")
	}
	// 改返回的表不影响下一次
	Specs()[0].Env[0] = "X=1"
	if Specs()[0].Env[0] != "GOPROXY=off" {
		t.Fatal("Specs 共享了底层数组")
	}
	// 共享键：Env 不同就不共用
	a, b := g, g
	b.Env = append(slices.Clone(g.Env), "EXTRA=1")
	if a.key("") == b.key("") {
		t.Fatal("Env 不同的 Spec 共用了键")
	}
}

func TestSection(t *testing.T) {
	s := map[string]any{"a": map[string]any{"b": 1}}
	if section(s, "a.b") != 1 || section(s, "a.c") != nil || section(s, "x.y") != nil || section(nil, "") != nil {
		t.Fatal("section")
	}
	if m, ok := section(s, "").(map[string]any); !ok || m["a"] == nil {
		t.Fatal("section 空名")
	}
}

func TestRing(t *testing.T) {
	var r Ring
	r.Write([]byte("hello "))
	r.Write([]byte("world"))
	if r.Tail(-1) != "hello world" || r.Tail(5) != "world" {
		t.Fatalf("got %q", r.Tail(-1))
	}
	big := strings.Repeat("a", RingSize-3) + "XYZ" + "tail"
	r.Write([]byte(big))
	if got := r.Tail(-1); len(got) != RingSize || !strings.HasSuffix(got, "XYZtail") {
		t.Fatalf("len %d suffix %q", len(got), got[len(got)-10:])
	}
	var r2 Ring
	r2.Write([]byte(strings.Repeat("b", RingSize*2) + "end"))
	if got := r2.Tail(3); got != "end" {
		t.Fatalf("got %q", got)
	}
}

// 设置里换了 Shell：缓存没过期也丢掉，下次按新 shell 取；换成一样的不重跑。
func TestLoginEnvSetShell(t *testing.T) {
	var shells []string
	e := &LoginEnv{Shell: "/bin/fakesh", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		shells = append(shells, name)
		return []byte(envMarker + "PATH=/x\x00"), nil
	}}
	ctx := context.Background()
	e.Get(ctx)
	e.SetShell("/bin/fakesh")
	e.Get(ctx)
	e.SetShell("/opt/fish")
	e.Get(ctx)
	e.Get(ctx)
	if !slices.Equal(shells, []string{"/bin/fakesh", "/opt/fish"}) {
		t.Fatalf("跑过的 shell：%q", shells)
	}
}

// TestParseEnvNoise：结束标记之后的（shell 退出时 trap 打印的）不算；名字里有控制字符的不要。
func TestParseEnvNoise(t *testing.T) {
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
}

// TestCappedBuffer：满了之后的扔掉，写的一方看不出来。
func TestCappedBuffer(t *testing.T) {
	cb := &cappedBuffer{max: 16}
	n, err := cb.Write(bytes.Repeat([]byte("x"), 100))
	if err != nil || n != 100 || cb.buf.Len() != 16 {
		t.Fatalf("cappedBuffer n=%d err=%v len=%d", n, err, cb.buf.Len())
	}
}

// TestLoginEnvRetriesAfterTimeout：超时的过 EnvErrorTTL 就再试，不像读到的那样留 EnvTTL。
func TestLoginEnvRetriesAfterTimeout(t *testing.T) {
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
