//go:build unix

package lsp

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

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

// Kill 连语言服务器起的子进程一起杀掉（整个进程组），Wait 随后返回。
func TestExecProcKill(t *testing.T) {
	var ring Ring
	p, err := (ExecSpawner{}).Spawn(Command{
		Path: "/bin/sh", Args: []string{"-c", `sleep 300 & echo $!; wait`},
		Env: os.Environ(), Dir: t.TempDir(), Stderr: &ring,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stdin().Close()
	defer p.Stdout().Close()
	waited := make(chan struct{})
	go func() { p.Wait(); close(waited) }()
	child := 0
	t.Cleanup(func() { // 没被 Kill 收掉的，直接杀掉这一组；子进程还在这一组里才是测试起的
		select {
		case <-waited:
			if pgid, err := syscall.Getpgid(child); child > 1 && err == nil && pgid == p.Pid() {
				syscall.Kill(child, syscall.SIGKILL)
			}
		default:
			syscall.Kill(-p.Pid(), syscall.SIGKILL)
		}
	})
	line, err := bufio.NewReader(p.Stdout()).ReadString('\n')
	if child, _ = strconv.Atoi(strings.TrimSpace(line)); err != nil || child <= 1 {
		t.Fatalf("没读到子进程的进程号：%q %v", line, err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("Kill：%v", err)
	}
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("Kill 以后进程没退出")
	}
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("Kill 以后它起的子进程 %d 还在", child)
		}
	}
}
