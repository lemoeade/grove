package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// gatedBlobs 把读 HEAD 版本换成要等放行的：每次读都等 release 关掉（或被放行一次），数读了几次。
type gatedBlobs struct {
	mu      sync.Mutex
	calls   int
	release chan struct{}
}

func gateBlobs(t *testing.T) *gatedBlobs {
	g := &gatedBlobs{release: make(chan struct{})}
	restore := docs.SetBlobReader(func(root, rev, rel string) []byte {
		g.mu.Lock()
		g.calls++
		g.mu.Unlock()
		<-g.release
		return git.Blob(root, rev, rel)
	})
	t.Cleanup(func() {
		g.open()
		restore()
	})
	return g
}

func (g *gatedBlobs) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	select {
	case <-g.release:
	default:
		close(g.release)
	}
}

func (g *gatedBlobs) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// 点文件先出文字：HEAD 版本还没读回来时缓冲区已经放上（没有对比基准、没有改动块），读回来后改动块出现。
func TestOpenFileTextBeforeBase(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.go", "package a\n\nfunc A() {}\n")
	r.Commit("一")
	r.Write("a.go", "package a\n\nfunc A() { println() }\n")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))
	g := gateBlobs(t)

	d := a.Ed().OpenFile(repo, "a.go", true)
	wait("文字", func() bool { return !d.Loading && d.Buf != nil })
	wait("开始读基准", func() bool { return g.count() == 1 })
	if !d.BasePending || d.Base != nil || d.DiffBase() != d.Buf || a.Ed().DocHunks(d) != nil { // 文字自己占着装订线
		t.Fatalf("基准还没回来：pending=%v base=%v", d.BasePending, d.Base != nil)
	}
	if d.Buf.String() != "package a\n\nfunc A() { println() }\n" {
		t.Fatalf("文字 %q", d.Buf.String())
	}
	g.open()
	wait("基准", func() bool { return !d.BasePending })
	if d.Base == nil || d.DiffBase() != d.Base || len(a.Ed().DocHunks(d)) != 1 {
		t.Fatalf("基准回来后应有一块改动：base=%v hunks=%d", d.Base != nil, len(a.Ed().DocHunks(d)))
	}
}

// 基准回来时这次读已经过期（又重读了）：旧的那份不放上，等新的那次。
func TestStaleBaseDropped(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "one\n")
	r.Commit("一")
	r.Write("a.txt", "two\n")
	d := docs.NewPath(filepath.Join(r.Root, "a.txt"))
	d.Root, d.Rel = r.Root, "a.txt"
	old := d.Start()
	l := docs.ReadFileText(d.Abs, d.Root, d.Rel, true, "")
	if !l.BasePending() || l.Base != nil {
		t.Fatal("ReadFileText 不该读基准")
	}
	if !d.ApplyFile(old, l) || !d.BasePending {
		t.Fatal("文字应放上、等着基准")
	}
	b, sum := l.LoadBase()
	if b == nil || b.String() != "one\n" || !sum.OK {
		t.Fatalf("LoadBase：%v", b)
	}
	gen := d.Start() // 重读
	if d.ApplyBase(old, b, sum) || d.Base != nil {
		t.Fatal("过期的基准不该放上")
	}
	l = docs.ReadFileText(d.Abs, d.Root, d.Rel, false, "")
	d.ApplyFile(gen, l)
	if !d.ApplyBase(gen, b, sum) || d.Base == nil || d.BasePending {
		t.Fatal("这次的基准应放上")
	}
	if d.ApplyBase(gen, nil, docs.Sum{}) {
		t.Fatal("放过一次就不再等基准")
	}
}

// 历史版本标签也先出文字，父提交里的那份随后放上。
func TestOpenVersionTextBeforeBase(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "one\n")
	r.Commit("一")
	r.Write("a.txt", "one\ntwo\n")
	r.Commit("二")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))
	cs, err := git.Log(context.Background(), r.Root, 0, 1, git.LogQuery{})
	if err != nil || len(cs) == 0 {
		t.Fatalf("log：%v", err)
	}
	files, err := git.CommitFiles(context.Background(), r.Root, cs[0])
	if err != nil || len(files) != 1 {
		t.Fatalf("提交里的文件：%v %v", files, err)
	}
	g := gateBlobs(t)
	d := a.Ed().OpenVersion(repo, files[0])
	wait("文字", func() bool { return !d.Loading && d.Buf != nil })
	if !d.BasePending || d.Base != nil {
		t.Fatal("父提交的那份还没回来")
	}
	g.open()
	wait("基准", func() bool { return !d.BasePending })
	if d.Base == nil || d.Base.String() != "one\n" || len(a.Ed().DocHunks(d)) != 1 {
		t.Fatalf("父提交的那份：%v", d.Base)
	}
}

// 读得慢的（这里是 git 停住的历史版本）过了 loadingDelay 才置上 SlowLoad（界面这时才画"读取中…"），读完就放上内容。
func TestSlowLoadAfterDelay(t *testing.T) {
	keep := System.LoadingDelay
	System.LoadingDelay = 10 * time.Millisecond
	t.Cleanup(func() { System.LoadingDelay = keep })
	r := testutil.NewRepo(t, "demo")
	r.Write("slow.txt", "hi\n")
	r.Commit("一")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	release := testutil.HoldGit(t, "blob")
	head := r.Git("rev-parse", "HEAD") // 在计时之前问：这是测试自己起的子进程，机器忙时要几百毫秒，不是主线程在等
	start := time.Now()
	d := a.Ed().OpenVersion(a.Ws.Repos[0], git.Change{Kind: git.InCommit, Path: "slow.txt", Code: 'A', Commit: head})
	// 主线程最多等 quickLoad 就回来（issue #50：读得快的同步放上，读得慢的照旧在后台读），不卡死
	if took := time.Since(start); took > a.W.Proc.QuickLoad+testutil.Budget(500*time.Millisecond) {
		t.Fatalf("打开读不完的文件在主线程上等了 %v", took)
	}
	if !d.Loading || d.SlowLoad {
		t.Fatalf("刚开：loading=%v slow=%v", d.Loading, d.SlowLoad)
	}
	wait("SlowLoad", func() bool { return d.SlowLoad })
	release()
	wait("读完", func() bool { return !d.Loading && d.Buf != nil })
	if d.Buf.String() != "hi\n" {
		t.Fatalf("内容 %q", d.Buf.String())
	}
}

// 没有基准的文件也留着改动条那一条（文字自己占位）：仓库里的文件宽度一样，打开时代码不横跳；仓库外的不留。
func TestGutterHeldWithoutBase(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.go", "package a\n")
	r.Commit("一")
	r.Write("new.go", "package b\n")
	out := filepath.Join(t.TempDir(), "out.go")
	if err := os.WriteFile(out, []byte("package c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))

	d := a.Ed().OpenFile(repo, "new.go", true)
	wait("未跟踪的文件", func() bool { return !d.Loading && !d.BasePending })
	if d.Base != nil || d.DiffBase() != d.Buf || a.Ed().DocHunks(d) != nil {
		t.Fatalf("未跟踪：base=%v 占位=%v hunks=%d", d.Base != nil, d.DiffBase() == d.Buf, len(a.Ed().DocHunks(d)))
	}
	o := a.Ed().OpenPath(out)
	wait("仓库外的文件", func() bool { return !o.Loading && !o.BasePending })
	if o.DiffBase() != nil {
		t.Fatal("仓库外的文件不留改动条那一条")
	}
}

// Diff 标签和文件一样，读得快的在打开的这一下就放上，不空一帧。
func TestDiffQuickLoad(t *testing.T) {
	keep := System.QuickLoad
	System.QuickLoad = testutil.Budget(10 * time.Second) // 这里只看放上的路径，不和机器快慢赛跑
	t.Cleanup(func() { System.QuickLoad = keep })
	r := testutil.NewRepo(t, "demo")
	r.Write("a.go", "package a\n")
	r.Commit("一")
	r.Write("a.go", "package a\n\nvar A = 1\n")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))

	d := a.Ed().OpenDiff(repo, repo.Status.Changes[0], false)
	if d.Loading || d.DiffModel == nil {
		t.Fatalf("打开后还没放上：loading=%v diff=%v", d.Loading, d.DiffModel != nil)
	}
}
