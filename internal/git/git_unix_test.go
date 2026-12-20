//go:build unix

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 取消一条写命令：整个进程组（git 和它起的子进程）都结束，返回 ErrCanceled；锁文件只报告不删。
func TestRunOpCancel(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		// git 的别名起一个 sh，sh 再换成 sleep：取消时它们都得死，不能留下孤儿
		_, err := RunOp(ctx, root, "", "-c", "alias.slow=!sh -c 'echo $$ > "+pidFile+"; exec sleep 30'", "slow")
		done <- err
	}()
	// 等 sh 写出 pid 再取消：机器忙时 git → sh 起来要好一会儿，固定等 300 ms 会在 sh 起来之前就取消
	pid := 0
	deadline := time.Now().Add(testutil.Budget(5 * time.Second))
	for pid == 0 {
		select {
		case err := <-done:
			t.Fatalf("还没取消就结束了：%v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("sh 一直没写出 pid 文件")
		}
		if data, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	if err := <-done; !errors.Is(err, ErrCanceled) {
		t.Fatalf("err = %v，应为 ErrCanceled", err)
	}
	if d := time.Since(start); d > testutil.Budget(5*time.Second) {
		t.Fatalf("取消后过了 %v 才返回", d)
	}
	deadline = time.Now().Add(testutil.Budget(3 * time.Second))
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("取消后 sleep（%d）还活着", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if locks := StaleLocks(root); len(locks) != 0 {
		t.Fatalf("没有锁文件时 %q", locks)
	}
	lock := filepath.Join(root, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if locks := StaleLocks(root); len(locks) != 1 || locks[0] != lock {
		t.Fatalf("StaleLocks = %q，应为 %q", locks, lock)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("StaleLocks 不该删锁文件")
	}
}
