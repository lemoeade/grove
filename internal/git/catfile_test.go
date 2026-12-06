package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestCatfilePoolBasic 验证常驻 cat-file --batch 池的基础读写、空文件、带空格路径、缺失与非法参数、
// worker 复用、以及 ClosePool 清理后仍可正常再建。
func TestCatfilePoolBasic(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-basic")
	t.Cleanup(func() { ClosePool(r.Root) })

	r.Write("hello.txt", "hello world\n")
	r.Write("empty.txt", "")
	r.Write("dir with space/my file.txt", "spaced content\n")
	r.Write("sub/nested.txt", "nested\n")
	r.Commit("init")

	ctx := context.Background()

	// 读多个 blob，确认内容一致且复用同一 worker
	got, err := readBlob(ctx, r.Root, "HEAD:hello.txt", MaxDiffBytes)
	if err != nil || string(got) != "hello world\n" {
		t.Fatalf("HEAD:hello.txt = %q, %v", got, err)
	}
	got, err = readBlob(ctx, r.Root, "HEAD:empty.txt", MaxDiffBytes)
	if err != nil || len(got) != 0 {
		t.Fatalf("HEAD:empty.txt = %q, %v", got, err)
	}
	// Blob 对空文件应返回非 nil 空切片
	if b := Blob(r.Root, "HEAD", "empty.txt"); b == nil || len(b) != 0 {
		t.Fatalf("Blob(empty.txt) = %#v, want non-nil empty slice", b)
	}
	got, err = readBlob(ctx, r.Root, "HEAD:dir with space/my file.txt", MaxDiffBytes)
	if err != nil || string(got) != "spaced content\n" {
		t.Fatalf("带空格路径 = %q, %v", got, err)
	}
	// 缺失文件（含空格）返回错误且不是 errTooLarge，且不弄脏 worker
	if _, err := readBlob(ctx, r.Root, "HEAD:no such file.txt", MaxDiffBytes); err == nil || errors.Is(err, errTooLarge) {
		t.Fatalf("缺失文件应返回非 errTooLarge 错误：%v", err)
	}
	// 非法空串与 '-' 开头立即报错
	if _, err := readBlob(ctx, r.Root, "", MaxDiffBytes); err == nil {
		t.Fatal("空 spec 应报错")
	}
	if _, err := readBlob(ctx, r.Root, "--batch", MaxDiffBytes); err == nil {
		t.Fatal("- 开头 spec 应报错")
	}

	// 校验池里确实存在该仓库的空闲 worker，且 uses > 1（复用成功）
	gd, _, err := GitDirs(r.Root)
	if err != nil {
		t.Fatal(err)
	}
	gd = RealPath(gd)
	defaultCatfilePool.mu.Lock()
	b := defaultCatfilePool.repos[gd]
	idleCount := 0
	uses := 0
	if b != nil {
		idleCount = len(b.idle)
		if idleCount > 0 {
			uses = b.idle[0].uses
		}
	}
	defaultCatfilePool.mu.Unlock()
	if idleCount == 0 || uses < 3 {
		t.Fatalf("期望复用同一 worker：idle=%d uses=%d", idleCount, uses)
	}

	// ClosePool 后桶和空闲 worker 全部清理
	ClosePool(r.Root)
	defaultCatfilePool.mu.Lock()
	_, stillExists := defaultCatfilePool.repos[gd]
	defaultCatfilePool.mu.Unlock()
	if stillExists {
		t.Fatal("ClosePool 后不应保留池条目")
	}

	// ClosePool 后仍可重新拉起 worker 读取
	got, err = readBlob(ctx, r.Root, "HEAD:hello.txt", MaxDiffBytes)
	if err != nil || string(got) != "hello world\n" {
		t.Fatalf("ClosePool 后再读 = %q, %v", got, err)
	}
}

// TestCatfileNoIdleDuringWrite：写命令跑着的时候（BeginBlobWrite 到 end）读 blob 照常，但用完的进程不留着
// （常驻进程开着包文件，Windows 上 gc 删不掉旧包）；之前留着的空闲进程在写命令开始时就关掉；end 之后又照常复用。
func TestCatfileNoIdleDuringWrite(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-write")
	t.Cleanup(func() { ClosePool(r.Root) })
	r.Write("a.txt", "a\n")
	r.Commit("init")
	ctx := context.Background()
	gd, _, err := GitDirs(r.Root)
	if err != nil {
		t.Fatal(err)
	}
	gd = RealPath(gd)
	idle := func() int {
		defaultCatfilePool.mu.Lock()
		defer defaultCatfilePool.mu.Unlock()
		if b := defaultCatfilePool.repos[gd]; b != nil {
			return len(b.idle)
		}
		return 0
	}
	read := func(label string) {
		t.Helper()
		if got, err := readBlob(ctx, r.Root, "HEAD:a.txt", MaxDiffBytes); err != nil || string(got) != "a\n" {
			t.Fatalf("%s：HEAD:a.txt = %q, %v", label, got, err)
		}
	}

	read("写之前")
	if idle() == 0 {
		t.Fatal("写之前读完应留一个空闲进程")
	}
	end := BeginBlobWrite(r.Root)
	if n := idle(); n != 0 {
		t.Fatalf("写命令开始时应关掉空闲进程，还有 %d 个", n)
	}
	read("写的时候")
	if n := idle(); n != 0 {
		t.Fatalf("写命令跑着时读完不该留进程，留了 %d 个", n)
	}
	end()
	read("写之后")
	if idle() == 0 {
		t.Fatal("写命令结束后读完应该又留着空闲进程")
	}
	if _, err := RunRW(r.Root, "add", "a.txt"); err != nil {
		t.Fatal(err)
	}
	read("RunRW 之后")
}

// TestCatfileWriteCoversWorktrees：主仓库跑写命令时（gc / repack 会删共用的包文件），它链接的工作树的空闲进程也关掉、
// 用完也不留；写完各自照常复用。
func TestCatfileWriteCoversWorktrees(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-write-wt")
	t.Cleanup(func() { ClosePool(r.Root) })
	r.Write("a.txt", "a\n")
	r.Commit("init")
	wtDir := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", "-b", "wt-branch", wtDir)
	t.Cleanup(func() { ClosePool(wtDir) })
	ctx := context.Background()
	wtGit, _, err := GitDirs(wtDir)
	if err != nil {
		t.Fatal(err)
	}
	wtGit = RealPath(wtGit)
	idle := func() int {
		defaultCatfilePool.mu.Lock()
		defer defaultCatfilePool.mu.Unlock()
		if b := defaultCatfilePool.repos[wtGit]; b != nil {
			return len(b.idle)
		}
		return 0
	}
	read := func(label string) {
		t.Helper()
		if got, err := readBlob(ctx, wtDir, "HEAD:a.txt", MaxDiffBytes); err != nil || string(got) != "a\n" {
			t.Fatalf("%s：%q, %v", label, got, err)
		}
	}
	read("写之前")
	if idle() == 0 {
		t.Fatal("工作树读完应留一个空闲进程")
	}
	end := BeginBlobWrite(r.Root) // 主仓库的写命令
	if n := idle(); n != 0 {
		t.Fatalf("主仓库写命令开始时应关掉工作树的空闲进程，还有 %d 个", n)
	}
	read("写的时候")
	if n := idle(); n != 0 {
		t.Fatalf("主仓库写命令跑着时工作树读完不该留进程，留了 %d 个", n)
	}
	end()
	read("写之后")
	if idle() == 0 {
		t.Fatal("写完之后工作树应该又留着空闲进程")
	}
}

// TestCatfileIndexStalenessAndRacyWindow 验证索引变更（含同秒等长 racy-git 窗口）不会读到旧索引缓存。
func TestCatfileIndexStalenessAndRacyWindow(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-index")
	t.Cleanup(func() { ClosePool(r.Root) })

	r.Write("a.txt", "aaaa1\n")
	r.Commit("init")

	ctx := context.Background()

	// 第一次暂存并读索引，建立常驻 worker
	r.Write("a.txt", "bbbb1\n")
	r.Git("add", "a.txt")
	got, err := readBlob(ctx, r.Root, ":a.txt", MaxDiffBytes)
	if err != nil || string(got) != "bbbb1\n" {
		t.Fatalf("首次读索引 = %q, %v", got, err)
	}

	// 在同 1 秒内（racy-git 窗口）用外部 git add 覆盖为完全等长内容，模拟低精度文件系统 mtime/size 均不变的场景
	idxPath := filepath.Join(r.Root, ".git", "index")
	beforeFi, err := os.Stat(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	r.Write("a.txt", "cccc2\n")
	r.Git("add", "a.txt")
	// 强行把 index mtime 调回旧时间，验证即使 mtime 与 size 完全不变，2 秒 racy 窗口仍会重建 worker
	_ = os.Chtimes(idxPath, beforeFi.ModTime(), beforeFi.ModTime())

	got, err = readBlob(ctx, r.Root, ":a.txt", MaxDiffBytes)
	if err != nil || string(got) != "cccc2\n" {
		t.Fatalf("同秒等长外部暂存后读到旧内容 = %q, err=%v", got, err)
	}

	// 把 index mtime 调到很久以前（超出 racy 窗口），先建立一个“非 racy”worker，再走外部 git add 改变 mtime/size
	oldTime := time.Now().Add(-10 * time.Second)
	_ = os.Chtimes(idxPath, oldTime, oldTime)
	InvalidateBlobPool(r.Root)
	got, err = readBlob(ctx, r.Root, ":a.txt", MaxDiffBytes)
	if err != nil || string(got) != "cccc2\n" {
		t.Fatalf("重读旧 mtime 索引 = %q, %v", got, err)
	}

	r.Write("a.txt", "dddd3-longer\n")
	r.Git("add", "a.txt")
	got, err = readBlob(ctx, r.Root, ":a.txt", MaxDiffBytes)
	if err != nil || string(got) != "dddd3-longer\n" {
		t.Fatalf("mtime/size 变化后应读到新索引 = %q, %v", got, err)
	}

	// 通过 RunRW 修改索引也应主动触发 InvalidateBlobPool
	r.Write("a.txt", "eeee4\n")
	if _, err := RunRW(r.Root, "add", "a.txt"); err != nil {
		t.Fatal(err)
	}
	got, err = readBlob(ctx, r.Root, ":a.txt", MaxDiffBytes)
	if err != nil || string(got) != "eeee4\n" {
		t.Fatalf("RunRW 后应读到新索引 = %q, %v", got, err)
	}
}

// TestCatfileNonBlobAndTooLarge 验证非 blob 对象（tree / submodule）与超大 blob 的协议排空和错误语义。
func TestCatfileNonBlobAndTooLarge(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-edge")
	t.Cleanup(func() { ClosePool(r.Root) })

	r.Write("dir/file.txt", "inside\n")
	r.Write("big.txt", strings.Repeat("0123456789abcdef\n", 1024)) // ~17 KB
	r.Commit("init")

	ctx := context.Background()

	// tree 对象不是 blob：返回非 errTooLarge 错误，并且排空后 worker 仍保持同步可继续复用
	if _, err := readBlob(ctx, r.Root, "HEAD:dir", MaxDiffBytes); err == nil || errors.Is(err, errTooLarge) {
		t.Fatalf("tree 对象应返回非 errTooLarge 错误：%v", err)
	}
	// commit 对象也不是 blob
	if _, err := readBlob(ctx, r.Root, "HEAD", MaxDiffBytes); err == nil || errors.Is(err, errTooLarge) {
		t.Fatalf("commit 对象应返回非 errTooLarge 错误：%v", err)
	}
	// 超过 limit 的 blob 返回 errTooLarge，且排空后下一次读正常 blob 不错位
	if b, err := readBlob(ctx, r.Root, "HEAD:big.txt", 1024); !errors.Is(err, errTooLarge) || b != nil {
		t.Fatalf("超大 blob 应返回 errTooLarge：len=%d err=%v", len(b), err)
	}
	got, err := readBlob(ctx, r.Root, "HEAD:dir/file.txt", MaxDiffBytes)
	if err != nil || string(got) != "inside\n" {
		t.Fatalf("排空后再读正常 blob 失步：%q, %v", got, err)
	}

	// 子模块：LoadDiffContent 的子模块回退在常驻池下行为保持一致
	parent, _ := testutil.SubmoduleRepo(t, "catfile-sub")
	t.Cleanup(func() { ClosePool(parent.Root) })
	head := strings.TrimSpace(parent.Git("rev-parse", "HEAD"))
	dc, err := LoadDiffContent(ctx, parent.Root, Change{Kind: InCommit, Code: 'A', Path: "vendor/lib", Commit: head})
	if err != nil || !dc.Submodule || dc.Note == "" {
		t.Fatalf("子模块 diff 回退异常：dc=%+v err=%v", dc, err)
	}
}

// TestCatfileCancelAndWorktree 验证取消 ctx 返回 ErrCanceled，且链接工作树读的是各自索引。
func TestCatfileCancelAndWorktree(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-wt")
	t.Cleanup(func() { ClosePool(r.Root) })

	r.Write("f.txt", "main-v1\n")
	r.Commit("init")

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readBlob(cctx, r.Root, "HEAD:f.txt", MaxDiffBytes); !errors.Is(err, ErrCanceled) {
		t.Fatalf("已取消 ctx 应返回 ErrCanceled：%v", err)
	}

	// 链接工作树与主仓库各自暂存不同内容，按各自 gitDir 隔离
	wtDir := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-b", "wt-branch", wtDir)
	t.Cleanup(func() { ClosePool(wtDir) })

	r.Write("f.txt", "main-staged\n")
	r.Git("add", "f.txt")
	if err := os.WriteFile(filepath.Join(wtDir, "f.txt"), []byte("wt-staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.GitOut(t, wtDir, "add", "f.txt")

	ctx := context.Background()
	mainGot, err := readBlob(ctx, r.Root, ":f.txt", MaxDiffBytes)
	if err != nil || string(mainGot) != "main-staged\n" {
		t.Fatalf("主仓库索引 = %q, %v", mainGot, err)
	}
	wtGot, err := readBlob(ctx, wtDir, ":f.txt", MaxDiffBytes)
	if err != nil || string(wtGot) != "wt-staged\n" {
		t.Fatalf("链接工作树索引 = %q, %v", wtGot, err)
	}
}

// BenchmarkReadBlobBatch 对比常驻 cat-file --batch 池与单次起进程读取 blob 的吞吐与开销。
func BenchmarkReadBlobBatch(b *testing.B) {
	r := testutil.NewRepo(b, "bench-catfile")
	b.Cleanup(func() { ClosePool(r.Root) })

	const numFiles = 32
	specs := make([]string, numFiles)
	body := strings.Repeat("func example(x int) int { return x + 1 }\n", 80)
	for i := range numFiles {
		name := fmt.Sprintf("pkg/file_%02d.go", i)
		r.Write(name, fmt.Sprintf("// file %d\n%s", i, body))
		specs[i] = "HEAD:" + name
	}
	r.Commit("init")

	ctx := context.Background()
	// 预热
	if _, err := readBlobBatch(ctx, r.Root, specs[0], MaxDiffBytes); err != nil {
		b.Fatal(err)
	}

	b.Run("BatchPool", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			data, err := readBlobBatch(ctx, r.Root, specs[i%numFiles], MaxDiffBytes)
			if err != nil || len(data) == 0 {
				b.Fatalf("readBlobBatch failed: len=%d err=%v", len(data), err)
			}
			i++
		}
	})

	b.Run("OneShot", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			data, err := readBlobOneShot(ctx, r.Root, specs[i%numFiles], MaxDiffBytes)
			if err != nil || len(data) == 0 {
				b.Fatalf("readBlobOneShot failed: len=%d err=%v", len(data), err)
			}
			i++
		}
	})
}

// TestCatfileGitRefusesError：git 一起来就退出时（这里是 .git/config 坏了；dubious ownership 同理），报的是 git 自己的
// 原因（退回单次 cat-file 拿到的 stderr），不是常驻进程断掉后的 EOF / 管道错。
func TestCatfileGitRefusesError(t *testing.T) {
	r := testutil.NewRepo(t, "catfile-refuse")
	t.Cleanup(func() { ClosePool(r.Root) })
	r.Write("a.txt", "a\n")
	r.Commit("init")
	cfg := filepath.Join(r.Root, ".git", "config")
	if err := os.WriteFile(cfg, []byte("[core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := readBlob(context.Background(), r.Root, "HEAD:a.txt", MaxDiffBytes)
	if err == nil {
		t.Fatal("config 坏了应该读不出来")
	}
	if !strings.Contains(err.Error(), "config") {
		t.Fatalf("要 git 的原因（bad config），拿到的是：%v", err)
	}
}
