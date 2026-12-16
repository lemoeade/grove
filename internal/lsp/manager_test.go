package lsp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

func TestMain(m *testing.M) {
	lsptest.Main()         // GROVE_FAKE_LSP=1 时这个进程是假服务器，跑完就退出
	lsp.OrphanHelperMain() // GROVE_ORPHAN_HELPER 不为空时起一个孤儿就退出（orphan_test.go）
	os.Exit(m.Run())
}

const fakeName = "fake-ls"

// rec 记下一个窗口收到的回调。
type rec struct {
	mu     sync.Mutex
	diags  []lsp.Diagnostics
	states []lsp.Status
}

func (r *rec) sub() lsp.Sub {
	return lsp.Sub{
		Diagnostics: func(d lsp.Diagnostics) { r.mu.Lock(); r.diags = append(r.diags, d); r.mu.Unlock() },
		Changed:     func(st lsp.Status) { r.mu.Lock(); r.states = append(r.states, st); r.mu.Unlock() },
	}
}

func (r *rec) Diags() []lsp.Diagnostics {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.diags)
}

func (r *rec) lastDiag(uri lsp.DocumentURI) (lsp.Diagnostics, bool) {
	ds := r.Diags()
	for i := len(ds) - 1; i >= 0; i-- {
		if ds[i].URI == uri {
			return ds[i], true
		}
	}
	return lsp.Diagnostics{}, false
}

func (r *rec) sawState(st lsp.State) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.states, func(s lsp.Status) bool { return s.State == st })
}

func (r *rec) count(st lsp.State) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.states {
		if s.State == st {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testutil.Budget(d))
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("等不到：%s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// env 是一个测试的环境：假服务器、假可执行文件、可选的假时钟。
type env struct {
	t     *testing.T
	sp    *lsptest.Spawner
	clock *lsptest.Clock
	m     *lsp.Manager
}

type opt func(*lsp.Options)

func withClock(c *lsptest.Clock) opt { return func(o *lsp.Options) { o.Clock = c } }
func withDebounce(d time.Duration) opt {
	return func(o *lsp.Options) { o.Debounce = d }
}

// setup 建 Manager；结束时 StopAll，查没有剩下的假服务器和 goroutine。
func setup(t *testing.T, cfg lsptest.Config, opts ...opt) *env {
	t.Helper()
	base := runtime.NumGoroutine()
	e := &env{t: t, sp: lsptest.NewSpawner(cfg)}
	o := lsp.Options{
		Spawner:     e.sp,
		Env:         lsptest.Env(t, fakeName, fakeName+"-2"),
		Debounce:    -1,
		StopTimeout: 300 * time.Millisecond,
		InitTimeout: testutil.Budget(5 * time.Second),
	}
	for _, f := range opts {
		f(&o)
	}
	if c, ok := o.Clock.(*lsptest.Clock); ok {
		e.clock = c
	}
	e.m = lsp.NewManager(o)
	t.Cleanup(func() {
		e.m.StopAll(time.Second)
		waitFor(t, "假服务器都退出", 2*time.Second, func() bool { return len(e.sp.Live()) == 0 })
		checkGoroutines(t, base)
	})
	return e
}

func checkGoroutines(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(testutil.Budget(3 * time.Second))
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutine 泄漏：%d > %d\n%s", runtime.NumGoroutine(), base, buf[:n])
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) state(s *lsp.Server, want lsp.State) {
	e.t.Helper()
	waitFor(e.t, fmt.Sprintf("状态 %v（现在 %v）", want, s.State()), 3*time.Second, func() bool { return s.State() == want })
}

// only 等起过 n 个假服务器，返回最后一个。
func (e *env) nth(n int) *lsptest.Server {
	e.t.Helper()
	waitFor(e.t, fmt.Sprintf("起第 %d 个假服务器", n), 3*time.Second, func() bool { return len(e.sp.Servers()) >= n })
	return e.sp.Servers()[n-1]
}

func roots(t *testing.T) (string, string, string) {
	a, b, c, _ := testutil.ThreeRepos(t)
	return a.Root, b.Root, c.Root
}

func doc(owner, holder any, path, root string, v uint64, text string) lsp.Doc {
	return lsp.Doc{Owner: owner, Holder: holder, Path: path, Root: root, Version: v, Text: lsp.TextOf(text)}
}

func has(methods []string, m string) bool { return slices.Contains(methods, m) }

// ---- 启动 ----

func TestLazyStart(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	spec := lsptest.Spec(fakeName, true)
	spec.Env = []string{"FAKE_SPEC_ENV=1"}
	if e.m.Server(spec, r1) != nil || len(e.m.Status()) != 0 {
		t.Fatal("没 Ensure 就有 Server")
	}
	time.Sleep(20 * time.Millisecond)
	if len(e.sp.Servers()) != 0 {
		t.Fatal("NewManager 就起了进程")
	}
	owner := new(int)
	rc := &rec{}
	e.m.Subscribe(owner, rc.sub())
	s := e.m.Ensure(owner, spec, r1)
	if e.m.Server(spec, r1) != s || e.m.Ensure(owner, spec, r1) != s {
		t.Fatal("Ensure 没有复用 Server")
	}
	e.state(s, lsp.Ready)
	if !rc.sawState(lsp.Starting) {
		t.Fatal("Changed 没报 Starting")
	}
	waitFor(t, "Changed 报 Ready", time.Second, func() bool { return rc.sawState(lsp.Ready) })
	f := e.nth(1)
	in := f.Init()
	if in.ProcessID != os.Getpid() || in.ClientInfo == nil || in.ClientInfo.Name != "Grove" {
		t.Fatalf("initialize: %+v", in)
	}
	if in.RootURI == nil || *in.RootURI != lsp.FileURI(r1) || len(in.WorkspaceFolders) != 1 {
		t.Fatalf("initialize folders: %+v %+v", in.RootURI, in.WorkspaceFolders)
	}
	if !slices.Contains(in.Capabilities.General.PositionEncodings, lsp.UTF8) {
		t.Fatal("没提供 utf-8")
	}
	waitFor(t, "initialized 和 didChangeConfiguration", time.Second, func() bool {
		ms := f.Methods()
		return len(ms) >= 3 && ms[0] == lsp.MethodInitialize && ms[1] == lsp.MethodInitialized && ms[2] == lsp.MethodDidChangeConfiguration
	})
	if lsp.Getenv(f.Cmd.Env, "FAKE_SPEC_ENV") != "1" || !strings.HasSuffix(f.Cmd.Path, "/"+fakeName) || f.Cmd.Dir != r1 {
		t.Fatalf("命令：%+v", f.Cmd)
	}
	st := s.Status()
	if st.Pid != f.Pid() || st.State != lsp.Ready || !slices.Equal(st.Folders, []string{r1}) {
		t.Fatalf("Status: %+v", st)
	}
	if caps, ok := s.Capabilities(); !ok || !caps.HoverProvider || !caps.DefinitionProvider || caps.PositionEncoding != lsp.UTF16 {
		t.Fatalf("caps: %+v", caps)
	}
}

func TestEncodingNegotiation(t *testing.T) {
	e := setup(t, lsptest.Config{UTF8: true})
	r1, _, _ := roots(t)
	s := e.m.Ensure(1, lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	if caps, _ := s.Capabilities(); caps.PositionEncoding != lsp.UTF8 {
		t.Fatalf("encoding %q", caps.PositionEncoding)
	}
	// utf-8 下的悬停范围也换得回字节偏移
	p := filepath.Join(r1, "a.go")
	text := "// 中文\nfunc 名字() {}\nx := Foo + 名字\n"
	s.Open(doc(1, "h", p, r1, 1, text))
	off := strings.LastIndex(text, "Foo") + 1
	h, err := s.Hover(context.Background(), doc(1, "h", p, r1, 1, text), off)
	if err != nil || h.Start < 0 || text[h.Start:h.End] != "Foo" {
		t.Fatalf("hover %+v %v", h, err)
	}
}

func TestMissingBinary(t *testing.T) {
	base := runtime.NumGoroutine()
	sp := lsptest.NewSpawner(lsptest.Config{})
	m := lsp.NewManager(lsp.Options{Spawner: sp, Env: lsptest.Env(t /* 没有可执行文件 */), Debounce: -1})
	defer func() { m.StopAll(time.Second); checkGoroutines(t, base) }()
	rc := &rec{}
	m.Subscribe("w", rc.sub())
	r1, _, _ := roots(t)
	s := m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	waitFor(t, "Missing", 3*time.Second, func() bool { return s.State() == lsp.Missing })
	var me *lsp.MissingError
	st := s.Status()
	if !errors.As(st.Err, &me) || me.Name != fakeName || !strings.Contains(st.Stderr, fakeName) {
		t.Fatalf("Status: %+v", st)
	}
	if !rc.sawState(lsp.Missing) {
		waitFor(t, "Changed 报 Missing", time.Second, func() bool { return rc.sawState(lsp.Missing) })
	}
	p := filepath.Join(r1, "a.go")
	s.Open(doc("w", "h", p, r1, 1, "x"))
	m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	if _, err := s.Definition(context.Background(), doc("w", "h", p, r1, 1, "x"), 0); !errors.Is(err, lsp.ErrNotReady) {
		t.Fatalf("err = %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	if s.State() != lsp.Missing || len(sp.Servers()) != 0 {
		t.Fatal("Missing 之后又去找了")
	}
	n := rc.count(lsp.Missing)
	m.Restart(fakeName)
	waitFor(t, "Restart 后再找一次", 3*time.Second, func() bool { return rc.count(lsp.Missing) > n })
	if s.State() != lsp.Missing {
		t.Fatalf("状态 %v", s.State())
	}
}

func TestSpawnFailure(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock))
	e.sp.FailWith(errors.New("fork: resource temporarily unavailable"))
	r1, _, _ := roots(t)
	s := e.m.Ensure(1, lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Failed)
	if st := s.Status(); !errors.Is(st.Err, lsp.ErrCrashed) || st.Crashes != 1 || !st.RetryAt.Equal(clock.Now().Add(time.Second)) {
		t.Fatalf("Status: %+v", st)
	}
	e.sp.FailWith(nil)
	// 没有文档时不自动重启，下次需要（Open）时起
	clock.Advance(2 * time.Second)
	if s.State() != lsp.Failed {
		t.Fatal("没文档也重启了")
	}
	s.Open(doc(1, "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	e.state(s, lsp.Ready)
}

// ---- folder ----

func TestFoldersOneProcess(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, r2, r3 := roots(t)
	spec := lsptest.Spec(fakeName, true)
	w1, w2 := "win1", "win2"
	s := e.m.Ensure(w1, spec, r1)
	e.m.Ensure(w1, spec, r2)
	e.state(s, lsp.Ready)
	if e.m.Ensure(w2, spec, r3) != s {
		t.Fatal("同一个 Spec 没共用 Server")
	}
	e.m.Ensure(w2, spec, r1) // 两个窗口都有 r1
	f := e.nth(1)
	want := []string{r1, r2, r3}
	slices.Sort(want)
	waitFor(t, "三个 folder", 2*time.Second, func() bool { return slices.Equal(f.Folders(), want) })
	if len(e.sp.Servers()) != 1 || !slices.Equal(s.Status().Folders, want) {
		t.Fatalf("进程 %d 个，folders %v", len(e.sp.Servers()), s.Status().Folders)
	}
	// w1 走了：r2 只有它要，去掉；r1 w2 还要，留着
	e.m.Detach(w1)
	want2 := []string{r1, r3}
	slices.Sort(want2)
	waitFor(t, "去掉 r2", 2*time.Second, func() bool { return slices.Equal(f.Folders(), want2) })
	e.m.DropRoot(w2, r3)
	waitFor(t, "去掉 r3", 2*time.Second, func() bool { return slices.Equal(f.Folders(), []string{r1}) })
	if len(e.sp.Servers()) != 1 {
		t.Fatal("folder 增减重启了进程")
	}
}

func TestFoldersPerRoot(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, r2, r3 := roots(t)
	spec := lsptest.Spec(fakeName, false)
	var ss []*lsp.Server
	for _, r := range []string{r1, r2, r3} {
		ss = append(ss, e.m.Ensure("w", spec, r))
	}
	for _, s := range ss {
		e.state(s, lsp.Ready)
	}
	if ss[0] == ss[1] || ss[1] == ss[2] || len(e.sp.Servers()) != 3 {
		t.Fatal("每个根该一个进程")
	}
	byRoot := map[string]*lsptest.Server{}
	for _, f := range e.sp.Servers() {
		in := f.Init()
		if len(in.WorkspaceFolders) != 1 {
			t.Fatalf("folders %+v", in.WorkspaceFolders)
		}
		p, _ := in.WorkspaceFolders[0].URI.Path()
		byRoot[p] = f
		if f.Cmd.Dir != p {
			t.Fatalf("Dir %q, root %q", f.Cmd.Dir, p)
		}
	}
	st := e.m.Status()
	if len(st) != 3 || st[0].Root == "" || st[0].Root == st[1].Root {
		t.Fatalf("Status %+v", st)
	}
	p := filepath.Join(r2, "b.go")
	ss[1].Open(doc("w", "h", p, r2, 1, "package b"))
	waitFor(t, "r2 的进程收到 didOpen", time.Second, func() bool { _, _, ok := byRoot[r2].Text(lsp.FileURI(p)); return ok })
	if byRoot[r1].Count(lsp.MethodDidOpen) != 0 || byRoot[r3].Count(lsp.MethodDidOpen) != 0 {
		t.Fatal("文档发到了别的根的进程")
	}
}

func TestFoldersRestartWithoutChangeNotifications(t *testing.T) {
	e := setup(t, lsptest.Config{Mode: lsptest.NoFolderChanges})
	r1, r2, _ := roots(t)
	spec := lsptest.Spec(fakeName, true)
	s := e.m.Ensure("w", spec, r1)
	e.state(s, lsp.Ready)
	p := filepath.Join(r1, "a.go")
	s.Open(doc("w", "h", p, r1, 1, "package a"))
	e.m.Ensure("w", spec, r2)
	f2 := e.nth(2)
	want := []string{r1, r2}
	slices.Sort(want)
	waitFor(t, "重启后的 initialize 带两个根", 2*time.Second, func() bool {
		var got []string
		for _, wf := range f2.Init().WorkspaceFolders {
			p, _ := wf.URI.Path()
			got = append(got, p)
		}
		slices.Sort(got)
		return slices.Equal(got, want)
	})
	e.state(s, lsp.Ready)
	waitFor(t, "第一个进程退出", 2*time.Second, func() bool { ex, _ := e.sp.Servers()[0].Exited(); return ex })
	waitFor(t, "文档重新打开", time.Second, func() bool { _, _, ok := f2.Text(lsp.FileURI(p)); return ok })
}

// 根本没声明支持 workspace folder 的服务器（typescript-language-server 就是）只看 rootUri：加根不重启，
// 新根下的文档照样发给这个进程，workspace/workspaceFolders 的回答里有新根。
func TestFoldersNoRestartWithoutSupport(t *testing.T) {
	e := setup(t, lsptest.Config{Mode: lsptest.NoFolders})
	r1, r2, _ := roots(t)
	spec := lsptest.Spec(fakeName, true)
	s := e.m.Ensure("w", spec, r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	if s2 := e.m.Ensure("w", spec, r2); s2 != s {
		t.Fatal("该共用一个 Server")
	}
	p := filepath.Join(r2, "b.go")
	s.Open(doc("w", "h", p, r2, 1, "package b"))
	waitFor(t, "r2 的文档发到原来的进程", time.Second, func() bool { _, _, ok := f.Text(lsp.FileURI(p)); return ok })
	time.Sleep(50 * time.Millisecond)
	if n := len(e.sp.Servers()); n != 1 || f.Count(lsp.MethodDidChangeFolders) != 0 {
		t.Fatalf("起了 %d 个进程，didChangeWorkspaceFolders %d 次", n, f.Count(lsp.MethodDidChangeFolders))
	}
	if ex, _ := f.Exited(); ex || s.Status().State != lsp.Ready {
		t.Fatalf("进程退出了：%v", s.Status().State)
	}
	want := []string{r1, r2}
	slices.Sort(want)
	if got := s.Status().Folders; !slices.Equal(got, want) {
		t.Fatalf("状态里的 folder：%v", got)
	}
}

// ---- 文档 ----

func TestDocumentSync(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock), withDebounce(200*time.Millisecond))
	r1, _, _ := roots(t)
	rc := &rec{}
	e.m.Subscribe("w", rc.sub())
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	p := filepath.Join(r1, "main.go")
	uri := lsp.FileURI(p)
	// 没就绪前登记的文档就绪后发 didOpen
	s.Open(doc("w", "buf", p, r1, 1, "package main\nBAD\n"))
	e.state(s, lsp.Ready)
	f := e.nth(1)
	waitFor(t, "didOpen", time.Second, func() bool { _, _, ok := f.Text(uri); return ok })
	waitFor(t, "诊断", time.Second, func() bool { _, ok := rc.lastDiag(uri); return ok })
	d, _ := rc.lastDiag(uri)
	if d.Holder != "buf" || d.Version != 1 || len(d.Items) != 1 || d.Items[0].Range.Start.Line != 1 || d.Path != p || d.Server != fakeName {
		t.Fatalf("diag %+v", d)
	}
	if d.Text.Slice(0, 7) != "package" {
		t.Fatal("诊断没带当时的文本")
	}

	// 改动防抖：时钟到点前不发
	s.Change(doc("w", "buf", p, r1, 2, "package main\n"))
	s.Change(doc("w", "buf", p, r1, 3, "package main\n\nfunc main() {}\n"))
	time.Sleep(20 * time.Millisecond)
	if f.Count(lsp.MethodDidChange) != 0 {
		t.Fatal("防抖时间没到就发了")
	}
	clock.Advance(200 * time.Millisecond)
	waitFor(t, "didChange", time.Second, func() bool { return f.Count(lsp.MethodDidChange) == 1 })
	text, ver, _ := f.Text(uri)
	if !strings.Contains(text, "func main") {
		t.Fatalf("didChange 文本 %q", text)
	}
	waitFor(t, "清掉诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return d.Version == 3 })
	if d, _ := rc.lastDiag(uri); d.Items != nil {
		t.Fatalf("diag %+v", d)
	}

	// 存盘：先发没发的改动，再 didSave
	s.Change(doc("w", "buf", p, r1, 4, "package main // saved\n"))
	s.Save(doc("w", "buf", p, r1, 4, "package main // saved\n"))
	waitFor(t, "didSave", time.Second, func() bool { return f.Count(lsp.MethodDidSave) == 1 })
	text2, ver2, _ := f.Text(uri)
	if text2 != "package main // saved\n" || ver2 <= ver {
		t.Fatalf("存盘前没同步：%q v%d", text2, ver2)
	}
	ms := f.Methods()
	if ms[len(ms)-1] != lsp.MethodDidSave || ms[len(ms)-2] != lsp.MethodDidChange {
		t.Fatalf("顺序 %v", ms[len(ms)-4:])
	}
	clock.Advance(time.Second) // 防抖定时器到点也不会重发同一个版本
	time.Sleep(10 * time.Millisecond)
	if f.Count(lsp.MethodDidChange) != 2 {
		t.Fatalf("didChange %d 次", f.Count(lsp.MethodDidChange))
	}

	s.Close("buf", p)
	waitFor(t, "didClose", time.Second, func() bool { return f.Count(lsp.MethodDidClose) == 1 })
	if s.Status().Docs != 0 {
		t.Fatal("Close 后还有文档")
	}
	// 关了之后服务器报的空诊断照样转给登记了根的窗口
	waitFor(t, "关闭后的空诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return d.Holder == nil && d.Items == nil })
}

func TestTwoHolders(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	ra, rb := &rec{}, &rec{}
	e.m.Subscribe("A", ra.sub())
	e.m.Subscribe("B", rb.sub())
	spec := lsptest.Spec(fakeName, true)
	s := e.m.Ensure("A", spec, r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	p := filepath.Join(r1, "x.go")
	uri := lsp.FileURI(p)
	textA := "func Foo() {}\nFoo()\n"
	textB := "func Foo() {}\nBAD\n"
	s.Open(doc("A", "bufA", p, r1, 5, textA))
	s.Open(doc("B", "bufB", p, r1, 1, textB))
	waitFor(t, "B 的文本", time.Second, func() bool { t, _, _ := f.Text(uri); return t == textB })
	if f.Count(lsp.MethodDidOpen) != 1 {
		t.Fatalf("didOpen %d 次", f.Count(lsp.MethodDidOpen))
	}
	// 两个窗口都收到对着 B 的文本的诊断
	for _, r := range []*rec{ra, rb} {
		waitFor(t, "B 的诊断", time.Second, func() bool { d, _ := r.lastDiag(uri); return d.Holder == "bufB" && len(d.Items) == 1 })
	}
	// A 发请求：先把 A 的文本发过去
	def, err := s.Definition(context.Background(), doc("A", "bufA", p, r1, 5, textA), strings.LastIndex(textA, "Foo")+1)
	if err != nil {
		t.Fatal(err)
	}
	if def.Holder != "bufA" || def.Version != 5 || len(def.Locations) != 1 || def.Locations[0].Range.Start != (lsp.Position{Line: 0, Character: 5}) {
		t.Fatalf("definition %+v", def)
	}
	if got, _, _ := f.Text(uri); got != textA {
		t.Fatalf("请求前没同步 A 的文本：%q", got)
	}
	for _, r := range []*rec{ra, rb} {
		waitFor(t, "A 的诊断", time.Second, func() bool { d, _ := r.lastDiag(uri); return d.Holder == "bufA" && d.Version == 5 && d.Items == nil })
	}
	// A 关了：B 还拿着，不发 didClose，换回 B 的文本
	s.Close("bufA", p)
	waitFor(t, "换回 B", time.Second, func() bool { t, _, _ := f.Text(uri); return t == textB })
	if f.Count(lsp.MethodDidClose) != 0 {
		t.Fatal("还有持有者就 didClose 了")
	}
	if _, err := s.Hover(context.Background(), doc("A", "bufA", p, r1, 5, textA), 1); !errors.Is(err, lsp.ErrNotOpen) {
		t.Fatalf("关了的持有者发请求：%v", err)
	}
	s.Close("bufB", p)
	waitFor(t, "didClose", time.Second, func() bool { return f.Count(lsp.MethodDidClose) == 1 })
}

func TestStaleVersions(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	rc := &rec{}
	e.m.Subscribe("w", rc.sub())
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	p := filepath.Join(r1, "s.go")
	uri := lsp.FileURI(p)
	s.Open(doc("w", "b", p, r1, 10, "one BAD\n"))
	waitFor(t, "v10", time.Second, func() bool { _, v, _ := f.Text(uri); return v > 0 })
	_, wire10, _ := f.Text(uri)
	s.Change(doc("w", "b", p, r1, 11, "two\n"))
	waitFor(t, "v11 的诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return d.Version == 11 })

	// 服务器晚到的、对着旧版本的诊断：带的是旧版本和旧文本，app 据此丢掉或偏移
	bad := []lsp.Diagnostic{{Message: "late"}}
	f.Publish(uri, &wire10, bad)
	waitFor(t, "迟到的诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return d.Items != nil && d.Items[0].Message == "late" })
	d, _ := rc.lastDiag(uri)
	if d.Version != 10 || d.Text.Slice(0, 3) != "one" {
		t.Fatalf("迟到的诊断对着 v%d %q", d.Version, d.Text.Slice(0, 3))
	}
	// 不认识的版本丢掉
	unknown := int32(9999)
	f.Publish(uri, &unknown, []lsp.Diagnostic{{Message: "unknown"}})
	f.Publish(uri, nil, []lsp.Diagnostic{{Message: "unversioned"}})
	waitFor(t, "不带版本的诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return d.Items != nil && d.Items[0].Message == "unversioned" })
	for _, d := range rc.Diags() {
		if d.Items != nil && d.Items[0].Message == "unknown" {
			t.Fatal("不认识版本的诊断没丢")
		}
	}
	if d, _ := rc.lastDiag(uri); d.Version != 11 {
		t.Fatalf("不带版本的诊断对着 v%d，该是最后发的 v11", d.Version)
	}

	// 请求结果带请求时的版本：调用方拿到时已经改到 v13 了，就该丢掉
	h, err := s.Hover(context.Background(), doc("w", "b", p, r1, 12, "func Bar() {}\nBar\n"), 15)
	if err != nil {
		t.Fatal(err)
	}
	s.Change(doc("w", "b", p, r1, 13, "changed\n"))
	if h.Version != 12 || h.Holder != "b" || h.Contents.Kind != "markdown" || !strings.Contains(h.Contents.Value, "func Bar") || h.Start != 14 || h.End != 17 {
		t.Fatalf("hover %+v", h)
	}
	// 大量诊断截到上限（先等 v13 自己的诊断到了，免得它排在后面）
	waitFor(t, "v13 的诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return d.Version == 13 })
	many := make([]lsp.Diagnostic, lsp.MaxDiagnostics+50)
	for i := range many {
		many[i] = lsp.Diagnostic{Message: "m" + strconv.Itoa(i)}
	}
	f.Publish(uri, nil, many)
	waitFor(t, "截断的诊断", time.Second, func() bool { d, _ := rc.lastDiag(uri); return len(d.Items) == lsp.MaxDiagnostics })
}

func TestRequestCancel(t *testing.T) {
	e := setup(t, lsptest.Config{Mode: lsptest.Slow, Delay: 300 * time.Millisecond})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	p := filepath.Join(r1, "c.go")
	d := doc("w", "b", p, r1, 1, "func X() {}\nX\n")
	s.Open(d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := s.Definition(ctx, d, 13)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if el := time.Since(start); el > testutil.Budget(200*time.Millisecond) {
		t.Fatalf("取消后等了 %v", el)
	}
	waitFor(t, "$/cancelRequest", 2*time.Second, func() bool { return f.Count(lsp.MethodCancelRequest) == 1 })
}

func TestServerRequestsAnswered(t *testing.T) {
	e := setup(t, lsptest.Config{AskClient: true})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	waitFor(t, "问完", 3*time.Second, func() bool { _, ok := f.Replies()["fake/done"]; return ok })
	r := f.Replies()
	want := map[string]string{
		lsp.MethodConfiguration:          `[{"answer":42,"nested":"yes"},"yes",null]`,
		lsp.MethodWorkDoneProgressCreate: `null`,
		lsp.MethodRegisterCapability:     `null`,
		lsp.MethodShowMessageRequest:     `null`,
		lsp.MethodShowDocument:           `{"success":false}`,
	}
	for m, w := range want {
		if string(r[m]) != w {
			t.Errorf("%s: %s, want %s", m, r[m], w)
		}
	}
	var applied struct{ Applied bool }
	if json.Unmarshal(r[lsp.MethodApplyEdit], &applied); applied.Applied || !strings.Contains(string(r[lsp.MethodApplyEdit]), "failureReason") {
		t.Errorf("applyEdit: %s", r[lsp.MethodApplyEdit])
	}
	if !strings.Contains(string(r["fake/unknown"]), "error") {
		t.Errorf("unknown: %s", r["fake/unknown"])
	}
	if st := s.Status(); !strings.Contains(st.Stderr, "fake log line") || !strings.Contains(st.Stderr, "enable telemetry?") || !strings.Contains(st.Stderr, "fake-lsp: start") {
		t.Errorf("stderr: %q", st.Stderr)
	}
}

func TestDetachClosesDocs(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, r2, _ := roots(t)
	rc := &rec{}
	e.m.Subscribe("w", rc.sub())
	spec := lsptest.Spec(fakeName, true)
	s := e.m.Ensure("w", spec, r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	p1, p2 := filepath.Join(r1, "a.go"), filepath.Join(r2, "b.go")
	s.Open(doc("w", "h1", p1, r1, 1, "BAD"))
	s.Open(doc("w", "h2", p2, r2, 1, "x"))
	waitFor(t, "两份都打开", time.Second, func() bool { return len(f.Open()) == 2 })
	waitFor(t, "诊断", time.Second, func() bool { return len(rc.Diags()) >= 2 })
	e.m.DropRoot("w", r2)
	waitFor(t, "r2 的文档关掉", time.Second, func() bool { return len(f.Open()) == 1 })
	e.m.Detach("w")
	waitFor(t, "都关掉", time.Second, func() bool { return len(f.Open()) == 0 && len(f.Folders()) == 0 })
	n := len(rc.Diags())
	f.Publish(lsp.FileURI(p1), nil, []lsp.Diagnostic{{Message: "after detach"}})
	time.Sleep(30 * time.Millisecond)
	if len(rc.Diags()) != n {
		t.Fatal("Detach 之后还收到诊断")
	}
}

// 每个根一个进程的服务器：仓库移出工作区（DropRoot）、窗口关了（Detach）之后没人要了，进程停掉、从表里去掉，
// Status 里不再留着那个根的一行；别的窗口还要的留着；再 Ensure 是新的一个、照常起。所有根共用的那个一直留着。
func TestDropRootForgetsPerRoot(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, r2, _ := roots(t)
	spec, shared := lsptest.Spec(fakeName, false), lsptest.Spec(fakeName+"-2", true)
	s1, s2 := e.m.Ensure("w", spec, r1), e.m.Ensure("w", spec, r2)
	if again := e.m.Ensure("w2", spec, r2); again != s2 {
		t.Fatal("两个窗口的同一个根该是同一个 Server")
	}
	sh := e.m.Ensure("w", shared, r1)
	s1.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	for _, s := range []*lsp.Server{s1, s2, sh} {
		e.state(s, lsp.Ready)
	}
	rootsOf := func() []string {
		var out []string
		for _, st := range e.m.Status() {
			if !st.Shared {
				out = append(out, st.Root)
			}
		}
		return out
	}
	pid1 := s1.Status().Pid
	fake1 := e.sp.Named(fakeName)[0]
	if fake1.Pid() != pid1 {
		fake1 = e.sp.Named(fakeName)[1]
	}

	e.m.DropRoot("w", r1)
	if got := rootsOf(); !slices.Equal(got, []string{r2}) || e.m.Server(spec, r1) != nil {
		t.Fatalf("r1 移走之后还在表里：%v", got)
	}
	waitFor(t, "r1 的进程退出", 3*time.Second, func() bool { ex, _ := fake1.Exited(); return ex })

	e.m.DropRoot("w", r2) // w2 还要 r2
	if got := rootsOf(); !slices.Equal(got, []string{r2}) || s2.State() != lsp.Ready {
		t.Fatalf("别的窗口还要的根被去掉了：%v %v", got, s2.State())
	}
	e.m.Detach("w2")
	if got := rootsOf(); len(got) != 0 {
		t.Fatalf("窗口关了之后还在表里：%v", got)
	}
	if st := e.m.Status(); len(st) != 1 || !st[0].Shared {
		t.Fatalf("共用的那个该留着：%+v", st)
	}

	// 仓库又加回来：新的一个 Server，照常起
	n := len(e.sp.Servers())
	back := e.m.Ensure("w", spec, r1)
	if back == s1 {
		t.Fatal("去掉的 Server 又被拿出来用")
	}
	e.state(back, lsp.Ready)
	if len(e.sp.Servers()) != n+1 || !slices.Equal(rootsOf(), []string{r1}) {
		t.Fatalf("加回来：起了 %d 个，表里 %v", len(e.sp.Servers())-n, rootsOf())
	}
	// 去掉的那个不会再起来
	s1.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 2, "y"))
	time.Sleep(30 * time.Millisecond)
	if s1.State() != lsp.Stopped || len(e.sp.Servers()) != n+1 {
		t.Fatalf("去掉的 Server 又起来了：%v", s1.State())
	}
}

// ---- 空闲、崩溃、停止 ----

func TestIdleShutdown(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock))
	e.m.SetIdle(time.Minute)
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	p := filepath.Join(r1, "a.go")
	s.Open(doc("w", "h", p, r1, 1, "x"))
	clock.Advance(time.Hour) // 有文档：不关
	if s.State() != lsp.Ready {
		t.Fatal("有文档也空闲关闭了")
	}
	s.Close("h", p)
	clock.Advance(59 * time.Second)
	if s.State() != lsp.Ready {
		t.Fatal("没到时间就关了")
	}
	// 中途又打开再关上：重新计时
	s.Open(doc("w", "h", p, r1, 2, "y"))
	s.Close("h", p)
	clock.Advance(59 * time.Second)
	if s.State() != lsp.Ready {
		t.Fatal("重新打开后没重新计时")
	}
	clock.Advance(2 * time.Second)
	e.state(s, lsp.Idle)
	waitFor(t, "按协议退出", time.Second, func() bool { ex, code := f.Exited(); return ex && code == 0 })
	if !has(f.Methods(), lsp.MethodShutdown) || !has(f.Methods(), lsp.MethodExit) {
		t.Fatalf("methods %v", f.Methods())
	}
	if st := s.Status(); st.Pid != 0 || st.Err != nil {
		t.Fatalf("Status %+v", st)
	}
	// 再打开：起新进程
	s.Open(doc("w", "h", p, r1, 3, "z"))
	e.state(s, lsp.Ready)
	if len(e.sp.Servers()) != 2 {
		t.Fatalf("起了 %d 个进程", len(e.sp.Servers()))
	}
}

func TestCrashBackoffAndDisable(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{Mode: lsptest.Crash}, withClock(clock))
	rc := &rec{}
	e.m.Subscribe("w", rc.sub())
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	s.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	delays := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	for i, d := range delays {
		n := i + 1
		waitFor(t, fmt.Sprintf("第 %d 次崩溃", n), 3*time.Second, func() bool {
			st := s.Status()
			return st.State == lsp.Failed && st.Crashes == n
		})
		st := s.Status()
		if !st.RetryAt.Equal(clock.Now().Add(d)) || !errors.Is(st.Err, lsp.ErrCrashed) {
			t.Fatalf("第 %d 次：RetryAt %v（现在 %v），Err %v", n, st.RetryAt, clock.Now(), st.Err)
		}
		if ex, code := e.sp.Servers()[i].Exited(); !ex || code != 2 {
			t.Fatalf("假服务器 %d：%v %d", i, ex, code)
		}
		clock.Advance(d - time.Millisecond)
		time.Sleep(10 * time.Millisecond)
		if len(e.sp.Servers()) != n {
			t.Fatalf("退避没到就重启了（第 %d 次）", n)
		}
		clock.Advance(time.Millisecond)
		e.nth(n + 1)
	}
	e.state(s, lsp.Disabled)
	if st := s.Status(); st.Crashes != 5 || !strings.Contains(st.Stderr, "停用") || !strings.Contains(st.Stderr, "will crash") && !strings.Contains(st.Stderr, "fake-lsp") {
		t.Fatalf("Status %+v", st)
	}
	waitFor(t, "Changed 报 Disabled", time.Second, func() bool { return rc.sawState(lsp.Disabled) })
	clock.Advance(time.Hour)
	e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	time.Sleep(20 * time.Millisecond)
	if len(e.sp.Servers()) != 5 || s.State() != lsp.Disabled {
		t.Fatal("停用后又起了")
	}
	// Restart 清掉停用
	e.sp.SetMode(lsptest.OK)
	e.m.Restart(fakeName)
	e.state(s, lsp.Ready)
	if st := s.Status(); st.Crashes != 0 || st.Err != nil {
		t.Fatalf("Restart 后 %+v", st)
	}
}

func TestCrashWindowSlides(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock))
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	s.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	for i := 1; i <= 6; i++ {
		e.state(s, lsp.Ready)
		e.nth(i).Crash()
		waitFor(t, "Failed", 3*time.Second, func() bool { return s.State() == lsp.Failed })
		if c := s.Status().Crashes; c != min(i, 2) {
			t.Fatalf("第 %d 次崩溃后计数 %d", i, c)
		}
		// 每次崩溃隔 3 分钟：5 分钟窗口里最多两次，永远不会停用
		clock.Advance(3 * time.Minute)
	}
}

func TestStopAllKillsStuckServer(t *testing.T) {
	e := setup(t, lsptest.Config{Mode: lsptest.Slow, Delay: time.Minute})
	r1, r2, _ := roots(t)
	s1 := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	s2 := e.m.Ensure("w", lsptest.Spec(fakeName+"-2", false), r2)
	e.state(s1, lsp.Ready)
	e.state(s2, lsp.Ready)
	start := time.Now()
	e.m.StopAll(300 * time.Millisecond)
	if el := time.Since(start); el > testutil.Budget(500*time.Millisecond) {
		t.Fatalf("StopAll 用了 %v", el)
	}
	for _, f := range e.sp.Servers() {
		if ex, code := f.Exited(); !ex || code != -1 {
			t.Fatalf("卡住的服务器没被杀：%v %d", ex, code)
		}
		if !has(f.Methods(), lsp.MethodShutdown) {
			t.Fatal("没先发 shutdown")
		}
	}
	if s1.State() != lsp.Stopped || s2.State() != lsp.Stopped {
		t.Fatal("StopAll 后不是 Stopped")
	}
	// Stopped 到 Restart 前不再起
	s1.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	time.Sleep(20 * time.Millisecond)
	if len(e.sp.Servers()) != 2 {
		t.Fatal("Stopped 之后又起了")
	}
}

func TestStopAndRestart(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	p := filepath.Join(r1, "a.go")
	s.Open(doc("w", "h", p, r1, 1, "BAD"))
	e.m.Stop(fakeName)
	e.state(s, lsp.Stopped)
	f1 := e.nth(1)
	waitFor(t, "正常退出", time.Second, func() bool { ex, code := f1.Exited(); return ex && code == 0 })
	e.m.Restart(fakeName)
	e.state(s, lsp.Ready)
	f2 := e.nth(2)
	waitFor(t, "文档重新打开", time.Second, func() bool { t, _, ok := f2.Text(lsp.FileURI(p)); return ok && t == "BAD" })
	// 运行中 Restart：停掉再起
	e.m.Restart(fakeName)
	e.nth(3)
	e.state(s, lsp.Ready)
	waitFor(t, "第二个进程退出", time.Second, func() bool { ex, _ := f2.Exited(); return ex })
}

func TestStopWhileStarting(t *testing.T) {
	for i := 0; i < 20; i++ {
		func() {
			e := setup(t, lsptest.Config{})
			r1, _, _ := roots(t)
			s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
			if i%2 == 0 {
				time.Sleep(time.Duration(i) * 100 * time.Microsecond)
			}
			e.m.StopAll(200 * time.Millisecond)
			waitFor(t, "起到一半被停的进程收拾掉", 2*time.Second, func() bool { return len(e.sp.Live()) == 0 })
			if s.State() != lsp.Stopped {
				t.Fatalf("状态 %v", s.State())
			}
		}()
	}
}

// ---- 真进程 ----

func execManager(t *testing.T) *lsp.Manager {
	t.Helper()
	m := lsp.NewManager(lsp.Options{
		Spawner:     lsp.ExecSpawner{},
		Env:         lsptest.Env(t),
		Debounce:    -1,
		StopTimeout: 500 * time.Millisecond,
		InitTimeout: testutil.Budget(10 * time.Second),
	})
	t.Cleanup(func() { m.StopAll(time.Second) })
	return m
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func childPid(t *testing.T, log string) int {
	t.Helper()
	var pid int
	waitFor(t, "子进程的 pid", 5*time.Second, func() bool {
		for _, l := range lsptest.ReadLog(log) {
			if rest, ok := strings.CutPrefix(l, "child "); ok {
				pid, _ = strconv.Atoi(rest)
				return pid > 0
			}
		}
		return false
	})
	return pid
}

func TestExecStopAllKillsGroup(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	m := execManager(t)
	r1, _, _ := roots(t)
	log := filepath.Join(t.TempDir(), "fake.log")
	spec := lsptest.ExecSpec(fakeName, true, lsptest.Slow, log, lsptest.EnvDelay+"=1m", lsptest.EnvChild+"=1")
	s := m.Ensure("w", spec, r1)
	waitFor(t, "Ready", 10*time.Second, func() bool { return s.State() == lsp.Ready })
	pid := s.Status().Pid
	child := childPid(t, log)
	if !alive(pid) || !alive(child) {
		t.Fatal("进程没起来")
	}
	if pgid, _ := syscall.Getpgid(pid); pgid != pid {
		t.Fatalf("服务器不是自己一个进程组：pgid %d pid %d", pgid, pid)
	}
	start := time.Now()
	m.StopAll(500 * time.Millisecond)
	if el := time.Since(start); el > testutil.Budget(700*time.Millisecond) {
		t.Fatalf("StopAll 用了 %v", el)
	}
	waitFor(t, "服务器和子进程都死了", 3*time.Second, func() bool { return !alive(pid) && !alive(child) })
	if !has(lsptest.ReadLog(log), lsp.MethodShutdown) {
		t.Fatal("没先发 shutdown")
	}
}

func TestExecGracefulAndCrash(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	m := execManager(t)
	r1, r2, _ := roots(t)
	okLog := filepath.Join(t.TempDir(), "ok.log")
	s := m.Ensure("w", lsptest.ExecSpec(fakeName, true, lsptest.OK, okLog), r1)
	crashLog := filepath.Join(t.TempDir(), "crash.log")
	c := m.Ensure("w", lsptest.ExecSpec(fakeName+"-crash", true, lsptest.Crash, crashLog), r2)
	c.Open(doc("w", "h", filepath.Join(r2, "a.go"), r2, 1, "x"))
	waitFor(t, "Ready", 10*time.Second, func() bool { return s.State() == lsp.Ready })
	waitFor(t, "崩溃", 10*time.Second, func() bool { return c.Status().Crashes >= 1 })
	st := c.Status()
	if !errors.Is(st.Err, lsp.ErrCrashed) || !strings.Contains(st.Err.Error(), "exit status 2") || !strings.Contains(st.Stderr, "will crash") {
		t.Fatalf("崩溃状态 %+v", st)
	}
	p := filepath.Join(r1, "m.go")
	text := "package m\nfunc Hello() {}\nvar _ = Hello\n"
	s.Open(doc("w", "h", p, r1, 1, text))
	def, err := s.Definition(context.Background(), doc("w", "h", p, r1, 1, text), strings.LastIndex(text, "Hello")+2)
	if err != nil || len(def.Locations) != 1 || def.Locations[0].Range.Start.Line != 1 {
		t.Fatalf("definition %+v %v", def, err)
	}
	pid := s.Status().Pid
	m.Stop(fakeName)
	waitFor(t, "正常退出", 3*time.Second, func() bool { return !alive(pid) })
	if l := lsptest.ReadLog(okLog); len(l) == 0 || l[len(l)-1] != "exit 0" {
		t.Fatalf("日志 %v", l)
	}
}

// 就绪后服务器写出坏帧（长度乱了）：不能还显示就绪、请求一个个超时；按崩溃处理（原因带"坏帧"），退避后重启回到就绪。
// 往 stdout 打的日志行不算坏帧。
func TestBadFrameRestarts(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock))
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	s.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	e.state(s, lsp.Ready)
	e.nth(1).Raw("[info] a log line on stdout\n")
	time.Sleep(50 * time.Millisecond)
	if st := s.Status(); st.State != lsp.Ready || st.Crashes != 0 {
		t.Fatalf("日志行之后 %+v", st)
	}
	e.nth(1).Raw("Content-Length: 99999999999\r\n\r\n{}")
	waitFor(t, "Failed", 3*time.Second, func() bool { return s.State() == lsp.Failed })
	st := s.Status()
	if !errors.Is(st.Err, lsp.ErrCrashed) || !strings.Contains(st.Err.Error(), "坏帧") || st.Crashes != 1 {
		t.Fatalf("Status %+v", st)
	}
	if ex, _ := e.nth(1).Exited(); !ex {
		t.Fatal("进程没被杀")
	}
	clock.Advance(time.Second)
	e.nth(2)
	e.state(s, lsp.Ready)
}

// 就绪后服务器把协议的管道关了、进程还活着（不是坏帧）：不能一直显示就绪、请求全都失败；等一小会儿它还不退就杀掉，
// 按崩溃处理（原因是连接关了），退避后重启回到就绪。
func TestClosedStreamsRestarts(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock))
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	s.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	e.state(s, lsp.Ready)
	e.nth(1).Hangup()
	waitFor(t, "Failed", 5*time.Second, func() bool { return s.State() == lsp.Failed })
	st := s.Status()
	if !errors.Is(st.Err, lsp.ErrCrashed) || !strings.Contains(st.Err.Error(), lsp.ErrClosed.Error()) || st.Crashes != 1 {
		t.Fatalf("Status %+v", st)
	}
	if ex, _ := e.nth(1).Exited(); !ex {
		t.Fatal("进程没被杀")
	}
	clock.Advance(time.Second)
	e.nth(2)
	e.state(s, lsp.Ready)
}

// TestIdleWaitsForWorkspaceSymbols：没有打开文档但有在途 WorkspaceSymbols 请求时，
// 空闲计时不能把会话杀掉；请求结束后再按空闲时长关闭。
func TestIdleWaitsForWorkspaceSymbols(t *testing.T) {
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

// TestStopDuringLoginEnv：在 LoginEnv 阻塞期间 Stop / SetSpecs 必须立即取消其 ctx，
// 且绝不能在停用后继续 Spawn 进程。
func TestStopDuringLoginEnv(t *testing.T) {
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

// TestShutdownWhileStarting：initialize 尚未完成时停掉服务器，应立即 kill 而不白等 90% 超时。
func TestShutdownWhileStarting(t *testing.T) {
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

// TestHasWatchersAndServerPids：HasWatchersFor / ServerPids 准确反映在跑进程和文件监视状态。
func TestHasWatchersAndServerPids(t *testing.T) {
	e := setup(t, lsptest.Config{Watch: []any{"**/*.go"}})
	r1, r2, _ := roots(t)
	if e.m.HasWatchersFor(r1) || e.m.HasWatchersFor("") || len(e.m.ServerPids()) != 0 {
		t.Fatalf("初始应无监视、无进程：%v %v", e.m.HasWatchersFor(r1), e.m.ServerPids())
	}
	spec := lsptest.Spec(fakeName, true)
	s := e.m.Ensure("w", spec, r1)
	e.state(s, lsp.Ready)
	pids := e.m.ServerPids()
	if len(pids) != 1 || pids[0].Name != fakeName || pids[0].Pid <= 0 {
		t.Fatalf("ServerPids = %+v", pids)
	}
	waitFor(t, "HasWatchersFor(r1) 为 true", 2*time.Second, func() bool { return e.m.HasWatchersFor(r1) })
	if !e.m.HasWatchersFor(r1) || e.m.HasWatchersFor(r2) || e.m.HasWatchersFor("") {
		t.Fatalf("HasWatchersFor 状态不对：r1=%v r2=%v empty=%v", e.m.HasWatchersFor(r1), e.m.HasWatchersFor(r2), e.m.HasWatchersFor(""))
	}
	// 加入 r2 后 HasWatchersFor(r2) 变为 true
	e.m.Ensure("w", spec, r2)
	waitFor(t, "HasWatchersFor(r2) 为 true", 2*time.Second, func() bool { return e.m.HasWatchersFor(r2) })

	f := e.nth(1)
	if err := f.Unregister("fake-watch"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "HasWatchersFor(r1) 为 false", 2*time.Second, func() bool { return !e.m.HasWatchersFor(r1) })
	if e.m.HasWatchersFor(r1) || e.m.HasWatchersFor(r2) {
		t.Fatalf("注销后 HasWatchersFor 应为 false：r1=%v r2=%v", e.m.HasWatchersFor(r1), e.m.HasWatchersFor(r2))
	}
	e.m.StopAll(time.Second)
	if len(e.m.ServerPids()) != 0 {
		t.Fatalf("StopAll 后 ServerPids = %+v", e.m.ServerPids())
	}
	// SetSpecs 拒绝未知 spec 时 State() 必须准确返回 Stopped
	e.m.SetSpecs(nil)
	sUnknown := e.m.Ensure("w", spec, r1)
	if sUnknown.State() != lsp.Stopped {
		t.Fatalf("未知 spec 的 Server.State() = %v，要 Stopped", sUnknown.State())
	}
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
