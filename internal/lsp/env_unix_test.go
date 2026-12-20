//go:build unix

package lsp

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

	"golang.org/x/sys/unix"

	"github.com/lemoeade/grove/internal/shellrun"
)

// 没指定 shell 时取环境用的和终端、格式化用的是同一个（shellrun.Default）；指定了用指定的。
func TestLoginEnvShell(t *testing.T) {
	for _, sh := range []string{"", "/opt/homebrew/bin/fish"} {
		t.Setenv("SHELL", sh)
		if got := (&LoginEnv{}).shell(); got == "" || got != shellrun.Default() {
			t.Errorf("$SHELL=%q：取环境用 %q，shellrun.Default() 是 %q", sh, got, shellrun.Default())
		}
	}
	if got := (&LoginEnv{Shell: "/bin/dash"}).shell(); got != "/bin/dash" {
		t.Errorf("指定了 shell：%q", got)
	}
}

// runShell 真的跑一个 shell：输出最多留 maxEnvBytes、命令照常跑完；自己一个会话（没有控制终端）；
// 取消或超时时连它起的子进程一起杀掉，不陪着等。
func TestRunShell(t *testing.T) {
	out, err := runShell(context.Background(), "/bin/sh", "-c", `head -c 2097152 /dev/zero | tr '\0' x; echo tail`)
	if err != nil || len(out) != maxEnvBytes || strings.Trim(string(out), "x") != "" {
		t.Errorf("2 MB 的输出：留了 %d 字节，err=%v", len(out), err)
	}

	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := runShell(ctx, "/bin/sh", "-c", `sleep 300 & echo $!; echo $$ > "$0"; wait`, pidFile)
		done <- result{out, err}
	}()
	pid := 0
	for end := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
	}
	if pid <= 1 {
		t.Fatal("shell 没写下自己的进程号")
	}
	if sid, err := unix.Getsid(pid); err != nil || sid != pid {
		t.Errorf("shell 的会话是 %d（%v），应该是它自己 %d", sid, err, pid)
	}
	start := time.Now()
	cancel()
	res := <-done
	if !errors.Is(res.err, context.Canceled) {
		t.Errorf("取消以后 err=%v", res.err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("取消以后还等了 %v", d)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(res.out)))
	if err != nil || child <= 1 {
		t.Fatalf("没读到子进程的进程号：%q", res.out)
	}
	t.Cleanup(func() { // 还在那个 shell 的进程组里才是测试起的（进程号可能已经是别人的了）
		if pgid, err := syscall.Getpgid(child); err == nil && pgid == pid {
			syscall.Kill(child, syscall.SIGKILL)
		}
	})
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("取消以后 shell 起的子进程 %d 还在", child)
		}
	}
}
